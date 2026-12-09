// SPDX-License-Identifier: AGPL-3.0-only

package sync

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"time"

	kolobraid "github.com/ciranda-dev/kolo-braid"
	koloid "github.com/ciranda-dev/kolo-id"
)

// Change is one change of the state, as Watch delivers it.
type Change struct {
	Key     string
	Value   []byte
	Deleted bool
	// Remote is set for a change that came from another device.
	Remote bool
	// Resync says changes were dropped because the reader was slow: read everything again with List.
	Resync bool
}

// Item is one key and its value.
type Item struct {
	Key   string
	Value []byte
}

type watcher struct {
	prefix   string
	ch       chan Change
	overflow bool
}

type seenValue struct{ env, plain [32]byte }

// apply turns the braid's order into the view, the same on every device: the roster, the sealed key-value map and the
// generations of the data key.
func (n *Node) apply(tx *kolobraid.Tx, e *kolobraid.Entry) error {
	if e.Kind != kolobraid.KindData {
		return nil
	}
	if ok, err := n.roster.Apply(tx, e); ok || err != nil {
		return err
	}
	if ok, err := n.values.Apply(tx, e); ok || err != nil {
		return err
	}
	if isGenRecord(e.Body) {
		return applyGen(tx, e)
	}
	return kolobraid.Reject("sync: unknown entry")
}

func applyGen(tx *kolobraid.Tx, e *kolobraid.Entry) error {
	m, ok := tx.Member(e.Writer)
	if !ok || m.Roles&kolobraid.RoleAdmin == 0 {
		return kolobraid.Reject("sync: a generation from a device that is not an admin")
	}
	r, err := decodeGenRecord(e.Body)
	if err != nil {
		return kolobraid.Reject(err.Error())
	}
	var cur uint64
	switch v, err := tx.Get(genCurrent); {
	case err == nil && len(v) == 8:
		cur = binary.BigEndian.Uint64(v)
	case err != nil && !errors.Is(err, kolobraid.ErrNotFound):
		return err
	}
	if r.gen != cur+1 {
		return kolobraid.Reject("sync: a generation out of turn")
	}
	if err := tx.Put(binary.BigEndian.AppendUint64(bytes.Clone(genPrefix), r.gen), e.Body); err != nil {
		return err
	}
	return tx.Put(genCurrent, binary.BigEndian.AppendUint64(nil, r.gen))
}

// allowValue is the conflict rule a write must pass at its position in the order, the same on every device. A delete
// always passes and the last write in the order wins, except that a versioned value never replaces a newer version
// and a re-seal only replaces the exact value it names.
func allowValue(tx *kolobraid.Tx, e *kolobraid.Entry, key []byte, del bool) bool {
	if del {
		return true
	}
	raw, err := kvValue(e.Body)
	if err != nil {
		return false
	}
	v, err := decodeEnvelope(raw)
	if err != nil {
		return false
	}
	cur, err := tx.Get(append(bytes.Clone(valuesPrefix), key...))
	if err != nil {
		return errors.Is(err, kolobraid.ErrNotFound) && v.prev == nil
	}
	if v.prev != nil {
		h := sha256.Sum256(cur)
		return bytes.Equal(h[:], v.prev)
	}
	if v.version == 0 {
		return true
	}
	c, err := decodeEnvelope(cur)
	return err != nil || c.version < v.version
}

func genRecords(v *kolobraid.Snapshot) []genRecord {
	var out []genRecord
	for _, raw := range v.Scan(genPrefix, []byte("g0")) {
		if r, err := decodeGenRecord(raw); err == nil {
			out = append(out, r)
		}
	}
	return out
}

func (n *Node) loadKeys() error {
	raw, err := n.cfg.Keys.Load(keyringName)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	keys, err := decodeKeys(raw)
	if err != nil {
		return fmt.Errorf("sync: the data keys in the keychain: %w", err)
	}
	n.mu.Lock()
	for _, k := range keys {
		n.keys[keyID(k.key)] = k
	}
	n.mu.Unlock()
	return nil
}

