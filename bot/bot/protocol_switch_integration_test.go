package bot

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Sora233/MiraiGo-Template/config"
	"github.com/cnxysoft/DDBOT-WSa/adapter"
	"github.com/cnxysoft/DDBOT-WSa/adapter/qqofficial"
	"github.com/cnxysoft/DDBOT-WSa/lsp/eventbus"
	"github.com/gorilla/websocket"
	"github.com/spf13/viper"
)

// 首次启动欢迎页的默认配置是 onebot-v11；用户选择 QQ 官方后必须能在不重启进程的
// 前提下保存并完成切换。这条用例走真实的 bot.PrepareAdapterReload -> 适配器构建
// -> 启停链路，用本地 HTTP/WebSocket 服务模拟 QQ 网关。
func TestAdapterReloadSwitchesBetweenOneBotAndQQOfficial(t *testing.T) {
	previousInstance, previousConfig, previousBus := Instance, config.GlobalConfig, eventbus.BusObj
	defer func() { Instance, config.GlobalConfig, eventbus.BusObj = previousInstance, previousConfig, previousBus }()

	upgrader := websocket.Upgrader{}
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/app/getAppAccessToken":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["clientSecret"] != "good-secret" {
				http.Error(w, "invalid secret", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"access_token": "qq-token", "expires_in": 7200})
		case qqofficial.PathGateway:
			_ = json.NewEncoder(w).Encode(map[string]string{"url": "ws" + strings.TrimPrefix(server.URL, "http") + "/ws"})
		case "/ws":
			conn, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close()
			_ = conn.WriteJSON(map[string]interface{}{"op": qqofficial.OpHello, "d": map[string]interface{}{"heartbeat_interval": 60000}})
			var identify interface{}
			if conn.ReadJSON(&identify) != nil {
				return
			}
			_ = conn.WriteJSON(map[string]interface{}{"op": qqofficial.OpDispatch, "s": 1, "t": qqofficial.EventReady,
				"d": map[string]interface{}{"session_id": "protocol-switch-session", "shard": []int{0, 1}, "user": map[string]interface{}{"id": "10001", "username": "bot", "bot": true}}})
			for {
				if _, _, err := conn.ReadMessage(); err != nil {
					return
				}
			}
		case "/users/@me":
			_ = json.NewEncoder(w).Encode(map[string]string{"id": "10001", "username": "bot"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	workdir := t.TempDir()
	configPath := filepath.Join(workdir, "application.yaml")
	qqState := filepath.Join(workdir, "qq-state.json")

	onebotData := []byte("adapter:\n  mode: onebot-v11\nwebsocket:\n  mode: ws-server\n  ws-server: 127.0.0.1:0\n  token: ob-token\n")
	qqDataFor := func(secret string) []byte {
		return []byte(fmt.Sprintf("adapter:\n  mode: qqofficial\nwebsocket:\n  mode: ws-server\n  ws-server: 127.0.0.1:0\n  token: ob-token\nqqofficial:\n  app-id: \"10293045\"\n  app-secret: %q\n  api-base-url: %q\n  state-file: %q\n  http-timeout: 1s\n  start-timeout: 2s\n",
			secret, server.URL, qqState))
	}

	if err := os.WriteFile(configPath, onebotData, 0600); err != nil {
		t.Fatal(err)
	}
	c := &config.Config{Viper: viper.New()}
	c.SetConfigFile(configPath)
	c.SetConfigType("yaml")
	if err := c.ReadInConfig(); err != nil {
		t.Fatal(err)
	}
	config.GlobalConfig = c
	eventbus.BusObj = eventbus.New()

	build := adapterBuilder(c.Snapshot())
	initial, err := build()
	if err != nil || initial == nil {
		t.Fatalf("initial onebot adapter: %v", err)
	}
	live := adapter.NewReloadableAdapter(initial, build)
	messenger := adapter.NewMessenger(live)
	Instance = &Bot{Messenger: messenger}
	defer messenger.Stop()
	if err := live.Start(); err != nil {
		t.Fatal(err)
	}
	defer live.Stop()
	c.OnPrepareReload(PrepareAdapterReload)

	save := func(data []byte) error {
		return c.Save(data, func() error { return os.WriteFile(configPath, data, 0600) })
	}

	// 欢迎页默认的 OneBot：先确认它就是运行中的协议。
	if got := live.GetAdapterName(); got != "onebot-v11" {
		t.Fatalf("initial protocol = %q", got)
	}

	// 向导里改选 QQ 开放平台并保存：在线换协议，不重启进程。
	if err := save(qqDataFor("good-secret")); err != nil {
		t.Fatalf("保存 QQ 开放平台配置失败：%v", err)
	}
	if got := live.GetAdapterName(); got != "qqofficial" {
		t.Fatalf("保存后接入方式 = %q，期望 qqofficial", got)
	}
	if !live.IsConnected() {
		t.Fatal("QQ 开放平台连接未就绪")
	}
	// commit 里的上线通知是异步的，等它把在线状态写回 Messenger。
	deadline := time.Now().Add(2 * time.Second)
	for !messenger.Online.Load() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !messenger.Online.Load() {
		t.Fatal("上线通知未更新 Messenger 在线状态")
	}
	if got := c.GetString("adapter.mode"); got != "qqofficial" {
		t.Fatalf("运行配置未切到 qqofficial：%q", got)
	}

	// 再切回 OneBot：同样在线生效，旧 QQ 连接被替换。
	if err := save(onebotData); err != nil {
		t.Fatalf("切回 OneBot 11 失败：%v", err)
	}
	if got := live.GetAdapterName(); got != "onebot-v11" {
		t.Fatalf("切回后接入方式 = %q", got)
	}

	// QQ 凭据无效时保存必须失败并回滚到 OneBot，而不是留下一台离线 Bot。
	if err := save(qqDataFor("bad-secret")); err == nil {
		t.Fatal("无效 AppSecret 的协议切换被错误地接受")
	}
	if got := live.GetAdapterName(); got != "onebot-v11" {
		t.Fatalf("失败的协议切换没有回滚：接入方式 = %q", got)
	}
	if err := live.LastReloadError(); err != nil {
		t.Fatalf("回滚后仍有未恢复的错误：%v", err)
	}

	// 失败后仍可再次成功切换，用户不需要重启。
	if err := save(qqDataFor("good-secret")); err != nil {
		t.Fatalf("回滚后再次切换 QQ 官方失败：%v", err)
	}
	if got := live.GetAdapterName(); got != "qqofficial" {
		t.Fatalf("再次切换后接入方式 = %q", got)
	}
}
