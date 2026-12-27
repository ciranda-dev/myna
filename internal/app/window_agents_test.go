// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestWindowListsAndRevokesAgents(t *testing.T) {
	h := newHarness(t)
	if _, err := h.posts.Agents(); err != nil {
		t.Fatal(err)
	}
	srv, err := serveIPC(h.posts.dir, "window", h.posts, h.plats, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	windowIPC.Store(srv)
	t.Cleanup(func() {
		windowIPC.Store(nil)
		revoked.Delete(os.Getpid())
		srv.close()
	})
	c, err := dialIPC(h.posts.dir, OriginMCP, "claude")
	if err != nil {
		t.Fatal(err)
	}
	defer c.close()
	if _, err := c.call(context.Background(), "accounts.list", nil, nil); err != nil {
		t.Fatal(err)
	}
	v, err := h.posts.Agents()
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Agents) != 1 || v.Agents[0].Name != "claude" || len(v.Activity) != 1 || v.Activity[0].Method != "accounts.list" {
		t.Fatalf("agents %+v", v)
	}
	if !strings.HasPrefix(v.Command, "claude mcp add myna -- ") || v.CLI == "" {
		t.Fatalf("connect lines %q %q", v.Command, v.CLI)
	}
	if err := h.posts.Revoke(os.Getpid()); err != nil {
		t.Fatal(err)
	}
	if _, err := dialIPC(h.posts.dir, OriginMCP, "claude"); err == nil {
		t.Fatal("a revoked agent connected again")
	}
}
