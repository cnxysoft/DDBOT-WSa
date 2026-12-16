package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/Sora233/MiraiGo-Template/config"
	"github.com/cnxysoft/DDBOT-WSa/lsp/buntdb"
	"github.com/cnxysoft/DDBOT-WSa/lsp/concern"
	"github.com/cnxysoft/DDBOT-WSa/lsp/concern_type"
	"github.com/cnxysoft/DDBOT-WSa/lsp/mmsg"
	localutils "github.com/cnxysoft/DDBOT-WSa/utils"
)

// subsTestConcern 是最小的 Concern 实现：只把增删委托给真实的 StateManager，
// 这样能覆盖 WebUI 订阅接口本身，而不依赖任何外部平台的网络请求。
type subsTestConcern struct {
	sm *concern.StateManager
}

func (c *subsTestConcern) Site() string { return "subsdisplaytest" }
func (c *subsTestConcern) Types() []concern_type.Type {
	return []concern_type.Type{concern_type.Type("live"), concern_type.Type("news")}
}
func (c *subsTestConcern) Start() error                  { return nil }
func (c *subsTestConcern) Stop()                         {}
func (c *subsTestConcern) FreshIndex(groupCode ...int64) {}
func (c *subsTestConcern) GetStateManager() concern.IStateManager {
	return c.sm
}
func (c *subsTestConcern) ParseId(s string) (interface{}, error) { return strconv.ParseInt(s, 10, 64) }
func (c *subsTestConcern) Add(_ mmsg.IMsgCtx, groupCode int64, id interface{}, ctype concern_type.Type) (concern.IdentityInfo, error) {
	_, err := c.sm.AddGroupConcern(groupCode, id, ctype)
	return concern.NewIdentity(id, "测试对象"), err
}
func (c *subsTestConcern) Remove(_ mmsg.IMsgCtx, groupCode int64, id interface{}, ctype concern_type.Type) (concern.IdentityInfo, error) {
	_, err := c.sm.RemoveGroupConcern(groupCode, id, ctype)
	return concern.NewIdentity(id, "测试对象"), err
}
func (c *subsTestConcern) Get(id interface{}) (concern.IdentityInfo, error) {
	return concern.NewIdentity(id, "测试对象"), nil
}

// prepareSubsTest 初始化内存数据库与一个已注册的测试 Concern，
// 并让机器人缓存里存在内部群号 1 的群名称。
func prepareSubsTest(t *testing.T) *subsTestConcern {
	t.Helper()
	if err := buntdb.InitBuntDB(buntdb.MEMORYDB); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = buntdb.Close() })
	concern.ClearConcern()
	t.Cleanup(concern.ClearConcern)

	localutils.GetBot().TESTReset()
	t.Cleanup(func() { localutils.GetBot().TESTReset() })
	localutils.GetBot().TESTAddGroup(1)
	group := localutils.GetBot().FindGroup(1)
	group.Name = "官方测试群"
	group.OpenID = "OPENID-1"
	group.Avatar = "https://example.com/group-1.png"

	sm := concern.NewStateManagerWithInt64ID("subsdisplaytest", nil)
	// 生产路径由 Lsp.FreshIndex 建索引；单元测试里必须手动建，否则 Ascend 返回 not found。
	sm.FreshIndex()
	c := &subsTestConcern{sm: sm}
	concern.RegisterConcern(c)
	return c
}

func listSubs(t *testing.T) []SubInfo {
	t.Helper()
	s := &Server{}
	rec := httptest.NewRecorder()
	s.handleSubsList(rec, httptest.NewRequest(http.MethodGet, "/api/v1/subs/list", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("subs/list = %d %s", rec.Code, rec.Body.String())
	}
	var subs []SubInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &subs); err != nil {
		t.Fatal(err)
	}
	return subs
}

