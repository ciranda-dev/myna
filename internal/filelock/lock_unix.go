// SPDX-License-Identifier: AGPL-3.0-only

//go:build !windows

package filelock

import (
	"errors"
	"os"
	"syscall"
)

func Lock(f *os.File) error {
	err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return ErrLocked
	}
	return err
}
