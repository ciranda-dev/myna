// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/ciranda-dev/myna/internal/secret"
	"golang.org/x/crypto/chacha20poly1305"
	"golang.org/x/crypto/scrypt"
)

const (
	LockOff     = "off"
	LockPIN     = "pin"
	LockTouchID = "touchid"
)

const lockService = "dev.ciranda.myna.lock"

// lockMu keeps each read, change and write of a lock file whole, so no try is lost between two of them.
var lockMu sync.Mutex

// pinCost is scrypt's N for a new PIN; the tests lower it.
var pinCost = 1 << 17

var (
	errWrongPIN   = codeErr("wrong_pin", "That PIN is not right")
	errBadPIN     = codeErr("bad_pin", "A PIN has six digits")
	errPINNeeded  = codeErr("pin_needed", "Type your PIN first")
	errLocked     = codeErr("locked", "Myna is locked. Unlock it first")
	errLockBroken = codeErr("lock_broken", "Myna cannot read its lock on this computer. Use \"Forgot your PIN?\" to open it")
	errNoTouchID  = codeErr("no_touch_id", "This computer has no Touch ID")
)

// pinLock is the lock of this device, in lock.json. Wait is what is left of the wait before the next try, counted
// from Seen, so a clock set back never shortens it.
type pinLock struct {
	Mode  string        `json:"mode"`
	N     int           `json:"n,omitempty"`
	Salt  []byte        `json:"salt,omitempty"`
	Hash  []byte        `json:"hash,omitempty"`
	Fails int           `json:"fails,omitempty"`
	Wait  time.Duration `json:"wait,omitempty"`
	Seen  time.Time     `json:"seen,omitzero"`
}

// lockEnvelope is lock.json: sealed with a key in the keychain where there is one, plain where there is none.
type lockEnvelope struct {
	Sealed []byte   `json:"sealed,omitempty"`
	Plain  *pinLock `json:"plain,omitempty"`
}

// lockFile is the lock of the account on this device. A seal key in the keychain without a file that opens with it
// means the file was removed or changed: the lock is then broken, never off.
type lockFile struct {
	path    string
	person  string
	account string
}

func (f lockFile) load() (*pinLock, error) {
	key, err := f.key(false)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(f.path)
	if errors.Is(err, fs.ErrNotExist) {
		if key != nil {
			return nil, errLockBroken
		}
		return &pinLock{Mode: LockOff}, nil
	}
	if err != nil {
		return nil, err
	}
	var env lockEnvelope
	if err := json.Unmarshal(b, &env); err != nil {
		return nil, errLockBroken
	}
	if key == nil {
		if env.Plain == nil {
			return nil, errLockBroken
		}
		return env.Plain, nil
	}
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, err
	}
	if len(env.Sealed) < aead.NonceSize() {
		return nil, errLockBroken
	}
	plain, err := aead.Open(nil, env.Sealed[:aead.NonceSize()], env.Sealed[aead.NonceSize():], []byte(lockService))
	if err != nil {
		return nil, errLockBroken
	}
	var l pinLock
	if err := json.Unmarshal(plain, &l); err != nil {
		return nil, errLockBroken
	}
	return &l, nil
}

func (f lockFile) save(l *pinLock) error {
	key, err := f.key(true)
	if err != nil {
		return err
	}
	b, err := json.Marshal(l)
	if err != nil {
		return err
	}
	env := lockEnvelope{Plain: l}
	if key != nil {
		aead, err := chacha20poly1305.NewX(key)
		if err != nil {
			return err
		}
		nonce := make([]byte, aead.NonceSize(), aead.NonceSize()+len(b)+aead.Overhead())
		rand.Read(nonce)
		env = lockEnvelope{Sealed: aead.Seal(nonce, nonce, b, []byte(lockService))}
	}
	if b, err = json.Marshal(env); err != nil {
		return err
	}
	return writeFile(f.path, b)
}

func (f lockFile) saveLocked(l *pinLock) error {
	lockMu.Lock()
	defer lockMu.Unlock()
	return f.save(l)
}

