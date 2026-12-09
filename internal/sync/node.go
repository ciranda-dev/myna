// SPDX-License-Identifier: AGPL-3.0-only

// Package sync keeps the state of one person the same on all of their devices: a key-value map sealed with a data key
// only those devices hold, replicated with kolo-braid, the roster of devices, linking a new device and removing one.
package sync

import (
	"bufio"
	"cmp"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	kolobraid "github.com/ciranda-dev/kolo-braid"
	"github.com/ciranda-dev/kolo-braid/devices"
	"github.com/ciranda-dev/kolo-braid/kv"
	kolocodec "github.com/ciranda-dev/kolo-codec"
	kolodht "github.com/ciranda-dev/kolo-dht"
	koloid "github.com/ciranda-dev/kolo-id"
	invite "github.com/ciranda-dev/kolo-invite"
	kolosecure "github.com/ciranda-dev/kolo-secure"
	kolostore "github.com/ciranda-dev/kolo-store"
	koloswarm "github.com/ciranda-dev/kolo-swarm"
	kolotransport "github.com/ciranda-dev/kolo-transport"
)

// The arara tags predate the rename to Myna: devices meet and sync on them.
const (
	appTag           = "arara/sync/v1+id0.1.0"
	topicTag         = "arara/sync/topic/v1"
	keyringName      = "data-keys"
	defaultLocalPort = 7462
	defaultLookup    = time.Minute
	retryMin         = 2 * time.Second
	retryMax         = 30 * time.Second
	defaultLinkTTL   = 10 * time.Minute
	devicePendingTTL = 2 * time.Minute
	resealEvery      = 30 * time.Second
	admitWait        = 2 * time.Minute
	applyWait        = 5 * time.Second
	staleWait        = 2 * time.Second
	handoverWait     = time.Minute
	helloWait        = 30 * time.Second
	writeWait        = 30 * time.Second
	removedLinger    = 5 * time.Second
	maxTail          = 1 << 16
	maxPendingKeys   = 16
	maxLocal         = 4096
	codeRemoved      = 4
)

var (
	ErrNotReady    = errors.New("sync: this device is not part of the account yet")
	ErrNoKey       = errors.New("sync: the data key for this value has not arrived yet")
	ErrTooLarge    = errors.New("sync: value too large")
	ErrNotFound    = errors.New("sync: not found")
	ErrStale       = errors.New("sync: a newer version is already stored")
	ErrNotApplied  = errors.New("sync: written, but not applied yet")
	ErrNotApprover = errors.New("sync: only a device that can approve devices may do this")
	ErrNeedsWords  = errors.New("sync: removing a device that can approve needs the 24 words")
	ErrWrongDigits = errors.New("sync: the digits match no device asking to join")
	ErrRemoved     = errors.New("sync: this device was removed")
	ErrLinked      = errors.New("sync: this device is already linked")
	ErrBadKey      = errors.New("sync: a key is 1 to 1024 bytes")
	ErrClosed      = errors.New("sync: closed")
)

// Keyring keeps secrets in the system keychain.
type Keyring interface {
	Save(name string, secret []byte) error
	// Load returns an error matching fs.ErrNotExist when nothing is saved under name.
	Load(name string) ([]byte, error)
	Delete(name string) error
}

// Config is what a Node needs. The package creates no account: the main package creates the device key and its
// certificate and passes them here.
type Config struct {
	// Dir is the package's own folder. It is erased when this device learns it was removed.
	Dir      string
	Identity *koloid.Identity
	// Cert is nil on a new device until Join, which saves the certificate it receives at CertPath.
	Cert     *koloid.DeviceCert
	CertPath string
	Keys     Keyring
	// Name is this device's name in the roster.
	Name string
	// Bootstrap lists the entry nodes (host:port) of your own network; none means the public network.
	Bootstrap []string
	// Local keeps everything on 127.0.0.1: the first app that starts runs the entry node on LocalPort (default 7462).
	Local     bool
	LocalPort int
	// Relays are kolo-relays (host:port@key) used when a direct connection fails.
	Relays []string
	// Listen is the local IPv4 address, by default 0.0.0.0:0, or 127.0.0.1:0 with Local.
	Listen string
	// OnEvent is called on one goroutine of its own and must return quickly.
	OnEvent func(Event)
	Logger  *slog.Logger

	tune *tuning
}

// tuning shortens the waits in tests.
type tuning struct {
	lookup, retryMin, retryMax, linkTTL time.Duration
	unseen, linkFind, punch             time.Duration
	maxConnsPerIP                       int
	topic                               koloswarm.Topic
	// accept filters inbound connections, to stand for a network that lets nothing in.
	accept func(netip.AddrPort) bool
}

// Event kinds.
const (
	EventLink     = "link"     // Step: looking, found, waiting (Digits, Deadline), approved, receiving, done; request and joined on the approver; notfound and nopath while looking
	EventRequests = "requests" // the list of devices asking to join changed
	EventStatus   = "status"   // Status changed
	EventRemoved  = "removed"  // this device was removed from the account and erased what it kept
	EventError    = "error"    // something failed in the background; the node goes on
)

