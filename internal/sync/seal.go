// SPDX-License-Identifier: AGPL-3.0-only

package sync

import (
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"

	kolocodec "github.com/ciranda-dev/kolo-codec"
	koloid "github.com/ciranda-dev/kolo-id"
	"golang.org/x/crypto/chacha20poly1305"
)

// The arara tags predate the rename to Myna: the data keys and the sealed state depend on them.
const (
	dataKeyContext = "arara/sync/data-key/v1"
	keyIDTag       = "arara/sync/key-id/v1"
	keysTag        = "arara/sync/keys/v1"
	valueTag       = "arara/sync/value/v1"
	genTag         = "arara/sync/gen/v1"
	kvTag          = "kolo-braid/kv/v0"
	keySize        = 32
	maxKeys        = 256
	maxExcluded    = 1024
	// MaxValueSize is the largest value Put takes: the value, its seal and its key fit the braid's 1 MiB entry body.
	MaxValueSize = 768 << 10
)

var errMalformed = errors.New("sync: malformed")

type dataKey struct {
	gen uint64
	key []byte
}

func keyID(key []byte) [32]byte {
	var e kolocodec.Encoder
	e.PutString(keyIDTag)
	e.PutFixed(key)
	return sha256.Sum256(e.Bytes())
}

// FirstDataKey derives the first data key from the person key, so typing the 24 words again recovers it. It is
// HKDF-SHA256 over the deterministic Ed25519ctx signature of a fixed message: the person key itself is never a key.
func FirstDataKey(person *koloid.Identity) ([]byte, error) {
	sig, err := person.Sign(dataKeyContext, []byte("generation 1"))
	if err != nil {
		return nil, err
	}
	return hkdf.Key(sha256.New, sig, nil, dataKeyContext, keySize)
}

func encodeKeys(keys []dataKey) []byte {
	var e kolocodec.Encoder
	e.PutString(keysTag)
	e.PutUvarint(uint64(len(keys)))
	for _, k := range keys {
		e.PutUvarint(k.gen)
		e.PutFixed(k.key)
	}
	return e.Bytes()
}

func decodeKeys(b []byte) ([]dataKey, error) {
	d := kolocodec.NewDecoder(b)
	if t, err := d.String(len(keysTag)); err != nil || t != keysTag {
		return nil, errMalformed
	}
	n, err := d.UvarintMax(maxKeys)
	if err != nil {
		return nil, errMalformed
	}
	keys := make([]dataKey, 0, n)
	for range n {
		gen, err := d.Uvarint()
		if err != nil || gen == 0 {
			return nil, errMalformed
		}
		key, err := d.Fixed(keySize)
		if err != nil {
			return nil, errMalformed
		}
		keys = append(keys, dataKey{gen: gen, key: key})
	}
	if d.Done() != nil {
		return nil, errMalformed
	}
	return keys, nil
}

// envelope is a sealed value as it is kept in the replicated state. The generation, the key ID and the version are in
// clear, so every device can apply the version and re-seal rules without the key; prev names the value a re-seal replaces.
type envelope struct {
	gen     uint64
	key     [32]byte
	version uint64
	prev    []byte
	nonce   []byte
	sealed  []byte
}

func (v envelope) header(e *kolocodec.Encoder) {
	e.PutString(valueTag)
	e.PutUvarint(v.gen)
	e.PutFixed(v.key[:])
	e.PutUvarint(v.version)
	e.PutBytes(v.prev)
}

func (v envelope) encode() []byte {
	var e kolocodec.Encoder
	v.header(&e)
	e.PutFixed(v.nonce)
	e.PutBytes(v.sealed)
	return e.Bytes()
}

func (v envelope) aad(name string) []byte {
	var e kolocodec.Encoder
	v.header(&e)
	e.PutString(name)
	return e.Bytes()
}

