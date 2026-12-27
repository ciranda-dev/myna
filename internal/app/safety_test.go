// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ciranda-dev/myna/internal/secret"
)

type crash struct{}

// TestMigrationSurvivesACrashAtEveryKeychainStep stops the migration at each keychain write or delete, as a crash
// would, then starts it again: the YouTube login and the posts are always there at the end.
func TestMigrationSurvivesACrashAtEveryKeychainStep(t *testing.T) {
	for step := 1; ; step++ {
		acc, ps, kc, person := platformsFor(t)
		oldFiles(t, acc, kc, person)
		calls := 0
		save, del := secret.Save, secret.Delete
		secret.Save = func(service, account, value string) error {
			if calls++; calls == step {
				panic(crash{})
			}
			return save(service, account, value)
		}
		secret.Delete = func(service, account string) error {
			if calls++; calls == step {
				panic(crash{})
			}
			return del(service, account)
		}
		finished := func() bool {
			defer func() {
				if r := recover(); r != nil && r != (crash{}) {
					panic(r)
				}
			}()
			if err := migrate(acc.dir, acc.store); err != nil {
				t.Fatalf("step %d: %v", step, err)
			}
			return true
		}()
		secret.Save, secret.Delete = save, del
		if err := migrate(acc.dir, acc.store); err != nil {
			t.Fatalf("after a crash at step %d: %v", step, err)
		}
		all, _ := ps.Accounts()
		if len(all) != 1 || all[0].ID != "youtube" || all[0].Status != AccountOK || kc.get(tokenName(person, "youtube")) != "yt-refresh" ||
			kc.get(secretName(person, "youtube")) != "yt-secret" {
			t.Fatalf("after a crash at step %d: accounts %+v, keychain %v", step, all, kc.items)
		}
		if list, _ := newPostService(acc.store, acc.dir, acc, ps).Posts(PostFilter{}); len(list) != 2 {
			t.Fatalf("after a crash at step %d: %d posts", step, len(list))
		}
		if finished {
			return
		}
	}
}

func TestMigrationGoesOnWhenTheOldLoginCannotBeDeleted(t *testing.T) {
	acc, ps, kc, person := platformsFor(t)
	oldFiles(t, acc, kc, person)
	del := secret.Delete
	secret.Delete = func(service, account string) error {
		if account == person+"/youtube.refresh" {
			return errors.New("myna: keychain: -25293")
		}
		return del(service, account)
	}
	defer func() { secret.Delete = del }()
	for range 2 {
		if err := migrate(acc.dir, acc.store); err != nil {
			t.Fatalf("Myna cannot start: %v", err)
		}
	}
	if all, _ := ps.Accounts(); len(all) != 1 || all[0].Status != AccountOK || kc.get(tokenName(person, "youtube")) != "yt-refresh" {
		t.Fatalf("accounts %+v", all)
	}
}

// TestTheOwnersFirstVersionMovesIntoSync runs the owner's real files through the migration and the first start
// with sync: YouTube stays connected and no secret is left in clear in the data folder or the keychain.
func TestTheOwnersFirstVersionMovesIntoSync(t *testing.T) {
	acc, ps, kc, person := platformsFor(t)
	oldFiles(t, acc, kc, person)
	words := kc.get(person)
	if err := migrate(acc.dir, acc.store); err != nil {
		t.Fatal(err)
	}
	posts := newPostService(acc.store, acc.dir, acc, ps)
	nc, _ := netFromEnv(os.Getenv)
	dev := newDeviceService(acc.dir, acc.store, acc, ps, posts, nc)
	if err := dev.open(); err != nil {
		t.Fatal(err)
	}
	defer dev.close()
	if all, _ := ps.Accounts(); len(all) != 1 || all[0].ID != "youtube" || all[0].Status != AccountOK {
		t.Fatalf("accounts %+v", all)
	}
	if v, _, err := acc.store.secret(tokenName(person, "youtube")); v != "yt-refresh" || err != nil {
		t.Fatalf("login %q %v", v, err)
	}
	if _, k, err := ps.keys("youtube"); err != nil || k.ClientID != "yt-client" || k.Secret != "yt-secret" {
		t.Fatalf("keys %+v %v", k, err)
	}
	if list, _ := posts.Posts(PostFilter{}); len(list) != 2 {
		t.Fatalf("%d posts", len(list))
	}
	if kc.get(tokenName(person, "youtube")) != "" || kc.get(secretName(person, "youtube")) != "" || kc.get(person) != words {
		t.Fatalf("keychain %v", kc.items)
	}
	dev.close()
	filepath.WalkDir(acc.dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, _ := os.ReadFile(path)
		for _, s := range []string{"yt-refresh", "yt-secret", "tt-secret", words, strings.Fields(words)[0] + " " + strings.Fields(words)[1]} {
			if bytes.Contains(b, []byte(s)) {
				t.Errorf("%s holds a secret in clear", path)
			}
		}
		return nil
	})
}

