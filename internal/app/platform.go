// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/ciranda-dev/myna/internal/media"
)

// Platform is one place Myna posts to. Each one describes itself so the window and the checks need no
// platform-specific code.
type Platform interface {
	Describe() Description
	Login(ctx context.Context, k Keys) (token, error)
	Refresh(ctx context.Context, k Keys, refresh string) (token, error)
	Revoke(ctx context.Context, k Keys, refresh string)
	Profile(ctx context.Context, access string) (Profile, error)
	// Choices lists the values of a Dynamic field for one account, such as its playlists.
	Choices(ctx context.Context, access, key string) ([]Option, error)
	Publish(ctx context.Context, j Job) (Result, error)
	// Live reports whether a published post is public and ready, so a follow-up can share its link, and the
	// best picture of it.
	Live(ctx context.Context, access, id string) (live bool, thumbnail string, err error)
	// SetSchedule changes a post the platform schedules itself: a zero time removes the schedule.
	SetSchedule(ctx context.Context, access, id string, at time.Time, privacy string) error
	Delete(ctx context.Context, access, id string) error
}

const (
	ScheduleNative = "native"
	ScheduleApp    = "app"
	ScheduleNone   = "none"
)

type Description struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Keys are the labels of the developer client ID and secret, and Setup the steps to get them.
	Keys     []string `json:"keys"`
	SetupURL string   `json:"setupUrl"`
	Setup    []string `json:"setup"`
	// SignIn are the labels of the account's name and password on a platform that signs in with them instead of
	// a browser login and takes no developer keys; Setup then tells how to get the password.
	SignIn   []string `json:"signIn,omitempty"`
	Media    []string `json:"media"`
	Text     bool     `json:"text"`
	Hashtags bool     `json:"hashtags"`
	MaxBytes int64    `json:"maxBytes"`
	// Types are the file types it takes, Pictures the most pictures in one post, and MinSeconds and MaxSeconds the
	// shortest and longest video. Zero means no limit Myna knows of.
	Types      []string `json:"types"`
	Pictures   int      `json:"pictures"`
	MinSeconds int      `json:"minSeconds"`
	MaxSeconds int      `json:"maxSeconds"`
	// ChunkSize is the size of the upload's parts: a multiple of 256 KiB on YouTube, 5 to 64 MB on TikTok.
	ChunkSize int64 `json:"chunkSize"`
	Title     Limit `json:"title"`
	Body      Limit `json:"description"`
	// Forbidden lists characters the title and description cannot have.
	Forbidden string `json:"forbidden"`
	Schedule  string `json:"schedule"`
	LateOK    bool   `json:"lateOk"`
	Action    string `json:"action"`
	Refreshes bool   `json:"refreshes"`
	// Links tells whether a published post has a public link, and LinkExample is one with the usual length.
	// LinkInText: the platform shows a shared link only from the text, so a follow-up always has {link}.
	Links       bool    `json:"links"`
	LinkExample string  `json:"linkExample"`
	LinkInText  bool    `json:"linkInText"`
	Note        string  `json:"note"`
	Fields      []Field `json:"fields"`
	// Creator: the window reads PostService.Creator before showing the options, for the account's own choices.
	Creator bool `json:"creator"`
	// Notices are lines shown above the publish button for this destination, such as a consent.
	Notices []Hint `json:"notices,omitempty"`
	// Videos is the most videos in one post (zero is one), MediaNote why other files are refused.
	Videos    int         `json:"videos"`
	MediaNote string      `json:"mediaNote,omitempty"`
	Rules     []MediaRule `json:"rules,omitempty"`
	// CancelDeletes: cancelling a post the platform holds deletes it there, and changing it may delete it and send it
	// again, as on Facebook.
	CancelDeletes bool `json:"cancelDeletes,omitempty"`
}

// Limit counts characters, or bytes when Bytes is set, or as X does when Weighted is (a link 23, Chinese,
// Japanese, Korean and emoji 2), or UTF-16 units as TikTok does, or graphemes as Bluesky does. A zero Max means
// the platform does not take the text.
type Limit struct {
	Max       int  `json:"max"`
	Bytes     bool `json:"bytes"`
	Weighted  bool `json:"weighted"`
	UTF16     bool `json:"utf16"`
	Graphemes bool `json:"graphemes"`
	Required  bool `json:"required"`
}

