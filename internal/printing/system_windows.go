package printing

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// 脚本是随二进制嵌入的固定代码。网页输入只通过环境传递，不能拼接进 PowerShell 命令。
//
//go:embed windows-print.ps1
var windowsBridge string

func windowsCall(ctx context.Context, mode, printer, file string, copies int, fallback Size) (string, error) {
	executable := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.CommandContext(ctx, executable, "-NoProfile", "-NonInteractive", "-Command", windowsBridge)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = append(os.Environ(), "BP_OPERATION="+mode, "BP_PRINTER="+printer, "BP_DOCUMENT="+file, "BP_COPIES="+strconv.Itoa(copies))
	if fallback.Valid() {
		cmd.Env = append(cmd.Env, "BP_TEMPLATE_WIDTH="+strconv.Itoa(int(math.Round(fallback.Width/0.254))), "BP_TEMPLATE_HEIGHT="+strconv.Itoa(int(math.Round(fallback.Height/0.254))))
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("Windows 打印服务：%s (%w)", strings.TrimSpace(string(out)), err)
	}
	return strings.TrimSpace(string(out)), nil
}
func Printers(ctx context.Context) ([]Printer, error) {
	out, err := windowsCall(ctx, "list", "", "", 0, Size{})
	if err != nil {
		return nil, err
	}
	var names []string
	if err = json.Unmarshal([]byte(out), &names); err != nil {
		return nil, err
	}
	result := []Printer{}
	for _, name := range names {
		result = append(result, Printer{name, name})
	}
	return result, nil
}
func selectedMedia(ctx context.Context, name string) media {
	out, err := windowsCall(ctx, "media", name, "", 0, Size{})
	if err != nil {
		return media{}
	}
	var s Size
	if json.Unmarshal([]byte(out), &s) != nil {
		return media{}
	}
	if !s.Valid() {
		return media{}
	}
	return media{Size: s, keyword: "driver"}
}
func spool(ctx context.Context, opt Options, file string, page Size, selected string) (string, error) {
	if selected != "" {
		page = Size{}
	}
	return windowsCall(ctx, "print", opt.Printer, file, opt.Copies, page)
}
