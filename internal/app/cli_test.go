// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func runJSON(t *testing.T, dir, stdin string, args ...string) (int, map[string]any) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := runCLI(dir, append(args, "--json"), strings.NewReader(stdin), &out, &errOut)
	var v map[string]any
	if err := json.Unmarshal(out.Bytes(), &v); err != nil {
		t.Fatalf("myna %s: not JSON: %q %q", strings.Join(args, " "), out.String(), errOut.String())
	}
	return code, v
}

func errorCode(v map[string]any) string {
	e, _ := v["error"].(map[string]any)
	s, _ := e["code"].(string)
	return s
}

func buildPost(t *testing.T, stdin string, args ...string) (agentPost, error) {
	t.Helper()
	c := &cli{dir: t.TempDir(), stdin: strings.NewReader(stdin), name: "post create"}
	var f postFlags
	fs := c.flags()
	f.register(fs)
	media, err := c.parse(fs, args, 0, -1)
	if err != nil {
		return agentPost{}, err
	}
	return f.build(c, fs, media)
}

func TestPostFlagsMakeThePost(t *testing.T) {
	p, err := buildPost(t, "", "clip.mp4", "--title", "New video", "--to", "youtube:Studio One", "--to", "tiktok",
		"--tags", "go,dev tools", "--tag", "#cli", "--at", "2026-12-24T18:00:00+04:00", "--language", "en",
		"--follow-up", "linkedin:Daniel=New: {link}", "--follow-delay", "10", "--option", "youtube.privacyStatus=unlisted",
		"--option", "youtube.selfDeclaredMadeForKids=false", "--option", "tiktok-x.k=v", "--idempotency-key", "k1", "--json")
	if err == nil || !strings.Contains(err.Error(), "no destination is \"tiktok-x\"") {
		t.Fatalf("an option for no destination: %v", err)
	}
	p, err = buildPost(t, "", "clip.mp4", "--title", "New video", "--to", "youtube:Studio One", "--to", "tiktok,youtube:Other",
		"--tags", "go,dev tools", "--tag", "#cli", "--at", "2026-12-24T18:00:00+04:00", "--language", "en",
		"--follow-up", "linkedin:Daniel=New: {link}", "--follow-delay", "10", "--option", "youtube.privacyStatus=unlisted",
		"--option", "youtube-2.selfDeclaredMadeForKids=true", "--thumbnail", "cover.png", "--idempotency-key", "k1")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Media) != 1 || !filepath.IsAbs(p.Media[0]) || filepath.Base(p.Media[0]) != "clip.mp4" || !filepath.IsAbs(p.Thumbnail) {
		t.Fatalf("paths %v %q", p.Media, p.Thumbnail)
	}
	if p.Title != "New video" || p.Language != "en" || p.IdempotencyKey != "k1" || strings.Join(p.Tags, "|") != "go|dev tools|#cli" {
		t.Fatalf("fields %+v", p.NewPost)
	}
	if want := time.Date(2026, 12, 24, 14, 0, 0, 0, time.UTC); p.ScheduleAt == nil || !p.ScheduleAt.Equal(want) {
		t.Fatalf("time %v", p.ScheduleAt)
	}
	var got []string
	for _, tg := range p.Targets {
		got = append(got, tg.ID+"="+tg.AccountID+">"+tg.After)
	}
	if strings.Join(got, " ") != "youtube=youtube:Studio One> tiktok=tiktok> youtube-2=youtube:Other> linkedin=linkedin:Daniel>youtube" {
		t.Fatalf("targets %v", got)
	}
	fu := p.Targets[3]
	if fu.Text != "New: {link}" || fu.Delay != 10 {
		t.Fatalf("follow-up %+v", fu)
	}
	if p.Targets[0].Options["privacyStatus"] != "unlisted" || p.Targets[2].Options["privacyStatus"] != "unlisted" ||
		p.Targets[2].Options["selfDeclaredMadeForKids"] != true || p.Targets[0].Options["selfDeclaredMadeForKids"] != nil || p.Targets[1].Options != nil {
		t.Fatalf("options %v %v %v", p.Targets[0].Options, p.Targets[1].Options, p.Targets[2].Options)
	}
}

func TestPostFlagsGoOverTheDocument(t *testing.T) {
	doc := `{"media": ["/v/a.mp4"], "title": "From file", "description": "Kept", "targets": [{"id": "yt", "accountId": "youtube"}]}`
	p, err := buildPost(t, doc, "--file", "-", "--title", "From flag", "--to", "tiktok", "--option", "yt.privacyStatus=private")
	if err != nil {
		t.Fatal(err)
	}
	if p.Title != "From flag" || p.Description != "Kept" || p.Media[0] != abs("/v/a.mp4") || len(p.Targets) != 2 || p.Targets[0].Options["privacyStatus"] != "private" {
		t.Fatalf("post %+v", p)
	}
	if _, err := buildPost(t, `{"media": [], "titel": "x"}`, "--file", "-"); err == nil || !strings.Contains(err.Error(), "titel") {
		t.Fatalf("an unknown field: %v", err)
	}
}

func TestUsageErrors(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{
		{"nothing"},
		{"posts"},
		{"posts", "show", "x"},
		{"posts", "get"},
		{"posts", "wait", "a", "b"},
		{"posts", "list", "--from", "yesterday"},
		{"post", "create", "--at", "tomorrow"},
		{"post", "create", "--follow-up", "linkedin"},
		{"post", "create", "--follow-up", "linkedin=hi"},
		{"post", "create", "--to", "youtube", "--option", "privacy=public"},
		{"post", "create", "--file", filepath.Join(dir, "missing.json")},
		{"batch", "create"},
		{"batch", "import"},
		{"approve"},
		{"accounts", "list", "--bogus"},
	} {
		code, v := runJSON(t, dir, "", args...)
		if code != 2 || errorCode(v) != "usage" {
			t.Errorf("myna %s: exit %d, %v", strings.Join(args, " "), code, v)
		}
	}
}

