// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestYouTubeOptionsAreChecked(t *testing.T) {
	var pic bytes.Buffer
	png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 16, 9)))
	thumb := writeTemp(t, "thumb.png", pic.Bytes())
	big := writeTemp(t, "big.png", append(pic.Bytes(), make([]byte, 3<<20)...))
	d := youtubeDescription
	for _, tc := range []struct {
		name  string
		in    map[string]any
		field string
	}{
		{"defaults", map[string]any{}, ""},
		{"all good", map[string]any{"privacyStatus": "unlisted", "tags": []any{"go", "two words"}, "categoryId": "27",
			"thumbnail": thumb, "recordingDate": "2026-11-30T10:00:00-03:00", "playlistId": "PL123", "embeddable": false}, ""},
		{"unknown option", map[string]any{"color": "red"}, "color"},
		{"bad enum", map[string]any{"privacyStatus": "friends"}, "privacyStatus"},
		{"toggle as text", map[string]any{"embeddable": "yes"}, "embeddable"},
		{"bad date", map[string]any{"recordingDate": "yesterday"}, "recordingDate"},
		{"tags too long", map[string]any{"tags": []string{strings.Repeat("a", 250), strings.Repeat("b", 250)}}, "tags"},
		{"tags not text", map[string]any{"tags": []any{1.0}}, "tags"},
		{"thumbnail missing", map[string]any{"thumbnail": thumb + "x"}, "thumbnail"},
		{"thumbnail too big", map[string]any{"thumbnail": big}, "thumbnail"},
		{"dynamic too long", map[string]any{"playlistId": strings.Repeat("p", 65)}, "playlistId"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, bad := d.check(tc.in)
			if tc.field == "" {
				if len(bad) > 0 {
					t.Fatalf("problems %v", bad)
				}
				if out["privacyStatus"] == nil || out["notifySubscribers"] != true || out["categoryId"] == nil {
					t.Fatalf("defaults missing: %v", out)
				}
				return
			}
			if bad[tc.field] == "" || len(bad) != 1 {
				t.Fatalf("want one problem on %s, got %v", tc.field, bad)
			}
		})
	}
	out, _ := d.check(map[string]any{"recordingDate": "2026-11-30T10:00:00-03:00", "tags": []any{" go ", ""}})
	if out["recordingDate"] != "2026-11-30T13:00:00Z" || !reflect.DeepEqual(out["tags"], []string{"go"}) {
		t.Fatalf("not normalized: %v", out)
	}
}

func TestTextAndNumberFields(t *testing.T) {
	d := Description{Name: "Test", Fields: []Field{
		{Key: "note", Label: "Note", Type: "longtext", Max: 5},
		{Key: "count", Label: "Count", Type: "number", Max: 10},
	}}
	for _, tc := range []struct {
		in  map[string]any
		bad string
	}{
		{map[string]any{"note": "hello", "count": 10.0}, ""},
		{map[string]any{"note": "hello!"}, "note"},
		{map[string]any{"note": 5.0}, "note"},
		{map[string]any{"count": 11.0}, "count"},
		{map[string]any{"count": "3"}, "count"},
	} {
		_, bad := d.check(tc.in)
		if (tc.bad == "") != (len(bad) == 0) || tc.bad != "" && bad[tc.bad] == "" {
			t.Errorf("%v: %v", tc.in, bad)
		}
	}
}

func TestDescriptionsAreComplete(t *testing.T) {
	for _, p := range registered {
		d := p.Describe()
		keys := len(d.Keys) == 2 && len(d.SignIn) == 0 || len(d.Keys) == 0 && len(d.SignIn) == 2
		if d.ID == "" || d.Name == "" || !keys || len(d.Setup) == 0 || len(d.Media) == 0 || d.Action == "" {
			t.Errorf("%s is missing something", d.ID)
		}
		if d.Links && d.LinkExample == "" {
			t.Errorf("%s has links but no example", d.ID)
		}
		for _, f := range d.Fields {
			if f.Key == "" || f.Label == "" || f.API == "" {
				t.Errorf("%s.%s is missing something", d.ID, f.Key)
			}
		}
		if _, err := json.Marshal(d); err != nil {
			t.Error(err)
		}
	}
	if len(youtubeDescription.LinkExample) != 28 {
		t.Fatal("a youtu.be link has 28 characters")
	}
}

