// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha512"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/updater"
)

func TestInstallKinds(t *testing.T) {
	env := func(kv ...string) func(string) string {
		return func(k string) string {
			for i := 0; i+1 < len(kv); i += 2 {
				if kv[i] == k {
					return kv[i+1]
				}
			}
			return ""
		}
	}
	has := func(paths ...string) func(string) bool {
		return func(p string) bool {
			for _, x := range paths {
				if filepath.ToSlash(p) == x {
					return true
				}
			}
			return false
		}
	}
	yes := func(string) bool { return true }
	no := func(string) bool { return false }
	for _, c := range []struct {
		name, goos, exe string
		env             func(string) string
		exists          func(string) bool
		writable        func(string) bool
		packaged        bool
		kind            string
		self            bool
		command         string
	}{
		{"mac app", "darwin", "/Applications/Myna.app/Contents/MacOS/myna", env(), no, yes, false, "app", true, ""},
		{"mac homebrew", "darwin", "/Applications/Myna.app/Contents/MacOS/myna", env(), has("/opt/homebrew/Caskroom/myna"), yes, false, "homebrew", true, ""},
		{"mac disk image", "darwin", "/Volumes/Myna/myna.app/Contents/MacOS/myna", env(), no, yes, false, "readonly", false, ""},
		{"mac translocated", "darwin", "/private/var/folders/x/T/AppTranslocation/ABC/d/Myna.app/Contents/MacOS/myna", env(), no, yes, false, "readonly", false, ""},
		{"mac folder not writable", "darwin", "/Applications/Myna.app/Contents/MacOS/myna", env(), no, no, false, "readonly", false, ""},
		{"mac bare binary", "darwin", "/Users/me/myna/bin/myna", env(), no, yes, false, "source", false, ""},
		{"windows msix", "windows", "C:/Program Files/WindowsApps/Ciranda.Myna_0.1.0.0_x64__abc/myna.exe", env(), no, no, true, "msix", false, ""},
		{"windows installer for me", "windows", "C:/Users/me/AppData/Local/Programs/Myna/myna.exe", env(), has("C:/Users/me/AppData/Local/Programs/Myna/uninstall.exe"), yes, false, "installer", true, ""},
		{"windows installer for all", "windows", "C:/Program Files/Ciranda/Myna/myna.exe", env(), has("C:/Program Files/Ciranda/Myna/uninstall.exe"), no, false, "installer", false, "winget upgrade Ciranda.Myna"},
		{"windows portable", "windows", "C:/Users/me/Downloads/myna.exe", env(), no, yes, false, "portable", true, ""},
		{"windows portable in a read-only folder", "windows", "D:/Tools/myna.exe", env(), no, no, false, "portable", false, ""},
		{"mac standard user", "darwin", "/Applications/Myna.app/Contents/MacOS/myna", env(), has("/opt/homebrew/Caskroom/myna"), no, false, "readonly", false, ""},
		{"linux snap", "linux", "/snap/myna-app/12/usr/bin/myna", env("SNAP", "/snap/myna-app/12", "SNAP_NAME", "myna-app", "APPIMAGE", "/home/me/Editor.AppImage"), no, no, false, "snap", false, "sudo snap refresh myna-app"},
		{"linux flatpak", "linux", "/app/bin/myna", env("FLATPAK_ID", "dev.ciranda.myna"), no, no, false, "flatpak", false, "flatpak update dev.ciranda.myna"},
		{"linux appimage", "linux", "/tmp/.mount_MynaX/usr/bin/myna", env("APPIMAGE", "/home/me/Applications/Myna.AppImage", "APPDIR", "/tmp/.mount_MynaX"), no, yes, false, "appimage", true, ""},
		{"linux appimage read-only folder", "linux", "/tmp/.mount_MynaX/usr/bin/myna", env("APPIMAGE", "/opt/Myna.AppImage", "APPDIR", "/tmp/.mount_MynaX"), no, no, false, "appimage", false, ""},
		{"linux appimage of another app", "linux", "/usr/bin/myna", env("APPIMAGE", "/home/me/Editor.AppImage", "APPDIR", "/tmp/.mount_Edit"), has("/var/lib/dpkg/info/myna.list"), no, false, "apt", false, "sudo apt update && sudo apt install --only-upgrade myna"},
		{"linux deb", "linux", "/usr/bin/myna", env(), has("/var/lib/dpkg/info/myna.list"), no, false, "apt", false, "sudo apt update && sudo apt install --only-upgrade myna"},
		{"linux rpm", "linux", "/usr/bin/myna", env(), no, no, false, "dnf", false, "sudo dnf upgrade --refresh myna"},
		{"linux built here", "linux", "/home/me/myna/bin/myna", env(), no, yes, false, "source", false, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := installOf(c.goos, c.exe, c.env, c.exists, c.writable, c.packaged)
			if got.Kind != c.kind || got.SelfUpdate != c.self || got.Command != c.command {
				t.Fatalf("got %+v", got)
			}
			if !got.SelfUpdate && got.Command == "" && got.Note == "" {
				t.Fatalf("a copy that does not update itself says nothing: %+v", got)
			}
			if got.Name == "" {
				t.Fatalf("no name: %+v", got)
			}
		})
	}
}

