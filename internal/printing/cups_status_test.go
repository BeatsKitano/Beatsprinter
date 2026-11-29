//go:build darwin || linux

package printing

import (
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

// 用线上出现过的 80×150 默认配置验证实际的 lp 参数；无需启动驱动或消耗标签纸。
func TestCUPSMediaMatchesDocument(t *testing.T) {
	ppd := []byte("*DefaultPageSize: Custom.80x150mm\n*PaperDimension A4/A4: \"595 842\"")
	for _, tc := range []struct {
		page  Size
		paper string
	}{
		{Size{60, 40}, "Custom.60.000x40.000mm"},
		{Size{40, 60}, "Custom.40.000x60.000mm"},
		{Size{210, 297}, "A4"},
	} {
		opt := Options{Size: tc.page, Printer: "Label", Copies: 3, SpoolTitle: "receipt"}
		want := []string{"-d", "Label", "-n", "3", "-o", "media=" + tc.paper, "-o", "PageSize=" + tc.paper, "-o", "print-scaling=none", "-o", "position=top-left", "-t", "receipt", "document.pdf"}
		if got := cupsPrintArgs(opt, "document.pdf", ppd); !slices.Equal(got, want) {
			t.Errorf("输入 %v 的作业参数为 %v，预期 %v", tc.page, got, want)
		}
	}
}
