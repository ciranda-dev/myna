// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ciranda-dev/myna/internal/web"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	statsEvery   = 6 * time.Hour
	statsTick    = 15 * time.Minute
	statsRetry   = time.Hour
	statsHistory = 400
	videoHistory = 90
)

// The numbers a platform can give, as named in StatsAccess.Gives.
const (
	NumViews        = "views"
	NumTotalViews   = "totalViews"
	NumLikes        = "likes"
	NumComments     = "comments"
	NumReposts      = "reposts"
	NumWatchMinutes = "watchMinutes"
	NumAverage      = "averageSeconds"
	NumPercent      = "averagePercent"
	NumFollowers    = "followers"
	NumSources      = "sources"
)

// Counter is a platform that reads back the numbers of an account and its posts.
type Counter interface {
	// Counting says which numbers a login with these scopes gives, and which need a permission it lacks.
	Counting(scope string) StatsAccess
	// Count reads the account's totals and the numbers of the posts given by their IDs; an ID left out is unknown.
	// Deep asks for the numbers of the optional permission too.
	Count(ctx context.Context, access string, ids []string, deep bool) (Count, error)
}

// StatsAccess is what Myna can read for an account. A permission it lacks is not an error: Missing names it.
type StatsAccess struct {
	Gives   []string    `json:"gives"`
	Missing []StatsNeed `json:"missing"`
	Note    string      `json:"note,omitempty"`
}

// StatsNeed is a permission the account did not give; Code is always stats_not_allowed. CanAsk is false when
// Myna cannot ask for it yet, and Text says why.
type StatsNeed struct {
	Code    string   `json:"code"`
	Key     string   `json:"key"`
	Label   string   `json:"label"`
	Numbers []string `json:"numbers"`
	Text    string   `json:"text"`
	CanAsk  bool     `json:"canAsk"`
}

type Numbers struct {
	Views          int64   `json:"views"`
	Likes          int64   `json:"likes"`
	Comments       int64   `json:"comments"`
	Reposts        int64   `json:"reposts"`
	WatchMinutes   float64 `json:"watchMinutes"`
	AverageSeconds float64 `json:"averageSeconds"`
	AveragePercent float64 `json:"averagePercent"`
}

// Totals are an account's own numbers: subscribers or followers, views of everything and the videos or posts.
type Totals struct {
	Followers int64 `json:"followers"`
	Views     int64 `json:"views"`
	Videos    int64 `json:"videos"`
	// Hidden is a YouTube channel that hides its subscriber count, which then reads as a rounded number.
	Hidden bool `json:"hidden,omitempty"`
}

type TotalsAt struct {
	Totals
	At time.Time `json:"at"`
}

type NumbersAt struct {
	Numbers
	At time.Time `json:"at"`
}

// Source is where the views of the last 28 days came from, such as YT_SEARCH or SHORTS.
type Source struct {
	Source       string  `json:"source"`
	Views        int64   `json:"views"`
	WatchMinutes float64 `json:"watchMinutes"`
}

// Count is what a platform read; Note says what it could not, such as watch time while the rest came through.
type Count struct {
	Totals  Totals
	Posts   map[string]Numbers
	Sources []Source
	Note    string
}

// Stats is every account's totals and every published video with its numbers, most viewed first, and the
// numbers of Myna's own posts by tag.
type Stats struct {
	At       *time.Time     `json:"at"`
	Accounts []AccountStats `json:"accounts"`
	Videos   []VideoStats   `json:"videos"`
	Tags     []TagStats     `json:"tags"`
	// Sync is what the sync before a refresh found, and SyncError why it could not run; Stats alone has neither.
	Sync      *SyncResult `json:"sync,omitempty"`
	SyncError string      `json:"syncError,omitempty"`
}

type AccountStats struct {
	StatsAccess
	AccountID string     `json:"accountId"`
	Account   string     `json:"account"`
	Platform  string     `json:"platform"`
	At        *time.Time `json:"at"`
	Totals    Totals     `json:"totals"`
	History   []TotalsAt `json:"history"`
	Sources   []Source   `json:"sources"`
	// Problem says why the last refresh did not read this account, such as a login to reconnect.
	Problem string `json:"problem,omitempty"`
}