// fakeHost is the updater's host without Wails: events go to the listeners at once.
type fakeHost struct {
	mu    sync.Mutex
	on    map[string][]func(any)
	quits int
}

func (h *fakeHost) Emit(name string, data ...any) bool {
	h.mu.Lock()
	cbs := append([]func(any){}, h.on[name]...)
	h.mu.Unlock()
	var v any
	if len(data) > 0 {
		v = data[0]
	}
	for _, cb := range cbs {
		cb(v)
	}
	return true
}

func (h *fakeHost) OnEvent(name string, cb func(any)) func() {
	h.subscribe(name, cb)
	return func() {}
}

func (h *fakeHost) subscribe(name string, cb func(any)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.on == nil {
		h.on = map[string][]func(any){}
	}
	h.on[name] = append(h.on[name], cb)
}

func (h *fakeHost) OpenWindow(updater.WindowOptions) updater.WindowHandle { return nil }

func (h *fakeHost) Quit() {
	h.mu.Lock()
	h.quits++
	h.mu.Unlock()
}

// release is a fake GitHub release on 127.0.0.1: the manifest at latest/download and the files of each version.
type release struct {
	srv      *httptest.Server
	mu       sync.Mutex
	manifest []byte
	files    map[string][]byte
	gets     []string
}

func newRelease(t *testing.T) *release {
	r := &release{files: map[string][]byte{}}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.gets = append(r.gets, req.URL.Path)
		if req.URL.Path == "/releases/latest/download/manifest.json" {
			if r.manifest == nil {
				http.NotFound(w, req)
				return
			}
			w.Write(r.manifest)
			return
		}
		b, ok := r.files[req.URL.Path]
		if !ok {
			http.NotFound(w, req)
			return
		}
		w.Write(b)
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *release) url() string { return r.srv.URL + "/releases/latest/download/manifest.json" }

// publish signs file as wails3 updater manifest does (Ed25519ph over its SHA-512) and makes it the latest release.
func (r *release) publish(t *testing.T, version, name string, file []byte, key ed25519.PrivateKey) {
	t.Helper()
	digest := sha512.Sum512(file)
	sig, err := key.Sign(nil, digest[:], &ed25519.Options{Hash: crypto.SHA512})
	if err != nil {
		t.Fatal(err)
	}
	// wails3 updater manifest gives a universal file no arch, so it matches every processor
	arch := runtime.GOARCH
	if strings.Contains(name, "-universal") {
		arch = ""
	}
	m := map[string]any{"schemaVersion": 1, "version": version, "artifacts": []map[string]any{{
		"url": r.srv.URL + "/releases/download/v" + version + "/" + name, "platform": runtime.GOOS, "arch": arch,
		"size": len(file), "digestAlgo": "sha512", "digest": base64.StdEncoding.EncodeToString(digest[:]),
		"signatureAlgo": "ed25519ph", "signature": base64.StdEncoding.EncodeToString(sig)}}}
	b, _ := json.Marshal(m)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.manifest = b
	r.files["/releases/download/v"+version+"/"+name] = file
}

func (r *release) fetched(part string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, g := range r.gets {
		if strings.Contains(g, part) {
			return true
		}
	}
	return false
}

// testKey makes a signing key and pins its public half as the one Myna trusts, for this test.
func testKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKIXPublicKey(pub)
	old := updatePublicKey
	updatePublicKey = pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	t.Cleanup(func() { updatePublicKey = old })
	return priv
}

