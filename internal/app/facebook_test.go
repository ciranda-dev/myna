// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ciranda-dev/myna/internal/web"
)

const (
	fbPage  = "1001"
	fbPage2 = "1002"
	fbPost  = "1001_2001"
)

type fbAnswer struct {
	status int
	body   string
}

type fbPart struct {
	fields url.Values
	file   []byte
}

type fbUpload struct {
	header http.Header
	body   []byte
}

// fakeFacebook answers Facebook's login, the Graph API, graph-video and the Reels upload host. answers overrides
// one request, keyed "METHOD /path" or "METHOD /path|fields" (or |metric, or |upload_phase).
type fakeFacebook struct {
	t       *testing.T
	url     string
	mu      sync.Mutex
	paths   []string
	forms   map[string][]url.Values
	queries map[string][]url.Values
	auth    map[string]string
	parts   map[string][]fbPart
	uploads []fbUpload
	answers map[string]fbAnswer
	granted []string
	pages   []string
	photos  int
	videos  int
	slow    time.Duration
	chunk   int64
	video   []byte
	drop    func(key string, form url.Values) bool
}

func fbPageJSON(id, name, token, tasks string) string {
	return fmt.Sprintf(`{"id":%q,"name":%q,"access_token":%q,"tasks":%s,"picture":{"data":{"url":"https://p.example/%s.jpg"}}}`, id, name, token, tasks, id)
}

func newFakeFacebook(t *testing.T) *fakeFacebook {
	f := &fakeFacebook{t: t, forms: map[string][]url.Values{}, queries: map[string][]url.Values{}, auth: map[string]string{},
		parts: map[string][]fbPart{}, answers: map[string]fbAnswer{}, chunk: 400_000,
		granted: []string{"pages_show_list", "pages_manage_posts", "pages_read_engagement"},
		pages: []string{
			fbPageJSON(fbPage, "Ciranda", "page-token-1", `["ANALYZE","ADVERTISE","MODERATE","CREATE_CONTENT","MANAGE"]`),
			fbPageJSON("1003", "Only Insights", "page-token-3", `["ANALYZE"]`),
			fbPageJSON(fbPage2, "Kolo", "page-token-2", `["CREATE_CONTENT"]`),
		}}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	f.url = srv.URL
	oldAuth, oldAPI, oldVideo := facebookAuthURL, facebookAPI, facebookVideoAPI
	facebookAuthURL, facebookAPI, facebookVideoAPI = srv.URL+"/dialog", srv.URL, srv.URL+"/gv"
	t.Cleanup(func() {
		srv.Close()
		facebookAuthURL, facebookAPI, facebookVideoAPI = oldAuth, oldAPI, oldVideo
	})
	return f
}

func (f *fakeFacebook) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := strings.Replace(r.URL.Path, "/"+facebookVersion, "", 1)
	key := r.Method + " " + p
	q := r.URL.Query()
	f.paths = append(f.paths, key)
	f.queries[key] = append(f.queries[key], q)
	f.auth[key] = r.Header.Get("Authorization")
	var part fbPart
	switch {
	case strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/"):
		if err := r.ParseMultipartForm(32 << 20); err != nil {
			f.t.Errorf("%s: %v", key, err)
		}
		part.fields = url.Values(r.MultipartForm.Value)
		for _, fhs := range r.MultipartForm.File {
			file, _ := fhs[0].Open()
			part.file, _ = io.ReadAll(file)
			file.Close()
		}
		f.parts[key] = append(f.parts[key], part)
	case strings.HasPrefix(p, "/upload/"):
		time.Sleep(f.slow)
		b, _ := io.ReadAll(r.Body)
		f.uploads = append(f.uploads, fbUpload{header: r.Header.Clone(), body: b})
	default:
		r.ParseForm()
		f.forms[key] = append(f.forms[key], r.PostForm)
	}
	form := r.PostForm
	if part.fields != nil {
		form = part.fields
	}
	all := url.Values{}
	for k, v := range q {
		all[k] = v
	}
	for k, v := range form {
		all[k] = v
	}
	if f.drop != nil && f.drop(key, all) {
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			conn.Close()
		}
		return
	}
	sel := cmp.Or(q.Get("fields"), q.Get("metric"), r.PostForm.Get("upload_phase"))
	if a, ok := f.answers[key+"|"+sel]; ok {
		w.WriteHeader(a.status)
		fmt.Fprint(w, a.body)
		return
	}
	if a, ok := f.answers[key]; ok {
		w.WriteHeader(a.status)
		fmt.Fprint(w, a.body)
		return
	}
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	switch {
	case key == "GET /oauth/access_token" && q.Get("grant_type") == "fb_exchange_token":
		fmt.Fprint(w, `{"access_token":"long","token_type":"bearer","expires_in":5183944}`)
	case key == "GET /oauth/access_token":
		fmt.Fprint(w, `{"access_token":"short","token_type":"bearer","expires_in":5183944}`)
	case key == "GET /me/permissions":
		var data []string
		for _, g := range f.granted {
			data = append(data, fmt.Sprintf(`{"permission":%q,"status":"granted"}`, g))
		}
		data = append(data, `{"permission":"business_management","status":"declined"}`)
		fmt.Fprintf(w, `{"data":[%s]}`, strings.Join(data, ","))
	case key == "GET /me/accounts":
		first, rest := f.pages, []string(nil)
		if len(f.pages) > 2 {
			first, rest = f.pages[:2], f.pages[2:]
		}
		if q.Get("after") == "cur1" {
			fmt.Fprintf(w, `{"data":[%s],"paging":{"cursors":{"before":"cur1","after":"cur2"}}}`, strings.Join(rest, ","))
			return
		}
		paging := `{"cursors":{"before":"cur0","after":"cur1"}}`
		if rest != nil {
			paging = `{"cursors":{"before":"cur0","after":"cur1"},"next":"https://graph.facebook.com/next"}`
		}
		fmt.Fprintf(w, `{"data":[%s],"paging":%s}`, strings.Join(first, ","), paging)
	case key == "GET /me" && token == "long":
		fmt.Fprint(w, `{"name":"Daniel","id":"9"}`)
	case key == "GET /me" && sel == "followers_count":
		fmt.Fprint(w, `{"followers_count":1234,"id":"1001"}`)
	case key == "GET /me":
		id, name := fbPage, "Ciranda"
		if token == "page-token-2" {
			id, name = fbPage2, "Kolo"
		}
		fmt.Fprintf(w, `{"id":%q,"name":%q,"picture":{"data":{"url":"https://p.example/%s.jpg"}}}`, id, name, id)
	case key == "POST /"+fbPage+"/feed":
		fmt.Fprintf(w, `{"id":%q}`, fbPost)
	case key == "POST /"+fbPage+"/photos":
		f.photos++
		fmt.Fprintf(w, `{"id":"ph%d"}`, f.photos)
	case key == "POST /"+fbPage+"/photo_stories":
		fmt.Fprint(w, `{"success":true,"post_id":"st1"}`)
	case key == "POST /"+fbPage+"/video_reels" && r.PostForm.Get("upload_phase") == "start":
		f.videos++
		fmt.Fprintf(w, `{"video_id":"r%d","upload_url":"%s/upload/r%d"}`, f.videos, f.url, f.videos)
	case key == "POST /"+fbPage+"/video_reels":
		fmt.Fprint(w, `{"success":true}`)
	case key == "POST /"+fbPage+"/video_stories" && r.PostForm.Get("upload_phase") == "start":
		f.videos++
		fmt.Fprintf(w, `{"video_id":"vs%d","upload_url":"%s/upload/vs%d"}`, f.videos, f.url, f.videos)
	case key == "POST /"+fbPage+"/video_stories":
		fmt.Fprint(w, `{"success":true,"post_id":"vs1post"}`)
	case strings.HasPrefix(key, "POST /upload/"):
		fmt.Fprint(w, `{"success":true}`)
	case key == "POST /gv/"+fbPage+"/videos" && r.PostForm.Get("upload_phase") == "start":
		size, _ := strconv.ParseInt(r.PostForm.Get("file_size"), 10, 64)
		f.video = make([]byte, size)
		f.videos++
		fmt.Fprintf(w, `{"video_id":"v%d","upload_session_id":"us1","start_offset":"0","end_offset":"%d"}`, f.videos, min(f.chunk, size))
	case key == "POST /gv/"+fbPage+"/videos" && part.fields.Get("upload_phase") == "transfer":
		start, _ := strconv.ParseInt(part.fields.Get("start_offset"), 10, 64)
		copy(f.video[start:], part.file)
		next := start + int64(len(part.file))
		fmt.Fprintf(w, `{"start_offset":"%d","end_offset":"%d"}`, next, min(next+f.chunk, int64(len(f.video))))
	case key == "POST /gv/"+fbPage+"/videos":
		fmt.Fprint(w, `{"success":true}`)
	case r.Method == http.MethodGet && sel == "permalink_url":
		fmt.Fprintf(w, `{"permalink_url":"https://www.facebook.com/permalink%s","id":%q}`, p, strings.TrimPrefix(p, "/"))
	case r.Method == http.MethodPost && strings.Count(p, "/") == 1, r.Method == http.MethodDelete:
		fmt.Fprint(w, `{"success":true}`)
	default:
		f.t.Errorf("unexpected %s %s", key, r.URL.RawQuery)
		http.NotFound(w, r)
	}
}

func (f *fakeFacebook) answer(key string, status int, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers[key] = fbAnswer{status, body}
}

func (f *fakeFacebook) called(key string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Contains(f.paths, key)
}

func (f *fakeFacebook) count(key string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, p := range f.paths {
		if p == key {
			n++
		}
	}
	return n
}

func (f *fakeFacebook) phases(key, phase string) int {
	n := 0
	for _, form := range f.sent(key) {
		if form.Get("upload_phase") == phase {
			n++
		}
	}
	return n
}

func (f *fakeFacebook) sent(key string) []url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.forms[key])
}

func (f *fakeFacebook) last(key string) url.Values {
	s := f.sent(key)
	if len(s) == 0 {
		return nil
	}
	return s[len(s)-1]
}

func (f *fakeFacebook) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.paths)
}

const fbGone = `{"error":{"message":"Unsupported get request. Object with ID 'gone' does not exist","type":"GraphMethodException","code":100,"error_subcode":33}}`

const fbDeadLogin = `{"error":{"message":"Error validating access token","type":"OAuthException","code":190,"error_subcode":460}}`

type fbBrowser struct {
	auth atomic.Value
	deny atomic.Bool
}

func (b *fbBrowser) url() *url.URL {
	u, _ := url.Parse(b.auth.Load().(string))
	return u
}

