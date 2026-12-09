// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	koloid "github.com/ciranda-dev/kolo-id"
	kolorelay "github.com/ciranda-dev/kolo-relay"
	kolosecure "github.com/ciranda-dev/kolo-secure"
	koloswarm "github.com/ciranda-dev/kolo-swarm"
	arsync "github.com/ciranda-dev/myna/internal/sync"
)

// relaySees is the one line every place that offers a relay shows.
const relaySees = "A relay passes the encrypted traffic between your devices when they cannot connect directly. It cannot read your data or pretend to be one of your devices; it can see which devices talk, when and how much."

const relayTestWait = 20 * time.Second

// RelaySetting is the person's own kolo-relay. An empty one in the synced record means it was removed.
type RelaySetting struct {
	Address string `json:"address"`
	Key     string `json:"key"`
}

func (r RelaySetting) String() string {
	if r.Address == "" {
		return ""
	}
	return r.Address + "@" + r.Key
}

// RelayInfo is what Settings > Devices and myna relay show.
type RelayInfo struct {
	Relay *RelaySetting `json:"relay"`
	// Status is none, ok, warn or wait: how the relay is doing for this device, as the sync last reported it.
	Status string `json:"status"`
	Text   string `json:"text"`
	Sees   string `json:"sees"`
	// The keys go on the relay's list of allowed keys.
	ThisDevice string        `json:"thisDevice"`
	Devices    []RelayDevice `json:"devices"`
}

type RelayDevice struct {
	Label string `json:"label"`
	Name  string `json:"name"`
	Key   string `json:"key"`
	This  bool   `json:"this"`
}

// RelayTest is the answer of the relay to a reservation made with a throwaway key, and what this device's sync says.
type RelayTest struct {
	OK     bool   `json:"ok"`
	Status string `json:"status"`
	Text   string `json:"text"`
}

// parseRelay reads an address and a key, or one host:port@key in address, the format of kolo-swarm's relay lists.
func parseRelay(address, key string) (RelaySetting, error) {
	address, key = strings.TrimSpace(address), strings.TrimSpace(key)
	if a, k, ok := strings.Cut(address, "@"); ok {
		address, key = a, k
	}
	if address == "" || key == "" {
		return RelaySetting{}, codeErr("bad_relay", "a relay needs its address (host:port) and its key (64 hex characters)")
	}
	rs, err := koloswarm.ParseRelays(address + "@" + key)
	if err != nil || len(rs) != 1 {
		return RelaySetting{}, codeErr("bad_relay", "that is not a relay: write its address as host:port, an IPv4 address or a name, and its key as 64 hex characters")
	}
	return RelaySetting{Address: rs[0].Addr, Key: hex.EncodeToString(rs[0].PublicKey)}, nil
}

// The relay is a file next to the device key: the sync needs it before it opens, a new device before its account.
func relayPath(dir string) string { return filepath.Join(dir, "relay") }

func loadRelay(dir string) RelaySetting {
	b, err := os.ReadFile(relayPath(dir))
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("myna: the relay file cannot be read, so none is used: %v", err)
		}
		return RelaySetting{}
	}
	r, err := parseRelay(string(b), "")
	if err != nil {
		log.Printf("myna: the relay file is not a relay, so none is used: %v", err)
		return RelaySetting{}
	}
	return r
}

