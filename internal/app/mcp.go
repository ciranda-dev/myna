// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
)

// The MCP server speaks JSON-RPC over stdin and stdout, one message per line. It serves both eras of the protocol:
// 2026-07-28, where every request carries its version in _meta, and the initialize handshake of 2025-11-25 and
// before. Every call goes to the running Myna through the local channel, as origin mcp.
const mcpLatest = "2026-07-28"

var mcpVersions = []string{mcpLatest, "2025-11-25", "2025-06-18", "2025-03-26"}

const (
	metaVersion      = "io.modelcontextprotocol/protocolVersion"
	metaCapabilities = "io.modelcontextprotocol/clientCapabilities"
	metaClient       = "io.modelcontextprotocol/clientInfo"
	metaServer       = "io.modelcontextprotocol/serverInfo"
)

const mcpGuide = `# Myna for agents

Myna publishes a video, a set of pictures or, on Instagram, a carousel of videos to several accounts: YouTube, TikTok, LinkedIn, Instagram, Facebook Pages, Bluesky and X. It runs on the
owner's computer with the owner's accounts; you never see a key or a token.

1. list_accounts: destinations are written platform:account, such as youtube:Studio One.
2. get_platform_rules for each platform: title and description limits, options (fields), how it schedules.
3. validate_post until it answers valid, then create_post with an idempotencyKey (the same key never posts twice).
4. Your post waits for the owner's approval unless the account lets agents publish. Tell the owner, then
   wait_for_post. Never approve your own post unless the owner asked you to.
5. A follow-up (after, text with {link}) posts a link to the video on a text platform once the video is public.

Times are RFC 3339 with an offset. Native scheduling (YouTube) works with Myna closed; app-side scheduling
(TikTok) needs Myna open or myna serve running at the time. Media paths are absolute paths on this computer;
in the Flatpak, Myna reads only the Videos and Pictures folders unless the owner gives it another one, and the snap
cannot read /tmp.
Errors carry a code, a message and a hint that says what to change.
`

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type mcpServer struct {
	dir     string
	out     io.Writer
	wmu     sync.Mutex
	mu      sync.Mutex
	client  *ipcClient
	engine  *engine
	name    string
	legacy  string
	running map[string]context.CancelFunc
	work    sync.WaitGroup
}

