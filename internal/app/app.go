// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"context"
	"log"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	arsync "github.com/ciranda-dev/myna/internal/sync"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

// Stage is a step of the startup the opening scene shows, sent when it really starts and when it is done.
type Stage struct {
	Stage string `json:"stage"`
	Text  string `json:"text"`
	Done  bool   `json:"done"`
}

// QuitStep is a step of the shutdown the closing scene shows. The one with Done is the last: the app then exits.
type QuitStep struct {
	Step string `json:"step"`
	Text string `json:"text"`
	Done bool   `json:"done"`
}

// appVersion is written for each release (packaging/release.sh checks it); -ldflags "-X github.com/ciranda-dev/myna/internal/app.appVersion=1.2.3" overrides it.
var appVersion = "0.1.0"

// Info is what About and Settings show about this copy of Myna.
type Info struct {
	Version    string   `json:"version"`
	OS         string   `json:"os"`
	Arch       string   `json:"arch"`
	DataFolder string   `json:"dataFolder"`
	Network    string   `json:"network"`
	Nodes      []string `json:"nodes"`
	Sync       bool     `json:"sync"`
}

type QuitQuestion struct {
	Pending int    `json:"pending"`
	Uploads int    `json:"uploads"`
	Text    string `json:"text"`
}

func init() {
	application.RegisterEvent[Stage]("startup")
	application.RegisterEvent[QuitStep]("quit")
	application.RegisterEvent[QuitQuestion]("quit:confirm")
}

// AppService is Myna starting and closing: the stages of the opening scene, the question before quitting with work
// pending, and a shutdown that never takes more than limit.
type AppService struct {
	posts     *PostService
	platforms *PlatformService
	devices   *DeviceService
	// release gives up the data folder: the local channel and the owner lock.
	release func()
	emit    func(name string, data any)
	// visible says whether a window shows; ask puts the question in a native dialog when none does.
	visible func() bool
	ask     func(text string, quit func())
	exit    func()
	limit   time.Duration
	// dir keeps the window's last theme; paint sets the native background seen before the page draws.
	dir   string
	paint func(application.RGBA)
	// notes are the system notifications: they fail to start outside an app bundle, which must not stop Myna.
	notes   *notifications.NotificationService
	notesOn atomic.Bool
	// restarting is a restart into an update, which waits for no question: it only starts when nothing is under way.
	restarting atomic.Bool

	mu      sync.Mutex
	stages  []Stage
	closing bool
	done    bool
}

func newAppService(posts *PostService, platforms *PlatformService, devices *DeviceService) *AppService {
	return &AppService{posts: posts, platforms: platforms, devices: devices, emit: emitEvent, limit: 10 * time.Second}
}

// Startup returns the stages so far, for a window that loads after some of them; the next ones come as "startup".
func (s *AppService) Startup() []Stage {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Stage{}, s.stages...)
}

func (s *AppService) stage(id, text string, done bool) {
	st := Stage{Stage: id, Text: text, Done: done}
	s.mu.Lock()
	s.stages = append(s.stages, st)
	s.mu.Unlock()
	s.emit("startup", st)
}

// opening runs the first stage: the account, its keychain items and the sync state.
func (s *AppService) opening(open func() error) error {
	s.stage("account", "Opening your account", false)
	err := open()
	s.stage("account", "Opening your account", true)
	return err
}

// ServiceStartup checks the logins and joins the sync network, then says Ready. Both go on in the background past
// wait; the scene only waits that long.
func (s *AppService) ServiceStartup(ctx context.Context, opts application.ServiceOptions) error {
	if s.notes != nil {
		if err := s.notes.ServiceStartup(ctx, opts); err != nil {
			log.Printf("myna: system notifications are off: %v", err)
		} else {
			s.notesOn.Store(true)
		}
	}
	go s.connections(ctx, 10*time.Second)
	return nil
}

func (s *AppService) ServiceShutdown() error {
	if s.notesOn.Load() {
		s.notes.ServiceShutdown()
	}
	return nil
}

// SetWords takes the window's language for the tray, notifications and the quit question.
func (s *AppService) SetWords(words map[string]string) {
	setWords(words)
	s.emit("words", nil)
}

// Info says which Myna this is, where it keeps its data and which network it syncs on.
func (s *AppService) Info() Info {
	i := Info{Version: appVersion, OS: runtime.GOOS, Arch: runtime.GOARCH, Network: "public", Nodes: []string{}}
	if s.devices != nil {
		i.DataFolder, i.Sync = s.devices.dir, s.devices.live() != nil
		switch {
		case s.devices.net.local:
			i.Network = "local"
		case len(s.devices.net.bootstrap) > 0:
			i.Network, i.Nodes = "own", s.devices.net.bootstrap
		}
	}
	return i
}

