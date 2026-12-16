package admin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/cnxysoft/DDBOT-WSa/lsp/cfg"
	"github.com/sirupsen/logrus"
)

// WebUI 外观设置：背景图 / 字体颜色 / 背景位置。
//
// 这些是「展示层」配置，和机器人行为无关，单独放在配置文件同目录的 ui.json，
// 不写进 application.yaml，也不进日志。登录页也需要显示背景图，所以
// GET /api/v1/ui 允许匿名读取（只返回外观字段）；保存接口在本机匿名可用，
// 远端则必须带 admin.token。

type UISettings struct {
	BackgroundURL      string `json:"backgroundUrl"`
	BackgroundBlur     int    `json:"backgroundBlur"`
	BackgroundOpacity  int    `json:"backgroundOpacity"`
	BackgroundMask     int    `json:"backgroundMask"`
	BackgroundPosition string `json:"backgroundPosition"`
	FontCustom         bool   `json:"fontCustom"`
	FontColor          string `json:"fontColor"`
}

// UIGroupRecord 是「内部群号 -> 群聊 openid / 名称 / 头像」的 WebUI 展示缓存。
//
// 只用于面板展示：订阅本身仍然只按内部群号存放在 .lsp.db 里，**不把 openid
// 写进 .lsp.db，也不改它的结构**。QQ 官方状态文件同样保持原格式。
type UIGroupRecord struct {
	OpenID string `json:"openId,omitempty"`
	Name   string `json:"name,omitempty"`
	Avatar string `json:"avatar,omitempty"`
}

// uiFile 是 ui.json 的完整结构：外观设置 + 群展示缓存。
// 外观设置保持原有顶层字段，群缓存放在 groups 下，两者互不覆盖。
type uiFile struct {
	UISettings
	Groups map[string]UIGroupRecord `json:"groups,omitempty"`
}

func defaultUISettings() UISettings {
	return UISettings{
		BackgroundBlur:     0,
		BackgroundOpacity:  85,
		BackgroundMask:     35,
		BackgroundPosition: "center",
	}
}

// uiSettingsMu 串行化 ui.json 的读改写（外观保存与群缓存回写会并发）。
var uiSettingsMu sync.Mutex

// uiSettingsPath 与 application.yaml 同目录，避免配置在 ./config/ 时写到别处。
func uiSettingsPath() string {
	return filepath.Join(filepath.Dir(cfg.ConfigFilePath()), "ui.json")
}

