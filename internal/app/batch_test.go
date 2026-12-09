// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ciranda-dev/myna/internal/web"
)

func (h *harness) clip(name string) string {
	return writeTemp(h.t, name, tinyMP4(1080, 1920, false, false, false))
}

func (h *harness) item(title, account string) NewPost {
	return NewPost{Media: []string{h.clip(title + ".mp4")}, Title: title, Targets: []Target{{ID: "v", AccountID: account}}}
}

func count(posts []Post, status string) int {
	n := 0
	for _, p := range posts {
		for _, t := range p.Targets {
			if t.Status == status {
				n++
			}
		}
	}
	return n
}

func TestUploadQueueLimits(t *testing.T) {
	h := newHarness(t)
	h.addAccount("vid", "a-vid2")
	h.addAccount("vid", "a-vid3")
	release := h.hold()
	b, err := h.posts.PublishBatch(NewBatch{Name: "Week", Items: []NewPost{
		h.item("one", "a-vid"), h.item("two", "a-vid"), h.item("three", "a-vid2"), h.item("four", "a-vid3"),
	}})
	if err != nil {
		t.Fatal(err)
	}
	var posts []Post
	for range 200 {
		h.posts.tick()
		posts, _ = h.posts.Posts(PostFilter{BatchID: b.ID})
		if count(posts, StatusUploading) == 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if count(posts, StatusUploading) != 2 {
		for _, p := range posts {
			t.Logf("%s %s %s %v", p.Title, p.Targets[0].AccountID, p.Targets[0].Status, p.Targets[0].History)
		}
		t.Fatalf("%d uploads at once", count(posts, StatusUploading))
	}
	queued := map[string]Target{}
	for _, p := range posts {
		if tg := p.Targets[0]; tg.Status == StatusWaiting {
			queued[p.Title] = tg
		}
	}
	if queued["two"].Note != "Waiting for a free upload slot." || queued["two"].Queue == 0 {
		t.Fatalf("queued %+v", queued)
	}
	if _, ok := queued["one"]; ok {
		t.Fatal("the first item did not start first")
	}
	byHand := h.publish(h.item("urgent", "a-vid3"))
	h.posts.tick()
	if p := h.post(byHand.ID); p.Targets[0].Queue != 1 {
		t.Fatalf("a post made by hand is at place %d", p.Targets[0].Queue)
	}
	if err := h.posts.PauseQueue(true); err != nil {
		t.Fatal(err)
	}
	release()
	h.waitFor(byHand.ID, "the pause", func(p Post) bool { return p.Targets[0].Note == "The upload queue is paused." })
	if !h.posts.QueuePaused() {
		t.Fatal("not paused")
	}
	h.posts.PauseQueue(false)
	for _, id := range append(slices.Clone(b.PostIDs), byHand.ID) {
		h.waitFor(id, "everything", func(p Post) bool { return p.Status == "done" })
	}
	bs, _ := h.posts.Batches()
	if len(bs) != 1 || bs[0].Status != "done" || bs[0].Counts[StatusPublished] != 4 || bs[0].Sent != bs[0].Total || bs[0].Total == 0 {
		t.Fatalf("batch %+v", bs)
	}
}

func TestPausedBatchWaits(t *testing.T) {
	h := newHarness(t)
	b, err := h.posts.PublishBatch(NewBatch{Items: []NewPost{h.item("one", "a-vid")}})
	if err != nil {
		t.Fatal(err)
	}
	h.posts.PauseBatch(b.ID, true)
	h.waitFor(b.PostIDs[0], "the pause", func(p Post) bool { return p.Targets[0].Note == "This batch is paused." })
	if len(h.video.calls()) != 0 {
		t.Fatal("a paused batch uploaded")
	}
	h.posts.PauseBatch(b.ID, false)
	h.waitFor(b.PostIDs[0], "the upload", func(p Post) bool { return p.Status == "done" })
}

func TestBatchCreatesNothingWhenAnItemIsWrong(t *testing.T) {
	h := newHarness(t)
	bad := h.item("bad", "a-vid")
	bad.Title = ""
	_, err := h.posts.PublishBatch(NewBatch{Items: []NewPost{h.item("good", "a-vid"), bad, h.item("other", "nope")}})
	var be *BatchError
	if !errors.As(err, &be) || be.Code != "invalid_batch" || len(be.Items) != 2 || be.Items[0].Index != 1 || be.Items[1].Index != 2 {
		t.Fatalf("got %v", err)
	}
	if be.Items[0].Problems[0].Code != "missing_title" || be.Items[1].Problems[0].Code != "unknown_account" {
		t.Fatalf("codes %+v", be.Items)
	}
	if posts, _ := h.posts.Posts(PostFilter{}); len(posts) != 0 {
		t.Fatal("part of the batch was created")
	}
}

func TestOneFailingItemDoesNotStopTheOthers(t *testing.T) {
	h := newHarness(t)
	h.video.set(func(_ context.Context, j Job) (Result, error) {
		if j.Title == "two" {
			return Result{}, errors.New("myna: refused")
		}
		return fakeResult(j), nil
	}, nil)
	b, err := h.posts.PublishBatch(NewBatch{Items: []NewPost{h.item("one", "a-vid"), h.item("two", "a-vid"), h.item("three", "a-vid")}})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range b.PostIDs {
		h.waitFor(id, "the end", func(p Post) bool { return p.settled() })
	}
	bs, _ := h.posts.Batches()
	if bs[0].Status != "partlyFailed" || bs[0].Counts[StatusPublished] != 2 || bs[0].Counts[StatusFailed] != 1 {
		t.Fatalf("%+v", bs[0])
	}
	h.video.set(nil, nil)
	res, _ := h.posts.RetryBatch(b.ID)
	done := 0
	for _, r := range res {
		if r.Result == "done" {
			done++
		} else if r.Reason != "Only failed posts are retried." {
			t.Fatalf("%+v", r)
		}
	}
	if done != 1 {
		t.Fatalf("retried %d", done)
	}
}

func TestBatchSchedules(t *testing.T) {
	h := newHarness(t)
	sp, _ := time.LoadLocation("America/Sao_Paulo")
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip("no time zone data")
	}
	h.clock.now = time.Date(2027, 3, 12, 15, 0, 0, 0, time.UTC)
	items := []NewPost{h.item("a", "a-app"), h.item("b", "a-app"), h.item("c", "a-app"), h.item("d", "a-app")}
	at := func(s string, loc *time.Location) time.Time {
		v, _ := time.ParseInLocation("2006-01-02 15:04", s, loc)
		return v.UTC()
	}
	manual := []*time.Time{ptr(at("2027-03-20 10:00", sp)), nil, ptr(at("2027-03-21 10:00", sp)), ptr(at("2027-03-22 10:00", sp))}
	for _, tc := range []struct {
		name string
		sc   BatchSchedule
		want []time.Time
	}{
		{"interval", BatchSchedule{Mode: "interval", Zone: "UTC", Start: at("2027-03-13 09:00", time.UTC), Every: 90},
			[]time.Time{at("2027-03-13 09:00", time.UTC), at("2027-03-13 10:30", time.UTC), at("2027-03-13 12:00", time.UTC), at("2027-03-13 13:30", time.UTC)}},
		{"daily across daylight saving", BatchSchedule{Mode: "daily", Zone: "America/New_York", Start: at("2027-03-13 00:00", ny), Times: []string{"18:00", "09:00"}},
			[]time.Time{at("2027-03-13 09:00", ny), at("2027-03-13 18:00", ny), at("2027-03-14 09:00", ny), at("2027-03-14 18:00", ny)}},
		{"daily skips what passed", BatchSchedule{Mode: "daily", Zone: "UTC", Start: at("2027-03-12 00:00", time.UTC), Times: []string{"09:00", "16:00"}},
			[]time.Time{at("2027-03-12 16:00", time.UTC), at("2027-03-13 09:00", time.UTC), at("2027-03-13 16:00", time.UTC), at("2027-03-14 09:00", time.UTC)}},
		{"manual", BatchSchedule{Mode: "manual", Zone: "UTC", Manual: manual}, []time.Time{*manual[0], {}, *manual[2], *manual[3]}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			times, err := h.posts.PreviewBatchSchedule(NewBatch{Items: items, Schedule: &tc.sc})
			if err != nil {
				t.Fatal(err)
			}
			for i, bt := range times {
				if got := bt.At; (got == nil) != tc.want[i].IsZero() || got != nil && !got.Equal(tc.want[i]) {
					t.Errorf("item %d at %v, want %v", i, got, tc.want[i])
				}
			}
		})
	}
	if ny9 := at("2027-03-13 09:00", ny); ny9.Hour() != 14 || at("2027-03-14 09:00", ny).Hour() != 13 {
		t.Fatal("the test does not cross the change")
	}
}

