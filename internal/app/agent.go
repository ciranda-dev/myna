// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ciranda-dev/myna/internal/web"
)

// codedError is an error with a short machine code for the CLI and the MCP server, such as not_found.
type codedError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *codedError) Error() string { return "myna: " + e.Message }

func codeErr(code, msg string) error { return &codedError{Code: code, Message: msg} }

var apiCodes = map[string]string{
	"quotaExceeded":        "quota_exceeded",
	"uploadLimitExceeded":  "quota_exceeded",
	"invalid_grant":        "account_needs_reconnect",
	"access_token_invalid": "account_needs_reconnect",
}

// coded gives every error a code: the ones Myna knows keep theirs, the rest are "failed".
func coded(err error) error {
	var ce *codedError
	var pe *PublishError
	var be *BatchError
	var rl *web.RateLimitError
	var ae *web.APIError
	var ue *url.Error
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ce), errors.As(err, &pe), errors.As(err, &be):
		return err
	case errors.As(err, &rl):
		return codeErr("rate_limited", plain(err))
	case errors.As(err, &ae):
		code := apiCodes[ae.Reason]
		if code == "" {
			code = "platform_refused"
		}
		return codeErr(code, plain(err))
	case errors.As(err, &ue):
		return codeErr("no_connection", plain(err))
	}
	return codeErr("failed", plain(err))
}

// AgentService is what the CLI and the MCP server use, as origin cli or mcp. It has no way to read secrets,
// change developer keys, connect or remove accounts, approve posts or touch the 24 words: those stay in the window.
// What it publishes waits for the owner's approval unless every account it uses lets agents publish.
type AgentService struct {
	posts     *PostService
	platforms *PlatformService
	origin    string
}

func newAgentService(posts *PostService, platforms *PlatformService, origin string) *AgentService {
	return &AgentService{posts: posts, platforms: platforms, origin: origin}
}

func (a *AgentService) Platforms() ([]PlatformInfo, error) {
	out, err := a.platforms.Platforms()
	for i := range out {
		out[i].ClientID = ""
	}
	return out, coded(err)
}

func (a *AgentService) Accounts() ([]Account, error) {
	out, err := a.platforms.Accounts()
	return out, coded(err)
}

func (a *AgentService) MediaInfo(paths []string) ([]Media, error) {
	out, err := a.posts.MediaInfo(paths)
	return out, coded(err)
}

// Validate returns every problem of a draft post, or none.
func (a *AgentService) Validate(n NewPost) ([]Problem, error) {
	device, err := a.posts.device()
	if err != nil {
		return nil, coded(err)
	}
	_, err = a.posts.prepare(n, device, a.posts.clock())
	var pe *PublishError
	if errors.As(err, &pe) {
		return pe.Problems, nil
	}
	return []Problem{}, coded(err)
}

func (a *AgentService) Plans(n NewPost) ([]Plan, error) {
	out, err := a.posts.Plans(n)
	return out, coded(err)
}

func (a *AgentService) PreviewBatchSchedule(n NewBatch) ([]BatchTime, error) {
	out, err := a.posts.PreviewBatchSchedule(n)
	return out, coded(err)
}

func (a *AgentService) Preview(in PreviewInput) Preview { return a.posts.Preview(in) }

func (a *AgentService) Publish(n NewPost) (*Post, error) {
	p, err := a.posts.publish(n, a.origin)
	return p, coded(err)
}

func (a *AgentService) PublishBatch(n NewBatch) (*BatchStatus, error) {
	b, err := a.posts.publishBatch(n, a.origin)
	return b, coded(err)
}

func (a *AgentService) ImportBatch(path string, accountIDs []string) (*ImportPreview, error) {
	out, err := a.posts.ImportBatch(path, accountIDs)
	return out, coded(err)
}

func (a *AgentService) Posts(f PostFilter) ([]Post, error) {
	out, err := a.posts.Posts(f)
	return out, coded(err)
}

func (a *AgentService) Post(id string) (*Post, error) {
	p, err := a.posts.Post(id)
	return p, coded(err)
}

