// SPDX-License-Identifier: AGPL-3.0-only

package sync

import (
	"bytes"
	"errors"
	"net"
	"testing"

	koloid "github.com/ciranda-dev/kolo-id"
)

// A device restored from the words removes the founding device, which settled the state: it takes settlement over
// first, and the devices left go on.
func TestRemoveFounderWithWords(t *testing.T) {
	tn := newTestNet(t)
	a := tn.founder("a")
	b := tn.link(a, "b")
	phrase, _ := koloid.ParseWords(tn.words)
	person, err := phrase.Person()
	if err != nil {
		t.Fatal(err)
	}
	defer person.Clear()
	id := generate(t)
	cfg, keys, events := tn.config("r", id, approverCert(t, person, id))
	r, err := Restore(tn.ctx, cfg, person)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	rd := &device{Node: r, cfg: cfg, keys: keys, events: events}
	tn.settledMember(a, rd)
	tn.put(a, "profile", "p")
	tn.sees(rd, "profile", "p")
	tn.eventually("R is an admin", func() bool { return r.isAdmin(r.currentBraid()) })

	if err := r.RemoveDevice(tn.ctx, hexKey(a.id.PublicKey()), nil); !errors.Is(err, ErrNeedsWords) {
		t.Fatalf("removing an approver without the words = %v", err)
	}
	if err := r.RemoveDevice(tn.ctx, hexKey(a.id.PublicKey()), person); err != nil {
		t.Fatal(err)
	}
	tn.eventually("A erased", func() bool { _, err := a.keys.Load(keyringName); return err != nil })
	tn.put(b, "post/1", "after")
	tn.sees(rd, "post/1", "after")
	tn.put(rd, "post/2", "after")
	tn.sees(b, "post/2", "after")
	tn.eventually("R settles", func() bool {
		s := r.currentBraid().Status()
		return s.Seats == 1 && s.PendingConfig == nil && s.Tail < 64
	})
}

// Config.Local: the first app runs the entry node on 127.0.0.1 and the next one joins it.
func TestLocalNetwork(t *testing.T) {
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := pc.LocalAddr().(*net.UDPAddr).Port
	pc.Close()
	tn := newTestNet(t)
	local := func(name string, id *koloid.Identity, cert *koloid.DeviceCert) (Config, *memKeys, chan Event) {
		cfg, keys, events := tn.config(name, id, cert)
		cfg.Bootstrap, cfg.Listen, cfg.Local, cfg.LocalPort = nil, "", true, port
		return cfg, keys, events
	}
	id := generate(t)
	cfg, keys, events := local("a", id, approverCert(t, tn.person, id))
	n, err := Create(tn.ctx, cfg, tn.person)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { n.Close() })
	if n.host == nil {
		t.Fatal("the first app does not run the entry node")
	}
	a := &device{Node: n, cfg: cfg, keys: keys, events: events}
	tn.put(a, "profile", "local")
	cfg, keys, events = local("b", generate(t), nil)
	m, err := Open(tn.ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	if m.host != nil {
		t.Fatal("the second app runs an entry node too")
	}
	b := &device{Node: m, cfg: cfg, keys: keys, events: events}
	inv, err := a.NewDeviceInvite()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- b.Join(tn.ctx, inv.Link, "b") }()
	digits := tn.digits(b)
	tn.eventually("request", func() bool { return len(a.Pending()) == 1 })
	if err := a.Approve(digits); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	tn.sees(b, "profile", "local")
	if s := m.sw.Addr().(*net.UDPAddr); !s.IP.IsLoopback() {
		t.Fatalf("listening on %v", s)
	}
}

