// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeYouTubeStats answers like YouTube's channel and video statistics and its Analytics reports.
type fakeYouTubeStats struct {
	mu        sync.Mutex
	views     map[string]int64
	uploads   []string
	channel   string
	analytics string
	slow      bool
	asked     [][]string
	reports   []url.Values
	scope     string
	calls     int
}

func newFakeYouTubeStats(t *testing.T, h *harness) *fakeYouTubeStats {
	f := &fakeYouTubeStats{views: map[string]int64{}, channel: "UC1"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		q := r.URL.Query()
		if r.URL.Path != "/token" {
			f.calls++
		}
		switch {
		case r.URL.Path == "/token":
			fmt.Fprintf(w, `{"access_token":"access","refresh_token":"refresh2","expires_in":3600,"scope":%q}`, f.scope)
		case r.Header.Get("Authorization") != "Bearer access":
			http.Error(w, "no", http.StatusUnauthorized)
		case f.slow:
			http.Error(w, `{"error":{"code":403,"errors":[{"reason":"quotaExceeded"}]}}`, http.StatusForbidden)
		case r.URL.Path == "/yt/channels" && q.Get("part") == "snippet":
			fmt.Fprintf(w, `{"items":[{"id":%q,"snippet":{"title":"Channel %s"}}]}`, f.channel, f.channel)
		case r.URL.Path == "/yt/channels" && q.Get("part") == "statistics" && q.Get("mine") == "true":
			w.Write([]byte(`{"items":[{"statistics":{"viewCount":"1200","subscriberCount":"40","hiddenSubscriberCount":false,"videoCount":"3"}}]}`))
		case r.URL.Path == "/yt/channels" && q.Get("part") == "contentDetails":
			w.Write([]byte(`{"items":[{"contentDetails":{"relatedPlaylists":{"uploads":"UU1"}}}]}`))
		case r.URL.Path == "/yt/playlistItems":
			var items []string
			for _, id := range f.uploads {
				items = append(items, fmt.Sprintf(`{"contentDetails":{"videoId":%q}}`, id))
			}
			fmt.Fprintf(w, `{"items":[%s]}`, strings.Join(items, ","))
		case r.URL.Path == "/yt/videos" && q.Get("part") != "statistics":
			var items []string
			for _, id := range strings.Split(q.Get("id"), ",") {
				status := `{"privacyStatus":"public","uploadStatus":"processed"}`
				if strings.HasPrefix(id, "s") {
					status = `{"privacyStatus":"private","uploadStatus":"processed","publishAt":"2030-01-01T00:00:00Z"}`
				}
				if _, ok := f.views[id]; ok {
					items = append(items, fmt.Sprintf(`{"id":%q,"snippet":{"title":"Found %s","publishedAt":"2026-11-01T10:00:00Z"},"status":%s}`, id, id, status))
				}
			}
			fmt.Fprintf(w, `{"items":[%s]}`, strings.Join(items, ","))
		case r.URL.Path == "/yt/videos" && q.Get("part") == "statistics":
			ids := strings.Split(q.Get("id"), ",")
			f.asked = append(f.asked, ids)
			var items []string
			for _, id := range ids {
				if v, ok := f.views[id]; ok {
					items = append(items, fmt.Sprintf(`{"id":%q,"statistics":{"viewCount":"%d","likeCount":"%d","commentCount":"2"}}`, id, v, v/10))
				}
			}
			fmt.Fprintf(w, `{"items":[%s]}`, strings.Join(items, ","))
		case r.URL.Path == "/ya/reports" && q.Get("ids") == "channel==MINE":
			f.reports = append(f.reports, q)
			if f.analytics == "off" {
				http.Error(w, `{"error":{"code":403,"message":"YouTube Analytics API has not been used","errors":[{"reason":"accessNotConfigured"}]}}`, http.StatusForbidden)
				return
			}
			if q.Get("dimensions") == "video" {
				w.Write([]byte(`{"columnHeaders":[{"name":"video"},{"name":"views"},{"name":"estimatedMinutesWatched"},{"name":"averageViewDuration"},{"name":"averageViewPercentage"}],` +
					`"rows":[["v1",500,90.5,22,61.2],["gone",3,1,1,1]]}`))
				return
			}
			w.Write([]byte(`{"columnHeaders":[{"name":"insightTrafficSourceType"},{"name":"views"},{"name":"estimatedMinutesWatched"}],"rows":[["SHORTS",700,120],["YT_SEARCH",30,4]]}`))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			http.Error(w, "no", http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	oldToken, oldYT, oldYA := googleTokenURL, youtubeAPI, youtubeAnalyticsAPI
	googleTokenURL, youtubeAPI, youtubeAnalyticsAPI = srv.URL+"/token", srv.URL+"/yt", srv.URL+"/ya"
	t.Cleanup(func() { googleTokenURL, youtubeAPI, youtubeAnalyticsAPI = oldToken, oldYT, oldYA })
	h.addAccount("youtube", "a-yt")
	h.setScope("a-yt", youtubeScopes)
	return f
}

func (h *harness) setScope(id, scope string) {
	var a Account
	h.store.Get("account/"+id, &a)
	a.Scope, a.ExternalID = scope, "UC1"
	h.store.Put("account/"+id, a)
}

func (h *harness) putPost(id, origin string, tags []string, targets ...Target) {
	h.t.Helper()
	for i := range targets {
		t := &targets[i]
		t.Platform = "youtube"
		if t.AccountID == "" {
			t.AccountID = "a-yt"
		}
		if t.PublicAt == nil {
			at := start
			t.PublicAt = &at
		}
	}
	p := Post{ID: id, Origin: origin, Approval: Approval{State: ApprovalApproved}, CreatedAt: start, Title: "Video " + id, Tags: tags, Targets: targets}
	p.Status = p.status()
	if err := h.store.Put("post/"+id, p); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) refreshStats() *Stats {
	h.t.Helper()
	s, err := h.posts.RefreshStats(h.t.Context(), nil)
	if err != nil {
		h.t.Fatal(err)
	}
	return s
}

func accountStats(s *Stats, id string) AccountStats {
	for _, a := range s.Accounts {
		if a.AccountID == id {
			return a
		}
	}
	return AccountStats{}
}

func TestStatsReadsTheChannelAndEveryVideo(t *testing.T) {
	h := newHarness(t)
	f := newFakeYouTubeStats(t, h)
	f.views = map[string]int64{"v1": 520, "v2": 90, "s3": 0, "v4": 0, "v5": 33}
	f.uploads = []string{"v1", "v2", "s3", "v4", "v5"}
	h.putPost("p1", OriginWindow, []string{"Recipe-A"}, Target{ID: "t1", Status: StatusPublished, ExternalID: "v1", URL: "https://youtu.be/v1"})
	h.putPost("p2", OriginPlatform, nil, Target{ID: "t1", Status: StatusPublished, ExternalID: "v2"})
	h.putPost("p3", OriginCLI, []string{"recipe-a"}, Target{ID: "t1", Status: StatusScheduled, ExternalID: "s3"})
	h.putPost("p4", OriginCLI, []string{"recipe-b"}, Target{ID: "t1", Status: StatusPublished, ExternalID: "v4"})

	s := h.refreshStats()
	a := accountStats(s, "a-yt")
	if a.At == nil || a.Totals != (Totals{Followers: 40, Views: 1200, Videos: 3}) || a.Problem != "" || len(a.History) != 1 {
		t.Fatalf("account %+v", a)
	}
	if slices.Contains(a.Gives, NumWatchMinutes) || len(a.Missing) != 1 || a.Missing[0].Code != "stats_not_allowed" || !a.Missing[0].CanAsk {
		t.Fatalf("without Analytics %+v", a.StatsAccess)
	}
	if len(f.reports) != 0 {
		t.Fatalf("Analytics was asked without its permission: %v", f.reports)
	}
	var got []string
	for _, v := range s.Videos {
		got = append(got, fmt.Sprintf("%s:%d/%d/%d", v.Title, v.Views, v.Likes, v.Comments))
	}
	if want := []string{"Video p1:520/52/2", "Video p2:90/9/2", "Found v5:33/3/2", "Video p4:0/0/2"}; !slices.Equal(got, want) {
		t.Fatalf("videos %v, want %v (the one found on the channel read, the scheduled one left out)", got, want)
	}
	if !s.Videos[1].Imported || !s.Videos[2].Imported || s.Videos[0].Imported || s.Videos[3].At == nil || len(s.Videos[0].History) != 1 {
		t.Fatalf("marks %+v", s.Videos)
	}
	if len(s.Tags) != 2 || s.Tags[0] != (TagStats{Tag: "recipe-a", Videos: 1, Views: 520, Likes: 52, Comments: 2, AverageViews: 520}) || s.Tags[1].Tag != "recipe-b" {
		t.Fatalf("tags %+v", s.Tags)
	}
	if len(f.asked) != 1 || len(f.asked[0]) != 4 {
		t.Fatalf("asked %v", f.asked)
	}
	info, err := os.Stat(h.posts.statsPath())
	if err != nil || runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("stats.json %v %v", info, err)
	}
}

func TestStatsAsksFiftyVideosAtATime(t *testing.T) {
	h := newHarness(t)
	f := newFakeYouTubeStats(t, h)
	var targets []Target
	for i := range 120 {
		id := fmt.Sprintf("v%03d", i)
		f.views[id] = int64(i)
		targets = append(targets, Target{ID: "t" + id, Status: StatusPublished, ExternalID: id})
	}
	h.putPost("p1", OriginWindow, nil, targets...)
	s := h.refreshStats()
	if len(f.asked) != 3 || len(f.asked[0]) != 50 || len(f.asked[2]) != 20 || s.Videos[0].Views != 119 {
		t.Fatalf("asked %d batches, first video %+v", len(f.asked), s.Videos[0])
	}
}

func TestStatsWithAnalyticsAddWatchTimeAndSources(t *testing.T) {
	h := newHarness(t)
	f := newFakeYouTubeStats(t, h)
	h.setScope("a-yt", youtubeScopes+" "+youtubeAnalyticsScopes)
	f.views = map[string]int64{"v1": 520}
	h.putPost("p1", OriginWindow, nil, Target{ID: "t1", Status: StatusPublished, ExternalID: "v1"})

	s := h.refreshStats()
	a := accountStats(s, "a-yt")
	if len(a.Missing) != 0 || !slices.Contains(a.Gives, NumWatchMinutes) {
		t.Fatalf("access %+v", a.StatsAccess)
	}
	v := s.Videos[0]
	if v.Views != 520 || v.WatchMinutes != 90.5 || v.AverageSeconds != 22 || v.AveragePercent != 61.2 {
		t.Fatalf("video %+v", v.Numbers)
	}
	if len(a.Sources) != 2 || a.Sources[0] != (Source{Source: "SHORTS", Views: 700, WatchMinutes: 120}) {
		t.Fatalf("sources %+v", a.Sources)
	}
	if q := f.reports[0]; q.Get("dimensions") != "video" || q.Get("sort") != "-views" || q.Get("maxResults") != "200" || q.Get("startDate") == "" || q.Get("endDate") == "" {
		t.Fatalf("top videos query %v", q)
	}

	f.analytics = "off"
	f.views["v1"] = 600
	a = accountStats(h.refreshStats(), "a-yt")
	if !strings.Contains(a.Problem, "YouTube Analytics API") || a.Totals.Views != 1200 {
		t.Fatalf("Analytics off: %+v", a)
	}
	if v := h.refreshStats().Videos[0]; v.Views != 600 {
		t.Fatalf("the basic numbers stop with Analytics off: %+v", v)
	}
}

func TestStatsKeepGrowthOnlyInsideEachWindow(t *testing.T) {
	h := newHarness(t)
	f := newFakeYouTubeStats(t, h)
	f.views = map[string]int64{"v1": 10}
	h.putPost("p1", OriginWindow, nil, Target{ID: "t1", Status: StatusPublished, ExternalID: "v1"})
	read := func(after time.Duration, views int64) VideoStats {
		h.clock.mu.Lock()
		h.clock.now = start.Add(after)
		h.clock.mu.Unlock()
		f.mu.Lock()
		f.views["v1"] = views
		f.mu.Unlock()
		return h.refreshStats().Videos[0]
	}
	if v := read(30*time.Minute, 10); len(v.Growth) != 0 {
		t.Fatalf("growth before an hour %v", v.Growth)
	}
	if v := read(70*time.Minute, 40); v.Growth["1h"].Views != 40 {
		t.Fatalf("1h %v", v.Growth)
	}
	if v := read(90*time.Minute, 55); v.Growth["1h"].Views != 40 || v.Views != 55 {
		t.Fatalf("a mark is kept once %v", v.Growth)
	}
	if v := read(31*time.Hour, 300); len(v.Growth) != 1 {
		t.Fatalf("24h read 7 hours late %v", v.Growth)
	}
	if v := read(7*24*time.Hour+time.Hour, 900); v.Growth["7d"].Views != 900 {
		t.Fatalf("7d %v", v.Growth)
	}
}

func TestStatsDueEverySixHoursOrAtAMark(t *testing.T) {
	pub, read := start, start.Add(70*time.Minute)
	tg := []Target{{ExternalID: "v1", PublicAt: &pub}}
	r := &accountRecord{At: &read, Posts: map[string]*postRecord{"v1": {At: read, Growth: map[string]Numbers{"1h": {}}}}}
	for _, c := range []struct {
		after time.Duration
		due   bool
	}{{2 * time.Hour, false}, {7 * time.Hour, false}, {7*time.Hour + 11*time.Minute, true}} {
		if got := statsDue(Account{}, r, tg, start.Add(c.after)); got != c.due {
			t.Fatalf("at %v due %v, want %v", c.after, got, c.due)
		}
	}
	read = start.Add(23 * time.Hour)
	if !statsDue(Account{}, r, tg, start.Add(24*time.Hour+5*time.Minute)) {
		t.Fatal("not due at the 24h mark")
	}
}

func TestStatsKeepTheLastNumbersWhenAReadFails(t *testing.T) {
	h := newHarness(t)
	f := newFakeYouTubeStats(t, h)
	f.views = map[string]int64{"v1": 10}
	h.putPost("p1", OriginWindow, nil, Target{ID: "t1", Status: StatusPublished, ExternalID: "v1"})
	h.refreshStats()
	f.slow = true
	s := h.refreshStats()
	if a := accountStats(s, "a-yt"); !strings.Contains(a.Problem, "slow down") || a.Totals.Views != 1200 || s.Videos[0].Views != 10 {
		t.Fatalf("after a failed read %+v %+v", a, s.Videos[0])
	}
	if s.Sync == nil || len(s.Sync.Skipped) != 1 || s.Sync.Skipped[0].Reason != "slowDown" {
		t.Fatalf("the sync before the refresh said nothing: %+v", s.Sync)
	}
}

func TestStatsWaitAfterAFailedRead(t *testing.T) {
	h := newHarness(t)
	f := newFakeYouTubeStats(t, h)
	f.views = map[string]int64{"v1": 10}
	h.putPost("p1", OriginWindow, nil, Target{ID: "t1", Status: StatusPublished, ExternalID: "v1"})
	f.slow = true
	tick := func() int {
		t.Helper()
		before := f.calls
		if err := h.posts.refreshStats(t.Context(), statsDue, nil); err != nil {
			t.Fatal(err)
		}
		return f.calls - before
	}
	if tick() == 0 {
		t.Fatal("the first tick read nothing")
	}
	for range 2 {
		h.clock.Add(statsTick)
		if n := tick(); n != 0 {
			t.Fatalf("%d calls %v after YouTube asked to wait an hour", n, h.clock.Now().Sub(start))
		}
	}
	before := f.calls
	if s := h.refreshStats(); f.calls != before || !strings.Contains(accountStats(s, "a-yt").Problem, "slow down") {
		t.Fatalf("Refresh during the wait: %d calls, %+v", f.calls-before, accountStats(s, "a-yt"))
	}
	f.slow = false
	h.clock.Add(time.Hour)
	if tick() == 0 {
		t.Fatal("not read again once the wait was over")
	}
	if s := h.refreshStats(); accountStats(s, "a-yt").Problem != "" || s.Videos[0].Views != 10 {
		t.Fatalf("after the wait %+v", accountStats(s, "a-yt"))
	}
}

func TestStatsDueAfterAFailureOrTheWaitAsked(t *testing.T) {
	failed := start
	r := &accountRecord{Failed: &failed}
	if statsDue(Account{}, r, nil, start.Add(30*time.Minute)) || !statsDue(Account{}, r, nil, start.Add(statsRetry)) {
		t.Fatal("a failed read is not retried after an hour")
	}
	wait := start.Add(3 * time.Hour)
	r.Wait = &wait
	if statsDue(Account{}, r, nil, start.Add(2*time.Hour)) || startDue(Account{Platform: "youtube"}, r, nil, start.Add(2*time.Hour)) || !statsDue(Account{}, r, nil, wait) {
		t.Fatal("a wait the platform asked for, longer than an hour, was not kept")
	}
	r.failed(codeErr("account_needs_reconnect", "reconnect"), start.Add(2*time.Hour))
	if !r.Failed.Equal(failed) {
		t.Fatal("a login to reconnect counted as a failed read")
	}
}

func TestStatsSayWhatIsNotAllowedWithoutFailing(t *testing.T) {
	h := newHarness(t)
	registered = append(registered, linkedin{})
	h.addAccount("tiktok", "a-tt")
	h.addAccount("linkedin", "a-li")
	h.putPost("p1", OriginWindow, nil, Target{ID: "t1", AccountID: "a-tt", Status: StatusPublished, ExternalID: "pub1"})
	s := h.refreshStats()
	tt, li := accountStats(s, "a-tt"), accountStats(s, "a-li")
	if len(tt.Gives) != 0 || len(tt.Missing) != 1 || tt.Missing[0].Code != "stats_not_allowed" || !tt.Missing[0].CanAsk || tt.Problem != "" || tt.At != nil {
		t.Fatalf("tiktok %+v", tt)
	}
	if li.Note == "" || len(li.Missing) != 0 || li.Problem != "" {
		t.Fatalf("linkedin %+v", li)
	}
	if _, err := h.plats.AllowStats(t.Context(), "a-li", "linkedin-stats"); err == nil {
		t.Fatal("asked LinkedIn for a permission it cannot give")
	}
}

func TestAllowStatsAddsAnalyticsToTheSameChannel(t *testing.T) {
	h := newHarness(t)
	f := newFakeYouTubeStats(t, h)
	f.scope = youtubeScopes + " " + youtubeAnalyticsScopes
	var auth url.Values
	old := openBrowser
	openBrowser = func(u string) {
		p, _ := url.Parse(u)
		auth = p.Query()
		go func() {
			if resp, err := http.Get(auth.Get("redirect_uri") + "?" + url.Values{"code": {"c1"}, "state": {auth.Get("state")}}.Encode()); err == nil {
				resp.Body.Close()
			}
		}()
	}
	t.Cleanup(func() { openBrowser = old })

	f.channel = "UC2"
	_, err := h.plats.AllowStats(t.Context(), "a-yt", youtubeAnalyticsKey)
	var ce *codedError
	if !errors.As(err, &ce) || ce.Code != "wrong_account" {
		t.Fatalf("another channel: %v", err)
	}
	if a, _ := h.plats.account("a-yt"); a.Scope != youtubeScopes {
		t.Fatalf("a refused login changed the account: %q", a.Scope)
	}

	f.channel = "UC1"
	a, err := h.plats.AllowStats(t.Context(), "a-yt", youtubeAnalyticsKey)
	if err != nil {
		t.Fatal(err)
	}
	if auth.Get("include_granted_scopes") != "true" || auth.Get("scope") != youtubeAnalyticsScopes || auth.Get("access_type") != "offline" {
		t.Fatalf("consent %v", auth)
	}
	if a.ID != "a-yt" || !hasScopes(a.Scope, youtubeAnalyticsScopes) || len(statsAccess(*a).Missing) != 0 {
		t.Fatalf("account %+v", a)
	}
	if all, _ := h.plats.Accounts(); len(all) != 5 {
		t.Fatalf("an account was added: %d", len(all))
	}
}

func TestBlueskyCountsLikesRepostsAndReplies(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer jwt" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/xrpc/app.bsky.actor.getProfile":
			w.Write([]byte(`{"followersCount":12,"postsCount":30}`))
		case "/xrpc/app.bsky.feed.getPosts":
			var posts []string
			for _, u := range r.URL.Query()["uris"] {
				posts = append(posts, fmt.Sprintf(`{"uri":%q,"likeCount":5,"repostCount":2,"quoteCount":1,"replyCount":3}`, u))
			}
			fmt.Fprintf(w, `{"posts":[%s]}`, strings.Join(posts, ","))
		default:
			http.Error(w, "no", http.StatusNotFound)
		}
	}))
	defer srv.Close()
	c, err := bluesky{}.Count(context.Background(), srv.URL+" did:plc:dan dan.bsky.social jwt", []string{"at://did:plc:dan/app.bsky.feed.post/1"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if c.Totals != (Totals{Followers: 12, Videos: 30}) || c.Posts["at://did:plc:dan/app.bsky.feed.post/1"] != (Numbers{Likes: 5, Reposts: 3, Comments: 3}) {
		t.Fatalf("count %+v", c)
	}
	if sa := (bluesky{}).Counting(""); slices.Contains(sa.Gives, NumViews) || sa.Note == "" {
		t.Fatalf("bluesky access %+v", sa)
	}
}

func TestStatsKeepOneReadingADayOfEachVideo(t *testing.T) {
	h := newHarness(t)
	f := newFakeYouTubeStats(t, h)
	f.views = map[string]int64{"v1": 10}
	h.putPost("p1", OriginWindow, nil, Target{ID: "t1", Status: StatusPublished, ExternalID: "v1"})
	read := func(after time.Duration, views int64) VideoStats {
		h.clock.mu.Lock()
		h.clock.now = start.Add(after)
		h.clock.mu.Unlock()
		f.mu.Lock()
		f.views["v1"] = views
		f.mu.Unlock()
		return h.refreshStats().Videos[0]
	}
	read(2*time.Hour, 10)
	read(3*time.Hour, 20)
	v := read(26*time.Hour, 70)
	if len(v.History) != 2 || v.History[0].Views != 20 || v.History[1].Views != 70 {
		t.Fatalf("history %+v", v.History)
	}
	for day := range videoHistory + 5 {
		v = read(time.Duration(48+24*day)*time.Hour, int64(100+day))
	}
	if len(v.History) != videoHistory || v.History[len(v.History)-1].Views != int64(100+videoHistory+4) {
		t.Fatalf("kept %d days, last %+v", len(v.History), v.History[len(v.History)-1])
	}
}

func TestStatsDueWhenAVideoWasNeverRead(t *testing.T) {
	pub, read := start, start.Add(time.Hour)
	tg := []Target{{ExternalID: "v1", PublicAt: &pub}, {ExternalID: "v2", PublicAt: &pub}}
	r := &accountRecord{At: &read, Posts: map[string]*postRecord{"v1": {At: read, Growth: map[string]Numbers{"1h": {}}}}}
	if !statsDue(Account{}, r, tg, start.Add(2*time.Hour)) {
		t.Fatal("a video found on the channel waits 6 hours for its numbers")
	}
	// tried once: a video the platform does not count, such as an X post older than 30 days, is not due again
	r.Posts["v2"] = &postRecord{Growth: map[string]Numbers{"1h": {}}}
	if statsDue(Account{}, r, tg, start.Add(2*time.Hour)) {
		t.Fatal("due again for a video the platform did not count")
	}
	if !startDue(Account{Platform: "youtube"}, r, tg, start.Add(2*time.Hour)) || startDue(Account{Platform: "x"}, r, tg, start.Add(2*time.Hour)) {
		t.Fatal("at startup YouTube is read at once and X with its sync")
	}
}

func TestXReadEverySixHoursWithItsSync(t *testing.T) {
	read := start
	r := &accountRecord{At: &read}
	x, yt := Account{Platform: "x"}, Account{Platform: "youtube"}
	if statsDue(x, r, nil, start.Add(7*time.Hour)) || !statsDue(yt, r, nil, start.Add(7*time.Hour)) {
		t.Fatal("X was read on the stats' own 6 hours, apart from its sync")
	}
	if !statsDue(x, &accountRecord{}, nil, start) {
		t.Fatal("an X account never read waits for the next sync")
	}
	if !paidDue(x, r, nil, start.Add(time.Minute)) || paidDue(yt, r, nil, start.Add(time.Minute)) {
		t.Fatal("the sync did not read X's numbers, or read another platform's")
	}
	failed := start.Add(time.Hour)
	r.Failed = &failed
	if statsDue(x, r, nil, failed.Add(time.Minute)) || !statsDue(x, r, nil, failed.Add(statsRetry)) {
		t.Fatal("X was not tried again an hour after a failed read")
	}
	wait := start.Add(time.Hour)
	r.Wait = &wait
	if paidDue(x, r, nil, start.Add(time.Minute)) {
		t.Fatal("the sync read X while X asked Myna to wait")
	}
}

func TestSyncThatBringsInVideosWakesTheStats(t *testing.T) {
	h := newHarness(t)
	f := newFakeYouTubeStats(t, h)
	f.views = map[string]int64{"v9": 5}
	f.uploads = []string{"v9"}
	if _, err := h.posts.SyncPlatforms(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-h.posts.statsKick:
	default:
		t.Fatal("the stats were not woken after videos came in")
	}
}

func TestAllowStatsStopsWithAClearMessage(t *testing.T) {
	h := newHarness(t)
	f := newFakeYouTubeStats(t, h)
	f.scope = youtubeScopes + " " + youtubeAnalyticsScopes
	oldBrowser, oldWait := openBrowser, loginWait
	t.Cleanup(func() { openBrowser, loginWait = oldBrowser, oldWait })
	loginWait = 300 * time.Millisecond
	answer := func(q url.Values) func(string) {
		return func(u string) {
			p, _ := url.Parse(u)
			auth := p.Query()
			q.Set("state", auth.Get("state"))
			go func() {
				if resp, err := http.Get(auth.Get("redirect_uri") + "?" + q.Encode()); err == nil {
					resp.Body.Close()
				}
			}()
		}
	}
	for _, c := range []struct {
		name    string
		browser func(string)
		code    string
		text    string
	}{
		{"never comes back", func(string) {}, "login_timeout", "in time"},
		{"says no", answer(url.Values{"error": {"access_denied"}}), "login_refused", "nothing changed"},
		{"fails", answer(url.Values{"error": {"invalid_scope"}, "error_description": {"Some requested scopes were invalid"}}), "login_refused", "Some requested scopes were invalid"},
	} {
		openBrowser = c.browser
		began := time.Now()
		_, err := h.plats.AllowStats(t.Context(), "a-yt", youtubeAnalyticsKey)
		var ce *codedError
		if !errors.As(err, &ce) || ce.Code != c.code || !strings.Contains(ce.Message, c.text) || time.Since(began) > 5*time.Second {
			t.Fatalf("%s: %v after %v", c.name, err, time.Since(began))
		}
		if a, _ := h.plats.account("a-yt"); a.Scope != youtubeScopes {
			t.Fatalf("%s changed the account: %q", c.name, a.Scope)
		}
	}
	openBrowser = func(string) {}
	loginWait = time.Minute
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(100*time.Millisecond, cancel)
	if _, err := h.plats.AllowStats(ctx, "a-yt", youtubeAnalyticsKey); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}

	openBrowser = answer(url.Values{"code": {"c1"}})
	if a, err := h.plats.AllowStats(t.Context(), "a-yt", youtubeAnalyticsKey); err != nil || !hasScopes(a.Scope, youtubeAnalyticsScopes) {
		t.Fatalf("grant: %v", err)
	}
}

