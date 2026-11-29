package printing

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/klippa-app/go-pdfium/requests"
	"github.com/pdfcpu/pdfcpu/pkg/api"
	"golang.org/x/sys/windows"
)

// 真正调用 Windows 提交子进程，仅使用 Microsoft 的文件打印机。测试注入输出文件名，
// 使 CI 和本地虚拟机均无需操作“另存为”，也不会向默认打印机或实体设备提交任务。
func TestWindowsPrintToPDF(t *testing.T) {
	if os.Getenv("BEATSPRINTER_WINDOWS_FILE_TEST") != "1" {
		t.Skip("启用 Windows 文件驱动集成测试后运行")
	}
	// CI 默认有控制台，而双击桌面程序时这两个句柄可能为 NULL。用独立测试进程
	// 覆盖本次回归；Go 测试框架保留自己的输出，子进程结束时恢复原引用。
	if os.Getenv("BEATSPRINTER_GUI_FILE_TEST") == "1" {
		stdout, stderr := os.Stdout, os.Stderr
		os.Stdout, os.Stderr = os.NewFile(0, "/dev/stdout"), os.NewFile(0, "/dev/stderr")
		defer func() { os.Stdout, os.Stderr = stdout, stderr }()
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
		t.Fatal("已启用文件打印验收，但系统未安装 Microsoft Print to PDF")
	}

	dir := t.TempDir()
	output := filepath.Join(dir, "output.pdf")
	t.Setenv("BP_TEST_FILE", output)
	original := windowsBridge
	const assign = "$doc.PrinterSettings = $settings"
	if !strings.Contains(original, assign) {
		t.Fatal("无法设置测试输出，请检查文件打印机适配代码")
	}
	windowsBridge = strings.Replace(original, assign, assign+"\n$doc.PrinterSettings.PrintToFile = $true\n$doc.PrinterSettings.PrintFileName = $env:BP_TEST_FILE\n[IO.File]::WriteAllText(($env:BP_TEST_FILE + '.size'), ($settings.DefaultPageSettings.Bounds.Width.ToString() + ' ' + $settings.DefaultPageSettings.Bounds.Height.ToString()))", 1)
	defer func() { windowsBridge = original }()
	input, err := os.ReadFile(filepath.Join("..", "bridge", "testpage.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	var r Renderer
	if err := r.OpenSpool(dir); err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	// 小标签应留在驱动默认页面上；在同一测试进程中读取该页面作独立对照。
	pageSize := Size{60, 40}
	doc, err := r.Prepare(ctx, Options{Size: pageSize, Printer: printer, Copies: 3, Type: "application/pdf"}, input)
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	// 直接检查生产命令的退出码，同时验证提交标记。若退出时崩溃，即使系统已生成文件也必须报错。
	cmd := windowsCommand(ctx, "print", printer, doc.File, 3)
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
	dims, err := api.PageDims(ctx, bytes.NewReader(result), nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(output + ".size")
	if err != nil {
		t.Fatal(err)
	}
	var w, h int
	if _, err := fmt.Sscan(string(raw), &w, &h); err != nil {
		t.Fatal(err)
	}
	expected := Size{float64(w) * 0.254, float64(h) * 0.254}
	for i, dim := range dims {
		if math.Abs(dim.Width*25.4/72-expected.Width) > 0.5 || math.Abs(dim.Height*25.4/72-expected.Height) > 0.5 {
			t.Fatalf("文件驱动第 %d 页实际为 %v pt，驱动页面 %v mm", i+1, dim, expected)
		}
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

// 直接执行发布包嵌入的 PowerShell 的两个枚举分支，验证即使没有打印机也返回 JSON 数组。
// 分辨率读取只针对系统文件打印机；整段测试不会提交任务。
func TestWindowsDiscoveryScript(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	const virtualPrinter = "Microsoft Print to PDF"
	hasFilePrinter := false
	for _, mode := range []string{"list", "status"} {
		out, err := windowsCall(ctx, mode, "", "", 0)
		if err != nil {
			t.Fatal(err)
		}
		var printers []Printer
		if err := json.Unmarshal([]byte(out), &printers); err != nil || printers == nil {
			t.Fatalf("%s 未返回数组：%v", mode, err)
		}
		for _, p := range printers {
			if p.ID == "" || p.Name == "" {
				t.Fatalf("%s 返回了空打印机", mode)
			}
			if p.ID == virtualPrinter {
				hasFilePrinter = true
			}
		}
	}
	if hasFilePrinter {
		if dpi := printerDPI(ctx, virtualPrinter); dpi <= 0 {
			t.Fatalf("无法读取文件打印机的分辨率：%v", dpi)
		}
	}
}

// 使用和 PowerShell OpenRead 相同的共享模式，验证前一实例退出时尚在读取的分页不会被删除。
func TestRecoverWhileWindowsDriverReads(t *testing.T) {
	dir := t.TempDir()
	var previous, next Renderer
	if err := previous.OpenSpool(dir); err != nil {
		t.Fatal(err)
	}
	job, err := previous.spool.newJob()
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := job.writeBytes("pages.json", []byte("{}"))
	if err != nil {
		t.Fatal(err)
	}
	page, err := job.writeBytes("page-0.png", []byte("page"))
	if err != nil {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(manifest)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if handle != windows.InvalidHandle {
			windows.CloseHandle(handle)
		}
	}()
	if err := next.OpenSpool(dir); err != nil {
		t.Fatal(err)
	}
	if next.spool.used != 6 {
		t.Fatalf("未计入前一实例的 %d 字节", next.spool.used)
	}
	if _, err := os.Stat(page); err != nil {
		t.Fatal(err)
	}
	if err := windows.CloseHandle(handle); err != nil {
		t.Fatal(err)
	}
	handle = windows.InvalidHandle
	fresh, err := next.spool.newJob()
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.close()
	if _, err := os.Stat(job.dir); !os.IsNotExist(err) || next.spool.used != 0 {
		t.Fatalf("驱动结束后未释放旧目录：%v，剩余占用 %d", err, next.spool.used)
	}
}