// addKeys keeps new keys in the keychain before they are used.
func (n *Node) addKeys(keys []dataKey) (bool, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	added := false
	for _, k := range keys {
		if _, ok := n.keys[keyID(k.key)]; !ok && len(n.keys) < maxKeys {
			n.keys[keyID(k.key)] = k
			added = true
		}
	}
	if !added {
		return false, nil
	}
	all := make([]dataKey, 0, len(n.keys))
	for _, k := range n.keys {
		all = append(all, k)
	}
	slices.SortFunc(all, func(a, b dataKey) int { return bytes.Compare(a.key, b.key) })
	return true, n.cfg.Keys.Save(keyringName, encodeKeys(all))
}

func (n *Node) keySet() map[[32]byte]dataKey {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := make(map[[32]byte]dataKey, len(n.keys))
	for id, k := range n.keys {
		out[id] = k
	}
	return out
}

// sealKey is the key of the newest generation this device holds.
func sealKey(recs []genRecord, keys map[[32]byte]dataKey) (dataKey, bool) {
	for _, r := range slices.Backward(recs) {
		if k, ok := keys[r.key]; ok && k.gen == r.gen {
			return k, true
		}
	}
	return dataKey{}, false
}

func checkKey(key string) error {
	if key == "" || len(key) > 1024 {
		return ErrBadKey
	}
	return nil
}

// Put sets key to value and returns once this device applied it, at most 5 seconds after the write.
func (n *Node) Put(ctx context.Context, key string, value []byte) error {
	if err := checkKey(key); err != nil {
		return err
	}
	_, err := n.put(ctx, appKey+key, 0, value)
	return err
}

// PutVersioned writes a value with a version, for a secret that rotates: the highest version wins, and a write whose
// version is not above the stored one is refused with ErrStale, here and at its place in the order on every device.
// When two devices write the same version at once, one wins everywhere and the other gets ErrStale.
func (n *Node) PutVersioned(ctx context.Context, key string, version uint64, value []byte) error {
	if err := checkKey(key); err != nil {
		return err
	}
	if version == 0 {
		return errors.New("sync: a version starts at 1")
	}
	if cur, _, err := n.GetVersioned(key); err == nil && cur >= version {
		return ErrStale
	} else if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	raw, err := n.put(ctx, appKey+key, version, value)
	if err != nil {
		return err
	}
	b := n.currentBraid()
	var won, decided bool
	n.await(ctx, func() bool {
		v := b.View()
		defer v.Close()
		cur, err := n.values.Get(v, []byte(appKey+key))
		if err != nil {
			return false
		}
		env, err := decodeEnvelope(cur)
		if err != nil || env.version < version {
			return false
		}
		won, decided = bytes.Equal(cur, raw), true
		return true
	})
	switch {
	case !decided:
		return ErrNotApplied
	case !won:
		return ErrStale
	}
	n.sawVersion(appKey+key, version, nil)
	return nil
}

// GetVersioned returns the value of key and its version, 0 for a value Put wrote. While kolo-braid settles, a read can
// briefly show an older value: below a version this device already saw, it waits a little for the newer one.
func (n *Node) GetVersioned(key string) (uint64, []byte, error) {
	name := appKey + key
	n.mu.Lock()
	seen := n.versions[name]
	n.mu.Unlock()
	plain, env, err := n.get(name)
	if env.version < seen {
		ctx, cancel := context.WithTimeout(n.ctx, staleWait)
		n.await(ctx, func() bool {
			plain, env, err = n.get(name)
			return env.version >= seen
		})
		cancel()
	}
	n.sawVersion(name, env.version, err)
	return env.version, plain, err
}

func (n *Node) sawVersion(name string, version uint64, err error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	switch {
	case err == nil && version > 0:
		if len(n.versions) >= maxLocal {
			clear(n.versions)
		}
		n.versions[name] = version
	case err == nil || errors.Is(err, ErrNotFound):
		delete(n.versions, name)
	}
}

