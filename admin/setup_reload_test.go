package admin

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/Sora233/MiraiGo-Template/config"
)

// 首次启动欢迎页的默认配置是 onebot-v11；选择 QQ 开放平台并保存时必须把新协议交给
// 重载事务，而不是因为“跨协议”被拒绝。这里固定候选快照与「无需重启」的保存响应。
func TestSetupSwitchesAdapterModeThroughReload(t *testing.T) {
	const initial = "admin:\n  token: ''\nadapter:\n  mode: onebot-v11\n"
	path := withConfigFile(t, initial)
	if err := config.GlobalConfig.ReadInConfig(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { config.GlobalConfig.OnPrepareReload(nil) })
	var preparedMode string
	config.GlobalConfig.OnPrepareReload(func(previous, next *config.Snapshot) (func(), func(), error) {
		preparedMode = next.GetString("adapter.mode")
		if next.GetString("qqofficial.app-secret") != "app-secret-value" {
			t.Fatal("候选配置没有带上 QQ AppSecret")
		}
		return nil, nil, nil
	})
	s := &Server{}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/setup",
		strings.NewReader(`{"token":"new-secret","adapterMode":"qqofficial","qqAppId":"10293045","qqAppSecret":"app-secret-value"}`))
	rec := httptest.NewRecorder()
	s.handleSetup(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("向导保存被拒绝：%d %s", rec.Code, rec.Body.String())
	}
	if preparedMode != "qqofficial" {
		t.Fatalf("重载事务收到的接入方式 = %q", preparedMode)
	}
	var response struct {
		Reload config.ReloadStatus `json:"reload"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Reload.RestartRequired) != 0 {
		t.Fatalf("切换接入方式不应要求重启：%v", response.Reload.RestartRequired)
	}
	got := readConfigMap(t, path)
	adapterCfg, _ := got["adapter"].(map[string]interface{})
	if adapterCfg["mode"] != "qqofficial" {
		t.Fatalf("落盘的接入方式 = %v", adapterCfg["mode"])
	}
}

func TestSetupRejectedResourceRetainsUninitializedState(t *testing.T) {
	const initial = "admin:\n  token: ''\nwebsocket:\n  mode: ws-server\n  ws-server: 127.0.0.1:15630\n"
	path := withConfigFile(t, initial)
	if err := config.GlobalConfig.ReadInConfig(); err != nil {
		t.Fatal(err)
	}
	config.GlobalConfig.OnPrepareReload(func(previous, next *config.Snapshot) (func(), func(), error) {
		if next.GetString("admin.token") != "new-secret" || next.GetString("websocket.ws-server") != "127.0.0.1:16630" {
			t.Fatal("setup did not prepare the whole candidate")
		}
		return nil, nil, errors.New("Bot连接更新失败，配置未应用")
	})
	s := &Server{}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/setup", strings.NewReader(`{"token":"new-secret","obMode":"ws-server","obAddr":"127.0.0.1:16630"}`))
	s.handleSetup(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "配置未应用") {
		t.Fatal("resource rejection was presented as a disk error", rec.Code, rec.Body.String())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, []byte(initial)) || s.getToken() != "" || config.GlobalConfig.GetString("admin.token") != "" || config.GlobalConfig.Status().Revision != 1 {
		t.Fatal("failed setup changed credentials or source")
	}
}
