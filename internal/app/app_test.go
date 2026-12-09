// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	koloid "github.com/ciranda-dev/kolo-id"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

func TestStartupStagesFollowTheRealSteps(t *testing.T) {
	h := newHarness(t)
	life := newAppService(h.posts, h.plats, nil)
	var mu sync.Mutex
	var heard []Stage
	life.emit = func(name string, data any) {
		mu.Lock()
		defer mu.Unlock()
		heard = append(heard, data.(Stage))
	}
	opened := false
	if err := life.opening(func() error {
		if got := life.Startup(); len(got) != 1 || got[0].Done {
			t.Errorf("while opening: %+v", got)
		}
		opened = true
		return nil
	}); err != nil || !opened {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		life.connections(context.Background(), 10*time.Second)
		close(done)
	}()
	time.Sleep(50 * time.Millisecond)
	if got := life.Startup(); got[len(got)-1] != (Stage{Stage: "connections", Text: "Checking your connections"}) {
		t.Fatalf("before the logins were checked: %+v", got)
	}
	close(h.plats.checked)
	<-done
	var got []string
	for _, s := range life.Startup() {
		got = append(got, s.Stage+":"+map[bool]string{true: "done", false: "start"}[s.Done])
	}
	want := "account:start account:done connections:start connections:done ready:done"
	if strings.Join(got, " ") != want || len(heard) != 5 {
		t.Fatalf("stages %v, events %d", got, len(heard))
	}
}

func TestQuitAsksFirstWhenWorkNeedsMyna(t *testing.T) {
	h := newHarness(t)
	life := newAppService(h.posts, h.plats, nil)
	var mu sync.Mutex
	var questions []QuitQuestion
	var steps []QuitStep
	life.emit = func(name string, data any) {
		mu.Lock()
		defer mu.Unlock()
		switch v := data.(type) {
		case QuitQuestion:
			questions = append(questions, v)
		case QuitStep:
			steps = append(steps, v)
		}
	}
	var visible atomic.Bool
	visible.Store(true)
	life.visible = visible.Load
	asked := ""
	life.ask = func(text string, quit func()) { asked = text }
	exited := make(chan struct{})
	life.exit = func() { close(exited) }
	h.posts.mu.Lock()
	h.posts.pending = 2
	h.posts.mu.Unlock()

	if life.shouldQuit() {
		t.Fatal("Wails was let quit before Myna's own shutdown")
	}
	time.Sleep(50 * time.Millisecond)
	life.Quit(false)
	mu.Lock()
	if len(questions) != 2 || questions[0].Text != "2 posts are scheduled and need Myna open. Quit anyway?" {
		t.Fatalf("questions %+v", questions)
	}
	mu.Unlock()
	visible.Store(false)
	life.Quit(false)
	if asked != "2 posts are scheduled and need Myna open. Quit anyway?" {
		t.Fatalf("native question %q", asked)
	}
	life.Quit(true)
	select {
	case <-exited:
	case <-time.After(15 * time.Second):
		t.Fatal("Myna did not exit")
	}
	if !life.shouldQuit() {
		t.Fatal("Wails was stopped after the shutdown")
	}
	mu.Lock()
	defer mu.Unlock()
	if last := steps[len(steps)-1]; !last.Done || last.Text != "Everything is saved." || steps[0].Text != "Saving your posts" {
		t.Fatalf("steps %+v", steps)
	}
}

func TestInfoAndNotificationsThatCannotStart(t *testing.T) {
	h := newHarness(t)
	dev := newDeviceService(h.posts.dir, h.store, h.posts.accounts, h.plats, h.posts, netConfig{bootstrap: []string{"203.0.113.5:7447"}})
	life := newAppService(h.posts, h.plats, dev)
	// Wails' Linux and Windows notifiers read the running app's name first, and a test has no app
	if runtime.GOOS == "darwin" {
		life.notes = notifications.New()
	}
	// the stages run on until the context ends: a context that never ends leaves them running into the next tests
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := life.ServiceStartup(ctx, application.ServiceOptions{}); err != nil {
		t.Fatalf("a notifications failure stopped the start: %v", err)
	}
	if err := life.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}
	i := life.Info()
	if i.Version == "" || i.OS != runtime.GOOS || i.DataFolder != h.posts.dir || i.Network != "own" || len(i.Nodes) != 1 || i.Sync {
		t.Fatalf("%+v", i)
	}
}

func TestClockTime(t *testing.T) {
	here := time.FixedZone("+07", 7*3600)
	at := time.Date(2026, 12, 1, 16, 0, 0, 0, time.UTC)
	for zone, want := range map[string]string{"": "Tue, Dec 1 at 23:00", "Asia/Bangkok": "Tue, Dec 1 at 23:00", "Asia/Dubai": "Tue, Dec 1 at 23:00 +07"} {
		if got := clockTime(at, here, zone); got != want {
			t.Errorf("%q: %q, want %q", zone, got, want)
		}
	}
}

