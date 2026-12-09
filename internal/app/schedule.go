// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/ciranda-dev/myna/internal/awake"
	"github.com/ciranda-dev/myna/internal/web"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// Session is a platform's upload session, kept on this device so a cut upload continues where it stopped.
type Session struct {
	URL       string    `json:"url"`
	ID        string    `json:"id"`
	ExpiresAt time.Time `json:"expiresAt"`
	// Items are the parts already sent of a post made of several, such as an Instagram carousel.
	Items []string `json:"items,omitempty"`
}

func loadSession(dir, id string) *Session {
	b, err := os.ReadFile(filepath.Join(dir, "uploads", id+".json"))
	if err != nil {
		return nil
	}
	var se Session
	if json.Unmarshal(b, &se) != nil || time.Now().After(se.ExpiresAt) {
		return nil
	}
	return &se
}

func saveSession(dir, id string, se *Session) error {
	path := filepath.Join(dir, "uploads", id+".json")
	if se == nil {
		os.Remove(path)
		return nil
	}
	b, err := json.Marshal(se)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return writeFile(path, b)
}

// tick moves every target of this device one step: it holds the lock only to decide, and starts the network work
// after letting it go.
func (s *PostService) tick() {
	defer report("running the engine")
	for _, start := range s.plan() {
		start()
	}
}

// pausedBatches are the batches whose items wait for a resume.
func (s *PostService) pausedBatches() map[string]bool {
	paused := map[string]bool{}
	if raw, err := s.store.List("batch"); err == nil {
		for id, b := range raw {
			var batch Batch
			if json.Unmarshal(b, &batch) == nil && batch.Paused {
				paused[id] = true
			}
		}
	}
	return paused
}

// plan decides under the lock and returns the work to start. Work starts only once its post is saved as started:
// otherwise a crash or the next tick would send it a second time.
func (s *PostService) plan() []func() {
	device, err := s.device()
	if err != nil {
		return nil
	}
	now := s.clock()
	type work struct {
		p     *Post
		key   string
		start func()
	}
	var starts []work
	s.mu.Lock()
	defer s.mu.Unlock()
	posts, err := s.all()
	if err != nil {
		log.Printf("myna: reading posts: %v", err)
		return nil
	}
	var queue queueState
	s.store.Get("queue", &queue)
	pausedBatches := s.pausedBatches()
	type upload struct {
		p   *Post
		t   *Target
		due time.Time
	}
	var ready []upload
	changed := map[*Post]bool{}
	pending := 0
	for i := range posts {
		p := &posts[i]
		if p.Approval.State == ApprovalAwaiting || p.Approval.State == ApprovalRejected {
			continue
		}
		for j := range p.Targets {
			t := &p.Targets[j]
			if t.OwnerDevice != device {
				continue
			}
			if _, busy := s.running[p.ID+"/"+t.ID]; !busy {
				ch, start, up := s.step(p, t, now)
				changed[p] = changed[p] || ch
				if start != nil {
					starts = append(starts, work{p, p.ID + "/" + t.ID, start})
				}
				if up {
					ready = append(ready, upload{p, t, *cmp.Or(t.NextRun, &p.CreatedAt)})
				}
			}
			switch t.Status {
			case StatusWaiting, StatusUploading, StatusProcessing, StatusPosting:
				pending++
			case StatusScheduled:
				if t.ExternalID == "" {
					pending++
				}
			}
		}
	}
	// a post made by hand goes before the items of a batch, then the one due first
	slices.SortStableFunc(ready, func(a, b upload) int {
		if (a.p.BatchID == "") != (b.p.BatchID == "") {
			if a.p.BatchID == "" {
				return -1
			}
			return 1
		}
		return a.due.Compare(b.due)
	})
	busy := map[string]bool{}
	for _, account := range s.uploads {
		busy[account] = true
	}
	place := 0
	for _, u := range ready {
		note := ""
		switch {
		case queue.Paused:
			note = "The upload queue is paused."
		case pausedBatches[u.p.BatchID]:
			note = "This batch is paused."
		case len(s.uploads) >= s.maxUploads || busy[u.t.AccountID]:
			note = "Waiting for a free upload slot."
		}
		if note == "" {
			busy[u.t.AccountID] = true
			u.t.Queue = 0
			starts = append(starts, work{u.p, u.p.ID + "/" + u.t.ID, s.begin(u.p, u.t, now)})
			changed[u.p] = true
			continue
		}
		place++
		if u.t.Queue != place || u.t.Note != note {
			u.t.Queue, u.t.Note = place, note
			changed[u.p] = true
		}
	}
	unsaved := map[*Post]bool{}
	for p, ch := range changed {
		if ch {
			if err := s.save(p); err != nil {
				log.Printf("myna: saving post %s: %v", p.ID, err)
				unsaved[p] = true
			}
		}
	}
	if pending != s.pending {
		s.pending = pending
		awake.Keep(pending > 0)
		if app := application.Get(); app != nil {
			app.Event.Emit("pending", pending)
		}
	}
	var out []func()
	for _, w := range starts {
		if unsaved[w.p] {
			s.release(w.key)
			continue
		}
		out = append(out, w.start)
	}
	return out
}