func fbLoginWorld(t *testing.T) (*fakeFacebook, *PlatformService, *keychain, string, *fbBrowser) {
	f := newFakeFacebook(t)
	_, ps, kc, person := platformsFor(t)
	if _, err := ps.SetKeys("facebook", "app-id", "app-secret"); err != nil {
		t.Fatal(err)
	}
	b := &fbBrowser{}
	oldPort, oldOpen := facebookPort, openBrowser
	facebookPort = 0
	openBrowser = func(u string) {
		b.auth.Store(u)
		auth, _ := url.Parse(u)
		q := auth.Query()
		back := url.Values{"code": {"c1"}, "state": {q.Get("state")}}
		if b.deny.Load() {
			back = url.Values{"error": {"access_denied"}, "error_reason": {"user_denied"}, "error_description": {"Permissions error"}, "state": {q.Get("state")}}
		}
		go func() {
			resp, err := http.Get(q.Get("redirect_uri") + "?" + back.Encode())
			if err == nil {
				resp.Body.Close()
			}
		}()
	}
	t.Cleanup(func() { facebookPort, openBrowser = oldPort, oldOpen })
	return f, ps, kc, person, b
}

func TestFacebookConnectAddsEveryPage(t *testing.T) {
	f, ps, _, _, b := fbLoginWorld(t)
	ctx := context.Background()
	first, err := ps.Connect(ctx, "facebook")
	if err != nil {
		t.Fatal(err)
	}
	auth := b.url()
	q := auth.Query()
	redirect := q.Get("redirect_uri")
	if auth.Path != "/dialog" || q.Get("client_id") != "app-id" || q.Get("response_type") != "code" || q.Get("scope") != facebookScopes ||
		q.Get("state") == "" || !strings.HasPrefix(redirect, "http://localhost:") || !strings.HasSuffix(redirect, "/facebook/callback/") {
		t.Fatalf("dialog %s", auth)
	}
	ex := f.queries["GET /oauth/access_token"]
	if len(ex) != 2 {
		t.Fatalf("exchanges %v", ex)
	}
	if c := ex[0]; c.Get("client_id") != "app-id" || c.Get("client_secret") != "app-secret" || c.Get("redirect_uri") != redirect || c.Get("code") != "c1" {
		t.Fatalf("code exchange %v", c)
	}
	if l := ex[1]; l.Get("grant_type") != "fb_exchange_token" || l.Get("client_id") != "app-id" || l.Get("client_secret") != "app-secret" || l.Get("fb_exchange_token") != "short" {
		t.Fatalf("long-lived exchange %v", l)
	}
	if f.auth["GET /me/permissions"] != "Bearer long" || f.auth["GET /me/accounts"] != "Bearer long" {
		t.Fatalf("auth %v", f.auth)
	}
	pages := f.queries["GET /me/accounts"]
	if len(pages) != 2 || pages[0].Get("fields") != "id,name,access_token,tasks,picture{url}" || pages[0].Has("after") || pages[1].Get("after") != "cur1" {
		t.Fatalf("pages asked %v", pages)
	}
	if first.ExternalID != fbPage || first.Name != "Ciranda" || first.Platform != "facebook" {
		t.Fatalf("first %+v", first)
	}
	all, _ := ps.Accounts()
	if len(all) != 2 {
		t.Fatalf("accounts %+v", all)
	}
	tokens := map[string]string{fbPage: "page-token-1", fbPage2: "page-token-2"}
	names := map[string]string{fbPage: "Ciranda", fbPage2: "Kolo"}
	ids := map[string]string{}
	for _, a := range all {
		ids[a.ExternalID] = a.ID
		if a.Name != names[a.ExternalID] || a.Photo != "https://p.example/"+a.ExternalID+".jpg" || a.AuthorizedBy != "Daniel" || a.ExpiresAt != nil ||
			a.Status != AccountOK || a.Scope != "pages_show_list,pages_manage_posts,pages_read_engagement" {
			t.Fatalf("account %+v", a)
		}
		if tok, err := ps.access(ctx, a.ID); err != nil || tok != tokens[a.ExternalID] {
			t.Fatalf("access of %s: %q %v", a.Name, tok, err)
		}
	}

	f.mu.Lock()
	f.pages[2] = fbPageJSON(fbPage2, "Kolo Labs", "page-token-2b", `["CREATE_CONTENT"]`)
	f.mu.Unlock()
	again, err := ps.Connect(ctx, "facebook")
	if err != nil || again.ID != first.ID {
		t.Fatalf("reconnect %+v %v", again, err)
	}
	all, _ = ps.Accounts()
	if len(all) != 2 {
		t.Fatalf("%d accounts after reconnecting", len(all))
	}
	for _, a := range all {
		if a.ID != ids[a.ExternalID] {
			t.Fatalf("a new account for %s", a.Name)
		}
		if a.ExternalID == fbPage2 && a.Name != "Kolo Labs" {
			t.Fatalf("not renamed %+v", a)
		}
	}
	if tok, _ := ps.access(ctx, ids[fbPage2]); tok != "page-token-2b" {
		t.Fatalf("the new Page login was not kept: %q", tok)
	}

	a := all[0]
	a.Scope = "pages_show_list,pages_read_engagement"
	ps.store.Put("account/"+a.ID, a)
	all, _ = ps.Accounts()
	i := slices.IndexFunc(all, func(x Account) bool { return x.ID == a.ID })
	if all[i].Status != AccountNeedsReconnect || all[i].Reason != (facebook{}).Missing(a.Scope) || !strings.Contains(all[i].Reason, "permission to post") {
		t.Fatalf("a login without posting %+v", all[i])
	}
}

func TestFacebookConnectFailures(t *testing.T) {
	t.Run("cancelled", func(t *testing.T) {
		_, ps, _, _, b := fbLoginWorld(t)
		b.deny.Store(true)
		_, err := ps.Connect(context.Background(), "facebook")
		if err == nil || err.Error() != "myna: The Facebook login was cancelled, so Myna cannot post to your Pages." {
			t.Fatal(err)
		}
	})
	t.Run("no pages", func(t *testing.T) {
		f, ps, _, _, _ := fbLoginWorld(t)
		f.pages = []string{fbPageJSON("1003", "Only Insights", "page-token-3", `["ANALYZE"]`)}
		if _, err := ps.Connect(context.Background(), "facebook"); !errors.Is(err, errNoFacebookPages) {
			t.Fatal(err)
		}
		if all, _ := ps.Accounts(); len(all) != 0 {
			t.Fatalf("accounts %+v", all)
		}
	})
	t.Run("server trouble", func(t *testing.T) {
		f, ps, _, _, _ := fbLoginWorld(t)
		f.answer("GET /oauth/access_token", 503, `{"error":{"message":"Service unavailable","code":2}}`)
		if _, err := ps.Connect(context.Background(), "facebook"); err == nil || strings.Contains(err.Error(), "App secret") {
			t.Fatal(err)
		}
	})
	t.Run("keys refused", func(t *testing.T) {
		f, ps, _, _, _ := fbLoginWorld(t)
		f.answer("GET /oauth/access_token", 400, `{"error":{"message":"Error validating client secret.","type":"OAuthException","code":1}}`)
		_, err := ps.Connect(context.Background(), "facebook")
		if err == nil || !strings.Contains(err.Error(), "Check the App ID and App secret") || !strings.Contains(err.Error(), "/facebook/callback/") || strings.Contains(err.Error(), "app-secret") {
			t.Fatal(err)
		}
	})
}

func TestFacebookLoginPortBusy(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	old := facebookPort
	facebookPort = ln.Addr().(*net.TCPAddr).Port
	defer func() { facebookPort = old }()
	_, err = facebook{}.Login(context.Background(), Keys{ClientID: "c", Secret: "s"})
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("port %d, which another app is using", facebookPort)) {
		t.Fatal(err)
	}
}

func TestFacebookAllowStatsAsksReadInsights(t *testing.T) {
	f, ps, _, _, b := fbLoginWorld(t)
	ctx := context.Background()
	first, err := ps.Connect(ctx, "facebook")
	if err != nil {
		t.Fatal(err)
	}
	if sa := statsAccess(*first); slices.Contains(sa.Gives, NumViews) || len(sa.Missing) != 1 || sa.Missing[0].Key != facebookStatsKey || !sa.Missing[0].CanAsk {
		t.Fatalf("before %+v", sa)
	}
	f.mu.Lock()
	f.granted = append(f.granted, facebookInsights)
	saved := f.pages
	f.pages = []string{saved[2]}
	f.mu.Unlock()
	if _, err := ps.AllowStats(ctx, first.ID, facebookStatsKey); err == nil || !strings.Contains(err.Error(), "that login does not include Ciranda") {
		t.Fatalf("another Page: %v", err)
	}
	f.mu.Lock()
	f.pages = saved
	f.mu.Unlock()
	all, _ := ps.Accounts()
	for _, x := range all {
		if x.ExternalID == fbPage2 {
			ps.store.Delete("account/" + x.ID)
		}
	}
	a, err := ps.AllowStats(ctx, first.ID, facebookStatsKey)
	if err != nil {
		t.Fatal(err)
	}
	if got := b.url().Query().Get("scope"); got != facebookScopes+",read_insights" {
		t.Fatalf("scope asked %q", got)
	}
	if a.ID != first.ID || !hasScopes(a.Scope, facebookInsights) {
		t.Fatalf("account %+v", a)
	}
	all, _ = ps.Accounts()
	if len(all) != 1 || all[0].ID != first.ID {
		t.Fatalf("a removed Page came back: %+v", all)
	}
	if sa := statsAccess(all[0]); !slices.Contains(sa.Gives, NumViews) || len(sa.Missing) != 0 {
		t.Fatalf("after %+v", sa)
	}
	if tok, err := ps.access(ctx, first.ID); err != nil || tok != "page-token-1" {
		t.Fatalf("access %q %v", tok, err)
	}
	if _, err := ps.AllowStats(ctx, first.ID, facebookStatsKey); err == nil {
		t.Fatal("asked again for what was given")
	}
	if _, err := (facebook{}).AllowStats(ctx, Keys{}, "other"); err == nil {
		t.Fatal("an unknown key")
	}
}

func TestFacebookCounting(t *testing.T) {
	sa := facebook{}.Counting(facebookScopes)
	if slices.Contains(sa.Gives, NumViews) || !slices.Equal(sa.Gives, []string{NumLikes, NumComments, NumReposts, NumFollowers}) ||
		len(sa.Missing) != 1 || sa.Missing[0].Key != facebookStatsKey || !slices.Equal(sa.Missing[0].Numbers, []string{NumViews}) || sa.Note == "" {
		t.Fatalf("without insights %+v", sa)
	}
	sa = facebook{}.Counting(facebookScopes + "," + facebookInsights)
	if !slices.Contains(sa.Gives, NumViews) || len(sa.Missing) != 0 {
		t.Fatalf("with insights %+v", sa)
	}
}

func fbJob(session **Session, media ...Media) Job {
	j := testJob("", session)
	j.Owner, j.Media, j.Options = fbPage, media, map[string]any{}
	j.Title, j.Description = "Birds", "Five birds that pick locks #birds"
	return j
}

func fbVideo(t *testing.T, w, h int, seconds float64, size int) (Media, []byte) {
	b := make([]byte, size)
	for i := range b {
		b[i] = byte(i * 7)
	}
	return Media{Path: writeTemp(t, "v.mp4", b), Kind: "video", Type: "video/mp4", Size: int64(size), Width: w, Height: h, Duration: seconds}, b
}

func fbPicture(t *testing.T, name string, fill byte) (Media, []byte) {
	b := bytes.Repeat([]byte{fill}, 5000)
	return Media{Path: writeTemp(t, name, b), Kind: "image", Type: "image/jpeg", Size: int64(len(b)), Width: 1080, Height: 1080}, b
}

