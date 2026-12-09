// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ciranda-dev/myna/internal/web"
)

const igUser = "17841400000000001"

// fakeInstagram answers Instagram's login, its Graph API and its upload host. status holds the container's answers
// in turn (the last one repeats); usage is the posts made in 24 hours; publishStatus and publishBody change what
// media_publish says.
type fakeInstagram struct {
	t             *testing.T
	mu            sync.Mutex
	paths         []string
	forms         map[string]url.Values
	queries       map[string]url.Values
	auth          map[string]string
	upHeaders     http.Header
	uploaded      []byte
	uploads       int
	status        []string
	usage         int
	publishStatus int
	publishBody   string
	accountType   string
	items         int
	itemUploads   map[string][]byte
	itemStatus    map[string]string
	itemRefused   string
	carStatus     []string
}

func newFakeInstagram(t *testing.T) *fakeInstagram {
	f := &fakeInstagram{t: t, forms: map[string]url.Values{}, queries: map[string]url.Values{}, auth: map[string]string{},
		status: []string{`{"status_code":"FINISHED","id":"c1"}`}, accountType: "MEDIA_CREATOR", itemUploads: map[string][]byte{}, itemStatus: map[string]string{}}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	oldAuth, oldToken, oldAPI, oldUpload, oldPoll := instagramAuthURL, instagramTokenURL, instagramAPI, instagramUpload, instagramPoll
	instagramAuthURL, instagramTokenURL, instagramAPI, instagramUpload = srv.URL+"/oauth/authorize", srv.URL+"/oauth/access_token", srv.URL, srv.URL+"/ig-api-upload"
	instagramPoll = time.Millisecond
	t.Cleanup(func() {
		srv.Close()
		instagramAuthURL, instagramTokenURL, instagramAPI, instagramUpload, instagramPoll = oldAuth, oldToken, oldAPI, oldUpload, oldPoll
	})
	return f
}

func (f *fakeInstagram) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r.ParseForm()
	p := strings.TrimPrefix(r.URL.Path, "/"+instagramVersion)
	f.paths = append(f.paths, r.Method+" "+p)
	f.forms[p], f.queries[p], f.auth[p] = r.PostForm, r.URL.Query(), r.Header.Get("Authorization")
	fail := func(status int, body string) {
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	}
	switch {
	case p == "/oauth/access_token":
		fmt.Fprintf(w, `{"access_token":"short","user_id":%s,"permissions":["instagram_business_basic","instagram_business_content_publish"]}`, igUser)
	case p == "/access_token":
		fmt.Fprint(w, `{"access_token":"long","token_type":"bearer","expires_in":5184000}`)
	case p == "/refresh_access_token" && r.URL.Query().Get("access_token") == "dead":
		fail(400, `{"error":{"message":"Error validating access token","type":"OAuthException","code":190,"fbtrace_id":"x"}}`)
	case p == "/refresh_access_token":
		fmt.Fprint(w, `{"access_token":"renewed","token_type":"bearer","expires_in":5184000}`)
	case p == "/me":
		fmt.Fprintf(w, `{"user_id":"%s","username":"studio_one","name":"Studio One","account_type":%q,"profile_picture_url":"https://p.example/a.jpg"}`, igUser, f.accountType)
	case p == "/"+igUser+"/content_publishing_limit":
		fmt.Fprintf(w, `{"data":[{"quota_usage":%d,"config":{"quota_total":50,"quota_duration":86400}}]}`, f.usage)
	case p == "/"+igUser+"/media" && r.PostForm.Get("is_carousel_item") == "true":
		f.items++
		f.forms[fmt.Sprintf("item%d", f.items)] = r.PostForm
		fmt.Fprintf(w, `{"id":"item%d"}`, f.items)
	case p == "/"+igUser+"/media" && r.PostForm.Get("media_type") == "CAROUSEL":
		f.forms["carousel"] = r.PostForm
		fmt.Fprint(w, `{"id":"car1"}`)
	case p == "/"+igUser+"/media":
		fmt.Fprint(w, `{"id":"c1","uri":"https://rupload.facebook.com/ig-api-upload/v27.0/c1"}`)
	case p == "/ig-api-upload/"+instagramVersion+"/"+f.itemRefused:
		fail(400, `{"debug_info":{"type":"ProcessingFailedError"}}`)
	case strings.HasPrefix(p, "/ig-api-upload/"+instagramVersion+"/item"):
		f.itemUploads[path.Base(p)], _ = io.ReadAll(r.Body)
		fmt.Fprint(w, `{"success":true}`)
	case p == "/car1" && len(f.carStatus) > 0:
		fmt.Fprint(w, f.carStatus[0])
		f.carStatus = f.carStatus[1:]
	case strings.HasPrefix(p, "/item") || p == "/car1":
		fmt.Fprint(w, cmp.Or(f.itemStatus[p[1:]], `{"status_code":"FINISHED"}`))
	case p == "/ig-api-upload/"+instagramVersion+"/c1":
		f.uploads++
		f.upHeaders = r.Header.Clone()
		f.uploaded, _ = io.ReadAll(r.Body)
		fmt.Fprint(w, `{"success":true,"message":"Upload successful."}`)
	case p == "/c1":
		st := f.status[0]
		if len(f.status) > 1 {
			f.status = f.status[1:]
		}
		fmt.Fprint(w, st)
	case p == "/"+igUser+"/media_publish" && f.publishStatus != 0:
		fail(f.publishStatus, f.publishBody)
	case p == "/"+igUser+"/media_publish":
		fmt.Fprint(w, `{"id":"m1"}`)
	case p == "/m1":
		fmt.Fprint(w, `{"id":"m1","permalink":"https://www.instagram.com/reel/DAbCdEfGhIj/","thumbnail_url":"https://p.example/t.jpg"}`)
	case p == "/gone":
		fail(400, `{"error":{"message":"Unsupported get request. Object with ID 'gone' does not exist","type":"GraphMethodException","code":100,"error_subcode":33}}`)
	default:
		f.t.Errorf("unexpected %s %s", r.Method, p)
		http.NotFound(w, r)
	}
}