// step moves one target. It returns whether it changed, the work to start, and whether it is an upload waiting for
// a place in the queue.
func (s *PostService) step(p *Post, t *Target, now time.Time) (bool, func(), bool) {
	pl := platformByID(t.Platform)
	if pl == nil {
		if t.Status == StatusWaiting || t.Status == StatusScheduled {
			s.fail(p, t, now, "Myna does not post to "+t.Platform+" anymore.")
			return true, nil, false
		}
		return false, nil, false
	}
	d := pl.Describe()
	switch t.Status {
	case StatusScheduled:
		if t.NextRun != nil && t.NextRun.After(now) {
			return false, nil, false
		}
		if t.ExternalID != "" && t.After == "" {
			t.Status, t.NextRun = StatusPublished, nil
			t.log(now, d.Name+" made it public at the scheduled time.")
			return true, nil, false
		}
		if t.NextRun != nil && !d.LateOK && now.Sub(*t.NextRun) > missedAfter {
			s.fail(p, t, now, "Missed while Myna was closed. Retry to post now.")
			return true, nil, false
		}
		if t.After != "" {
			return true, s.begin(p, t, now), false
		}
		// a post held for the platform's window that is now too close to its time waits for it instead
		if t.ScheduleAt != nil && t.ScheduleAt.After(now) {
			if send, native := sendAt(pl, t.Options, *t.ScheduleAt, now); send.After(now) {
				hold(t, d, send, native)
				return true, nil, false
			}
		}
		return false, nil, true
	case StatusWaiting, StatusBlocked:
		if t.After != "" {
			ch, start := s.follow(p, t, d, now)
			return ch, start, false
		}
		if t.ScheduleAt != nil && t.ScheduleAt.After(now) {
			if at, native := sendAt(pl, t.Options, *t.ScheduleAt, now); at.After(now) {
				t.Status = StatusScheduled
				hold(t, d, at, native)
				t.log(now, "Myna sends it at "+at.Format(time.RFC3339)+".")
				return true, nil, false
			}
		}
		return false, nil, true
	}
	return false, nil, false
}

// hold keeps a destination in Myna until at. A platform that schedules itself does not hold this one yet, so the
// note says Myna must be open then.
func hold(t *Target, d Description, at time.Time, native bool) {
	t.NextRun = &at
	if d.Schedule != ScheduleNative {
		return
	}
	t.Note = "Myna must be open at " + at.Format(time.RFC3339) + " to send it to " + d.Name + "."
	if native {
		t.Note += " " + d.Name + " then publishes it at " + t.ScheduleAt.Format(time.RFC3339) + ", even if Myna is closed."
	}
}

