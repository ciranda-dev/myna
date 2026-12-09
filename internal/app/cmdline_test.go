// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestWhereMynaLinksItself(t *testing.T) {
	for _, c := range []struct {
		env  cmdEnv
		want string
	}{
		{cmdEnv{goos: "darwin", exe: "/Applications/Myna.app/Contents/MacOS/myna"}, "/usr/local/bin/myna"},
		{cmdEnv{goos: "darwin", exe: "/Users/ana/Applications/Myna.app/Contents/MacOS/myna"}, "/usr/local/bin/myna"},
		{cmdEnv{goos: "darwin", exe: "/Volumes/Myna/Myna.app/Contents/MacOS/myna"}, ""},
		{cmdEnv{goos: "darwin", exe: "/private/var/folders/x/T/AppTranslocation/1/d/Myna.app/Contents/MacOS/myna"}, ""},
		{cmdEnv{goos: "darwin", exe: "/Users/ana/src/myna/bin/myna"}, ""},
		{cmdEnv{goos: "darwin", exe: "/Users/ana/src/myna/bin/Myna.dev.app/Contents/MacOS/myna"}, ""},
		{cmdEnv{goos: "linux", exe: "/home/ana/Applications/Myna.AppImage", home: "/home/ana", appImage: true}, "/home/ana/.local/bin/myna"},
		{cmdEnv{goos: "linux", exe: "/usr/bin/myna", home: "/home/ana"}, ""},
		{cmdEnv{goos: "windows", exe: `C:\Program Files\Ciranda\Myna\myna.exe`}, ""},
	} {
		if got := c.env.link(); got != filepath.FromSlash(c.want) && got != c.want {
			t.Errorf("%s %s: link %q, want %q", c.env.goos, c.env.exe, got, c.want)
		}
	}
}

func TestMynaFoundOnThePath(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "app", "myna")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	os.MkdirAll(filepath.Dir(exe), 0o755)
	os.WriteFile(exe, []byte("bin"), 0o755)
	other := filepath.Join(dir, "other")
	os.MkdirAll(other, 0o755)
	os.WriteFile(filepath.Join(other, filepath.Base(exe)), []byte("another"), 0o755)

	e := cmdEnv{goos: runtime.GOOS, exe: exe, path: other}
	if c := commandLine(e); c.OnPath || c.CanAdd {
		t.Fatalf("another myna on the PATH counted: %+v", c)
	}
	e.path = other + string(os.PathListSeparator) + filepath.Dir(exe)
	if c := commandLine(e); !c.OnPath || c.Path != exe {
		t.Fatalf("its own folder on the PATH: %+v", c)
	}
}

func TestAnAppImageLinksItselfOnce(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need extra rights on Windows, and the AppImage is Linux only")
	}
	home, data := t.TempDir(), t.TempDir()
	exe := filepath.Join(home, "Applications", "Myna.AppImage")
	os.MkdirAll(filepath.Dir(exe), 0o755)
	os.WriteFile(exe, []byte("appimage"), 0o755)
	e := cmdEnv{goos: "linux", exe: exe, home: home, appImage: true}
	if c := commandLine(e); c.OnPath || !c.CanAdd || c.Path != filepath.Join(home, ".local", "bin", "myna") {
		t.Fatalf("before: %+v", c)
	}

	e.path = filepath.Join(home, ".local", "bin")
	asked := 0
	ask := func(text string, yes func()) { asked++; yes() }
	offerCommandLine(data, e, ask, nil)
	if c := commandLine(e); asked != 1 || !c.OnPath {
		t.Fatalf("after the yes: asked %d, %+v", asked, c)
	}
	os.Remove(filepath.Join(home, ".local", "bin", "myna"))
	offerCommandLine(data, e, ask, nil)
	if asked != 1 {
		t.Fatalf("asked again after a first answer: %d", asked)
	}

	if err := addCommandLine(e, nil); err != nil {
		t.Fatal(err)
	}
	if err := addCommandLine(e, nil); err != nil {
		t.Fatalf("adding it again: %v", err)
	}
	if c := commandLine(e); !c.OnPath {
		t.Fatalf("from Settings: %+v", c)
	}
}

