// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"context"
	"fmt"
	"net"
	"os"
	"testing"

	kolodht "github.com/ciranda-dev/kolo-dht"
	koloid "github.com/ciranda-dev/kolo-id"
	kolosecure "github.com/ciranda-dev/kolo-secure"
	kolotransport "github.com/ciranda-dev/kolo-transport"
	"github.com/wailsapp/wails/v3/pkg/updater"
)

// TestMain runs an entry node in the process on 127.0.0.1, so every sync in the tests stays on loopback.
func TestMain(m *testing.M) {
	// TestUpdateEndToEnd runs this binary as the updater's swap helper and as the new version it starts
	updater.HandleHelperMode()
	if relaunchedByUpdate() {
		os.Exit(0)
	}
	ctx, cancel := context.WithCancel(context.Background())
	id, err := koloid.Generate()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	tc := &kolotransport.Config{MaxConnsPerIP: 100}
	server, err := kolodht.New(ctx, "127.0.0.1:0", id, &kolodht.Config{Server: true, Secure: &kolosecure.Config{Transport: tc}})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	// no test may open the owner's browser: a test that needs a login replaces this with its own fake
	openBrowser = func(string) {}
	os.Setenv("MYNA_BOOTSTRAP", server.Addr().(*net.UDPAddr).AddrPort().String())
	os.Unsetenv("MYNA_LOCAL")
	code := m.Run()
	server.Close()
	cancel()
	os.Exit(code)
}
