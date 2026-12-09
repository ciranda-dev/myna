// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ciranda-dev/myna/internal/oauth"
	"github.com/ciranda-dev/myna/internal/web"
)

var (
	instagramAuthURL  = "https://www.instagram.com/oauth/authorize"
	instagramTokenURL = "https://api.instagram.com/oauth/access_token"
	instagramAPI      = "https://graph.instagram.com"
	instagramUpload   = "https://rupload.facebook.com/ig-api-upload"
)

const (
	instagramVersion  = "v27.0"
	instagramScopes   = "instagram_business_basic,instagram_business_content_publish"
	instagramCallback = "/instagram/callback/"
	// instagramRenew is how close to its end a login is renewed; Instagram renews only logins older than a day.
	instagramRenew = 30 * 24 * time.Hour
)

// Instagram only accepts redirect URIs registered in advance, so the login always comes back to this port.
var instagramPort = 53919

var instagramPoll = 30 * time.Second

var instagramDescription = Description{
	ID:       "instagram",
	Name:     "Instagram",
	Keys:     []string{"Instagram app ID", "Instagram app secret"},
	SetupURL: "https://developers.facebook.com/apps/",
	Setup: []string{
		"Use an Instagram professional account (Business or Creator). A personal account can switch in the Instagram app's settings.",
		"Open Meta for Developers, create an app of the Business type and add the Instagram product with API setup with Instagram login.",
		"In App roles, Roles, add your Instagram account as an Instagram Tester, then accept the invite on instagram.com in Settings, Apps and websites, Tester invites.",
		"In Set up Instagram business login, Business login settings, add exactly this OAuth redirect URI: http://localhost:53919/instagram/callback/",
		"Copy the Instagram app ID and Instagram app secret from Business login settings here.",
		"Leave the app in development mode: it posts for its own testers, with no App Review.",
	},
	Media:       []string{"video"},
	Types:       []string{"video/mp4", "video/quicktime"},
	MinSeconds:  3,
	Videos:      20,
	MediaNote:   instagramNoPhotos,
	Hashtags:    true,
	MaxBytes:    300_000_000,
	Body:        Limit{Max: 2200},
	Schedule:    ScheduleApp,
	LateOK:      true,
	Action:      "post it on Instagram",
	Refreshes:   true,
	Links:       true,
	LinkExample: "https://www.instagram.com/reel/DAbCdEfGhIj/",
	Note: "Myna posts videos as a Reel (3 seconds to 15 minutes, up to 300 MB), a Story (3 to 60 seconds, up to 100 MB) " +
		"or a carousel of 2 to 20 videos, in MP4 or MOV, sent from this computer straight to Instagram. " +
		"A video in the feed is a Reel with Also show in the feed on: Instagram's API posts every single video as a Reel. " +
		instagramNoPhotos + " " +
		"Instagram limits how many posts an account makes through apps in 24 hours, a carousel counting as one; Myna checks it before sending. " +
		"The caption takes up to 2200 characters, 30 hashtags and 20 @ mentions; a Story shows no caption. " +
		"The login comes back to this computer on port 53919 and lasts 60 days; Myna renews it while it runs.",
	Fields: []Field{
		{Key: "post_as", Label: "Post as", Type: "select", Default: "reel", API: "media_type",
			Help: "A video in the feed is a Reel with Also show in the feed on.",
			Options: []Option{
				{Value: "reel", Label: "Reel"},
				{Value: "story", Label: "Story"},
				{Value: "carousel", Label: "Carousel of videos"},
				{Value: "photo", Label: "Photo", Off: "post_as=photo", OffWhy: instagramNoPhotos},
				{Value: "photo_story", Label: "Photo Story", Off: "post_as=photo_story", OffWhy: instagramNoPhotos},
				{Value: "photo_carousel", Label: "Carousel with photos", Off: "post_as=photo_carousel", OffWhy: instagramNoPhotos},
			},
			Notes: []Hint{{When: "post_as=story", Text: "A Story shows no caption and disappears after 24 hours."}}},
		{Key: "share_to_feed", Label: "Also show in the feed", Type: "toggle", Default: true, API: "share_to_feed", When: "post_as=reel",
			Help: "On: the reel shows on your profile grid and in the feed, not only in the Reels tab."},
		{Key: "cover_ms", Label: "Cover frame (ms)", Type: "number", Advanced: true, API: "thumb_offset", When: "post_as=reel",
			Help: "The moment of the video used as its cover, in milliseconds from the start. Empty: the first frame."},
	},
	Rules: []MediaRule{
		{When: "post_as=reel", Name: "An Instagram Reel", Max: 1, MinSeconds: 3, MaxSeconds: 900, MaxBytes: 300_000_000,
			MinRatio: 0.01, MaxRatio: 10, Fix: "Choose Carousel of videos in Post as to post several."},
		{When: "post_as=story", Name: "An Instagram Story", Max: 1, MinSeconds: 3, MaxSeconds: 60, MaxBytes: 100_000_000,
			MinRatio: 0.1, MaxRatio: 10, Fix: "Choose Carousel of videos in Post as to post several.", NoCaption: true},
		{When: "post_as=carousel", Name: "An Instagram carousel", Min: 2, Max: 20,
			Fix: "Add videos, or post one video as a Reel."},
	},
}