func (f *fakeInstagram) called(path string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Contains(f.paths, path)
}

func instagramJob(t *testing.T, session **Session) (Job, []byte) {
	video := bytes.Repeat([]byte("reel"), 300_000)
	j := testJob(writeTemp(t, "v.mp4", video), session)
	j.Media[0].Duration = 42
	j.Owner = igUser
	j.Description = "Five birds that pick locks #birds"
	j.Options = map[string]any{"share_to_feed": false, "cover_ms": 1500.0}
	return j, video
}

func TestInstagramConnect(t *testing.T) {
	f := newFakeInstagram(t)
	_, ps, kc, person := platformsFor(t)
	if _, err := ps.SetKeys("instagram", "app", "secret"); err != nil {
		t.Fatal(err)
	}
	oldPort, oldOpen := instagramPort, openBrowser
	instagramPort = 0
	var auth *url.URL
	openBrowser = func(u string) {
		auth, _ = url.Parse(u)
		q := auth.Query()
		go func() {
			resp, err := http.Get(q.Get("redirect_uri") + "?" + url.Values{"code": {"c1"}, "state": {q.Get("state")}}.Encode())
			if err == nil {
				resp.Body.Close()
			}
		}()
	}
	t.Cleanup(func() { instagramPort, openBrowser = oldPort, oldOpen })
	a, err := ps.Connect(context.Background(), "instagram")
	if err != nil {
		t.Fatal(err)
	}
	q := auth.Query()
	redirect := q.Get("redirect_uri")
	if auth.Path != "/oauth/authorize" || q.Get("client_id") != "app" || q.Get("response_type") != "code" || q.Get("scope") != instagramScopes ||
		!strings.HasPrefix(redirect, "http://localhost:") || !strings.HasSuffix(redirect, "/instagram/callback/") {
		t.Fatalf("authorize %s", auth)
	}
	form := f.forms["/oauth/access_token"]
	if form.Get("client_id") != "app" || form.Get("client_secret") != "secret" || form.Get("grant_type") != "authorization_code" ||
		form.Get("code") != "c1" || form.Get("redirect_uri") != redirect {
		t.Fatalf("code exchange %v", form)
	}
	long := f.queries["/access_token"]
	if long.Get("grant_type") != "ig_exchange_token" || long.Get("client_secret") != "secret" || long.Get("access_token") != "short" {
		t.Fatalf("long-lived exchange %v", long)
	}
	if a.Name != "@studio_one" || a.ExternalID != igUser || a.Status != AccountOK || a.ExpiresAt != nil || a.Photo == "" {
		t.Fatalf("account %+v", a)
	}
	if f.auth["/me"] != "Bearer long" {
		t.Fatalf("profile auth %q", f.auth["/me"])
	}
	var l instagramLogin
	if err := json.Unmarshal([]byte(kc.get(tokenName(person, a.ID))), &l); err != nil || l.Token != "long" || time.Until(l.Expires) < 59*24*time.Hour {
		t.Fatalf("kept login %+v %v", l, err)
	}
	if tok, err := ps.access(context.Background(), a.ID); err != nil || tok != "long" {
		t.Fatalf("access %q %v", tok, err)
	}
	all, _ := ps.Accounts()
	if len(all) != 1 || all[0].Status != AccountOK {
		t.Fatalf("accounts %+v", all)
	}
	all[0].Scope = "instagram_business_basic"
	ps.store.Put("account/"+a.ID, all[0])
	if all, _ = ps.Accounts(); all[0].Status != AccountNeedsReconnect || !strings.Contains(all[0].Reason, "publish") {
		t.Fatalf("a login without publishing %+v", all[0])
	}
}

