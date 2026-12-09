// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	koloid "github.com/ciranda-dev/kolo-id"
	"github.com/ciranda-dev/myna/internal/secret"
)

// clock is a wall clock the test moves, backwards too.
type wallClock struct{ at time.Time }

func (c *wallClock) now() time.Time            { return c.at }
func (c *wallClock) move(d time.Duration)      { c.at = c.at.Add(d) }
func newClock() *wallClock                     { return &wallClock{at: time.Date(2026, 12, 6, 2, 0, 0, 0, time.UTC)} }
func (c *wallClock) service(s *PrivacyService) { s.now = c.now }

// system stands in for Touch ID and the Mac's password; asked counts the Mac's password sheet, touched Touch ID.
type system struct {
	touchID bool
	asked   int
	touched int
	answer  error
}

func fakeSystem(t *testing.T, touchID bool) *system {
	t.Helper()
	sys := &system{touchID: touchID}
	oldAsk, oldTouch, oldHas, oldCost := secret.AskSystem, secret.AskTouchID, secret.HasTouchID, pinCost
	secret.AskSystem = func(string) error { sys.asked++; return sys.answer }
	secret.AskTouchID = func(string) error {
		if !sys.touchID {
			return secret.ErrNoTouchID
		}
		sys.touched++
		return sys.answer
	}
	secret.HasTouchID = func() bool { return sys.touchID }
	pinCost = 1 << 10
	t.Cleanup(func() {
		secret.AskSystem, secret.AskTouchID, secret.HasTouchID, pinCost = oldAsk, oldTouch, oldHas, oldCost
	})
	return sys
}

type lockHarness struct {
	acc   *AccountService
	keys  *keychain
	sys   *system
	clock *wallClock
	p     *PrivacyService
}

func newLockHarness(t *testing.T, touchID bool) *lockHarness {
	t.Helper()
	acc, keys := newService(t)
	h := &lockHarness{acc: acc, keys: keys, sys: fakeSystem(t, touchID), clock: newClock()}
	if _, err := acc.Create("Daniel"); err != nil {
		t.Fatal(err)
	}
	h.restart()
	return h
}

// restart is Myna opened again on the same data folder.
func (h *lockHarness) restart() {
	h.p = newPrivacyService(h.acc.dir, h.acc, h.acc.store)
	h.p.emit = func(string, any) {}
	h.clock.service(h.p)
	h.p.mu.Lock()
	l, err := h.p.load()
	h.p.locked = err != nil || l.Mode != LockOff
	h.p.mu.Unlock()
}

func codeOf(err error) string {
	var ce *codedError
	if errors.As(err, &ce) {
		return ce.Code
	}
	return ""
}

func TestThePINCostIsScryptN17(t *testing.T) {
	if pinCost != 1<<17 {
		t.Fatalf("pin cost %d", pinCost)
	}
}

func TestAPINLockIsSealedInAPrivateFile(t *testing.T) {
	h := newLockHarness(t, false)
	if st := h.p.State(); st.Mode != LockOff || st.Locked {
		t.Fatalf("new account: %+v", st)
	}
	if _, err := h.p.SetLock(LockPIN, "12345", ""); codeOf(err) != "bad_pin" {
		t.Fatalf("five digits: %v", err)
	}
	if _, err := h.p.SetLock(LockPIN, "12a456", ""); codeOf(err) != "bad_pin" {
		t.Fatalf("a letter: %v", err)
	}
	if _, err := h.p.SetLock(LockPIN, "482916", ""); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(h.acc.dir, "lock.json")
	fi, err := os.Stat(path)
	if err != nil || runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("lock file %v %v", fi.Mode(), err)
	}
	b, _ := os.ReadFile(path)
	if bytes.Contains(b, []byte("plain")) || bytes.Contains(b, []byte("hash")) || !bytes.Contains(b, []byte("sealed")) {
		t.Fatalf("the lock file is not sealed: %s", b)
	}
	l, err := h.lockFile(t).load()
	if err != nil || l.Mode != LockPIN || len(l.Salt) != 16 || l.N != pinCost || len(l.Hash) != 32 {
		t.Fatalf("%+v %v", l, err)
	}
	h.restart()
	if st := h.p.State(); !st.Locked || st.Mode != LockPIN {
		t.Fatalf("after a restart: %+v", st)
	}
	if _, err := h.p.UnlockWithPIN("482916"); err != nil || h.p.Locked() {
		t.Fatalf("unlock: %v", err)
	}
}

