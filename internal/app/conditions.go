// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"fmt"
	"strings"
)

// Hint is a line the window shows while When holds. Stop makes it a problem that keeps the post from going out.
type Hint struct {
	When  string     `json:"when,omitempty"`
	Text  string     `json:"text"`
	Stop  bool       `json:"stop,omitempty"`
	Links []HintLink `json:"links,omitempty"`
}

// HintLink makes the words Text of a hint a link.
type HintLink struct {
	Text string `json:"text"`
	URL  string `json:"url"`
}

// holds tells whether every key=value of a condition matches the options; an option not set reads as false.
func holds(cond string, opts map[string]any) bool {
	if cond == "" {
		return true
	}
	for _, c := range strings.Split(cond, ",") {
		k, want, _ := strings.Cut(c, "=")
		got := "false"
		if v, ok := opts[k]; ok {
			got = fmt.Sprint(v)
		}
		if got != want {
			return false
		}
	}
	return true
}

// conditions drops the options of the fields not shown, then reports the choices the schema refuses.
func (d Description) conditions(out map[string]any, bad map[string]string) {
	for _, f := range d.Fields {
		if !holds(f.When, out) {
			delete(out, f.Key)
			delete(bad, f.Key)
		}
	}
	for _, f := range d.Fields {
		v, set := out[f.Key]
		if !holds(f.When, out) || bad[f.Key] != "" {
			continue
		}
		switch {
		case f.Required && !set:
			bad[f.Key] = "Choose " + strings.ToLower(f.Label[:1]) + f.Label[1:]
		case f.Off != "" && v == true && holds(f.Off, out):
			bad[f.Key] = f.OffWhy
		}
		for _, o := range f.Options {
			if o.Value == v && o.Off != "" && holds(o.Off, out) {
				bad[f.Key] = o.OffWhy
			}
		}
		for _, n := range f.Notes {
			if n.Stop && holds(n.When, out) {
				bad[f.Key] = n.Text
			}
		}
	}
}
