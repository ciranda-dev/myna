// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ciranda-dev/myna/internal/secret"
	"github.com/ciranda-dev/myna/internal/web"
)

// rotating is a platform whose refresh tokens work once: each refresh hands out a new one and voids the old one.
type rotating struct {
	fakePlatform
	tmu   sync.Mutex
	valid string
	n     int
	used  []string
	// onReject runs when a refresh is refused, as another device that rotated the token meanwhile
	onReject func()
}

func (r *rotating) Login(context.Context, Keys) (token, error) {
	r.tmu.Lock()
	defer r.tmu.Unlock()
	r.n++
	r.valid = fmt.Sprintf("r%d", r.n)
	return token{Access: "access", Refresh: r.valid}, nil
}

func (r *rotating) Refresh(_ context.Context, _ Keys, refresh string) (token, error) {
	r.tmu.Lock()
	defer r.tmu.Unlock()
	r.used = append(r.used, refresh)
	if refresh != r.valid {
		if r.onReject != nil {
			go r.onReject()
		}
		return token{}, &web.APIError{Status: 400, Reason: "invalid_grant", Message: "the refresh token was used already"}
	}
	r.n++
	r.valid = fmt.Sprintf("r%d", r.n)
	return token{Access: "access-" + r.valid, Refresh: r.valid}, nil
}

func (r *rotating) last() string {
	r.tmu.Lock()
	defer r.tmu.Unlock()
	return r.used[len(r.used)-1]
}

func useRotating(t *testing.T) *rotating {
	t.Helper()
	r := &rotating{fakePlatform: fakePlatform{d: Description{ID: "rot", Name: "Rot", Media: []string{"video"}, Schedule: ScheduleNone,
		Action: "post it on Rot", Refreshes: true, Links: true, LinkExample: "https://v.example.com/xxxxxxxxxx"}}}
	old := registered
	registered = []Platform{youtube{}, tiktok{}, r}
	t.Cleanup(func() { registered = old })
	return r
}

// testDevice is one computer of the person: its own data folder, services and sync, in this process.
type testDevice struct {
	t       *testing.T
	name    string
	dir     string
	store   *Store
	acc     *AccountService
	plats   *PlatformService
	posts   *PostService
	dev     *DeviceService
	privacy *PrivacyService
	links   chan LinkStep
	mu      sync.Mutex
	seen    []string
}

func newTestDevice(t *testing.T, name string) *testDevice {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "Myna")
	store := &Store{dir: filepath.Join(dir, "store")}
	acc := &AccountService{dir: dir, store: store}
	plats := newPlatformService(store, acc)
	posts := newPostService(store, dir, acc, plats)
	nc, err := netFromEnv(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	d := &testDevice{t: t, name: name, dir: dir, store: store, acc: acc, plats: plats, posts: posts, links: make(chan LinkStep, 64)}
	d.dev = newDeviceService(dir, store, acc, plats, posts, nc)
	d.dev.emit = d.record
	d.privacy = newPrivacyService(dir, acc, store)
	d.privacy.emit = d.record
	d.dev.privacy = d.privacy
	t.Cleanup(func() {
		posts.stop()
		posts.work.Wait()
		d.dev.close()
	})
	return d
}

func (d *testDevice) record(name string, data any) {
	d.mu.Lock()
	d.seen = append(d.seen, name)
	d.mu.Unlock()
	if s, ok := data.(LinkStep); ok && name == "devices:link" {
		select {
		case d.links <- s:
		default:
		}
	}
}

func (d *testDevice) heard(name string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Contains(d.seen, name)
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// linkDevice links a new device to the account of a, as the person does: an invite on a, the digits b shows typed on a.
func linkDevice(t *testing.T, a *testDevice, name string) *testDevice {
	t.Helper()
	defer func(start time.Time) { t.Logf("linking took %v", time.Since(start)) }(time.Now())
	b := newTestDevice(t, name)
	inv, err := a.dev.NewInvite()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(inv.Link, "myna://link/") || !strings.HasPrefix(inv.QR, "data:image/png;base64,") || time.Until(inv.ExpiresAt) > 10*time.Minute {
		t.Fatalf("invite %+v", inv)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := b.dev.Join(ctx, inv.Link, name)
		done <- err
	}()
	var digits string
	for digits == "" {
		select {
		case s := <-b.links:
			if s.Step == "waiting" {
				if s.Deadline == nil || s.Text == "" {
					t.Fatalf("waiting step %+v", s)
				}
				digits = s.Digits
			}
		case err := <-done:
			t.Fatalf("join ended before the digits: %v", err)
		case <-ctx.Done():
			t.Fatal("no digits")
		}
	}
	eventually(t, "the request on the first device", func() bool { return len(a.dev.Pending()) > 0 })
	if p := a.dev.Pending()[0]; p.Label == "" || p.Name != name {
		t.Fatalf("request %+v", p)
	}
	if err := a.dev.Approve("000000000000"); err == nil {
		t.Fatal("wrong digits were accepted")
	}
	if err := a.dev.Approve(digits[:4] + " " + digits[4:]); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("join: %v", err)
	}
	return b
}