func TestStoreRecords(t *testing.T) {
	s := &Store{dir: t.TempDir()}
	if ok, err := s.Get("post/a", &Post{}); ok || err != nil {
		t.Fatalf("missing: %v %v", ok, err)
	}
	for _, id := range []string{"a", "b"} {
		if err := s.Put("post/"+id, Post{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	all, err := s.List("post")
	if err != nil || len(all) != 2 {
		t.Fatalf("list %v %v", all, err)
	}
	if err := s.Delete("post/a"); err != nil {
		t.Fatal(err)
	}
	var p Post
	if ok, _ := s.Get("post/b", &p); !ok || p.ID != "b" {
		t.Fatal("b is gone")
	}
	for _, key := range []string{"../x", "Post/A", "a//b", ""} {
		if err := s.Put(key, 1); err == nil {
			t.Errorf("key %q was taken", key)
		}
	}
}

func TestMediaProblemSaysWhyInOneSentence(t *testing.T) {
	video := func(typ string, seconds float64) Media {
		return Media{Kind: "video", Type: typ, Size: 1 << 20, Duration: seconds}
	}
	picture := func(typ string) Media { return Media{Kind: "image", Type: typ, Size: 1 << 20} }
	pictures := func(n int) []Media {
		out := make([]Media, n)
		for i := range out {
			out[i] = picture("image/jpeg")
		}
		return out
	}
	for _, c := range []struct {
		d     Description
		files []Media
		want  string
	}{
		{youtubeDescription, []Media{picture("image/png")}, "YouTube takes only videos."},
		{tiktokDescription, []Media{picture("image/jpeg")}, "TikTok takes only videos."},
		{linkedinDescription, []Media{video("video/webm", 60)}, "LinkedIn takes MP4 videos, not WebM."},
		{linkedinPagesDescription, []Media{picture("image/webp")}, "LinkedIn Pages takes JPEG and PNG pictures, not WebP."},
		{linkedinDescription, []Media{video("video/mp4", 2)}, "LinkedIn takes videos of 3 seconds to 30 minutes, and this one is 0:02."},
		{linkedinDescription, pictures(21), "LinkedIn takes up to 20 pictures in a post, and this one has 21."},
		{blueskyDescription, []Media{video("video/mp4", 661)}, "Bluesky takes videos up to 10 minutes, and this one is 11:01."},
		{blueskyDescription, []Media{video("video/mp4", 600.3)}, "Bluesky takes videos up to 10 minutes, and this one is 10:01."},
		{blueskyDescription, []Media{video("video/mp4", 600)}, ""},
		{linkedinDescription, []Media{video("video/mp4", 2.9)}, "LinkedIn takes videos of 3 seconds to 30 minutes, and this one is 0:02."},
		{blueskyDescription, pictures(5), "Bluesky takes up to 4 pictures in a post, and this one has 5."},
		{xDescription, []Media{video("video/webm", 60)}, "X takes MP4 and MOV videos, not WebM."},
		{xDescription, pictures(4), ""},
		{tiktokDescription, []Media{{Kind: "video", Type: "video/mp4", Size: 5 << 30}}, "TikTok takes files up to 4 GB."},
		{Description{Name: "Clip", Media: []string{"video"}, MinSeconds: 3}, []Media{video("video/mp4", 2)}, "Clip takes videos of at least 3 seconds, and this one is 0:02."},
	} {
		if got, _ := c.d.mediaProblem(c.files); got != c.want {
			t.Errorf("%s: got %q, want %q", c.d.Name, got, c.want)
		}
	}
	for _, p := range registered {
		d := p.Describe()
		if got, _ := d.mediaProblem([]Media{video("video/mp4", 60)}); got != "" {
			t.Errorf("%s refuses a one-minute MP4: %s", d.Name, got)
		}
	}
}

func TestLimitsCountAsEachPlatformCounts(t *testing.T) {
	if n := (Limit{UTF16: true}).length("😷a"); n != 3 {
		t.Errorf("TikTok counts an emoji as 2 UTF-16 units, got %d", n)
	}
	if n := (Limit{Graphemes: true}).length("👍🏽 é"); n != 3 {
		t.Errorf("Bluesky counts graphemes, got %d", n)
	}
	if n := (Limit{}).length("😷a"); n != 2 {
		t.Errorf("characters, got %d", n)
	}
}

// The window says the same sentences (frontend/test/fit.test.ts reads this file): go test -run TestMediaSentences -update.
func TestMediaSentencesMatchTheWindow(t *testing.T) {
	file := func(kind, typ string, size int64, seconds float64) Media {
		return Media{Kind: kind, Type: typ, Size: size, Duration: seconds}
	}
	sets := [][]Media{
		{file("image", "image/jpeg", 1e6, 0)},
		{file("image", "image/webp", 1e6, 0)},
		slices.Repeat([]Media{file("image", "image/png", 1e6, 0)}, 5),
		slices.Repeat([]Media{file("image", "image/png", 1e6, 0)}, 21),
		{file("video", "video/mp4", 1e6, 60)},
		{file("video", "video/quicktime", 1e6, 60)},
		{file("video", "video/webm", 1e6, 60)},
		{file("video", "video/mp4", 1e6, 2.9)},
		{file("video", "video/mp4", 1e6, 900.4)},
		{file("video", "video/mp4", 1e6, 2400)},
		{file("video", "video/mp4", 6<<30, 60)},
		{file("video", "video/mp4", 400e6, 60)},
	}
	type limits struct {
		Name       string   `json:"name"`
		Media      []string `json:"media"`
		MediaNote  string   `json:"mediaNote,omitempty"`
		Types      []string `json:"types"`
		MaxBytes   int64    `json:"maxBytes"`
		Pictures   int      `json:"pictures"`
		MinSeconds int      `json:"minSeconds"`
		MaxSeconds int      `json:"maxSeconds"`
	}
	type sentence struct {
		Platform limits  `json:"platform"`
		Files    []Media `json:"files"`
		Want     string  `json:"want"`
	}
	var all []sentence
	for _, p := range registered {
		d := p.Describe()
		for _, typ := range d.Types {
			if typeNames[typ] == "" || !slices.Contains(d.Media, strings.Split(typ, "/")[0]) {
				t.Errorf("%s: type %s has no name or kind", d.Name, typ)
			}
		}
		for _, files := range sets {
			why, _ := d.mediaProblem(files)
			all = append(all, sentence{limits{d.Name, d.Media, d.MediaNote, d.Types, d.MaxBytes, d.Pictures, d.MinSeconds, d.MaxSeconds}, files, why})
		}
	}
	got, _ := json.Marshal(all)
	path := filepath.Join("testdata", "media-sentences.json")
	if *update {
		if err := os.WriteFile(path, append(got, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil || string(want) != string(got)+"\n" {
		t.Fatal("the media sentences changed: run go test -run TestMediaSentences -update, then npm test in frontend")
	}
}
