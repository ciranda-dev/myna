// SPDX-License-Identifier: AGPL-3.0-only

//go:build !server

package app

import (
	"runtime"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// viewMenu adds Privacy Screen to the View menu of the Mac's default menu bar, without Wails' Help menu.
func (s *PrivacyService) viewMenu(app *application.App) {
	if runtime.GOOS != "darwin" {
		return
	}
	menu := application.DefaultApplicationMenu()
	// Wails' own Help menu loads wails.io into Myna's window.
	if help := menu.FindByLabel("Help"); help != nil {
		menu.RemoveMenuItem(help)
	}
	if view := menu.FindByLabel("View"); view != nil && view.GetSubmenu() != nil {
		p, _ := s.Privacy()
		view.GetSubmenu().AddSeparator()
		item := view.GetSubmenu().AddCheckbox("Privacy Screen", p.Screen).SetAccelerator("CmdOrCtrl+Shift+P")
		item.OnClick(func(*application.Context) { s.toggleScreen() })
		app.Event.On("privacy", func(*application.CustomEvent) {
			if p, err := s.Privacy(); err == nil {
				item.SetChecked(p.Screen)
			}
		})
	}
	app.Menu.Set(menu)
}