func decodeEnvelope(b []byte) (envelope, error) {
	var v envelope
	d := kolocodec.NewDecoder(b)
	if t, err := d.String(len(valueTag)); err != nil || t != valueTag {
		return v, errMalformed
	}
	var err error
	if v.gen, err = d.Uvarint(); err != nil {
		return v, errMalformed
	}
	key, err := d.Fixed(32)
	if err != nil {
		return v, errMalformed
	}
	copy(v.key[:], key)
	if v.version, err = d.Uvarint(); err != nil {
		return v, errMalformed
	}
	if v.prev, err = d.Bytes(sha256.Size); err != nil || (len(v.prev) != 0 && len(v.prev) != sha256.Size) {
		return v, errMalformed
	}
	if len(v.prev) == 0 {
		v.prev = nil
	}
	if v.nonce, err = d.Fixed(chacha20poly1305.NonceSizeX); err != nil {
		return v, errMalformed
	}
	if v.sealed, err = d.Bytes(MaxValueSize + chacha20poly1305.Overhead); err != nil || len(v.sealed) < chacha20poly1305.Overhead {
		return v, errMalformed
	}
	if d.Done() != nil {
		return v, errMalformed
	}
	return v, nil
}

func seal(k dataKey, name string, version uint64, prev, plain []byte) ([]byte, error) {
	if len(plain) > MaxValueSize {
		return nil, fmt.Errorf("%w: %d bytes, at most %d", ErrTooLarge, len(plain), MaxValueSize)
	}
	aead, err := chacha20poly1305.NewX(k.key)
	if err != nil {
		return nil, err
	}
	v := envelope{gen: k.gen, key: keyID(k.key), version: version, prev: prev, nonce: make([]byte, chacha20poly1305.NonceSizeX)}
	rand.Read(v.nonce)
	v.sealed = aead.Seal(nil, v.nonce, plain, v.aad(name))
	return v.encode(), nil
}

func open(keys map[[32]byte]dataKey, name string, raw []byte) ([]byte, envelope, error) {
	v, err := decodeEnvelope(raw)
	if err != nil {
		return nil, v, err
	}
	k, ok := keys[v.key]
	if !ok {
		return nil, v, ErrNoKey
	}
	aead, err := chacha20poly1305.NewX(k.key)
	if err != nil {
		return nil, v, err
	}
	plain, err := aead.Open(nil, v.nonce, v.sealed, v.aad(name))
	if err != nil {
		return nil, v, fmt.Errorf("%w: %w", errMalformed, err)
	}
	return plain, v, nil
}

// genRecord announces the key of a generation in the replicated state: only its ID, never the key, and the devices
// that must never receive it.
type genRecord struct {
	gen      uint64
	key      [32]byte
	excluded [][]byte
}

func (r genRecord) encode() []byte {
	var e kolocodec.Encoder
	e.PutString(genTag)
	e.PutUvarint(r.gen)
	e.PutFixed(r.key[:])
	e.PutUvarint(uint64(len(r.excluded)))
	for _, x := range r.excluded {
		e.PutFixed(x)
	}
	return e.Bytes()
}

func isGenRecord(b []byte) bool {
	t, err := kolocodec.NewDecoder(b).String(len(genTag))
	return err == nil && t == genTag
}

func decodeGenRecord(b []byte) (genRecord, error) {
	var r genRecord
	d := kolocodec.NewDecoder(b)
	if t, err := d.String(len(genTag)); err != nil || t != genTag {
		return r, errMalformed
	}
	var err error
	if r.gen, err = d.Uvarint(); err != nil || r.gen == 0 {
		return r, errMalformed
	}
	key, err := d.Fixed(32)
	if err != nil {
		return r, errMalformed
	}
	copy(r.key[:], key)
	n, err := d.UvarintMax(maxExcluded)
	if err != nil {
		return r, errMalformed
	}
	for range n {
		x, err := d.Fixed(32)
		if err != nil {
			return r, errMalformed
		}
		r.excluded = append(r.excluded, x)
	}
	if d.Done() != nil {
		return r, errMalformed
	}
	return r, nil
}

// kvValue reads the value of a put in a body of kolo-braid's kv helper, whose format its guide documents.
func kvValue(body []byte) ([]byte, error) {
	d := kolocodec.NewDecoder(body)
	if t, err := d.String(len(kvTag)); err != nil || t != kvTag {
		return nil, errMalformed
	}
	if op, err := d.Uvarint(); err != nil || op != 1 {
		return nil, errMalformed
	}
	if _, err := d.Bytes(32 << 10); err != nil {
		return nil, errMalformed
	}
	v, err := d.Bytes(1 << 20)
	if err != nil || d.Done() != nil {
		return nil, errMalformed
	}
	return v, nil
}
