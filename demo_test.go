package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BeatsKitano/Beatsprinter/internal/bridge"
	"github.com/BeatsKitano/Beatsprinter/internal/printing"
	"github.com/chromedp/chromedp"
	"github.com/pdfcpu/pdfcpu/pkg/api"
)

// 桌面启动失败时依然要显示版本、端口和原因。Demo 只公开白名单资源。
func TestSettingsAndDemoResources(t *testing.T) {
	d := Desktop{startupError: "端口被占用"}
	s, err := d.Settings()
	if err != nil || s.APIOnline || s.APIError != d.startupError || s.Version == "" || !strings.Contains(s.APIBase, bridge.Address) {
		t.Fatalf("设置未能展示服务故障或版本：%+v, %v", s, err)
	}
	h := demoHandler(demoAddress, bridge.Address)
	for path, status := range map[string]int{"/": 200, "/?transport=ws": 200, "/demo.js?x=1": 200, "/connection.json": 200, "/integration.zip": 200, "/demo.js": 200, "/client.js": 200, "/icons.svg": 200, "/theme.js": 200, "/printer-status.js": 200, "/style.css": 200, "/icon.png": 200, "/testpage.pdf": 200, "/wails.yaml": 404} {
		r := httptest.NewRequest("GET", "http://"+demoAddress+path, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Errorf("%s 返回 %d", path, w.Code)
		}
		r.Host = "external.example"
		w = httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Fatalf("接受了外部 Host：%s", path)
		}
	}
}