type Event struct {
	Kind     string
	Step     string
	Digits   string
	Deadline time.Time
	Device   string
	Err      error
}

var (
	valuesPrefix = []byte("v/")
	rosterPrefix = []byte("d/")
	genPrefix    = []byte("g/")
	genCurrent   = []byte("gc")
)

// Keys of the kv map: the app's values under "a:", device names under "d:".
const (
	appKey  = "a:"
	nameKey = "d:"
)

type Node struct {
	cfg    Config
	id     *koloid.Identity
	db     kolostore.Backend
	roster *devices.Store
	values *kv.Store
	inv    *invite.Inviter
	sw     *koloswarm.Swarm
	host   *kolodht.Node
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	events chan Event
	dirty  chan struct{}

	closeOnce, eraseOnce sync.Once
	closeErr             error

	joinMu  sync.Mutex
	joining *kolobraid.Joining

	mu           sync.Mutex
	closed       bool
	removed      bool
	founder      bool
	cert         *koloid.DeviceCert
	person       ed25519.PublicKey
	topic        koloswarm.Topic
	topicJoined  bool
	braid        *kolobraid.Braid
	ready        chan struct{}
	keyReady     chan struct{}
	change       chan struct{}
	keys         map[[32]byte]dataKey
	pendingKeys  []pendingKeys
	peers        map[string]*peer
	reconnecting map[string]bool
	admitting    map[string]bool
	excludeNow   map[string]bool
	lastSync     map[string]time.Time
	net          string
	unsent       int
	requests     map[invite.RequestID]LinkRequest
	inviteTopics map[koloswarm.Topic]time.Time
	joinWait     *joinWait
	watchers     []*watcher
	seen         map[string]seenValue
	primed       bool
	local        map[[32]byte]bool
	localDel     map[string]bool
	versions     map[string]uint64
	naming       bool
	resealing    bool
	lastStatus   string
	reach        map[string]*reachState
	relays       map[string]RelayState
	topicSince   time.Time
}

type pendingKeys struct {
	from ed25519.PublicKey
	keys []dataKey
}

type peer struct {
	key    ed25519.PublicKey
	addr   netip.AddrPort
	conn   koloswarm.Conn
	m      *mux
	out    chan msg
	ctx    context.Context
	cancel context.CancelFunc

	mu       sync.Mutex
	cert     *koloid.DeviceCert
	group    []byte
	admin    bool
	joinSent bool
	welcomed bool
	removed  bool
	syncing  bool
	keysSent [32]byte
}

func (p *peer) send(m msg) {
	select {
	case p.out <- m:
	default:
		p.conn.CloseWithError(codeBad, "")
	}
}

// Open starts the node on the state kept in cfg.Dir: a device of the account, a device that waits to be let in by
// another one (after Join or Restore), or, when cfg.Cert is nil, a new device that can only Join.
func Open(ctx context.Context, cfg Config) (*Node, error) {
	n, err := newNode(cfg)
	if err != nil {
		return nil, err
	}
	b, err := kolobraid.Open(ctx, n.id, n.braidOptions())
	switch {
	case err == nil:
	case errors.Is(err, kolobraid.ErrNotFound):
		b = nil
	default:
		n.db.Close()
		return nil, err
	}
	return n, n.start(b)
}

// Create makes the state of the first device of a person: cfg.Cert must be an approver certificate the person key
// issued. The first data key is derived from the person key and saved in the keychain.
func Create(ctx context.Context, cfg Config, person *koloid.Identity) (*Node, error) {
	if err := checkPerson(cfg, person); err != nil {
		return nil, err
	}
	if _, err := os.Stat(filepath.Join(cfg.Dir, "state")); err == nil {
		return nil, errors.New("sync: this folder already holds a state")
	}
	key, err := FirstDataKey(person)
	if err != nil {
		return nil, err
	}
	n, err := newNode(cfg)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*Node, error) {
		n.db.Close()
		os.RemoveAll(filepath.Join(cfg.Dir, "state"))
		return nil, err
	}
	if _, err := n.addKeys([]dataKey{{gen: 1, key: key}}); err != nil {
		return fail(err)
	}
	if err := n.db.Put([]byte("m/founder"), []byte{1}); err != nil {
		return fail(err)
	}
	n.founder = true
	b, err := kolobraid.Create(ctx, n.id, kolobraid.GroupConfig{App: appTag}, n.braidOptions())
	if err != nil {
		return fail(err)
	}
	if err := n.roster.Record(ctx, b, cfg.Cert); err != nil {
		b.Close()
		return fail(err)
	}
	if _, err := b.Append(ctx, genRecord{gen: 1, key: keyID(key)}.encode()); err != nil {
		b.Close()
		return fail(err)
	}
	// a device of the person is admitted only once the person is anchored in the settled roster
	for {
		v := b.Settled()
		ok, err := n.roster.Anchored(v, person.PublicKey(), n.id.PublicKey())
		v.Close()
		if err == nil && ok {
			break
		}
		if _, err := b.Next(ctx); err != nil {
			b.Close()
			return fail(err)
		}
	}
	return n, n.start(b)
}