func TestWrongPINsWaitLongerEachTimeAndSurviveARestart(t *testing.T) {
	h := newLockHarness(t, false)
	if _, err := h.p.SetLock(LockPIN, "482916", ""); err != nil {
		t.Fatal(err)
	}
	h.restart()
	for i := 1; i <= 4; i++ {
		if _, err := h.p.UnlockWithPIN("000000"); codeOf(err) != "wrong_pin" {
			t.Fatalf("try %d: %v", i, err)
		}
	}
	for i, want := range []time.Duration{30 * time.Second, time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour, time.Hour} {
		if _, err := h.p.UnlockWithPIN("000000"); codeOf(err) != "pin_wait" {
			t.Fatalf("try %d: %v", i+5, err)
		}
		if st := h.p.State(); st.Wait != int(want/time.Second) {
			t.Fatalf("try %d waits %ds, want %v", i+5, st.Wait, want)
		}
		h.restart()
		if st := h.p.State(); st.Wait != int(want/time.Second) || !st.Locked {
			t.Fatalf("after a restart: %+v", st)
		}
		if _, err := h.p.UnlockWithPIN("482916"); codeOf(err) != "pin_wait" {
			t.Fatalf("the right PIN during the wait: %v", err)
		}
		h.clock.move(want)
	}
	if _, err := h.p.UnlockWithPIN("482916"); err != nil {
		t.Fatal(err)
	}
	h.restart()
	for i := 1; i <= 4; i++ {
		if _, err := h.p.UnlockWithPIN("000000"); codeOf(err) != "wrong_pin" {
			t.Fatalf("a right PIN starts the count again, try %d: %v", i, err)
		}
	}
}

func TestATryIsCountedBeforeTheVerdict(t *testing.T) {
	h := newLockHarness(t, false)
	if _, err := h.p.SetLock(LockPIN, "482916", ""); err != nil {
		t.Fatal(err)
	}
	f := h.lockFile(t)
	l, _ := f.load()
	l.N = 3 // scrypt refuses it, so the check stops after the try is written
	f.save(l)
	if err := f.checkPIN("482916", h.clock.now()); err == nil {
		t.Fatal("scrypt took a bad cost")
	}
	if l, _ := f.load(); l.Fails != 1 {
		t.Fatalf("%+v", l)
	}
}

func TestAClockSetBackNeverShortensAWait(t *testing.T) {
	h := newLockHarness(t, false)
	if _, err := h.p.SetLock(LockPIN, "482916", ""); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		h.p.UnlockWithPIN("000000")
	}
	h.clock.move(-time.Hour)
	if st := h.p.State(); st.Wait != 30 {
		t.Fatalf("an hour back: %+v", st)
	}
	h.clock.move(10 * time.Second)
	if _, err := h.p.UnlockWithPIN("482916"); codeOf(err) != "pin_wait" {
		t.Fatal(err)
	}
	h.restart()
	if st := h.p.State(); st.Wait != 20 {
		t.Fatalf("10 s later: %+v", st)
	}
	h.clock.move(20 * time.Second)
	if _, err := h.p.UnlockWithPIN("482916"); err != nil {
		t.Fatal(err)
	}
}