func (s *PostService) follow(p *Post, t *Target, d Description, now time.Time) (bool, func()) {
	parent := p.target(t.After)
	if parent == nil {
		s.fail(p, t, now, "The post it follows was removed.")
		return true, nil
	}
	pd := describe(parent.Platform)
	switch {
	case parent.Status == StatusFailed || parent.Status == StatusBlocked:
		if t.Status == StatusBlocked {
			return false, nil
		}
		t.Status, t.NextRun = StatusBlocked, nil
		t.Note = "The " + pd.Name + " post failed. This goes out on its own if that one is retried and published."
		t.log(now, t.Note)
		return true, nil
	case parent.Status == StatusCancelled:
		t.Status, t.NextRun = StatusCancelled, nil
		t.Note = "Cancelled because the " + pd.Name + " post was cancelled."
		t.log(now, t.Note)
		return true, nil
	case parent.Status == StatusDraft:
		s.fail(p, t, now, "The "+pd.Name+" post went to drafts, so it has no public link.")
		return true, nil
	case parent.Status == StatusPublished || parent.Status == StatusScheduled && parent.ExternalID != "" && parent.PublicAt != nil && !parent.PublicAt.After(now):
		changed := t.Status == StatusBlocked
		if changed {
			t.Status, t.Note = StatusWaiting, ""
		}
		public := cmp.Or(parent.PublicAt, &now)
		if due := public.Add(time.Duration(t.Delay) * time.Minute); !d.LateOK && now.Sub(due) > missedAfter {
			s.fail(p, t, now, "Missed while Myna was closed. Retry to post now.")
			return true, nil
		}
		if t.NextRun != nil && t.NextRun.After(now) {
			return changed, nil
		}
		return changed, s.check(p, t, *parent)
	case t.Status == StatusBlocked:
		t.Status, t.Note = StatusWaiting, ""
		t.log(now, "The "+pd.Name+" post is being retried.")
		return true, nil
	}
	return false, nil
}

// check asks the platform whether the post a follow-up shares is public and ready, every 3 minutes for up to
// an hour after it should be.
func (s *PostService) check(p *Post, t *Target, parent Target) func() {
	ctx, cancel := context.WithCancel(s.ctx)
	s.running[p.ID+"/"+t.ID] = cancel
	postID, id := p.ID, t.ID
	return func() {
		s.work.Go(func() {
			defer cancel()
			defer s.recover(postID, id)
			var live bool
			var thumb string
			cctx, done := context.WithTimeout(ctx, time.Minute)
			access, err := s.platforms.access(cctx, parent.AccountID)
			if err == nil {
				live, thumb, err = platformByID(parent.Platform).Live(cctx, access, parent.ExternalID)
			}
			done()
			s.change(postID, id, func(p *Post, t *Target) {
				delete(s.running, postID+"/"+id)
				if t.Status != StatusWaiting {
					return
				}
				now := s.clock()
				public := cmp.Or(parent.PublicAt, &now)
				pd := describe(parent.Platform)
				switch {
				case live:
					if pt := p.target(parent.ID); pt != nil && thumb != "" {
						pt.Thumbnail = thumb
					}
					due := public.Add(time.Duration(t.Delay) * time.Minute)
					if now.Sub(due) > time.Minute {
						t.log(now, "Posted late: Myna was not open at the time.")
					}
					if due.Before(now) {
						due = now
					}
					t.Status, t.NextRun = StatusScheduled, &due
					t.log(now, "The "+pd.Name+" post is public.")
				case now.Sub(*public) > time.Hour:
					note := fmt.Sprintf("The %s post was still not public an hour after %s, so its link was not posted.", pd.Name, public.Format(time.RFC3339))
					if err != nil {
						note += " " + plain(err)
					}
					s.fail(p, t, now, note)
				default:
					next := now.Add(3 * time.Minute)
					t.NextRun = &next
					if err != nil {
						t.log(now, "Checking the "+pd.Name+" post: "+plain(err))
					}
				}
			})
			s.tick()
		})
	}
}