const instagramNoPhotos = "Instagram's API takes photos only from a public web address, so Myna, which sends straight from your computer, cannot post them."

type instagram struct{}

func (instagram) Describe() Description { return instagramDescription }

func (instagram) Login(ctx context.Context, k Keys) (token, error) {
	lb, err := oauth.ListenPort(instagramPort, instagramCallback)
	if oauth.PortInUse(err) {
		return token{}, fmt.Errorf("myna: Myna finishes the Instagram login on port %d, which another app is using. Close that app and try again.", instagramPort)
	}
	if err != nil {
		return token{}, err
	}
	defer lb.Close()
	// Meta exempts localhost, not 127.0.0.1, from its https rule for apps in development
	u, err := url.Parse(lb.RedirectURI())
	if err != nil {
		return token{}, err
	}
	u.Host = "localhost:" + u.Port()
	redirect := u.String()
	state := oauth.State()
	openLogin(ctx, instagramAuthURL+"?"+url.Values{
		"client_id":     {k.ClientID},
		"redirect_uri":  {redirect},
		"response_type": {"code"},
		"scope":         {instagramScopes},
		"state":         {state},
	}.Encode())
	wctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	code, err := lb.Wait(wctx, state)
	if err != nil && strings.Contains(err.Error(), "access_denied") {
		return token{}, errors.New("myna: The Instagram login was cancelled, so Myna cannot post there.")
	}
	if err != nil {
		return token{}, err
	}
	type short struct {
		Access      string          `json:"access_token"`
		Permissions json.RawMessage `json:"permissions"`
	}
	var r struct {
		short
		Data []short `json:"data"`
	}
	err = instagramDo(ctx, http.MethodPost, instagramTokenURL, "", url.Values{
		"client_id":     {k.ClientID},
		"client_secret": {k.Secret},
		"grant_type":    {"authorization_code"},
		"redirect_uri":  {redirect},
		"code":          {code},
	}, &r)
	s := r.short
	if s.Access == "" && len(r.Data) > 0 {
		s = r.Data[0]
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		return token{}, err
	}
	if err != nil || s.Access == "" {
		return token{}, errors.New("myna: Instagram did not accept the login. Check the Instagram app ID and secret, and that the OAuth redirect URI is exactly " + redirect)
	}
	var long token
	err = instagramDo(ctx, http.MethodGet, instagramAPI+"/access_token?"+url.Values{
		"grant_type":    {"ig_exchange_token"},
		"client_secret": {k.Secret},
		"access_token":  {s.Access},
	}.Encode(), "", nil, &long)
	if err == nil && long.Access == "" {
		err = errors.New("myna: Instagram gave no long-lived login")
	}
	if err != nil {
		return token{}, err
	}
	t := instagramLoginFrom(long).token()
	t.Scope = instagramScope(s.Permissions)
	return t, nil
}

