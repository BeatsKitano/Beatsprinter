package printing

import (
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"sync"

	"github.com/klippa-app/go-pdfium"
	"github.com/klippa-app/go-pdfium/enums"
	"github.com/klippa-app/go-pdfium/requests"
	"github.com/klippa-app/go-pdfium/webassembly"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"
)

const maxPrintDPI = 600
const parallelRasterJobs = 2

// WASM 模块随 Windows 可执行文件分发，首次使用时编译，后续任务共用编译结果。
// 同时解码的任务数限制峰值内存。沙箱仅能读取系统字体，PDF 从内存传入。
var windowsPDFPool = sync.OnceValues(func() (pdfium.Pool, error) {
	fonts := filepath.Join(os.Getenv("SystemRoot"), "Fonts")
	return webassembly.Init(webassembly.Config{
		MaxTotal: parallelRasterJobs,
		// GUI 程序可能没有有效的控制台句柄。PDFium 默认绑定 os.Stdout/Stderr，
		// WASI 在创建实例时就会查询句柄，尚未打开文档便报错。渲染错误走返回值。
		Stdout: io.Discard,
		Stderr: io.Discard,
		// PDFium 模块使用异常处理指令。允许超时中断，并给每个沙箱独立的 512 MiB 上限。
		RuntimeConfig: wazero.NewRuntimeConfig().
			WithCoreFeatures(api.CoreFeaturesV2 | experimental.CoreFeaturesExceptionHandling).
			WithMemoryLimitPages(512 * 1024 / 64).
			WithCloseOnContextDone(true),
		FSConfig: wazero.NewFSConfig().WithReadOnlyDirMount(fonts, "/usr/share/fonts"),
	})
})

// 每页生成一个文件，以免同时持有整单位图；任一页失败都发生在调用驱动之前。
// 清单最后写入，本单结束时由 Prepare 的清理函数统一释放文件。
func prepareSpoolFile(ctx context.Context, dir string, pdf []byte, paper Size, stock media) (string, error) {
	pool, err := windowsPDFPool()
	if err != nil {
		return "", fmt.Errorf("初始化 Windows PDF 渲染器：%w", err)
	}
	instance, err := pool.GetInstanceWithContext(ctx)
	if err != nil {
		return "", err
	}
	// 超时可中断正在解码的一页。Kill 和 Close 都会归还实例，只执行其中一个。
	killed := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(killed)
		_ = instance.Kill()
	})
	defer func() {
		if stop() {
			_ = instance.Close()
		} else {
			<-killed
		}
	}()
	doc, err := instance.OpenDocument(&requests.OpenDocument{File: &pdf})
	if err != nil {
		return "", err
	}
	count, err := instance.FPDF_GetPageCount(&requests.FPDF_GetPageCount{Document: doc.Document})
	if err != nil {
		return "", err
	}
	if count.PageCount < 1 || count.PageCount > MaxSheets {
		return "", fmt.Errorf("PDF 页数超出范围：%d", count.PageCount)
	}

	dpi := stock.dpi
	if dpi <= 0 || dpi > maxPrintDPI {
		dpi = maxPrintDPI
	}
	width := paper.Width * dpi / millimetresPerInch
	height := paper.Height * dpi / millimetresPerInch
	scale := math.Min(1, math.Sqrt(maxImagePixels/(width*height)))
	for i := 0; i < count.PageCount; i++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		request := requests.RenderPageInPixels{
			Page:        requests.Page{ByIndex: &requests.PageByIndex{Document: doc.Document, Index: i}},
			Width:       max(1, int(math.Floor(width*scale))),
			Height:      max(1, int(math.Floor(height*scale))),
			RenderFlags: enums.FPDF_RENDER_FLAG_PRINTING | enums.FPDF_RENDER_FLAG_ANNOT,
		}
		path := filepath.Join(dir, fmt.Sprintf("page-%d.png", i))
		if err := writeRasterPage(instance, request, path); err != nil {
			return "", fmt.Errorf("渲染第 %d 页：%w", i+1, err)
		}
	}
	layout := struct {
		Size
		Pages int `json:"pages"`
	}{paper, count.PageCount}
	manifest, err := json.Marshal(layout)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "pages.json")
	return path, os.WriteFile(path, manifest, 0600)
}

func writeRasterPage(instance pdfium.Pdfium, request requests.RenderPageInPixels, path string) error {
	page, err := instance.RenderPageInPixels(&request)
	if err != nil {
		return err
	}
	defer page.Cleanup()
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	encoder := png.Encoder{CompressionLevel: png.BestSpeed}
	err = encoder.Encode(file, page.Result.RenderedImage)
	closeErr := file.Close()
	if err != nil {
		return err
	}
	return closeErr
}