// begin marks the target as running under the lock and returns what starts the work.
func (s *PostService) begin(p *Post, t *Target, now time.Time) func() {
	ctx, cancel := context.WithCancel(s.ctx)
	s.running[p.ID+"/"+t.ID] = cancel
	if t.NextRun != nil && now.Sub(*t.NextRun) > time.Minute {
		if t.After != "" {
			t.log(now, "Posted late: Myna was not open at the time.")
		} else {
			t.log(now, "Sent late: Myna was not open at the time.")
		}
	}
	t.Status, t.Progress, t.NextRun, t.Note, t.Queue = StatusUploading, 0, nil, "", 0
	if t.After != "" {
		t.Status = StatusPosting
	} else {
		s.uploads[p.ID+"/"+t.ID] = t.AccountID
	}
	t.log(now, "Started.")
	post, target := *p, *t
	return func() {
		s.work.Go(func() {
			defer cancel()
			defer s.recover(post.ID, target.ID)
			res, err := s.send(ctx, post, target)
			s.finish(post.ID, target.ID, res, err)
			s.tick()
		})
	}
}

// recover keeps a panic in one upload from closing the app and records it on the target.
func (s *PostService) recover(postID, id string) {
	if r := recover(); r != nil {
		log.Printf("myna: target %s: %v", id, r)
		s.change(postID, id, func(p *Post, t *Target) {
			s.release(postID + "/" + id)
			s.fail(p, t, s.clock(), fmt.Sprintf("Myna hit an internal error: %v", r))
		})
	}
}

func (s *PostService) send(ctx context.Context, p Post, t Target) (Result, error) {
	pl := platformByID(t.Platform)
	if pl == nil {
		return Result{}, errUnknownPlatform
	}
	d := pl.Describe()
	title, desc := texts(&p, &t, d)
	j := Job{
		Access:      func(ctx context.Context) (string, error) { return s.platforms.access(ctx, t.AccountID) },
		Title:       title,
		Description: desc,
		Tags:        p.Tags,
		Language:    p.Language,
		Options:     t.Options,
		Session:     loadSession(s.dir, p.ID+"-"+t.ID),
		SaveSession: func(se *Session) { saveSession(s.dir, p.ID+"-"+t.ID, se) },
		Progress:    s.progress(p.ID, t.ID),
		Processing: func() {
			s.change(p.ID, t.ID, func(_ *Post, t *Target) { t.Status, t.Progress = StatusProcessing, 1 })
		},
	}
	if a, err := s.platforms.account(t.AccountID); err == nil {
		j.Owner = a.ExternalID
	}
	// step lets a destination go before its time only when the platform holds it until then
	if d.Schedule == ScheduleNative && t.ScheduleAt != nil && t.ScheduleAt.After(s.clock()) {
		j.ScheduleAt = t.ScheduleAt
	}
	if t.After == "" {
		for _, m := range p.Media {
			f, err := os.Open(m.Path)
			if err != nil {
				return Result{}, fmt.Errorf("myna: The %s file moved or was deleted. Put it back at %s and retry.", m.Kind, m.Path)
			}
			f.Close()
		}
		j.Media = p.Media
		return pl.Publish(ctx, j)
	}
	parent := p.target(t.After)
	if parent == nil {
		return Result{}, errors.New("myna: the post it follows was removed")
	}
	pd := describe(parent.Platform)
	parentName := pd.Name
	if a, err := s.platforms.account(parent.AccountID); err == nil {
		parentName = a.Name
	}
	title = cmp.Or(parent.Title, p.Title)
	text, _, err := fill(followText(t.Text, p.Tags, d), followVars(title, parentName, pd, parent.URL), d.Body)
	if err != nil {
		return Result{}, fmt.Errorf("myna: %w", err)
	}
	j.Title, j.Description, j.Media = title, text, nil
	j.Link = &Link{URL: parent.URL, Title: title, Description: cmp.Or(parent.Description, p.Description), Thumbnail: parent.Thumbnail}
	return pl.Publish(ctx, j)
}

