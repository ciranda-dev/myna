// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ciranda-dev/myna/internal/web"
)

func blueskyJWT(scope string, exp time.Time) string {
	payload, _ := json.Marshal(map[string]any{"scope": scope, "exp": exp.Unix(), "sub": "did:plc:dan"})
	return "eyJhbGciOiJFUzI1NksifQ." + base64.RawURLEncoding.EncodeToString(payload) + ".c2ln"
}

// fakeBluesky answers as the entryway, the account's server, the public app view, the PLC directory and the video
// service, all on one address.
type fakeBluesky struct {
	t        *testing.T
	srv      *httptest.Server
	mu       sync.Mutex
	paths    []string
	records  []map[string]any
	blobs    [][]byte
	video    []byte
	deleted  []map[string]any
	auth     []string
	scope    string
	refresh  int
	sessions int
	logouts  int
	polls    int
	job      string
	canVideo bool
	gone     map[string]bool
	limited  bool
}

func newFakeBluesky(t *testing.T) *fakeBluesky {
	f := &fakeBluesky{t: t, scope: "com.atproto.appPass", canVideo: true, gone: map[string]bool{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	old := []string{blueskyService, blueskyPublic, blueskyPLC, blueskyVideo}
	oldPoll := blueskyPoll
	blueskyService, blueskyPublic, blueskyPLC, blueskyVideo = f.srv.URL, f.srv.URL, f.srv.URL+"/plc", f.srv.URL
	blueskyPoll = time.Millisecond
	t.Cleanup(func() {
		blueskyService, blueskyPublic, blueskyPLC, blueskyVideo = old[0], old[1], old[2], old[3]
		blueskyPoll = oldPoll
	})
	return f
}

func (f *fakeBluesky) access() string {
	return strings.Join([]string{f.srv.URL, "did:plc:dan", "dan.bsky.social", "acc"}, " ")
}

func (f *fakeBluesky) doc() map[string]any {
	return map[string]any{"id": "did:plc:dan", "service": []any{map[string]any{"id": "#atproto_pds", "type": "AtprotoPersonalDataServer", "serviceEndpoint": f.srv.URL}}}
}

func (f *fakeBluesky) session(w http.ResponseWriter, refresh string) {
	json.NewEncoder(w).Encode(map[string]any{"accessJwt": blueskyJWT(f.scope, time.Now().Add(2*time.Hour)), "refreshJwt": refresh,
		"handle": "dan.bsky.social", "did": "did:plc:dan", "didDoc": f.doc()})
}

func xrpcError(w http.ResponseWriter, status int, name, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	fmt.Fprintf(w, `{"error":%q,"message":%q}`, name, msg)
}

func (f *fakeBluesky) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	method := strings.TrimPrefix(r.URL.Path, "/xrpc/")
	f.paths = append(f.paths, method)
	q := r.URL.Query()
	bearer := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if f.limited {
		w.Header().Set("RateLimit-Reset", fmt.Sprint(time.Now().Add(90*time.Second).Unix()))
		xrpcError(w, http.StatusTooManyRequests, "RateLimitExceeded", "Rate Limit Exceeded")
		return
	}
	switch method {
	case "com.atproto.server.createSession":
		var in struct{ Identifier, Password string }
		json.NewDecoder(r.Body).Decode(&in)
		if in.Password != "abcd-efgh-ijkl-mnop" {
			xrpcError(w, http.StatusUnauthorized, "AuthenticationRequired", "Invalid identifier or password")
			return
		}
		f.sessions++
		f.session(w, fmt.Sprintf("ref%d", f.sessions))
	case "com.atproto.server.refreshSession":
		if bearer == "expired" {
			xrpcError(w, http.StatusBadRequest, "ExpiredToken", "Token has expired")
			return
		}
		f.refresh++
		f.session(w, fmt.Sprintf("ref-new%d", f.refresh))
	case "com.atproto.server.deleteSession":
		f.logouts++
	case "com.atproto.identity.resolveHandle":
		if q.Get("handle") != "dan.example.com" && q.Get("handle") != "ana.example.com" {
			xrpcError(w, http.StatusBadRequest, "InvalidRequest", "Unable to resolve handle")
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"did": "did:plc:" + strings.Split(q.Get("handle"), ".")[0]})
	case "/plc/did:plc:dan":
		json.NewEncoder(w).Encode(f.doc())
	case "app.bsky.actor.getProfile":
		if bearer == "" || q.Get("actor") != "did:plc:dan" {
			f.t.Errorf("getProfile %q %q", bearer, q.Get("actor"))
		}
		w.Write([]byte(`{"did":"did:plc:dan","handle":"dan.bsky.social","displayName":"Dan Sky","avatar":"https://cdn.bsky.app/img/avatar/plain/did:plc:dan/x@jpeg"}`))
	case "com.atproto.repo.uploadBlob":
		b, _ := io.ReadAll(r.Body)
		f.blobs = append(f.blobs, b)
		fmt.Fprintf(w, `{"blob":{"$type":"blob","ref":{"$link":"img%d"},"mimeType":%q,"size":%d}}`, len(f.blobs), r.Header.Get("Content-Type"), len(b))
	case "com.atproto.repo.createRecord":
		var in map[string]any
		json.NewDecoder(r.Body).Decode(&in)
		f.records = append(f.records, in)
		fmt.Fprintf(w, `{"uri":"at://did:plc:dan/app.bsky.feed.post/3lpost%d","cid":"c"}`, len(f.records))
	case "com.atproto.repo.deleteRecord":
		var in map[string]any
		json.NewDecoder(r.Body).Decode(&in)
		f.deleted = append(f.deleted, in)
	case "com.atproto.repo.getRecord":
		uri := "at://" + q.Get("repo") + "/" + q.Get("collection") + "/" + q.Get("rkey")
		if f.gone[uri] {
			xrpcError(w, http.StatusBadRequest, "RecordNotFound", "Could not locate record: "+uri)
			return
		}
		fmt.Fprintf(w, `{"uri":%q,"value":{}}`, uri)
	case "app.bsky.feed.getPosts":
		posts := []map[string]any{}
		for _, u := range q["uris"] {
			if !f.gone[u] && !strings.HasSuffix(u, "hidden") {
				posts = append(posts, map[string]any{"uri": u, "embed": map[string]any{"$type": "app.bsky.embed.images#view",
					"images": []any{map[string]any{"thumb": "https://cdn.bsky.app/t.jpg", "fullsize": "https://cdn.bsky.app/f.jpg"}}}})
			}
		}
		if len(q["uris"]) > 25 {
			f.t.Errorf("getPosts with %d uris", len(q["uris"]))
		}
		json.NewEncoder(w).Encode(map[string]any{"posts": posts})
	case "com.atproto.server.getServiceAuth":
		f.auth = append(f.auth, q.Get("aud")+" "+q.Get("lxm"))
		fmt.Fprintf(w, `{"token":"svc-%s"}`, q.Get("lxm"))
	case "app.bsky.video.getUploadLimits":
		if bearer != "svc-app.bsky.video.getUploadLimits" {
			f.t.Errorf("upload limits with %q", bearer)
		}
		fmt.Fprintf(w, `{"canUpload":%v,"message":"User has not verified email"}`, f.canVideo)
	case "app.bsky.video.uploadVideo":
		if bearer != "svc-com.atproto.repo.uploadBlob" || q.Get("did") != "did:plc:dan" || r.Header.Get("Content-Type") != "video/mp4" {
			f.t.Errorf("uploadVideo %q %q %q", bearer, q.Get("did"), r.Header.Get("Content-Type"))
		}
		f.video, _ = io.ReadAll(r.Body)
		w.Write([]byte(`{"jobId":"job1","did":"did:plc:dan","state":"JOB_STATE_CREATED"}`))
	case "app.bsky.video.getJobStatus":
		f.polls++
		switch {
		case f.job == "fail":
			w.Write([]byte(`{"jobStatus":{"jobId":"job1","did":"did:plc:dan","state":"JOB_STATE_FAILED","failureCode":"validation_failure","error":"bad"}}`))
		case f.polls < 3:
			w.Write([]byte(`{"jobStatus":{"jobId":"job1","did":"did:plc:dan","state":"JOB_STATE_ENCODING","progress":40}}`))
		default:
			w.Write([]byte(`{"jobStatus":{"jobId":"job1","did":"did:plc:dan","state":"JOB_STATE_COMPLETED","blob":{"$type":"blob","ref":{"$link":"vid"},"mimeType":"video/mp4","size":9}}}`))
		}
	default:
		http.NotFound(w, r)
	}
}

