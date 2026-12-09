// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/ciranda-dev/myna/internal/web"
)

// statsAsker is a platform that can ask, after the account is connected, for the permission of more numbers.
type statsAsker interface {
	AllowStats(ctx context.Context, k Keys, key string) (token, error)
}

var youtubeAnalyticsAPI = "https://youtubeanalytics.googleapis.com/v2"

const (
	youtubeAnalyticsKey = "youtube-analytics"
	// reports.query needs youtube.readonly besides yt-analytics.readonly.
	youtubeAnalyticsScopes = "https://www.googleapis.com/auth/yt-analytics.readonly https://www.googleapis.com/auth/youtube.readonly"
)

// hasScopes tells whether a login granted every scope of want.
func hasScopes(granted, want string) bool {
	have := strings.FieldsFunc(granted, func(r rune) bool { return r == ' ' || r == ',' })
	for _, w := range strings.Fields(want) {
		if !slices.Contains(have, w) {
			return false
		}
	}
	return true
}

func (youtube) Counting(scope string) StatsAccess {
	sa := StatsAccess{Gives: []string{NumTotalViews, NumViews, NumLikes, NumComments, NumFollowers}}
	if hasScopes(scope, youtubeAnalyticsScopes) {
		sa.Gives = append(sa.Gives, NumWatchMinutes, NumAverage, NumPercent, NumSources)
		return sa
	}
	sa.Missing = []StatsNeed{{Key: youtubeAnalyticsKey, Label: "Allow watch time", CanAsk: true,
		Numbers: []string{NumWatchMinutes, NumAverage, NumPercent, NumSources},
		Text: "Watch time, how long people watch and where the views come from need YouTube Analytics. " +
			"Turn on \"YouTube Analytics API\" in your Google Cloud project first. Posting is not affected."}}
	return sa
}

// Count reads the channel's statistics and the videos' 50 at a time, 1 quota unit each. Deep adds YouTube
// Analytics: watch time of the 200 most viewed videos and the traffic sources of the last 28 days.
func (youtube) Count(ctx context.Context, access string, ids []string, deep bool) (Count, error) {
	c := Count{Posts: map[string]Numbers{}}
	var ch struct {
		Items []struct {
			Statistics struct {
				Views     int64 `json:"viewCount,string"`
				Followers int64 `json:"subscriberCount,string"`
				Hidden    bool  `json:"hiddenSubscriberCount"`
				Videos    int64 `json:"videoCount,string"`
			} `json:"statistics"`
		} `json:"items"`
	}
	if err := youtubeGet(ctx, "/channels?part=statistics&mine=true", access, &ch); err != nil {
		return c, err
	}
	if len(ch.Items) == 0 {
		return c, errors.New("myna: this Google account has no YouTube channel")
	}
	st := ch.Items[0].Statistics
	c.Totals = Totals{Followers: st.Followers, Views: st.Views, Videos: st.Videos, Hidden: st.Hidden}
	for batch := range slices.Chunk(ids, 50) {
		var r struct {
			Items []struct {
				ID         string `json:"id"`
				Statistics struct {
					Views    int64 `json:"viewCount,string"`
					Likes    int64 `json:"likeCount,string"`
					Comments int64 `json:"commentCount,string"`
				} `json:"statistics"`
			} `json:"items"`
		}
		if err := youtubeGet(ctx, "/videos?part=statistics&id="+url.QueryEscape(strings.Join(batch, ",")), access, &r); err != nil {
			return c, err
		}
		for _, it := range r.Items {
			c.Posts[it.ID] = Numbers{Views: it.Statistics.Views, Likes: it.Statistics.Likes, Comments: it.Statistics.Comments}
		}
	}
	if deep && len(ids) > 0 {
		if err := youtubeDeep(ctx, access, &c); err != nil {
			c.Note = "Watch time could not be read: " + plain(err)
		}
	}
	return c, nil
}

