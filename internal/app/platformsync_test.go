// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeChecks answers like YouTube's videos.list and TikTok's status fetch, from what the test sets, and like the
// channel's uploads playlist, which lists uploads.
type fakeChecks struct {
	mu       sync.Mutex
	videos   map[string]string
	tiktok   map[string]string
	uploads  []string
	slow     string
	requests [][]string
	listed   [][]string
}

func newFakeChecks(t *testing.T, h *harness) *fakeChecks {
	f := &fakeChecks{videos: map[string]string{}, tiktok: map[string]string{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch r.URL.Path {
		case "/token", "/v2/oauth/token/":
			w.Write([]byte(`{"access_token":"access","refresh_token":"refresh","expires_in":3600}`))
		case "/yt/channels":
			if r.URL.Query().Get("part") != "contentDetails" || r.URL.Query().Get("mine") != "true" {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			w.Write([]byte(`{"items":[{"contentDetails":{"relatedPlaylists":{"uploads":"UU1"}}}]}`))
		case "/yt/playlistItems":
			q := r.URL.Query()
			if q.Get("playlistId") != "UU1" || q.Get("maxResults") != "50" {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			from, _ := strconv.Atoi(q.Get("pageToken"))
			to := min(from+50, len(f.uploads))
			var items []string
			for _, id := range f.uploads[from:to] {
				items = append(items, fmt.Sprintf(`{"contentDetails":{"videoId":%q}}`, id))
			}
			next := ""
			if to < len(f.uploads) {
				next = strconv.Itoa(to)
			}
			fmt.Fprintf(w, `{"nextPageToken":%q,"items":[%s]}`, next, strings.Join(items, ","))
		case "/yt/videos":
			part := r.URL.Query().Get("part")
			if r.Header.Get("Authorization") != "Bearer access" || part != "status,processingDetails" && part != "snippet,contentDetails,status,processingDetails" {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			ids := strings.Split(r.URL.Query().Get("id"), ",")
			if part != "status,processingDetails" {
				f.listed = append(f.listed, ids)
				var items []string
				for _, id := range ids {
					if v, ok := f.videos[id]; ok {
						items = append(items, fmt.Sprintf(`{"id":%q,"snippet":{"title":"Title %s","description":"About %s","publishedAt":"2026-11-01T10:00:00Z",`+
							`"thumbnails":{"default":{"url":"https://i.ytimg.com/vi/%s/default.jpg"},"high":{"url":"https://i.ytimg.com/vi/%s/hqdefault.jpg"}}},`+
							`"contentDetails":{"duration":"PT1M5S"},%s}`, id, id, id, id, id, v))
					}
				}
				fmt.Fprintf(w, `{"items":[%s]}`, strings.Join(items, ","))
				return
			}
			f.requests = append(f.requests, ids)
			if f.slow != "" && slices.ContainsFunc(ids, func(id string) bool { return strings.HasPrefix(id, f.slow) }) {
				w.Header().Set("Retry-After", "60")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			var items []string
			for _, id := range ids {
				if v, ok := f.videos[id]; ok {
					items = append(items, fmt.Sprintf(`{"id":%q,%s}`, id, v))
				}
			}
			fmt.Fprintf(w, `{"items":[%s]}`, strings.Join(items, ","))
		case "/v2/post/publish/status/fetch/":
			var body struct {
				PublishID string `json:"publish_id"`
			}
			json.NewDecoder(r.Body).Decode(&body)
			f.requests = append(f.requests, []string{body.PublishID})
			st, ok := f.tiktok[body.PublishID]
			if !ok {
				http.Error(w, `{"error":{"code":"invalid_publish_id","message":"no"}}`, http.StatusBadRequest)
				return
			}
			fmt.Fprintf(w, `{"data":{"status":%q},"error":{"code":"ok"}}`, st)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			http.Error(w, "no", http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	oldToken, oldYT, oldTT, oldLI := googleTokenURL, youtubeAPI, tiktokAPI, linkedinAPI
	googleTokenURL, youtubeAPI, tiktokAPI, linkedinAPI = srv.URL+"/token", srv.URL+"/yt", srv.URL, srv.URL+"/linkedin-is-never-asked"
	t.Cleanup(func() { googleTokenURL, youtubeAPI, tiktokAPI, linkedinAPI = oldToken, oldYT, oldTT, oldLI })
	registered = append(slices.Clone(registered), linkedin{})
	for _, id := range []string{"youtube", "tiktok", "linkedin"} {
		h.addAccount(id, "a-"+id)
	}
	return f
}

func (f *fakeChecks) calls() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.requests)
}

const (
	public    = `"status":{"privacyStatus":"public","uploadStatus":"processed"},"processingDetails":{"processingStatus":"succeeded"}`
	private   = `"status":{"privacyStatus":"private","uploadStatus":"processed"}`
	scheduled = `"status":{"privacyStatus":"private","uploadStatus":"processed","publishAt":"2026-12-03T18:00:00Z"}`
)

func (h *harness) put(id string, targets ...Target) {
	h.t.Helper()
	for i := range targets {
		t := &targets[i]
		t.Platform, _, _ = strings.Cut(strings.TrimPrefix(t.AccountID, "a-"), "2")
		if t.Status == "" {
			t.Status = StatusPublished
		}
	}
	p := Post{ID: id, Origin: OriginWindow, Approval: Approval{State: ApprovalApproved}, OwnerDevice: "other", CreatedAt: start, Title: "Video " + id, Targets: targets}
	p.Status = p.status()
	if err := h.store.Put("post/"+id, p); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) dest(postID, id string) *Target {
	p := h.post(postID)
	if t := p.target(id); t != nil {
		return t
	}
	return &Target{}
}

func (h *harness) sync(ids ...string) *SyncResult {
	h.t.Helper()
	res, err := h.posts.SyncPlatforms(h.t.Context(), ids)
	if err != nil {
		h.t.Fatal(err)
	}
	return res
}

func TestSyncFindsWhatChangedOnThePlatform(t *testing.T) {
	h := newHarness(t)
	f := newFakeChecks(t, h)
	at := start.Add(48 * time.Hour)
	f.videos["v-here"] = public
	f.videos["v-private"] = private
	f.videos["v-moved"] = scheduled
	f.videos["v-ready"] = public
	h.put("here", Target{ID: "yt", AccountID: "a-youtube", ExternalID: "v-here", Options: map[string]any{"privacyStatus": "public"}})
	h.put("gone", Target{ID: "yt", AccountID: "a-youtube", ExternalID: "v-gone", URL: "https://youtu.be/v-gone"},
		Target{ID: "in", AccountID: "a-txt", After: "yt", Text: "{link}", Status: StatusWaiting})
	h.put("hidden", Target{ID: "yt", AccountID: "a-youtube", ExternalID: "v-private", Options: map[string]any{"privacyStatus": "public"}})
	h.put("moved", Target{ID: "yt", AccountID: "a-youtube", ExternalID: "v-moved", Status: StatusScheduled, ScheduleAt: &at, NextRun: &at, PublicAt: &at})
	h.put("ready", Target{ID: "yt", AccountID: "a-youtube", ExternalID: "v-ready", Status: StatusProcessing})
	h.put("local", Target{ID: "yt", AccountID: "a-youtube", Status: StatusWaiting})

	res := h.sync()
	if res.Checked != 5 || res.Removed != 1 || res.Changed != 3 || res.RemovedOn["youtube"] != 1 || len(res.Skipped) != 0 {
		t.Fatalf("result %+v", res)
	}
	if calls := f.calls(); len(calls) != 1 || len(calls[0]) != 5 {
		t.Fatalf("requests %v", calls)
	}
	gone := h.post("gone")
	if yt := gone.target("yt"); yt.Status != StatusRemoved || yt.Note != "Removed on YouTube." || yt.URL == "" {
		t.Fatalf("removed target %+v", yt)
	}
	if in := gone.target("in"); in.Status != StatusCancelled || in.Note != "Cancelled because the YouTube post was removed." {
		t.Fatalf("follow-up %s %q", in.Status, in.Note)
	}
	if gone.Status != "done" {
		t.Fatalf("post status %s", gone.Status)
	}
	if yt := h.dest("hidden", "yt"); yt.Status != StatusPublished || yt.Note != "Made private on YouTube." {
		t.Fatalf("private %s %q", yt.Status, yt.Note)
	}
	want := time.Date(2026, 12, 3, 18, 0, 0, 0, time.UTC)
	if yt := h.dest("moved", "yt"); yt.Status != StatusScheduled || !yt.ScheduleAt.Equal(want) || !yt.NextRun.Equal(want) || !yt.PublicAt.Equal(want) {
		t.Fatalf("rescheduled %+v", yt)
	}
	if yt := h.dest("ready", "yt"); yt.Status != StatusPublished || yt.PublicAt == nil {
		t.Fatalf("processed %+v", yt)
	}
	if yt := h.dest("here", "yt"); yt.Note != "" || len(yt.History) != 0 {
		t.Fatalf("a video that is still there changed: %+v", yt)
	}

	before := map[string]Post{}
	for _, id := range []string{"here", "gone", "hidden", "moved", "ready", "local"} {
		before[id] = h.post(id)
	}
	again := h.sync()
	if again.Checked != 4 || again.Removed != 0 || again.Changed != 0 {
		t.Fatalf("second run %+v", again)
	}
	for id, p := range before {
		if after := h.post(id); after.ID == "" || len(after.Targets) != len(p.Targets) || fmt.Sprint(after.Targets) != fmt.Sprint(p.Targets) {
			t.Fatalf("post %s changed on the second run or was deleted", id)
		}
	}
}

func TestSyncPrivacyGoesBackToWhatWasChosen(t *testing.T) {
	h := newHarness(t)
	f := newFakeChecks(t, h)
	h.put("p", Target{ID: "yt", AccountID: "a-youtube", ExternalID: "v1", Options: map[string]any{"privacyStatus": "unlisted"}})
	f.videos["v1"] = `"status":{"privacyStatus":"unlisted","uploadStatus":"processed"}`
	if res := h.sync(); res.Changed != 0 {
		t.Fatalf("an unlisted video chosen unlisted changed: %+v", res)
	}
	f.videos["v1"] = public
	if res := h.sync(); res.Changed != 1 || h.dest("p", "yt").Note != "Made public on YouTube." {
		t.Fatalf("made public: %+v %q", res, h.dest("p", "yt").Note)
	}
	f.videos["v1"] = `"status":{"privacyStatus":"unlisted","uploadStatus":"processed"}`
	if res := h.sync(); res.Changed != 1 || h.dest("p", "yt").Note != "" {
		t.Fatalf("back to unlisted: %+v", res)
	}
}

func TestSyncAsksYouTubeFiftyAtATime(t *testing.T) {
	h := newHarness(t)
	f := newFakeChecks(t, h)
	for i := range 120 {
		id := fmt.Sprintf("v%03d", i)
		f.videos[id] = public
		h.put(fmt.Sprintf("p%03d", i), Target{ID: "yt", AccountID: "a-youtube", ExternalID: id})
	}
	res := h.sync()
	calls := f.calls()
	if len(calls) != 3 || len(calls[0]) != 50 || len(calls[1]) != 50 || len(calls[2]) != 20 {
		t.Fatalf("%d requests", len(calls))
	}
	if res.Checked != 120 || res.Removed != 0 || res.Changed != 0 {
		t.Fatalf("result %+v", res)
	}
}

func TestSyncStopsAnAccountThatIsRateLimited(t *testing.T) {
	h := newHarness(t)
	f := newFakeChecks(t, h)
	h.addAccount("youtube", "a-youtube2")
	f.slow = "q"
	for i := range 60 {
		h.put(fmt.Sprintf("q%02d", i), Target{ID: "yt", AccountID: "a-youtube", ExternalID: fmt.Sprintf("q%02d", i)})
	}
	h.put("other", Target{ID: "yt", AccountID: "a-youtube2", ExternalID: "w1"})
	res := h.sync()
	if len(res.Skipped) != 1 || res.Skipped[0].AccountID != "a-youtube" || res.Skipped[0].Reason != "slowDown" {
		t.Fatalf("skipped %+v", res.Skipped)
	}
	if res.Removed != 1 || h.dest("other", "yt").Status != StatusRemoved {
		t.Fatalf("the other account was not checked: %+v", res)
	}
	if calls := f.calls(); len(calls) != 2 {
		t.Fatalf("the slowed account was asked again: %d requests", len(calls))
	}
	if h.dest("q00", "yt").Status != StatusPublished {
		t.Fatal("a rate limit removed a video")
	}
}

func TestSyncSkipsAccountsToReconnect(t *testing.T) {
	h := newHarness(t)
	f := newFakeChecks(t, h)
	h.store.Put("account/a-youtube", Account{ID: "a-youtube", Platform: "youtube", Name: "Studio One"})
	h.put("p", Target{ID: "yt", AccountID: "a-youtube", ExternalID: "v1"})
	res := h.sync()
	if len(res.Skipped) != 1 || res.Skipped[0].Reason != "reconnect" || res.Skipped[0].Text != "Reconnect Studio One to check it." {
		t.Fatalf("skipped %+v", res.Skipped)
	}
	if len(f.calls()) != 0 || h.dest("p", "yt").Status != StatusPublished {
		t.Fatal("an account to reconnect was checked")
	}
}

func TestSyncNeverRemovesTikTokOrLinkedInPosts(t *testing.T) {
	h := newHarness(t)
	f := newFakeChecks(t, h)
	f.tiktok["pub-done"] = "PUBLISH_COMPLETE"
	f.tiktok["pub-failed"] = "FAILED"
	h.put("tt", Target{ID: "a", AccountID: "a-tiktok", ExternalID: "pub-done"},
		Target{ID: "b", AccountID: "a-tiktok", ExternalID: "pub-failed"},
		Target{ID: "c", AccountID: "a-tiktok", ExternalID: "pub-unknown"},
		Target{ID: "d", AccountID: "a-tiktok", Status: StatusDraft, ExternalID: "pub-draft"})
	h.put("li", Target{ID: "a", AccountID: "a-linkedin", ExternalID: "urn:li:share:1"})
	res := h.sync()
	if res.Checked != 1 || res.Removed != 0 || res.Changed != 0 {
		t.Fatalf("result %+v", res)
	}
	if len(res.Skipped) != 1 || res.Skipped[0].Platform != "linkedin" || res.Skipped[0].Reason != "cannotCheck" {
		t.Fatalf("skipped %+v", res.Skipped)
	}
	if len(f.calls()) != 3 {
		t.Fatalf("TikTok was asked %d times, want 3 (never about the draft)", len(f.calls()))
	}
	for _, tg := range h.post("tt").Targets {
		if tg.Status == StatusRemoved || len(tg.History) != 0 {
			t.Fatalf("TikTok target %s changed: %s", tg.ID, tg.Status)
		}
	}
}

func TestRemovedDestinationsLeaveOnlyWhenAsked(t *testing.T) {
	h := newHarness(t)
	newFakeChecks(t, h)
	h.put("one", Target{ID: "yt", AccountID: "a-youtube", ExternalID: "v1"},
		Target{ID: "in", AccountID: "a-txt", After: "yt", Text: "{link}", Status: StatusWaiting})
	h.put("two", Target{ID: "yt", AccountID: "a-youtube", ExternalID: "v2"},
		Target{ID: "tt", AccountID: "a-tiktok", Status: StatusDraft})
	h.put("three", Target{ID: "yt", AccountID: "a-youtube", ExternalID: "v3"})
	if res := h.sync(); res.Removed != 3 {
		t.Fatalf("result %+v", res)
	}
	if err := h.posts.RemoveFromList("two", "tt"); err == nil {
		t.Fatal("a destination still on its platform was removed from the list")
	}
	if err := h.posts.RemoveFromList("two", "yt"); err != nil {
		t.Fatal(err)
	}
	if two := h.post("two"); len(two.Targets) != 1 || two.Targets[0].ID != "tt" {
		t.Fatalf("post two %+v", two.Targets)
	}
	if err := h.posts.RemoveFromList("three", "yt"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := h.store.Get("post/three", &Post{}); ok {
		t.Fatal("a post with no destination left stayed")
	}
	n, err := h.posts.ClearRemoved()
	if err != nil || n != 1 {
		t.Fatalf("cleared %d, %v", n, err)
	}
	if ok, _ := h.store.Get("post/one", &Post{}); ok {
		t.Fatal("the post whose video and cancelled follow-up were cleared stayed")
	}
	if n, _ := h.posts.ClearRemoved(); n != 0 {
		t.Fatalf("cleared %d again", n)
	}
}

func TestSyncRunsAtStartAndNotifiesOnlyRemovals(t *testing.T) {
	h := newHarness(t)
	f := newFakeChecks(t, h)
	f.videos["v1"] = public
	h.put("kept", Target{ID: "yt", AccountID: "a-youtube", ExternalID: "v1"})
	h.put("gone", Target{ID: "yt", AccountID: "a-youtube", ExternalID: "v2"})
	close(h.plats.checked)
	h.posts.work.Go(h.posts.syncLoop)
	eventually(t, "the removal and its notification", func() bool {
		return h.dest("gone", "yt").Status == StatusRemoved && h.noted("A post was removed on YouTube.")
	})
	h.mu.Lock()
	notes := slices.Clone(h.notes)
	h.mu.Unlock()
	if len(notes) != 1 {
		t.Fatalf("notifications %v", notes)
	}
	if n := len(f.calls()); n != 1 {
		t.Fatalf("%d checks at start", n)
	}
}

func (h *harness) imported() map[string]Target {
	h.t.Helper()
	posts, err := h.posts.Posts(PostFilter{Origin: OriginPlatform})
	if err != nil {
		h.t.Fatal(err)
	}
	out := map[string]Target{}
	for _, p := range posts {
		if len(p.Targets) != 1 || p.OwnerDevice != "" || p.Approval.State != ApprovalApproved || p.BatchID != "" {
			h.t.Fatalf("imported post %+v", p)
		}
		out[p.Targets[0].ExternalID] = p.Targets[0]
	}
	return out
}

func TestSyncBringsInTheWholeChannel(t *testing.T) {
	h := newHarness(t)
	f := newFakeChecks(t, h)
	f.videos["v-public"] = public
	f.videos["v-private"] = private
	f.videos["v-scheduled"] = scheduled
	f.videos["v-mine"] = public
	f.videos["v-rejected"] = `"status":{"privacyStatus":"public","uploadStatus":"rejected"}`
	f.uploads = []string{"v-scheduled", "v-mine", "v-public", "v-private", "v-rejected", "v-gone"}
	for i := range 70 {
		id := fmt.Sprintf("v-old%02d", i)
		f.videos[id] = public
		f.uploads = append(f.uploads, id)
	}
	h.put("mine", Target{ID: "yt", AccountID: "a-youtube", ExternalID: "v-mine", Options: map[string]any{"privacyStatus": "public"}})

	res := h.sync()
	if res.Imported != 73 || res.ImportedOn["youtube"] != 73 || res.Checked != 1 || res.Changed != 0 || len(res.Skipped) != 0 {
		t.Fatalf("result %+v", res)
	}
	got := h.imported()
	if len(got) != 73 || got["v-mine"].ID != "" || got["v-rejected"].ID != "" || got["v-gone"].ID != "" {
		t.Fatalf("imported %d: a video of Myna, a rejected or a missing one came in", len(got))
	}
	if n := len(f.listed); n != 2 || len(f.listed[0]) != 50 || len(f.listed[1]) != 25 {
		t.Fatalf("details asked in %d requests", n)
	}
	pub := got["v-public"]
	if pub.Status != StatusPublished || pub.URL != "https://youtu.be/v-public" || pub.Thumbnail != "https://i.ytimg.com/vi/v-public/hqdefault.jpg" ||
		pub.OwnerDevice != "" || optString(pub.Options, "privacyStatus") != "public" || pub.Note != "" || !pub.PublicAt.Equal(time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("public %+v", pub)
	}
	if priv := got["v-private"]; priv.Status != StatusPublished || optString(priv.Options, "privacyStatus") != "private" {
		t.Fatalf("private %+v", priv)
	}
	at := time.Date(2026, 12, 3, 18, 0, 0, 0, time.UTC)
	sch := got["v-scheduled"]
	if sch.Status != StatusScheduled || !sch.ScheduleAt.Equal(at) || sch.NextRun != nil {
		t.Fatalf("scheduled %+v", sch)
	}
	var p Post
	h.store.Get("post/"+importedPost(Account{ID: "a-youtube", Platform: "youtube"}, Listed{ID: "v-public"}, start).ID, &p)
	if p.Origin != OriginPlatform || p.Title != "Title v-public" || p.Description != "About v-public" || p.Media[0].Duration != 65 || !p.CreatedAt.Equal(*pub.PublicAt) {
		t.Fatalf("post %+v", p)
	}
	if taken, _ := h.posts.takenSlots(); !taken["a-youtube"+at.Format(time.RFC3339)] {
		t.Fatal("the time booked in YouTube Studio is free for a batch")
	}

	h.clock.Add(at.Add(time.Hour).Sub(h.clock.Now()))
	h.posts.tick()
	if sch := h.imported()["v-scheduled"]; sch.Status != StatusScheduled || len(sch.History) != 1 {
		t.Fatalf("the engine touched an imported video: %+v", sch)
	}

	f.uploads = append([]string{"v-new"}, f.uploads...)
	f.videos["v-new"] = `"status":{"privacyStatus":"unlisted","uploadStatus":"processed"}`
	again := h.sync()
	if again.Imported != 1 || again.Checked != 74 || again.Changed != 0 {
		t.Fatalf("second run %+v", again)
	}
	// a rejected or missing video is asked about again, in the same request as the new ones
	if last := f.listed[len(f.listed)-1]; len(f.listed) != 3 || !slices.Equal(last, []string{"v-new", "v-rejected", "v-gone"}) {
		t.Fatalf("details asked again for %v", f.listed)
	}
	if n := len(h.imported()); n != 74 {
		t.Fatalf("%d imported after the second run", n)
	}
}

func TestImportedVideosFollowTheChannel(t *testing.T) {
	h := newHarness(t)
	f := newFakeChecks(t, h)
	f.videos["v1"] = scheduled
	f.videos["v2"] = private
	f.videos["v3"] = public
	f.uploads = []string{"v1", "v2", "v3"}
	h.sync()

	f.videos["v1"] = public
	f.videos["v2"] = `"status":{"privacyStatus":"private","uploadStatus":"processed","publishAt":"2026-12-10T09:00:00Z"}`
	delete(f.videos, "v3")
	res := h.sync()
	if res.Changed != 2 || res.Removed != 1 || res.Imported != 0 {
		t.Fatalf("result %+v", res)
	}
	got := h.imported()
	if v1 := got["v1"]; v1.Status != StatusPublished || v1.ScheduleAt != nil || optString(v1.Options, "privacyStatus") != "public" || v1.NextRun != nil {
		t.Fatalf("now public %+v", v1)
	}
	if v2 := got["v2"]; v2.Status != StatusScheduled || !v2.ScheduleAt.Equal(time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)) || v2.NextRun != nil {
		t.Fatalf("now scheduled %+v", v2)
	}
	if v3 := got["v3"]; v3.Status != StatusRemoved {
		t.Fatalf("deleted on YouTube %+v", v3)
	}
	if res := h.sync(); res.Changed != 0 || res.Imported != 0 {
		t.Fatalf("third run %+v", res)
	}
	if n, err := h.posts.ClearRemoved(); n != 1 || err != nil {
		t.Fatalf("cleared %d, %v", n, err)
	}
	if got := h.imported(); len(got) != 2 {
		t.Fatalf("%d left", len(got))
	}
}

func TestImportedVideosAreReadOnly(t *testing.T) {
	h := newHarness(t)
	f := newFakeChecks(t, h)
	f.videos["v1"] = scheduled
	f.uploads = []string{"v1"}
	h.sync()
	var id, tid string
	for _, tg := range h.imported() {
		tid = tg.ID
	}
	posts, _ := h.posts.Posts(PostFilter{Origin: OriginPlatform})
	id = posts[0].ID
	ctx := t.Context()
	for name, err := range map[string]error{
		"retry":      h.posts.Retry(id, tid),
		"cancel":     h.posts.Cancel(ctx, id, tid),
		"reschedule": h.posts.Reschedule(ctx, id, tid, start.Add(72*time.Hour)),
		"now":        h.posts.PublishNow(ctx, id, tid),
		"delete":     h.posts.DeleteFromPlatform(ctx, id, tid),
		"remove":     h.posts.Remove(id),
	} {
		var ce *codedError
		if !errors.As(err, &ce) || ce.Code != "read_only" {
			t.Errorf("%s: %v", name, err)
		}
	}
	if r := h.posts.RescheduleBy(ctx, []Ref{{PostID: id, TargetID: tid}}, 60); r[0].Result != "failed" {
		t.Fatalf("bulk reschedule %+v", r)
	}
	if got := h.imported()["v1"]; got.Status != StatusScheduled || len(got.History) != 1 {
		t.Fatalf("changed %+v", got)
	}
}

func TestImportNeverDoublesAVideoOfMyna(t *testing.T) {
	h := newHarness(t)
	f := newFakeChecks(t, h)
	f.videos["v1"] = public
	f.uploads = []string{"v1"}
	h.put("up", Target{ID: "yt", AccountID: "a-youtube", Status: StatusProcessing})
	if res := h.sync(); res.Imported != 0 || len(f.listed) != 0 {
		t.Fatalf("listed while Myna was uploading: %+v", res)
	}

	h.put("up", Target{ID: "yt", AccountID: "a-txt", Status: StatusProcessing})
	if res := h.sync(); res.Imported != 1 {
		t.Fatalf("result %+v", res)
	}
	h.put("up", Target{ID: "yt", AccountID: "a-youtube", ExternalID: "v1", Options: map[string]any{"privacyStatus": "public"}})
	h.sync()
	if got := h.imported(); len(got) != 0 {
		t.Fatalf("the video is both a post of Myna and imported: %+v", got)
	}
	if p := h.post("up"); p.Targets[0].ExternalID != "v1" {
		t.Fatalf("the post of Myna went: %+v", p)
	}
}

func TestImportedPostsHaveOneIDOnEveryDevice(t *testing.T) {
	a := Account{ID: "a-youtube", Platform: "youtube"}
	v := Listed{ID: "v1", Found: Found{State: FoundPublic}, Published: start}
	one, two := importedPost(a, v, start), importedPost(a, v, start.Add(time.Hour))
	if one.ID != two.ID || one.Targets[0].ID != two.Targets[0].ID || !storeKey.MatchString("post/"+one.ID) {
		t.Fatalf("%s/%s and %s/%s", one.ID, one.Targets[0].ID, two.ID, two.Targets[0].ID)
	}
	if other := importedPost(Account{ID: "a-youtube2", Platform: "youtube"}, v, start); other.ID == one.ID {
		t.Fatal("the same video on two accounts has one ID")
	}
}

func TestISODuration(t *testing.T) {
	for in, want := range map[string]float64{"PT1M5S": 65, "PT45S": 45, "PT2H": 7200, "P1DT1S": 86401, "P0D": 0, "": 0} {
		if got := isoDuration(in); got != want {
			t.Errorf("%s: %v, want %v", in, got, want)
		}
	}
}
