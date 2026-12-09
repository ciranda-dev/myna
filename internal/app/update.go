// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/updater"
	"github.com/wailsapp/wails/v3/pkg/updater/providers/endpoint"
)

// updatePublicKey checks the signature of every update: packaging/release.sh signs the release files with its
// private half (wails3 updater manifest), which never enters a repository.
//
//go:embed update.pub
var updatePublicKey []byte

// updateManifest is the signed manifest of the latest GitHub release; MYNA_UPDATE_URL points elsewhere for tests.
const updateManifest = "https://github.com/ciranda-dev/myna/releases/latest/download/manifest.json"

const (
	updateEvery     = 24 * time.Hour
	updateFirstWait = time.Minute
	// restartSoon keeps a restart away from a send Myna makes itself in the next minutes.
	restartSoon = 10 * time.Minute
	// updateTimeout bounds one check and its download.
	updateTimeout = 30 * time.Minute
)

func init() {
	application.RegisterEvent[UpdateStatus]("update")
}

// windowUpdates is the window's UpdateService, for myna update.
var windowUpdates atomic.Pointer[UpdateService]

// Install is how this copy of Myna was installed, and whether it may replace itself.
type Install struct {
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	SelfUpdate bool   `json:"selfUpdate"`
	Command    string `json:"command"`
	Note       string `json:"note"`
}

// UpdateStatus is what Settings > About and myna update show.
type UpdateStatus struct {
	Current   string     `json:"current"`
	Latest    string     `json:"latest"`
	State     string     `json:"state"`
	Progress  float64    `json:"progress"`
	Text      string     `json:"text"`
	Error     string     `json:"error"`
	CheckedAt *time.Time `json:"checkedAt"`
	Install   Install    `json:"install"`
}

// installOf reads how exe was installed. Everything it looks at comes in as arguments, so each case is testable.
func installOf(goos, exe string, getenv func(string) string, exists, writable func(string) bool, packaged bool) Install {
	under := func(path, dir string) bool {
		return dir != "" && strings.HasPrefix(path, strings.TrimSuffix(dir, "/")+"/")
	}
	source := Install{Kind: "source", Name: "Built from source", Note: "This copy was not installed from a Myna release, so it does not update itself."}
	switch goos {
	case "darwin":
		i := strings.Index(exe, ".app/Contents/MacOS/")
		if i < 0 {
			return source
		}
		bundle := exe[:i+len(".app")]
		readonly := Install{Kind: "readonly", Name: "Read-only copy"}
		switch {
		case under(bundle, "/Volumes"):
			readonly.Note = "Myna is running from its disk image. Drag it to Applications and open it from there to get updates."
			return readonly
		case strings.Contains(bundle, "/AppTranslocation/"):
			readonly.Note = "macOS runs this copy from a read-only place. Move Myna to Applications and open it from there to get updates."
			return readonly
		case !writable(filepath.Dir(bundle)) && filepath.Dir(bundle) == "/Applications":
			readonly.Note = "Only an administrator of this Mac can change Applications, so Myna cannot update itself. Ask one to open Myna and update it, or install it with Homebrew."
			return readonly
		case !writable(filepath.Dir(bundle)):
			readonly.Note = "Myna cannot write to " + filepath.Dir(bundle) + ", so it cannot update itself. Move it to Applications to get updates."
			return readonly
		case exists("/opt/homebrew/Caskroom/myna") || exists("/usr/local/Caskroom/myna"):
			return Install{Kind: "homebrew", Name: "Homebrew", SelfUpdate: true}
		}
		return Install{Kind: "app", Name: "Downloaded app", SelfUpdate: true}
	case "windows":
		if packaged {
			return Install{Kind: "msix", Name: "MSIX package", Note: "Windows does not let an MSIX package replace itself. Get the new .msixbundle from myna.ciranda.dev/download and open it to update."}
		}
		dir := filepath.Dir(exe)
		if !exists(filepath.Join(dir, "uninstall.exe")) {
			if writable(dir) {
				return Install{Kind: "portable", Name: "Portable copy", SelfUpdate: true}
			}
			return Install{Kind: "portable", Name: "Portable copy", Note: "Myna cannot write to " + dir + ", so it cannot update itself. Keep it in a folder of yours, or use the installer."}
		}
		if writable(dir) {
			return Install{Kind: "installer", Name: "Installer", SelfUpdate: true}
		}
		return Install{Kind: "installer", Name: "Installer, for every user", Command: "winget upgrade Ciranda.Myna",
			Note: "Myna is installed for every user of this computer, so only an administrator can update it."}
	case "linux":
		snap := getenv("SNAP")
		switch {
		case under(exe, snap):
			return Install{Kind: "snap", Name: "Snap", Command: "sudo snap refresh " + cmp.Or(getenv("SNAP_INSTANCE_NAME"), getenv("SNAP_NAME"), "myna-app"),
				Note: "Snap updates Myna by itself."}
		case getenv("FLATPAK_ID") != "" || exists("/.flatpak-info"):
			return Install{Kind: "flatpak", Name: "Flatpak", Command: "flatpak update " + cmp.Or(getenv("FLATPAK_ID"), "dev.ciranda.myna")}
		case getenv("APPIMAGE") != "" && under(exe, getenv("APPDIR")):
			dir := filepath.Dir(getenv("APPIMAGE"))
			if writable(dir) {
				return Install{Kind: "appimage", Name: "AppImage", SelfUpdate: true}
			}
			return Install{Kind: "appimage", Name: "AppImage", Note: "Myna cannot write to " + dir + ", so its AppImage cannot update itself. Keep it in a folder of yours, such as ~/Applications."}
		case under(exe, "/usr") && !under(exe, "/usr/local"):
			if exists("/var/lib/dpkg/info/myna.list") {
				return Install{Kind: "apt", Name: "apt (.deb)", Command: "sudo apt update && sudo apt install --only-upgrade myna"}
			}
			return Install{Kind: "dnf", Name: "dnf (.rpm)", Command: "sudo dnf upgrade --refresh myna"}
		}
	}
	return source
}

