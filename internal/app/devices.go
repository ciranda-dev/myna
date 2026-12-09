// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	koloid "github.com/ciranda-dev/kolo-id"
	"github.com/ciranda-dev/myna/internal/secret"
	arsync "github.com/ciranda-dev/myna/internal/sync"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const syncService = "dev.ciranda.myna.sync"

// Device is one computer of the person, as Settings > Devices lists it.
type Device struct {
	ID       string     `json:"id"`
	Label    string     `json:"label"`
	Name     string     `json:"name"`
	Kind     string     `json:"kind"`
	Approver bool       `json:"approver"`
	This     bool       `json:"this"`
	Online   bool       `json:"online"`
	LastSync *time.Time `json:"lastSync,omitempty"`
	Reach    string     `json:"reach,omitempty"`
	Note     string     `json:"note,omitempty"`
}

// LinkRequest is a new device waiting for the person to type the digits it shows.
type LinkRequest struct {
	ID      string    `json:"id"`
	Label   string    `json:"label"`
	Name    string    `json:"name"`
	AskedAt time.Time `json:"askedAt"`
}

type Invite struct {
	Code      string    `json:"code"`
	Link      string    `json:"link"`
	QR        string    `json:"qr"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// SyncStatus is never an error: the network is connecting, online, reconnecting or offline and Myna keeps trying.
type SyncStatus struct {
	Network string `json:"network"`
	Account string `json:"account"`
	Peers   int    `json:"peers"`
	Waiting int    `json:"waiting"`
	Devices int    `json:"devices"`
	Text    string `json:"text"`
	Problem string `json:"problem,omitempty"`
	Hint    string `json:"hint,omitempty"`
}

type LinkStep struct {
	Step     string     `json:"step"`
	Text     string     `json:"text"`
	Digits   string     `json:"digits,omitempty"`
	Deadline *time.Time `json:"deadline,omitempty"`
	Device   string     `json:"device,omitempty"`
}

type Reconnect struct {
	Device   string   `json:"device"`
	Accounts []string `json:"accounts"`
	Text     string   `json:"text"`
}

func init() {
	application.RegisterEvent[SyncStatus]("devices:status")
	application.RegisterEvent[LinkStep]("devices:link")
	application.RegisterEvent[[]LinkRequest]("devices:requests")
	application.RegisterEvent[Reconnect]("devices:reconnect")
	application.RegisterEvent[application.Void]("devices:removed")
	application.RegisterEvent[application.Void]("sync:resync")
	application.RegisterEvent[Identity]("account")
	application.RegisterEvent[[]Account]("accounts")
	application.RegisterEvent[[]PlatformInfo]("platforms")
	application.RegisterEvent[string]("post:removed")
}

type netConfig struct {
	bootstrap []string
	local     bool
	listen    string
}

// netFromEnv reads the network: the public one by default, MYNA_BOOTSTRAP for your own entry nodes (host:port,
// comma-separated, used alone), MYNA_LOCAL=1 for 127.0.0.1 only, as the Kolo example apps do.
func netFromEnv(getenv func(string) string) (netConfig, error) {
	if getenv("MYNA_LOCAL") == "1" {
		return netConfig{local: true}, nil
	}
	var c netConfig
	loopback := true
	for _, n := range strings.Split(getenv("MYNA_BOOTSTRAP"), ",") {
		if n = strings.TrimSpace(n); n == "" {
			continue
		}
		host, port, err := net.SplitHostPort(n)
		if p, perr := strconv.Atoi(port); err != nil || perr != nil || host == "" || p < 1 || p > 65535 {
			return netConfig{}, fmt.Errorf("myna: MYNA_BOOTSTRAP: %q is not host:port", n)
		}
		if a, err := netip.ParseAddr(host); err != nil || !a.IsLoopback() {
			loopback = false
		}
		c.bootstrap = append(c.bootstrap, n)
	}
	if len(c.bootstrap) > 0 && loopback {
		c.listen = "127.0.0.1:0"
	}
	return c, nil
}

// syncKeys keeps the data keys of the sync in the system keychain, under this device's key.
type syncKeys struct{ account string }

func (k syncKeys) Save(name string, b []byte) error {
	return secret.Save(syncService, k.account+"/"+name, base64.StdEncoding.EncodeToString(b))
}

func (k syncKeys) Load(name string) ([]byte, error) {
	v, err := loadSecret(syncService, k.account+"/"+name)
	if errors.Is(err, secret.ErrNotFound) {
		return nil, fs.ErrNotExist
	}
	if err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(v)
}

func (k syncKeys) Delete(name string) error { return deleteSecret(syncService, k.account+"/"+name) }

// DeviceService runs the sync of the account on this device and lets the person link, list and remove devices.
type DeviceService struct {
	dir       string
	store     *Store
	accounts  *AccountService
	platforms *PlatformService
	posts     *PostService
	privacy   *PrivacyService
	net       netConfig
	emit      func(name string, data any)

	// notify shows a system notification; the app sets it.
	notify func(title, body string)

	mu       sync.Mutex
	node     *arsync.Node
	joining  *arsync.Node
	keys     syncKeys
	cancel   context.CancelFunc
	watched  sync.WaitGroup
	notified map[string]bool
	// stopped is set by close and cleared by attach, so a restart for the relay never reopens a closed sync.
	stopped bool
	// relayMu keeps one change of the relay at a time; life one close or restart of the sync.
	relayMu sync.Mutex
	life    sync.Mutex
	linkMu  sync.Mutex
	// syncErr says why the sync could not reopen after a relay change.
	syncErr string
}

func newDeviceService(dir string, store *Store, accounts *AccountService, platforms *PlatformService, posts *PostService, nc netConfig) *DeviceService {
	d := &DeviceService{dir: dir, store: store, accounts: accounts, platforms: platforms, posts: posts, net: nc, emit: emitEvent}
	accounts.devices = d
	return d
}

func emitEvent(name string, data any) {
	if app := application.Get(); app != nil {
		app.Event.Emit(name, data)
	}
}

func (d *DeviceService) config(id *koloid.Identity, cert *koloid.DeviceCert, name string) arsync.Config {
	return arsync.Config{Dir: filepath.Join(d.dir, "sync"), Identity: id, Cert: cert, CertPath: filepath.Join(d.dir, "device.cert"),
		Keys: keysOf(id), Name: name, Bootstrap: d.net.bootstrap, Local: d.net.local, Relays: d.relays(), Listen: d.net.listen, OnEvent: d.onEvent}
}

func keysOf(id *koloid.Identity) syncKeys {
	return syncKeys{account: hex.EncodeToString(id.PublicKey())[:16]}
}

func hostName(id *koloid.Identity) string {
	h, _ := os.Hostname()
	h, _, _ = strings.Cut(h, ".")
	if h == "" || utf8.RuneCountInString(h) > 40 {
		return deviceLabel(id.PublicKey())
	}
	return h
}

// open starts the sync of the account this computer has. An account made before sync founds the state with its
// words, then its records and secrets move into it.
func (d *DeviceService) open() error { return plainErr(unlocked(d.opening)) }

// unlocked runs f on a goroutine of its own and waits: Wails keeps the main goroutine on the main OS thread, and the
// sync's storage makes coroutines that other goroutines resume, which Go refuses for one made on a locked thread.
func unlocked(f func() error) error {
	done := make(chan error, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				done <- fmt.Errorf("myna: opening the sync: %v", r)
			}
		}()
		done <- f()
	}()
	return <-done
}

func (d *DeviceService) opening() error {
	// not Current: the store still holds the node closed before, whose reads can fail with kolostore: closed
	a, err := readAccount(d.dir)
	if err != nil || a == nil {
		return err
	}
	id, err := koloid.Load(filepath.Join(d.dir, "device.key"))
	if err != nil {
		return err
	}
	cert, err := koloid.LoadCert(filepath.Join(d.dir, "device.cert"))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cfg := d.config(id, cert, hostName(id))
	var n *arsync.Node
	if _, serr := os.Stat(filepath.Join(cfg.Dir, "state")); serr == nil {
		if n, err = arsync.Open(ctx, cfg); err == nil {
			loaded(n)
		}
	} else {
		person, perr := wordsPerson(a.Person)
		if perr != nil {
			return perr
		}
		n, err = arsync.Create(ctx, cfg, person)
		person.Clear()
	}
	if err != nil {
		return err
	}
	if err := importLocal(ctx, n, d.store.dir, a.Person); err != nil {
		n.Close()
		return err
	}
	d.attach(n, keysOf(id))
	return nil
}

// found starts the sync of an account made or restored on this device just now.
func (d *DeviceService) found(id *koloid.Identity, cert *koloid.DeviceCert, person *koloid.Identity, restore bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	start := arsync.Create
	if restore {
		start = arsync.Restore
	}
	var n *arsync.Node
	err := unlocked(func() (err error) {
		n, err = start(ctx, d.config(id, cert, hostName(id)), person)
		return err
	})
	if err != nil {
		return err
	}
	d.attach(n, keysOf(id))
	return nil
}

// loaded waits until the records kept on disk can be read: the sync applies its stored log in the background after
// Open, and a read before that misses them. Every account has a profile; then the count must hold still.
func loaded(n *arsync.Node) {
	if _, err := n.List(""); errors.Is(err, arsync.ErrNotReady) {
		return
	}
	deadline := time.Now().Add(5 * time.Second)
	for _, err := n.Get("profile"); errors.Is(err, arsync.ErrNotFound) && time.Now().Before(deadline); _, err = n.Get("profile") {
		time.Sleep(10 * time.Millisecond)
	}
	last, still := -1, 0
	for still < 3 && time.Now().Before(deadline) {
		items, _ := n.List("")
		if len(items) == last {
			still++
		} else {
			last, still = len(items), 0
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func wordsPerson(person string) (*koloid.Identity, error) {
	words, err := loadSecret(wordsService, person)
	if err != nil {
		return nil, fmt.Errorf("myna: the 24 words are not in this computer's keychain: %w", err)
	}
	phrase, err := koloid.ParsePhrase(words)
	if err != nil {
		return nil, err
	}
	defer phrase.Clear()
	return phrase.Person()
}

func (d *DeviceService) attach(n *arsync.Node, keys syncKeys) {
	ctx, cancel := context.WithCancel(context.Background())
	changes := n.Watch(ctx, "")
	d.mu.Lock()
	d.node, d.keys, d.cancel, d.stopped = n, keys, cancel, false
	d.mu.Unlock()
	d.store.use(n)
	d.watched.Go(func() {
		defer report("watching changes")
		for c := range changes {
			d.changed(c)
		}
	})
	d.emit("devices:status", d.Status())
	go d.syncRelay()
}

// changed brings a change from another device to the window, as the same events a local change sends.
func (d *DeviceService) changed(c arsync.Change) {
	defer report("applying a change")
	if c.Resync {
		go d.syncRelay()
		d.platforms.forgetTokens()
		d.emit("sync:resync", nil)
		return
	}
	if !c.Remote {
		return
	}
	switch k := c.Key; {
	case strings.HasPrefix(k, "post/"):
		d.posts.remote(strings.TrimPrefix(k, "post/"), c.Value, c.Deleted)
	case strings.HasPrefix(k, "batch/"):
		d.posts.remoteBatch(strings.TrimPrefix(k, "batch/"))
	case k == "queue":
		d.posts.kick()
		d.emit("queue", d.posts.QueuePaused())
	case k == "relay":
		go d.syncRelay()
	case k == "agents":
		if may, err := d.posts.AgentsMayApprove(); err == nil {
			d.emit("agents:approve", may)
		}
	case strings.HasPrefix(k, "lockreset/"):
		if d.privacy != nil {
			d.privacy.remote(strings.TrimPrefix(k, "lockreset/"), c.Value, c.Deleted)
		}
	case k == "profile":
		if a, err := d.accounts.Current(); err == nil && a != nil {
			d.emit("account", *a)
		}
	case strings.HasPrefix(k, "account/"), strings.HasPrefix(k, "secret/"):
		d.platforms.forgetTokens()
		if all, err := d.platforms.Accounts(); err == nil {
			d.emit("accounts", all)
		}
	case strings.HasPrefix(k, "platform/"):
		d.platforms.forgetTokens()
		if all, err := d.platforms.Platforms(); err == nil {
			d.emit("platforms", all)
		}
	}
}

func (d *DeviceService) onEvent(ev arsync.Event) {
	switch ev.Kind {
	case arsync.EventLink:
		d.emit("devices:link", linkStep(ev, len(d.relays()) > 0))
	case arsync.EventRequests:
		d.emit("devices:requests", d.Pending())
	case arsync.EventStatus:
		st := d.Status()
		d.emit("devices:status", st)
		d.notifyNoPath(st)
	case arsync.EventRemoved:
		go d.removed()
	case arsync.EventError:
		log.Printf("myna: sync: %v", ev.Err)
	}
}

// Link steps that say why the other device is not reached yet; the lookups go on.
const (
	linkNotFound = "Myna cannot find your other device yet. Keep Add a device open there, with Myna open and online."
	linkNoPath   = "Your devices cannot reach each other directly. If Add a device is still open on the other one, both networks block it: try them on the same Wi-Fi, or add your own relay."
	linkNoRelay  = "Your devices cannot reach each other, even through your relay. If Add a device is still open on the other one, add the same relay there too, and test it."
	linkOffline  = "This computer cannot reach the network. Check its internet connection: some networks block the traffic Myna uses."
	offlineAfter = 30 * time.Second
)

func linkStep(ev arsync.Event, relay bool) LinkStep {
	s := LinkStep{Step: ev.Step, Digits: ev.Digits, Device: ev.Device}
	if !ev.Deadline.IsZero() {
		at := ev.Deadline.UTC()
		s.Deadline = &at
	}
	s.Text = map[string]string{
		"looking":   "Looking for the other device",
		"found":     "Found it, connecting",
		"waiting":   "Waiting for approval. Type these digits on the other device",
		"approved":  "Approved",
		"receiving": "Receiving your account",
		"done":      "Done",
		"request":   "Waiting for you to accept here",
		"joined":    "Added " + ev.Device,
		"notfound":  linkNotFound,
		"nopath":    linkNoPath,
	}[ev.Step]
	if ev.Step == "nopath" && relay {
		s.Text = linkNoRelay
	}
	return s
}

// removed runs when another device removed this one: the sync already erased its state and keys.
func (d *DeviceService) removed() {
	defer report("leaving the account")
	d.close()
	d.store.use(nil)
	if a, _ := d.accounts.Current(); a != nil {
		deleteSecret(wordsService, a.Person)
	}
	removeData(d.dir)
	d.emit("devices:removed", nil)
}

func (d *DeviceService) live() *arsync.Node {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.node != nil {
		return d.node
	}
	return d.joining
}

func (d *DeviceService) ready() (*arsync.Node, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.node == nil {
		return nil, codeErr("no_account", "this computer has no Myna account yet")
	}
	return d.node, nil
}

// close stops the sync and keeps its state. The store keeps the closed node, so nothing is written to files after.
func (d *DeviceService) close() {
	d.life.Lock()
	defer d.life.Unlock()
	d.mu.Lock()
	d.stopped = true
	d.mu.Unlock()
	d.closeNode()
}

func (d *DeviceService) closeNode() {
	d.mu.Lock()
	n, cancel := d.node, d.cancel
	d.node, d.cancel = nil, nil
	d.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if n != nil {
		n.Close()
	}
	d.watched.Wait()
}

// forget closes the sync and deletes this device's data keys, for logging out. It reports whether sync was on.
func (d *DeviceService) forget() bool {
	d.mu.Lock()
	n, keys := d.node, d.keys
	d.mu.Unlock()
	if n == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	d.flush(ctx)
	cancel()
	d.close()
	keys.Delete("data-keys")
	return true
}

// flush waits until the changes made here reached another device, or ctx ends. With nobody to send them to it
// waits two seconds for a device to show up. It returns how many are left for next time.
func (d *DeviceService) flush(ctx context.Context) int {
	n := d.live()
	if n == nil {
		return 0
	}
	alone := time.Now().Add(2 * time.Second)
	for {
		st := n.Status()
		if st.Unsent == 0 {
			return 0
		}
		if st.Connected == 0 && time.Now().After(alone) {
			return st.Unsent
		}
		select {
		case <-ctx.Done():
			return n.Status().Unsent
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func (d *DeviceService) Status() SyncStatus {
	n := d.live()
	if n == nil {
		d.mu.Lock()
		failed := d.syncErr
		d.mu.Unlock()
		if failed != "" {
			return SyncStatus{Network: arsync.NetOffline, Account: "off", Text: "Sync stopped: " + failed + ". Restart Myna"}
		}
		return SyncStatus{Network: arsync.NetOffline, Account: "off", Text: "Sync starts once this computer has an account"}
	}
	st := n.Status()
	s := SyncStatus{Network: st.Network, Account: st.State, Peers: st.Connected, Waiting: st.Unsent, Devices: len(st.Devices)}
	switch {
	case s.Account == arsync.StateUnlinked:
		s.Text = "Linking this computer"
	case s.Account == arsync.StateWaiting:
		s.Text = "Waiting for another of your devices to let this one in"
	case s.Peers > 0:
		s.Text = "Syncing with " + plural(s.Peers, "other device")
	case s.Devices <= 1:
		s.Text = "Only this computer has your account"
	case s.Network == arsync.NetOffline:
		s.Text = "Offline. Myna keeps trying"
	case s.Network == arsync.NetConnecting || s.Network == arsync.NetReconnecting:
		s.Text = "Connecting to your other devices"
	default:
		s.Text = "Nobody else connected"
	}
	if s.Waiting > 0 && s.Peers == 0 && s.Account == arsync.StateReady {
		waiting := strconv.Itoa(s.Waiting) + " changes waiting"
		if s.Waiting == 1 {
			waiting = strconv.Itoa(s.Waiting) + " change waiting"
		}
		s.Text += " · " + waiting
	}
	s.Problem, s.Hint = reachHint(st, len(d.relays()) > 0)
	return s
}

const (
	noPathSure      = "Your devices cannot reach each other directly: both networks block it. Try them on the same Wi-Fi, or add your own relay."
	noPathIf        = "Your devices cannot reach each other directly. If %s is on with Myna open, both networks block it: try them on the same Wi-Fi, or add your own relay."
	noPathRelaySure = "Your devices cannot reach each other, even through your relay. Add the same relay on each of your devices, and test it there."
	noPathRelayIf   = "Your devices cannot reach each other, even through your relay. If %s is on with Myna open, add the same relay there too, and test it."
	unseenHint      = "%s is not online: it is off, or Myna is closed there. It catches up once Myna is open on it."
)

// reachHint says why another device is not reached; before Sure, the other device may also have just gone.
func reachHint(st arsync.Status, relay bool) (string, string) {
	names := map[string]string{}
	for _, v := range st.Devices {
		names[v.ID] = cmp.Or(v.Name, v.Kind)
	}
	var unsure, unseen string
	for _, r := range st.Reach {
		switch {
		case r.State == arsync.ReachNoPath && r.Sure && relay:
			return r.State, noPathRelaySure
		case r.State == arsync.ReachNoPath && r.Sure:
			return r.State, noPathSure
		case r.State == arsync.ReachNoPath && unsure == "" && relay:
			unsure = fmt.Sprintf(noPathRelayIf, names[r.Device])
		case r.State == arsync.ReachNoPath && unsure == "":
			unsure = fmt.Sprintf(noPathIf, names[r.Device])
		case r.State == arsync.ReachUnseen && unseen == "" && st.Connected == 0:
			unseen = fmt.Sprintf(unseenHint, names[r.Device])
		}
	}
	switch {
	case unsure != "":
		return arsync.ReachNoPath, unsure
	case unseen != "":
		return arsync.ReachUnseen, unseen
	}
	return "", ""
}

// notifyNoPath tells the person once, in a system notification, when two of their devices are surely blocked.
func (d *DeviceService) notifyNoPath(st SyncStatus) {
	sure := st.Problem == arsync.ReachNoPath && (st.Hint == noPathSure || st.Hint == noPathRelaySure)
	d.mu.Lock()
	first := sure && !d.notified["no_path"]
	if d.notified == nil {
		d.notified = map[string]bool{}
	}
	// once told, not again until the devices connect or the problem goes away
	d.notified["no_path"] = sure || (d.notified["no_path"] && st.Problem == arsync.ReachNoPath)
	notify := d.notify
	d.mu.Unlock()
	if first && notify != nil {
		notify("Your devices cannot sync", st.Hint)
	}
}

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return strconv.Itoa(n) + " " + what + "s"
}

func (d *DeviceService) Devices() ([]Device, error) {
	n, err := d.ready()
	if err != nil {
		return nil, err
	}
	list, err := n.Devices()
	if err != nil {
		return nil, deviceErr(err)
	}
	reach := map[string]arsync.Reach{}
	for _, r := range n.Status().Reach {
		reach[r.Device] = r
	}
	out := make([]Device, 0, len(list))
	for _, v := range list {
		dev := Device{ID: v.ID, Label: v.Label, Name: v.Name, Kind: v.Kind, Approver: v.Approver, This: v.This, Online: v.Online || v.This}
		switch r := reach[v.ID]; r.State {
		case arsync.ReachNoPath:
			dev.Reach, dev.Note = r.State, "Found, but no connection works"
		case arsync.ReachUnseen:
			dev.Reach, dev.Note = r.State, "Not online"
		}
		if !v.LastSync.IsZero() {
			at := v.LastSync.UTC()
			dev.LastSync = &at
		}
		out = append(out, dev)
	}
	return out, nil
}

// NewInvite makes a link for one new device, valid 10 minutes.
func (d *DeviceService) NewInvite() (*Invite, error) {
	n, err := d.ready()
	if err != nil {
		return nil, err
	}
	inv, err := n.NewDeviceInvite()
	if err != nil {
		return nil, deviceErr(err)
	}
	return &Invite{Code: inv.Code, Link: inv.Link, QR: "data:image/png;base64," + base64.StdEncoding.EncodeToString(inv.QR),
		ExpiresAt: inv.ExpiresAt.UTC()}, nil
}

func (d *DeviceService) Pending() []LinkRequest {
	n := d.live()
	if n == nil {
		return []LinkRequest{}
	}
	out := []LinkRequest{}
	for _, r := range n.Pending() {
		out = append(out, LinkRequest{ID: r.ID, Label: r.Label, Name: r.Name, AskedAt: r.AskedAt.UTC()})
	}
	return out
}

// Approve lets in the new device that shows these 12 digits.
func (d *DeviceService) Approve(digits string) error {
	n, err := d.ready()
	if err != nil {
		return err
	}
	return deviceErr(n.Approve(strings.Join(strings.Fields(digits), "")))
}

func (d *DeviceService) Deny(id string) error {
	n, err := d.ready()
	if err != nil {
		return err
	}
	return deviceErr(n.Deny(id))
}

func (d *DeviceService) Rename(ctx context.Context, id, name string) error {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 40 {
		return errors.New("myna: a name has 1 to 40 characters")
	}
	n, err := d.ready()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, storeWait)
	defer cancel()
	return deviceErr(n.Rename(ctx, id, name))
}

// Remove takes a device out of the account: it erases what it kept the next time it is online, and the data key
// changes so it cannot read what comes after. Removing a device that can approve others needs the 24 words of this
// computer. "devices:reconnect" then names the logins it may have held.
func (d *DeviceService) Remove(ctx context.Context, id string) error {
	n, err := d.ready()
	if err != nil {
		return err
	}
	list, err := d.Devices()
	if err != nil {
		return err
	}
	var target *Device
	for i := range list {
		if list[i].ID == id {
			target = &list[i]
		}
	}
	switch {
	case target == nil:
		return codeErr("not_found", "there is no such device")
	case target.This:
		return errors.New("myna: to remove this computer, log out")
	}
	var person *koloid.Identity
	if target.Approver {
		a, err := d.accounts.account()
		if err != nil {
			return err
		}
		if a.Words == WordsElsewhere {
			return codeErr("needs_words", "removing that device needs your 24 words. Remove it from the device where you made your account")
		}
		if err := secret.AskSystem("remove a device from your account"); err != nil {
			return err
		}
		if person, err = wordsPerson(a.Person); err != nil {
			return err
		}
		defer person.Clear()
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if err := n.RemoveDevice(ctx, id, person); err != nil {
		return deviceErr(err)
	}
	r := Reconnect{Device: target.Label, Accounts: []string{}}
	platforms := []string{}
	if all, err := d.platforms.Accounts(); err == nil {
		for _, a := range all {
			if !a.Connected {
				continue
			}
			name := describe(a.Platform).Name
			r.Accounts = append(r.Accounts, name+": "+a.Name)
			if !slices.Contains(platforms, name) {
				platforms = append(platforms, name)
			}
		}
	}
	r.Text = target.Label + " left your account and erases what it kept."
	if len(platforms) > 0 {
		r.Text += " It may have held your platform logins, so reconnect " + joinAnd(platforms) + " to be safe."
	}
	d.emit("devices:reconnect", r)
	return nil
}

func joinAnd(list []string) string {
	if len(list) < 2 {
		return strings.Join(list, "")
	}
	return strings.Join(list[:len(list)-1], ", ") + " and " + list[len(list)-1]
}

// Join links this computer to an account with the link or code a device of the account shows. Its progress goes
// to the "devices:link" event; the account, posts and logins arrive through the sync.
func (d *DeviceService) Join(ctx context.Context, link, name string) (*Identity, error) {
	// a new try waits until a cancelled one has cleaned up
	d.linkMu.Lock()
	defer d.linkMu.Unlock()
	if _, err := arsync.ParseLink(link); err != nil {
		return nil, codeErr("bad_link", "that is not a Myna link. Copy it again from your other device")
	}
	if a, err := d.accounts.Current(); err != nil || a != nil {
		return nil, cmp.Or(err, errors.New("myna: this computer already has an account"))
	}
	d.mu.Lock()
	busy := d.joining != nil || d.node != nil
	d.mu.Unlock()
	if busy {
		return nil, errors.New("myna: this computer is already linking")
	}
	id, err := linkKey(d.dir)
	if err != nil {
		return nil, err
	}
	if name = strings.TrimSpace(name); name == "" || utf8.RuneCountInString(name) > 40 {
		name = hostName(id)
	}
	var n *arsync.Node
	err = unlocked(func() (err error) {
		n, err = arsync.Open(ctx, d.config(id, nil, name))
		return err
	})
	if err != nil {
		clearLink(d.dir)
		return nil, err
	}
	d.mu.Lock()
	d.joining = n
	d.mu.Unlock()
	d.emit("devices:link", LinkStep{Step: "looking", Text: "Looking for the other device"})
	// a lookup made before the network is up waits for the next round, a minute later
	offline := time.Now().Add(offlineAfter)
	for n.Status().Network != arsync.NetOnline && ctx.Err() == nil {
		if !offline.IsZero() && time.Now().After(offline) {
			offline = time.Time{}
			d.emit("devices:link", LinkStep{Step: "offline", Text: linkOffline})
		}
		select {
		case <-ctx.Done():
		case <-time.After(50 * time.Millisecond):
		}
	}
	err = n.Join(ctx, link, name)
	d.mu.Lock()
	d.joining = nil
	d.mu.Unlock()
	var cert *koloid.DeviceCert
	if err == nil {
		cert, err = koloid.LoadCert(filepath.Join(d.dir, "device.cert"))
	}
	if err != nil {
		n.Close()
		keysOf(id).Delete("data-keys")
		clearLink(d.dir)
		if ctx.Err() != nil {
			return nil, errCancelled
		}
		return nil, deviceErr(err)
	}
	a := Identity{Person: hex.EncodeToString(cert.Person()), Device: deviceLabel(id.PublicKey()), Words: WordsElsewhere, NoReminders: true}
	d.attach(n, keysOf(id))
	if err := d.store.Put("version", storeVersion); err != nil {
		return nil, err
	}
	if err := writeAccount(d.dir, &a); err != nil {
		return nil, err
	}
	return d.accounts.Current()
}

// StartFresh is for a computer restored with the words while no other device of the person comes online: it
// starts a new, empty account state with the same words. What the lost devices had is not brought back.
func (d *DeviceService) StartFresh(name string) (*Identity, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 40 {
		return nil, errors.New("myna: a name has 1 to 40 characters")
	}
	a, err := d.accounts.account()
	if err != nil {
		return nil, err
	}
	n, err := d.ready()
	if err != nil {
		return nil, err
	}
	if n.Status().State != arsync.StateWaiting || a.Words == WordsElsewhere {
		return nil, codeErr("invalid_state", "this computer already has your account")
	}
	person, err := wordsPerson(a.Person)
	if err != nil {
		return nil, err
	}
	defer person.Clear()
	id, err := koloid.Load(filepath.Join(d.dir, "device.key"))
	if err != nil {
		return nil, err
	}
	cert, err := koloid.LoadCert(filepath.Join(d.dir, "device.cert"))
	if err != nil {
		return nil, err
	}
	d.close()
	if err := os.RemoveAll(filepath.Join(d.dir, "sync")); err != nil {
		return nil, err
	}
	if err := d.found(id, cert, person, false); err != nil {
		return nil, err
	}
	a.Name = name
	if err := d.store.Put("profile", profile{Name: a.Name}); err != nil {
		return nil, err
	}
	return a, nil
}

func deviceErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, arsync.ErrNotApprover):
		return codeErr("not_approver", "only a device that can approve devices can do this. Use the device where you made your account")
	case errors.Is(err, arsync.ErrNeedsWords):
		return codeErr("needs_words", "removing that device needs your 24 words. Remove it from the device where you made your account")
	case errors.Is(err, arsync.ErrWrongDigits):
		return codeErr("wrong_digits", "those digits match no device asking to join. Check them on the new device")
	case errors.Is(err, arsync.ErrNotReady):
		return errJoining
	case errors.Is(err, arsync.ErrNotFound):
		return codeErr("not_found", "there is no such device or request")
	}
	return syncErr(err)
}

// report logs a panic of a background goroutine instead of closing the app.
func report(what string) {
	if r := recover(); r != nil {
		log.Printf("myna: %s: %v\n%s", what, r, debug.Stack())
	}
}
