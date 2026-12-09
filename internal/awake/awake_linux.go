// SPDX-License-Identifier: AGPL-3.0-only

package awake

import (
	"errors"
	"fmt"
	"log"
	"os"
	"sync"
	"syscall"

	"github.com/godbus/dbus/v5"
)

const reason = "Uploading or sending scheduled posts"

var awake struct {
	sync.Mutex
	want, asking bool
	fd           int
	held         bool
	request      dbus.BusObject
	asked        sync.WaitGroup
	logged       string
}

var (
	errNoSandbox = errors.New("not in a Flatpak or a snap")
	errNoLogind  = errors.New("no systemd-logind")
)

// Keep asks systemd-logind to block sleep while Myna has work pending; closing the descriptor it gives
// releases it. A Flatpak or a snap cannot reach logind, so there it asks the Inhibit portal. Without either it does nothing.
// The callers hold the scheduler's lock, so the bus is asked in the background, and an answer that comes after
// Keep(false) is released at once.
func Keep(on bool) {
	awake.Lock()
	defer awake.Unlock()
	awake.want = on
	switch {
	case on && !awake.asking && !awake.held && awake.request == nil:
		awake.asking = true
		awake.asked.Add(1)
		go ask()
	case !on:
		release()
	}
}

func ask() {
	defer awake.asked.Done()
	fd, lockErr := sleepLock()
	var req dbus.BusObject
	err := lockErr
	if lockErr != nil {
		if req, err = portal(); errors.Is(err, errNoSandbox) {
			err = lockErr
		}
	}
	awake.Lock()
	defer awake.Unlock()
	awake.asking = false
	switch {
	case req != nil:
		awake.request = req
	case err == nil:
		awake.fd, awake.held = fd, true
	case !errors.Is(err, errNoLogind) && err.Error() != awake.logged:
		// the scheduler asks again each time the pending posts change: say it once
		awake.logged = err.Error()
		log.Printf("myna: the computer may sleep while posts are pending: %v", err)
	}
	if !awake.want {
		release()
	}
}

// release ends what is held; the caller holds awake's lock.
func release() {
	if awake.held {
		syscall.Close(awake.fd)
		awake.held = false
	}
	if awake.request != nil {
		awake.request.Go("org.freedesktop.portal.Request.Close", dbus.FlagNoReplyExpected, nil)
		awake.request = nil
	}
}

var sleepLock = func() (int, error) {
	conn, err := dbus.SystemBus()
	if err != nil {
		return 0, fmt.Errorf("%w: %v", errNoLogind, err)
	}
	var fd dbus.UnixFD
	err = conn.Object("org.freedesktop.login1", "/org/freedesktop/login1").
		Call("org.freedesktop.login1.Manager.Inhibit", 0, "sleep", "Myna", reason, "block").Store(&fd)
	var de dbus.Error
	if errors.As(err, &de) && (de.Name == "org.freedesktop.DBus.Error.ServiceUnknown" || de.Name == "org.freedesktop.DBus.Error.NameHasNoOwner") {
		return 0, fmt.Errorf("%w: %v", errNoLogind, err)
	}
	return int(fd), err
}

var portal = func() (dbus.BusObject, error) {
	if _, err := os.Stat("/.flatpak-info"); err != nil && os.Getenv("SNAP") == "" {
		return nil, errNoSandbox
	}
	conn, err := dbus.SessionBus()
	if err != nil {
		return nil, err
	}
	return inhibit(conn.Object)
}

// inhibit asks the portal to block suspending and returns the request whose Close ends it.
func inhibit(object func(string, dbus.ObjectPath) dbus.BusObject) (dbus.BusObject, error) {
	const suspend = uint32(4)
	var handle dbus.ObjectPath
	err := object("org.freedesktop.portal.Desktop", "/org/freedesktop/portal/desktop").
		Call("org.freedesktop.portal.Inhibit.Inhibit", 0, "", suspend, map[string]dbus.Variant{"reason": dbus.MakeVariant(reason)}).
		Store(&handle)
	if err == nil && !handle.IsValid() {
		err = errors.New("the Inhibit portal answered no request")
	}
	if err != nil {
		return nil, err
	}
	return object("org.freedesktop.portal.Desktop", handle), nil
}