func TestAnotherProgramCalledMynaIsKept(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the link is for the Mac app and the AppImage")
	}
	home := t.TempDir()
	exe := filepath.Join(home, "Myna.AppImage")
	os.WriteFile(exe, []byte("appimage"), 0o755)
	link := filepath.Join(home, ".local", "bin", "myna")
	os.MkdirAll(filepath.Dir(link), 0o755)
	os.WriteFile(link, []byte("someone else's myna"), 0o755)

	e := cmdEnv{goos: "linux", exe: exe, home: home, appImage: true}
	var ce *codedError
	if err := addCommandLine(e, nil); !errors.As(err, &ce) || ce.Code != "invalid_state" {
		t.Fatalf("replaced another program: %v", err)
	}
	if b, _ := os.ReadFile(link); string(b) != "someone else's myna" {
		t.Fatalf("the other program changed: %q", b)
	}
	offerCommandLine(t.TempDir(), e, func(string, func()) {}, nil)
	if b, _ := os.ReadFile(link); string(b) != "someone else's myna" {
		t.Fatalf("the first run changed the other program: %q", b)
	}
}

func TestNoOfferWhereTheInstallerDoesIt(t *testing.T) {
	data := t.TempDir()
	for _, e := range []cmdEnv{
		{goos: "windows", exe: `C:\Program Files\Ciranda\Myna\myna.exe`},
		{goos: "linux", exe: "/usr/bin/myna", home: "/home/ana"},
	} {
		offerCommandLine(data, e, func(string, func()) { t.Errorf("%s asked", e.goos) }, nil)
	}
	if fileExists(filepath.Join(data, cmdOfferedFile)) {
		t.Fatal("marked as offered without asking")
	}
}

func TestALinkOutsideThePathIsNotInstalled(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the link is for the Mac app and the AppImage")
	}
	home := t.TempDir()
	exe := filepath.Join(home, "Myna.AppImage")
	os.WriteFile(exe, []byte("appimage"), 0o755)
	bin := filepath.Join(home, ".local", "bin")
	os.MkdirAll(bin, 0o755)
	os.Symlink(filepath.Join(home, "Old.AppImage"), filepath.Join(bin, "myna"))

	e := cmdEnv{goos: "linux", exe: exe, home: home, appImage: true, path: "/usr/bin"}
	if err := addCommandLine(e, nil); err != nil {
		t.Fatalf("replacing a link to a moved AppImage: %v", err)
	}
	c := commandLine(e)
	if c.OnPath || !c.Linked {
		t.Fatalf("~/.local/bin not on the PATH yet: %+v", c)
	}
	if ch := commandLineCheck(e); ch.Status != "warn" || !strings.Contains(ch.Message, "log out and in again") {
		t.Fatalf("doctor: %+v", ch)
	}
	asked := false
	offerCommandLine(t.TempDir(), e, func(string, func()) { asked = true }, nil)
	if asked {
		t.Fatal("offered again what is already linked")
	}
	e.path = "/usr/bin" + string(os.PathListSeparator) + bin
	if ch := commandLineCheck(e); ch.Status != "ok" || !strings.Contains(ch.Message, filepath.Join(bin, "myna")) {
		t.Fatalf("doctor on the PATH: %+v", ch)
	}
}

func TestTheMacAppAsksTheAdministratorOnce(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a Mac app bundle in a Windows folder has backslashes")
	}
	exe := filepath.Join(t.TempDir(), "Myna.app", "Contents", "MacOS", "myna")
	os.MkdirAll(filepath.Dir(exe), 0o755)
	os.WriteFile(exe, []byte("app"), 0o755)
	e := cmdEnv{goos: "darwin", exe: exe}
	if ch := commandLineCheck(e); ch.Status != "warn" || !strings.Contains(ch.Message, "Settings > Agents") {
		t.Fatalf("doctor: %+v", ch)
	}
	data, calls := t.TempDir(), 0
	admin := func(target, link string) error {
		calls++
		if target != exe || link != "/usr/local/bin/myna" {
			t.Errorf("admin(%q, %q)", target, link)
		}
		return nil
	}
	ask := func(string, func()) { t.Error("the Mac asked with a dialog instead of the administrator prompt") }
	offerCommandLine(data, e, ask, admin)
	offerCommandLine(data, e, ask, admin)
	if calls != 1 || !fileExists(filepath.Join(data, cmdOfferedFile)) {
		t.Fatalf("administrator asked %d times", calls)
	}
}

