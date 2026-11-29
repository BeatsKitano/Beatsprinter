package main

import (
	"archive/zip"
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"net"
	"net/http"

	"github.com/BeatsKitano/Beatsprinter/internal/bridge"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// 仅把显式列出的公开文件交给浏览器。桌面控制台、任务数据库和本机文件均不在静态路由中。
//
//go:embed examples/index.html examples/demo.js examples/integration/* sdk/client.js sdk/websocket.js sdk/client.d.ts sdk/print-task.js sdk/print-task.d.ts frontend/printer-status.d.ts internal/bridge/testpage.pdf frontend/icons.svg frontend/style.css frontend/icon.png frontend/theme.js frontend/printer-status.js
var demoFiles embed.FS

const demoAddress = "127.0.0.1:17862"

var demoAssets = map[string]string{
	"/index.html": "examples/index.html", "/demo.js": "examples/demo.js",
	"/printer-status.js": "frontend/printer-status.js",
	"/theme.js":          "frontend/theme.js", "/style.css": "frontend/style.css", "/icon.png": "frontend/icon.png",
	"/icons.svg": "frontend/icons.svg", "/client.js": "sdk/client.js", "/testpage.pdf": "internal/bridge/testpage.pdf",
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
func (d *Desktop) startDemo() {
	listener, err := net.Listen("tcp4", demoAddress)
	if err != nil {
		listener, err = net.Listen("tcp4", "127.0.0.1:0")
	}
	if err != nil {
		d.demoError = err.Error()
		return
	}
	host := listener.Addr().String()
	d.demoURL = "http://" + host + "/"
	d.demoServer = bridge.Serve(listener, demoHandler(host, bridge.Address))
}

// 网页地址取自本进程成功绑定的监听器，桌面调用方无需传入任意外部 URL。
func (d *Desktop) OpenWebDemo() error {
	if err := d.ready(); err != nil {
		return err
	}
	if d.demoServer == nil {
		return fmt.Errorf("网页测试服务未启动：%s", d.demoError)
	}
	return application.Get().Browser.OpenURL(d.demoURL)
}

// 通过操作系统浏览器下载本机内置文件，只打开助手生成的固定地址。
func (d *Desktop) OpenIntegrationKit() error {
	if d.demoServer == nil {
		return fmt.Errorf("网页测试服务未启动")
	}
	return application.Get().Browser.OpenURL(d.demoURL + "integration.zip")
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