func runMCP(ctx context.Context, dir string, in io.Reader, out io.Writer) error {
	m := &mcpServer{dir: dir, out: out, running: map[string]context.CancelFunc{}}
	ctx, cancel := context.WithCancel(ctx)
	defer func() {
		cancel()
		m.work.Wait()
		m.mu.Lock()
		m.drop()
		m.mu.Unlock()
	}()
	r := bufio.NewReaderSize(in, 1<<16)
	for {
		line, err := r.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			m.handle(ctx, line)
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func (m *mcpServer) drop() {
	if m.client != nil {
		m.client.close()
	}
	if m.engine != nil {
		m.engine.stop()
	}
	m.client, m.engine = nil, nil
}

func (m *mcpServer) send(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	m.wmu.Lock()
	defer m.wmu.Unlock()
	m.out.Write(append(b, '\n'))
}

func (m *mcpServer) reply(id json.RawMessage, result map[string]any, e *rpcError) {
	msg := map[string]any{"jsonrpc": "2.0", "id": id}
	if len(id) == 0 {
		msg["id"] = nil
	}
	if e != nil {
		msg["error"] = e
	} else {
		result["resultType"] = "complete"
		result["_meta"] = map[string]any{metaServer: serverInfo()}
		msg["result"] = result
	}
	m.send(msg)
}

func serverInfo() map[string]string {
	return map[string]string{"name": "myna", "title": "Myna", "version": appVersion}
}

func (m *mcpServer) handle(ctx context.Context, line []byte) {
	var msg rpcMessage
	if err := json.Unmarshal(line, &msg); err != nil {
		m.reply(nil, nil, &rpcError{Code: -32700, Message: "Parse error: send one JSON-RPC message per line"})
		return
	}
	notification := len(msg.ID) == 0 || string(msg.ID) == "null"
	if msg.JSONRPC != "2.0" || msg.Method == "" {
		if !notification && msg.Method == "" {
			return
		}
		m.reply(msg.ID, nil, &rpcError{Code: -32600, Message: "Invalid request: jsonrpc must be 2.0 and method is required"})
		return
	}
	var params struct {
		Meta map[string]json.RawMessage `json:"_meta"`
	}
	json.Unmarshal(msg.Params, &params)
	if notification {
		if msg.Method == "notifications/cancelled" {
			var p struct {
				RequestID json.RawMessage `json:"requestId"`
			}
			json.Unmarshal(msg.Params, &p)
			m.mu.Lock()
			if stop := m.running[string(p.RequestID)]; stop != nil {
				stop()
			}
			m.mu.Unlock()
		}
		return
	}
	var version string
	json.Unmarshal(params.Meta[metaVersion], &version)
	var client struct {
		Name string `json:"name"`
	}
	json.Unmarshal(params.Meta[metaClient], &client)
	switch {
	case msg.Method == "initialize":
		m.initialize(msg)
		return
	case version != "":
		if !slices.Contains(mcpVersions, version) {
			m.reply(msg.ID, nil, &rpcError{Code: -32022, Message: "Unsupported protocol version",
				Data: map[string]any{"supported": mcpVersions, "requested": version}})
			return
		}
		if version == mcpLatest && params.Meta[metaCapabilities] == nil {
			m.reply(msg.ID, nil, &rpcError{Code: -32602, Message: "Invalid params: _meta needs " + metaCapabilities})
			return
		}
	case m.legacy == "":
		m.reply(msg.ID, nil, &rpcError{Code: -32602, Message: "Invalid params: _meta needs " + metaVersion +
			" (supported: " + strings.Join(mcpVersions, ", ") + "), or start with initialize",
			Data: map[string]any{"supported": mcpVersions}})
		return
	}
	if client.Name != "" {
		m.mu.Lock()
		m.name = cmp.Or(m.name, client.Name)
		m.mu.Unlock()
	}
	legacy := version == "" || version != mcpLatest
	switch msg.Method {
	case "server/discover":
		m.reply(msg.ID, map[string]any{"supportedVersions": mcpVersions, "capabilities": capabilities(), "instructions": mcpGuide}, nil)
	case "ping":
		m.reply(msg.ID, map[string]any{}, nil)
	case "tools/list":
		m.reply(msg.ID, map[string]any{"tools": toolList()}, nil)
	case "resources/templates/list":
		m.reply(msg.ID, map[string]any{"resourceTemplates": []any{}}, nil)
	case "tools/call", "resources/list", "resources/read":
		ctx, stop := context.WithCancel(ctx)
		key := string(msg.ID)
		m.mu.Lock()
		m.running[key] = stop
		m.mu.Unlock()
		m.work.Go(func() {
			defer func() {
				stop()
				m.mu.Lock()
				delete(m.running, key)
				m.mu.Unlock()
			}()
			var result map[string]any
			var e *rpcError
			switch msg.Method {
			case "tools/call":
				result, e = m.callTool(ctx, msg.Params)
			case "resources/list":
				result, e = m.resources(ctx)
			default:
				result, e = m.readResource(ctx, msg.Params, legacy)
			}
			if ctx.Err() == nil {
				m.reply(msg.ID, result, e)
			}
		})
	default:
		m.reply(msg.ID, nil, &rpcError{Code: -32601, Message: "Method not found: " + msg.Method})
	}
}

func capabilities() map[string]any {
	return map[string]any{"tools": map[string]any{}, "resources": map[string]any{}}
}

func (m *mcpServer) initialize(msg rpcMessage) {
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
		ClientInfo      struct {
			Name string `json:"name"`
		} `json:"clientInfo"`
	}
	json.Unmarshal(msg.Params, &p)
	version := p.ProtocolVersion
	if version == mcpLatest || !slices.Contains(mcpVersions, version) {
		version = mcpVersions[1]
	}
	m.mu.Lock()
	m.legacy = version
	m.name = cmp.Or(p.ClientInfo.Name, m.name)
	m.mu.Unlock()
	m.reply(msg.ID, map[string]any{"protocolVersion": version, "capabilities": capabilities(),
		"serverInfo": serverInfo(), "instructions": mcpGuide}, nil)
}

// call reaches Myna, starting it without a window when it is closed. A lost connection (the window took over)
// is dropped, so the next call connects again.
func (m *mcpServer) call(ctx context.Context, method string, params any, progress func(json.RawMessage)) (json.RawMessage, error) {
	m.mu.Lock()
	if m.client == nil {
		c, e, err := connect(m.dir, OriginMCP, cmp.Or(m.name, "mcp"), true)
		if err != nil {
			m.mu.Unlock()
			return nil, err
		}
		m.client, m.engine = c, e
	}
	c := m.client
	m.mu.Unlock()
	raw, err := c.call(ctx, method, params, progress)
	if errors.Is(err, errDisconnected) {
		m.mu.Lock()
		if m.client == c {
			m.drop()
		}
		m.mu.Unlock()
	}
	return raw, err
}

type mcpTool struct {
	Name        string
	Title       string
	Description string
	Method      string
	// Wrap names the parameter of the method that takes the arguments as they are, such as "post".
	Wrap        string
	Input       map[string]any
	ReadOnly    bool
	Destructive bool
	Idempotent  bool
}

func toolList() []map[string]any {
	out := make([]map[string]any, len(mcpTools))
	for i, t := range mcpTools {
		ann := map[string]any{"title": t.Title, "readOnlyHint": t.ReadOnly, "openWorldHint": !t.ReadOnly}
		if !t.ReadOnly {
			ann["destructiveHint"], ann["idempotentHint"] = t.Destructive, t.Idempotent
		}
		out[i] = map[string]any{"name": t.Name, "title": t.Title, "description": t.Description, "inputSchema": t.Input, "annotations": ann}
	}
	return out
}

func (m *mcpServer) callTool(ctx context.Context, raw json.RawMessage) (map[string]any, *rpcError) {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
		Meta      struct {
			ProgressToken json.RawMessage `json:"progressToken"`
		} `json:"_meta"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, &rpcError{Code: -32602, Message: "Invalid params: " + err.Error()}
	}
	i := slices.IndexFunc(mcpTools, func(t mcpTool) bool { return t.Name == p.Name })
	if i < 0 {
		return nil, &rpcError{Code: -32602, Message: "Unknown tool: " + p.Name}
	}
	t := mcpTools[i]
	args := json.RawMessage(bytes.TrimSpace(p.Arguments))
	if len(args) == 0 {
		args = json.RawMessage("{}")
	}
	var params any = args
	if t.Wrap != "" {
		params = map[string]json.RawMessage{t.Wrap: args}
	}
	var progress func(json.RawMessage)
	if len(p.Meta.ProgressToken) > 0 {
		token, n := p.Meta.ProgressToken, 0
		progress = func(b json.RawMessage) {
			var pr waitProgress
			json.Unmarshal(b, &pr)
			n++
			m.send(map[string]any{"jsonrpc": "2.0", "method": "notifications/progress",
				"params": map[string]any{"progressToken": token, "progress": n, "message": pr.Message}})
		}
	}
	out, err := m.call(ctx, t.Method, params, progress)
	if err != nil {
		w := toWire(err)
		var text strings.Builder
		fmt.Fprintf(&text, "%s: %s\n", w.Code, w.Message)
		printProblems(&text, w)
		if w.Hint != "" {
			text.WriteString("What to do: " + w.Hint + "\n")
		}
		return map[string]any{"content": []any{map[string]string{"type": "text", "text": text.String()}},
			"structuredContent": map[string]any{"error": w}, "isError": true}, nil
	}
	return map[string]any{"content": []any{map[string]string{"type": "text", "text": string(out)}},
		"structuredContent": out, "isError": false}, nil
}

func (m *mcpServer) resources(ctx context.Context) (map[string]any, *rpcError) {
	list := []any{map[string]any{"uri": "myna://guide", "name": "guide", "title": "How to use Myna",
		"description": "The short guide for agents: the order of calls, approval, scheduling.", "mimeType": "text/markdown"}}
	raw, err := m.call(ctx, "platform.rules", map[string]string{}, nil)
	if err != nil {
		return nil, &rpcError{Code: -32603, Message: "Internal error: " + toWire(err).Message}
	}
	var v struct{ Platforms []platformRules }
	json.Unmarshal(raw, &v)
	for _, p := range v.Platforms {
		list = append(list, map[string]any{"uri": "myna://platforms/" + p.ID, "name": p.ID, "title": p.Name + " rules",
			"description": "What " + p.Name + " takes: limits, options and how it schedules.", "mimeType": "application/json"})
	}
	return map[string]any{"resources": list}, nil
}

func (m *mcpServer) readResource(ctx context.Context, raw json.RawMessage, legacy bool) (map[string]any, *rpcError) {
	var p struct {
		URI string `json:"uri"`
	}
	json.Unmarshal(raw, &p)
	notFound := &rpcError{Code: -32602, Message: "Resource not found: " + p.URI, Data: map[string]string{"uri": p.URI}}
	if legacy {
		notFound.Code = -32002
	}
	text, mime := "", "application/json"
	switch id, ok := strings.CutPrefix(p.URI, "myna://platforms/"); {
	case p.URI == "myna://guide":
		text, mime = mcpGuide, "text/markdown"
	case ok && id != "":
		out, err := m.call(ctx, "platform.rules", map[string]string{"platform": id}, nil)
		if err != nil {
			return nil, notFound
		}
		text = string(out)
	default:
		return nil, notFound
	}
	return map[string]any{"contents": []any{map[string]string{"uri": p.URI, "mimeType": mime, "text": text}}}, nil
}

func obj(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }

func strs(desc string) map[string]any {
	return map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": desc}
}

func when(desc string) map[string]any {
	return map[string]any{"type": "string", "format": "date-time", "description": desc}
}

func targetSchema() map[string]any {
	return obj(map[string]any{
		"id":        map[string]any{"type": "string", "pattern": "^[a-z0-9-]+$", "description": "Your name for this destination, unique in the post, such as youtube or linkedin. Follow-ups point to it with after. Empty: named after the platform."},
		"accountId": str("The account: platform:account (its name, ID or channel ID, such as youtube:Studio One), the platform alone when it has one account, or an ID from list_accounts."),
		"options": map[string]any{"type": "object", "additionalProperties": true,
			"description": "Platform options by key, from get_platform_rules (fields). Missing ones take their default."},
		"title":       str("This destination's title; empty uses the post's."),
		"description": str("This destination's description; empty uses the post's."),
		"scheduleAt":  when("When it goes public, RFC 3339 with an offset; empty uses the post's. Not for follow-ups."),
		"after":       str("Makes it a follow-up: the id of the destination of this post it follows. Only on platforms that post text alone."),
		"text":        str("The follow-up's text. Variables: {link} {title} {account} {platform} of the followed post."),
		"delay":       map[string]any{"type": "integer", "minimum": 0, "description": "Follow-up: minutes after the followed post is public."},
	}, "accountId")
}

func postSchema() map[string]any {
	return obj(map[string]any{
		"media":          map[string]any{"type": "array", "minItems": 1, "items": map[string]any{"type": "string"}, "description": "Absolute paths on this computer: one video (2 to 20 for an Instagram carousel, in order), or pictures."},
		"title":          str("The title every destination uses unless it has its own."),
		"description":    str("The description every destination uses unless it has its own."),
		"tags":           strs("Tags without #; platforms that show hashtags add them to the text."),
		"language":       str("The language of the title and description, such as en or pt-BR."),
		"scheduleAt":     when("When it goes public, RFC 3339 with an offset, such as 2026-12-24T18:00:00+04:00. Empty: now."),
		"thumbnail":      str("Absolute path of a JPEG or PNG, for every destination whose platform takes a thumbnail."),
		"idempotencyKey": str("Any unique string. Sending the same key again within 7 days returns the first post instead of making a second one. Always set it."),
		"targets":        map[string]any{"type": "array", "minItems": 1, "items": targetSchema(), "description": "The destinations, each with its account and options."},
	}, "media", "targets")
}

func scheduleSchema() map[string]any {
	return obj(map[string]any{
		"mode":   map[string]any{"type": "string", "enum": []string{"interval", "daily", "slots", "manual"}, "description": "interval: start, then every N minutes. daily: the times of day from start's date. slots: each account's next free posting slot. manual: one time per item."},
		"zone":   str("IANA time zone of start and times, such as Asia/Dubai."),
		"start":  when("The first time (interval) or the first day (daily)."),
		"every":  map[string]any{"type": "integer", "minimum": 1, "description": "interval: minutes between items."},
		"times":  map[string]any{"type": "array", "items": map[string]any{"type": "string", "pattern": "^[0-2][0-9]:[0-5][0-9]$"}, "description": "daily: times of day such as 09:00."},
		"manual": map[string]any{"type": "array", "items": map[string]any{"type": []string{"string", "null"}, "format": "date-time"}, "description": "manual: one time per item, null for now."},
	}, "mode")
}

func batchSchema() map[string]any {
	return obj(map[string]any{
		"name":     str("A name the owner recognises."),
		"items":    map[string]any{"type": "array", "minItems": 1, "items": postSchema(), "description": "The posts, as in create_post."},
		"schedule": scheduleSchema(),
	}, "items")
}

var mcpTools = []mcpTool{
	{Name: "list_accounts", Title: "List accounts", Method: "accounts.list", ReadOnly: true, Input: obj(map[string]any{}),
		Description: "The owner's connected accounts: platform, name, status (ok, expiresSoon, needsReconnect) and whether agents may post on it without approval. Use platform:name as the destination."},
	{Name: "get_platform_rules", Title: "Platform rules", Method: "platform.rules", ReadOnly: true,
		Input:       obj(map[string]any{"platform": str("A platform ID such as youtube; empty for every platform.")}),
		Description: "What a platform takes: media kinds, file types and size, the most pictures in a post, the shortest and longest video, title and description limits, forbidden characters, every option (fields with type, choices and default), how it schedules (native: the platform publishes at the time even with Myna closed; app: Myna must be running at the time; none) and whether it can be a follow-up (text)."},
	{Name: "validate_post", Title: "Validate a post", Method: "post.validate", Wrap: "post", ReadOnly: true, Input: postSchema(),
		Description: "Checks a post without creating it and returns every problem per destination (target, field, code, message) and how each destination will go out. Call it until valid is true, then create_post."},
	{Name: "preview_schedule", Title: "Preview the schedule", Method: "schedule.preview", ReadOnly: true,
		Input:       obj(map[string]any{"post": postSchema(), "batch": batchSchema()}),
		Description: "When and how each destination goes out: give a post (plans with a sentence each) or a batch (the time of each item and destination)."},
	{Name: "create_post", Title: "Create a post", Method: "post.create", Wrap: "post", Input: postSchema(),
		Description: "Creates a post: one video or pictures to one or more destinations, each with its own options and time, and follow-ups that post the link on a text platform once the video is public. It waits for the owner's approval unless every account lets agents publish (awaitingApproval says so). Set idempotencyKey so a retry never posts twice."},
	{Name: "create_batch", Title: "Create a batch", Method: "batch.create", Wrap: "batch", Input: batchSchema(),
		Description: "Creates many posts at once, spread by a schedule. Every item is checked first: with any problem nothing is created and each item's problems are returned."},
	{Name: "import_batch", Title: "Import a batch", Method: "batch.import",
		Input: obj(map[string]any{
			"path":         str("Absolute path of a JSON file (one post or a list) or a folder (upload.json, or videos with a <name>.json beside each)."),
			"destinations": strs("platform:account destinations for the items that name none."),
			"publish":      map[string]any{"type": "boolean", "description": "false (default): only read and check the items. true: create the batch when no item has a problem."},
			"name":         str("The batch name; default the folder or file name."),
			"schedule":     scheduleSchema(),
		}, "path"),
		Description: "Reads posts from a file or folder and shows each item with its problems and the fields Myna does not use. With publish true it creates the batch, which waits for approval like create_post."},
	{Name: "list_posts", Title: "List posts", Method: "posts.list", ReadOnly: true,
		Input: obj(map[string]any{
			"search":    str("Words that must all be in the title, description, tags, file names, account names or platforms; case and accents are ignored, like the search in Myna's window."),
			"status":    str("A post or destination status: waiting, scheduled, uploading, processing, posting, published, draft, failed, blocked, cancelled, partlyDone, done."),
			"platform":  str("A platform ID."),
			"accountId": str("platform:account or an account ID."),
			"batchId":   str("A batch ID."),
			"origin":    map[string]any{"type": "string", "enum": []string{"window", "cli", "mcp", "import", "platform"}},
			"approval":  map[string]any{"type": "string", "enum": []string{"approved", "awaiting", "rejected"}},
			"from":      when("Created at or after."),
			"to":        when("Created at or before."),
			"limit":     map[string]any{"type": "integer", "minimum": 1, "maximum": 500, "description": "Default 50; more is true when more match."},
		}),
		Description: "Posts, newest first, filtered by every field given."},
	{Name: "get_stats", Title: "Get stats", Method: "stats", ReadOnly: true,
		Input: obj(map[string]any{
			"refresh":   map[string]any{"type": "boolean", "description": "Read the platforms first (a few seconds); default false gives what Myna read last, at most a few hours old."},
			"accountId": str("platform:account or an account ID; empty for every account."),
		}),
		Description: "Numbers of every account (followers, views, videos) and every published video (views, likes, comments, reposts; watch time when YouTube Analytics is allowed), most viewed first, with growth after 1h, 24h, 7d and 28d, and totals by post tag (use a tag such as recipe-a to compare kinds of video). gives lists the numbers each account has; missing lists those that need a permission the owner gives in the window (code stats_not_allowed), which is not an error."},
	{Name: "get_post", Title: "Get a post", Method: "post.get", ReadOnly: true, Input: obj(map[string]any{"id": str("The post ID.")}, "id"),
		Description: "A post with each destination's status, progress, link, note (a plain sentence on what happened or what to do) and history."},
	{Name: "wait_for_post", Title: "Wait for a post", Method: "post.wait", ReadOnly: true,
		Input:       obj(map[string]any{"id": str("The post ID."), "timeout": map[string]any{"type": "integer", "minimum": 1, "maximum": 86400, "description": "Seconds, default 600."}}, "id"),
		Description: "Waits until every destination has finished (published, draft, failed, blocked or cancelled) or the timeout, sending progress notifications when the request has a progressToken. settled and timedOut tell which; next says what to do."},
	{Name: "retry", Title: "Retry", Method: "post.retry", Idempotent: true,
		Input:       obj(map[string]any{"id": str("The post ID."), "target": str("One destination ID; empty retries every failed one.")}, "id"),
		Description: "Retries failed destinations (or a cancelled one by its target). Change what the note says first when it names something to fix."},
	{Name: "cancel", Title: "Cancel", Method: "post.cancel", Destructive: true, Idempotent: true,
		Input:       obj(map[string]any{"id": str("The post ID."), "target": str("One destination ID; empty cancels every destination not finished.")}, "id"),
		Description: "Stops destinations that have not finished. A video YouTube already holds for a time is unscheduled and stays private there; a post Facebook holds is deleted there."},
	{Name: "reschedule", Title: "Reschedule", Method: "post.reschedule", Destructive: true,
		Input: obj(map[string]any{"id": str("The post ID."), "target": str("One destination ID; empty moves every destination not sent yet."),
			"at": str("The new time, RFC 3339 with the owner's offset, at least a minute ahead.")}, "id", "at"),
		Description: "Moves destinations that have not gone out to a new time, on the platform too when it holds them (YouTube, Facebook). On Facebook a video or Reel, or a feed post moved to less than 1 hour or more than 28 days ahead, is deleted there and sent again at the new time, from the computer that made it."},
	{Name: "approve", Title: "Approve", Method: "post.approve", Idempotent: true,
		Input: obj(map[string]any{"ids": map[string]any{"type": "array", "minItems": 1, "items": map[string]any{"type": "string"}, "description": "Post IDs."},
			"sendNow": map[string]any{"type": "boolean", "description": "Post now the destinations whose time has passed."}}, "ids"),
		Description: "Approves posts waiting for approval so they go out. Works only when the owner let agents approve in Myna; otherwise the owner approves in the window. Only approve when the owner asked you to."},
	{Name: "reject", Title: "Reject", Method: "post.reject", Destructive: true, Idempotent: true,
		Input:       obj(map[string]any{"ids": map[string]any{"type": "array", "minItems": 1, "items": map[string]any{"type": "string"}, "description": "Post IDs."}}, "ids"),
		Description: "Rejects posts waiting for approval: they never go out."},
}