func blueskyTestJob(f *fakeBluesky) Job {
	return Job{
		Access:      func(context.Context) (string, error) { return f.access(), nil },
		Options:     map[string]any{},
		Progress:    func(int64, int64) {},
		Processing:  func() {},
		SaveSession: func(*Session) {},
	}
}

func TestBlueskySignIn(t *testing.T) {
	f := newFakeBluesky(t)
	_, ps, kc, person := platformsFor(t)
	infos, err := ps.Platforms()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range infos {
		if p.ID == "bluesky" && (!p.HasKeys || len(p.Keys) != 0 || len(p.SignIn) != 2) {
			t.Fatalf("bluesky needs no keys: %+v", p)
		}
	}
	a, err := ps.SignIn(context.Background(), "bluesky", " @dan ", "abcd-efgh-ijkl-mnop")
	if err != nil {
		t.Fatal(err)
	}
	if a.Name != "Dan Sky" || a.ExternalID != "did:plc:dan" || !strings.HasPrefix(a.Photo, "https://cdn.bsky.app/") || a.Status != AccountOK {
		t.Fatalf("account %+v", a)
	}
	stored, _, err := ps.store.secret(tokenName(person, a.ID))
	if err != nil || stored != f.srv.URL+" ref1" {
		t.Fatalf("kept %q, %v", stored, err)
	}
	for _, v := range kc.items {
		if strings.Contains(v, "abcd-efgh") {
			t.Fatal("the app password was kept")
		}
	}
	again, err := ps.SignIn(context.Background(), "bluesky", "dan.bsky.social", "abcd-efgh-ijkl-mnop")
	if err != nil || again.ID != a.ID {
		t.Fatalf("signing in again made another account: %v %v", again, err)
	}

	access, err := ps.access(context.Background(), a.ID)
	if err != nil || !strings.HasPrefix(access, f.srv.URL+" did:plc:dan dan.bsky.social ") {
		t.Fatalf("access %q, %v", access, err)
	}

	_, err = ps.SignIn(context.Background(), "bluesky", "dan.bsky.social", "wrong")
	if err == nil || !strings.Contains(err.Error(), "Use an app password, not your account password") {
		t.Fatalf("wrong password: %v", err)
	}
	f.scope = "com.atproto.access"
	logouts := f.logouts
	_, err = ps.SignIn(context.Background(), "bluesky", "dan.bsky.social", "abcd-efgh-ijkl-mnop")
	if err == nil || !strings.Contains(err.Error(), "Settings, Privacy and security, App passwords") || f.logouts != logouts+1 {
		t.Fatalf("account password: %v", err)
	}
	f.scope = "com.atproto.appPass"
	if _, err := ps.SignIn(context.Background(), "bluesky", "nobody.example.com", "abcd-efgh-ijkl-mnop"); err == nil || !strings.Contains(err.Error(), "no account with the handle nobody.example.com") {
		t.Fatalf("unknown handle: %v", err)
	}
	f.paths = nil
	if _, err := ps.SignIn(context.Background(), "bluesky", "dan.example.com", "abcd-efgh-ijkl-mnop"); err != nil {
		t.Fatal(err)
	}
	if strings.Join(f.paths[:3], " ") != "com.atproto.identity.resolveHandle /plc/did:plc:dan com.atproto.server.createSession" {
		t.Fatalf("a custom handle is resolved to its server first: %v", f.paths)
	}

	if _, err := ps.Disconnect(context.Background(), a.ID); err != nil || f.logouts != logouts+2 {
		t.Fatalf("disconnect ends the session: %v", err)
	}
}