// Restore starts a new computer from the 24 words: cfg.Cert must be an approver certificate the person key issued for
// this device. The first data key comes back at once; the state arrives once another device of the person is online
// and lets this one in, and the keys of later generations with it.
func Restore(ctx context.Context, cfg Config, person *koloid.Identity) (*Node, error) {
	if err := checkPerson(cfg, person); err != nil {
		return nil, err
	}
	key, err := FirstDataKey(person)
	if err != nil {
		return nil, err
	}
	n, err := newNode(cfg)
	if err != nil {
		return nil, err
	}
	if _, err := n.addKeys([]dataKey{{gen: 1, key: key}}); err != nil {
		n.db.Close()
		return nil, err
	}
	b, err := kolobraid.Open(ctx, n.id, n.braidOptions())
	switch {
	case err == nil:
	case errors.Is(err, kolobraid.ErrNotFound):
		b = nil
	default:
		n.db.Close()
		return nil, err
	}
	return n, n.start(b)
}

func checkPerson(cfg Config, person *koloid.Identity) error {
	if person == nil || cfg.Cert == nil || cfg.Identity == nil {
		return errors.New("sync: the person, the device identity and its certificate are required")
	}
	if !cfg.Cert.Approver() || !cfg.Cert.Person().Equal(person.PublicKey()) || !cfg.Cert.Issuer().Equal(person.PublicKey()) {
		return errors.New("sync: the certificate must be an approver certificate issued by the person key")
	}
	return nil
}

func newNode(cfg Config) (*Node, error) {
	if cfg.Dir == "" || cfg.Identity == nil || cfg.Keys == nil {
		return nil, errors.New("sync: Dir, Identity and Keys are required")
	}
	if cfg.Cert != nil {
		if err := cfg.Cert.Verify(&koloid.VerifyOptions{Person: cfg.Cert.Person(), Now: time.Now()}); err != nil {
			return nil, err
		}
		if !cfg.Cert.Device().Equal(cfg.Identity.PublicKey()) {
			return nil, errors.New("sync: the certificate is for another device key")
		}
	}
	if cfg.tune == nil {
		cfg.tune = &tuning{}
	}
	roster, err := devices.New(rosterPrefix, nil)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(cfg.Dir, 0o700); err != nil {
		return nil, err
	}
	db, err := kolostore.OpenPebble(filepath.Join(cfg.Dir, "state"))
	if err != nil {
		return nil, err
	}
	n := &Node{cfg: cfg, id: cfg.Identity, db: db, roster: roster, values: kv.NewWith(valuesPrefix, kv.Options{Allow: allowValue}),
		events: make(chan Event, 256), dirty: make(chan struct{}, 1), ready: make(chan struct{}), keyReady: make(chan struct{}),
		change: make(chan struct{}), keys: map[[32]byte]dataKey{}, peers: map[string]*peer{}, reconnecting: map[string]bool{},
		admitting: map[string]bool{}, excludeNow: map[string]bool{}, lastSync: map[string]time.Time{}, net: NetConnecting,
		requests: map[invite.RequestID]LinkRequest{}, inviteTopics: map[koloswarm.Topic]time.Time{}, seen: map[string]seenValue{}, local: map[[32]byte]bool{}, localDel: map[string]bool{},
		versions: map[string]uint64{}, reach: map[string]*reachState{}, relays: map[string]RelayState{}}
	n.ctx, n.cancel = context.WithCancel(context.Background())
	if v, err := db.Get([]byte("m/founder")); err == nil && len(v) == 1 {
		n.founder = true
	}
	if cfg.Cert != nil {
		n.setPerson(cfg.Cert, cfg.Cert.Person())
	}
	if err := n.loadKeys(); err != nil {
		db.Close()
		return nil, err
	}
	n.loadLastSync()
	return n, nil
}

func (n *Node) setPerson(cert *koloid.DeviceCert, person ed25519.PublicKey) {
	var e kolocodec.Encoder
	e.PutString(topicTag)
	e.PutFixed(person)
	topic := koloswarm.Topic(sha256.Sum256(e.Bytes()))
	if n.cfg.tune.topic != (koloswarm.Topic{}) {
		topic = n.cfg.tune.topic
	}
	n.mu.Lock()
	n.cert, n.person, n.topic = cert, person, topic
	n.mu.Unlock()
}

func (n *Node) braidOptions() kolobraid.Options {
	return kolobraid.Options{Backend: n.db, Prefix: []byte("b/"), App: appTag, Apply: n.apply, Logger: n.cfg.Logger,
		Limits: &kolobraid.Limits{MaxTail: maxTail},
		// The founder settles and confirms its own strand alone; the others never wait for a peer before they write.
		AppendUnconfirmed: !n.founder}
}

