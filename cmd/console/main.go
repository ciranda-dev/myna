// SPDX-License-Identifier: AGPL-3.0-only

// Command console is myna.com, the console program next to myna.exe on Windows. PowerShell and cmd run it for
// "myna" (PATHEXT puts .COM before .EXE) and wait for it, which they do not for myna.exe, a window program: myna.com
// runs myna.exe in the same console with the same arguments and gives back its exit code. myna.exe tells a command
// from the window, so a command added later needs no new myna.com.
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
)

func main() {
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "myna: %v\n", err)
		os.Exit(1)
	}
	os.Exit(run(filepath.Join(filepath.Dir(exe), "myna.exe"), os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// waits tells a command, which myna.com runs and waits for, from opening the window, which it starts and leaves.
func waits(args []string) bool {
	return len(args) > 0
}

func run(target string, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	cmd := exec.Command(target, args...)
	if !waits(args) {
		if err := cmd.Start(); err != nil {
			fmt.Fprintf(stderr, "myna: %v\n", err)
			return 1
		}
		_ = cmd.Process.Release()
		return 0
	}
	// myna.exe opens the window on its own when the first argument is no command, and myna.com returns at once
	cmd.Env = append(os.Environ(), "MYNA_CONSOLE=1")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	// Ctrl+C reaches myna.exe in the same console, which stops by itself: myna.com stays to give back its exit code
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)
	defer signal.Stop(interrupt)
	err := cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return max(exit.ExitCode(), 1)
	}
	if err != nil {
		fmt.Fprintf(stderr, "myna: %v\n", err)
		return 1
	}
	return 0
}