func fbLater(d time.Duration) *time.Time {
	at := time.Now().Add(d).Truncate(time.Second)
	return &at
}

func TestFacebookPublishesALinkFollowUp(t *testing.T) {
	f := newFakeFacebook(t)
	var session *Session
	j := fbJob(&session)
	j.Description = "New video: https://youtu.be/abc"
	j.Link = &Link{URL: "https://youtu.be/abc", Title: "New video"}
	res, err := facebook{}.Publish(context.Background(), j)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusPublished || res.ExternalID != fbPost || res.URL != "https://www.facebook.com/permalink/"+fbPost {
		t.Fatalf("%+v", res)
	}
	form := f.last("POST /" + fbPage + "/feed")
	if form.Get("message") != j.Description || form.Get("link") != "https://youtu.be/abc" || form.Has("published") || form.Has("access_token") {
		t.Fatalf("feed %v", form)
	}
	if f.auth["POST /"+fbPage+"/feed"] != "Bearer access" {
		t.Fatalf("auth %q", f.auth["POST /"+fbPage+"/feed"])
	}
}

func TestFacebookPublishesPictures(t *testing.T) {
	for _, scheduled := range []bool{false, true} {
		t.Run(fmt.Sprint("scheduled ", scheduled), func(t *testing.T) {
			f := newFakeFacebook(t)
			var session *Session
			m1, b1 := fbPicture(t, "a.jpg", 'a')
			m2, b2 := fbPicture(t, "b.jpg", 'b')
			j := fbJob(&session, m1, m2)
			if scheduled {
				j.ScheduleAt = fbLater(48 * time.Hour)
			}
			var sent []int64
			j.Progress = func(s, total int64) { sent = append(sent, s, total) }
			res, err := facebook{}.Publish(context.Background(), j)
			if err != nil {
				t.Fatal(err)
			}
			want := StatusPublished
			if scheduled {
				want = StatusScheduled
			}
			if res.Status != want || res.ExternalID != fbPost || res.URL != "https://www.facebook.com/permalink/"+fbPost {
				t.Fatalf("%+v", res)
			}
			parts := f.parts["POST /"+fbPage+"/photos"]
			if len(parts) != 2 || !bytes.Equal(parts[0].file, b1) || !bytes.Equal(parts[1].file, b2) {
				t.Fatalf("pictures %d", len(parts))
			}
			for _, p := range parts {
				if p.fields.Get("published") != "false" || p.fields.Has("temporary") != scheduled || scheduled && p.fields.Get("temporary") != "true" {
					t.Fatalf("picture fields %v", p.fields)
				}
			}
			form := f.last("POST /" + fbPage + "/feed")
			if form.Get("message") != j.Description || form.Get("attached_media[0]") != `{"media_fbid":"ph1"}` || form.Get("attached_media[1]") != `{"media_fbid":"ph2"}` {
				t.Fatalf("feed %v", form)
			}
			if scheduled {
				if form.Get("scheduled_publish_time") != strconv.FormatInt(j.ScheduleAt.Unix(), 10) || form.Get("published") != "false" || form.Get("unpublished_content_type") != "SCHEDULED" {
					t.Fatalf("scheduled feed %v", form)
				}
			} else if form.Has("scheduled_publish_time") || form.Has("published") {
				t.Fatalf("feed %v", form)
			}
			if !slices.Equal(sent, []int64{5000, 10000, 10000, 10000}) {
				t.Fatalf("progress %v", sent)
			}
		})
	}
}

func TestFacebookPublishesAPhotoStory(t *testing.T) {
	f := newFakeFacebook(t)
	var session *Session
	m, b := fbPicture(t, "s.jpg", 's')
	j := fbJob(&session, m)
	j.Options = map[string]any{"type": "story"}
	res, err := facebook{}.Publish(context.Background(), j)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusPublished || res.ExternalID != facebookStory+"st1" || res.URL != "https://www.facebook.com/permalink/st1" {
		t.Fatalf("%+v", res)
	}
	parts := f.parts["POST /"+fbPage+"/photos"]
	if len(parts) != 1 || !bytes.Equal(parts[0].file, b) || parts[0].fields.Get("published") != "false" || parts[0].fields.Has("temporary") {
		t.Fatalf("picture %+v", parts)
	}
	if form := f.last("POST /" + fbPage + "/photo_stories"); form.Get("photo_id") != "ph1" {
		t.Fatalf("story %v", form)
	}
	if f.called("POST /" + fbPage + "/feed") {
		t.Fatal("a story went to the feed")
	}
}

func TestFacebookPublishesAReel(t *testing.T) {
	for _, scheduled := range []bool{false, true} {
		t.Run(fmt.Sprint("scheduled ", scheduled), func(t *testing.T) {
			f := newFakeFacebook(t)
			var session *Session
			m, video := fbVideo(t, 1080, 1920, 42, 1_200_000)
			j := fbJob(&session, m)
			if scheduled {
				j.ScheduleAt = fbLater(48 * time.Hour)
			}
			processing := false
			j.Processing = func() { processing = true }
			res, err := facebook{}.Publish(context.Background(), j)
			if err != nil {
				t.Fatal(err)
			}
			want := StatusPublished
			if scheduled {
				want = StatusScheduled
			}
			if res.Status != want || res.ExternalID != "r1" || res.URL != "https://www.facebook.com/reel/r1" || !processing {
				t.Fatalf("%+v processing %v", res, processing)
			}
			forms := f.sent("POST /" + fbPage + "/video_reels")
			if len(forms) != 2 || forms[0].Get("upload_phase") != "start" {
				t.Fatalf("reel requests %v", forms)
			}
			if len(f.uploads) != 1 {
				t.Fatalf("%d uploads", len(f.uploads))
			}
			h := f.uploads[0].header
			if h.Get("Authorization") != "OAuth access" || h.Get("offset") != "0" || h.Get("file_size") != fmt.Sprint(len(video)) || !bytes.Equal(f.uploads[0].body, video) {
				t.Fatalf("upload %v (%d bytes)", h, len(f.uploads[0].body))
			}
			fin := forms[1]
			if fin.Get("upload_phase") != "finish" || fin.Get("video_id") != "r1" || fin.Get("description") != j.Description {
				t.Fatalf("finish %v", fin)
			}
			if scheduled {
				if fin.Get("video_state") != "SCHEDULED" || fin.Get("scheduled_publish_time") != strconv.FormatInt(j.ScheduleAt.Unix(), 10) || fin.Has("published") {
					t.Fatalf("scheduled finish %v", fin)
				}
			} else if fin.Get("video_state") != "PUBLISHED" || fin.Has("scheduled_publish_time") {
				t.Fatalf("finish %v", fin)
			}
			if session == nil || session.ID != "r1" || session.URL != "" {
				t.Fatalf("session %+v", session)
			}
		})
	}
}

func TestFacebookReelNotConfirmed(t *testing.T) {
	f := newFakeFacebook(t)
	f.answer("POST /"+fbPage+"/video_reels|finish", 200, `{"success":false}`)
	var session *Session
	m, _ := fbVideo(t, 1080, 1920, 42, 1000)
	if _, err := (facebook{}).Publish(context.Background(), fbJob(&session, m)); err == nil || !errors.Is(err, errMaybePosted) {
		t.Fatalf("an unconfirmed Reel: %v", err)
	}
}

func TestFacebookTooLateToSchedule(t *testing.T) {
	f := newFakeFacebook(t)
	var session *Session
	m, _ := fbVideo(t, 1080, 1920, 42, 1000)
	j := fbJob(&session, m)
	j.ScheduleAt = fbLater(5 * time.Minute)
	if _, err := (facebook{}).Publish(context.Background(), j); !errors.Is(err, errTooClose) {
		t.Fatal(err)
	}
	if paths := f.requests(); len(paths) != 0 {
		t.Fatalf("sent %v", paths)
	}
}

func TestFacebookContinuesAReel(t *testing.T) {
	for _, tc := range []struct {
		name, status  string
		start, upload bool
		offset        int
		finish        bool
	}{
		{"cut short", `{"status":{"video_status":"processing","uploading_phase":{"status":"in_progress","bytes_transfered":500000}}}`, false, true, 500000, true},
		{"already posted", `{"status":{"video_status":"ready","publishing_phase":{"status":"complete","publish_status":"published"}}}`, false, false, 0, false},
		{"expired", `{"status":{"video_status":"expired"}}`, true, true, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeFacebook(t)
			f.answer("GET /r1|status", 200, tc.status)
			session := &Session{ID: "r1", URL: f.url + "/upload/r1", ExpiresAt: time.Now().Add(time.Hour)}
			m, video := fbVideo(t, 1080, 1920, 42, 1_200_000)
			j := fbJob(&session, m)
			res, err := facebook{}.Publish(context.Background(), j)
			if err != nil || res.ExternalID != "r1" || res.Status != StatusPublished {
				t.Fatalf("%+v %v", res, err)
			}
			starts := 0
			for _, form := range f.sent("POST /" + fbPage + "/video_reels") {
				if form.Get("upload_phase") == "start" {
					starts++
				}
			}
			if starts > 0 != tc.start || len(f.uploads) > 0 != tc.upload || f.last("POST /"+fbPage+"/video_reels").Get("upload_phase") == "finish" != tc.finish {
				t.Fatalf("calls %v", f.requests())
			}
			if tc.upload {
				h := f.uploads[0].header
				if h.Get("offset") != fmt.Sprint(tc.offset) || h.Get("file_size") != fmt.Sprint(len(video)) || !bytes.Equal(f.uploads[0].body, video[tc.offset:]) {
					t.Fatalf("upload %v (%d bytes)", h, len(f.uploads[0].body))
				}
			}
		})
	}
}

func TestFacebookPublishesAVideoStory(t *testing.T) {
	f := newFakeFacebook(t)
	var session *Session
	m, video := fbVideo(t, 1080, 1920, 20, 300_000)
	j := fbJob(&session, m)
	j.Options = map[string]any{"type": "story"}
	res, err := facebook{}.Publish(context.Background(), j)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusPublished || res.ExternalID != facebookStory+"vs1post" || res.URL != "https://www.facebook.com/permalink/vs1post" {
		t.Fatalf("%+v", res)
	}
	forms := f.sent("POST /" + fbPage + "/video_stories")
	if len(forms) != 2 || forms[0].Get("upload_phase") != "start" {
		t.Fatalf("story requests %v", forms)
	}
	if fin := forms[1]; fin.Get("upload_phase") != "finish" || fin.Get("video_id") != "vs1" || fin.Has("video_state") || fin.Has("description") {
		t.Fatalf("finish %v", fin)
	}
	if len(f.uploads) != 1 || !bytes.Equal(f.uploads[0].body, video) || f.uploads[0].header.Get("Authorization") != "OAuth access" {
		t.Fatalf("upload %d", len(f.uploads))
	}
	if f.called("POST /" + fbPage + "/video_reels") {
		t.Fatal("a story went out as a Reel")
	}
}