func atVersion(t *testing.T, v string) {
	old := appVersion
	appVersion = v
	t.Cleanup(func() { appVersion = old })
}

func newTestUpdates(t *testing.T, r *release, install Install) (*UpdateService, *fakeHost, *[]string) {
	t.Helper()
	host := &fakeHost{}
	s := newUpdateService(install)
	var notes []string
	s.emit = func(string, any) {}
	s.notify = func(title, body string) { notes = append(notes, title+". "+body) }
	if err := s.init(updater.New(host), host.subscribe, r.url()); err != nil {
		t.Fatal(err)
	}
	return s, host, &notes
}

// staged lists what downloads left beside the running binary, where the updater stages them.
func staged(t *testing.T) []string {
	exe, _ := os.Executable()
	m, _ := filepath.Glob(filepath.Join(filepath.Dir(exe), "wails-update-*"))
	return m
}

func TestRemoveLeftovers(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "myna.exe")
	for _, n := range []string{"myna.exe", "myna.exe.old.123", "myna.exe.old", "myna.old.txt", "wails-update-1/payload"} {
		p := filepath.Join(dir, filepath.FromSlash(n))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	removeLeftovers(target)
	var left []string
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		left = append(left, e.Name())
	}
	want := []string{"myna.exe", "myna.exe.old", "myna.exe.old.123", "myna.old.txt"}
	if runtime.GOOS == "windows" {
		want = []string{"myna.exe", "myna.exe.old", "myna.old.txt"}
	}
	if !slices.Equal(left, want) {
		t.Fatalf("left %q, want %q", left, want)
	}
}

var selfUpdating = Install{Kind: "app", Name: "Downloaded app", SelfUpdate: true}

func TestUpdateFindsGetsAndVerifies(t *testing.T) {
	atVersion(t, "0.1.0")
	key := testKey(t)
	r := newRelease(t)
	s, _, notes := newTestUpdates(t, r, selfUpdating)

	if st := s.Status(); st.State != "idle" || st.Text != "Myna checks once a day and updates itself." {
		t.Fatalf("before a check: %+v", st)
	}
	if st := s.Check(); st.State != "up-to-date" || st.Text != "You have the latest version." || st.CheckedAt == nil {
		t.Fatalf("no release yet: %+v", st)
	}
	r.publish(t, "0.1.0", "myna-0.1.0.bin", []byte("same"), key)
	if st := s.Check(); st.State != "up-to-date" {
		t.Fatalf("the same version: %+v", st)
	}
	r.publish(t, "0.1.1", "myna-0.1.1.bin", []byte("the new myna"), key)
	st := s.Check()
	if st.State != "ready" || st.Latest != "0.1.1" || st.Text != "Myna 0.1.1 is ready. Restart to update." || st.Progress != 1 {
		t.Fatalf("a new version: %+v", st)
	}
	if len(*notes) != 1 || (*notes)[0] != "Myna 0.1.1 is ready. Restart to update." {
		t.Fatalf("notifications %q", *notes)
	}
	if b, err := os.ReadFile(s.u.DownloadedPath()); err != nil || string(b) != "the new myna" {
		t.Fatalf("staged %q %v", b, err)
	}
	if again := s.Check(); again.State != "ready" || len(*notes) != 1 {
		t.Fatalf("a check while ready: %+v", again)
	}
	os.RemoveAll(filepath.Dir(s.u.DownloadedPath()))
}

func TestUpdateRefusesABadSignature(t *testing.T) {
	atVersion(t, "0.1.0")
	testKey(t)
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	r := newRelease(t)
	s, _, notes := newTestUpdates(t, r, selfUpdating)
	before := staged(t)
	r.publish(t, "0.1.1", "myna-0.1.1.bin", []byte("not ours"), other)
	st := s.Check()
	if st.State != "error" || st.Error != "Myna 0.1.1 did not pass its signature check, so Myna kept this version." || st.Text != st.Error {
		t.Fatalf("bad signature: %+v", st)
	}
	if s.u.DownloadedPath() != "" || len(staged(t)) != len(before) || len(*notes) != 0 {
		t.Fatalf("a refused update left %q %v, notes %q", s.u.DownloadedPath(), staged(t), *notes)
	}
}

