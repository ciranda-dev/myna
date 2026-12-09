// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"embed"

	"github.com/ciranda-dev/myna/internal/app"
)

var (
	//go:embed all:frontend/dist
	frontend embed.FS
	//go:embed build/appicon.png
	icon []byte
	//go:embed build/tray/mynaTemplate@2x.png
	trayTemplate []byte
	//go:embed build/tray/mynaActiveTemplate@2x.png
	trayActiveTemplate []byte
	//go:embed build/tray/myna-color-32.png
	trayColor []byte
	//go:embed build/tray/myna-color-active-32.png
	trayActiveColor []byte
)

func main() {
	app.Run(app.Assets{
		Frontend:           frontend,
		Icon:               icon,
		TrayTemplate:       trayTemplate,
		TrayActiveTemplate: trayActiveTemplate,
		TrayColor:          trayColor,
		TrayActiveColor:    trayActiveColor,
	})
}
