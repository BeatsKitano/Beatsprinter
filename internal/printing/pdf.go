package printing

import (
	"bytes"
	"context"
	"fmt"
	"math"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

const pointsPerInch = 72.0

func init() { api.DisableConfigDir() }

// 旋转后的视觉左上角固定。只移动页面边界，不对文字、条码和线条施加缩放矩阵。
func paperBox(old *types.Rectangle, rotation int, w, h float64) types.Array {
	l, b, r, t := old.LL.X, old.LL.Y, old.UR.X, old.UR.Y
	switch ((rotation % 360) + 360) % 360 {
	case 90:
		return types.NewNumberArray(l, b, l+h, b+w)
	case 180:
		return types.NewNumberArray(r-w, b, r, b+h)
	case 270:
		return types.NewNumberArray(r-h, t-w, r, t)
	default:
		return types.NewNumberArray(l, t-h, l+w, t)
	}
}

// pdfcpu 的宽松模式可读取部分不规范文件。只接收能表示有限正面积的页框，
// 避免将无效坐标送到驱动，同时保留合法的负坐标原点。
func validPageBox(box *types.Rectangle) bool {
	if box == nil {
		return false
	}
	w, h := box.Width(), box.Height()
	return w > 0 && h > 0 && !math.IsInf(w, 0) && !math.IsInf(h, 0)
}

func stream(ctx *model.Context, text string) (*types.IndirectRef, error) {
	sd, err := ctx.NewStreamDictForBuf([]byte(text))
	if err != nil {
		return nil, err
	}
	if err = sd.Encode(); err != nil {
		return nil, err
	}
	return ctx.IndRefForNewObject(*sd)
}

// 用两个极短的图形状态流在原始 CropBox 裁切；纸变大时也不会把原先被裁掉的内容重新显示。
// 复用原始内容流和字体，不逐页转为位图。交互表单请由调用方先导出为定稿文档。
func composePDF(c context.Context, data []byte, page Size, copies int) ([]byte, error) {
	ctx, err := api.ReadAndValidate(c, bytes.NewReader(data), model.NewDefaultConfiguration())
	if err != nil {
		return nil, fmt.Errorf("读取 PDF：%w", err)
	}
	if ctx.PageCount < 1 || ctx.PageCount > MaxSheets/copies {
		return nil, fmt.Errorf("单次打印最多 %d 张", MaxSheets)
	}
	for n := 1; n <= ctx.PageCount; n++ {
		d, _, attr, err := ctx.PageDict(c, n, false)
		if err != nil {
			return nil, err
		}
		old := attr.CropBox
		if old == nil {
			old = attr.MediaBox
		}
		if !validPageBox(old) {
			return nil, fmt.Errorf("第 %d 页的页面边界无效", n)
		}
		unit := 1.0
		if obj, ok := d.Find("UserUnit"); ok {
			unit, err = ctx.DereferenceNumber(obj)
			if err != nil || !(unit > 0) || math.IsInf(unit, 0) {
				return nil, fmt.Errorf("第 %d 页单位无效", n)
			}
		}
		width := page.Width * pointsPerInch / millimetresPerInch / unit
		height := page.Height * pointsPerInch / millimetresPerInch / unit
		if math.IsInf(width, 0) || math.IsInf(height, 0) {
			return nil, fmt.Errorf("第 %d 页的单位超出范围", n)
		}
		bounds := paperBox(old, attr.Rotate, width, height)
		start, err := stream(ctx, fmt.Sprintf("q %.8f %.8f %.8f %.8f re W n\n", old.LL.X, old.LL.Y, old.Width(), old.Height()))
		if err != nil {
			return nil, err
		}
		end, err := stream(ctx, "\nQ\n")
		if err != nil {
			return nil, err
		}
		parts := types.Array{*start}
		if raw, ok := d.Find("Contents"); ok {
			obj, e := ctx.Dereference(raw)
			if e != nil {
				return nil, e
			}
			if arr, ok := obj.(types.Array); ok {
				parts = append(parts, arr...)
			} else if obj != nil {
				parts = append(parts, raw)
			}
		}
		d.Update("Contents", append(parts, *end))
		d.Update("MediaBox", bounds)
		d.Update("CropBox", bounds)
	}
	var out bytes.Buffer
	err = api.WriteContext(c, ctx, &out)
	return out.Bytes(), err
}
