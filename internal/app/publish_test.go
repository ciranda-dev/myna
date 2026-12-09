// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/png"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPublishListsEveryProblem(t *testing.T) {
	h := newHarness(t)
	later := start.Add(time.Hour)
	past := start.Add(-time.Hour)
	soon := start.Add(30 * time.Second)
	expires := start.Add(30 * time.Minute)
	h.store.Put("account/a-exp", Account{ID: "a-exp", Platform: "vid", Name: "Exp", Connected: true, ExpiresAt: &expires})
	h.store.Put("account/a-off", Account{ID: "a-off", Platform: "vid", Name: "Off"})
	video2 := writeTemp(t, "b.mp4", tinyMP4(1, 1, false, false, false))
	var pic bytes.Buffer
	png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 2, 2)))
	photo := writeTemp(t, "p.png", pic.Bytes())
	base := func() NewPost { return h.withFollower("{link}", 0) }
	for _, tc := range []struct {
		name   string
		change func(n *NewPost)
		target string
		field  string
		says   string
	}{
		{"no destination", func(n *NewPost) { n.Targets = nil }, "", "targets", "at least one"},
		{"missing file", func(n *NewPost) { n.Media = []string{h.media + "x"} }, "", "media", ""},
		{"two videos", func(n *NewPost) { n.Media = append(n.Media, video2) }, "yt", "media", "Vid takes one video per post"},
		{"video and picture", func(n *NewPost) { n.Media = append(n.Media, photo) }, "", "media", "videos or pictures, not both"},
		{"picture on a video platform", func(n *NewPost) { n.Media = []string{photo} }, "yt", "media", "Vid takes only videos."},
		{"no account", func(n *NewPost) { n.Targets[0].AccountID = "nope" }, "yt", "accountId", "Choose an account"},
		{"disconnected", func(n *NewPost) { n.Targets[0].AccountID = "a-off" }, "yt", "accountId", "Reconnect Off on Vid"},
		{"login ends first", func(n *NewPost) { n.Targets[0].AccountID = "a-exp"; n.ScheduleAt = &later }, "yt", "accountId", "ends on"},
		{"no title", func(n *NewPost) { n.Title = "" }, "yt", "title", "write a title"},
		{"long title", func(n *NewPost) { n.Title = strings.Repeat("a", 101) }, "yt", "title", "has 101 characters and Vid takes 100"},
		{"long description", func(n *NewPost) { n.Description = strings.Repeat("a", 501) }, "yt", "description", "has 501 characters and Vid takes 500"},
		{"past", func(n *NewPost) { n.ScheduleAt = &past }, "yt", "scheduleAt", "at least a minute"},
		{"under a minute", func(n *NewPost) { n.Targets[0].ScheduleAt = &soon }, "yt", "scheduleAt", "at least a minute"},
		{"cannot schedule", func(n *NewPost) {
			n.Targets = append(n.Targets, Target{ID: "t2", AccountID: "a-txt2", ScheduleAt: &later})
			n.Media = []string{photo}
			n.Targets = n.Targets[2:]
		}, "t2", "scheduleAt", "Txt cannot schedule"},
		{"wide text", func(n *NewPost) {
			n.Targets, n.Media, n.Description = []Target{{ID: "t2", AccountID: "a-txt2"}}, []string{photo}, strings.Repeat("日", 43)
		}, "t2", "description", "has 101 characters and Txt takes 100"},
		{"emoji", func(n *NewPost) {
			n.Targets, n.Media, n.Description = []Target{{ID: "t2", AccountID: "a-txt2"}}, []string{photo}, strings.Repeat("😷", 43)
		}, "t2", "description", "has 101 characters and Txt takes 100"},
		{"wide follow-up", func(n *NewPost) { n.Targets[1].Text = strings.Repeat("日", 31) + " {link}" }, "in", "text", "has 101 characters and the limit is 100"},
		{"bad option", func(n *NewPost) { n.Targets[0].Options = map[string]any{"privacy": "friends"} }, "yt", "privacy", "Visibility is one of"},
		{"follows itself", func(n *NewPost) { n.Targets[1].After = "in" }, "in", "after", "which destination"},
		{"follows nothing", func(n *NewPost) { n.Targets[1].After = "zz" }, "in", "after", "which destination"},
		{"follower cannot post text", func(n *NewPost) { n.Targets[1].AccountID = "a-app" }, "in", "after", "App cannot post text on its own, so it cannot be a follow-up. Follow-ups go to Txt."},
		{"parent has no link", func(n *NewPost) {
			n.Targets = append(n.Targets, Target{ID: "dr", AccountID: "a-app"})
			n.Targets[1].After = "dr"
		}, "in", "after", "App post has no public link"},
		{"private parent", func(n *NewPost) { n.Targets[0].Options = map[string]any{"privacy": "private"} }, "in", "after", "is private"},
		{"unknown variable", func(n *NewPost) { n.Targets[1].Text = "{link} {nme}" }, "in", "text", "{nme} is not a variable"},
		{"no text", func(n *NewPost) { n.Targets[1].Text = " " }, "in", "text", "write the text"},
		{"too long even short", func(n *NewPost) { n.Targets[1].Text = strings.Repeat("x", 99) + "{link}" }, "in", "text", "the limit is 100"},
		{"follower with a time", func(n *NewPost) { n.Targets[1].ScheduleAt = &later }, "in", "scheduleAt", "Set its delay"},
		{"bad delay", func(n *NewPost) { n.Targets[1].Delay = -1 }, "in", "delay", "0 to 10080"},
		{"loop", func(n *NewPost) {
			n.Targets = append(n.Targets, Target{ID: "x1", AccountID: "a-txt", After: "x2", Text: "a"}, Target{ID: "x2", AccountID: "a-txt2", After: "x1", Text: "b"})
		}, "x1", "after", "loop"},
		{"chain over 5", func(n *NewPost) {
			for i, id := range []string{"c1", "c2", "c3", "c4", "c5"} {
				after := "in"
				if i > 0 {
					after = []string{"c1", "c2", "c3", "c4"}[i-1]
				}
				n.Targets = append(n.Targets, Target{ID: id, AccountID: "a-txt", After: after, Text: "{link}"})
			}
		}, "c5", "after", "longer than 5"},
		{"duplicate id", func(n *NewPost) { n.Targets[1].ID = "yt"; n.Targets[1].After = "" }, "yt", "id", "its own ID"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := base()
			tc.change(&n)
			_, err := h.posts.Publish(n)
			var pe *PublishError
			if !errors.As(err, &pe) {
				t.Fatalf("got %v", err)
			}
			found := slices.ContainsFunc(pe.Problems, func(p Problem) bool {
				return p.Target == tc.target && p.Field == tc.field && strings.Contains(p.Message, tc.says)
			})
			if !found {
				t.Fatalf("no problem %s/%s %q in %+v", tc.target, tc.field, tc.says, pe.Problems)
			}
		})
	}
	n := base()
	n.Title, n.Targets[1].Text = "", "{nme}"
	_, err := h.posts.Publish(n)
	var pe *PublishError
	if !errors.As(err, &pe) || len(pe.Problems) != 2 {
		t.Fatalf("not every problem at once: %v", err)
	}
	if posts, _ := h.posts.Posts(PostFilter{}); len(posts) != 0 || len(h.video.calls()) != 0 {
		t.Fatal("a refused post started")
	}
}