func TestInstagramLoginPortBusy(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	old := instagramPort
	instagramPort = ln.Addr().(*net.TCPAddr).Port
	defer func() { instagramPort = old }()
	_, err = instagram{}.Login(context.Background(), Keys{ClientID: "c", Secret: "s"})
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("port %d, which another app is using", instagramPort)) {
		t.Fatal(err)
	}
}

func TestInstagramRenewsOnlyOldLogins(t *testing.T) {
	f := newFakeInstagram(t)
	day := 24 * time.Hour
	kept := func(tok string, age, left time.Duration) string {
		b, _ := json.Marshal(instagramLogin{Token: tok, Issued: time.Now().Add(-age), Expires: time.Now().Add(left)})
		return string(b)
	}
	young := kept("young", time.Hour, 60*day)
	if tk, err := (instagram{}).Refresh(context.Background(), Keys{}, young); err != nil || tk.Access != "young" || tk.Refresh != young || tk.ExpiresIn > 86400 {
		t.Fatalf("young %+v %v", tk, err)
	}
	if tk, err := (instagram{}).Refresh(context.Background(), Keys{}, kept("fresh", 10*day, 50*day)); err != nil || tk.Access != "fresh" {
		t.Fatalf("far from its end %+v %v", tk, err)
	}
	if f.called("GET /refresh_access_token") {
		t.Fatal("renewed a login far from its end")
	}
	tk, err := (instagram{}).Refresh(context.Background(), Keys{}, kept("old", 40*day, 20*day))
	var l instagramLogin
	json.Unmarshal([]byte(tk.Refresh), &l)
	if err != nil || tk.Access != "renewed" || l.Token != "renewed" || time.Since(l.Issued) > time.Minute || time.Until(l.Expires) < 59*day {
		t.Fatalf("old %+v %v", tk, err)
	}
	if f.queries["/refresh_access_token"].Get("grant_type") != "ig_refresh_token" {
		t.Fatalf("refresh %v", f.queries["/refresh_access_token"])
	}
	for _, stored := range []string{kept("ended", 61*day, -time.Hour), kept("dead", 40*day, 20*day), "not json"} {
		if _, err := (instagram{}).Refresh(context.Background(), Keys{}, stored); !rejected(err) || strings.Contains(err.Error(), "{") {
			t.Errorf("%s: %v", stored, err)
		}
	}
}

func TestInstagramAccessKeepsTheRenewedLogin(t *testing.T) {
	newFakeInstagram(t)
	_, ps, kc, person := platformsFor(t)
	ps.SetKeys("instagram", "app", "secret")
	b, _ := json.Marshal(instagramLogin{Token: "old", Issued: time.Now().Add(-40 * 24 * time.Hour), Expires: time.Now().Add(20 * 24 * time.Hour)})
	kc.set(tokenName(person, "i1"), string(b))
	ps.store.Put("account/i1", Account{ID: "i1", Platform: "instagram", Name: "@me", Connected: true})
	if tok, err := ps.access(context.Background(), "i1"); err != nil || tok != "renewed" || !strings.Contains(kc.get(tokenName(person, "i1")), "renewed") {
		t.Fatalf("%q %v", tok, err)
	}
	b, _ = json.Marshal(instagramLogin{Token: "dead", Issued: time.Now().Add(-40 * 24 * time.Hour), Expires: time.Now().Add(20 * 24 * time.Hour)})
	kc.set(tokenName(person, "i2"), string(b))
	ps.store.Put("account/i2", Account{ID: "i2", Platform: "instagram", Name: "@other", Connected: true})
	if _, err := ps.access(context.Background(), "i2"); err == nil || !strings.Contains(err.Error(), "@other on Instagram needs to be reconnected") {
		t.Fatal(err)
	}
}