// instagramLogin is the secret Myna keeps: the token with its age, as Instagram renews only a token older than a day.
type instagramLogin struct {
	Token   string    `json:"token"`
	Issued  time.Time `json:"issued"`
	Expires time.Time `json:"expires"`
}

func instagramLoginFrom(t token) instagramLogin {
	now := time.Now().UTC()
	life := time.Duration(t.ExpiresIn) * time.Second
	if life <= 0 {
		life = 60 * 24 * time.Hour
	}
	return instagramLogin{Token: t.Access, Issued: now, Expires: now.Add(life)}
}

// token keeps the access token in memory for a day at most, so a long run still renews it in time.
func (l instagramLogin) token() token {
	b, _ := json.Marshal(l)
	return token{Access: l.Token, Refresh: string(b), ExpiresIn: int(min(time.Until(l.Expires), 24*time.Hour) / time.Second)}
}

func instagramScope(raw json.RawMessage) string {
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		return strings.Join(list, ",")
	}
	var s string
	json.Unmarshal(raw, &s)
	return strings.ReplaceAll(s, " ", "")
}

func (instagram) Refresh(ctx context.Context, _ Keys, stored string) (token, error) {
	var l instagramLogin
	if json.Unmarshal([]byte(stored), &l) != nil || l.Token == "" || !time.Now().Before(l.Expires) {
		return token{}, web.NewAPIError(http.StatusUnauthorized, "access_token_invalid", "the Instagram login ended")
	}
	if time.Since(l.Issued) > 24*time.Hour && time.Until(l.Expires) < instagramRenew {
		var t token
		err := instagramDo(ctx, http.MethodGet, instagramAPI+"/refresh_access_token?"+url.Values{
			"grant_type":   {"ig_refresh_token"},
			"access_token": {l.Token},
		}.Encode(), "", nil, &t)
		if err == nil && t.Access == "" {
			err = errors.New("myna: Instagram did not renew the login")
		}
		if err != nil {
			return token{}, err
		}
		l = instagramLoginFrom(t)
	}
	return l.token(), nil
}

// Revoke does nothing: Instagram's API has no revoke for these logins, and forgetting the token is all Myna can do.
func (instagram) Revoke(context.Context, Keys, string) {}

// instagramID reads an ID Instagram sends as a number or as a string.
type instagramID string

func (i *instagramID) UnmarshalJSON(b []byte) error {
	*i = instagramID(strings.Trim(string(b), `"`))
	return nil
}

func (instagram) Profile(ctx context.Context, access string) (Profile, error) {
	type user struct {
		UserID   instagramID `json:"user_id"`
		Username string      `json:"username"`
		Name     string      `json:"name"`
		Type     string      `json:"account_type"`
		Picture  string      `json:"profile_picture_url"`
	}
	var r struct {
		user
		Data []user `json:"data"`
	}
	if err := instagramDo(ctx, http.MethodGet, instagramAPI+"/"+instagramVersion+"/me?fields=user_id,username,name,account_type,profile_picture_url", access, nil, &r); err != nil {
		return Profile{}, err
	}
	u := r.user
	if u.UserID == "" && len(r.Data) > 0 {
		u = r.Data[0]
	}
	if u.UserID == "" {
		return Profile{}, errors.New("myna: Instagram did not say who logged in")
	}
	if t := strings.ToUpper(u.Type); t != "" && t != "BUSINESS" && t != "MEDIA_CREATOR" {
		return Profile{}, errors.New("myna: This Instagram account is personal. Switch it to a professional account (Business or Creator) in the Instagram app, then connect again.")
	}
	name := u.Name
	if u.Username != "" {
		name = "@" + u.Username
	}
	return Profile{ExternalID: string(u.UserID), Name: name, Photo: u.Picture}, nil
}

