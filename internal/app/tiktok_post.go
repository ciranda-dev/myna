// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/ciranda-dev/myna/internal/web"
)

const (
	tiktokMusicPolicy = "https://www.tiktok.com/legal/page/global/music-usage-confirmation/en"
	tiktokBrandPolicy = "https://www.tiktok.com/legal/page/global/bc-policy/en"
)

var tiktokPrivacy = []Option{
	{Value: "PUBLIC_TO_EVERYONE", Label: "Everyone"},
	{Value: "MUTUAL_FOLLOW_FRIENDS", Label: "Friends"},
	{Value: "FOLLOWER_OF_CREATOR", Label: "Followers"},
	{Value: "SELF_ONLY", Label: "Only me", Private: true, Off: "brand_content=true", OffWhy: "Branded content visibility cannot be set to private."},
}

// tiktokReview is how long a public post may wait for TikTok's moderation to give it a public ID.
var tiktokReview = 2 * time.Minute

// Creator is what an account allows right now, read from the platform before the window shows its options:
// Choices are the values a dynamic field takes, Off the fields turned off with the reason.
type Creator struct {
	Name        string              `json:"name"`
	Username    string              `json:"username"`
	Photo       string              `json:"photo"`
	Choices     map[string][]Option `json:"choices"`
	Off         map[string]string   `json:"off"`
	MaxDuration int                 `json:"maxDuration"`
}

type creatorPlatform interface {
	Creator(ctx context.Context, access string) (Creator, error)
}

// scopedPlatform tells what a login lacks, from the scopes it granted, so an older login is asked to reconnect.
type scopedPlatform interface {
	Missing(scope string) string
}

// actionPlatform does something else depending on the options, such as TikTok posting or saving a draft.
type actionPlatform interface {
	ActionFor(opts map[string]any) string
}

