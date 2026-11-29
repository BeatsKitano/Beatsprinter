//go:build darwin || linux

package printing

import (
	"context"
	"fmt"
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
func selectedMedia(ctx context.Context, name string) media {
	out, err := cups(ctx, "lpoptions", "-p", name)
	if err != nil {
		return media{}
	}
	var keyword string
	for _, f := range strings.Fields(out) {
		k, v, ok := strings.Cut(f, "=")
		if ok && (k == "PageSize" || k == "media") {
			keyword = strings.Split(v, ",")[0]
			if k == "PageSize" {
				break
			}
		}
	}
	if keyword == "" {
		return media{}
	}
	var ppd []byte
	if filepath.Base(name) == name {
		ppd, _ = os.ReadFile(filepath.Join("/etc/cups/ppd", name+".ppd"))
	}
	return media{Size: paperDimensions(keyword, string(ppd)), keyword: keyword}
}

// CUPS 读取单个 PDF，已打开的文件描述符在目录清理后仍然有效。
func removeAbandonedJob(dir string) (bool, error) { return false, os.RemoveAll(dir) }

// CUPS 直接接收合成 PDF，保留字形和矢量线条。
func prepareSpoolFile(_ context.Context, job *spoolJob, pdf []byte, _ media) (string, error) {
	return job.writeBytes("document.pdf", pdf)
}

func cupsMediaOption(stock media) string {
	if stock.keyword != "" {
		return "media=" + stock.keyword
	}
	return fmt.Sprintf("media=Custom.%.3fx%.3fmm", stock.Width, stock.Height)
}

func spool(ctx context.Context, opt Options, file string, stock media) (string, error) {
	args := []string{"-d", opt.Printer, "-n", strconv.Itoa(opt.Copies), "-o", cupsMediaOption(stock), "-o", "print-scaling=none", "-o", "position=top-left"}
	if opt.SpoolTitle != "" {
		args = append(args, "-t", opt.SpoolTitle)
	}
	return cups(ctx, "lp", append(args, file)...)
}

// 先读取选中选项的精确物理宽高，再解析有单位的尺寸；禁止把无单位 4x6 当毫米。
func paperDimensions(name, ppd string) Size {
	pattern := regexp.MustCompile(`(?m)^\*PaperDimension[ \t]+` + regexp.QuoteMeta(name) + `(?:/[^:\r\n]*)?:[ \t]*"([0-9.]+)\s+([0-9.]+)"`)
	parse := func(a, b string, factor float64) Size {
		x, _ := strconv.ParseFloat(a, 64)
		y, _ := strconv.ParseFloat(b, 64)
		return Size{x * factor, y * factor}
	}
	if m := pattern.FindStringSubmatch(ppd); m != nil {
		return parse(m[1], m[2], millimetresPerInch/pointsPerInch)
	}
	re := regexp.MustCompile(`(?i)^(Custom\.)?([\d.]+)x([\d.]+)(mm|cm|in|pt)?$`)
	if m := re.FindStringSubmatch(name); m != nil {
		unit := strings.ToLower(m[4])
		if unit == "" && m[1] != "" {
			unit = "pt"
		}
		factors := map[string]float64{"mm": 1, "cm": 10, "in": 25.4, "pt": 25.4 / 72}
		if f, ok := factors[unit]; ok {
			return parse(m[2], m[3], f)
		}
	}
	// IPP 自描述关键字携带单位；其余厂商短名只有在 PPD 提供尺寸时才可解释。
	if prefix, dimensions, ok := strings.Cut(name, "_"); ok && prefix != "" {
		if cut := strings.LastIndex(dimensions, "_"); cut >= 0 {
			dimensions = dimensions[cut+1:]
		}
		if re.MatchString(dimensions) {
			return paperDimensions(dimensions, "")
		}
	}
	return map[string]Size{"A4": {210, 297}, "A5": {148, 210}, "ISOB5": {176, 250}, "JISB5": {182, 257}, "Letter": {215.9, 279.4}}[name]
}