// A keychain item the import could not delete must not bring old developer keys back over the ones changed since.
func TestALeftoverKeychainSecretNeverOverwritesTheSyncedOne(t *testing.T) {
	acc, kc := newService(t)
	me, err := acc.Create("Daniel")
	if err != nil {
		t.Fatal(err)
	}
	name := secretName(me.Person, "youtube")
	acc.store.Put("platform/youtube", keysRecord{ClientID: "client"})
	secret.Save(platformService, name, "secret-1")
	del := secret.Delete
	secret.Delete = func(service, account string) error {
		if account == name {
			return errors.New("myna: keychain: -25293")
		}
		return del(service, account)
	}
	defer func() { secret.Delete = del }()

	plats := newPlatformService(acc.store, acc)
	posts := newPostService(acc.store, acc.dir, acc, plats)
	nc, _ := netFromEnv(os.Getenv)
	dev := newDeviceService(acc.dir, acc.store, acc, plats, posts, nc)
	if err := dev.open(); err != nil {
		t.Fatal(err)
	}
	if err := acc.store.setSecret(name, "secret-2", 0); err != nil {
		t.Fatal(err)
	}
	dev.close()
	if kc.get(name) != "secret-1" {
		t.Fatal("the test needs the old secret left in the keychain")
	}
	if err := dev.open(); err != nil {
		t.Fatal(err)
	}
	defer dev.close()
	if v, _, err := acc.store.secret(name); v != "secret-2" || err != nil {
		t.Fatalf("the developer secret after a restart is %q %v", v, err)
	}
}

// When the post cannot be saved as started, its work must not start: after a crash it would run a second time.
func TestNothingStartsWhenItCannotBeSavedAsStarted(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a read-only folder needs Unix permissions, which root ignores")
	}
	h := newHarness(t)
	at := start.Add(time.Hour)
	p := h.publish(NewPost{Media: []string{h.media}, Title: "Later", ScheduleAt: &at, Targets: []Target{{ID: "app", AccountID: "a-app"}}})
	h.waitFor(p.ID, "the time", func(p Post) bool { return status(p, "app") == StatusScheduled })
	h.posts.work.Wait()
	dir := filepath.Join(h.store.dir, "post")
	os.Chmod(dir, 0o500)
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	h.clock.Add(time.Hour)
	h.posts.tick()
	h.posts.work.Wait()
	if n := len(h.app.calls()); n != 0 || h.posts.uploading() != 0 || status(h.post(p.ID), "app") != StatusScheduled {
		t.Fatalf("%d sends, %d uploading, status %s", n, h.posts.uploading(), status(h.post(p.ID), "app"))
	}
	os.Chmod(dir, 0o700)
	h.waitFor(p.ID, "the send", func(p Post) bool { return status(p, "app") == StatusPublished })
	if n := len(h.app.calls()); n != 1 {
		t.Fatalf("%d sends", n)
	}
}

func TestAPanicInTheEngineIsRecorded(t *testing.T) {
	h := newHarness(t)
	h.store.Put("post/gone", Post{ID: "gone", CreatedAt: start, Approval: Approval{State: ApprovalApproved},
		Targets: []Target{{ID: "x", Platform: "gone", OwnerDevice: h.device(), Status: StatusWaiting}}})
	plats := h.posts.platforms
	h.posts.platforms = nil
	h.posts.tick()
	h.posts.platforms = plats
	done := make(chan int)
	go func() { done <- h.posts.PendingWork() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the engine stays locked after a panic")
	}
}

