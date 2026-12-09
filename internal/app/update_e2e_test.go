// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/updater"
)

// e2eTail ends the binary of the fake new version. It is made at run time so the test binary itself never holds it.
var e2eTail = strings.ToUpper("\nmyna-e2e-tail:")

// relaunchedByUpdate is the fake new version started by the updater after the swap: it writes its version where
// the test waits for it.
func relaunchedByUpdate() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	b, err := os.ReadFile(exe)
	if err != nil {
		return false
	}
	i := bytes.LastIndex(b[max(0, len(b)-4096):], []byte(e2eTail))
	if i < 0 {
		return false
	}
	var v struct{ Version, Marker string }
	if json.Unmarshal(b[max(0, len(b)-4096)+i+len(e2eTail):], &v) != nil || v.Marker == "" {
		return false
	}
	os.WriteFile(v.Marker, []byte(v.Version), 0o600)
	return true
}

// TestUpdateEndToEnd installs a copy of this test binary as Myna 0.1.0, refuses a release signed by another key,
// then updates to 0.1.1 from a fake GitHub release on 127.0.0.1: the updater's helper swaps the file (the .app on
// macOS) and starts the new version.
func TestUpdateEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("starts processes")
	}
	key := testKey(t)
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	dir := t.TempDir()
	pub := filepath.Join(dir, "update.pub")
	os.WriteFile(pub, updatePublicKey, 0o600)
	self, _ := os.Executable()
	old, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dir, "relaunched")
	tail, _ := json.Marshal(map[string]string{"version": "0.1.1", "marker": marker})
	next := append(append(bytes.Clone(old), e2eTail...), tail...)

	install := filepath.Join(dir, "install")
	var run, binary, name string
	var artifact []byte
	switch runtime.GOOS {
	case "darwin":
		app := filepath.Join(install, "Myna.app")
		binary = filepath.Join(app, "Contents", "MacOS", "myna")
		writeBundle(t, app, old)
		run, name, artifact = binary, "Myna-0.1.1-macos-universal.zip", zipBundle(t, next)
	case "windows":
		binary = filepath.Join(install, "myna.exe")
		os.MkdirAll(install, 0o755)
		os.WriteFile(binary, old, 0o755)
		run, name, artifact = binary, "Myna-0.1.1-windows-"+runtime.GOARCH+".zip", zipFiles(t, map[string][]byte{"myna.exe": next})
	default:
		binary = filepath.Join(install, "myna")
		os.MkdirAll(install, 0o755)
		os.WriteFile(binary, old, 0o755)
		run, name, artifact = binary, "Myna-0.1.1-linux-"+runtime.GOARCH+".AppImage", next
	}
	r := newRelease(t)
	child := func(mode string) string {
		cmd := exec.Command(run, "-test.run=^TestUpdateChild$", "-test.v", "-test.count=1")
		cmd.Env = append(os.Environ(), "MYNA_E2E_CHILD="+mode, "MYNA_UPDATE_URL="+r.url(), "MYNA_E2E_PUB="+pub)
		out, err := cmd.CombinedOutput()
		if err != nil || !bytes.Contains(out, []byte("--- PASS: TestUpdateChild")) {
			t.Fatalf("myna 0.1.0 (%s): %v\n%s", mode, err, out)
		}
		return string(out)
	}

	r.publish(t, "0.1.1", name, artifact, other)
	child("refused")
	if b, _ := os.ReadFile(binary); !bytes.Equal(b, old) {
		t.Fatal("a release signed by another key changed the installed Myna")
	}

	r.publish(t, "0.1.1", name, artifact, key)
	out := child("update")
	deadline := time.Now().Add(90 * time.Second)
	for {
		if b, err := os.ReadFile(marker); err == nil {
			if string(b) != "0.1.1" {
				t.Fatalf("the relaunched Myna says %q", b)
			}
			break
		}
		if time.Now().After(deadline) {
			logs, _ := filepath.Glob(filepath.Join(os.TempDir(), "wails-update-*.log"))
			var helper []byte
			for _, l := range logs {
				if b, _ := os.ReadFile(l); bytes.Contains(b, []byte(install)) {
					helper = b
				}
			}
			t.Fatalf("the new version never started\nchild:\n%s\nhelper:\n%s", out, helper)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if b, _ := os.ReadFile(binary); !bytes.Equal(b, next) {
		t.Fatal("the installed Myna is not the new version")
	}
	// Windows cannot delete the running executable, so the updater renames it aside and the next start removes it.
	for range 20 {
		if runtime.GOOS != "windows" {
			break
		}
		removeLeftovers(binary)
		if left, _ := os.ReadDir(install); len(left) == 1 {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	for range 50 {
		left, _ := filepath.Glob(filepath.Join(install, "*"))
		if len(left) == 1 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	left, _ := filepath.Glob(filepath.Join(install, "*"))
	t.Fatalf("the update left %q", left)
}

// TestUpdateChild is Myna 0.1.0 in TestUpdateEndToEnd.
func TestUpdateChild(t *testing.T) {
	mode := os.Getenv("MYNA_E2E_CHILD")
	if mode == "" {
		t.Skip("run by TestUpdateEndToEnd")
	}
	pub, err := os.ReadFile(os.Getenv("MYNA_E2E_PUB"))
	if err != nil {
		t.Fatal(err)
	}
	updatePublicKey, appVersion = pub, "0.1.0"
	host := &fakeHost{}
	s := newUpdateService(Install{Kind: "app", Name: "Downloaded app", SelfUpdate: true})
	s.emit = func(string, any) {}
	if err := s.init(updater.New(host), host.subscribe, updateURL()); err != nil {
		t.Fatal(err)
	}
	st := s.check(context.Background())
	if mode == "refused" {
		if st.State != "error" || st.Error != "Myna 0.1.1 did not pass its signature check, so Myna kept this version." {
			t.Fatalf("%+v", st)
		}
		return
	}
	if st.State != "ready" {
		t.Fatalf("%+v", st)
	}
	if st = s.Restart(); st.State != "restarting" || st.Error != "" || host.quits != 1 {
		t.Fatalf("%+v, %d quits", st, host.quits)
	}
}

func writeBundle(t *testing.T, app string, exe []byte) {
	t.Helper()
	for name, b := range bundleFiles(exe) {
		p := filepath.Join(app, filepath.FromSlash(strings.TrimPrefix(name, "Myna.app/")))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, b, 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func bundleFiles(exe []byte) map[string][]byte {
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleExecutable</key><string>myna</string>
<key>CFBundleIdentifier</key><string>dev.ciranda.myna.updatetest</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>LSUIElement</key><true/>
</dict></plist>
`
	return map[string][]byte{"Myna.app/Contents/Info.plist": []byte(plist), "Myna.app/Contents/MacOS/myna": exe}
}

func zipBundle(t *testing.T, exe []byte) []byte {
	return zipFiles(t, bundleFiles(exe))
}

func zipFiles(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	dirs := map[string]bool{}
	for name, b := range files {
		for d := filepath.ToSlash(filepath.Dir(name)); d != "."; d = filepath.ToSlash(filepath.Dir(d)) {
			if !dirs[d] {
				dirs[d] = true
				h := &zip.FileHeader{Name: d + "/"}
				h.SetMode(os.ModeDir | 0o755)
				w.CreateHeader(h)
			}
		}
		h := &zip.FileHeader{Name: name, Method: zip.Deflate}
		h.SetMode(0o755)
		f, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		f.Write(b)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
