// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/ciranda-dev/myna/internal/secret"
)

// serviceKeychain keys the fake keychain by service and account, as the rename needs both.
func serviceKeychain(t *testing.T) map[string]string {
	t.Helper()
	var mu sync.Mutex
	items := map[string]string{}
	save, load, del := secret.Save, secret.Load, secret.Delete
	secret.Save = func(service, account, value string) error {
		mu.Lock()
		defer mu.Unlock()
		items[service+" "+account] = value
		return nil
	}
	secret.Load = func(service, account string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		v, ok := items[service+" "+account]
		if !ok {
			return "", secret.ErrNotFound
		}
		return v, nil
	}
	secret.Delete = func(service, account string) error {
		mu.Lock()
		defer mu.Unlock()
		delete(items, service+" "+account)
		return nil
	}
	t.Cleanup(func() { secret.Save, secret.Load, secret.Delete = save, load, del })
	return items
}

func writeTree(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func checkTree(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		b, err := os.ReadFile(path)
		if err != nil || string(b) != body {
			t.Fatalf("%s: %q %v", name, b, err)
		}
		if fi, _ := os.Stat(path); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
			t.Fatalf("%s has mode %v", name, fi.Mode().Perm())
		}
	}
}

var araraFiles = map[string]string{
	"account.json":        `{"person":"p1"}`,
	"device.key":          "key",
	"store/post/p1.json":  `{"id":"p1"}`,
	"sync/braid/0001.log": "entries",
}

func TestArarasDataFolderMovesToMyna(t *testing.T) {
	base := t.TempDir()
	old, dir := filepath.Join(base, "Arara"), filepath.Join(base, "Myna")
	writeTree(t, old, araraFiles)
	writeTree(t, old, map[string]string{"ipc.json": "{}"})
	if err := moveData(old, dir); err != nil {
		t.Fatal(err)
	}
	checkTree(t, dir, araraFiles)
	if _, err := os.Stat(filepath.Join(dir, "ipc.json")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the old local channel moved along: %v", err)
	}
	if runtime.GOOS != "windows" {
		if target, err := os.Readlink(old); err != nil || target != dir {
			t.Fatalf("the old path is %q %v", target, err)
		}
		checkTree(t, old, araraFiles)
	}
	if err := moveData(old, dir); err != nil {
		t.Fatalf("a second start: %v", err)
	}
	checkTree(t, dir, araraFiles)
}

func TestMynasOwnFolderIsLeftAlone(t *testing.T) {
	base := t.TempDir()
	old, dir := filepath.Join(base, "Arara"), filepath.Join(base, "Myna")
	writeTree(t, old, araraFiles)
	writeTree(t, dir, map[string]string{"account.json": "mine"})
	if err := moveData(old, dir); err != nil {
		t.Fatal(err)
	}
	checkTree(t, dir, map[string]string{"account.json": "mine"})
	checkTree(t, old, araraFiles)
	if err := moveData(filepath.Join(base, "none"), filepath.Join(base, "fresh")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(base, "fresh")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("a folder was made with nothing to move")
	}
}

func TestNothingMovesWhileAraraIsOpen(t *testing.T) {
	base := t.TempDir()
	old, dir := filepath.Join(base, "Arara"), filepath.Join(base, "Myna")
	writeTree(t, old, araraFiles)
	lock, err := lockOwner(old)
	if err != nil {
		t.Fatal(err)
	}
	if err := moveData(old, dir); !errors.Is(err, errOldRunning) {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("Myna took the folder of a running Arara")
	}
	lock.Close()
	if err := moveData(old, dir); err != nil {
		t.Fatal(err)
	}
	checkTree(t, dir, araraFiles)
}

func TestACopyKeepsTheOldFolder(t *testing.T) {
	base := t.TempDir()
	old, dir := filepath.Join(base, "Arara"), filepath.Join(base, "Myna")
	writeTree(t, old, araraFiles)
	if err := copyFolder(old, dir); err != nil {
		t.Fatal(err)
	}
	checkTree(t, dir, araraFiles)
	checkTree(t, old, araraFiles)
}