func TestUpdateFailuresAreOneSentence(t *testing.T) {
	atVersion(t, "0.1.0")
	key := testKey(t)
	r := newRelease(t)
	s, _, _ := newTestUpdates(t, r, selfUpdating)
	r.publish(t, "0.1.1", "myna-0.1.1.bin", []byte("new"), key)
	r.mu.Lock()
	r.files = map[string][]byte{}
	r.mu.Unlock()
	if st := s.Check(); st.State != "error" || st.Error != "The download of Myna 0.1.1 did not finish, so Myna kept this version. It tries again tomorrow." {
		t.Fatalf("download failed: %+v", st)
	}
	r.mu.Lock()
	r.manifest = []byte("{not json")
	r.mu.Unlock()
	if st := s.Check(); st.State != "error" || st.Error != "Myna could not read the update information on GitHub. It tries again tomorrow." {
		t.Fatalf("check failed: %+v", st)
	}
	if s.u.DownloadedPath() != "" {
		t.Fatal("a failure staged something")
	}
	r.srv.Close()
	if st := s.Check(); st.Error != "Myna could not reach GitHub to check for updates. Check the connection and try again." {
		t.Fatalf("no connection: %+v", st)
	}
}

func TestUpdateWherePackageManagersOwnMyna(t *testing.T) {
	atVersion(t, "0.1.0")
	key := testKey(t)
	r := newRelease(t)
	apt := Install{Kind: "apt", Name: "apt (.deb)", Command: "sudo apt update && sudo apt install --only-upgrade myna"}
	s, _, _ := newTestUpdates(t, r, apt)
	if st := s.Status(); st.Text != "Myna checks once a day for a new version." {
		t.Fatalf("idle: %+v", st)
	}
	r.publish(t, "0.1.1", "myna-0.1.1.bin", []byte("new"), key)
	st := s.Check()
	if st.State != "available" || st.Text != "Myna 0.1.1 is out. Update it with: sudo apt update && sudo apt install --only-upgrade myna" {
		t.Fatalf("apt: %+v", st)
	}
	if r.fetched("/releases/download/") || s.u.DownloadedPath() != "" {
		t.Fatal("downloaded an update a package manager owns")
	}
	if st := s.Restart(); st.State != "available" {
		t.Fatalf("a restart with nothing ready: %+v", st)
	}
	s.fetch = false
	s.install = selfUpdating
	if st := s.Check(); st.Text != "Myna 0.1.1 is out. Open Myna and it updates itself." || r.fetched("/releases/download/") {
		t.Fatalf("a command while Myna is closed: %+v", st)
	}
}

