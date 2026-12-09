// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ciranda-dev/myna/internal/secret"
	"github.com/ciranda-dev/myna/internal/web"
)

// fakeLinkedIn answers like LinkedIn's API. posts decides the answer to a new post (201 by default).
type fakeLinkedIn struct {
	t        *testing.T
	srv      *httptest.Server
	mu       sync.Mutex
	bodies   []map[string]any
	images   [][]byte
	paths    []string
	posts    func(n int) (int, http.Header)
	parts    map[int][]byte
	partFail map[int]int
	inFlight atomic.Int32
	maxPar   atomic.Int32
	thumb    []byte
	finalIDs []any
	checks   int
	form     url.Values
	owners   []string
	// acls are the elements of organizationAcls, aclStatus its answer when not 200, and orgs the pages by ID.
	acls      string
	aclStatus int
	orgs      map[string]string
}

func newFakeLinkedIn(t *testing.T) *fakeLinkedIn {
	f := &fakeLinkedIn{t: t, parts: map[int][]byte{}, partFail: map[int]int{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	oldAPI, oldToken, oldPoll, oldBase := linkedinAPI, linkedinTokenURL, linkedinPoll, retryBase
	linkedinAPI, linkedinTokenURL, linkedinPoll, retryBase = f.srv.URL, f.srv.URL+"/oauth/v2/accessToken", time.Millisecond, time.Millisecond
	t.Cleanup(func() { linkedinAPI, linkedinTokenURL, linkedinPoll, retryBase = oldAPI, oldToken, oldPoll, oldBase })
	return f
}

func (f *fakeLinkedIn) serve(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	if strings.HasPrefix(path, "/upload/part/") {
		var i int
		fmt.Sscanf(path, "/upload/part/%d", &i)
		n := f.inFlight.Add(1)
		defer f.inFlight.Add(-1)
		for m := f.maxPar.Load(); n > m && !f.maxPar.CompareAndSwap(m, n); m = f.maxPar.Load() {
		}
		time.Sleep(20 * time.Millisecond)
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.Header.Get("Authorization") != "" {
			f.t.Error("a video part was sent with the token")
		}
		if f.partFail[i] > 0 {
			f.partFail[i]--
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		f.parts[i] = b
		w.Header().Set("ETag", fmt.Sprintf("etag-%d", i))
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.paths = append(f.paths, r.Method+" "+path)
	switch {
	case path == "/oauth/v2/accessToken":
		r.ParseForm()
		f.form = r.PostForm
		w.Write([]byte(`{"access_token":"li-token","expires_in":5184000,"scope":"openid,profile,w_member_social"}`))
		return
	case path == "/upload/image":
		if r.Header.Get("Authorization") != "Bearer li-token" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		b, _ := io.ReadAll(r.Body)
		f.images = append(f.images, b)
		w.WriteHeader(http.StatusCreated)
		return
	case path == "/upload/thumbnail":
		if r.Header.Get("Media-Type-Family") != "STILLIMAGE" {
			f.t.Error("no media-type-family")
		}
		f.thumb, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusCreated)
		return
	}
	if r.Header.Get("Authorization") != "Bearer li-token" {
		http.Error(w, `{"status":401,"code":"INVALID_ACCESS_TOKEN","message":"Invalid access token"}`, http.StatusUnauthorized)
		return
	}
	if strings.HasPrefix(path, "/rest/") && (r.Header.Get("Linkedin-Version") != linkedinVersion || r.Header.Get("X-Restli-Protocol-Version") != "2.0.0") {
		f.t.Errorf("%s without the version headers", path)
	}
	var body map[string]any
	json.NewDecoder(r.Body).Decode(&body)
	action := r.URL.Query().Get("action")
	switch {
	case path == "/v2/userinfo":
		w.Write([]byte(`{"sub":"p1","name":"Dan Li","picture":"https://media.example/p.jpg"}`))
	case path == "/rest/organizationAcls":
		if q := r.URL.Query(); q.Get("q") != "roleAssignee" || q.Get("role") != "ADMINISTRATOR" || q.Get("state") != "APPROVED" {
			f.t.Errorf("organizationAcls %s", r.URL.RawQuery)
		}
		if f.aclStatus != 0 {
			http.Error(w, fmt.Sprintf(`{"status":%d,"message":"Not enough permissions to access: organizationAcls.FINDER-roleAssignee"}`, f.aclStatus), f.aclStatus)
			return
		}
		fmt.Fprintf(w, `{"elements":[%s],"paging":{"count":100,"start":0,"links":[]}}`, f.acls)
	case strings.HasPrefix(path, "/rest/organizations/"):
		w.Write([]byte(f.orgs[strings.TrimPrefix(path, "/rest/organizations/")]))
	case path == "/rest/images/urn:li:image:LOGO1":
		w.Write([]byte(`{"id":"urn:li:image:LOGO1","status":"AVAILABLE","downloadUrl":"https://media.example/ciranda.png"}`))
	case path == "/rest/images" && action == "initializeUpload":
		f.owners = append(f.owners, body["initializeUploadRequest"].(map[string]any)["owner"].(string))
		w.Write([]byte(fmt.Sprintf(`{"value":{"uploadUrl":"%s/upload/image","image":"urn:li:image:I%d"}}`, f.srv.URL, len(f.images)+1)))
	case path == "/rest/videos" && action == "initializeUpload":
		req := body["initializeUploadRequest"].(map[string]any)
		f.owners = append(f.owners, req["owner"].(string))
		size := int64(req["fileSizeBytes"].(float64))
		var parts []string
		for i, start := 0, int64(0); start < size; i, start = i+1, start+4<<20 {
			parts = append(parts, fmt.Sprintf(`{"uploadUrl":"%s/upload/part/%d","firstByte":%d,"lastByte":%d}`, f.srv.URL, i, start, min(start+4<<20, size)-1))
		}
		thumb := ""
		if req["uploadThumbnail"] == true {
			thumb = f.srv.URL + "/upload/thumbnail"
		}
		w.Write([]byte(fmt.Sprintf(`{"value":{"video":"urn:li:video:V1","uploadToken":"tok","thumbnailUploadUrl":"%s","uploadInstructions":[%s]}}`, thumb, strings.Join(parts, ","))))
	case path == "/rest/videos" && action == "finalizeUpload":
		f.finalIDs = body["finalizeUploadRequest"].(map[string]any)["uploadedPartIds"].([]any)
	case path == "/rest/videos/urn:li:video:V1":
		if f.checks++; f.checks < 3 {
			w.Write([]byte(`{"status":"PROCESSING"}`))
			return
		}
		w.Write([]byte(`{"status":"AVAILABLE"}`))
	case path == "/rest/posts" && r.Method == http.MethodPost:
		f.bodies = append(f.bodies, body)
		status, h := http.StatusCreated, http.Header{}
		if f.posts != nil {
			status, h = f.posts(len(f.bodies))
		}
		for k, v := range h {
			w.Header()[k] = v
		}
		if status == http.StatusCreated {
			w.Header().Set("X-RestLi-Id", fmt.Sprintf("urn:li:share:%d", len(f.bodies)))
		}
		w.WriteHeader(status)
		if status != http.StatusCreated {
			fmt.Fprintf(w, `{"status":%d,"code":"X","message":"no"}`, status)
		}
	default:
		f.t.Errorf("unexpected %s %s", r.Method, r.URL)
		http.NotFound(w, r)
	}
}

func (f *fakeLinkedIn) sent() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.bodies)
}

func (f *fakeLinkedIn) answer(fn func(n int) (int, http.Header)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.posts = fn
}

func linkedinJob() Job {
	return Job{
		Access:     func(context.Context) (string, error) { return "li-token", nil },
		Options:    map[string]any{"visibility": "PUBLIC"},
		Progress:   func(sent, total int64) {},
		Processing: func() {},
	}
}

func TestLittleTextEscapesReservedCharacters(t *testing.T) {
	for in, want := range map[string]string{
		"Hello world":                         "Hello world",
		"a_b (c) [d] {e} <f> @g | h ~ * \\ x": `a\_b \(c\) \[d\] \{e\} \<f\> \@g \| h \~ \* \\ x`,
		"New #go video #1 # alone":            `New {hashtag|\#|go} video {hashtag|\#|1} \# alone`,
		"https://youtu.be/a_b-c":              `https://youtu.be/a\_b-c`,
	} {
		if got := littleText(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestLinkedInConnectKeepsOneAccountPerPerson(t *testing.T) {
	f := newFakeLinkedIn(t)
	acc, _ := newService(t)
	if _, err := acc.Create("Daniel"); err != nil {
		t.Fatal(err)
	}
	plats := newPlatformService(acc.store, acc)
	if _, err := plats.SetKeys("linkedin", "client", "secret"); err != nil {
		t.Fatal(err)
	}
	oldPort, oldOpen := linkedinPort, openBrowser
	linkedinPort = 0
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
	t.Cleanup(func() { linkedinPort, openBrowser = oldPort, oldOpen })
	var first *Account
	for range 2 {
		a, err := plats.Connect(context.Background(), "linkedin")
		if err != nil {
			t.Fatal(err)
		}
		if first == nil {
			first = a
		} else if a.ID != first.ID {
			t.Fatal("reconnecting added a second account")
		}
	}
	all, _ := plats.Accounts()
	if len(all) != 1 || all[0].ExternalID != "p1" || all[0].Name != "Dan Li" || all[0].Status != AccountOK {
		t.Fatalf("accounts %+v", all)
	}
	if exp := all[0].ExpiresAt; exp == nil || time.Until(*exp) < 59*24*time.Hour || time.Until(*exp) > 61*24*time.Hour {
		t.Fatalf("expires %v", exp)
	}
	q, _ := url.Parse(authURL.Load().(string))
	if q.Host != "www.linkedin.com" || q.Query().Get("scope") != "openid profile w_member_social" || q.Query().Get("code_challenge") != "" ||
		!strings.HasPrefix(q.Query().Get("redirect_uri"), "http://127.0.0.1:") || !strings.HasSuffix(q.Query().Get("redirect_uri"), "/linkedin/callback") {
		t.Fatalf("authorize %s", q)
	}
	if f.form.Get("client_secret") != "secret" || f.form.Get("code") != "c1" || f.form.Get("redirect_uri") != q.Query().Get("redirect_uri") {
		t.Fatalf("token request %v", f.form)
	}
	if tok, err := plats.access(context.Background(), first.ID); err != nil || tok != "li-token" {
		t.Fatalf("access %q %v", tok, err)
	}
	past := time.Now().Add(-time.Minute)
	a := all[0]
	a.ExpiresAt = &past
	acc.store.Put("account/"+a.ID, a)
	plats.forgetToken(a.ID)
	if _, err := plats.access(context.Background(), a.ID); err == nil || !strings.Contains(err.Error(), "LinkedIn needs to be reconnected") {
		t.Fatalf("expired login: %v", err)
	}
}

func TestLinkedInLoginPortBusy(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	old := linkedinPort
	linkedinPort = ln.Addr().(*net.TCPAddr).Port
	defer func() { linkedinPort = old }()
	_, err = linkedin{}.Login(context.Background(), Keys{ClientID: "c", Secret: "s"})
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("port %d, which another app is using", linkedinPort)) {
		t.Fatal(err)
	}
}

func TestLinkedInLinkPostWithThumbnail(t *testing.T) {
	f := newFakeLinkedIn(t)
	pic := []byte("\xff\xd8\xff\xe0 a jpeg")
	thumbs := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			w.Write(pic)
		case "/page":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte("<html>"))
		case "/big.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			w.Write(make([]byte, maxThumbnail+10))
		case "/away":
			http.Redirect(w, r, "http://insecure.example/x.jpg", http.StatusFound)
		}
	}))
	defer thumbs.Close()
	old := thumbClient.Transport
	thumbClient.Transport = thumbs.Client().Transport
	defer func() { thumbClient.Transport = old }()
	for _, tc := range []struct{ thumb, note string }{
		{thumbs.URL + "/ok.jpg", ""},
		{thumbs.URL + "/page", "not a JPEG, PNG or GIF"},
		{thumbs.URL + "/big.jpg", "over 5 MB"},
		{thumbs.URL + "/away", "could not be downloaded"},
		{strings.Replace(thumbs.URL, "https", "http", 1) + "/ok.jpg", "https"},
		{"", "has none"},
	} {
		j := linkedinJob()
		j.Description = "New video: My (best) take https://youtu.be/abc"
		j.Link = &Link{URL: "https://youtu.be/abc", Title: "My take", Description: "About it", Thumbnail: tc.thumb}
		res, err := linkedin{}.Publish(context.Background(), j)
		if err != nil {
			t.Fatal(err)
		}
		if tc.note == "" && res.Note != "" || !strings.Contains(res.Note, tc.note) {
			t.Errorf("%s: note %q", tc.thumb, res.Note)
		}
		body := f.sent()[len(f.sent())-1]
		article := body["content"].(map[string]any)["article"].(map[string]any)
		if article["source"] != "https://youtu.be/abc" || article["title"] != "My take" || article["description"] != "About it" {
			t.Fatalf("article %v", article)
		}
		if (tc.note == "") != (article["thumbnail"] != nil) {
			t.Errorf("%s: thumbnail %v", tc.thumb, article["thumbnail"])
		}
	}
	if len(f.images) != 1 || string(f.images[0]) != string(pic) {
		t.Fatalf("uploaded %d pictures", len(f.images))
	}
	body := f.sent()[0]
	if body["author"] != "urn:li:person:p1" || body["commentary"] != `New video: My \(best\) take https://youtu.be/abc` ||
		body["visibility"] != "PUBLIC" || body["lifecycleState"] != "PUBLISHED" || body["isReshareDisabledByAuthor"] != false {
		t.Fatalf("post %v", body)
	}
	if d := body["distribution"].(map[string]any); d["feedDistribution"] != "MAIN_FEED" {
		t.Fatalf("distribution %v", d)
	}
}