func founder(t *testing.T) *testDevice {
	t.Helper()
	a := newTestDevice(t, "First")
	if _, err := a.acc.Create("Daniel"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the first device ready and online", func() bool {
		st := a.dev.Status()
		return st.Account == "ready" && st.Network == "online"
	})
	return a
}

func TestASecondDevicePostsWithTheLoginsOfTheFirst(t *testing.T) {
	fakeKeychain(t)
	rot := useRotating(t)
	a := founder(t)
	if _, err := a.plats.SetKeys("rot", "client", "secret"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	acct, err := a.plats.Connect(ctx, "rot")
	if err != nil {
		t.Fatal(err)
	}

	b := linkDevice(t, a, "Second")
	me, err := b.acc.Current()
	if err != nil || me == nil || me.Words != WordsElsewhere || me.Device == "" {
		t.Fatalf("linked device %+v %v", me, err)
	}
	if _, err := b.acc.ShowWords(""); !errors.Is(err, errWordsElsewhere) {
		t.Fatalf("words on the linked device: %v", err)
	}
	eventually(t, "the profile on the second device", func() bool {
		me, _ := b.acc.Current()
		return me.Name == "Daniel"
	})
	eventually(t, "the account on the second device", func() bool {
		all, _ := b.plats.Accounts()
		return len(all) == 1 && all[0].Connected
	})
	list, err := b.dev.Devices()
	if err != nil || len(list) != 2 {
		t.Fatalf("roster %+v %v", list, err)
	}

	media := writeTemp(t, "clip.mp4", tinyMP4(1080, 1920, false, false, false))
	p, err := b.posts.Publish(NewPost{Media: []string{media}, Title: "From the second device", Targets: []Target{{ID: "t", AccountID: acct.ID}}})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the post published from the second device", func() bool {
		got, err := b.posts.Post(p.ID)
		return err == nil && got.Targets[0].Status == StatusPublished
	})
	if rot.last() != "r1" {
		t.Fatalf("the second device refreshed with %s", rot.last())
	}

	eventually(t, "the rotated token on the first device", func() bool {
		v, _, _ := a.store.secret(tokenName(me.Person, acct.ID))
		return v == "r2"
	})
	if _, err := a.plats.access(ctx, acct.ID); err != nil || rot.last() != "r2" {
		t.Fatalf("first device: %v, used %s", err, rot.last())
	}
	eventually(t, "the token rotated on the first device, on the second", func() bool {
		v, _, _ := b.store.secret(tokenName(me.Person, acct.ID))
		return v == "r3"
	})
	b.plats.forgetTokens()
	if _, err := b.plats.access(ctx, acct.ID); err != nil || rot.last() != "r3" {
		t.Fatalf("second device: %v, used %s", err, rot.last())
	}
	eventually(t, "the token rotated on the second device, on the first", func() bool {
		v, _, _ := a.store.secret(tokenName(me.Person, acct.ID))
		return v == "r4"
	})
	if _, err := a.plats.access(ctx, acct.ID); err != nil || rot.last() != "r4" {
		t.Fatalf("first device again: %v, used %s", err, rot.last())
	}
	eventually(t, "the last token on the second device", func() bool {
		v, _, _ := b.store.secret(tokenName(me.Person, acct.ID))
		return v == "r5"
	})
	if !b.heard("accounts") {
		t.Fatalf("events on the second device: %v", b.seen)
	}
	if err := a.posts.PauseQueue(true); err != nil {
		t.Fatal(err)
	}
	if err := a.posts.SetAgentsMayApprove(true); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the second device to hear the queue paused and the agents setting", func() bool {
		return b.heard("queue") && b.heard("agents:approve") && b.posts.QueuePaused()
	})

	if err := b.acc.LogOut(); err != nil {
		t.Fatal(err)
	}
	if cur, _ := b.acc.Current(); cur != nil {
		t.Fatal("the second device still has the account")
	}
	time.Sleep(500 * time.Millisecond)
	all, err := a.plats.Accounts()
	if err != nil || len(all) != 1 || !all[0].Connected {
		t.Fatalf("first device after the second logged out: %+v %v", all, err)
	}
	if _, err := a.plats.access(ctx, acct.ID); err != nil {
		v, ver, serr := a.store.secret(tokenName(me.Person, acct.ID))
		t.Fatalf("the first device lost the login: %v (stored %q v%d %v, used %v, valid %s)", err, v, ver, serr, rot.used, rot.valid)
	}
	if _, err := a.posts.Post(p.ID); err != nil {
		t.Fatalf("the first device lost the post: %v", err)
	}
}