func (a *AgentService) Batches() ([]BatchStatus, error) {
	out, err := a.posts.Batches()
	return out, coded(err)
}

func (a *AgentService) Wait(ctx context.Context, id string, timeout int) (*Post, error) {
	p, err := a.posts.Wait(ctx, id, timeout)
	return p, coded(err)
}

// Watch gives every post saved until ctx ends.
func (a *AgentService) Watch(ctx context.Context) <-chan Post {
	changes, stop := a.posts.watch()
	out := make(chan Post, 64)
	go func() {
		defer close(out)
		defer stop()
		for {
			select {
			case <-ctx.Done():
				return
			case p := <-changes:
				select {
				case out <- p:
				default:
				}
			}
		}
	}()
	return out
}

func (a *AgentService) Retry(postID, targetID string) error {
	return coded(a.posts.Retry(postID, targetID))
}

func (a *AgentService) Cancel(ctx context.Context, postID, targetID string) error {
	return coded(a.posts.Cancel(ctx, postID, targetID))
}

// wireError is an error as the CLI and the MCP server give it: a short code, the sentence, what to do about it,
// and every problem.
type wireError struct {
	Code     string         `json:"code"`
	Message  string         `json:"message"`
	Hint     string         `json:"hint,omitempty"`
	Problems []Problem      `json:"problems,omitempty"`
	Items    []ItemProblems `json:"items,omitempty"`
}

func (e *wireError) Error() string { return "myna: " + e.Message }

func toWire(err error) *wireError {
	var we *wireError
	if errors.As(err, &we) {
		return we
	}
	err = coded(err)
	out := &wireError{Code: "failed", Message: plain(err)}
	var ce *codedError
	var pe *PublishError
	var be *BatchError
	switch {
	case errors.As(err, &pe):
		out.Code, out.Problems = pe.Code, pe.Problems
	case errors.As(err, &be):
		out.Code, out.Items = be.Code, be.Items
	case errors.As(err, &ce):
		out.Code, out.Message = ce.Code, ce.Message
	}
	out.Hint = errorHints[out.Code]
	return out
}

// errorHints say what an agent can do about an error, beyond what went wrong.
var errorHints = map[string]string{
	"usage":                   "Run myna help, or myna <command> --help.",
	"bad_request":             "Check the arguments against the tool's input schema.",
	"not_found":               "Check the ID with myna posts list (MCP: list_posts).",
	"invalid_post":            "Change what each problem names, then validate again. Nothing was created.",
	"invalid_batch":           "Change what each item's problems name, then try again. Nothing of the batch was created.",
	"unknown_account":         "Use platform:account from myna accounts list (MCP: list_accounts).",
	"account_needs_reconnect": "Ask the owner to reconnect the account in Myna's window. Agents cannot connect accounts.",
	"account_expires_first":   "Ask the owner to reconnect the account in Myna's window, or choose an earlier time.",
	"account_removed":         "Choose another account from myna accounts list (MCP: list_accounts).",
	"approval_not_allowed":    "Ask the owner to approve it in Myna's window, or to let agents approve in Myna's settings.",
	"past_times":              "A time of the post has passed: approve again with --send-now (MCP: sendNow true) to post it now.",
	"invalid_state":           "Get the post (myna posts get, MCP: get_post) and check its status first.",
	"rate_limited":            "The platform asked to wait. Myna retries on its own; check again later.",
	"quota_exceeded":          "The platform's daily limit was reached. Retry after it resets.",
	"platform_refused":        "Change what the message names and retry.",
	"no_connection":           "Check the internet connection and retry.",
	"disconnected":            "Run the command again.",
	"bad_token":               "Run the command again.",
	"app_busy":                "Wait a moment and run it again.",
	"no_account":              "The owner opens Myna and creates the account first.",
	"version_mismatch":        "Use the myna binary inside the installed app.",
	"frame_too_large":         "Ask for fewer posts with a limit or filters.",
	"timeout":                 "It is still going: wait again with a longer timeout, or check later with myna posts get.",
	"needs_approval":          "The owner approves it in Myna's window. Then wait for it with myna posts wait (MCP: wait_for_post).",
}

