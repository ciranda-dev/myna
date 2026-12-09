// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// CommandLine says whether `myna` runs in a terminal without its full path: Settings > Agents and myna doctor.
type CommandLine struct {
	OnPath bool   `json:"onPath"`
	Path   string `json:"path"`
	CanAdd bool   `json:"canAdd"`
	// Linked: the link is there, but its folder is not on the PATH yet (~/.local/bin until the next login on some Linux)
	Linked bool `json:"linked"`
	// Flatpak: myna is inside the sandbox, run from the computer's terminals with flatpak run
	Flatpak bool `json:"flatpak"`
	// Alias is the command that makes a snap's myna-app.myna answer to myna, while the name is free
	Alias string `json:"alias"`
	// Taken: another snap owns the name myna
	Taken bool `json:"taken"`
}

type cmdEnv struct {
	goos, exe, home, path string
	appImage, snap        bool
	// flatpak is the app id in a Flatpak, whose /app/bin/myna exists only inside its sandbox
	flatpak string
}

func hostCmdEnv() (cmdEnv, error) {
	exe, err := executablePath()
	if err != nil {
		return cmdEnv{}, err
	}
	home, _ := os.UserHomeDir()
	return cmdEnv{goos: runtime.GOOS, exe: exe, home: home, path: os.Getenv("PATH"), appImage: os.Getenv("APPIMAGE") != "",
		// a snap's command is a name, never a path
		snap: !filepath.IsAbs(exe), flatpak: flatpakID()}, nil
}

// flatpakInfo is in every Flatpak sandbox.
var flatpakInfo = "/.flatpak-info"

// flatpakValue reads key from /.flatpak-info, "" outside a Flatpak.
func flatpakValue(key string) string {
	b, err := os.ReadFile(flatpakInfo)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, key+"="); ok {
			return strings.TrimSpace(v)
		}
	}
	log.Printf("myna: %s has no %s", flatpakInfo, key)
	return ""
}

// flatpakID is the app id when Myna runs in a Flatpak, else "".
func flatpakID() string {
	return flatpakValue("name")
}

// agentPID tells this process apart in Settings > Agents. Every flatpak run is pid 2 of its own sandbox, so there it is
// the sandbox's instance id, a random number.
func agentPID() int {
	if id, err := strconv.ParseUint(flatpakValue("instance-id"), 10, 32); err == nil {
		return int(id)
	}
	return os.Getpid()
}

// sandboxFileHint says how to show a Flatpak or the snap a file it cannot see.
func sandboxFileHint(path string) string {
	if id := flatpakID(); id != "" {
		return " In the Flatpak, Myna sees only your Videos and Pictures folders. To let it read this one, run flatpak override --user --filesystem=" +
			filepath.Dir(path) + ":ro " + id + " and restart Myna."
	}
	if os.Getenv("SNAP_NAME") == "myna-app" {
		return " The snap has its own /tmp and cannot read folders starting with a dot in your home: put the file in your home folder, or for a drive run sudo snap connect myna-app:removable-media."
	}
	return ""
}

// argv runs this copy of myna from the computer's terminals.
func (e cmdEnv) argv() []string {
	if e.flatpak != "" {
		return []string{"flatpak", "run", "--command=myna", e.flatpak}
	}
	return []string{e.exe}
}

// cli is argv as one line, what Settings > Agents and myna doctor show.
func (e cmdEnv) cli() string {
	return strings.Join(e.argv(), " ")
}

// link is where Myna puts `myna` itself: /usr/local/bin for the Mac app, ~/.local/bin for an AppImage. The .deb, .rpm and
// the Windows installer put it on the PATH when they install, so there it is "".
func (e cmdEnv) link() string {
	switch {
	case e.goos == "darwin" && macApp(e.exe):
		return "/usr/local/bin/myna"
	case e.goos == "linux" && e.appImage && e.home != "":
		return filepath.Join(e.home, ".local", "bin", "myna")
	}
	return ""
}

// macApp is a bundle that stays where it is: not run from the disk image, nor from the random copy Gatekeeper makes, nor
// the build of `wails3 dev`.
func macApp(exe string) bool {
	return strings.HasSuffix(path.Dir(exe), ".app/Contents/MacOS") && !strings.HasSuffix(path.Dir(exe), ".dev.app/Contents/MacOS") &&
		!strings.HasPrefix(exe, "/Volumes/") && !strings.Contains(exe, "/AppTranslocation/")
}

var homebrewLink = "/opt/homebrew/bin/myna"