func TestFacebookContinuesAVideoStory(t *testing.T) {
	f := newFakeFacebook(t)
	f.answer("GET /vs1|status", 200, `{"status":{"video_status":"ready","publishing_phase":{"status":"complete","publish_status":"published"}}}`)
	session := &Session{ID: "vs1", ExpiresAt: time.Now().Add(time.Hour)}
	m, _ := fbVideo(t, 1080, 1920, 20, 300_000)
	j := fbJob(&session, m)
	j.Options = map[string]any{"type": "story"}
	res, err := facebook{}.Publish(context.Background(), j)
	if err != nil || res.Status != StatusPublished || res.ExternalID != facebookStory+"vs1" || !strings.Contains(res.Note, "already posted") {
		t.Fatalf("%+v %v", res, err)
	}
	if len(f.uploads) != 0 || f.called("POST /"+fbPage+"/video_stories") {
		t.Fatalf("posted the story again: %v", f.requests())
	}

	f = newFakeFacebook(t)
	f.answer("GET /vs1|status", 200, `{"status":{"video_status":"processing","uploading_phase":{"status":"in_progress","bytes_transfered":100000}}}`)
	session = &Session{ID: "vs1", URL: f.url + "/upload/vs1", ExpiresAt: time.Now().Add(time.Hour)}
	m, video := fbVideo(t, 1080, 1920, 20, 300_000)
	j = fbJob(&session, m)
	j.Options = map[string]any{"type": "story"}
	if res, err = (facebook{}).Publish(context.Background(), j); err != nil || res.ExternalID != facebookStory+"vs1post" {
		t.Fatalf("%+v %v", res, err)
	}
	if len(f.uploads) != 1 || f.uploads[0].header.Get("offset") != "100000" || !bytes.Equal(f.uploads[0].body, video[100000:]) {
		t.Fatalf("uploads %d", len(f.uploads))
	}
	if forms := f.sent("POST /" + fbPage + "/video_stories"); len(forms) != 1 || forms[0].Get("upload_phase") != "finish" || forms[0].Get("video_id") != "vs1" {
		t.Fatalf("story requests %v", forms)
	}
}

func TestFacebookPublishesAVideo(t *testing.T) {
	for _, tc := range []struct {
		name      string
		w, h      int
		seconds   float64
		scheduled bool
		typ       string
	}{
		{"long", 1080, 1920, 300, false, ""},
		{"horizontal", 1920, 1080, 30, true, ""},
		{"chosen", 1080, 1920, 30, false, "video"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeFacebook(t)
			var session *Session
			m, video := fbVideo(t, tc.w, tc.h, tc.seconds, 1_000_000)
			j := fbJob(&session, m)
			if tc.typ != "" {
				j.Options = map[string]any{"type": tc.typ}
			}
			if tc.scheduled {
				j.ScheduleAt = fbLater(48 * time.Hour)
			}
			var progress []int64
			j.Progress = func(s, total int64) { progress = append(progress, s) }
			res, err := facebook{}.Publish(context.Background(), j)
			if err != nil {
				t.Fatal(err)
			}
			want := StatusPublished
			if tc.scheduled {
				want = StatusScheduled
			}
			if res.Status != want || res.ExternalID != "v1" || res.URL != "https://www.facebook.com/"+fbPage+"/videos/v1" {
				t.Fatalf("%+v", res)
			}
			key := "POST /gv/" + fbPage + "/videos"
			forms := f.sent(key)
			if len(forms) < 2 || forms[0].Get("upload_phase") != "start" || forms[0].Get("file_size") != "1000000" {
				t.Fatalf("start %v", forms)
			}
			parts := f.parts[key]
			if len(parts) != 3 {
				t.Fatalf("%d parts", len(parts))
			}
			for i, p := range parts {
				if p.fields.Get("upload_phase") != "transfer" || p.fields.Get("upload_session_id") != "us1" || p.fields.Get("start_offset") != fmt.Sprint(i*400_000) {
					t.Fatalf("part %d %v", i, p.fields)
				}
			}
			if !bytes.Equal(f.video, video) || !slices.Equal(progress, []int64{400_000, 800_000, 1_000_000}) {
				t.Fatalf("sent %d bytes, progress %v", len(f.video), progress)
			}
			fin := forms[len(forms)-1]
			if fin.Get("upload_phase") != "finish" || fin.Get("upload_session_id") != "us1" || fin.Get("title") != "Birds" || fin.Get("description") != j.Description {
				t.Fatalf("finish %v", fin)
			}
			if tc.scheduled {
				if fin.Get("published") != "false" || fin.Get("scheduled_publish_time") != strconv.FormatInt(j.ScheduleAt.Unix(), 10) || fin.Get("unpublished_content_type") != "SCHEDULED" {
					t.Fatalf("scheduled finish %v", fin)
				}
			} else if fin.Has("published") || fin.Has("scheduled_publish_time") {
				t.Fatalf("finish %v", fin)
			}
			if f.auth[key] != "Bearer access" || f.called("POST /"+fbPage+"/video_reels") {
				t.Fatalf("calls %v", f.requests())
			}
		})
	}
}

func TestFacebookChecksTheMediaFirst(t *testing.T) {
	f := newFakeFacebook(t)
	var session *Session
	video := func(w, h int, s float64) Media {
		return Media{Path: "/nowhere/v.mp4", Kind: "video", Type: "video/mp4", Size: 1000, Width: w, Height: h, Duration: s}
	}
	picture := func(size int64) Media {
		return Media{Path: "/nowhere/p.jpg", Kind: "image", Type: "image/jpeg", Size: size}
	}
	eleven := make([]Media, 11)
	for i := range eleven {
		eleven[i] = picture(1000)
	}
	for _, tc := range []struct {
		media []Media
		typ   string
		want  string
	}{
		{[]Media{video(1080, 1920, 120)}, "reel", "A Facebook Reel is 3 to 90 seconds and this video is 2:00"},
		{[]Media{video(1920, 1080, 30)}, "reel", "A Facebook Reel is a vertical video"},
		{eleven, "", "up to 10 pictures and this one has 11"},
		{[]Media{picture(1000), picture(1000)}, "story", "A Facebook story takes one video or one picture"},
		{[]Media{video(1080, 1920, 61)}, "story", "3 to 60 seconds and this one is 1:01"},
		{[]Media{picture(10<<20 + 1)}, "", "Facebook takes pictures up to 10 MB"},
		{[]Media{{Path: "/nowhere/p.webp", Kind: "image", Type: "image/webp", Size: 1000}}, "", "JPEG or PNG"},
		{[]Media{{Path: "/nowhere/v.webm", Kind: "video", Type: "video/webm", Size: 1000, Width: 1920, Height: 1080, Duration: 30}}, "", "MP4 or MOV"},
	} {
		j := fbJob(&session, tc.media...)
		if tc.typ != "" {
			j.Options = map[string]any{"type": tc.typ}
		}
		if _, err := (facebook{}).Publish(context.Background(), j); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", tc.want, err)
		}
	}
	j := fbJob(&session, picture(1000))
	j.Owner = ""
	if _, err := (facebook{}).Publish(context.Background(), j); err == nil || !strings.Contains(err.Error(), "Reconnect Facebook Pages") {
		t.Fatal(err)
	}
	if paths := f.requests(); len(paths) != 0 {
		t.Fatalf("refused media reached Facebook: %v", paths)
	}
}

func TestFacebookErrorsArePlain(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		want   string
		limit  bool
	}{
		{400, fbDeadLogin, "Reconnect Facebook Pages", false},
		{400, `{"error":{"message":"(#4) Application request limit reached","code":4}}`, "", true},
		{400, `{"error":{"message":"(#17) User request limit reached","code":17}}`, "", true},
		{400, `{"error":{"message":"(#32) Page request limit reached","code":32}}`, "", true},
		{400, `{"error":{"message":"(#613) Calls to this api have exceeded the rate limit","code":613}}`, "", true},
		{400, `{"error":{"message":"(#80001) There have been too many calls to this Page account","code":80001}}`, "", true},
		{400, `{"error":{"message":"(#80014) Too many calls","code":80014}}`, "", true},
		{429, `slow down`, "", true},
		{403, `{"error":{"message":"(#10) Application does not have permission for this action","code":10}}`, "Check that your Meta app has the Page permissions", false},
		{400, `{"error":{"message":"(#200) Requires pages_manage_posts permission","code":200}}`, "Check that your Meta app has the Page permissions", false},
		{400, `{"error":{"message":"Duplicate status message","code":506,"error_subcode":1455006}}`, "copy of a post the Page just made", false},
		{400, `{"error":{"message":"It looks like you were misusing this feature","code":368,"error_subcode":1390008}}`, "against its rules", false},
		{400, fbGone, "could not find it", false},
		{400, `{"error":{"message":"Invalid parameter","code":100}}`, "Facebook refused it: Invalid parameter.", false},
		{400, `{"error":{"message":"Invalid parameter","code":100,"error_subcode":1363026,"error_user_msg":"The video is too long for a Reel."}}`, "Facebook refused it: The video is too long for a Reel.", false},
		{500, `{"error":{"message":"An unknown error has occurred.","code":1}}`, "on its side", false},
	} {
		rec := httptest.NewRecorder()
		rec.WriteHeader(tc.status)
		rec.WriteString(tc.body)
		err := facebookError(rec.Result())
		var rl *web.RateLimitError
		if tc.limit {
			if !errors.As(err, &rl) {
				t.Errorf("%s: %v", tc.body, err)
			}
			continue
		}
		var ae *web.APIError
		if !errors.As(err, &ae) || ae.Raw != tc.body || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "{") {
			t.Errorf("%s: %v", tc.body, err)
		}
	}
	rec := httptest.NewRecorder()
	rec.WriteHeader(400)
	rec.WriteString(fbDeadLogin)
	if !rejected(facebookError(rec.Result())) {
		t.Fatal("an ended login is not seen as one")
	}
}

func TestFacebookPostingAnswers(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		maybe  bool
		limit  bool
		want   string
	}{
		{"server trouble", 503, `{"error":{"message":"Service temporarily unavailable","code":2}}`, true, false, "may have been posted"},
		{"copy", 400, `{"error":{"message":"Duplicate status message","code":506}}`, false, false, "copy of a post"},
		{"limit", 400, `{"error":{"message":"(#32) Page request limit reached","code":32}}`, false, true, ""},
		{"ended login", 400, fbDeadLogin, false, false, "Reconnect Facebook Pages"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeFacebook(t)
			f.answer("POST /"+fbPage+"/feed", tc.status, tc.body)
			var session *Session
			j := fbJob(&session)
			j.Link = &Link{URL: "https://youtu.be/abc"}
			_, err := facebook{}.Publish(context.Background(), j)
			var rl *web.RateLimitError
			switch {
			case err == nil:
				t.Fatal("posted")
			case tc.maybe != errors.Is(err, errMaybePosted):
				t.Fatalf("maybe posted %v: %v", tc.maybe, err)
			case tc.limit != errors.As(err, &rl):
				t.Fatalf("rate limit %v: %v", tc.limit, err)
			case !strings.Contains(err.Error(), tc.want) || strings.Contains(plain(err), "{"):
				t.Fatalf("not plain: %v", err)
			}
		})
	}
	f := newFakeFacebook(t)
	f.answer("POST /gv/"+fbPage+"/videos", 500, `{"error":{"message":"oops","code":1}}`)
	var session *Session
	m, _ := fbVideo(t, 1920, 1080, 30, 1000)
	if _, err := (facebook{}).Publish(context.Background(), fbJob(&session, m)); err == nil || errors.Is(err, errMaybePosted) {
		t.Fatalf("a failed start may have posted: %v", err)
	}
}