func TestARemovedOrChangedLockFileKeepsMynaLocked(t *testing.T) {
	h := newLockHarness(t, false)
	if _, err := h.p.SetLock(LockPIN, "482916", ""); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(h.acc.dir, "lock.json")
	os.Remove(path)
	h.restart()
	if st := h.p.State(); !st.Locked || !st.Broken {
		t.Fatalf("file removed: %+v", st)
	}
	if _, err := h.p.UnlockWithPIN("482916"); codeOf(err) != "lock_broken" {
		t.Fatalf("PIN on a broken lock: %v", err)
	}
	os.WriteFile(path, []byte(`{"plain":{"mode":"off"}}`), 0o600)
	h.restart()
	if st := h.p.State(); !st.Locked || !st.Broken {
		t.Fatalf("plain file over a sealed one: %+v", st)
	}
	words := strings.Join(wordsOf(t, h), " ")
	if _, err := h.p.ForgotWithWords(words); err != nil {
		t.Fatal(err)
	}
	if st := h.p.State(); st.Locked || st.Broken || st.Mode != LockOff {
		t.Fatalf("after the words: %+v", st)
	}
}

func TestAComputerWithoutAKeychainKeepsAPlainLock(t *testing.T) {
	h := newLockHarness(t, false)
	oldSave := secret.Save
	t.Cleanup(func() { secret.Save = oldSave })
	secret.Save = func(service, account, value string) error {
		if service == lockService {
			return errors.New("no keyring")
		}
		return oldSave(service, account, value)
	}
	if _, err := h.p.SetLock(LockPIN, "482916", ""); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(h.acc.dir, "lock.json"))
	if !bytes.Contains(b, []byte("plain")) {
		t.Fatalf("%s", b)
	}
	h.restart()
	if _, err := h.p.UnlockWithPIN("482916"); err != nil {
		t.Fatal(err)
	}
}