func TestLinkedInAnswers(t *testing.T) {
	f := newFakeLinkedIn(t)
	for _, tc := range []struct {
		status int
		want   string
	}{
		{401, "Reconnect LinkedIn"},
		{403, "Share on LinkedIn"},
		{422, "could not process"},
		{426, "no longer accepts the API version " + linkedinVersion},
		{429, "asked to wait 2m0s"},
		{500, "may have been posted"},
	} {
		f.answer(func(int) (int, http.Header) { return tc.status, http.Header{"Retry-After": {"120"}} })
		j := linkedinJob()
		j.Link = &Link{URL: "https://youtu.be/abc", Title: "T"}
		_, err := linkedin{}.Publish(context.Background(), j)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%d: %v", tc.status, err)
		}
		var rl *web.RateLimitError
		if tc.status == 429 && !errors.As(err, &rl) {
			t.Error("429 is not a rate limit")
		}
		if tc.status == 500 && !errors.Is(err, errMaybePosted) {
			t.Error("a failure after sending is not marked as maybe posted")
		}
	}
}

func TestLinkedInVideoUploadsPartsInParallel(t *testing.T) {
	f := newFakeLinkedIn(t)
	size := 4*(4<<20) + 12345
	video := make([]byte, size)
	for i := range video {
		video[i] = byte(i * 13)
	}
	path := writeTemp(t, "v.mp4", video)
	thumb := writeTemp(t, "t.png", []byte("\x89PNG\r\n\x1a\nthumb"))
	f.partFail[2] = 2
	j := linkedinJob()
	j.Title, j.Description = "My video", "Look #go"
	j.Media = []Media{{Path: path, Kind: "video", Type: "video/mp4", Size: int64(size)}}
	j.Options = map[string]any{"visibility": "CONNECTIONS", "isReshareDisabledByAuthor": true, "thumbnail": thumb}
	var mu sync.Mutex
	var last int64
	j.Progress = func(sent, total int64) {
		mu.Lock()
		defer mu.Unlock()
		if sent < last || total != int64(size) {
			t.Errorf("progress went from %d to %d of %d", last, sent, total)
		}
		last = sent
	}
	res, err := linkedin{}.Publish(context.Background(), j)
	if err != nil {
		t.Fatal(err)
	}
	if res.URL != "https://www.linkedin.com/feed/update/urn:li:share:1/" || res.ExternalID != "urn:li:share:1" || last != int64(size) {
		t.Fatalf("result %+v, progress %d", res, last)
	}
	var got []byte
	for i := range 5 {
		got = append(got, f.parts[i]...)
	}
	if string(got) != string(video) {
		t.Fatal("the parts do not make the video")
	}
	if fmt.Sprint(f.finalIDs) != "[etag-0 etag-1 etag-2 etag-3 etag-4]" {
		t.Fatalf("finalized with %v", f.finalIDs)
	}
	if f.maxPar.Load() < 2 || f.maxPar.Load() > 4 {
		t.Fatalf("%d parts at once", f.maxPar.Load())
	}
	if string(f.thumb) != "\x89PNG\r\n\x1a\nthumb" || f.checks != 3 {
		t.Fatalf("thumbnail %q, %d status checks", f.thumb, f.checks)
	}
	body := f.sent()[0]
	media := body["content"].(map[string]any)["media"].(map[string]any)
	if media["id"] != "urn:li:video:V1" || media["title"] != "My video" || body["visibility"] != "CONNECTIONS" ||
		body["isReshareDisabledByAuthor"] != true || body["commentary"] != "Look {hashtag|\\#|go}" {
		t.Fatalf("post %v", body)
	}
}