// key is the seal key, made on the first save. A computer without a keychain has none and keeps the file plain.
func (f lockFile) key(create bool) ([]byte, error) {
	v, err := secret.Load(lockService, f.account)
	if err == nil {
		key, err := hex.DecodeString(v)
		if err != nil || len(key) != chacha20poly1305.KeySize {
			return nil, errLockBroken
		}
		return key, nil
	}
	if !errors.Is(err, secret.ErrNotFound) || !create {
		return nil, nil
	}
	key := make([]byte, chacha20poly1305.KeySize)
	rand.Read(key)
	if secret.Save(lockService, f.account, hex.EncodeToString(key)) != nil {
		return nil, nil
	}
	return key, nil
}

func (f lockFile) forget() error {
	if err := os.Remove(f.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return secret.Delete(lockService, f.account)
}

// newLockFile keys the seal by device too: two devices of a person on one keychain each keep their own lock.
func newLockFile(dir string, a *Identity) lockFile {
	return lockFile{path: filepath.Join(dir, "lock.json"), person: a.Person, account: a.Person + "/lock/" + deviceKey(a.Device)}
}

// credit takes the time passed since Seen off the wait. Time that went backwards counts as none.
func (l *pinLock) credit(now time.Time) bool {
	if l.Wait <= 0 {
		return false
	}
	if now.After(l.Seen) {
		l.Wait = max(0, l.Wait-now.Sub(l.Seen))
	}
	l.Seen = now
	return true
}

// pinWait is the wait after a wrong PIN: the first four cost nothing.
func pinWait(fails int) time.Duration {
	switch {
	case fails < 5:
		return 0
	case fails == 5:
		return 30 * time.Second
	case fails == 6:
		return time.Minute
	case fails == 7:
		return 5 * time.Minute
	case fails == 8:
		return 15 * time.Minute
	}
	return time.Hour
}

func validPIN(pin string) bool {
	if len(pin) != 6 {
		return false
	}
	for _, c := range pin {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func hashPIN(pin string, salt []byte, n int) ([]byte, error) {
	return scrypt.Key([]byte(pin), salt, n, 8, 1, 32)
}

func (l *pinLock) setPIN(pin string) error {
	if !validPIN(pin) {
		return errBadPIN
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	hash, err := hashPIN(pin, salt, pinCost)
	if err != nil {
		return err
	}
	l.N, l.Salt, l.Hash, l.Fails, l.Wait = pinCost, salt, hash, 0, 0
	return nil
}

// checkPIN counts the try in the file before it says whether the PIN is right, so quitting Myna mid-check loses it.
func (f lockFile) checkPIN(pin string, now time.Time) error {
	lockMu.Lock()
	defer lockMu.Unlock()
	l, err := f.load()
	if err != nil {
		return err
	}
	if l.credit(now) {
		if err := f.save(l); err != nil {
			return err
		}
	}
	if l.Hash == nil {
		return errPINNeeded
	}
	if l.Wait > 0 {
		return waitErr(l.Wait)
	}
	l.Fails++
	l.Seen = now
	if err := f.save(l); err != nil {
		return err
	}
	hash, err := hashPIN(pin, l.Salt, l.N)
	if err != nil {
		return err
	}
	if validPIN(pin) && subtle.ConstantTimeCompare(hash, l.Hash) == 1 {
		l.Fails, l.Wait = 0, 0
		return f.save(l)
	}
	l.Wait = pinWait(l.Fails)
	if err := f.save(l); err != nil {
		return err
	}
	if l.Wait > 0 {
		return waitErr(l.Wait)
	}
	return errWrongPIN
}

func waitErr(d time.Duration) error {
	return codeErr("pin_wait", "Too many wrong PINs. Try again in "+waitText(d))
}

func waitText(d time.Duration) string {
	if s := int((d + time.Second - 1) / time.Second); s < 60 {
		return plural(s, "second")
	}
	m := int((d + time.Minute - 1) / time.Minute)
	if m < 60 {
		return plural(m, "minute")
	}
	return plural((m+59)/60, "hour")
}

// waitSeconds is the wait the window counts down.
func waitSeconds(d time.Duration) int {
	if d <= 0 {
		return 0
	}
	return int((d + time.Second - 1) / time.Second)
}

func resetCode() string {
	b := make([]byte, 4)
	rand.Read(b)
	return fmt.Sprintf("%06d", binary.BigEndian.Uint32(b)%1000000)
}