func TestARefreshWaitsForATokenRotatedOnAnotherDevice(t *testing.T) {
	fakeKeychain(t)
	rot := useRotating(t)
	a := founder(t)
	if _, err := a.plats.SetKeys("rot", "client", "secret"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	acct, err := a.plats.Connect(ctx, "rot")
	if err != nil {
		t.Fatal(err)
	}
	me, err := a.acc.Current()
	if err != nil {
		t.Fatal(err)
	}
	rot.tmu.Lock()
	rot.n++
	rot.valid = "r2"
	rot.onReject = func() { a.store.setSecret(tokenName(me.Person, acct.ID), "r2", 2) }
	rot.tmu.Unlock()
	if _, err := a.plats.access(ctx, acct.ID); err != nil || rot.last() != "r2" {
		t.Fatalf("refresh: %v, used %v", err, rot.used)
	}
	all, err := a.plats.Accounts()
	if err != nil || len(all) != 1 || !all[0].Connected {
		t.Fatalf("accounts %+v %v", all, err)
	}
}

func TestOnlyTheDeviceWithTheFileRunsThePost(t *testing.T) {
	fakeKeychain(t)
	rot := useRotating(t)
	a := founder(t)
	a.plats.SetKeys("rot", "client", "secret")
	acct, err := a.plats.Connect(context.Background(), "rot")
	if err != nil {
		t.Fatal(err)
	}
	b := linkDevice(t, a, "Second")
	gate := make(chan struct{})
	rot.set(func(ctx context.Context, j Job) (Result, error) {
		select {
		case <-gate:
			return fakeResult(j), nil
		case <-ctx.Done():
			return Result{}, ctx.Err()
		}
	}, nil)
	defer close(gate)
	changes, stop := b.posts.watch()
	defer stop()

	media := writeTemp(t, "clip.mp4", tinyMP4(1080, 1920, false, false, false))
	p, err := a.posts.Publish(NewPost{Media: []string{media}, Title: "Made on the first", Targets: []Target{{ID: "t", AccountID: acct.ID}}})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the upload on the first device, seen on the second", func() bool {
		got, err := b.posts.Post(p.ID)
		return err == nil && got.Targets[0].Status == StatusUploading
	})
	for range 5 {
		b.posts.tick()
	}
	if n := len(rot.calls()); n != 1 || b.posts.uploading() != 0 || a.posts.uploading() != 1 {
		t.Fatalf("uploads: %d calls, %d on the second, %d on the first", n, b.posts.uploading(), a.posts.uploading())
	}
	select {
	case got := <-changes:
		if got.ID != p.ID {
			t.Fatalf("watcher got %s", got.ID)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the second device did not hear of the post")
	}
	if err := b.posts.Retry(p.ID, "t"); err == nil || !strings.Contains(err.Error(), "computer that made") {
		t.Fatalf("retry on the second device: %v", err)
	}

	if err := b.posts.Cancel(context.Background(), p.ID, "t"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the first device to stop the upload", func() bool { return a.posts.uploading() == 0 })
	got, err := a.posts.Post(p.ID)
	if err != nil || got.Targets[0].Status != StatusCancelled {
		t.Fatalf("on the first device: %+v %v", got, err)
	}

	list, _ := a.dev.Devices()
	var first, second Device
	for _, d := range list {
		if d.This {
			first = d
		} else {
			second = d
		}
	}
	if err := a.dev.Rename(context.Background(), first.ID, "Studio"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the new name on the second device", func() bool {
		list, _ := b.dev.Devices()
		return slices.ContainsFunc(list, func(d Device) bool { return d.ID == first.ID && d.Name == "Studio" })
	})
	if err := a.dev.Remove(context.Background(), second.ID); err != nil {
		t.Fatal(err)
	}
	if !a.heard("devices:reconnect") {
		t.Fatal("no reconnect guidance after removing a device")
	}
	eventually(t, "the removed device to leave", func() bool { return b.heard("devices:removed") })
	if cur, _ := b.acc.Current(); cur != nil {
		t.Fatalf("the removed device kept the account: %+v", cur)
	}
	eventually(t, "the roster without the removed device", func() bool {
		list, _ := a.dev.Devices()
		return len(list) == 1
	})
}