// thisInstall is installOf for the running copy.
func thisInstall() Install {
	if !releaseBuild {
		return Install{Kind: "source", Name: "Development build", Note: "A development build does not update itself."}
	}
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		return Install{Kind: "source", Name: "Unknown", Note: "Myna could not find its own file, so it does not update itself."}
	}
	exists := func(p string) bool {
		_, err := os.Stat(p)
		return err == nil
	}
	return installOf(runtime.GOOS, exe, os.Getenv, exists, canWrite, packaged())
}

// canWrite tries what the updater does first: a folder beside the app.
func canWrite(dir string) bool {
	d, err := os.MkdirTemp(dir, ".myna-write-*")
	if err != nil {
		return false
	}
	os.Remove(d)
	return true
}

// UpdateService keeps Myna up to date with Wails' updater: a check a day and on demand, the download verified
// against updatePublicKey, and a restart only when no upload or send is under way.
type UpdateService struct {
	u       *updater.Updater
	install Install
	// wait says why a restart must wait now, or "" when it may go.
	wait func(time.Time) string
	// quitting lets the quit of a restart skip the question about scheduled posts.
	quitting func(bool)
	notify   func(title, body string)
	emit     func(name string, data any)
	every    time.Duration
	// fetch downloads a new version once found: off for a command run while Myna is closed.
	fetch bool
	// restart is the updater's Restart; poll is how often a waiting restart looks again.
	restart func(context.Context) error
	poll    time.Duration

	run    sync.Mutex
	mu     sync.Mutex
	status UpdateStatus
}

func newUpdateService(install Install) *UpdateService {
	s := &UpdateService{install: install, emit: emitEvent, every: updateEvery, fetch: true, poll: 10 * time.Second,
		wait: func(time.Time) string { return "" }, quitting: func(bool) {}, notify: func(string, string) {}}
	s.status = UpdateStatus{Current: appVersion, State: "idle", Install: install, Text: s.idleText()}
	return s
}

// updateURL is where the manifest of the latest release is.
func updateURL() string {
	return cmp.Or(os.Getenv("MYNA_UPDATE_URL"), updateManifest)
}

// init configures u, which no other code may Init. on subscribes to the updater's events.
func (s *UpdateService) init(u *updater.Updater, on func(name string, cb func(any)), url string) error {
	// the provider's default client gives a request 30 s in all, too little to download the app
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ResponseHeaderTimeout = 30 * time.Second
	ep, err := endpoint.New(endpoint.Config{URL: url, HTTPClient: &http.Client{Transport: tr}})
	if err == nil {
		err = u.Init(updater.Config{CurrentVersion: appVersion, Providers: []updater.Provider{ep}, PublicKey: updatePublicKey,
			Window: updater.WindowNone})
	}
	if err != nil {
		s.fail(nil, "", "Myna could not start its updater, so it does not update itself in this run.")
		return err
	}
	s.u, s.restart = u, u.Restart
	on(updater.EventDownloadProgress, func(v any) {
		if p, ok := v.(updater.Progress); ok && p.Total > 0 {
			s.set(func(st *UpdateStatus) {
				if st.State == "downloading" {
					st.Progress = min(float64(p.Written)/float64(p.Total), 1)
				}
			})
		}
	})
	return nil
}

