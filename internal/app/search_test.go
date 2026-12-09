// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"strings"
	"testing"
)

func TestSearchMatchesLikeTheWindow(t *testing.T) {
	p := Post{Title: "Why cats land on their feet, οδός", Description: "Um vídeo sobre decisões.", Tags: []string{"gatos"},
		Media: []Media{{Name: "cats-final.mp4"}}, Targets: []Target{{AccountID: "a1", Platform: "youtube"}, {AccountID: "f1", Platform: "facebook"}}}
	names := searchNames([]Account{{ID: "a1", Name: "Faz Sentido"}})
	for q, want := range map[string]bool{
		"CATS":           true,
		"video decisoes": true,
		"VÍDEO":          true,
		"#gatos":         true,
		"gatos":          true,
		"final.mp4":      true,
		"faz  sentido":   true,
		"youtube":        true,
		"YouTube cats":   true,
		"pages":          true,
		"ΟΔΟΣ":           true,
		"cats tiktok":    false,
		"dogs":           false,
		"#cats":          false,
	} {
		if got := matches(p, strings.Fields(fold(q)), names); got != want {
			t.Errorf("%q: %v, want %v", q, got, want)
		}
	}
}
