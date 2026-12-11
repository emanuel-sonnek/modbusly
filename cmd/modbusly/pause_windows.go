//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

// ownConsole reports whether this process is the only one attached to its
// console window, which is the case when it was started by a double-click
// in Explorer: the window then closes as soon as Modbusly exits. In a
// terminal, the shell shares the console.
func ownConsole() bool {
	proc := syscall.NewLazyDLL("kernel32.dll").NewProc("GetConsoleProcessList")
	if proc.Find() != nil {
		return false
	}
	ids := make([]uint32, 2)
	n, _, _ := proc.Call(uintptr(unsafe.Pointer(&ids[0])), uintptr(len(ids)))
	return n == 1
}
