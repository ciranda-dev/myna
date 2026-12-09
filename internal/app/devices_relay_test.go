// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	koloid "github.com/ciranda-dev/kolo-id"
	kolorelay "github.com/ciranda-dev/kolo-relay"
	kolosecure "github.com/ciranda-dev/kolo-secure"
	kolotransport "github.com/ciranda-dev/kolo-transport"
	arsync "github.com/ciranda-dev/myna/internal/sync"
)

// loopbackRelay runs a kolo-relay on 127.0.0.1; allow nil lets every key reserve.
func loopbackRelay(t *testing.T, allow func(ed25519.PublicKey) bool) (addr, key string) {
	t.Helper()
	id, err := koloid.Generate()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	srv, err := kolorelay.Listen(ctx, "127.0.0.1:0", id, &kolorelay.ServerConfig{AllowReserve: allow,
		Secure: &kolosecure.Config{Transport: &kolotransport.Config{MaxConnsPerIP: 64, Datagrams: true}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	return srv.Addr().String(), hex.EncodeToString(id.PublicKey())
}

func TestParseRelay(t *testing.T) {
	key := strings.Repeat("ab", 32)
	for _, c := range []struct {
		addr, key, want string
		ok              bool
	}{
		{"203.0.113.7:7448", key, "203.0.113.7:7448@" + key, true},
		{" 203.0.113.7:7448@" + key + " ", "", "203.0.113.7:7448@" + key, true},
		{"relay.example.org:443", strings.ToUpper(key), "relay.example.org:443@" + key, true},
		{"203.0.113.7", key, "", false},
		{"203.0.113.7:7448", "abcd", "", false},
		{"[2001:db8::1]:7448", key, "", false},
		{"", "", "", false},
	} {
		r, err := parseRelay(c.addr, c.key)
		if (err == nil) != c.ok || r.String() != c.want {
			t.Errorf("parseRelay(%q, %q) = %q, %v", c.addr, c.key, r, err)
		}
		if err != nil && toWire(err).Code != "bad_relay" {
			t.Errorf("%q: code %q", c.addr, toWire(err).Code)
		}
	}
}

func TestReachHint(t *testing.T) {
	devs := []arsync.Device{{ID: "a", This: true}, {ID: "b", Name: "Studio", Kind: "Windows"}}
	st := func(r ...arsync.Reach) arsync.Status { return arsync.Status{Devices: devs, Reach: r} }
	for _, c := range []struct {
		st      arsync.Status
		relay   bool
		problem string
		hint    string
	}{
		{st(), false, "", ""},
		{st(arsync.Reach{Device: "b", State: arsync.ReachNoPath, Sure: true}), false, "no_path", noPathSure},
		{st(arsync.Reach{Device: "b", State: arsync.ReachNoPath}), false, "no_path", fmt.Sprintf(noPathIf, "Studio")},
		{st(arsync.Reach{Device: "b", State: arsync.ReachNoPath, Sure: true}), true, "no_path", noPathRelaySure},
		{st(arsync.Reach{Device: "b", State: arsync.ReachNoPath}), true, "no_path", fmt.Sprintf(noPathRelayIf, "Studio")},
		{st(arsync.Reach{Device: "b", State: arsync.ReachUnseen}), false, "unseen", fmt.Sprintf(unseenHint, "Studio")},
		{st(arsync.Reach{Device: "b", State: arsync.ReachNoPath}, arsync.Reach{Device: "a", State: arsync.ReachNoPath, Sure: true}), false, "no_path", noPathSure},
		{arsync.Status{Devices: devs, Connected: 1, Reach: []arsync.Reach{{Device: "b", State: arsync.ReachUnseen}}}, false, "", ""},
	} {
		if p, h := reachHint(c.st, c.relay); p != c.problem || h != c.hint {
			t.Errorf("%+v relay %v: %q %q", c.st.Reach, c.relay, p, h)
		}
	}
	if noPathSure != "Your devices cannot reach each other directly: both networks block it. Try them on the same Wi-Fi, or add your own relay." {
		t.Fatal("the owner's sentence changed")
	}
}

func TestTheRelayFollowsTheAccount(t *testing.T) {
	fakeKeychain(t)
	addr, key := loopbackRelay(t, nil)
	a := founder(t)
	b := linkDevice(t, a, "Second")
	ctx := context.Background()
	if _, err := a.dev.SetRelay(ctx, "nope", ""); toWire(err).Code != "bad_relay" {
		t.Fatalf("a bad relay: %v", err)
	}
	info, err := a.dev.SetRelay(ctx, addr+"@"+key, "")
	if err != nil {
		t.Fatal(err)
	}
	if info.Relay == nil || info.Relay.String() != addr+"@"+key || info.Sees != relaySees || len(info.Devices) != 2 || info.ThisDevice == "" {
		t.Fatalf("relay %+v", info)
	}
	eventually(t, "the first device holds a place at its relay", func() bool {
		i, _ := a.dev.Relay()
		return i.Status == "ok"
	})
	eventually(t, "the second device uses the same relay", func() bool { return loadRelay(b.dir).String() == addr+"@"+key })
	eventually(t, "the second device holds a place too", func() bool {
		i, _ := b.dev.Relay()
		return i.Status == "ok"
	})
	eventually(t, "the devices sync again after the restarts", func() bool { return a.dev.Status().Peers == 1 && b.dev.Status().Peers == 1 })
	test, err := a.dev.TestRelay(ctx, "", "")
	if err != nil || !test.OK || test.Status != "warn" || !strings.Contains(test.Text, "any key") {
		t.Fatalf("test of an open relay: %+v %v", test, err)
	}
	// a device that was closed while the relay was removed drops it once it is back, and does not share it again
	a.dev.close()
	if _, err := b.dev.RemoveRelay(ctx); err != nil {
		t.Fatal(err)
	}
	if loadRelay(a.dir).Address == "" {
		t.Fatal("the closed device changed")
	}
	if err := a.dev.open(); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the device that was away dropped the relay", func() bool { return loadRelay(a.dir).Address == "" })
	eventually(t, "the two sync again", func() bool { return a.dev.Status().Peers == 1 })
	for _, d := range []*testDevice{a, b} {
		var r RelaySetting
		if ok, err := d.store.Get("relay", &r); err != nil || !ok || r.Address != "" || loadRelay(d.dir).Address != "" {
			t.Fatalf("%s: record %v %+v %v, file %q", d.name, ok, r, err, loadRelay(d.dir))
		}
	}
}

func TestNotifiedOnceWhileBlocked(t *testing.T) {
	var got []string
	d := &DeviceService{notify: func(title, body string) { got = append(got, body) }}
	sure := SyncStatus{Problem: arsync.ReachNoPath, Hint: noPathSure}
	unsure := SyncStatus{Problem: arsync.ReachNoPath, Hint: fmt.Sprintf(noPathIf, "Studio")}
	for _, st := range []SyncStatus{unsure, sure, sure, unsure, sure, {}, sure} {
		d.notifyNoPath(st)
	}
	if len(got) != 2 || got[0] != noPathSure {
		t.Fatalf("notified %q", got)
	}
}

func TestALinkTriedAgainWaitsForTheOneCancelled(t *testing.T) {
	fakeKeychain(t)
	a := founder(t)
	inv, err := a.dev.NewInvite()
	if err != nil {
		t.Fatal(err)
	}
	a.dev.close()
	b := newTestDevice(t, "Second")
	ctx1, cancel1 := context.WithCancel(context.Background())
	first := make(chan error, 1)
	go func() {
		_, err := b.dev.Join(ctx1, inv.Link, "Second")
		first <- err
	}()
	time.Sleep(time.Second)
	cancel1()
	ctx2, cancel2 := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel2()
	if _, err := b.dev.Join(ctx2, inv.Link, "Second"); !errors.Is(err, errCancelled) {
		t.Fatalf("second try: %v", err)
	}
	if err := <-first; !errors.Is(err, errCancelled) {
		t.Fatalf("first try: %v", err)
	}
}

func TestRelayCommandKeepsAnAccountItCannotRead(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "account.json"), []byte("{not json"), 0o600)
	os.WriteFile(filepath.Join(dir, "device.cert"), []byte("cert"), 0o600)
	os.MkdirAll(filepath.Join(dir, "sync"), 0o700)
	if code, _ := runJSON(t, dir, "", "relay", "set", "203.0.113.7:7448@"+strings.Repeat("ab", 32)); code == 0 {
		t.Fatal("the relay was set beside an account Myna cannot read")
	}
	for _, name := range []string{"device.cert", "sync"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestRelayTestAnswers(t *testing.T) {
	addr, key := loopbackRelay(t, func(ed25519.PublicKey) bool { return false })
	d := &DeviceService{dir: t.TempDir()}
	ctx := context.Background()
	if _, err := d.TestRelay(ctx, "", ""); toWire(err).Code != "no_relay" {
		t.Fatalf("nothing to test: %v", err)
	}
	got, err := d.TestRelay(ctx, addr, key)
	if err != nil || !got.OK || got.Status != "ok" {
		t.Fatalf("a relay for listed keys only: %+v %v", got, err)
	}
	if got, _ := d.TestRelay(ctx, addr, strings.Repeat("ab", 32)); got.OK || !strings.Contains(got.Text, "not with that key") {
		t.Fatalf("a wrong key: %+v", got)
	}
}

func TestRelayCommandsWithoutAnAccount(t *testing.T) {
	addr, key := loopbackRelay(t, func(ed25519.PublicKey) bool { return false })
	dir := t.TempDir()
	if code, v := runJSON(t, dir, "", "relay", "set", addr, key); code != 0 || v["relay"] == nil {
		t.Fatalf("set: %d %v", code, v)
	}
	code, v := runJSON(t, dir, "", "relay", "show")
	if code != 0 || v["relay"].(map[string]any)["address"] != addr || v["sees"] != relaySees || len(v["thisDevice"].(string)) != 64 {
		t.Fatalf("show: %d %v", code, v)
	}
	// the key shown for the relay's list is the one the computer links with, on every try
	id, err := linkKey(dir)
	if err != nil || hex.EncodeToString(id.PublicKey()) != v["thisDevice"] {
		t.Fatalf("link key %v: %v", id, err)
	}
	if code, v := runJSON(t, dir, "", "relay", "test"); code != 0 || v["ok"] != true {
		t.Fatalf("test: %d %v", code, v)
	}
	if code, v := runJSON(t, dir, "", "relay", "remove"); code != 0 || v["relay"] != nil {
		t.Fatalf("remove: %d %v", code, v)
	}
	if code, v := runJSON(t, dir, "", "relay", "set", "203.0.113.7"); code != 1 || errorCode(v) != "bad_relay" {
		t.Fatalf("a bad relay: %d %v", code, v)
	}
}
