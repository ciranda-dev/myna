// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"fmt"
	"strings"
)

// MediaRule limits the files of one kind of post, chosen by the options in When; zero means no known limit.
type MediaRule struct {
	When string `json:"when,omitempty"`
	// Name starts a sentence about this kind of post: "An Instagram Story".
	Name       string  `json:"name"`
	Min        int     `json:"min"`
	Max        int     `json:"max"`
	MinSeconds int     `json:"minSeconds"`
	MaxSeconds int     `json:"maxSeconds"`
	MaxBytes   int64   `json:"maxBytes"`
	MinRatio   float64 `json:"minRatio"`
	MaxRatio   float64 `json:"maxRatio"`
	// Fix follows a wrong number of files, such as "Choose Carousel to post several videos."
	Fix string `json:"fix,omitempty"`
	// NoCaption is a kind of post that shows no caption, such as a Story, so its length is not checked.
	NoCaption bool `json:"noCaption,omitempty"`
}

func (d Description) captioned(opts map[string]any) bool {
	for _, r := range d.Rules {
		if r.NoCaption && holds(r.When, opts) {
			return false
		}
	}
	return true
}

// rulesProblem says in one sentence why the files do not fit the kind of post the options choose, or nothing.
func (d Description) rulesProblem(files []Media, opts map[string]any) string {
	for _, r := range d.Rules {
		if !holds(r.When, opts) {
			continue
		}
		n := len(files)
		switch {
		case r.Max == 1 && n > 1:
			return strings.TrimSpace(fmt.Sprintf("%s has one video, and this post has %d. %s", r.Name, n, r.Fix))
		case r.Min > 0 && n < r.Min, r.Max > 0 && n > r.Max:
			return strings.TrimSpace(fmt.Sprintf("%s has %d to %d videos, and this post has %d. %s", r.Name, r.Min, r.Max, n, r.Fix))
		}
		for _, m := range files {
			if m.Kind != "video" {
				continue
			}
			name := "this video"
			if n > 1 {
				name = m.Name
			}
			ratio := 0.0
			if m.Height > 0 {
				ratio = float64(m.Width) / float64(m.Height)
			}
			switch {
			case m.Duration > 0 && r.MaxSeconds > 0 && (m.Duration < float64(r.MinSeconds) || m.Duration > float64(r.MaxSeconds)):
				return fmt.Sprintf("%s takes videos of %s to %s, and %s is %s.", r.Name, spanWords(r.MinSeconds), spanWords(r.MaxSeconds), name, playerTime(m.Duration))
			case r.MaxBytes > 0 && m.Size > r.MaxBytes:
				return fmt.Sprintf("%s takes videos up to %d MB, and %s is %d MB.", r.Name, r.MaxBytes/1_000_000, name, (m.Size+999_999)/1_000_000)
			case ratio > 0 && (r.MinRatio > 0 && ratio < r.MinRatio || r.MaxRatio > 0 && ratio > r.MaxRatio):
				return fmt.Sprintf("%s takes videos from %s to %s, width to height, and %s is %d × %d.", r.Name, ratioWords(r.MinRatio), ratioWords(r.MaxRatio), name, m.Width, m.Height)
			}
		}
	}
	return ""
}

func spanWords(s int) string {
	n, unit := s, "second"
	if s >= 60 && s%60 == 0 {
		n, unit = s/60, "minute"
	}
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}

// playerTime keeps the hundredths that put a length past a limit: 1:00.3.
func playerTime(f float64) string {
	c := int(f*100 + 0.5)
	s := fmt.Sprintf("%d:%02d", c/6000, c/100%60)
	if c%100 != 0 {
		s += strings.TrimRight(fmt.Sprintf(".%02d", c%100), "0")
	}
	return s
}

func ratioWords(r float64) string {
	if r >= 1 {
		return fmt.Sprintf("%.3g:1", r)
	}
	return fmt.Sprintf("1:%.3g", 1/r)
}