func ptr[T any](v T) *T { return &v }

func TestPostingSlots(t *testing.T) {
	h := newHarness(t)
	h.clock.now = time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	if err := h.posts.SetSlots("a-app", PostingSlots{Zone: "Asia/Dubai", Slots: []PostingSlot{{Day: 5, Time: "21:00"}, {Day: 1, Time: "21:00"}}}); err != nil {
		t.Fatal(err)
	}
	if err := h.posts.SetSlots("a-app", PostingSlots{Zone: "Mars/Base", Slots: nil}); err == nil {
		t.Fatal("a made-up time zone was taken")
	}
	taken := time.Date(2026, 12, 4, 17, 0, 0, 0, time.UTC)
	h.publish(NewPost{Media: []string{h.media}, Title: "Taken", Targets: []Target{{ID: "x", AccountID: "a-app", ScheduleAt: &taken}}})
	sc := &BatchSchedule{Mode: "slots", Zone: "UTC"}
	times, err := h.posts.PreviewBatchSchedule(NewBatch{Items: []NewPost{h.item("a", "a-app"), h.item("b", "a-app")}, Schedule: sc})
	if err != nil {
		t.Fatal(err)
	}
	want := []time.Time{time.Date(2026, 12, 7, 17, 0, 0, 0, time.UTC), time.Date(2026, 12, 11, 17, 0, 0, 0, time.UTC)}
	for i, bt := range times {
		if !bt.At.Equal(want[i]) {
			t.Errorf("item %d at %v, want %v (Friday 21:00 in Dubai is taken)", i, bt.At, want[i])
		}
	}
	if _, err := h.posts.PreviewBatchSchedule(NewBatch{Items: []NewPost{h.item("c", "a-vid")}, Schedule: sc}); err == nil {
		t.Fatal("an account without slots got one")
	}
}

