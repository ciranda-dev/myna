// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"testing"

	"github.com/wailsapp/wails/v3/pkg/application"
)

func TestWindowOpensOnTheLastTheme(t *testing.T) {
	dir := t.TempDir()
	if got := windowBackground(dir); got != darkBackground {
		t.Fatalf("first start = %v, want dark", got)
	}
	var painted []application.RGBA
	life := &AppService{dir: dir, paint: func(bg application.RGBA) { painted = append(painted, bg) }}
	if err := life.SetLight(true); err != nil {
		t.Fatal(err)
	}
	if got := windowBackground(dir); got != lightBackground {
		t.Fatalf("after light = %v, want light", got)
	}
	if err := life.SetLight(false); err != nil {
		t.Fatal(err)
	}
	if got := windowBackground(dir); got != darkBackground {
		t.Fatalf("after dark = %v, want dark", got)
	}
	if len(painted) != 2 || painted[0] != lightBackground || painted[1] != darkBackground {
		t.Fatalf("painted %v", painted)
	}
}