// Get returns the value of key: ErrNotFound when there is none, ErrNoKey while its data key has not arrived.
func (n *Node) Get(key string) ([]byte, error) {
	plain, _, err := n.get(appKey + key)
	return plain, err
}

func (n *Node) get(name string) ([]byte, envelope, error) {
	b := n.currentBraid()
	if b == nil {
		return nil, envelope{}, ErrNotReady
	}
	v := b.View()
	raw, err := n.values.Get(v, []byte(name))
	v.Close()
	if errors.Is(err, kolobraid.ErrNotFound) {
		return nil, envelope{}, ErrNotFound
	}
	if err != nil {
		return nil, envelope{}, err
	}
	return open(n.keySet(), name, raw)
}

// Delete removes key. A delete is a write like a put: it beats every write ordered before it.
func (n *Node) Delete(ctx context.Context, key string) error {
	if err := checkKey(key); err != nil {
		return err
	}
	b, err := n.writable()
	if err != nil {
		return err
	}
	name := appKey + key
	n.mu.Lock()
	if len(n.localDel) >= maxLocal {
		clear(n.localDel)
	}
	n.localDel[name] = true
	delete(n.versions, name)
	n.mu.Unlock()
	if err := n.values.Delete(ctx, b, []byte(name)); err != nil {
		return err
	}
	n.wrote()
	n.await(ctx, func() bool {
		v := b.View()
		defer v.Close()
		_, err := n.values.Get(v, []byte(name))
		return errors.Is(err, kolobraid.ErrNotFound)
	})
	return nil
}

// List returns the values whose key starts with prefix, in key order. Values whose data key has not arrived yet are left out.
func (n *Node) List(prefix string) ([]Item, error) {
	b := n.currentBraid()
	if b == nil {
		return nil, ErrNotReady
	}
	keys := n.keySet()
	v := b.View()
	defer v.Close()
	var out []Item
	scan, failed := v.ScanErr(append(bytes.Clone(valuesPrefix), appKey+prefix...), append(bytes.Clone(valuesPrefix), appKey+prefix+"\xff"...))
	for k, raw := range scan {
		name := string(k[len(valuesPrefix):])
		if !strings.HasPrefix(name, appKey+prefix) {
			continue
		}
		plain, _, err := open(keys, name, raw)
		if err != nil {
			continue
		}
		out = append(out, Item{Key: name[len(appKey):], Value: plain})
	}
	return out, failed()
}

// Watch delivers the changes of the keys that start with prefix, local and remote, until ctx ends or the node closes.
// It starts with the changes after the call: read the current values with List.
func (n *Node) Watch(ctx context.Context, prefix string) <-chan Change {
	w := &watcher{prefix: appKey + prefix, ch: make(chan Change, 256)}
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		close(w.ch)
		return w.ch
	}
	n.watchers = append(n.watchers, w)
	n.mu.Unlock()
	n.spawn(func() {
		select {
		case <-ctx.Done():
		case <-n.ctx.Done():
		}
		n.mu.Lock()
		n.watchers = slices.DeleteFunc(n.watchers, func(x *watcher) bool { return x == w })
		close(w.ch)
		n.mu.Unlock()
	})
	return w.ch
}

func (n *Node) writable() (*kolobraid.Braid, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	switch {
	case n.removed:
		return nil, ErrRemoved
	case n.closed:
		return nil, ErrClosed
	case n.braid == nil:
		return nil, ErrNotReady
	}
	return n.braid, nil
}

