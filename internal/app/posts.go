// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/ciranda-dev/myna/internal/awake"
	"github.com/ciranda-dev/myna/internal/media"
	"github.com/wailsapp/wails/v3/pkg/application"
	"golang.org/x/text/unicode/norm"
)

const (
	StatusWaiting    = "waiting"
	StatusScheduled  = "scheduled"
	StatusUploading  = "uploading"
	StatusProcessing = "processing"
	StatusPosting    = "posting"
	StatusPublished  = "published"
	StatusDraft      = "draft"
	StatusFailed     = "failed"
	StatusBlocked    = "blocked"
	StatusCancelled  = "cancelled"
)

const (
	maxHistory  = 50
	maxFollow   = 5
	tickEvery   = 15 * time.Second
	missedAfter = 2 * time.Hour
	doubleClick = 30 * time.Second
)

// Media lives in internal/media; the alias keeps it in the models file the window imports.
type Media = media.Media

type Event struct {
	At   time.Time `json:"at"`
	Text string    `json:"text"`
}

// Target is one destination of a post. A follow-up has After (the ID of another target of the same post) and
// Text, and goes out Delay minutes after that one is public. NextRun is when Myna acts on it next and PublicAt
// when it is or was public.
type Target struct {
	ID          string         `json:"id"`
	AccountID   string         `json:"accountId"`
	Platform    string         `json:"platform"`
	OwnerDevice string         `json:"ownerDevice"`
	Options     map[string]any `json:"options"`
	Title       string         `json:"title"`
	Description string         `json:"description"`
	ScheduleAt  *time.Time     `json:"scheduleAt"`
	After       string         `json:"after"`
	Text        string         `json:"text"`
	Delay       int            `json:"delay"`
	Status      string         `json:"status"`
	Progress    float64        `json:"progress"`
	URL         string         `json:"url"`
	ExternalID  string         `json:"externalId"`
	Thumbnail   string         `json:"thumbnail"`
	Note        string         `json:"note"`
	NextRun     *time.Time     `json:"nextRun"`
	PublicAt    *time.Time     `json:"publicAt"`
	Queue       int            `json:"queue"`
	Sent        int64          `json:"sent"`
	Total       int64          `json:"total"`
	Speed       float64        `json:"speed"`
	ETA         int            `json:"eta"`
	Tries       int            `json:"tries"`
	History     []Event        `json:"history"`
}

// Post keeps the media path of the device that created it (OwnerDevice): only that device has the file, so only
// it uploads and runs the scheduled work. Status is worked out from the targets.
type Post struct {
	ID             string     `json:"id"`
	BatchID        string     `json:"batchId,omitempty"`
	Origin         string     `json:"origin"`
	Approval       Approval   `json:"approval"`
	IdempotencyKey string     `json:"idempotencyKey,omitempty"`
	OwnerDevice    string     `json:"ownerDevice"`
	CreatedAt      time.Time  `json:"createdAt"`
	Status         string     `json:"status"`
	Media          []Media    `json:"media"`
	Title          string     `json:"title"`
	Description    string     `json:"description"`
	Tags           []string   `json:"tags"`
	Language       string     `json:"language"`
	ScheduleAt     *time.Time `json:"scheduleAt"`
	Targets        []Target   `json:"targets"`
}

const (
	OriginWindow = "window"
	OriginCLI    = "cli"
	OriginMCP    = "mcp"
	OriginImport = "import"
	// OriginPlatform is a video found on an account that Myna did not post: it only shows it.
	OriginPlatform = "platform"

	ApprovalApproved = "approved"
	ApprovalAwaiting = "awaiting"
	ApprovalRejected = "rejected"
)

// Approval says whether a post may go out. A post an agent makes waits for the owner, unless every account it
// uses lets agents publish.
type Approval struct {
	State string    `json:"state"`
	By    string    `json:"by"`
	At    time.Time `json:"at"`
}

// NewPost is a post to publish. Publishing again with the same IdempotencyKey within 7 days returns the first post.
type NewPost struct {
	IdempotencyKey string     `json:"idempotencyKey"`
	Media          []string   `json:"media"`
	Title          string     `json:"title"`
	Description    string     `json:"description"`
	Tags           []string   `json:"tags"`
	Language       string     `json:"language"`
	ScheduleAt     *time.Time `json:"scheduleAt"`
	Targets        []Target   `json:"targets"`
}

