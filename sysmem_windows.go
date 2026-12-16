//go:build windows

package main

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// 2.1.5 이 컴퓨터의 램 (MB, 모르면 0)
func totalRAMMB() int {
	var m struct {
		Length, MemoryLoad                                                                 uint32
		TotalPhys, AvailPhys, TotalPageFile, AvailPageFile, TotalVirt, AvailVirt, AvailExt uint64
	}
	m.Length = uint32(unsafe.Sizeof(m))
	r, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx").Call(uintptr(unsafe.Pointer(&m)))
	if r == 0 {
		return 0
	}
	return int(m.TotalPhys / 1024 / 1024)
}