func TestDoctorWithoutAWayToAddIt(t *testing.T) {
	e := cmdEnv{goos: "windows", exe: `C:\Users\ana\Desktop\myna.exe`}
	if ch := commandLineCheck(e); ch.Status != "warn" || !strings.Contains(ch.Message, "docs/agents.md") {
		t.Fatalf("doctor: %+v", ch)
	}
}

func TestAFlatpakIsRunThroughFlatpak(t *testing.T) {
	bin := t.TempDir()
	exe := filepath.Join(bin, "myna")
	os.WriteFile(exe, []byte("bin"), 0o755)
	e := cmdEnv{goos: "linux", exe: exe, home: t.TempDir(), path: bin, flatpak: "dev.ciranda.myna"}
	if c := commandLine(e); c.OnPath || c.CanAdd || c.Linked || !c.Flatpak {
		t.Fatalf("the sandbox's own PATH counted: %+v", c)
	}
	run := "flatpak run --command=myna dev.ciranda.myna"
	if ch := commandLineCheck(e); ch.Status != "ok" || !strings.Contains(ch.Message, "call myna as "+run+",") {
		t.Fatalf("doctor: %+v", ch)
	}
	if _, line := mcpCommand(e.argv()); line != "claude mcp add myna -- "+run+" mcp" {
		t.Fatalf("mcp install: %q", line)
	}
	offerCommandLine(t.TempDir(), e, func(string, func()) { t.Error("a Flatpak offered to link itself") }, nil)
}

func TestAFlatpakIsFoundAndEachRunIsItsOwnAgent(t *testing.T) {
	old := flatpakInfo
	t.Cleanup(func() { flatpakInfo = old })
	flatpakInfo = filepath.Join(t.TempDir(), "none")
	if e, _ := hostCmdEnv(); agentPID() != os.Getpid() || e.flatpak != "" {
		t.Fatalf("outside a Flatpak: pid %d, flatpak %q", agentPID(), e.flatpak)
	}
	flatpakInfo = filepath.Join(t.TempDir(), ".flatpak-info")
	os.WriteFile(flatpakInfo, []byte("[Application]\nname=dev.ciranda.myna\n\n[Instance]\ninstance-id=3141592653\nbranch=stable\n"), 0o644)
	if got := agentPID(); got != 3141592653 {
		t.Fatalf("in a Flatpak the agent is %d, not the instance id", got)
	}
	if e, _ := hostCmdEnv(); e.flatpak != "dev.ciranda.myna" || e.cli() != "flatpak run --command=myna dev.ciranda.myna" {
		t.Fatalf("the Flatpak was not found: %+v", e)
	}
}

func TestHomebrewsLinkCounts(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the Homebrew link is a Mac's")
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "Myna.app", "Contents", "MacOS", "myna")
	os.MkdirAll(filepath.Dir(exe), 0o755)
	os.WriteFile(exe, []byte("app"), 0o755)
	old := homebrewLink
	homebrewLink = filepath.Join(dir, "myna")
	t.Cleanup(func() { homebrewLink = old })
	os.Symlink(exe, homebrewLink)

	e := cmdEnv{goos: "darwin", exe: exe}
	if c := commandLine(e); !c.OnPath || c.Path != homebrewLink {
		t.Fatalf("installed with brew: %+v", c)
	}
	offerCommandLine(t.TempDir(), e, nil, func(string, string) error {
		t.Error("asked for the administrator although brew linked it")
		return nil
	})
}

func TestASandboxSaysWhyAFileIsMissing(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Flatpaks and snaps are Linux only")
	}
	old := flatpakInfo
	t.Cleanup(func() { flatpakInfo = old })
	flatpakInfo = filepath.Join(t.TempDir(), "none")
	t.Setenv("SNAP_NAME", "")
	if h := sandboxFileHint("/tmp/a.mp4"); h != "" {
		t.Fatalf("a hint outside a sandbox: %q", h)
	}
	t.Setenv("SNAP_NAME", "myna-app")
	if h := sandboxFileHint("/tmp/a.mp4"); !strings.Contains(h, "own /tmp") {
		t.Fatalf("snap: %q", h)
	}
	t.Setenv("SNAP_NAME", "")
	flatpakInfo = filepath.Join(t.TempDir(), ".flatpak-info")
	os.WriteFile(flatpakInfo, []byte("[Application]\nname=dev.ciranda.myna\n"), 0o644)
	if h := sandboxFileHint("/home/ana/Downloads/a.mp4"); !strings.Contains(h, "--filesystem=/home/ana/Downloads:ro dev.ciranda.myna") {
		t.Fatalf("Flatpak: %q", h)
	}
}