func (instagram) Missing(scope string) string {
	if scope == "" || slices.Contains(strings.Split(scope, ","), "instagram_business_content_publish") {
		return ""
	}
	return "Instagram needs the permission to publish content."
}

func (instagram) Choices(context.Context, string, string) ([]Option, error) {
	return nil, errors.New("myna: Instagram has no lists")
}

func (instagram) Live(ctx context.Context, access, id string) (bool, string, error) {
	if id == "" {
		return false, "", errors.New("myna: Instagram gave no link to this post")
	}
	var r struct {
		Permalink string `json:"permalink"`
		Thumbnail string `json:"thumbnail_url"`
	}
	if err := instagramDo(ctx, http.MethodGet, instagramAPI+"/"+instagramVersion+"/"+url.PathEscape(id)+"?fields=permalink,thumbnail_url", access, nil, &r); err != nil {
		return false, "", err
	}
	return r.Permalink != "", r.Thumbnail, nil
}

var errInstagramNoChange = errors.New("myna: Instagram's API cannot change or delete a post. Do it in the Instagram app")

func (instagram) SetSchedule(context.Context, string, string, time.Time, string) error {
	return errInstagramNoChange
}

func (instagram) Delete(context.Context, string, string) error { return errInstagramNoChange }

// Check never says a post was removed: Instagram answers a deleted post with the same error as one this login
// cannot read.
func (instagram) Check(ctx context.Context, access string, ids []string) (map[string]Found, error) {
	out := map[string]Found{}
	for _, id := range ids {
		var r struct {
			ID string `json:"id"`
		}
		err := instagramDo(ctx, http.MethodGet, instagramAPI+"/"+instagramVersion+"/"+url.PathEscape(id)+"?fields=id,permalink", access, nil, &r)
		var ae *web.APIError
		switch {
		case errors.As(err, &ae) && ae.Status < 500 && ae.Reason != "access_token_invalid":
			continue
		case err != nil:
			return out, err
		}
		if r.ID != "" {
			out[id] = Found{State: FoundPublic}
		}
	}
	return out, nil
}

var instagramMention = regexp.MustCompile(`(^|[^\p{L}\p{N}_.])@[\p{L}\p{N}_.]+`)