// 模拟浏览器打开动作，仍实际监听、请求并重绑 TCP 端口。
func TestWebDemoLifecycle(t *testing.T) {
	d := &Desktop{store: &bridge.Store{}}
	t.Cleanup(func() { _ = d.StopWebDemo() })
	settings := func() SettingsInfo {
		t.Helper()
		s, err := d.Settings()
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	if s := settings(); s.DemoURL != "" || s.DemoError != "" {
		t.Fatalf("首次读取设置启动了示例：%+v", s)
	}
	starts := 0
	listen := func() (net.Listener, error) {
		starts++
		return net.Listen("tcp4", "127.0.0.1:0")
	}
	const clicks = 8
	opened := make(chan string, clicks)
	var group sync.WaitGroup
	for range clicks {
		group.Go(func() {
			if err := d.openWebDemo(listen, func(url string) error { opened <- url; return nil }); err != nil {
				t.Error(err)
			}
			if _, err := d.Settings(); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	close(opened)
	url := settings().DemoURL
	if starts != 1 || url == "" || len(opened) != clicks {
		t.Fatalf("并发打开次数 %d，地址 %q，浏览器调用 %d", starts, url, len(opened))
	}
	for got := range opened {
		if got != url {
			t.Fatalf("设置显示 %s，浏览器收到 %s", url, got)
		}
	}
	resp, err := http.Get(url + "connection.json")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("网页测试服务返回 %s", resp.Status)
	}
	for range 2 {
		if err := d.StopWebDemo(); err != nil {
			t.Fatal(err)
		}
	}
	if s := settings(); s.DemoURL != "" || s.DemoError != "" {
		t.Fatalf("停止后仍显示示例运行中：%+v", s)
	}
	address := strings.TrimSuffix(strings.TrimPrefix(url, "http://"), "/")
	// 新启动的 Serve 协程可能还没运行就收到停止指令。每次均须立即重绑成功。
	for range 20 {
		if err := d.openWebDemo(func() (net.Listener, error) {
			return net.Listen("tcp4", address)
		}, func(string) error { return nil }); err != nil {
			t.Fatal(err)
		}
		if err := d.StopWebDemo(); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.openWebDemo(func() (net.Listener, error) {
		return net.Listen("tcp4", address)
	}, func(string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	d.shutdown()
	if err := d.openWebDemo(listen, func(string) error { return nil }); err == nil {
		t.Fatal("退出后仍允许启动示例")
	}
	l, err := net.Listen("tcp4", address)
	if err != nil {
		t.Fatal("退出后端口未释放：", err)
	}
	l.Close()
}

// 已有开发服务器占用首选端口时，浏览器只能打开助手另行绑定的回环地址。
func TestWebDemoOccupiedPort(t *testing.T) {
	occupied, err := net.Listen("tcp4", demoAddress)
	if err == nil {
		defer occupied.Close()
	}
	listener, err := listenDemo()
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	addr := listener.Addr().(*net.TCPAddr)
	if !addr.IP.IsLoopback() || addr.String() == demoAddress {
		t.Fatalf("备用地址异常：%s", addr)
	}
}

func TestWebDemoRetry(t *testing.T) {
	d := &Desktop{store: &bridge.Store{}}
	t.Cleanup(func() { _ = d.StopWebDemo() })
	failed := errors.New("模拟失败")
	open := func(string) error { return nil }
	listen := func() (net.Listener, error) { return net.Listen("tcp4", "127.0.0.1:0") }
	checkFailure := func(err error) {
		t.Helper()
		if !errors.Is(err, failed) {
			t.Fatalf("启动失败未返回原因：%v", err)
		}
		if s, err := d.Settings(); err != nil || s.DemoURL != "" || !strings.Contains(s.DemoError, failed.Error()) {
			t.Fatalf("启动失败后的状态错误：%+v, %v", s, err)
		}
	}
	checkFailure(d.openWebDemo(func() (net.Listener, error) { return nil, failed }, open))
	checkFailure(d.openWebDemo(listen, func(string) error { return failed }))
	if err := d.openWebDemo(listen, open); err != nil {
		t.Fatal(err)
	}
	if s, err := d.Settings(); err != nil || s.DemoURL == "" || s.DemoError != "" {
		t.Fatalf("重试后未恢复：%+v, %v", s, err)
	}
}

// 下载的目录可独立部署。逐个比对资源，防止示例遗漏选择器模块或带入桌面私有文件。
func TestIntegrationArchive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Beatsprinter-web.zip")
	if err := saveIntegrationKit(path); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	files, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if len(files.File) != len(demoAssets)+1 {
		t.Fatalf("示例文件数异常：%d", len(files.File))
	}
	for route, source := range demoAssets {
		want, err := demoFiles.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		got, err := files.Open(strings.TrimPrefix(route, "/"))
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(got)
		got.Close()
		if err != nil || !bytes.Equal(want, content) {
			t.Fatalf("归档内容不一致：%s", route)
		}
	}
	config, err := files.Open("connection.json")
	if err != nil {
		t.Fatal(err)
	}
	defer config.Close()
	content, err := io.ReadAll(config)
	if err != nil || !strings.Contains(string(content), "http://"+bridge.Address) {
		t.Fatal("归档的本机服务地址错误")
	}
}

// 设置里的每种语言都读取发布包的完整源文件，未知种类不应读取本机路径。
func TestIntegrationExamples(t *testing.T) {
	desktop := Desktop{}
	for kind, marker := range map[string]string{"ts": "HTMLFormElement", "react": "useEffect", "vue": "onUnmounted", "js": "task.start("} {
		source, err := desktop.IntegrationExample(kind)
		if err != nil || !strings.Contains(source, marker) {
			t.Fatalf("%s 示例不可用：%v", kind, err)
		}
	}
	if _, err := desktop.IntegrationExample("other"); err == nil {
		t.Fatal("接受了未注册的示例")
	}
}

// 真实 Chrome 打开嵌入页面，通过 SDK 跨域提交 PDF、SVG，再点击按钮查询同一回执。
// 用确定的设备发现结果和驱动提交桩，保留真实通信、页面渲染和持久化，无需安装打印机。
func TestBrowserDemoRoundTrip(t *testing.T) {
	if os.Getenv("BEATSPRINTER_DEMO_TEST") != "1" {
		t.Skip("设置 BEATSPRINTER_DEMO_TEST=1 运行浏览器集成测试")
	}
	store, err := bridge.Open(filepath.Join(t.TempDir(), "queue.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	var renderer printing.Renderer
	defer renderer.Close()
	type submission struct {
		format        string
		pages, copies int
		size          printing.Size
	}
	submitted := make(chan submission, 2)
	worker := bridge.NewWorker(store, func(ctx context.Context, opt printing.Options, data []byte) (*printing.Prepared, error) {
		// 同时验证收到的原始样张和协议参数，避免错误的样张被后续页面合成掩盖。
		switch opt.Type {
		case "application/pdf":
			dims, err := api.PageDims(ctx, bytes.NewReader(data), nil)
			if err != nil || len(dims) != 1 || math.Abs(dims[0].Width*25.4/72-opt.Width) > 0.01 || math.Abs(dims[0].Height*25.4/72-opt.Height) > 0.01 {
				t.Errorf("PDF 样张页框与请求不一致：%v，%v，%v", dims, opt.Size, err)
			}
		case "image/svg+xml":
			var root struct {
				Width   string `xml:"width,attr"`
				Height  string `xml:"height,attr"`
				ViewBox string `xml:"viewBox,attr"`
			}
			if err := xml.Unmarshal(data, &root); err != nil || root.Width != fmt.Sprintf("%gmm", opt.Width) || root.Height != fmt.Sprintf("%gmm", opt.Height) || root.ViewBox != fmt.Sprintf("0 0 %g %g", opt.Width, opt.Height) {
				t.Errorf("SVG 样张画布与请求不一致：%+v，%v，%v", root, opt.Size, err)
			}
		}
		pdf, err := renderer.Document(ctx, opt, data, opt.Size)
		if err != nil {
			return nil, err
		}
		pages, err := api.PageCount(ctx, bytes.NewReader(pdf), nil)
		if err != nil {
			return nil, err
		}
		return &printing.Prepared{Close: func() {}, Submit: func(context.Context) (string, error) {
			submitted <- submission{opt.Type, pages, opt.Copies, opt.Size}
			return "本地验证队列", nil
		}}, nil
	})
	defer worker.Close()
	apiServer := httptest.NewUnstartedServer(nil)
	apiHost := apiServer.Listener.Addr().String()
	discover := func(context.Context) ([]printing.Printer, error) {
		return []printing.Printer{{ID: "test-queue", Name: "自动化打印机", Status: "online", StatusLabel: "在线"}}, nil
	}
	handler := bridge.NewAPIWithDiscovery(store, worker, apiHost, discover, discover)
	defer handler.CloseSockets()
	apiServer.Config.Handler = handler
	apiServer.Start()
	defer apiServer.Close()
	web := httptest.NewUnstartedServer(nil)
	web.Config.Handler = demoHandler(web.Listener.Addr().String(), apiHost)
	web.Start()
	defer web.Close()
	browser, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, stop := context.WithTimeout(browser, 45*time.Second)
	defer stop()
	if _, err := chromedp.Run(ctx, chromedp.Navigate(web.URL+"/index.html?transport=http")); err != nil {
		t.Fatal(err)
	}
	if _, err := chromedp.Run(ctx, chromedp.WaitReady("#print:not([disabled])")); err != nil {
		t.Fatal("页面没有列出模拟打印机：", err)
	}
	// 显式 index.html 入口规范化后必须保留选中的通信方式。
	if mode, err := chromedp.Run(ctx, chromedp.Evaluate[string]("document.querySelector('#transport').value")); err != nil || mode != "http" {
		t.Fatalf("入口丢失通信方式：%q, %v", mode, err)
	}
	// 先连续输入无效张数，再提交有效任务。若非法值泄漏到后端，首个回执就会错位。
	for _, value := range []string{"", "0", "-1", "1.5", "101"} {
		rejected, err := chromedp.Run(ctx, chromedp.Evaluate[bool](fmt.Sprintf(
			`(() => { const input = document.querySelector('#copies'); input.value = %q; document.querySelector('#print').click(); return !input.validity.valid; })()`, value)))
		if err != nil || !rejected {
			t.Fatalf("网页接受了无效张数 %q：%v", value, err)
		}
	}
	for _, tc := range []struct {
		transport, selection, format string
		copies                       int
		width, height                float64
	}{
		{"auto", "pdf", "application/pdf", 1, 60, 40},
		{"http", "pdf", "application/pdf", 3, 80, 100},
		{"ws", "pdf", "application/pdf", 2, 40, 30},
		{"ws", "svg", "image/svg+xml", 100, 60, 40},
		{"http", "svg", "image/svg+xml", 1, 40, 30},
		{"ws", "svg", "image/svg+xml", 1, 80, 100},
	} {
		if _, err := chromedp.Run(ctx, chromedp.Navigate(web.URL+"/?transport="+tc.transport)); err != nil {
			t.Fatal(err)
		}
		if _, err := chromedp.Run(ctx, chromedp.WaitReady("#print:not([disabled])")); err != nil {
			t.Fatal(err)
		}
		_, err := chromedp.Run(ctx, chromedp.Evaluate[bool](fmt.Sprintf(
			`document.querySelector('#copies').value = %d; document.querySelector('#format').value = %q; document.querySelector('#paper').value = '%gx%g'; document.querySelector('#print').click(); true`, tc.copies, tc.selection, tc.width, tc.height)))
		if err != nil {
			t.Fatal(err)
		}
		select {
		case result := <-submitted:
			if result != (submission{tc.format, 1, tc.copies, printing.Size{Width: tc.width, Height: tc.height}}) {
				t.Fatalf("异常提交：%+v", result)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		// 工作线程持久化完成后，通过示例自己的查询按钮获取回执。
		for {
			status, err := chromedp.Run(ctx, chromedp.Evaluate[string]("document.querySelector('#lookup').click(); document.querySelector('#status').textContent"))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(status, "已提交到系统打印服务") {
				break
			}
			time.Sleep(40 * time.Millisecond)
		}
	}
	// 让助手正常接单，再从浏览器丢弃首次 PUT 回执。连点和同号重试都只应产生一笔驱动提交。
	if err := chromedp.Do(ctx, chromedp.Navigate(web.URL+"/?transport=http"), chromedp.WaitReady("#print:not([disabled])")); err != nil {
		t.Fatal(err)
	}
	err = chromedp.Do(ctx, chromedp.Evaluate[chromedp.Void](`(() => {
		const send = window.fetch;
		window.testPuts = 0;
		window.fetch = async (...args) => {
			const response = await send(...args);
			if (args[1]?.method === 'PUT' && ++window.testPuts === 1) throw new Error('模拟回执丢失');
			return response;
		};
		const print = document.querySelector('#print');
		print.click(); print.click();
		return {};
	})()`), chromedp.WaitReady("#retry:not([disabled])"))
	if err != nil {
		t.Fatal(err)
	}
	lostID, err := chromedp.Run(ctx, chromedp.Evaluate[string](`sessionStorage.getItem('job')`))
	if err != nil || lostID == "" {
		t.Fatalf("未保存丢失回执的任务号：%q，%v", lostID, err)
	}
	// 回执中断后再次点击主按钮，取消“新建任务”应保持当前编号及原始请求。
	if ok, err := chromedp.Run(ctx, chromedp.Evaluate[bool](fmt.Sprintf(`(() => {
		let asked = false;
		window.confirm = () => { asked = true; return false; };
		document.querySelector('#print').click();
		return asked && sessionStorage.getItem('job') === %q;
	})()`, lostID))); err != nil || !ok {
		t.Fatalf("未核对的任务可被普通连点覆盖：%v", err)
	}
	if err := chromedp.Do(ctx, chromedp.Click("#retry"), chromedp.WaitReady("#lookup:not([disabled])")); err != nil {
		t.Fatal(err)
	}
	if ok, err := chromedp.Run(ctx, chromedp.Evaluate[bool](fmt.Sprintf(`window.testPuts === 1 && document.querySelector('#status').textContent.startsWith(%q) && document.querySelector('#retry').disabled`, lostID))); err != nil || !ok {
		t.Fatalf("同号查询错误或已接单任务再次提交：%v", err)
	}
	select {
	case <-submitted:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	// 刷新后自动查原编号，原文档已释放，不能直接重发。
	if err := chromedp.Do(ctx, chromedp.Reload(), chromedp.WaitReady("#print:not([disabled])")); err != nil {
		t.Fatal(err)
	}
	if ok, err := chromedp.Run(ctx, chromedp.Evaluate[bool](fmt.Sprintf(`document.querySelector('#status').textContent.startsWith(%q) && document.querySelector('#retry').disabled && document.querySelector('#print-label').textContent === '新建任务并打印'`, lostID))); err != nil || !ok {
		t.Fatalf("刷新后未恢复原编号或仍可重发：%v", err)
	}
	select {
	case extra := <-submitted:
		t.Fatalf("原任务被重复交给驱动：%+v", extra)
	default:
	}

}