func commandLine(e cmdEnv) CommandLine {
	// /app/bin, where a Flatpak's myna is, is on the sandbox's PATH only
	if e.flatpak != "" {
		return CommandLine{Flatpak: true}
	}
	// snapd puts the snap's command in /snap/bin, and `myna` there only with the alias (sudo snap alias myna-app.myna myna).
	// snap-confine leaves /snap/bin out of the snap's own PATH, while the shells of a system with snapd have it.
	if e.snap {
		alias := filepath.Join(snapBin, "myna")
		t, err := os.Readlink(alias)
		switch {
		case err == nil && t == e.exe:
			return CommandLine{OnPath: true, Path: alias}
		case err == nil:
			return CommandLine{Path: e.exe, Taken: true}
		case errors.Is(err, fs.ErrNotExist):
			return CommandLine{Path: e.exe, Alias: "sudo snap alias " + e.exe + " myna"}
		}
		log.Printf("myna: %v", err)
		return CommandLine{Path: e.exe}
	}
	link := e.link()
	c := CommandLine{Path: link, CanAdd: link != ""}
	if link != "" && sameFile(link, e.exe) {
		// the Mac app's own PATH never has /usr/local/bin, while every terminal does
		c.OnPath = e.goos == "darwin" || inPath(e.path, filepath.Dir(link))
		c.Linked = !c.OnPath
		return c
	}
	// Homebrew's cask links its own; the app's PATH does not have /opt/homebrew/bin
	if e.goos == "darwin" && sameFile(homebrewLink, e.exe) {
		return CommandLine{OnPath: true, Path: homebrewLink}
	}
	name := "myna"
	if e.goos == "windows" {
		name = "myna.exe"
	}
	for _, d := range filepath.SplitList(e.path) {
		if p := filepath.Join(d, name); d != "" && sameFile(p, e.exe) {
			return CommandLine{OnPath: true, Path: p}
		}
	}
	return c
}

func inPath(path, dir string) bool {
	for _, d := range filepath.SplitList(path) {
		if d != "" && filepath.Clean(d) == dir {
			return true
		}
	}
	return false
}

func sameFile(a, b string) bool {
	fa, err := os.Stat(a)
	if err != nil {
		return false
	}
	fb, err := os.Stat(b)
	return err == nil && os.SameFile(fa, fb)
}

// addCommandLine links `myna` to this copy. On a Mac whose /usr/local/bin the person cannot write, admin asks for the
// administrator's password.
func addCommandLine(e cmdEnv, admin func(exe, link string) error) error {
	link := e.link()
	if link == "" {
		return codeErr("invalid_state", "this copy of Myna cannot put myna on the PATH by itself")
	}
	if err := freeLink(link); err != nil {
		return err
	}
	err := symlink(e.exe, link)
	if err == nil || e.goos != "darwin" || !errors.Is(err, fs.ErrPermission) {
		return err
	}
	return admin(e.exe, link)
}

// freeLink refuses to replace a file that is not a link: another program called myna may live there.
func freeLink(link string) error {
	fi, err := os.Lstat(link)
	if err != nil || fi.Mode()&fs.ModeSymlink != 0 {
		return nil
	}
	return codeErr("invalid_state", fmt.Sprintf("%s is another program, so Myna left it as it is", link))
}

func symlink(target, link string) error {
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		return err
	}
	tmp := link + ".new"
	os.Remove(tmp)
	if err := os.Symlink(target, tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, link); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

const adminLinkScript = `on run argv
do shell script "mkdir -p /usr/local/bin && ln -sfh " & quoted form of item 1 of argv & " " & quoted form of item 2 of argv with prompt "Myna wants to add the myna command to your terminal, so agents and scripts can run it." with administrator privileges
end run`

// adminLink asks macOS for the administrator's password, as the system does for any app. Cancel is not an error.
func adminLink(exe, link string) error {
	out, err := exec.Command("osascript", "-e", adminLinkScript, exe, link).CombinedOutput()
	if err == nil || strings.Contains(string(out), "(-128)") {
		return nil
	}
	return fmt.Errorf("adding myna to /usr/local/bin: %s", strings.TrimSpace(string(out)))
}

const cmdOfferedFile = "command-line-offered"

// offerCommandLine asks once, on the first run of the Mac app or an AppImage, to put myna on the PATH. On a Mac the ask
// is the system's administrator prompt (admin); elsewhere ask shows a question and calls yes when the person says yes.
func offerCommandLine(dir string, e cmdEnv, ask func(text string, yes func()), admin func(exe, link string) error) {
	defer report("offering the command line")
	marker := filepath.Join(dir, cmdOfferedFile)
	if fileExists(marker) {
		return
	}
	c := commandLine(e)
	if c.OnPath || c.Linked || !c.CanAdd {
		return
	}
	if err := writeFile(marker, nil); err != nil {
		return
	}
	if e.goos == "darwin" {
		err := freeLink(c.Path)
		if err == nil {
			err = admin(e.exe, c.Path)
		}
		if err != nil {
			log.Printf("myna: putting myna on the PATH: %v", err)
		}
		return
	}
	ask("Myna links "+c.Path+" to this AppImage, so you, your agents and your scripts can run myna in any terminal.", func() {
		if err := addCommandLine(e, admin); err != nil {
			log.Printf("myna: putting myna on the PATH: %v", err)
		}
	})
}

// AddCommandLine puts myna on the PATH from Settings > Agents.
func (s *PostService) AddCommandLine() (CommandLine, error) {
	e, err := hostCmdEnv()
	if err != nil {
		return CommandLine{}, err
	}
	err = addCommandLine(e, adminLink)
	return commandLine(e), err
}

// keyringCheck says whether the snap may reach the keyring, a plug snapd does not connect by itself.
func keyringCheck() *check {
	err := exec.Command("snapctl", "is-connected", "password-manager-service").Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return &check{"keyring", "fail", "Myna cannot reach the keyring. The owner runs: sudo snap connect " + os.Getenv("SNAP_INSTANCE_NAME") + ":password-manager-service"}
	}
	return nil
}