func (n *Node) start(b *kolobraid.Braid) error {
	n.wg.Go(n.dispatch)
	if b != nil {
		n.setBraid(b)
	}
	inv, err := invite.Open(kolobraid.PrefixBackend(n.db, []byte("i/")), n.id, &invite.Options{DevicePendingTTL: devicePendingTTL})
	if err == nil {
		n.inv = inv
		err = n.startNetwork()
	}
	if err != nil {
		n.Close()
		return err
	}
	n.spawn(n.inviteLoop)
	n.spawn(n.reconcileLoop)
	n.kick()
	return nil
}

func (n *Node) startNetwork() error {
	t := n.cfg.tune
	nodes, listen := n.cfg.Bootstrap, n.cfg.Listen
	var dht *kolodht.Config
	if t.maxConnsPerIP > 0 || t.accept != nil || t.punch > 0 {
		dht = &kolodht.Config{PunchTimeout: t.punch,
			Secure: &kolosecure.Config{Transport: &kolotransport.Config{MaxConnsPerIP: t.maxConnsPerIP, AcceptFunc: t.accept}}}
	}
	if n.cfg.Local {
		addr := fmt.Sprintf("127.0.0.1:%d", cmp.Or(n.cfg.LocalPort, defaultLocalPort))
		if nid, err := koloid.Generate(); err == nil {
			hc := &kolodht.Config{Server: true}
			if dht != nil {
				hc.Secure = dht.Secure
			}
			// a port already taken is the entry node of another app on this computer: join it
			if h, err := kolodht.New(n.ctx, addr, nid, hc); err == nil {
				n.host = h
			}
		}
		nodes, listen = []string{addr}, cmp.Or(listen, "127.0.0.1:0")
	}
	var relays []koloswarm.Relay
	if len(n.cfg.Relays) > 0 {
		var err error
		if relays, err = koloswarm.ParseRelays(strings.Join(n.cfg.Relays, ",")); err != nil {
			return err
		}
	}
	sc := &koloswarm.Config{BootstrapNodes: nodes, Relays: relays, LookupInterval: cmp.Or(t.lookup, defaultLookup),
		RetryMin: cmp.Or(t.retryMin, retryMin), RetryMax: cmp.Or(t.retryMax, retryMax), DHT: dht}
	sw, err := koloswarm.New(n.ctx, cmp.Or(listen, "0.0.0.0:0"), n.id, sc)
	if err != nil {
		return err
	}
	n.sw = sw
	n.spawn(n.swarmLoop)
	n.spawn(n.runNetwork)
	return nil
}

func (n *Node) retry() (time.Duration, time.Duration) {
	return cmp.Or(n.cfg.tune.retryMin, retryMin), cmp.Or(n.cfg.tune.retryMax, retryMax)
}

// runNetwork reaches the entry nodes, waiting 2 seconds, then 4, up to 30 between tries, and never gives up.
func (n *Node) runNetwork() {
	lo, hi := n.retry()
	for wait := lo; ; wait = min(2*wait, hi) {
		err := n.sw.Bootstrap(n.ctx, nil)
		if err == nil {
			break
		}
		if n.ctx.Err() != nil {
			return
		}
		n.logf("entry nodes: %v", err)
		n.setNet(NetOffline)
		if !n.sleep(wait) {
			return
		}
	}
	n.setNet(NetOnline)
	n.spawn(func() {
		if err := n.inv.Announce(n.ctx, n.sw); err != nil && n.ctx.Err() == nil {
			n.report(fmt.Errorf("sync: announcing invites: %w", err))
		}
	})
	n.joinTopic()
}

// joinTopic joins the topic of the person's devices, retrying with backoff until it works.
func (n *Node) joinTopic() {
	n.mu.Lock()
	if n.topicJoined || n.person == nil || n.net == NetConnecting || n.net == NetOffline {
		n.mu.Unlock()
		return
	}
	n.topicJoined = true
	topic := n.topic
	n.mu.Unlock()
	n.spawn(func() {
		lo, hi := n.retry()
		for wait := lo; ; wait = min(2*wait, hi) {
			err := n.sw.Join(n.ctx, topic, &koloswarm.JoinOptions{Announce: true, Lookup: true})
			if err == nil {
				n.mu.Lock()
				n.topicSince = time.Now()
				n.mu.Unlock()
				n.setNet(NetOnline)
				time.AfterFunc(n.unseenAfter(), n.kick)
				return
			}
			if n.ctx.Err() != nil {
				return
			}
			n.logf("joining the devices' topic: %v", err)
			n.setNet(NetReconnecting)
			if !n.sleep(wait) {
				return
			}
		}
	})
}

