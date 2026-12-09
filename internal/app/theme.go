// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// The --bg of each theme in frontend/src/styles/tokens.css.
var (
	darkBackground  = application.NewRGB(8, 12, 22)
	lightBackground = application.NewRGB(246, 247, 251)
)

type windowTheme struct {
	Light bool `json:"light"`
}

// windowBackground is the colour of the theme the window last showed, so it opens without a flash of the other one.
func windowBackground(dir string) application.RGBA {
	var t windowTheme
	if b, err := os.ReadFile(filepath.Join(dir, "window.json")); err == nil && json.Unmarshal(b, &t) == nil && t.Light {
		return lightBackground
	}
	return darkBackground
}

// SetLight is called by the window whenever its theme resolves, also when "System" follows the computer.
func (s *AppService) SetLight(light bool) error {
	bg := darkBackground
	if light {
		bg = lightBackground
	}
	if s.paint != nil {
		s.paint(bg)
	}
	b, err := json.Marshal(windowTheme{Light: light})
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(s.dir, "window.json"), b)
}
