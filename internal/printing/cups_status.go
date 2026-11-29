//go:build darwin || linux

package printing

import (
	"context"
	"net/url"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// 设备发现仅在读取列表时进行。USB 后端不带任务参数只枚举设备，不提交任何打印数据。
func cupsConnectionStatus(parent context.Context, list []Printer, devices map[string]string) {
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	usbNeeded, networkNeeded := false, false
	for _, uri := range devices {
		usbNeeded = usbNeeded || strings.HasPrefix(uri, "usb://")
		networkNeeded = networkNeeded || serviceKey(uri) != ""
	}
	var usb, services map[string]string
	if usbNeeded {
		for _, backend := range []string{"/usr/libexec/cups/backend/usb", "/usr/lib/cups/backend/usb"} {
			if _, err := exec.LookPath(backend); err != nil {
				continue
			}
			usbCtx, stop := context.WithTimeout(ctx, time.Second)
			out, err := exec.CommandContext(usbCtx, backend).Output()
			stop()
			if err == nil {
				usb = map[string]string{}
				for _, line := range strings.Split(string(out), "\n") {
					f := strings.Fields(line)
					if len(f) >= 2 && f[0] == "direct" {
						usb[usbKey(f[1])] = "online"
					}
				}
			}
			break
		}
	}
	if networkNeeded {
		// 只解析本机共享别名，网络广播本身无法确认远端实体设备在线。
		out, err := exec.CommandContext(ctx, "/usr/bin/ippfind", "-T", "1", "_ipp._tcp", "_ipps._tcp",
			"--local", "--exec", "/usr/bin/printf", "%s\t%s\t%s\n", "{service_name}", "{service_domain}", "{service_uri}", ";").Output()
		// ippfind 的退出码 1 表示搜索正常结束但没有匹配服务。
		noMatch, ok := err.(*exec.ExitError)
		if err == nil || (ok && noMatch.ExitCode() == 1 && ctx.Err() == nil) {
			services = map[string]string{}
			for _, line := range strings.Split(string(out), "\n") {
				f := strings.Split(line, "\t")
				if len(f) != 3 {
					continue
				}
				u, err := url.Parse(f[2])
				if err != nil {
					continue
				}
				key := strings.ToLower(f[0] + "._" + u.Scheme + "._tcp." + strings.TrimSuffix(f[1], "."))
				target := ""
				if strings.HasPrefix(u.Path, "/printers/") {
					target = filepath.Base(u.Path)
				}
				services[key] = target
			}
		}
	}
	for i := range list {
		list[i].Status = cupsDeviceStatus(devices[list[i].ID], usb, services, devices)
	}
}

// USB 序列号区分同型号设备；无序列号时不能从未匹配到的记录断定离线。
func usbKey(raw string) string {
	if !strings.HasPrefix(raw, "usb://") {
		return ""
	}
	// CUPS 可对厂商名中的空格进行百分号编码；这并不是合法的互联网主机名。
	address, query, _ := strings.Cut(strings.TrimPrefix(raw, "usb://"), "?")
	model, err := url.PathUnescape(address)
	params, queryErr := url.ParseQuery(query)
	if err != nil || queryErr != nil || model == "" {
		return ""
	}
	return strings.ToLower(model) + "\x00" + params.Get("serial")
}

func serviceKey(uri string) string {
	for _, prefix := range []string{"dnssd://", "ipp://", "ipps://"} {
		if !strings.HasPrefix(uri, prefix) {
			continue
		}
		host, _, _ := strings.Cut(strings.TrimPrefix(uri, prefix), "/")
		decoded, err := url.PathUnescape(host)
		if err == nil && strings.Contains(strings.ToLower(decoded), "._tcp.") {
			return strings.ToLower(strings.TrimSuffix(decoded, "."))
		}
	}
	return ""
}

func cupsDeviceStatus(uri string, usb, services, devices map[string]string) string {
	if key := usbKey(uri); key != "" && usb != nil {
		if usb[key] == "online" {
			return "online"
		}
		if !strings.HasSuffix(key, "\x00") {
			return "offline"
		}
	}
	if key := serviceKey(uri); key != "" && services != nil {
		target := services[key]
		// 共享服务可见并不能证明物理设备在线。本机共享指向已知 USB 队列时复用其检测结果。
		if base := devices[target]; strings.HasPrefix(base, "usb://") {
			return cupsDeviceStatus(base, usb, nil, nil)
		}

	}
	return "unknown"
}
