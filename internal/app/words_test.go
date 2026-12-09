// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"encoding/json"
	"os"
	"regexp"
	"testing"
)

func TestSay(t *testing.T) {
	t.Cleanup(func() { words.Store(nil) })
	if got := say("Open Myna"); got != "Open Myna" {
		t.Fatalf("no words: %q", got)
	}
	setWords(map[string]string{
		"Open Myna":                                     "Abrir o Myna",
		"Review waiting posts ({review})":               "Revisar posts em espera ({review})",
		"Reconnect {name} ({name2})":                    "Reconectar {name} ({name2})",
		"{name} on {platform} needs to be reconnected.": "{name} no {platform} precisa ser reconectada.",
		"Sat": "sáb.",
	})
	for in, want := range map[string]string{
		"Open Myna":                                  "Abrir o Myna",
		"Review waiting posts (3)":                   "Revisar posts em espera (3)",
		"Reconnect Open Myna (YouTube)":              "Reconectar Open Myna (YouTube)",
		"Studio on YouTube needs to be reconnected.": "Studio no YouTube precisa ser reconectada.",
		"Something Go says":                          "Something Go says",
	} {
		if got := say(in); got != want {
			t.Errorf("say(%q) = %q, want %q", in, got, want)
		}
	}
}

// What Go shows by itself reads in the window's language with the real Portuguese words, and text Myna did not
// write (a title, an account, a platform's error) stays as it is.
func TestSayWithTheWindowsWords(t *testing.T) {
	src, err := os.ReadFile("../../frontend/src/i18n/go/pt-BR.ts")
	if err != nil {
		t.Fatal(err)
	}
	table := map[string]string{}
	for _, m := range regexp.MustCompile(`(?m)^  (".*?[^\\]"): (".*"),?$`).FindAllStringSubmatch(string(src), -1) {
		var from, to string
		if json.Unmarshal([]byte(m[1]), &from) != nil || json.Unmarshal([]byte(m[2]), &to) != nil {
			t.Fatalf("bad line %q", m[0])
		}
		table[from] = to
	}
	setWords(table)
	t.Cleanup(func() { words.Store(nil) })
	for _, in := range []string{
		"“Cats and dogs” failed on TikTok.",
		"“Cats and dogs” is on YouTube.",
		"Follow-up: “Cats” is scheduled on X.",
		"Myna 0.2.0 is ready",
		"Restart to update.",
		"Your devices cannot sync",
		"3 posts are scheduled and need Myna open. Quit anyway?",
		"Uploading 2",
		"1 account to reconnect",
		"Sync with platforms",
		"New from YouTube: 2",
	} {
		if got := say(in); got == in {
			t.Errorf("say(%q) stayed English", in)
		}
	}
	if got := say("“Cats and dogs” failed on TikTok."); !regexp.MustCompile("“Cats and dogs”").MatchString(got) {
		t.Errorf("the title changed: %q", got)
	}
	for _, in := range []string{"The access token expired or was revoked by the user", "Daily quota exceeded on project 1234", "Rock and Roll"} {
		if got := say(in); got != in {
			t.Errorf("say(%q) = %q, want it unchanged", in, got)
		}
	}
}
