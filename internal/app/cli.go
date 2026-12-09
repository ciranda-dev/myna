// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/ciranda-dev/myna/internal/filelock"
)

const cliUsage = `Myna publishes and schedules a video on several platforms. These commands talk to the
running Myna; when it is closed they start it without a window for the command.

Usage: myna <command> [flags]

  accounts list                       connected accounts and their health
  platforms schema [PLATFORM]         limits, options and scheduling of each platform
  validate [post flags]               every problem of a post, per destination, posting nothing
  schedule preview [post flags]       when and how each destination goes out
  schedule preview --batch FILE|-     the times of a batch
  post create [post flags]            create a post (an agent's post waits for approval)
  batch create --file FILE|-          create a batch: {"name", "items": [post...], "schedule"}
  batch import PATH [--to DEST]...    read a JSON file or a folder; --publish creates the batch
        [--publish] [--name N] [--zone Z] [--start T] [--every MIN | --times 09:00,18:00 | --slots]
  posts list [--search TEXT] [--status S] [--platform P] [--account DEST] [--batch ID]
        [--origin O] [--approval A] [--from T] [--to T] [--limit 50]
  posts get ID
  posts wait ID [--timeout 600]       until every destination has finished, or the timeout
  posts retry ID [--target T]         the failed destinations, or one
  posts cancel ID [--target T]        the destinations not finished, or one
  posts reschedule ID --at TIME       a new time for the destinations not sent yet [--target T]
  stats [--refresh] [--account DEST]  views, likes and comments of every account and video, and by tag
  approve ID... [--send-now]          only when the owner lets agents approve
  reject ID...
  agents                              agents connected now and what they did
  doctor                              is Myna running, are the accounts healthy, can the devices connect, is myna on the PATH
  relay show                          your own relay, how it is doing, and your devices' keys for its list
  relay set ADDRESS [KEY]             use your own kolo-relay (host:port@key, or host:port and the key) on all your devices
  relay test [ADDRESS [KEY]]          check that a relay answers with that key (the saved one by default)
  relay remove                        stop using the relay on all your devices
  mcp                                 the MCP server, on stdin and stdout
  mcp install                         print the command that registers it in Claude Code
  serve                               keep Myna running without a window (for app-side schedules)
  update check                        is there a new Myna; the open Myna also gets it ready
  update install                      install it and restart Myna, once no upload or send is under way
  version                             the version of this Myna (also --version)

Post flags:
  MEDIA... or --media PATH            one video (several for an Instagram carousel), or pictures
  --to platform:account               a destination, repeatable (account: name, ID or channel ID)
  --title T --description T --description-file PATH --tags a,b --language en
  --at 2026-12-24T18:00:00+04:00      when it goes public (RFC 3339)
  --follow-up platform:account=TEXT   post TEXT once the first destination is public ({link} {title} {account} {platform})
  --follow-delay MINUTES
  --option DEST.KEY=VALUE             a platform option; DEST is a destination ID or a platform (youtube.privacyStatus=unlisted)
  --thumbnail PATH --idempotency-key KEY
  --file PATH|-                       a JSON post (docs/agents.md); flags override it

Every command takes --json for a stable JSON answer on stdout; errors are {"error": {code, message, hint, problems}}.
Exit codes: 0 ok, 1 error, 2 usage, 3 needs approval, 4 not found, 5 account needs reconnect, 6 validation failed.
`

var cliGroups = map[string][]string{
	"accounts":  {"list"},
	"platforms": {"schema"},
	"schedule":  {"preview"},
	"post":      {"create"},
	"batch":     {"create", "import"},
	"posts":     {"list", "get", "wait", "retry", "cancel", "reschedule"},
	"mcp":       {"install"},
	"update":    {"check", "install"},
	"relay":     {"show", "set", "test", "remove"},
}

var cliCommands = map[string]func(c *cli, args []string) int{
	"accounts list":    (*cli).accounts,
	"platforms schema": (*cli).schema,
	"validate":         (*cli).validate,
	"schedule preview": (*cli).preview,
	"post create":      (*cli).create,
	"batch create":     (*cli).batchCreate,
	"batch import":     (*cli).batchImport,
	"posts list":       (*cli).list,
	"posts get":        (*cli).get,
	"posts wait":       (*cli).wait,
	"posts retry":      (*cli).change,
	"posts cancel":     (*cli).change,
	"posts reschedule": (*cli).change,
	"stats":            (*cli).stats,
	"approve":          (*cli).decide,
	"reject":           (*cli).decide,
	"agents":           (*cli).agents,
	"doctor":           (*cli).doctor,
	"mcp":              (*cli).mcp,
	"mcp install":      (*cli).mcpInstall,
	"serve":            (*cli).serve,
	"update check":     (*cli).updateCheck,
	"update install":   (*cli).updateInstall,
	"relay show":       (*cli).relay,
	"relay set":        (*cli).relay,
	"relay test":       (*cli).relay,
	"relay remove":     (*cli).relay,
	"version":          (*cli).version,
}

// isCommand tells the app binary to run a command instead of the window.
func isCommand(arg string) bool {
	_, group := cliGroups[arg]
	_, ok := cliCommands[arg]
	return ok || group || arg == "help" || arg == "--help" || arg == "-h" || arg == "--version"
}

type cli struct {
	dir    string
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer
	ctx    context.Context
	name   string
	json   bool
	client *ipcClient
	engine *engine
}

func runCLI(dir string, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	c := &cli{dir: dir, stdin: stdin, stdout: stdout, stderr: stderr, ctx: ctx}
	defer func() {
		if c.client != nil {
			c.client.close()
		}
		if c.engine != nil {
			c.engine.stop()
		}
	}()
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprint(stdout, cliUsage)
		return 0
	}
	c.name, args = args[0], args[1:]
	if c.name == "--version" {
		c.name = "version"
	}
	c.json = slices.Contains(args, "--json")
	if subs, ok := cliGroups[c.name]; ok && len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		c.name, args = c.name+" "+args[0], args[1:]
		if _, ok := cliCommands[c.name]; !ok {
			return c.fail(usage("%s takes %s", strings.Fields(c.name)[0], strings.Join(subs, ", ")))
		}
	}
	cmd, ok := cliCommands[c.name]
	if !ok {
		if subs, group := cliGroups[c.name]; group {
			return c.fail(usage("%s takes %s", c.name, strings.Join(subs, ", ")))
		}
		return c.fail(usage("there is no command %q", c.name))
	}
	return cmd(c, args)
}