func (n *Node) put(ctx context.Context, name string, version uint64, value []byte) ([]byte, error) {
	if len(value) > MaxValueSize {
		return nil, fmt.Errorf("%w: %d bytes, at most %d", ErrTooLarge, len(value), MaxValueSize)
	}
	b, err := n.writable()
	if err != nil {
		return nil, err
	}
	v := b.View()
	k, ok := sealKey(genRecords(v), n.keySet())
	v.Close()
	if !ok {
		return nil, ErrNoKey
	}
	raw, err := seal(k, name, version, nil, value)
	if err != nil {
		return nil, err
	}
	n.mu.Lock()
	if len(n.local) >= maxLocal {
		clear(n.local)
	}
	n.local[sha256.Sum256(raw)] = true
	n.mu.Unlock()
	if err := n.values.Put(ctx, b, []byte(name), raw); err != nil {
		if errors.Is(err, kolobraid.ErrTooLarge) {
			return nil, fmt.Errorf("%w: %w", ErrTooLarge, err)
		}
		return nil, err
	}
	n.wrote()
	n.await(ctx, func() bool {
		v := b.View()
		defer v.Close()
		cur, err := n.values.Get(v, []byte(name))
		if err != nil {
			return false
		}
		return bytes.Equal(cur, raw) || version > 0
	})
	return raw, nil
}

// wrote counts a write made while no other device is syncing.
func (n *Node) wrote() {
	n.mu.Lock()
	syncing := false
	for _, p := range n.peers {
		p.mu.Lock()
		syncing = syncing || p.syncing
		p.mu.Unlock()
	}
	if !syncing {
		n.unsent++
	}
	n.mu.Unlock()
	n.kick()
}

// await waits until done reports true, the context ends or applyWait passes; it reports whether done did.
func (n *Node) await(ctx context.Context, done func() bool) bool {
	t := time.NewTimer(applyWait)
	defer t.Stop()
	for {
		ch := n.changed()
		if done() {
			return true
		}
		select {
		case <-ch:
		case <-ctx.Done():
			return false
		case <-n.ctx.Done():
			return false
		case <-t.C:
			return done()
		}
	}
}

func (n *Node) reconcileLoop() {
	t := time.NewTicker(resealEvery)
	defer t.Stop()
	for {
		periodic := false
		select {
		case <-n.ctx.Done():
			return
		case <-n.dirty:
		case <-t.C:
			periodic = true
		}
		n.reconcile(periodic)
	}
}

// reconcile brings everything in line with the view: this device's own removal, the keys that arrived, the keys the
// other devices need, the watchers, this device's name and the values sealed under an older key.
func (n *Node) reconcile(periodic bool) {
	defer n.emitStatus()
	b := n.currentBraid()
	if b == nil {
		return
	}
	v := b.View()
	defer v.Close()
	if n.selfRevoked(v) {
		n.erase()
		return
	}
	recs := genRecords(v)
	n.acceptKeys(v, recs)
	keys := n.keySet()
	n.mu.Lock()
	peers := make([]*peer, 0, len(n.peers))
	for _, p := range n.peers {
		peers = append(peers, p)
	}
	n.mu.Unlock()
	for _, p := range peers {
		n.servePeerKeys(v, recs, keys, p)
	}
	n.diff(v, keys)
	cur, ok := sealKey(recs, keys)
	if !ok {
		return
	}
	n.mu.Lock()
	select {
	case <-n.keyReady:
	default:
		close(n.keyReady)
	}
	n.mu.Unlock()
	if _, err := n.values.Get(v, []byte(nameKey+hexKey(n.id.PublicKey()))); errors.Is(err, kolobraid.ErrNotFound) {
		n.once(&n.naming, func() {
			if err := n.writeName(n.ctx, hexKey(n.id.PublicKey()), n.cfg.Name, deviceKind()); err != nil {
				n.logf("writing this device's name: %v", err)
			}
		})
	}
	if periodic {
		id := keyID(cur.key)
		stale := false
		for _, raw := range n.values.Range(v, nil, nil) {
			if env, err := decodeEnvelope(raw); err == nil && env.key != id {
				if _, ok := keys[env.key]; ok {
					stale = true
					break
				}
			}
		}
		if stale {
			n.once(&n.resealing, func() { n.reseal(n.ctx, b) })
		}
	}
}

