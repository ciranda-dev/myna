// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/ciranda-dev/myna/internal/filelock"
)

// startTestEngine runs the engine without a window over a harness's data folder, with the fake platforms.
func startTestEngine(t *testing.T) (*harness, *engine, string) {
	t.Helper()
	h := newHarness(t)
	dir := h.posts.dir
	e, err := startEngine(dir, "serve", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.stop)
	// the engine moved the harness's records into sync: the harness reads and writes them there too
	h.store.use(e.devices.live())
	return h, e, dir
}

// rawConn opens the channel without the client, to send what a broken or hostile client would.
func rawConn(t *testing.T, dir string) (net.Conn, ipcInfo) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "ipc.json"))
	if err != nil {
		t.Fatal(err)
	}
	var info ipcInfo
	json.Unmarshal(b, &info)
	conn, err := net.Dial(info.Network, info.Address)
	if err != nil {
		t.Fatal(err)
	}
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	t.Cleanup(func() { conn.Close() })
	return conn, info
}

func readReply(t *testing.T, conn net.Conn) ipcReply {
	t.Helper()
	b, err := readFrame(conn)
	if err != nil {
		t.Fatal(err)
	}
	var r ipcReply
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func mustCall(t *testing.T, dir string) {
	t.Helper()
	c, err := dialIPC(dir, OriginCLI, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer c.close()
	raw, err := c.call(context.Background(), "accounts.list", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var v struct{ Accounts []Account }
	if json.Unmarshal(raw, &v); len(v.Accounts) != 4 {
		t.Fatalf("accounts %s", raw)
	}
}

func TestFramesRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	if err := writeFrame(&buf, map[string]int{"a": 1}); err != nil {
		t.Fatal(err)
	}
	if buf.Bytes()[0] != ipcVersion || binary.BigEndian.Uint32(buf.Bytes()[1:5]) != 7 {
		t.Fatalf("header % x", buf.Bytes()[:5])
	}
	b, err := readFrame(&buf)
	if err != nil || string(b) != `{"a":1}` {
		t.Fatalf("%s %v", b, err)
	}
	if _, err := readFrame(bytes.NewReader([]byte{2, 0, 0, 0, 1, '1'})); !errors.Is(err, errIPCVersion) {
		t.Fatalf("other version: %v", err)
	}
	if _, err := readFrame(bytes.NewReader([]byte{ipcVersion, 0xff, 0xff, 0xff, 0xff})); !errors.Is(err, errFrameTooLarge) {
		t.Fatalf("huge frame: %v", err)
	}
	if _, err := readFrame(bytes.NewReader([]byte{ipcVersion, 0, 0, 0, 9, '{'})); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("cut frame: %v", err)
	}
	if err := writeFrame(io.Discard, string(make([]byte, maxFrame))); !errors.Is(err, errFrameTooLarge) {
		t.Fatalf("writing a huge frame: %v", err)
	}
}

func TestChannelIsPrivate(t *testing.T) {
	_, _, dir := startTestEngine(t)
	st, err := os.Stat(filepath.Join(dir, "ipc.json"))
	if err != nil || runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Fatalf("ipc.json %v %v", st.Mode(), err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "ipc.json"))
	var info ipcInfo
	json.Unmarshal(b, &info)
	if info.Network == "unix" {
		if st, err := os.Stat(info.Address); err != nil || st.Mode().Perm() != 0o600 {
			t.Fatalf("socket %v %v", st.Mode(), err)
		}
	}
	mustCall(t, dir)
}

func TestClientDyingMidFrameLeavesTheServerServing(t *testing.T) {
	_, _, dir := startTestEngine(t)
	conn, info := rawConn(t, dir)
	writeFrame(conn, ipcHello{Token: info.Token, Origin: OriginCLI})
	if r := readReply(t, conn); r.Owner != "serve" || r.Error != nil {
		t.Fatalf("welcome %+v", r)
	}
	conn.Write([]byte{ipcVersion, 0, 0, 0, 100, '{', '"', 'i', 'd'})
	conn.Close()
	half, _ := rawConn(t, dir)
	half.Write([]byte{ipcVersion, 0, 0})
	half.Close()
	mustCall(t, dir)
}

func TestWrongTokenIsRefused(t *testing.T) {
	_, _, dir := startTestEngine(t)
	conn, _ := rawConn(t, dir)
	writeFrame(conn, ipcHello{Token: "guess", Origin: OriginCLI})
	if r := readReply(t, conn); r.Error == nil || r.Error.Code != "bad_token" {
		t.Fatalf("reply %+v", r)
	}
	if _, err := readFrame(conn); !errors.Is(err, io.EOF) {
		t.Fatalf("the connection stays open: %v", err)
	}
	writeFrame(conn, ipcRequest{ID: 1, Method: "accounts.list"})
	mustCall(t, dir)
}

