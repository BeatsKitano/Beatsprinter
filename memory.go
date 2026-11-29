package main

// ProcessMemory 两项都以字节为单位，只统计桌面主进程。峰值由内核自进程启动
// 起维护，即使设置页从未打开也能查询；系统未提供峰值时，JSON 省略该字段。
type ProcessMemory struct {
	Current uint64 `json:"current"`
	Peak    uint64 `json:"peak,omitempty"`
}