func TestLinkedInPictures(t *testing.T) {
	f := newFakeLinkedIn(t)
	a := writeTemp(t, "a.png", []byte("\x89PNG\r\n\x1a\na"))
	b := writeTemp(t, "b.png", []byte("\x89PNG\r\n\x1a\nb"))
	for _, paths := range [][]string{{a}, {a, b}} {
		j := linkedinJob()
		for _, p := range paths {
			j.Media = append(j.Media, Media{Path: p, Kind: "image", Type: "image/png", Size: 9})
		}
		if _, err := (linkedin{}).Publish(context.Background(), j); err != nil {
			t.Fatal(err)
		}
	}
	posts := f.sent()
	one := posts[0]["content"].(map[string]any)["media"].(map[string]any)
	many := posts[1]["content"].(map[string]any)["multiImage"].(map[string]any)["images"].([]any)
	if one["id"] != "urn:li:image:I1" || len(many) != 2 || len(f.images) != 3 || string(f.images[2]) != "\x89PNG\r\n\x1a\nb" {
		t.Fatalf("one %v, many %v", one, many)
	}
}

// linkedinWorld runs the engine with the real YouTube and LinkedIn code against fake servers of both.
type linkedinWorld struct {
	*harness
	li       *fakeLinkedIn
	ytFail   atomic.Bool
	ytPublic atomic.Bool
	thumbs   *httptest.Server
}

