// SPDX-License-Identifier: AGPL-3.0-only

//go:build !darwin && !windows && !linux

package awake

// Keep does nothing on systems Myna has no sleep control for yet.
func Keep(bool) {}