func TestFacebookLive(t *testing.T) {
	f := newFakeFacebook(t)
	f.answer("GET /"+fbPost+"|is_published,permalink_url,full_picture", 200, `{"is_published":true,"permalink_url":"https://www.facebook.com/x/posts/2001","full_picture":"https://p.example/f.jpg"}`)
	f.answer("GET /1001_2002|is_published,permalink_url,full_picture", 200, `{"is_published":false,"permalink_url":"https://www.facebook.com/x/posts/2002"}`)
	f.answer("GET /v1|status,picture", 200, `{"status":{"video_status":"ready","publishing_phase":{"status":"complete","publish_status":"published"}},"picture":"https://p.example/v.jpg"}`)
	f.answer("GET /r2|status,picture", 200, `{"status":{"video_status":"processing"},"picture":"https://p.example/r.jpg"}`)
	for _, tc := range []struct {
		id    string
		live  bool
		thumb string
	}{
		{fbPost, true, "https://p.example/f.jpg"},
		{"1001_2002", false, ""},
		{"v1", true, "https://p.example/v.jpg"},
		{"r2", false, "https://p.example/r.jpg"},
		{facebookStory + "v1", true, "https://p.example/v.jpg"},
	} {
		live, thumb, err := facebook{}.Live(context.Background(), "access", tc.id)
		if err != nil || live != tc.live || thumb != tc.thumb {
			t.Errorf("%s: %v %q %v", tc.id, live, thumb, err)
		}
	}
	if _, _, err := (facebook{}).Live(context.Background(), "access", ""); err == nil {
		t.Fatal("live without an ID")
	}
}

func TestFacebookCheck(t *testing.T) {
	f := newFakeFacebook(t)
	fields := "|is_published,scheduled_publish_time"
	f.answer("GET /"+fbPost+fields, 200, `{"is_published":true,"id":"1001_2001"}`)
	f.answer("GET /1001_2002"+fields, 200, `{"is_published":false,"scheduled_publish_time":1798794000}`)
	f.answer("GET /1001_2003"+fields, 200, `{"is_published":false}`)
	f.answer("GET /1001_2004"+fields, 400, fbGone)
	f.answer("GET /v1|status", 200, `{"status":{"video_status":"ready","publishing_phase":{"status":"complete","publish_status":"published"}}}`)
	f.answer("GET /r2|status", 200, `{"status":{"video_status":"processing"}}`)
	f.answer("GET /r3|status", 200, `{"status":{"video_status":"ready","publishing_phase":{"status":"complete","publish_status":"scheduled","publish_time":1798794000}}}`)
	f.answer("GET /r4|status", 200, `{"status":{"video_status":"ready","publishing_phase":{"publish_status":"scheduled","publish_time":"2026-12-24T18:00:00+0000"}}}`)
	f.answer("GET /r5|status", 200, `{"status":{"video_status":"ready","publishing_phase":{"publish_status":"draft"}}}`)
	f.answer("GET /gone|status", 400, fbGone)
	f.answer("GET /r6|status", 200, `{"status":{"video_status":"ready","publishing_phase":{"publish_status":"scheduled"}}}`)
	f.answer("GET /r7|status", 200, `{"status":{"video_status":"ready","publishing_phase":{"publish_status":""}}}`)
	f.answer("GET /1001_2005"+fields, 200, `{"id":"1001_2005"}`)
	f.answer("GET /1001_2006"+fields, 400, `{"error":{"message":"Invalid parameter","code":100}}`)
	ids := []string{fbPost, "1001_2002", "1001_2003", "1001_2004", "1001_2005", "1001_2006", "v1", "r2", "r3", "r4", "r5", "r6", "r7", "gone", facebookStory + "st1", facebookStory + "1001_2009"}
	got, err := facebook{}.Check(context.Background(), "page-token-1", ids)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Unix(1798794000, 0).UTC()
	xmas := time.Date(2026, 12, 24, 18, 0, 0, 0, time.UTC)
	want := map[string]Found{
		fbPost: {State: FoundPublic}, "1001_2002": {State: FoundScheduled, At: &at}, "1001_2003": {State: FoundPrivate},
		"1001_2004": {State: FoundRemoved}, "v1": {State: FoundPublic}, "r2": {State: FoundProcessing},
		"r3": {State: FoundScheduled, At: &at}, "r4": {State: FoundScheduled, At: &xmas}, "r5": {State: FoundPrivate}, "gone": {State: FoundRemoved},
	}
	if len(got) != len(want) {
		t.Fatalf("%v", got)
	}
	for id, w := range want {
		g, ok := got[id]
		if !ok || g.State != w.State || (w.At == nil) != (g.At == nil) || w.At != nil && !g.At.Equal(*w.At) {
			t.Errorf("%s: %+v, want %+v", id, g, w)
		}
	}
	if f.auth["GET /me"] != "Bearer page-token-1" {
		t.Fatalf("the Page was not read first: %v", f.requests())
	}
	if slices.ContainsFunc(f.requests(), func(p string) bool { return strings.Contains(p, "st1") || strings.Contains(p, "2009") }) {
		t.Fatalf("a story was read: %v", f.requests())
	}

	f.answer("GET /hidden|status", 403, `{"error":{"message":"(#10) Not allowed","code":10}}`)
	if _, err := (facebook{}).Check(context.Background(), "page-token-1", []string{"hidden"}); err == nil || !strings.Contains(err.Error(), "did not allow it") {
		t.Fatalf("a refused permission %v", err)
	}

	f2 := newFakeFacebook(t)
	f2.answer("GET /me|id,name,picture{url}", 400, fbDeadLogin)
	f2.answer("GET /gone|status", 400, fbGone)
	got, err = facebook{}.Check(context.Background(), "dead", []string{"gone"})
	if !rejected(err) || len(got) != 0 || f2.called("GET /gone") {
		t.Fatalf("a dead login removed posts: %v %v", got, err)
	}
	if got, err := (facebook{}).Check(context.Background(), "x", nil); err != nil || len(got) != 0 || len(f2.requests()) != 1 {
		t.Fatalf("no IDs: %v %v", got, err)
	}
}

func TestFacebookCount(t *testing.T) {
	post := "|reactions.summary(total_count).limit(0),comments.summary(total_count).limit(0),shares"
	video := "|likes.summary(total_count).limit(0),comments.summary(total_count).limit(0)"
	setup := func(t *testing.T) *fakeFacebook {
		f := newFakeFacebook(t)
		f.answer("GET /"+fbPost+post, 200, `{"reactions":{"data":[],"summary":{"total_count":12}},"comments":{"data":[],"summary":{"total_count":3}},"shares":{"count":2},"id":"1001_2001"}`)
		f.answer("GET /r1"+video, 200, `{"likes":{"data":[],"summary":{"total_count":7}},"comments":{"data":[],"summary":{"total_count":1}},"id":"r1"}`)
		f.answer("GET /v1"+video, 200, `{"likes":{"data":[],"summary":{"total_count":5}},"comments":{"data":[],"summary":{"total_count":0}},"id":"v1"}`)
		f.answer("GET /gone"+video, 400, fbGone)
		f.answer("GET /"+fbPost+"/insights|post_media_view", 200, `{"data":[{"name":"post_media_view","period":"lifetime","values":[{"value":321}]}]}`)
		f.answer("GET /r1/video_insights|blue_reels_play_count", 200, `{"data":[{"name":"blue_reels_play_count","period":"lifetime","values":[{"value":900}]}]}`)
		f.answer("GET /v1/video_insights|blue_reels_play_count", 400, `{"error":{"message":"(#100) The value must be a valid insights metric","code":100}}`)
		f.answer("GET /v1/video_insights|total_video_views", 200, `{"data":[{"name":"total_video_views","period":"lifetime","values":[{"value":450}]}]}`)
		return f
	}
	ids := []string{fbPost, "r1", "v1", "gone", facebookStory + "st1"}

	f := setup(t)
	c, err := facebook{}.Count(context.Background(), "page-token-1", ids, false)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]Numbers{fbPost: {Likes: 12, Comments: 3, Reposts: 2}, "r1": {Likes: 7, Comments: 1}, "v1": {Likes: 5}}
	gone := "Some posts could not be read: Facebook could not find it. It may have been deleted."
	if c.Totals.Followers != 1234 || len(c.Posts) != 3 || c.Note != gone {
		t.Fatalf("%+v", c)
	}
	for id, w := range want {
		if c.Posts[id] != w {
			t.Errorf("%s: %+v, want %+v", id, c.Posts[id], w)
		}
	}
	if slices.ContainsFunc(f.requests(), func(p string) bool { return strings.Contains(p, "insights") || strings.Contains(p, "st1") }) {
		t.Fatalf("views read without insights: %v", f.requests())
	}

	setup(t)
	c, err = facebook{}.Count(context.Background(), "page-token-1", ids, true)
	if err != nil {
		t.Fatal(err)
	}
	want[fbPost] = Numbers{Views: 321, Likes: 12, Comments: 3, Reposts: 2}
	want["r1"] = Numbers{Views: 900, Likes: 7, Comments: 1}
	want["v1"] = Numbers{Views: 450, Likes: 5}
	for id, w := range want {
		if c.Posts[id] != w {
			t.Errorf("deep %s: %+v, want %+v", id, c.Posts[id], w)
		}
	}
	if c.Note != gone {
		t.Fatalf("note %q", c.Note)
	}

	f = setup(t)
	f.answer("GET /v1/video_insights|total_video_views", 403, `{"error":{"message":"(#10) Requires read_insights","code":10}}`)
	c, err = facebook{}.Count(context.Background(), "page-token-1", ids, true)
	if _, ok := c.Posts["v1"]; err != nil || ok || len(c.Posts) != 2 || !strings.HasPrefix(c.Note, "Some posts could not be read: ") || strings.Contains(c.Note, "{") {
		t.Fatalf("%+v %v", c, err)
	}

	f = setup(t)
	f.answer("GET /r1/video_insights|blue_reels_play_count", 200, `{"data":[]}`)
	f.answer("GET /r1/video_insights|total_video_views", 200, `{"data":[]}`)
	c, err = facebook{}.Count(context.Background(), "page-token-1", []string{"r1"}, true)
	if _, ok := c.Posts["r1"]; err != nil || ok || !strings.Contains(c.Note, "gave no views") {
		t.Fatalf("empty insights %+v %v", c, err)
	}

	f = setup(t)
	f.answer("GET /v1"+video, 403, `{"error":{"message":"(#200) Requires pages_read_engagement","code":200}}`)
	if _, err := (facebook{}).Count(context.Background(), "page-token-1", ids, false); err == nil || !strings.Contains(err.Error(), "did not allow it") {
		t.Fatalf("a refused permission: %v", err)
	}

	f = setup(t)
	f.answer("GET /r1"+video, 400, fbDeadLogin)
	if _, err := (facebook{}).Count(context.Background(), "page-token-1", ids, false); !rejected(err) {
		t.Fatalf("an ended login: %v", err)
	}
}