func TestAPanicInARequestAnswersIt(t *testing.T) {
	h := newHarness(t)
	srv, err := serveIPC(h.posts.dir, "test", h.posts, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.close()
	c, err := dialIPC(h.posts.dir, OriginCLI, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer c.close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = c.call(ctx, "accounts.list", nil, nil)
	var we *wireError
	if !errors.As(err, &we) || we.Code != "failed" {
		t.Fatalf("answer %v", err)
	}
	if _, err := c.call(ctx, "agents.list", nil, nil); err != nil {
		t.Fatalf("the channel stopped serving: %v", err)
	}
}

// TestAgentsNeverSeeSecrets calls every method of the local channel and looks for the developer secret, the login
// and the 24 words in what comes back.
func TestAgentsNeverSeeSecrets(t *testing.T) {
	h, _, dir := startTestEngine(t)
	secrets := []string{"dev-secret-5b2e", "refresh-5b2e"}
	h.store.setSecret(secretName(h.person, "vid"), secrets[0], 0)
	h.store.setSecret(tokenName(h.person, "a-vid"), secrets[1], 0)
	words, err := secret.Load(wordsService, h.person)
	if err != nil {
		t.Fatal(err)
	}
	secrets = append(secrets, words, strings.Join(strings.Fields(words)[:3], " "))
	c, err := dialIPC(dir, OriginMCP, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer c.close()
	ctx := context.Background()
	post := map[string]any{"post": map[string]any{"media": []string{h.media}, "title": "T",
		"targets": []any{map[string]any{"id": "vid", "accountId": "vid"}, map[string]any{"id": "txt", "accountId": "txt:nobody"}}}}
	var got bytes.Buffer
	ask := func(method string, params any) json.RawMessage {
		raw, err := c.call(ctx, method, params, func(p json.RawMessage) { got.Write(p) })
		got.Write(raw)
		if err != nil {
			got.WriteString(err.Error())
			b, _ := json.Marshal(err)
			got.Write(b)
		}
		return raw
	}
	for _, m := range []string{"accounts.list", "platform.rules", "posts.list", "agents.list", "secrets.get", "keys.list", "account.words"} {
		ask(m, nil)
	}
	ask("post.validate", post)
	ask("schedule.preview", post)
	post["post"].(map[string]any)["targets"] = []any{map[string]any{"id": "vid", "accountId": "vid"}}
	var created struct {
		Post Post
	}
	json.Unmarshal(ask("post.create", post), &created)
	ask("post.get", map[string]any{"id": created.Post.ID})
	ask("post.wait", map[string]any{"id": created.Post.ID, "timeout": 1})
	ask("post.approve", map[string]any{"ids": []string{created.Post.ID}})
	if created.Post.ID == "" {
		t.Fatalf("no post was made: %s", got.String())
	}
	for _, s := range secrets {
		if strings.Contains(got.String(), s) {
			t.Fatalf("an agent saw %q", s)
		}
	}
}

// fakeResumable answers the question "how much do you have" of a YouTube upload with the next answer of a list,
// then with a finished upload.
type fakeResumable struct {
	mu       sync.Mutex
	answers  []int
	sessions int
	sent     int
}

func (f *fakeResumable) serve(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.Method == http.MethodPost {
			f.sessions++
			w.Header().Set("Location", "http://"+r.Host+"/new")
			return
		}
		if r.ContentLength > 0 {
			n, _ := io.Copy(io.Discard, r.Body)
			f.sent += int(n)
		} else if len(f.answers) > 0 {
			code := f.answers[0]
			f.answers = f.answers[1:]
			w.WriteHeader(code)
			return
		}
		w.Write([]byte(`{"id":"v1"}`))
	}))
	t.Cleanup(srv.Close)
	old, oldBase := youtubeUpload, retryBase
	youtubeUpload, retryBase = srv.URL, time.Millisecond
	t.Cleanup(func() { youtubeUpload, retryBase = old, oldBase })
}

func TestYouTubeNeverUploadsACutUploadTwice(t *testing.T) {
	f := &fakeResumable{answers: []int{http.StatusServiceUnavailable}}
	f.serve(t)
	path, _ := videoFile(t)
	session := &Session{URL: youtubeUpload + "/kept", ExpiresAt: time.Now().Add(time.Hour)}
	if _, err := youtubeSend(context.Background(), testJob(path, &session), url.Values{}, map[string]any{}); err == nil {
		t.Fatal("went on without knowing what YouTube has")
	}
	if f.sessions != 0 || f.sent != 0 {
		t.Fatalf("%d new sessions, %d bytes sent again", f.sessions, f.sent)
	}
	v, err := youtubeSend(context.Background(), testJob(path, &session), url.Values{}, map[string]any{})
	if err != nil || v.ID != "v1" || f.sessions != 0 || f.sent != 0 {
		t.Fatalf("%v %v, %d new sessions, %d bytes sent again", v, err, f.sessions, f.sent)
	}

	f.answers = []int{http.StatusNotFound}
	if v, err := youtubeSend(context.Background(), testJob(path, &session), url.Values{}, map[string]any{}); err != nil || v.ID != "v1" || f.sessions != 1 {
		t.Fatalf("an expired session: %v %v, %d new sessions", v, err, f.sessions)
	}
}