func (instagram) Publish(ctx context.Context, j Job) (Result, error) {
	if j.Link != nil || len(j.Media) == 0 {
		return Result{}, errors.New("myna: Instagram posts videos. It cannot post a link or text alone")
	}
	for _, m := range j.Media {
		switch {
		case m.Kind != "video":
			return Result{}, errors.New("myna: " + instagramNoPhotos)
		case m.Type != "video/mp4" && m.Type != "video/quicktime":
			return Result{}, errors.New("myna: Instagram takes MP4 or MOV videos")
		}
	}
	opts := map[string]any{"post_as": "reel"}
	maps.Copy(opts, j.Options)
	kind := optString(opts, "post_as")
	switch {
	case strings.HasPrefix(kind, "photo"):
		return Result{}, errors.New("myna: " + instagramNoPhotos)
	case kind != "reel" && kind != "story" && kind != "carousel":
		return Result{}, fmt.Errorf("myna: Instagram has no kind of post %q. Choose Reel, Story or Carousel of videos", kind)
	}
	if why := instagramDescription.rulesProblem(j.Media, opts); why != "" {
		return Result{}, errors.New("myna: " + why)
	}
	if n := len(hashtag.FindAllString(j.Description, -1)); n > 30 && kind != "story" {
		return Result{}, fmt.Errorf("myna: The caption has %d hashtags and Instagram takes 30", n)
	}
	if n := len(instagramMention.FindAllString(j.Description, -1)); n > 20 && kind != "story" {
		return Result{}, fmt.Errorf("myna: The caption mentions %d accounts and Instagram takes 20 @ mentions", n)
	}
	access, err := j.Access(ctx)
	if err != nil {
		return Result{}, err
	}
	owner := j.Owner
	if owner == "" {
		me, err := instagram{}.Profile(ctx, access)
		if err != nil {
			return Result{}, err
		}
		owner = me.ExternalID
	}
	se := j.Session
	var sent []string
	if se != nil && se.ID == "" {
		sent, se = se.Items, nil
	}
	if se != nil {
		st, err := instagramStatus(ctx, access, se.ID)
		var ae *web.APIError
		switch {
		case errors.As(err, &ae) && ae.Status < 500 && ae.Reason != "access_token_invalid":
			sent, se = se.Items, nil
		case err != nil:
			return Result{}, err
		case st.Code == "PUBLISHED":
			return Result{Status: StatusPublished, Note: "Instagram had already posted it, so Myna has no link to it."}, nil
		case st.Code == "ERROR" || st.Code == "EXPIRED":
			sent, se = se.Items, nil
		}
	}
	if se == nil {
		if err := instagramLimit(ctx, access, owner); err != nil {
			return Result{}, err
		}
		if kind == "carousel" {
			se, err = instagramCarousel(ctx, access, owner, j, sent)
		} else {
			se, err = instagramContainer(ctx, access, owner, j, kind == "story")
		}
		if err != nil {
			return Result{}, err
		}
		j.SaveSession(se)
	}
	if se.URL != "" {
		if err := instagramSend(ctx, access, se.URL, j.Media[0].Path, j.Progress); err != nil {
			return Result{}, err
		}
		se.URL = ""
		j.SaveSession(se)
	}
	j.Processing()
	if st, err := instagramWait(ctx, access, se.ID); err != nil || st == "PUBLISHED" {
		if err != nil {
			return Result{}, err
		}
		return Result{Status: StatusPublished, Note: "Instagram had already posted it, so Myna has no link to it."}, nil
	}
	var p struct {
		ID string `json:"id"`
	}
	err = instagramDo(ctx, http.MethodPost, instagramAPI+"/"+instagramVersion+"/"+url.PathEscape(owner)+"/media_publish", access, url.Values{"creation_id": {se.ID}}, &p)
	var ae *web.APIError
	var rl *web.RateLimitError
	switch {
	case errors.As(err, &rl), errors.As(err, &ae) && ae.Status < 500:
		return Result{}, err
	case err != nil:
		return Result{}, fmt.Errorf("%w (%w)", errMaybePosted, err)
	case p.ID == "":
		return Result{}, fmt.Errorf("%w (Instagram gave no post ID)", errMaybePosted)
	}
	var l struct {
		Permalink string `json:"permalink"`
	}
	if err := instagramDo(ctx, http.MethodGet, instagramAPI+"/"+instagramVersion+"/"+url.PathEscape(p.ID)+"?fields=permalink", access, nil, &l); err != nil || l.Permalink == "" {
		return Result{Status: StatusPublished, ExternalID: p.ID, Note: "Instagram did not give its link yet."}, nil
	}
	return Result{Status: StatusPublished, ExternalID: p.ID, URL: l.Permalink}, nil
}

// instagramLimit stops before the upload when the account already posted all Instagram allows in 24 hours. The
// check is a nicety: Instagram enforces the limit when publishing anyway.
func instagramLimit(ctx context.Context, access, owner string) error {
	var r struct {
		Data []struct {
			Usage  int `json:"quota_usage"`
			Config struct {
				Total int `json:"quota_total"`
			} `json:"config"`
		} `json:"data"`
	}
	err := instagramDo(ctx, http.MethodGet, instagramAPI+"/"+instagramVersion+"/"+url.PathEscape(owner)+"/content_publishing_limit?fields=quota_usage,config", access, nil, &r)
	if err != nil || len(r.Data) == 0 {
		return nil
	}
	if d := r.Data[0]; d.Config.Total > 0 && d.Usage >= d.Config.Total {
		return &web.RateLimitError{Wait: time.Hour}
	}
	return nil
}