func (n *Node) sleep(d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-n.ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func (n *Node) swarmLoop() {
	for {
		ev, err := n.sw.Next(n.ctx)
		if err != nil {
			return
		}
		n.onSwarm(ev)
		switch ev.Kind {
		case koloswarm.Connected:
			p := ev.Peer
			switch {
			case n.offerJoin(p):
			case n.onTopic(p):
				n.spawn(func() { n.serve(p) })
			default:
				n.spawn(func() { n.inv.ServePeer(n.ctx, p) })
			}
		case koloswarm.Lost:
			n.lost(ev)
		}
	}
}

// onTopic reports whether a peer is for the devices' topic rather than for one of this device's link invites. Any peer can
// claim any topic, so this only routes the connection: the certificate check comes after.
func (n *Node) onTopic(p *koloswarm.Peer) bool {
	topics := p.Topics()
	n.mu.Lock()
	defer n.mu.Unlock()
	for t, until := range n.inviteTopics {
		if time.Now().After(until) {
			delete(n.inviteTopics, t)
		} else if slices.Contains(topics, t) {
			return false
		}
	}
	return n.person != nil && slices.Contains(topics, n.topic)
}

// lost reconnects to a device of the person after its connection dropped, waiting 2 seconds, then 4, up to 30.
func (n *Node) lost(ev koloswarm.Event) {
	if ev.Peer == nil || errors.Is(ev.Err, koloswarm.ErrDuplicate) {
		return
	}
	key, addr := ev.Peer.PublicKey(), ev.Peer.Addr()
	k := string(key)
	n.mu.Lock()
	if n.reconnecting[k] || n.closed || n.person == nil || !addr.IsValid() {
		n.mu.Unlock()
		return
	}
	n.reconnecting[k] = true
	topic := n.topic
	n.mu.Unlock()
	n.spawn(func() {
		defer func() {
			n.mu.Lock()
			delete(n.reconnecting, k)
			n.mu.Unlock()
		}()
		lo, hi := n.retry()
		for wait := lo; ; wait = min(2*wait, hi) {
			if !n.sleep(wait) || n.connected(key) || !n.mayReconnect(key) {
				return
			}
			err := n.sw.Connect(n.ctx, topic, key, addr, addr.Addr())
			if err == nil || errors.Is(err, koloswarm.ErrDuplicate) || errors.Is(err, koloswarm.ErrInvalidArgument) {
				return
			}
		}
	})
}

func (n *Node) connected(key ed25519.PublicKey) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	_, ok := n.peers[string(key)]
	return ok
}

func (n *Node) mayReconnect(key ed25519.PublicKey) bool {
	b := n.currentBraid()
	if b == nil {
		return true
	}
	v := b.View()
	defer v.Close()
	cert, err := n.roster.Cert(v, n.person, key)
	if err != nil {
		return errors.Is(err, kolobraid.ErrNotFound)
	}
	revs, err := n.roster.RevocationsOf(v, n.person, cert)
	return err == nil && !errors.Is(cert.Verify(&koloid.VerifyOptions{Person: n.person, Now: time.Now(), Revocations: revs}), koloid.ErrCertRevoked)
}

// serve runs one connection with a device of the person: the control messages on one part of it, the braid on the other.
func (n *Node) serve(sp *koloswarm.Peer) {
	conn := sp.Conn()
	defer conn.Close()
	ctx, cancel := context.WithCancel(n.ctx)
	defer cancel()
	stop := context.AfterFunc(conn.Context(), cancel)
	defer stop()
	p := &peer{key: sp.PublicKey(), addr: sp.Addr(), conn: conn, m: newMux(conn), out: make(chan msg, 16), ctx: ctx, cancel: cancel}
	p.m.run(n.safe)
	n.mu.Lock()
	if old := n.peers[string(p.key)]; old != nil {
		old.cancel()
	}
	n.peers[string(p.key)] = p
	n.mu.Unlock()
	defer func() {
		n.mu.Lock()
		if n.peers[string(p.key)] == p {
			delete(n.peers, string(p.key))
		}
		n.mu.Unlock()
		n.kick()
	}()
	p.send(n.hello())
	var wg sync.WaitGroup
	wg.Go(n.safe(func() { n.writeLoop(p) }))
	wg.Go(n.safe(func() { n.readLoop(p) }))
	wg.Go(n.safe(func() { n.braidLoop(p) }))
	<-ctx.Done()
	conn.Close()
	p.m.stop()
	wg.Wait()
}

func (n *Node) hello() msg {
	n.mu.Lock()
	cert, b := n.cert, n.braid
	n.mu.Unlock()
	m := msg{kind: msgHello}
	if cert != nil {
		m.a = cert.Encode()
	}
	if b != nil {
		g := b.GroupID()
		m.b = g[:]
		m.flag = n.isAdmin(b)
	}
	return m
}

func (n *Node) writeLoop(p *peer) {
	st, err := p.m.ctl.OpenUniStream(p.ctx)
	if err != nil {
		p.cancel()
		return
	}
	defer st.Close()
	for {
		select {
		case <-p.ctx.Done():
			return
		case m := <-p.out:
			st.SetWriteDeadline(time.Now().Add(writeWait))
			if err := writeFrame(st, m); err != nil {
				p.cancel()
				return
			}
			if m.kind == msgRemoved {
				st.Close()
				t := time.NewTimer(removedLinger)
				select {
				case <-p.ctx.Done():
				case <-t.C:
				}
				t.Stop()
				p.conn.CloseWithError(codeRemoved, "")
				return
			}
		}
	}
}

