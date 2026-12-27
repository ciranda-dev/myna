// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/ciranda-dev/myna/internal/filelock"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// The CLI and the MCP server talk to the Myna that owns the data folder through a local channel: a Unix socket
// (0600, in the data folder) or, on Windows, a loopback port. Each frame is a version byte, a 4-byte big-endian
// length and JSON. The first frame of a connection carries the token from ipc.json (0600).
const (
	ipcVersion = 1
	maxFrame   = 16 << 20
)

var (
	errFrameTooLarge = codeErr("frame_too_large", "a message is larger than 16 MiB. Ask for fewer posts with a limit.")
	errIPCVersion    = codeErr("version_mismatch", "this myna command and the running Myna are different versions. Use the myna inside the app, or update both.")
	errDisconnected  = codeErr("disconnected", "the connection to Myna closed: its window opened and took over, or it quit. Run the command again.")
	errNotRunning    = errors.New("myna: Myna is not running")
	errShown         = errors.New("myna: another window of Myna is open")
)

func writeFrame(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(b) > maxFrame {
		return errFrameTooLarge
	}
	frame := make([]byte, 5+len(b))
	frame[0] = ipcVersion
	binary.BigEndian.PutUint32(frame[1:5], uint32(len(b)))
	copy(frame[5:], b)
	_, err = w.Write(frame)
	return err
}

func readFrame(r io.Reader) ([]byte, error) {
	var head [5]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return nil, err
	}
	if head[0] != ipcVersion {
		return nil, errIPCVersion
	}
	n := binary.BigEndian.Uint32(head[1:])
	if n > maxFrame {
		return nil, errFrameTooLarge
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return nil, err
	}
	return b, nil
}

type ipcInfo struct {
	Network string `json:"network"`
	Address string `json:"address"`
	Token   string `json:"token"`
}

type ipcHello struct {
	Token  string `json:"token"`
	Origin string `json:"origin"`
	Name   string `json:"name"`
	PID    int    `json:"pid"`
}