// VideoStats is one published destination. Growth holds the numbers read soon after 1h, 24h, 7d and 28d public;
// History the last reading of each day.
type VideoStats struct {
	Numbers
	PostID      string             `json:"postId"`
	TargetID    string             `json:"targetId"`
	AccountID   string             `json:"accountId"`
	Account     string             `json:"account"`
	Platform    string             `json:"platform"`
	Title       string             `json:"title"`
	URL         string             `json:"url"`
	Thumbnail   string             `json:"thumbnail"`
	PublishedAt *time.Time         `json:"publishedAt"`
	Imported    bool               `json:"imported"`
	Tags        []string           `json:"tags"`
	At          *time.Time         `json:"at"`
	Growth      map[string]Numbers `json:"growth"`
	History     []NumbersAt        `json:"history"`
}

type TagStats struct {
	Tag          string  `json:"tag"`
	Videos       int     `json:"videos"`
	Views        int64   `json:"views"`
	Likes        int64   `json:"likes"`
	Comments     int64   `json:"comments"`
	AverageViews float64 `json:"averageViews"`
}

// growthMarks are the ages at which a post's numbers are kept, each read only within its window, so "after 1
// hour" is never a number read a day later.
var growthMarks = []struct {
	Key           string
	After, Within time.Duration
}{
	{"1h", time.Hour, time.Hour},
	{"24h", 24 * time.Hour, 6 * time.Hour},
	{"7d", 7 * 24 * time.Hour, 24 * time.Hour},
	{"28d", 28 * 24 * time.Hour, 2 * 24 * time.Hour},
}

// statsFile is stats.json: this device's readings, never synced, as every device can read the platforms itself.
type statsFile struct {
	Accounts map[string]*accountRecord `json:"accounts"`
}

type accountRecord struct {
	At      *time.Time             `json:"at"`
	Totals  Totals                 `json:"totals"`
	History []TotalsAt             `json:"history"`
	Sources []Source               `json:"sources"`
	Problem string                 `json:"problem,omitempty"`
	Posts   map[string]*postRecord `json:"posts"`
	// Failed is the last read that failed, Wait the time the platform asked Myna not to come back before.
	Failed *time.Time `json:"failed,omitempty"`
	Wait   *time.Time `json:"wait,omitempty"`
}

type postRecord struct {
	At      time.Time          `json:"at"`
	Now     Numbers            `json:"now"`
	Growth  map[string]Numbers `json:"growth"`
	History []NumbersAt        `json:"history,omitempty"`
}

func (s *PostService) statsPath() string { return filepath.Join(s.dir, "stats.json") }

func (s *PostService) readStats() (statsFile, error) {
	f := statsFile{Accounts: map[string]*accountRecord{}}
	b, err := os.ReadFile(s.statsPath())
	if errors.Is(err, fs.ErrNotExist) {
		return f, nil
	}
	if err == nil {
		err = json.Unmarshal(b, &f)
	}
	if f.Accounts == nil {
		f.Accounts = map[string]*accountRecord{}
	}
	return f, err
}

func (s *PostService) writeStats(f statsFile) error {
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	return writeFile(s.statsPath(), b)
}

// statsAccess is what an account gives, from the scopes its login granted.
func statsAccess(a Account) StatsAccess {
	c, ok := platformByID(a.Platform).(Counter)
	if !ok {
		return StatsAccess{Gives: []string{}, Missing: []StatsNeed{}, Note: "Myna does not read the numbers of " + describe(a.Platform).Name + " posts yet."}
	}
	sa := c.Counting(a.Scope)
	sa.Gives, sa.Missing = list(sa.Gives), list(sa.Missing)
	for i := range sa.Missing {
		sa.Missing[i].Code = "stats_not_allowed"
	}
	return sa
}

// published are the destinations that are out, by account: the ones stats are read for.
func published(posts []Post) map[string][]Target {
	out := map[string][]Target{}
	for _, p := range posts {
		for _, t := range p.Targets {
			if t.Status == StatusPublished && t.ExternalID != "" {
				out[t.AccountID] = append(out[t.AccountID], t)
			}
		}
	}
	return out
}

