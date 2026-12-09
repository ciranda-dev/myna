// SPDX-License-Identifier: AGPL-3.0-only

package secret

import "errors"

var (
	ErrNotFound  = errors.New("myna: not found in the keychain")
	ErrCancelled = errors.New("myna: cancelled")
	ErrNoTouchID = errors.New("myna: Touch ID cannot be used now")
)