func (l Limit) length(s string) int {
	switch {
	case l.Bytes:
		return len(s)
	case l.Weighted:
		return xLength(s)
	case l.UTF16:
		return len(utf16.Encode([]rune(s)))
	case l.Graphemes:
		return graphemes(s)
	}
	return utf8.RuneCountInString(s)
}

var typeNames = map[string]string{"video/mp4": "MP4", "video/quicktime": "MOV", "video/webm": "WebM",
	"image/jpeg": "JPEG", "image/png": "PNG", "image/webp": "WebP"}

// mediaProblem says in one sentence why the platform cannot post these files, with its error code, or nothing when
// it can.
func (d Description) mediaProblem(files []Media) (why, code string) {
	no := func(format string, a ...any) (string, string) { return fmt.Sprintf(format, a...), "media_not_accepted" }
	pictures := 0
	for _, m := range files {
		if !slices.Contains(d.Media, m.Kind) {
			if d.MediaNote != "" {
				return d.MediaNote, "media_not_accepted"
			}
			kinds := make([]string, len(d.Media))
			for i, k := range d.Media {
				kinds[i] = kindWord(k)
			}
			return no("%s takes only %s.", d.Name, joinAnd(kinds))
		}
		if len(d.Types) > 0 && !slices.Contains(d.Types, m.Type) {
			var same []string
			for _, t := range d.Types {
				if strings.HasPrefix(t, m.Kind+"/") {
					same = append(same, typeNames[t])
				}
			}
			return no("%s takes %s %s, not %s.", d.Name, joinAnd(same), kindWord(m.Kind), cmp.Or(typeNames[m.Type], m.Type))
		}
		if d.MaxBytes > 0 && m.Size > d.MaxBytes {
			return fmt.Sprintf("%s takes files up to %s.", d.Name, bytesWord(d.MaxBytes)), "media_too_large"
		}
		if m.Kind == "image" {
			pictures++
		}
		long := d.MaxSeconds > 0 && m.Duration > float64(d.MaxSeconds)
		short := d.MinSeconds > 0 && m.Duration > 0 && m.Duration < float64(d.MinSeconds)
		switch {
		case m.Kind != "video" || !long && !short:
		case d.MinSeconds > 0 && d.MaxSeconds == 0:
			return no("%s takes videos of at least %s, and this one is %s.", d.Name, seconds(d.MinSeconds), videoLength(m.Duration, long))
		case d.MinSeconds > 0:
			return no("%s takes videos of %s to %s, and this one is %s.", d.Name, seconds(d.MinSeconds), seconds(d.MaxSeconds), videoLength(m.Duration, long))
		default:
			return no("%s takes videos up to %s, and this one is %s.", d.Name, seconds(d.MaxSeconds), videoLength(m.Duration, long))
		}
	}
	if d.Pictures > 0 && pictures > d.Pictures {
		return no("%s takes up to %d pictures in a post, and this one has %d.", d.Name, d.Pictures, pictures)
	}
	return "", ""
}

// videoLength writes a video's length rounded away from the limit it breaks, so 600.3 seconds over 10 minutes is 10:01.
func videoLength(f float64, long bool) string {
	if long {
		return minutes(math.Ceil(f))
	}
	return minutes(math.Floor(f))
}

func textPlatforms() string {
	var names []string
	for _, p := range registered {
		if d := p.Describe(); d.Text {
			names = append(names, d.Name)
		}
	}
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
}

func kindWord(kind string) string {
	if kind == "image" {
		return "pictures"
	}
	return kind + "s"
}

func bytesWord(n int64) string {
	if n < 1<<30 {
		return fmt.Sprintf("%d MB", n/1_000_000)
	}
	return fmt.Sprintf("%d GB", n>>30)
}

// seconds writes a limit as people say it: 3 seconds, 15 minutes, 12 hours, or 2:20.
func seconds(s int) string {
	switch {
	case s < 60:
		return plural(s, "second")
	case s%3600 == 0:
		return plural(s/3600, "hour")
	case s%60 == 0:
		return plural(s/60, "minute")
	}
	return minutes(float64(s))
}

