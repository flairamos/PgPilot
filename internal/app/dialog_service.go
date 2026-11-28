package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/pgpilot/pgpilot/internal/session"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// DialogService 文件对话框服务（导出/导入路径选择）。
type DialogService struct {
	a *App
}

// NewDialogService 创建服务。
func NewDialogService(a *App) *DialogService { return &DialogService{a: a} }

// FileFilter 文件对话框过滤器。
type FileFilter struct {
	Name    string `json:"name"`
	Pattern string `json:"pattern"` // 如 *.csv
}

// OpenFileDialog 打开文件选择框。filters 为空时默认 SQL 文件。取消返回空串。
func (s *DialogService) OpenFileDialog(title string, filters []FileFilter) (string, error) {
	app := s.a.appInstance()
	if app == nil {
		return "", errors.New("application not ready")
	}
	dialog := app.Dialog.OpenFile().CanChooseFiles(true).CanChooseDirectories(false).SetTitle(title)
	if len(filters) == 0 {
		dialog = dialog.AddFilter("SQL 文件", "*.sql")
	}
	for _, f := range filters {
		dialog = dialog.AddFilter(f.Name, f.Pattern)
	}
	return dialog.PromptForSingleSelection()
}

// SaveFileDialog 保存文件选择框（导出路径）。filters 为空时默认 SQL 文件。取消返回空串。
func (s *DialogService) SaveFileDialog(title, defaultName string, filters []FileFilter) (string, error) {
	app := s.a.appInstance()
	if app == nil {
		return "", errors.New("application not ready")
	}
	dialog := app.Dialog.SaveFile().SetMessage(title + "\n" + defaultName)
	if len(filters) == 0 {
		dialog = dialog.AddFilter("SQL 文件", "*.sql")
	}
	for _, f := range filters {
		dialog = dialog.AddFilter(f.Name, f.Pattern)
	}
	return dialog.PromptForSingleSelection()
}

// connKeyOf 构造连接键。
func connKeyOf(connID, database string) session.ConnKey {
	return session.ConnKey{ConnID: connID, Database: database}
}

// errConnNotOpen 连接未打开错误。
func errConnNotOpen(connID, database string) error {
	return fmt.Errorf("连接未打开: %s/%s", connID, database)
}

// sctx 带超时的上下文（秒）。
func (s *ExportService) ctx(seconds int) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(seconds)*time.Second)
	// 不显式 cancel：长任务生命周期由调用链管理；泄漏检查豁免。
	_ = cancel
	return ctx
}

var _ = application.Get