type ipcRequest struct {
	ID     int64           `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

// ipcReply answers the hello (ID 0, with Owner) and each request: progress frames first, then a result or an error.
type ipcReply struct {
	ID       int64           `json:"id,omitempty"`
	Owner    string          `json:"owner,omitempty"`
	Result   json.RawMessage `json:"result,omitempty"`
	Progress json.RawMessage `json:"progress,omitempty"`
	Error    *wireError      `json:"error,omitempty"`
}

// socketPath keeps the socket in the data folder unless the path is too long for a Unix socket (about 104 bytes).
func socketPath(dir string) string {
	p := filepath.Join(dir, "myna.sock")
	if len(p) <= 100 {
		return p
	}
	sum := sha256.Sum256([]byte(dir))
	return filepath.Join(os.TempDir(), "myna-"+hex.EncodeToString(sum[:8])+".sock")
}

// AgentInfo is one CLI or MCP connection, for myna agents.
type AgentInfo struct {
	Origin   string    `json:"origin"`
	Name     string    `json:"name"`
	PID      int       `json:"pid"`
	Since    time.Time `json:"since"`
	LastSeen time.Time `json:"lastSeen"`
	Calls    int       `json:"calls"`
	You      bool      `json:"you"`
}

type Activity struct {
	At     time.Time `json:"at"`
	Origin string    `json:"origin"`
	Name   string    `json:"name"`
	Method string    `json:"method"`
	Result string    `json:"result"`
}

type ipcServer struct {
	ln        net.Listener
	token     string
	owner     string
	dir       string
	posts     *PostService
	platforms *PlatformService
	// handover stops an engine that runs without a window when the window opens; the window has none.
	handover func()
	// show brings the window to the front, or says that it is on its way out; only the window has it.
	show     func() bool
	ctx      context.Context
	cancel   context.CancelFunc
	wg       sync.WaitGroup
	mu       sync.Mutex
	conns    map[*ipcConn]struct{}
	activity []Activity
}

type ipcConn struct {
	net.Conn
	agent   *AgentService
	wmu     sync.Mutex
	info    AgentInfo
	mu      sync.Mutex
	pending map[int64]context.CancelFunc
}

func (c *ipcConn) send(r ipcReply) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if err := writeFrame(c.Conn, r); errors.Is(err, errFrameTooLarge) {
		writeFrame(c.Conn, ipcReply{ID: r.ID, Error: toWire(err)})
	}
}

func serveIPC(dir, owner string, posts *PostService, platforms *PlatformService, handover func(), show func() bool) (*ipcServer, error) {
	info := ipcInfo{Network: "unix", Address: socketPath(dir), Token: rand.Text()}
	if runtime.GOOS == "windows" {
		info.Network, info.Address = "tcp", "127.0.0.1:0"
	} else {
		os.Remove(info.Address)
	}
	ln, err := net.Listen(info.Network, info.Address)
	if err != nil {
		return nil, err
	}
	if info.Network == "unix" {
		if err := os.Chmod(info.Address, 0o600); err != nil {
			ln.Close()
			return nil, err
		}
	}
	info.Address = ln.Addr().String()
	b, _ := json.Marshal(info)
	if err := writeFile(filepath.Join(dir, "ipc.json"), b); err != nil {
		ln.Close()
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &ipcServer{ln: ln, token: info.Token, owner: owner, dir: dir, posts: posts, platforms: platforms,
		handover: handover, show: show, ctx: ctx, cancel: cancel, conns: map[*ipcConn]struct{}{}}
	s.wg.Go(s.accept)
	return s, nil
}

func (s *ipcServer) close() {
	s.cancel()
	s.ln.Close()
	s.mu.Lock()
	for c := range s.conns {
		c.Close()
	}
	s.mu.Unlock()
	s.wg.Wait()
	os.Remove(filepath.Join(s.dir, "ipc.json"))
}

func (s *ipcServer) accept() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.wg.Go(func() { s.serve(conn) })
	}
}

// drain ends the sending side and reads what the peer still sends before the close: closing with unread input resets
// the connection on Windows, and the reset can reach the peer before the reply it should read.
func drain(conn net.Conn) {
	if c, ok := conn.(interface{ CloseWrite() error }); ok {
		c.CloseWrite()
	}
	conn.SetReadDeadline(time.Now().Add(time.Second))
	io.Copy(io.Discard, io.LimitReader(conn, maxFrame+5))
}

func (s *ipcServer) serve(conn net.Conn) {
	defer conn.Close()
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	b, err := readFrame(conn)
	if err != nil {
		if errors.Is(err, errIPCVersion) || errors.Is(err, errFrameTooLarge) {
			writeFrame(conn, ipcReply{Error: toWire(err)})
			drain(conn)
		}
		return
	}
	var h ipcHello
	if json.Unmarshal(b, &h) != nil || subtle.ConstantTimeCompare([]byte(h.Token), []byte(s.token)) != 1 || cutOff(h.PID) {
		writeFrame(conn, ipcReply{Error: toWire(codeErr("bad_token", "the token does not match: Myna restarted. Run the command again."))})
		return
	}
	conn.SetReadDeadline(time.Time{})
	origin := OriginCLI
	if h.Origin == OriginMCP {
		origin = OriginMCP
	}
	now := time.Now().UTC()
	c := &ipcConn{Conn: conn, agent: newAgentService(s.posts, s.platforms, origin), pending: map[int64]context.CancelFunc{},
		info: AgentInfo{Origin: origin, Name: h.Name, PID: h.PID, Since: now, LastSeen: now}}
	s.mu.Lock()
	s.conns[c] = struct{}{}
	s.mu.Unlock()
	ctx, cancel := context.WithCancel(s.ctx)
	var work sync.WaitGroup
	defer func() {
		cancel()
		work.Wait()
		s.mu.Lock()
		delete(s.conns, c)
		s.mu.Unlock()
	}()
	c.send(ipcReply{Owner: s.owner})
	for {
		b, err := readFrame(conn)
		if err != nil {
			if errors.Is(err, errIPCVersion) || errors.Is(err, errFrameTooLarge) {
				c.send(ipcReply{Error: toWire(err)})
				drain(conn)
			}
			return
		}
		var req ipcRequest
		if err := json.Unmarshal(b, &req); err != nil || req.ID == 0 {
			c.send(ipcReply{ID: req.ID, Error: toWire(codeErr("bad_request", "a request needs an id and a method"))})
			continue
		}
		if req.Method == "cancel" {
			c.mu.Lock()
			if stop := c.pending[req.ID]; stop != nil {
				stop()
			}
			c.mu.Unlock()
			continue
		}
		rctx, stop := context.WithCancel(ctx)
		c.mu.Lock()
		c.pending[req.ID] = stop
		c.mu.Unlock()
		work.Go(func() {
			defer func() {
				stop()
				c.mu.Lock()
				delete(c.pending, req.ID)
				c.mu.Unlock()
			}()
			s.handle(rctx, c, req)
		})
	}
}

func (s *ipcServer) handle(ctx context.Context, c *ipcConn, req ipcRequest) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("myna: %s: %v\n%s", req.Method, r, debug.Stack())
			err := codeErr("failed", "Myna hit an internal error. Try again")
			s.record(c, req.Method, err)
			c.send(ipcReply{ID: req.ID, Error: toWire(err)})
		}
	}()
	progress := func(v any) {
		if b, err := json.Marshal(v); err == nil {
			c.send(ipcReply{ID: req.ID, Progress: b})
		}
	}
	var v any
	var err error
	switch req.Method {
	case "agents.list":
		v, err = s.agents(c)
	case "update.check", "update.install":
		u := windowUpdates.Load()
		if u == nil || s.owner != "window" {
			err = codeErr("not_running", "Myna's window is not open, so it cannot update itself now")
			break
		}
		// the window's download goes on when the command stops waiting
		if req.Method == "update.check" {
			v = u.check(context.WithoutCancel(ctx))
		} else {
			v = u.installAndRestart(context.WithoutCancel(ctx))
		}
	case "handover":
		if s.handover == nil {
			err = codeErr("invalid_state", "Myna's window does not hand over the data folder")
			break
		}
		v = struct{}{}
		defer s.handover()
	case "window.show":
		if s.show == nil || !s.show() {
			err = codeErr("not_running", "Myna's window is not open")
			break
		}
		v = struct{}{}
	default:
		v, err = c.agent.call(ctx, req.Method, req.Params, progress)
	}
	s.record(c, req.Method, err)
	if err != nil {
		c.send(ipcReply{ID: req.ID, Error: toWire(err)})
		return
	}
	b, err := json.Marshal(v)
	if err != nil {
		c.send(ipcReply{ID: req.ID, Error: toWire(err)})
		return
	}
	c.send(ipcReply{ID: req.ID, Result: b})
}

func (s *ipcServer) record(c *ipcConn, method string, err error) {
	now := time.Now().UTC()
	result := "ok"
	if err != nil {
		result = toWire(err).Code
	}
	c.mu.Lock()
	c.info.LastSeen = now
	c.info.Calls++
	info := c.info
	c.mu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.activity = append(s.activity, Activity{At: now, Origin: info.Origin, Name: info.Name, Method: method, Result: result})
	if len(s.activity) > 100 {
		s.activity = s.activity[len(s.activity)-100:]
	}
}

type agentsView struct {
	Owner      string      `json:"owner"`
	MayApprove bool        `json:"mayApprove"`
	Agents     []AgentInfo `json:"agents"`
	Activity   []Activity  `json:"activity"`
}

func (s *ipcServer) agents(me *ipcConn) (agentsView, error) {
	may, err := s.posts.agentsMayApprove()
	out := agentsView{Owner: s.owner, MayApprove: may, Agents: []AgentInfo{}}
	s.mu.Lock()
	conns := make([]*ipcConn, 0, len(s.conns))
	for c := range s.conns {
		conns = append(conns, c)
	}
	out.Activity = append([]Activity{}, s.activity...)
	s.mu.Unlock()
	for _, c := range conns {
		c.mu.Lock()
		info := c.info
		c.mu.Unlock()
		info.You = c == me
		out.Agents = append(out.Agents, info)
	}
	slices.SortFunc(out.Agents, func(a, b AgentInfo) int { return a.Since.Compare(b.Since) })
	return out, err
}

type ipcClient struct {
	conn  net.Conn
	owner string
	wmu   sync.Mutex
	mu    sync.Mutex
	next  int64
	calls map[int64]chan ipcReply
	done  chan struct{}
}

func dialIPC(dir, origin, name string) (*ipcClient, error) {
	b, err := os.ReadFile(filepath.Join(dir, "ipc.json"))
	if err != nil {
		return nil, errNotRunning
	}
	var info ipcInfo
	if json.Unmarshal(b, &info) != nil {
		return nil, errNotRunning
	}
	conn, err := net.DialTimeout(info.Network, info.Address, 2*time.Second)
	if err != nil {
		return nil, errNotRunning
	}
	if err := writeFrame(conn, ipcHello{Token: info.Token, Origin: origin, Name: name, PID: agentPID()}); err != nil {
		conn.Close()
		return nil, errNotRunning
	}
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	b, err = readFrame(conn)
	var r ipcReply
	if err == nil {
		err = json.Unmarshal(b, &r)
	}
	switch {
	case errors.Is(err, errIPCVersion):
	case err != nil:
		err = errNotRunning
	case r.Error != nil:
		err = r.Error
	}
	if err != nil {
		conn.Close()
		return nil, err
	}
	conn.SetReadDeadline(time.Time{})
	c := &ipcClient{conn: conn, owner: r.Owner, calls: map[int64]chan ipcReply{}, done: make(chan struct{})}
	go c.read()
	return c, nil
}

func (c *ipcClient) read() {
	defer close(c.done)
	for {
		b, err := readFrame(c.conn)
		if err != nil {
			return
		}
		var r ipcReply
		if json.Unmarshal(b, &r) != nil {
			continue
		}
		c.mu.Lock()
		ch := c.calls[r.ID]
		c.mu.Unlock()
		// the last slot is kept for the answer, so a slow reader loses progress, never the result
		if ch != nil && (r.Progress == nil || len(ch) < cap(ch)-1) {
			select {
			case ch <- r:
			default:
			}
		}
	}
}

func (c *ipcClient) close() { c.conn.Close() }

// call sends one request and waits for its answer. progress, when set, gets the progress frames.
func (c *ipcClient) call(ctx context.Context, method string, params any, progress func(json.RawMessage)) (json.RawMessage, error) {
	p, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	ch := make(chan ipcReply, 16)
	c.mu.Lock()
	c.next++
	id := c.next
	c.calls[id] = ch
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.calls, id)
		c.mu.Unlock()
	}()
	c.wmu.Lock()
	err = writeFrame(c.conn, ipcRequest{ID: id, Method: method, Params: p})
	c.wmu.Unlock()
	if errors.Is(err, errFrameTooLarge) {
		return nil, err
	}
	if err != nil {
		return nil, errDisconnected
	}
	for {
		select {
		case r := <-ch:
			switch {
			case r.Progress != nil:
				if progress != nil {
					progress(r.Progress)
				}
			case r.Error != nil:
				return nil, r.Error
			default:
				return r.Result, nil
			}
		case <-c.done:
			return nil, errDisconnected
		case <-ctx.Done():
			c.wmu.Lock()
			writeFrame(c.conn, ipcRequest{ID: id, Method: "cancel"})
			c.wmu.Unlock()
			return nil, ctx.Err()
		}
	}
}

// lockOwner makes this process the one owner of the data folder until the file is closed.
func lockOwner(dir string) (*os.File, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "owner.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := filelock.Lock(f); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// engine is Myna without a window: the same services and the same channel, for myna serve and for commands run
// while the app is closed.
type engine struct {
	posts   *PostService
	devices *DeviceService
	server  *ipcServer
	lock    *os.File
	cancel  context.CancelFunc
	stopped chan struct{}
	once    sync.Once
}

// startEngine runs the engine without a window. watchAccounts checks the logins as the app does; a short command
// skips it, so it never stops a token refresh halfway.
func startEngine(dir, owner string, watchAccounts bool) (*engine, error) {
	if err := secureData(dir); err != nil {
		return nil, err
	}
	lock, err := lockOwner(dir)
	if err != nil {
		return nil, err
	}
	store := &Store{dir: filepath.Join(dir, "store")}
	accounts := &AccountService{dir: dir, store: store}
	err = migrate(dir, store)
	if me, cerr := accounts.Current(); err == nil && (cerr != nil || me == nil) {
		err = codeErr("no_account", "this computer has no Myna account yet. Open Myna and create one first.")
	}
	if err != nil {
		lock.Close()
		return nil, err
	}
	platforms := newPlatformService(store, accounts)
	posts := newPostService(store, dir, accounts, platforms)
	nc, err := netFromEnv(os.Getenv)
	if err != nil {
		lock.Close()
		return nil, err
	}
	devices := newDeviceService(dir, store, accounts, platforms, posts, nc)
	if err := devices.open(); err != nil {
		lock.Close()
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	if watchAccounts {
		platforms.ServiceStartup(ctx, application.ServiceOptions{})
	}
	posts.ServiceStartup(ctx, application.ServiceOptions{})
	e := &engine{posts: posts, devices: devices, lock: lock, cancel: cancel, stopped: make(chan struct{})}
	e.server, err = serveIPC(dir, owner, posts, platforms, func() { go e.stop() }, nil)
	if err != nil {
		posts.ServiceShutdown()
		devices.close()
		cancel()
		lock.Close()
		return nil, err
	}
	return e, nil
}

func (e *engine) stop() {
	e.once.Do(func() {
		e.server.close()
		e.posts.ServiceShutdown()
		e.cancel()
		e.devices.close()
		e.lock.Close()
		close(e.stopped)
	})
}

// connect reaches the Myna that owns the data folder, or starts the engine here, without a window, when none
// does. The engine is returned so the caller stops it when done.
func connect(dir, origin, name string, watchAccounts bool) (*ipcClient, *engine, error) {
	deadline := time.Now().Add(10 * time.Second)
	for {
		c, err := dialIPC(dir, origin, name)
		if !errors.Is(err, errNotRunning) {
			return c, nil, err
		}
		e, err := startEngine(dir, "headless", watchAccounts)
		if err == nil {
			c, err := dialIPC(dir, origin, name)
			if err != nil {
				e.stop()
				return nil, nil, err
			}
			return c, e, nil
		}
		if !errors.Is(err, filelock.ErrLocked) {
			return nil, nil, err
		}
		if time.Now().After(deadline) {
			return nil, nil, codeErr("app_busy", "another Myna holds the data folder and does not answer")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// showRunning brings the window of a Myna which is already open to the front, and says whether there was one.
func showRunning(dir string) bool {
	c, err := dialIPC(dir, OriginCLI, "window")
	if err != nil {
		return false
	}
	defer c.close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = c.call(ctx, "window.show", nil, nil)
	return err == nil
}

// ownForWindow makes the window the owner of the data folder: an engine running without a window (a command or
// myna serve) hands over first. Then the window serves the CLI and the MCP server until the returned func. When
// another window got there first, as with two launches at once, it shows that one and returns errShown.
func ownForWindow(dir string, posts *PostService, platforms *PlatformService, show func() bool) (func(), error) {
	lock, err := lockOwner(dir)
	if errors.Is(err, filelock.ErrLocked) {
		if c, err := dialIPC(dir, OriginCLI, "window"); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			c.call(ctx, "handover", nil, nil)
			cancel()
			c.close()
		}
		for range 100 {
			if showRunning(dir) {
				return nil, errShown
			}
			time.Sleep(200 * time.Millisecond)
			if lock, err = lockOwner(dir); !errors.Is(err, filelock.ErrLocked) {
				break
			}
		}
	}
	if err != nil {
		return nil, err
	}
	srv, err := serveIPC(dir, "window", posts, platforms, nil, show)
	if err != nil {
		lock.Close()
		return nil, err
	}
	windowIPC.Store(srv)
	return func() {
		windowIPC.CompareAndSwap(srv, nil)
		srv.close()
		lock.Close()
	}, nil
}