func TestFirstDataKeyFromWords(t *testing.T) {
	phrase, err := koloid.GeneratePhrase()
	if err != nil {
		t.Fatal(err)
	}
	words := phrase.Words()
	p1, _ := phrase.Person()
	again, _ := koloid.ParseWords(words)
	p2, _ := again.Person()
	k1, err1 := FirstDataKey(p1)
	k2, err2 := FirstDataKey(p2)
	if err1 != nil || err2 != nil || !bytes.Equal(k1, k2) || len(k1) != keySize {
		t.Fatal("the first data key is not the same from the same words")
	}
	if bytes.Contains(k1, p1.PublicKey()[:8]) {
		t.Fatal("the data key holds the person key")
	}
	other, _ := koloid.Generate()
	if k3, _ := FirstDataKey(other); bytes.Equal(k1, k3) {
		t.Fatal("two persons have the same data key")
	}
}

func TestSealBindsTheKeyName(t *testing.T) {
	k := dataKey{gen: 1, key: newKey()}
	keys := map[[32]byte]dataKey{keyID(k.key): k}
	raw, err := seal(k, "a:profile", 0, nil, []byte("hello"))
	if err != nil {
		t.Fatal(err)
	}
	if plain, env, err := open(keys, "a:profile", raw); err != nil || string(plain) != "hello" || env.gen != 1 {
		t.Fatalf("open = %q, %v", plain, err)
	}
	if _, _, err := open(keys, "a:other", raw); err == nil {
		t.Fatal("a value opens under another key name")
	}
	if _, _, err := open(map[[32]byte]dataKey{}, "a:profile", raw); !errors.Is(err, ErrNoKey) {
		t.Fatalf("open without the key = %v", err)
	}
	if bytes.Contains(raw, []byte("hello")) {
		t.Fatal("the value is in clear")
	}
	raw[len(raw)-1] ^= 1
	if _, _, err := open(keys, "a:profile", raw); err == nil {
		t.Fatal("a changed value opens")
	}
}

func TestRequestName(t *testing.T) {
	for _, name := range []string{"Daniel's  MacBook", "", "   ", string(bytes.Repeat([]byte("é"), 60))} {
		got := requestName(name)
		if len(got) > 64 || got != string(bytes.TrimSpace([]byte(got))) {
			t.Fatalf("requestName(%q) = %q", name, got)
		}
		if kind, _ := splitName(got); kind != deviceKind() {
			t.Fatalf("kind of %q = %q", got, kind)
		}
	}
}

func FuzzDecodeEnvelope(f *testing.F) {
	k := dataKey{gen: 3, key: newKey()}
	raw, _ := seal(k, "a:x", 7, nil, []byte("v"))
	f.Add(raw)
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, b []byte) {
		v, err := decodeEnvelope(b)
		if err == nil && !bytes.Equal(v.encode(), b) {
			t.Fatal("not canonical")
		}
	})
}

func FuzzDecodeKeys(f *testing.F) {
	f.Add(encodeKeys([]dataKey{{gen: 1, key: newKey()}, {gen: 2, key: newKey()}}))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, b []byte) {
		keys, err := decodeKeys(b)
		if err == nil && !bytes.Equal(encodeKeys(keys), b) {
			t.Fatal("not canonical")
		}
	})
}

func FuzzDecodeMsg(f *testing.F) {
	f.Add(msg{kind: msgHello, a: []byte("cert"), b: make([]byte, 32), flag: true}.encode())
	f.Add(msg{kind: msgKeys, a: encodeKeys([]dataKey{{gen: 1, key: newKey()}})}.encode())
	f.Fuzz(func(t *testing.T, b []byte) {
		m, err := decodeMsg(b)
		if err == nil && !bytes.Equal(m.encode(), b) {
			t.Fatal("not canonical")
		}
	})
}

func FuzzDecodeGenRecord(f *testing.F) {
	f.Add(genRecord{gen: 2, key: keyID(newKey()), excluded: [][]byte{make([]byte, 32)}}.encode())
	f.Fuzz(func(t *testing.T, b []byte) {
		r, err := decodeGenRecord(b)
		if err == nil && !bytes.Equal(r.encode(), b) {
			t.Fatal("not canonical")
		}
	})
}

func FuzzKVValue(f *testing.F) {
	f.Add([]byte("\x10kolo-braid/kv/v0\x01\x01k\x01v"))
	f.Fuzz(func(t *testing.T, b []byte) {
		kvValue(b)
	})
}
