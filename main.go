// PgPilot — 轻量级 PostgreSQL 客户端。
//
// 应用入口：注册服务、创建窗口、单实例保证、连接保活。
package main

import (
	"context"
	"embed"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"time"

	"github.com/pgpilot/pgpilot/internal/app"
	_ "github.com/pgpilot/pgpilot/internal/driver/postgres" // 注册 postgres 驱动
	"github.com/pgpilot/pgpilot/internal/singleinstance"
	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:embed all:frontend/dist
var assets embed.FS

// appIcon 同时作为 Wails 窗口图标（资源图标加载失败时的兜底）与关于框图标。
// Windows 任务栏/Alt+Tab 首选 exe 内嵌的 rsrc 图标，两者使用同一张源图。
//
//go:embed build/appicon.png
var appIcon []byte

func main() {
	// 崩溃兜底：双击启动无控制台时，把 panic 写入崩溃日志供诊断。
	defer func() {
		if r := recover(); r != nil {
			writeCrashLog(r)
			panic(r)
		}
	}()

	// 单实例：二次启动唤起已有窗口（F-A05）。
	if !singleinstance.Acquire() {
		log.Println("PgPilot 已在运行，已请求激活既有窗口")
		return
	}

	core, err := app.New()
	if err != nil {
		log.Fatalf("初始化失败: %v", err)
	}

	appInstance := application.New(application.Options{
		Name:        "PgPilot",
		Description: "轻量级 PostgreSQL 客户端",
		Icon:        appIcon,
		Services: []application.Service{
			application.NewService(core),
			application.NewService(app.NewConnectionService(core)),
			application.NewService(app.NewTreeService(core)),
			application.NewService(app.NewSessionService(core)),
			application.NewService(app.NewHistoryService(core)),
			application.NewService(app.NewExportService(core)),
			application.NewService(app.NewCSVService(core)),
			application.NewService(app.NewSchemaService(core)),
			application.NewService(app.NewPermissionService(core)),
			application.NewService(app.NewDialogService(core)),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
	})
	core.SetAppRef(appInstance)

	win := appInstance.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:     "PgPilot",
		Width:     1440,
		Height:    820, // 小于常见笔记本屏的逻辑可用高度，避免默认居中时标题栏溢出屏幕外
		MinWidth:  1024,
		MinHeight: 640,
		// 大屏体验：默认最大化启动（标题栏始终完整可见），
		// 还原尺寸用上面 1440x820 作为基准。
		StartState: application.WindowStateMaximised,
		Frameless:  true, // 无边框：标题栏按钮由应用内自绘（规避 DWM 按钮不渲染的兼容问题）
		Windows: application.WindowsWindow{
			DisableFramelessWindowDecorations: true,
		},
		BackgroundColour: application.NewRGB(24, 26, 32),
		URL:              "/",
		Mac: application.MacWindow{
			InvisibleTitleBarHeight: 50,
			Backdrop:                application.MacBackdropTranslucent,
			TitleBar:                application.MacTitleBarHiddenInset,
		},
	})

	// 单实例激活回调：唤起主窗口。
	singleinstance.SetActivateHandler(func() {
		win.Focus()
	})

	// 连接保活：周期性健康检查，异常时推送状态事件（断连提示不崩溃）。
	go func() {
		t := time.NewTicker(15 * time.Second)
		defer t.Stop()
		for range t.C {
			for _, mc := range core.SessMgr.ListConnections() {
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				err := mc.Conn.Ping(ctx)
				cancel()
				if err != nil {
					core.ReportConnIssue(mc.Key, err.Error())
				}
			}
		}
	}()

	if err := appInstance.Run(); err != nil {
		log.Fatal(err)
	}
	core.Shutdown()
}

// writeCrashLog 将 panic 写入 %APPDATA%/PgPilot/crash.log（GUI 启动无控制台时的诊断出口）。
func writeCrashLog(r any) {
	base, err := os.UserConfigDir()
	if err != nil {
		return
	}
	dir := filepath.Join(base, "PgPilot")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(dir, "crash.log"),
		os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "\n[%s] panic: %v\n%s\n",
		time.Now().Format("2006-01-02 15:04:05"), r, debug.Stack())
}