func newLinkedInWorld(t *testing.T) *linkedinWorld {
	h := newHarness(t)
	w := &linkedinWorld{harness: h, li: newFakeLinkedIn(t)}
	w.ytPublic.Store(true)
	w.thumbs = httptest.NewTLSServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "image/jpeg")
		rw.Write([]byte("\xff\xd8\xff maxres"))
	}))
	t.Cleanup(w.thumbs.Close)
	oldTransport := thumbClient.Transport
	thumbClient.Transport = w.thumbs.Client().Transport
	t.Cleanup(func() { thumbClient.Transport = oldTransport })
	yt := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/token":
			rw.Write([]byte(`{"access_token":"access","expires_in":3600}`))
		case r.Header.Get("Authorization") != "Bearer access":
			http.Error(rw, "no", http.StatusUnauthorized)
		case r.Method == http.MethodPost && r.URL.Path == "/upload/videos":
			if w.ytFail.Load() {
				http.Error(rw, `{"error":{"code":400,"errors":[{"reason":"invalidTitle"}]}}`, http.StatusBadRequest)
				return
			}
			rw.Header().Set("Location", "http://"+r.Host+"/session")
		case r.Method == http.MethodPut && r.URL.Path == "/session":
			io.Copy(io.Discard, r.Body)
			rw.Write([]byte(`{"id":"vid_1","status":{"privacyStatus":"public"}}`))
		case r.URL.Path == "/api/videos" && r.URL.Query().Get("part") == "status":
			rw.Write([]byte(`{"items":[{"status":{"uploadStatus":"processed"}}]}`))
		case r.URL.Path == "/api/videos":
			privacy := "private"
			if w.ytPublic.Load() {
				privacy = "public"
			}
			fmt.Fprintf(rw, `{"items":[{"snippet":{"thumbnails":{"default":{"url":"%[1]s/d.jpg"},"maxres":{"url":"%[1]s/maxres.jpg"}}},
				"status":{"privacyStatus":"%[2]s","uploadStatus":"processed"},"processingDetails":{"processingStatus":"succeeded"}}]}`, w.thumbs.URL, privacy)
		default:
			t.Errorf("unexpected YouTube call %s %s", r.Method, r.URL)
		}
	}))
	t.Cleanup(yt.Close)
	oldUpload, oldAPI, oldToken := youtubeUpload, youtubeAPI, googleTokenURL
	youtubeUpload, youtubeAPI, googleTokenURL = yt.URL+"/upload", yt.URL+"/api", yt.URL+"/token"
	t.Cleanup(func() { youtubeUpload, youtubeAPI, googleTokenURL = oldUpload, oldAPI, oldToken })
	registered = append(registered, linkedin{})
	h.addAccount("youtube", "a-yt")
	h.addAccount("linkedin", "a-li")
	secret.Save(platformService, tokenName(h.person, "a-li"), "li-token")
	w.setLinkedInExpiry(time.Now().Add(60 * 24 * time.Hour))
	return w
}

