package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// MemoryUsage 一次读取内核公开的当前驻留内存 VmRSS 和历史峰值 VmHWM。
// procfs 将这两项标为 kB，每单位为 1024 字节；较旧内核可能缺少峰值。
func (*Desktop) MemoryUsage() (ProcessMemory, error) {
	data, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return ProcessMemory{}, err
	}
	var memory ProcessMemory
	var foundCurrent bool
	for line := range strings.SplitSeq(string(data), "\n") {
		key, value, _ := strings.Cut(line, ":")
		if key != "VmRSS" && key != "VmHWM" {
			continue
		}
		fields := strings.Fields(value)
		if len(fields) != 2 || fields[1] != "kB" {
			return ProcessMemory{}, fmt.Errorf("/proc/self/status 的 %s 单位或数值无效", key)
		}
		kib, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			return ProcessMemory{}, fmt.Errorf("读取主进程 %s 失败：%w", key, err)
		}
		if key == "VmRSS" {
			memory.Current = kib * 1024
			foundCurrent = true
		} else {
			memory.Peak = kib * 1024
		}
	}
	if !foundCurrent {
		return ProcessMemory{}, fmt.Errorf("/proc/self/status 缺少 VmRSS")
	}
	return memory, nil
}