// once runs f on its own goroutine unless one started by once with the same flag still runs.
func (n *Node) once(flag *bool, f func()) {
	n.mu.Lock()
	if *flag {
		n.mu.Unlock()
		return
	}
	*flag = true
	n.mu.Unlock()
	n.spawn(func() {
		defer func() {
			n.mu.Lock()
			*flag = false
			n.mu.Unlock()
		}()
		f()
	})
}

func (n *Node) selfRevoked(v *kolobraid.Snapshot) bool {
	n.mu.Lock()
	cert, person := n.cert, n.person
	n.mu.Unlock()
	revs, err := n.roster.RevocationsOf(v, person, cert)
	if err != nil || len(revs) == 0 {
		return false
	}
	return errors.Is(cert.Verify(&koloid.VerifyOptions{Person: person, Now: time.Now(), Revocations: revs}), koloid.ErrCertRevoked)
}

// trusted reports whether key is a device of the person that may hold the data keys: a member of the braid whose
// certificate is in the roster, not revoked, and not excluded by a generation.
func (n *Node) trusted(v *kolobraid.Snapshot, recs []genRecord, key ed25519.PublicKey) bool {
	n.mu.Lock()
	person, excluded := n.person, n.excludeNow[string(key)]
	n.mu.Unlock()
	if excluded || !isMember(v, key) {
		return false
	}
	for _, r := range recs {
		for _, x := range r.excluded {
			if bytes.Equal(x, key) {
				return false
			}
		}
	}
	cert, err := n.roster.Cert(v, person, key)
	if err != nil {
		return false
	}
	revs, err := n.roster.RevocationsOf(v, person, cert)
	return err == nil && cert.Verify(&koloid.VerifyOptions{Person: person, Now: time.Now(), Revocations: revs}) == nil
}

// acceptKeys keeps the keys a trusted device sent whose ID a generation in the view names.
func (n *Node) acceptKeys(v *kolobraid.Snapshot, recs []genRecord) {
	n.mu.Lock()
	pending := n.pendingKeys
	n.pendingKeys = nil
	n.mu.Unlock()
	var keep []pendingKeys
	var add []dataKey
	for _, pk := range pending {
		if !n.trusted(v, recs, pk.from) {
			keep = append(keep, pk)
			continue
		}
		var later []dataKey
		for _, k := range pk.keys {
			id := keyID(k.key)
			if slices.ContainsFunc(recs, func(r genRecord) bool { return r.gen == k.gen && r.key == id }) {
				add = append(add, k)
			} else if k.gen > uint64(len(recs)) {
				later = append(later, k)
			}
		}
		if len(later) > 0 {
			keep = append(keep, pendingKeys{from: pk.from, keys: later})
		}
	}
	n.mu.Lock()
	n.pendingKeys = append(keep, n.pendingKeys...)
	if len(n.pendingKeys) > maxPendingKeys {
		n.pendingKeys = n.pendingKeys[len(n.pendingKeys)-maxPendingKeys:]
	}
	n.mu.Unlock()
	if len(add) > 0 {
		if ok, err := n.addKeys(add); err != nil {
			n.report(fmt.Errorf("sync: keeping the data key: %w", err))
		} else if ok {
			n.notify()
			n.kick()
		}
	}
}

// servePeerKeys gives a trusted device the keys of every generation, and tells a revoked one it was removed.
func (n *Node) servePeerKeys(v *kolobraid.Snapshot, recs []genRecord, keys map[[32]byte]dataKey, p *peer) {
	p.mu.Lock()
	cert, sent := p.cert, p.keysSent
	p.mu.Unlock()
	if cert == nil {
		return
	}
	if newer, err := n.roster.Cert(v, n.person, p.key); err == nil && newer.Serial() > cert.Serial() {
		cert = newer
		p.mu.Lock()
		p.cert = newer
		p.mu.Unlock()
	}
	if revs, err := n.roster.RevocationsOf(v, n.person, cert); err == nil && len(revs) > 0 &&
		errors.Is(cert.Verify(&koloid.VerifyOptions{Person: n.person, Now: time.Now(), Revocations: revs}), koloid.ErrCertRevoked) {
		n.sendRemoved(p, cert, revs)
		return
	}
	if !n.trusted(v, recs, p.key) {
		return
	}
	var out []dataKey
	for _, r := range recs {
		if k, ok := keys[r.key]; ok && k.gen == r.gen {
			out = append(out, k)
		}
	}
	if len(out) == 0 {
		return
	}
	raw := encodeKeys(out)
	h := sha256.Sum256(raw)
	if h == sent {
		return
	}
	p.mu.Lock()
	p.keysSent = h
	p.mu.Unlock()
	p.send(msg{kind: msgKeys, a: raw})
}