func TestPublishChecksTheKindOfPost(t *testing.T) {
	h := newHarness(t)
	h.video.d.Videos = 20
	h.video.d.Rules = []MediaRule{{When: "privacy=public", Name: "A public Vid", Min: 2, Max: 5}}
	n := h.withFollower("{link}", 0)
	n.Targets[0].Options = map[string]any{}
	_, err := h.posts.Publish(n)
	var pe *PublishError
	if !errors.As(err, &pe) || !slices.ContainsFunc(pe.Problems, func(p Problem) bool {
		return p.Target == "yt" && p.Field == "media" && strings.Contains(p.Message, "A public Vid has 2 to 5 videos, and this post has 1")
	}) {
		t.Fatalf("%v", err)
	}
	n.Media = append(n.Media, writeTemp(t, "b.mp4", tinyMP4(1, 1, false, false, false)))
	h.publish(n)
}

func TestPublishRefusesADoubleClick(t *testing.T) {
	h := newHarness(t)
	h.hold()
	n := h.withFollower("{link}", 0)
	h.publish(n)
	if _, err := h.posts.Publish(n); err == nil || !strings.Contains(err.Error(), "just published") {
		t.Fatalf("second click: %v", err)
	}
	other := n
	other.Title = "Another one"
	h.publish(other)
	h.clock.Add(31 * time.Second)
	h.publish(n)
}