func TestRestoredComputerBecomesAnApprover(t *testing.T) {
	kc := fakeKeychain(t)
	a := founder(t)
	me, _ := a.acc.Current()
	words := kc.get(me.Person)

	c := newTestDevice(t, "Restored")
	if _, err := c.acc.Restore("Daniel", words); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the restored computer let in", func() bool { return c.dev.Status().Account == "ready" })
	eventually(t, "the profile on the restored computer", func() bool {
		cur, _ := c.acc.Current()
		return cur != nil && cur.Name == "Daniel"
	})
	if _, err := c.dev.NewInvite(); err != nil {
		t.Fatalf("the restored computer cannot add devices: %v", err)
	}
	if _, err := c.dev.StartFresh("Daniel"); err == nil {
		t.Fatal("started fresh with the account already here")
	}
}

func TestRestoreWithNoOtherDeviceCanStartFresh(t *testing.T) {
	fakeKeychain(t)
	a := newTestDevice(t, "Alone")
	phrase := "abandon " + strings.Repeat("abandon ", 22) + "art"
	if _, err := a.acc.Restore("Daniel", phrase); err != nil {
		t.Fatal(err)
	}
	if st := a.dev.Status(); st.Account != "waiting" || !strings.Contains(st.Text, "Waiting") {
		t.Fatalf("status %+v", st)
	}
	if _, err := a.acc.SetName("Dani"); err == nil {
		t.Fatal("wrote to a state this computer is not part of yet")
	}
	me, err := a.dev.StartFresh("Daniel")
	if err != nil {
		t.Fatal(err)
	}
	if st := a.dev.Status(); st.Account != "ready" || me.Name != "Daniel" {
		t.Fatalf("after starting fresh %+v %+v", st, me)
	}
	if _, err := a.acc.SetName("Dani"); err != nil {
		t.Fatal(err)
	}
}

func TestShutdownIsBoundedWithAStuckUploadAndAStuckSync(t *testing.T) {
	fakeKeychain(t)
	rot := useRotating(t)
	a := founder(t)
	a.plats.SetKeys("rot", "client", "secret")
	acct, err := a.plats.Connect(context.Background(), "rot")
	if err != nil {
		t.Fatal(err)
	}
	b := linkDevice(t, a, "Second")
	eventually(t, "the second device syncing", func() bool { return a.dev.Status().Peers == 1 })
	b.dev.close()
	eventually(t, "the second device gone", func() bool { return a.dev.Status().Peers == 0 })

	stuck := make(chan struct{})
	defer close(stuck)
	rot.set(func(context.Context, Job) (Result, error) {
		<-stuck
		return Result{}, errors.New("stuck")
	}, nil)
	media := writeTemp(t, "clip.mp4", tinyMP4(1080, 1920, false, false, false))
	if _, err := a.posts.Publish(NewPost{Media: []string{media}, Title: "Stuck", Targets: []Target{{ID: "t", AccountID: acct.ID}}}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the upload", func() bool { return a.posts.uploading() == 1 })
	if a.dev.Status().Waiting == 0 {
		t.Fatal("no change waits for the other device")
	}

	life := newAppService(a.posts, a.plats, a.dev)
	life.limit = 2 * time.Second
	var heard []QuitStep
	life.emit = func(name string, data any) {
		if s, ok := data.(QuitStep); ok {
			heard = append(heard, s)
		}
	}
	released := false
	life.release = func() { released = true }
	start := time.Now()
	steps := life.shutdown()
	if took := time.Since(start); took > life.limit+time.Second {
		t.Fatalf("shutdown took %v", took)
	}
	var texts []string
	for _, s := range steps {
		texts = append(texts, s.Text)
	}
	got := strings.Join(texts, " | ")
	last := steps[len(steps)-1]
	for _, want := range []string{"Saving your posts", "Pausing 1 upload for next time", "Still pausing 1 upload", "Sending your last changes to your other devices"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in %s", want, got)
		}
	}
	if !last.Done || !strings.Contains(last.Text, "finishes 1 upload") || !strings.Contains(last.Text, "to your other devices next time") {
		t.Errorf("last step %+v", last)
	}
	if len(heard) != len(steps) || !released {
		t.Errorf("events %d of %d, released %v", len(heard), len(steps), released)
	}
}

