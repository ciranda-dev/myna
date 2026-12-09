// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ciranda-dev/myna/internal/web"
)

// Checker is a platform that can say what became of the posts Myna put there. Check answers for every ID it
// knows; an ID left out is unknown. With an error it still returns what it learned before.
type Checker interface {
	Check(ctx context.Context, access string, ids []string) (map[string]Found, error)
}

const (
	FoundPublic     = "public"
	FoundPrivate    = "private"
	FoundUnlisted   = "unlisted"
	FoundScheduled  = "scheduled"
	FoundProcessing = "processing"
	FoundRemoved    = "removed"
)

// Found is what a platform says about one post; At is the time a scheduled one goes public.
type Found struct {
	State string
	At    *time.Time
}

type youtubeStatus struct {
	PrivacyStatus string     `json:"privacyStatus"`
	UploadStatus  string     `json:"uploadStatus"`
	PublishAt     *time.Time `json:"publishAt"`
}

// youtubeFound reads a video's state; ok is false when YouTube says something Myna does not know.
func youtubeFound(st youtubeStatus, processing string) (Found, bool) {
	switch {
	case st.UploadStatus == "deleted" || st.UploadStatus == "rejected" || st.UploadStatus == "failed":
		// gone from YouTube for viewers: it stays removed
		return Found{State: FoundRemoved}, true
	case st.UploadStatus == "uploaded" || processing == "processing":
		return Found{State: FoundProcessing}, true
	case st.PrivacyStatus == FoundPrivate && st.PublishAt != nil:
		return Found{State: FoundScheduled, At: st.PublishAt}, true
	case st.PrivacyStatus == FoundPublic || st.PrivacyStatus == FoundPrivate || st.PrivacyStatus == FoundUnlisted:
		return Found{State: st.PrivacyStatus}, true
	}
	return Found{}, false
}

// youtubeGet reads the Data API and turns a spent quota into a wait.
func youtubeGet(ctx context.Context, path, access string, v any) error {
	err := web.GetJSON(ctx, youtubeAPI+path, access, v)
	var ae *web.APIError
	if errors.As(err, &ae) && (ae.Reason == "quotaExceeded" || ae.Reason == "rateLimitExceeded") {
		err = &web.RateLimitError{Wait: time.Hour}
	}
	return err
}

func (youtube) Check(ctx context.Context, access string, ids []string) (map[string]Found, error) {
	out := map[string]Found{}
	for batch := range slices.Chunk(ids, 50) {
		var r struct {
			Items []struct {
				ID                string        `json:"id"`
				Status            youtubeStatus `json:"status"`
				ProcessingDetails struct {
					ProcessingStatus string `json:"processingStatus"`
				} `json:"processingDetails"`
			} `json:"items"`
		}
		if err := youtubeGet(ctx, "/videos?part=status,processingDetails&id="+url.QueryEscape(strings.Join(batch, ",")), access, &r); err != nil {
			return out, err
		}
		// videos.list leaves out the IDs of deleted videos
		for _, id := range batch {
			out[id] = Found{State: FoundRemoved}
		}
		for _, it := range r.Items {
			if f, ok := youtubeFound(it.Status, it.ProcessingDetails.ProcessingStatus); ok {
				out[it.ID] = f
			} else {
				delete(out, it.ID)
			}
		}
	}
	return out, nil
}

// Check asks about publish IDs, the only thing TikTok's status endpoint knows. It never says a post was removed:
// a draft the person deleted or posted looks the same as one still waiting.
func (tiktok) Check(ctx context.Context, access string, ids []string) (map[string]Found, error) {
	out := map[string]Found{}
	for _, id := range ids {
		st, err := tiktokStatus(ctx, access, id)
		var ae *web.APIError
		switch {
		case errors.As(err, &ae) && ae.Reason == "rate_limit_exceeded":
			return out, &web.RateLimitError{Wait: time.Minute}
		case errors.As(err, &ae) && (ae.Reason == "invalid_publish_id" || ae.Reason == "token_not_authorized_for_specified_publish_id"):
			continue
		case err != nil:
			return out, err
		}
		switch st.Data.Status {
		case "PUBLISH_COMPLETE":
			out[id] = Found{State: FoundPublic}
		case "PROCESSING_UPLOAD", "PROCESSING_DOWNLOAD":
			out[id] = Found{State: FoundProcessing}
		}
	}
	return out, nil
}

// Check knows nothing: reading a member's posts needs r_member_social, which LinkedIn gives approved partners only.
func (linkedin) Check(context.Context, string, []string) (map[string]Found, error) {
	return map[string]Found{}, nil
}

