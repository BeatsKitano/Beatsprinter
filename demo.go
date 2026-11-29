package main

import (
	"archive/zip"
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"

	"github.com/BeatsKitano/Beatsprinter/internal/bridge"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// 仅把显式列出的公开文件交给浏览器。桌面控制台、任务数据库和本机文件均不在静态路由中。
//
//go:embed examples/index.html examples/demo.js internal/bridge/samples/*.pdf examples/integration/* sdk/client.js sdk/websocket.js sdk/client.d.ts sdk/print-task.js sdk/print-task.d.ts frontend/printer-status.d.ts internal/bridge/testpage.pdf frontend/icons.svg frontend/style.css frontend/icon.png frontend/theme.js frontend/printer-status.js
var demoFiles embed.FS

const demoAddress = "127.0.0.1:17862"

var demoAssets = map[string]string{
	"/index.html": "examples/index.html", "/demo.js": "examples/demo.js",
	"/printer-status.js": "frontend/printer-status.js",
	"/theme.js":          "frontend/theme.js", "/style.css": "frontend/style.css", "/icon.png": "frontend/icon.png",
	"/icons.svg": "frontend/icons.svg", "/client.js": "sdk/client.js", "/testpage.pdf": "internal/bridge/testpage.pdf",
	"/samples/100x80.pdf": "internal/bridge/samples/100x80.pdf", "/samples/40x30.pdf": "internal/bridge/samples/40x30.pdf",
	"/websocket.js":  "sdk/websocket.js",
	"/print-task.js": "sdk/print-task.js", "/print-task.d.ts": "sdk/print-task.d.ts",
	"/client.d.ts": "sdk/client.d.ts", "/printer-status.d.ts": "frontend/printer-status.d.ts",
	"/integration/print-form.ts":  "examples/integration/print-form.ts",
	"/integration/ReactPrint.tsx": "examples/integration/ReactPrint.tsx",
	"/integration/VuePrint.vue":   "examples/integration/VuePrint.vue",
}

// 下载包复用网页测试的真实文件。配置指向浏览器所在电脑的助手，放在网站子目录也可运行。
func integrationArchive(apiAddress string) ([]byte, error) {
	var buffer bytes.Buffer
	archive := zip.NewWriter(&buffer)
	for route, file := range demoAssets {
		data, err := demoFiles.ReadFile(file)
		if err != nil {
			return nil, err
		}
		entry, err := archive.Create(route[1:])
		if err != nil {
			return nil, err
		}
		if _, err := entry.Write(data); err != nil {
			return nil, err
		}
	}
	entry, err := archive.Create("connection.json")
	if err != nil {
		return nil, err
	}
	if err = json.NewEncoder(entry).Encode(map[string]string{"endpoint": "http://" + apiAddress}); err != nil {
		return nil, err
	}
	if err = archive.Close(); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

func demoHandler(host, apiAddress string) http.Handler {
	mux := http.NewServeMux()
	// 页面和 API 分属两个来源。配置由运行中的助手给出，SDK 无需猜测端口。
	mux.HandleFunc("GET /connection.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"endpoint": "http://" + apiAddress})
	})
	mux.HandleFunc("GET /integration.zip", func(w http.ResponseWriter, r *http.Request) {
		data, err := integrationArchive(apiAddress)
		if err != nil {
			http.Error(w, "无法生成集成示例", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", `attachment; filename="Beatsprinter-web.zip"`)
		w.Write(data)
	})
	for route, file := range demoAssets {
		serveAsset := func(w http.ResponseWriter, r *http.Request) {
			http.ServeFileFS(w, r, demoFiles, file)
		}
		mux.HandleFunc("GET "+route, serveAsset)
		if route == "/index.html" {
			// 显式入口由标准处理器重定向到同目录并保留查询串；根路由只匹配首页。
			mux.HandleFunc("GET /{$}", serveAsset)
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host {
			http.Error(w, "只允许本机地址", http.StatusForbidden)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; connect-src 'self' http://"+apiAddress+" ws://"+apiAddress+"; frame-ancestors 'none'; object-src 'none'; base-uri 'none'")
		mux.ServeHTTP(w, r)
	})
}

// 开发者可能已经运行了独立示例。此时由系统分配一个空闲回环端口，由设置页显示实际地址。
func listenDemo() (net.Listener, error) {
	listener, err := net.Listen("tcp4", demoAddress)
	if err != nil {
		return net.Listen("tcp4", "127.0.0.1:0")
	}
	return listener, nil
}

// 仅桌面按钮启动或再次打开示例。浏览器只接收本进程实际绑定的回环地址。
func (d *Desktop) OpenWebDemo() error {
	return d.openWebDemo(listenDemo, func(url string) error {
		return application.Get().Browser.OpenURL(url)
	})
}

func (d *Desktop) openWebDemo(listen func() (net.Listener, error), openURL func(string) error) error {
	d.demoMu.Lock()
	defer d.demoMu.Unlock()
	if d.exiting {
		return errors.New("打印助手正在退出")
	}
	if err := d.ready(); err != nil {
		return err
	}
	starting := d.demoListener == nil
	if starting {
		listener, err := listen()
		if err != nil {
			d.demoError = fmt.Errorf("无法启动网页测试服务：%w", err)
			return d.demoError
		}
		d.demoListener = listener
		d.demoServer = bridge.Serve(listener, demoHandler(listener.Addr().String(), bridge.Address))
	}
	if err := openURL("http://" + d.demoListener.Addr().String() + "/"); err != nil {
		// 首次打开失败时归还新端口；已有示例可能正被其他浏览器页面使用。
		if starting {
			err = errors.Join(err, d.stopDemoLocked())
		}
		d.demoError = fmt.Errorf("无法打开系统浏览器：%w", err)
		return d.demoError
	}
	d.demoError = nil
	return nil
}

func (d *Desktop) StopWebDemo() error {
	d.demoMu.Lock()
	defer d.demoMu.Unlock()
	return d.stopDemoLocked()
}

func (d *Desktop) stopDemoLocked() error {
	d.demoError = nil
	if d.demoListener == nil {
		return nil
	}
	err := d.demoServer.Close()
	// Serve 可能尚未登记监听器，显式关闭可保证停止返回时端口已经释放。
	if closeErr := d.demoListener.Close(); !errors.Is(closeErr, net.ErrClosed) {
		err = errors.Join(err, closeErr)
	}
	d.demoServer, d.demoListener = nil, nil
	return err
}

// 桌面直接从内置资源保存下载包，无需打开网页测试端口。
func (d *Desktop) OpenIntegrationKit() error {
	app := application.Get()
	dialog := app.Dialog.SaveFile().SetFilename("Beatsprinter-web.zip").AddFilter("ZIP 压缩文件", "*.zip")
	if window, ok := app.Window.GetByName(consoleWindowName); ok {
		dialog.AttachToWindow(window)
	}
	path, err := dialog.PromptForSingleSelection()
	// Windows 对话框通过 Wails 内部错误表示取消，macOS 返回空路径。
	if err != nil && err.Error() == "cancelled by user" {
		return nil
	}
	if err != nil || path == "" {
		return err
	}
	return saveIntegrationKit(path)
}

func saveIntegrationKit(path string) error {
	data, err := integrationArchive(bridge.Address)
	if err != nil {
		return err
	}
	// 选择覆盖已有文件时，完整写入临时文件后才替换原件。
	file, err := os.CreateTemp(filepath.Dir(path), ".Beatsprinter-web-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

// 设置页只接受四个公开示例的名称，代码作为文本显示，与下载包使用相同的源文件。
func (d *Desktop) IntegrationExample(kind string) (string, error) {
	files := map[string]string{"ts": "/integration/print-form.ts", "react": "/integration/ReactPrint.tsx", "vue": "/integration/VuePrint.vue", "js": "/demo.js"}
	route, ok := files[kind]
	if !ok {
		return "", fmt.Errorf("找不到此接入方式")
	}
	source, err := demoFiles.ReadFile(demoAssets[route])
	return string(source), err
}
