package main

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

var getProcessMemoryInfo = windows.NewLazySystemDLL("kernel32.dll").NewProc("K32GetProcessMemoryInfo")

// 对应 Windows SDK 的 PROCESS_MEMORY_COUNTERS。开头是两个 DWORD，后续
// SIZE_T 跟随平台指针宽度；内核按完整结构大小拷贝计数器。
type processMemoryCounters struct {
	Size, PageFaultCount                               uint32
	PeakWorkingSetSize, WorkingSetSize                 uintptr
	QuotaPeakPagedPoolUsage, QuotaPagedPoolUsage       uintptr
	QuotaPeakNonPagedPoolUsage, QuotaNonPagedPoolUsage uintptr
	PagefileUsage, PeakPagefileUsage                   uintptr
}

// MemoryUsage 按需查询主进程工作集。WorkingSetSize 已是字节数，覆盖当前驻留的
// 代码、堆和映射页。当前进程伪句柄无需打开或关闭，也不会查询 WebView 子进程。
func (*Desktop) MemoryUsage() (ProcessMemory, error) {
	var counters processMemoryCounters
	counters.Size = uint32(unsafe.Sizeof(counters))
	ok, _, err := getProcessMemoryInfo.Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&counters)), uintptr(counters.Size))
	if ok == 0 {
		return ProcessMemory{}, fmt.Errorf("读取主进程工作集失败：%w", err)
	}
	return ProcessMemory{Current: uint64(counters.WorkingSetSize), Peak: uint64(counters.PeakWorkingSetSize)}, nil
}