func usage(format string, a ...any) error {
	return codeErr("usage", fmt.Sprintf(format, a...))
}

var errHelp = errors.New("help")

func (c *cli) flags() *flag.FlagSet {
	fs := flag.NewFlagSet("myna "+c.name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.BoolVar(&c.json, "json", c.json, "")
	return fs
}

// parse reads flags anywhere among the arguments and checks how many arguments are left.
func (c *cli) parse(fs *flag.FlagSet, args []string, least, most int) ([]string, error) {
	var rest []string
	for {
		if err := fs.Parse(args); errors.Is(err, flag.ErrHelp) {
			return nil, errHelp
		} else if err != nil {
			return nil, usage("%s", err)
		}
		args = fs.Args()
		if len(args) == 0 {
			break
		}
		rest, args = append(rest, args[0]), args[1:]
	}
	switch {
	case len(rest) < least:
		return nil, usage("myna %s needs %d argument(s)", c.name, least)
	case most >= 0 && len(rest) > most:
		return nil, usage("myna %s takes %d argument(s), not %q", c.name, most, strings.Join(rest, " "))
	}
	return rest, nil
}

func (c *cli) call(method string, params any, progress func(json.RawMessage)) (json.RawMessage, error) {
	if c.client == nil {
		cl, e, err := connect(c.dir, OriginCLI, "myna "+c.name, false)
		if err != nil {
			return nil, err
		}
		c.client, c.engine = cl, e
		if e != nil && !c.json {
			fmt.Fprintln(c.stderr, "Myna is not open: it runs without a window for this command.")
		}
	}
	return c.client.call(c.ctx, method, params, progress)
}

// fail prints an error and gives its exit code.
func (c *cli) fail(err error) int {
	if errors.Is(err, errHelp) {
		fmt.Fprint(c.stdout, cliUsage)
		return 0
	}
	w := toWire(err)
	if c.json {
		c.print(map[string]*wireError{"error": w})
	} else {
		fmt.Fprintln(c.stderr, "myna: "+w.Message)
		printProblems(c.stderr, w)
		if w.Hint != "" {
			fmt.Fprintln(c.stderr, w.Hint)
		}
	}
	return exitCode(w)
}

func printProblems(out io.Writer, w *wireError) {
	for _, p := range w.Problems {
		fmt.Fprintf(out, "  %s: %s\n", cmp.Or(p.Target, "post"), p.Message)
	}
	for _, it := range w.Items {
		for _, p := range it.Problems {
			fmt.Fprintf(out, "  item %d, %s: %s\n", it.Index+1, cmp.Or(p.Target, "post"), p.Message)
		}
	}
}

func exitCode(w *wireError) int {
	switch w.Code {
	case "usage":
		return 2
	case "needs_approval", "approval_not_allowed", "past_times":
		return 3
	case "not_found":
		return 4
	case "account_needs_reconnect", "account_expires_first", "account_removed":
		return 5
	case "invalid_post", "invalid_batch":
		problems := w.Problems
		for _, it := range w.Items {
			problems = append(problems, it.Problems...)
		}
		for _, p := range problems {
			if p.Code == "account_needs_reconnect" || p.Code == "account_expires_first" {
				return 5
			}
		}
		return 6
	}
	return 1
}

func (c *cli) print(v any) {
	b, _ := json.MarshalIndent(v, "", "  ")
	c.stdout.Write(append(b, '\n'))
}

// done shows an answer: the JSON as it came with --json, otherwise the human text.
func (c *cli) done(raw json.RawMessage, v any, code int, human func(w io.Writer)) int {
	if c.json {
		var buf bytes.Buffer
		json.Indent(&buf, raw, "", "  ")
		buf.WriteByte('\n')
		c.stdout.Write(buf.Bytes())
		return code
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return c.fail(err)
	}
	tw := tabwriter.NewWriter(c.stdout, 0, 4, 2, ' ', 0)
	human(tw)
	tw.Flush()
	return code
}

type listFlag []string

func (l *listFlag) String() string { return strings.Join(*l, ",") }

func (l *listFlag) Set(v string) error {
	*l = append(*l, v)
	return nil
}

// split reads repeated flags that may also hold comma-separated values.
func (l listFlag) split() []string {
	var out []string
	for _, v := range l {
		for _, s := range strings.Split(v, ",") {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

type postFlags struct {
	file, title, description, descriptionFile, language, at, idem, thumbnail string
	media, to, tags, follow, options                                         listFlag
	delay                                                                    int
	set                                                                      map[string]bool
}

func (f *postFlags) register(fs *flag.FlagSet) {
	fs.StringVar(&f.file, "file", "", "")
	fs.StringVar(&f.title, "title", "", "")
	fs.StringVar(&f.description, "description", "", "")
	fs.StringVar(&f.descriptionFile, "description-file", "", "")
	fs.StringVar(&f.language, "language", "", "")
	fs.StringVar(&f.at, "at", "", "")
	fs.StringVar(&f.idem, "idempotency-key", "", "")
	fs.StringVar(&f.thumbnail, "thumbnail", "", "")
	fs.Var(&f.media, "media", "")
	fs.Var(&f.to, "to", "")
	fs.Var(&f.tags, "tags", "")
	fs.Var(&f.tags, "tag", "")
	fs.Var(&f.follow, "follow-up", "")
	fs.Var(&f.options, "option", "")
	fs.IntVar(&f.delay, "follow-delay", 0, "")
}

func abs(path string) string {
	if path == "" || strings.HasPrefix(path, "data:") {
		return path
	}
	if p, err := filepath.Abs(path); err == nil {
		return p
	}
	return path
}

func (c *cli) readJSON(path string, v any) error {
	var b []byte
	var err error
	if path == "-" {
		b, err = io.ReadAll(io.LimitReader(c.stdin, maxFrame))
	} else {
		b, err = os.ReadFile(path)
	}
	if err != nil {
		return usage("cannot read %s: %v", path, err)
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return usage("%s is not a valid document: %v", cmp.Or(path, "stdin"), strings.TrimPrefix(err.Error(), "json: "))
	}
	return nil
}

// build makes the post from the JSON document, if any, and the flags over it. Destinations without an ID are
// named after their platform, so a follow-up and an option can point to them.
func (f *postFlags) build(c *cli, fs *flag.FlagSet, media []string) (agentPost, error) {
	var p agentPost
	if f.file != "" {
		if err := c.readJSON(f.file, &p); err != nil {
			return p, err
		}
	}
	set := map[string]bool{}
	fs.Visit(func(fl *flag.Flag) { set[fl.Name] = true })
	if all := append(media, f.media.split()...); len(all) > 0 {
		p.Media = all
	}
	for i, m := range p.Media {
		p.Media[i] = abs(m)
	}
	if set["title"] {
		p.Title = f.title
	}
	if set["description"] {
		p.Description = f.description
	}
	if f.descriptionFile != "" {
		b, err := os.ReadFile(f.descriptionFile)
		if err != nil {
			return p, usage("cannot read %s: %v", f.descriptionFile, err)
		}
		p.Description = string(b)
	}
	if tags := f.tags.split(); len(tags) > 0 {
		p.Tags = tags
	}
	if set["language"] {
		p.Language = f.language
	}
	if set["idempotency-key"] {
		p.IdempotencyKey = f.idem
	}
	if f.thumbnail != "" {
		p.Thumbnail = f.thumbnail
	}
	p.Thumbnail = abs(p.Thumbnail)
	if f.at != "" {
		at, err := time.Parse(time.RFC3339, f.at)
		if err != nil {
			return p, usage("--at needs a time like 2026-12-24T18:00:00+04:00, not %q", f.at)
		}
		p.ScheduleAt = &at
	}
	ids := map[string]bool{}
	for _, t := range p.Targets {
		ids[t.ID] = true
	}
	name := func(dest string) string {
		base := strings.ToLower(strings.TrimSpace(strings.SplitN(dest, ":", 2)[0]))
		if !storeKey.MatchString(base) || strings.Contains(base, "/") {
			base = "destination"
		}
		id := base
		for k := 2; ids[id]; k++ {
			id = fmt.Sprintf("%s-%d", base, k)
		}
		ids[id] = true
		return id
	}
	for _, dest := range f.to.split() {
		p.Targets = append(p.Targets, Target{ID: name(dest), AccountID: dest})
	}
	for _, fu := range f.follow {
		dest, text, ok := strings.Cut(fu, "=")
		if !ok || strings.TrimSpace(text) == "" {
			return p, usage("--follow-up needs platform:account=TEXT, not %q", fu)
		}
		parent := ""
		for _, t := range p.Targets {
			if t.After == "" {
				parent = t.ID
				break
			}
		}
		if parent == "" {
			return p, usage("--follow-up needs a destination to follow: add --to first")
		}
		p.Targets = append(p.Targets, Target{ID: name(dest), AccountID: strings.TrimSpace(dest), After: parent, Text: text, Delay: f.delay})
	}
	for _, o := range f.options {
		key, value, ok := strings.Cut(o, "=")
		dest, key, dotted := strings.Cut(key, ".")
		if !ok || !dotted || key == "" {
			return p, usage("--option needs DEST.KEY=VALUE such as youtube.privacyStatus=unlisted, not %q", o)
		}
		var v any = value
		switch {
		case value == "true" || value == "false":
			v = value == "true"
		case strings.HasPrefix(value, "["):
			if err := json.Unmarshal([]byte(value), &v); err != nil {
				return p, usage("--option %s: %v", key, err)
			}
		}
		matched := false
		for i := range p.Targets {
			t := &p.Targets[i]
			platform := strings.ToLower(strings.SplitN(t.AccountID, ":", 2)[0])
			if t.ID == dest || platform == dest && t.After == "" {
				if t.Options == nil {
					t.Options = map[string]any{}
				}
				t.Options[key], matched = v, true
			}
		}
		if !matched {
			return p, usage("--option %s: no destination is %q", o, dest)
		}
	}
	return p, nil
}

func (c *cli) postArgs(args []string) (agentPost, error) {
	var f postFlags
	fs := c.flags()
	f.register(fs)
	media, err := c.parse(fs, args, 0, -1)
	if err != nil {
		return agentPost{}, err
	}
	return f.build(c, fs, media)
}

func (c *cli) accounts(args []string) int {
	if _, err := c.parse(c.flags(), args, 0, 0); err != nil {
		return c.fail(err)
	}
	raw, err := c.call("accounts.list", nil, nil)
	if err != nil {
		return c.fail(err)
	}
	var v struct{ Accounts []Account }
	return c.done(raw, &v, 0, func(w io.Writer) {
		if len(v.Accounts) == 0 {
			fmt.Fprintln(w, "No accounts yet. The owner connects them in Myna's window.")
			return
		}
		fmt.Fprintln(w, "DESTINATION\tSTATUS\tAGENTS POST WITHOUT APPROVAL\tID")
		for _, a := range v.Accounts {
			fmt.Fprintf(w, "%s:%s\t%s\t%s\t%s\n", a.Platform, a.Name, a.Status, yes(a.AgentsMayPublish), a.ID)
		}
	})
}

func yes(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func (c *cli) schema(args []string) int {
	rest, err := c.parse(c.flags(), args, 0, 1)
	if err != nil {
		return c.fail(err)
	}
	raw, err := c.call("platform.rules", map[string]string{"platform": strings.Join(rest, "")}, nil)
	if err != nil {
		return c.fail(err)
	}
	var v struct{ Platforms []platformRules }
	return c.done(raw, &v, 0, func(w io.Writer) {
		for _, p := range v.Platforms {
			fmt.Fprintf(w, "%s (%s)\n", p.Name, p.ID)
			fmt.Fprintf(w, "  media\t%s\n", mediaLine(p.Description))
			fmt.Fprintf(w, "  title\t%s\n", limit(p.Title))
			fmt.Fprintf(w, "  description\t%s\n", limit(p.Body))
			if p.Forbidden != "" {
				fmt.Fprintf(w, "  forbidden characters\t%s\n", p.Forbidden)
			}
			fmt.Fprintf(w, "  scheduling\t%s: %s\n", p.Schedule, p.Scheduling)
			fmt.Fprintf(w, "  text alone (follow-ups)\t%s\n", yes(p.Text))
			if p.Note != "" {
				fmt.Fprintf(w, "  note\t%s\n", p.Note)
			}
			for _, a := range p.Accounts {
				fmt.Fprintf(w, "  account\t%s:%s (%s)\n", p.ID, a.Name, a.Status)
			}
			for _, f := range p.Fields {
				vals := make([]string, len(f.Options))
				for i, o := range f.Options {
					vals[i] = o.Value
				}
				line := f.Type
				if len(vals) > 0 {
					line += " " + strings.Join(vals, "|")
				}
				if f.Default != nil {
					line += fmt.Sprintf(", default %v", f.Default)
				}
				if f.Dynamic {
					line += ", per account"
				}
				if f.Help != "" {
					line += ". " + f.Help
				}
				fmt.Fprintf(w, "  option %s\t%s\n", f.Key, line)
			}
			fmt.Fprintln(w)
		}
	})
}

func limit(l Limit) string {
	unit := "characters"
	switch {
	case l.Max == 0:
		return "not taken"
	case l.Bytes:
		unit = "bytes"
	case l.Weighted:
		unit = "characters as X counts them"
	case l.UTF16:
		unit = "characters as TikTok counts them"
	case l.Graphemes:
		unit = "characters as Bluesky counts them"
	}
	return fmt.Sprintf("up to %d %s%s", l.Max, unit, map[bool]string{true: ", required"}[l.Required])
}

func mediaLine(d Description) string {
	var parts []string
	for _, k := range d.Media {
		var types []string
		for _, t := range d.Types {
			if strings.HasPrefix(t, k+"/") {
				types = append(types, typeNames[t])
			}
		}
		if len(types) > 0 {
			k += " (" + strings.Join(types, ", ") + ")"
		}
		parts = append(parts, k)
	}
	if d.MaxBytes > 0 {
		parts = append(parts, "files up to "+bytesWord(d.MaxBytes))
	}
	if d.Pictures > 0 {
		parts = append(parts, fmt.Sprintf("up to %d pictures", d.Pictures))
	}
	switch {
	case d.MinSeconds > 0 && d.MaxSeconds == 0:
		parts = append(parts, "videos of at least "+seconds(d.MinSeconds))
	case d.MinSeconds > 0:
		parts = append(parts, "videos of "+seconds(d.MinSeconds)+" to "+seconds(d.MaxSeconds))
	case d.MaxSeconds > 0:
		parts = append(parts, "videos up to "+seconds(d.MaxSeconds))
	}
	return strings.Join(parts, ", ")
}

func (c *cli) validate(args []string) int {
	p, err := c.postArgs(args)
	if err != nil {
		return c.fail(err)
	}
	raw, err := c.call("post.validate", map[string]agentPost{"post": p}, nil)
	if err != nil {
		return c.fail(err)
	}
	var v validation
	code := 0
	if json.Unmarshal(raw, &v) == nil && !v.Valid {
		code = exitCode(&wireError{Code: "invalid_post", Problems: v.Problems})
	}
	return c.done(raw, &v, code, func(w io.Writer) {
		if !v.Valid {
			fmt.Fprintln(w, "Change these before posting:")
			printProblems(w, &wireError{Problems: v.Problems})
			return
		}
		fmt.Fprintln(w, "Ready: nothing to change.")
		printPlans(w, v.Plans)
	})
}

func printPlans(w io.Writer, plans []Plan) {
	for _, p := range plans {
		fmt.Fprintf(w, "  %s\t%s\n", p.Target, p.Text)
	}
}

func (c *cli) preview(args []string) int {
	var f postFlags
	var batch string
	fs := c.flags()
	f.register(fs)
	fs.StringVar(&batch, "batch", "", "")
	media, err := c.parse(fs, args, 0, -1)
	if err != nil {
		return c.fail(err)
	}
	params := map[string]any{}
	if batch != "" {
		var b agentBatch
		if err := c.readJSON(batch, &b); err != nil {
			return c.fail(err)
		}
		params["batch"] = b
	} else {
		p, err := f.build(c, fs, media)
		if err != nil {
			return c.fail(err)
		}
		params["post"] = p
	}
	raw, err := c.call("schedule.preview", params, nil)
	if err != nil {
		return c.fail(err)
	}
	var v struct {
		Plans []Plan
		Times []BatchTime
	}
	return c.done(raw, &v, 0, func(w io.Writer) {
		printPlans(w, v.Plans)
		for _, t := range v.Times {
			at := "now"
			if t.At != nil {
				at = t.At.Local().Format("Mon 2 Jan 2006 15:04 MST")
			}
			fmt.Fprintf(w, "  item %d\t%s\t%s\n", t.Index+1, t.Target, at)
		}
	})
}

func (c *cli) create(args []string) int {
	p, err := c.postArgs(args)
	if err != nil {
		return c.fail(err)
	}
	raw, err := c.call("post.create", map[string]agentPost{"post": p}, nil)
	if err != nil {
		return c.fail(err)
	}
	var v createdView
	code := 0
	if json.Unmarshal(raw, &v) == nil && v.AwaitingApproval {
		code = 3
	}
	return c.done(raw, &v, code, func(w io.Writer) {
		printPost(w, *v.Post)
		fmt.Fprintln(w, v.Next)
	})
}

func printPost(w io.Writer, p Post) {
	fmt.Fprintf(w, "%s\t%s\t%q\n", p.ID, p.Status, p.Title)
	if p.Approval.State != ApprovalApproved {
		fmt.Fprintf(w, "  approval\t%s\n", p.Approval.State)
	}
	for _, t := range p.Targets {
		status := t.Status
		if t.Status == StatusUploading {
			status += fmt.Sprintf(" %d%%", int(t.Progress*100))
		}
		when := ""
		if t.ScheduleAt != nil && t.Status != StatusPublished {
			when = " at " + t.ScheduleAt.Local().Format("2 Jan 15:04 MST")
		}
		fmt.Fprintf(w, "  %s\t%s\t%s%s\t%s\n", t.ID, t.Platform, status, when, cmp.Or(t.URL, t.Note))
	}
}

func (c *cli) batchCreate(args []string) int {
	var path string
	fs := c.flags()
	fs.StringVar(&path, "file", "", "")
	if _, err := c.parse(fs, args, 0, 0); err != nil {
		return c.fail(err)
	}
	if path == "" {
		return c.fail(usage("batch create needs --file FILE or --file - for stdin"))
	}
	var b agentBatch
	if err := c.readJSON(path, &b); err != nil {
		return c.fail(err)
	}
	for i := range b.Items {
		for j, m := range b.Items[i].Media {
			b.Items[i].Media[j] = abs(m)
		}
		b.Items[i].Thumbnail = abs(b.Items[i].Thumbnail)
	}
	raw, err := c.call("batch.create", map[string]agentBatch{"batch": b}, nil)
	return c.batchDone(raw, err)
}

func (c *cli) batchDone(raw json.RawMessage, err error) int {
	if err != nil {
		return c.fail(err)
	}
	var v batchView
	code := 0
	if json.Unmarshal(raw, &v) == nil && v.AwaitingApproval {
		code = 3
	}
	if v.Batch == nil {
		for _, it := range v.Items {
			if len(it.Problems) > 0 {
				code = exitCode(&wireError{Code: "invalid_batch", Items: []ItemProblems{{Index: it.Index, Problems: it.Problems}}})
			}
		}
	}
	return c.done(raw, &v, code, func(w io.Writer) {
		for _, it := range v.Items {
			fmt.Fprintf(w, "item %d\t%q\t%s\n", it.Index+1, it.Post.Title, it.Source)
			printProblems(w, &wireError{Problems: it.Problems})
			for _, u := range it.Unused {
				fmt.Fprintf(w, "  not used: %s\n", u)
			}
		}
		if v.Batch != nil {
			fmt.Fprintf(w, "Batch %s %q: %d posts, %s\n", v.Batch.ID, v.Batch.Name, len(v.Batch.PostIDs), v.Batch.Status)
		}
		fmt.Fprintln(w, v.Next)
	})
}

func (c *cli) batchImport(args []string) int {
	var to, times listFlag
	var name, zone, start string
	var every int
	var publish, slots bool
	fs := c.flags()
	fs.Var(&to, "to", "")
	fs.Var(&times, "times", "")
	fs.StringVar(&name, "name", "", "")
	fs.StringVar(&zone, "zone", "", "")
	fs.StringVar(&start, "start", "", "")
	fs.IntVar(&every, "every", 0, "")
	fs.BoolVar(&publish, "publish", false, "")
	fs.BoolVar(&slots, "slots", false, "")
	rest, err := c.parse(fs, args, 1, 1)
	if err != nil {
		return c.fail(err)
	}
	var schedule *BatchSchedule
	if every > 0 || len(times) > 0 || slots {
		schedule = &BatchSchedule{Zone: cmp.Or(zone, "UTC"), Every: every, Times: times.split()}
		switch {
		case slots:
			schedule.Mode = "slots"
		case every > 0:
			schedule.Mode = "interval"
		default:
			schedule.Mode = "daily"
		}
		if start != "" {
			at, err := time.Parse(time.RFC3339, start)
			if err != nil {
				return c.fail(usage("--start needs a time like 2026-12-24T09:00:00+04:00, not %q", start))
			}
			schedule.Start = at
		}
	}
	raw, err := c.call("batch.import", map[string]any{"path": abs(rest[0]), "destinations": list(to.split()), "publish": publish,
		"name": name, "schedule": schedule}, nil)
	return c.batchDone(raw, err)
}

func (c *cli) stats(args []string) int {
	var refresh bool
	var account string
	fs := c.flags()
	fs.BoolVar(&refresh, "refresh", false, "")
	fs.StringVar(&account, "account", "", "")
	if _, err := c.parse(fs, args, 0, 0); err != nil {
		return c.fail(err)
	}
	raw, err := c.call("stats", map[string]any{"refresh": refresh, "accountId": account}, nil)
	if err != nil {
		return c.fail(err)
	}
	var v Stats
	return c.done(raw, &v, 0, func(w io.Writer) {
		fmt.Fprintln(w, "ACCOUNT\tFOLLOWERS\tVIEWS\tVIDEOS\tREAD\tNOTE")
		for _, a := range v.Accounts {
			read, notes := "never", []string{}
			if a.At != nil {
				read = a.At.Local().Format("2006-01-02 15:04")
			}
			for _, n := range a.Missing {
				notes = append(notes, n.Code+": "+n.Label)
			}
			notes = append(notes, a.Problem, a.Note)
			fmt.Fprintf(w, "%s:%s\t%d\t%d\t%d\t%s\t%s\n", a.Platform, a.Account, a.Totals.Followers, a.Totals.Views, a.Totals.Videos, read,
				strings.Join(slices.DeleteFunc(notes, func(s string) bool { return s == "" }), "; "))
		}
		if len(v.Videos) > 0 {
			fmt.Fprintln(w, "\nVIEWS\tLIKES\tCOMMENTS\tPUBLISHED\tDESTINATION\tTITLE")
		}
		for _, x := range v.Videos {
			at := ""
			if x.PublishedAt != nil {
				at = x.PublishedAt.Local().Format("2006-01-02 15:04")
			}
			fmt.Fprintf(w, "%d\t%d\t%d\t%s\t%s:%s\t%s\n", x.Views, x.Likes, x.Comments, at, x.Platform, x.Account, x.Title)
		}
		if len(v.Tags) > 0 {
			fmt.Fprintln(w, "\nTAG\tVIDEOS\tVIEWS\tAVERAGE VIEWS")
		}
		for _, t := range v.Tags {
			fmt.Fprintf(w, "%s\t%d\t%d\t%.0f\n", t.Tag, t.Videos, t.Views, t.AverageViews)
		}
	})
}

func (c *cli) list(args []string) int {
	var f struct{ search, status, platform, account, batch, origin, approval, from, to string }
	var n int
	fs := c.flags()
	fs.StringVar(&f.search, "search", "", "")
	fs.StringVar(&f.status, "status", "", "")
	fs.StringVar(&f.platform, "platform", "", "")
	fs.StringVar(&f.account, "account", "", "")
	fs.StringVar(&f.batch, "batch", "", "")
	fs.StringVar(&f.origin, "origin", "", "")
	fs.StringVar(&f.approval, "approval", "", "")
	fs.StringVar(&f.from, "from", "", "")
	fs.StringVar(&f.to, "to", "", "")
	fs.IntVar(&n, "limit", 50, "")
	if _, err := c.parse(fs, args, 0, 0); err != nil {
		return c.fail(err)
	}
	params := map[string]any{"status": f.status, "platform": f.platform, "accountId": f.account, "batchId": f.batch,
		"origin": f.origin, "approval": f.approval, "limit": n}
	if f.search != "" {
		params["search"] = f.search
	}
	for key, s := range map[string]string{"from": f.from, "to": f.to} {
		if s == "" {
			continue
		}
		at, err := time.Parse(time.RFC3339, s)
		if err != nil {
			at, err = time.ParseInLocation(time.DateOnly, s, time.Local)
		}
		if err != nil {
			return c.fail(usage("--%s needs a date like 2026-12-01 or an RFC 3339 time", key))
		}
		params[key] = at
	}
	raw, err := c.call("posts.list", params, nil)
	if err != nil {
		return c.fail(err)
	}
	var v postsView
	return c.done(raw, &v, 0, func(w io.Writer) {
		if len(v.Posts) == 0 {
			fmt.Fprintln(w, "No posts.")
			return
		}
		fmt.Fprintln(w, "ID\tSTATUS\tAPPROVAL\tCREATED\tTITLE\tDESTINATIONS")
		for _, p := range v.Posts {
			dests := make([]string, len(p.Targets))
			for i, t := range p.Targets {
				dests[i] = t.Platform + " " + t.Status
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%q\t%s\n", p.ID, p.Status, p.Approval.State, p.CreatedAt.Local().Format("2 Jan 15:04"), p.Title, strings.Join(dests, ", "))
		}
		if v.More {
			fmt.Fprintln(w, "More posts match: use --limit or filters.")
		}
	})
}

func (c *cli) get(args []string) int {
	rest, err := c.parse(c.flags(), args, 1, 1)
	if err != nil {
		return c.fail(err)
	}
	raw, err := c.call("post.get", map[string]string{"id": rest[0]}, nil)
	if err != nil {
		return c.fail(err)
	}
	var v struct{ Post *Post }
	return c.done(raw, &v, 0, func(w io.Writer) { printPost(w, *v.Post) })
}

func (c *cli) wait(args []string) int {
	var timeout int
	fs := c.flags()
	fs.IntVar(&timeout, "timeout", 600, "")
	rest, err := c.parse(fs, args, 1, 1)
	if err != nil {
		return c.fail(err)
	}
	progress := func(b json.RawMessage) {
		var p waitProgress
		if !c.json && json.Unmarshal(b, &p) == nil {
			fmt.Fprintln(c.stderr, p.Message)
		}
	}
	raw, err := c.call("post.wait", map[string]any{"id": rest[0], "timeout": timeout}, progress)
	if err != nil {
		return c.fail(err)
	}
	var v waitView
	code := 0
	if json.Unmarshal(raw, &v) == nil {
		switch {
		case v.TimedOut && v.Post.Approval.State == ApprovalAwaiting:
			code = 3
		case v.TimedOut:
			code = 1
		case strings.HasPrefix(v.Next, "Some"):
			code = 1
		}
	}
	return c.done(raw, &v, code, func(w io.Writer) {
		printPost(w, *v.Post)
		fmt.Fprintln(w, v.Next)
	})
}

func (c *cli) change(args []string) int {
	var target, at string
	fs := c.flags()
	fs.StringVar(&target, "target", "", "")
	if c.name == "posts reschedule" {
		fs.StringVar(&at, "at", "", "")
	}
	rest, err := c.parse(fs, args, 1, 1)
	if err != nil {
		return c.fail(err)
	}
	if c.name == "posts reschedule" && at == "" {
		return c.fail(codeErr("usage", "give the new time with --at, such as 2026-12-24T18:00:00+04:00"))
	}
	method := map[string]string{"posts retry": "post.retry", "posts cancel": "post.cancel", "posts reschedule": "post.reschedule"}[c.name]
	params := map[string]string{"id": rest[0], "target": target}
	if c.name == "posts reschedule" {
		params["at"] = at
	}
	raw, err := c.call(method, params, nil)
	if err != nil {
		return c.fail(err)
	}
	var v changeView
	json.Unmarshal(raw, &v)
	return c.done(raw, &v, resultsCode(v.Results), func(w io.Writer) {
		printResults(w, v.Results)
		printPost(w, *v.Post)
	})
}

func resultsCode(results []agentResult) int {
	for _, r := range results {
		if r.Result != "done" {
			return exitCode(&wireError{Code: r.Code})
		}
	}
	return 0
}

func printResults(w io.Writer, results []agentResult) {
	for _, r := range results {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", r.PostID, r.TargetID, r.Result, r.Reason)
	}
}

func (c *cli) decide(args []string) int {
	var sendNow bool
	fs := c.flags()
	if c.name == "approve" {
		fs.BoolVar(&sendNow, "send-now", false, "")
	}
	ids, err := c.parse(fs, args, 1, -1)
	if err != nil {
		return c.fail(err)
	}
	raw, err := c.call("post."+c.name, map[string]any{"ids": ids, "sendNow": sendNow}, nil)
	if err != nil {
		return c.fail(err)
	}
	var v struct{ Results []agentResult }
	json.Unmarshal(raw, &v)
	return c.done(raw, &v, resultsCode(v.Results), func(w io.Writer) { printResults(w, v.Results) })
}

func (c *cli) agents(args []string) int {
	if _, err := c.parse(c.flags(), args, 0, 0); err != nil {
		return c.fail(err)
	}
	raw, err := c.call("agents.list", nil, nil)
	if err != nil {
		return c.fail(err)
	}
	var v agentsView
	return c.done(raw, &v, 0, func(w io.Writer) {
		fmt.Fprintf(w, "Myna runs as\t%s\nagents may approve\t%s\n\n", v.Owner, yes(v.MayApprove))
		fmt.Fprintln(w, "CONNECTED\tKIND\tPID\tSINCE\tCALLS")
		for _, a := range v.Agents {
			you := ""
			if a.You {
				you = " (this command)"
			}
			fmt.Fprintf(w, "%s%s\t%s\t%d\t%s\t%d\n", a.Name, you, a.Origin, a.PID, a.Since.Local().Format("15:04:05"), a.Calls)
		}
		if len(v.Activity) > 0 {
			fmt.Fprintln(w, "\nRECENT\tAGENT\tCALL\tRESULT")
		}
		for _, a := range v.Activity {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", a.At.Local().Format("15:04:05"), a.Name, a.Method, a.Result)
		}
	})
}

type check struct {
	Name    string `json:"name"`
	Status  string `json:"status"`
	Message string `json:"message"`
}

func (c *cli) doctor(args []string) int {
	if _, err := c.parse(c.flags(), args, 0, 0); err != nil {
		return c.fail(err)
	}
	raw, err := c.call("agents.list", nil, nil)
	if err != nil {
		return c.fail(err)
	}
	var ag agentsView
	json.Unmarshal(raw, &ag)
	raw, err = c.call("accounts.list", nil, nil)
	if err != nil {
		return c.fail(err)
	}
	var acc struct{ Accounts []Account }
	json.Unmarshal(raw, &acc)
	checks := []check{}
	switch ag.Owner {
	case "window":
		checks = append(checks, check{"myna", "ok", "Myna is open."})
	case "serve":
		checks = append(checks, check{"myna", "ok", "myna serve is running."})
	default:
		checks = append(checks, check{"myna", "warn", "Myna is not open. Uploads and app-side times (such as TikTok) need it open or myna serve running."})
	}
	code := 0
	if len(acc.Accounts) == 0 {
		checks = append(checks, check{"accounts", "fail", "No accounts. The owner connects them in Myna's window."})
		code = 1
	}
	for _, a := range acc.Accounts {
		ch := check{a.Platform + ":" + a.Name, "ok", "Connected."}
		switch a.Status {
		case AccountExpiresSoon:
			ch.Status, ch.Message = "warn", "The login ends soon. The owner reconnects it in Myna's window."
		case AccountNeedsReconnect:
			ch.Status, ch.Message, code = "fail", "Needs reconnecting. The owner reconnects it in Myna's window.", 5
			if a.Reason != "" {
				ch.Message = "Needs reconnecting. " + a.Reason + " The owner does it in Myna's window."
			}
		}
		if a.AgentsMayPublish {
			ch.Message += " Agents post on it without approval."
		} else {
			ch.Message += " Agents' posts on it wait for approval."
		}
		checks = append(checks, ch)
	}
	approve := "Agents cannot approve posts: the owner approves them in the window."
	if ag.MayApprove {
		approve = "Agents may approve posts."
	}
	checks = append(checks, check{"approval", "ok", approve})
	checks = append(checks, c.deviceChecks()...)
	if e, err := hostCmdEnv(); err == nil {
		checks = append(checks, commandLineCheck(e))
		if ch := keyringCheck(); e.snap && ch != nil {
			checks, code = append(checks, *ch), 1
		}
	} else {
		checks = append(checks, check{"command line", "warn", "Myna could not find its own binary: " + plain(err)})
	}
	b, _ := json.Marshal(map[string]any{"owner": ag.Owner, "checks": checks})
	var v struct{ Checks []check }
	return c.done(b, &v, code, func(w io.Writer) {
		for _, ch := range v.Checks {
			fmt.Fprintf(w, "%s\t%s\t%s\n", ch.Status, ch.Name, ch.Message)
		}
	})
}

func commandLineCheck(e cmdEnv) check {
	cl := commandLine(e)
	switch {
	case e.flatpak != "":
		return check{"command line", "ok", "In the Flatpak, call myna as " + e.cli() + ", or through the myna script in docs/agents.md."}
	case cl.OnPath:
		return check{"command line", "ok", "myna is on the PATH at " + cl.Path + "."}
	case e.snap:
		msg := "Call it as " + e.exe + ": snapd puts it on the PATH of new terminals (log out and in again if one does not find it)."
		if cl.Alias != "" {
			msg += " To call it myna: " + cl.Alias + "."
		} else if cl.Taken {
			msg += " Another snap owns the name myna."
		}
		return check{"command line", "ok", msg}
	case cl.Linked:
		return check{"command line", "warn", "myna is linked at " + cl.Path + ", but " + filepath.Dir(cl.Path) + " is not on the PATH yet: log out and in again, or add it to the PATH."}
	case cl.CanAdd:
		return check{"command line", "warn", "myna is not on the PATH, so call it as " + e.cli() + ". The owner adds it in Settings > Agents."}
	}
	return check{"command line", "warn", "myna is not on the PATH, so call it as " + e.cli() + ". docs/agents.md has the line that adds it."}
}

func (c *cli) mcp(args []string) int {
	if _, err := c.parse(c.flags(), args, 0, 0); err != nil {
		return c.fail(err)
	}
	if err := runMCP(c.ctx, c.dir, c.stdin, c.stdout); err != nil {
		fmt.Fprintln(c.stderr, "myna: "+plain(err))
		return 1
	}
	return 0
}

func (c *cli) mcpInstall(args []string) int {
	if _, err := c.parse(c.flags(), args, 0, 0); err != nil {
		return c.fail(err)
	}
	e, err := hostCmdEnv()
	if err != nil {
		return c.fail(err)
	}
	argv, command := mcpCommand(e.argv())
	b, _ := json.Marshal(map[string]any{"command": command, "argv": argv})
	var v struct{}
	return c.done(b, &v, 0, func(w io.Writer) {
		fmt.Fprintln(w, "Run this to give Claude Code the Myna tools (add --scope user for every project):")
		fmt.Fprintln(w)
		fmt.Fprintln(w, "  "+command)
		fmt.Fprintln(w)
		fmt.Fprintln(w, "Nothing was changed: Myna does not edit Claude Code's settings.")
	})
}

func (c *cli) version(args []string) int {
	if _, err := c.parse(c.flags(), args, 0, 0); err != nil {
		return c.fail(err)
	}
	if c.json {
		c.print(map[string]string{"version": appVersion})
	} else {
		fmt.Fprintln(c.stdout, "myna "+appVersion)
	}
	return 0
}

// executablePath is what an agent runs. Inside an AppImage that is the file itself: the mounted copy changes at every start.
// Inside a snap it is the snap's command, by name: the binary runs only in the snap's sandbox, its path changes at every
// refresh, and snapd's bin folder is /snap/bin or /var/lib/snapd/snap/bin depending on the system.
func executablePath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	if name := snapInstance(exe); name != "" {
		return name + ".myna", nil
	}
	if p := os.Getenv("APPIMAGE"); p != "" {
		return p, nil
	}
	return exe, nil
}

// snapBin is snapd's bin folder as the snap itself sees it, on every system.
var snapBin = "/snap/bin"

// snapInstance is the name of the snap exe runs from, or "": a classic snap (an editor, Go) passes its SNAP variables to
// the programs it starts.
func snapInstance(exe string) string {
	dir := os.Getenv("SNAP")
	if dir == "" {
		return ""
	}
	if p, err := filepath.EvalSymlinks(dir); err == nil {
		dir = p
	}
	if !strings.HasPrefix(exe, dir+string(filepath.Separator)) {
		return ""
	}
	return os.Getenv("SNAP_INSTANCE_NAME")
}

func mcpCommand(myna []string) ([]string, string) {
	argv := append(append([]string{"claude", "mcp", "add", "myna", "--"}, myna...), "mcp")
	quoted := make([]string, len(argv))
	for i, a := range argv {
		quoted[i] = shellQuote(runtime.GOOS, a)
	}
	return argv, strings.Join(quoted, " ")
}

func shellQuote(goos, s string) string {
	if s != "" && strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./=:@+", r))
	}) < 0 {
		return s
	}
	if goos == "windows" {
		return `"` + s + `"`
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func (c *cli) serve(args []string) int {
	if _, err := c.parse(c.flags(), args, 0, 0); err != nil {
		return c.fail(err)
	}
	e, err := startEngine(c.dir, "serve", true)
	if errors.Is(err, filelock.ErrLocked) {
		return c.fail(codeErr("app_busy", "Myna is already running: its window or another myna serve"))
	}
	if err != nil {
		return c.fail(err)
	}
	c.engine = e
	b, _ := json.Marshal(map[string]any{"owner": "serve", "pid": os.Getpid()})
	var v struct{}
	c.done(b, &v, 0, func(w io.Writer) {
		fmt.Fprintln(w, "Myna is running without a window. Ctrl-C stops it; opening Myna's window takes over.")
	})
	select {
	case <-c.ctx.Done():
	case <-e.stopped:
		if !c.json {
			fmt.Fprintln(c.stderr, "Myna's window opened and took over.")
		}
	}
	return 0
}

// relay works on this computer alone when it has no account and Myna is closed, for linking it.
func (c *cli) relay(args []string) int {
	sub := strings.TrimPrefix(c.name, "relay ")
	least, most := 0, 0
	switch sub {
	case "set":
		least, most = 1, 2
	case "test":
		most = 2
	}
	rest, err := c.parse(c.flags(), args, least, most)
	if err != nil {
		return c.fail(err)
	}
	params := map[string]string{}
	if len(rest) > 0 {
		params["address"] = rest[0]
	}
	if len(rest) > 1 {
		params["key"] = rest[1]
	}
	raw, err := c.call("relay."+sub, params, nil)
	if a, aerr := readAccount(c.dir); err != nil && toWire(err).Code == "no_account" && a == nil && aerr == nil {
		var v any
		if v, err = (&DeviceService{dir: c.dir}).relayCall(c.ctx, "relay."+sub, mustJSON(params)); err == nil {
			raw = mustJSON(v)
		}
	}
	if err != nil {
		return c.fail(err)
	}
	if sub == "test" {
		var v RelayTest
		code := 0
		if err := json.Unmarshal(raw, &v); err != nil {
			return c.fail(err)
		}
		if !v.OK {
			code = 1
		}
		return c.done(raw, &v, code, func(w io.Writer) { fmt.Fprintf(w, "%s\t%s\n", v.Status, v.Text) })
	}
	var v RelayInfo
	return c.done(raw, &v, 0, func(w io.Writer) {
		if v.Relay == nil {
			fmt.Fprintln(w, "Relay\tnone")
		} else {
			fmt.Fprintf(w, "Relay\t%s\n", v.Relay.Address+"@"+v.Relay.Key)
		}
		fmt.Fprintf(w, "Status\t%s\n\n%s\n", v.Text, v.Sees)
		if len(v.Devices) > 0 {
			fmt.Fprintln(w, "\nDEVICE\tKEY (for the relay's list of allowed keys)")
		} else if v.ThisDevice != "" {
			fmt.Fprintf(w, "\nThis device's key\t%s\n", v.ThisDevice)
		}
		for _, d := range v.Devices {
			you := ""
			if d.This {
				you = " (this device)"
			}
			fmt.Fprintf(w, "%s%s\t%s\n", cmp.Or(d.Name, d.Label), you, d.Key)
		}
	})
}

func mustJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

// deviceChecks says whether this device reaches the person's other devices, and how the relay is doing.
func (c *cli) deviceChecks() []check {
	var st SyncStatus
	raw, err := c.call("devices.status", nil, nil)
	if err == nil {
		err = json.Unmarshal(raw, &st)
	}
	if err != nil {
		return []check{{"devices", "warn", "Myna could not say whether your devices connect: " + toWire(err).Message}}
	}
	var out []check
	switch {
	case st.Hint != "":
		out = append(out, check{"devices", "warn", st.Hint})
	case st.Network == "offline":
		out = append(out, check{"devices", "warn", "This computer cannot reach the network. Myna keeps trying; some networks block the traffic Myna uses."})
	default:
		out = append(out, check{"devices", "ok", st.Text + "."})
	}
	var r RelayInfo
	if raw, err := c.call("relay.show", nil, nil); err == nil && json.Unmarshal(raw, &r) == nil && r.Relay != nil {
		status := "ok"
		if r.Status == "warn" {
			status = "warn"
		}
		out = append(out, check{"relay", status, r.Text})
	}
	return out
}
