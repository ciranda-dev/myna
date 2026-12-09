// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	koloid "github.com/ciranda-dev/kolo-id"
	"github.com/ciranda-dev/myna/internal/secret"
	"github.com/wailsapp/wails/v3/pkg/application"
)

func init() {
	application.RegisterEvent[LockState]("lock")
	application.RegisterEvent[Privacy]("privacy")
	application.RegisterEvent[[]LockReset]("lock:asks")
}

// resetWait is how long a request to reset the lock waits for another device.
const resetWait = 10 * time.Minute

// Privacy is the privacy screen of this device: Screen blurs the window now, Background whenever Myna is not in front.
type Privacy struct {
	Screen     bool `json:"screen"`
	Background bool `json:"background"`
}

type LockState struct {
	Mode   string `json:"mode"`
	Locked bool   `json:"locked"`
	// TouchID says this computer can use Touch ID now.
	TouchID bool `json:"touchId"`
	// Wait is how many seconds are left before the next PIN try.
	Wait int `json:"wait"`
	// Broken says the lock file did not open: only "Forgot your PIN?" opens Myna.
	Broken bool `json:"broken"`
	// Asked is the code of this device's request to another device, shown on both.
	Asked string `json:"asked,omitempty"`
}

// LockReset is a device of the person asking another one to remove its lock, in the store under "lockreset/<id>".
// The approval is its own record, "lockreset/<id>/ok" with the code, so it never races the request.
type LockReset struct {
	Device  string    `json:"device"`
	Label   string    `json:"label"`
	Code    string    `json:"code"`
	AskedAt time.Time `json:"askedAt"`
}

// PrivacyService is Settings > Privacy and security. The lock guards the window and the 24 words only: the
// scheduler, the CLI and MCP keep working while Myna is locked, so posts still go out at night.
type PrivacyService struct {
	dir      string
	accounts *AccountService
	store    *Store
	now      func() time.Time
	// emit sends an event to the window and the tray; notify a system notification.
	emit   func(name string, data any)
	notify func(title, body string)

	mu     sync.Mutex
	locked bool
	asked  string
}

func newPrivacyService(dir string, accounts *AccountService, store *Store) *PrivacyService {
	s := &PrivacyService{dir: dir, accounts: accounts, store: store, now: time.Now, emit: emitEvent, notify: func(string, string) {}}
	accounts.lock = s
	l, err := s.load()
	s.locked = err != nil || l.Mode != LockOff
	return s
}

// file is the lock of the account on this device; ok is false with no account.
func (s *PrivacyService) file() (lockFile, bool, error) {
	a, err := s.accounts.Current()
	if err != nil || a == nil {
		return lockFile{}, false, err
	}
	return newLockFile(s.dir, a), true, nil
}

func (s *PrivacyService) load() (*pinLock, error) {
	f, ok, err := s.file()
	if err != nil {
		return nil, err
	}
	if !ok {
		return &pinLock{Mode: LockOff}, nil
	}
	return f.load()
}

func (s *PrivacyService) Locked() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.locked
}

func (s *PrivacyService) State() LockState {
	s.mu.Lock()
	st := LockState{Locked: s.locked, Asked: s.asked, TouchID: secret.HasTouchID()}
	s.mu.Unlock()
	f, ok, err := s.file()
	if err != nil {
		st.Mode, st.Broken = LockPIN, true
		return st
	}
	if !ok {
		st.Mode = LockOff
		return st
	}
	lockMu.Lock()
	defer lockMu.Unlock()
	l, err := f.load()
	if err != nil {
		st.Mode, st.Broken = LockPIN, true
		return st
	}
	st.Mode = l.Mode
	if l.credit(s.now()) {
		f.save(l)
	}
	st.Wait = waitSeconds(l.Wait)
	return st
}

func (s *PrivacyService) setLocked(on bool) LockState {
	s.mu.Lock()
	s.locked = on
	if !on {
		s.asked = ""
	}
	s.mu.Unlock()
	st := s.State()
	s.emit("lock", st)
	return st
}

func (s *PrivacyService) UnlockWithTouchID() (LockState, error) {
	l, err := s.load()
	if err != nil {
		return s.State(), err
	}
	if l.Mode != LockTouchID || !secret.HasTouchID() {
		return s.State(), errNoTouchID
	}
	if err := askTouchID("unlock Myna"); err != nil {
		return s.State(), err
	}
	return s.setLocked(false), nil
}

func (s *PrivacyService) UnlockWithPIN(pin string) (LockState, error) {
	f, ok, err := s.file()
	if err != nil || !ok {
		return s.State(), err
	}
	if err := f.checkPIN(pin, s.now()); err != nil {
		return s.State(), err
	}
	return s.setLocked(false), nil
}