func TestBulkActions(t *testing.T) {
	h := newHarness(t)
	at := start.Add(5 * time.Hour)
	a := h.publish(NewPost{Media: []string{h.media}, Title: "A", Targets: []Target{{ID: "x", AccountID: "a-app", ScheduleAt: &at}}})
	b := h.publish(NewPost{Media: []string{h.media}, Title: "B", Targets: []Target{{ID: "x", AccountID: "a-app"}}})
	h.waitFor(b.ID, "B", func(p Post) bool { return p.Status == "done" })
	h.waitFor(a.ID, "A held", func(p Post) bool { return status(p, "x") == StatusScheduled })
	refs := []Ref{{a.ID, "x"}, {b.ID, "x"}, {"nope", "x"}}
	res := h.posts.RescheduleBy(context.Background(), refs, 60)
	if res[0].Result != "done" || res[1].Result != "skipped" || res[2].Result != "failed" {
		t.Fatalf("%+v", res)
	}
	if p := h.post(a.ID); !p.Targets[0].ScheduleAt.Equal(at.Add(time.Hour)) {
		t.Fatalf("moved to %v", p.Targets[0].ScheduleAt)
	}
	res = h.posts.BulkCancel(context.Background(), refs)
	if res[0].Result != "done" || res[1].Reason != "It has already finished." {
		t.Fatalf("%+v", res)
	}
	res = h.posts.BulkRemove(refs)
	if posts, _ := h.posts.Posts(PostFilter{}); len(posts) != 0 || len(res) != 3 {
		t.Fatalf("%+v", res)
	}
}