func TestThumbnailFromTheWindow(t *testing.T) {
	h := newHarness(t)
	h.video.d.Fields = append(h.video.d.Fields, Field{Key: "thumbnail", Label: "Thumbnail", Type: "image", Max: 2 << 20, Accept: []string{"image/png"}, API: "t"})
	var pic bytes.Buffer
	png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 32, 18)))
	n := h.withFollower("{link}", 0)
	n.Targets[0].Options = map[string]any{"thumbnail": "data:image/png;base64," + base64.StdEncoding.EncodeToString(pic.Bytes())}
	gif := h.withFollower("{link}", 0)
	gif.Targets[0].Options = map[string]any{"thumbnail": "data:image/gif;base64,R0lGOD"}
	if _, err := h.posts.Publish(gif); err == nil || !strings.Contains(err.Error(), "PNG, JPEG or WebP") {
		t.Fatalf("a GIF was taken: %v", err)
	}
	p := h.publish(n)
	path, _ := p.target("yt").Options["thumbnail"].(string)
	if b, err := os.ReadFile(path); err != nil || !bytes.Equal(b, pic.Bytes()) {
		t.Fatalf("thumbnail kept at %q: %v", path, err)
	}
	if err := h.posts.Remove(p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("the thumbnail stayed after the post was removed")
	}
}

func TestSchedulingPerPlatform(t *testing.T) {
	h := newHarness(t)
	yt, app := start.Add(6*time.Hour), start.Add(6*time.Hour+5*time.Minute)
	p := h.publish(NewPost{Media: []string{h.media}, Title: "Mixed", Targets: []Target{
		{ID: "yt", AccountID: "a-vid", ScheduleAt: &yt},
		{ID: "app", AccountID: "a-app", ScheduleAt: &app},
		{ID: "now", AccountID: "a-app"},
	}})
	p = h.waitFor(p.ID, "the first steps", func(p Post) bool {
		return status(p, "yt") == StatusScheduled && status(p, "app") == StatusScheduled && status(p, "now") == StatusPublished
	})
	if p.Status != "partlyDone" || len(h.app.calls()) != 1 || h.posts.PendingWork() != 1 {
		t.Fatalf("post %s, app calls %d, pending %d", p.Status, len(h.app.calls()), h.posts.PendingWork())
	}
	if !p.target("app").NextRun.Equal(app) || p.target("yt").ExternalID == "" || !p.target("yt").PublicAt.Equal(yt) {
		t.Fatalf("times %+v", p.Targets)
	}
	h.clock.Add(6 * time.Hour)
	p = h.waitFor(p.ID, "YouTube's time", func(p Post) bool { return status(p, "yt") == StatusPublished })
	if status(p, "app") != StatusScheduled {
		t.Fatal("the app-side post went early")
	}
	h.clock.Add(5 * time.Minute)
	p = h.waitFor(p.ID, "the app-side post", func(p Post) bool { return p.Status == "done" })
	if h.posts.PendingWork() != 0 {
		t.Fatal("work left")
	}
}