func TestInstagramPublishesAReel(t *testing.T) {
	f := newFakeInstagram(t)
	f.status = []string{`{"status_code":"IN_PROGRESS"}`, `{"status_code":"FINISHED"}`}
	var session *Session
	j, video := instagramJob(t, &session)
	processing := false
	j.Processing = func() { processing = true }
	res, err := instagram{}.Publish(context.Background(), j)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusPublished || res.ExternalID != "m1" || res.URL != "https://www.instagram.com/reel/DAbCdEfGhIj/" || !processing {
		t.Fatalf("%+v processing %v", res, processing)
	}
	c := f.forms["/"+igUser+"/media"]
	if c.Get("media_type") != "REELS" || c.Get("upload_type") != "resumable" || c.Get("caption") != j.Description ||
		c.Get("share_to_feed") != "false" || c.Get("thumb_offset") != "1500" || c.Get("access_token") != "" {
		t.Fatalf("container %v", c)
	}
	if f.auth["/"+igUser+"/media"] != "Bearer access" {
		t.Fatalf("container auth %q", f.auth["/"+igUser+"/media"])
	}
	h := f.upHeaders
	if h.Get("Authorization") != "OAuth access" || h.Get("offset") != "0" || h.Get("file_size") != fmt.Sprint(len(video)) || !bytes.Equal(f.uploaded, video) {
		t.Fatalf("upload %v (%d bytes)", h, len(f.uploaded))
	}
	if f.forms["/"+igUser+"/media_publish"].Get("creation_id") != "c1" {
		t.Fatalf("publish %v", f.forms["/"+igUser+"/media_publish"])
	}
	if session == nil || session.ID != "c1" || session.URL != "" {
		t.Fatalf("session %+v", session)
	}
	if !f.called("GET /" + igUser + "/content_publishing_limit") {
		t.Fatal("the publishing limit was not checked")
	}
}

func TestInstagramSharesToFeedByDefault(t *testing.T) {
	f := newFakeInstagram(t)
	var session *Session
	j, _ := instagramJob(t, &session)
	j.Options = map[string]any{}
	if _, err := (instagram{}).Publish(context.Background(), j); err != nil {
		t.Fatal(err)
	}
	if c := f.forms["/"+igUser+"/media"]; c.Get("share_to_feed") != "true" || c.Has("thumb_offset") {
		t.Fatalf("container %v", c)
	}
}

func TestInstagramContinuesItsUpload(t *testing.T) {
	for _, tc := range []struct {
		name, url, status string
		upload, publish   bool
	}{
		{"uploaded and ready", "", `{"status_code":"FINISHED"}`, false, true},
		{"upload cut short", "UPLOAD", `{"status_code":"IN_PROGRESS"}`, true, true},
		{"already posted", "", `{"status_code":"PUBLISHED"}`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeInstagram(t)
			f.status = []string{tc.status, `{"status_code":"FINISHED"}`}
			upload := strings.Replace(tc.url, "UPLOAD", instagramUpload+"/"+instagramVersion+"/c1", 1)
			session := &Session{ID: "c1", URL: upload, ExpiresAt: time.Now().Add(time.Hour)}
			j, _ := instagramJob(t, &session)
			res, err := instagram{}.Publish(context.Background(), j)
			if err != nil || res.Status != StatusPublished {
				t.Fatalf("%+v %v", res, err)
			}
			if f.called("POST /"+igUser+"/media") || f.uploads > 0 != tc.upload || f.called("POST /"+igUser+"/media_publish") != tc.publish {
				t.Fatalf("calls %v", f.paths)
			}
			if !tc.publish && !strings.Contains(res.Note, "already posted") {
				t.Fatalf("note %q", res.Note)
			}
		})
	}
}

func TestInstagramStartsAgainAfterAFailedContainer(t *testing.T) {
	f := newFakeInstagram(t)
	f.status = []string{`{"status_code":"ERROR"}`, `{"status_code":"FINISHED"}`}
	session := &Session{ID: "c1", ExpiresAt: time.Now().Add(time.Hour)}
	j, _ := instagramJob(t, &session)
	if _, err := (instagram{}).Publish(context.Background(), j); err != nil {
		t.Fatal(err)
	}
	if !f.called("POST /"+igUser+"/media") || f.uploads != 1 {
		t.Fatalf("calls %v", f.paths)
	}
}