// RefreshStats reads the numbers of the accounts given, or of all of them, and keeps them on this device. It brings in
// the videos the accounts have that Myna does not know first, so every video of a channel is read.
func (s *PostService) RefreshStats(ctx context.Context, accountIDs []string) (*Stats, error) {
	accounts, err := s.platforms.Accounts()
	if err != nil {
		return nil, err
	}
	f, _ := s.readStats()
	var channels []string
	for _, a := range accounts {
		_, lists := platformByID(a.Platform).(Lister)
		r := f.Accounts[a.ID]
		if lists && !paysPerRead(a.Platform) && (len(accountIDs) == 0 || slices.Contains(accountIDs, a.ID)) && (r == nil || !r.waiting(s.clock())) {
			channels = append(channels, a.ID)
		}
	}
	var sync *SyncResult
	var syncErr error
	if len(channels) > 0 {
		sync, syncErr = s.SyncPlatforms(ctx, channels)
	}
	if err := s.refreshStats(ctx, everyAccountDue, accountIDs); err != nil {
		return nil, err
	}
	st, err := s.Stats()
	if err != nil {
		return nil, err
	}
	st.Sync = sync
	if syncErr != nil {
		st.SyncError = plain(syncErr)
	}
	return st, nil
}

func (s *PostService) refreshStats(ctx context.Context, due func(Account, *accountRecord, []Target, time.Time) bool, accountIDs []string) error {
	s.statsMu.Lock()
	defer s.statsMu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(s.ctx, cancel)()
	accounts, err := s.platforms.Accounts()
	if err != nil {
		return err
	}
	s.mu.Lock()
	posts, err := s.all()
	s.mu.Unlock()
	if err != nil {
		return err
	}
	f, err := s.readStats()
	if err != nil {
		f = statsFile{Accounts: map[string]*accountRecord{}}
	}
	out := published(posts)
	now := s.clock()
	read := false
	for _, a := range accounts {
		c, ok := platformByID(a.Platform).(Counter)
		if !ok || len(accountIDs) > 0 && !slices.Contains(accountIDs, a.ID) || ctx.Err() != nil {
			continue
		}
		sa := statsAccess(a)
		r := f.Accounts[a.ID]
		if r == nil {
			r = &accountRecord{}
			f.Accounts[a.ID] = r
		}
		if len(sa.Gives) == 0 || !due(a, r, out[a.ID], now) {
			continue
		}
		ids := make([]string, 0, len(out[a.ID]))
		for _, t := range out[a.ID] {
			ids = append(ids, t.ExternalID)
		}
		actx, done := context.WithTimeout(ctx, 5*time.Minute)
		var got Count
		access, err := s.platforms.access(actx, a.ID)
		if err == nil {
			got, err = c.Count(actx, access, ids, len(sa.Missing) == 0)
		}
		done()
		if ctx.Err() != nil {
			break
		}
		read = true
		if r.Problem = statsProblem(a, err); err != nil {
			r.failed(err, now)
			continue
		}
		r.Problem, r.Failed, r.Wait = got.Note, nil, nil
		r.read(got, out[a.ID], now)
	}
	for id := range f.Accounts {
		if !slices.ContainsFunc(accounts, func(a Account) bool { return a.ID == id }) {
			delete(f.Accounts, id)
		}
	}
	if !read {
		return ctx.Err()
	}
	if err := s.writeStats(f); err != nil {
		return err
	}
	if app := application.Get(); app != nil {
		app.Event.Emit("stats")
	}
	return ctx.Err()
}

func statsProblem(a Account, err error) string {
	var rl *web.RateLimitError
	var ce *codedError
	switch {
	case err == nil:
		return ""
	case errors.As(err, &rl):
		return describe(a.Platform).Name + " asked Myna to slow down. Myna tries again later."
	case errors.As(err, &ce) && ce.Code == "account_needs_reconnect":
		return "Reconnect " + a.Name + " to read its numbers."
	}
	return "Myna could not read the numbers: " + plain(err)
}