type Problem struct {
	Target  string `json:"target"`
	Field   string `json:"field"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// PublishError lists every problem of a post at once. The window gets the list in the error's cause.
type PublishError struct {
	Code     string    `json:"code"`
	Problems []Problem `json:"problems"`
}

func (e *PublishError) Error() string {
	lines := make([]string, len(e.Problems))
	for i, p := range e.Problems {
		lines[i] = p.Message
	}
	return "myna: " + strings.Join(lines, "\n")
}

func init() {
	application.RegisterEvent[Post]("post")
	application.RegisterEvent[int]("pending")
}

type PostService struct {
	store     *Store
	dir       string
	accounts  *AccountService
	platforms *PlatformService
	now       func() time.Time
	ctx       context.Context
	stop      context.CancelFunc
	work      sync.WaitGroup
	mu        sync.Mutex
	running   map[string]context.CancelFunc
	// uploads maps the targets uploading now to their account, for the queue's limits.
	uploads    map[string]string
	maxUploads int
	recent     map[string]time.Time
	pending    int
	watchers   map[chan Post]struct{}
	haltOnce   sync.Once
	halted     bool
	syncMu     sync.Mutex
	synced     time.Time
	statsMu    sync.Mutex
	statsKick  chan struct{}
	// kickMu orders kick against stop: no work starts once stop returned, so work.Wait may follow
	kickMu sync.Mutex
}

type queueState struct {
	Paused bool `json:"paused"`
}

func newPostService(store *Store, dir string, accounts *AccountService, platforms *PlatformService) *PostService {
	ctx, cancel := context.WithCancel(context.Background())
	s := &PostService{store: store, dir: dir, accounts: accounts, platforms: platforms, now: time.Now,
		ctx: ctx, running: map[string]context.CancelFunc{}, uploads: map[string]string{}, maxUploads: 2,
		recent: map[string]time.Time{}, watchers: map[chan Post]struct{}{}, statsKick: make(chan struct{}, 1)}
	s.stop = func() {
		s.kickMu.Lock()
		defer s.kickMu.Unlock()
		cancel()
	}
	return s
}

// ServiceStartup picks up what was left when Myna closed and ticks every 15 s until it shuts down. A computer
// that slept simply finds everything due at the next tick.
func (s *PostService) ServiceStartup(context.Context, application.ServiceOptions) error {
	s.resume()
	s.work.Go(s.syncLoop)
	s.work.Go(s.statsLoop)
	s.work.Go(func() {
		t := time.NewTicker(tickEvery)
		defer t.Stop()
		for {
			select {
			case <-s.ctx.Done():
				return
			case <-t.C:
				s.tick()
			}
		}
	})
	return nil
}

// ServiceShutdown stops the uploads and waits a little for their last writes; a cut upload resumes next time.
func (s *PostService) ServiceShutdown() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s.halt(ctx)
	return nil
}

// halt stops every upload and check, then waits for their last writes until ctx ends. It reports whether they all
// finished; only the first call waits.
func (s *PostService) halt(ctx context.Context) bool {
	s.haltOnce.Do(func() {
		s.stop()
		done := make(chan struct{})
		go func() {
			s.work.Wait()
			close(done)
		}()
		select {
		case <-done:
			s.halted = true
		case <-ctx.Done():
		}
		awake.Keep(false)
	})
	return s.halted
}

// uploading counts the uploads running on this device now.
func (s *PostService) uploading() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.uploads)
}

func (s *PostService) resume() {
	device, err := s.device()
	if err != nil {
		return
	}
	s.mu.Lock()
	posts, err := s.all()
	now := s.now().UTC()
	for _, p := range posts {
		changed := false
		for i := range p.Targets {
			t := &p.Targets[i]
			if t.OwnerDevice != device {
				continue
			}
			switch t.Status {
			case StatusUploading:
				changed = true
				if loadSession(s.dir, p.ID+"-"+t.ID) != nil {
					t.Status = StatusWaiting
					t.log(now, "Myna was closed during the upload. It continues from where it stopped.")
					continue
				}
				t.Status, t.Note = StatusFailed, "Myna was closed before it finished."
				t.log(now, t.Note)
			case StatusProcessing, StatusPosting:
				changed = true
				t.Status, t.Note = StatusFailed, "It may have been posted. Check the account."
				t.log(now, "Myna was closed while it was posting. "+t.Note)
			}
		}
		if changed && err == nil {
			s.save(&p)
		}
	}
	s.mu.Unlock()
	s.tick()
}

// PostFilter keeps the posts that match every field set. Status matches the post's status or a target's.
type PostFilter struct {
	Status    string     `json:"status"`
	Platform  string     `json:"platform"`
	AccountID string     `json:"accountId"`
	BatchID   string     `json:"batchId"`
	Origin    string     `json:"origin"`
	Approval  string     `json:"approval"`
	From      *time.Time `json:"from"`
	To        *time.Time `json:"to"`
	Search    string     `json:"search"`
}

func (s *PostService) Posts(f PostFilter) ([]Post, error) {
	s.mu.Lock()
	all, err := s.all()
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	words := strings.Fields(fold(f.Search))
	var names map[string]string
	if len(words) > 0 {
		accounts, err := s.platforms.Accounts()
		if err != nil {
			return nil, fmt.Errorf("myna: the search needs the account names, and they could not be read: %w", err)
		}
		names = searchNames(accounts)
	}
	return slices.DeleteFunc(all, func(p Post) bool {
		target := func(ok func(t Target) bool) bool { return slices.ContainsFunc(p.Targets, ok) }
		return f.Status != "" && p.Status != f.Status && !target(func(t Target) bool { return t.Status == f.Status }) ||
			f.Platform != "" && !target(func(t Target) bool { return t.Platform == f.Platform }) ||
			f.AccountID != "" && !target(func(t Target) bool { return t.AccountID == f.AccountID }) ||
			f.BatchID != "" && p.BatchID != f.BatchID ||
			f.Origin != "" && p.Origin != f.Origin ||
			f.Approval != "" && p.Approval.State != f.Approval ||
			f.From != nil && p.CreatedAt.Before(*f.From) ||
			f.To != nil && p.CreatedAt.After(*f.To) ||
			len(words) > 0 && !matches(p, words, names)
	}), nil
}

// searchNames are the account names by ID and the platform names by "platform:" and ID, read once per search.
func searchNames(accounts []Account) map[string]string {
	names := make(map[string]string, len(accounts)+len(registered))
	for _, a := range accounts {
		names[a.ID] = a.Name
	}
	for _, pl := range registered {
		d := pl.Describe()
		names["platform:"+d.ID] = d.Name
	}
	return names
}

func matches(p Post, words []string, names map[string]string) bool {
	fields := []string{p.Title, p.Description}
	for _, t := range p.Tags {
		fields = append(fields, "#"+t)
	}
	for _, m := range p.Media {
		fields = append(fields, m.Name)
	}
	for _, t := range p.Targets {
		fields = append(fields, names[t.AccountID], t.Platform, names["platform:"+t.Platform])
	}
	hay := fold(strings.Join(fields, "\n"))
	for _, w := range words {
		if !strings.Contains(hay, w) {
			return false
		}
	}
	return true
}

func fold(s string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(s) {
		if r = unicode.ToLower(r); r == 'ς' {
			r = 'σ'
		}
		if !unicode.In(r, unicode.Mn, unicode.Mc, unicode.Me) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (s *PostService) Post(id string) (*Post, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var p Post
	ok, err := s.store.Get("post/"+id, &p)
	if err == nil && !ok {
		err = codeErr("not_found", "there is no such post")
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// Wait returns the post when none of its destinations is still working or waiting, or when the timeout (seconds)
// ends, whichever comes first.
func (s *PostService) Wait(ctx context.Context, id string, timeout int) (*Post, error) {
	changes, stop := s.watch()
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()
	for {
		p, err := s.Post(id)
		if err != nil || p.settled() {
			return p, err
		}
		select {
		case <-ctx.Done():
			return p, nil
		case <-changes:
		}
	}
}

func (p *Post) settled() bool {
	return !slices.ContainsFunc(p.Targets, func(t Target) bool {
		switch t.Status {
		case StatusPublished, StatusDraft, StatusFailed, StatusCancelled, StatusBlocked, StatusRemoved:
			return false
		}
		return true
	})
}

// watch gives every post saved from now on, until stop is called. A slow reader misses changes, never blocks.
func (s *PostService) watch() (<-chan Post, func()) {
	ch := make(chan Post, 64)
	s.mu.Lock()
	s.watchers[ch] = struct{}{}
	s.mu.Unlock()
	return ch, func() {
		s.mu.Lock()
		delete(s.watchers, ch)
		s.mu.Unlock()
	}
}

// PendingWork counts what needs Myna open on this device: uploads, posts it sends at a time and follow-ups.
func (s *PostService) PendingWork() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pending
}

func (s *PostService) MediaInfo(paths []string) ([]Media, error) {
	out := make([]Media, 0, len(paths))
	for _, p := range paths {
		m, err := media.Info(p)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, nil
}

func (s *PostService) ChooseMedia() ([]Media, error) {
	paths, err := pickMedia()
	if err != nil || len(paths) == 0 {
		return nil, errCancelled
	}
	for _, p := range paths {
		previews.allow(p)
	}
	return s.MediaInfo(paths)
}

// Publish checks the whole post first and returns one error with every problem, then saves it and returns
// at once: the uploads run in the background and report through the "post" event.
func (s *PostService) Publish(n NewPost) (*Post, error) {
	return s.publish(n, OriginWindow)
}

func (s *PostService) publish(n NewPost, origin string) (*Post, error) {
	device, err := s.device()
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	idem := ""
	if n.IdempotencyKey != "" {
		sum := sha256.Sum256([]byte(n.IdempotencyKey))
		idem = "idem/" + hex.EncodeToString(sum[:16])
		var seen idempotency
		if ok, _ := s.store.Get(idem, &seen); ok && now.Sub(seen.At) < 7*24*time.Hour {
			if p, err := s.Post(seen.PostID); err == nil {
				return p, nil
			}
		}
	}
	key := fingerprint(n)
	s.mu.Lock()
	for k, at := range s.recent {
		if now.Sub(at) > doubleClick {
			delete(s.recent, k)
		}
	}
	_, again := s.recent[key]
	s.mu.Unlock()
	if again {
		return nil, errors.New("myna: this post was just published. Wait a moment before sending the same one again.")
	}
	p, err := s.prepare(n, device, now)
	if err != nil {
		return nil, err
	}
	p.Origin, p.IdempotencyKey, p.Approval = origin, n.IdempotencyKey, s.approval(p, origin, now)
	s.mu.Lock()
	s.recent[key] = now
	err = s.save(&p)
	if err == nil && idem != "" {
		err = s.store.Put(idem, idempotency{PostID: p.ID, At: now})
	}
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	s.work.Go(s.tick)
	return &p, nil
}

type idempotency struct {
	PostID string    `json:"postId"`
	At     time.Time `json:"at"`
}

func (s *PostService) approval(p Post, origin string, now time.Time) Approval {
	if origin == OriginWindow || origin == OriginImport {
		return Approval{State: ApprovalApproved, By: origin, At: now}
	}
	for _, t := range p.Targets {
		if a, err := s.platforms.account(t.AccountID); err != nil || !a.AgentsMayPublish {
			return Approval{State: ApprovalAwaiting}
		}
	}
	return Approval{State: ApprovalApproved, By: origin, At: now}
}

// fingerprint is the same for two clicks on the same post: the same files, texts and accounts.
func fingerprint(n NewPost) string {
	h := sha256.New()
	json.NewEncoder(h).Encode([]any{n.Media, n.Title, n.Description, n.Tags})
	for _, t := range n.Targets {
		json.NewEncoder(h).Encode([]any{t.AccountID, t.Text, t.Title, t.Description})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (s *PostService) prepare(n NewPost, device string, now time.Time) (Post, error) {
	var problems []Problem
	bad := func(target, field, code, msg string) { problems = append(problems, Problem{target, field, code, msg}) }
	soon := now.Add(time.Minute)
	p := Post{ID: randomID(), OwnerDevice: device, CreatedAt: now, Title: strings.TrimSpace(n.Title),
		Description: n.Description, Language: strings.TrimSpace(n.Language)}
	p.Tags, _ = asList(n.Tags)
	for i, t := range p.Tags {
		p.Tags[i] = strings.TrimLeft(t, "#")
	}
	videos := 0
	for _, path := range n.Media {
		m, err := media.Info(path)
		if err != nil {
			msg := strings.TrimPrefix(err.Error(), "myna: ")
			if hint := sandboxFileHint(path); hint != "" && (errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission)) {
				msg += "." + hint
			}
			bad("", "media", "invalid_media", msg)
			continue
		}
		if m.Kind == "video" {
			videos++
		}
		p.Media = append(p.Media, m)
	}
	if videos > 0 && videos < len(p.Media) {
		bad("", "media", "invalid_media", "A post has videos or pictures, not both.")
	}
	if n.ScheduleAt != nil {
		at := n.ScheduleAt.UTC()
		p.ScheduleAt = &at
	}
	if len(n.Targets) == 0 {
		bad("", "targets", "no_destination", "Choose at least one place to post.")
	}

	accounts, err := s.platforms.Accounts()
	if err != nil {
		return Post{}, err
	}
	byID := map[string]*Target{}
	descs := map[string]Description{}
	names := map[string]string{}
	p.Targets = make([]Target, len(n.Targets))
	for i, in := range n.Targets {
		t := &p.Targets[i]
		*t = Target{ID: cmp.Or(in.ID, randomID()), AccountID: in.AccountID, OwnerDevice: device, Title: strings.TrimSpace(in.Title),
			Description: in.Description, After: in.After, Text: in.Text, Delay: in.Delay, Status: StatusWaiting}
		if byID[t.ID] != nil || !storeKey.MatchString(t.ID) {
			bad(t.ID, "id", "invalid_id", "Each destination needs its own ID of letters, digits and dashes.")
		}
		byID[t.ID] = t
		i := slices.IndexFunc(accounts, func(a Account) bool { return a.ID == in.AccountID })
		if i < 0 {
			bad(t.ID, "accountId", "unknown_account", "Choose an account for each destination.")
			continue
		}
		a := accounts[i]
		pl := platformByID(a.Platform)
		if pl == nil {
			bad(t.ID, "accountId", "unknown_platform", "Myna does not post to "+a.Platform+" yet.")
			continue
		}
		t.Platform = a.Platform
		descs[t.ID] = pl.Describe()
		names[t.ID] = a.Name + " on " + pl.Describe().Name
		if a.Status != AccountOK && a.Status != AccountExpiresSoon {
			bad(t.ID, "accountId", "account_needs_reconnect", "Reconnect "+names[t.ID]+" in Accounts.")
		}
		if in.ScheduleAt != nil {
			at := in.ScheduleAt.UTC()
			t.ScheduleAt = &at
		} else if t.After == "" {
			t.ScheduleAt = p.ScheduleAt
		}
		if a.ExpiresAt != nil && t.ScheduleAt != nil && a.ExpiresAt.Before(*t.ScheduleAt) {
			bad(t.ID, "accountId", "account_expires_first", fmt.Sprintf("The login of %s ends on %s, before this goes out. Reconnect it first.", names[t.ID], a.ExpiresAt.Format(time.RFC3339)))
		}
	}
	for i := range p.Targets {
		t := &p.Targets[i]
		d, ok := descs[t.ID]
		if !ok {
			continue
		}
		name := names[t.ID]
		opts := n.Targets[i].Options
		if err := s.keepThumbnails(d, p.ID+"-"+t.ID, opts); err != nil {
			bad(t.ID, "thumbnail", "invalid_option", err.Error())
		}
		clean, wrong := d.check(opts)
		for _, f := range slices.Sorted(maps.Keys(wrong)) {
			bad(t.ID, f, "invalid_option", name+": "+wrong[f])
		}
		t.Options = clean
		if t.ScheduleAt != nil {
			switch {
			case t.After != "":
				bad(t.ID, "scheduleAt", "follow_up_has_time", name+": a follow-up goes out after the post it follows. Set its delay instead.")
			case d.Schedule == ScheduleNone:
				bad(t.ID, "scheduleAt", "cannot_schedule", d.Name+" cannot schedule. Post it now instead.")
			case t.ScheduleAt.Before(soon):
				bad(t.ID, "scheduleAt", "time_too_soon", name+": choose a time at least a minute from now.")
			}
		}
		if t.After == "" {
			s.checkMedia(&p, t, d, name, bad)
		}
	}
	for i := range p.Targets {
		t := &p.Targets[i]
		d, ok := descs[t.ID]
		if !ok || t.After == "" {
			continue
		}
		name := names[t.ID]
		parent := byID[t.After]
		pd, known := descs[t.After]
		switch {
		case parent == nil || parent == t:
			bad(t.ID, "after", "invalid_follow", name+": choose which destination of this post it follows.")
			continue
		case !d.Text:
			bad(t.ID, "after", "cannot_follow", d.Name+" cannot post text on its own, so it cannot be a follow-up. Follow-ups go to "+textPlatforms()+".")
		case !known:
			continue
		case !pd.Links:
			bad(t.ID, "after", "parent_has_no_link", fmt.Sprintf("A %s post has no public link to share, so nothing can follow it.", pd.Name))
		}
		depth, cur := 0, t
		for cur != nil && cur.After != "" && depth <= maxFollow {
			cur, depth = byID[cur.After], depth+1
			if cur == t {
				depth = maxFollow + 1
			}
		}
		if depth > maxFollow {
			bad(t.ID, "after", "follow_loop", name+": follow-ups form a loop or a chain longer than 5.")
		}
		if parent.ScheduleAt == nil && parent.After == "" {
			for _, f := range pd.Fields {
				if o := slices.IndexFunc(f.Options, func(o Option) bool { return o.Private && o.Value == parent.Options[f.Key] }); o >= 0 {
					bad(t.ID, "after", "parent_is_private", fmt.Sprintf("%s: the %s post is %s, so its link would not open. Make it unlisted or public.", name, pd.Name, strings.ToLower(f.Options[o].Label)))
				}
			}
		}
		if t.Delay < 0 || t.Delay > 7*24*60 {
			bad(t.ID, "delay", "invalid_delay", name+": the delay is 0 to 10080 minutes.")
		}
		if strings.TrimSpace(t.Text) == "" {
			bad(t.ID, "text", "missing_text", name+": write the text of the follow-up.")
			continue
		}
		vars := followVars(cmp.Or(parent.Title, p.Title), names[parent.ID], pd, pd.LinkExample)
		if _, _, err := fill(followText(t.Text, p.Tags, d), vars, d.Body); err != nil {
			bad(t.ID, "text", "text_too_long", name+": "+err.Error())
		}
	}
	if len(problems) > 0 {
		for _, t := range p.Targets {
			os.RemoveAll(filepath.Join(s.dir, "thumbnails", p.ID+"-"+t.ID))
		}
		return Post{}, &PublishError{Code: "invalid_post", Problems: problems}
	}
	for i := range p.Targets {
		p.Targets[i].log(now, "Created.")
	}
	return p, nil
}

func (s *PostService) checkMedia(p *Post, t *Target, d Description, name string, bad func(target, field, code, msg string)) {
	if len(p.Media) == 0 {
		bad(t.ID, "media", "missing_media", name+": add a video or pictures.")
		return
	}
	why, code := d.mediaProblem(p.Media)
	if why != "" {
		bad(t.ID, "media", code, why)
	}
	title, desc := texts(p, t, d)
	switch {
	case d.Title.Required && title == "":
		bad(t.ID, "title", "missing_title", name+": write a title.")
	case d.Title.Max > 0 && d.Title.length(title) > d.Title.Max:
		bad(t.ID, "title", "title_too_long", fmt.Sprintf("%s: the title has %d characters and %s takes %d.", name, d.Title.length(title), d.Name, d.Title.Max))
	}
	unit := "characters"
	if d.Body.Bytes {
		unit = "bytes"
	}
	switch {
	case d.Body.Required && strings.TrimSpace(desc) == "":
		bad(t.ID, "description", "missing_description", name+": write a description.")
	case d.Body.Max > 0 && d.Body.length(desc) > d.Body.Max && d.captioned(t.Options):
		bad(t.ID, "description", "description_too_long", fmt.Sprintf("%s: the description has %d %s and %s takes %d.", name, d.Body.length(desc), unit, d.Name, d.Body.Max))
	}
	if d.Forbidden != "" && strings.ContainsAny(title+desc, d.Forbidden) {
		bad(t.ID, "description", "forbidden_characters", fmt.Sprintf("%s: %s does not take these characters in the title or description: %s", name, d.Name, d.Forbidden))
	}
	if why != "" {
		return
	}
	videos := 0
	for _, m := range p.Media {
		if m.Kind == "video" {
			videos++
		}
	}
	switch why := d.rulesProblem(p.Media, t.Options); {
	case why != "":
		bad(t.ID, "media", "media_not_accepted", name+": "+why)
	case videos > max(d.Videos, 1):
		bad(t.ID, "media", "media_not_accepted", fmt.Sprintf("%s takes one video per post. Remove the other videos or this account.", d.Name))
	}
}

// keepThumbnails turns a picture sent as a data URL (a frame the window grabbed) into a file of this device,
// so the post record stays small.
func (s *PostService) keepThumbnails(d Description, id string, opts map[string]any) error {
	for _, f := range d.Fields {
		v, _ := opts[f.Key].(string)
		head, data, ok := strings.Cut(v, ";base64,")
		if f.Type != "image" || !ok || !strings.HasPrefix(head, "data:image/") {
			continue
		}
		ext := map[string]string{"data:image/png": ".png", "data:image/jpeg": ".jpg", "data:image/webp": ".webp"}[head]
		if ext == "" {
			return errors.New(f.Label + " is a PNG, JPEG or WebP picture")
		}
		b, err := base64.StdEncoding.DecodeString(data)
		if err != nil {
			return errors.New(f.Label + " is not a valid picture")
		}
		dir := filepath.Join(s.dir, "thumbnails", id)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		path := filepath.Join(dir, f.Key+ext)
		if err := writeFile(path, b); err != nil {
			return err
		}
		opts[f.Key] = path
	}
	return nil
}

func (t *Target) log(at time.Time, text string) {
	t.History = append(t.History, Event{At: at.UTC(), Text: text})
	if len(t.History) > maxHistory {
		t.History = slices.Delete(t.History, 0, len(t.History)-maxHistory)
	}
}

func (p *Post) target(id string) *Target {
	for i := range p.Targets {
		if p.Targets[i].ID == id {
			return &p.Targets[i]
		}
	}
	return nil
}

// status sums the targets up for the list: running, failed, done, partlyDone or waiting.
func (p *Post) status() string {
	running, failed, done := false, false, 0
	for _, t := range p.Targets {
		switch t.Status {
		case StatusUploading, StatusProcessing, StatusPosting:
			running = true
		case StatusFailed, StatusBlocked:
			failed = true
		case StatusPublished, StatusDraft, StatusCancelled, StatusRemoved:
			done++
		}
	}
	switch {
	case running:
		return "running"
	case failed:
		return "failed"
	case done == len(p.Targets):
		return "done"
	case done > 0:
		return "partlyDone"
	}
	return "waiting"
}

func (s *PostService) all() ([]Post, error) {
	raw, err := s.store.List("post")
	if err != nil {
		return nil, err
	}
	posts := make([]Post, 0, len(raw))
	for _, b := range raw {
		var p Post
		if err := json.Unmarshal(b, &p); err != nil {
			return nil, err
		}
		posts = append(posts, p)
	}
	slices.SortFunc(posts, func(a, b Post) int { return b.CreatedAt.Compare(a.CreatedAt) })
	return posts, nil
}

// save writes the post and tells the window and the watchers. The caller holds s.mu.
func (s *PostService) save(p *Post) error {
	p.Status = p.status()
	if err := s.store.Put("post/"+p.ID, p); err != nil {
		return err
	}
	s.announce(p)
	return nil
}

// announce tells the window and the watchers about a post. The caller holds s.mu.
func (s *PostService) announce(p *Post) {
	for ch := range s.watchers {
		select {
		case ch <- *p:
		default:
		}
	}
	app := application.Get()
	if app != nil {
		app.Event.Emit("post", *p)
	}
	if b, err := s.batch(p.BatchID); err == nil && app != nil {
		app.Event.Emit("batch", s.batchStatus(b))
	}
}

// remote takes a post another device changed: work of this device on a destination cancelled or removed there
// stops, and the window hears of it as of a local change.
func (s *PostService) remote(id string, value []byte, deleted bool) {
	s.mu.Lock()
	var p Post
	// a change can be stale by the time it arrives, and the sync reports a key missing while it reorders writes:
	// what the store holds now decides
	ok, err := s.store.Get("post/"+id, &p)
	switch {
	case err == nil:
		deleted = !ok
	case !deleted && json.Unmarshal(value, &p) != nil:
		s.mu.Unlock()
		return
	}
	for key := range s.running {
		postID, targetID, _ := strings.Cut(key, "/")
		if postID != id {
			continue
		}
		if t := p.target(targetID); deleted || t == nil || t.Status == StatusCancelled {
			s.release(key)
		}
	}
	if !deleted {
		s.announce(&p)
	}
	s.mu.Unlock()
	if app := application.Get(); deleted && app != nil {
		app.Event.Emit("post:removed", id)
	}
	s.kick()
}

func (s *PostService) remoteBatch(id string) {
	b, err := s.batch(id)
	if app := application.Get(); err == nil && app != nil {
		app.Event.Emit("batch", s.batchStatus(b))
	}
}

// kick runs the engine now instead of at the next tick, unless Myna is closing.
func (s *PostService) kick() {
	s.kickMu.Lock()
	defer s.kickMu.Unlock()
	if s.ctx.Err() == nil {
		s.work.Go(s.tick)
	}
}

// change runs fn on one target under the lock and saves the post.
func (s *PostService) change(postID, targetID string, fn func(p *Post, t *Target)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var p Post
	if ok, err := s.store.Get("post/"+postID, &p); !ok || err != nil {
		return
	}
	if t := p.target(targetID); t != nil {
		fn(&p, t)
		s.save(&p)
	}
}

func (s *PostService) device() (string, error) {
	a, err := s.accounts.account()
	if err != nil {
		return "", err
	}
	return a.Device, nil
}

func (s *PostService) clock() time.Time { return s.now().UTC() }

func randomID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

var errImported = codeErr("read_only", "this video was made outside Myna, so Myna only shows it. Change it on the platform")

// editable is get for the actions that change a destination: Myna never changes an imported one.
func (s *PostService) editable(postID, targetID string) (Post, Target, error) {
	p, t, err := s.get(postID, targetID)
	if err == nil && p.Origin == OriginPlatform {
		err = errImported
	}
	return p, t, err
}

func (s *PostService) get(postID, targetID string) (Post, Target, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var p Post
	ok, err := s.store.Get("post/"+postID, &p)
	if err != nil {
		return Post{}, Target{}, err
	}
	if t := p.target(targetID); ok && t != nil {
		return p, *t, nil
	}
	return Post{}, Target{}, codeErr("not_found", "there is no such post")
}

// Retry sends a failed or cancelled destination again, and only that one.
func (s *PostService) Retry(postID, targetID string) error {
	p, t, err := s.editable(postID, targetID)
	if err != nil {
		return err
	}
	if device, err := s.device(); err != nil || t.OwnerDevice != device {
		return codeErr("other_device", "only the computer that made this post has its file. Retry it there")
	}
	d := describe(t.Platform)
	if t.Status != StatusFailed && t.Status != StatusCancelled {
		return errors.New("myna: only a failed or cancelled post can be retried")
	}
	if t.ExternalID != "" && d.Schedule == ScheduleNative && t.Status == StatusCancelled {
		return fmt.Errorf("myna: it is still on %s as a private video. Reschedule it or publish it now", d.Name)
	}
	if t.After != "" {
		parent := p.target(t.After)
		if parent == nil || parent.Status != StatusPublished {
			return errors.New("myna: it goes out after the post it follows, which is not published yet. Retry that one first")
		}
	}
	for _, m := range p.Media {
		if t.After != "" {
			break
		}
		if m.Path == "" {
			return errors.New("myna: Myna does not know where this file was. Publish it again")
		}
		if _, err := os.Stat(m.Path); err != nil {
			return fmt.Errorf("myna: The %s file moved or was deleted. Put it back at %s and retry.%s", m.Kind, m.Path, sandboxFileHint(m.Path))
		}
	}
	a, err := s.platforms.account(t.AccountID)
	if err != nil {
		return errors.New("myna: the account was removed from Myna. Publish it again with another account")
	}
	if !a.Connected {
		return fmt.Errorf("myna: reconnect %s on %s in Accounts first", a.Name, d.Name)
	}
	clean, wrong := d.check(t.Options)
	if len(wrong) > 0 {
		return errors.New("myna: " + wrong[slices.Sorted(maps.Keys(wrong))[0]])
	}
	now := s.clock()
	s.change(postID, targetID, func(_ *Post, t *Target) {
		t.Status, t.Progress, t.Note, t.URL, t.ExternalID, t.NextRun, t.Tries, t.Options = StatusWaiting, 0, "", "", "", nil, 0, clean
		if t.ScheduleAt != nil && !t.ScheduleAt.After(now) {
			t.ScheduleAt = nil
		}
		t.log(now, "Retry.")
	})
	s.work.Go(s.tick)
	return nil
}

// Cancel stops one destination. A video the platform already holds for a time is unscheduled and stays private
// there (YouTube), or is deleted there (Facebook); its follow-ups are cancelled too.
func (s *PostService) Cancel(ctx context.Context, postID, targetID string) error {
	_, t, err := s.editable(postID, targetID)
	if err != nil {
		return err
	}
	d := describe(t.Platform)
	native := t.Status == StatusScheduled && t.ExternalID != "" && t.After == ""
	resend := false
	switch {
	case native && d.CancelDeletes && (t.ScheduleAt == nil || !t.ScheduleAt.After(s.clock())):
		return codeErr("invalid_state", "it has already gone out on "+d.Name)
	case native:
		err := s.setSchedule(ctx, t, time.Time{}, "private")
		if resend = errors.Is(err, errResend); err != nil && !resend {
			return err
		}
	case t.Status == StatusPublished || t.Status == StatusDraft || t.Status == StatusFailed || t.Status == StatusCancelled || t.Status == StatusRemoved:
		return errors.New("myna: it has already finished")
	}
	now := s.clock()
	s.change(postID, targetID, func(_ *Post, t *Target) {
		s.release(postID + "/" + t.ID)
		t.Status, t.NextRun, t.Queue = StatusCancelled, nil, 0
		t.Note = "Cancelled."
		switch {
		case resend:
			t.ExternalID, t.URL, t.PublicAt = "", "", nil
			t.Note = "Cancelled. Myna deleted it from " + d.Name + "."
		case native:
			t.Note = "Cancelled. It stays on " + d.Name + " as a private video."
		}
		t.log(now, t.Note)
	})
	saveSession(s.dir, postID+"-"+targetID, nil)
	s.work.Go(s.tick)
	return nil
}

// Reschedule moves the time of a destination that has not gone out yet, on the platform too when it holds it, or,
// where the platform cannot move it, deletes it there and sends it again.
func (s *PostService) Reschedule(ctx context.Context, postID, targetID string, at time.Time) error {
	p, t, err := s.editable(postID, targetID)
	if err != nil {
		return err
	}
	d := describe(t.Platform)
	at = at.UTC()
	switch {
	case t.After != "":
		return errors.New("myna: a follow-up goes out after the post it follows. Change its delay instead")
	case d.Schedule == ScheduleNone:
		return errors.New("myna: " + d.Name + " cannot schedule")
	case at.Before(s.clock().Add(time.Minute)):
		return errors.New("myna: choose a time at least a minute from now")
	}
	held := t.ExternalID != "" && d.Schedule == ScheduleNative && (t.Status == StatusScheduled || t.Status == StatusCancelled)
	resend := false
	switch {
	case held:
		if resends(t, at, "private") {
			if err := s.resendable(p, t); err != nil {
				return err
			}
		}
		err := s.setSchedule(ctx, t, at, "private")
		if resend = errors.Is(err, errResend); resend {
			held = false
		} else if err != nil {
			return err
		}
	case t.Status != StatusWaiting && t.Status != StatusScheduled:
		return errors.New("myna: only a post that has not gone out can be rescheduled")
	}
	now := s.clock()
	s.change(postID, targetID, func(_ *Post, t *Target) {
		t.ScheduleAt, t.Note = &at, ""
		if held {
			t.Status, t.PublicAt, t.NextRun = StatusScheduled, &at, &at
		} else {
			t.Status, t.NextRun, t.ExternalID, t.URL, t.PublicAt = StatusWaiting, nil, "", "", nil
		}
		if resend {
			t.log(now, "Myna deleted it from "+d.Name+" and sends it again for "+at.Format(time.RFC3339)+".")
		}
		t.log(now, "Rescheduled for "+at.Format(time.RFC3339)+".")
	})
	s.work.Go(s.tick)
	return nil
}

// PublishNow makes a scheduled destination go out at once.
func (s *PostService) PublishNow(ctx context.Context, postID, targetID string) error {
	p, t, err := s.editable(postID, targetID)
	if err != nil {
		return err
	}
	d := describe(t.Platform)
	held := t.ExternalID != "" && t.After == "" && d.Schedule == ScheduleNative && (t.Status == StatusScheduled || t.Status == StatusCancelled)
	resend := false
	switch {
	case held:
		if resends(t, time.Time{}, "public") {
			if err := s.resendable(p, t); err != nil {
				return err
			}
		}
		err := s.setSchedule(ctx, t, time.Time{}, "public")
		if resend = errors.Is(err, errResend); err != nil && !resend {
			return err
		}
	case t.Status != StatusWaiting && t.Status != StatusScheduled:
		return errors.New("myna: only a post that has not gone out can be published now")
	}
	now := s.clock()
	s.change(postID, targetID, func(_ *Post, t *Target) {
		t.ScheduleAt, t.Note = nil, ""
		if resend {
			t.Status, t.NextRun, t.ExternalID, t.URL, t.PublicAt = StatusWaiting, nil, "", "", nil
			t.log(now, "Publish now: Myna deleted the scheduled one from "+d.Name+" and sends it again.")
			return
		}
		if held {
			t.Status, t.PublicAt, t.NextRun = StatusPublished, &now, nil
			t.log(now, "Made public now.")
			return
		}
		if t.Status == StatusScheduled {
			t.NextRun = &now
		}
		t.log(now, "Publish now.")
	})
	s.work.Go(s.tick)
	return nil
}

// DeleteFromPlatform deletes the video from the platform. The window asks first.
func (s *PostService) DeleteFromPlatform(ctx context.Context, postID, targetID string) error {
	_, t, err := s.editable(postID, targetID)
	if err != nil {
		return err
	}
	if t.ExternalID == "" || t.After != "" {
		return errors.New("myna: there is nothing of it to delete on the platform")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	access, err := s.platforms.access(ctx, t.AccountID)
	if err != nil {
		return err
	}
	if err := platformByID(t.Platform).Delete(ctx, access, t.ExternalID); err != nil {
		return err
	}
	now := s.clock()
	d := describe(t.Platform)
	s.change(postID, targetID, func(_ *Post, t *Target) {
		t.Status, t.URL, t.ExternalID, t.NextRun, t.PublicAt = StatusCancelled, "", "", nil, nil
		t.Note = "Deleted from " + d.Name + "."
		t.log(now, t.Note)
	})
	s.work.Go(s.tick)
	return nil
}

func (s *PostService) setSchedule(ctx context.Context, t Target, at time.Time, privacy string) error {
	pl := platformByID(t.Platform)
	if pl == nil {
		return errUnknownPlatform
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	access, err := s.platforms.access(ctx, t.AccountID)
	if err != nil {
		return err
	}
	return pl.SetSchedule(ctx, access, t.ExternalID, at, privacy)
}

// resendable says why Myna could not send a destination again, checked before a change that deletes it on the
// platform to send it again.
func (s *PostService) resendable(p Post, t Target) error {
	d := describe(t.Platform)
	if t.ScheduleAt == nil || !t.ScheduleAt.After(s.clock()) {
		return codeErr("invalid_state", "it has already gone out on "+d.Name)
	}
	if device, err := s.device(); err != nil || t.OwnerDevice != device {
		return codeErr("other_device", "only the computer that made this post can change it on "+d.Name+", as it may send it again. Change it there")
	}
	for _, m := range p.Media {
		if _, err := os.Stat(m.Path); err != nil {
			return fmt.Errorf("myna: The %s file moved or was deleted. Put it back at %s first: %s may need it sent again to change it.", m.Kind, m.Path, d.Name)
		}
	}
	return nil
}

// Remove forgets a post in Myna, stopping what still runs. What is on the platforms stays there.
func (s *PostService) Remove(postID string) error {
	if p, err := s.Post(postID); err == nil && p.Origin == OriginPlatform && !slices.ContainsFunc(p.Targets, func(t Target) bool { return t.Status == StatusRemoved }) {
		return errImported
	}
	return s.remove(postID)
}

func (s *PostService) remove(postID string) error {
	s.mu.Lock()
	var p Post
	ok, err := s.store.Get("post/"+postID, &p)
	if err == nil && ok {
		for _, t := range p.Targets {
			s.release(p.ID + "/" + t.ID)
			saveSession(s.dir, p.ID+"-"+t.ID, nil)
			os.RemoveAll(filepath.Join(s.dir, "thumbnails", p.ID+"-"+t.ID))
		}
		err = s.store.Delete("post/" + postID)
	}
	s.mu.Unlock()
	s.work.Go(s.tick)
	return err
}

type PreviewInput struct {
	Text           string   `json:"text"`
	Platform       string   `json:"platform"`
	ParentPlatform string   `json:"parentPlatform"`
	Title          string   `json:"title"`
	Account        string   `json:"account"`
	URL            string   `json:"url"`
	Thumbnail      string   `json:"thumbnail"`
	Tags           []string `json:"tags"`
}

type Preview struct {
	Text      string   `json:"text"`
	Length    int      `json:"length"`
	Limit     int      `json:"limit"`
	Thumbnail bool     `json:"thumbnail"`
	Problems  []string `json:"problems"`
}

// Preview shows a follow-up as it will go out. Without the parent's link yet, it uses one of the usual length.
func (s *PostService) Preview(in PreviewInput) Preview {
	d, pd := describe(in.Platform), describe(in.ParentPlatform)
	out := Preview{Limit: d.Body.Max, Thumbnail: in.Thumbnail != "", Problems: []string{}}
	if platformByID(in.Platform) == nil || !d.Text {
		out.Problems = append(out.Problems, d.Name+" cannot post a follow-up.")
	}
	if platformByID(in.ParentPlatform) == nil || !pd.Links {
		out.Problems = append(out.Problems, "A "+pd.Name+" post has no public link to share.")
	}
	link := cmp.Or(in.URL, pd.LinkExample)
	text, n, err := fill(followText(in.Text, in.Tags, d), followVars(in.Title, in.Account, pd, link), d.Body)
	if err != nil {
		out.Problems = append(out.Problems, err.Error())
	}
	out.Text, out.Length = text, n
	return out
}

type Length struct {
	Title       int `json:"title"`
	Description int `json:"description"`
}

// Lengths counts the title and text of each destination of a draft post, by target ID, as its platform counts
// them and as the check before posting does, hashtags included.
func (s *PostService) Lengths(n NewPost) (map[string]Length, error) {
	accounts, err := s.platforms.Accounts()
	if err != nil {
		return nil, err
	}
	p := Post{Title: strings.TrimSpace(n.Title), Description: n.Description, Tags: n.Tags}
	out := map[string]Length{}
	for _, t := range n.Targets {
		i := slices.IndexFunc(accounts, func(a Account) bool { return a.ID == t.AccountID })
		if i < 0 || t.After != "" {
			continue
		}
		pl := platformByID(accounts[i].Platform)
		if pl == nil {
			continue
		}
		d := pl.Describe()
		t.Title = strings.TrimSpace(t.Title)
		title, desc := texts(&p, &t, d)
		out[t.ID] = Length{Title: d.Title.length(title), Description: d.Body.length(desc)}
	}
	return out, nil
}

type Plan struct {
	Target string     `json:"target"`
	Mode   string     `json:"mode"`
	At     *time.Time `json:"at"`
	Text   string     `json:"text"`
}

// Plans says in a sentence how each destination of a draft post will go out. Times are shown in this computer's
// time zone.
func (s *PostService) Plans(n NewPost) ([]Plan, error) {
	accounts, err := s.platforms.Accounts()
	if err != nil {
		return nil, err
	}
	descs := map[string]Description{}
	for _, t := range n.Targets {
		if i := slices.IndexFunc(accounts, func(a Account) bool { return a.ID == t.AccountID }); i >= 0 && platformByID(accounts[i].Platform) != nil {
			descs[t.ID] = describe(accounts[i].Platform)
		}
	}
	out := make([]Plan, 0, len(n.Targets))
	for _, t := range n.Targets {
		d := descs[t.ID]
		action := d.Action
		if p, ok := platformByID(d.ID).(actionPlatform); ok {
			action = p.ActionFor(t.Options)
		}
		at := cmp.Or(t.ScheduleAt, n.ScheduleAt)
		pl := Plan{Target: t.ID, Mode: d.Schedule}
		when := ""
		if at != nil {
			utc := at.UTC()
			slots, _ := s.Slots(t.AccountID)
			pl.At, when = &utc, clockTime(utc, time.Local, slots.Zone)
		}
		switch {
		case d.ID == "":
			pl.Text = "Choose an account."
		case t.After != "":
			pl.Mode = "follow"
			pl.Text = fmt.Sprintf("Myna posts it on %s after the %s post is public", d.Name, cmp.Or(descs[t.After].Name, "other"))
			if t.Delay > 0 {
				pl.Text += fmt.Sprintf(", %d minutes later", t.Delay)
			}
			pl.Text += ". Myna must be open on this computer then."
		case at == nil:
			pl.Text = "Myna will " + action + " now."
		case d.Schedule == ScheduleNative:
			now := s.clock()
			send, native := sendAt(platformByID(d.ID), t.Options, *at, now)
			switch {
			case !native:
				pl.Mode = ScheduleApp
				why := fmt.Sprintf("It is too close to its time for Myna to hand it to %s", d.Name)
				if w, ok := platformByID(d.ID).(windowPlatform); ok {
					if _, _, can := w.Window(t.Options); !can {
						why = fmt.Sprintf("%s cannot schedule this kind of post", d.Name)
					}
				}
				pl.Text = fmt.Sprintf("%s, so Myna must be open at %s to %s. If it is closed then, it goes out when Myna opens.", why, when, action)
			case send.After(now):
				pl.Mode = ScheduleApp
				slots, _ := s.Slots(t.AccountID)
				pl.Text = fmt.Sprintf("Myna sends it to %s from %s, when %s can hold it, so Myna must be open once after that. %s then publishes it at %s even if Myna is closed.", d.Name, clockTime(send.UTC(), time.Local, slots.Zone), d.Name, d.Name, when)
			default:
				pl.Text = fmt.Sprintf("%s will publish it at %s even if Myna is closed.", d.Name, when)
			}
		case d.Schedule == ScheduleApp && d.LateOK:
			pl.Text = fmt.Sprintf("Myna must be open on this computer at %s to %s. If it is closed then, it goes out when Myna opens.", when, action)
		case d.Schedule == ScheduleApp:
			pl.Text = fmt.Sprintf("Myna must be open on this computer at %s to %s. It is skipped if Myna opens more than 2 hours late.", when, action)
		default:
			pl.Text = d.Name + " cannot schedule."
		}
		out = append(out, pl)
	}
	return out, nil
}

// clockTime writes a time as people read it, "Tue, Dec 1 at 23:00", in this computer's zone, with the zone's short
// name only when the destination plans in another zone (the zone of its posting slots).
func clockTime(at time.Time, here *time.Location, zone string) string {
	local := at.In(here)
	s := local.Format("Mon, Jan 2 at 15:04")
	if loc, err := time.LoadLocation(zone); zone != "" && err == nil {
		_, theirs := at.In(loc).Zone()
		name, ours := local.Zone()
		if theirs != ours {
			s += " " + name
		}
	}
	return s
}

type ApproveResult struct {
	Post *Post `json:"post"`
	// PastTimes is set, and nothing done, when a time of the post has passed: approve again with sendNow to post
	// those now.
	PastTimes bool `json:"pastTimes"`
}

// Approve lets a post an agent made go out with the schedule it has.
func (s *PostService) Approve(postID string, sendNow bool) (*ApproveResult, error) {
	return s.approve(postID, sendNow, OriginWindow)
}

func (s *PostService) approve(postID string, sendNow bool, by string) (*ApproveResult, error) {
	now := s.clock()
	s.mu.Lock()
	var p Post
	ok, err := s.store.Get("post/"+postID, &p)
	switch {
	case err != nil:
	case !ok:
		err = codeErr("not_found", "there is no such post")
	case p.Approval.State != ApprovalAwaiting:
		err = codeErr("invalid_state", "this post is not waiting for approval")
	}
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	past := slices.ContainsFunc(p.Targets, func(t Target) bool { return t.ScheduleAt != nil && t.ScheduleAt.Before(now.Add(time.Minute)) })
	if past && !sendNow {
		s.mu.Unlock()
		return &ApproveResult{Post: &p, PastTimes: true}, nil
	}
	for i := range p.Targets {
		t := &p.Targets[i]
		if t.ScheduleAt != nil && t.ScheduleAt.Before(now.Add(time.Minute)) {
			t.ScheduleAt = nil
		}
		t.log(now, "Approved.")
	}
	p.Approval = Approval{State: ApprovalApproved, By: by, At: now}
	err = s.save(&p)
	s.mu.Unlock()
	s.work.Go(s.tick)
	return &ApproveResult{Post: &p}, err
}

func (s *PostService) Reject(postID string) error {
	return s.reject(postID, OriginWindow)
}

func (s *PostService) reject(postID string, by string) error {
	now := s.clock()
	s.mu.Lock()
	defer s.mu.Unlock()
	var p Post
	if ok, err := s.store.Get("post/"+postID, &p); err != nil || !ok {
		return cmp.Or(err, codeErr("not_found", "there is no such post"))
	}
	if p.Approval.State != ApprovalAwaiting {
		return codeErr("invalid_state", "this post is not waiting for approval")
	}
	p.Approval = Approval{State: ApprovalRejected, By: by, At: now}
	for i := range p.Targets {
		p.Targets[i].Status, p.Targets[i].Note = StatusCancelled, "Rejected."
		p.Targets[i].log(now, "Rejected.")
	}
	return s.save(&p)
}

func (s *PostService) ApproveMany(postIDs []string, sendNow bool) []BulkResult {
	out := make([]BulkResult, 0, len(postIDs))
	for _, id := range postIDs {
		res := BulkResult{PostID: id, Result: "done"}
		r, err := s.Approve(id, sendNow)
		switch {
		case err != nil:
			res.Result, res.Reason = "failed", plain(err)
		case r.PastTimes:
			res.Result, res.Reason = "skipped", "A time of this post has passed. Approve it with send now."
		}
		out = append(out, res)
	}
	return out
}

func (s *PostService) RejectMany(postIDs []string) []BulkResult {
	out := make([]BulkResult, 0, len(postIDs))
	for _, id := range postIDs {
		res := BulkResult{PostID: id, Result: "done"}
		if err := s.Reject(id); err != nil {
			res.Result, res.Reason = "failed", plain(err)
		}
		out = append(out, res)
	}
	return out
}
