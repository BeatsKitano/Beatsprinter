package main

/*
#include <mach/mach.h>

// 从当前 Mach 任务取一次快照。resident_size 为当前在物理内存中的字节数，
// 包含 Go 堆、原生库等映射；resident_size_max 则是进程启动以来的峰值。
static kern_return_t read_task_memory(mach_task_basic_info_t info) {
	mach_msg_type_number_t count = MACH_TASK_BASIC_INFO_COUNT;
	return task_info(mach_task_self(), MACH_TASK_BASIC_INFO, (task_info_t)info, &count);
}
*/
import "C"

import "fmt"

// MemoryUsage 按需读取桌面主进程的当前驻留字节数和峰值，独立 WebView 子进程另行记账。
func (*Desktop) MemoryUsage() (ProcessMemory, error) {
	var info C.mach_task_basic_info_data_t
	if result := C.read_task_memory(&info); result != C.KERN_SUCCESS {
		return ProcessMemory{}, fmt.Errorf("读取主进程驻留内存失败：Mach 错误 %d", result)
	}
	return ProcessMemory{Current: uint64(info.resident_size), Peak: uint64(info.resident_size_max)}, nil
}
