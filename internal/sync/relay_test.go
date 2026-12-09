// SPDX-License-Identifier: AGPL-3.0-only

package sync

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"net"
	"net/netip"
	"slices"
	"sync"
	"testing"
	"time"

	kolodht "github.com/ciranda-dev/kolo-dht"
	kolorelay "github.com/ciranda-dev/kolo-relay"
	kolosecure "github.com/ciranda-dev/kolo-secure"
	koloswarm "github.com/ciranda-dev/kolo-swarm"
	kolotransport "github.com/ciranda-dev/kolo-transport"
)

// outOnly makes a device stand for one behind a network that lets nothing in: it accepts connections from the entry
// node only, so two such devices find each other but no direct connection between them works.
func (tn *testNet) outOnly(relays ...string) func(*Config) {
	return func(c *Config) {
		c.Relays = relays
		c.tune.accept = func(a netip.AddrPort) bool { return a.String() == tn.server }
		c.tune.punch = 3 * time.Second
		c.tune.unseen = 2 * time.Second
		c.tune.linkFind = 2 * time.Second
	}
}

// testRelay runs a kolo-relay on 127.0.0.1 that lets only the keys added to it reserve, as a person's own relay does.
type testRelay struct {
	addr string
	mu   sync.Mutex
	keys [][]byte
}