func (w *linkedinWorld) setLinkedInExpiry(at time.Time) {
	var a Account
	w.store.Get("account/a-li", &a)
	a.ExpiresAt = &at
	w.store.Put("account/a-li", a)
	w.plats.forgetToken("a-li")
}

func (w *linkedinWorld) post(at *time.Time) Post {
	return w.publish(NewPost{Media: []string{w.media}, Title: "New video", Description: "About it", Tags: []string{"go"}, ScheduleAt: at,
		Targets: []Target{{ID: "yt", AccountID: "a-yt"}, {ID: "li", AccountID: "a-li", After: "yt", Text: "Out now: {title} {link}"}}})
}

func TestLinkedInFollowsAYouTubeVideo(t *testing.T) {
	w := newLinkedInWorld(t)
	p := w.post(nil)
	p = w.waitFor(p.ID, "the LinkedIn post", func(p Post) bool { return status(p, "li") == StatusPublished })
	sent := w.li.sent()
	if len(sent) != 1 {
		t.Fatalf("%d LinkedIn posts", len(sent))
	}
	body := sent[0]
	if body["commentary"] != "Out now: New video https://youtu.be/vid\\_1\n\n{hashtag|\\#|go}" || body["author"] != "urn:li:person:p1" {
		t.Fatalf("commentary %q", body["commentary"])
	}
	article := body["content"].(map[string]any)["article"].(map[string]any)
	if article["source"] != "https://youtu.be/vid_1" || article["title"] != "New video" || article["description"] != "About it" || article["thumbnail"] != "urn:li:image:I1" {
		t.Fatalf("article %v", article)
	}
	if len(w.li.images) != 1 || string(w.li.images[0]) != "\xff\xd8\xff maxres" {
		t.Fatal("the link card did not get the video's best thumbnail")
	}
	li := p.target("li")
	if li.URL != "https://www.linkedin.com/feed/update/urn:li:share:1/" || li.ExternalID != "urn:li:share:1" || li.Note != "" {
		t.Fatalf("target %+v", li)
	}
}

