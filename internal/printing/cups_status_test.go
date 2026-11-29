//go:build darwin || linux

package printing

import (
	"math"
	"slices"
	"testing"
)

// 相同型号的两个队列和本机共享别名须绑定实际设备身份；查询失败不等同于离线。
func TestCUPSDeviceStatus(t *testing.T) {
	const first = "usb://Brand%20Name/Label?serial=first"
	const second = "usb://Brand%20Name/Label?serial=second"
	const alias = "ipp://Label%20%40%20Mac._ipp._tcp.local./cups"
	devices := map[string]string{"old": first}
	discovered := map[string]string{usbKey(second): "online"}
	local := map[string]string{"label @ mac._ipp._tcp.local": "old"}
	for _, tc := range []struct {
		uri  string
		usb  map[string]string
		want string
	}{
		{first, discovered, "offline"}, {second, discovered, "online"}, {alias, discovered, "offline"},
		{second, nil, "unknown"}, {alias, nil, "unknown"}, {"usb://Brand/Label", discovered, "unknown"},
		{"dnssd://Other._ipp._tcp.local./", discovered, "unknown"},
	} {
		if got := cupsDeviceStatus(tc.uri, tc.usb, local, devices); got != tc.want {
			t.Errorf("%s 状态 %s，预期 %s", tc.uri, got, tc.want)
		}
	}
}

// 不同内容尺寸应生成相同的驱动参数，不设置介质、方向、间隙。
func TestCUPSUsesDriverMedia(t *testing.T) {
	for _, page := range []Size{{100, 80}, {40, 30}} {
		opt := Options{Size: page, Printer: "Label", Copies: 3, SpoolTitle: "receipt"}
		want := []string{"-d", "Label", "-n", "3", "-o", "print-scaling=none", "-o", "position=top-left", "-t", "receipt", "document.pdf"}
		if got := cupsPrintArgs(opt, "document.pdf"); !slices.Equal(got, want) {
			t.Fatal(got)
		}
	}
}

// 使用驱动声明的物理尺寸；选项名字不明确时交回系统，不猜 ISO/JIS。
func TestQueuePageDimensions(t *testing.T) {
	ppd := `*PaperDimension Label/标签: "144 216"`
	for name, want := range map[string]Size{"Label": {50.8, 76.2}, "Custom.60x40mm": {60, 40}, "iso_a4_210x297mm": {210, 297}, "B5": {}, "4x6": {}} {
		got := paperDimensions(name, ppd)
		if math.Abs(got.Width-want.Width) > 0.01 || math.Abs(got.Height-want.Height) > 0.01 {
			t.Errorf("%s: %v", name, got)
		}
	}
}