// agentPost is a post as agents write it: destinations may be "platform:account", and Thumbnail goes to every
// destination whose platform takes a picture.
type agentPost struct {
	NewPost
	Thumbnail string `json:"thumbnail,omitempty"`
}

type agentBatch struct {
	Name     string         `json:"name"`
	Items    []agentPost    `json:"items"`
	Schedule *BatchSchedule `json:"schedule"`
}

type agentResult struct {
	PostID   string `json:"postId"`
	TargetID string `json:"targetId,omitempty"`
	Result   string `json:"result"`
	Code     string `json:"code,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

type platformRules struct {
	Description
	HasKeys    bool      `json:"hasKeys"`
	Accounts   []Account `json:"accounts"`
	Scheduling string    `json:"scheduling"`
}

type validation struct {
	Valid    bool      `json:"valid"`
	Problems []Problem `json:"problems"`
	Plans    []Plan    `json:"plans"`
}

type createdView struct {
	Post             *Post  `json:"post"`
	AwaitingApproval bool   `json:"awaitingApproval"`
	Next             string `json:"next"`
}

type batchView struct {
	Items            []ImportItem `json:"items,omitempty"`
	Batch            *BatchStatus `json:"batch"`
	AwaitingApproval bool         `json:"awaitingApproval"`
	Next             string       `json:"next"`
}

type postsView struct {
	Posts []Post `json:"posts"`
	More  bool   `json:"more"`
}

type changeView struct {
	Post    *Post         `json:"post"`
	Results []agentResult `json:"results"`
}

type waitView struct {
	Post     *Post  `json:"post"`
	Settled  bool   `json:"settled"`
	TimedOut bool   `json:"timedOut"`
	Next     string `json:"next"`
}

type waitProgress struct {
	Status   string           `json:"status"`
	Approval string           `json:"approval"`
	Targets  []targetProgress `json:"targets"`
	Message  string           `json:"message"`
}

type targetProgress struct {
	ID       string  `json:"id"`
	Platform string  `json:"platform"`
	Status   string  `json:"status"`
	Progress float64 `json:"progress"`
	Note     string  `json:"note"`
}

type agentSettings struct {
	MayApprove bool `json:"mayApprove"`
}

func (s *PostService) agentsMayApprove() (bool, error) {
	var st agentSettings
	_, err := s.store.Get("agents", &st)
	return st.MayApprove, err
}

// AgentsMayApprove tells whether the CLI and the MCP server may approve posts (default off).
func (s *PostService) AgentsMayApprove() (bool, error) { return s.agentsMayApprove() }

func (s *PostService) SetAgentsMayApprove(allowed bool) error {
	if err := s.store.Put("agents", agentSettings{MayApprove: allowed}); err != nil {
		return err
	}
	emitEvent("agents:approve", allowed)
	return nil
}

func decode(params json.RawMessage, v any) error {
	if len(params) == 0 || string(params) == "null" {
		return nil
	}
	d := json.NewDecoder(bytes.NewReader(params))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return codeErr("bad_request", "the arguments do not fit: "+strings.TrimPrefix(err.Error(), "json: "))
	}
	return nil
}

func list[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// call runs one request of the CLI or the MCP server. progress gets updates of long waits.
func (a *AgentService) call(ctx context.Context, method string, params json.RawMessage, progress func(any)) (any, error) {
	switch method {
	case "accounts.list":
		out, err := a.Accounts()
		return map[string][]Account{"accounts": list(out)}, err
	case "platform.rules":
		var in struct {
			Platform string `json:"platform"`
		}
		if err := decode(params, &in); err != nil {
			return nil, err
		}
		return a.rules(in.Platform)
	case "post.validate", "post.create":
		var in struct {
			Post agentPost `json:"post"`
		}
		if err := decode(params, &in); err != nil {
			return nil, err
		}
		accounts, err := a.Accounts()
		if err != nil {
			return nil, err
		}
		hints := resolve(&in.Post, accounts)
		if method == "post.create" {
			p, err := a.Publish(in.Post.NewPost)
			if err != nil {
				return nil, explain(err, hints)
			}
			return created(p), nil
		}
		problems, err := a.Validate(in.Post.NewPost)
		if err != nil {
			return nil, err
		}
		explain(&PublishError{Problems: problems}, hints)
		plans, err := a.Plans(in.Post.NewPost)
		return validation{Valid: len(problems) == 0, Problems: list(problems), Plans: list(plans)}, err
	case "schedule.preview":
		var in struct {
			Post  *agentPost  `json:"post"`
			Batch *agentBatch `json:"batch"`
		}
		if err := decode(params, &in); err != nil {
			return nil, err
		}
		accounts, err := a.Accounts()
		if err != nil {
			return nil, err
		}
		switch {
		case in.Batch != nil:
			n, hints := newBatch(*in.Batch, accounts)
			times, err := a.PreviewBatchSchedule(n)
			return map[string][]BatchTime{"times": list(times)}, explain(err, hints...)
		case in.Post != nil:
			resolve(in.Post, accounts)
			plans, err := a.Plans(in.Post.NewPost)
			return map[string][]Plan{"plans": list(plans)}, err
		}
		return nil, codeErr("bad_request", "give a post or a batch")
	case "batch.create":
		var in struct {
			Batch agentBatch `json:"batch"`
		}
		if err := decode(params, &in); err != nil {
			return nil, err
		}
		accounts, err := a.Accounts()
		if err != nil {
			return nil, err
		}
		n, hints := newBatch(in.Batch, accounts)
		b, err := a.PublishBatch(n)
		if err != nil {
			return nil, explain(err, hints...)
		}
		return a.batchCreated(b, nil), nil
	case "batch.import":
		var in struct {
			Path         string         `json:"path"`
			Destinations []string       `json:"destinations"`
			Publish      bool           `json:"publish"`
			Name         string         `json:"name"`
			Schedule     *BatchSchedule `json:"schedule"`
		}
		if err := decode(params, &in); err != nil {
			return nil, err
		}
		return a.importBatch(in.Path, in.Destinations, in.Publish, in.Name, in.Schedule)
	case "stats":
		var in struct {
			Refresh   bool   `json:"refresh"`
			AccountID string `json:"accountId"`
		}
		if err := decode(params, &in); err != nil {
			return nil, err
		}
		return a.stats(ctx, in.AccountID, in.Refresh)
	case "posts.list":
		var in struct {
			PostFilter
			Limit int `json:"limit"`
		}
		if err := decode(params, &in); err != nil {
			return nil, err
		}
		if in.AccountID != "" {
			accounts, err := a.Accounts()
			if err != nil {
				return nil, err
			}
			acc, hint := matchAccount(accounts, in.AccountID)
			if hint != "" {
				return nil, codeErr("unknown_account", hint)
			}
			in.AccountID = acc.ID
		}
		out, err := a.Posts(in.PostFilter)
		if err != nil {
			return nil, err
		}
		limit := in.Limit
		if limit <= 0 || limit > 500 {
			limit = 50
		}
		v := postsView{Posts: list(out), More: len(out) > limit}
		if v.More {
			v.Posts = v.Posts[:limit]
		}
		return v, nil
	case "post.get":
		var in struct {
			ID string `json:"id"`
		}
		if err := decode(params, &in); err != nil {
			return nil, err
		}
		p, err := a.Post(in.ID)
		return map[string]*Post{"post": p}, err
	case "post.wait":
		var in struct {
			ID      string `json:"id"`
			Timeout int    `json:"timeout"`
		}
		if err := decode(params, &in); err != nil {
			return nil, err
		}
		return a.wait(ctx, in.ID, in.Timeout, progress)
	case "post.retry", "post.cancel":
		var in struct {
			ID     string `json:"id"`
			Target string `json:"target"`
		}
		if err := decode(params, &in); err != nil {
			return nil, err
		}
		return a.change(ctx, in.ID, in.Target, method == "post.retry")
	case "post.reschedule":
		var in struct {
			ID     string `json:"id"`
			Target string `json:"target"`
			At     string `json:"at"`
		}
		if err := decode(params, &in); err != nil {
			return nil, err
		}
		at, err := time.Parse(time.RFC3339, in.At)
		if err != nil {
			return nil, codeErr("bad_request", "at needs a date and time with its offset (RFC 3339), such as 2026-12-24T18:00:00+04:00")
		}
		return a.reschedule(ctx, in.ID, in.Target, at)
	case "post.approve", "post.reject":
		var in struct {
			IDs     []string `json:"ids"`
			SendNow bool     `json:"sendNow"`
		}
		if err := decode(params, &in); err != nil {
			return nil, err
		}
		return a.decide(in.IDs, in.SendNow, method == "post.approve")
	case "relay.show", "relay.set", "relay.test", "relay.remove", "devices.status":
		if d := a.platforms.accounts.devices; d != nil {
			return d.relayCall(ctx, method, params)
		}
		return nil, codeErr("no_sync", "device sync does not run in this Myna")
	}
	return nil, codeErr("bad_request", "Myna has no method "+method)
}

// stats returns what this device read last, or reads it first with refresh, for one account or all of them.
func (a *AgentService) stats(ctx context.Context, account string, refresh bool) (*Stats, error) {
	var ids []string
	if account != "" {
		accounts, err := a.Accounts()
		if err != nil {
			return nil, err
		}
		acc, hint := matchAccount(accounts, account)
		if hint != "" {
			return nil, codeErr("unknown_account", hint)
		}
		ids = []string{acc.ID}
	}
	var out *Stats
	var err error
	if refresh {
		out, err = a.posts.RefreshStats(ctx, ids)
	} else {
		out, err = a.posts.Stats()
	}
	if err != nil || len(ids) == 0 {
		return out, coded(err)
	}
	out.Accounts = slices.DeleteFunc(out.Accounts, func(s AccountStats) bool { return s.AccountID != ids[0] })
	out.Videos = slices.DeleteFunc(out.Videos, func(v VideoStats) bool { return v.AccountID != ids[0] })
	out.Tags = tagStats(out.Videos)
	return out, nil
}

func (a *AgentService) rules(platform string) (map[string][]platformRules, error) {
	infos, err := a.platforms.Platforms()
	if err != nil {
		return nil, err
	}
	accounts, err := a.Accounts()
	if err != nil {
		return nil, err
	}
	out := []platformRules{}
	for _, in := range infos {
		if platform != "" && in.ID != platform {
			continue
		}
		r := platformRules{Description: in.Description, HasKeys: in.HasKeys, Accounts: []Account{}}
		for _, acc := range accounts {
			if acc.Platform == in.ID {
				r.Accounts = append(r.Accounts, acc)
			}
		}
		switch {
		case in.Schedule == ScheduleNative:
			r.Scheduling = in.Name + " publishes it at the time itself, even when Myna is closed."
		case in.Schedule == ScheduleApp && in.LateOK:
			r.Scheduling = "Myna sends it at the time, so Myna (its window or myna serve) must be running then. If it was closed, it goes out when Myna runs again."
		case in.Schedule == ScheduleApp:
			r.Scheduling = "Myna sends it at the time, so Myna (its window or myna serve) must be running then. More than 2 hours late, it is skipped."
		default:
			r.Scheduling = in.Name + " cannot schedule: it goes out at once."
		}
		out = append(out, r)
	}
	if platform != "" && len(out) == 0 {
		ids := make([]string, len(infos))
		for i, in := range infos {
			ids[i] = in.ID
		}
		return nil, codeErr("not_found", "Myna does not post to "+platform+". It posts to "+strings.Join(ids, ", ")+".")
	}
	return map[string][]platformRules{"platforms": out}, nil
}

// matchAccount finds the account a destination names: an account ID, or "platform:account" where account is its
// name, ID or channel ID, or the platform alone when it has one account. Otherwise it says what to write.
func matchAccount(accounts []Account, ref string) (Account, string) {
	ref = strings.TrimSpace(ref)
	for _, a := range accounts {
		if a.ID == ref {
			return a, ""
		}
	}
	platform, name, _ := strings.Cut(ref, ":")
	platform, name = strings.ToLower(strings.TrimSpace(platform)), strings.TrimSpace(name)
	var found []Account
	for _, a := range accounts {
		if a.Platform == platform && (name == "" || strings.EqualFold(a.Name, name) || a.ExternalID == name || a.ID == name) {
			found = append(found, a)
		}
	}
	if len(found) == 1 {
		return found[0], ""
	}
	var same, all []string
	for _, a := range accounts {
		all = append(all, a.Platform+":"+a.Name)
		if a.Platform == platform {
			same = append(same, a.Platform+":"+a.Name)
		}
	}
	if len(same) == 0 {
		same = all
	}
	known := strings.Join(same, ", ")
	if known == "" {
		known = "none yet (the owner connects accounts in Myna's window)"
	}
	switch {
	case len(found) > 1:
		return Account{Platform: platform}, fmt.Sprintf("%q matches %d accounts. Name one: %s.", ref, len(found), known)
	case ref == "":
		return Account{}, "Choose an account: " + known + "."
	}
	return Account{Platform: platform}, fmt.Sprintf("No account matches %q. Use platform:account, one of: %s.", ref, known)
}

// resolve turns the destinations' accounts into account IDs, names the destinations that have no ID after their
// platform, and gives the thumbnail to the platforms that take one. It returns why a destination matched no
// account, by destination ID.
func resolve(n *agentPost, accounts []Account) map[string]string {
	hints := map[string]string{}
	seen := map[string]bool{}
	for _, t := range n.Targets {
		seen[t.ID] = true
	}
	for i := range n.Targets {
		t := &n.Targets[i]
		acc, hint := matchAccount(accounts, t.AccountID)
		if t.ID == "" {
			base := cmp.Or(acc.Platform, "destination")
			t.ID = base
			for k := 2; seen[t.ID]; k++ {
				t.ID = fmt.Sprintf("%s-%d", base, k)
			}
			seen[t.ID] = true
		}
		if hint != "" {
			hints[t.ID] = hint
			continue
		}
		t.AccountID = acc.ID
		if n.Thumbnail == "" || t.After != "" {
			continue
		}
		for _, f := range describe(acc.Platform).Fields {
			if f.Type != "image" {
				continue
			}
			if t.Options == nil {
				t.Options = map[string]any{}
			}
			if _, set := t.Options[f.Key]; !set {
				t.Options[f.Key] = n.Thumbnail
			}
			break
		}
	}
	return hints
}

func newBatch(in agentBatch, accounts []Account) (NewBatch, []map[string]string) {
	n := NewBatch{Name: in.Name, Schedule: in.Schedule, Items: make([]NewPost, len(in.Items))}
	hints := make([]map[string]string, len(in.Items))
	for i := range in.Items {
		hints[i] = resolve(&in.Items[i], accounts)
		n.Items[i] = in.Items[i].NewPost
	}
	return n, hints
}

// explain puts why a destination matched no account in place of the generic problem.
func explain(err error, hints ...map[string]string) error {
	fix := func(problems []Problem, hints map[string]string) {
		for i, p := range problems {
			if h := hints[p.Target]; h != "" && p.Code == "unknown_account" {
				problems[i].Message = h
			}
		}
	}
	var pe *PublishError
	var be *BatchError
	switch {
	case errors.As(err, &pe) && len(hints) > 0:
		fix(pe.Problems, hints[0])
	case errors.As(err, &be):
		for _, it := range be.Items {
			if it.Index < len(hints) {
				fix(it.Problems, hints[it.Index])
			}
		}
	}
	return err
}

func created(p *Post) createdView {
	v := createdView{Post: p, Next: "It goes out as planned. Follow it with: myna posts wait " + p.ID + " (MCP: wait_for_post)."}
	if p.Approval.State == ApprovalAwaiting {
		v.AwaitingApproval = true
		v.Next = "It waits for the owner's approval in Myna's window (Posts, Awaiting approval), then goes out as planned. Tell the owner, then follow it with: myna posts wait " + p.ID + " (MCP: wait_for_post)."
	}
	return v
}

func (a *AgentService) batchCreated(b *BatchStatus, items []ImportItem) batchView {
	v := batchView{Items: items, Batch: b, Next: "Its posts go out as planned. Follow them with: myna posts list --batch " + b.ID + " (MCP: list_posts with batchId)."}
	for _, id := range b.PostIDs {
		if p, err := a.Post(id); err == nil && p.Approval.State == ApprovalAwaiting {
			v.AwaitingApproval = true
			v.Next = "Its posts wait for the owner's approval in Myna's window (Posts, Awaiting approval). Tell the owner, then follow them with: myna posts list --batch " + b.ID + " (MCP: list_posts with batchId)."
			break
		}
	}
	return v
}

func (a *AgentService) importBatch(path string, destinations []string, publish bool, name string, schedule *BatchSchedule) (batchView, error) {
	accounts, err := a.Accounts()
	if err != nil {
		return batchView{}, err
	}
	ids := make([]string, 0, len(destinations))
	for _, d := range destinations {
		acc, hint := matchAccount(accounts, d)
		if hint != "" {
			return batchView{}, codeErr("unknown_account", hint)
		}
		ids = append(ids, acc.ID)
	}
	prev, err := a.ImportBatch(path, ids)
	if err != nil {
		return batchView{}, err
	}
	items := list(prev.Items)
	if !publish {
		return batchView{Items: items, Next: "Check each item, then publish it with --publish (MCP: publish true)."}, nil
	}
	bad := &BatchError{Code: "invalid_batch"}
	n := NewBatch{Name: cmp.Or(name, filepath.Base(path)), Schedule: schedule}
	for _, it := range items {
		if len(it.Problems) > 0 {
			bad.Items = append(bad.Items, ItemProblems{Index: it.Index, Problems: it.Problems})
		}
		n.Items = append(n.Items, it.Post)
	}
	if len(bad.Items) > 0 {
		return batchView{}, bad
	}
	b, err := a.PublishBatch(n)
	if err != nil {
		return batchView{}, err
	}
	return a.batchCreated(b, items), nil
}

// wait follows a post until it settles or the timeout (seconds, 600 by default) ends, sending its progress.
func (a *AgentService) wait(ctx context.Context, id string, timeout int, progress func(any)) (waitView, error) {
	if timeout <= 0 {
		timeout = 600
	}
	wctx, cancel := context.WithTimeout(ctx, time.Duration(min(timeout, 86400))*time.Second)
	defer cancel()
	changes := a.Watch(wctx)
	var lastSig, lastMsg string
	var lastAt time.Time
	for {
		p, err := a.Post(id)
		if err != nil {
			return waitView{}, err
		}
		if p.settled() {
			v := waitView{Post: p, Settled: true, Next: "Done."}
			if slices.ContainsFunc(p.Targets, func(t Target) bool { return t.Status == StatusFailed || t.Status == StatusBlocked }) {
				v.Next = "Some destinations failed. Read each note, change what it says, then retry: myna posts retry " + p.ID + " (MCP: retry)."
			}
			return v, nil
		}
		pr := waitProgress{Status: p.Status, Approval: p.Approval.State}
		sig, parts := p.Approval.State, []string{}
		for _, t := range p.Targets {
			pr.Targets = append(pr.Targets, targetProgress{ID: t.ID, Platform: t.Platform, Status: t.Status, Progress: t.Progress, Note: t.Note})
			sig += "|" + t.Status + t.Note
			part := t.ID + " " + t.Status
			if t.Status == StatusUploading {
				part += fmt.Sprintf(" %d%%", int(t.Progress*100))
			}
			parts = append(parts, part)
		}
		pr.Message = strings.Join(parts, ", ")
		if p.Approval.State == ApprovalAwaiting {
			pr.Message = "Waiting for the owner's approval. " + pr.Message
		}
		if progress != nil && (sig != lastSig || pr.Message != lastMsg && time.Since(lastAt) >= time.Second) {
			progress(pr)
			lastSig, lastMsg, lastAt = sig, pr.Message, time.Now()
		}
		select {
		case <-wctx.Done():
			if ctx.Err() != nil {
				return waitView{}, ctx.Err()
			}
			v := waitView{Post: p, TimedOut: true, Next: "Still going. Wait again, or check later with myna posts get " + p.ID + " (MCP: get_post)."}
			if p.Approval.State == ApprovalAwaiting {
				v.Next = "Still waiting for the owner's approval in Myna's window. Tell the owner, then wait again."
			}
			return v, nil
		case <-changes:
		}
	}
}

// change retries or cancels one destination, or every one that can be: failed ones for a retry, the ones not
// finished for a cancel.
func (a *AgentService) change(ctx context.Context, postID, targetID string, retry bool) (changeView, error) {
	p, err := a.Post(postID)
	if err != nil {
		return changeView{}, err
	}
	results := []agentResult{}
	for _, t := range p.Targets {
		finished := t.Status == StatusPublished || t.Status == StatusDraft || t.Status == StatusFailed || t.Status == StatusCancelled
		pick := targetID == t.ID || targetID == "" && (retry && t.Status == StatusFailed || !retry && !finished)
		if !pick {
			continue
		}
		var err error
		if retry {
			err = a.Retry(p.ID, t.ID)
		} else {
			err = a.Cancel(ctx, p.ID, t.ID)
		}
		r := agentResult{PostID: p.ID, TargetID: t.ID, Result: "done"}
		if err != nil {
			w := toWire(err)
			r.Result, r.Code, r.Reason = "failed", w.Code, w.Message
		}
		results = append(results, r)
	}
	if len(results) == 0 {
		if targetID != "" {
			return changeView{}, codeErr("not_found", "this post has no destination "+targetID)
		}
		what := "failed destination to retry"
		if !retry {
			what = "destination still to cancel"
		}
		return changeView{}, codeErr("invalid_state", "this post has no "+what)
	}
	p, err = a.Post(postID)
	return changeView{Post: p, Results: results}, err
}

// reschedule moves the destinations of a post that have not gone out, or one, to a new time.
func (a *AgentService) reschedule(ctx context.Context, postID, targetID string, at time.Time) (changeView, error) {
	p, err := a.Post(postID)
	if err != nil {
		return changeView{}, err
	}
	results := []agentResult{}
	for _, t := range p.Targets {
		pending := t.After == "" && (t.Status == StatusWaiting || t.Status == StatusScheduled)
		if targetID != t.ID && (targetID != "" || !pending) {
			continue
		}
		r := agentResult{PostID: p.ID, TargetID: t.ID, Result: "done"}
		if err := coded(a.posts.Reschedule(ctx, p.ID, t.ID, at)); err != nil {
			w := toWire(err)
			r.Result, r.Code, r.Reason = "failed", w.Code, w.Message
		}
		results = append(results, r)
	}
	if len(results) == 0 {
		if targetID != "" {
			return changeView{}, codeErr("not_found", "this post has no destination "+targetID)
		}
		return changeView{}, codeErr("invalid_state", "this post has no destination still to send")
	}
	p, err = a.Post(postID)
	return changeView{Post: p, Results: results}, err
}

// decide approves or rejects posts. Approving needs the owner's leave: it lets an agent's post go out.
func (a *AgentService) decide(ids []string, sendNow, approve bool) (map[string][]agentResult, error) {
	if len(ids) == 0 {
		return nil, codeErr("bad_request", "give at least one post ID")
	}
	if approve {
		may, err := a.posts.agentsMayApprove()
		if err != nil {
			return nil, err
		}
		if !may {
			return nil, codeErr("approval_not_allowed", "the owner has not let agents approve posts")
		}
	}
	out := make([]agentResult, 0, len(ids))
	for _, id := range ids {
		r := agentResult{PostID: id, Result: "done"}
		var err error
		if approve {
			var res *ApproveResult
			if res, err = a.posts.approve(id, sendNow, a.origin); err == nil && res.PastTimes {
				r.Result, r.Code, r.Reason = "skipped", "past_times", "A time of this post has passed. Approve it with send now to post it now."
			}
		} else {
			err = a.posts.reject(id, a.origin)
		}
		if err != nil {
			w := toWire(err)
			r.Result, r.Code, r.Reason = "failed", w.Code, w.Message
		}
		out = append(out, r)
	}
	return map[string][]agentResult{"results": out}, nil
}
