// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"syscall"
	"unsafe"
)

// packaged says whether Windows runs Myna from an MSIX package: only a packaged process has a package name.
func packaged() bool {
	proc := syscall.NewLazyDLL("kernel32.dll").NewProc("GetCurrentPackageFullName")
	if proc.Find() != nil {
		return false
	}
	var n uint32
	r, _, _ := proc.Call(uintptr(unsafe.Pointer(&n)), 0)
	const tooSmall = 122 // ERROR_INSUFFICIENT_BUFFER: there is a package name, longer than no room
	return r == tooSmall
}