var errPeerRemoved = errors.New("sync: the peer was removed")

func (n *Node) readLoop(p *peer) {
	st, err := p.m.ctl.AcceptUniStream(p.ctx)
	if err != nil {
		return
	}
	r := bufio.NewReader(st)
	st.SetReadDeadline(time.Now().Add(helloWait))
	first := true
	for {
		m, err := readFrame(r)
		if err != nil {
			if p.ctx.Err() == nil {
				p.conn.CloseWithError(codeBad, "")
			}
			return
		}
		if first {
			st.SetReadDeadline(time.Time{})
			if m.kind != msgHello {
				p.conn.CloseWithError(codeBad, "")
				return
			}
			first = false
		}
		if err := n.onMsg(p, m); err != nil {
			if !errors.Is(err, errPeerRemoved) {
				n.logf("device %x: %v", p.key[:4], err)
				p.conn.CloseWithError(codeBad, "")
			}
			return
		}
	}
}

// braidLoop syncs the braid with the peer once both hold it. A sync that ends while the connection is up closes the
// connection, and the reconnect starts a fresh one.
func (n *Node) braidLoop(p *peer) {
	var b *kolobraid.Braid
	for {
		ch := n.changed()
		b = n.currentBraid()
		p.mu.Lock()
		ok, welcomed := p.cert != nil && !p.removed, p.welcomed
		p.mu.Unlock()
		if b != nil && ok && (welcomed || n.isMember(b, p.key)) {
			break
		}
		select {
		case <-ch:
		case <-p.ctx.Done():
			return
		}
	}
	n.syncing(p, true)
	defer n.syncing(p, false)
	if err := b.ServeConn(p.ctx, p.m.braid); p.ctx.Err() == nil {
		n.logf("device %x: braid sync ended: %v", p.key[:4], err)
		p.conn.CloseWithError(codeBad, "")
	}
}

func (n *Node) syncing(p *peer, on bool) {
	p.mu.Lock()
	p.syncing = on
	p.mu.Unlock()
	n.mu.Lock()
	n.lastSync[string(p.key)] = time.Now()
	if on {
		n.unsent = 0
	}
	n.mu.Unlock()
	if !on {
		n.saveLastSync()
	}
	n.kick()
}

func (n *Node) onMsg(p *peer, m msg) error {
	p.mu.Lock()
	known := p.cert != nil
	p.mu.Unlock()
	if m.kind != msgHello && m.kind != msgRemoved && !known {
		return errors.New("sync: message before hello")
	}
	switch m.kind {
	case msgHello:
		if known {
			return errors.New("sync: second hello")
		}
		return n.onHello(p, m)
	case msgJoin:
		n.spawn(func() { n.admit(p, m.a) })
	case msgWelcome:
		n.spawn(func() { n.complete(p, m.a) })
	case msgKeys:
		keys, err := decodeKeys(m.a)
		if err != nil {
			return err
		}
		n.mu.Lock()
		if len(n.pendingKeys) < maxPendingKeys {
			n.pendingKeys = append(n.pendingKeys, pendingKeys{from: p.key, keys: keys})
		}
		n.mu.Unlock()
		n.kick()
	case msgRemoved:
		n.onRemoved(m.a)
		return errPeerRemoved
	case msgOffer:
		n.spawn(func() { n.onOffer(p, m.a) })
	}
	return nil
}

func (n *Node) onHello(p *peer, m msg) error {
	n.mu.Lock()
	person, mine := n.person, n.cert
	n.mu.Unlock()
	if mine == nil {
		return errors.New("sync: not linked")
	}
	cert, err := koloid.DecodeDeviceCert(m.a)
	if err != nil {
		return err
	}
	if !cert.Device().Equal(p.key) || !cert.Person().Equal(person) {
		return errors.New("sync: a certificate of another device or person")
	}
	if len(m.b) != 0 && len(m.b) != 32 {
		return errMalformed
	}
	if err := n.verifyPeer(p, cert); err != nil {
		return err
	}
	p.mu.Lock()
	p.cert, p.group, p.admin = cert, m.b, m.flag
	p.mu.Unlock()
	n.notify()
	n.kick()
	if n.currentBraid() == nil {
		n.spawn(func() { n.askToJoin(p) })
	}
	return nil
}

// verifyPeer checks the certificate against the roster's revocations; a revoked device is told so and dropped.
func (n *Node) verifyPeer(p *peer, cert *koloid.DeviceCert) error {
	var revs []*koloid.Revocation
	if b := n.currentBraid(); b != nil {
		v := b.View()
		var err error
		revs, err = n.roster.RevocationsOf(v, n.person, cert)
		v.Close()
		if err != nil {
			return err
		}
	}
	err := cert.Verify(&koloid.VerifyOptions{Person: n.person, Now: time.Now(), Revocations: revs})
	if errors.Is(err, koloid.ErrCertRevoked) {
		n.sendRemoved(p, cert, revs)
		return errPeerRemoved
	}
	return err
}