func (s *AppService) connections(ctx context.Context, wait time.Duration) {
	defer report("starting")
	s.stage("connections", "Checking your connections", false)
	until := time.Now().Add(wait)
	select {
	case <-s.platforms.checked:
	case <-time.After(wait):
	case <-ctx.Done():
		return
	}
	for s.devices != nil && s.devices.Status().Network == arsync.NetConnecting && time.Now().Before(until) {
		select {
		case <-ctx.Done():
			return
		case <-time.After(100 * time.Millisecond):
		}
	}
	s.stage("connections", "Checking your connections", true)
	s.stage("ready", "Ready", true)
}

// Quit closes Myna. With work that needs it open the window gets "quit:confirm" first (a native dialog when no
// window shows), unless force: the window calls Quit(true) for Quit anyway.
func (s *AppService) Quit(force bool) {
	s.mu.Lock()
	closing := s.closing
	s.mu.Unlock()
	if closing {
		return
	}
	if pending := s.posts.PendingWork(); pending > 0 && !force {
		q := QuitQuestion{Pending: pending, Uploads: s.posts.uploading()}
		q.Text = strconv.Itoa(pending) + " posts are scheduled and need Myna open. Quit anyway?"
		if pending == 1 {
			q.Text = "1 post is scheduled and needs Myna open. Quit anyway?"
		}
		switch {
		case s.visible != nil && s.visible():
			s.emit("quit:confirm", q)
			return
		case s.ask != nil:
			s.ask(q.Text, func() { s.Quit(true) })
			return
		}
	}
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		return
	}
	s.closing = true
	s.mu.Unlock()
	go func() {
		defer report("closing")
		s.shutdown()
		s.mu.Lock()
		s.done = true
		s.mu.Unlock()
		if s.exit != nil {
			s.exit()
		}
	}()
}

// shouldQuit answers Wails before it quits (Cmd+Q, the app menu, the Dock): Myna runs its own shutdown first and
// lets Wails go on once it is done.
func (s *AppService) shouldQuit() bool {
	if s.finished() {
		return true
	}
	go s.Quit(s.restarting.Load())
	return false
}

func (s *AppService) leaving() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closing
}

func (s *AppService) finished() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.done
}

// shutdown stops the engine (uploads pause at the next chunk and resume next time), sends the last changes to the
// other devices, closes the sync and gives up the data folder, in at most limit. It says each step, and at the end
// what is left for next time.
func (s *AppService) shutdown() []QuitStep {
	start := time.Now()
	ctx, cancel := context.WithDeadline(context.Background(), start.Add(s.limit))
	defer cancel()
	// the uploads get 70% of the time and the last changes until 85%, so closing the sync still has its turn
	pausing, stopPausing := context.WithDeadline(ctx, start.Add(s.limit*7/10))
	defer stopPausing()
	sending, stopSending := context.WithDeadline(ctx, start.Add(s.limit*85/100))
	defer stopSending()
	var mu sync.Mutex
	var steps []QuitStep
	say := func(step, text string, done bool) {
		q := QuitStep{Step: step, Text: text, Done: done}
		mu.Lock()
		steps = append(steps, q)
		mu.Unlock()
		s.emit("quit", q)
	}
	var left []string
	say("saving", "Saving your posts", false)
	uploads := s.posts.uploading()
	if uploads > 0 {
		say("pausing", "Pausing "+plural(uploads, "upload")+" for next time", false)
	}
	paused := make(chan bool, 1)
	go func() {
		defer report("pausing uploads")
		paused <- s.posts.halt(pausing)
	}()
	still := time.NewTimer(s.limit * 6 / 10)
	defer still.Stop()
	select {
	case ok := <-paused:
		if !ok {
			left = append(left, plural(max(s.posts.uploading(), 1), "upload"))
		}
	case <-still.C:
		n := max(s.posts.uploading(), 1)
		rest := strconv.Itoa(int((s.limit - s.limit*6/10).Round(time.Second).Seconds()))
		say("still", "Still pausing "+plural(n, "upload")+". Myna closes in "+rest+" s and finishes it next time.", false)
		if ok := <-paused; !ok {
			left = append(left, plural(n, "upload"))
		}
	}
	if s.devices != nil && s.devices.Status().Devices > 1 {
		say("sending", "Sending your last changes to your other devices", false)
		if n := s.devices.flush(sending); n > 0 {
			left = append(left, "sends "+plural(n, "change")+" to your other devices")
		}
	}
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		defer report("closing the data folder")
		if s.devices != nil {
			s.devices.close()
		}
		if s.release != nil {
			s.release()
		}
	}()
	select {
	case <-closed:
	case <-ctx.Done():
	}
	if len(left) == 0 {
		say("done", "Everything is saved.", true)
	} else {
		for i, l := range left {
			if !strings.HasPrefix(l, "sends ") {
				left[i] = "finishes " + l
			}
		}
		say("left", "Myna closes now and "+joinAnd(left)+" next time.", true)
	}
	mu.Lock()
	defer mu.Unlock()
	return steps
}