func TestInstagramAnswers(t *testing.T) {
	for _, tc := range []struct {
		name   string
		setup  func(f *fakeInstagram)
		want   string
		limit  bool
		maybe  bool
		posted bool
	}{
		{"video refused", func(f *fakeInstagram) {
			f.status = []string{`{"status_code":"ERROR","status":"Error: Media upload has failed with error code 2207026"}`}
		}, "format", false, false, false},
		{"processing error without a code", func(f *fakeInstagram) { f.status = []string{`{"status_code":"ERROR","status":"Error"}`} }, "could not process", false, false, false},
		{"expired", func(f *fakeInstagram) { f.status = []string{`{"status_code":"EXPIRED"}`} }, "expired", false, false, false},
		{"limit reached before", func(f *fakeInstagram) { f.usage = 50 }, "", true, false, false},
		{"limit reached on publish", func(f *fakeInstagram) {
			f.publishStatus, f.publishBody = 400, `{"error":{"message":"Application request limit reached","code":9,"error_subcode":2207042}}`
		}, "", true, false, true},
		{"restricted account", func(f *fakeInstagram) {
			f.publishStatus, f.publishBody = 400, `{"error":{"message":"The Instagram account is restricted.","code":25,"error_subcode":2207050}}`
		}, "restricted", false, false, true},
		{"server trouble on publish", func(f *fakeInstagram) {
			f.publishStatus, f.publishBody = 500, `{"error":{"message":"An unknown error occurred","code":1}}`
		}, "", false, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeInstagram(t)
			tc.setup(f)
			var session *Session
			j, _ := instagramJob(t, &session)
			_, err := instagram{}.Publish(context.Background(), j)
			var rl *web.RateLimitError
			switch {
			case err == nil:
				t.Fatal("published")
			case tc.limit != errors.As(err, &rl):
				t.Fatalf("rate limit %v: %v", tc.limit, err)
			case tc.maybe != errors.Is(err, errMaybePosted):
				t.Fatalf("maybe posted %v: %v", tc.maybe, err)
			case !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "{") || strings.Contains(err.Error(), "22070"):
				t.Fatalf("not plain: %v", err)
			}
			if f.called("POST /"+igUser+"/media_publish") != tc.posted {
				t.Fatalf("calls %v", f.paths)
			}
		})
	}
}

func TestInstagramChecksTheVideoFirst(t *testing.T) {
	f := newFakeInstagram(t)
	var session *Session
	for _, tc := range []struct {
		change func(j *Job)
		want   string
	}{
		{func(j *Job) { j.Media[0].Kind, j.Media[0].Type = "image", "image/jpeg" }, "takes photos only from a public web address"},
		{func(j *Job) { j.Media[0].Type = "video/webm" }, "MP4 or MOV"},
		{func(j *Job) { j.Media[0].Duration = 2 }, "this video is 0:02"},
		{func(j *Job) { j.Media[0].Duration = 901 }, "this video is 15:01"},
		{func(j *Job) { j.Description = strings.Repeat("#tag ", 31) }, "31 hashtags"},
		{func(j *Job) { j.Description = strings.Repeat("@friend ", 21) }, "21 accounts"},
		{func(j *Job) { j.Link = &Link{URL: "https://youtu.be/x"} }, "cannot post a link"},
		{func(j *Job) { j.Media = append(j.Media, j.Media[0]) }, "An Instagram Reel has one video, and this post has 2. Choose Carousel"},
		{func(j *Job) { j.Options["post_as"] = "carousel" }, "An Instagram carousel has 2 to 20 videos, and this post has 1"},
		{func(j *Job) {
			j.Options["post_as"] = "carousel"
			for range 20 {
				j.Media = append(j.Media, j.Media[0])
			}
		}, "this post has 21"},
		{func(j *Job) { j.Options["post_as"] = "story"; j.Media[0].Duration = 61 }, "An Instagram Story takes videos of 3 seconds to 1 minute, and this video is 1:01"},
		{func(j *Job) { j.Options["post_as"] = "story"; j.Media[0].Duration = 60.3 }, "and this video is 1:00.3."},
		{func(j *Job) { j.Media[0].Duration = 2.96 }, "and this video is 0:02.96."},
		{func(j *Job) { j.Options["post_as"] = "slideshow" }, "no kind of post \"slideshow\""},
		{func(j *Job) { j.Options["post_as"] = "story"; j.Media[0].Size = 100_000_001 }, "up to 100 MB"},
		{func(j *Job) { j.Options["post_as"] = "story"; j.Media[0].Width, j.Media[0].Height = 100, 1200 }, "1:10 to 10:1"},
		{func(j *Job) { j.Options["post_as"] = "photo" }, "takes photos only from a public web address"},
	} {
		j, _ := instagramJob(t, &session)
		tc.change(&j)
		if _, err := (instagram{}).Publish(context.Background(), j); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", tc.want, err)
		}
	}
	j, _ := instagramJob(t, &session)
	j.Description = strings.Repeat("write to me@example.com ", 25)
	if _, err := (instagram{}).Publish(context.Background(), j); err != nil {
		t.Fatalf("an email address counted as a mention: %v", err)
	}
	if n := strings.Count(strings.Join(f.paths, " "), "POST /"+igUser+"/media "); n > 1 {
		t.Fatalf("a refused video reached Instagram: %v", f.paths)
	}
}

