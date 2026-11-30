//go:build darwin || linux

package printing

import (
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

func cups(ctx context.Context, tool string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "/usr/bin/"+tool, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%s：%s (%w)", tool, strings.TrimSpace(string(out)), err)
	}
	return strings.TrimSpace(string(out)), nil
}

// 只有系统已经安装的目标队列可被网页选择。队列名称作为独立参数传给 CUPS。
func printerList(ctx context.Context, withStatus bool) ([]Printer, error) {
	args := []string{"-e"}
	if withStatus {
		args = []string{"-l", "-e"}
	}
	out, err := cups(ctx, "lpstat", args...)
	if err != nil {
		return nil, err
	}
	list := []Printer{}
	devices := make(map[string]string)
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		list = append(list, Printer{ID: fields[0], Name: fields[0]})
		if len(fields) >= 4 {
			devices[fields[0]] = fields[3]
		}
	}
	if withStatus {
		cupsConnectionStatus(ctx, list, devices)
	}
	return list, nil
}

// CUPS 读取单个 PDF，已打开的文件描述符在目录清理后仍然有效。
func removeAbandonedJob(dir string) (bool, error) { return false, os.RemoveAll(dir) }

// CUPS 直接接收合成 PDF，保留字形和矢量线条。
func prepareSpoolFile(_ context.Context, job *spoolJob, pdf []byte, _ Options) (string, error) {
	return job.writeBytes("document.pdf", pdf)
}

// 传统 PPD 队列有些只接受已命名的纸型。按任务给定的物理尺寸匹配可用规格，
// PPD 中的默认项不参与选择。半个 PostScript 点的容差用于兼容取整的 PaperDimension。
var ppdPaperSize = regexp.MustCompile(`(?m)^\*PaperDimension[ \t]+([^/:\s]+)(?:/[^:\r\n]*)?:[ \t]*"([0-9.]+)\s+([0-9.]+)"`)

func cupsPaperName(page Size, ppd []byte) string {
	width := page.Width * pointsPerInch / millimetresPerInch
	height := page.Height * pointsPerInch / millimetresPerInch
	for _, form := range ppdPaperSize.FindAllSubmatch(ppd, -1) {
		w, errW := strconv.ParseFloat(string(form[2]), 64)
		h, errH := strconv.ParseFloat(string(form[3]), 64)
		if errW == nil && errH == nil && math.Abs(w-width) <= 0.5 && math.Abs(h-height) <= 0.5 {
			return string(form[1])
		}
	}
	return fmt.Sprintf("Custom.%.3fx%.3fmm", page.Width, page.Height)
}

func cupsPrintArgs(opt Options, file string, ppd []byte) []string {
	paper := cupsPaperName(opt.Size, ppd)
	// 同时覆盖 IPP 的 media 和旧驱动的 PageSize。用户保存的另一项默认值不能改变本单纸长。
	args := []string{"-d", opt.Printer, "-n", strconv.Itoa(opt.Copies), "-o", "media=" + paper, "-o", "PageSize=" + paper, "-o", "print-scaling=none", "-o", "position=top-left"}
	if opt.SpoolTitle != "" {
		args = append(args, "-t", opt.SpoolTitle)
	}
	return append(args, file)
}

func spool(ctx context.Context, opt Options, file string) (string, error) {
	var ppd []byte
	if filepath.Base(opt.Printer) == opt.Printer {
		ppd, _ = os.ReadFile(filepath.Join("/etc/cups/ppd", opt.Printer+".ppd"))
	}
	return cups(ctx, "lp", cupsPrintArgs(opt, file, ppd)...)
}