// instagramContainer creates the reel or story for a resumable upload: the video goes from this computer to
// Instagram, with no public address.
func instagramContainer(ctx context.Context, access, owner string, j Job, story bool) (*Session, error) {
	form := url.Values{"media_type": {"STORIES"}, "upload_type": {"resumable"}}
	if !story {
		feed, ok := j.Options["share_to_feed"].(bool)
		form.Set("media_type", "REELS")
		form.Set("share_to_feed", strconv.FormatBool(feed || !ok))
		if c := strings.TrimSpace(j.Description); c != "" {
			form.Set("caption", c)
		}
		if ms, ok := j.Options["cover_ms"].(float64); ok {
			form.Set("thumb_offset", strconv.Itoa(int(ms)))
		}
	}
	id, err := instagramCreate(ctx, access, owner, form)
	if err != nil {
		return nil, err
	}
	return &Session{ID: id, URL: instagramUploadURL(id), ExpiresAt: time.Now().Add(23 * time.Hour)}, nil
}

// instagramCarousel keeps each item sent in the session, so a cut upload or a restart continues with the next video.
func instagramCarousel(ctx context.Context, access, owner string, j Job, sent []string) (*Session, error) {
	ids, err := instagramUsable(ctx, access, sent, len(j.Media))
	if err != nil {
		return nil, err
	}
	var total, done int64
	for _, m := range j.Media {
		total += m.Size
	}
	expires := time.Now().Add(23 * time.Hour)
	if j.Session != nil && len(ids) > 0 {
		expires = j.Session.ExpiresAt
	}
	for i, m := range j.Media {
		if i < len(ids) {
			done += m.Size
			continue
		}
		id, err := instagramCreate(ctx, access, owner, url.Values{"media_type": {"VIDEO"}, "is_carousel_item": {"true"}, "upload_type": {"resumable"}})
		if err != nil {
			return nil, instagramItem(m.Name, err)
		}
		before := done
		if err := instagramSend(ctx, access, instagramUploadURL(id), m.Path, func(n, _ int64) { j.Progress(before+n, total) }); err != nil {
			return nil, instagramItem(m.Name, err)
		}
		done += m.Size
		ids = append(ids, id)
		j.SaveSession(&Session{Items: slices.Clone(ids), ExpiresAt: expires})
	}
	for i, id := range ids {
		if _, err := instagramWait(ctx, access, id); err != nil {
			return nil, instagramItem(j.Media[i].Name, err)
		}
	}
	form := url.Values{"media_type": {"CAROUSEL"}, "children": {strings.Join(ids, ",")}}
	if c := strings.TrimSpace(j.Description); c != "" {
		form.Set("caption", c)
	}
	id, err := instagramCreate(ctx, access, owner, form)
	if err != nil {
		return nil, err
	}
	return &Session{ID: id, Items: ids, ExpiresAt: expires}, nil
}

// instagramUsable keeps the items sent before while Instagram still has them all; otherwise the videos go again.
func instagramUsable(ctx context.Context, access string, sent []string, files int) ([]string, error) {
	if len(sent) > files {
		return nil, nil
	}
	for _, id := range sent {
		st, err := instagramStatus(ctx, access, id)
		var ae *web.APIError
		switch {
		case errors.As(err, &ae) && ae.Status < 500 && ae.Reason != "access_token_invalid":
			return nil, nil
		case err != nil:
			return nil, err
		case st.Code == "ERROR" || st.Code == "EXPIRED":
			return nil, nil
		}
	}
	return sent, nil
}

// instagramItem names the video of a carousel that Instagram refused.
func instagramItem(name string, err error) error {
	var ae *web.APIError
	if errors.As(err, &ae) {
		ae.Message = name + ": " + ae.Message
	}
	return err
}

