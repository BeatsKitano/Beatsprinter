//go:build darwin || linux

package printing

import (
	"math"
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

// 同一次纸型选择同时决定 PDF 尺寸和 lp 的 -o media 参数，全程不启动系统命令。
func TestCUPSMediaMatchesDocument(t *testing.T) {
	template := Size{60, 40}
	for _, tc := range []struct {
		keyword, ppd   string
		want           Size
		option, source string
	}{
		{"VendorLabel", "", template, "media=Custom.60.000x40.000mm", "模板"},
		{"", "", template, "media=Custom.60.000x40.000mm", "模板"},
		{"A4", "", Size{210, 297}, "media=A4", "驱动"},
		{"VendorLabel", "*PaperDimension VendorLabel: \"144 72\"", Size{50.8, 25.4}, "media=VendorLabel", "驱动"},
	} {
		stock, source := (media{keyword: tc.keyword, Size: paperDimensions(tc.keyword, tc.ppd)}).resolve(template)
		if math.Abs(stock.Width-tc.want.Width) > 0.000001 || math.Abs(stock.Height-tc.want.Height) > 0.000001 || cupsMediaOption(stock) != tc.option || source != tc.source {
			t.Errorf("纸型 %q 合成为 %+v，提交为 %s，来源 %s", tc.keyword, stock.Size, cupsMediaOption(stock), source)
		}
	}
}
