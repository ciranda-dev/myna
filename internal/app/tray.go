// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"cmp"
	"maps"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// Set by Run from the files main embeds.
var appIcon, trayTemplate, trayActiveTemplate, trayColor, trayActiveColor []byte

// Navigate is where the window goes when a tray item opens it; the fields follow the window's Route.
type Navigate struct {
	To       string `json:"to"`
	View     string `json:"view,omitempty"`
	Open     string `json:"open,omitempty"`
	Page     string `json:"page,omitempty"`
	Platform string `json:"platform,omitempty"`
}

func init() {
	application.RegisterEvent[application.Void]("compose")
	application.RegisterEvent[Navigate]("navigate")
	application.RegisterEvent[bool]("queue")
	application.RegisterEvent[bool]("agents:approve")
	application.RegisterEvent[application.Void]("words")
}

// tray is Myna in the menu bar (macOS) or the notification area. A click shows the menu where the person is and
// never brings the window forward by itself; only the items that need the window open it.
type tray struct {
	app       *application.App
	win       *application.WebviewWindow
	posts     *PostService
	platforms *PlatformService
	privacy   *PrivacyService
	quit      func()
	tray      *application.SystemTray
	menu      *application.Menu

	mu      sync.Mutex
	timer   *time.Timer
	active  bool
	syncing bool
	draw    sync.Mutex
}

func newTray(app *application.App, win *application.WebviewWindow, posts *PostService, platforms *PlatformService, privacy *PrivacyService, quit func()) *tray {
	t := &tray{app: app, win: win, posts: posts, platforms: platforms, privacy: privacy, quit: quit, menu: app.NewMenu()}
	t.build(trayMenu{status: say("All caught up")})
	t.tray = app.SystemTray.New().SetMenu(t.menu)
	t.tray.SetTooltip("Myna")
	// Windows keeps its click that shows or hides the window; macOS and Linux show the menu on a click.
	if runtime.GOOS == "windows" {
		t.tray.OnClick(t.toggle)
	}
	t.icon(false)
	for _, name := range []string{"post", "pending", "accounts", "queue", "agents:approve", "lock", "words"} {
		app.Event.On(name, func(*application.CustomEvent) { t.later() })
	}
	t.later()
	return t
}

func (t *tray) build(m trayMenu) {
	t.menu.Clear()
	if m.locked {
		t.add("Myna is locked").SetEnabled(false)
		t.menu.AddSeparator()
		t.add("Open Myna").OnClick(func(*application.Context) { t.show() })
		t.add("Quit Myna").OnClick(func(*application.Context) { t.quit() })
		return
	}
	t.menu.Add(m.status).SetEnabled(false)
	if m.review > 0 {
		t.add("Review waiting posts (" + strconv.Itoa(m.review) + ")").OnClick(func(*application.Context) {
			t.open(Navigate{To: "posts", View: "review"})
		})
	}
	if len(m.next) > 0 {
		t.menu.AddSeparator()
		t.add("Next posts").SetEnabled(false)
		for _, p := range m.next {
			t.menu.Add(p.label).OnClick(func(*application.Context) { t.open(Navigate{To: "posts", View: "all", Open: p.id}) })
		}
	}
	t.menu.AddSeparator()
	pause := "Pause the queue"
	if m.paused {
		pause = "Resume the queue"
	}
	t.add(pause).OnClick(func(*application.Context) { t.act(func() error { return t.posts.PauseQueue(!m.paused) }) })
	if len(m.failed) > 0 {
		t.add("Retry failed posts (" + strconv.Itoa(len(m.failed)) + ")").OnClick(func(*application.Context) {
			t.act(func() error {
				t.posts.BulkRetry(m.failed)
				return nil
			})
		})
	}
	for _, a := range m.reconnect {
		t.add("Reconnect " + a.Name + " (" + describe(a.Platform).Name + ")").OnClick(func(*application.Context) {
			t.open(Navigate{To: "settings", Page: "accounts", Platform: a.Platform})
		})
	}
	if m.syncing {
		t.add("Syncing with platforms…").SetEnabled(false)
	} else {
		t.add("Sync with platforms").OnClick(func(*application.Context) { go t.sync() })
	}
	t.menu.AddCheckbox(say("Agents may approve"), m.mayApprove).OnClick(func(*application.Context) {
		t.act(func() error { return t.posts.SetAgentsMayApprove(!m.mayApprove) })
	})
	t.menu.AddSeparator()
	t.add("Open Myna").OnClick(func(*application.Context) { t.show() })
	t.add("New post").OnClick(func(*application.Context) {
		t.show()
		t.app.Event.Emit("compose")
	})
	t.add("Settings…").OnClick(func(*application.Context) { t.open(Navigate{To: "settings", Page: "profile"}) })
	if m.canLock {
		t.add("Lock Myna").OnClick(func(*application.Context) { t.privacy.Lock() })
	}
	t.menu.AddSeparator()
	t.add("Quit Myna").OnClick(func(*application.Context) { t.quit() })
}