func TestBlueskyRefresh(t *testing.T) {
	f := newFakeBluesky(t)
	tok, err := bluesky{}.Refresh(context.Background(), Keys{}, f.srv.URL+" ref1")
	if err != nil {
		t.Fatal(err)
	}
	if tok.Refresh != f.srv.URL+" ref-new1" || tok.ExpiresIn < 7000 || tok.ExpiresIn > 7200 || len(strings.Fields(tok.Access)) != 4 {
		t.Fatalf("token %+v", tok)
	}
	_, err = bluesky{}.Refresh(context.Background(), Keys{}, f.srv.URL+" expired")
	if !rejected(err) || !strings.Contains(err.Error(), "Reconnect") {
		t.Fatalf("an expired session asks to reconnect: %v", err)
	}
}

func TestBlueskyText(t *testing.T) {
	f := newFakeBluesky(t)
	j := blueskyTestJob(f)
	j.Description = "Olá 🌍 mundo! Veja https://example.com/a?b=1. (https://x.dev/y) com @ana.example.com e @ghost.example.com\n\n#café #2024 #ok"
	j.Language = "pt-BR"
	j.Options = map[string]any{"label": "nudity"}
	res, err := bluesky{}.Publish(context.Background(), j)
	if err != nil {
		t.Fatal(err)
	}
	if res.URL != "https://bsky.app/profile/dan.bsky.social/post/3lpost1" || res.ExternalID != "at://did:plc:dan/app.bsky.feed.post/3lpost1" {
		t.Fatalf("result %+v", res)
	}
	in := f.records[0]
	if in["repo"] != "did:plc:dan" || in["collection"] != "app.bsky.feed.post" {
		t.Fatalf("record %v", in)
	}
	rec := in["record"].(map[string]any)
	text := rec["text"].(string)
	if rec["langs"].([]any)[0] != "pt-BR" || !strings.Contains(fmt.Sprint(rec["labels"]), "nudity") {
		t.Fatalf("langs and labels %v %v", rec["langs"], rec["labels"])
	}
	var got []string
	for _, x := range rec["facets"].([]any) {
		fc := x.(map[string]any)
		idx := fc["index"].(map[string]any)
		start, end := int(idx["byteStart"].(float64)), int(idx["byteEnd"].(float64))
		feat := fc["features"].([]any)[0].(map[string]any)
		got = append(got, text[start:end]+"="+fmt.Sprintf("%v %v %v", feat["uri"], feat["tag"], feat["did"]))
	}
	want := []string{
		"https://example.com/a?b=1=https://example.com/a?b=1 <nil> <nil>",
		"https://x.dev/y=https://x.dev/y <nil> <nil>",
		"#café=<nil> café <nil>",
		"#ok=<nil> ok <nil>",
		"@ana.example.com=<nil> <nil> did:plc:ana",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("facets\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	j.Description = strings.Repeat("é", 301)
	if _, err := (bluesky{}).Publish(context.Background(), j); err == nil || !strings.Contains(err.Error(), "301 characters and Bluesky takes 300") {
		t.Fatalf("too long: %v", err)
	}
	j.Description = strings.Repeat("👩‍👩‍👧", 300)
	if _, err := (bluesky{}).Publish(context.Background(), j); err == nil || !strings.Contains(err.Error(), "emoji") {
		t.Fatalf("over 3000 bytes: %v", err)
	}
}

func TestGraphemes(t *testing.T) {
	for s, n := range map[string]int{
		"":             0,
		"abc":          3,
		"café":         4,
		"cafe\xcc\x81": 4,
		"👍🏽":           1,
		"👩‍👩‍👧":        1,
		"🇧🇷🇯🇵":         2,
		"🏴" + string([]rune{0xe0067, 0xe0062, 0xe0073, 0xe0063, 0xe0074, 0xe007f}): 1,
		"a\r\nb": 3,
		"1️⃣":    1,
		"ไทย":    3,
	} {
		if got := graphemes(s); got != n {
			t.Errorf("graphemes(%q) = %d, want %d", s, got, n)
		}
	}
}

func noisyPNG(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = byte(rand.IntN(256))
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	return b.Bytes()
}

func TestBlueskyPictures(t *testing.T) {
	f := newFakeBluesky(t)
	small := []byte("\xff\xd8\xff\xe0 a jpeg")
	big := noisyPNG(1200, 1000)
	if len(big) <= blueskyMaxImage {
		t.Fatalf("the test picture is only %d bytes", len(big))
	}
	j := blueskyTestJob(f)
	j.Description = "Two"
	j.Options = map[string]any{"alt": "A red door\nThe sea"}
	j.Media = []Media{
		{Path: writeTemp(t, "a.jpg", small), Name: "a.jpg", Kind: "image", Type: "image/jpeg", Size: int64(len(small)), Width: 800, Height: 600},
		{Path: writeTemp(t, "b.png", big), Name: "b.png", Kind: "image", Type: "image/png", Size: int64(len(big)), Width: 1200, Height: 1000},
	}
	if _, err := (bluesky{}).Publish(context.Background(), j); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(f.blobs[0], small) || len(f.blobs[1]) > blueskyMaxImage || !bytes.HasPrefix(f.blobs[1], []byte{0xff, 0xd8}) {
		t.Fatalf("blobs %d and %d bytes", len(f.blobs[0]), len(f.blobs[1]))
	}
	embed := f.records[0]["record"].(map[string]any)["embed"].(map[string]any)
	images := embed["images"].([]any)
	first, second := images[0].(map[string]any), images[1].(map[string]any)
	if embed["$type"] != "app.bsky.embed.images" || first["alt"] != "A red door" || second["alt"] != "The sea" ||
		fmt.Sprint(first["aspectRatio"]) != "map[height:600 width:800]" || second["image"].(map[string]any)["mimeType"] != "image/jpeg" {
		t.Fatalf("embed %v", embed)
	}

	j.Media = append(j.Media, j.Media[0], j.Media[0], j.Media[0])
	if _, err := (bluesky{}).Publish(context.Background(), j); err == nil || !strings.Contains(err.Error(), "up to 4 pictures and this one has 5") {
		t.Fatalf("five pictures: %v", err)
	}
}

func TestBlueskyVideo(t *testing.T) {
	f := newFakeBluesky(t)
	movie := []byte("\x00\x00\x00\x18ftypmp42 a video")
	j := blueskyTestJob(f)
	j.Description = "Watch"
	j.Options = map[string]any{"alt": "A short film"}
	j.Media = []Media{{Path: writeTemp(t, "v.mp4", movie), Name: "v.mp4", Kind: "video", Type: "video/mp4", Size: int64(len(movie)), Width: 1080, Height: 1920, Duration: 42}}
	var sent int64
	processing := false
	j.Progress = func(s, total int64) { sent = s }
	j.Processing = func() { processing = true }
	if _, err := (bluesky{}).Publish(context.Background(), j); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(f.video, movie) || sent != int64(len(movie)) || !processing || f.polls != 3 {
		t.Fatalf("video %q sent %d processing %v polls %d", f.video, sent, processing, f.polls)
	}
	if strings.Join(f.auth, ", ") != "did:web:video.bsky.app app.bsky.video.getUploadLimits, did:web:127.0.0.1 com.atproto.repo.uploadBlob" {
		t.Fatalf("service auth %v", f.auth)
	}
	embed := f.records[0]["record"].(map[string]any)["embed"].(map[string]any)
	if embed["$type"] != "app.bsky.embed.video" || embed["alt"] != "A short film" || embed["video"].(map[string]any)["ref"].(map[string]any)["$link"] != "vid" ||
		fmt.Sprint(embed["aspectRatio"]) != "map[height:1920 width:1080]" {
		t.Fatalf("embed %v", embed)
	}

	f.job = "fail"
	_, err := bluesky{}.Publish(context.Background(), j)
	if err == nil || !strings.Contains(err.Error(), "Use an MP4 video up to 10 minutes and 300 MB") {
		t.Fatalf("failed job: %v", err)
	}
	f.canVideo = false
	if _, err := (bluesky{}).Publish(context.Background(), j); err == nil || !strings.Contains(err.Error(), "email verified") {
		t.Fatalf("cannot upload: %v", err)
	}
	j.Media[0].Duration = 11*60 + 3
	if _, err := (bluesky{}).Publish(context.Background(), j); err == nil || !strings.Contains(err.Error(), "up to 10:00 and this one is 11:03") {
		t.Fatalf("too long: %v", err)
	}
	j.Media[0].Type = "video/quicktime"
	if _, err := (bluesky{}).Publish(context.Background(), j); err == nil || !strings.Contains(err.Error(), "MP4") {
		t.Fatalf("a MOV: %v", err)
	}
	if len(f.records) != 1 {
		t.Fatalf("%d posts made", len(f.records))
	}
}

func TestBlueskyFollowUpCard(t *testing.T) {
	f := newFakeBluesky(t)
	pic := []byte("\xff\xd8\xff\xe0 a thumbnail")
	thumbs := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		w.Write(pic)
	}))
	defer thumbs.Close()
	old := thumbClient.Transport
	thumbClient.Transport = thumbs.Client().Transport
	defer func() { thumbClient.Transport = old }()
	for _, thumb := range []string{thumbs.URL + "/maxres.jpg", ""} {
		j := blueskyTestJob(f)
		j.Description = "New video: My take https://youtu.be/abc"
		j.Link = &Link{URL: "https://youtu.be/abc", Title: "My take", Description: "About it", Thumbnail: thumb}
		res, err := bluesky{}.Publish(context.Background(), j)
		if err != nil {
			t.Fatal(err)
		}
		embed := f.records[len(f.records)-1]["record"].(map[string]any)["embed"].(map[string]any)
		card := embed["external"].(map[string]any)
		if embed["$type"] != "app.bsky.embed.external" || card["uri"] != "https://youtu.be/abc" || card["title"] != "My take" || card["description"] != "About it" {
			t.Fatalf("card %v", embed)
		}
		if thumb != "" && (card["thumb"] == nil || !bytes.Equal(f.blobs[0], pic) || res.Note != "") {
			t.Fatalf("thumb %v note %q", card["thumb"], res.Note)
		}
		if thumb == "" && (card["thumb"] != nil || !strings.Contains(res.Note, "has none")) {
			t.Fatalf("no thumb %v note %q", card["thumb"], res.Note)
		}
	}
}

