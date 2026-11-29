package main

import (
	"os"
	"runtime"
	"testing"
)

// 此调用使用真实操作系统计数器；即使队列尚未初始化，也应能读取助手自身的内存。
func TestDesktopMemoryUsage(t *testing.T) {
	memory, err := new(Desktop).MemoryUsage()
	if err != nil {
		t.Fatal(err)
	}
	if memory.Current < uint64(os.Getpagesize()) {
		t.Fatalf("主进程驻留内存 %d 字节，小于一个内存页", memory.Current)
	}
	// Linux 的 RSS/HWM 来自可近似的内核计数；旧内核还可能省略峰值。
	if runtime.GOOS != "linux" && memory.Peak < memory.Current {
		t.Fatalf("主进程峰值 %d 小于当前驻留内存 %d", memory.Peak, memory.Current)
	}
	t.Logf("主进程当前驻留内存 %d 字节，峰值 %d 字节", memory.Current, memory.Peak)
}