func TestAppSideSendsLateAndChecksTheFile(t *testing.T) {
	h := newHarness(t)
	at := start.Add(time.Hour)
	moved := writeTemp(t, "moved.mp4", tinyMP4(1, 1, false, false, false))
	p := h.publish(NewPost{Media: []string{h.media}, Title: "Late", Targets: []Target{{ID: "app", AccountID: "a-app", ScheduleAt: &at}}})
	q := h.publish(NewPost{Media: []string{moved}, Title: "Moved", Targets: []Target{{ID: "app", AccountID: "a-app", ScheduleAt: &at}}})
	h.waitFor(q.ID, "held", func(p Post) bool { return status(p, "app") == StatusScheduled })
	os.Remove(moved)
	h.clock.Add(5 * time.Hour)
	h.posts.resume()
	p = h.waitFor(p.ID, "sent late", func(p Post) bool { return status(p, "app") == StatusPublished })
	if !slices.ContainsFunc(p.target("app").History, func(e Event) bool { return strings.HasPrefix(e.Text, "Sent late") }) {
		t.Fatalf("history %v", p.target("app").History)
	}
	q = h.waitFor(q.ID, "the missing file", func(p Post) bool { return status(p, "app") == StatusFailed })
	if want := "The video file moved or was deleted. Put it back at " + moved + " and retry."; q.target("app").Note != want {
		t.Fatalf("note %q", q.target("app").Note)
	}
}

func TestNativeScheduleChanges(t *testing.T) {
	h := newHarness(t)
	at := start.Add(2 * time.Hour)
	p := h.publish(NewPost{Media: []string{h.media}, Title: "Native", ScheduleAt: &at, Targets: []Target{{ID: "yt", AccountID: "a-vid"}}})
	p = h.waitFor(p.ID, "the upload", func(p Post) bool { return status(p, "yt") == StatusScheduled })
	id := p.target("yt").ExternalID
	ctx := context.Background()
	if err := h.posts.Reschedule(ctx, p.ID, "yt", start.Add(30*time.Second)); err == nil {
		t.Fatal("a time under a minute away was taken")
	}
	moved := start.Add(3 * time.Hour)
	if err := h.posts.Reschedule(ctx, p.ID, "yt", moved); err != nil {
		t.Fatal(err)
	}
	if p = h.post(p.ID); !p.target("yt").PublicAt.Equal(moved) || !p.target("yt").ScheduleAt.Equal(moved) {
		t.Fatalf("rescheduled %+v", p.target("yt"))
	}
	if err := h.posts.PublishNow(ctx, p.ID, "yt"); err != nil {
		t.Fatal(err)
	}
	if p = h.post(p.ID); status(p, "yt") != StatusPublished {
		t.Fatal("not public")
	}
	want := []string{id + " " + moved.Format(time.RFC3339) + " private", id + " 0001-01-01T00:00:00Z public"}
	if !slices.Equal(h.video.schedules, want) {
		t.Fatalf("calls %v", h.video.schedules)
	}
	if len(h.video.calls()) != 1 {
		t.Fatal("uploaded twice")
	}
}

func TestScheduleAcrossDaylightSaving(t *testing.T) {
	h := newHarness(t)
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip("no time zone data")
	}
	h.clock.now = time.Date(2027, 3, 13, 12, 0, 0, 0, ny)
	at := time.Date(2027, 3, 14, 12, 0, 0, 0, ny)
	p := h.publish(NewPost{Media: []string{h.media}, Title: "DST", Targets: []Target{{ID: "app", AccountID: "a-app", ScheduleAt: &at}}})
	p = h.waitFor(p.ID, "held", func(p Post) bool { return status(p, "app") == StatusScheduled })
	if got := p.target("app").NextRun; got.Location() != time.UTC || !got.Equal(at) || got.Sub(h.clock.Now()) != 23*time.Hour {
		t.Fatalf("next run %v", got)
	}
	h.clock.Add(23*time.Hour - time.Second)
	h.posts.tick()
	if len(h.app.calls()) != 0 {
		t.Fatal("sent an hour early")
	}
	h.clock.Add(time.Second)
	h.waitFor(p.ID, "sent", func(p Post) bool { return status(p, "app") == StatusPublished })
}

