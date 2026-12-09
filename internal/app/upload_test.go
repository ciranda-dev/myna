// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestTikTokChunks(t *testing.T) {
	const c = 32 << 20
	for _, tc := range []struct{ size, chunk, count int64 }{
		{1_000, 1_000, 1},
		{64_000_000, 64_000_000, 1},
		{64_000_001, c, 1},
		{99_000_000, c, 2},
		{1_000_000_000, c, 29},
		{4 << 30, c, 128},
	} {
		chunk, count := tiktokChunks(tc.size)
		if chunk != tc.chunk || count != tc.count {
			t.Errorf("size %d: %d x %d, want %d x %d", tc.size, chunk, count, tc.chunk, tc.count)
		}
		if last := tc.size - chunk*(count-1); last > 128_000_000 || count > 1 && (chunk < 5_000_000 || chunk > 64_000_000) {
			t.Errorf("size %d breaks the chunk rules", tc.size)
		}
	}
}

func TestNextOffset(t *testing.T) {
	for in, want := range map[string]int64{"": 0, "bytes=0-0": 1, "bytes=0-8388607": 8388608} {
		if got, err := nextOffset(in); err != nil || got != want {
			t.Errorf("%q: %d, %v", in, got, err)
		}
	}
	for _, in := range []string{"bytes=5-9", "bytes=0-x", "bytes=0--1"} {
		if _, err := nextOffset(in); err == nil {
			t.Errorf("%q was accepted", in)
		}
	}
}

// fakeYouTube takes a resumable upload in chunks and answers like YouTube.
type fakeYouTube struct {
	mu       sync.Mutex
	got      []byte
	meta     map[string]any
	query    url.Values
	sessions int
	paths    []string
}

func (f *fakeYouTube) serve(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.paths = append(f.paths, r.Method+" "+r.URL.Path)
		if r.Header.Get("Authorization") != "Bearer access" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/upload/videos":
			json.NewDecoder(r.Body).Decode(&f.meta)
			f.query = r.URL.Query()
			f.sessions++
			w.Header().Set("Location", "http://"+r.Host+"/session")
			return
		case r.Method == http.MethodGet && r.URL.Path == "/api/videos":
			w.Write([]byte(`{"items":[{"status":{"uploadStatus":"processed"}}]}`))
			return
		case r.Method == http.MethodPost && r.URL.Path == "/upload/thumbnails/set":
			http.Error(w, `{"error":{"code":403,"errors":[{"reason":"forbidden"}]}}`, http.StatusForbidden)
			return
		case r.Method == http.MethodPost && r.URL.Path == "/api/playlistItems":
			w.Write([]byte(`{}`))
			return
		}
		total, _ := strconv.Atoi(strings.Split(r.Header.Get("Content-Range"), "/")[1])
		if r.ContentLength > 0 {
			b, _ := io.ReadAll(r.Body)
			f.got = append(f.got, b...)
		}
		if len(f.got) < total {
			if len(f.got) > 0 {
				w.Header().Set("Range", fmt.Sprintf("bytes=0-%d", len(f.got)-1))
			}
			w.WriteHeader(308)
			return
		}
		w.Write([]byte(`{"id":"abc123","status":{"privacyStatus":"unlisted"}}`))
	}))
	t.Cleanup(srv.Close)
	oldUpload, oldAPI := youtubeUpload, youtubeAPI
	youtubeUpload, youtubeAPI = srv.URL+"/upload", srv.URL+"/api"
	t.Cleanup(func() { youtubeUpload, youtubeAPI = oldUpload, oldAPI })
	return srv
}

func videoFile(t *testing.T) (string, []byte) {
	video := make([]byte, youtubeDescription.ChunkSize*2+12345)
	for i := range video {
		video[i] = byte(i)
	}
	return writeTemp(t, "v.mp4", video), video
}

func testJob(path string, session **Session) Job {
	return Job{
		Access:      func(context.Context) (string, error) { return "access", nil },
		Media:       []Media{{Path: path, Kind: "video", Type: "video/mp4"}},
		Title:       "Hello",
		Description: "World",
		Tags:        []string{"go"},
		Language:    "pt-BR",
		Session:     *session,
		SaveSession: func(se *Session) { *session = se },
		Progress:    func(sent, total int64) {},
		Processing:  func() {},
	}
}

