package printing

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"

	"github.com/chromedp/chromedp"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"sync"
)

const millimetresPerInch = 25.4
const maxImagePixels = 24_000_000

// Renderer 仅在 SVG/PNG 首次使用时启动系统 Chrome/Edge。常驻浏览器、每单独立标签页，
// 不携带用户浏览器资料。Wails 的系统 WebView 只负责控制台，PDF 输入无需浏览器。
type Renderer struct {
	spool   spoolStore
	mu      sync.Mutex
	browser context.Context
	stop    func()
}

func (r *Renderer) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stop != nil {
		r.stop()
		r.browser = nil
		r.stop = nil
	}
}

// Windows 的常规 Edge 安装目录不总在 PATH 中，其余平台由 chromedp 自行发现。
func browserPath() string {
	if runtime.GOOS == "windows" {
		for _, key := range []string{"ProgramFiles(x86)", "ProgramFiles", "LOCALAPPDATA"} {
			if root := os.Getenv(key); root != "" {
				for _, p := range []string{"Microsoft/Edge/Application/msedge.exe", "Google/Chrome/Application/chrome.exe"} {
					file := filepath.Join(root, filepath.FromSlash(p))
					if _, err := os.Stat(file); err == nil {
						return file
					}
				}
			}
		}
	}
	return ""
}
func (r *Renderer) tab(ctx context.Context) (context.Context, func(), error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.browser != nil && r.browser.Err() != nil {
		r.stop()
		r.browser = nil
	}
	if r.browser == nil {
		opts := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
		if file := browserPath(); file != "" {
			opts = append(opts, chromedp.ExecPath(file))
		}
		alloc, stopAlloc := chromedp.NewExecAllocator(context.Background(), opts...)
		root, stopRoot := chromedp.NewContext(alloc)
		abort := context.AfterFunc(ctx, stopRoot)
		_, err := chromedp.Run(root, chromedp.Navigate("about:blank"))
		abort()
		if err != nil {
			stopRoot()
			stopAlloc()
			return nil, nil, fmt.Errorf("无法启动系统 Chrome/Edge，请安装后重试：%w", err)
		}
		r.browser = root
		r.stop = func() { stopRoot(); stopAlloc() }
	}
	tab, closeTab := chromedp.NewContext(r.browser)
	stop := context.AfterFunc(ctx, closeTab)
	return tab, func() { stop(); closeTab() }, nil
}

// Document 构造可离线验收的定稿 PDF。以图片方式嵌入 SVG，防止文档脚本获得宿主页面权限。
// Chromium 将 SVG 文字和路径交给 PDF 渲染器；PNG 仍保持原来的像素精度。
func (r *Renderer) Document(ctx context.Context, opt Options, data []byte, stock Size) ([]byte, error) {
	if !stock.Valid() || !opt.Size.Valid() || opt.Copies < 1 || opt.Copies > MaxSheets {
		return nil, fmt.Errorf("文档尺寸或份数无效")
	}
	if opt.Type == "application/pdf" {
		// 原 PDF 可能比请求的内容边界更大。先裁到模板，再放入驱动画布，
		// 避免更大的输出纸张让模板外的内容重新出现。
		if stock != opt.Size {
			var err error
			data, err = composePDF(ctx, data, opt.Size, opt.Copies)
			if err != nil {
				return nil, err
			}
		}
		return composePDF(ctx, data, stock, opt.Copies)
	}
	if opt.Type != "image/svg+xml" && opt.Type != "image/png" {
		return nil, fmt.Errorf("不支持的文档格式")
	}
	if opt.Type == "image/png" {
		cfg, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil || int64(cfg.Width)*int64(cfg.Height) > maxImagePixels {
			return nil, fmt.Errorf("PNG 无效或解码尺寸过大")
		}
	}
	tab, closeTab, err := r.tab(ctx)
	if err != nil {
		return nil, err
	}
	defer closeTab()
	html := fmt.Sprintf(`<!doctype html><meta charset="utf-8"><meta http-equiv="Content-Security-Policy" content="default-src 'none';img-src data:;style-src 'unsafe-inline'"><style>@page{size:%fmm %fmm;margin:0}html,body{margin:0}img{position:absolute;top:0;left:0;width:%fmm;height:%fmm}main{position:absolute;top:0;left:0;width:%fmm;height:%fmm;overflow:hidden}</style><main><img src="data:%s;base64,%s"></main>`, stock.Width, stock.Height, opt.Width, opt.Height, stock.Width, stock.Height, opt.Type, base64.StdEncoding.EncodeToString(data))
	// 通过调试协议写入独立标签页，HTML 及大图不会进入命令行或 URL。
	tree, err := chromedp.Call(tab, page.GetFrameTree, cdp.Empty{})
	if err != nil {
		return nil, err
	}
	_, err = chromedp.Call(tab, page.SetDocumentContent, page.SetDocumentContentParams{FrameID: tree.FrameTree.Frame.ID, HTML: html})
	if err != nil {
		return nil, err
	}
	_, err = chromedp.Run(tab, chromedp.Evaluate[bool]("document.images[0].decode().then(()=>true)", chromedp.EvalAwaitPromise))
	if err != nil {
		return nil, fmt.Errorf("图像解码失败：%w", err)
	}
	return chromedp.Run(tab, chromedp.PrintToPDF(chromedp.PDFPreferCSSPageSize(), chromedp.PDFPrintBackground(), chromedp.PDFMargin(0)))
}
