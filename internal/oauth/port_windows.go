// SPDX-License-Identifier: AGPL-3.0-only

package oauth

import (
	"errors"

	"golang.org/x/sys/windows"
)

// PortInUse reports whether listening failed because another socket holds the port.
func PortInUse(err error) bool { return errors.Is(err, windows.WSAEADDRINUSE) }