func TestBlueskyCheckLiveDelete(t *testing.T) {
	f := newFakeBluesky(t)
	var ids []string
	for i := range 30 {
		ids = append(ids, fmt.Sprintf("at://did:plc:dan/app.bsky.feed.post/p%d", i))
	}
	ids = append(ids, "at://did:plc:dan/app.bsky.feed.post/hidden")
	f.gone[ids[3]], f.gone[ids[27]] = true, true
	got, err := bluesky{}.Check(context.Background(), f.access(), ids)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 30 || got[ids[3]].State != FoundRemoved || got[ids[27]].State != FoundRemoved || got[ids[0]].State != FoundPublic {
		t.Fatalf("found %v", got)
	}
	if _, ok := got[ids[30]]; ok {
		t.Fatal("a post the app view hides but that still exists is unknown, not removed")
	}

	live, thumb, err := bluesky{}.Live(context.Background(), f.access(), ids[0])
	if err != nil || !live || thumb != "https://cdn.bsky.app/f.jpg" {
		t.Fatalf("live %v %q %v", live, thumb, err)
	}
	if live, _, err := (bluesky{}).Live(context.Background(), f.access(), ids[3]); live || err == nil {
		t.Fatalf("a deleted post is not live: %v", err)
	}

	if err := (bluesky{}).Delete(context.Background(), f.access(), ids[5]); err != nil {
		t.Fatal(err)
	}
	if d := f.deleted[0]; d["repo"] != "did:plc:dan" || d["collection"] != "app.bsky.feed.post" || d["rkey"] != "p5" {
		t.Fatalf("deleted %v", d)
	}
}

func TestBlueskyRateLimit(t *testing.T) {
	f := newFakeBluesky(t)
	f.limited = true
	j := blueskyTestJob(f)
	j.Description = "Hi"
	_, err := bluesky{}.Publish(context.Background(), j)
	var rl *web.RateLimitError
	if !errors.As(err, &rl) || rl.Wait < 80*time.Second || rl.Wait > 90*time.Second {
		t.Fatalf("rate limit: %v", err)
	}
}