// release stops the target's work, if any, and frees its place in the queue. key is "post/target"; the caller
// holds s.mu.
func (s *PostService) release(key string) {
	if cancel := s.running[key]; cancel != nil {
		cancel()
	}
	delete(s.running, key)
	delete(s.uploads, key)
}

func (s *PostService) finish(postID, id string, res Result, err error) {
	s.change(postID, id, func(p *Post, t *Target) {
		s.release(postID + "/" + id)
		if t.Status == StatusCancelled {
			return
		}
		now := s.clock()
		d := describe(t.Platform)
		var rl *web.RateLimitError
		var ue *url.Error
		switch {
		case err == nil:
			saveSession(s.dir, postID+"-"+id, nil)
			t.Status, t.URL, t.ExternalID, t.Note, t.Progress, t.Tries = res.Status, res.URL, res.ExternalID, res.Note, 1, 0
			switch {
			case res.Status == StatusScheduled:
				t.PublicAt, t.NextRun = t.ScheduleAt, t.ScheduleAt
				t.log(now, "Uploaded. "+d.Name+" publishes it at "+t.ScheduleAt.Format(time.RFC3339)+".")
				s.tell(p, t, "is scheduled on")
			case res.Status == StatusDraft:
				t.PublicAt = nil
				t.log(now, "Sent to drafts.")
				s.tell(p, t, "is in your drafts on")
			default:
				t.PublicAt = &now
				t.log(now, strings.TrimSpace("Published. "+res.Note))
				s.tell(p, t, "is on")
			}
		case errors.As(err, &rl):
			at := now.Add(rl.Wait)
			t.Status, t.NextRun = StatusScheduled, &at
			t.Note = d.Name + " asked Myna to slow down. It tries again at " + at.Format(time.RFC3339) + "."
			t.log(now, t.Note)
		case s.ctx.Err() != nil:
			t.log(now, "Myna is closing. It continues when it opens again.")
		case errors.Is(err, errTooClose) && t.ScheduleAt != nil && t.ScheduleAt.After(now):
			t.Status = StatusScheduled
			hold(t, d, *t.ScheduleAt, false)
			t.log(now, plain(err))
		case errors.Is(err, errMaybePosted):
			s.fail(p, t, now, "It may have been posted. Check the account.")
			t.log(now, plain(err))
		case errors.As(err, &ue) && t.After == "" && loadSession(s.dir, postID+"-"+id) != nil && t.Tries < 30:
			t.Tries++
			at := now.Add(2 * time.Minute)
			t.Status, t.NextRun = StatusScheduled, &at
			t.Note = "No connection. Myna continues the upload when it is back."
			t.log(now, t.Note)
		default:
			s.fail(p, t, now, plain(err))
		}
	})
}

func (s *PostService) fail(p *Post, t *Target, now time.Time, note string) {
	t.Status, t.Note, t.NextRun = StatusFailed, note, nil
	t.log(now, "Failed: "+note)
	s.tell(p, t, "failed on")
}

// tell sends a system notification such as "“Title” is on YouTube.", each state a whole sentence the window can translate.
func (s *PostService) tell(p *Post, t *Target, what string) {
	title := cmp.Or(t.Title, p.Title, "Your post")
	on := describe(t.Platform).Name
	kind := "published"
	text := "“" + title + "” is on " + on + "."
	switch what {
	case "failed on":
		kind, text = "failed", "“"+title+"” failed on "+on+"."
	case "is scheduled on":
		text = "“" + title + "” is scheduled on " + on + "."
	case "is in your drafts on":
		text = "“" + title + "” is in your drafts on " + on + "."
	}
	if t.After != "" {
		text = "Follow-up: " + text
		if kind != "failed" {
			kind = "followup"
		}
	}
	s.platforms.tell(kind, text, t.Note)
}

