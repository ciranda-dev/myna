// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ciranda-dev/myna/internal/secret"
	"github.com/ciranda-dev/myna/internal/web"
)

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// fakePlatform is a platform for the engine tests: what Publish and Live answer is set by the test.
type fakePlatform struct {
	d         Description
	mu        sync.Mutex
	jobs      []Job
	publish   func(ctx context.Context, j Job) (Result, error)
	live      func(id string) (bool, string, error)
	schedules []string
}

func (f *fakePlatform) Describe() Description { return f.d }

func (f *fakePlatform) Login(context.Context, Keys) (token, error) {
	return token{Access: "access", Refresh: "refresh"}, nil
}

func (f *fakePlatform) Refresh(context.Context, Keys, string) (token, error) {
	return token{Access: "access"}, nil
}

func (f *fakePlatform) Revoke(context.Context, Keys, string) {}

func (f *fakePlatform) Profile(context.Context, string) (Profile, error) {
	return Profile{ExternalID: "x", Name: "Fake"}, nil
}

func (f *fakePlatform) Choices(context.Context, string, string) ([]Option, error) { return nil, nil }

func (f *fakePlatform) Publish(ctx context.Context, j Job) (Result, error) {
	f.mu.Lock()
	f.jobs = append(f.jobs, j)
	fn := f.publish
	f.mu.Unlock()
	if _, err := j.Access(ctx); err != nil {
		return Result{}, err
	}
	if fn != nil {
		return fn(ctx, j)
	}
	return fakeResult(j), nil
}

func fakeResult(j Job) Result {
	id := randomID()[:10]
	res := Result{Status: StatusPublished, URL: "https://v.example.com/" + id, ExternalID: id}
	if j.ScheduleAt != nil {
		res.Status = StatusScheduled
	}
	return res
}

func (f *fakePlatform) Live(_ context.Context, _ string, id string) (bool, string, error) {
	f.mu.Lock()
	fn := f.live
	f.mu.Unlock()
	if fn != nil {
		return fn(id)
	}
	return true, "https://v.example.com/" + id + ".jpg", nil
}

func (f *fakePlatform) SetSchedule(_ context.Context, _ string, id string, at time.Time, privacy string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.schedules = append(f.schedules, fmt.Sprintf("%s %s %s", id, at.Format(time.RFC3339), privacy))
	return nil
}

func (f *fakePlatform) Delete(context.Context, string, string) error { return nil }

func (f *fakePlatform) set(publish func(context.Context, Job) (Result, error), live func(string) (bool, string, error)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.publish, f.live = publish, live
}

func (f *fakePlatform) calls() []Job {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.jobs)
}

type harness struct {
	t      *testing.T
	posts  *PostService
	plats  *PlatformService
	store  *Store
	person string
	clock  *testClock
	video  *fakePlatform
	text   *fakePlatform
	app    *fakePlatform
	media  string
	mu     sync.Mutex
	notes  []string
}

var start = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

func newHarness(t *testing.T) *harness {
	t.Helper()
	acc, _ := newService(t)
	me, err := acc.Create("Daniel")
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, store: acc.store, person: me.Person, clock: &testClock{now: start}}
	h.video = &fakePlatform{d: Description{ID: "vid", Name: "Vid", Media: []string{"video"}, Title: Limit{Max: 100, Required: true},
		Body: Limit{Max: 500}, Schedule: ScheduleNative, Action: "upload it to Vid", Refreshes: true, Links: true,
		LinkExample: "https://v.example.com/xxxxxxxxxx", Fields: []Field{{Key: "privacy", Label: "Visibility", Type: "select", Default: "public",
			API: "privacy", Options: []Option{{Value: "public", Label: "Public"}, {Value: "private", Label: "Private", Private: true}}}}}}
	h.text = &fakePlatform{d: Description{ID: "txt", Name: "Txt", Media: []string{"image"}, Text: true, Hashtags: true,
		Body: Limit{Max: 100, Weighted: true}, Schedule: ScheduleNone, Action: "post it on Txt", Links: true, LinkExample: "https://t.example.com/1"}}
	h.app = &fakePlatform{d: Description{ID: "app", Name: "App", Media: []string{"video"}, Schedule: ScheduleApp, LateOK: true,
		Action: "send it to your App drafts"}}
	old := registered
	registered = []Platform{youtube{}, tiktok{}, h.video, h.text, h.app}
	t.Cleanup(func() { registered = old })
	h.plats = newPlatformService(acc.store, acc)
	h.plats.notify = func(title, body string) {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.notes = append(h.notes, title)
	}
	h.posts = newPostService(acc.store, acc.dir, acc, h.plats)
	h.posts.now = h.clock.Now
	t.Cleanup(func() {
		h.posts.stop()
		h.posts.work.Wait()
	})
	for _, id := range []string{"vid", "txt", "app"} {
		h.addAccount(id, "a-"+id)
	}
	h.addAccount("txt", "a-txt2")
	h.media = writeTemp(t, "clip.mp4", tinyMP4(1080, 1920, false, false, false))
	return h
}

