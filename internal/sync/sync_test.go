// SPDX-License-Identifier: AGPL-3.0-only

package sync

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	koloid "github.com/ciranda-dev/kolo-id"
	invite "github.com/ciranda-dev/kolo-invite"
)

// (a) A creates the state, B is linked with the link and the right digits and sees everything.
func TestLinkSeesEverything(t *testing.T) {
	tn := newTestNet(t)
	a := tn.founder("a")
	tn.put(a, "profile", `{"name":"Daniel"}`)
	tn.put(a, "keys/youtube", `{"clientId":"x","clientSecret":"y"}`)
	tn.put(a, "post/1", `{"status":"scheduled"}`)
	b := tn.link(a, "b")
	tn.sees(b, "profile", `{"name":"Daniel"}`)
	tn.sees(b, "keys/youtube", `{"clientId":"x","clientSecret":"y"}`)
	items, err := b.List("post/")
	if err != nil || len(items) != 1 || items[0].Key != "post/1" {
		t.Fatalf("List = %v, %v", items, err)
	}
	tn.eventually("both devices in both rosters, with names", func() bool {
		da, _ := a.Devices()
		db, _ := b.Devices()
		return len(da) == 2 && len(db) == 2 && da[1].Name == "b" && db[1].Name == "a"
	})
	tn.eventually("A sees B online", func() bool { return a.Status().Connected == 1 })
}