// Creator reads what the account allows right now. The window asks each time it shows the account's options.
func (s *PostService) Creator(ctx context.Context, accountID string) (*Creator, error) {
	a, err := s.platforms.account(accountID)
	if err != nil {
		return nil, err
	}
	p, ok := platformByID(a.Platform).(creatorPlatform)
	if !ok {
		return nil, fmt.Errorf("myna: %s has no creator settings", describe(a.Platform).Name)
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	access, err := s.platforms.access(ctx, accountID)
	if err != nil {
		return nil, err
	}
	c, err := p.Creator(ctx, access)
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (tiktok) Creator(ctx context.Context, access string) (Creator, error) {
	var r struct {
		Data struct {
			Avatar      string   `json:"creator_avatar_url"`
			Username    string   `json:"creator_username"`
			Nickname    string   `json:"creator_nickname"`
			Privacy     []string `json:"privacy_level_options"`
			CommentOff  bool     `json:"comment_disabled"`
			DuetOff     bool     `json:"duet_disabled"`
			StitchOff   bool     `json:"stitch_disabled"`
			MaxDuration int      `json:"max_video_post_duration_sec"`
		} `json:"data"`
		Error tiktokError `json:"error"`
	}
	if err := web.SendJSON(ctx, http.MethodPost, tiktokAPI+"/v2/post/publish/creator_info/query/", access, struct{}{}, &r); err != nil {
		return Creator{}, err
	}
	if err := r.Error.err(); err != nil {
		return Creator{}, err
	}
	d := r.Data
	c := Creator{Name: d.Nickname, Username: d.Username, Photo: d.Avatar, MaxDuration: d.MaxDuration,
		Choices: map[string][]Option{"privacy_level": {}}, Off: map[string]string{}}
	for _, v := range d.Privacy {
		o := Option{Value: v, Label: v}
		if i := slices.IndexFunc(tiktokPrivacy, func(p Option) bool { return p.Value == v }); i >= 0 {
			o = tiktokPrivacy[i]
		}
		c.Choices["privacy_level"] = append(c.Choices["privacy_level"], o)
	}
	if d.CommentOff {
		c.Off["allow_comment"] = "Comments are turned off for this account in TikTok's settings."
	}
	if d.DuetOff {
		c.Off["allow_duet"] = "Duet is turned off for this account in TikTok's settings, or the account is private."
	}
	if d.StitchOff {
		c.Off["allow_stitch"] = "Stitch is turned off for this account in TikTok's settings, or the account is private."
	}
	return c, nil
}

func (p tiktok) Choices(ctx context.Context, access, key string) ([]Option, error) {
	if key != "privacy_level" {
		return nil, errors.New("myna: TikTok has no choices for " + key)
	}
	c, err := p.Creator(ctx, access)
	return c.Choices[key], err
}

func (tiktok) Missing(scope string) string {
	if slices.Contains(strings.Split(scope, ","), "video.publish") {
		return ""
	}
	return "TikTok needs the permission to post directly."
}

func (tiktok) ActionFor(opts map[string]any) string {
	if optString(opts, "mode") == "draft" {
		return "send it to your TikTok drafts"
	}
	return tiktokDescription.Action
}

// tiktokPost posts the video directly, after reading again what the account allows, as TikTok requires.
func tiktokPost(ctx context.Context, access string, j Job) (Result, error) {
	c, err := tiktok{}.Creator(ctx, access)
	if err != nil {
		return Result{}, err
	}
	privacy := optString(j.Options, "privacy_level")
	if !slices.ContainsFunc(c.Choices["privacy_level"], func(o Option) bool { return o.Value == privacy }) {
		return Result{}, errors.New("myna: This TikTok account does not offer that choice of who can view it right now. Publish it again and choose who can view it")
	}
	clock := func(s int) string { return fmt.Sprintf("%d:%02d", s/60, s%60) }
	if m := j.Media[0]; c.MaxDuration > 0 && m.Duration > float64(c.MaxDuration) {
		return Result{}, fmt.Errorf("myna: This TikTok account can post videos up to %s and this one is %s. Trim it or save it as a draft", clock(c.MaxDuration), clock(int(m.Duration+0.5)))
	}
	caption := strings.TrimSpace(j.Description)
	if n := len(utf16.Encode([]rune(caption))); n > tiktokDescription.Body.Max {
		return Result{}, fmt.Errorf("myna: The caption has %d characters as TikTok counts them and TikTok takes %d", n, tiktokDescription.Body.Max)
	}
	info := map[string]any{
		"title":                caption,
		"privacy_level":        privacy,
		"disable_comment":      !optBool(j.Options, "allow_comment") || c.Off["allow_comment"] != "",
		"disable_duet":         !optBool(j.Options, "allow_duet") || c.Off["allow_duet"] != "",
		"disable_stitch":       !optBool(j.Options, "allow_stitch") || c.Off["allow_stitch"] != "",
		"brand_organic_toggle": optBool(j.Options, "brand_organic"),
		"brand_content_toggle": optBool(j.Options, "brand_content"),
		"is_aigc":              optBool(j.Options, "is_aigc"),
	}
	if ms, ok := j.Options["cover_ms"].(float64); ok {
		info["video_cover_timestamp_ms"] = int(ms)
	}
	id, err := tiktokSend(ctx, access, j, info)
	if err != nil {
		return Result{}, err
	}
	j.Processing()
	st, err := tiktokWait(ctx, access, id)
	if err != nil {
		return Result{}, err
	}
	private := "If TikTok has not approved Myna for public posts yet, it was sent as private: only you can see it."
	if privacy == "SELF_ONLY" {
		return Result{Status: StatusPublished, Note: "Only you can see it on TikTok."}, nil
	}
	if privacy != "PUBLIC_TO_EVERYONE" {
		return Result{Status: StatusPublished, Note: private}, nil
	}
	for until := time.Now().Add(tiktokReview); len(st.Data.PostIDs) == 0 && time.Now().Before(until); {
		select {
		case <-ctx.Done():
			return Result{}, fmt.Errorf("%w (%v)", errMaybePosted, ctx.Err())
		case <-time.After(tiktokPoll):
		}
		if st, err = tiktokStatus(ctx, access, id); err != nil {
			break
		}
	}
	if len(st.Data.PostIDs) == 0 {
		return Result{Status: StatusPublished, Note: "TikTok is reviewing it before it shows on your profile, usually for a few minutes. " + private}, nil
	}
	post := strconv.FormatInt(st.Data.PostIDs[0], 10)
	return Result{Status: StatusPublished, ExternalID: post, URL: "https://www.tiktok.com/@" + c.Username + "/video/" + post}, nil
}