func TestYouTubePublishSendsEveryField(t *testing.T) {
	f := &fakeYouTube{}
	f.serve(t)
	path, video := videoFile(t)
	var session *Session
	j := testJob(path, &session)
	thumb := writeTemp(t, "thumb.png", []byte("\x89PNG\r\n\x1a\n0000000000"))
	at := time.Date(2026, 12, 24, 18, 0, 0, 0, time.UTC)
	j.ScheduleAt = &at
	j.Options, _ = youtubeDescription.check(map[string]any{"privacyStatus": "public", "notifySubscribers": false,
		"recordingDate": "2026-11-30T10:00:00Z", "playlistId": "PL1", "thumbnail": thumb, "hasPaidProductPlacement": true})
	res, err := youtube{}.Publish(context.Background(), j)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusScheduled || res.URL != "https://youtu.be/abc123" || !strings.Contains(res.Note, "verified channel") {
		t.Fatalf("result %+v", res)
	}
	if string(f.got) != string(video) || session != nil {
		t.Fatalf("sent %d of %d bytes, session %v", len(f.got), len(video), session)
	}
	snippet, status := f.meta["snippet"].(map[string]any), f.meta["status"].(map[string]any)
	if snippet["title"] != "Hello" || snippet["categoryId"] != "22" || snippet["defaultLanguage"] != "pt-BR" || snippet["defaultAudioLanguage"] != "pt-BR" {
		t.Fatalf("snippet %v", snippet)
	}
	if tags, _ := snippet["tags"].([]any); len(tags) != 1 || tags[0] != "go" {
		t.Fatalf("tags %v", snippet["tags"])
	}
	if status["privacyStatus"] != "private" || status["publishAt"] != "2026-12-24T18:00:00Z" || status["license"] != "youtube" || status["embeddable"] != true {
		t.Fatalf("status %v", status)
	}
	if f.meta["paidProductPlacementDetails"].(map[string]any)["hasPaidProductPlacement"] != true || f.meta["recordingDetails"] == nil {
		t.Fatalf("meta %v", f.meta)
	}
	if f.query.Get("notifySubscribers") != "false" || f.query.Get("part") != "snippet,status,paidProductPlacementDetails,recordingDetails" {
		t.Fatalf("query %v", f.query)
	}
	if !slices.Contains(f.paths, "POST /api/playlistItems") {
		t.Fatal("not added to the playlist")
	}
}

func TestYouTubeUploadContinuesItsSession(t *testing.T) {
	f := &fakeYouTube{}
	f.serve(t)
	path, video := videoFile(t)
	var session *Session
	j := testJob(path, &session)
	j.Options, _ = youtubeDescription.check(nil)
	ctx, cancel := context.WithCancel(context.Background())
	j.Progress = func(sent, total int64) {
		if sent == youtubeDescription.ChunkSize {
			cancel()
		}
	}
	if _, err := (youtube{}).Publish(ctx, j); err == nil {
		t.Fatal("the cut upload succeeded")
	}
	if session == nil || f.sessions != 1 {
		t.Fatal("the session was not kept")
	}
	j = testJob(path, &session)
	j.Options, _ = youtubeDescription.check(nil)
	if _, err := (youtube{}).Publish(context.Background(), j); err != nil {
		t.Fatal(err)
	}
	if f.sessions != 1 || string(f.got) != string(video) {
		t.Fatalf("%d sessions, %d of %d bytes", f.sessions, len(f.got), len(video))
	}
}

