// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"unicode/utf8"
)

// words are the window's language for what Go shows by itself: the tray, notifications and the quit question. The
// window sends them as the English text with {name} for what changes; Myna speaks English until it does.
var words atomic.Pointer[wordTable]

type wordTable struct {
	exact    map[string]string
	patterns []wordPattern
}

type wordPattern struct {
	from  string
	rx    *regexp.Regexp
	names []string
	to    string
	fixed int
}

var (
	placeholder = regexp.MustCompile(`\{(\w+)\}`)
	saidAgain   = regexp.MustCompile(` .*[.!?]$`)
)

func setWords(m map[string]string) {
	w := &wordTable{exact: map[string]string{}}
	for from, to := range m {
		if !placeholder.MatchString(from) {
			w.exact[from] = to
			continue
		}
		p := wordPattern{from: from, to: to, fixed: utf8.RuneCountInString(placeholder.ReplaceAllString(from, ""))}
		var rx strings.Builder
		last := 0
		for _, loc := range placeholder.FindAllStringSubmatchIndex(from, -1) {
			rx.WriteString(regexp.QuoteMeta(from[last:loc[0]]) + `([\s\S]+?)`)
			p.names = append(p.names, from[loc[2]:loc[3]])
			last = loc[1]
		}
		rx.WriteString(regexp.QuoteMeta(from[last:]))
		p.rx = regexp.MustCompile("^" + rx.String() + "$")
		w.patterns = append(w.patterns, p)
	}
	// the most fixed text wins, as in the window
	slices.SortFunc(w.patterns, func(a, b wordPattern) int { return cmp.Or(b.fixed-a.fixed, strings.Compare(a.from, b.from)) })
	words.Store(w)
}

// say is text in the window's language, or text itself when the window has no words for it.
func say(text string) string {
	return sayIn(words.Load(), text, 0)
}

func sayIn(w *wordTable, text string, depth int) string {
	if w == nil || text == "" {
		return text
	}
	if s, ok := w.exact[text]; ok {
		return s
	}
	for _, p := range w.patterns {
		m := p.rx.FindStringSubmatch(text)
		if m == nil {
			continue
		}
		args := map[string]string{}
		for i, name := range p.names {
			args[name] = m[i+1]
			// a name or a title stays as it is; only a sentence of Go's is said again
			if depth < 3 && saidAgain.MatchString(m[i+1]) {
				args[name] = sayIn(w, m[i+1], depth+1)
			}
		}
		return placeholder.ReplaceAllStringFunc(p.to, func(s string) string {
			if v, ok := args[s[1:len(s)-1]]; ok {
				return v
			}
			return s
		})
	}
	return text
}
