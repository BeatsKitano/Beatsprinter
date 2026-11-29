package printing

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/klippa-app/go-pdfium/requests"
	"github.com/pdfcpu/pdfcpu/pkg/api"
)

// 真正调用 Windows 提交子进程，仅使用 Microsoft 的文件打印机。测试注入输出文件名，
// 使 CI 和本地虚拟机均无需操作“另存为”，也不会向默认打印机或实体设备提交任务。
func TestWindowsPrintToPDF(t *testing.T) {
	if os.Getenv("BEATSPRINTER_WINDOWS_FILE_TEST") != "1" {
		t.Skip("启用 Windows 文件驱动集成测试后运行")
	}
	const printer = "Microsoft Print to PDF"
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	devices, err := Printers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, device := range devices {
		if device.ID == printer {
			found = true
		}
	}
	if !found {
		t.Skip("系统未安装 Microsoft Print to PDF")
	}

	dir := t.TempDir()
	output := filepath.Join(dir, "output.pdf")
	t.Setenv("BP_TEST_FILE", output)
	original := windowsBridge
	const assign = "$doc.PrinterSettings = $settings"
	if !strings.Contains(original, assign) {
		t.Fatal("无法设置测试输出，请检查文件打印机适配代码")
	}
	windowsBridge = strings.Replace(original, assign, assign+"\n$doc.PrinterSettings.PrintToFile = $true\n$doc.PrinterSettings.PrintFileName = $env:BP_TEST_FILE", 1)
	defer func() { windowsBridge = original }()
	input, err := os.ReadFile(filepath.Join("..", "bridge", "testpage.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	var r Renderer
	defer r.Close()
	doc, err := r.Prepare(ctx, Options{Size: Size{60, 40}, Printer: printer, Copies: 3, Type: "application/pdf"}, input)
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	// 直接检查生产命令的退出码，同时验证提交标记。若退出时崩溃，即使系统已生成文件也必须报错。
	cmd := windowsCommand(ctx, "print", printer, doc.File, 3, Size{})
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("子进程异常退出：%v，%s", err, stderr.String())
	}
	if _, err := windowsReceipt(stdout.String(), stderr.String(), nil); err != nil {
		t.Fatal(err)
	}
	// Print 返回时系统可能刚接单，文件打印驱动会异步写入。只在文件出现结束标记后验收。
	var result []byte
	for {
		result, err = os.ReadFile(output)
		if err == nil && bytes.HasSuffix(bytes.TrimSpace(result), []byte("%%EOF")) {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("等待虚拟打印机完成写入：%v，文件大小 %d，读取错误 %v", ctx.Err(), len(result), err)
		case <-time.After(150 * time.Millisecond):
		}
	}
	pages, err := api.PageCount(ctx, bytes.NewReader(result), nil)
	if err != nil || pages != 3 {
		t.Fatalf("应当输出三页 PDF，实际页数 %d，错误 %v", pages, err)
	}
	pool, err := windowsPDFPool()
	if err != nil {
		t.Fatal(err)
	}
	reader, err := pool.GetInstanceWithContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	printed, err := reader.OpenDocument(&requests.OpenDocument{File: &result})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < pages; i++ {
		page, err := reader.RenderPageInPixels(&requests.RenderPageInPixels{
			Page:  requests.Page{ByIndex: &requests.PageByIndex{Document: printed.Document, Index: i}},
			Width: 640, Height: 640,
		})
		if err != nil {
			t.Fatal(err)
		}
		image := page.Result.RenderedImage
		dark := 0
		for y := 0; y < image.Bounds().Dy(); y++ {
			for x := 0; x < image.Bounds().Dx(); x++ {
				r, _, _, _ := image.At(x, y).RGBA()
				if r < 0x8000 {
					dark++
				}
			}
		}
		page.Cleanup()
		if dark < 100 {
			t.Fatalf("第 %d 页缺少测试图文，缩略图只有 %d 个深色像素", i+1, dark)
		}
	}

}

// 驱动接单后清理失败仍有可信回执；缺少确认或只有诊断流包含标记都应保留不确定状态。
func TestWindowsReceipt(t *testing.T) {
	crash := errors.New("进程异常退出")
	const marker = "BEATSPRINTER_SUBMITTED_V1"
	for _, tc := range []struct {
		stdout, stderr string
		err            error
		ok             bool
	}{
		{marker + "\r\n", "", nil, true}, {marker, "", crash, true}, {"", "", nil, false}, {"", marker, crash, false}, {"partial " + marker, "", crash, false},
	} {
		_, err := windowsReceipt(tc.stdout, tc.stderr, tc.err)
		if (err == nil) != tc.ok {
			t.Errorf("回执判断错误：%q %q %v => %v", tc.stdout, tc.stderr, tc.err, err)
		}
	}
}
