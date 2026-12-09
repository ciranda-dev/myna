// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	koloid "github.com/ciranda-dev/kolo-id"
	"github.com/ciranda-dev/myna/internal/secret"
)

// keychain stands in for the system keychain. It keys the secrets by account only, as the tests use one service
// each.
type keychain struct {
	mu    sync.Mutex
	items map[string]string
}

func (k *keychain) get(name string) string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.items[name]
}

func (k *keychain) set(name, value string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.items[name] = value
}

func (k *keychain) len() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return len(k.items)
}

func fakeKeychain(t *testing.T) *keychain {
	t.Helper()
	k := &keychain{items: map[string]string{}}
	oldSave, oldLoad, oldDelete := secret.Save, secret.Load, secret.Delete
	secret.Save = func(service, account, value string) error { k.set(account, value); return nil }
	secret.Load = func(service, account string) (string, error) {
		k.mu.Lock()
		defer k.mu.Unlock()
		v, ok := k.items[account]
		if !ok {
			return "", secret.ErrNotFound
		}
		return v, nil
	}
	secret.Delete = func(service, account string) error {
		k.mu.Lock()
		defer k.mu.Unlock()
		delete(k.items, account)
		return nil
	}
	t.Cleanup(func() { secret.Save, secret.Load, secret.Delete = oldSave, oldLoad, oldDelete })
	return k
}

func newService(t *testing.T) (*AccountService, *keychain) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "Myna")
	return &AccountService{dir: dir, store: &Store{dir: filepath.Join(dir, "store")}}, fakeKeychain(t)
}

func TestCreateMakesAnAccountFromTheWords(t *testing.T) {
	s, keychain := newService(t)
	if a, err := s.Current(); err != nil || a != nil {
		t.Fatalf("new computer: %v, %v", a, err)
	}
	a, err := s.Create("  Daniel ")
	if err != nil {
		t.Fatal(err)
	}
	if a.Name != "Daniel" || a.Words != WordsUnsaved || a.NoReminders {
		t.Fatalf("account %+v", a)
	}

	phrase, err := koloid.ParsePhrase(keychain.get(a.Person))
	if err != nil {
		t.Fatal(err)
	}
	person, err := phrase.Person()
	if err != nil {
		t.Fatal(err)
	}
	if hex.EncodeToString(person.PublicKey()) != a.Person {
		t.Fatal("the words do not give the account's person key")
	}
	cert, err := koloid.LoadCert(filepath.Join(s.dir, "device.cert"))
	if err != nil {
		t.Fatal(err)
	}
	device, err := koloid.Load(filepath.Join(s.dir, "device.key"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(cert.Person(), person.PublicKey()) || !cert.Approver() || !bytes.Equal(cert.Device(), device.PublicKey()) {
		t.Fatal("the certificate does not make this device an approver of the person")
	}
	if _, err := s.Create("Other"); err == nil {
		t.Fatal("a second account was created")
	}
}

func TestCreateNeedsAName(t *testing.T) {
	s, _ := newService(t)
	for _, name := range []string{"", "   ", strings.Repeat("a", 41)} {
		if _, err := s.Create(name); err == nil {
			t.Errorf("name %q was accepted", name)
		}
	}
}

func TestRestoreGivesTheSamePerson(t *testing.T) {
	s, keychain := newService(t)
	a, err := s.Create("Daniel")
	if err != nil {
		t.Fatal(err)
	}
	words := keychain.get(a.Person)
	if err := s.LogOut(); err != nil {
		t.Fatal(err)
	}
	if cur, _ := s.Current(); cur != nil || keychain.len() != 0 {
		t.Fatal("log out left the account behind")
	}
	if _, err := s.Restore("Daniel", "not the words"); err != errBadWords {
		t.Fatalf("bad words: %v", err)
	}
	b, err := s.Restore("Daniel", "  "+strings.ToUpper(words)+"\n")
	if err != nil {
		t.Fatal(err)
	}
	if b.Person != a.Person || b.Device == a.Device || b.Words != WordsChecked || !b.NoReminders {
		t.Fatalf("restored %+v from %+v", b, a)
	}
}

func TestCheckWords(t *testing.T) {
	s, keychain := newService(t)
	a, err := s.Create("Daniel")
	if err != nil {
		t.Fatal(err)
	}
	list := strings.Fields(keychain.get(a.Person))
	if ok, _ := s.CheckWords(map[int]string{1: list[0], 2: list[1], 3: "wrong"}); ok {
		t.Fatal("a wrong word passed")
	}
	if _, err := s.CheckWords(map[int]string{1: list[0]}); err == nil {
		t.Fatal("one word was enough")
	}
	ok, err := s.CheckWords(map[int]string{5: list[4], 12: " " + strings.ToUpper(list[11]), 24: list[23]})
	if err != nil || !ok {
		t.Fatalf("right words: %v, %v", ok, err)
	}
	if cur, _ := s.Current(); cur.Words != WordsChecked {
		t.Fatalf("state %s", cur.Words)
	}
}

func TestRemindLater(t *testing.T) {
	s, _ := newService(t)
	if _, err := s.Create("Daniel"); err != nil {
		t.Fatal(err)
	}
	a, err := s.RemindLater()
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Until(a.RemindAt); d < 6*24*time.Hour || d > 7*24*time.Hour {
		t.Fatalf("first later: %v", d)
	}
	a, _ = s.RemindLater()
	if d := time.Until(a.RemindAt); d < 29*24*time.Hour {
		t.Fatalf("second later: %v", d)
	}
	a, _ = s.StopReminders()
	if !a.NoReminders {
		t.Fatal("reminders still on")
	}
}

func TestSetName(t *testing.T) {
	s, _ := newService(t)
	if _, err := s.Create("Daniel"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetName(" "); err == nil {
		t.Fatal("an empty name was taken")
	}
	a, err := s.SetName(" Dani ")
	if err != nil || a.Name != "Dani" {
		t.Fatalf("%v, %v", a, err)
	}
	if cur, _ := s.Current(); cur.Name != "Dani" {
		t.Fatalf("saved name %q", cur.Name)
	}
	b, _ := os.ReadFile(filepath.Join(s.dir, "account.json"))
	if strings.Contains(string(b), "Dani") {
		t.Fatal("the shared name was written to the device's own file")
	}
}

func TestWordsLeaveOnlyWhileShown(t *testing.T) {
	s, _ := newService(t)
	if _, err := s.Create("Daniel"); err != nil {
		t.Fatal(err)
	}
	if err := s.CopyWords(); err != errNotShowing {
		t.Fatalf("copy while hidden: %v", err)
	}
	if _, err := s.SaveWordsToFile(); err != errNotShowing {
		t.Fatalf("save while hidden: %v", err)
	}
}

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}
