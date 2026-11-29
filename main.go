// Beatsprinter 将 Wails 窗口作为本地任务控制台。网页仅通过受限的回环 HTTP 协议提交文档。
package main

import (
	"embed"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"

	"github.com/BeatsKitano/Beatsprinter/internal/bridge"
	"github.com/BeatsKitano/Beatsprinter/internal/printing"
	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:embed frontend/*.js frontend/*.html frontend/*.css frontend/*.png
var files embed.FS

type Desktop struct {
	store        *bridge.Store
	worker       *bridge.Worker
	renderer     printing.Renderer
	server       *http.Server
	startupError string
}
type Console struct {
	Address string       `json:"address"`
	Jobs    []bridge.Job `json:"jobs"`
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
		d.store, err = bridge.Open(filepath.Join(dir, "queue.db"))
	}
	if err != nil {
		l.Close()
		return err
	}
	d.worker = bridge.NewWorker(d.store, d.renderer.Prepare)
	d.server = bridge.Serve(l, bridge.NewAPI(d.store, d.worker, bridge.Address))
	return nil
}
func (d *Desktop) startup() {
	if err := d.open(); err != nil {
		d.startupError = err.Error()
	}
}
func (d *Desktop) shutdown() {
	if d.server != nil {
		d.server.Close()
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
	var err error
	s.Jobs, err = d.store.Recent()
	return s, err
}

func main() {
	assets, err := fs.Sub(files, "frontend")
	if err != nil {
		panic(err)
	}
	desktop := &Desktop{}
	desktop.startup()
	defer desktop.shutdown()
	icon, err := files.ReadFile("frontend/icon.png")
	if err != nil {
		panic(err)
	}
	app := application.New(application.Options{Name: "Beatsprinter", Icon: icon, Services: []application.Service{application.NewService(desktop)}, Assets: application.AssetOptions{Handler: application.BundledAssetFileServer(assets)}, Mac: application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true}})
	app.Window.NewWithOptions(application.WebviewWindowOptions{Title: "Beatsprinter", URL: "/", Width: 900, Height: 600, MinWidth: 400, MinHeight: 400})
	if err := app.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
}
