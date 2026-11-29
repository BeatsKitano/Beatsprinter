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

// 版本号在构建时嵌入，离线也能查看。
//
//go:embed wails.yaml
var manifest []byte

type SettingsInfo struct {
	WebsiteRules     bridge.WebsiteRules `json:"websiteRules"`
	WebsiteRuleError string              `json:"websiteRuleError,omitempty"`
	Version          string              `json:"version"`
	Platform         string              `json:"platform"`
	Protocol         int                 `json:"protocol"`
	APIBase          string              `json:"apiBase"`
	WebSocketURL     string              `json:"webSocketURL"`
	APIOnline        bool                `json:"apiOnline"`
	QueuePath        string              `json:"queuePath"`
	CanRecoverQueue  bool                `json:"canRecoverQueue"`
	QueueBackup      string              `json:"queueBackup"`
	QueueError       string              `json:"queueError"`
	APIError         string              `json:"apiError"`
	DemoURL          string              `json:"demoURL"`
	DemoError        string              `json:"demoError"`
	Backend          string              `json:"backend"`
	WebView          string              `json:"webView"`
	Components       []string            `json:"components"`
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
		WebSocketURL: "ws://" + bridge.Address + "/v1/ws", APIOnline: d.server != nil, APIError: d.startupError,
		Components: []string{"Go " + strings.TrimPrefix(runtime.Version(), "go")},
	}
	d.demoMu.Lock()
	if d.demoListener != nil {
		s.DemoURL = "http://" + d.demoListener.Addr().String() + "/"
	}
	if d.demoError != nil {
		s.DemoError = d.demoError.Error()
	}
	d.demoMu.Unlock()
	if d.api != nil {
		s.WebsiteRules, s.WebsiteRuleError = d.api.WebsiteRules()
	}
	s.QueuePath = d.recovery.path
	s.CanRecoverQueue, s.QueueBackup = d.recovery.status()
	if d.worker != nil {
		if err := d.worker.Err(); err != nil {
			s.QueueError = err.Error()
		}
	}
	if runtime.GOOS == "windows" {
		s.Backend = "PDFium、Windows PowerShell、GDI 和系统打印驱动（清理队列使用 PrintManagement）"
		s.WebView = "Microsoft Edge WebView2 Runtime"
	} else {
		s.Backend = "CUPS 系统打印队列（lp、lpstat、lpoptions，使用 IPP 取消作业）"
		s.WebView = "系统 WebKit"
	}
	// 从 Go 二进制读取实际链接的模块版本，避免依赖升级后界面仍显示旧版本号。
	if info, ok := debug.ReadBuildInfo(); ok {
		names := map[string]string{
			"github.com/wailsapp/wails/v3":    "Wails",
			"github.com/klippa-app/go-pdfium": "go-pdfium",
			"github.com/tetratelabs/wazero":   "wazero",
			"github.com/OpenPrinting/goipp":   "goipp",
			"github.com/pdfcpu/pdfcpu":        "pdfcpu",
			"github.com/chromedp/chromedp":    "chromedp",
			"go.etcd.io/bbolt":                "bbolt",
			"github.com/chromedp/cdproto":     "cdproto",
			"go.yaml.in/yaml/v3":              "yaml",
		}
		for _, dep := range info.Deps {
			if name := names[dep.Path]; name != "" {
				s.Components = append(s.Components, name+" "+dep.Version)
			}
		}
	}
	return s, nil
}

// SaveWebsiteRules 只暴露给本机 Wails 控制台，网站 API 不提供修改入口。
func (d *Desktop) SaveWebsiteRules(rules bridge.WebsiteRules) (bridge.WebsiteRules, error) {
	if d.api == nil {
		return bridge.WebsiteRules{}, fmt.Errorf("打印服务尚未就绪")
	}
	return d.api.SaveWebsiteRules(rules)
}
