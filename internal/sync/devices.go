// SPDX-License-Identifier: AGPL-3.0-only

package sync

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	kolobraid "github.com/ciranda-dev/kolo-braid"
	"github.com/ciranda-dev/kolo-braid/devices"
	koloid "github.com/ciranda-dev/kolo-id"
)

// Network states. None of them is an error: the node keeps trying.
const (
	NetConnecting   = "connecting"
	NetOnline       = "online"
	NetReconnecting = "reconnecting"
	NetOffline      = "offline"
)

// Device states of this node.
const (
	StateUnlinked = "unlinked" // a new device that can only Join
	StateWaiting  = "waiting"  // linked or restored, waiting for a device of the account to let it in and send the key
	StateReady    = "ready"
)

type Device struct {
	ID       string    `json:"id"`
	Label    string    `json:"label"` // "Mac · 1a2b3c"
	Name     string    `json:"name"`
	Kind     string    `json:"kind"`
	Approver bool      `json:"approver"`
	This     bool      `json:"this"`
	Online   bool      `json:"online"`
	LastSync time.Time `json:"lastSync"`
}

type Status struct {
	State   string `json:"state"`
	Network string `json:"network"`
	// Connected counts the devices syncing with this one now.
	Connected int `json:"connected"`
	// Unsent counts the writes made here while no other device was syncing; they go out when one connects.
	Unsent  int      `json:"unsent"`
	Devices []Device `json:"devices"`
	// Reach says, for the other devices that are not syncing now, what kolo-swarm reported about the way to them.
	Reach []Reach `json:"reach"`
}

func (n *Node) setNet(state string) {
	n.mu.Lock()
	n.net = state
	n.mu.Unlock()
	n.kick()
}

// Status describes this device, the network and the roster.
func (n *Node) Status() Status {
	n.mu.Lock()
	s := Status{Network: n.net, Unsent: n.unsent, State: StateWaiting}
	switch {
	case n.cert == nil:
		s.State = StateUnlinked
	case n.braid != nil:
		select {
		case <-n.keyReady:
			s.State = StateReady
		default:
		}
	}
	for _, p := range n.peers {
		p.mu.Lock()
		if p.syncing {
			s.Connected++
		}
		p.mu.Unlock()
	}
	n.mu.Unlock()
	s.Devices, _ = n.Devices()
	s.Reach = []Reach{}
	now := time.Now()
	n.mu.Lock()
	for _, d := range s.Devices {
		if d.This || d.Online {
			continue
		}
		if r := n.reachLocked(d.ID, now); r != nil {
			s.Reach = append(s.Reach, *r)
		}
	}
	n.mu.Unlock()
	return s
}

func (n *Node) emitStatus() {
	s := n.Status()
	raw, _ := json.Marshal(s)
	n.mu.Lock()
	same := string(raw) == n.lastStatus
	n.lastStatus = string(raw)
	n.mu.Unlock()
	if !same {
		n.emit(Event{Kind: EventStatus})
	}
}