func postRemoveSub(t *testing.T, body string) *httptest.ResponseRecorder {
	t.Helper()
	s := &Server{}
	rec := httptest.NewRecorder()
	s.handleRemoveSub(rec, httptest.NewRequest(http.MethodPost, "/api/v1/subs/remove", strings.NewReader(body)))
	return rec
}

func TestSubGroupDisplay(t *testing.T) {
	if got := subGroupDisplay(true, "官方测试群", 1); got != "官方测试群" {
		t.Fatalf("官机模式应显示群名称，实际 %q", got)
	}
	if got := subGroupDisplay(true, "  ", 1); got != "1" {
		t.Fatalf("官机模式拿不到名称时应回退群号，实际 %q", got)
	}
	if got := subGroupDisplay(false, "官方测试群", 123456789); got != "123456789" {
		t.Fatalf("非官机模式应显示群号，实际 %q", got)
	}
}

func TestSubsListShowsGroupNameInQQOfficialMode(t *testing.T) {
	withConfigFile(t, "adapter:\n  mode: qqofficial\n")
	if err := config.GlobalConfig.ReadInConfig(); err != nil {
		t.Fatal(err)
	}
	c := prepareSubsTest(t)
	if _, err := c.sm.AddGroupConcern(1, int64(22625025), concern_type.Type("live")); err != nil {
		t.Fatal(err)
	}
	if groups, ids, types, err := c.sm.ListConcernState(func(int64, interface{}, concern_type.Type) bool { return true }); err != nil || len(ids) != 1 {
		t.Fatalf("状态管理器未写回订阅：groups=%v ids=%v types=%v err=%v", groups, ids, types, err)
	}

	subs := listSubs(t)
	if len(subs) != 1 {
		t.Fatalf("订阅数量 = %d", len(subs))
	}
	got := subs[0]
	if got.GroupCode != 1 || got.GroupName != "官方测试群" || got.GroupDisplay != "官方测试群" {
		t.Fatalf("官机模式订阅群信息 = %+v", got)
	}
	if !got.Official || got.GroupOpenID != "OPENID-1" || got.GroupAvatar != "https://example.com/group-1.png" {
		t.Fatalf("官机模式应带出 openid 与头像：%+v", got)
	}

	// 非官机模式：群号本身就是可读的真实群号，展示回退到群号，不带 openid/头像。
	config.GlobalConfig.Set("adapter.mode", "onebot-v11")
	subs = listSubs(t)
	if len(subs) != 1 || subs[0].GroupDisplay != "1" || subs[0].GroupName != "" ||
		subs[0].GroupOpenID != "" || subs[0].GroupAvatar != "" || subs[0].Official {
		t.Fatalf("非官机模式订阅群信息 = %+v", subs)
	}
}