// add is an item in the window's language.
func (t *tray) add(label string) *application.MenuItem {
	return t.menu.Add(say(label))
}

func (t *tray) icon(active bool) {
	if runtime.GOOS == "darwin" {
		if active {
			t.tray.SetTemplateIcon(trayActiveTemplate)
		} else {
			t.tray.SetTemplateIcon(trayTemplate)
		}
		return
	}
	if active {
		t.tray.SetIcon(trayActiveColor)
	} else {
		t.tray.SetIcon(trayColor)
	}
}

func (t *tray) show() {
	t.win.Show()
	t.win.Focus()
}

func (t *tray) open(to Navigate) {
	t.show()
	t.app.Event.Emit("navigate", to)
}

func (t *tray) toggle() {
	if t.win.IsVisible() {
		t.win.Hide()
		return
	}
	t.show()
}

// act runs a tray action that needs no window; a failure opens the window so the person sees it there.
func (t *tray) act(do func() error) {
	defer report("a tray action")
	if err := do(); err != nil {
		t.show()
	}
	t.later()
}

// sync runs the sync of the window's button and says what it found in a notification, as the window may be closed.
func (t *tray) sync() {
	defer report("syncing from the tray")
	t.mu.Lock()
	if t.syncing {
		t.mu.Unlock()
		return
	}
	t.syncing = true
	t.mu.Unlock()
	t.later()
	res, err := t.posts.SyncPlatforms(t.posts.ctx, nil)
	t.mu.Lock()
	t.syncing = false
	t.mu.Unlock()
	t.later()
	t.platforms.tell("sync", "Synced with the platforms", syncText(res, err))
}

// syncText says in a line what a sync found.
func syncText(res *SyncResult, err error) string {
	if err != nil {
		return plain(err)
	}
	var parts []string
	for _, id := range slices.Sorted(maps.Keys(res.ImportedOn)) {
		parts = append(parts, say("New from "+describe(id).Name+": "+strconv.Itoa(res.ImportedOn[id])))
	}
	for _, id := range slices.Sorted(maps.Keys(res.RemovedOn)) {
		parts = append(parts, say("Removed on "+describe(id).Name+": "+strconv.Itoa(res.RemovedOn[id])))
	}
	if res.Changed > 0 {
		parts = append(parts, say("Updated: "+strconv.Itoa(res.Changed)))
	}
	if len(parts) == 0 {
		parts = append(parts, say("Nothing changed"))
	}
	text := strings.Join(parts, ", ") + "."
	switch n := len(res.Skipped); {
	case n == 1:
		text += " " + say(strconv.Itoa(n)+" account not checked: open Myna to see why.")
	case n > 1:
		text += " " + say(strconv.Itoa(n)+" accounts not checked: open Myna to see why.")
	}
	return text
}

// later updates the menu at most twice a second: progress changes a post many times a second.
func (t *tray) later() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.timer == nil {
		t.timer = time.AfterFunc(500*time.Millisecond, t.update)
	}
}