func TestImportTheOwnersFormat(t *testing.T) {
	h := newHarness(t)
	h.addAccount("youtube", "a-yt")
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "clip.mp4"), tinyMP4(1080, 1920, false, false, false), 0o600)
	os.WriteFile(filepath.Join(dir, "upload.json"), []byte(`{
  "channel": "Studio One", "handle": "@studio_one", "file": "clip.mp4", "thumbnail": "thumb.png",
  "best_cover_frame_seconds": 1.5, "title": "What If", "title_options": ["x"], "description": "About it",
  "tags": ["what if", "space"], "language": "en", "category": "Education", "made_for_kids": false, "age_restricted": false,
  "altered_or_synthetic_disclosure": "owner decides", "license": "standard", "allow_embedding": true, "notify_subscribers": true,
  "pinned_comment": "Hi", "tiktok_caption": "caption", "visibility": "private", "suggested_publish_slot": "Fri", "qa": {"lufs": -14}, "mood": "calm"
}`), 0o600)
	prev, err := h.posts.ImportBatch(dir, []string{"a-yt", "a-app"})
	if err != nil {
		t.Fatal(err)
	}
	it := prev.Items[0]
	n := it.Post
	if n.Title != "What If" || n.Media[0] != filepath.Join(dir, "clip.mp4") || n.Language != "en" || len(n.Tags) != 2 || len(n.Targets) != 2 {
		t.Fatalf("post %+v", n)
	}
	o := n.Targets[0].Options
	if o["categoryId"] != "27" || o["privacyStatus"] != "private" || o["license"] != "youtube" || o["embeddable"] != true || o["thumbnail"] != filepath.Join(dir, "thumb.png") {
		t.Fatalf("options %v", o)
	}
	if n.Targets[1].Options != nil {
		t.Fatal("YouTube options went to the other account")
	}
	if !slices.ContainsFunc(it.Unused, func(s string) bool { return strings.HasPrefix(s, "tiktok_caption: TikTok's API takes no caption") }) ||
		!slices.ContainsFunc(it.Unused, func(s string) bool { return s == "mood: Myna does not know this field" }) {
		t.Fatalf("unused %v", it.Unused)
	}
	if !slices.ContainsFunc(it.Problems, func(p Problem) bool { return p.Field == "thumbnail" }) {
		t.Fatalf("the missing thumbnail was not reported: %+v", it.Problems)
	}
}

func TestImportAFolder(t *testing.T) {
	h := newHarness(t)
	dir := t.TempDir()
	for _, name := range []string{"b.mp4", "a.mov"} {
		os.WriteFile(filepath.Join(dir, name), tinyMP4(1, 1, false, false, false), 0o600)
	}
	os.WriteFile(filepath.Join(dir, "a.json"), []byte(`{"title": "From the sidecar"}`), 0o600)
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o600)
	prev, err := h.posts.ImportBatch(dir, []string{"a-app"})
	if err != nil || len(prev.Items) != 2 {
		t.Fatalf("%+v %v", prev, err)
	}
	if prev.Items[0].Post.Title != "From the sidecar" || prev.Items[1].Source != "b.mp4" || len(prev.Items[1].Problems) != 0 {
		t.Fatalf("%+v", prev.Items)
	}
	list := filepath.Join(dir, "list.json")
	os.WriteFile(list, []byte(`[{"file": "a.mov", "title": "One", "destinations": ["a-app"]}, {"file": "b.mp4", "title": "Two", "scheduleAt": "soon"}]`), 0o600)
	if prev, err = h.posts.ImportBatch(list, nil); err != nil || len(prev.Items) != 2 || prev.Items[1].Problems[0].Code != "invalid_time" {
		t.Fatalf("%+v %v", prev, err)
	}
}

