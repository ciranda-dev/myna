// SPDX-License-Identifier: AGPL-3.0-only

//go:build !windows

package oauth

import (
	"errors"
	"syscall"
)

// PortInUse reports whether listening failed because another socket holds the port.
func PortInUse(err error) bool { return errors.Is(err, syscall.EADDRINUSE) }
