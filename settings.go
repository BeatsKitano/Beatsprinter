package main

import (
	_ "embed"
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/BeatsKitano/Beatsprinter/internal/bridge"
	"go.yaml.in/yaml/v3"
)

// 包版本和发布说明来自同一份随程序编译的项目文件，离线也能查看。
//
//go:embed wails.yaml
var manifest []byte

//go:embed CHANGELOG.md
var changelog string

type SettingsInfo struct {
	Version    string   `json:"version"`
	Notes      string   `json:"notes"`
	Platform   string   `json:"platform"`
	Protocol   int      `json:"protocol"`
	APIBase    string   `json:"apiBase"`
	APIOnline  bool     `json:"apiOnline"`
	APIError   string   `json:"apiError"`
	DemoURL    string   `json:"demoURL"`
	DemoError  string   `json:"demoError"`
	Backend    string   `json:"backend"`
	WebView    string   `json:"webView"`
	Components []string `json:"components"`
}

// 设置和更新检查共用构建清单里的版本号。
func buildVersion() (string, error) {
	var config struct{ Project struct{ Version string } }
	if err := yaml.Unmarshal(manifest, &config); err != nil || config.Project.Version == "" {
		return "", fmt.Errorf("无法读取构建版本")
	}
	return config.Project.Version, nil
}

// Settings 在监听失败时依然可展示版本、端口和错误原因。
func (d *Desktop) Settings() (SettingsInfo, error) {
	version, err := buildVersion()
	if err != nil {
		return SettingsInfo{}, err
	}
	s := SettingsInfo{
		Version: version, Platform: runtime.GOOS + " / " + runtime.GOARCH,
		Protocol: bridge.ProtocolVersion, APIBase: "http://" + bridge.Address + "/v1",
		APIOnline: d.server != nil, APIError: d.startupError,
		DemoURL: d.demoURL, DemoError: d.demoError,
		Components: []string{"Go " + strings.TrimPrefix(runtime.Version(), "go")},
	}
	// Git 在 Windows 工作区可能检出 CRLF；解析 Markdown 标题前统一行尾。
	normalized := strings.ReplaceAll(changelog, "\r\n", "\n")
	if _, notes, ok := strings.Cut(normalized, "\n## "+s.Version+"\n"); ok {
		notes, _, _ = strings.Cut(notes, "\n## ")
		s.Notes = strings.TrimSpace(notes)
	}
	if runtime.GOOS == "windows" {
		s.Backend = "Windows 打印后台处理程序、系统驱动、Windows PowerShell 和 WinRT PDF"
		s.WebView = "Microsoft Edge WebView2 Runtime"
	} else {
		s.Backend = "CUPS 和系统打印队列（lp、lpstat、lpoptions）"
		s.WebView = "系统 WebKit"
	}
	// 从 Go 二进制读取实际链接的模块版本，避免依赖升级后界面仍显示旧版本号。
	if info, ok := debug.ReadBuildInfo(); ok {
		names := map[string]string{
			"github.com/wailsapp/wails/v3": "Wails",
			"github.com/pdfcpu/pdfcpu":     "pdfcpu",
			"github.com/chromedp/chromedp": "chromedp",
			"go.etcd.io/bbolt":             "bbolt",
			"github.com/chromedp/cdproto":  "cdproto",
			"go.yaml.in/yaml/v3":           "yaml",
		}
		for _, dep := range info.Deps {
			if name := names[dep.Path]; name != "" {
				s.Components = append(s.Components, name+" "+dep.Version)
			}
		}
	}
	return s, nil
}