func TestFacebookSetSchedule(t *testing.T) {
	f := newFakeFacebook(t)
	ctx := context.Background()
	in := time.Now().Add(48 * time.Hour).Truncate(time.Second)
	if err := (facebook{}).SetSchedule(ctx, "access", fbPost, in, "private"); err != nil {
		t.Fatal(err)
	}
	if form := f.last("POST /" + fbPost); form.Get("scheduled_publish_time") != strconv.FormatInt(in.Unix(), 10) || len(form) != 1 {
		t.Fatalf("moved %v", form)
	}
	if err := (facebook{}).SetSchedule(ctx, "access", fbPost, time.Time{}, "public"); err != nil {
		t.Fatal(err)
	}
	if form := f.last("POST /" + fbPost); form.Get("is_published") != "true" || len(form) != 1 {
		t.Fatalf("published %v", form)
	}
	if f.called("DELETE /" + fbPost) {
		t.Fatal("a post Facebook can move was deleted")
	}
	for _, tc := range []struct {
		id      string
		at      time.Time
		privacy string
	}{
		{"v1", in, "private"},
		{"r1", time.Time{}, "public"},
		{"1001_2002", time.Now().Add(40 * 24 * time.Hour), "private"},
		{"1001_2003", time.Now().Add(30 * time.Minute), "private"},
		{"1001_2004", time.Time{}, "private"},
	} {
		if err := (facebook{}).SetSchedule(ctx, "access", tc.id, tc.at, tc.privacy); !errors.Is(err, errResend) {
			t.Errorf("%s: %v", tc.id, err)
		}
		if !f.called("DELETE /"+tc.id) || f.called("POST /"+tc.id) {
			t.Errorf("%s: %v", tc.id, f.requests())
		}
	}
	f.answer("DELETE /v9", 400, fbGone)
	if err := (facebook{}).SetSchedule(ctx, "access", "v9", in, "private"); !errors.Is(err, errResend) {
		t.Fatalf("one already gone: %v", err)
	}
	if err := (facebook{}).Delete(ctx, "access", "v9"); err != nil {
		t.Fatalf("delete one already gone: %v", err)
	}
	for _, a := range []fbAnswer{{200, `{"success":false}`}, {403, `{"error":{"message":"(#200) Permissions error","code":200}}`}} {
		f.answer("DELETE /v8", a.status, a.body)
		if err := (facebook{}).SetSchedule(ctx, "access", "v8", in, "private"); err == nil || errors.Is(err, errResend) {
			t.Errorf("a failed delete %s: %v", a.body, err)
		}
	}
	if err := (facebook{}).Delete(ctx, "access", "v2"); err != nil || !f.called("DELETE /v2") {
		t.Fatal(err)
	}
	if err := (facebook{}).Delete(ctx, "access", facebookStory+"st1"); err != nil || !f.called("DELETE /st1") {
		t.Fatalf("story delete %v %v", err, f.requests())
	}
	if err := (facebook{}).SetSchedule(ctx, "access", facebookStory+"st2", time.Time{}, "private"); !errors.Is(err, errResend) || !f.called("DELETE /st2") {
		t.Fatalf("story cancel %v %v", err, f.requests())
	}
}

func TestSendAt(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	reel := map[string]any{"type": "auto"}
	story := map[string]any{"type": "story"}
	for _, tc := range []struct {
		name   string
		p      Platform
		opts   map[string]any
		ahead  time.Duration
		send   time.Duration
		native bool
	}{
		{"facebook 40 days", facebook{}, reel, 40 * 24 * time.Hour, 40*24*time.Hour - facebookLatest, true},
		{"facebook 28 days", facebook{}, reel, facebookLatest, 0, true},
		{"facebook 2 days", facebook{}, reel, 48 * time.Hour, 0, true},
		{"facebook an hour", facebook{}, reel, facebookEarliest, 0, true},
		{"facebook 30 minutes", facebook{}, reel, 30 * time.Minute, 30 * time.Minute, false},
		{"facebook story", facebook{}, story, 48 * time.Hour, 48 * time.Hour, false},
		{"facebook story 40 days", facebook{}, story, 40 * 24 * time.Hour, 40 * 24 * time.Hour, false},
		{"youtube", youtube{}, nil, 400 * 24 * time.Hour, 0, true},
		{"app", instagram{}, nil, 48 * time.Hour, 48 * time.Hour, false},
	} {
		send, native := sendAt(tc.p, tc.opts, now.Add(tc.ahead), now)
		if !send.Equal(now.Add(tc.send)) || native != tc.native {
			t.Errorf("%s: %v %v", tc.name, send.Sub(now), native)
		}
	}
}

func newFacebookHarness(t *testing.T) (*harness, *fakeFacebook) {
	f := newFakeFacebook(t)
	h := newHarness(t)
	registered = append(registered, facebook{})
	h.addAccount("facebook", "a-fb")
	var a Account
	h.store.Get("account/a-fb", &a)
	a.ExternalID, a.Name = fbPage, "Ciranda"
	h.store.Put("account/a-fb", a)
	h.clock.Add(time.Since(start).Truncate(time.Second))
	return h, f
}

func (h *harness) facebookPost(at time.Time, typ string) Post {
	return h.publish(NewPost{Media: []string{h.media}, Title: "New video", Description: "About it", ScheduleAt: &at,
		Targets: []Target{{ID: "fb", AccountID: "a-fb", Options: map[string]any{"type": typ}}}})
}

func TestFacebookSendAtInTheEngine(t *testing.T) {
	videos := "POST /gv/" + fbPage + "/videos"
	t.Run("40 days ahead is held", func(t *testing.T) {
		h, f := newFacebookHarness(t)
		at := h.clock.Now().Add(40 * 24 * time.Hour)
		p := h.facebookPost(at, "video")
		p = h.waitFor(p.ID, "the hold", func(p Post) bool { return status(p, "fb") == StatusScheduled })
		if next := p.target("fb").NextRun; next == nil || !next.Equal(at.Add(-facebookLatest)) || len(f.requests()) != 0 {
			t.Fatalf("next %v, calls %v", next, f.requests())
		}
		want := "Myna must be open at " + at.Add(-facebookLatest).UTC().Format(time.RFC3339) + " to send it to Facebook Pages. Facebook Pages then publishes it at " +
			at.UTC().Format(time.RFC3339) + ", even if Myna is closed."
		if note := p.target("fb").Note; note != want {
			t.Fatalf("note %q", note)
		}
		h.clock.Add(time.Hour)
		h.posts.tick()
		if len(f.requests()) != 0 {
			t.Fatal("sent before it fits")
		}
		h.clock.Add(12*24*time.Hour - time.Hour)
		p = h.waitFor(p.ID, "the upload", func(p Post) bool { return status(p, "fb") == StatusScheduled && p.target("fb").ExternalID != "" })
		if fin := f.last(videos); fin.Get("scheduled_publish_time") != strconv.FormatInt(at.Unix(), 10) || fin.Get("published") != "false" {
			t.Fatalf("finish %v", fin)
		}
	})
	t.Run("30 minutes ahead waits for its time", func(t *testing.T) {
		h, f := newFacebookHarness(t)
		at := h.clock.Now().Add(30 * time.Minute)
		p := h.facebookPost(at, "video")
		p = h.waitFor(p.ID, "the hold", func(p Post) bool { return status(p, "fb") == StatusScheduled })
		if next := p.target("fb").NextRun; next == nil || !next.Equal(at) || len(f.requests()) != 0 {
			t.Fatalf("next %v, calls %v", next, f.requests())
		}
		if note := p.target("fb").Note; note != "Myna must be open at "+at.UTC().Format(time.RFC3339)+" to send it to Facebook Pages." {
			t.Fatalf("note %q", note)
		}
		h.clock.Add(30 * time.Minute)
		p = h.waitFor(p.ID, "the post", func(p Post) bool { return status(p, "fb") == StatusPublished })
		if fin := f.last(videos); fin.Get("upload_phase") != "finish" || fin.Has("scheduled_publish_time") || fin.Has("published") {
			t.Fatalf("finish %v", fin)
		}
		if p.target("fb").ExternalID != "v1" {
			t.Fatalf("target %+v", p.target("fb"))
		}
	})
	t.Run("2 days ahead goes at once", func(t *testing.T) {
		h, f := newFacebookHarness(t)
		at := h.clock.Now().Add(48 * time.Hour)
		p := h.facebookPost(at, "video")
		p = h.waitFor(p.ID, "the upload", func(p Post) bool { return status(p, "fb") == StatusScheduled && p.target("fb").ExternalID != "" })
		fin := f.last(videos)
		if fin.Get("scheduled_publish_time") != strconv.FormatInt(at.Unix(), 10) || fin.Get("published") != "false" || fin.Get("unpublished_content_type") != "SCHEDULED" {
			t.Fatalf("finish %v", fin)
		}
		if fb := p.target("fb"); fb.ExternalID != "v1" || fb.URL != "https://www.facebook.com/"+fbPage+"/videos/v1" {
			t.Fatalf("target %+v", fb)
		}
	})
	t.Run("a story is held until its time", func(t *testing.T) {
		h, f := newFacebookHarness(t)
		at := h.clock.Now().Add(48 * time.Hour)
		p := h.facebookPost(at, "story")
		p = h.waitFor(p.ID, "the hold", func(p Post) bool { return status(p, "fb") == StatusScheduled })
		if next := p.target("fb").NextRun; next == nil || !next.Equal(at) || len(f.requests()) != 0 {
			t.Fatalf("next %v, calls %v", next, f.requests())
		}
		if note := p.target("fb").Note; note != "Myna must be open at "+at.UTC().Format(time.RFC3339)+" to send it to Facebook Pages." {
			t.Fatalf("note %q", note)
		}
	})
}

func TestAppPlatformHoldHasNoNote(t *testing.T) {
	h := newHarness(t)
	at := start.Add(2 * time.Hour)
	p := h.publish(NewPost{Media: []string{h.media}, ScheduleAt: &at, Targets: []Target{{ID: "app", AccountID: "a-app"}}})
	p = h.waitFor(p.ID, "the hold", func(p Post) bool { return status(p, "app") == StatusScheduled })
	if app := p.target("app"); app.Note != "" || app.NextRun == nil || !app.NextRun.Equal(at) {
		t.Fatalf("target %+v", app)
	}
}

func TestFacebookPlans(t *testing.T) {
	h, _ := newFacebookHarness(t)
	for _, tc := range []struct {
		ahead time.Duration
		typ   string
		want  string
		mode  string
	}{
		{40 * 24 * time.Hour, "video", "Myna sends it to Facebook Pages from", ScheduleApp},
		{48 * time.Hour, "video", "Facebook Pages will publish it at", ScheduleNative},
		{30 * time.Minute, "video", "It is too close to its time for Myna to hand it to Facebook Pages, so Myna must be open at", ScheduleApp},
		{48 * time.Hour, "story", "Facebook Pages cannot schedule this kind of post, so Myna must be open at", ScheduleApp},
	} {
		at := h.clock.Now().Add(tc.ahead)
		plans, err := h.posts.Plans(NewPost{Media: []string{h.media}, ScheduleAt: &at,
			Targets: []Target{{ID: "fb", AccountID: "a-fb", Options: map[string]any{"type": tc.typ}}}})
		if err != nil || len(plans) != 1 || !strings.Contains(plans[0].Text, tc.want) || plans[0].Mode != tc.mode {
			t.Errorf("%v %s: %+v %v", tc.ahead, tc.typ, plans, err)
		}
	}
}

