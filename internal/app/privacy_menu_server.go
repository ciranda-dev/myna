// SPDX-License-Identifier: AGPL-3.0-only

//go:build server

package app

import "github.com/wailsapp/wails/v3/pkg/application"

// viewMenu does nothing in server mode, which has no menu bar.
func (s *PrivacyService) viewMenu(*application.App) {}