func (s *UpdateService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	if s.u == nil {
		return nil
	}
	if s.install.SelfUpdate {
		removeStaged()
	}
	go s.daily(ctx)
	return nil
}

// removeStaged deletes the updates an earlier run got ready but never restarted into: the updater keeps each in a
// wails-update-* folder beside the app and removes it only after a restart. On Windows it also deletes the old
// executable the updater renames aside (<exe>.old.*) because a running image cannot be deleted: it is free by the
// next start, or by the one after when the kernel still holds it.
func removeStaged() {
	if target, err := updateTarget(); err == nil {
		removeLeftovers(target)
	}
}

func removeLeftovers(target string) {
	dir, base := filepath.Dir(target), filepath.Base(target)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		staged := strings.HasPrefix(e.Name(), "wails-update-")
		aside := runtime.GOOS == "windows" && strings.HasPrefix(e.Name(), base+".old.")
		if !staged && !aside {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil && staged {
			log.Printf("myna: removing an old update: %v", err)
		}
	}
}

// updateTarget is what the updater replaces and what opens Myna: the AppImage, the .app or the executable.
func updateTarget() (string, error) {
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		return "", err
	}
	if img, mount := os.Getenv("APPIMAGE"), os.Getenv("APPDIR"); img != "" && mount != "" &&
		strings.HasPrefix(exe, filepath.Clean(mount)+string(filepath.Separator)) {
		return img, nil
	}
	if i := strings.Index(exe, ".app/Contents/MacOS/"); runtime.GOOS == "darwin" && i >= 0 {
		return exe[:i+len(".app")], nil
	}
	return exe, nil
}

func (s *UpdateService) idleText() string {
	if !s.install.SelfUpdate {
		return cmp.Or(s.install.Note, "Myna checks once a day for a new version.")
	}
	return "Myna checks once a day and updates itself."
}

// Status is where the update stands.
func (s *UpdateService) Status() UpdateStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

func (s *UpdateService) set(change func(*UpdateStatus)) UpdateStatus {
	s.mu.Lock()
	change(&s.status)
	st := s.status
	s.mu.Unlock()
	s.emit("update", st)
	return st
}

// Check looks for a new version and, where this copy updates itself, gets it ready for a restart.
func (s *UpdateService) Check() UpdateStatus {
	return s.check(context.Background())
}

// check runs one check, or returns where the check under way stands.
func (s *UpdateService) check(ctx context.Context) UpdateStatus {
	if !s.run.TryLock() {
		return s.Status()
	}
	return s.checkLocked(ctx)
}

func (s *UpdateService) checkLocked(ctx context.Context) UpdateStatus {
	defer s.run.Unlock()
	if s.u == nil {
		return s.Status()
	}
	switch s.Status().State {
	case "ready", "waiting", "restarting":
		return s.Status()
	}
	ctx, cancel := context.WithTimeout(ctx, updateTimeout)
	defer cancel()
	s.set(func(st *UpdateStatus) {
		st.State, st.Text, st.Error, st.Progress = "checking", "Checking for a new version.", "", 0
	})
	rel, err := s.u.Check(ctx)
	now := time.Now()
	if err != nil {
		log.Printf("myna: update check: %v", err)
		return s.fail(&now, "", checkError(err))
	}
	if rel == nil {
		return s.set(func(st *UpdateStatus) {
			st.State, st.Latest, st.CheckedAt, st.Text = "up-to-date", appVersion, &now, "You have the latest version."
		})
	}
	if !s.install.SelfUpdate || !s.fetch {
		text := "Myna " + rel.Version + " is out."
		switch {
		case s.install.SelfUpdate:
			text += " Open Myna and it updates itself."
		case s.install.Command != "":
			text += " Update it with: " + s.install.Command
		case s.install.Note != "":
			text += " " + s.install.Note
		}
		return s.set(func(st *UpdateStatus) {
			st.State, st.Latest, st.CheckedAt, st.Text = "available", rel.Version, &now, text
		})
	}
	s.set(func(st *UpdateStatus) {
		st.State, st.Latest, st.CheckedAt, st.Text = "downloading", rel.Version, &now, "Getting Myna "+rel.Version+"."
	})
	if err := s.u.DownloadAndInstall(ctx); err != nil {
		log.Printf("myna: update %s: %v", rel.Version, err)
		return s.fail(&now, rel.Version, installError(rel.Version, err))
	}
	st := s.set(func(st *UpdateStatus) {
		st.State, st.Progress, st.Text = "ready", 1, "Myna "+rel.Version+" is ready. Restart to update."
	})
	s.notify("Myna "+rel.Version+" is ready", "Restart to update.")
	return st
}

