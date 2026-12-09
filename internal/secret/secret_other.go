// SPDX-License-Identifier: AGPL-3.0-only

//go:build !darwin

package secret

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/zalando/go-keyring"
)

var Save = func(service, account, secret string) error {
	return snapPlug(keyring.Set(service, account, secret))
}

var Load = func(service, account string) (string, error) {
	v, err := keyring.Get(service, account)
	if errors.Is(err, keyring.ErrNotFound) {
		return "", ErrNotFound
	}
	return v, snapPlug(err)
}

// snapPlug says how to connect the keyring in a snap, where snapd does not connect it by itself.
func snapPlug(err error) error {
	if snap := os.Getenv("SNAP_INSTANCE_NAME"); err != nil && snap != "" && strings.Contains(err.Error(), "AccessDenied") {
		return fmt.Errorf("myna: Myna cannot reach the keyring. Run sudo snap connect %s:password-manager-service, then try again (%w)", snap, err)
	}
	return err
}

var Delete = func(service, account string) error {
	if err := keyring.Delete(service, account); err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return err
	}
	return nil
}

// Windows and Linux have no prompt here yet: the window asks the person to hold the button instead.
var AskSystem = func(reason string) error { return nil }

var AskTouchID = func(reason string) error { return ErrNoTouchID }

var HasTouchID = func() bool { return false }

func Copy(text string) {
	clip := application.Get().Clipboard
	clip.SetText(text)
	time.AfterFunc(time.Minute, func() {
		if t, ok := clip.Text(); ok && t == text {
			clip.SetText("")
		}
	})
}