func TestInstagramProfile(t *testing.T) {
	f := newFakeInstagram(t)
	p, err := instagram{}.Profile(context.Background(), "access")
	if err != nil || p.ExternalID != igUser || p.Name != "@studio_one" {
		t.Fatalf("%+v %v", p, err)
	}
	if q := f.queries["/me"].Get("fields"); !strings.Contains(q, "user_id") || !strings.Contains(q, "account_type") {
		t.Fatalf("fields %q", q)
	}
	f.accountType = "PERSONAL"
	if _, err := (instagram{}).Profile(context.Background(), "access"); err == nil || !strings.Contains(err.Error(), "professional account") {
		t.Fatal(err)
	}
}

func TestInstagramCheckLiveAndDelete(t *testing.T) {
	newFakeInstagram(t)
	got, err := instagram{}.Check(context.Background(), "access", []string{"m1", "gone"})
	if err != nil || len(got) != 1 || got["m1"].State != FoundPublic {
		t.Fatalf("%v %v", got, err)
	}
	live, thumb, err := instagram{}.Live(context.Background(), "access", "m1")
	if err != nil || !live || thumb != "https://p.example/t.jpg" {
		t.Fatalf("%v %q %v", live, thumb, err)
	}
	if err := (instagram{}).Delete(context.Background(), "access", "m1"); err == nil || !strings.Contains(err.Error(), "Instagram app") {
		t.Fatal(err)
	}
}

func TestInstagramErrorsArePlain(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		want   string
		limit  bool
	}{
		{400, `{"error":{"message":"Error validating access token","type":"OAuthException","code":190}}`, "Reconnect Instagram", false},
		{400, `{"error":{"message":"(#4) Application request limit reached","code":4}}`, "", true},
		{400, `{"error":{"message":"spam","code":4,"error_subcode":2207051}}`, "spam", false},
		{403, `{"error":{"message":"(#10) Application does not have permission","code":10}}`, "Instagram Tester", false},
		{400, `{"error_type":"OAuthException","code":400,"error_message":"Matching code was not found or was already used"}`, "Instagram refused it", false},
		{503, `oops`, "on its side", false},
	} {
		rec := httptest.NewRecorder()
		rec.WriteHeader(tc.status)
		rec.WriteString(tc.body)
		err := instagramError(rec.Result())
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
	rec.WriteString(`{"error":{"code":190}}`)
	if !rejected(instagramError(rec.Result())) {
		t.Fatal("an ended login is not seen as one")
	}
}

func TestInstagramKeepsSecretsOutOfErrors(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	old := instagramAPI
	instagramAPI = srv.URL
	defer func() { instagramAPI = old }()
	b, _ := json.Marshal(instagramLogin{Token: "the-secret-token", Issued: time.Now().Add(-40 * 24 * time.Hour), Expires: time.Now().Add(20 * 24 * time.Hour)})
	_, err := instagram{}.Refresh(context.Background(), Keys{}, string(b))
	var ue *url.Error
	if err == nil || !errors.As(err, &ue) || strings.Contains(err.Error(), "the-secret-token") || plain(err) != "No connection. Check the internet and retry." {
		t.Fatalf("%v", err)
	}
}

func TestInstagramPublishesAStory(t *testing.T) {
	f := newFakeInstagram(t)
	var session *Session
	j, video := instagramJob(t, &session)
	j.Options = map[string]any{"post_as": "story", "share_to_feed": true, "cover_ms": 1500.0}
	j.Description = strings.Repeat("#tag ", 31)
	res, err := instagram{}.Publish(context.Background(), j)
	if err != nil || res.Status != StatusPublished || res.ExternalID != "m1" {
		t.Fatalf("%+v %v", res, err)
	}
	c := f.forms["/"+igUser+"/media"]
	if c.Get("media_type") != "STORIES" || c.Get("upload_type") != "resumable" || c.Has("caption") || c.Has("share_to_feed") || c.Has("thumb_offset") {
		t.Fatalf("container %v", c)
	}
	if !bytes.Equal(f.uploaded, video) || f.forms["/"+igUser+"/media_publish"].Get("creation_id") != "c1" {
		t.Fatalf("upload %d bytes, publish %v", len(f.uploaded), f.forms["/"+igUser+"/media_publish"])
	}
}