func youtubeDeep(ctx context.Context, access string, c *Count) error {
	today := time.Now().UTC()
	q := url.Values{"ids": {"channel==MINE"}, "startDate": {"2005-02-14"}, "endDate": {today.Format(time.DateOnly)},
		"dimensions": {"video"}, "metrics": {"views,estimatedMinutesWatched,averageViewDuration,averageViewPercentage"},
		"sort": {"-views"}, "maxResults": {"200"}}
	rows, err := youtubeReport(ctx, access, q)
	if err != nil {
		return err
	}
	for _, r := range rows {
		n, ok := c.Posts[r.text("video")]
		if !ok {
			continue
		}
		n.WatchMinutes, n.AverageSeconds, n.AveragePercent = r.num("estimatedMinutesWatched"), r.num("averageViewDuration"), r.num("averageViewPercentage")
		c.Posts[r.text("video")] = n
	}
	q = url.Values{"ids": {"channel==MINE"}, "startDate": {today.AddDate(0, 0, -28).Format(time.DateOnly)}, "endDate": {today.Format(time.DateOnly)},
		"dimensions": {"insightTrafficSourceType"}, "metrics": {"views,estimatedMinutesWatched"}, "sort": {"-views"}}
	if rows, err = youtubeReport(ctx, access, q); err != nil {
		return err
	}
	for _, r := range rows {
		c.Sources = append(c.Sources, Source{Source: r.text("insightTrafficSourceType"), Views: int64(r.num("views")), WatchMinutes: r.num("estimatedMinutesWatched")})
	}
	return nil
}

type reportRow map[string]any

func (r reportRow) text(k string) string {
	s, _ := r[k].(string)
	return s
}

func (r reportRow) num(k string) float64 {
	f, _ := r[k].(float64)
	return f
}

// youtubeReport runs an Analytics query and gives each row by column name.
func youtubeReport(ctx context.Context, access string, q url.Values) ([]reportRow, error) {
	var r struct {
		Headers []struct {
			Name string `json:"name"`
		} `json:"columnHeaders"`
		Rows [][]any `json:"rows"`
	}
	err := web.GetJSON(ctx, youtubeAnalyticsAPI+"/reports?"+q.Encode(), access, &r)
	var ae *web.APIError
	if errors.As(err, &ae) && ae.Status == http.StatusForbidden && (ae.Reason == "accessNotConfigured" || ae.Reason == "SERVICE_DISABLED") {
		return nil, errors.New("myna: turn on \"YouTube Analytics API\" in your Google Cloud project")
	}
	if err != nil {
		return nil, err
	}
	out := make([]reportRow, 0, len(r.Rows))
	for _, row := range r.Rows {
		m := reportRow{}
		for i, h := range r.Headers {
			if i < len(row) {
				m[h.Name] = row[i]
			}
		}
		out = append(out, m)
	}
	return out, nil
}

// Bluesky shows no views: likes, reposts and replies, with no permission to ask.
func (bluesky) Counting(string) StatsAccess {
	return StatsAccess{Gives: []string{NumLikes, NumReposts, NumComments, NumFollowers}, Note: "Bluesky does not count views."}
}

func (bluesky) Count(ctx context.Context, access string, ids []string, _ bool) (Count, error) {
	c := Count{Posts: map[string]Numbers{}}
	a, err := blueskyParse(access)
	if err != nil {
		return c, err
	}
	var p struct {
		Followers int64 `json:"followersCount"`
		Posts     int64 `json:"postsCount"`
	}
	if err := blueskyDo(ctx, http.MethodGet, xrpc(a.pds, "app.bsky.actor.getProfile?actor="+url.QueryEscape(a.did)), a.jwt, nil, &p); err != nil {
		return c, err
	}
	c.Totals = Totals{Followers: p.Followers, Videos: p.Posts}
	for batch := range slices.Chunk(ids, 25) {
		var r struct {
			Posts []struct {
				URI     string `json:"uri"`
				Likes   int64  `json:"likeCount"`
				Reposts int64  `json:"repostCount"`
				Quotes  int64  `json:"quoteCount"`
				Replies int64  `json:"replyCount"`
			} `json:"posts"`
		}
		if err := blueskyDo(ctx, http.MethodGet, xrpc(a.pds, "app.bsky.feed.getPosts?"+url.Values{"uris": batch}.Encode()), a.jwt, nil, &r); err != nil {
			return c, err
		}
		for _, it := range r.Posts {
			c.Posts[it.URI] = Numbers{Likes: it.Likes, Reposts: it.Reposts + it.Quotes, Comments: it.Replies}
		}
	}
	return c, nil
}

