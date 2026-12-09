// SPDX-License-Identifier: AGPL-3.0-only

package sync

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	kolodht "github.com/ciranda-dev/kolo-dht"
	koloid "github.com/ciranda-dev/kolo-id"
	kolosecure "github.com/ciranda-dev/kolo-secure"
	kolotransport "github.com/ciranda-dev/kolo-transport"
)

type memKeys struct {
	mu sync.Mutex
	m  map[string][]byte
}

func (k *memKeys) Save(name string, b []byte) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.m == nil {
		k.m = map[string][]byte{}
	}
	k.m[name] = append([]byte(nil), b...)
	return nil
}

func (k *memKeys) Load(name string) ([]byte, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	b, ok := k.m[name]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return append([]byte(nil), b...), nil
}

func (k *memKeys) Delete(name string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.m, name)
	return nil
}

// testNet is an in-process kolo-dht server on 127.0.0.1 and the devices of one person.
type testNet struct {
	t      *testing.T
	ctx    context.Context
	server string
	words  []string
	person *koloid.Identity
}

func generate(t *testing.T) *koloid.Identity {
	t.Helper()
	id, err := koloid.Generate()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func newTestNet(t *testing.T) *testNet {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	t.Cleanup(cancel)
	tc := &kolotransport.Config{MaxConnsPerIP: 100}
	server, err := kolodht.New(ctx, "127.0.0.1:0", generate(t), &kolodht.Config{Server: true, Secure: &kolosecure.Config{Transport: tc}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	phrase, err := koloid.GeneratePhrase()
	if err != nil {
		t.Fatal(err)
	}
	person, err := phrase.Person()
	if err != nil {
		t.Fatal(err)
	}
	tn := &testNet{t: t, ctx: ctx, server: server.Addr().(*net.UDPAddr).AddrPort().String(), words: phrase.Words(), person: person}
	phrase.Clear()
	return tn
}

// device is a node with what the test reads from it.
type device struct {
	*Node
	cfg    Config
	keys   *memKeys
	events chan Event
}

func (tn *testNet) config(name string, id *koloid.Identity, cert *koloid.DeviceCert) (Config, *memKeys, chan Event) {
	keys := &memKeys{}
	events := make(chan Event, 1024)
	base := tn.t.TempDir()
	if err := os.Chmod(base, 0o700); err != nil {
		tn.t.Fatal(err)
	}
	return Config{Dir: filepath.Join(base, "sync"), Identity: id, Cert: cert, CertPath: filepath.Join(base, "device.cert"), Keys: keys, Name: name,
		Bootstrap: []string{tn.server}, Listen: "127.0.0.1:0", Logger: slog.New(slog.NewTextHandler(logWriter{tn.t, name}, nil)),
		OnEvent: func(ev Event) {
			select {
			case events <- ev:
			default:
			}
		},
		tune: &tuning{lookup: time.Second, retryMin: 200 * time.Millisecond, retryMax: time.Second, maxConnsPerIP: 100}}, keys, events
}

func approverCert(t *testing.T, person, dev *koloid.Identity) *koloid.DeviceCert {
	t.Helper()
	offer, err := person.OfferDeviceCert(dev.PublicKey(), &koloid.IssueOptions{Serial: 1, Approver: true})
	if err != nil {
		t.Fatal(err)
	}
	cert, err := dev.AcceptDeviceCert(offer, person.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

func (tn *testNet) founder(name string, with ...func(*Config)) *device {
	t := tn.t
	t.Helper()
	id := generate(t)
	cfg, keys, events := tn.config(name, id, approverCert(t, tn.person, id))
	for _, f := range with {
		f(&cfg)
	}
	n, err := Create(tn.ctx, cfg, tn.person)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { n.Close() })
	if s := n.Status(); s.State != StateReady {
		t.Fatalf("founder %s after Create", s.State)
	}
	return &device{Node: n, cfg: cfg, keys: keys, events: events}
}

// fresh opens a new device that has no certificate yet.
func (tn *testNet) fresh(name string, with ...func(*Config)) *device {
	t := tn.t
	t.Helper()
	cfg, keys, events := tn.config(name, generate(t), nil)
	for _, f := range with {
		f(&cfg)
	}
	n, err := Open(tn.ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { n.Close() })
	return &device{Node: n, cfg: cfg, keys: keys, events: events}
}

// digits waits for the 12 digits the joining device shows.
func (tn *testNet) digits(d *device) string {
	tn.t.Helper()
	for {
		select {
		case ev := <-d.events:
			if ev.Kind == EventLink && ev.Step == "waiting" {
				return ev.Digits
			}
		case <-tn.ctx.Done():
			tn.t.Fatal("no digits")
		}
	}
}

// link links a new device to the account through approver and waits until it is ready.
func (tn *testNet) link(approver *device, name string, with ...func(*Config)) *device {
	t := tn.t
	t.Helper()
	d := tn.fresh(name, with...)
	inv, err := approver.NewDeviceInvite()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- d.Join(tn.ctx, inv.Link, name) }()
	digits := tn.digits(d)
	tn.eventually("request at the approver", func() bool { return len(approver.Pending()) > 0 })
	if err := approver.Approve(digits); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("join %s: %v", name, err)
	}
	d.mu.Lock()
	d.cfg.Cert = d.cert
	d.mu.Unlock()
	tn.settledMember(approver, d)
	return d
}

// request waits for the one request of a joining device at approver, and fails at once when the join ended first.
func (tn *testNet) request(approver *device, done chan error) {
	tn.t.Helper()
	tn.eventually("request", func() bool {
		select {
		case err := <-done:
			tn.t.Fatalf("join ended before its request arrived: %v", err)
		default:
		}
		return len(approver.Pending()) == 1
	})
}

// settledMember waits until the admission of d is settled at approver: from then on the writes of d are ordered after
// what it saw on every device.
func (tn *testNet) settledMember(approver, d *device) {
	tn.t.Helper()
	tn.eventually(d.cfg.Name+" settled as a member", func() bool {
		v := approver.currentBraid().Settled()
		defer v.Close()
		return isMember(v, d.id.PublicKey())
	})
}

// reopen closes a device and opens it again on the same folder and keychain.
func (tn *testNet) reopen(d *device) *device {
	t := tn.t
	t.Helper()
	d.Close()
	cfg := d.cfg
	n, err := Open(tn.ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { n.Close() })
	return &device{Node: n, cfg: cfg, keys: d.keys, events: d.events}
}

func (tn *testNet) eventually(what string, f func() bool) {
	tn.t.Helper()
	deadline := time.Now().Add(testTimeout)
	for !f() {
		if time.Now().After(deadline) || tn.ctx.Err() != nil {
			tn.t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (tn *testNet) put(d *device, key, value string) {
	tn.t.Helper()
	if err := d.Put(tn.ctx, key, []byte(value)); err != nil {
		tn.t.Fatalf("put %s: %v", key, err)
	}
}

// sees waits until d holds value under key; an empty value waits for the key to be gone.
func (tn *testNet) sees(d *device, key, value string) {
	tn.t.Helper()
	tn.eventually(d.cfg.Name+" sees "+key+"="+value, func() bool {
		got, err := d.Get(key)
		if value == "" {
			return errors.Is(err, ErrNotFound)
		}
		return err == nil && string(got) == value
	})
}

var testTimeout = 90 * time.Second

type logWriter struct {
	t    *testing.T
	name string
}

func (w logWriter) Write(b []byte) (int, error) {
	w.t.Log(w.name + ": " + string(b))
	return len(b), nil
}