func (h *harness) addAccount(platform, id string) {
	h.store.Put("platform/"+platform, keysRecord{ClientID: "client"})
	secret.Save(platformService, secretName(h.person, platform), "secret")
	secret.Save(platformService, tokenName(h.person, id), "refresh")
	h.store.Put("account/"+id, Account{ID: id, Platform: platform, Name: "Acct " + id, Connected: true})
}

// hold keeps the video's upload going until the returned func is called.
func (h *harness) hold() func() {
	gate := make(chan struct{})
	h.video.set(func(ctx context.Context, j Job) (Result, error) {
		select {
		case <-gate:
			return fakeResult(j), nil
		case <-ctx.Done():
			return Result{}, ctx.Err()
		}
	}, nil)
	return func() { close(gate) }
}

func (h *harness) publish(n NewPost) Post {
	h.t.Helper()
	p, err := h.posts.Publish(n)
	if err != nil {
		h.t.Fatal(err)
	}
	return *p
}

func (h *harness) post(id string) Post {
	var p Post
	h.store.Get("post/"+id, &p)
	return p
}

// waitFor ticks until the post is as wanted, for at most two seconds.
func (h *harness) waitFor(id string, what string, ok func(p Post) bool) Post {
	h.t.Helper()
	for range 400 {
		h.posts.tick()
		if p := h.post(id); ok(p) {
			return p
		}
		time.Sleep(5 * time.Millisecond)
	}
	p := h.post(id)
	for _, t := range p.Targets {
		h.t.Logf("%s %s %q next=%v history=%v", t.ID, t.Status, t.Note, t.NextRun, t.History)
	}
	h.t.Fatalf("waiting for %s", what)
	return Post{}
}

func status(p Post, id string) string {
	if t := p.target(id); t != nil {
		return t.Status
	}
	return ""
}

func (h *harness) withFollower(text string, delay int) NewPost {
	return NewPost{Media: []string{h.media}, Title: "New video", Description: "About it", Tags: []string{"#go", "dev tools"},
		Targets: []Target{{ID: "yt", AccountID: "a-vid"}, {ID: "in", AccountID: "a-txt", After: "yt", Text: text, Delay: delay}}}
}

func (h *harness) noted(part string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.ContainsFunc(h.notes, func(n string) bool { return strings.Contains(n, part) })
}

func TestFollowUpGoesOutWhenItsPostIsPublic(t *testing.T) {
	h := newHarness(t)
	p := h.publish(h.withFollower("New: {title} {link} by {account} on {platform}", 0))
	p = h.waitFor(p.ID, "the follow-up", func(p Post) bool { return status(p, "in") == StatusPublished })
	jobs := h.text.calls()
	if len(jobs) != 1 {
		t.Fatalf("%d posts on Txt", len(jobs))
	}
	yt := p.target("yt")
	j := jobs[0]
	if j.Description != "New: New video "+yt.URL+" by Acct a-vid on Vid\n\n#go #devtools" {
		t.Fatalf("text %q", j.Description)
	}
	if j.Link == nil || j.Link.URL != yt.URL || j.Link.Title != "New video" || j.Link.Description != "About it" || j.Link.Thumbnail != yt.URL+".jpg" || len(j.Media) != 0 {
		t.Fatalf("link card %+v", j.Link)
	}
	if !h.noted("Follow-up: “New video” is on Txt.") || !h.noted("“New video” is on Vid") {
		t.Fatalf("notifications %v", h.notes)
	}
	if p.Status != "done" {
		t.Fatalf("post status %s", p.Status)
	}
}

