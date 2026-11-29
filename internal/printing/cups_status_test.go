//go:build darwin || linux

package printing

import "testing"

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