func TestAFailedCopyLeavesNoHalfFolder(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("an unreadable file needs Unix permissions, which root ignores")
	}
	base := t.TempDir()
	old, dir := filepath.Join(base, "Arara"), filepath.Join(base, "Myna")
	writeTree(t, old, araraFiles)
	locked := filepath.Join(old, "store", "post", "p1.json")
	os.Chmod(locked, 0)
	t.Cleanup(func() { os.Chmod(locked, 0o600) })
	if err := copyFolder(old, dir); err == nil {
		t.Fatal("the copy did not fail")
	}
	for _, p := range []string{dir, dir + ".moving"} {
		if _, err := os.Stat(p); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s is left: %v", p, err)
		}
	}
	os.Chmod(locked, 0o600)
	checkTree(t, old, araraFiles)
}

func TestKeychainItemsOfAraraCarryOver(t *testing.T) {
	items := serviceKeychain(t)
	items["dev.ciranda.arara.words p1"] = "words"
	v, err := loadSecret(wordsService, "p1")
	if err != nil || v != "words" {
		t.Fatalf("got %q %v", v, err)
	}
	if items["dev.ciranda.myna.words p1"] != "words" || items["dev.ciranda.arara.words p1"] != "words" {
		t.Fatalf("keychain %v", items)
	}
	items["dev.ciranda.myna.words p1"] = "newer"
	if v, _ := loadSecret(wordsService, "p1"); v != "newer" {
		t.Fatalf("the old item won: %q", v)
	}
	if err := deleteSecret(wordsService, "p1"); err != nil || len(items) != 0 {
		t.Fatalf("after a delete %v %v", items, err)
	}
	if _, err := loadSecret(wordsService, "p1"); !errors.Is(err, secret.ErrNotFound) {
		t.Fatalf("a deleted item came back: %v", err)
	}
}

// TestAnAraraAccountOpensInMyna makes an account with sync, a developer secret and a post as Arara kept them, then
// starts Myna's services on the moved folder.
func TestAnAraraAccountOpensInMyna(t *testing.T) {
	items := serviceKeychain(t)
	base := t.TempDir()
	old, dir := filepath.Join(base, "Arara"), filepath.Join(base, "Myna")
	open := func(dir string) (*AccountService, *DeviceService) {
		acc := &AccountService{dir: dir, store: &Store{dir: filepath.Join(dir, "store")}}
		plats := newPlatformService(acc.store, acc)
		posts := newPostService(acc.store, dir, acc, plats)
		nc, _ := netFromEnv(os.Getenv)
		return acc, newDeviceService(dir, acc.store, acc, plats, posts, nc)
	}
	acc, dev := open(old)
	me, err := acc.Create("Daniel")
	if err != nil {
		t.Fatal(err)
	}
	if dev.live() == nil {
		t.Fatal("the account does not sync")
	}
	name := secretName(me.Person, "youtube")
	if err := acc.store.setSecret(name, "dev-secret", 0); err != nil {
		t.Fatal(err)
	}
	if err := acc.store.Put("post/p1", Post{ID: "p1", Title: "Why mynas repeat what you say"}); err != nil {
		t.Fatal(err)
	}
	dev.close()
	for k, v := range items {
		if rest, ok := strings.CutPrefix(k, "dev.ciranda.myna."); ok {
			delete(items, k)
			items["dev.ciranda.arara."+rest] = v
		}
	}
	araraItems := len(items)

	if err := moveData(old, dir); err != nil {
		t.Fatal(err)
	}
	acc, dev = open(dir)
	if a, err := acc.Current(); err != nil || a == nil || a.Person != me.Person {
		t.Fatalf("account %+v %v", a, err)
	}
	if err := dev.open(); err != nil {
		t.Fatal(err)
	}
	defer dev.close()
	var p Post
	if ok, err := acc.store.Get("post/p1", &p); !ok || err != nil || p.Title != "Why mynas repeat what you say" {
		t.Fatalf("post %+v %v %v", p, ok, err)
	}
	if v, _, err := acc.store.secret(name); v != "dev-secret" || err != nil {
		t.Fatalf("developer secret %q %v", v, err)
	}
	if w, err := loadSecret(wordsService, me.Person); err != nil || len(strings.Fields(w)) != 24 {
		t.Fatalf("words: %v", err)
	}
	moved := map[string]int{}
	for k := range items {
		if rest, ok := strings.CutPrefix(k, "dev.ciranda.myna."); ok {
			service, _, _ := strings.Cut(rest, " ")
			moved[service]++
		}
	}
	if moved["words"] != 1 || moved["sync"] == 0 || len(items) != araraItems+moved["words"]+moved["sync"]+moved["platforms"] {
		t.Fatalf("keychain after the move %v", items)
	}
}