func TestFollowUpWaitsForItsDelay(t *testing.T) {
	h := newHarness(t)
	p := h.publish(h.withFollower("{link}", 10))
	p = h.waitFor(p.ID, "the delay", func(p Post) bool { return status(p, "in") == StatusScheduled })
	in := p.target("in")
	if want := p.target("yt").PublicAt.Add(10 * time.Minute); !in.NextRun.Equal(want) {
		t.Fatalf("next run %v, want %v", in.NextRun, want)
	}
	h.clock.Add(9 * time.Minute)
	h.posts.tick()
	if len(h.text.calls()) != 0 {
		t.Fatal("posted before the delay")
	}
	h.clock.Add(time.Minute)
	h.waitFor(p.ID, "the post", func(p Post) bool { return status(p, "in") == StatusPublished })
}

func TestFollowUpOfAScheduledVideo(t *testing.T) {
	h := newHarness(t)
	at := start.Add(time.Hour)
	n := h.withFollower("{link}", 0)
	n.ScheduleAt = &at
	p := h.publish(n)
	p = h.waitFor(p.ID, "the upload", func(p Post) bool { return status(p, "yt") == StatusScheduled })
	if jobs := h.video.calls(); len(jobs) != 1 || jobs[0].ScheduleAt == nil || !jobs[0].ScheduleAt.Equal(at) {
		t.Fatal("the video was not uploaded at once with its time")
	}
	if status(p, "in") != StatusWaiting || h.posts.PendingWork() != 1 {
		t.Fatalf("follow-up %s, pending %d", status(p, "in"), h.posts.PendingWork())
	}
	var processed atomic.Bool
	h.video.set(nil, func(id string) (bool, string, error) { return processed.Load(), "", nil })
	h.clock.Add(time.Hour)
	p = h.waitFor(p.ID, "a check", func(p Post) bool { return p.target("in").NextRun != nil })
	if status(p, "yt") != StatusPublished || len(h.text.calls()) != 0 {
		t.Fatal("the link went out before the video was ready")
	}
	if next := p.target("in").NextRun; !next.Equal(h.clock.Now().Add(3 * time.Minute)) {
		t.Fatalf("next check %v", next)
	}
	processed.Store(true)
	h.clock.Add(3 * time.Minute)
	h.waitFor(p.ID, "the follow-up", func(p Post) bool { return status(p, "in") == StatusPublished })
}

func TestFollowUpGivesUpOnAVideoThatNeverGoesPublic(t *testing.T) {
	h := newHarness(t)
	h.video.set(nil, func(string) (bool, string, error) { return false, "", nil })
	p := h.publish(h.withFollower("{link}", 0))
	for range 30 {
		p = h.waitFor(p.ID, "a check", func(p Post) bool {
			in := p.target("in")
			return in.Status == StatusFailed || in.NextRun != nil && in.NextRun.After(h.clock.Now())
		})
		if status(p, "in") == StatusFailed {
			break
		}
		h.clock.Add(3 * time.Minute)
	}
	if h.clock.Now().Sub(start) < time.Hour {
		t.Fatal("gave up before an hour")
	}
	if !strings.Contains(p.target("in").Note, "not public an hour after") || len(h.text.calls()) != 0 {
		t.Fatalf("note %q", p.target("in").Note)
	}
}

