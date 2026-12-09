// SPDX-License-Identifier: AGPL-3.0-only

package awake

import (
	"errors"
	"os"
	"slices"
	"sync"
	"testing"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"
)

const request = dbus.ObjectPath("/org/freedesktop/portal/desktop/request/1_2/t")

type fakeObject struct {
	dbus.BusObject
	path  dbus.ObjectPath
	calls *calls
	err   error
}

type calls struct {
	sync.Mutex
	list []string
}

func (c *calls) add(s string) {
	c.Lock()
	defer c.Unlock()
	c.list = append(c.list, s)
}

func (c *calls) get() []string {
	c.Lock()
	defer c.Unlock()
	return slices.Clone(c.list)
}

func (o fakeObject) Call(method string, _ dbus.Flags, args ...any) *dbus.Call {
	o.calls.add(string(o.path) + " " + method)
	if args[1] != uint32(4) || args[2].(map[string]dbus.Variant)["reason"].Value() != reason {
		return &dbus.Call{Err: errors.New("wrong arguments")}
	}
	return &dbus.Call{Body: []any{request}, Err: o.err}
}

func (o fakeObject) Go(method string, _ dbus.Flags, _ chan *dbus.Call, _ ...any) *dbus.Call {
	o.calls.add(string(o.path) + " " + method)
	return &dbus.Call{}
}

// restore puts back the real bus and a clean state after the test.
func restore(t *testing.T) {
	oldLock, oldPortal := sleepLock, portal
	t.Cleanup(func() {
		awake.asked.Wait()
		awake.Lock()
		release()
		awake.want, awake.logged = false, ""
		awake.Unlock()
		sleepLock, portal = oldLock, oldPortal
	})
}

// fakePortal is a Flatpak's session bus: no logind, and an Inhibit portal that answers once answer is closed.
func fakePortal(t *testing.T, answer chan struct{}) (*calls, *int) {
	c, asked := &calls{}, new(int)
	object := func(dest string, path dbus.ObjectPath) dbus.BusObject {
		if dest != "org.freedesktop.portal.Desktop" {
			t.Errorf("asked %s", dest)
		}
		return fakeObject{path: path, calls: c}
	}
	restore(t)
	sleepLock = func() (int, error) { return 0, errNoLogind }
	portal = func() (dbus.BusObject, error) {
		*asked++
		<-answer
		return inhibit(object)
	}
	return c, asked
}

var (
	inhibitCall = "/org/freedesktop/portal/desktop org.freedesktop.portal.Inhibit.Inhibit"
	closeCall   = string(request) + " org.freedesktop.portal.Request.Close"
)

func TestThePortalBlocksSuspendUntilReleased(t *testing.T) {
	answer := make(chan struct{})
	close(answer)
	c, asked := fakePortal(t, answer)

	Keep(true)
	awake.asked.Wait()
	Keep(true) // more posts pending: still the one request
	awake.asked.Wait()
	if got := c.get(); *asked != 1 || !slices.Equal(got, []string{inhibitCall}) {
		t.Fatalf("asked %d times, calls %q", *asked, got)
	}
	Keep(false)
	Keep(false)
	if got := c.get(); !slices.Equal(got, []string{inhibitCall, closeCall}) {
		t.Fatalf("calls %q", got)
	}
	Keep(true)
	awake.asked.Wait()
	Keep(false)
	if *asked != 2 {
		t.Fatal("not asked again after the release")
	}
}

func TestALateAnswerIsReleased(t *testing.T) {
	answer := make(chan struct{})
	c, asked := fakePortal(t, answer)

	Keep(true)
	Keep(true) // still waiting for the bus: no second question
	Keep(false)
	close(answer)
	awake.asked.Wait()
	if got := c.get(); *asked != 1 || !slices.Equal(got, []string{inhibitCall, closeCall}) {
		t.Fatalf("asked %d times, calls %q", *asked, got)
	}
	if awake.request != nil || awake.held {
		t.Fatal("still held after Keep(false)")
	}
}

func TestAnAnswerAfterKeepFalseThenTrueIsKept(t *testing.T) {
	answer := make(chan struct{})
	c, asked := fakePortal(t, answer)

	Keep(true)
	Keep(false)
	Keep(true) // posts pending again before the bus answered
	close(answer)
	awake.asked.Wait()
	if got := c.get(); *asked != 1 || !slices.Equal(got, []string{inhibitCall}) || awake.request == nil {
		t.Fatalf("asked %d times, calls %q, held %v", *asked, got, awake.request)
	}
}

func TestLogindsLockIsClosedOnRelease(t *testing.T) {
	restore(t)
	portal = func() (dbus.BusObject, error) {
		t.Error("the portal was asked although logind answered")
		return nil, errNoSandbox
	}
	for _, late := range []bool{false, true} {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		w.Close()
		fd, err := unix.Dup(int(r.Fd())) // release closes it, not the *os.File
		r.Close()
		if err != nil {
			t.Fatal(err)
		}
		answer := make(chan struct{})
		sleepLock = func() (int, error) { <-answer; return fd, nil }
		Keep(true)
		if late {
			Keep(false)
			close(answer)
			awake.asked.Wait()
		} else {
			close(answer)
			awake.asked.Wait()
			if !awake.held || awake.fd != fd {
				t.Fatal("logind's lock was not kept")
			}
			Keep(false)
		}
		if _, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); err != unix.EBADF || awake.held {
			t.Fatalf("late %v: the lock is still open (%v)", late, err)
		}
	}
}

func TestNoLogindSaysNothing(t *testing.T) {
	restore(t)
	sleepLock = func() (int, error) { return 0, errNoLogind }
	portal = func() (dbus.BusObject, error) { return nil, errNoSandbox }
	Keep(true)
	awake.asked.Wait()
	if awake.logged != "" {
		t.Fatalf("logged %q on a computer without logind", awake.logged)
	}
	refused := errors.New("org.freedesktop.DBus.Error.AccessDenied")
	sleepLock = func() (int, error) { return 0, refused }
	Keep(true)
	awake.asked.Wait()
	if awake.logged != refused.Error() {
		t.Fatalf("logind's refusal was not said: %q", awake.logged)
	}
}

func TestNoPortalHoldsNothing(t *testing.T) {
	object := func(_ string, path dbus.ObjectPath) dbus.BusObject {
		return fakeObject{path: path, calls: &calls{}, err: errors.New("org.freedesktop.DBus.Error.ServiceUnknown")}
	}
	if req, err := inhibit(object); req != nil || err == nil {
		t.Fatalf("held %v without a portal", req)
	}
}