// minutes writes a length as a player shows it: 4:05, or 1:02:03.
func minutes(f float64) string {
	s := int(math.Round(f))
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

type Field struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	// Type is text, longtext, select, toggle, datetime, tags, number or image (a file path).
	Type     string   `json:"type"`
	Options  []Option `json:"options,omitempty"`
	Default  any      `json:"default,omitempty"`
	Max      int      `json:"max,omitempty"`
	Accept   []string `json:"accept,omitempty"`
	Advanced bool     `json:"advanced"`
	API      string   `json:"api"`
	// From names the shared post field (tags, language) used when this one is empty.
	From    string `json:"from,omitempty"`
	Dynamic bool   `json:"dynamic,omitempty"`
	Help    string `json:"help,omitempty"`
	// Required has no default: the person must choose. When ("key=value,...") shows the field only when the
	// other options hold; Off turns it off when they hold, for the reason OffWhy.
	Required bool   `json:"required,omitempty"`
	When     string `json:"when,omitempty"`
	Off      string `json:"off,omitempty"`
	OffWhy   string `json:"offWhy,omitempty"`
	Notes    []Hint `json:"notes,omitempty"`
}

// Option is a choice of a select. Private marks the choice that keeps the post hidden from others.
type Option struct {
	Value   string `json:"value"`
	Label   string `json:"label"`
	Private bool   `json:"private,omitempty"`
	Off     string `json:"off,omitempty"`
	OffWhy  string `json:"offWhy,omitempty"`
}

type Keys struct {
	ClientID string
	Secret   string
}

type token struct {
	Access    string `json:"access_token"`
	Refresh   string `json:"refresh_token"`
	ExpiresIn int    `json:"expires_in"`
	OpenID    string `json:"open_id"`
	Scope     string `json:"scope"`
}

type Profile struct {
	ExternalID string
	Name       string
	Photo      string
	// AuthorizedBy is the person who connected an account that is not theirs, such as a LinkedIn Page.
	AuthorizedBy string
	// Access is the account's own login when it is not the person's, such as a Facebook Page's.
	Access string
}