// diff finds what changed in the view since the last pass and tells the watchers. A re-sealed value is no change.
func (n *Node) diff(v *kolobraid.Snapshot, keys map[[32]byte]dataKey) {
	present := map[string]bool{}
	var changes []Change
	n.mu.Lock()
	defer n.mu.Unlock()
	for k, raw := range n.values.Range(v, nil, nil) {
		name := string(k)
		present[name] = true
		eh := sha256.Sum256(raw)
		s, ok := n.seen[name]
		if ok && s.env == eh {
			continue
		}
		plain, _, err := open(keys, name, raw)
		if err != nil {
			continue
		}
		ph := sha256.Sum256(plain)
		n.seen[name] = seenValue{env: eh, plain: ph}
		if ok && s.plain == ph {
			continue
		}
		local := n.local[eh]
		delete(n.local, eh)
		changes = append(changes, Change{Key: name, Value: plain, Remote: !local})
	}
	if err := v.Err(); err != nil {
		n.logf("reading the state: %v", err)
		return
	}
	for name := range n.seen {
		if !present[name] {
			delete(n.seen, name)
			local := n.localDel[name]
			delete(n.localDel, name)
			changes = append(changes, Change{Key: name, Deleted: true, Remote: !local})
		}
	}
	if !n.primed {
		n.primed = true
		return
	}
	for _, c := range changes {
		if !strings.HasPrefix(c.Key, appKey) {
			continue
		}
		for _, w := range n.watchers {
			if !strings.HasPrefix(c.Key, w.prefix) {
				continue
			}
			if w.overflow {
				select {
				case w.ch <- Change{Resync: true}:
					w.overflow = false
				default:
					continue
				}
			}
			out := c
			out.Key = c.Key[len(appKey):]
			select {
			case w.ch <- out:
			default:
				w.overflow = true
			}
		}
	}
}

type deviceRecord struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
}

func (n *Node) writeName(ctx context.Context, id, name, kind string) error {
	raw, err := json.Marshal(deviceRecord{Name: name, Kind: kind})
	if err != nil {
		return err
	}
	_, err = n.put(ctx, nameKey+id, 0, raw)
	return err
}

// reseal seals again, under the newest key, the values sealed under an older one. Each write names the value it
// replaces, so it never overwrites a newer write.
func (n *Node) reseal(ctx context.Context, b *kolobraid.Braid) {
	keys := n.keySet()
	v := b.View()
	cur, ok := sealKey(genRecords(v), keys)
	if !ok {
		v.Close()
		return
	}
	id := keyID(cur.key)
	type item struct {
		name string
		raw  []byte
	}
	var todo []item
	for k, raw := range n.values.Range(v, nil, nil) {
		name := string(k)
		plain, env, err := open(keys, name, raw)
		if err != nil || env.key == id {
			continue
		}
		prev := sha256.Sum256(raw)
		sealed, err := seal(cur, name, env.version, prev[:], plain)
		if err != nil {
			continue
		}
		todo = append(todo, item{name, sealed})
	}
	v.Close()
	for _, it := range todo {
		if err := n.values.Put(ctx, b, []byte(it.name), it.raw); err != nil {
			n.logf("re-sealing a value: %v", err)
			return
		}
	}
}

func newKey() []byte {
	k := make([]byte, keySize)
	rand.Read(k)
	return k
}