// Lock locks the window now, when a lock is set.
func (s *PrivacyService) Lock() LockState {
	if l, err := s.load(); err == nil && l.Mode == LockOff {
		return s.State()
	}
	return s.setLocked(true)
}

// SetLock changes the lock to mode. A lock already set is proved first, with proof (its PIN) or Touch ID. A Touch
// ID lock keeps a PIN for when Touch ID cannot be used; pin can be left empty to keep the one there is.
func (s *PrivacyService) SetLock(mode, pin, proof string) (LockState, error) {
	if s.Locked() {
		return s.State(), errLocked
	}
	f, ok, err := s.file()
	if err != nil {
		return s.State(), err
	}
	if !ok {
		return s.State(), errors.New("myna: no account on this computer")
	}
	l, err := f.load()
	if err != nil {
		return s.State(), err
	}
	switch mode {
	case LockOff, LockPIN:
	case LockTouchID:
		if !secret.HasTouchID() {
			return s.State(), errNoTouchID
		}
	default:
		return s.State(), errors.New("myna: unknown lock " + mode)
	}
	if l.Mode != LockOff {
		if err := s.prove(f, l, proof, "change the lock of Myna"); err != nil {
			return s.State(), err
		}
	}
	next := &pinLock{Mode: mode}
	if mode != LockOff {
		if pin == "" && l.Hash != nil {
			next.N, next.Salt, next.Hash = l.N, l.Salt, l.Hash
		} else if err := next.setPIN(pin); err != nil {
			return s.State(), err
		}
	}
	if err := f.saveLocked(next); err != nil {
		return s.State(), err
	}
	if mode != LockOff {
		s.accounts.SkipLockCard()
	}
	st := s.State()
	s.emit("lock", st)
	return st, nil
}

// prove asks for the lock that is set: the PIN when one is typed, else Touch ID on a Touch ID lock.
func (s *PrivacyService) prove(f lockFile, l *pinLock, pin, reason string) error {
	switch {
	case pin != "":
		return f.checkPIN(pin, s.now())
	case l.Mode == LockTouchID && secret.HasTouchID():
		return askTouchID(reason)
	}
	return errPINNeeded
}

// proveForWords is asked before the 24 words show, as Capy does: Touch ID first wherever this computer has it, the
// PIN when one is set, and with neither the window's hold to reveal is all.
func (s *PrivacyService) proveForWords(pin string) error {
	if s.Locked() {
		return errLocked
	}
	l, err := s.load()
	if err != nil {
		return err
	}
	if pin != "" && l.Mode != LockOff {
		f, _, err := s.file()
		if err != nil {
			return err
		}
		return f.checkPIN(pin, s.now())
	}
	return wordsTouchID(l.Mode != LockOff)
}

// wordsTouchID asks Touch ID where this computer has it; without it, a lock that is set needs its PIN.
func wordsTouchID(pinSet bool) error {
	switch {
	case secret.HasTouchID():
		return askTouchID("show your recovery words")
	case pinSet:
		return errPINNeeded
	}
	return nil
}

// askTouchID is Touch ID alone, never the Mac's password: where a finger cannot be used now, Myna's PIN is the way.
func askTouchID(reason string) error {
	err := secret.AskTouchID(reason)
	if errors.Is(err, secret.ErrNoTouchID) {
		return errNoTouchID
	}
	return err
}

// ForgotWithWords removes the lock once the 24 words of the account are typed. Nothing else is erased.
func (s *PrivacyService) ForgotWithWords(words string) (LockState, error) {
	f, ok, err := s.file()
	if err != nil || !ok {
		return s.State(), err
	}
	if !wordsOfPerson(words, f.person) {
		return s.State(), errBadWords
	}
	return s.removeLock(f)
}

func wordsOfPerson(words, person string) bool {
	phrase, err := koloid.ParsePhrase(words)
	if err != nil {
		return false
	}
	defer phrase.Clear()
	p, err := phrase.Person()
	if err != nil {
		return false
	}
	defer p.Clear()
	return hex.EncodeToString(p.PublicKey()) == person
}

func (s *PrivacyService) removeLock(f lockFile) (LockState, error) {
	if err := f.saveLocked(&pinLock{Mode: LockOff}); err != nil {
		return s.State(), err
	}
	return s.setLocked(false), nil
}