func TestFacebookHeldVideoIsSentAgain(t *testing.T) {
	setup := func(t *testing.T) (*harness, *fakeFacebook, Post) {
		h, f := newFacebookHarness(t)
		p := h.facebookPost(h.clock.Now().Add(48*time.Hour), "video")
		p = h.waitFor(p.ID, "the upload", func(p Post) bool { return status(p, "fb") == StatusScheduled && p.target("fb").ExternalID != "" })
		return h, f, p
	}
	videos := "POST /gv/" + fbPage + "/videos"
	t.Run("cancel", func(t *testing.T) {
		h, f, p := setup(t)
		if err := h.posts.Cancel(context.Background(), p.ID, "fb"); err != nil {
			t.Fatal(err)
		}
		h.posts.tick()
		time.Sleep(50 * time.Millisecond)
		h.posts.tick()
		if f.phases(videos, "start") != 1 || f.count("DELETE /v1") != 1 {
			t.Fatalf("calls %v", f.requests())
		}
		q := h.post(p.ID)
		fb := q.target("fb")
		if fb.Status != StatusCancelled || fb.ExternalID != "" || fb.URL != "" || fb.PublicAt != nil || fb.Note != "Cancelled. Myna deleted it from Facebook Pages." {
			t.Fatalf("target %+v", fb)
		}
		if !f.called("DELETE /v1") {
			t.Fatalf("calls %v", f.requests())
		}
	})
	t.Run("reschedule", func(t *testing.T) {
		h, f, p := setup(t)
		later := h.clock.Now().Add(72 * time.Hour).Truncate(time.Second)
		if err := h.posts.Reschedule(context.Background(), p.ID, "fb", later); err != nil {
			t.Fatal(err)
		}
		if !f.called("DELETE /v1") {
			t.Fatalf("calls %v", f.requests())
		}
		p = h.waitFor(p.ID, "the new upload", func(p Post) bool {
			return status(p, "fb") == StatusScheduled && p.target("fb").ExternalID == "v2"
		})
		if fin := f.last(videos); fin.Get("scheduled_publish_time") != strconv.FormatInt(later.Unix(), 10) {
			t.Fatalf("finish %v", fin)
		}
		if f.phases(videos, "start") != 2 || f.count("DELETE /v1") != 1 || f.count("DELETE /v2") != 0 {
			t.Fatalf("calls %v", f.requests())
		}
		if fb := p.target("fb"); fb.URL != "https://www.facebook.com/"+fbPage+"/videos/v2" || !fb.ScheduleAt.Equal(later) {
			t.Fatalf("target %+v", fb)
		}
	})
	t.Run("publish now", func(t *testing.T) {
		h, f, p := setup(t)
		if err := h.posts.PublishNow(context.Background(), p.ID, "fb"); err != nil {
			t.Fatal(err)
		}
		q := h.post(p.ID)
		fb := q.target("fb")
		if fb.ScheduleAt != nil || !f.called("DELETE /v1") || !slices.ContainsFunc(fb.History, func(e Event) bool { return strings.Contains(e.Text, "deleted the scheduled one") }) {
			t.Fatalf("target %+v", fb)
		}
		p = h.waitFor(p.ID, "the post", func(p Post) bool { return status(p, "fb") == StatusPublished && p.target("fb").ExternalID == "v2" })
		if fin := f.last(videos); fin.Has("scheduled_publish_time") || fin.Has("published") {
			t.Fatalf("finish %v", fin)
		}
		if f.phases(videos, "start") != 2 || f.count("DELETE /v1") != 1 {
			t.Fatalf("calls %v", f.requests())
		}
	})
}

func TestFacebookHeldVideoNeedsItsFile(t *testing.T) {
	h, f := newFacebookHarness(t)
	h.media = writeTemp(t, "held.mp4", tinyMP4(1080, 1920, false, false, false))
	p := h.facebookPost(h.clock.Now().Add(48*time.Hour), "video")
	p = h.waitFor(p.ID, "the upload", func(p Post) bool { return status(p, "fb") == StatusScheduled && p.target("fb").ExternalID != "" })
	if err := os.Remove(h.media); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := h.posts.Reschedule(ctx, p.ID, "fb", h.clock.Now().Add(72*time.Hour)); err == nil || !strings.Contains(err.Error(), "moved or was deleted") {
		t.Fatalf("reschedule %v", err)
	}
	if err := h.posts.PublishNow(ctx, p.ID, "fb"); err == nil || !strings.Contains(err.Error(), "moved or was deleted") {
		t.Fatalf("publish now %v", err)
	}
	if slices.ContainsFunc(f.requests(), func(r string) bool { return strings.HasPrefix(r, "DELETE") }) {
		t.Fatalf("deleted without the file to send it again: %v", f.requests())
	}
	q := h.post(p.ID)
	if fb := q.target("fb"); fb.Status != StatusScheduled || fb.ExternalID != "v1" {
		t.Fatalf("target %+v", fb)
	}

	var stored Post
	h.store.Get("post/"+p.ID, &stored)
	stored.Targets[0].OwnerDevice = "another device"
	h.store.Put("post/"+p.ID, stored)
	if err := h.posts.Reschedule(ctx, p.ID, "fb", h.clock.Now().Add(72*time.Hour)); err == nil || !strings.Contains(err.Error(), "only the computer that made this post") {
		t.Fatalf("another device %v", err)
	}
	if slices.ContainsFunc(f.requests(), func(r string) bool { return strings.HasPrefix(r, "DELETE") }) {
		t.Fatalf("deleted from another device: %v", f.requests())
	}
}

func TestFacebookHeldVideoThatWentOut(t *testing.T) {
	ctx := context.Background()
	for name, change := range map[string]func(h *harness, id string) error{
		"cancel":      func(h *harness, id string) error { return h.posts.Cancel(ctx, id, "fb") },
		"publish now": func(h *harness, id string) error { return h.posts.PublishNow(ctx, id, "fb") },
		"reschedule": func(h *harness, id string) error {
			return h.posts.Reschedule(ctx, id, "fb", h.clock.Now().Add(48*time.Hour))
		},
	} {
		t.Run(name, func(t *testing.T) {
			h, f := newFacebookHarness(t)
			p := h.facebookPost(h.clock.Now().Add(2*time.Hour), "video")
			p = h.waitFor(p.ID, "the upload", func(p Post) bool { return status(p, "fb") == StatusScheduled && p.target("fb").ExternalID != "" })
			h.clock.Add(3 * time.Hour)
			if err := change(h, p.ID); err == nil || !strings.Contains(err.Error(), "already gone out on Facebook Pages") {
				t.Fatalf("%v", err)
			}
			if slices.ContainsFunc(f.requests(), func(r string) bool { return strings.HasPrefix(r, "DELETE") }) {
				t.Fatalf("deleted a post that went out: %v", f.requests())
			}
			q := h.post(p.ID)
			if fb := q.target("fb"); fb.ExternalID != "v1" {
				t.Fatalf("target %+v", fb)
			}
		})
	}
}

func TestFacebookKeepsSecretsOutOfNetworkErrors(t *testing.T) {
	for _, exchange := range []string{"code", "fb_exchange_token"} {
		t.Run(exchange, func(t *testing.T) {
			f, ps, _, _, _ := fbLoginWorld(t)
			f.drop = func(key string, form url.Values) bool {
				return key == "GET /oauth/access_token" && (form.Get("grant_type") == "fb_exchange_token") == (exchange == "fb_exchange_token")
			}
			_, err := ps.Connect(context.Background(), "facebook")
			var ue *url.Error
			if err == nil || !errors.As(err, &ue) || plain(err) != "No connection. Check the internet and retry." {
				t.Fatalf("%v", err)
			}
			for _, secret := range []string{"app-secret", "c1", "short", "code=", "fb_exchange_token="} {
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("%q in %v", secret, err)
				}
			}
		})
	}
}

func fbMP4(t *testing.T, name string, ms uint32) string {
	matrix := u32(0x10000, 0, 0, 0, 0x10000, 0, 0, 0, 0x40000000)
	tkhd := mp4Box("tkhd", u32(0, 0, 0, 1, 0, ms), make([]byte, 16), matrix, u32(1080<<16, 1920<<16))
	moov := mp4Box("moov", mp4Box("mvhd", u32(0, 0, 0, 1000, ms), make([]byte, 80)), mp4Box("trak", tkhd))
	return writeTemp(t, name, bytes.Join([][]byte{mp4Box("ftyp", []byte("isom\x00\x00\x02\x00isom")), mp4Box("mdat", make([]byte, 100)), moov}, nil))
}

func fbPNG(t *testing.T) string {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}
	return writeTemp(t, "p.png", b.Bytes())
}

func TestFacebookReelFinishCutIsNotSentAgain(t *testing.T) {
	h, f := newFacebookHarness(t)
	reels := "POST /" + fbPage + "/video_reels"
	f.drop = func(key string, form url.Values) bool { return key == reels && form.Get("upload_phase") == "finish" }
	p := h.publish(NewPost{Media: []string{fbMP4(t, "reel.mp4", 30000)}, Description: "A reel",
		Targets: []Target{{ID: "fb", AccountID: "a-fb", Options: map[string]any{"type": "reel"}}}})
	p = h.waitFor(p.ID, "the failure", func(p Post) bool { return status(p, "fb") == StatusFailed })
	if note := p.target("fb").Note; note != "It may have been posted. Check the account." {
		t.Fatalf("note %q", note)
	}
	if f.phases(reels, "start") != 1 || f.phases(reels, "finish") != 1 || len(f.uploads) != 1 {
		t.Fatalf("calls %v", f.requests())
	}
	h.clock.Add(3 * time.Minute)
	h.posts.tick()
	time.Sleep(50 * time.Millisecond)
	h.posts.tick()
	if q := h.post(p.ID); status(q, "fb") != StatusFailed || f.phases(reels, "finish") != 1 {
		t.Fatalf("sent again: %v", f.requests())
	}
}