func TestInstagramPublishesACarousel(t *testing.T) {
	f := newFakeInstagram(t)
	var session *Session
	j, _ := instagramJob(t, &session)
	j.Options = map[string]any{"post_as": "carousel"}
	var videos [][]byte
	j.Media = nil
	for i := range 3 {
		b := bytes.Repeat([]byte{byte('a' + i)}, 1<<20+i)
		videos = append(videos, b)
		j.Media = append(j.Media, Media{Path: writeTemp(t, fmt.Sprintf("v%d.mp4", i), b), Name: fmt.Sprintf("v%d.mp4", i), Kind: "video", Type: "video/mp4", Size: int64(len(b)), Duration: 20})
	}
	var last, total int64
	j.Progress = func(sent, all int64) {
		if sent < last {
			t.Errorf("progress went back from %d to %d", last, sent)
		}
		last, total = sent, all
	}
	res, err := instagram{}.Publish(context.Background(), j)
	if err != nil || res.Status != StatusPublished || res.ExternalID != "m1" {
		t.Fatalf("%+v %v", res, err)
	}
	for i, b := range videos {
		id := fmt.Sprintf("item%d", i+1)
		form := f.forms[id]
		if form.Get("media_type") != "VIDEO" || form.Get("upload_type") != "resumable" || form.Has("caption") || !bytes.Equal(f.itemUploads[id], b) {
			t.Fatalf("%s: %v, %d bytes", id, form, len(f.itemUploads[id]))
		}
	}
	c := f.forms["carousel"]
	if c.Get("children") != "item1,item2,item3" || c.Get("caption") != j.Description || c.Has("upload_type") {
		t.Fatalf("carousel %v", c)
	}
	if f.forms["/"+igUser+"/media_publish"].Get("creation_id") != "car1" || session == nil || session.ID != "car1" || session.URL != "" {
		t.Fatalf("publish %v, session %+v", f.forms["/"+igUser+"/media_publish"], session)
	}
	if want := int64(len(videos[0]) + len(videos[1]) + len(videos[2])); last != want || total != want {
		t.Fatalf("progress %d of %d, want %d", last, total, want)
	}
	if !f.called("GET /" + igUser + "/content_publishing_limit") {
		t.Fatal("the publishing limit was not checked")
	}
}

func TestInstagramCarouselContinuesOnceCreated(t *testing.T) {
	f := newFakeInstagram(t)
	session := &Session{ID: "car1", ExpiresAt: time.Now().Add(time.Hour)}
	j, _ := instagramJob(t, &session)
	j.Options = map[string]any{"post_as": "carousel"}
	j.Media = append(j.Media, j.Media[0])
	if res, err := (instagram{}).Publish(context.Background(), j); err != nil || res.Status != StatusPublished {
		t.Fatalf("%+v %v", res, err)
	}
	if f.called("POST /"+igUser+"/media") || len(f.itemUploads) > 0 || f.forms["/"+igUser+"/media_publish"].Get("creation_id") != "car1" {
		t.Fatalf("calls %v", f.paths)
	}
}

func TestInstagramCarouselStopsOnABadItem(t *testing.T) {
	f := newFakeInstagram(t)
	f.itemStatus["item2"] = `{"status_code":"ERROR","status":"Error: Media upload has failed with error code 2207026"}`
	var session *Session
	j, _ := instagramJob(t, &session)
	j.Options = map[string]any{"post_as": "carousel"}
	j.Media = append(j.Media, j.Media[0])
	if _, err := (instagram{}).Publish(context.Background(), j); err == nil || !strings.Contains(err.Error(), "format") {
		t.Fatalf("%v", err)
	}
	if f.forms["carousel"] != nil || f.called("POST /"+igUser+"/media_publish") || session == nil || session.ID != "" {
		t.Fatalf("went on after a refused item: %v %+v", f.paths, session)
	}
}

func TestInstagramPostAsChecks(t *testing.T) {
	d := instagramDescription
	clean, bad := d.check(map[string]any{})
	if clean["post_as"] != "reel" || clean["share_to_feed"] != true || len(bad) > 0 {
		t.Fatalf("defaults %v %v", clean, bad)
	}
	clean, bad = d.check(map[string]any{"post_as": "story", "share_to_feed": false})
	if _, ok := clean["share_to_feed"]; ok || len(bad) > 0 {
		t.Fatalf("a story kept the feed option: %v %v", clean, bad)
	}
	for _, kind := range []string{"photo", "photo_story", "photo_carousel"} {
		if _, bad := d.check(map[string]any{"post_as": kind}); bad["post_as"] != instagramNoPhotos {
			t.Errorf("%s: %v", kind, bad)
		}
	}
	reel := Media{Name: "a.mp4", Kind: "video", Type: "video/mp4", Size: 1e6, Duration: 30, Width: 1080, Height: 1920}
	for _, tc := range []struct {
		kind  string
		files []Media
		want  string
	}{
		{"reel", []Media{reel}, ""},
		{"story", []Media{reel}, ""},
		{"carousel", []Media{reel, reel}, ""},
		{"reel", []Media{reel, reel}, "An Instagram Reel has one video"},
		{"carousel", []Media{reel}, "has 2 to 20 videos"},
	} {
		clean, _ := d.check(map[string]any{"post_as": tc.kind})
		if got := d.rulesProblem(tc.files, clean); tc.want == "" && got != "" || !strings.Contains(got, tc.want) {
			t.Errorf("%s with %d: %q", tc.kind, len(tc.files), got)
		}
	}
}

