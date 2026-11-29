package printing

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

// 脚本是随二进制嵌入的固定代码。网页输入只通过环境传递，不能拼接进 PowerShell 命令。
//
//go:embed windows-print.ps1
var windowsBridge string

func windowsCommand(ctx context.Context, mode, printer, file string, copies int, fallback Size) *exec.Cmd {
	executable := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.CommandContext(ctx, executable, "-NoProfile", "-NonInteractive", "-Command", windowsBridge)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = append(os.Environ(), "BP_OPERATION="+mode, "BP_PRINTER="+printer, "BP_DOCUMENT="+file, "BP_COPIES="+strconv.Itoa(copies))
	if fallback.Valid() {
		cmd.Env = append(cmd.Env, "BP_TEMPLATE_WIDTH="+strconv.Itoa(int(math.Round(fallback.Width/0.254))), "BP_TEMPLATE_HEIGHT="+strconv.Itoa(int(math.Round(fallback.Height/0.254))))
	}
	return cmd
}

func windowsCall(ctx context.Context, mode, printer, file string, copies int, fallback Size) (string, error) {
	cmd := windowsCommand(ctx, mode, printer, file, copies, fallback)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if mode == "print" {
		return windowsReceipt(stdout.String(), stderr.String(), err)
	}
	if err != nil {
		return "", fmt.Errorf("Windows 打印服务：%s (%w)", strings.TrimSpace(stderr.String()), err)
	}
	return strings.TrimSpace(stdout.String()), nil
}
func printerList(ctx context.Context, withStatus bool) ([]Printer, error) {
	mode := "list"
	if withStatus {
		mode = "status"
	}
	out, err := windowsCall(ctx, mode, "", "", 0, Size{})
	if err != nil {
		if withStatus && ctx.Err() == nil {
			return printerList(ctx, false)
		}
		return nil, err
	}
	var list []Printer
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		return nil, err
	}
	return list, nil
}
func selectedMedia(ctx context.Context, name string) media {
	out, err := windowsCall(ctx, "media", name, "", 0, Size{})
	if err != nil {
		return media{}
	}
	var s struct {
		Size
		DPI float64
	}
	if json.Unmarshal([]byte(out), &s) != nil {
		return media{}
	}
	if !s.Valid() {
		return media{dpi: s.DPI}
	}
	return media{Size: s.Size, keyword: "driver", dpi: s.DPI}
}
func spool(ctx context.Context, opt Options, file string, stock media) (string, error) {
	var page Size
	if stock.keyword == "" {
		page = stock.Size
	}
	return windowsCall(ctx, "print", opt.Printer, file, opt.Copies, page)
}

// 本单专属的标准输出只有在 Print 正常返回后才写入确认行。退出码单独不能证明
// 驱动接单；反过来，确认之后的资源释放异常也不能撤销系统已经接收的任务。
func windowsReceipt(stdout, stderr string, processErr error) (string, error) {
	for _, line := range strings.Split(stdout, "\n") {
		if strings.TrimSpace(line) == "BEATSPRINTER_SUBMITTED_V1" {
			return "Windows 打印系统已接单", nil
		}
	}
	if processErr != nil {
		return "", fmt.Errorf("Windows 打印服务：%s (%w)", strings.TrimSpace(stderr), processErr)
	}
	return "", fmt.Errorf("Windows 打印进程未返回提交确认，请核对出纸")
}

// 子进程整个提交期间对清单持有只读共享句柄。先删除清单可与打开句柄互斥，
// 确认无人读取后才清理分页文件，避免重启遇到孤立 PowerShell 时让打印中途缺页。
func removeAbandonedJob(dir string) (bool, error) {
	err := os.Remove(filepath.Join(dir, "pages.json"))
	if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		return true, nil
	}
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	return false, os.RemoveAll(dir)
}