func TestOversizedFrameIsRefused(t *testing.T) {
	_, _, dir := startTestEngine(t)
	conn, info := rawConn(t, dir)
	writeFrame(conn, ipcHello{Token: info.Token})
	readReply(t, conn)
	conn.Write([]byte{ipcVersion, 0x7f, 0xff, 0xff, 0xff})
	if r := readReply(t, conn); r.Error == nil || r.Error.Code != "frame_too_large" {
		t.Fatalf("reply %+v", r)
	}
	if _, err := readFrame(conn); !errors.Is(err, io.EOF) {
		t.Fatalf("the connection stays open: %v", err)
	}
	mustCall(t, dir)
}

func TestOtherVersionIsRefused(t *testing.T) {
	_, _, dir := startTestEngine(t)
	conn, info := rawConn(t, dir)
	b, _ := json.Marshal(ipcHello{Token: info.Token})
	frame := append([]byte{ipcVersion + 1, 0, 0, 0, byte(len(b))}, b...)
	conn.Write(frame)
	if r := readReply(t, conn); r.Error == nil || r.Error.Code != "version_mismatch" || exitCode(r.Error) != 1 {
		t.Fatalf("reply %+v", r)
	}
	mustCall(t, dir)
}

func TestRequestsRunSideBySideAndCancel(t *testing.T) {
	h, _, dir := startTestEngine(t)
	release := h.hold()
	defer release()
	p := h.publish(NewPost{Media: []string{h.media}, Title: "Held", Targets: []Target{{ID: "v", AccountID: "a-vid"}}})
	c, err := dialIPC(dir, OriginMCP, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer c.close()
	ctx, cancel := context.WithCancel(context.Background())
	waited := make(chan error, 1)
	go func() {
		_, err := c.call(ctx, "post.wait", map[string]any{"id": p.ID, "timeout": 60}, nil)
		waited <- err
	}()
	mustCall(t, dir)
	raw, err := c.call(context.Background(), "post.get", map[string]string{"id": p.ID}, nil)
	if err != nil || !bytes.Contains(raw, []byte(p.ID)) {
		t.Fatalf("%s %v", raw, err)
	}
	cancel()
	if err := <-waited; !errors.Is(err, context.Canceled) {
		t.Fatalf("wait: %v", err)
	}
}

func TestOneOwnerAndTheWindowTakesOver(t *testing.T) {
	h, e, dir := startTestEngine(t)
	if _, err := lockOwner(dir); !errors.Is(err, filelock.ErrLocked) {
		t.Fatalf("a second owner: %v", err)
	}
	if _, err := startEngine(dir, "serve", false); !errors.Is(err, filelock.ErrLocked) {
		t.Fatalf("a second engine: %v", err)
	}
	if showRunning(dir) {
		t.Fatal("an engine without a window showed one")
	}
	shown, leaving := 0, false
	release, err := ownForWindow(dir, h.posts, h.plats, func() bool { shown++; return !leaving })
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if !showRunning(dir) || shown != 1 {
		t.Fatalf("a second launch showed the window %d times", shown)
	}
	leaving = true
	if showRunning(dir) {
		t.Fatal("a window on its way out counts as open")
	}
	select {
	case <-e.stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("the engine did not hand over")
	}
	c, err := dialIPC(dir, OriginCLI, "test")
	if err != nil || c.owner != "window" {
		t.Fatalf("owner %v", err)
	}
	defer c.close()
	if _, err := c.call(context.Background(), "handover", nil, nil); toWire(err).Code != "invalid_state" {
		t.Fatalf("the window handed over: %v", err)
	}
}

// Two launches at once: the first holds the data folder, and answers only after the second has looked for it.
func TestSecondWindowShowsTheFirst(t *testing.T) {
	h := newHarness(t)
	dir := h.posts.dir
	lock, err := lockOwner(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if showRunning(dir) {
		t.Fatal("no window answers yet")
	}
	second := make(chan error, 1)
	go func() {
		_, err := ownForWindow(dir, h.posts, h.plats, nil)
		second <- err
	}()
	time.Sleep(500 * time.Millisecond)
	shown := make(chan struct{}, 1)
	srv, err := serveIPC(dir, "window", h.posts, h.plats, nil, func() bool { shown <- struct{}{}; return true })
	if err != nil {
		t.Fatal(err)
	}
	defer srv.close()
	select {
	case err := <-second:
		if !errors.Is(err, errShown) || len(shown) != 1 {
			t.Fatalf("the second window: %v, shown %d times", err, len(shown))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the second window still waits")
	}
}

func TestCommandRunsTheEngineWhenMynaIsClosed(t *testing.T) {
	h := newHarness(t)
	dir := h.posts.dir
	var out, errOut bytes.Buffer
	if code := runCLI(dir, []string{"accounts", "list", "--json"}, nil, &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s %s", code, out.String(), errOut.String())
	}
	var v struct{ Accounts []Account }
	if json.Unmarshal(out.Bytes(), &v); len(v.Accounts) != 4 {
		t.Fatalf("accounts %s", out.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "ipc.json")); !os.IsNotExist(err) {
		t.Fatalf("ipc.json left behind: %v", err)
	}
	f, err := lockOwner(dir)
	if err != nil {
		t.Fatalf("the data folder is still held: %v", err)
	}
	f.Close()
}