func carouselJob(t *testing.T, session **Session, n int) Job {
	j, _ := instagramJob(t, session)
	j.Options = map[string]any{"post_as": "carousel"}
	j.Media = nil
	for i := range n {
		b := bytes.Repeat([]byte{byte('a' + i)}, 1000+i)
		j.Media = append(j.Media, Media{Path: writeTemp(t, fmt.Sprintf("v%d.mp4", i+1), b), Name: fmt.Sprintf("v%d.mp4", i+1), Kind: "video", Type: "video/mp4", Size: int64(len(b)), Duration: 20})
	}
	return j
}

func TestInstagramCarouselKeepsWhatItSent(t *testing.T) {
	f := newFakeInstagram(t)
	f.itemRefused = "item2"
	var session *Session
	j := carouselJob(t, &session, 3)
	_, err := instagram{}.Publish(context.Background(), j)
	if err == nil || !strings.Contains(err.Error(), "v2.mp4: Instagram did not take the video") {
		t.Fatalf("%v", err)
	}
	if f.forms["carousel"] != nil || f.called("POST /"+igUser+"/media_publish") {
		t.Fatalf("went on after a refused upload: %v", f.paths)
	}
	if session == nil || session.ID != "" || !slices.Equal(session.Items, []string{"item1"}) {
		t.Fatalf("session %+v", session)
	}

	f.itemRefused = ""
	j.Session = session
	if res, err := (instagram{}).Publish(context.Background(), j); err != nil || res.Status != StatusPublished {
		t.Fatalf("%+v %v", res, err)
	}
	if got := f.forms["carousel"].Get("children"); got != "item1,item3,item4" || f.itemUploads["item1"] == nil || len(f.itemUploads) != 3 {
		t.Fatalf("children %q, uploads %v", got, slices.Collect(maps.Keys(f.itemUploads)))
	}
	if !bytes.Equal(f.itemUploads["item4"], bytes.Repeat([]byte{'c'}, 1002)) {
		t.Fatal("the last video was not sent")
	}
}

func TestInstagramCarouselSendsAgainWhenAnItemIsGone(t *testing.T) {
	f := newFakeInstagram(t)
	f.items = 5
	f.itemStatus["item1"] = `{"status_code":"EXPIRED"}`
	session := &Session{Items: []string{"item1"}, ExpiresAt: time.Now().Add(time.Hour)}
	j := carouselJob(t, &session, 2)
	if res, err := (instagram{}).Publish(context.Background(), j); err != nil || res.Status != StatusPublished {
		t.Fatalf("%+v %v", res, err)
	}
	if got := f.forms["carousel"].Get("children"); got != "item6,item7" {
		t.Fatalf("children %q", got)
	}
}

func TestInstagramCarouselKeepsItsItemsWhenTheCarouselFails(t *testing.T) {
	f := newFakeInstagram(t)
	f.items = 5
	f.carStatus = []string{`{"status_code":"ERROR"}`}
	session := &Session{ID: "car1", Items: []string{"item1", "item2"}, ExpiresAt: time.Now().Add(time.Hour)}
	j := carouselJob(t, &session, 2)
	if res, err := (instagram{}).Publish(context.Background(), j); err != nil || res.Status != StatusPublished {
		t.Fatalf("%+v %v", res, err)
	}
	if got := f.forms["carousel"].Get("children"); got != "item1,item2" || len(f.itemUploads) != 0 {
		t.Fatalf("children %q, uploads %d", got, len(f.itemUploads))
	}
}

func TestAStoryHasNoCaptionToCheck(t *testing.T) {
	d := instagramDescription
	if d.captioned(map[string]any{"post_as": "story"}) || !d.captioned(map[string]any{"post_as": "reel"}) || !d.captioned(nil) {
		t.Fatal("only a Story skips the caption check")
	}
}