func instagramCreate(ctx context.Context, access, owner string, form url.Values) (string, error) {
	var r struct {
		ID string `json:"id"`
	}
	if err := instagramDo(ctx, http.MethodPost, instagramAPI+"/"+instagramVersion+"/"+url.PathEscape(owner)+"/media", access, form, &r); err != nil {
		return "", err
	}
	if r.ID == "" {
		return "", errors.New("myna: Instagram did not create the post")
	}
	return r.ID, nil
}

func instagramUploadURL(id string) string {
	return instagramUpload + "/" + instagramVersion + "/" + url.PathEscape(id)
}

// instagramSend sends the whole file from its first byte, again after a lost connection or a failure on
// Instagram's side.
func instagramSend(ctx context.Context, access, upload, path string, progress func(sent, total int64)) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	for try := 1; ; try++ {
		err := instagramPut(ctx, access, upload, f, fi.Size(), progress)
		var ae *web.APIError
		if err == nil || try >= 3 || ctx.Err() != nil || errors.As(err, &ae) && ae.Status < 500 {
			return err
		}
		if err := backoff(ctx, try); err != nil {
			return err
		}
	}
}

func instagramPut(ctx context.Context, access, upload string, f *os.File, size int64, progress func(sent, total int64)) error {
	ctx, cancel := context.WithTimeout(ctx, time.Hour)
	defer cancel()
	body := &instagramProgress{r: io.NewSectionReader(f, 0, size), total: size, tell: progress}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, upload, body)
	if err != nil {
		return err
	}
	req.ContentLength = size
	req.Header.Set("Authorization", "OAuth "+access)
	req.Header["offset"] = []string{"0"}
	req.Header["file_size"] = []string{strconv.FormatInt(size, 10)}
	resp, err := web.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		return web.HTTPError(resp)
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	var r struct {
		Success bool `json:"success"`
		Debug   struct {
			Type string `json:"type"`
		} `json:"debug_info"`
	}
	json.Unmarshal(b, &r)
	if resp.StatusCode/100 == 2 && r.Success {
		return nil
	}
	e := web.NewAPIError(resp.StatusCode, r.Debug.Type, strings.TrimSpace(string(b)))
	if resp.StatusCode < 500 {
		e.Message = "Instagram did not take the video sent from this computer. The details are in the history."
	}
	return e
}

type instagramProgress struct {
	r                 io.Reader
	sent, told, total int64
	tell              func(sent, total int64)
}

func (p *instagramProgress) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	p.sent += int64(n)
	if p.sent-p.told >= 1<<20 || p.sent == p.total && p.told != p.total {
		p.told = p.sent
		p.tell(p.sent, p.total)
	}
	return n, err
}

type instagramState struct {
	Code   string `json:"status_code"`
	Status string `json:"status"`
}

func instagramStatus(ctx context.Context, access, id string) (instagramState, error) {
	var st instagramState
	err := instagramDo(ctx, http.MethodGet, instagramAPI+"/"+instagramVersion+"/"+url.PathEscape(id)+"?fields=status_code,status", access, nil, &st)
	return st, err
}

var instagramSubcode = regexp.MustCompile(`\b22\d{5}\b`)

// instagramWait waits until the reel is ready to publish, asking every 30 seconds as Instagram suggests.
func instagramWait(ctx context.Context, access, id string) (string, error) {
	wctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	for {
		st, err := instagramStatus(wctx, access, id)
		if err != nil {
			return "", err
		}
		switch st.Code {
		case "FINISHED", "PUBLISHED":
			return st.Code, nil
		case "ERROR":
			sub := instagramSubcode.FindString(st.Status)
			e := web.NewAPIError(0, sub, "ERROR: "+st.Status)
			e.Message = cmp.Or(instagramReasons[sub], "Instagram could not process the video. The details are in the history.")
			return "", e
		case "EXPIRED":
			return "", errors.New("myna: The upload expired on Instagram before it was posted. Retry to send it again")
		}
		select {
		case <-wctx.Done():
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			return "", errors.New("myna: Instagram was still processing the video after 15 minutes. Retry later: Myna continues with the same upload")
		case <-time.After(instagramPoll):
		}
	}
}