func (s *UpdateService) fail(at *time.Time, latest, text string) UpdateStatus {
	return s.set(func(st *UpdateStatus) {
		st.State, st.Latest, st.CheckedAt, st.Progress, st.Error, st.Text = "error", latest, at, 0, text, text
	})
}

// checkError is one plain sentence for a check that failed. The updater joins its errors into text, so the text is
// what is left to read.
func checkError(err error) string {
	if strings.Contains(err.Error(), "fetch manifest") {
		return "Myna could not reach GitHub to check for updates. Check the connection and try again."
	}
	return "Myna could not read the update information on GitHub. It tries again tomorrow."
}

// installError is one plain sentence for a failed download, a bad signature or a failed unpack: none changes Myna.
func installError(version string, err error) string {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "signature") || strings.Contains(msg, "digest") || strings.Contains(msg, "public key"):
		return "Myna " + version + " did not pass its signature check, so Myna kept this version."
	case errors.Is(err, syscall.ENOSPC):
		return "There is not enough free disk space for Myna " + version + ", so Myna kept this version."
	case errors.Is(err, fs.ErrPermission):
		return "Myna cannot write next to its app to get " + version + ", so it kept this version."
	case strings.Contains(msg, "download") || strings.Contains(msg, "EOF") || strings.Contains(msg, "connection") ||
		errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled):
		return "The download of Myna " + version + " did not finish, so Myna kept this version. It tries again tomorrow."
	}
	return "Myna could not unpack " + version + ", so it kept this version. It tries again tomorrow."
}

// installAndRestart waits for a check under way, gets the new version ready if needed, then restarts into it: at
// once, or when no upload or send is under way.
func (s *UpdateService) installAndRestart(ctx context.Context) UpdateStatus {
	s.run.Lock()
	if st := s.checkLocked(ctx); st.State != "ready" {
		return st
	}
	return s.Restart()
}

// Restart restarts into the version that is ready, at once or as soon as no upload or send is under way.
func (s *UpdateService) Restart() UpdateStatus {
	why := s.wait(time.Now())
	s.mu.Lock()
	st := s.status
	if st.State != "ready" && st.State != "waiting" {
		s.mu.Unlock()
		return st
	}
	s.status.Error = ""
	if why != "" {
		start := st.State == "ready"
		s.status.State, s.status.Text = "waiting", "Myna restarts into "+st.Latest+" when "+why+"."
		st = s.status
		s.mu.Unlock()
		s.emit("update", st)
		if start {
			go s.restartWhenFree()
		}
		return st
	}
	s.status.State, s.status.Text = "restarting", "Restarting into Myna "+st.Latest+"."
	st = s.status
	s.mu.Unlock()
	s.emit("update", st)
	s.quitting(true)
	err := s.restart(context.Background())
	if err == nil || errors.Is(err, updater.ErrRestartPending) {
		return st
	}
	s.quitting(false)
	log.Printf("myna: restart into %s: %v", st.Latest, err)
	return s.set(func(st *UpdateStatus) {
		st.State, st.Text = "ready", "Myna "+st.Latest+" is ready. Restart to update."
		st.Error = "Myna could not restart into " + st.Latest + ", so it kept this version. Try again."
	})
}

func (s *UpdateService) restartWhenFree() {
	defer report("waiting to restart")
	t := time.NewTicker(s.poll)
	defer t.Stop()
	for range t.C {
		if s.Status().State != "waiting" {
			return
		}
		if why := s.wait(time.Now()); why != "" {
			s.set(func(st *UpdateStatus) {
				if st.State == "waiting" {
					st.Text = "Myna restarts into " + st.Latest + " when " + why + "."
				}
			})
			continue
		}
		s.Restart()
		return
	}
}

// daily checks a minute after startup, then once a day.
func (s *UpdateService) daily(ctx context.Context) {
	defer report("checking for updates")
	wait := updateFirstWait
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		s.check(ctx)
		wait = s.every
	}
}