func TestTikTokNeverSendsAFinishedUploadAgain(t *testing.T) {
	var mu sync.Mutex
	state := "SEND_TO_USER_INBOX"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.URL.Path == "/v2/post/publish/status/fetch/" && state == "down":
			http.Error(w, "busy", http.StatusBadGateway)
		case r.URL.Path == "/v2/post/publish/status/fetch/":
			w.Write([]byte(`{"data":{"status":"` + state + `"},"error":{"code":"ok"}}`))
		default:
			t.Errorf("sent again: %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	old := tiktokAPI
	tiktokAPI = srv.URL
	defer func() { tiktokAPI = old }()
	path := writeTemp(t, "v.mp4", make([]byte, 1000))
	session := &Session{URL: srv.URL + "/upload", ID: "p1", ExpiresAt: time.Now().Add(time.Hour)}
	if id, err := tiktokSend(context.Background(), "access", testJob(path, &session), nil); err != nil || id != "p1" {
		t.Fatalf("%q %v", id, err)
	}
	mu.Lock()
	state = "down"
	mu.Unlock()
	if _, err := tiktokSend(context.Background(), "access", testJob(path, &session), nil); err == nil {
		t.Fatal("went on without knowing what TikTok has")
	}
}

// The sync can report a post as deleted while it reorders writes: an upload must not stop while the post is there.
func TestAStaleRemoteChangeLeavesTheUploadAlone(t *testing.T) {
	h := newHarness(t)
	release := h.hold()
	p := h.publish(NewPost{Media: []string{h.media}, Title: "Up", Targets: []Target{{ID: "vid", AccountID: "a-vid"}}})
	h.waitFor(p.ID, "the upload", func(p Post) bool { return status(p, "vid") == StatusUploading })
	stale := h.post(p.ID)
	stale.Targets[0].Status = StatusCancelled
	b, _ := json.Marshal(stale)
	h.posts.remote(p.ID, nil, true)
	h.posts.remote(p.ID, b, false)
	release()
	h.waitFor(p.ID, "the upload", func(p Post) bool { return status(p, "vid") == StatusPublished })
}

func TestNotificationsTurnedOffStayQuiet(t *testing.T) {
	h := newHarness(t)
	if err := h.plats.SetNotificationsOff([]string{"published", "followup"}); err != nil {
		t.Fatal(err)
	}
	p := h.publish(h.withFollower("{link}", 0))
	h.waitFor(p.ID, "the follow-up", func(p Post) bool { return status(p, "in") == StatusPublished })
	h.video.set(func(context.Context, Job) (Result, error) { return Result{}, errors.New("myna: no") }, nil)
	p = h.publish(NewPost{Media: []string{h.media}, Title: "Broken", Targets: []Target{{ID: "vid", AccountID: "a-vid"}}})
	h.waitFor(p.ID, "the failure", func(p Post) bool { return status(p, "vid") == StatusFailed })
	if h.noted("is on") || !h.noted("“Broken” failed on Vid") {
		t.Fatalf("notifications %v", h.notes)
	}
}

func TestNotificationsTurnedOffHoldBeforeTheWindowOpens(t *testing.T) {
	dir := t.TempDir()
	first := newPlatformService(nil, &AccountService{dir: dir})
	if err := first.SetNotificationsOff([]string{"failed"}); err != nil {
		t.Fatal(err)
	}
	var shown []string
	next := newPlatformService(nil, &AccountService{dir: dir})
	next.notify = func(title, _ string) { shown = append(shown, title) }
	next.tell("failed", "quiet", "")
	next.tell("published", "heard", "")
	if len(shown) != 1 || shown[0] != "heard" {
		t.Fatalf("shown %v", shown)
	}
}