func TestPlansSayHowEachGoesOut(t *testing.T) {
	h := newHarness(t)
	at := start.Add(6 * time.Hour)
	plans, err := h.posts.Plans(NewPost{ScheduleAt: &at, Targets: []Target{
		{ID: "yt", AccountID: "a-vid"}, {ID: "app", AccountID: "a-app"}, {ID: "in", AccountID: "a-txt", After: "yt", Delay: 5},
		{ID: "none", AccountID: "a-txt2"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"Vid will publish it at", "Myna must be open on this computer at", "after the Vid post is public, 5 minutes later", "Txt cannot schedule"} {
		if !strings.Contains(plans[i].Text, want) {
			t.Errorf("%s: %q", plans[i].Target, plans[i].Text)
		}
	}
	if plans[0].Mode != ScheduleNative || plans[1].Mode != ScheduleApp || !plans[0].At.Equal(at) {
		t.Fatalf("%+v", plans)
	}
}

func TestLengthsCountAsThePlatformDoes(t *testing.T) {
	h := newHarness(t)
	var pic bytes.Buffer
	png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 2, 2)))
	link := "See https://example.com/" + strings.Repeat("a", 150)
	n := NewPost{Media: []string{writeTemp(t, "p.png", pic.Bytes())}, Title: "日本", Description: link,
		Targets: []Target{{ID: "v", AccountID: "a-vid", Description: "日本"}, {ID: "t", AccountID: "a-txt2"}, {ID: "f", AccountID: "a-txt", After: "v"}}}
	got, err := h.posts.Lengths(n)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]Length{"v": {Title: 2, Description: 2}, "t": {Title: 2, Description: 4 + 23}}; !maps.Equal(got, want) {
		t.Fatalf("%+v", got)
	}
	n.Targets = n.Targets[1:2]
	if _, err := h.posts.Publish(n); err != nil {
		t.Fatalf("a long link counts 23: %v", err)
	}
}

func TestPreviewOfAFollowUp(t *testing.T) {
	h := newHarness(t)
	in := PreviewInput{Text: "{title}: {link}", Platform: "txt", ParentPlatform: "vid", Title: "Hello", Account: "Me"}
	p := h.posts.Preview(in)
	if p.Text != "Hello: https://v.example.com/xxxxxxxxxx" || p.Length != 30 || p.Limit != 100 || p.Thumbnail || len(p.Problems) != 0 {
		t.Fatalf("%+v", p)
	}
	in.URL, in.Thumbnail, in.Text = "https://v.example.com/real", "https://v.example.com/real.jpg", "{oops}"
	if p = h.posts.Preview(in); !p.Thumbnail || len(p.Problems) != 1 {
		t.Fatalf("%+v", p)
	}
	in.ParentPlatform, in.Text = "app", "{link}"
	if p = h.posts.Preview(in); len(p.Problems) != 1 {
		t.Fatalf("a parent with no link: %+v", p)
	}
}

func TestFillShortensOnlyTheTitle(t *testing.T) {
	vars := followVars("A very long title indeed", "Me", Description{Name: "Vid"}, "https://l.example.com/abc")
	wide := followVars("日本語のとても長いタイトルです", "Me", Description{Name: "Vid"}, "https://l.example.com/abc")
	for _, tc := range []struct {
		tmpl  string
		vars  map[string]string
		limit Limit
		want  string
		fails bool
	}{
		{"{title} {link}", vars, Limit{}, "A very long title indeed https://l.example.com/abc", false},
		{"{title} {link}", vars, Limit{Max: 34}, "A very… https://l.example.com/abc", false},
		{"{title} {link}", vars, Limit{Max: 30, Weighted: true}, "A ve… https://l.example.com/abc", false},
		{"{title} {link}", wide, Limit{Max: 40, Weighted: true}, "日本語のとても… https://l.example.com/abc", false},
		{"{link} {link}", vars, Limit{Max: 30}, "", true},
		{"{title} {title}", vars, Limit{Max: 11}, "A ve… A ve…", false},
		{"{title} {link}", followVars("👨‍👩‍👧👨‍👩‍👧👨‍👩‍👧", "Me", Description{}, "https://l.example.com/abc"), Limit{Max: 29, Weighted: true}, "👨‍👩‍👧… https://l.example.com/abc", false},
	} {
		got, n, err := fill(tc.tmpl, tc.vars, tc.limit)
		if (err != nil) != tc.fails || !tc.fails && (got != tc.want || tc.limit.Max > 0 && n > tc.limit.Max) {
			t.Errorf("%q in %d: %q (%d) %v", tc.tmpl, tc.limit.Max, got, n, err)
		}
	}
}

