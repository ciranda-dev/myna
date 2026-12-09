// SPDX-License-Identifier: AGPL-3.0-only

package filelock

import "errors"

var ErrLocked = errors.New("myna: another Myna uses this data folder")
