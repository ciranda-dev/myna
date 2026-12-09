// SPDX-License-Identifier: AGPL-3.0-only

//go:build uitest

package app

import (
	"os"
	"strings"
	"sync"

	"github.com/ciranda-dev/myna/internal/secret"
)

// Browser tests of the window only: secrets stay in memory instead of the keychain and the file dialog is replaced by
// MYNA_UITEST_MEDIA (paths split by the OS list separator), since server mode has neither. MYNA_UITEST_TOUCHID=1
// stands in for a Mac with Touch ID, which always says yes; without it there is no Touch ID.
func init() {
	var mu sync.Mutex
	secrets := map[string]string{}
	secret.Save = func(service, account, value string) error {
		mu.Lock()
		defer mu.Unlock()
		secrets[service+"/"+account] = value
		return nil
	}
	secret.Load = func(service, account string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		v, ok := secrets[service+"/"+account]
		if !ok {
			return "", secret.ErrNotFound
		}
		return v, nil
	}
	secret.Delete = func(service, account string) error {
		mu.Lock()
		defer mu.Unlock()
		delete(secrets, service+"/"+account)
		return nil
	}
	secret.AskSystem = func(string) error { return nil }
	touchID := os.Getenv("MYNA_UITEST_TOUCHID") == "1"
	secret.HasTouchID = func() bool { return touchID }
	secret.AskTouchID = func(string) error {
		if !touchID {
			return secret.ErrNoTouchID
		}
		return nil
	}
	pickMedia = func() ([]string, error) {
		v := os.Getenv("MYNA_UITEST_MEDIA")
		if v == "" {
			return nil, errCancelled
		}
		return strings.Split(v, string(os.PathListSeparator)), nil
	}
}