// restartWait says why a restart must wait: an upload or a send under way, one waiting for its turn, or a send Myna
// makes itself in the next minutes. Uploads held by a pause do not count.
func (s *PostService) restartWait(now time.Time) string {
	s.mu.Lock()
	running := len(s.running)
	device, err := s.device()
	var posts []Post
	if err == nil {
		posts, err = s.all()
	}
	var queue queueState
	s.store.Get("queue", &queue)
	paused := s.pausedBatches()
	s.mu.Unlock()
	if err != nil {
		log.Printf("myna: reading posts before a restart: %v", err)
	}
	var due *time.Time
	for _, p := range posts {
		if p.Approval.State == ApprovalAwaiting || p.Approval.State == ApprovalRejected {
			continue
		}
		for _, t := range p.Targets {
			if t.OwnerDevice != device {
				continue
			}
			soon := t.NextRun != nil && t.NextRun.Before(now.Add(restartSoon))
			switch {
			case t.Status == StatusWaiting && t.After == "" && (t.NextRun == nil || soon):
				if !queue.Paused && !paused[p.BatchID] {
					running++
				}
			case soon && (t.Status == StatusWaiting || t.Status == StatusScheduled && t.ExternalID == ""):
				if due == nil || t.NextRun.Before(*due) {
					due = t.NextRun
				}
			}
		}
	}
	switch {
	case running == 1:
		return "the upload under way finishes"
	case running > 1:
		return fmt.Sprintf("the %d uploads and sends under way finish", running)
	case due != nil:
		return "the post due at " + due.Local().Format("15:04") + " has gone out"
	}
	return ""
}

func (c *cli) updateCheck(args []string) int   { return c.update(args, false) }
func (c *cli) updateInstall(args []string) int { return c.update(args, true) }

func (c *cli) update(args []string, install bool) int {
	if _, err := c.parse(c.flags(), args, 0, 0); err != nil {
		return c.fail(err)
	}
	st, err := c.updateCall(install)
	switch {
	case err != nil:
		return c.fail(err)
	case st.State == "error":
		return c.fail(codeErr("update_failed", st.Error))
	case install && st.State == "available":
		return c.fail(codeErr("update_by_hand", st.Text))
	}
	if c.json {
		c.print(st)
		return 0
	}
	fmt.Fprintf(c.stdout, "Myna %s (%s)\n%s\n", st.Current, st.Install.Name, st.Text)
	return 0
}

// updateCall asks the open Myna. When only the engine runs, or nothing, a check looks from here without downloading,
// and an install opens Myna and asks it.
func (c *cli) updateCall(install bool) (UpdateStatus, error) {
	var st UpdateStatus
	name := "myna " + c.name
	cl, err := dialIPC(c.dir, OriginCLI, name)
	if err == nil && cl.owner != "window" {
		cl.close()
		err = errNotRunning
	}
	if errors.Is(err, errNotRunning) {
		if !install {
			s := newUpdateService(thisInstall())
			s.fetch, s.emit = false, func(string, any) {}
			if err := s.init(updater.New(cliHost{}), func(string, func(any)) {}, updateURL()); err != nil {
				return st, err
			}
			return s.check(c.ctx), nil
		}
		if err := openApp(); err != nil {
			return st, codeErr("not_running", "Myna is closed and could not be opened: "+err.Error())
		}
		cl, err = waitForWindow(c.ctx, c.dir, name)
	}
	if err != nil {
		return st, err
	}
	defer cl.close()
	method := "update.check"
	if install {
		method = "update.install"
	}
	raw, err := cl.call(c.ctx, method, nil, nil)
	if err != nil {
		return st, err
	}
	return st, json.Unmarshal(raw, &st)
}

// cliHost is the updater's host in a command: no window, no events, nothing to quit.
type cliHost struct{}

func (cliHost) Emit(string, ...any) bool                              { return true }
func (cliHost) OnEvent(string, func(any)) func()                      { return func() {} }
func (cliHost) OpenWindow(updater.WindowOptions) updater.WindowHandle { return nil }
func (cliHost) Quit()                                                 {}

// openApp starts Myna with its window, as opening it from the Dock or the Start menu does.
var openApp = func() error {
	target, err := updateTarget()
	if err != nil {
		return err
	}
	cmd := exec.Command(target)
	if strings.HasSuffix(target, ".app") {
		cmd = exec.Command("open", target)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// waitForWindow waits for the Myna just opened to serve its local channel.
func waitForWindow(ctx context.Context, dir, name string) (*ipcClient, error) {
	deadline := time.Now().Add(time.Minute)
	for {
		cl, err := dialIPC(dir, OriginCLI, name)
		if err == nil && cl.owner == "window" {
			return cl, nil
		}
		if err == nil {
			cl.close()
		}
		if time.Now().After(deadline) {
			if err != nil && !errors.Is(err, errNotRunning) {
				return nil, err
			}
			return nil, codeErr("not_running", "Myna did not open within a minute. Open it, then run this again.")
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}