const (
	tiktokStatsKey = "tiktok-stats"
	// video/query needs video.list; the follower count needs user.info.stats.
	tiktokStatsScopes = "video.list user.info.stats"
)

func (tiktok) Counting(scope string) StatsAccess {
	if hasScopes(scope, tiktokStatsScopes) {
		return StatsAccess{Gives: []string{NumViews, NumLikes, NumComments, NumFollowers}}
	}
	return StatsAccess{Missing: []StatsNeed{{Key: tiktokStatsKey, Label: "Allow TikTok stats", CanAsk: true, Numbers: []string{NumViews, NumLikes, NumComments, NumFollowers},
		Text: "Add the scopes video.list and user.info.stats to your TikTok app first; a public app needs TikTok's review for them. Posting is not affected."}}}
}

// AllowStats logs in again with the stats scopes: a TikTok login carries only the scopes it asks for, so posting's
// are asked too.
func (tiktok) AllowStats(ctx context.Context, k Keys, key string) (token, error) {
	if key != tiktokStatsKey {
		return token{}, errors.New("myna: TikTok has no numbers named " + key)
	}
	return tiktokLogin(ctx, k, tiktokScopes+","+strings.ReplaceAll(tiktokStatsScopes, " ", ","))
}

// Count reads the account's followers and its videos' numbers, 20 videos a request.
func (tiktok) Count(ctx context.Context, access string, ids []string, _ bool) (Count, error) {
	c := Count{Posts: map[string]Numbers{}}
	var u struct {
		Data struct {
			User struct {
				Followers int64 `json:"follower_count"`
				Videos    int64 `json:"video_count"`
			} `json:"user"`
		} `json:"data"`
		Error tiktokError `json:"error"`
	}
	if err := web.GetJSON(ctx, tiktokAPI+"/v2/user/info/?fields=follower_count,video_count", access, &u); err != nil {
		return c, err
	}
	if err := u.Error.err(); err != nil {
		return c, err
	}
	c.Totals = Totals{Followers: u.Data.User.Followers, Videos: u.Data.User.Videos}
	for batch := range slices.Chunk(ids, 20) {
		var r struct {
			Data struct {
				Videos []struct {
					ID       string `json:"id"`
					Views    int64  `json:"view_count"`
					Likes    int64  `json:"like_count"`
					Comments int64  `json:"comment_count"`
				} `json:"videos"`
			} `json:"data"`
			Error tiktokError `json:"error"`
		}
		body := map[string]any{"filters": map[string]any{"video_ids": batch}}
		if err := web.SendJSON(ctx, http.MethodPost, tiktokAPI+"/v2/video/query/?fields=id,view_count,like_count,comment_count", access, body, &r); err != nil {
			return c, err
		}
		if err := r.Error.err(); err != nil {
			return c, err
		}
		for _, v := range r.Data.Videos {
			c.Posts[v.ID] = Numbers{Views: v.Views, Likes: v.Likes, Comments: v.Comments}
		}
	}
	return c, nil
}

// X counts views as impressions, the times a post was shown, and has no total of the account's views.
func (xPlatform) Counting(string) StatsAccess {
	return StatsAccess{Gives: []string{NumViews, NumLikes, NumComments, NumReposts, NumFollowers},
		Note: "Views are the times X showed the post. Myna reads the numbers of the last 30 days, as X charges for each post read."}
}

func (xPlatform) Count(ctx context.Context, access string, ids []string, _ bool) (Count, error) {
	c := Count{Posts: map[string]Numbers{}}
	me, err := xWho(ctx, access)
	if err != nil {
		return c, err
	}
	c.Totals = Totals{Followers: me.Metrics.Followers, Videos: me.Metrics.Posts}
	recent, from, ok := xSince(ids, time.Now())
	if !ok {
		return c, nil
	}
	want := map[string]bool{}
	for _, id := range recent {
		want[id] = true
	}
	posts, _, _, err := xPostsSince(ctx, access, me.ID, from)
	for _, p := range posts {
		if m := p.Metrics; want[p.ID] {
			c.Posts[p.ID] = Numbers{Views: m.Impressions, Likes: m.Likes, Comments: m.Replies, Reposts: m.Reposts + m.Quotes}
		}
	}
	return c, err
}
