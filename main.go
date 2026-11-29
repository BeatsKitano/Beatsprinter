// Beatsprinter 将 Wails 窗口作为本地任务控制台。网页仅通过本机 HTTP 或 WebSocket提交文档。
package main

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/BeatsKitano/Beatsprinter/internal/bridge"
	"github.com/BeatsKitano/Beatsprinter/internal/printing"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

//go:embed frontend/*.js frontend/*.html frontend/*.css frontend/*.png frontend/icons.svg frontend/print-licenses.txt
var files embed.FS

// 专为 macOS 菜单栏绘制的透明矢量模板。AppKit 在普通、深色及选中状态下自动着色。
//
//go:embed build/darwin/menu-printer.svg
var menuPrinter []byte

//go:embed build/darwin/menu-printer-active.svg
var menuPrinterActive []byte

type Desktop struct {
	clearMu      sync.Mutex
	clearContext context.Context
	stopClear    context.CancelFunc
	api          *bridge.API
	store        *bridge.Store
	worker       *bridge.Worker
	renderer     printing.Renderer
	server       *http.Server
	startupError string
	recovery     queueRecovery
	demoMu       sync.Mutex
	demoServer   *http.Server
	demoListener net.Listener
	demoError    error
	exiting      bool
}
type Console struct {
	Address    string       `json:"address"`
	QueueError string       `json:"queueError,omitempty"`
	Jobs       []bridge.Job `json:"jobs"`
}

// 先独占回环端口，再恢复持久化任务。重复启动的实例不能参与同一队列调度。
func (d *Desktop) open() error {
	l, err := net.Listen("tcp4", bridge.Address)
	if err != nil {
		return fmt.Errorf("本地服务端口不可用：%w", err)
	}
	dir, err := os.UserConfigDir()
	if err == nil {
		dir = filepath.Join(dir, "Beatsprinter")
		err = os.MkdirAll(dir, 0700)
	}
	if err == nil {
		d.recovery.path = filepath.Join(dir, "queue.db")
		d.store, err = bridge.Open(d.recovery.path)
		if err != nil {
			d.recovery.inspect(err)
		}
	}
	if err != nil {
		l.Close()
		return err
	}
	// 队列独占锁已由本实例持有，此时才可回收上次异常退出留下的任务文件。
	if err := d.renderer.OpenSpool(dir); err != nil {
		d.store.Close()
		d.store = nil
		l.Close()
		return fmt.Errorf("无法打开打印临时目录：%w", err)
	}
	d.clearContext, d.stopClear = context.WithCancel(context.Background())
	d.worker = bridge.NewWorker(d.store, d.renderer.Prepare)
	d.api = bridge.NewAPI(d.store, d.worker, bridge.Address)
	d.api.LoadWebsiteRules(filepath.Join(dir, "website-rules.json"))
	d.server = bridge.Serve(l, d.api)
	return nil
}
func (d *Desktop) startup() {
	if err := d.open(); err != nil {
		d.startupError = err.Error()
	}
}
func (d *Desktop) shutdown() {
	d.demoMu.Lock()
	d.exiting = true
	_ = d.stopDemoLocked()
	d.demoMu.Unlock()
	if d.server != nil {
		// 结束跨系统清理后才关闭数据库，防止回执写入与关库交错。
		d.stopClear()
		d.clearMu.Lock()
		defer d.clearMu.Unlock()
		d.server.Close()
		d.api.CloseSockets()
		d.worker.Close()
		d.renderer.Close()
		d.store.Close()
	}
}
func (d *Desktop) ready() error {
	if d.store == nil {
		return fmt.Errorf("服务尚未就绪：%s", d.startupError)
	}
	return nil
}
func (d *Desktop) State() (Console, error) {
	s := Console{Address: bridge.Address}
	if err := d.ready(); err != nil {
		return s, err
	}
	if err := d.worker.Err(); err != nil {
		s.QueueError = err.Error()
	}
	jobs, err := d.store.Recent()
	if err != nil {
		s.QueueError = fmt.Sprintf("无法读取任务记录：%v", err)
	} else {
		s.Jobs = jobs
	}
	return s, nil
}