func TestHistoryIsCapped(t *testing.T) {
	var tg Target
	for i := range 80 {
		tg.log(start, string(rune('a'+i%26)))
	}
	if len(tg.History) != maxHistory || tg.History[maxHistory-1].Text != string(rune('a'+79%26)) {
		t.Fatalf("%d entries", len(tg.History))
	}
}

func TestManyPostsAtOnce(t *testing.T) {
	h := newHarness(t)
	var wg sync.WaitGroup
	ids := make([]string, 20)
	for i := range ids {
		wg.Go(func() {
			n := h.withFollower("{link} "+string(rune('a'+i)), 0)
			n.Title = "Post " + string(rune('a'+i))
			p, err := h.posts.Publish(n)
			if err != nil {
				t.Error(err)
				return
			}
			ids[i] = p.ID
		})
	}
	wg.Wait()
	for _, id := range ids {
		h.waitFor(id, "all done", func(p Post) bool { return p.Status == "done" })
	}
	if len(h.text.calls()) != 20 || len(h.video.calls()) != 20 {
		t.Fatalf("%d and %d posts", len(h.video.calls()), len(h.text.calls()))
	}
}

func TestRemoveStopsAnUpload(t *testing.T) {
	h := newHarness(t)
	h.hold()
	p := h.publish(h.withFollower("{link}", 0))
	h.waitFor(p.ID, "the upload", func(p Post) bool { return status(p, "yt") == StatusUploading })
	if err := h.posts.Remove(p.ID); err != nil {
		t.Fatal(err)
	}
	if posts, _ := h.posts.Posts(PostFilter{}); len(posts) != 0 {
		t.Fatal("the post is still there")
	}
}

func TestAKindWithNoCaptionSkipsTheLength(t *testing.T) {
	h := newHarness(t)
	h.video.d.Rules = []MediaRule{{When: "privacy=public", Name: "A public Vid", NoCaption: true}}
	n := NewPost{Media: []string{h.media}, Title: "Hi", Description: strings.Repeat("a", 501), Targets: []Target{{ID: "yt", AccountID: "a-vid"}}}
	n.Targets[0].Options = map[string]any{"privacy": "public"}
	if _, err := h.posts.Publish(n); err != nil {
		t.Fatalf("a kind with no caption: %v", err)
	}
	n.Title, n.Targets[0].Options = "Hi again", map[string]any{"privacy": "private"}
	_, err := h.posts.Publish(n)
	var pe *PublishError
	if !errors.As(err, &pe) || !slices.ContainsFunc(pe.Problems, func(p Problem) bool { return p.Target == "yt" && p.Field == "description" }) {
		t.Fatalf("a private post with a long description: %v", err)
	}
}

func TestOneMediaProblemWhenThePlatformAndTheKindBothRefuse(t *testing.T) {
	h := newHarness(t)
	h.video.d.Types = []string{"video/quicktime"}
	h.video.d.Rules = []MediaRule{{When: "privacy=public", Name: "A public Vid", Min: 2, Max: 3}}
	n := NewPost{Media: []string{h.media}, Title: "Hi", Targets: []Target{{ID: "yt", AccountID: "a-vid", Options: map[string]any{"privacy": "public"}}}}
	_, err := h.posts.Publish(n)
	var pe *PublishError
	if !errors.As(err, &pe) {
		t.Fatalf("got %v", err)
	}
	var media []Problem
	for _, p := range pe.Problems {
		if p.Field == "media" {
			media = append(media, p)
		}
	}
	if len(media) != 1 || !strings.Contains(media[0].Message, "takes MOV videos") {
		t.Fatalf("media problems: %+v", media)
	}
}