func TestLinkRefusals(t *testing.T) {
	tn := newTestNet(t)
	a := tn.founder("a")
	if err := a.Approve("123 456 789 012"); !errors.Is(err, ErrWrongDigits) {
		t.Fatalf("Approve with no request = %v", err)
	}

	// wrong digits are refused, and the right ones still work
	b := tn.fresh("b")
	inv, err := a.NewDeviceInvite()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(inv.QR, []byte("\x89PNG")) || inv.Link != linkPrefix+inv.Code || time.Until(inv.ExpiresAt) < 9*time.Minute {
		t.Fatalf("invite %q expires %v", inv.Link, inv.ExpiresAt)
	}
	done := make(chan error, 1)
	go func() { done <- b.Join(tn.ctx, inv.Link, "b") }()
	digits := tn.digits(b)
	tn.request(a, done)
	if r := a.Pending()[0]; r.Name != "b" || r.Label != deviceKind()+" · "+r.Device[:6] {
		t.Fatalf("request %+v", r)
	}
	wrong := []byte(digits)
	wrong[0] = '0' + (wrong[0]-'0'+1)%10
	if err := a.Approve(string(wrong)); !errors.Is(err, ErrWrongDigits) {
		t.Fatalf("Approve with wrong digits = %v", err)
	}
	if err := a.Approve(digits); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	// a used link is refused
	c := tn.fresh("c")
	ctx, cancel := context.WithTimeout(tn.ctx, 30*time.Second)
	defer cancel()
	if err := c.Join(ctx, inv.Link, "c"); !errors.Is(err, invite.ErrUsedUp) {
		t.Fatalf("Join with a used link = %v", err)
	}

	// an expired link is refused
	a.cfg.tune.linkTTL = time.Second
	old, err := a.NewDeviceInvite()
	if err != nil {
		t.Fatal(err)
	}
	tn.eventually("link expired", func() bool { return time.Now().After(old.ExpiresAt.Add(time.Second)) })
	if err := c.Join(ctx, old.Link, "c"); !errors.Is(err, invite.ErrExpired) {
		t.Fatalf("Join with an expired link = %v", err)
	}

	// a denied request ends the link
	a.cfg.tune.linkTTL = 0
	inv, err = a.NewDeviceInvite()
	if err != nil {
		t.Fatal(err)
	}
	for len(c.events) > 0 {
		<-c.events
	}
	go func() { done <- c.Join(tn.ctx, inv.Link, "c") }()
	tn.digits(c)
	tn.request(a, done)
	if err := a.Deny(a.Pending()[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, invite.ErrDenied) {
		t.Fatalf("Join denied = %v", err)
	}

	// an ordinary device cannot link others
	if _, err := b.NewDeviceInvite(); !errors.Is(err, ErrNotApprover) {
		t.Fatalf("NewDeviceInvite on an ordinary device = %v", err)
	}
}

// (b) writes on either device reach the other, deletes stick, and concurrent writes of one key converge.
func TestWritesConverge(t *testing.T) {
	tn := newTestNet(t)
	a := tn.founder("a")
	b := tn.link(a, "b")
	watch := a.Watch(tn.ctx, "post/")
	tn.put(b, "post/1", "from b")
	tn.sees(a, "post/1", "from b")
	ch := <-watch
	if ch.Key != "post/1" || string(ch.Value) != "from b" || !ch.Remote {
		t.Fatalf("A watched %+v", ch)
	}
	tn.put(a, "post/2", "from a")
	tn.sees(b, "post/2", "from a")
	if ch := <-watch; ch.Key != "post/2" || ch.Remote {
		t.Fatalf("A watched its own write as %+v", ch)
	}
	if err := b.Delete(tn.ctx, "post/1"); err != nil {
		t.Fatal(err)
	}
	tn.sees(a, "post/1", "")
	if ch := <-watch; ch.Key != "post/1" || !ch.Deleted || !ch.Remote {
		t.Fatalf("A watched the delete as %+v", ch)
	}
	tn.put(a, "post/3", "x")
	tn.sees(b, "post/3", "x")
	if err := a.Delete(tn.ctx, "post/3"); err != nil {
		t.Fatal(err)
	}
	tn.sees(b, "post/3", "")
	tn.sees(a, "post/3", "")

	for i := range 5 {
		key := fmt.Sprintf("race/%d", i)
		errs := make(chan error, 2)
		go func() { errs <- a.Put(tn.ctx, key, []byte("a")) }()
		go func() { errs <- b.Put(tn.ctx, key, []byte("b")) }()
		for range 2 {
			if err := <-errs; err != nil {
				t.Fatal(err)
			}
		}
		tn.eventually("one value for "+key, func() bool {
			va, ea := a.Get(key)
			vb, eb := b.Get(key)
			return ea == nil && eb == nil && bytes.Equal(va, vb)
		})
	}
}

// (c) A is offline while B writes; A comes back and converges. (d) a third device.
func TestOfflineAndThirdDevice(t *testing.T) {
	tn := newTestNet(t)
	a := tn.founder("a")
	b := tn.link(a, "b")
	c := tn.link(a, "c")
	tn.put(c, "post/c", "from c")
	tn.sees(a, "post/c", "from c")
	tn.sees(b, "post/c", "from c")

	a.Close()
	tn.put(b, "post/b", "while a was away")
	tn.put(b, "profile", "new name")
	if err := b.Delete(tn.ctx, "post/c"); err != nil {
		t.Fatal(err)
	}
	tn.sees(c, "post/b", "while a was away")
	tn.sees(b, "post/c", "")
	tn.sees(c, "post/c", "")
	a = tn.reopen(a)
	tn.sees(a, "post/b", "while a was away")
	tn.sees(a, "profile", "new name")
	tn.sees(a, "post/c", "")
	tn.put(a, "post/a", "back")
	tn.sees(b, "post/a", "back")
	tn.sees(c, "post/a", "back")
	tn.eventually("three devices in the roster", func() bool {
		d, _ := c.Devices()
		return len(d) == 3
	})
}

// (e) the 24 words on a new computer bring the data key back at once and the state once another device is online,
// and make it an approver.
func TestRestoreFromWords(t *testing.T) {
	tn := newTestNet(t)
	a := tn.founder("a")
	tn.put(a, "profile", "restored")

	phrase, err := koloid.ParseWords(tn.words)
	if err != nil {
		t.Fatal(err)
	}
	person, err := phrase.Person()
	phrase.Clear()
	if err != nil {
		t.Fatal(err)
	}
	defer person.Clear()
	first, err := FirstDataKey(person)
	if err != nil {
		t.Fatal(err)
	}
	ak, _ := a.keys.Load(keyringName)
	held, _ := decodeKeys(ak)
	if len(held) != 1 || !bytes.Equal(held[0].key, first) {
		t.Fatal("the words do not give the first data key back")
	}

	id := generate(t)
	cfg, keys, events := tn.config("r", id, approverCert(t, person, id))
	r, err := Restore(tn.ctx, cfg, person)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	rk, _ := keys.Load(keyringName)
	if got, _ := decodeKeys(rk); len(got) != 1 || !bytes.Equal(got[0].key, first) {
		t.Fatal("Restore did not keep the first data key")
	}
	rd := &device{Node: r, cfg: cfg, keys: keys, events: events}
	tn.sees(rd, "profile", "restored")
	tn.eventually("the restored device is an admin", func() bool {
		b := r.currentBraid()
		return b != nil && r.isAdmin(b)
	})
	// it links devices itself, as an approver
	c := tn.link(rd, "c")
	tn.sees(c, "profile", "restored")
}

// (e) with no other device online, a restored computer waits and starts empty.
func TestRestoreAlone(t *testing.T) {
	tn := newTestNet(t)
	a := tn.founder("a")
	a.Close()
	phrase, _ := koloid.ParseWords(tn.words)
	person, err := phrase.Person()
	if err != nil {
		t.Fatal(err)
	}
	id := generate(t)
	cfg, _, _ := tn.config("r", id, approverCert(t, person, id))
	r, err := Restore(tn.ctx, cfg, person)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if s := r.Status(); s.State != StateWaiting {
		t.Fatalf("state %s", s.State)
	}
	if _, err := r.Get("profile"); !errors.Is(err, ErrNotReady) {
		t.Fatalf("Get = %v", err)
	}
	if err := r.Put(tn.ctx, "profile", nil); !errors.Is(err, ErrNotReady) {
		t.Fatalf("Put = %v", err)
	}
}

// (f) a removed device is refused and erases its copy, cannot read what is written after, and the others go on;
// a device that was offline gets the new key when it comes back.
func TestRemoveDevice(t *testing.T) {
	tn := newTestNet(t)
	a := tn.founder("a")
	b := tn.link(a, "b")
	c := tn.link(a, "c")
	tn.put(a, "keys/tiktok", "secret 1")
	tn.sees(b, "keys/tiktok", "secret 1")
	tn.sees(c, "keys/tiktok", "secret 1")
	bKeys := b.keySet()
	bDir := b.cfg.Dir
	c.Close()

	if err := b.RemoveDevice(tn.ctx, hexKey(a.id.PublicKey()), nil); !errors.Is(err, ErrNeedsWords) {
		t.Fatalf("an ordinary device removing an approver = %v", err)
	}
	if err := a.RemoveDevice(tn.ctx, hexKey(b.id.PublicKey()), nil); err != nil {
		t.Fatal(err)
	}
	tn.eventually("B erased", func() bool {
		_, err := os.Stat(bDir)
		_, kerr := b.keys.Load(keyringName)
		return errors.Is(err, fs.ErrNotExist) && errors.Is(kerr, fs.ErrNotExist)
	})
	removed := false
	for !removed {
		select {
		case ev := <-b.events:
			removed = ev.Kind == EventRemoved
		case <-tn.ctx.Done():
			t.Fatal("no removed event")
		}
	}

	tn.put(a, "keys/tiktok", "secret 2")
	braid := a.currentBraid()
	v := braid.View()
	raw, err := a.values.Get(v, []byte(appKey+"keys/tiktok"))
	v.Close()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := open(bKeys, appKey+"keys/tiktok", raw); !errors.Is(err, ErrNoKey) {
		t.Fatalf("the removed device opens a value written after: %v", err)
	}
	tn.eventually("old values re-sealed under the new key", func() bool {
		v := braid.View()
		defer v.Close()
		for _, raw := range a.values.Range(v, nil, nil) {
			if _, _, err := open(bKeys, "", raw); !errors.Is(err, ErrNoKey) {
				return false
			}
		}
		return true
	})
	devs, _ := a.Devices()
	if len(devs) != 2 {
		t.Fatalf("A lists %d devices", len(devs))
	}

	// C was offline: it gets the new key from A and keeps working
	c = tn.reopen(c)
	tn.sees(c, "keys/tiktok", "secret 2")
	tn.put(c, "post/c", "after")
	tn.sees(a, "post/c", "after")

	// B comes back with a fresh state and the old certificate: refused
	id := b.id
	cfg, _, events := tn.config("b2", id, b.cfg.Cert)
	again, err := Open(tn.ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	gone := false
	for !gone {
		select {
		case ev := <-events:
			gone = ev.Kind == EventRemoved
		case <-tn.ctx.Done():
			t.Fatal("the removed device was not told")
		}
	}
	tn.eventually("A syncs with C only", func() bool { return a.Status().Connected == 1 && !a.connected(id.PublicKey()) })
}

// (g) a device whose certificate is of another person is refused.
func TestOtherPersonRefused(t *testing.T) {
	tn := newTestNet(t)
	a := tn.founder("a")
	tn.put(a, "profile", "private")
	other := newTestNet(t)
	id := generate(t)
	cfg, _, _ := tn.config("x", id, approverCert(t, other.person, id))
	cfg.tune.topic = a.topic
	x, err := Restore(tn.ctx, cfg, other.person)
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	tn.eventually("X found A", func() bool {
		x.mu.Lock()
		defer x.mu.Unlock()
		return x.topicJoined && x.net == NetOnline
	})
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if x.currentBraid() != nil || a.Status().Connected != 0 {
			t.Fatal("a device of another person got in")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if d, _ := a.Devices(); len(d) != 1 {
		t.Fatalf("A lists %d devices", len(d))
	}
}

// (h) a rotating secret: the highest version wins and an older one never overwrites it.
func TestRotatingSecret(t *testing.T) {
	tn := newTestNet(t)
	a := tn.founder("a")
	b := tn.link(a, "b")
	if err := a.PutVersioned(tn.ctx, "token/tiktok", 1, []byte("t1")); err != nil {
		t.Fatal(err)
	}
	if err := a.PutVersioned(tn.ctx, "token/tiktok", 1, []byte("t1 again")); !errors.Is(err, ErrStale) {
		t.Fatalf("same version = %v", err)
	}
	tn.eventually("B has version 1", func() bool { v, _, err := b.GetVersioned("token/tiktok"); return err == nil && v == 1 })

	errs := make(chan error, 2)
	go func() { errs <- a.PutVersioned(tn.ctx, "token/tiktok", 2, []byte("from a")) }()
	go func() { errs <- b.PutVersioned(tn.ctx, "token/tiktok", 2, []byte("from b")) }()
	for range 2 {
		if err := <-errs; err != nil && !errors.Is(err, ErrStale) {
			t.Fatal(err)
		}
	}
	tn.eventually("one version 2 on both", func() bool {
		va, xa, ea := a.GetVersioned("token/tiktok")
		vb, xb, eb := b.GetVersioned("token/tiktok")
		return ea == nil && eb == nil && va == 2 && vb == 2 && bytes.Equal(xa, xb)
	})
	if err := b.PutVersioned(tn.ctx, "token/tiktok", 1, []byte("old")); !errors.Is(err, ErrStale) {
		t.Fatalf("older version = %v", err)
	}
	if err := b.PutVersioned(tn.ctx, "token/tiktok", 3, []byte("t3")); err != nil {
		t.Fatal(err)
	}
	tn.eventually("A has version 3", func() bool {
		v, x, err := a.GetVersioned("token/tiktok")
		return err == nil && v == 3 && string(x) == "t3"
	})
}

// (i) a dropped connection comes back by itself.
// While the founder settles, its view can briefly show an older value (kolo-braid v0.1.1): a versioned read never
// goes back.
func TestRotatingSecretNeverGoesBack(t *testing.T) {
	tn := newTestNet(t)
	a := tn.founder("a")
	b := tn.link(a, "b")
	const last = 60
	back := make(chan string, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		var seen uint64
		for seen < last && tn.ctx.Err() == nil {
			v, _, err := a.GetVersioned("token/x")
			if err == nil && v < seen {
				select {
				case back <- fmt.Sprintf("v%d after v%d", v, seen):
				default:
				}
			}
			seen = max(seen, v)
		}
	}()
	for v := uint64(1); v <= last; v++ {
		if v%2 == 0 {
			tn.put(a, fmt.Sprintf("post/%d", v), "x")
		}
		if err := b.PutVersioned(tn.ctx, "token/x", v, []byte(fmt.Sprint(v))); err != nil {
			t.Fatal(err)
		}
	}
	<-done
	select {
	case got := <-back:
		t.Fatalf("a versioned read went back: %s", got)
	default:
	}
}

func TestReconnect(t *testing.T) {
	tn := newTestNet(t)
	a := tn.founder("a")
	b := tn.link(a, "b")
	tn.eventually("syncing", func() bool { return a.Status().Connected == 1 })
	for range 2 {
		a.mu.Lock()
		p := a.peers[string(b.id.PublicKey())]
		a.mu.Unlock()
		if p == nil {
			t.Fatal("no connection to B")
		}
		p.conn.CloseWithError(0, "")
		tn.eventually("dropped", func() bool {
			a.mu.Lock()
			defer a.mu.Unlock()
			return a.peers[string(b.id.PublicKey())] != p
		})
		tn.put(b, "post/x", time.Now().String())
		want, _ := b.Get("post/x")
		tn.sees(a, "post/x", string(want))
	}
}

// (j) values are never in clear on disk.
func TestSealedOnDisk(t *testing.T) {
	tn := newTestNet(t)
	a := tn.founder("a")
	b := tn.link(a, "b")
	secret := "client-secret-7f3a9c41e2"
	tn.put(a, "keys/youtube", secret)
	tn.sees(b, "keys/youtube", secret)
	a.Close()
	b.Close()
	for _, dir := range []string{a.cfg.Dir, b.cfg.Dir} {
		filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(raw, []byte(secret)) || bytes.Contains(raw, []byte("7f3a9c41e2")) {
				t.Fatalf("%s holds the secret in clear", path)
			}
			return nil
		})
	}
}

func TestTooLarge(t *testing.T) {
	tn := newTestNet(t)
	a := tn.founder("a")
	if err := a.Put(tn.ctx, "photo", make([]byte, MaxValueSize+1)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("Put too large = %v", err)
	}
	if err := a.Put(tn.ctx, "photo", make([]byte, MaxValueSize)); err != nil {
		t.Fatalf("Put at the bound = %v", err)
	}
	if err := a.Put(tn.ctx, "", nil); !errors.Is(err, ErrBadKey) {
		t.Fatalf("Put with no key = %v", err)
	}
}

func TestALinkMadeByAraraStillWorks(t *testing.T) {
	tn := newTestNet(t)
	a := tn.founder("a")
	inv, err := a.NewDeviceInvite()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(inv.Link, "myna://link/") {
		t.Fatalf("link %q", inv.Link)
	}
	want, err := ParseLink(inv.Code)
	if err != nil {
		t.Fatal(err)
	}
	for _, link := range []string{inv.Link, "arara://link/" + inv.Code, " arara://link/" + inv.Code[:8] + "\n" + inv.Code[8:]} {
		if got, err := ParseLink(link); err != nil || got.String() != want.String() {
			t.Fatalf("%q: %v %v", link, got, err)
		}
	}
}
