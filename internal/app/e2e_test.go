// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type mcpPeer struct {
	t    *testing.T
	in   *os.File
	out  *os.File
	read *bufio.Scanner
	next int
}

// startMCP runs the MCP server on real pipes, as Claude Code runs it.
func startMCP(t *testing.T, dir string) *mcpPeer {
	t.Helper()
	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- runMCP(context.Background(), dir, inR, outW)
		outW.Close()
	}()
	t.Cleanup(func() {
		inW.Close()
		if err := <-done; err != nil {
			t.Error(err)
		}
		inR.Close()
		outR.Close()
	})
	sc := bufio.NewScanner(outR)
	sc.Buffer(make([]byte, 1<<20), maxFrame)
	return &mcpPeer{t: t, in: inW, out: outR, read: sc}
}

type rpcAnswer struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params map[string]any  `json:"params"`
	Result map[string]any  `json:"result"`
	Error  *rpcError       `json:"error"`
}

func (m *mcpPeer) send(v any) {
	m.t.Helper()
	b, _ := json.Marshal(v)
	if _, err := m.in.Write(append(b, '\n')); err != nil {
		m.t.Fatal(err)
	}
}

// request sends a request and reads until its answer; note sees each notification on the way.
func (m *mcpPeer) request(method string, params any, note func(rpcAnswer)) rpcAnswer {
	m.t.Helper()
	m.next++
	id := m.next
	m.send(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	for {
		m.out.SetReadDeadline(time.Now().Add(20 * time.Second))
		if !m.read.Scan() {
			m.t.Fatalf("%s: no answer: %v", method, m.read.Err())
		}
		var a rpcAnswer
		if err := json.Unmarshal(m.read.Bytes(), &a); err != nil {
			m.t.Fatalf("%s: %q is not JSON-RPC", method, m.read.Text())
		}
		if a.Method != "" {
			if note != nil {
				note(a)
			}
			continue
		}
		if string(a.ID) != fmt.Sprint(id) {
			m.t.Fatalf("%s: answer to %s", method, a.ID)
		}
		return a
	}
}

func (m *mcpPeer) tool(name string, args any, meta map[string]any, note func(rpcAnswer)) (map[string]any, bool) {
	m.t.Helper()
	params := map[string]any{"name": name, "arguments": args}
	if meta != nil {
		params["_meta"] = meta
	}
	a := m.request("tools/call", params, note)
	if a.Error != nil {
		m.t.Fatalf("%s: %+v", name, a.Error)
	}
	content, _ := a.Result["content"].([]any)
	if len(content) == 0 {
		m.t.Fatalf("%s: no content", name)
	}
	v, _ := a.Result["structuredContent"].(map[string]any)
	isErr, _ := a.Result["isError"].(bool)
	return v, isErr
}

func dig(v any, path ...string) any {
	for _, p := range path {
		m, _ := v.(map[string]any)
		v = m[p]
	}
	return v
}

var modern = map[string]any{metaVersion: mcpLatest, metaCapabilities: map[string]any{}, metaClient: map[string]any{"name": "test-agent", "version": "1"}}

func TestAgentEndToEnd(t *testing.T) {
	h, _, dir := startTestEngine(t)
	m := startMCP(t, dir)

	init := m.request("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "claude-code", "version": "2"}}, nil)
	if init.Error != nil || init.Result["protocolVersion"] != "2025-11-25" || dig(init.Result, "serverInfo", "name") != "myna" ||
		dig(init.Result, "serverInfo", "version") != appVersion {
		t.Fatalf("initialize %+v", init)
	}
	m.send(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})

	tools := m.request("tools/list", map[string]any{}, nil)
	list, _ := tools.Result["tools"].([]any)
	var names []string
	for _, x := range list {
		names = append(names, dig(x, "name").(string))
		if dig(x, "inputSchema", "type") != "object" || dig(x, "annotations", "readOnlyHint") == nil {
			t.Fatalf("tool %v", x)
		}
	}
	want := []string{"list_accounts", "get_platform_rules", "validate_post", "preview_schedule", "create_post", "create_batch",
		"import_batch", "list_posts", "get_stats", "get_post", "wait_for_post", "retry", "cancel", "reschedule", "approve", "reject"}
	if !slices.Equal(names, want) {
		t.Fatalf("tools %v", names)
	}

	post := map[string]any{"media": []string{h.media}, "title": "Hello", "idempotencyKey": "k-1",
		"targets": []any{map[string]any{"accountId": "vid", "options": map[string]any{"privacy": "public"}}}}
	bad, isErr := m.tool("validate_post", map[string]any{"media": []string{h.media}, "targets": []any{map[string]any{"accountId": "vid:Nobody"}}}, nil, nil)
	problems, _ := bad["problems"].([]any)
	if isErr || bad["valid"] != false || len(problems) == 0 || !strings.Contains(fmt.Sprint(problems), "vid:Acct a-vid") {
		t.Fatalf("validate %v", bad)
	}
	created, isErr := m.tool("create_post", post, nil, nil)
	id, _ := dig(created, "post", "id").(string)
	if isErr || created["awaitingApproval"] != true || dig(created, "post", "approval", "state") != ApprovalAwaiting || dig(created, "post", "origin") != OriginMCP {
		t.Fatalf("create %v", created)
	}

	refused, isErr := m.tool("approve", map[string]any{"ids": []string{id}}, nil, nil)
	if !isErr || dig(refused, "error", "code") != "approval_not_allowed" || dig(refused, "error", "hint") == "" {
		t.Fatalf("approve without leave %v", refused)
	}
	if code, v := runJSON(t, dir, "", "approve", id); code != 3 || errorCode(v) != "approval_not_allowed" {
		t.Fatalf("cli approve %d %v", code, v)
	}
	if err := h.posts.SetAgentsMayApprove(true); err != nil {
		t.Fatal(err)
	}
	release := h.hold()
	approved, isErr := m.tool("approve", map[string]any{"ids": []string{id}}, nil, nil)
	if isErr || dig(approved, "results") == nil || fmt.Sprint(dig(approved, "results")) != fmt.Sprintf("[map[postId:%s result:done]]", id) {
		t.Fatalf("approve %v", approved)
	}

	var notes []rpcAnswer
	waited, isErr := m.tool("wait_for_post", map[string]any{"id": id, "timeout": 30}, map[string]any{"progressToken": "p-1"}, func(a rpcAnswer) {
		notes = append(notes, a)
		if len(notes) == 1 {
			release()
		}
	})
	if isErr || waited["settled"] != true || dig(waited, "post", "status") != "done" || dig(waited, "post", "approval", "by") != OriginMCP {
		t.Fatalf("wait %v", waited)
	}
	if len(notes) == 0 || notes[0].Method != "notifications/progress" || notes[0].Params["progressToken"] != "p-1" {
		t.Fatalf("progress %v", notes)
	}
	for i := 1; i < len(notes); i++ {
		if notes[i].Params["progress"].(float64) <= notes[i-1].Params["progress"].(float64) {
			t.Fatalf("progress does not grow: %v", notes)
		}
	}

	again, isErr := m.tool("create_post", post, nil, nil)
	if isErr || dig(again, "post", "id") != id {
		t.Fatalf("the same idempotency key made another post: %v", again)
	}

	if code, v := runJSON(t, dir, "", "posts", "wait", id, "--timeout", "5"); code != 0 || v["settled"] != true {
		t.Fatalf("cli wait %d %v", code, v)
	}
	if code, v := runJSON(t, dir, "", "posts", "get", "nope"); code != 4 || errorCode(v) != "not_found" {
		t.Fatalf("cli get %d %v", code, v)
	}
	for search, n := range map[string]int{"HÉLLO": 1, "hello acct": 1, "goodbye": 0} {
		found, isErr := m.tool("list_posts", map[string]any{"search": search}, nil, nil)
		if posts, _ := found["posts"].([]any); isErr || len(posts) != n {
			t.Fatalf("list_posts search %q: %v", search, found)
		}
	}
	agents := m.request("tools/call", map[string]any{"name": "list_posts", "arguments": map[string]any{"origin": "mcp"}}, nil)
	if n := len(dig(agents.Result, "structuredContent", "posts").([]any)); n != 1 {
		t.Fatalf("%d posts by the MCP server", n)
	}
	if code, v := runJSON(t, dir, "", "agents"); code != 0 || !strings.Contains(fmt.Sprint(v["agents"]), "claude-code") ||
		!strings.Contains(fmt.Sprint(v["activity"]), "post.approve") {
		t.Fatalf("agents %v", v)
	}
}

func TestCommandLineFlow(t *testing.T) {
	h, _, dir := startTestEngine(t)
	code, v := runJSON(t, dir, "", "validate", h.media, "--to", "vid", "--title", strings.Repeat("x", 101))
	if code != 6 || v["valid"] != false || !strings.Contains(fmt.Sprint(v["problems"]), "title_too_long") {
		t.Fatalf("validate %d %v", code, v)
	}
	code, v = runJSON(t, dir, "", "post", "create", h.media, "--to", "vid:Nobody", "--title", "Hi")
	if code != 6 || errorCode(v) != "invalid_post" || !strings.Contains(fmt.Sprint(dig(v, "error", "problems")), "one of: vid:Acct a-vid") {
		t.Fatalf("unknown account %d %v", code, v)
	}
	code, v = runJSON(t, dir, "", "post", "create", h.media, "--to", "vid", "--title", "Hi", "--follow-up", "txt:Acct a-txt=New {link}")
	if code != 3 || v["awaitingApproval"] != true || !strings.Contains(v["next"].(string), "myna posts wait") {
		t.Fatalf("create %d %v", code, v)
	}
	id := dig(v, "post", "id").(string)
	if code, v := runJSON(t, dir, "", "posts", "wait", id, "--timeout", "1"); code != 3 || v["timedOut"] != true {
		t.Fatalf("waiting for approval %d %v", code, v)
	}
	if code, v := runJSON(t, dir, "", "reject", id); code != 0 || !strings.Contains(fmt.Sprint(v["results"]), "done") {
		t.Fatalf("reject %d %v", code, v)
	}
	if code, v := runJSON(t, dir, "", "posts", "list", "--approval", "rejected", "--account", "vid"); code != 0 || len(v["posts"].([]any)) != 1 {
		t.Fatalf("list %d %v", code, v)
	}
	if code, v := runJSON(t, dir, "", "posts", "cancel", id); code != 1 || errorCode(v) != "invalid_state" {
		t.Fatalf("cancel a rejected post %d %v", code, v)
	}
	folder := t.TempDir()
	os.WriteFile(filepath.Join(folder, "short.mp4"), tinyMP4(1080, 1920, false, false, false), 0o600)
	os.WriteFile(filepath.Join(folder, "short.json"), []byte(`{"title": "From the folder", "tags": ["go"]}`), 0o600)
	code, v = runJSON(t, dir, "", "batch", "import", folder, "--to", "vid")
	if code != 0 || v["batch"] != nil || dig(v["items"].([]any)[0], "post", "title") != "From the folder" {
		t.Fatalf("import preview %d %v", code, v)
	}
	code, v = runJSON(t, dir, "", "batch", "import", folder, "--to", "vid", "--publish", "--every", "60", "--start", "2030-01-01T09:00:00Z")
	if code != 3 || dig(v, "batch", "name") != filepath.Base(folder) || v["awaitingApproval"] != true {
		t.Fatalf("import %d %v", code, v)
	}
	for _, c := range []struct {
		args []string
		n    int
	}{
		{[]string{"--search", "from THE fólder"}, 1},
		{[]string{"--search", "#go"}, 1},
		{[]string{"--search", "acct a-vid"}, 2},
		{[]string{"--search", "hi", "--approval", "rejected"}, 1},
		{[]string{"--search", "from", "--account", "vid"}, 1},
		{[]string{"--search", "folder", "--approval", "rejected"}, 0},
		{[]string{"--search", "nothing like this"}, 0},
	} {
		code, v := runJSON(t, dir, "", append([]string{"posts", "list"}, c.args...)...)
		if posts, _ := v["posts"].([]any); code != 0 || len(posts) != c.n {
			t.Fatalf("posts list %v: %d %v", c.args, code, v)
		}
	}
	if code, v := runJSON(t, dir, "", "doctor"); code != 0 || v["owner"] != "serve" {
		t.Fatalf("doctor %d %v", code, v)
	}
	h.store.Put("account/a-app", Account{ID: "a-app", Platform: "app", Name: "Acct a-app"})
	if code, _ := runJSON(t, dir, "", "doctor"); code != 5 {
		t.Fatalf("doctor with an account to reconnect: %d", code)
	}
}

func TestMCPModernRequests(t *testing.T) {
	_, _, dir := startTestEngine(t)
	m := startMCP(t, dir)
	if a := m.request("tools/list", map[string]any{}, nil); a.Error == nil || a.Error.Code != -32602 {
		t.Fatalf("no version: %+v", a)
	}
	d := m.request("server/discover", map[string]any{"_meta": modern}, nil)
	if d.Error != nil || !strings.Contains(fmt.Sprint(d.Result["supportedVersions"]), mcpLatest) || d.Result["resultType"] != "complete" ||
		dig(d.Result, "_meta", metaServer, "name") != "myna" {
		t.Fatalf("discover %+v", d)
	}
	old := map[string]any{metaVersion: "1900-01-01", metaCapabilities: map[string]any{}}
	if a := m.request("tools/list", map[string]any{"_meta": old}, nil); a.Error == nil || a.Error.Code != -32022 || !strings.Contains(fmt.Sprint(a.Error.Data), mcpLatest) {
		t.Fatalf("unsupported version: %+v", a)
	}
	if a := m.request("tools/list", map[string]any{"_meta": map[string]any{metaVersion: mcpLatest}}, nil); a.Error == nil || a.Error.Code != -32602 {
		t.Fatalf("no capabilities: %+v", a)
	}
	a := m.request("tools/call", map[string]any{"_meta": modern, "name": "list_accounts", "arguments": map[string]any{}}, nil)
	if a.Error != nil || len(dig(a.Result, "structuredContent", "accounts").([]any)) != 4 {
		t.Fatalf("list_accounts %+v", a)
	}
	if a := m.request("tools/call", map[string]any{"_meta": modern, "name": "post_everything"}, nil); a.Error == nil || a.Error.Code != -32602 {
		t.Fatalf("unknown tool %+v", a)
	}
	a = m.request("tools/call", map[string]any{"_meta": modern, "name": "get_post", "arguments": map[string]any{"postId": "x"}}, nil)
	if dig(a.Result, "isError") != true || !strings.Contains(fmt.Sprint(dig(a.Result, "content")), "bad_request") {
		t.Fatalf("wrong arguments %+v", a)
	}
	res := m.request("resources/list", map[string]any{"_meta": modern}, nil)
	if !strings.Contains(fmt.Sprint(res.Result["resources"]), "myna://platforms/youtube") {
		t.Fatalf("resources %+v", res)
	}
	g := m.request("resources/read", map[string]any{"_meta": modern, "uri": "myna://guide"}, nil)
	if !strings.Contains(fmt.Sprint(g.Result["contents"]), "wait_for_post") {
		t.Fatalf("guide %+v", g)
	}
	r := m.request("resources/read", map[string]any{"_meta": modern, "uri": "myna://platforms/youtube"}, nil)
	if !strings.Contains(fmt.Sprint(r.Result["contents"]), "privacyStatus") {
		t.Fatalf("youtube rules %+v", r)
	}
	if a := m.request("resources/read", map[string]any{"_meta": modern, "uri": "myna://nothing"}, nil); a.Error == nil || a.Error.Code != -32602 {
		t.Fatalf("missing resource %+v", a)
	}
	if a := m.request("tools/destroy", map[string]any{"_meta": modern}, nil); a.Error == nil || a.Error.Code != -32601 {
		t.Fatalf("unknown method %+v", a)
	}
}

var update = flag.Bool("update", false, "rewrite testdata/cli-shapes.txt")

// shape lists every path of a JSON value with its type, so a renamed or removed field shows in the diff.
func shape(path string, v any, out map[string]bool) {
	switch v := v.(type) {
	case map[string]any:
		if len(v) == 0 {
			out[path+": {}"] = true
		}
		for k, x := range v {
			shape(path+"."+k, x, out)
		}
	case []any:
		if len(v) == 0 {
			out[path+": []"] = true
		}
		for _, x := range v {
			shape(path+"[]", x, out)
		}
	case string:
		out[path+": string"] = true
	case float64:
		out[path+": number"] = true
	case bool:
		out[path+": bool"] = true
	case nil:
		out[path+": null"] = true
	}
}

func TestJSONShapes(t *testing.T) {
	h, _, dir := startTestEngine(t)
	r := newRelease(t)
	r.publish(t, "99.0.0", "myna-99.0.0.bin", []byte("new"), testKey(t))
	t.Setenv("MYNA_UPDATE_URL", r.url())
	batch := filepath.Join(t.TempDir(), "batch.json")
	b, _ := json.Marshal(agentBatch{Name: "Week", Items: []agentPost{{NewPost: NewPost{Media: []string{h.media}, Title: "One",
		Targets: []Target{{ID: "v", AccountID: "vid"}}}}}})
	os.WriteFile(batch, b, 0o600)
	var id string
	var got []string
	for _, args := range [][]string{
		{"accounts", "list"},
		{"platforms", "schema", "vid"},
		{"validate", h.media, "--to", "vid", "--title", "Hi"},
		{"validate", h.media, "--to", "vid"},
		{"schedule", "preview", h.media, "--to", "vid", "--at", "2030-01-01T10:00:00Z"},
		{"schedule", "preview", "--batch", batch},
		{"post", "create", h.media, "--to", "vid", "--title", "Hi"},
		{"batch", "create", "--file", batch},
		{"posts", "list", "--batch", "none"},
		{"posts", "get", "ID"},
		{"posts", "wait", "ID", "--timeout", "1"},
		{"approve", "ID"},
		{"reject", "ID"},
		{"doctor"},
		{"relay", "show"},
		{"stats"},
		{"post", "create", "--to", "vid"},
		{"update", "check"},
	} {
		for i, a := range args {
			if a == "ID" {
				args[i] = id
			}
		}
		code, v := runJSON(t, dir, "", args...)
		if args[0] == "post" && code == 3 {
			id = dig(v, "post", "id").(string)
		}
		paths := map[string]bool{}
		shape("", v, paths)
		lines := make([]string, 0, len(paths))
		for p := range paths {
			lines = append(lines, p)
		}
		slices.Sort(lines)
		got = append(got, fmt.Sprintf("## myna %s --json (exit %d)", strings.Join(args, " "), code))
		got = append(got, lines...)
	}
	text := strings.ReplaceAll(strings.Join(got, "\n")+"\n", h.media, "MEDIA")
	text = strings.ReplaceAll(text, id, "ID")
	text = strings.ReplaceAll(text, batch, "BATCH")
	golden := filepath.Join("testdata", "cli-shapes.txt")
	if *update {
		os.MkdirAll("testdata", 0o755)
		if err := os.WriteFile(golden, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v (run go test -run TestJSONShapes -update)", err)
	}
	if string(want) != text {
		t.Fatalf("the JSON shapes changed; if on purpose, run go test -run TestJSONShapes -update and note it in docs/agents.md\n%s", text)
	}
}