func TestYouTubeRejectionIsPlain(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"items":[{"status":{"uploadStatus":"rejected","rejectionReason":"duplicate"}}]}`))
	}))
	defer srv.Close()
	old := youtubeAPI
	youtubeAPI = srv.URL
	defer func() { youtubeAPI = old }()
	err := youtubeProcessed(context.Background(), func(context.Context) (string, error) { return "a", nil }, "x")
	if err == nil || !strings.Contains(err.Error(), "duplicate of a video") {
		t.Fatal(err)
	}
}

func TestTikTokContinuesItsUpload(t *testing.T) {
	var mu sync.Mutex
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/v2/post/publish/status/fetch/":
			w.Write([]byte(`{"data":{"status":"PROCESSING_UPLOAD","uploaded_bytes":40000000},"error":{"code":"ok"}}`))
		case "/upload":
			got = append(got, r.Header.Get("Content-Range"))
		default:
			t.Errorf("unexpected %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	old := tiktokAPI
	tiktokAPI = srv.URL
	defer func() { tiktokAPI = old }()
	path := filepath.Join(t.TempDir(), "v.mp4")
	f, _ := os.Create(path)
	f.Truncate(99_000_000)
	f.Close()
	session := &Session{URL: srv.URL + "/upload", ID: "p1", ExpiresAt: time.Now().Add(time.Hour)}
	j := testJob(path, &session)
	id, err := tiktokSend(context.Background(), "access", j, nil)
	if err != nil || id != "p1" {
		t.Fatalf("%q %v", id, err)
	}
	if len(got) != 1 || got[0] != "bytes 33554432-98999999/99000000" {
		t.Fatalf("chunks %v", got)
	}
}

// troubledYouTube answers each chunk with the next trouble of a list: "cut" drops the connection halfway through
// the chunk, "short" keeps only part of it and says so in Range, "5xx" fails it; then it takes the rest.
type troubledYouTube struct {
	mu       sync.Mutex
	troubles []string
	got      int64
	sizes    []int64
	discard  bool
	data     []byte
}

func (f *troubledYouTube) serve(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.Header().Set("Location", "http://"+r.Host+"/session")
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		total, _ := strconv.ParseInt(strings.Split(r.Header.Get("Content-Range"), "/")[1], 10, 64)
		if r.ContentLength > 0 {
			f.sizes = append(f.sizes, r.ContentLength)
			trouble := ""
			if len(f.troubles) > 0 {
				trouble, f.troubles = f.troubles[0], f.troubles[1:]
			}
			keep := r.ContentLength
			switch trouble {
			case "cut", "short":
				keep = r.ContentLength / 2
			case "5xx":
				io.Copy(io.Discard, r.Body)
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			n, _ := io.CopyN(f.sink(), r.Body, keep)
			f.got += n
			if trouble == "cut" {
				conn, _, _ := w.(http.Hijacker).Hijack()
				conn.Close()
				return
			}
			io.Copy(io.Discard, r.Body)
		}
		if f.got < total {
			w.Header().Set("Range", fmt.Sprintf("bytes=0-%d", f.got-1))
			w.WriteHeader(308)
			return
		}
		w.Write([]byte(`{"id":"ok"}`))
	}))
	t.Cleanup(srv.Close)
	old, oldBase := youtubeUpload, retryBase
	youtubeUpload, retryBase = srv.URL, time.Millisecond
	t.Cleanup(func() { youtubeUpload, retryBase = old, oldBase })
}

func (f *troubledYouTube) sink() io.Writer {
	if f.discard {
		return io.Discard
	}
	return writerFunc(func(b []byte) (int, error) { f.data = append(f.data, b...); return len(b), nil })
}

type writerFunc func([]byte) (int, error)

func (w writerFunc) Write(b []byte) (int, error) { return w(b) }

func TestYouTubeChunksSurviveTrouble(t *testing.T) {
	f := &troubledYouTube{troubles: []string{"", "cut", "short", "5xx"}}
	f.serve(t)
	size := 3*youtubeDescription.ChunkSize + 12345
	video := make([]byte, size)
	for i := range video {
		video[i] = byte(i * 7)
	}
	path := writeTemp(t, "v.mp4", video)
	var session *Session
	v, err := youtubeSend(context.Background(), testJob(path, &session), url.Values{}, map[string]any{})
	if err != nil || v.ID != "ok" {
		t.Fatalf("%v %v", v, err)
	}
	if string(f.data) != string(video) {
		t.Fatalf("got %d of %d bytes, not the same", len(f.data), len(video))
	}
	c := youtubeDescription.ChunkSize
	if f.sizes[0] != c || f.sizes[1] != c || f.sizes[2] != c/2 {
		t.Fatalf("chunks %v: a failure should halve the next one", f.sizes)
	}
}

func TestYouTubeUploadUsesConstantMemory(t *testing.T) {
	f := &troubledYouTube{discard: true}
	f.serve(t)
	path := filepath.Join(t.TempDir(), "big.mp4")
	file, _ := os.Create(path)
	file.Truncate(1 << 30)
	file.Close()
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	var session *Session
	if _, err := youtubeSend(context.Background(), testJob(path, &session), url.Values{}, map[string]any{}); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	if f.got != 1<<30 {
		t.Fatalf("sent %d bytes", f.got)
	}
	if grew := after.TotalAlloc - before.TotalAlloc; grew > 256<<20 {
		t.Fatalf("allocated %d MB to send 1 GB", grew>>20)
	}
}
