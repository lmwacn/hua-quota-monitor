package main

import (
	"golang.org/x/sys/windows"
	"unsafe"
)

func physicalMemory() int64 {
	// MEMORYSTATUSEX 以字节给出物理内存，包含两个 DWORD 和七个 DWORDLONG。
	var m struct {
		Length, Load uint32
		TotalPhys    uint64
		Other        [6]uint64
	}
	m.Length = uint32(unsafe.Sizeof(m))
	ok, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx").Call(uintptr(unsafe.Pointer(&m)))
	if ok == 0 {
		return 0
	}
	return int64(m.TotalPhys)
}