func TestASnapsCommandIsInSnapBin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("snaps are Linux only")
	}
	old := snapBin
	snapBin = t.TempDir()
	t.Cleanup(func() { snapBin = old })
	e := cmdEnv{goos: "linux", exe: "myna-app.myna", home: "/home/ana", path: "/usr/bin", snap: true}
	if c := commandLine(e); c.OnPath || c.CanAdd || c.Path != e.exe || c.Alias != "sudo snap alias myna-app.myna myna" {
		t.Fatalf("without the alias: %+v", c)
	}
	if ch := commandLineCheck(e); ch.Status != "ok" || !strings.Contains(ch.Message, "Call it as myna-app.myna") || !strings.Contains(ch.Message, "sudo snap alias") {
		t.Fatalf("doctor: %+v", ch)
	}
	offerCommandLine(t.TempDir(), e, func(string, func()) { t.Error("a snap asked") }, nil)

	alias := filepath.Join(snapBin, "myna")
	// the snap myna of another publisher: its command links to snapd like every one in /snap/bin
	if err := os.Symlink("/usr/bin/snap", alias); err != nil {
		t.Fatal(err)
	}
	if c := commandLine(e); c.OnPath || c.Path != e.exe || c.Alias != "" || !c.Taken {
		t.Fatalf("another snap's myna counted: %+v", c)
	}
	if ch := commandLineCheck(e); ch.Status != "ok" || !strings.Contains(ch.Message, "Another snap owns the name myna") {
		t.Fatalf("doctor with another snap's myna: %+v", ch)
	}
	os.Remove(alias)
	if err := os.Symlink("myna-app.myna", alias); err != nil {
		t.Fatal(err)
	}
	if c := commandLine(e); !c.OnPath || c.Path != alias {
		t.Fatalf("with the alias: %+v", c)
	}
}

func TestAppImageCommandsStartInTheCallersFolder(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("AppImages are Linux only")
	}
	tmp := t.TempDir()
	appDir := func(name string) (exe, lib string) {
		usr := filepath.Join(tmp, name, "usr")
		for _, d := range []string{"bin", "lib"} {
			if err := os.MkdirAll(filepath.Join(usr, d), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		return filepath.Join(usr, "bin", "myna"), filepath.Join(usr, "lib")
	}
	mounted, mountedLib := appDir(".mount_MynaX")
	extracted, extractedLib := appDir("squashfs-root")
	link := filepath.Join(t.TempDir(), "lib")
	if err := os.Symlink(mountedLib, link); err != nil {
		t.Fatal(err)
	}
	owd := map[string]string{"OWD": "/home/ana/videos"}
	apprun := map[string]string{"OWD": "/home/ana/proj", "OLDPWD": "/home/ana/videos"}
	for _, c := range []struct {
		name, exe, wd string
		env           map[string]string
		want          string
	}{
		{"from its mount", mounted, mountedLib, owd, "/home/ana/videos"},
		{"from an extracted AppDir", extracted, extractedLib, owd, "/home/ana/videos"},
		{"usr/lib reached through a symlink", mounted, link, owd, "/home/ana/videos"},
		{"another AppDir's usr/lib", mounted, extractedLib, owd, ""},
		{"started without AppRun", mounted, tmp, owd, ""},
		{"the caller's folder after AppRun's cd", mounted, mountedLib, apprun, "/home/ana/videos"},
		{"an extracted AppDir from an editor's AppImage terminal", extracted, extractedLib, apprun, "/home/ana/videos"},
		{"no OWD", mounted, mountedLib, nil, ""},
	} {
		if got := startDir(c.exe, c.wd, func(k string) string { return c.env[k] }); got != c.want {
			t.Errorf("%s: start dir %q, want %q", c.name, got, c.want)
		}
	}
}