func TestChangingTheLockProvesTheCurrentOneFirst(t *testing.T) {
	h := newLockHarness(t, true)
	if _, err := h.p.SetLock(LockTouchID, "", ""); codeOf(err) != "bad_pin" {
		t.Fatalf("touch id without a PIN: %v", err)
	}
	if _, err := h.p.SetLock(LockPIN, "482916", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := h.p.SetLock(LockOff, "", ""); codeOf(err) != "pin_needed" {
		t.Fatalf("no proof: %v", err)
	}
	if _, err := h.p.SetLock(LockOff, "", "111111"); codeOf(err) != "wrong_pin" {
		t.Fatalf("wrong proof: %v", err)
	}
	asked := h.sys.asked
	if st, err := h.p.SetLock(LockTouchID, "", "482916"); err != nil || st.Mode != LockTouchID {
		t.Fatalf("PIN to Touch ID keeping the PIN: %+v %v", st, err)
	}
	if h.sys.asked != asked {
		t.Fatal("the PIN was typed: the system has nothing to ask")
	}
	h.sys.answer = secret.ErrCancelled
	if _, err := h.p.SetLock(LockOff, "", ""); !errors.Is(err, secret.ErrCancelled) {
		t.Fatalf("Touch ID cancelled: %v", err)
	}
	h.sys.answer = nil
	if st, err := h.p.SetLock(LockPIN, "735102", ""); err != nil || st.Mode != LockPIN {
		t.Fatalf("Touch ID proves a change: %+v %v", st, err)
	}
	h.p.Lock()
	if _, err := h.p.SetLock(LockOff, "", "735102"); codeOf(err) != "locked" {
		t.Fatalf("change while locked: %v", err)
	}
	if _, err := h.p.UnlockWithPIN("482916"); codeOf(err) != "wrong_pin" {
		t.Fatalf("the old PIN: %v", err)
	}
	if _, err := h.p.UnlockWithPIN("735102"); err != nil {
		t.Fatal(err)
	}
}

func TestTouchIDFirstThenThePIN(t *testing.T) {
	h := newLockHarness(t, true)
	if _, err := h.p.SetLock(LockTouchID, "482916", ""); err != nil {
		t.Fatal(err)
	}
	h.restart()
	h.sys.answer = secret.ErrCancelled
	if _, err := h.p.UnlockWithTouchID(); !errors.Is(err, secret.ErrCancelled) || !h.p.Locked() {
		t.Fatalf("cancelled: %v", err)
	}
	h.sys.answer = nil
	if _, err := h.p.UnlockWithTouchID(); err != nil || h.p.Locked() {
		t.Fatalf("touch id: %v", err)
	}
	h.p.Lock()
	if _, err := h.p.UnlockWithPIN("482916"); err != nil {
		t.Fatalf("use PIN instead: %v", err)
	}
	h.sys.touchID = false
	h.p.Lock()
	if _, err := h.p.UnlockWithTouchID(); codeOf(err) != "no_touch_id" {
		t.Fatalf("lid closed: %v", err)
	}
}

func TestTheWordsAskForTheLock(t *testing.T) {
	h := newLockHarness(t, false)
	if _, err := h.acc.ShowWords(""); err != nil || h.sys.asked+h.sys.touched != 0 {
		t.Fatalf("no lock and no Touch ID: the hold is all, not the Mac's password: %v %d", err, h.sys.asked)
	}
	h.acc.HideWords()
	if _, err := h.p.SetLock(LockPIN, "482916", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := h.acc.ShowWords(""); codeOf(err) != "pin_needed" {
		t.Fatalf("no PIN: %v", err)
	}
	if _, err := h.acc.ShowWords("000000"); codeOf(err) != "wrong_pin" {
		t.Fatalf("wrong PIN: %v", err)
	}
	if words, err := h.acc.ShowWords("482916"); err != nil || len(words) != 24 {
		t.Fatalf("%d %v", len(words), err)
	}
	h.acc.HideWords()
	h.p.Lock()
	if _, err := h.acc.ShowWords("482916"); codeOf(err) != "locked" {
		t.Fatalf("while locked: %v", err)
	}
	if err := h.acc.LogOut(); codeOf(err) != "locked" {
		t.Fatalf("log out while locked: %v", err)
	}
}

func TestTheWordsAskTouchIDFirst(t *testing.T) {
	h := newLockHarness(t, true)
	if _, err := h.acc.ShowWords(""); err != nil || h.sys.touched != 1 || h.sys.asked != 0 {
		t.Fatalf("no lock on a Touch ID Mac asks Touch ID alone: %v %d %d", err, h.sys.touched, h.sys.asked)
	}
	h.acc.HideWords()
	h.sys.answer = secret.ErrCancelled
	if _, err := h.acc.ShowWords(""); !errors.Is(err, secret.ErrCancelled) {
		t.Fatalf("a cancelled finger shows nothing: %v", err)
	}
	h.sys.answer = nil
	if _, err := h.p.SetLock(LockPIN, "482916", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := h.acc.ShowWords(""); err != nil || h.sys.touched != 3 {
		t.Fatalf("a PIN lock asks Touch ID first: %v %d", err, h.sys.touched)
	}
	h.acc.HideWords()
	if _, err := h.acc.ShowWords("482916"); err != nil || h.sys.touched != 3 {
		t.Fatalf("use PIN instead: %v %d", err, h.sys.touched)
	}
	h.acc.HideWords()
	h.sys.touchID = false
	if _, err := h.acc.ShowWords(""); codeOf(err) != "pin_needed" {
		t.Fatalf("lid closed: %v", err)
	}
}

func TestThePINOpensTheWordsBeforeTheHold(t *testing.T) {
	h := newLockHarness(t, false)
	if err := h.acc.OpenWords("482916"); err == nil {
		t.Fatal("no lock, nothing to open")
	}
	if _, err := h.p.SetLock(LockPIN, "482916", ""); err != nil {
		t.Fatal(err)
	}
	if err := h.acc.OpenWords("000000"); codeOf(err) != "wrong_pin" {
		t.Fatalf("wrong PIN: %v", err)
	}
	if a, _ := h.acc.Current(); a.Words != WordsUnsaved {
		t.Fatal("a PIN alone shows nothing")
	}
	if err := h.acc.OpenWords("482916"); err != nil {
		t.Fatal(err)
	}
	if words, err := h.acc.ShowWords(""); err != nil || len(words) != 24 {
		t.Fatalf("after the hold: %d %v", len(words), err)
	}
	h.acc.HideWords()
	if _, err := h.acc.ShowWords(""); codeOf(err) != "pin_needed" {
		t.Fatalf("the pass opens once: %v", err)
	}
	if err := h.acc.OpenWords("482916"); err != nil {
		t.Fatal(err)
	}
	h.acc.passUntil = time.Now().Add(-time.Second)
	if _, err := h.acc.ShowWords(""); codeOf(err) != "pin_needed" {
		t.Fatalf("an old pass: %v", err)
	}
	if err := h.acc.OpenWords("482916"); err != nil {
		t.Fatal(err)
	}
	h.p.Lock()
	if _, err := h.acc.ShowWords(""); codeOf(err) != "locked" {
		t.Fatalf("locked after the PIN: %v", err)
	}
}

func TestTheLockCardShowsOnce(t *testing.T) {
	h := newLockHarness(t, false)
	a, _ := h.acc.Current()
	if a.LockCard {
		t.Fatal("a new account has not seen the card")
	}
	if _, err := h.p.SetLock(LockPIN, "482916", ""); err != nil {
		t.Fatal(err)
	}
	if a, _ := h.acc.Current(); !a.LockCard {
		t.Fatal("setting a lock answers the card")
	}
	if _, err := h.p.SetLock(LockOff, "", "482916"); err != nil {
		t.Fatal(err)
	}
	if a, _ := h.acc.Current(); !a.LockCard {
		t.Fatal("turning the lock off does not bring the card back")
	}
	h2 := newLockHarness(t, false)
	if a, err := h2.acc.SkipLockCard(); err != nil || !a.LockCard {
		t.Fatalf("%v", err)
	}
	if a, _ := h2.acc.Current(); !a.LockCard {
		t.Fatal("Not now is kept")
	}
}

func TestForgotNeedsTheWordsOfThisAccount(t *testing.T) {
	h := newLockHarness(t, false)
	if _, err := h.p.SetLock(LockPIN, "482916", ""); err != nil {
		t.Fatal(err)
	}
	h.p.Lock()
	other, err := koloid.GeneratePhrase()
	if err != nil {
		t.Fatal(err)
	}
	defer other.Clear()
	if _, err := h.p.ForgotWithWords(strings.Join(other.Words(), " ")); !errors.Is(err, errBadWords) || !h.p.Locked() {
		t.Fatalf("another account's words: %v", err)
	}
	if _, err := h.p.ForgotWithWords("not words"); !errors.Is(err, errBadWords) {
		t.Fatal(err)
	}
	if st, err := h.p.ForgotWithWords(strings.Join(wordsOf(t, h), " ")); err != nil || st.Locked || st.Mode != LockOff {
		t.Fatalf("%+v %v", st, err)
	}
	if a, err := h.acc.Current(); err != nil || a == nil || a.Name != "Daniel" {
		t.Fatalf("the account is still there: %+v %v", a, err)
	}
}

func TestLogOutForgetsTheSealKey(t *testing.T) {
	h := newLockHarness(t, false)
	if _, err := h.p.SetLock(LockPIN, "482916", ""); err != nil {
		t.Fatal(err)
	}
	f := h.lockFile(t)
	if _, err := secret.Load(lockService, f.account); err != nil {
		t.Fatalf("seal key: %v", err)
	}
	if err := h.acc.LogOut(); err != nil {
		t.Fatal(err)
	}
	if _, err := secret.Load(lockService, f.account); !errors.Is(err, secret.ErrNotFound) {
		t.Fatalf("seal key after log out: %v", err)
	}
}

func TestPrivacyScreenIsOffByDefaultAndStaysOnThisDevice(t *testing.T) {
	h := newLockHarness(t, false)
	if p, err := h.p.Privacy(); err != nil || p.Screen || p.Background {
		t.Fatalf("%+v %v", p, err)
	}
	var sent []Privacy
	h.p.emit = func(name string, data any) {
		if name == "privacy" {
			sent = append(sent, data.(Privacy))
		}
	}
	if _, err := h.p.SetPrivacy(Privacy{Background: true}); err != nil {
		t.Fatal(err)
	}
	h.p.toggleScreen()
	if p, _ := h.p.Privacy(); !p.Screen || !p.Background {
		t.Fatalf("%+v", p)
	}
	if len(sent) != 2 || !sent[1].Screen {
		t.Fatalf("%+v", sent)
	}
	if ok, _ := h.acc.store.Get("privacy", &Privacy{}); ok {
		t.Fatal("the privacy screen went to the shared store")
	}
}

func TestOtherDevicesApproveRemovingALock(t *testing.T) {
	fakeKeychain(t)
	fakeSystem(t, false)
	a := founder(t)
	b := linkDevice(t, a, "Second")
	pa, pb := a.privacy, b.privacy

	if _, err := pb.SetLock(LockPIN, "482916", ""); err != nil {
		t.Fatal(err)
	}
	pb.Lock()
	code, err := pb.AskOtherDevice()
	if err != nil || len(code) != 6 || pb.State().Asked != code {
		t.Fatalf("%q %v", code, err)
	}
	if list, _ := pb.LockResets(); len(list) != 0 {
		t.Fatalf("a device sees its own request: %+v", list)
	}
	var asks []LockReset
	eventually(t, "the request on the first device", func() bool {
		asks, _ = pa.LockResets()
		return len(asks) == 1
	})
	if asks[0].Code != code || asks[0].Label == "" {
		t.Fatalf("%+v", asks)
	}
	eventually(t, "the lock:asks event", func() bool { return a.heard("lock:asks") })
	pa.Lock()
	if err := pa.ApproveLockReset(asks[0].Device); err != nil {
		t.Fatalf("an open device without a lock: %v", err)
	}
	eventually(t, "the second device open", func() bool {
		st := pb.State()
		return !st.Locked && st.Mode == LockOff
	})
	eventually(t, "the request gone", func() bool {
		list, _ := pa.LockResets()
		return len(list) == 0
	})
}

func TestARequestToRemoveALockExpires(t *testing.T) {
	h := newLockHarness(t, false)
	if _, err := h.p.AskOtherDevice(); codeOf(err) != "no_other_device" {
		t.Fatalf("without sync: %v", err)
	}
	h.acc.store.Put("lockreset/abc123", LockReset{Device: "abc123", Label: "Mac · abc123", Code: "123456", AskedAt: h.clock.now()})
	if list, _ := h.p.LockResets(); len(list) != 1 {
		t.Fatalf("%+v", list)
	}
	h.clock.move(resetWait + time.Second)
	if list, _ := h.p.LockResets(); len(list) != 0 {
		t.Fatalf("expired: %+v", list)
	}
	if err := h.p.ApproveLockReset("abc123"); codeOf(err) != "not_found" {
		t.Fatal(err)
	}
}

func TestAnApprovalNeedsTheCodeThisDeviceAskedWith(t *testing.T) {
	h := newLockHarness(t, false)
	if _, err := h.p.SetLock(LockPIN, "482916", ""); err != nil {
		t.Fatal(err)
	}
	h.p.Lock()
	a, _ := h.acc.Current()
	id := deviceKey(a.Device)
	approved := func(code string) []byte {
		return []byte(`{"device":"` + id + `","code":"` + code + `","askedAt":"` + h.clock.now().Format(time.RFC3339) + `"}`)
	}
	h.p.remote(id+"/ok", approved("123456"), false)
	if !h.p.Locked() {
		t.Fatal("opened without asking")
	}
	h.p.asked = "654321"
	h.p.remote(id+"/ok", approved("123456"), false)
	if !h.p.Locked() {
		t.Fatal("opened with another code")
	}
	h.p.remote(id+"/ok", approved("654321"), false)
	if h.p.Locked() || h.p.State().Mode != LockOff {
		t.Fatalf("%+v", h.p.State())
	}
}

func (h *lockHarness) lockFile(t *testing.T) lockFile {
	t.Helper()
	a, err := h.acc.Current()
	if err != nil || a == nil {
		t.Fatal(err)
	}
	return newLockFile(h.acc.dir, a)
}

func mustPerson(t *testing.T, acc *AccountService) string {
	t.Helper()
	a, err := acc.Current()
	if err != nil || a == nil {
		t.Fatal(err)
	}
	return a.Person
}

func wordsOf(t *testing.T, h *lockHarness) []string {
	t.Helper()
	w, err := secret.Load(wordsService, mustPerson(t, h.acc))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Fields(w)
}