// Devices lists the devices of the person in the roster that are not revoked.
func (n *Node) Devices() ([]Device, error) {
	b := n.currentBraid()
	if b == nil {
		return nil, ErrNotReady
	}
	keys := n.keySet()
	v := b.View()
	defer v.Close()
	n.mu.Lock()
	person := n.person
	online := map[string]bool{}
	for k, p := range n.peers {
		p.mu.Lock()
		online[k] = p.syncing
		p.mu.Unlock()
	}
	last := make(map[string]time.Time, len(n.lastSync))
	for k, t := range n.lastSync {
		last[k] = t
	}
	n.mu.Unlock()
	certs, err := n.roster.Devices(v, person)
	if err != nil {
		return nil, err
	}
	var out []Device
	for _, c := range certs {
		key := c.Device()
		revs, err := n.roster.RevocationsOf(v, person, c)
		if err != nil || c.Verify(&koloid.VerifyOptions{Person: person, Now: time.Now(), Revocations: revs}) != nil || !isMember(v, key) {
			continue
		}
		id := hex.EncodeToString(key)
		d := Device{ID: id, Kind: "Device", Approver: c.Approver(), This: key.Equal(n.id.PublicKey()), Online: online[string(key)],
			LastSync: last[string(key)]}
		if raw, err := n.values.Get(v, []byte(nameKey+id)); err == nil {
			if plain, _, err := open(keys, nameKey+id, raw); err == nil {
				var r deviceRecord
				if json.Unmarshal(plain, &r) == nil {
					d.Name, d.Kind = r.Name, r.Kind
				}
			}
		}
		if d.Online || d.This {
			d.LastSync = time.Now()
		}
		d.Label = d.Kind + " · " + id[:6]
		out = append(out, d)
	}
	slices.SortFunc(out, func(a, b Device) int {
		switch {
		case a.This && !b.This:
			return -1
		case b.This && !a.This:
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out, nil
}

// Rename gives a device of the roster a new name.
func (n *Node) Rename(ctx context.Context, id, name string) error {
	if key, err := hex.DecodeString(id); err != nil || len(key) != ed25519.PublicKeySize {
		return ErrNotFound
	}
	kind := "Device"
	if plain, _, err := n.get(nameKey + id); err == nil {
		var r deviceRecord
		if json.Unmarshal(plain, &r) == nil {
			kind = r.Kind
		}
	}
	return n.writeName(ctx, id, name, kind)
}

// RemoveDevice removes a device from the account: its certificate is revoked in the roster, every device refuses it
// from then on, it erases its copy the next time it learns it was removed, and the data key is rotated so it cannot
// read anything written afterwards. An approving device removes ordinary devices; removing a device that can approve
// needs person, the identity of the 24 words, which RemoveDevice does not keep.
func (n *Node) RemoveDevice(ctx context.Context, id string, person *koloid.Identity) error {
	key, err := hex.DecodeString(id)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return ErrNotFound
	}
	b, err := n.writable()
	if err != nil {
		return err
	}
	n.mu.Lock()
	me, personKey := n.cert, n.person
	n.mu.Unlock()
	if bytes.Equal(key, n.id.PublicKey()) {
		return errors.New("sync: this device cannot remove itself; remove it from another device")
	}
	v := b.View()
	target, err := n.roster.Cert(v, personKey, key)
	v.Close()
	if errors.Is(err, kolobraid.ErrNotFound) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	var rev *koloid.Revocation
	var revoked *koloid.DeviceCert
	switch {
	case person != nil:
		if !person.PublicKey().Equal(personKey) {
			return errors.New("sync: these words are of another account")
		}
		rev, err = person.RevokeDevice(&koloid.RevokeOptions{Person: personKey, Device: key, UpToSerial: target.Serial()})
	case target.Approver():
		return ErrNeedsWords
	case !me.Approver():
		return ErrNotApprover
	default:
		rev, err = n.id.RevokeDevice(&koloid.RevokeOptions{Person: personKey, Device: key, SignerCert: me, Target: target})
		revoked = target
	}
	if err != nil {
		return err
	}
	n.mu.Lock()
	n.excludeNow[string(key)] = true
	n.mu.Unlock()
	if target.Approver() {
		n.recertify(ctx, b, person, key)
	}
	body, err := devices.RevocationBody(rev, revoked)
	if err != nil {
		return err
	}
	if _, err := b.Append(ctx, body); err != nil {
		return err
	}
	v = b.View()
	seat := slices.ContainsFunc(v.Members(), func(m kolobraid.Member) bool { return m.Seat && m.Key.Equal(key) })
	v.Close()
	if seat {
		if err := n.takeSettlement(ctx, b); err != nil {
			return err
		}
	}
	if _, err := b.RemoveMember(ctx, key); err != nil {
		return err
	}
	return n.rotate(ctx, b, key)
}

// rotate makes the next generation of the data key, keeps it in the keychain first, names it in the replicated state
// with the removed device excluded, and re-seals the values under it. The key itself only travels to trusted devices,
// over their authenticated connections.
func (n *Node) rotate(ctx context.Context, b *kolobraid.Braid, removed ed25519.PublicKey) error {
	v := b.View()
	recs := genRecords(v)
	v.Close()
	next := uint64(1)
	if len(recs) > 0 {
		next = recs[len(recs)-1].gen + 1
	}
	key := newKey()
	if _, err := n.addKeys([]dataKey{{gen: next, key: key}}); err != nil {
		return err
	}
	rec := genRecord{gen: next, key: keyID(key), excluded: [][]byte{removed}}
	if _, err := b.Append(ctx, rec.encode()); err != nil {
		return err
	}
	var won bool
	if !n.await(ctx, func() bool {
		v := b.View()
		defer v.Close()
		raw, err := v.Get(binary.BigEndian.AppendUint64(bytes.Clone(genPrefix), next))
		if err != nil {
			return false
		}
		r, err := decodeGenRecord(raw)
		won = err == nil && r.key == rec.key
		return true
	}) {
		return ErrNotApplied
	}
	if !won {
		return errors.New("sync: another device rotated the key at the same time; try again")
	}
	n.notify()
	n.kick()
	n.reseal(ctx, b)
	return nil
}

func (n *Node) loadLastSync() {
	n.db.Scan([]byte("m/seen/"), []byte("m/seen0"), false, 0, func(k, v []byte) bool {
		if len(v) == 8 {
			n.lastSync[string(k[len("m/seen/"):])] = time.Unix(0, int64(binary.BigEndian.Uint64(v)))
		}
		return true
	})
}

func (n *Node) saveLastSync() {
	n.mu.Lock()
	last := make(map[string]time.Time, len(n.lastSync))
	for k, t := range n.lastSync {
		last[k] = t
	}
	n.mu.Unlock()
	batch := n.db.NewBatch()
	for k, t := range last {
		batch.Put(append([]byte("m/seen/"), k...), binary.BigEndian.AppendUint64(nil, uint64(t.UnixNano())))
	}
	if err := batch.Commit(); err != nil {
		n.logf("keeping the last sync times: %v", err)
	}
}

// takeSettlement makes this device the one that settles, before the device that settled is removed: the change needs
// one more round of the old settler, so it completes only while that device is online. Past handoverWait it goes on
// without it, and the state stays tentative until the old settler is back.
func (n *Node) takeSettlement(ctx context.Context, b *kolobraid.Braid) error {
	before := b.Status().Config
	if _, err := b.SetSettlers(ctx, []ed25519.PublicKey{n.id.PublicKey()}, kolobraid.Majority); err != nil {
		return fmt.Errorf("sync: handing settlement over: %w", err)
	}
	t := time.NewTimer(handoverWait)
	defer t.Stop()
	for {
		ch := n.changed()
		if s := b.Status(); s.Config != before && s.PendingConfig == nil {
			return nil
		}
		select {
		case <-ch:
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
			n.report(errors.New("sync: the removed device did not hand settlement over; changes stay tentative until it is back"))
			return nil
		}
	}
}

// recertify gives the devices that the approver being removed linked a new certificate from the person key, since
// revoking an approver voids every certificate it issued. Only the devices connected now get one; the others are
// refused like the removed device and must be linked again.
func (n *Node) recertify(ctx context.Context, b *kolobraid.Braid, person *koloid.Identity, approver ed25519.PublicKey) {
	v := b.View()
	certs, err := n.roster.Devices(v, n.person)
	v.Close()
	if err != nil {
		return
	}
	var offered []*koloid.DeviceCert
	for _, c := range certs {
		if !c.Issuer().Equal(approver) || c.Device().Equal(n.id.PublicKey()) {
			continue
		}
		n.mu.Lock()
		p := n.peers[string(c.Device())]
		n.mu.Unlock()
		if p == nil {
			continue
		}
		offer, err := person.OfferDeviceCert(c.Device(), &koloid.IssueOptions{Serial: c.Serial() + 1})
		if err != nil {
			continue
		}
		p.send(msg{kind: msgOffer, a: offer.Encode()})
		offered = append(offered, c)
	}
	ctx, cancel := context.WithTimeout(ctx, handoverWait)
	defer cancel()
	n.await(ctx, func() bool {
		v := b.View()
		defer v.Close()
		for _, c := range offered {
			if now, err := n.roster.Cert(v, n.person, c.Device()); err != nil || now.Serial() <= c.Serial() {
				return false
			}
		}
		return true
	})
}

// onOffer takes a new certificate from the person key, offered by a device of the roster, and records it.
func (n *Node) onOffer(p *peer, raw []byte) {
	b := n.currentBraid()
	if b == nil {
		return
	}
	v := b.View()
	ok := n.trusted(v, genRecords(v), p.key)
	v.Close()
	offer, err := koloid.DecodeCertOffer(raw)
	if !ok || err != nil {
		return
	}
	n.mu.Lock()
	cert, person := n.cert, n.person
	n.mu.Unlock()
	next, err := n.id.AcceptDeviceCert(offer, person)
	if err != nil || next.Serial() <= cert.Serial() || !next.Issuer().Equal(person) {
		return
	}
	if n.cfg.CertPath != "" {
		if err := koloid.SaveCert(n.cfg.CertPath, next); err != nil {
			n.report(fmt.Errorf("sync: keeping the new certificate: %w", err))
			return
		}
	}
	body, err := devices.CertBody(next)
	if err != nil {
		return
	}
	n.mu.Lock()
	n.cert = next
	n.mu.Unlock()
	ctx, cancel := context.WithTimeout(n.ctx, admitWait)
	defer cancel()
	if _, err := b.Append(ctx, body); err != nil {
		n.report(fmt.Errorf("sync: recording the new certificate: %w", err))
	}
}