// instagramReasons says Instagram's error subcodes in plain words.
var instagramReasons = map[string]string{
	"2207001": "Instagram had a problem on its side. Retry in a few minutes.",
	"2207003": "Instagram took too long to receive the video. Retry.",
	"2207006": "Instagram could not find the upload. Retry to send it again.",
	"2207008": "Instagram was not ready to post it yet. Retry in a minute.",
	"2207010": "The caption is too long for Instagram: it takes 2200 characters, 30 hashtags and 20 @ mentions.",
	"2207020": "The upload expired on Instagram. Retry to send it again.",
	"2207023": "Instagram does not take this kind of post.",
	"2207026": "Instagram does not take this video's format. Use an MP4 or MOV in H.264 or HEVC with AAC sound, 23 to 60 frames per second, up to 1920 pixels wide.",
	"2207027": "Instagram is still processing the video. Retry in a minute.",
	"2207032": "Instagram could not create the post. Retry.",
	"2207040": "The caption mentions too many accounts: Instagram takes 20 @ mentions.",
	"2207050": "This Instagram account is restricted. Open the Instagram app, do what it asks, then retry.",
	"2207051": "Instagram held this post back as possible spam. If that is a mistake, tell Instagram in its app.",
	"2207053": "Instagram could not take the upload. Retry to send it again.",
	"2207057": "The cover frame is not inside the video. Choose an earlier moment for the cover.",
}

// instagramDo calls Instagram's API with the token in a header, and keeps the query, which can hold a secret, out
// of any error.
func instagramDo(ctx context.Context, method, endpoint, access string, form url.Values, out any) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return errors.New("myna: Myna could not build the Instagram request")
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if access != "" {
		req.Header.Set("Authorization", "Bearer "+access)
	}
	resp, err := web.Client.Do(req)
	var ue *url.Error
	if errors.As(err, &ue) {
		u := *req.URL
		u.RawQuery = ""
		return &url.Error{Op: ue.Op, URL: u.String(), Err: ue.Err}
	}
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := instagramError(resp); err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func instagramError(resp *http.Response) error {
	if resp.StatusCode/100 == 2 {
		return nil
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return web.HTTPError(resp)
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	var body struct {
		Error struct {
			Code    int `json:"code"`
			Subcode int `json:"error_subcode"`
		} `json:"error"`
		Type string `json:"error_type"`
	}
	json.Unmarshal(b, &body)
	code, sub := body.Error.Code, strconv.Itoa(body.Error.Subcode)
	switch {
	case sub == "2207042", code == 4 && sub != "2207051", code == 17, code == 32, code == 613:
		return &web.RateLimitError{Wait: time.Hour}
	}
	reason := sub
	switch {
	case code == 190:
		reason = "access_token_invalid"
	case body.Error.Subcode == 0 && code != 0:
		reason = strconv.Itoa(code)
	case body.Error.Subcode == 0:
		reason = body.Type
	}
	e := web.NewAPIError(resp.StatusCode, reason, strings.TrimSpace(string(b)))
	switch {
	case instagramReasons[sub] != "":
		e.Message = instagramReasons[sub]
	case code == 190 || resp.StatusCode == http.StatusUnauthorized:
		e.Message = "Instagram refused the login. Reconnect Instagram in Accounts, then retry."
	case code == 10 || code >= 200 && code < 300 || resp.StatusCode == http.StatusForbidden:
		e.Message = "Instagram did not allow it. Check that your account is an Instagram Tester of your Meta app and allowed publishing, then reconnect Instagram."
	case resp.StatusCode < 500:
		e.Message = "Instagram refused it. The details are in the history."
	}
	return e
}