// progress records the bytes sent after each chunk, the speed (a moving average) and the time left.
func (s *PostService) progress(postID, id string) func(sent, total int64) {
	last, prev, at, speed := -1, int64(-1), time.Now(), 0.0
	return func(sent, total int64) {
		if total == 0 {
			return
		}
		now := time.Now()
		if dt := now.Sub(at).Seconds(); prev >= 0 && dt > 0 && sent > prev {
			v := float64(sent-prev) / dt
			if speed == 0 {
				speed = v
			}
			speed = 0.7*speed + 0.3*v
		}
		prev, at = sent, now
		pct := int(sent * 100 / total)
		if pct == last {
			return
		}
		last = pct
		eta := 0
		if speed > 0 {
			eta = int(float64(total-sent) / speed)
		}
		s.change(postID, id, func(_ *Post, t *Target) {
			t.Progress, t.Sent, t.Total, t.Speed, t.ETA = float64(pct)/100, sent, total, speed, eta
		})
	}
}

func describe(platform string) Description {
	if p := platformByID(platform); p != nil {
		return p.Describe()
	}
	return Description{ID: platform, Name: platform}
}

// plain is an error as the window shows it.
func plain(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) && !errors.Is(err, context.Canceled) {
		return "No connection. Check the internet and retry."
	}
	return strings.TrimPrefix(err.Error(), "myna: ")
}

// followText is a follow-up's template with the hashtags, and with {link} added where the platform needs it.
func followText(text string, tags []string, d Description) string {
	if d.LinkInText && !strings.Contains(text, "{link}") {
		text = strings.TrimSpace(text) + " {link}"
	}
	return withHashtags(text, tags, d)
}

// texts returns the title and text a destination goes out with: its own or else the post's, with the hashtags.
func texts(p *Post, t *Target, d Description) (string, string) {
	return cmp.Or(t.Title, p.Title), withHashtags(cmp.Or(t.Description, p.Description), p.Tags, d)
}

func withHashtags(text string, tags []string, d Description) string {
	if !d.Hashtags || len(tags) == 0 {
		return text
	}
	var b strings.Builder
	for _, t := range tags {
		if t = strings.Join(strings.Fields(strings.TrimLeft(t, "#")), ""); t != "" {
			b.WriteString(" #" + t)
		}
	}
	if b.Len() == 0 {
		return text
	}
	return strings.TrimRight(text, " \n") + "\n\n" + strings.TrimSpace(b.String())
}

func followVars(title, account string, parent Description, link string) map[string]string {
	return map[string]string{"link": link, "title": title, "account": account, "platform": parent.Name}
}

var variable = regexp.MustCompile(`\{([^{}\s]*)\}`)

// fill writes the text of a follow-up, counted as the platform counts it. When it is over the limit it shortens
// only the title, with an ellipsis.
func fill(tmpl string, vars map[string]string, l Limit) (string, int, error) {
	for _, m := range variable.FindAllStringSubmatch(tmpl, -1) {
		if _, ok := vars[m[1]]; !ok {
			return "", 0, fmt.Errorf("{%s} is not a variable: use {link}, {title}, {account} or {platform}", m[1])
		}
	}
	expand := func(title string) (string, int) {
		text := variable.ReplaceAllStringFunc(tmpl, func(v string) string {
			if v == "{title}" {
				return title
			}
			return vars[v[1:len(v)-1]]
		})
		return text, l.length(text)
	}
	text, n := expand(vars["title"])
	if l.Max == 0 || n <= l.Max {
		return text, n, nil
	}
	if k := strings.Count(tmpl, "{title}"); k > 0 {
		title := []rune(vars["title"])
		var cuts []int // where a character ends, so an emoji is never cut in half
		for i := 0; i < len(title); i = xCluster(title, i) {
			cuts = append(cuts, i)
		}
		for c := len(cuts) - 1; c > 0; c-- {
			if t, m := expand(strings.TrimSpace(string(title[:cuts[c]])) + "…"); m <= l.Max {
				return t, m, nil
			}
		}
	}
	return text, n, fmt.Errorf("the text has %d characters and the limit is %d", n, l.Max)
}