func (n *Node) sendRemoved(p *peer, cert *koloid.DeviceCert, revs []*koloid.Revocation) {
	p.mu.Lock()
	done := p.removed
	p.removed = true
	p.mu.Unlock()
	if done {
		return
	}
	for _, r := range revs {
		err := cert.Verify(&koloid.VerifyOptions{Person: n.person, Now: time.Now(), Revocations: []*koloid.Revocation{r}})
		if errors.Is(err, koloid.ErrCertRevoked) {
			p.send(msg{kind: msgRemoved, a: r.Encode()})
			return
		}
	}
	p.conn.CloseWithError(codeRemoved, "")
}

// onRemoved erases this device when the revocation a peer sent really revokes its certificate.
func (n *Node) onRemoved(raw []byte) {
	r, err := koloid.DecodeRevocation(raw)
	if err != nil {
		return
	}
	n.mu.Lock()
	cert, person := n.cert, n.person
	n.mu.Unlock()
	if cert != nil && errors.Is(cert.Verify(&koloid.VerifyOptions{Person: person, Now: time.Now(), Revocations: []*koloid.Revocation{r}}), koloid.ErrCertRevoked) {
		n.erase()
	}
}

// askToJoin sends the join request to a device that can let this one in, again with backoff until it does.
func (n *Node) askToJoin(p *peer) {
	p.mu.Lock()
	ask := p.admin && len(p.group) == 32 && !p.joinSent
	p.joinSent = p.joinSent || ask
	p.mu.Unlock()
	if !ask {
		return
	}
	lo, hi := n.retry()
	for wait := lo; ; wait = min(2*wait, hi) {
		n.sendJoin(p)
		t := time.NewTimer(wait)
		select {
		case <-p.ctx.Done():
		case <-n.ready:
		case <-t.C:
		}
		t.Stop()
		if p.ctx.Err() != nil || n.currentBraid() != nil {
			return
		}
	}
}

func (n *Node) sendJoin(p *peer) {
	n.joinMu.Lock()
	defer n.joinMu.Unlock()
	p.mu.Lock()
	var group kolobraid.GroupID
	copy(group[:], p.group)
	p.mu.Unlock()
	n.mu.Lock()
	cert := n.cert
	n.mu.Unlock()
	if n.currentBraid() != nil {
		return
	}
	if n.joining == nil {
		j, err := kolobraid.NewJoin(n.ctx, n.id, n.braidOptions())
		if err != nil {
			n.report(fmt.Errorf("sync: preparing to join: %w", err))
			return
		}
		n.joining = j
	}
	req, err := devices.NewJoinRequest(n.joining, n.id, cert, group, nil)
	if err != nil {
		n.report(fmt.Errorf("sync: join request: %w", err))
		return
	}
	p.send(msg{kind: msgJoin, a: req})
}

func (n *Node) complete(p *peer, welcome []byte) {
	n.joinMu.Lock()
	defer n.joinMu.Unlock()
	if n.currentBraid() != nil || n.joining == nil {
		return
	}
	b, err := n.joining.Complete(n.ctx, welcome)
	if err != nil {
		n.report(fmt.Errorf("sync: joining: %w", err))
		return
	}
	n.joining = nil
	p.mu.Lock()
	p.welcomed = true
	p.mu.Unlock()
	n.setBraid(b)
	n.emit(Event{Kind: EventLink, Step: "receiving"})
}