// Lister is a platform that can list what an account has there, also what Myna did not post. List returns what
// known does not hold; since is when the last listing of the account began, zero before the first.
type Lister interface {
	List(ctx context.Context, access string, known map[string]bool, since time.Time) ([]Listed, error)
}

// Listed is a video found on an account. Published is when it went public, or when it was uploaded.
type Listed struct {
	ID          string
	Title       string
	Description string
	URL         string
	Thumbnail   string
	Found       Found
	Published   time.Time
	Duration    float64
}

const maxListed = 20000

// List reads the channel's uploads playlist, which holds its private and scheduled videos too, then asks about
// the videos Myna does not know: about one quota unit per 50 videos.
func (youtube) List(ctx context.Context, access string, known map[string]bool, _ time.Time) ([]Listed, error) {
	var ch struct {
		Items []struct {
			ContentDetails struct {
				RelatedPlaylists struct {
					Uploads string `json:"uploads"`
				} `json:"relatedPlaylists"`
			} `json:"contentDetails"`
		} `json:"items"`
	}
	if err := youtubeGet(ctx, "/channels?part=contentDetails&mine=true", access, &ch); err != nil {
		return nil, err
	}
	if len(ch.Items) == 0 || ch.Items[0].ContentDetails.RelatedPlaylists.Uploads == "" {
		return nil, errors.New("myna: this Google account has no YouTube channel")
	}
	uploads := ch.Items[0].ContentDetails.RelatedPlaylists.Uploads
	var ids []string
	seen := map[string]bool{}
	for page, n := "", 0; n < maxListed; n += 50 {
		var r struct {
			Next  string `json:"nextPageToken"`
			Items []struct {
				ContentDetails struct {
					VideoID string `json:"videoId"`
				} `json:"contentDetails"`
			} `json:"items"`
		}
		q := url.Values{"part": {"contentDetails"}, "playlistId": {uploads}, "maxResults": {"50"}, "pageToken": {page}}
		if err := youtubeGet(ctx, "/playlistItems?"+q.Encode(), access, &r); err != nil {
			return nil, err
		}
		for _, it := range r.Items {
			if id := it.ContentDetails.VideoID; id != "" && !known[id] && !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
		if page = r.Next; page == "" {
			break
		}
	}
	var out []Listed
	for batch := range slices.Chunk(ids, 50) {
		var r struct {
			Items []struct {
				ID      string `json:"id"`
				Snippet struct {
					Title       string            `json:"title"`
					Description string            `json:"description"`
					PublishedAt time.Time         `json:"publishedAt"`
					Thumbnails  youtubeThumbnails `json:"thumbnails"`
				} `json:"snippet"`
				ContentDetails struct {
					Duration string `json:"duration"`
				} `json:"contentDetails"`
				Status            youtubeStatus `json:"status"`
				ProcessingDetails struct {
					ProcessingStatus string `json:"processingStatus"`
				} `json:"processingDetails"`
			} `json:"items"`
		}
		q := "/videos?part=snippet,contentDetails,status,processingDetails&id=" + url.QueryEscape(strings.Join(batch, ","))
		if err := youtubeGet(ctx, q, access, &r); err != nil {
			return nil, err
		}
		for _, it := range r.Items {
			f, ok := youtubeFound(it.Status, it.ProcessingDetails.ProcessingStatus)
			if !ok || f.State == FoundRemoved {
				continue
			}
			out = append(out, Listed{ID: it.ID, Title: it.Snippet.Title, Description: it.Snippet.Description,
				URL: "https://youtu.be/" + it.ID, Thumbnail: it.Snippet.Thumbnails.best(), Found: f,
				Published: *cmp.Or(f.At, &it.Snippet.PublishedAt), Duration: isoDuration(it.ContentDetails.Duration)})
		}
	}
	return out, nil
}

// isoDuration reads the ISO 8601 durations YouTube gives, such as PT1M5S or P1DT2H, in seconds.
func isoDuration(s string) float64 {
	units := map[rune]float64{'W': 7 * 86400, 'D': 86400, 'H': 3600, 'M': 60, 'S': 1}
	total, n := 0.0, 0.0
	for _, c := range strings.TrimPrefix(s, "P") {
		switch {
		case c >= '0' && c <= '9':
			n = n*10 + float64(c-'0')
		case units[c] > 0:
			total, n = total+n*units[c], 0
		}
	}
	return total
}

// xRecent is how far back Myna reads X posts after the first listing: X charges for each post read.
const xRecent = 30 * 24 * time.Hour

const xMaxListed = 3200

type xPost struct {
	ID        string    `json:"id"`
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"created_at"`
	Metrics   struct {
		Reposts     int64 `json:"retweet_count"`
		Replies     int64 `json:"reply_count"`
		Likes       int64 `json:"like_count"`
		Quotes      int64 `json:"quote_count"`
		Impressions int64 `json:"impression_count"`
	} `json:"public_metrics"`
	Attachments struct {
		MediaKeys []string `json:"media_keys"`
	} `json:"attachments"`
}

// xTimeline reads the account's own posts, newest first, without replies and reposts, from the time or post ID q
// names, up to X's limit of 3,200. complete is false when it stopped at that limit.
func xTimeline(ctx context.Context, access, user string, q url.Values) (posts []xPost, media map[string]xMedia, complete bool, err error) {
	q.Set("max_results", "100")
	q.Set("exclude", "replies,retweets")
	q.Set("tweet.fields", "created_at,public_metrics,attachments")
	q.Set("expansions", "attachments.media_keys")
	q.Set("media.fields", "type,preview_image_url,url,duration_ms")
	media = map[string]xMedia{}
	for len(posts) < xMaxListed {
		var r struct {
			Data     []xPost `json:"data"`
			Includes struct {
				Media []xMedia `json:"media"`
			} `json:"includes"`
			Meta struct {
				Next string `json:"next_token"`
			} `json:"meta"`
		}
		if err := xDo(ctx, http.MethodGet, xAPI+"/2/users/"+url.PathEscape(user)+"/tweets?"+q.Encode(), access, nil, &r); err != nil {
			return posts, media, false, err
		}
		posts = append(posts, r.Data...)
		for _, m := range r.Includes.Media {
			media[m.Key] = m
		}
		if r.Meta.Next == "" {
			return posts, media, true, nil
		}
		q.Set("pagination_token", r.Meta.Next)
	}
	return posts, media, false, nil
}

// xCreated reads when a post was made from its ID, as X's IDs hold the time.
func xCreated(id string) (time.Time, bool) {
	n, err := strconv.ParseUint(id, 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	return time.UnixMilli(int64(n>>22) + 1288834974657), true
}

// xSince is when the oldest of the posts made in the last 30 days was made, the time that reads them back; ok is
// false when none is that recent.
func xSince(ids []string, now time.Time) (recent []string, from time.Time, ok bool) {
	for _, id := range ids {
		at, valid := xCreated(id)
		if !valid || now.Sub(at) > xRecent {
			continue
		}
		recent = append(recent, id)
		if from.IsZero() || at.Before(from) {
			from = at
		}
	}
	return recent, from, len(recent) > 0
}

type xCycleKey struct{}

// xCycle keeps what one sync, and the stats read with it, learned of each X account, so Check, List and Count make
// one read of it: X charges for each. A failed read is not tried again in the same cycle.
type xCycle struct {
	mu    sync.Mutex
	reads map[string]*xRead
}

// xRead is one account in a cycle: who it is and, once read, its posts made since from, newest first. olderErr is a
// failed read of posts older than from, which leaves what was read before usable.
type xRead struct {
	asked, read bool
	me          xUser
	from        time.Time
	posts       []xPost
	media       map[string]xMedia
	complete    bool
	err         error
	olderErr    error
}

// withXCycle starts a cycle, or keeps the one ctx is in.
func withXCycle(ctx context.Context) context.Context {
	if ctx.Value(xCycleKey{}) != nil {
		return ctx
	}
	return context.WithValue(ctx, xCycleKey{}, &xCycle{reads: map[string]*xRead{}})
}

// xAccount is the read of the account in ctx's cycle, locked until done is called; outside a cycle, a new one.
func xAccount(ctx context.Context, access string) (r *xRead, done func()) {
	c, _ := ctx.Value(xCycleKey{}).(*xCycle)
	if c == nil {
		return &xRead{}, func() {}
	}
	c.mu.Lock()
	if c.reads[access] == nil {
		c.reads[access] = &xRead{}
	}
	return c.reads[access], c.mu.Unlock
}

// holds is a read that has every post made since from: one that went back that far, or one cut at X's limit with
// an older post.
func (r *xRead) holds(from time.Time) bool {
	if r.complete {
		return !from.Before(r.from)
	}
	return len(r.posts) > 0 && from.After(r.posts[len(r.posts)-1].CreatedAt)
}

// xWho is who the account is, asked once in a cycle.
func xWho(ctx context.Context, access string) (xUser, error) {
	r, done := xAccount(ctx, access)
	defer done()
	if !r.asked && r.err == nil {
		r.me, r.err = xMe(ctx, access)
		r.asked = true
	}
	return r.me, r.err
}

// xPostsSince is the account's posts made since from (all of them when zero), newest first. In a cycle it reads only
// what the cycle's read does not hold yet, and never again after X's limit cut it. complete is false when X's limit
// cut them first.
func xPostsSince(ctx context.Context, access, user string, from time.Time) ([]xPost, map[string]xMedia, bool, error) {
	from = from.Truncate(time.Second)
	r, done := xAccount(ctx, access)
	defer done()
	if !r.read && r.err == nil {
		q := url.Values{}
		if !from.IsZero() {
			q.Set("start_time", from.UTC().Format(time.RFC3339))
		}
		r.posts, r.media, r.complete, r.err = xTimeline(ctx, access, user, q)
		r.from, r.read = from, true
	} else if r.err == nil && r.olderErr == nil && r.complete && !r.holds(from) {
		q := url.Values{"end_time": {r.from.UTC().Format(time.RFC3339)}}
		if !from.IsZero() {
			q.Set("start_time", from.UTC().Format(time.RFC3339))
		}
		posts, media, complete, err := xTimeline(ctx, access, user, q)
		if r.olderErr = err; err == nil {
			for _, p := range posts {
				// the cycle has every post made since r.from already
				if p.CreatedAt.Before(r.from) {
					r.posts = append(r.posts, p)
				}
			}
			maps.Copy(r.media, media)
			r.from, r.complete = from, complete
		}
	}
	if r.err != nil {
		return nil, nil, false, r.err
	}
	if !r.holds(from) && r.olderErr != nil {
		return nil, nil, false, r.olderErr
	}
	i := slices.IndexFunc(r.posts, func(p xPost) bool { return p.CreatedAt.Before(from) })
	if i < 0 {
		i = len(r.posts)
	}
	return r.posts[:i], r.media, r.holds(from), nil
}

// Check reads the posts of the last 30 days back from the account, the cheapest read X has: a post of that time
// it does not give back was deleted. Older ones are left unknown.
func (xPlatform) Check(ctx context.Context, access string, ids []string) (map[string]Found, error) {
	out := map[string]Found{}
	recent, from, ok := xSince(ids, time.Now())
	if !ok {
		return out, nil
	}
	me, err := xWho(ctx, access)
	if err != nil {
		return out, err
	}
	posts, _, complete, err := xPostsSince(ctx, access, me.ID, from)
	if err != nil {
		return out, err
	}
	seen := map[string]bool{}
	for _, p := range posts {
		seen[p.ID] = true
	}
	for _, id := range recent {
		switch {
		case seen[id]:
			out[id] = Found{State: FoundPublic}
		case complete:
			out[id] = Found{State: FoundRemoved}
		}
	}
	return out, nil
}

// List brings in the posts with a video. After the first listing it reads only what came since the last one.
func (xPlatform) List(ctx context.Context, access string, known map[string]bool, since time.Time) ([]Listed, error) {
	var from time.Time
	if !since.IsZero() {
		from = since.Add(-time.Hour)
	}
	me, err := xWho(ctx, access)
	if err != nil {
		return nil, err
	}
	posts, media, _, err := xPostsSince(ctx, access, me.ID, from)
	if err != nil {
		return nil, err
	}
	var out []Listed
	for _, p := range posts {
		if known[p.ID] {
			continue
		}
		for _, k := range p.Attachments.MediaKeys {
			if m := media[k]; m.Type == "video" {
				out = append(out, Listed{ID: p.ID, Title: xTitle(p.Text), Description: p.Text, URL: "https://x.com/i/status/" + p.ID,
					Thumbnail: m.picture(), Found: Found{State: FoundPublic}, Published: p.CreatedAt, Duration: float64(m.Duration) / 1000})
				break
			}
		}
	}
	return out, nil
}

var xMediaLink = regexp.MustCompile(`\s*https://t\.co/\w+\s*$`)

// xTitle is the first line of a post, without the link X adds for its video, cut to 100 characters.
func xTitle(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(xMediaLink.ReplaceAllString(text, "")), "\n")
	if r := []rune(strings.TrimSpace(line)); len(r) > 100 {
		return strings.TrimSpace(string(r[:99])) + "…"
	}
	return strings.TrimSpace(line)
}