func TestRestartWaitsForUploadsAndSends(t *testing.T) {
	atVersion(t, "0.1.0")
	key := testKey(t)
	r := newRelease(t)
	s, _, _ := newTestUpdates(t, r, selfUpdating)
	r.publish(t, "0.1.1", "myna-0.1.1.bin", []byte("new"), key)
	if st := s.Check(); st.State != "ready" {
		t.Fatalf("%+v", st)
	}
	t.Cleanup(func() { os.RemoveAll(filepath.Dir(s.u.DownloadedPath())) })
	var mu sync.Mutex
	why := "the upload under way finishes"
	var restarts, quits []bool
	s.wait = func(time.Time) string {
		mu.Lock()
		defer mu.Unlock()
		return why
	}
	s.quitting = func(on bool) {
		mu.Lock()
		defer mu.Unlock()
		quits = append(quits, on)
	}
	s.restart = func(context.Context) error {
		mu.Lock()
		defer mu.Unlock()
		restarts = append(restarts, true)
		return nil
	}
	s.poll = 5 * time.Millisecond
	st := s.Restart()
	if st.State != "waiting" || st.Text != "Myna restarts into 0.1.1 when the upload under way finishes." {
		t.Fatalf("busy: %+v", st)
	}
	if again := s.Restart(); again.State != "waiting" {
		t.Fatalf("asked twice: %+v", again)
	}
	time.Sleep(30 * time.Millisecond)
	mu.Lock()
	if len(restarts) != 0 {
		mu.Unlock()
		t.Fatal("restarted while an upload was under way")
	}
	why = ""
	mu.Unlock()
	for range 200 {
		mu.Lock()
		n := len(restarts)
		mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(restarts) != 1 || len(quits) != 1 || !quits[0] || s.Status().State != "restarting" {
		t.Fatalf("restarts %v quits %v status %+v", restarts, quits, s.Status())
	}
}

func TestRestartFailureKeepsThisVersion(t *testing.T) {
	atVersion(t, "0.1.0")
	key := testKey(t)
	r := newRelease(t)
	s, _, _ := newTestUpdates(t, r, selfUpdating)
	r.publish(t, "0.1.1", "myna-0.1.1.bin", []byte("new"), key)
	s.Check()
	t.Cleanup(func() { os.RemoveAll(filepath.Dir(s.u.DownloadedPath())) })
	var quits []bool
	s.quitting = func(on bool) { quits = append(quits, on) }
	s.restart = func(context.Context) error { return updater.ErrHelperNotReady }
	st := s.Restart()
	if st.State != "ready" || st.Error != "Myna could not restart into 0.1.1, so it kept this version. Try again." || len(quits) != 2 || quits[1] {
		t.Fatalf("%+v %v", st, quits)
	}
}

func TestRestartWaitSeesWorkUnderWay(t *testing.T) {
	h := newHarness(t)
	if why := h.posts.restartWait(h.clock.Now()); why != "" {
		t.Fatalf("nothing to wait for: %q", why)
	}
	release := h.hold()
	p := h.publish(NewPost{Media: []string{h.media}, Title: "Up", Targets: []Target{{ID: "v", AccountID: "a-vid"}}})
	h.waitFor(p.ID, "the upload", func(p Post) bool { return status(p, "v") == StatusUploading })
	if why := h.posts.restartWait(h.clock.Now()); why != "the upload under way finishes" {
		t.Fatalf("uploading: %q", why)
	}
	release()
	h.waitFor(p.ID, "published", func(p Post) bool { return status(p, "v") == StatusPublished })
	for range 200 {
		if h.posts.restartWait(h.clock.Now()) == "" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if why := h.posts.restartWait(h.clock.Now()); why != "" {
		t.Fatalf("after the upload: %q", why)
	}

	soon := h.clock.Now().Add(5 * time.Minute)
	later := h.clock.Now().Add(2 * time.Hour)
	q := h.publish(NewPost{Media: []string{h.media}, Title: "Later", Targets: []Target{{ID: "a", AccountID: "a-app", ScheduleAt: &later}}})
	h.waitFor(q.ID, "scheduled", func(p Post) bool { return status(p, "a") == StatusScheduled })
	if why := h.posts.restartWait(h.clock.Now()); why != "" {
		t.Fatalf("a send in two hours: %q", why)
	}
	n := h.publish(NewPost{Media: []string{h.media}, Title: "Soon", Targets: []Target{{ID: "a", AccountID: "a-app", ScheduleAt: &soon}}})
	h.waitFor(n.ID, "scheduled", func(p Post) bool { return status(p, "a") == StatusScheduled })
	if why := h.posts.restartWait(h.clock.Now()); why != "the post due at "+soon.Local().Format("15:04")+" has gone out" {
		t.Fatalf("a send in five minutes: %q", why)
	}
}

func TestRestartQuitsWithoutAskingAboutScheduledPosts(t *testing.T) {
	h := newHarness(t)
	life := newAppService(h.posts, h.plats, nil)
	var mu sync.Mutex
	var questions int
	life.emit = func(name string, data any) {
		if _, ok := data.(QuitQuestion); ok {
			mu.Lock()
			questions++
			mu.Unlock()
		}
	}
	life.visible = func() bool { return true }
	exited := make(chan struct{})
	life.exit = func() { close(exited) }
	h.posts.mu.Lock()
	h.posts.pending = 2
	h.posts.mu.Unlock()
	life.restarting.Store(true)
	if life.shouldQuit() {
		t.Fatal("Wails was let quit before Myna's own shutdown")
	}
	select {
	case <-exited:
	case <-time.After(15 * time.Second):
		t.Fatal("a restart into an update did not quit")
	}
	mu.Lock()
	defer mu.Unlock()
	if questions != 0 {
		t.Fatalf("a restart asked %d times about scheduled posts", questions)
	}
}

func TestInstallAndRestartFromEachState(t *testing.T) {
	atVersion(t, "0.1.0")
	key := testKey(t)
	r := newRelease(t)
	r.publish(t, "0.1.1", "myna-0.1.1.bin", []byte("new"), key)
	ctx := context.Background()

	s, _, _ := newTestUpdates(t, r, selfUpdating)
	t.Cleanup(func() {
		if p := s.u.DownloadedPath(); p != "" {
			os.RemoveAll(filepath.Dir(p))
		}
	})
	restarts := 0
	s.restart = func(context.Context) error { restarts++; return nil }
	if st := s.installAndRestart(ctx); st.State != "restarting" || restarts != 1 {
		t.Fatalf("from idle: %+v, %d restarts", st, restarts)
	}
	if st := s.installAndRestart(ctx); st.State != "restarting" || restarts != 1 {
		t.Fatalf("asked again: %+v, %d restarts", st, restarts)
	}
	if st := s.Restart(); st.State != "restarting" || restarts != 1 {
		t.Fatalf("Restart while restarting: %+v, %d restarts", st, restarts)
	}

	apt := Install{Kind: "apt", Name: "apt (.deb)", Command: "sudo apt update && sudo apt install --only-upgrade myna"}
	a, _, _ := newTestUpdates(t, r, apt)
	if st := a.installAndRestart(ctx); st.State != "available" {
		t.Fatalf("apt: %+v", st)
	}

	_, other, _ := ed25519.GenerateKey(rand.Reader)
	bad := newRelease(t)
	bad.publish(t, "0.1.1", "myna-0.1.1.bin", []byte("new"), other)
	b, _, _ := newTestUpdates(t, bad, selfUpdating)
	if st := b.installAndRestart(ctx); st.State != "error" || st.Error == "" {
		t.Fatalf("bad signature: %+v", st)
	}
}

func TestRestartAlreadyUnderWayIsNotAFailure(t *testing.T) {
	atVersion(t, "0.1.0")
	key := testKey(t)
	r := newRelease(t)
	s, _, _ := newTestUpdates(t, r, selfUpdating)
	r.publish(t, "0.1.1", "myna-0.1.1.bin", []byte("new"), key)
	s.Check()
	t.Cleanup(func() { os.RemoveAll(filepath.Dir(s.u.DownloadedPath())) })
	var quits []bool
	s.quitting = func(on bool) { quits = append(quits, on) }
	s.restart = func(context.Context) error { return updater.ErrRestartPending }
	if st := s.Restart(); st.State != "restarting" || st.Error != "" || len(quits) != 1 || !quits[0] {
		t.Fatalf("%+v %v", st, quits)
	}
}

func TestUpdateCommandErrors(t *testing.T) {
	dir := t.TempDir()
	r := newRelease(t)
	r.mu.Lock()
	r.manifest = []byte("{not json")
	r.mu.Unlock()
	t.Setenv("MYNA_UPDATE_URL", r.url())
	code, v := runJSON(t, dir, "", "update", "check")
	if code != 1 || dig(v, "error", "code") != "update_failed" {
		t.Fatalf("a broken manifest: %d %v", code, v)
	}
	old := openApp
	openApp = func() error { return errors.New("no display") }
	t.Cleanup(func() { openApp = old })
	code, v = runJSON(t, dir, "", "update", "install")
	if code != 1 || dig(v, "error", "code") != "not_running" {
		t.Fatalf("install with Myna closed and no way to open it: %d %v", code, v)
	}
}

func TestRestartWaitSkipsPausedUploads(t *testing.T) {
	h := newHarness(t)
	if err := h.posts.PauseQueue(true); err != nil {
		t.Fatal(err)
	}
	p := h.publish(NewPost{Media: []string{h.media}, Title: "Held", Targets: []Target{{ID: "v", AccountID: "a-vid"}}})
	h.posts.tick()
	if got := status(h.post(p.ID), "v"); got != StatusWaiting {
		t.Fatalf("a paused queue let it go: %s", got)
	}
	if why := h.posts.restartWait(h.clock.Now()); why != "" {
		t.Fatalf("an upload held by a pause blocks the restart: %q", why)
	}
	release := h.hold()
	defer release()
	h.posts.PauseQueue(false)
	h.waitFor(p.ID, "the upload", func(p Post) bool { return status(p, "v") == StatusUploading })
	if why := h.posts.restartWait(h.clock.Now()); why == "" {
		t.Fatal("restarting during an upload")
	}
}
