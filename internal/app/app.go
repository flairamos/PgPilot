// Package app 注册为 Wails Service 的应用层 API。
//
// 本包是前端唯一入口：所有方法经 Wails 绑定暴露给 TypeScript；
// 事件通过 app.Event.Emit 推送。除本包与 session/export 外，
// 各业务包不得相互 import（依赖方向：app → session → driver）。
package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/pgpilot/pgpilot/internal/connmgr"
	"github.com/pgpilot/pgpilot/internal/session"
	"github.com/pgpilot/pgpilot/internal/sqlfmt"
	"github.com/pgpilot/pgpilot/internal/sqlhistory"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// AppName 应用名。
const AppName = "PgPilot"

// App 应用层共享上下文。
type App struct {
	ConnMgr  *connmgr.Manager
	SessMgr  *session.Manager
	History  *sqlhistory.Store
	settings *Settings

	mu        sync.Mutex
	appRef    *application.App
	uploadSeq int

	// transientMu 保护本会话临时密码（未保存密码的连接，仅内存）。
	transientMu sync.RWMutex
	transientPw map[string]string
}

// New 创建应用层。
func New() (*App, error) {
	cm, err := connmgr.New()
	if err != nil {
		return nil, fmt.Errorf("初始化连接配置失败: %w", err)
	}
	sm := session.NewManager()
	hist, err := sqlhistory.Open()
	if err != nil {
		return nil, fmt.Errorf("初始化历史存储失败: %w", err)
	}
	a := &App{ConnMgr: cm, SessMgr: sm, History: hist, transientPw: map[string]string{}}
	sm.SetStatusReporter(a.reportConnStatus)
	a.settings = LoadSettings()
	return a, nil
}

// SetAppRef 注入 Wails 应用实例（事件与对话框需要）。
func (a *App) SetAppRef(app *application.App) {
	a.mu.Lock()
	a.appRef = app
	a.mu.Unlock()
}

func (a *App) appInstance() *application.App {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.appRef
}

// emit 向前端推送事件。
func (a *App) emit(name string, data any) {
	if app := a.appInstance(); app != nil {
		app.Event.Emit(name, data)
	}
}

// ConnStatusEvent 连接状态事件（事件名 conn:status）。
type ConnStatusEvent struct {
	ConnID   string `json:"connId"`
	Database string `json:"database"`
	Status   string `json:"status"` // connecting/open/closed/error
	Message  string `json:"message,omitempty"`
}

// reportConnStatus 桥接连接状态到前端事件。
func (a *App) reportConnStatus(key session.ConnKey, status, message string) {
	a.emit("conn:status", ConnStatusEvent{
		ConnID:   key.ConnID,
		Database: key.Database,
		Status:   status,
		Message:  message,
	})
}

// Shutdown 应用退出前的清理。
func (a *App) Shutdown() {
	a.SessMgr.Shutdown()
	_ = a.History.Close()
	a.transientMu.Lock()
	a.transientPw = map[string]string{}
	a.transientMu.Unlock()
}

// SetTransientPassword 记录本会话临时密码（未勾选保存时使用；不落盘）。
func (a *App) SetTransientPassword(connID, password string) {
	if connID == "" {
		return
	}
	a.transientMu.Lock()
	if password == "" {
		delete(a.transientPw, connID)
	} else {
		a.transientPw[connID] = password
	}
	a.transientMu.Unlock()
}

// ClearTransientPassword 清除临时密码。
func (a *App) ClearTransientPassword(connID string) { a.SetTransientPassword(connID, "") }

func (a *App) transientPassword(connID string) string {
	a.transientMu.RLock()
	defer a.transientMu.RUnlock()
	return a.transientPw[connID]
}

// ---------------------------------------------------------------------------
// 设置

// Settings 应用设置（持久化到 settings.json）。
type Settings struct {
	Theme              string `json:"theme"` // light/dark/system
	PageSize           int    `json:"pageSize"`
	MaxRows            int    `json:"maxRows"`
	FontFamily         string `json:"fontFamily"`
	FontSize           int    `json:"fontSize"`
	ShowSystemSchemas  bool   `json:"showSystemSchemas"`
	DangerConfirm      bool   `json:"dangerConfirm"`
	EditorWordWrap     bool   `json:"editorWordWrap"`
	CheckUpdateOnStart bool   `json:"checkUpdateOnStart"`
	// ExecScope Ctrl+Enter 默认执行范围：current（当前语句/选区）或 all（整个脚本）。
	ExecScope string `json:"execScope"`
}

// DefaultSettings 默认设置（F-A02）。
func DefaultSettings() *Settings {
	return &Settings{
		Theme:              "system",
		PageSize:           1000,
		MaxRows:            10000,
		FontFamily:         "Default",
		FontSize:           14,
		ShowSystemSchemas:  false,
		DangerConfirm:      true,
		EditorWordWrap:     false,
		CheckUpdateOnStart: true,
		ExecScope:          "current",
	}
}

func settingsPath() (string, error) {
	base := os.Getenv("PGPILOT_DATA_DIR")
	if base == "" {
		var err error
		base, err = os.UserConfigDir()
		if err != nil {
			return "", err
		}
	}
	return filepath.Join(base, AppName, "settings.json"), nil
}

// LoadSettings 读取设置（不存在/损坏时返回默认值）。
func LoadSettings() *Settings {
	s := DefaultSettings()
	path, err := settingsPath()
	if err != nil {
		return s
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return s
	}
	_ = json.Unmarshal(data, s)
	s.normalize()
	return s
}

func (s *Settings) normalize() {
	if s.PageSize <= 0 {
		s.PageSize = 1000
	}
	if s.MaxRows <= 0 {
		s.MaxRows = 10000
	}
	if s.FontSize <= 0 {
		s.FontSize = 14
	}
	switch s.Theme {
	case "light", "dark", "system":
	default:
		s.Theme = "system"
	}
	if s.ExecScope != "all" {
		s.ExecScope = "current"
	}
}

// SaveSettings 保存设置。
func (a *App) SaveSettings(s Settings) (*Settings, error) {
	s.normalize()
	path, err := settingsPath()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	data, err := json.MarshalIndent(&s, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return nil, err
	}
	a.mu.Lock()
	a.settings = &s
	a.mu.Unlock()
	return &s, nil
}

// GetSettings 返回当前设置。
func (a *App) GetSettings() *Settings {
	a.mu.Lock()
	defer a.mu.Unlock()
	cp := *a.settings
	return &cp
}

// ReportConnIssue 连接健康检查异常：推送事件（保持连接对象，允许前端重连）。
func (a *App) ReportConnIssue(key session.ConnKey, message string) {
	a.emit("conn:issue", ConnStatusEvent{
		ConnID:   key.ConnID,
		Database: key.Database,
		Status:   "degraded",
		Message:  message,
	})
}

// FormatSQL 格式化 SQL（F-E08）。
func (a *App) FormatSQL(sql string) string { return sqlfmt.Format(sql) }

// SaveDrafts 保存标签页草稿（F-E10）。
func (a *App) SaveDrafts(tabs []session.DraftTab) error { return session.SaveDrafts(tabs) }

// LoadDrafts 读取标签页草稿（F-E10）。
func (a *App) LoadDrafts() ([]session.DraftTab, error) { return session.LoadDrafts() }

// ServiceName 实现 Wails Service 接口（可选）。
func (a *App) ServiceName() string { return AppName }

// ServiceShutdown 实现 Wails Service 接口。
func (a *App) ServiceShutdown() { a.Shutdown() }