func TestHelpAndInstall(t *testing.T) {
	var out bytes.Buffer
	if code := runCLI(t.TempDir(), []string{"help"}, nil, &out, &out); code != 0 || !strings.Contains(out.String(), "Exit codes") {
		t.Fatalf("help: %d %s", code, out.String())
	}
	out.Reset()
	if code := runCLI(t.TempDir(), []string{"posts", "list", "--help"}, nil, &out, &out); code != 0 || !strings.Contains(out.String(), "Usage") {
		t.Fatalf("--help: %d %s", code, out.String())
	}
	for _, arg := range []string{"version", "--version"} {
		out.Reset()
		if code := runCLI(t.TempDir(), []string{arg}, nil, &out, &out); code != 0 || out.String() != "myna "+appVersion+"\n" {
			t.Fatalf("%s: %d %q", arg, code, out.String())
		}
	}
	if code, v := runJSON(t, t.TempDir(), "", "version"); code != 0 || v["version"] != appVersion {
		t.Fatalf("version --json: %d %v", code, v)
	}
	code, v := runJSON(t, t.TempDir(), "", "mcp", "install")
	cmd, _ := v["command"].(string)
	if code != 0 || !strings.HasPrefix(cmd, "claude mcp add myna -- ") || !strings.HasSuffix(cmd, " mcp") {
		t.Fatalf("install: %d %v", code, v)
	}
	for _, c := range []struct{ goos, in, want string }{
		{"darwin", "/Applications/Myna.app/Contents/MacOS/myna", "/Applications/Myna.app/Contents/MacOS/myna"},
		{"linux", "/home/me/My Apps/myna", "'/home/me/My Apps/myna'"},
		{"linux", "it's", `'it'\''s'`},
		{"windows", `C:\Program Files\Ciranda\Myna\myna.exe`, `"C:\Program Files\Ciranda\Myna\myna.exe"`},
	} {
		if got := shellQuote(c.goos, c.in); got != c.want {
			t.Errorf("shellQuote(%s, %s) = %s, want %s", c.goos, c.in, got, c.want)
		}
	}
}

func TestInstallInsideAnAppImage(t *testing.T) {
	t.Setenv("APPIMAGE", "/home/me/Apps/Myna.AppImage")
	code, v := runJSON(t, t.TempDir(), "", "mcp", "install")
	if cmd, _ := v["command"].(string); code != 0 || cmd != "claude mcp add myna -- /home/me/Apps/Myna.AppImage mcp" {
		t.Fatalf("install: %d %v", code, v)
	}
}

func TestInstallInsideASnap(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("snaps are Linux only")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// started from the terminal of an AppImage editor, which passes APPIMAGE on
	t.Setenv("APPIMAGE", "/home/ana/Editor.AppImage")
	t.Setenv("SNAP_INSTANCE_NAME", "myna-app")
	t.Setenv("SNAP", filepath.Dir(exe))
	code, v := runJSON(t, t.TempDir(), "", "mcp", "install")
	if cmd, _ := v["command"].(string); code != 0 || cmd != "claude mcp add myna -- myna-app.myna mcp" {
		t.Fatalf("install: %d %v", code, v)
	}
	if e, err := hostCmdEnv(); err != nil || !e.snap || e.exe != "myna-app.myna" {
		t.Fatalf("inside the snap: %+v %v", e, err)
	}
	// started from a terminal of another snap, which passes its SNAP variables on
	t.Setenv("SNAP_INSTANCE_NAME", "code")
	t.Setenv("SNAP", "/snap/code/200")
	code, v = runJSON(t, t.TempDir(), "", "mcp", "install")
	if cmd, _ := v["command"].(string); code != 0 || strings.Contains(cmd, "/snap/") {
		t.Fatalf("install from another snap: %d %v", code, v)
	}
	if e, err := hostCmdEnv(); err != nil || e.snap {
		t.Fatalf("from another snap: %+v %v", e, err)
	}
}

func TestExitCodes(t *testing.T) {
	for code, want := range map[string]int{
		"usage": 2, "approval_not_allowed": 3, "needs_approval": 3, "past_times": 3, "not_found": 4,
		"account_needs_reconnect": 5, "account_removed": 5, "invalid_post": 6, "invalid_batch": 6, "failed": 1,
		"rate_limited": 1, "timeout": 1,
	} {
		if got := exitCode(&wireError{Code: code}); got != want {
			t.Errorf("%s: %d, want %d", code, got, want)
		}
	}
	reconnect := &wireError{Code: "invalid_post", Problems: []Problem{{Code: "title_too_long"}, {Code: "account_needs_reconnect"}}}
	if exitCode(reconnect) != 5 {
		t.Error("a post whose account needs reconnecting")
	}
}

func TestIsCommand(t *testing.T) {
	for _, arg := range []string{"accounts", "posts", "post", "validate", "mcp", "serve", "doctor", "help", "approve", "version", "--version"} {
		if !isCommand(arg) {
			t.Errorf("%s is a command", arg)
		}
	}
	for _, arg := range []string{"", "-psn_0_12345", "--disable-gpu", "myna"} {
		if isCommand(arg) {
			t.Errorf("%s opens the window", arg)
		}
	}
}