// admit lets a device of the person in: the roster checks its certificate and proof, and a device that can approve
// becomes an admin. A welcome is kept, so a device that lost it gets it again.
func (n *Node) admit(p *peer, req []byte) {
	b := n.currentBraid()
	if b == nil || !n.isAdmin(b) {
		return
	}
	k := string(p.key)
	n.mu.Lock()
	busy := n.admitting[k]
	n.admitting[k] = true
	n.mu.Unlock()
	if busy {
		return
	}
	defer func() {
		n.mu.Lock()
		delete(n.admitting, k)
		n.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(n.ctx, admitWait)
	defer cancel()
	stored := append([]byte("m/welcome/"), p.key...)
	welcome, err := n.roster.Admit(ctx, b, p.key, req)
	if err != nil {
		old, gerr := n.db.Get(stored)
		if gerr != nil {
			n.logf("letting device %x in: %v", p.key[:4], err)
			return
		}
		welcome = old
	} else {
		if err := n.db.Put(stored, welcome); err != nil {
			n.report(err)
		}
		p.mu.Lock()
		approver := p.cert.Approver()
		p.mu.Unlock()
		if approver {
			jr, err := kolobraid.ParseJoinRequest(req)
			if err == nil {
				_, err = b.AddMember(ctx, kolobraid.NewMember{Key: p.key, Strand: jr.Strand, Header: jr.Header, Roles: kolobraid.RoleAdmin})
			}
			if err != nil {
				n.report(fmt.Errorf("sync: making the device an approver: %w", err))
			}
		}
	}
	p.send(msg{kind: msgWelcome, a: welcome})
	n.emit(Event{Kind: EventLink, Step: "joined", Device: hexKey(p.key)})
	n.notify()
	n.kick()
}

func (n *Node) currentBraid() *kolobraid.Braid {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.braid
}

func (n *Node) setBraid(b *kolobraid.Braid) {
	v := b.View()
	_, hasKey := sealKey(genRecords(v), n.keySet())
	hasKey = hasKey && !n.selfRevoked(v)
	v.Close()
	n.mu.Lock()
	n.braid = b
	close(n.ready)
	// a founder is ready when Create returns, not once the reconcile loop gets to run
	if hasKey {
		select {
		case <-n.keyReady:
		default:
			close(n.keyReady)
		}
	}
	n.mu.Unlock()
	n.spawn(func() { n.braidEvents(b) })
	n.notify()
	n.kick()
}

func (n *Node) braidEvents(b *kolobraid.Braid) {
	for {
		ev, err := b.Next(n.ctx)
		if err != nil {
			return
		}
		switch ev.Kind {
		case kolobraid.EventRemoved:
			n.erase()
		case kolobraid.EventHalted, kolobraid.EventDiverged, kolobraid.EventStrandLost, kolobraid.EventSettlementHalted:
			n.report(fmt.Errorf("sync: the replicated state stopped on this device: %w", cmp.Or(ev.Err, errors.New("halted"))))
		}
		n.notify()
		n.kick()
	}
}

func (n *Node) isAdmin(b *kolobraid.Braid) bool {
	v := b.View()
	defer v.Close()
	for _, m := range v.Members() {
		if m.Key.Equal(n.id.PublicKey()) {
			return m.Roles&kolobraid.RoleAdmin != 0
		}
	}
	return false
}

func (n *Node) isMember(b *kolobraid.Braid, key ed25519.PublicKey) bool {
	v := b.View()
	defer v.Close()
	return isMember(v, key)
}

func isMember(v *kolobraid.Snapshot, key ed25519.PublicKey) bool {
	return slices.ContainsFunc(v.Members(), func(m kolobraid.Member) bool { return m.Key.Equal(key) })
}

// changed returns a channel that closes at the next change of the braid, the peers or the keys.
func (n *Node) changed() <-chan struct{} {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.change
}

func (n *Node) notify() {
	n.mu.Lock()
	close(n.change)
	n.change = make(chan struct{})
	n.mu.Unlock()
}

func (n *Node) kick() {
	select {
	case n.dirty <- struct{}{}:
	default:
	}
}

func (n *Node) safe(f func()) func() {
	return func() {
		defer func() {
			if r := recover(); r != nil {
				n.report(fmt.Errorf("sync: panic: %v", r))
			}
		}()
		f()
	}
}

func (n *Node) spawn(f func()) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed {
		return false
	}
	n.wg.Go(n.safe(f))
	return true
}

func (n *Node) emit(ev Event) {
	select {
	case n.events <- ev:
	default:
	}
}

func (n *Node) dispatch() {
	for {
		select {
		case <-n.ctx.Done():
			return
		case ev := <-n.events:
			if n.cfg.OnEvent != nil {
				n.safe(func() { n.cfg.OnEvent(ev) })()
			}
		}
	}
}

func (n *Node) report(err error) {
	n.logf("%v", err)
	n.emit(Event{Kind: EventError, Err: err})
}

func (n *Node) logf(format string, args ...any) {
	if n.cfg.Logger != nil {
		n.cfg.Logger.Info(fmt.Sprintf(format, args...))
	}
}

// Close stops the node and keeps its state.
func (n *Node) Close() error {
	n.closeOnce.Do(func() {
		n.mu.Lock()
		n.closed = true
		b := n.braid
		n.mu.Unlock()
		n.cancel()
		var errs []error
		if n.sw != nil {
			errs = append(errs, n.sw.Close())
		}
		n.wg.Wait()
		n.saveLastSync()
		if b != nil {
			errs = append(errs, b.Close())
		}
		if n.inv != nil {
			errs = append(errs, n.inv.Close())
		}
		if n.host != nil {
			errs = append(errs, n.host.Close())
		}
		errs = append(errs, n.db.Close())
		n.closeErr = errors.Join(errs...)
	})
	return n.closeErr
}

// erase is what a removed device does once it learns it was removed: it stops and deletes its state, its keys and its
// certificate. What the person had shown or copied elsewhere on this computer is not reached.
func (n *Node) erase() {
	n.eraseOnce.Do(func() {
		n.mu.Lock()
		n.removed = true
		n.mu.Unlock()
		go n.safe(func() {
			n.Close()
			errs := []error{os.RemoveAll(n.cfg.Dir), n.cfg.Keys.Delete(keyringName)}
			if n.cfg.CertPath != "" {
				if err := os.Remove(n.cfg.CertPath); !errors.Is(err, os.ErrNotExist) {
					errs = append(errs, err)
				}
			}
			if n.cfg.OnEvent != nil {
				n.cfg.OnEvent(Event{Kind: EventRemoved, Err: errors.Join(errs...)})
			}
		})()
	})
}