var uiFontColorRe = regexp.MustCompile(`^#(?:[0-9a-fA-F]{3,4}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)

func validateUISettings(s UISettings) error {
	if s.BackgroundBlur < 0 || s.BackgroundBlur > 24 {
		return fmt.Errorf("背景模糊必须在 0-24 之间")
	}
	if s.BackgroundOpacity < 20 || s.BackgroundOpacity > 100 {
		return fmt.Errorf("背景不透明度必须在 20-100 之间")
	}
	if s.BackgroundMask < 0 || s.BackgroundMask > 80 {
		return fmt.Errorf("背景遮罩必须在 0-80 之间")
	}
	switch s.BackgroundPosition {
	case "", "center", "top", "bottom", "left", "right":
	default:
		return fmt.Errorf("不支持的背景位置 %q", s.BackgroundPosition)
	}
	if s.BackgroundURL != "" {
		if strings.HasPrefix(s.BackgroundURL, "data:image/") {
			// 本地图片压缩后是 data URL；限制大小，避免 ui.json 被写爆
			if len(s.BackgroundURL) > 6*1024*1024 {
				return fmt.Errorf("本地背景图片过大，请换一张小一点的图片")
			}
		} else {
			u, err := url.Parse(s.BackgroundURL)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return fmt.Errorf("背景图必须是 http(s) 图床直链")
			}
		}
	}
	if s.FontCustom && strings.TrimSpace(s.FontColor) == "" {
		return fmt.Errorf("启用了自定义字体颜色时必须填写颜色")
	}
	if s.FontColor != "" && !uiFontColorRe.MatchString(s.FontColor) {
		return fmt.Errorf("字体颜色必须是 #RRGGBB 格式")
	}
	return nil
}

func loadUIFile() (uiFile, error) {
	file := uiFile{UISettings: defaultUISettings()}
	data, err := os.ReadFile(uiSettingsPath())
	if err != nil {
		if os.IsNotExist(err) {
			return file, nil
		}
		return file, err
	}
	// 先填默认值再 Unmarshal：缺失字段保留默认，显式 0 / false 正常生效
	if err := json.Unmarshal(data, &file); err != nil {
		return uiFile{UISettings: defaultUISettings()}, err
	}
	if file.BackgroundPosition == "" {
		file.BackgroundPosition = "center"
	}
	return file, nil
}

func loadUISettings() (UISettings, error) {
	file, err := loadUIFile()
	return file.UISettings, err
}

func saveUIFile(file uiFile) error {
	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeFileAtomic(uiSettingsPath(), data, 0600)
}

// loadGroupDirectory 读取 ui.json 里的「内部群号 -> 群展示信息」缓存。
// 文件损坏时按空表处理：展示缓存丢了不影响订阅本身。
func loadGroupDirectory() map[string]UIGroupRecord {
	uiSettingsMu.Lock()
	defer uiSettingsMu.Unlock()
	file, err := loadUIFile()
	if err != nil {
		logrus.Warnf("读取 ui.json 里的群展示缓存失败，按空表处理: %v", err)
		return map[string]UIGroupRecord{}
	}
	if file.Groups == nil {
		return map[string]UIGroupRecord{}
	}
	return file.Groups
}

// rememberGroups 把本次解析到的群展示信息合并回 ui.json。
// 只有值真的变化时才写盘；失败只记日志，不影响订阅列表响应。
func rememberGroups(updates map[string]UIGroupRecord) {
	if len(updates) == 0 {
		return
	}
	uiSettingsMu.Lock()
	defer uiSettingsMu.Unlock()
	file, err := loadUIFile()
	if err != nil {
		logrus.Warnf("读取 ui.json 失败，跳过群展示缓存写入: %v", err)
		return
	}
	if file.Groups == nil {
		file.Groups = make(map[string]UIGroupRecord, len(updates))
	}
	changed := false
	for key, record := range updates {
		old, ok := file.Groups[key]
		if ok && old.OpenID == record.OpenID && old.Name == record.Name && old.Avatar == record.Avatar {
			continue
		}
		file.Groups[key] = record
		changed = true
	}
	if !changed {
		return
	}
	if err := saveUIFile(file); err != nil {
		logrus.Warnf("写入 ui.json 群展示缓存失败: %v", err)
	}
}

// handleUIGet GET /api/v1/ui —— 登录页也要读，允许匿名，只返回外观字段。
func (s *Server) handleUIGet(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "method not allowed"})
		return
	}
	uiSettingsMu.Lock()
	settings, err := loadUISettings()
	uiSettingsMu.Unlock()
	if err != nil {
		// 文件坏了不能让登录页白屏：回默认值，同时把原因写日志
		logrus.Warnf("读取 ui.json 失败，使用默认外观: %v", err)
		settings = defaultUISettings()
	}
	_ = json.NewEncoder(w).Encode(settings)
}

// handleUISave POST /api/v1/ui/save —— 写入 ui.json。
// 本机匿名可用（登录页也能改），远端必须带 admin.token（见 guardLocalOrAuth）。
func (s *Server) handleUISave(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "method not allowed"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<20)
	var settings UISettings
	if err := json.NewDecoder(r.Body).Decode(&settings); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid ui settings"})
		return
	}
	if settings.BackgroundOpacity == 0 {
		settings.BackgroundOpacity = 85
	}
	if settings.BackgroundPosition == "" {
		settings.BackgroundPosition = "center"
	}
	if err := validateUISettings(settings); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}
	// 只替换外观字段，保留 ui.json 里的群展示缓存（groups）。
	uiSettingsMu.Lock()
	file, loadErr := loadUIFile()
	if loadErr != nil {
		// 文件损坏时以本次提交为准；否则外观保存会一直失败。
		file = uiFile{}
	}
	file.UISettings = settings
	saveErr := saveUIFile(file)
	uiSettingsMu.Unlock()
	if saveErr != nil {
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "写入 ui.json 失败: " + saveErr.Error()})
		return
	}
	logrus.Infof("WebUI 外观设置已写入 %s", uiSettingsPath())
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "success"})
}
