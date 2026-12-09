// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ciranda-dev/myna/internal/web"
)

// xID makes an X post ID for a post made at t: X's IDs hold the time.
func xID(t time.Time, n int) string {
	return strconv.FormatUint(uint64(t.UnixMilli()-1288834974657)<<22|uint64(n), 10)
}

type fakeXPost struct {
	id, text, media string // media: "", "video" or "photo"
	views, likes    int64
}

// fakeX answers like X's API: OAuth, users/me, the account's timeline, posts and the chunked media upload.
type fakeX struct {
	t        *testing.T
	srv      *httptest.Server
	mu       sync.Mutex
	forms    []url.Values
	basic    []string
	posts    []map[string]any
	inits    []map[string]any
	parts    map[string][]int
	sizes    map[string]int
	polls    int
	deleted  []string
	timeline []fakeXPost
	reads    []url.Values
	mes      int
	answer   func(path string) (int, string, http.Header)
	refresh  int
	partFail int
}

func newFakeX(t *testing.T) *fakeX {
	f := &fakeX{t: t, parts: map[string][]int{}, sizes: map[string]int{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	oldAPI, oldAuth, oldPoll, oldBase := xAPI, xAuthURL, xPoll, retryBase
	xAPI, xAuthURL, xPoll, retryBase = f.srv.URL, f.srv.URL+"/i/oauth2/authorize", time.Millisecond, time.Millisecond
	t.Cleanup(func() { xAPI, xAuthURL, xPoll, retryBase = oldAPI, oldAuth, oldPoll, oldBase })
	return f
}

func (f *fakeX) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := r.URL.Path
	if f.answer != nil {
		if status, body, h := f.answer(p); status != 0 {
			for k, v := range h {
				w.Header()[k] = v
			}
			w.WriteHeader(status)
			io.WriteString(w, body)
			return
		}
	}
	if !strings.HasPrefix(p, "/2/oauth2/") && r.Header.Get("Authorization") != "Bearer x-access" {
		http.Error(w, `{"title":"Unauthorized","type":"about:blank","status":401,"detail":"Unauthorized"}`, http.StatusUnauthorized)
		return
	}
	switch {
	case p == "/2/oauth2/token":
		r.ParseForm()
		f.forms = append(f.forms, r.PostForm)
		user, pass, _ := r.BasicAuth()
		f.basic = append(f.basic, user+":"+pass)
		if r.PostForm.Get("grant_type") == "refresh_token" && r.PostForm.Get("refresh_token") == "dead" {
			http.Error(w, `{"error":"invalid_request","error_description":"Value passed for the token was invalid."}`, http.StatusBadRequest)
			return
		}
		f.refresh++
		fmt.Fprintf(w, `{"token_type":"bearer","expires_in":7200,"access_token":"x-access","refresh_token":"x-refresh%d","scope":%q}`, f.refresh, xScopes)
	case p == "/2/oauth2/revoke":
		r.ParseForm()
		f.forms = append(f.forms, r.PostForm)
		w.Write([]byte(`{"revoked":true}`))
	case p == "/2/users/me":
		f.mes++
		w.Write([]byte(`{"data":{"id":"42","name":"Dan","username":"dan","profile_image_url":"https://pbs.twimg.com/dan.jpg","public_metrics":{"followers_count":120,"tweet_count":30}}}`))
	case p == "/2/users/42/tweets":
		q := r.URL.Query()
		f.reads = append(f.reads, q)
		if q.Get("exclude") != "replies,retweets" || q.Get("max_results") != "100" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		since, _ := strconv.ParseUint(q.Get("since_id"), 10, 64)
		startAt, _ := time.Parse(time.RFC3339, q.Get("start_time"))
		endAt, err := time.Parse(time.RFC3339, q.Get("end_time"))
		if err != nil {
			endAt = time.Now().Add(time.Hour)
		}
		var page []fakeXPost
		for _, tp := range f.timeline {
			n, _ := strconv.ParseUint(tp.id, 10, 64)
			at, _ := xCreated(tp.id)
			at = at.Truncate(time.Second)
			if n > since && !at.Before(startAt) && !at.After(endAt) {
				page = append(page, tp)
			}
		}
		from, _ := strconv.Atoi(q.Get("pagination_token"))
		to := min(from+2, len(page))
		var data, media []string
		for _, tp := range page[from:to] {
			at, _ := xCreated(tp.id)
			att := ""
			if tp.media != "" {
				att = fmt.Sprintf(`,"attachments":{"media_keys":["k%s"]}`, tp.id)
				media = append(media, fmt.Sprintf(`{"media_key":"k%s","type":%q,"preview_image_url":"https://pbs.twimg.com/%s.jpg","duration_ms":65000}`, tp.id, tp.media, tp.id))
			}
			data = append(data, fmt.Sprintf(`{"id":%q,"text":%q,"created_at":%q,"public_metrics":{"retweet_count":1,"reply_count":2,"like_count":%d,"quote_count":3,"impression_count":%d}%s}`,
				tp.id, tp.text, at.UTC().Format(time.RFC3339), tp.likes, tp.views, att))
		}
		next := ""
		if to < len(page) {
			next = strconv.Itoa(to)
		}
		fmt.Fprintf(w, `{"data":[%s],"includes":{"media":[%s]},"meta":{"next_token":%q}}`, strings.Join(data, ","), strings.Join(media, ","), next)
	case p == "/2/tweets" && r.Method == http.MethodPost:
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		f.posts = append(f.posts, body)
		fmt.Fprintf(w, `{"data":{"id":"190%d","text":"x"}}`, len(f.posts))
	case strings.HasPrefix(p, "/2/tweets/") && r.Method == http.MethodDelete:
		f.deleted = append(f.deleted, strings.TrimPrefix(p, "/2/tweets/"))
		w.Write([]byte(`{"data":{"deleted":true}}`))
	case strings.HasPrefix(p, "/2/tweets/"):
		fmt.Fprintf(w, `{"data":{"id":%q},"includes":{"media":[{"media_key":"k","type":"video","preview_image_url":"https://pbs.twimg.com/v.jpg"}]}}`, strings.TrimPrefix(p, "/2/tweets/"))
	case p == "/2/media/upload/initialize":
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		f.inits = append(f.inits, body)
		fmt.Fprintf(w, `{"data":{"id":"m%d","media_key":"7_m%d","expires_after_secs":86400}}`, len(f.inits), len(f.inits))
	case strings.HasSuffix(p, "/append"):
		id := strings.TrimSuffix(strings.TrimPrefix(p, "/2/media/upload/"), "/append")
		if f.partFail > 0 {
			f.partFail--
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		file, _, err := r.FormFile("media")
		if err != nil {
			f.t.Errorf("append without media: %v", err)
			return
		}
		b, _ := io.ReadAll(file)
		i, _ := strconv.Atoi(r.FormValue("segment_index"))
		f.parts[id] = append(f.parts[id], i)
		f.sizes[id] += len(b)
		w.WriteHeader(http.StatusNoContent)
	case strings.HasSuffix(p, "/finalize"):
		id := strings.TrimSuffix(strings.TrimPrefix(p, "/2/media/upload/"), "/finalize")
		if f.inits[len(f.inits)-1]["media_category"] == "tweet_video" {
			fmt.Fprintf(w, `{"data":{"id":%q,"processing_info":{"state":"pending","check_after_secs":1}}}`, id)
			return
		}
		fmt.Fprintf(w, `{"data":{"id":%q}}`, id)
	case p == "/2/media/upload":
		if r.URL.Query().Get("command") != "STATUS" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		f.polls++
		state := "in_progress"
		if f.polls > 1 {
			state = "succeeded"
		}
		fmt.Fprintf(w, `{"data":{"id":%q,"processing_info":{"state":%q,"check_after_secs":1}}}`, r.URL.Query().Get("media_id"), state)
	default:
		f.t.Errorf("unexpected %s %s", r.Method, p)
		http.Error(w, "no", http.StatusNotFound)
	}
}

func xJob(media ...Media) Job {
	return Job{Access: func(context.Context) (string, error) { return "x-access", nil }, Media: media, Description: "Hello #x", Options: map[string]any{}}
}

func xFile(t *testing.T, name string, size int) Media {
	path := filepath.Join(t.TempDir(), name)
	b := make([]byte, size)
	for i := range b {
		b[i] = byte(i)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return Media{Path: path, Name: name, Size: int64(size)}
}

func TestXConnect(t *testing.T) {
	f := newFakeX(t)
	acc, _ := newService(t)
	if _, err := acc.Create("Daniel"); err != nil {
		t.Fatal(err)
	}
	plats := newPlatformService(acc.store, acc)
	if _, err := plats.SetKeys("x", "client", "secret"); err != nil {
		t.Fatal(err)
	}
	oldPort, oldOpen := xPort, openBrowser
	xPort = 0
	var authURL atomic.Value
	openBrowser = func(u string) {
		authURL.Store(u)
		go func() {
			q, _ := url.Parse(u)
			resp, err := http.Get(q.Query().Get("redirect_uri") + "?code=c1&state=" + url.QueryEscape(q.Query().Get("state")))
			if err == nil {
				resp.Body.Close()
			}
		}()
	}
	t.Cleanup(func() { xPort, openBrowser = oldPort, oldOpen })
	a, err := plats.Connect(context.Background(), "x")
	if err != nil {
		t.Fatal(err)
	}
	if a.ExternalID != "42" || a.Name != "Dan" || a.Photo != "https://pbs.twimg.com/dan.jpg" || a.Status != AccountOK || a.Scope != xScopes {
		t.Fatalf("account %+v", a)
	}
	q, _ := url.Parse(authURL.Load().(string))
	v := q.Query()
	if q.Path != "/i/oauth2/authorize" || v.Get("scope") != xScopes || v.Get("code_challenge_method") != "S256" || v.Get("code_challenge") == "" ||
		!strings.HasSuffix(v.Get("redirect_uri"), "/x/callback") || !strings.HasPrefix(v.Get("redirect_uri"), "http://127.0.0.1:") {
		t.Fatalf("authorize %s", q)
	}
	form := f.forms[0]
	if f.basic[0] != "client:secret" || form.Get("code") != "c1" || form.Get("grant_type") != "authorization_code" ||
		form.Get("redirect_uri") != v.Get("redirect_uri") || form.Get("code_verifier") == "" || form.Get("client_id") != "client" {
		t.Fatalf("token request %v %v", form, f.basic)
	}
	if tok, err := plats.access(context.Background(), a.ID); err != nil || tok != "x-access" {
		t.Fatalf("access %q %v", tok, err)
	}

	tk, err := xPlatform{}.Refresh(context.Background(), Keys{ClientID: "client", Secret: "secret"}, "x-refresh1")
	if err != nil || tk.Refresh != "x-refresh2" {
		t.Fatalf("refresh %+v %v", tk, err)
	}
	_, err = xPlatform{}.Refresh(context.Background(), Keys{ClientID: "client", Secret: "secret"}, "dead")
	var ae *web.APIError
	if !errors.As(err, &ae) || ae.Reason != "invalid_grant" {
		t.Fatalf("dead refresh token: %v", err)
	}
	xPlatform{}.Revoke(context.Background(), Keys{ClientID: "client", Secret: "secret"}, "x-refresh2")
	if last := f.forms[len(f.forms)-1]; last.Get("token") != "x-refresh2" || last.Get("token_type_hint") != "refresh_token" {
		t.Fatalf("revoke %v", last)
	}
}

func TestXVideo(t *testing.T) {
	f := newFakeX(t)
	f.partFail = 1
	m := xFile(t, "clip.mp4", 9<<20)
	m.Kind, m.Type = "video", "video/mp4"
	j := xJob(m)
	j.Options = map[string]any{"reply_settings": "following", "made_with_ai": true, "paid_partnership": false}
	var last [2]int64
	processing := false
	j.Progress = func(sent, total int64) { last = [2]int64{sent, total} }
	j.Processing = func() { processing = true }
	res, err := xPlatform{}.Publish(context.Background(), j)
	if err != nil {
		t.Fatal(err)
	}
	if res.ExternalID != "1901" || res.URL != "https://x.com/i/status/1901" || res.Status != StatusPublished {
		t.Fatalf("result %+v", res)
	}
	init := f.inits[0]
	if init["media_type"] != "video/mp4" || init["media_category"] != "tweet_video" || init["total_bytes"] != float64(9<<20) {
		t.Fatalf("initialize %v", init)
	}
	if !slices.Equal(f.parts["m1"], []int{0, 1, 2}) || f.sizes["m1"] != 9<<20 {
		t.Fatalf("parts %v, %d bytes", f.parts["m1"], f.sizes["m1"])
	}
	if f.polls != 2 || !processing || last != [2]int64{9 << 20, 9 << 20} {
		t.Fatalf("polls %d, processing %v, progress %v", f.polls, processing, last)
	}
	post := f.posts[0]
	b, _ := json.Marshal(post)
	if string(b) != `{"made_with_ai":true,"media":{"media_ids":["m1"]},"reply_settings":"following","text":"Hello #x"}` {
		t.Fatalf("post %s", b)
	}
}

func TestXPictures(t *testing.T) {
	f := newFakeX(t)
	var ms []Media
	for i := range 2 {
		m := xFile(t, fmt.Sprintf("p%d.png", i), 1000)
		m.Kind, m.Type = "image", "image/png"
		ms = append(ms, m)
	}
	if _, err := (xPlatform{}).Publish(context.Background(), xJob(ms...)); err != nil {
		t.Fatal(err)
	}
	if len(f.inits) != 2 || f.inits[0]["media_category"] != "tweet_image" || f.inits[1]["media_type"] != "image/png" || f.polls != 0 {
		t.Fatalf("initialize %v, polls %d", f.inits, f.polls)
	}
	ids := f.posts[0]["media"].(map[string]any)["media_ids"].([]any)
	if len(ids) != 2 || ids[0] != "m1" || ids[1] != "m2" {
		t.Fatalf("media %v", ids)
	}
	five := make([]Media, 5)
	if _, err := (xPlatform{}).Publish(context.Background(), xJob(append(five[:0], ms[0], ms[0], ms[0], ms[0], ms[0])...)); err == nil || !strings.Contains(err.Error(), "up to 4 pictures") {
		t.Fatal(err)
	}
	webm := Media{Kind: "video", Type: "video/webm", Path: ms[0].Path}
	if _, err := (xPlatform{}).Publish(context.Background(), xJob(webm)); err == nil || !strings.Contains(err.Error(), "MP4 and MOV") {
		t.Fatal(err)
	}
}

func TestXFollowUpSharesTheLink(t *testing.T) {
	f := newFakeX(t)
	if got := followText("New video out", nil, xDescription); got != "New video out {link}" {
		t.Fatal(got)
	}
	if got := followText("Watch {link} now", nil, xDescription); got != "Watch {link} now" {
		t.Fatal(got)
	}
	vars := followVars("Video", "Me", youtubeDescription, "https://youtu.be/abc")
	text, _, err := fill(followText("New video out", nil, xDescription), vars, xDescription.Body)
	if err != nil {
		t.Fatal(err)
	}
	j := xJob()
	j.Description, j.Link = text, &Link{URL: "https://youtu.be/abc", Title: "Video"}
	if _, err := (xPlatform{}).Publish(context.Background(), j); err != nil {
		t.Fatal(err)
	}
	if f.posts[0]["text"] != "New video out https://youtu.be/abc" || f.posts[0]["media"] != nil {
		t.Fatalf("post %v", f.posts[0])
	}
	// the link X adds counts: 256 letters, a space and 23 fill the 280
	if _, _, err := fill(followText(strings.Repeat("a", 257), nil, xDescription), vars, xDescription.Body); err == nil {
		t.Fatal("a follow-up whose added link goes over 280 passed")
	}
}

func TestXLength(t *testing.T) {
	for _, c := range []struct {
		text string
		n    int
	}{
		{"hello", 5},
		{"olá", 3},
		{"ola\u0301", 3},
		{"see https://example.com/a/very/long/path/that/is/longer/than/twenty/three", 4 + 23},
		{"see https://example.com/a.", 4 + 23 + 1},
		{"https://en.wikipedia.org/wiki/Myna_(bird)", 23},
		{"https://example.com/日本", 23 + 4},
		{"http://localhost:3000", 21},
		{"ciranda.dev", 23},
		{"go to www.example.co.jp/path?q=1 now", 6 + 23 + 4},
		{"詳細はexample.comで", 6 + 23 + 2},
		{"t.co", 23},
		{"README.md and notes.txt", 23},
		{"README.md/x", 23},
		{"me@example.com", 14},
		{"café.com", 23},
		{"über.de/x", 23},
		{"my_site.com", 11},
		{"www.my_site.com", 15},
		{"a_b.example.com", 23},
		{"example.com.Then", 23 + 5},
		{strings.Repeat("a", 64) + ".com", 68},
		{"日本", 4},
		{strings.Repeat("故", 141), 282},
		{"👍", 2},
		{"👍🏽", 2},
		{"👨‍👩‍👧", 2},
		{"🇧🇷", 2},
		{"1️⃣", 2},
		{"🏴\U000e0067\U000e0062\U000e0065\U000e006e\U000e0067\U000e007f", 2},
		{strings.Repeat("😷", 141), 282},
		{"“quoted” — dash", 15},
		{"…", 2},
	} {
		if got := xLength(c.text); got != c.n {
			t.Errorf("xLength(%q) = %d, want %d", c.text, got, c.n)
		}
	}
	j := xJob()
	j.Description = strings.Repeat("日", 141)
	if _, err := (xPlatform{}).Publish(context.Background(), j); err == nil || !strings.Contains(err.Error(), "counts 282 characters") {
		t.Fatal(err)
	}
}

func TestXAnswers(t *testing.T) {
	f := newFakeX(t)
	reset := strconv.FormatInt(time.Now().Add(90*time.Second).Unix(), 10)
	for _, c := range []struct {
		status int
		body   string
		header http.Header
		check  func(error) bool
	}{
		{http.StatusPaymentRequired, `{"title":"CreditsDepleted","detail":"Your enrolled account does not have any credits.","type":"https://api.x.com/2/problems/credits-depleted","billing_url":"https://console.x.com"}`, nil,
			func(err error) bool {
				return strings.Contains(err.Error(), "no credits left") && !errors.Is(err, errMaybePosted)
			}},
		{http.StatusTooManyRequests, `{"title":"Too Many Requests"}`, http.Header{"X-Rate-Limit-Reset": {reset}},
			func(err error) bool {
				var rl *web.RateLimitError
				return errors.As(err, &rl) && rl.Wait > 60*time.Second && rl.Wait <= 90*time.Second
			}},
		{http.StatusForbidden, `{"title":"Forbidden","detail":"You are not allowed to create a Tweet with duplicate content.","type":"about:blank","status":403}`, nil,
			func(err error) bool {
				return err.Error() == "myna: X refused it: You are not allowed to create a Tweet with duplicate content."
			}},
		{http.StatusBadRequest, `{"errors":[{"message":"text is too long"}],"title":"Invalid Request","type":"https://api.x.com/2/problems/invalid-request"}`, nil,
			func(err error) bool {
				var ae *web.APIError
				return errors.As(err, &ae) && ae.Reason == "invalid-request" && strings.Contains(err.Error(), "text is too long")
			}},
		{http.StatusBadGateway, `bad gateway`, nil, func(err error) bool { return errors.Is(err, errMaybePosted) }},
	} {
		f.answer = func(path string) (int, string, http.Header) {
			if path == "/2/tweets" {
				return c.status, c.body, c.header
			}
			return 0, "", nil
		}
		_, err := xPlatform{}.Publish(context.Background(), xJob())
		if err == nil || !c.check(err) {
			t.Errorf("%d: %v", c.status, err)
		}
	}
}

func TestXCheckCountDeleteLive(t *testing.T) {
	f := newFakeX(t)
	now := time.Now()
	gone, kept, old := xID(now.Add(-48*time.Hour), 1), xID(now.Add(-24*time.Hour), 2), xID(now.Add(-60*24*time.Hour), 3)
	other := xID(now.Add(-time.Hour), 4)
	f.timeline = []fakeXPost{{id: other, text: "chat"}, {id: kept, text: "video", media: "video", views: 900, likes: 40}}
	got, err := xPlatform{}.Check(context.Background(), "x-access", []string{gone, kept, old})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[kept].State != FoundPublic || got[gone].State != FoundRemoved {
		t.Fatalf("check %v", got)
	}
	from, _ := xCreated(gone)
	if q := f.reads[0]; q.Get("start_time") != from.UTC().Truncate(time.Second).Format(time.RFC3339) || q.Get("end_time") != "" {
		t.Fatalf("read %v", q)
	}
	c, err := xPlatform{}.Count(context.Background(), "x-access", []string{kept, old}, false)
	if err != nil {
		t.Fatal(err)
	}
	if c.Totals != (Totals{Followers: 120, Videos: 30}) || len(c.Posts) != 1 || c.Posts[kept] != (Numbers{Views: 900, Likes: 40, Comments: 2, Reposts: 4}) {
		t.Fatalf("count %+v", c)
	}
	n := len(f.reads)
	if got, err := (xPlatform{}).Check(context.Background(), "x-access", []string{old}); err != nil || len(got) != 0 || len(f.reads) != n {
		t.Fatalf("an old post was read back: %v %v", got, err)
	}
	if err := (xPlatform{}).Delete(context.Background(), "x-access", kept); err != nil || f.deleted[0] != kept {
		t.Fatal(err, f.deleted)
	}
	if live, thumb, err := (xPlatform{}).Live(context.Background(), "x-access", kept); !live || thumb != "https://pbs.twimg.com/v.jpg" || err != nil {
		t.Fatal(live, thumb, err)
	}
}

func TestXOneReadOfTheAccountPerCycle(t *testing.T) {
	f := newFakeX(t)
	now := time.Now()
	recent, older, oldest := xID(now.Add(-2*time.Hour), 1), xID(now.Add(-3*24*time.Hour), 2), xID(now.Add(-90*24*time.Hour), 3)
	f.timeline = []fakeXPost{{id: recent, text: "new", media: "video", views: 7}, {id: older, text: "older", media: "video", views: 9},
		{id: oldest, text: "oldest", media: "video"}}
	ctx := withXCycle(t.Context())
	if _, err := (xPlatform{}).Check(ctx, "x-access", []string{recent, older}); err != nil {
		t.Fatal(err)
	}
	listed, err := xPlatform{}.List(ctx, "x-access", map[string]bool{recent: true}, now.Add(-6*time.Hour))
	if err != nil || len(listed) != 0 {
		t.Fatalf("list %v %v", listed, err)
	}
	c, err := xPlatform{}.Count(ctx, "x-access", []string{recent, older}, false)
	if err != nil || c.Posts[recent].Views != 7 || c.Posts[older].Views != 9 || c.Totals.Followers != 120 {
		t.Fatalf("count %+v %v", c, err)
	}
	if f.mes != 1 || len(f.reads) != 1 {
		t.Fatalf("users/me %d times, timeline %d times", f.mes, len(f.reads))
	}
	// a first listing wants the whole timeline: only the posts older than the cycle's read are asked for
	listed, err = xPlatform{}.List(ctx, "x-access", map[string]bool{}, time.Time{})
	if err != nil || len(listed) != 3 {
		t.Fatalf("whole list %v %v", listed, err)
	}
	if q := f.reads[1]; q.Get("start_time") != "" || q.Get("end_time") != f.reads[0].Get("start_time") || f.mes != 1 {
		t.Fatalf("second read %v, users/me %d times", q, f.mes)
	}
	if _, err := (xPlatform{}).Count(withXCycle(t.Context()), "x-access", []string{recent}, false); err != nil || f.mes != 2 || len(f.reads) != 3 {
		t.Fatalf("a new cycle did not read again: %v %d %d", err, f.mes, len(f.reads))
	}
}

func TestXFailedReadIsNotTriedAgainInTheCycle(t *testing.T) {
	f := newFakeX(t)
	recent := xID(time.Now().Add(-time.Hour), 1)
	f.timeline = []fakeXPost{{id: recent, media: "video"}}
	reset := strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)
	tries := 0
	f.answer = func(path string) (int, string, http.Header) {
		if strings.HasSuffix(path, "/tweets") {
			tries++
			return http.StatusTooManyRequests, `{"title":"Too Many Requests"}`, http.Header{"X-Rate-Limit-Reset": {reset}}
		}
		return 0, "", nil
	}
	ctx := withXCycle(t.Context())
	var rl *web.RateLimitError
	if _, err := (xPlatform{}).Check(ctx, "x-access", []string{recent}); !errors.As(err, &rl) {
		t.Fatal(err)
	}
	if _, err := (xPlatform{}).List(ctx, "x-access", nil, time.Time{}); !errors.As(err, &rl) {
		t.Fatal(err)
	}
	if _, err := (xPlatform{}).Count(ctx, "x-access", []string{recent}, false); !errors.As(err, &rl) || f.mes != 1 || tries != 1 {
		t.Fatal(err, f.mes, tries)
	}
}

func TestXOlderReadThatFailsKeepsWhatWasRead(t *testing.T) {
	f := newFakeX(t)
	now := time.Now()
	recent, oldest := xID(now.Add(-2*time.Hour), 1), xID(now.Add(-90*24*time.Hour), 2)
	f.timeline = []fakeXPost{{id: recent, media: "video", views: 7}, {id: oldest, media: "video"}}
	ctx := withXCycle(t.Context())
	if _, err := (xPlatform{}).Check(ctx, "x-access", []string{recent}); err != nil {
		t.Fatal(err)
	}
	f.answer = func(path string) (int, string, http.Header) {
		if strings.HasSuffix(path, "/tweets") {
			return http.StatusPaymentRequired, `{"title":"CreditsDepleted","type":"https://api.x.com/2/problems/credits-depleted"}`, nil
		}
		return 0, "", nil
	}
	if _, err := (xPlatform{}).List(ctx, "x-access", nil, time.Time{}); err == nil {
		t.Fatal("a failed older read listed nothing without saying so")
	}
	if c, err := (xPlatform{}).Count(ctx, "x-access", []string{recent}, false); err != nil || c.Posts[recent].Views != 7 {
		t.Fatalf("the numbers already read were lost: %+v %v", c, err)
	}
}

func TestXReadCutAtTheLimitIsNotReadAgainInTheCycle(t *testing.T) {
	f := newFakeX(t)
	now := time.Now()
	for i := range xMaxListed + 1 {
		f.timeline = append(f.timeline, fakeXPost{id: xID(now.Add(-time.Duration(i)*time.Second), 10)})
	}
	gone := xID(now.Add(-48*time.Hour), 1)
	ctx := withXCycle(t.Context())
	if _, err := (xPlatform{}).List(ctx, "x-access", nil, now.Add(-24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	n := len(f.reads)
	got, err := xPlatform{}.Check(ctx, "x-access", []string{gone})
	if err != nil || len(got) != 0 || len(f.reads) != n {
		t.Fatalf("check %v %v, %d more reads", got, err, len(f.reads)-n)
	}
}

func TestSyncReadsXNumbersFromTheSameRead(t *testing.T) {
	h := newHarness(t)
	f := newFakeX(t)
	registered = append(slices.Clone(registered), xPlatform{})
	h.addAccount("x", "a-x")
	now := time.Now()
	mine, video := xID(now.Add(-2*time.Hour), 1), xID(now.Add(-3*time.Hour), 2)
	f.timeline = []fakeXPost{{id: mine, text: "mine", media: "video", views: 50}, {id: video, text: "Trip", media: "video", views: 80}}
	at := now.Add(-2 * time.Hour)
	h.put("p1", Target{ID: "t1", AccountID: "a-x", Platform: "x", ExternalID: mine, Status: StatusPublished, PublicAt: &at})
	if res := h.sync(); res.Imported != 1 {
		t.Fatalf("sync %+v", res)
	}
	st, err := h.posts.Stats()
	if err != nil {
		t.Fatal(err)
	}
	if a := accountStats(st, "a-x"); a.Totals.Followers != 120 {
		t.Fatalf("x account %+v", a)
	}
	views := map[string]int64{}
	for _, v := range st.Videos {
		views[v.Title] = v.Views
	}
	if views["Video p1"] != 50 || views["Trip"] != 80 {
		t.Fatalf("views %v", views)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.mes != 1 || len(f.reads) != 2 {
		t.Fatalf("users/me %d times, timeline %d times", f.mes, len(f.reads))
	}
}

func TestXCheckStopsAtTheLimitWithoutRemoving(t *testing.T) {
	f := newFakeX(t)
	now := time.Now()
	gone := xID(now.Add(-48*time.Hour), 1)
	for i := range xMaxListed + 1 {
		f.timeline = append(f.timeline, fakeXPost{id: xID(now.Add(-time.Duration(i)*time.Second), 10)})
	}
	got, err := xPlatform{}.Check(context.Background(), "x-access", []string{gone})
	if err != nil || len(got) != 0 {
		t.Fatalf("check %v %v", got, err)
	}
}

func TestSyncBringsInXVideosAndThenOnlyNewOnes(t *testing.T) {
	h := newHarness(t)
	f := newFakeX(t)
	registered = append(slices.Clone(registered), xPlatform{})
	h.addAccount("x", "a-x")
	now := time.Now()
	mine, video, text := xID(now.Add(-2*time.Hour), 1), xID(now.Add(-3*time.Hour), 2), xID(now.Add(-4*time.Hour), 3)
	f.timeline = []fakeXPost{{id: mine, text: "mine", media: "video"}, {id: video, text: "Trip to Rio\nmore https://t.co/abc", media: "video"},
		{id: text, text: "just text"}, {id: xID(now.Add(-5*time.Hour), 4), text: "pic", media: "photo"}}
	h.put("p1", Target{ID: "t1", AccountID: "a-x", ExternalID: mine})
	res := h.sync()
	if res.Imported != 1 || res.ImportedOn["x"] != 1 || len(res.Skipped) != 0 {
		t.Fatalf("sync %+v", res)
	}
	got := h.imported()[video]
	if got.Title != "Trip to Rio" || got.URL != "https://x.com/i/status/"+video || got.Thumbnail != "https://pbs.twimg.com/"+video+".jpg" || got.Status != StatusPublished {
		t.Fatalf("imported %+v", got)
	}
	var since time.Time
	if ok, _ := h.store.Get("listed/a-x", &since); !ok || !since.Equal(start) {
		t.Fatalf("listed %v %v", ok, since)
	}
	f.mu.Lock()
	f.reads = nil
	f.mu.Unlock()
	h.sync()
	f.mu.Lock()
	defer f.mu.Unlock()
	var starts []string
	for _, q := range f.reads {
		if q.Get("pagination_token") == "" {
			starts = append(starts, q.Get("start_time"))
		}
	}
	if slices.Contains(starts, "") || !slices.Contains(starts, start.Add(-time.Hour).Format(time.RFC3339)) {
		t.Fatalf("second listing read from %v", starts)
	}
	if err := h.plats.RemoveAccount(t.Context(), "a-x"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := h.store.Get("listed/a-x", &since); ok {
		t.Fatal("the listing time outlived the account")
	}
}

func TestXCheckCountsAsX(t *testing.T) {
	for _, c := range []struct {
		text string
		ok   bool
	}{
		{strings.Repeat("日", 140), true},
		{strings.Repeat("日", 141), false},
		{strings.Repeat("😷", 141), false},
		{"See https://example.com/" + strings.Repeat("a", 300), true},
		{"ciranda.dev " + strings.Repeat("a", 256), true},
		{"ciranda.dev " + strings.Repeat("a", 257), false},
	} {
		p := Post{Media: []Media{{Kind: "video", Type: "video/mp4", Size: 1}}, Description: c.text}
		tg := Target{ID: "x"}
		var codes []string
		(&PostService{}).checkMedia(&p, &tg, xDescription, "X", func(_, _, code, _ string) { codes = append(codes, code) })
		if (len(codes) == 0) != c.ok {
			t.Errorf("%.30q: %v", c.text, codes)
		}
	}
}
