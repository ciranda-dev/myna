// SPDX-License-Identifier: AGPL-3.0-only

package secret

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"testing"
)

// Uses the real login keychain, so it runs only when asked: MYNA_KEYCHAIN_TEST=1 go test -run Keychain .
func TestKeychainRoundTrip(t *testing.T) {
	if os.Getenv("MYNA_KEYCHAIN_TEST") != "1" {
		t.Skip("set MYNA_KEYCHAIN_TEST=1 to use the real keychain")
	}
	account := "myna-test-" + randomHex(8)
	words := "abandon ability able about above absent absorb abstract absurd abuse access accident"
	const service = "dev.ciranda.myna.test"
	t.Cleanup(func() { Delete(service, account) })
	if err := Save(service, account, words); err != nil {
		t.Fatal(err)
	}
	got, err := Load(service, account)
	if err != nil || got != words {
		t.Fatalf("got %q, %v", got, err)
	}
	if err := Delete(service, account); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(service, account); err != ErrNotFound {
		t.Fatalf("after delete: %v", err)
	}
}

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}
