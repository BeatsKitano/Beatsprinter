package printing

import (
	"bytes"
	"context"
	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestRotatedPaperBoxes(t *testing.T) {
	old := types.RectForDim(100, 200)
	for degree, want := range map[int][]float64{0: {0, 160, 60, 200}, 90: {0, 0, 40, 60}, 180: {40, 0, 100, 40}, 270: {60, 140, 100, 200}} {
		got := paperBox(old, degree, 60, 40)
		if got.String() != types.NewNumberArray(want...).String() {
			t.Errorf("旋转 %d: %s，应为 %v", degree, got.String(), want)
		}
	}
}

// 实际离线渲染一张大模板并置于小纸，再放入大纸。验证页数和标尺，不创建系统打印任务。
func TestDocumentGeometry(t *testing.T) {
	if os.Getenv("BEATSPRINTER_RENDER_TEST") != "1" {
		t.Skip("设置 BEATSPRINTER_RENDER_TEST=1 后运行浏览器渲染验收")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	var r Renderer
	defer r.Close()
	opt := Options{Size: Size{100, 80}, Copies: 3, Type: "image/svg+xml"}
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 80"><path d="M2 2h20v4H2z M75 2h20v4H75z"/></svg>`)
	small := Size{60, 40}
	original, err := r.Document(ctx, opt, svg)
	if err != nil {
		t.Fatal(err)
	}
	opt.Type = "application/pdf"
	opt.Size = small
	first, err := r.Document(ctx, opt, original)
	if err != nil {
		t.Fatal(err)
	}
	large := Size{100, 80}
	opt.Size = large
	second, err := r.Document(ctx, opt, first)
	if err != nil {
		t.Fatal(err)
	}
	for i, doc := range [][]byte{first, second} {
		want := []Size{small, large}[i]
		pdf, err := api.ReadAndValidate(ctx, bytes.NewReader(doc), model.NewDefaultConfiguration())
		if err != nil {
			t.Fatal(err)
		}
		if pdf.PageCount != 1 {
			t.Fatalf("第 %d 次生成了 %d 页", i, pdf.PageCount)
		}
		_, _, props, err := pdf.PageDict(ctx, 1, false)
		if err != nil {
			t.Fatal(err)
		}
		box := props.MediaBox
		if math.Abs(box.Width()*25.4/72-want.Width) > 0.4 || math.Abs(box.Height()*25.4/72-want.Height) > 0.4 {
			t.Fatalf("页面尺寸异常：%v", box)
		}
		if tool, err := exec.LookPath("pdftoppm"); err == nil {
			// 254 DPI 对应每毫米 10 像素。数黑色像素可发现偷偷缩放或把越界图形重新显示的回归。
			dir := t.TempDir()
			file := filepath.Join(dir, "sample.pdf")
			if err = os.WriteFile(file, doc, 0600); err != nil {
				t.Fatal(err)
			}
			prefix := filepath.Join(dir, "page")
			if out, err := exec.CommandContext(ctx, tool, "-r", "254", "-png", "-singlefile", file, prefix).CombinedOutput(); err != nil {
				t.Fatalf("%s: %v", out, err)
			}
			data, err := os.ReadFile(prefix + ".png")
			if err != nil {
				t.Fatal(err)
			}
			img, err := png.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			count := 0
			for x := 0; x < img.Bounds().Dx(); x++ {
				red, _, _, _ := img.At(x, 40).RGBA()
				if red < 32768 {
					count++
				}
			}
			if count < 197 || count > 203 {
				t.Fatalf("20 mm 实际渲染为 %d 像素", count)
			}
		}
	}
}

// 普通损坏输入应在准备阶段返回错误，尺寸限制在启动浏览器前生效。
func TestRejectInvalidDocuments(t *testing.T) {
	var r Renderer
	defer r.Close()
	size := Size{60, 40}
	for _, tc := range []struct {
		kind string
		data []byte
	}{
		{"application/pdf", []byte("%PDF-1.7\n")},
		{"image/png", []byte("truncated")},
	} {
		if _, err := r.Document(context.Background(), Options{Size: size, Copies: 1, Type: tc.kind}, tc.data); err == nil {
			t.Errorf("应拒绝无效的 %s", tc.kind)
		}
	}
	for _, dim := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		if validPageBox(types.RectForDim(60, dim)) {
			t.Errorf("应拒绝异常页高 %v", dim)
		}
	}
	if !validPageBox(types.RectForDim(60, 40)) {
		t.Fatal("正常页面应通过校验")
	}
}
