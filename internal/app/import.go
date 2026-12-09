// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type ImportItem struct {
	Index    int       `json:"index"`
	Source   string    `json:"source"`
	Post     NewPost   `json:"post"`
	Problems []Problem `json:"problems"`
	// Unused lists the fields of the file Myna does not use, with why.
	Unused []string `json:"unused"`
}

type ImportPreview struct {
	Items []ImportItem `json:"items"`
}

// importNotUsed are fields of the owner's upload.json that no platform API takes, and why.
var importNotUsed = map[string]string{
	"tiktok_caption":                  "TikTok's API takes no caption for drafts; add it in the TikTok app",
	"pinned_comment":                  "YouTube's API cannot pin a comment",
	"age_restricted":                  "YouTube's API cannot set an age restriction",
	"altered_or_synthetic_disclosure": "set Altered or synthetic content on the YouTube destination",
	"title_options":                   "only title is used",
	"suggested_publish_slot":          "choose the time in the batch schedule",
	"best_cover_frame_seconds":        "choose the thumbnail in the window",
	"channel":                         "the destinations are Myna accounts",
	"handle":                          "the destinations are Myna accounts",
	"channel_note":                    "kept in your file only",
	"qa":                              "kept in your file only",
}

// ImportBatch reads a JSON file (one item or a list) or a folder of videos with an optional <name>.json beside
// each, and returns the items as posts to check before PublishBatch. Paths are relative to the file's folder.
// accountIDs are the destinations of items that name none.
func (s *PostService) ImportBatch(path string, accountIDs []string) (*ImportPreview, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	type source struct {
		name, dir string
		raw       json.RawMessage
	}
	var sources []source
	switch {
	case fi.IsDir() && fileExists(filepath.Join(path, "upload.json")):
		path = filepath.Join(path, "upload.json")
		fallthrough
	case !fi.IsDir():
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		b = bytes.TrimSpace(b)
		var list []json.RawMessage
		if bytes.HasPrefix(b, []byte("[")) {
			if err := json.Unmarshal(b, &list); err != nil {
				return nil, fmt.Errorf("myna: %s is not valid JSON: %w", filepath.Base(path), err)
			}
		} else {
			list = []json.RawMessage{b}
		}
		for _, raw := range list {
			sources = append(sources, source{filepath.Base(path), filepath.Dir(path), raw})
		}
	default:
		entries, err := os.ReadDir(path)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			ext := strings.ToLower(filepath.Ext(e.Name()))
			if e.IsDir() || !slices.Contains([]string{".mp4", ".mov", ".m4v", ".webm"}, ext) {
				continue
			}
			raw, _ := json.Marshal(map[string]string{"file": e.Name()})
			if b, err := os.ReadFile(filepath.Join(path, strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))+".json")); err == nil {
				var fields map[string]any
				if err := json.Unmarshal(b, &fields); err != nil {
					return nil, fmt.Errorf("myna: the JSON beside %s is not valid: %w", e.Name(), err)
				}
				fields["file"] = e.Name()
				raw, _ = json.Marshal(fields)
			}
			sources = append(sources, source{e.Name(), path, raw})
		}
		if len(sources) == 0 {
			return nil, errors.New("myna: the folder has no videos")
		}
	}
	accounts, err := s.platforms.Accounts()
	if err != nil {
		return nil, err
	}
	device, err := s.device()
	if err != nil {
		return nil, err
	}
	out := &ImportPreview{}
	for i, src := range sources {
		it := importItem(src.raw, src.dir, accountIDs, accounts)
		it.Index, it.Source = i, src.name
		if _, err := s.prepare(it.Post, device, s.clock()); err != nil {
			var pe *PublishError
			if !errors.As(err, &pe) {
				return nil, err
			}
			it.Problems = append(it.Problems, pe.Problems...)
		}
		out.Items = append(out.Items, it)
	}
	return out, nil
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func importItem(raw json.RawMessage, dir string, defaults []string, accounts []Account) ImportItem {
	it := ImportItem{Problems: []Problem{}, Unused: []string{}}
	var f map[string]any
	if err := json.Unmarshal(raw, &f); err != nil {
		it.Problems = append(it.Problems, Problem{Field: "item", Code: "invalid_item", Message: "This item is not a JSON object."})
		return it
	}
	str := func(key string) string {
		s, _ := f[key].(string)
		delete(f, key)
		return s
	}
	local := func(p string) string {
		if p == "" || filepath.IsAbs(p) {
			return p
		}
		return filepath.Join(dir, p)
	}
	n := &it.Post
	if file := local(str("file")); file != "" {
		n.Media = []string{file}
	}
	n.Title, n.Description, n.Language = str("title"), str("description"), str("language")
	n.Tags, _ = asList(f["tags"])
	delete(f, "tags")
	for _, key := range []string{"scheduleAt", "schedule_at"} {
		if v := str(key); v != "" {
			at, err := time.Parse(time.RFC3339, v)
			if err != nil {
				it.Problems = append(it.Problems, Problem{Field: "scheduleAt", Code: "invalid_time", Message: key + " needs a date and time like 2026-12-04T18:00:00-03:00."})
				continue
			}
			at = at.UTC()
			n.ScheduleAt = &at
		}
	}
	youtube := map[string]any{}
	if v := local(str("thumbnail")); v != "" {
		youtube["thumbnail"] = v
	}
	if v := str("category"); v != "" {
		for _, f := range youtubeDescription.Fields {
			for _, o := range f.Options {
				if f.Key == "categoryId" && (strings.EqualFold(o.Label, v) || o.Value == v) {
					youtube["categoryId"] = o.Value
				}
			}
		}
		if youtube["categoryId"] == nil {
			it.Problems = append(it.Problems, Problem{Field: "category", Code: "invalid_option", Message: "YouTube has no category " + v + "."})
		}
	}
	if v := str("license"); v != "" {
		youtube["license"] = map[string]string{"standard": "youtube", "youtube": "youtube", "creative_commons": "creativeCommon", "creativeCommon": "creativeCommon"}[v]
	}
	if v := str("visibility"); v != "" {
		youtube["privacyStatus"] = v
	}
	for from, to := range map[string]string{"made_for_kids": "selfDeclaredMadeForKids", "allow_embedding": "embeddable",
		"notify_subscribers": "notifySubscribers", "contains_synthetic_media": "containsSyntheticMedia"} {
		if v, ok := f[from]; ok {
			youtube[to] = v
			delete(f, from)
		}
	}
	ids := defaults
	if v, ok := f["destinations"]; ok {
		ids, _ = asList(v)
		delete(f, "destinations")
	}
	for i, id := range ids {
		t := Target{ID: fmt.Sprintf("t%d", i+1), AccountID: id}
		if j := slices.IndexFunc(accounts, func(a Account) bool { return a.ID == id }); j >= 0 && accounts[j].Platform == "youtube" {
			t.Options = youtube
		}
		n.Targets = append(n.Targets, t)
	}
	for _, key := range slices.Sorted(maps.Keys(f)) {
		why := importNotUsed[key]
		if why == "" {
			why = "Myna does not know this field"
		}
		it.Unused = append(it.Unused, key+": "+why)
	}
	return it
}