func TestAgentsWaitForApproval(t *testing.T) {
	h := newHarness(t)
	agent := newAgentService(h.posts, h.plats, OriginMCP)
	n := h.item("agent", "a-vid")
	n.IdempotencyKey = "run-42"
	p, err := agent.Publish(n)
	if err != nil {
		t.Fatal(err)
	}
	if p.Approval.State != ApprovalAwaiting || p.Origin != OriginMCP {
		t.Fatalf("%+v", p.Approval)
	}
	h.posts.tick()
	time.Sleep(20 * time.Millisecond)
	if len(h.video.calls()) != 0 {
		t.Fatal("an unapproved post went out")
	}
	again, err := agent.Publish(n)
	if err != nil || again.ID != p.ID {
		t.Fatalf("the same key made another post: %v", err)
	}
	if list, _ := agent.Posts(PostFilter{Approval: ApprovalAwaiting, Origin: OriginMCP}); len(list) != 1 {
		t.Fatal("filter")
	}
	if _, err := h.posts.Approve(p.ID, false); err != nil {
		t.Fatal(err)
	}
	done, err := agent.Wait(context.Background(), p.ID, 2)
	if err != nil || done.Status != "done" {
		t.Fatalf("%+v %v", done, err)
	}

	h.plats.SetAgentsMayPublish("a-vid", true)
	free, _ := agent.Publish(h.item("free", "a-vid"))
	if free.Approval.State != ApprovalApproved || free.Approval.By != OriginMCP {
		t.Fatalf("%+v", free.Approval)
	}

	later := start.Add(10 * time.Minute)
	n = h.item("late", "a-app")
	n.ScheduleAt = &later
	late, _ := agent.Publish(n)
	h.clock.Add(time.Hour)
	if r, err := h.posts.Approve(late.ID, false); err != nil || !r.PastTimes {
		t.Fatalf("past time not flagged: %+v %v", r, err)
	}
	if r, err := h.posts.Approve(late.ID, true); err != nil || r.PastTimes || r.Post.Targets[0].ScheduleAt != nil {
		t.Fatalf("%+v %v", r, err)
	}
	rejected, _ := agent.Publish(h.item("no", "a-app"))
	if res := h.posts.RejectMany([]string{rejected.ID, "nope"}); res[0].Result != "done" || res[1].Result != "failed" {
		t.Fatalf("%+v", res)
	}
}

func TestAgentsCannotTouchSecretsOrAccounts(t *testing.T) {
	h := newHarness(t)
	agent := newAgentService(h.posts, h.plats, OriginCLI)
	typ := reflect.TypeOf(agent)
	for _, name := range []string{"SetKeys", "RemoveKeys", "Connect", "Disconnect", "RemoveAccount", "SetAgentsMayPublish",
		"ShowWords", "OpenWords", "CopyWords", "SaveWordsToFile", "LogOut", "Approve", "ApproveMany", "Reject", "DeleteFromPlatform",
		"SetLock", "UnlockWithPIN", "ForgotWithWords", "ApproveLockReset", "SetPrivacy"} {
		if _, ok := typ.MethodByName(name); ok {
			t.Errorf("agents can call %s", name)
		}
	}
	infos, _ := agent.Platforms()
	for _, p := range infos {
		if p.ClientID != "" {
			t.Fatal("an agent read a client ID")
		}
	}
	_, err := agent.Post("nope")
	var ce *codedError
	if !errors.As(err, &ce) || ce.Code != "not_found" {
		t.Fatalf("%v", err)
	}
	if err := agent.Retry("nope", "x"); !errors.As(err, &ce) || ce.Code != "not_found" {
		t.Fatalf("%v", err)
	}
	for in, want := range map[error]string{
		&web.RateLimitError{Wait: time.Minute}:      "rate_limited",
		web.NewAPIError(403, "quotaExceeded", ""):   "quota_exceeded",
		web.NewAPIError(400, "invalid_grant", ""):   "account_needs_reconnect",
		errors.New("myna: something else happened"): "failed",
	} {
		if err := coded(in); !errors.As(err, &ce) || ce.Code != want {
			t.Errorf("%v: %v", in, err)
		}
	}
	problems, err := agent.Validate(NewPost{})
	if err != nil || len(problems) == 0 || problems[0].Code == "" {
		t.Fatalf("%+v %v", problems, err)
	}
}
