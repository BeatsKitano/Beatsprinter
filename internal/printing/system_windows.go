package printing

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

//go:embed windows-cancel.ps1
var windowsCancelBridge string

func windowsPowerShell(ctx context.Context, script string) *exec.Cmd {
	executable := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.CommandContext(ctx, executable, "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd
}

func windowsCommand(ctx context.Context, mode, printer, file string, copies int) *exec.Cmd {
	cmd := windowsPowerShell(ctx, windowsBridge)
	cmd.Env = append(os.Environ(), "BP_OPERATION="+mode, "BP_PRINTER="+printer, "BP_DOCUMENT="+file, "BP_COPIES="+strconv.Itoa(copies))
	return cmd
}

func windowsCall(ctx context.Context, mode, printer, file string, copies int, extraEnv ...string) (string, error) {
	cmd := windowsCommand(ctx, mode, printer, file, copies)
	cmd.Env = append(cmd.Env, extraEnv...)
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
	out, err := windowsCall(ctx, mode, "", "", 0)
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

// DPI 只决定栅格化精度，查询失败由渲染器使用已有的分辨率回退策略。
func printerDPI(ctx context.Context, printer string) float64 {
	out, err := windowsCall(ctx, "dpi", printer, "", 0)
	if err != nil {
		return 0
	}
	dpi, _ := strconv.ParseFloat(out, 64)
	return dpi
}

func spool(ctx context.Context, opt Options, file string) (string, error) {
	return windowsCall(ctx, "print", opt.Printer, file, opt.Copies, "BP_SPOOL_TITLE="+opt.SpoolTitle)
}

// 旧版 Windows 回执只有“已接单”提示，无法据此定位系统作业。
func LegacySpoolReceipt(printer, detail string) string { return "" }

func cancelSystemJobs(ctx context.Context, scope CancelScope) (CancelResult, error) {
	cmd := windowsPowerShell(ctx, windowsCancelBridge)
	cmd.Env = append(os.Environ(), "BP_INSTANCE="+scope.Instance, "BP_THROUGH="+strconv.FormatUint(scope.Through, 10))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, runErr := cmd.Output()
	var result CancelResult
	// 每次成功或遇到问题即回传一行。某台脱机打印机拖到超时时，保留此前的处理结果。
	decoder := json.NewDecoder(bytes.NewReader(output))
	for {
		var event CancelResult
		err := decoder.Decode(&event)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return result, fmt.Errorf("无法读取 Windows 清理结果：%w", err)
		}
		result.Canceled += event.Canceled
		result.Problems = append(result.Problems, event.Problems...)
	}
	if runErr != nil {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		return result, fmt.Errorf("Windows 打印队列查询或清理中断：%s (%w)", strings.TrimSpace(stderr.String()), runErr)
	}
	return result, nil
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

// GDI 在提交时提供当前驱动页面及硬边距；栅格只包含原尺寸内容。
func driverCanvas(_ context.Context, _ string, content Size) Size { return content }