func TestDataFolderIsMadePrivate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Myna")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	os.Chmod(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "device.key"), []byte("x"), 0o644)
	if err := secureData(dir); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]os.FileMode{dir: 0o700, filepath.Join(dir, "device.key"): 0o600} {
		if fi, err := os.Stat(path); err != nil || runtime.GOOS != "windows" && fi.Mode().Perm() != want {
			t.Errorf("%s: %v %v", path, fi.Mode(), err)
		}
	}
	if err := plainErr(fmt.Errorf("load: %w", koloid.ErrInsecureKeyFile)); err != errNotPrivate {
		t.Errorf("insecure key file: %v", err)
	}
}

func TestTrayState(t *testing.T) {
	now := time.Date(2026, 12, 6, 10, 0, 0, 0, time.Local)
	at := func(h time.Duration) *time.Time { v := now.Add(h * time.Hour); return &v }
	for _, c := range []struct {
		posts    []Post
		accounts []Account
		want     string
		active   bool
	}{
		{nil, nil, "All caught up", false},
		{[]Post{{Targets: []Target{{OwnerDevice: "me", Status: StatusUploading}, {OwnerDevice: "other", Status: StatusUploading}, {OwnerDevice: "me", Status: StatusPosting}}}},
			nil, "Uploading 2", true},
		{[]Post{{Approval: Approval{State: ApprovalAwaiting}}}, []Account{{Status: AccountNeedsReconnect}, {Status: AccountOK}},
			"1 waiting for review · 1 account to reconnect", true},
	} {
		m := trayState(c.posts, c.accounts, "me", now)
		if m.status != c.want || m.active != c.active {
			t.Errorf("got %q %v, want %q %v", m.status, m.active, c.want, c.active)
		}
	}

	posts := []Post{
		{ID: "late", Title: "Late", ScheduleAt: at(30), Targets: []Target{{Platform: "youtube", Status: StatusWaiting}}},
		{ID: "own", Title: "Own time", ScheduleAt: at(50), Targets: []Target{{Platform: "youtube", Status: StatusScheduled, ScheduleAt: at(2)}}},
		{ID: "past", Title: "Past", ScheduleAt: at(-1), Targets: []Target{{Platform: "youtube", Status: StatusWaiting}}},
		{ID: "soon", Title: "A title much longer than the tray menu has room for", ScheduleAt: at(1),
			Targets: []Target{{Platform: "youtube", Status: StatusWaiting}, {Platform: "tiktok", Status: StatusPublished}}},
		{ID: "week", Title: "Week", ScheduleAt: at(24 * 9), Targets: []Target{{Platform: "youtube", Status: StatusWaiting}}},
		{ID: "bad", Targets: []Target{{ID: "t1", OwnerDevice: "me", Status: StatusFailed}, {ID: "t2", OwnerDevice: "other", Status: StatusFailed}}},
	}
	m := trayState(posts, []Account{{Name: "Faz Sentido", Status: AccountNeedsReconnect}, {Status: AccountOK}}, "me", now)
	var ids, labels []string
	for _, p := range m.next {
		ids, labels = append(ids, p.id), append(labels, p.label)
	}
	if strings.Join(ids, " ") != "soon own late" {
		t.Errorf("next: %v", ids)
	}
	if want := "11:00 · YouTube · A title much longer than the tr…"; labels[0] != want {
		t.Errorf("label %q, want %q", labels[0], want)
	}
	if want := now.Add(30 * time.Hour).Format("Mon 15:04"); !strings.HasPrefix(labels[2], want) {
		t.Errorf("label %q, want it to start with %q", labels[2], want)
	}
	if len(m.failed) != 1 || m.failed[0] != (Ref{PostID: "bad", TargetID: "t1"}) {
		t.Errorf("failed: %v", m.failed)
	}
	if len(m.reconnect) != 1 || m.reconnect[0].Name != "Faz Sentido" {
		t.Errorf("reconnect: %v", m.reconnect)
	}
	if got := trayTime(now.Add(24*9*time.Hour), now); got != "15 Dec 10:00" {
		t.Errorf("trayTime: %q", got)
	}
}

func TestSyncText(t *testing.T) {
	for want, c := range map[string]struct {
		res *SyncResult
		err error
	}{
		"Nothing changed.": {res: &SyncResult{}},
		"New from YouTube: 12, Removed on TikTok: 1, Updated: 2. 1 account not checked: open Myna to see why.": {res: &SyncResult{
			ImportedOn: map[string]int{"youtube": 12}, RemovedOn: map[string]int{"tiktok": 1}, Changed: 2, Skipped: []SyncSkip{{}}}},
		"the posts could not be read": {err: errors.New("myna: the posts could not be read")},
	} {
		if got := syncText(c.res, c.err); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

// The fakes for browser tests are compiled only with the uitest tag, never into the app.
func TestTheBrowserTestFakesStayOutOfTheApp(t *testing.T) {
	files := func(tags ...string) string {
		out, err := exec.Command("go", append([]string{"list"}, append(tags, "-f", "{{join .GoFiles \" \"}}", ".")...)...).Output()
		if err != nil {
			t.Fatal(err)
		}
		return " " + strings.TrimSpace(string(out)) + " "
	}
	normal, tagged := files(), files("-tags", "uitest")
	for _, f := range []string{" uitest.go ", " endpoints_uitest.go "} {
		if strings.Contains(normal, f) || !strings.Contains(tagged, f) {
			t.Errorf("%s: normal build %v, uitest build %v", f, strings.Contains(normal, f), strings.Contains(tagged, f))
		}
	}
}