func TestFacebookHeldFeedPost(t *testing.T) {
	setup := func(t *testing.T) (*harness, *fakeFacebook, Post) {
		h, f := newFacebookHarness(t)
		at := h.clock.Now().Add(48 * time.Hour)
		p := h.publish(NewPost{Media: []string{fbPNG(t)}, Description: "A picture", ScheduleAt: &at,
			Targets: []Target{{ID: "fb", AccountID: "a-fb"}}})
		p = h.waitFor(p.ID, "the post", func(p Post) bool { return status(p, "fb") == StatusScheduled && p.target("fb").ExternalID == fbPost })
		if parts := f.parts["POST /"+fbPage+"/photos"]; len(parts) != 1 || parts[0].fields.Get("temporary") != "true" {
			t.Fatalf("picture %+v", parts)
		}
		return h, f, p
	}
	ctx := context.Background()
	t.Run("inside the window", func(t *testing.T) {
		h, f, p := setup(t)
		later := h.clock.Now().Add(72 * time.Hour)
		if err := h.posts.Reschedule(ctx, p.ID, "fb", later); err != nil {
			t.Fatal(err)
		}
		q := h.post(p.ID)
		fb := q.target("fb")
		if fb.Status != StatusScheduled || fb.ExternalID != fbPost || !fb.NextRun.Equal(later) || !fb.PublicAt.Equal(later) {
			t.Fatalf("target %+v", fb)
		}
		if moved := f.sent("POST /" + fbPost); len(moved) != 1 || moved[0].Get("scheduled_publish_time") != strconv.FormatInt(later.Unix(), 10) {
			t.Fatalf("moved %v", moved)
		}
		if f.called("DELETE /"+fbPost) || f.count("POST /"+fbPage+"/feed") != 1 {
			t.Fatalf("calls %v", f.requests())
		}
	})
	t.Run("40 days ahead", func(t *testing.T) {
		h, f, p := setup(t)
		later := h.clock.Now().Add(40 * 24 * time.Hour)
		if err := h.posts.Reschedule(ctx, p.ID, "fb", later); err != nil {
			t.Fatal(err)
		}
		p = h.waitFor(p.ID, "the hold", func(p Post) bool {
			fb := p.target("fb")
			return fb.Status == StatusScheduled && fb.ExternalID == "" && fb.NextRun != nil && fb.NextRun.Equal(later.Add(-facebookLatest))
		})
		if fb := p.target("fb"); fb.URL != "" || fb.PublicAt != nil {
			t.Fatalf("target %+v", fb)
		}
		if f.count("DELETE /"+fbPost) != 1 || f.called("POST /"+fbPost) || f.count("POST /"+fbPage+"/feed") != 1 {
			t.Fatalf("calls %v", f.requests())
		}
	})
	t.Run("publish now", func(t *testing.T) {
		h, f, p := setup(t)
		if err := h.posts.PublishNow(ctx, p.ID, "fb"); err != nil {
			t.Fatal(err)
		}
		q := h.post(p.ID)
		if fb := q.target("fb"); fb.Status != StatusPublished || fb.ExternalID != fbPost {
			t.Fatalf("target %+v", fb)
		}
		if form := f.last("POST /" + fbPost); form.Get("is_published") != "true" {
			t.Fatalf("published %v", form)
		}
		h.posts.tick()
		time.Sleep(50 * time.Millisecond)
		if f.called("DELETE /"+fbPost) || f.count("POST /"+fbPage+"/feed") != 1 || len(f.parts["POST /"+fbPage+"/photos"]) != 1 {
			t.Fatalf("sent again: %v", f.requests())
		}
	})
}

func TestFacebookHeldLongAhead(t *testing.T) {
	videos := "POST /gv/" + fbPage + "/videos"
	t.Run("reopened 20 minutes before its time", func(t *testing.T) {
		h, f := newFacebookHarness(t)
		at := h.clock.Now().Add(40 * 24 * time.Hour)
		p := h.facebookPost(at, "video")
		h.waitFor(p.ID, "the hold", func(p Post) bool { return status(p, "fb") == StatusScheduled })
		h.clock.Add(40*24*time.Hour - 20*time.Minute)
		h.posts.resume()
		p = h.waitFor(p.ID, "the new hold", func(p Post) bool {
			next := p.target("fb").NextRun
			return next != nil && next.Equal(at)
		})
		if status(p, "fb") != StatusScheduled || len(f.requests()) != 0 {
			t.Fatalf("sent early: %v", f.requests())
		}
		h.clock.Add(20 * time.Minute)
		p = h.waitFor(p.ID, "the post", func(p Post) bool { return status(p, "fb") == StatusPublished })
		if fin := f.last(videos); fin.Get("upload_phase") != "finish" || fin.Has("scheduled_publish_time") || fin.Has("published") {
			t.Fatalf("finish %v", fin)
		}
	})
	t.Run("publish now", func(t *testing.T) {
		h, f := newFacebookHarness(t)
		p := h.facebookPost(h.clock.Now().Add(40*24*time.Hour), "video")
		h.waitFor(p.ID, "the hold", func(p Post) bool { return status(p, "fb") == StatusScheduled })
		if err := h.posts.PublishNow(context.Background(), p.ID, "fb"); err != nil {
			t.Fatal(err)
		}
		p = h.waitFor(p.ID, "the post", func(p Post) bool { return status(p, "fb") == StatusPublished })
		if fin := f.last(videos); fin.Has("scheduled_publish_time") || fin.Has("published") || p.target("fb").ScheduleAt != nil {
			t.Fatalf("finish %v", fin)
		}
	})
}

func TestFacebookStoryGoesOutAtItsTime(t *testing.T) {
	h, f := newFacebookHarness(t)
	at := h.clock.Now().Add(48 * time.Hour)
	p := h.publish(NewPost{Media: []string{fbMP4(t, "story.mp4", 20000)}, ScheduleAt: &at,
		Targets: []Target{{ID: "fb", AccountID: "a-fb", Options: map[string]any{"type": "story"}}}})
	h.waitFor(p.ID, "the hold", func(p Post) bool { return status(p, "fb") == StatusScheduled })
	h.clock.Add(48*time.Hour - time.Minute)
	h.posts.tick()
	time.Sleep(50 * time.Millisecond)
	h.posts.tick()
	if len(f.requests()) != 0 {
		t.Fatalf("sent early: %v", f.requests())
	}
	h.clock.Add(time.Minute)
	p = h.waitFor(p.ID, "the story", func(p Post) bool { return status(p, "fb") == StatusPublished })
	if fb := p.target("fb"); fb.ExternalID != facebookStory+"vs1post" {
		t.Fatalf("target %+v", fb)
	}
	if fin := f.last("POST /" + fbPage + "/video_stories"); fin.Get("upload_phase") != "finish" {
		t.Fatalf("finish %v", fin)
	}
}

func TestFacebookRefusesToScheduleAStory(t *testing.T) {
	f := newFakeFacebook(t)
	var session *Session
	m, _ := fbPicture(t, "s.jpg", 's')
	j := fbJob(&session, m)
	j.Options = map[string]any{"type": "story"}
	j.ScheduleAt = fbLater(48 * time.Hour)
	if _, err := (facebook{}).Publish(context.Background(), j); err == nil || !strings.Contains(err.Error(), "cannot schedule a story") {
		t.Fatal(err)
	}
	if len(f.requests()) != 0 {
		t.Fatalf("sent %v", f.requests())
	}
}

func TestFacebookResends(t *testing.T) {
	in, far := time.Now().Add(48*time.Hour), time.Now().Add(40*24*time.Hour)
	for _, tc := range []struct {
		id      string
		at      time.Time
		privacy string
		want    bool
	}{
		{fbPost, in, "private", false},
		{fbPost, time.Time{}, "public", false},
		{fbPost, far, "private", true},
		{fbPost, time.Now().Add(30 * time.Minute), "private", true},
		{fbPost, time.Time{}, "private", true},
		{"v1", in, "private", true},
		{"v1", time.Time{}, "public", true},
		{facebookStory + "1001_2009", time.Time{}, "public", true},
	} {
		if got := (facebook{}).Resends(tc.id, tc.at, tc.privacy); got != tc.want {
			t.Errorf("%s %v %s: %v", tc.id, tc.at, tc.privacy, got)
		}
	}
}

func TestFacebookFeedPostMovesWithoutItsFile(t *testing.T) {
	h, f := newFacebookHarness(t)
	picture := fbPNG(t)
	at := h.clock.Now().Add(48 * time.Hour)
	p := h.publish(NewPost{Media: []string{picture}, Description: "A picture", ScheduleAt: &at, Targets: []Target{{ID: "fb", AccountID: "a-fb"}}})
	p = h.waitFor(p.ID, "the post", func(p Post) bool { return status(p, "fb") == StatusScheduled && p.target("fb").ExternalID == fbPost })
	if err := os.Remove(picture); err != nil {
		t.Fatal(err)
	}
	var stored Post
	h.store.Get("post/"+p.ID, &stored)
	stored.Targets[0].OwnerDevice = "another device"
	h.store.Put("post/"+p.ID, stored)
	later := h.clock.Now().Add(72 * time.Hour)
	if err := h.posts.Reschedule(context.Background(), p.ID, "fb", later); err != nil {
		t.Fatal(err)
	}
	if moved := f.sent("POST /" + fbPost); len(moved) != 1 || moved[0].Get("scheduled_publish_time") != strconv.FormatInt(later.Unix(), 10) {
		t.Fatalf("moved %v", moved)
	}
	if err := h.posts.Reschedule(context.Background(), p.ID, "fb", h.clock.Now().Add(40*24*time.Hour)); err == nil {
		t.Fatal("a post that must be sent again was deleted from another device")
	}
	if f.called("DELETE /" + fbPost) {
		t.Fatalf("calls %v", f.requests())
	}
}

func TestFacebookReelTooCloseAfterItsUpload(t *testing.T) {
	h, f := newFacebookHarness(t)
	h.clock.Add(-2 * time.Hour)
	f.slow = 4 * time.Second
	f.answer("GET /r1|status", 200, `{"status":{"video_status":"upload_complete","uploading_phase":{"status":"complete","bytes_transfered":1000}}}`)
	reels := "POST /" + fbPage + "/video_reels"
	at := time.Now().Add(facebookMinAhead + 2*time.Second).Truncate(time.Second).Add(time.Second)
	p := h.publish(NewPost{Media: []string{fbMP4(t, "reel.mp4", 30000)}, Description: "A reel", ScheduleAt: &at,
		Targets: []Target{{ID: "fb", AccountID: "a-fb", Options: map[string]any{"type": "reel"}}}})
	var held Post
	for range 3000 {
		h.posts.tick()
		held = h.post(p.ID)
		if fb := held.target("fb"); fb.Status == StatusScheduled && fb.NextRun != nil && fb.NextRun.Equal(at) && len(f.uploads) == 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	fb := held.target("fb")
	if fb.Status != StatusScheduled || fb.NextRun == nil || !fb.NextRun.Equal(at) || fb.ExternalID != "" ||
		fb.Note != "Myna must be open at "+at.UTC().Format(time.RFC3339)+" to send it to Facebook Pages." {
		t.Fatalf("target %+v", fb)
	}
	if f.phases(reels, "start") != 1 || f.phases(reels, "finish") != 0 || len(f.uploads) != 1 {
		t.Fatalf("calls %v", f.requests())
	}
	f.slow = 0
	h.clock.Add(at.Sub(h.clock.Now()))
	p = h.waitFor(p.ID, "the reel", func(p Post) bool { return status(p, "fb") == StatusPublished })
	if fin := f.last(reels); fin.Get("upload_phase") != "finish" || fin.Get("video_id") != "r1" || fin.Get("video_state") != "PUBLISHED" || fin.Has("scheduled_publish_time") {
		t.Fatalf("finish %v", fin)
	}
	if f.phases(reels, "start") != 1 || len(f.uploads) != 1 || p.target("fb").ExternalID != "r1" {
		t.Fatalf("sent the file again: %v", f.requests())
	}
}
