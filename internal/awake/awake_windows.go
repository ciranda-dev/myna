// SPDX-License-Identifier: AGPL-3.0-only

package awake

import (
	"runtime"
	"sync"

	"golang.org/x/sys/windows"
)

const (
	esContinuous     = 0x80000000
	esSystemRequired = 0x00000001
)

var awake struct {
	once sync.Once
	on   chan bool
}

// Keep stops Windows from going to sleep on its own while Myna has work pending. The state belongs to a
// thread, so one locked goroutine sets it.
func Keep(on bool) {
	awake.once.Do(func() {
		awake.on = make(chan bool)
		proc := windows.NewLazySystemDLL("kernel32.dll").NewProc("SetThreadExecutionState")
		go func() {
			runtime.LockOSThread()
			for on := range awake.on {
				state := uintptr(esContinuous)
				if on {
					state |= esSystemRequired
				}
				proc.Call(state)
			}
		}()
	})
	awake.on <- on
}