// failed keeps when a read failed and how long the platform asked Myna to wait. A login to reconnect is not kept:
// nothing was asked of the platform, and the reconnect should be read at once.
func (r *accountRecord) failed(err error, now time.Time) {
	var ce *codedError
	if errors.As(err, &ce) && ce.Code == "account_needs_reconnect" {
		return
	}
	r.Failed = &now
	var rl *web.RateLimitError
	if errors.As(err, &rl) {
		wait := now.Add(rl.Wait)
		r.Wait = &wait
	}
}

// waiting is an account the platform asked Myna to leave alone for now: not read even when asked.
func (r *accountRecord) waiting(now time.Time) bool { return r.Wait != nil && now.Before(*r.Wait) }

// read keeps what the platform said: the post's numbers now, and once for each growth mark whose window is open.
func (r *accountRecord) read(c Count, targets []Target, now time.Time) {
	r.At, r.Totals, r.Sources = &now, c.Totals, c.Sources
	r.History = daily(r.History, TotalsAt{Totals: c.Totals, At: now}, statsHistory)
	old := r.Posts
	r.Posts = map[string]*postRecord{}
	for _, t := range targets {
		p := old[t.ExternalID]
		if p == nil {
			p = &postRecord{Growth: map[string]Numbers{}}
		}
		r.Posts[t.ExternalID] = p
		n, ok := c.Posts[t.ExternalID]
		if !ok {
			continue
		}
		p.At, p.Now = now, n
		p.History = daily(p.History, NumbersAt{Numbers: n, At: now}, videoHistory)
		for _, m := range openMarks(t, p, now) {
			p.Growth[m] = n
		}
	}
}

// daily adds a reading to a history that keeps the last one of each day, at most keep days.
func daily[T interface{ when() time.Time }](h []T, x T, keep int) []T {
	day := x.when().Truncate(24 * time.Hour)
	if n := len(h); n > 0 && h[n-1].when().Truncate(24*time.Hour).Equal(day) {
		h = h[:n-1]
	}
	h = append(h, x)
	return h[max(0, len(h)-keep):]
}

func (t TotalsAt) when() time.Time  { return t.At }
func (n NumbersAt) when() time.Time { return n.At }

// openMarks are the growth marks of a post whose window is open now and that are not kept yet.
func openMarks(t Target, p *postRecord, now time.Time) []string {
	var out []string
	if t.PublicAt == nil {
		return out
	}
	age := now.Sub(*t.PublicAt)
	for _, m := range growthMarks {
		if _, kept := p.Growth[m.Key]; !kept && age >= m.After && age < m.After+m.Within {
			out = append(out, m.Key)
		}
	}
	return out
}

// statsDue is an account never read or last read 6 hours ago, with a video never read, such as one just imported, or
// with a post at a growth mark. An account that charges per read is read every 6 hours with its sync instead. A
// failed read is tried again after an hour, or later when the platform asked for it, so a platform that charges per
// read or limits reads is not asked again every tick.
func statsDue(a Account, r *accountRecord, targets []Target, now time.Time) bool {
	if r.waiting(now) || r.Failed != nil && now.Sub(*r.Failed) < statsRetry {
		return false
	}
	if r.At == nil || r.Failed != nil || !paysPerRead(a.Platform) && now.Sub(*r.At) >= statsEvery {
		return true
	}
	for _, t := range targets {
		p := r.Posts[t.ExternalID]
		if p == nil || len(openMarks(t, p, now)) > 0 {
			return true
		}
	}
	return false
}

func everyAccountDue(_ Account, r *accountRecord, _ []Target, now time.Time) bool {
	return !r.waiting(now)
}

// paysPerRead is a platform that charges the owner for each read: Myna reads it with its sync, at a growth mark
// or when asked.
func paysPerRead(platform string) bool { return platform == "x" }

// paidDue is an account that charges per read, read with the sync that read it already.
func paidDue(a Account, r *accountRecord, _ []Target, now time.Time) bool {
	return paysPerRead(a.Platform) && !r.waiting(now)
}