// Link is the post a follow-up shares, for the platforms that show it as a card.
type Link struct {
	URL         string `json:"url"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Thumbnail   string `json:"thumbnail"`
}

type Job struct {
	Access func(ctx context.Context) (string, error)
	// Owner is the account's ID on the platform, such as the LinkedIn Page that posts.
	Owner       string
	Media       []Media
	Title       string
	Description string
	Tags        []string
	Language    string
	Options     map[string]any
	ScheduleAt  *time.Time
	Link        *Link
	Session     *Session
	SaveSession func(*Session)
	Progress    func(sent, total int64)
	Processing  func()
}

type Result struct {
	Status     string
	URL        string
	ExternalID string
	Note       string
}

// errMaybePosted is for a failure after the request may have reached the platform: Myna never retries those
// on its own.
var errMaybePosted = errors.New("myna: it may have been posted. Check the account.")

var registered = []Platform{youtube{}, tiktok{}, linkedin{}, linkedin{pages: true}, instagram{}, facebook{}, bluesky{}, xPlatform{}}

// errResend is what SetSchedule returns when the platform could not change a post it holds and deleted it instead:
// Myna forgets it there and sends it again.
var errResend = errors.New("myna: deleted on the platform to be sent again")

// resender is a platform that changes some posts it holds by deleting them for Myna to send them again: Resends says
// which change does, as SetSchedule would make it.
type resender interface {
	Resends(id string, at time.Time, privacy string) bool
}

func resends(t Target, at time.Time, privacy string) bool {
	r, ok := platformByID(t.Platform).(resender)
	return ok && r.Resends(t.ExternalID, at, privacy)
}

// errTooClose is a post the platform would have held that is now too close to its time: Myna sends it then.
var errTooClose = errors.New("myna: It is now too close to its time for the platform to schedule it, so Myna sends it at its time.")

// windowPlatform schedules on its own side only so far ahead, and maybe not every kind of post: Myna holds the rest
// and sends them when they fit, or at their time.
type windowPlatform interface {
	Window(opts map[string]any) (earliest, latest time.Duration, ok bool)
}

// sendAt is when Myna sends a destination due at at, and whether the platform then holds it until at itself.
func sendAt(p Platform, opts map[string]any, at, now time.Time) (time.Time, bool) {
	if p.Describe().Schedule != ScheduleNative {
		return at, false
	}
	w, ok := p.(windowPlatform)
	if !ok {
		return now, true
	}
	earliest, latest, ok := w.Window(opts)
	switch ahead := at.Sub(now); {
	case !ok || ahead < earliest:
		return at, false
	case ahead > latest:
		return at.Add(-latest), true
	}
	return now, true
}

var retryBase = time.Second

// backoff waits before attempt n: doubling each time, with up to half of it again at random so that clients do
// not retry in step.
func backoff(ctx context.Context, n int) error {
	d := retryBase << n
	d += time.Duration(rand.Int64N(int64(d)/2 + 1))
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

func platformByID(id string) Platform {
	for _, p := range registered {
		if p.Describe().ID == id {
			return p
		}
	}
	return nil
}

// check returns the options with the defaults filled in, and a problem for each field that is wrong.
func (d Description) check(in map[string]any) (map[string]any, map[string]string) {
	out, bad := map[string]any{}, map[string]string{}
	for k := range in {
		if !slices.ContainsFunc(d.Fields, func(f Field) bool { return f.Key == k }) {
			bad[k] = d.Name + " has no option " + k
		}
	}
	for _, f := range d.Fields {
		v, ok := in[f.Key]
		if !ok || v == nil || v == "" {
			if f.Default != nil {
				out[f.Key] = f.Default
			}
			continue
		}
		switch f.Type {
		case "text", "longtext":
			s, ok := v.(string)
			if !ok {
				bad[f.Key] = f.Label + " is text"
				continue
			}
			if f.Max > 0 && utf8.RuneCountInString(s) > f.Max {
				bad[f.Key] = fmt.Sprintf("%s has %d characters and takes %d", f.Label, utf8.RuneCountInString(s), f.Max)
				continue
			}
		case "select":
			s, ok := v.(string)
			switch {
			case !ok:
				bad[f.Key] = f.Label + " needs a choice"
			case f.Dynamic && len(s) > f.Max:
				bad[f.Key] = f.Label + " is not a valid choice"
			case !f.Dynamic && !slices.ContainsFunc(f.Options, func(o Option) bool { return o.Value == s }):
				vals := make([]string, len(f.Options))
				for i, o := range f.Options {
					vals[i] = o.Value
				}
				bad[f.Key] = f.Label + " is one of " + strings.Join(vals, ", ")
			}
			if !ok || bad[f.Key] != "" {
				continue
			}
		case "toggle":
			if _, ok := v.(bool); !ok {
				bad[f.Key] = f.Label + " is on or off"
				continue
			}
		case "datetime":
			s, _ := v.(string)
			at, err := time.Parse(time.RFC3339, s)
			if err != nil {
				bad[f.Key] = f.Label + " needs a date and time (RFC 3339)"
				continue
			}
			v = at.UTC().Format(time.RFC3339)
		case "tags":
			tags, ok := asList(v)
			n := 0
			for i, t := range tags {
				n += utf8.RuneCountInString(t)
				if strings.Contains(t, " ") {
					n += 2
				}
				if i > 0 {
					n++
				}
			}
			if !ok || f.Max > 0 && n > f.Max {
				bad[f.Key] = fmt.Sprintf("%s take up to %d characters in all, counting a comma between tags and quotes around tags with spaces", f.Label, f.Max)
				continue
			}
			if len(tags) == 0 {
				continue
			}
			v = tags
		case "number":
			n, ok := v.(float64)
			if !ok || f.Max > 0 && n > float64(f.Max) {
				bad[f.Key] = fmt.Sprintf("%s is a number up to %d", f.Label, f.Max)
				continue
			}
		case "image":
			path, _ := v.(string)
			m, err := media.Info(path)
			switch {
			case err != nil || m.Kind != "image":
				bad[f.Key] = f.Label + " needs a picture"
			case len(f.Accept) > 0 && !slices.Contains(f.Accept, m.Type):
				bad[f.Key] = f.Label + " takes " + strings.Join(f.Accept, ", ")
			case f.Max > 0 && m.Size > int64(f.Max):
				bad[f.Key] = fmt.Sprintf("%s is up to %d MB", f.Label, f.Max>>20)
			}
			if bad[f.Key] != "" {
				continue
			}
		}
		out[f.Key] = v
	}
	d.conditions(out, bad)
	return out, bad
}

// asList reads a list of strings as Go code gives it or as JSON decodes it.
func asList(v any) ([]string, bool) {
	var out []string
	switch v := v.(type) {
	case []string:
		out = v
	case []any:
		for _, x := range v {
			s, ok := x.(string)
			if !ok {
				return nil, false
			}
			out = append(out, s)
		}
	default:
		return nil, false
	}
	clean := make([]string, 0, len(out))
	for _, s := range out {
		if s = strings.TrimSpace(s); s != "" {
			clean = append(clean, s)
		}
	}
	return clean, true
}

func optString(o map[string]any, key string) string {
	s, _ := o[key].(string)
	return s
}

func optBool(o map[string]any, key string) bool {
	b, _ := o[key].(bool)
	return b
}
