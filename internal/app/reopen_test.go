// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"errors"
	"os"
	"runtime"
	"testing"
	"time"

	kolostore "github.com/ciranda-dev/kolo-store"
)

// Wails keeps the main goroutine on the main OS thread. Opening a sync state kept on disk from such a goroutine must
// work, and twice in a row on the same folder, as the app does at every start.
func TestReopenTheSyncFromALockedThread(t *testing.T) {
	acc, dev := newSyncedAccount(t)
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		for range 2 {
			if err := dev.open(); err != nil {
				done <- err
				return
			}
			if cur, err := acc.Current(); err != nil || cur.Name != "Daniel" {
				t.Errorf("after reopening: %+v %v", cur, err)
			}
			dev.close()
		}
		done <- nil
	}()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// The store keeps the closed node, whose reads fail once the state lives on disk: opening must not read through it.
func TestReopenWhileTheStoreHoldsTheClosedNode(t *testing.T) {
	acc, dev := newSyncedAccount(t)
	for i := 0; ; i++ {
		if err := dev.open(); err != nil {
			t.Fatalf("open %d: %v", i, err)
		}
		time.Sleep(100 * time.Millisecond)
		dev.close()
		if _, err := acc.Current(); errors.Is(err, kolostore.ErrClosed) {
			break
		}
		if i == 20 {
			t.Skip("the closed node still answered from memory")
		}
	}
	if err := dev.open(); err != nil {
		t.Fatal(err)
	}
	defer dev.close()
	if cur, err := acc.Current(); err != nil || cur.Name != "Daniel" {
		t.Fatalf("after reopening: %+v %v", cur, err)
	}
}

func newSyncedAccount(t *testing.T) (*AccountService, *DeviceService) {
	t.Helper()
	acc, _ := newService(t)
	acc.store.Put("version", storeVersion)
	plats := newPlatformService(acc.store, acc)
	posts := newPostService(acc.store, acc.dir, acc, plats)
	nc, _ := netFromEnv(os.Getenv)
	dev := newDeviceService(acc.dir, acc.store, acc, plats, posts, nc)
	if _, err := acc.Create("Daniel"); err != nil {
		t.Fatal(err)
	}
	dev.close()
	return acc, dev
}