// 群展示缓存写进 ui.json（不动 .lsp.db / 官方状态文件），且保存外观时不会被清掉。
func TestSubsListCachesGroupDirectoryInUIJSON(t *testing.T) {
	withConfigFile(t, "adapter:\n  mode: qqofficial\n")
	if err := config.GlobalConfig.ReadInConfig(); err != nil {
		t.Fatal(err)
	}
	c := prepareSubsTest(t)
	if _, err := c.sm.AddGroupConcern(1, int64(22625025), concern_type.Type("live")); err != nil {
		t.Fatal(err)
	}
	_ = listSubs(t)

	readFile := func() uiFile {
		t.Helper()
		data, err := os.ReadFile(uiSettingsPath())
		if err != nil {
			t.Fatalf("ui.json 未写出：%v", err)
		}
		var file uiFile
		if err := json.Unmarshal(data, &file); err != nil {
			t.Fatal(err)
		}
		return file
	}
	file := readFile()
	cached, ok := file.Groups["1"]
	if !ok || cached.OpenID != "OPENID-1" || cached.Name != "官方测试群" || cached.Avatar != "https://example.com/group-1.png" {
		t.Fatalf("ui.json 群展示缓存 = %+v", file.Groups)
	}

	// 保存外观设置不能把群缓存一起覆盖掉。
	s := &Server{}
	rec := httptest.NewRecorder()
	s.handleUISave(rec, httptest.NewRequest(http.MethodPost, "/api/v1/ui/save",
		strings.NewReader(`{"backgroundBlur":4,"backgroundOpacity":70,"backgroundMask":20,"backgroundPosition":"center"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("保存外观失败：%d %s", rec.Code, rec.Body.String())
	}
	file = readFile()
	if file.BackgroundBlur != 4 {
		t.Fatalf("外观设置未保存：%+v", file.UISettings)
	}
	cached, ok = file.Groups["1"]
	if !ok || cached.OpenID != "OPENID-1" || cached.Name != "官方测试群" {
		t.Fatalf("保存外观后群缓存丢失：%+v", file.Groups)
	}
}

// 同时订阅直播和动态时，.lsp.db 里是合并类型（live/news）。列表必须拆成两条，
// 否则 WebUI 的编辑会把「取消动态」当成新增直播，返回 already exists。
func TestSubsListSplitsCombinedTypes(t *testing.T) {
	withConfigFile(t, "adapter:\n  mode: qqofficial\n")
	if err := config.GlobalConfig.ReadInConfig(); err != nil {
		t.Fatal(err)
	}
	c := prepareSubsTest(t)
	if _, err := c.sm.AddGroupConcern(1, int64(22625025), concern_type.Type("live")); err != nil {
		t.Fatal(err)
	}
	if _, err := c.sm.AddGroupConcern(1, int64(22625025), concern_type.Type("news")); err != nil {
		t.Fatal(err)
	}

	subs := listSubs(t)
	if len(subs) != 2 {
		t.Fatalf("合并类型应拆成两条，实际 %+v", subs)
	}
	got := map[string]bool{subs[0].Type: true, subs[1].Type: true}
	if !got["live"] || !got["news"] {
		t.Fatalf("拆分后的类型 = %+v", subs)
	}

	// 单独删掉动态：直播订阅必须保留，且不再返回 already exists。
	rec := postRemoveSub(t, `{"site":"subsdisplaytest","id":22625025,"type":"news","groupCode":1}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("单独删除动态失败：%d %s", rec.Code, rec.Body.String())
	}
	subs = listSubs(t)
	if len(subs) != 1 || subs[0].Type != "live" {
		t.Fatalf("删除动态后剩余订阅 = %+v", subs)
	}
}

func TestSubsRemoveUsesInternalGroupCodeInQQOfficialMode(t *testing.T) {
	withConfigFile(t, "adapter:\n  mode: qqofficial\n")
	if err := config.GlobalConfig.ReadInConfig(); err != nil {
		t.Fatal(err)
	}
	c := prepareSubsTest(t)
	if _, err := c.sm.AddGroupConcern(1, int64(22625025), concern_type.Type("live")); err != nil {
		t.Fatal(err)
	}

	rec := postRemoveSub(t, `{"site":"subsdisplaytest","id":22625025,"type":"live","groupCode":1}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("删除订阅失败：%d %s", rec.Code, rec.Body.String())
	}
	if subs := listSubs(t); len(subs) != 0 {
		t.Fatalf("删除后仍有订阅：%+v", subs)
	}
}

// 群号是订阅的存储主键；客户端把数字序列化成字符串时也必须能删掉。
func TestSubsRemoveAcceptsStringGroupCode(t *testing.T) {
	withConfigFile(t, "")
	c := prepareSubsTest(t)
	if _, err := c.sm.AddGroupConcern(1, int64(22625025), concern_type.Type("live")); err != nil {
		t.Fatal(err)
	}

	rec := postRemoveSub(t, `{"site":"subsdisplaytest","id":22625025,"type":"live","groupCode":"1"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("字符串群号删除失败：%d %s", rec.Code, rec.Body.String())
	}
	if subs := listSubs(t); len(subs) != 0 {
		t.Fatalf("删除后仍有订阅：%+v", subs)
	}
}
