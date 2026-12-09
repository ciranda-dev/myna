// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"fmt"
	"log"
	"os"
	"os/exec"

	"golang.org/x/sys/windows"
)

// The Windows build has no console of its own, so a command run in a terminal joins that terminal's.
func attachConsole() {
	attach := windows.NewLazySystemDLL("kernel32.dll").NewProc("AttachConsole")
	if r, _, _ := attach.Call(^uintptr(0)); r == 0 {
		return
	}
	reopen(&os.Stdin, windows.STD_INPUT_HANDLE, "CONIN$", os.O_RDONLY)
	reopen(&os.Stdout, windows.STD_OUTPUT_HANDLE, "CONOUT$", os.O_WRONLY)
	reopen(&os.Stderr, windows.STD_ERROR_HANDLE, "CONOUT$", os.O_WRONLY)
	log.SetOutput(os.Stderr)
}

// replaced keeps the files reopen swapped out, so their finalizers never close a handle still in use.
var replaced []*os.File

// reopen points f at the standard handle once the console is there. Go made os.Stdout and the others when the
// process started, before it had a console: with no handle then, f takes the console's; with the same handle, now a
// console, f is made again so Go writes UTF-16 to it. A handle the caller redirected to a file or a pipe stays.
func reopen(f **os.File, std uint32, name string, flag int) {
	h, err := windows.GetStdHandle(std)
	if err != nil || h == 0 || h == windows.InvalidHandle {
		if c, err := os.OpenFile(name, flag, 0); err == nil {
			*f = c
		}
		return
	}
	var mode uint32
	switch old := (*f).Fd(); {
	case old == 0 || old == uintptr(windows.InvalidHandle):
	case old == uintptr(h) && windows.GetConsoleMode(h, &mode) == nil:
		replaced = append(replaced, *f)
	default:
		return
	}
	*f = os.NewFile(uintptr(h), name)
}

// openWindow starts this program again without the console's arguments: myna.com waits for what it starts, so the
// window must not be that process.
func openWindow() {
	exe, err := os.Executable()
	if err == nil {
		err = exec.Command(exe, os.Args[1:]...).Start()
	}
	if err != nil {
		attachConsole()
		fmt.Fprintf(os.Stderr, "myna: the window could not open: %v\n", err)
		os.Exit(1)
	}
	os.Exit(0)
}