// startDue leaves the accounts that charge per read to the sync that runs at startup too.
func startDue(a Account, r *accountRecord, _ []Target, now time.Time) bool {
	return !paysPerRead(a.Platform) && !r.waiting(now)
}

// statsLoop reads every account but the ones that charge per read once the logins were checked at startup, then
// every 15 minutes, or when a sync brought in videos, the accounts that are due: well inside the one-hour window of
// a new video's first mark.
func (s *PostService) statsLoop() {
	select {
	case <-s.ctx.Done():
		return
	case <-s.platforms.checked:
	}
	due := startDue
	for {
		s.refreshStats(s.ctx, due, nil)
		due = statsDue
		select {
		case <-s.ctx.Done():
			return
		case <-s.statsKick:
		case <-time.After(statsTick):
		}
	}
}

// Stats is what this device read last, joined with the posts.
func (s *PostService) Stats() (*Stats, error) {
	accounts, err := s.platforms.Accounts()
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	posts, err := s.all()
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	// stats.json is replaced whole, so a read never waits for a refresh that is talking to the platforms
	f, err := s.readStats()
	if err != nil {
		return nil, err
	}
	out := &Stats{Accounts: []AccountStats{}, Videos: []VideoStats{}, Tags: []TagStats{}}
	byID := map[string]Account{}
	for _, a := range accounts {
		byID[a.ID] = a
		r := f.Accounts[a.ID]
		if r == nil {
			r = &accountRecord{}
		}
		out.Accounts = append(out.Accounts, AccountStats{StatsAccess: statsAccess(a), AccountID: a.ID, Account: a.Name, Platform: a.Platform,
			At: r.At, Totals: r.Totals, History: list(r.History), Sources: list(r.Sources), Problem: r.Problem})
		if r.At != nil && (out.At == nil || r.At.After(*out.At)) {
			out.At = r.At
		}
	}
	for _, p := range posts {
		for _, t := range p.Targets {
			if t.Status != StatusPublished || t.ExternalID == "" {
				continue
			}
			v := VideoStats{PostID: p.ID, TargetID: t.ID, AccountID: t.AccountID, Account: byID[t.AccountID].Name, Platform: t.Platform,
				Title: cmp.Or(t.Title, p.Title), URL: t.URL, Thumbnail: t.Thumbnail, PublishedAt: t.PublicAt, Imported: p.Origin == OriginPlatform,
				Tags: list(p.Tags), Growth: map[string]Numbers{}, History: []NumbersAt{}}
			if r := f.Accounts[t.AccountID]; r != nil && r.Posts[t.ExternalID] != nil && !r.Posts[t.ExternalID].At.IsZero() {
				pr := r.Posts[t.ExternalID]
				v.Numbers, v.At, v.Growth, v.History = pr.Now, &pr.At, pr.Growth, list(pr.History)
			}
			out.Videos = append(out.Videos, v)
		}
	}
	slices.SortStableFunc(out.Videos, func(a, b VideoStats) int {
		return cmp.Or(cmp.Compare(b.Views, a.Views), cmp.Compare(b.Likes, a.Likes), strings.Compare(a.Title, b.Title))
	})
	out.Tags = tagStats(out.Videos)
	return out, nil
}

// tagStats adds up the videos by the tags of their post, best average views first.
func tagStats(videos []VideoStats) []TagStats {
	tags := map[string]*TagStats{}
	for _, v := range videos {
		for _, tag := range v.Tags {
			tag = strings.ToLower(tag)
			ts := tags[tag]
			if ts == nil {
				ts = &TagStats{Tag: tag}
				tags[tag] = ts
			}
			ts.Videos++
			ts.Views += v.Views
			ts.Likes += v.Likes
			ts.Comments += v.Comments
		}
	}
	out := []TagStats{}
	for _, ts := range tags {
		ts.AverageViews = float64(ts.Views) / float64(ts.Videos)
		out = append(out, *ts)
	}
	slices.SortFunc(out, func(a, b TagStats) int {
		return cmp.Or(cmp.Compare(b.AverageViews, a.AverageViews), strings.Compare(a.Tag, b.Tag))
	})
	return out
}