func TestTheFirstStartWithSyncMovesTheRecordsAndSecrets(t *testing.T) {
	acc, kc2 := newService(t)
	me, err := acc.Create("Daniel")
	if err != nil {
		t.Fatal(err)
	}
	acc.store.Put("platform/youtube", keysRecord{ClientID: "client"})
	acc.store.Put("account/a1", Account{ID: "a1", Platform: "youtube", Name: "Channel", Connected: true})
	acc.store.Put("post/p1", Post{ID: "p1", Title: "Old post", OwnerDevice: me.Device})
	secret.Save(platformService, secretName(me.Person, "youtube"), "dev-secret")
	secret.Save(platformService, tokenName(me.Person, "a1"), "refresh-1")

	plats := newPlatformService(acc.store, acc)
	posts := newPostService(acc.store, acc.dir, acc, plats)
	nc, _ := netFromEnv(os.Getenv)
	dev := newDeviceService(acc.dir, acc.store, acc, plats, posts, nc)
	if err := dev.open(); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"post/p1.json", "account/a1.json", "profile.json", "platform/youtube.json"} {
		if _, err := os.Stat(filepath.Join(acc.store.dir, f)); !os.IsNotExist(err) {
			t.Errorf("%s left behind: %v", f, err)
		}
	}
	if _, err := os.Stat(filepath.Join(acc.store.dir, "version.json")); err != nil {
		t.Errorf("version: %v", err)
	}
	if kc2.get(tokenName(me.Person, "a1")) != "" || kc2.get(secretName(me.Person, "youtube")) != "" || kc2.get(me.Person) == "" {
		t.Errorf("keychain after the move: %v", kc2.items)
	}
	check := func() {
		t.Helper()
		var p Post
		if ok, err := acc.store.Get("post/p1", &p); !ok || err != nil || p.Title != "Old post" {
			t.Fatalf("post %+v %v %v", p, ok, err)
		}
		if v, _, err := acc.store.secret(tokenName(me.Person, "a1")); v != "refresh-1" || err != nil {
			t.Fatalf("token %q %v", v, err)
		}
		if _, k, err := plats.keys("youtube"); err != nil || k.Secret != "dev-secret" {
			t.Fatalf("keys %+v %v", k, err)
		}
		if cur, _ := acc.Current(); cur.Name != "Daniel" {
			t.Fatalf("profile %+v", cur)
		}
	}
	check()
	dev.close()
	if err := migrate(acc.dir, acc.store); err != nil {
		t.Fatal(err)
	}
	if err := dev.open(); err != nil {
		t.Fatal(err)
	}
	check()
	dev.close()
}

func TestNetworkModes(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	for _, c := range []struct {
		env    map[string]string
		want   netConfig
		failed bool
	}{
		{map[string]string{}, netConfig{}, false},
		{map[string]string{"MYNA_LOCAL": "1", "MYNA_BOOTSTRAP": "203.0.113.5:7447"}, netConfig{local: true}, false},
		{map[string]string{"MYNA_BOOTSTRAP": "127.0.0.1:7447"}, netConfig{bootstrap: []string{"127.0.0.1:7447"}, listen: "127.0.0.1:0"}, false},
		{map[string]string{"MYNA_BOOTSTRAP": " 203.0.113.5:7447, node.example.org:7447 "}, netConfig{bootstrap: []string{"203.0.113.5:7447", "node.example.org:7447"}}, false},
		{map[string]string{"MYNA_BOOTSTRAP": "203.0.113.5"}, netConfig{}, true},
		{map[string]string{"MYNA_BOOTSTRAP": "203.0.113.5:0"}, netConfig{}, true},
	} {
		got, err := netFromEnv(env(c.env))
		if (err != nil) != c.failed || fmt.Sprint(got) != fmt.Sprint(c.want) {
			t.Errorf("%v: %+v %v", c.env, got, err)
		}
	}
}
