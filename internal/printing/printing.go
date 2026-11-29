// Package printing 将内容合成与驱动提交分开，使队列能准确记录“可能已经出纸”的时刻。
package printing

import (
	"context"
	"fmt"
	"math"
	"time"
)

const MaxSheets = 100
const MaxBytes = 16 << 20
const prepareTimeout = 45 * time.Second

// Size 的两个维度一律为毫米；零值代表系统未提供可信的物理尺寸。
type Size struct {
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

func (s Size) Valid() bool {
	return s.Width >= 1 && s.Width <= 2000 && s.Height >= 1 && s.Height <= 2000 && !math.IsNaN(s.Width+s.Height)
}

type Options struct {
	Size
	// SpoolTitle 由本机队列在接单时分配。网页不能指定，空值兼容旧记录及原幂等摘要。
	SpoolTitle string `json:"spoolTitle,omitempty"`
	Printer    string `json:"printer"`
	Copies     int    `json:"copies"`
	Type       string `json:"type"`
}
type Printer struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Status      string `json:"status,omitempty"`
	StatusLabel string `json:"statusLabel,omitempty"`
}

// Printers 是提交路径使用的快速枚举，只读取配置好的打印机。
func Printers(ctx context.Context) ([]Printer, error) { return printerList(ctx, false) }

// PrinterStatuses 是独立的只读查询，只用于界面提示。驱动信息不足时保留未知。
func PrinterStatuses(ctx context.Context) ([]Printer, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	list, err := printerList(ctx, true)
	for i := range list {
		switch list[i].Status {
		case "online":
			list[i].StatusLabel = "在线"
		case "offline":
			list[i].StatusLabel = "离线"
		default:
			list[i].Status, list[i].StatusLabel = "unknown", "未知"
		}
	}
	return list, err
}

type media struct {
	Size
	keyword string
	dpi     float64 // Windows 驱动返回的有效分辨率，仅用于最后一步栅格化。
}

// 合成与系统提交共用同一个纸型。无法确认物理尺寸的关键字也必须一并丢弃。
func (m media) resolve(template Size) (media, string) {
	if m.Valid() {
		return m, "驱动"
	}
	m.Size, m.keyword = template, ""
	return m, "模板"
}

type Prepared struct {
	File   string
	Notes  string
	Submit func(context.Context) (string, error)
	Close  func()
}

// Prepare 只读取所选队列。文件写入独立的私有目录，任何准备错误都不会触发驱动。
func (r *Renderer) Prepare(parent context.Context, opt Options, data []byte) (*Prepared, error) {
	ctx, cancel := context.WithTimeout(parent, prepareTimeout)
	defer cancel()
	devices, err := Printers(ctx)
	if err != nil {
		return nil, err
	}
	found := false
	for _, p := range devices {
		if p.ID == opt.Printer {
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("队列 %q 已不可用，请刷新列表", opt.Printer)
	}
	stock, source := selectedMedia(ctx, opt.Printer).resolve(opt.Size)
	job, err := r.spool.newJob()
	if err != nil {
		return nil, err
	}
	// 准备阶段持有目录，保证解析器报错或 panic 时同样清理正文。
	// 成功返回后由调度器在系统提交结束时统一调用 Close。
	handedOff := false
	defer func() {
		if !handedOff {
			job.close()
		}
	}()
	pdf, err := r.Document(ctx, opt, data, stock.Size)
	if err != nil {
		return nil, err
	}
	file, err := prepareSpoolFile(ctx, job, pdf, stock)
	if err != nil {
		return nil, err
	}
	handedOff = true
	return &Prepared{File: file, Notes: fmt.Sprintf("%s纸型 %.2f×%.2f mm · 100%%", source, stock.Width, stock.Height),
		Close: job.close, Submit: func(ctx context.Context) (string, error) { return spool(ctx, opt, file, stock) }}, nil
}