// AskOtherDevice asks the person's other devices to remove the lock of this one. It returns the code both show.
func (s *PrivacyService) AskOtherDevice() (string, error) {
	a, err := s.accounts.account()
	if err != nil {
		return "", err
	}
	if s.store.synced("lockreset") == nil {
		return "", codeErr("no_other_device", "This computer is not linked to another device. Use your 24 words instead")
	}
	r := LockReset{Device: deviceKey(a.Device), Label: a.Device, Code: resetCode(), AskedAt: s.now().UTC()}
	if err := s.store.Put("lockreset/"+r.Device, r); err != nil {
		return "", err
	}
	s.mu.Lock()
	s.asked = r.Code
	s.mu.Unlock()
	s.emit("lock", s.State())
	return r.Code, nil
}

// LockResets are the requests of the person's other devices waiting for this one.
func (s *PrivacyService) LockResets() ([]LockReset, error) {
	a, err := s.accounts.account()
	if err != nil {
		return nil, err
	}
	all, err := s.store.List("lockreset")
	if err != nil {
		return nil, err
	}
	out := []LockReset{}
	for id, raw := range all {
		var r LockReset
		if json.Unmarshal(raw, &r) != nil || id == deviceKey(a.Device) || s.now().Sub(r.AskedAt) > resetWait {
			continue
		}
		if ok, _ := s.store.Get("lockreset/"+id+"/ok", &LockReset{}); ok {
			continue
		}
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b LockReset) int { return a.AskedAt.Compare(b.AskedAt) })
	return out, nil
}

// ApproveLockReset lets the device remove its lock. This device must be open and the system confirms it is the person.
func (s *PrivacyService) ApproveLockReset(device string) error {
	if s.Locked() {
		return errLocked
	}
	r, err := s.reset(device)
	if err != nil {
		return err
	}
	if err := secret.AskSystem("let " + r.Label + " open Myna without its lock"); err != nil {
		return err
	}
	if err := s.store.Put("lockreset/"+device+"/ok", r); err != nil {
		return err
	}
	s.emitResets()
	return nil
}

func (s *PrivacyService) DenyLockReset(device string) error {
	if s.Locked() {
		return errLocked
	}
	if _, err := s.reset(device); err != nil {
		return err
	}
	if err := s.store.Delete("lockreset/" + device); err != nil {
		return err
	}
	s.emitResets()
	return nil
}

func (s *PrivacyService) reset(device string) (LockReset, error) {
	list, err := s.LockResets()
	if err != nil {
		return LockReset{}, err
	}
	for _, r := range list {
		if r.Device == device {
			return r, nil
		}
	}
	return LockReset{}, codeErr("not_found", "That request is gone. Ask again from the locked device")
}

// remote takes a change under "lockreset/" from another device: an approval for this device opens it, a request
// of another one is shown here.
func (s *PrivacyService) remote(key string, value []byte, deleted bool) {
	a, err := s.accounts.account()
	if err != nil {
		return
	}
	id, approval := strings.CutSuffix(key, "/ok")
	if id != deviceKey(a.Device) {
		if !deleted && !approval {
			s.notify("Myna", "Another of your devices asks to open Myna without its lock.")
		}
		s.emitResets()
		return
	}
	var r LockReset
	if !approval || deleted || json.Unmarshal(value, &r) != nil {
		return
	}
	s.mu.Lock()
	asked := s.asked
	s.mu.Unlock()
	if asked == "" || r.Code != asked || s.now().Sub(r.AskedAt) > resetWait {
		return
	}
	if f, ok, err := s.file(); err == nil && ok {
		s.removeLock(f)
	}
	s.store.Delete("lockreset/" + id)
	s.store.Delete(key)
}

func (s *PrivacyService) emitResets() {
	if list, err := s.LockResets(); err == nil {
		s.emit("lock:asks", list)
	}
}

// deviceKey is the hex end of a device label such as "Mac · 1a2b3c".
func deviceKey(label string) string {
	return label[strings.LastIndex(label, " ")+1:]
}

func (s *PrivacyService) Privacy() (Privacy, error) {
	var p Privacy
	b, err := os.ReadFile(filepath.Join(s.dir, "privacy.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	return p, json.Unmarshal(b, &p)
}

func (s *PrivacyService) SetPrivacy(p Privacy) (Privacy, error) {
	b, err := json.Marshal(p)
	if err != nil {
		return p, err
	}
	if err := writeFile(filepath.Join(s.dir, "privacy.json"), b); err != nil {
		return p, err
	}
	s.emit("privacy", p)
	return p, nil
}

// toggleScreen turns the privacy screen on or off, from the View menu.
func (s *PrivacyService) toggleScreen() {
	defer report("turning the privacy screen")
	p, err := s.Privacy()
	if err != nil {
		return
	}
	p.Screen = !p.Screen
	s.SetPrivacy(p)
}