func newTestRelay(t *testing.T, ctx context.Context) *testRelay {
	t.Helper()
	r := &testRelay{}
	id := generate(t)
	srv, err := kolorelay.Listen(ctx, "127.0.0.1:0", id, &kolorelay.ServerConfig{
		AllowReserve: func(k ed25519.PublicKey) bool {
			r.mu.Lock()
			defer r.mu.Unlock()
			return slices.ContainsFunc(r.keys, func(b []byte) bool { return k.Equal(ed25519.PublicKey(b)) })
		},
		Secure: &kolosecure.Config{Transport: &kolotransport.Config{MaxConnsPerIP: 64, Datagrams: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	r.addr = srv.Addr().String() + "@" + hex.EncodeToString(id.PublicKey())
	return r
}

func (r *testRelay) allow(d *device) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.keys = append(r.keys, d.id.PublicKey())
}

func relayed(d *device) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, p := range d.peers {
		if _, ok := p.conn.(*kolorelay.Conn); ok {
			return true
		}
	}
	return false
}

func TestRelayWhenNoDirectPath(t *testing.T) {
	tn := newTestNet(t)
	relay := newTestRelay(t, tn.ctx)
	a := tn.founder("a", tn.outOnly(relay.addr))
	relay.allow(a)
	tn.eventually("a holds its relay", func() bool {
		st := a.Relays()
		return len(st) == 1 && st[0].Held
	})
	b := tn.link(a, "b", tn.outOnly(relay.addr))
	tn.put(a, "from-a", "1")
	tn.sees(b, "from-a", "1")
	tn.put(b, "from-b", "2")
	tn.sees(a, "from-b", "2")
	if !relayed(a) || !relayed(b) {
		t.Fatal("the devices synced, but not through the relay")
	}
	// b is not in the relay's list: it reaches a through a's reservation, and says why it holds none itself.
	tn.eventually("b's reservation refused", func() bool {
		st := b.Relays()
		return len(st) == 1 && !st[0].Held && st[0].Err == RelayNotAllowed
	})
}

func TestRelayUnusedWhenDirectWorks(t *testing.T) {
	tn := newTestNet(t)
	relay := newTestRelay(t, tn.ctx)
	with := func(c *Config) { c.Relays = []string{relay.addr} }
	a := tn.founder("a", with)
	relay.allow(a)
	b := tn.link(a, "b", with)
	relay.allow(b)
	tn.put(a, "k", "v")
	tn.sees(b, "k", "v")
	if relayed(a) || relayed(b) {
		t.Fatal("the devices went through the relay although they connect directly")
	}
}

func TestSureOnlyPastARecordsLife(t *testing.T) {
	now := time.Now()
	n := &Node{cfg: Config{tune: &tuning{}}, reach: map[string]*reachState{}, net: NetOnline, topicSince: now.Add(-time.Hour)}
	n.reach["b"] = &reachState{found: true, first: now.Add(-21 * time.Minute), last: now}
	if r := n.reachLocked("b", now); r == nil || r.State != ReachNoPath || r.Sure {
		t.Fatalf("21 minutes: %+v", r)
	}
	n.reach["b"].first = now.Add(-23 * time.Minute)
	if r := n.reachLocked("b", now); r == nil || !r.Sure {
		t.Fatalf("23 minutes: %+v", r)
	}
	// a device found once and not reported since is not called unseen: it may be offline or not, so nothing is said
	if r := n.reachLocked("b", now.Add(6*time.Minute)); r != nil {
		t.Fatalf("stale: %+v", r)
	}
	if r := n.reachLocked("c", now); r == nil || r.State != ReachUnseen {
		t.Fatalf("never found: %+v", r)
	}
	// a gap longer than noPathFresh starts a new run, so a stale record of a device that left never becomes Sure
	n.onSwarm(koloswarm.Event{Kind: koloswarm.Connected, Peer: nil, PublicKey: []byte{1}})
	if r := n.reachLocked(hex.EncodeToString([]byte{1}), now); r != nil {
		t.Fatalf("connected: %+v", r)
	}
}

func TestLinkSaysNoPath(t *testing.T) {
	tn := newTestNet(t)
	a := tn.founder("a", tn.outOnly())
	b := tn.fresh("b", tn.outOnly())
	inv, err := a.NewDeviceInvite()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(tn.ctx)
	defer cancel()
	go b.Join(ctx, inv.Link, "b")
	start := time.Now()
	tn.waitStep(b, "nopath", time.Minute, "notfound")
	t.Logf("no path said after %v", time.Since(start).Round(time.Second))
}

func TestLinkSaysNotFound(t *testing.T) {
	tn := newTestNet(t)
	a := tn.founder("a")
	other := newTestNet(t)
	b := other.fresh("b", other.outOnly())
	inv, err := a.NewDeviceInvite()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(tn.ctx)
	defer cancel()
	go b.Join(ctx, inv.Link, "b")
	tn.waitStep(b, "notfound", 30*time.Second)
}

func TestReachOfLinkedDevices(t *testing.T) {
	tn := newTestNet(t)
	a := tn.founder("a")
	b := tn.link(a, "b")
	block := tn.outOnly()
	block(&a.cfg)
	block(&b.cfg)
	a = tn.reopen(a)
	b = tn.reopen(b)
	start := time.Now()
	tn.eventually("a finds no path to b", func() bool {
		return slices.ContainsFunc(a.Status().Reach, func(r Reach) bool { return r.State == ReachNoPath && !r.Sure })
	})
	t.Logf("no path to b after %v", time.Since(start).Round(time.Second))

	// On a network where b never announced, a says b is not online rather than that the path is blocked.
	b.Close()
	a.Close()
	server, err := kolodht.New(tn.ctx, "127.0.0.1:0", generate(t), &kolodht.Config{Server: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	a.cfg.Bootstrap = []string{server.Addr().(*net.UDPAddr).AddrPort().String()}
	a = tn.reopen(a)
	tn.eventually("a says b is unseen", func() bool {
		r := a.Status().Reach
		return len(r) == 1 && r[0].State == ReachUnseen && r[0].Device == hex.EncodeToString(b.id.PublicKey())
	})
}

// waitStep waits for a link step, and fails on a step that must not come before it.
func (tn *testNet) waitStep(d *device, step string, within time.Duration, not ...string) {
	tn.t.Helper()
	deadline := time.After(within)
	for {
		select {
		case ev := <-d.events:
			if ev.Kind == EventLink && ev.Step == step {
				return
			}
			if ev.Kind == EventLink && slices.Contains(not, ev.Step) {
				tn.t.Fatalf("%q came before %q", ev.Step, step)
			}
		case <-deadline:
			tn.t.Fatalf("no %q step within %v", step, within)
		}
	}
}
