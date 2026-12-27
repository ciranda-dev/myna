// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"cmp"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
	"github.com/wailsapp/wails/v3/pkg/updater"
)

// Assets are the files main embeds, since go:embed cannot reach outside a package's folder.
type Assets struct {
	Frontend           fs.FS
	Icon               []byte
	TrayTemplate       []byte
	TrayActiveTemplate []byte
	TrayColor          []byte
	TrayActiveColor    []byte
}

// startDir is the caller's folder: Wails' AppRun exports OWD and cds into the AppDir's usr/lib for WebKit, mounted or
// extracted. Only that start counts. OLDPWD comes first because AppRun keeps an OWD it inherits, such as a stale one from
// an editor's AppImage terminal, while its cd always sets OLDPWD to the caller's folder.
func startDir(exe, wd string, getenv func(string) string) string {
	owd := getenv("OWD")
	if owd == "" {
		return ""
	}
	lib, err := os.Stat(filepath.Join(filepath.Dir(filepath.Dir(exe)), "lib"))
	if err != nil {
		return ""
	}
	if here, err := os.Stat(wd); err != nil || !os.SameFile(here, lib) {
		return ""
	}
	return cmp.Or(getenv("OLDPWD"), owd)
}

func Run(a Assets) {
	// a restart into an update runs this binary as the swap helper, before it may touch the data folder
	updater.HandleHelperMode()
	appIcon, trayTemplate, trayActiveTemplate, trayColor, trayActiveColor = a.Icon, a.TrayTemplate, a.TrayActiveTemplate, a.TrayColor, a.TrayActiveColor
	command := len(os.Args) > 1 && isCommand(os.Args[1])
	// myna.com runs Windows' "myna" in a terminal and waits: what is no command opens the window in another process
	if os.Getenv("MYNA_CONSOLE") != "" {
		os.Unsetenv("MYNA_CONSOLE")
		if !command {
			openWindow()
		}
		// in the console from the start, so Ctrl+C stops a command that is still starting
		attachConsole()
	}
	if command {
		// on Linux os.Executable is already free of symlinks
		exe, _ := os.Executable()
		wd, _ := os.Getwd()
		if dir := startDir(exe, wd, os.Getenv); dir != "" {
			if err := os.Chdir(dir); err != nil {
				log.Printf("myna: relative paths will not resolve from the folder myna was started in: %v", err)
			}
		}
	}
	if command && (os.Args[1] == "version" || os.Args[1] == "--version") {
		// needs no data folder: dataDir moves an old Arara folder and can stop on it
		attachConsole()
		os.Exit(runCLI("", os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
	dir, err := dataDir()
	if errors.Is(err, errOldRunning) && !command {
		askToQuitArara()
	}
	if err != nil {
		log.Fatal(err)
	}
	if command {
		attachConsole()
		os.Exit(runCLI(dir, os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
	nc, err := netFromEnv(os.Getenv)
	if err != nil {
		log.Fatal(err)
	}
	if err := secureData(dir); err != nil {
		log.Fatal(err)
	}
	snap := thisInstall().Kind == "snap"
	if snap && showRunning(dir) {
		return
	}
	moveWindowData()
	store := &Store{dir: filepath.Join(dir, "store")}
	accounts := &AccountService{dir: dir, store: store}
	platforms := newPlatformService(store, accounts)
	notes := notifications.New()
	posts := newPostService(store, dir, accounts, platforms)
	devices := newDeviceService(dir, store, accounts, platforms, posts, nc)
	life := newAppService(posts, platforms, devices)
	life.notes = notes
	privacy := newPrivacyService(dir, accounts, store)
	devices.privacy = privacy
	platforms.notify = func(title, body string) {
		if !life.notesOn.Load() {
			return
		}
		title, body = say(title), say(body)
		if privacy.Locked() {
			title, body = "Myna", ""
		}
		go func() {
			defer report("notifying")
			if ok, _ := notes.CheckNotificationAuthorization(); !ok {
				if ok, _ := notes.RequestNotificationAuthorization(); !ok {
					return
				}
			}
			notes.SendNotification(notifications.NotificationOptions{ID: randomID(), Title: title, Body: body})
		}()
	}
	privacy.notify = platforms.notify
	updates := newUpdateService(thisInstall())
	updates.notify, updates.wait, updates.quitting = platforms.notify, posts.restartWait, life.restarting.Store
	devices.notify = platforms.notify
	var app *application.App
	var win *application.WebviewWindow
	// not while Myna quits: a second launch then waits for the data folder and opens a window of its own
	show := func() bool {
		if win == nil || life.leaving() {
			return false
		}
		win.Show()
		win.Focus()
		return true
	}
	single := &application.SingleInstanceOptions{
		UniqueID:               "dev.ciranda.myna",
		OnSecondInstanceLaunch: func(application.SecondInstanceData) { show() },
	}
	if snap {
		// a snap owns no name on the session bus unless the store grants it: showRunning does this there
		single = nil
	}
	app = application.New(application.Options{
		Name:        "Myna",
		Description: "Post a video once and send it to all your social networks",
		Icon:        appIcon,
		Services: []application.Service{
			application.NewService(accounts),
			application.NewService(platforms),
			application.NewService(posts),
			application.NewService(devices),
			application.NewService(life),
			application.NewService(privacy),
			application.NewService(updates),
		},
		SingleInstance: single,
		Assets: application.AssetOptions{
			Handler:    application.AssetFileServerFS(a.Frontend),
			Middleware: previews.middleware,
		},
		ShouldQuit: life.shouldQuit,
		// WebKit's web process needs a bus name under the GTK id, and a Flatpak allows only its own; set, it also names the data folder
		Linux: application.LinuxOptions{ApplicationID: flatpakID()},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: false,
		},
	})
	win = app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:     "Myna",
		Width:     1360,
		Height:    860,
		MinWidth:  960,
		MinHeight: 640,
		Mac: application.MacWindow{
			InvisibleTitleBarHeight: 40,
			Backdrop:                application.MacBackdropTranslucent,
			TitleBar:                application.MacTitleBarHiddenInset,
		},
		Linux:            application.LinuxWindow{Icon: appIcon},
		BackgroundColour: windowBackground(dir),
		URL:              "/",
		EnableFileDrop:   true,
	})
	// closing the window hides it: scheduled sends and follow-ups need Myna running
	win.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if !life.finished() {
			e.Cancel()
			win.Hide()
		}
	})
	app.Event.OnApplicationEvent(events.Mac.ApplicationShouldHandleReopen, func(*application.ApplicationEvent) {
		win.Show()
		win.Focus()
	})
	watchDrops(app, win)
	life.visible = win.IsVisible
	life.dir = dir
	life.paint = func(bg application.RGBA) { win.SetBackgroundColour(bg) }
	life.exit = app.Quit
	life.ask = func(text string, quit func()) {
		d := app.Dialog.Question().SetTitle(say("Quit Myna?")).SetMessage(say(text))
		d.AddButton(say("Quit anyway")).OnClick(quit)
		keep := d.AddButton(say("Keep open"))
		d.SetDefaultButton(keep)
		d.SetCancelButton(keep)
		d.Show()
	}
	if err := updates.init(app.Updater, func(name string, cb func(any)) {
		app.Event.On(name, func(e *application.CustomEvent) { cb(e.Data) })
	}, updateURL()); err != nil {
		log.Printf("myna: updates are off: %v", err)
	} else {
		windowUpdates.Store(updates)
	}
	privacy.viewMenu(app)
	newTray(app, win, posts, platforms, privacy, func() { life.Quit(false) })
	if e, err := hostCmdEnv(); err == nil {
		app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
			go offerCommandLine(dir, e, func(text string, yes func()) {
				d := app.Dialog.Question().SetTitle("Use myna in your terminal?").SetMessage(text)
				add := d.AddButton("Add it")
				add.OnClick(yes)
				later := d.AddButton("Not now")
				d.SetDefaultButton(add)
				d.SetCancelButton(later)
				d.Show()
			}, adminLink)
		})
	}

	release, err := ownForWindow(dir, posts, platforms, show)
	if errors.Is(err, errShown) {
		return
	}
	if err != nil {
		log.Fatal(err)
	}
	life.release = release
	if err := migrate(dir, store); err != nil {
		log.Fatal(err)
	}
	if err := life.opening(devices.open); err != nil {
		log.Printf("myna: sync is off for this run: %v", err)
	}
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}

func dataDir() (string, error) {
	if dir := os.Getenv("MYNA_DATA"); dir != "" {
		return dir, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, "Myna")
	return dir, moveData(filepath.Join(base, oldDataName), dir)
}