func TestTikTokCountsViewsLikesAndComments(t *testing.T) {
	var asked [][]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer access" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v2/user/info/":
			fmt.Fprint(w, `{"data":{"user":{"follower_count":120,"video_count":7}},"error":{"code":"ok"}}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v2/video/query/" && r.URL.Query().Get("fields") == "id,view_count,like_count,comment_count":
			var body struct {
				Filters struct {
					IDs []string `json:"video_ids"`
				} `json:"filters"`
			}
			json.NewDecoder(r.Body).Decode(&body)
			asked = append(asked, body.Filters.IDs)
			var videos []string
			for _, id := range body.Filters.IDs {
				videos = append(videos, fmt.Sprintf(`{"id":%q,"view_count":900,"like_count":80,"comment_count":4}`, id))
			}
			fmt.Fprintf(w, `{"data":{"videos":[%s]},"error":{"code":"ok"}}`, strings.Join(videos, ","))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
		}
	}))
	defer srv.Close()
	old := tiktokAPI
	tiktokAPI = srv.URL
	defer func() { tiktokAPI = old }()
	var ids []string
	for i := range 25 {
		ids = append(ids, fmt.Sprint(7000000000000000000+i))
	}
	c, err := tiktok{}.Count(t.Context(), "access", ids, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(asked) != 2 || len(asked[0]) != 20 || len(asked[1]) != 5 {
		t.Fatalf("asked %v", asked)
	}
	if c.Totals != (Totals{Followers: 120, Videos: 7}) || len(c.Posts) != 25 || c.Posts[ids[24]] != (Numbers{Views: 900, Likes: 80, Comments: 4}) {
		t.Fatalf("count %+v", c)
	}
}

func TestAllowTikTokStatsKeepsPosting(t *testing.T) {
	h := newHarness(t)
	h.addAccount("tiktok", "a-tt")
	a, _ := h.plats.account("a-tt")
	a.ExternalID, a.Scope = "open1", tiktokScopes
	h.store.Put("account/a-tt", a)
	granted := tiktokScopes + ",video.list,user.info.stats"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/oauth/token/":
			fmt.Fprintf(w, `{"access_token":"access","refresh_token":"refresh2","expires_in":86400,"open_id":"open1","scope":%q}`, granted)
		case "/v2/user/info/":
			fmt.Fprint(w, `{"data":{"user":{"open_id":"open1","display_name":"Dan"}},"error":{"code":"ok"}}`)
		default:
			t.Errorf("unexpected %s", r.URL)
		}
	}))
	defer srv.Close()
	oldAPI := tiktokAPI
	tiktokAPI = srv.URL
	defer func() { tiktokAPI = oldAPI }()
	var auth url.Values
	old := openBrowser
	openBrowser = func(u string) {
		p, _ := url.Parse(u)
		auth = p.Query()
		go func() {
			if resp, err := http.Get(auth.Get("redirect_uri") + "?" + url.Values{"code": {"c1"}, "state": {auth.Get("state")}}.Encode()); err == nil {
				resp.Body.Close()
			}
		}()
	}
	t.Cleanup(func() { openBrowser = old })

	got, err := h.plats.AllowStats(t.Context(), "a-tt", tiktokStatsKey)
	if err != nil {
		t.Fatal(err)
	}
	if auth.Get("scope") != granted {
		t.Fatalf("asked %q", auth.Get("scope"))
	}
	if got.ID != "a-tt" || got.Scope != granted || len(statsAccess(*got).Missing) != 0 || (tiktok{}).Missing(got.Scope) != "" {
		t.Fatalf("account %+v", got)
	}
}

func TestOpenLoginAgainReopensTheSameLogin(t *testing.T) {
	h := newHarness(t)
	f := newFakeYouTubeStats(t, h)
	f.scope = youtubeScopes + " " + youtubeAnalyticsScopes
	old := openBrowser
	t.Cleanup(func() { openBrowser = old })
	opened := make(chan string, 2)
	openBrowser = func(u string) { opened <- u }
	if err := h.plats.OpenLoginAgain("youtube"); err == nil {
		t.Fatal("reopened a login that is not running")
	}
	done := make(chan error, 1)
	go func() {
		_, err := h.plats.AllowStats(t.Context(), "a-yt", youtubeAnalyticsKey)
		done <- err
	}()
	first := <-opened
	if err := h.plats.OpenLoginAgain("youtube"); err != nil {
		t.Fatal(err)
	}
	if again := <-opened; again != first {
		t.Fatalf("opened %q, then %q", first, again)
	}
	p, _ := url.Parse(first)
	q := p.Query()
	resp, err := http.Get(q.Get("redirect_uri") + "?" + url.Values{"code": {"c1"}, "state": {q.Get("state")}}.Encode())
	if err != nil {
		t.Fatalf("the first page's login is gone: %v", err)
	}
	resp.Body.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