func (t *tray) update() {
	defer report("updating the tray")
	t.mu.Lock()
	t.timer = nil
	t.mu.Unlock()
	posts, err := t.posts.Posts(PostFilter{})
	if err != nil {
		return
	}
	accounts, err := t.platforms.Accounts()
	if err != nil {
		return
	}
	device, _ := t.posts.device()
	m := trayState(posts, accounts, device, time.Now())
	lock := t.privacy.State()
	m.locked, m.canLock = lock.Locked, lock.Mode != LockOff
	m.paused = t.posts.QueuePaused()
	m.mayApprove, _ = t.posts.AgentsMayApprove()
	t.mu.Lock()
	m.syncing = t.syncing
	t.mu.Unlock()
	t.draw.Lock()
	t.build(m)
	t.tray.SetMenu(t.menu)
	t.draw.Unlock()
	t.mu.Lock()
	changed := m.active != t.active
	t.active = m.active
	t.mu.Unlock()
	if changed {
		t.icon(m.active)
	}
}

// trayMenu is what the tray menu shows. Items with a count are left out at zero.
type trayMenu struct {
	status     string
	active     bool
	review     int
	next       []trayPost
	failed     []Ref
	reconnect  []Account
	paused     bool
	mayApprove bool
	syncing    bool
	locked     bool
	canLock    bool
}

type trayPost struct {
	id, label string
	at        time.Time
}

// trayState works out the menu from the posts and accounts. The status line says what needs attention: an upload
// running on this device, a post waiting for approval or an account to reconnect.
func trayState(posts []Post, accounts []Account, device string, now time.Time) trayMenu {
	var m trayMenu
	uploading := 0
	for _, p := range posts {
		if p.Approval.State == ApprovalAwaiting {
			m.review++
		}
		for _, t := range p.Targets {
			switch {
			case t.OwnerDevice == device && (t.Status == StatusUploading || t.Status == StatusProcessing || t.Status == StatusPosting):
				uploading++
			case t.OwnerDevice == device && t.Status == StatusFailed:
				m.failed = append(m.failed, Ref{PostID: p.ID, TargetID: t.ID})
			case t.Status == StatusWaiting || t.Status == StatusScheduled:
				at := cmp.Or(t.ScheduleAt, p.ScheduleAt)
				if at != nil && at.After(now) {
					m.next = append(m.next, trayPost{id: p.ID, at: *at, label: trayTime(*at, now) + " · " + describe(t.Platform).Name + " · " + short(p.Title, 32)})
				}
			}
		}
	}
	slices.SortStableFunc(m.next, func(a, b trayPost) int { return a.at.Compare(b.at) })
	m.next = m.next[:min(len(m.next), 3)]
	for _, a := range accounts {
		if a.Status == AccountNeedsReconnect {
			m.reconnect = append(m.reconnect, a)
		}
	}
	var parts []string
	if uploading > 0 {
		parts = append(parts, say("Uploading "+strconv.Itoa(uploading)))
	}
	if m.review > 0 {
		parts = append(parts, say(strconv.Itoa(m.review)+" waiting for review"))
	}
	switch n := len(m.reconnect); {
	case n == 1:
		parts = append(parts, say(strconv.Itoa(n)+" account to reconnect"))
	case n > 1:
		parts = append(parts, say(strconv.Itoa(n)+" accounts to reconnect"))
	}
	m.status, m.active = say("All caught up"), len(parts) > 0
	if m.active {
		m.status = strings.Join(parts, " · ")
	}
	return m
}

// trayTime is a time as the menu shows it: the hour today, the weekday this week, else the date.
func trayTime(at, now time.Time) string {
	at, now = at.Local(), now.Local()
	y, m, d := at.Date()
	ny, nm, nd := now.Date()
	switch {
	case y == ny && m == nm && d == nd:
		return at.Format("15:04")
	case at.Sub(now) < 6*24*time.Hour:
		return say(at.Format("Mon")) + at.Format(" 15:04")
	}
	return at.Format("2 ") + say(at.Format("Jan")) + at.Format(" 15:04")
}

func short(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return strings.TrimSpace(string(r[:n-1])) + "…"
}