// Printers 与网页入口共用系统队列发现逻辑。只在打开窗口或手动刷新时调用，
// 任务状态的短周期轮询不会反复启动系统查询进程。
func (d *Desktop) Printers() ([]printing.Printer, error) {
	if err := d.ready(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return printing.Printers(ctx)
}

// PrinterStatuses 只在列表显示后异步调用，不参与接单、渲染或提交。
func (d *Desktop) PrinterStatuses() ([]printing.Printer, error) {
	if err := d.ready(); err != nil {
		return nil, err
	}
	return printing.PrinterStatuses(context.Background())
}

// PrintTestPage 在写入成功后唤醒调度器。返回的回执表示助手已经接单。
func (d *Desktop) PrintTestPage(printer, paper string, copies int) (bridge.Job, error) {
	if err := d.ready(); err != nil {
		return bridge.Job{}, err
	}
	if err := d.worker.Err(); err != nil {
		return bridge.Job{}, err
	}
	job, err := d.store.EnqueueTestPage(printer, paper, copies)
	if err == nil {
		d.worker.Wake()
	}
	return job, err
}

const consoleWindowName = "console"

// 托盘和重复启动都唤回同一个控制台，同时保留用户之前的窗口位置和最大化状态。
func showConsole() {
	window, ok := application.Get().Window.GetByName(consoleWindowName)
	if !ok {
		return // 首次启动尚未创建窗口，稍后会由正常启动流程显示。
	}
	if window.IsMinimised() {
		window.UnMinimise()
	}
	window.Show().Focus()
}

// 托盘菜单独立于主窗口，查看版本、打开窗口和退出是三个独立的操作。
func trayMenu(quit func()) *application.Menu {
	menu := application.NewMenu()
	// 版本取自安装包，查看菜单时无需打开控制台或联网。普通禁用项也兼容旧版 macOS。
	if version, err := buildVersion(); err == nil {
		menu.Add("Beatsprinter v" + version).SetEnabled(false)
		menu.AddSeparator()
	}
	menu.Add("打开 Beatsprinter").OnClick(func(*application.Context) { showConsole() })
	menu.AddSeparator()
	menu.Add("退出 Beatsprinter").OnClick(func(*application.Context) { quit() })
	return menu
}

// 关闭按钮只隐藏窗口。后台 HTTP 服务与任务队列由应用持有，明确退出时统一释放。
func setupTray(app *application.App, window *application.WebviewWindow, icon []byte) (func(bool), error) {
	window.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
		event.Cancel()
		window.Hide()
	})
	tray := app.SystemTray.New()
	idle := icon
	var active []byte
	setIcon := tray.SetIcon
	if runtime.GOOS == "darwin" {
		idle, active = menuPrinter, menuPrinterActive
		setIcon = tray.SetTemplateIcon
	} else {
		var err error
		active, err = badgedTrayIcon(icon)
		if err != nil {
			return nil, err
		}
	}
	setIcon(idle)
	tray.SetTooltip("Beatsprinter 打印助手")
	tray.SetMenu(trayMenu(app.Quit))
	// macOS 菜单栏单击展开菜单；Windows 左键直接打开，右键由 Wails 展开菜单。
	if runtime.GOOS == "windows" {
		tray.OnClick(showConsole)
	}
	// 初始图标、接单闪动和恢复共用同一种绘制方式，菜单栏随时可以切换外观。
	return func(activePhase bool) {
		if activePhase {
			setIcon(active)
		} else {
			setIcon(idle)
		}
	}, nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	assets, err := fs.Sub(files, "frontend")
	if err != nil {
		return err
	}
	desktop := &Desktop{}
	icon, err := files.ReadFile("frontend/icon.png")
	if err != nil {
		return err
	}
	activity := newTrayActivity()
	// macOS 的原生退出可在 Run 返回前结束进程，须在退出钩子内等待驱动回执。
	// defer 兼顾窗口创建失败等提前返回路径，共用同一清理动作。
	shutdown := sync.OnceFunc(func() {
		activity.stop()
		desktop.shutdown()
	})
	defer shutdown()
	app := application.New(application.Options{
		Name: "Beatsprinter", Icon: icon, OnShutdown: shutdown,
		Services: []application.Service{application.NewService(desktop)},
		Assets:   application.AssetOptions{Handler: application.BundledAssetFileServer(assets)},
		Windows:  application.WindowsOptions{DisableQuitOnLastWindowClosed: true},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID:               "io.github.beatskitano.beatsprinter",
			OnSecondInstanceLaunch: func(application.SecondInstanceData) { showConsole() },
		},
	})
	// 单实例锁由 Wails 在 New 中取得，第二次启动不会打开数据库、占用端口或创建托盘项。
	desktop.startup()
	window := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name: consoleWindowName, Title: "Beatsprinter", URL: "/", Width: 900, Height: 600, MinWidth: 400, MinHeight: 400,
	})
	setIcon, err := setupTray(app, window, icon)
	if err != nil {
		return err
	}
	if desktop.store != nil {
		// 原生托盘就绪后才绘制。隐藏窗口不会影响接单或托盘提示。
		notify := func(printers []string) {
			app.Event.Emit("job:received", map[string][]string{"printers": printers})
		}
		app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
			activity.start(desktop.store.Arrivals(), notify, setIcon)
		})
	}
	return app.Run()
}