func TestLinkedInFollowsAScheduledYouTubeVideo(t *testing.T) {
	w := newLinkedInWorld(t)
	at := start.Add(time.Hour)
	w.ytPublic.Store(false)
	p := w.post(&at)
	w.waitFor(p.ID, "the upload", func(p Post) bool { return status(p, "yt") == StatusScheduled })
	w.posts.tick()
	if len(w.li.sent()) != 0 {
		t.Fatal("posted on LinkedIn before the video was public")
	}
	w.clock.Add(time.Hour)
	p = w.waitFor(p.ID, "a check", func(p Post) bool { return p.target("li").NextRun != nil })
	if len(w.li.sent()) != 0 {
		t.Fatal("posted on LinkedIn while YouTube still had it private")
	}
	w.ytPublic.Store(true)
	w.clock.Add(3 * time.Minute)
	w.waitFor(p.ID, "the LinkedIn post", func(p Post) bool { return status(p, "li") == StatusPublished })
}

func TestLinkedInFollowUpOfAFailedVideo(t *testing.T) {
	w := newLinkedInWorld(t)
	w.ytFail.Store(true)
	p := w.post(nil)
	p = w.waitFor(p.ID, "blocked", func(p Post) bool { return status(p, "li") == StatusBlocked })
	if status(p, "yt") != StatusFailed || len(w.li.sent()) != 0 {
		t.Fatalf("yt %s, %d LinkedIn posts", status(p, "yt"), len(w.li.sent()))
	}
}