func TestFollowUpOfAFailedPostIsBlockedThenResumes(t *testing.T) {
	h := newHarness(t)
	h.video.set(func(context.Context, Job) (Result, error) { return Result{}, errors.New("myna: broken") }, nil)
	p := h.publish(h.withFollower("{link}", 0))
	p = h.waitFor(p.ID, "blocked", func(p Post) bool { return status(p, "in") == StatusBlocked })
	if p.Status != "failed" || !strings.Contains(p.target("in").Note, "Vid post failed") {
		t.Fatalf("post %s, note %q", p.Status, p.target("in").Note)
	}
	if err := h.posts.Retry(p.ID, "in"); err == nil {
		t.Fatal("a follow-up was retried before its post")
	}
	h.video.set(nil, nil)
	if err := h.posts.Retry(p.ID, "yt"); err != nil {
		t.Fatal(err)
	}
	h.waitFor(p.ID, "the follow-up", func(p Post) bool { return status(p, "in") == StatusPublished })
}

func TestCancelledPostCancelsItsFollowUps(t *testing.T) {
	h := newHarness(t)
	at := start.Add(time.Hour)
	n := h.withFollower("{link}", 0)
	n.ScheduleAt = &at
	p := h.publish(n)
	h.waitFor(p.ID, "the upload", func(p Post) bool { return status(p, "yt") == StatusScheduled })
	if err := h.posts.Cancel(context.Background(), p.ID, "yt"); err != nil {
		t.Fatal(err)
	}
	p = h.waitFor(p.ID, "the cancel", func(p Post) bool { return status(p, "in") == StatusCancelled })
	if len(h.video.schedules) != 1 || !strings.HasSuffix(h.video.schedules[0], "0001-01-01T00:00:00Z private") {
		t.Fatalf("the video was not unscheduled: %v", h.video.schedules)
	}
	if !strings.Contains(p.target("yt").Note, "private video") {
		t.Fatalf("note %q", p.target("yt").Note)
	}
	if err := h.posts.Retry(p.ID, "yt"); err == nil {
		t.Fatal("a video still on the platform was uploaded again")
	}
}

func TestFollowUpsAreIndependent(t *testing.T) {
	h := newHarness(t)
	h.text.set(func(_ context.Context, j Job) (Result, error) {
		if strings.Contains(j.Description, "second") {
			return Result{}, errors.New("myna: no")
		}
		return Result{Status: StatusPublished}, nil
	}, nil)
	n := h.withFollower("first {link}", 0)
	n.Targets = append(n.Targets, Target{ID: "in2", AccountID: "a-txt2", After: "yt", Text: "second {link}"})
	p := h.publish(n)
	p = h.waitFor(p.ID, "both", func(p Post) bool { return status(p, "in") == StatusPublished && status(p, "in2") == StatusFailed })
	if err := h.posts.Cancel(context.Background(), p.ID, "in"); err == nil {
		t.Fatal("a published follow-up was cancelled")
	}
	if !h.noted("Follow-up: “New video” failed on Txt.") {
		t.Fatalf("notes %v", h.notes)
	}
}

func TestFollowUpFailures(t *testing.T) {
	for _, tc := range []struct {
		name   string
		answer func(context.Context, Job) (Result, error)
		setup  func(h *harness)
		status string
		note   string
	}{
		{"maybe posted", func(context.Context, Job) (Result, error) {
			return Result{}, fmt.Errorf("%w (timeout)", errMaybePosted)
		}, nil,
			StatusFailed, "It may have been posted. Check the account."},
		{"account disconnected", nil, func(h *harness) {
			h.store.Put("account/a-txt", Account{ID: "a-txt", Platform: "txt", Name: "Work", Connected: false})
		}, StatusFailed, "Work on Txt needs to be reconnected"},
		{"account removed", nil, func(h *harness) { h.store.Delete("account/a-txt") }, StatusFailed, "account was removed"},
		{"title shortened", func(_ context.Context, j Job) (Result, error) {
			if !strings.HasSuffix(strings.Split(j.Description, " ")[0], "…") {
				return Result{}, errors.New("myna: not shortened: " + j.Description)
			}
			return Result{Status: StatusPublished}, nil
		}, func(h *harness) {}, StatusPublished, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.text.set(tc.answer, nil)
			n := h.withFollower("{link}", 0)
			n.Tags = nil
			if tc.name == "title shortened" {
				n.Title = strings.Repeat("t", 90)
				n.Targets[1].Text = "{title} {link}"
			}
			release := h.hold()
			p := h.publish(n)
			if tc.setup != nil {
				tc.setup(h)
			}
			release()
			p = h.waitFor(p.ID, tc.status, func(p Post) bool { return status(p, "in") == tc.status })
			if !strings.Contains(p.target("in").Note, tc.note) {
				t.Fatalf("note %q", p.target("in").Note)
			}
			if len(h.text.calls()) > 1 {
				t.Fatal("Myna tried again on its own")
			}
		})
	}
}