func saveRelay(dir string, r RelaySetting) error {
	if r.Address == "" {
		if err := os.Remove(relayPath(dir)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return writeFile(relayPath(dir), []byte(r.String()+"\n"))
}

// linkKey is kept across tries, so the key already put on a relay's list stays right.
func linkKey(dir string) (*koloid.Identity, error) {
	if err := clearLink(dir); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "device.key")
	id, err := koloid.Load(path)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err := clearDevice(dir); err != nil {
		return nil, err
	}
	if id, err = koloid.Generate(); err != nil {
		return nil, err
	}
	if err := id.SaveNew(path); err != nil {
		return nil, plainErr(err)
	}
	return id, nil
}

// ensureKey makes the key of a computer without an account, if it has none yet; it changes nothing else.
func ensureKey(dir string) error {
	path := filepath.Join(dir, "device.key")
	if _, err := koloid.Load(path); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := secureData(dir); err != nil {
		return err
	}
	id, err := koloid.Generate()
	if err != nil {
		return err
	}
	return plainErr(id.SaveNew(path))
}

// clearLink removes what a link that did not finish left, except the key.
func clearLink(dir string) error {
	if err := secureData(dir); err != nil {
		return err
	}
	for _, name := range []string{"device.cert", "sync"} {
		if err := os.RemoveAll(filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	return nil
}

func (d *DeviceService) relays() []string {
	if r := loadRelay(d.dir).String(); r != "" {
		return []string{r}
	}
	return nil
}

func (d *DeviceService) Relay() (*RelayInfo, error) {
	r := loadRelay(d.dir)
	info := &RelayInfo{Status: "none", Sees: relaySees, Devices: []RelayDevice{},
		Text: "Myna connects your devices directly, which works on most networks."}
	if id, err := koloid.Load(filepath.Join(d.dir, "device.key")); err == nil {
		info.ThisDevice = hex.EncodeToString(id.PublicKey())
	}
	if list, err := d.Devices(); err == nil {
		for _, v := range list {
			info.Devices = append(info.Devices, RelayDevice{Label: v.Label, Name: v.Name, Key: v.ID, This: v.This})
		}
	}
	if r.Address == "" {
		return info, nil
	}
	info.Relay = &r
	info.Status, info.Text = "wait", "Used only when your devices cannot connect directly."
	n := d.live()
	if n == nil {
		return info, nil
	}
	for _, st := range n.Relays() {
		if st.Key == r.Key {
			info.Status, info.Text = relayState(st)
		}
	}
	return info, nil
}

func relayState(st arsync.RelayState) (string, string) {
	if st.Held {
		return "ok", "Ready: your other devices can reach this one through it when the direct way fails."
	}
	switch st.Err {
	case arsync.RelayNotAllowed:
		return "warn", "Your relay answers but does not let this device in. Add this device's key to its list."
	case arsync.RelayWrongKey:
		return "warn", "Something answers at that address, but not with that key. Copy the key again from your relay."
	case arsync.RelayBusy:
		return "warn", "Your relay answers but is full right now. Myna tries again."
	case arsync.RelayIdle:
		return "wait", "Used only when your devices cannot connect directly."
	case arsync.RelayUnusable:
		return "warn", "That relay cannot be used: check its key."
	}
	return "warn", "Your relay does not answer. Check its address, that it runs, and that its UDP port is open. Myna tries again."
}

// SetRelay keeps the person's relay on this device and on their other devices, and restarts the sync to use it.
func (d *DeviceService) SetRelay(ctx context.Context, address, key string) (*RelayInfo, error) {
	r, err := parseRelay(address, key)
	if err != nil {
		return nil, err
	}
	var a *Identity
	if d.accounts != nil {
		if a, err = d.accounts.Current(); err != nil {
			return nil, err
		}
	}
	// a computer without an account gets its key now, for the relay's list before it links
	if a == nil {
		if err := ensureKey(d.dir); err != nil {
			return nil, err
		}
	}
	return d.useRelay(r)
}

// RemoveRelay stops using the relay here and on the person's other devices.
func (d *DeviceService) RemoveRelay(ctx context.Context) (*RelayInfo, error) {
	return d.useRelay(RelaySetting{})
}

// useRelay saves r here and in the synced record, answers, then restarts the sync when the relay changed.
func (d *DeviceService) useRelay(r RelaySetting) (*RelayInfo, error) {
	d.relayMu.Lock()
	changed, err := d.applyRelay(r, true)
	var info *RelayInfo
	if err == nil {
		info, err = d.Relay()
	}
	d.relayMu.Unlock()
	if changed {
		go d.restart()
	}
	return info, err
}

func (d *DeviceService) applyRelay(r RelaySetting, share bool) (bool, error) {
	changed := loadRelay(d.dir) != r
	if changed {
		if err := saveRelay(d.dir, r); err != nil {
			return false, plainErr(err)
		}
	}
	if share && d.store != nil {
		if n, _ := d.ready(); n != nil {
			if err := d.store.Put("relay", r); err != nil {
				return changed, codeErr("relay_not_shared", "the relay is saved on this device, but it could not reach your other devices' settings yet: "+toWire(err).Message+". Save it again later")
			}
		}
	}
	return changed, nil
}

// restart reopens the sync with the relay, since kolo-swarm reads it only at start; once no upload or send runs.
func (d *DeviceService) restart() {
	defer report("restarting the sync for the relay")
	for d.posts != nil && d.posts.busy() {
		time.Sleep(2 * time.Second)
	}
	d.life.Lock()
	defer d.life.Unlock()
	d.mu.Lock()
	running := d.node != nil && !d.stopped
	d.mu.Unlock()
	if !running {
		return
	}
	d.closeNode()
	var err error
	for wait := time.Second; wait <= 8*time.Second; wait *= 2 {
		if err = d.open(); err == nil {
			break
		}
		log.Printf("myna: reopening the sync for the relay: %v", err)
		time.Sleep(wait)
	}
	d.mu.Lock()
	d.syncErr = ""
	if err != nil {
		d.syncErr = toWire(err).Message
	}
	d.mu.Unlock()
	d.emit("devices:status", d.Status())
}

func (s *PostService) busy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.running) > 0
}

// syncRelay applies the account's relay; a relay set here only to link stays until the account has one.
func (d *DeviceService) syncRelay() {
	defer report("syncing the relay")
	d.relayMu.Lock()
	defer d.relayMu.Unlock()
	var r RelaySetting
	ok, err := d.store.Get("relay", &r)
	if err != nil {
		log.Printf("myna: reading the account's relay: %v", err)
		return
	}
	if !ok {
		return
	}
	if r.Address != "" {
		if r, err = parseRelay(r.Address, r.Key); err != nil {
			log.Printf("myna: the account's relay is not a relay: %v", err)
			return
		}
	}
	changed, err := d.applyRelay(r, false)
	if err != nil {
		log.Printf("myna: using the account's relay: %v", err)
	}
	if changed {
		go d.restart()
	}
}

// TestRelay reserves with a throwaway key, so the place this device's sync holds is not replaced.
func (d *DeviceService) TestRelay(ctx context.Context, address, key string) (*RelayTest, error) {
	r := loadRelay(d.dir)
	if strings.TrimSpace(address) != "" {
		var err error
		if r, err = parseRelay(address, key); err != nil {
			return nil, err
		}
	}
	if r.Address == "" {
		return nil, codeErr("no_relay", "there is no relay to test. Add one first")
	}
	ctx, cancel := context.WithTimeout(ctx, relayTestWait)
	defer cancel()
	out := probeRelay(ctx, r)
	if !out.OK || r != loadRelay(d.dir) {
		return out, nil
	}
	if n := d.live(); n != nil {
		for _, st := range n.Relays() {
			if st.Key == r.Key {
				if status, text := relayState(st); status == "warn" {
					out.Status, out.Text = status, "Your relay answers. "+text
				}
			}
		}
	}
	return out, nil
}

func probeRelay(ctx context.Context, r RelaySetting) *RelayTest {
	id, err := koloid.Generate()
	if err != nil {
		return &RelayTest{Status: "fail", Text: plain(err)}
	}
	key, _ := hex.DecodeString(r.Key)
	addr, err := relayAddr(ctx, r.Address)
	if err != nil {
		return &RelayTest{Status: "fail", Text: "That name has no IPv4 address here. Check the relay's address."}
	}
	res, err := kolorelay.Reserve(ctx, addr, key, id, nil)
	switch {
	case err == nil:
		go res.Close()
		return &RelayTest{OK: true, Status: "warn", Text: "Your relay works, but it lets any key in, so anyone who knows it can use it. Limit it to your devices' keys."}
	case errors.Is(err, kolorelay.ErrNotAllowed):
		return &RelayTest{OK: true, Status: "ok", Text: "Your relay works and refuses keys it does not list. Make sure each of your devices' keys is on its list."}
	case errors.Is(err, kolosecure.ErrUnexpectedPeer):
		return &RelayTest{Status: "fail", Text: "Something answers at that address, but not with that key. Copy the key again from your relay."}
	case errors.Is(err, kolorelay.ErrLimit):
		return &RelayTest{OK: true, Status: "warn", Text: "Your relay answers but is full right now."}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &RelayTest{Status: "fail", Text: "Your relay did not answer within " + fmt.Sprint(int(relayTestWait.Seconds())) + " seconds. Check its address, that it runs, and that its UDP port is open to this network."}
	}
	log.Printf("myna: testing the relay: %v", err)
	return &RelayTest{Status: "fail", Text: "Myna could not reach your relay at that address. Check it, that the relay runs, and that its UDP port is open to this network."}
}

// relayAddr resolves a relay name to IPv4, as kolo-swarm does for its own dials.
func relayAddr(ctx context.Context, addr string) (string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", err
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return addr, nil
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
	if err != nil || len(ips) == 0 {
		return "", fmt.Errorf("myna: %s has no IPv4 address", host)
	}
	return net.JoinHostPort(ips[0].Unmap().String(), port), nil
}

func (d *DeviceService) relayCall(ctx context.Context, method string, params json.RawMessage) (any, error) {
	var in struct {
		Address string `json:"address"`
		Key     string `json:"key"`
	}
	if err := decode(params, &in); err != nil {
		return nil, err
	}
	switch method {
	case "relay.show":
		return d.Relay()
	case "relay.set":
		return d.SetRelay(ctx, in.Address, in.Key)
	case "relay.remove":
		return d.RemoveRelay(ctx)
	case "relay.test":
		return d.TestRelay(ctx, in.Address, in.Key)
	case "devices.status":
		return d.Status(), nil
	}
	return nil, codeErr("bad_request", "Myna has no method "+method)
}