func TestLinkedInLoginEndedBeforeTheFollowUp(t *testing.T) {
	w := newLinkedInWorld(t)
	at := start.Add(time.Hour)
	p := w.post(&at)
	w.waitFor(p.ID, "the upload", func(p Post) bool { return status(p, "yt") == StatusScheduled })
	w.setLinkedInExpiry(time.Now().Add(-time.Minute))
	w.clock.Add(time.Hour)
	p = w.waitFor(p.ID, "the failure", func(p Post) bool { return status(p, "li") == StatusFailed })
	if note := p.target("li").Note; !strings.Contains(note, "LinkedIn needs to be reconnected") {
		t.Fatalf("note %q", note)
	}
	if len(w.li.sent()) != 0 {
		t.Fatal("posted with an expired login")
	}
}

func TestLinkedInRateLimitTriesAgainLater(t *testing.T) {
	w := newLinkedInWorld(t)
	w.li.answer(func(n int) (int, http.Header) {
		if n == 1 {
			return http.StatusTooManyRequests, http.Header{"Retry-After": {"120"}}
		}
		return http.StatusCreated, nil
	})
	p := w.post(nil)
	p = w.waitFor(p.ID, "the wait", func(p Post) bool {
		return status(p, "li") == StatusScheduled && p.target("li").Tries == 0 && len(w.li.sent()) == 1
	})
	if next := p.target("li").NextRun; next == nil || !next.Equal(w.clock.Now().Add(2*time.Minute)) {
		t.Fatalf("next run %v", next)
	}
	w.clock.Add(2 * time.Minute)
	w.waitFor(p.ID, "the LinkedIn post", func(p Post) bool { return status(p, "li") == StatusPublished })
	if len(w.li.sent()) != 2 {
		t.Fatalf("%d tries", len(w.li.sent()))
	}
}

func TestLinkedInFollowUpIsNeverRetriedWhenItMayHaveBeenPosted(t *testing.T) {
	w := newLinkedInWorld(t)
	w.li.answer(func(int) (int, http.Header) { return http.StatusBadGateway, nil })
	p := w.post(nil)
	p = w.waitFor(p.ID, "the failure", func(p Post) bool { return status(p, "li") == StatusFailed })
	if p.target("li").Note != "It may have been posted. Check the account." {
		t.Fatalf("note %q", p.target("li").Note)
	}
	for range 5 {
		w.clock.Add(time.Hour)
		w.posts.tick()
		time.Sleep(5 * time.Millisecond)
	}
	if len(w.li.sent()) != 1 || status(w.harness.post(p.ID), "li") != StatusFailed {
		t.Fatal("Myna tried again on its own")
	}
}

func TestLinkedInLinkCardWithoutPicture(t *testing.T) {
	w := newLinkedInWorld(t)
	w.thumbs.Config.Handler = http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) { http.NotFound(rw, r) })
	p := w.post(nil)
	p = w.waitFor(p.ID, "the LinkedIn post", func(p Post) bool { return status(p, "li") == StatusPublished })
	li := p.target("li")
	if !strings.Contains(li.Note, "The link card has no picture") ||
		!slices.ContainsFunc(li.History, func(e Event) bool { return strings.Contains(e.Text, "The link card has no picture") }) {
		t.Fatalf("note %q, history %v", li.Note, li.History)
	}
	if _, ok := w.li.sent()[0]["content"].(map[string]any)["article"].(map[string]any)["thumbnail"]; ok {
		t.Fatal("a thumbnail was set")
	}
}
