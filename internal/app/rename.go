// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"errors"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"runtime"

	"github.com/ciranda-dev/myna/internal/filelock"
	"github.com/ciranda-dev/myna/internal/secret"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// Myna was called Arara: its data folder, keychain items and window storage carry over.

const oldDataName = "Arara"

var oldServices = map[string]string{
	wordsService:    "dev.ciranda.arara.words",
	platformService: "dev.ciranda.arara.platforms",
	syncService:     "dev.ciranda.arara.sync",
}

var errOldRunning = errors.New("myna: Arara is still open. Quit Arara, then open Myna again")

// loadSecret falls back to the item Arara kept and saves it under the new name; the old item stays.
func loadSecret(service, account string) (string, error) {
	v, err := secret.Load(service, account)
	old, renamed := oldServices[service]
	if !errors.Is(err, secret.ErrNotFound) || !renamed {
		return v, err
	}
	if v, err = secret.Load(old, account); err != nil {
		return "", err
	}
	if err := secret.Save(service, account, v); err != nil {
		log.Printf("myna: keeping a keychain item under its new name: %v", err)
	}
	return v, nil
}

// deleteSecret also deletes the item Arara kept, so a deleted secret never comes back from it.
func deleteSecret(service, account string) error {
	if err := secret.Delete(service, account); err != nil {
		return err
	}
	if old, ok := oldServices[service]; ok {
		return secret.Delete(old, account)
	}
	return nil
}

// moveData renames Arara's data folder to dir when only the old one exists, and leaves a link at the old path so
// the paths saved in it still work. When the rename fails the folder is copied and the old one stays.
func moveData(old, dir string) error {
	if _, err := os.Lstat(dir); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if _, err := os.Stat(old); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	lock, err := lockOwner(old)
	if errors.Is(err, filelock.ErrLocked) {
		return errOldRunning
	}
	if err != nil {
		return err
	}
	lock.Close()
	for _, f := range []string{"ipc.json", "arara.sock"} {
		os.Remove(filepath.Join(old, f))
	}
	if err := os.Rename(old, dir); err != nil {
		log.Printf("myna: copying the data folder, since moving it failed: %v", err)
		return copyFolder(old, dir)
	}
	os.Symlink(dir, old)
	return nil
}

// askToQuitArara says why the window cannot open while Arara still holds the data folder, then quits.
func askToQuitArara() {
	app := application.New(application.Options{Name: "Myna", Icon: appIcon})
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		go func() {
			d := app.Dialog.Warning().SetTitle("Quit Arara first").
				SetMessage("Arara is still open and holds your posts and accounts. Quit Arara, then open Myna again: everything moves over.")
			ok := d.AddButton("OK")
			ok.OnClick(app.Quit)
			d.SetDefaultButton(ok).SetCancelButton(ok).Show()
		}()
	})
	app.Run()
	os.Exit(1)
}

// moveWindowData copies what Arara's window kept (its settings and drafts) to Myna's place, once.
func moveWindowData() {
	old, dir := windowDataDirs()
	if old == "" {
		return
	}
	if _, err := os.Lstat(dir); !errors.Is(err, fs.ErrNotExist) {
		return
	}
	if _, err := os.Stat(old); err != nil {
		return
	}
	if err := copyFolder(old, dir); err != nil {
		log.Printf("myna: the window settings of Arara were not copied: %v", err)
	}
}

// windowDataDirs is where the web view keeps local storage: by bundle ID on macOS, by binary name elsewhere.
func windowDataDirs() (string, string) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", ""
	}
	switch runtime.GOOS {
	case "darwin":
		base := filepath.Join(home, "Library", "WebKit")
		return filepath.Join(base, "dev.ciranda.arara"), filepath.Join(base, "dev.ciranda.myna")
	case "windows":
		base, err := os.UserConfigDir()
		if err != nil {
			return "", ""
		}
		return filepath.Join(base, "arara.exe"), filepath.Join(base, "myna.exe")
	}
	base := os.Getenv("XDG_DATA_HOME")
	if base == "" {
		base = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(base, "arara"), filepath.Join(base, "myna")
}

// copyFolder copies old to dir through a temporary folder, so dir appears whole or not at all.
func copyFolder(old, dir string) error {
	tmp := dir + ".moving"
	if err := os.RemoveAll(tmp); err != nil {
		return err
	}
	err := filepath.WalkDir(old, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(old, path)
		to := filepath.Join(tmp, rel)
		info, err := e.Info()
		if err != nil {
			return err
		}
		switch {
		case e.IsDir():
			return os.MkdirAll(to, info.Mode().Perm()|0o700)
		case e.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(target, to)
		case e.Type().IsRegular():
			return copyFile(path, to, info.Mode().Perm())
		}
		return nil
	})
	if err == nil {
		err = os.Rename(tmp, dir)
	}
	if err != nil {
		os.RemoveAll(tmp)
	}
	return err
}

func copyFile(from, to string, mode fs.FileMode) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