func TestRateLimitTriesAgainLater(t *testing.T) {
	h := newHarness(t)
	h.text.set(func(context.Context, Job) (Result, error) {
		return Result{}, &web.RateLimitError{Wait: 20 * time.Minute}
	}, nil)
	p := h.publish(h.withFollower("{link}", 0))
	p = h.waitFor(p.ID, "the wait", func(p Post) bool { return status(p, "in") == StatusScheduled })
	if !p.target("in").NextRun.Equal(h.clock.Now().Add(20 * time.Minute)) {
		t.Fatalf("next run %v", p.target("in").NextRun)
	}
	h.text.set(nil, nil)
	h.clock.Add(20 * time.Minute)
	h.waitFor(p.ID, "the post", func(p Post) bool { return status(p, "in") == StatusPublished })
}

func TestFollowUpWhileMynaWasClosed(t *testing.T) {
	for _, tc := range []struct {
		closed time.Duration
		status string
		note   string
	}{
		{90 * time.Minute, StatusPublished, "Posted late"},
		{3 * time.Hour, StatusFailed, "Missed while Myna was closed. Retry to post now."},
	} {
		t.Run(tc.closed.String(), func(t *testing.T) {
			h := newHarness(t)
			at := start.Add(time.Hour)
			n := h.withFollower("{link}", 0)
			n.ScheduleAt = &at
			p := h.publish(n)
			h.waitFor(p.ID, "the upload", func(p Post) bool { return status(p, "yt") == StatusScheduled })
			h.clock.Add(time.Hour + tc.closed)
			h.posts.resume()
			p = h.waitFor(p.ID, tc.status, func(p Post) bool { return status(p, "in") == tc.status })
			in := p.target("in")
			if !strings.Contains(in.Note, tc.note) && !slices.ContainsFunc(in.History, func(e Event) bool { return strings.Contains(e.Text, tc.note) }) {
				t.Fatalf("no %q in %+v", tc.note, in)
			}
		})
	}
}

func TestStartupAfterAClose(t *testing.T) {
	h := newHarness(t)
	p := Post{ID: "old", OwnerDevice: h.device(), Targets: []Target{
		{ID: "up", Platform: "vid", OwnerDevice: h.device(), Status: StatusUploading},
		{ID: "resumable", Platform: "vid", OwnerDevice: h.device(), Status: StatusUploading},
		{ID: "posting", Platform: "txt", OwnerDevice: h.device(), Status: StatusPosting},
		{ID: "other", Platform: "txt", OwnerDevice: "another device", Status: StatusPosting},
	}}
	h.store.Put("post/old", p)
	saveSession(h.posts.dir, "old-resumable", &Session{URL: "https://upload.example/s", ExpiresAt: time.Now().Add(time.Hour)})
	h.video.set(func(context.Context, Job) (Result, error) { return Result{}, errors.New("myna: stop here") }, nil)
	h.posts.resume()
	p = h.waitFor("old", "the restart", func(p Post) bool { return len(h.video.calls()) == 1 })
	if status(p, "up") != StatusFailed || status(p, "posting") != StatusFailed || status(p, "other") != StatusPosting {
		t.Fatalf("%+v", p.Targets)
	}
	if p.target("posting").Note != "It may have been posted. Check the account." {
		t.Fatalf("note %q", p.target("posting").Note)
	}
	if j := h.video.calls()[0]; j.Session == nil || j.Session.URL != "https://upload.example/s" {
		t.Fatal("the upload did not continue its session")
	}
}

func (h *harness) device() string {
	me, _ := h.posts.device()
	return me
}
