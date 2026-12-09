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
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ciranda-dev/myna/internal/oauth"
	"github.com/ciranda-dev/myna/internal/web"
)

var (
	facebookAuthURL  = "https://www.facebook.com/" + facebookVersion + "/dialog/oauth"
	facebookAPI      = "https://graph.facebook.com"
	facebookVideoAPI = "https://graph-video.facebook.com"
)

const (
	facebookVersion  = "v27.0"
	facebookScopes   = "pages_show_list,pages_manage_posts,pages_read_engagement"
	facebookInsights = "read_insights"
	facebookStatsKey = "facebook-views"
	facebookCallback = "/facebook/callback/"
	// Facebook schedules 10 minutes to 29 days ahead (Reels, the shortest window): Myna keeps an hour for the upload
	// and holds a post due later until it fits.
	facebookEarliest = time.Hour
	facebookLatest   = 28 * 24 * time.Hour
	facebookMinAhead = 10 * time.Minute
	facebookPhotoMax = 10 << 20
	facebookPhotos   = 10
)

// Facebook only accepts redirect URIs registered in advance, so the login always comes back to this port.
var facebookPort = 53921

var facebookDescription = Description{
	ID:       "facebook",
	Name:     "Facebook Pages",
	Keys:     []string{"App ID", "App secret"},
	SetupURL: "https://developers.facebook.com/apps/",
	Setup: []string{
		"Be an admin of the Facebook Page, or have full control of it. Facebook lets apps post only to Pages: no app can post to a personal profile.",
		"Open Meta for Developers and open your app. The one you made for Instagram works; otherwise create an app of the Business type.",
		"Add the Facebook Login for Business product. In its Settings, under Valid OAuth Redirect URIs, add exactly http://localhost:53921/facebook/callback/",
		"Make sure the app offers the permissions pages_show_list, pages_manage_posts and pages_read_engagement, and read_insights for views: add them in the app dashboard if Facebook says one is not available. When you connect, allow Myna on every Page it should post to.",
		"In App settings, Basic, copy the App ID and the App secret here. They are not the Instagram app ID and secret.",
		"Leave the app in development mode: it posts to the Pages of the people who have a role on the app, with no App Review.",
	},
	Media:         []string{"video", "image"},
	Types:         []string{"video/mp4", "video/quicktime", "image/jpeg", "image/png"},
	Pictures:      10,
	Text:          true,
	Hashtags:      true,
	MaxBytes:      10 << 30,
	Body:          Limit{Max: 63206},
	Schedule:      ScheduleNative,
	CancelDeletes: true,
	LateOK:        true,
	Action:        "post it on your Facebook Page",
	Links:         true,
	LinkExample:   "https://www.facebook.com/reel/1234567890123456",
	Note: "Connecting adds every Facebook Page you manage, one account each: remove the ones you do not want. Facebook lets apps post only to Pages, not to personal profiles. " +
		"A video posts as a Reel when it is vertical and 3 to 90 seconds long, otherwise as a video; up to 10 pictures post together. " +
		"Myna hands a post to Facebook when it is 1 hour to 28 days ahead, and Facebook publishes it at its time even with Myna closed. One due later waits in Myna until then; one due within the hour, or a story, Myna sends at its time. " +
		"The login comes back to this computer on port 53921 and does not end while you stay an admin of the Page.",
	Fields: []Field{
		{Key: "type", Label: "Post as", Type: "select", Default: "auto", API: "video_reels, videos, video_stories, photo_stories",
			Options: []Option{
				{Value: "auto", Label: "Reel if it fits"},
				{Value: "reel", Label: "Reel"},
				{Value: "video", Label: "Video"},
				{Value: "story", Label: "Story"},
			},
			Help: "Reel if it fits posts a vertical video of 3 to 90 seconds as a Reel and any other as a video. A story shows for 24 hours and takes one video of up to 60 seconds or one picture. Pictures post together in the feed unless Story is chosen."},
	},
}

var errNoFacebookPages = errors.New("myna: This Facebook account manages no Page Myna can post to. Facebook lets apps post only to Pages, not to personal profiles: create a Page or ask its admin for full control, then connect again. If you manage Pages, choose them when Facebook asks which Pages Myna may use.")

// facebook posts as the Pages the person manages. Each Page keeps its own login, which does not end.
type facebook struct{}

func (facebook) Describe() Description { return facebookDescription }

func (facebook) Login(ctx context.Context, k Keys) (token, error) {
	return facebookLogin(ctx, k, facebookScopes)
}

func facebookLogin(ctx context.Context, k Keys, scope string) (token, error) {
	lb, err := oauth.ListenPort(facebookPort, facebookCallback)
	if oauth.PortInUse(err) {
		return token{}, fmt.Errorf("myna: Myna finishes the Facebook login on port %d, which another app is using. Close that app and try again.", facebookPort)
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
	openLogin(ctx, facebookAuthURL+"?"+url.Values{
		"client_id":     {k.ClientID},
		"redirect_uri":  {redirect},
		"response_type": {"code"},
		"scope":         {scope},
		"state":         {state},
	}.Encode())
	wctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	code, err := lb.Wait(wctx, state)
	if err != nil && strings.Contains(err.Error(), "access_denied") {
		return token{}, errors.New("myna: The Facebook login was cancelled, so Myna cannot post to your Pages.")
	}
	if err != nil {
		return token{}, err
	}
	var short token
	err = facebookDo(ctx, http.MethodGet, facebookGraph("/oauth/access_token?"+url.Values{
		"client_id":     {k.ClientID},
		"client_secret": {k.Secret},
		"redirect_uri":  {redirect},
		"code":          {code},
	}.Encode()), "", nil, &short)
	var ae *web.APIError
	if err != nil && (!errors.As(err, &ae) || ae.Status >= 500) {
		return token{}, err
	}
	if err != nil || short.Access == "" {
		return token{}, errors.New("myna: Facebook did not accept the login. Check the App ID and App secret, and that the Valid OAuth Redirect URI is exactly " + redirect)
	}
	// a long-lived login gives Page logins that do not end
	var long token
	err = facebookDo(ctx, http.MethodGet, facebookGraph("/oauth/access_token?"+url.Values{
		"grant_type":        {"fb_exchange_token"},
		"client_id":         {k.ClientID},
		"client_secret":     {k.Secret},
		"fb_exchange_token": {short.Access},
	}.Encode()), "", nil, &long)
	if err == nil && long.Access == "" {
		err = errors.New("myna: Facebook gave no long-lived login")
	}
	if err != nil {
		return token{}, err
	}
	var perms struct {
		Data []struct {
			Permission string `json:"permission"`
			Status     string `json:"status"`
		} `json:"data"`
	}
	if err := facebookDo(ctx, http.MethodGet, facebookGraph("/me/permissions"), long.Access, nil, &perms); err != nil {
		return token{}, err
	}
	var granted []string
	for _, p := range perms.Data {
		if p.Status == "granted" {
			granted = append(granted, p.Permission)
		}
	}
	return token{Access: long.Access, Scope: strings.Join(granted, ",")}, nil
}

var errFacebookNoRefresh = errors.New("myna: Facebook Page logins do not renew. Reconnect Facebook Pages.")

func (facebook) Refresh(context.Context, Keys, string) (token, error) {
	return token{}, errFacebookNoRefresh
}

// Revoke does nothing: the login belongs to the Page, and the person removes Myna's access in their Facebook
// settings, for every Page at once.
func (facebook) Revoke(context.Context, Keys, string) {}

type facebookPicture struct {
	Data struct {
		URL string `json:"url"`
	} `json:"data"`
}

// Profile reads the Page a Page login belongs to.
func (facebook) Profile(ctx context.Context, access string) (Profile, error) {
	var r struct {
		ID      string          `json:"id"`
		Name    string          `json:"name"`
		Picture facebookPicture `json:"picture"`
	}
	if err := facebookDo(ctx, http.MethodGet, facebookGraph("/me?fields="+url.QueryEscape("id,name,picture{url}")), access, nil, &r); err != nil {
		return Profile{}, err
	}
	if r.ID == "" {
		return Profile{}, errors.New("myna: Facebook did not say which Page this is")
	}
	return Profile{ExternalID: r.ID, Name: r.Name, Photo: r.Picture.Data.URL}, nil
}

// facebookPages lists the Pages the person can post to, each with its name, picture and its own login.
func facebookPages(ctx context.Context, user string) ([]Profile, error) {
	var me struct {
		Name string `json:"name"`
	}
	if err := facebookDo(ctx, http.MethodGet, facebookGraph("/me?fields=name"), user, nil, &me); err != nil {
		return nil, err
	}
	var out []Profile
	q := url.Values{"fields": {"id,name,access_token,tasks,picture{url}"}, "limit": {"100"}}
	for range 50 {
		var r struct {
			Data []struct {
				ID      string          `json:"id"`
				Name    string          `json:"name"`
				Access  string          `json:"access_token"`
				Tasks   []string        `json:"tasks"`
				Picture facebookPicture `json:"picture"`
			} `json:"data"`
			Paging struct {
				Cursors struct {
					After string `json:"after"`
				} `json:"cursors"`
				Next string `json:"next"`
			} `json:"paging"`
		}
		if err := facebookDo(ctx, http.MethodGet, facebookGraph("/me/accounts?"+q.Encode()), user, nil, &r); err != nil {
			return nil, err
		}
		for _, p := range r.Data {
			if p.ID == "" || p.Access == "" || len(p.Tasks) > 0 && !slices.Contains(p.Tasks, "CREATE_CONTENT") {
				continue
			}
			out = append(out, Profile{ExternalID: p.ID, Name: cmp.Or(p.Name, "Facebook Page "+p.ID), Photo: p.Picture.Data.URL, AuthorizedBy: me.Name, Access: p.Access})
		}
		if r.Paging.Next == "" || r.Paging.Cursors.After == "" {
			break
		}
		q.Set("after", r.Paging.Cursors.After)
	}
	if len(out) == 0 {
		return nil, errNoFacebookPages
	}
	return out, nil
}

func (facebook) Missing(scope string) string {
	if scope == "" || hasScopes(scope, "pages_manage_posts") {
		return ""
	}
	return "Facebook needs the permission to post on your Pages. Reconnect and allow it."
}

func (facebook) Choices(context.Context, string, string) ([]Option, error) {
	return nil, errors.New("myna: Facebook has no lists")
}

// facebookKind is what a post goes out as: a link, pictures in the feed, a story, a Reel or a video.
func facebookKind(opts map[string]any, media []Media) string {
	k := cmp.Or(optString(opts, "type"), "auto")
	switch {
	case len(media) == 0:
		return "link"
	case k == "story":
		return "story"
	case media[0].Kind != "video":
		return "photos"
	case k == "auto" && facebookReelFits(media[0]):
		return "reel"
	case k == "auto":
		return "video"
	}
	return k
}

func facebookReelFits(m Media) bool {
	return m.Height > m.Width && m.Duration >= 3 && m.Duration <= 90
}

// Window is how far ahead Facebook schedules a post itself: stories it cannot schedule.
func (facebook) Window(opts map[string]any) (time.Duration, time.Duration, bool) {
	if optString(opts, "type") == "story" {
		return 0, 0, false
	}
	return facebookEarliest, facebookLatest, true
}

// facebookFits says in a sentence why Facebook would refuse the media, before anything is sent.
func facebookFits(kind string, media []Media) error {
	length := func(m Media) string {
		s := int(m.Duration + 0.5)
		return fmt.Sprintf("%d:%02d", s/60, s%60)
	}
	switch kind {
	case "photos", "story":
		if kind == "story" && len(media) > 1 {
			return errors.New("myna: A Facebook story takes one video or one picture")
		}
		if len(media) > facebookPhotos {
			return fmt.Errorf("myna: A Facebook post takes up to %d pictures and this one has %d", facebookPhotos, len(media))
		}
		if m := media[0]; m.Kind == "video" {
			if m.Duration > 0 && (m.Duration < 3 || m.Duration > 60) {
				return fmt.Errorf("myna: A Facebook story video is 3 to 60 seconds and this one is %s", length(m))
			}
			return nil
		}
		for _, m := range media {
			switch {
			case !slices.Contains([]string{"image/jpeg", "image/png"}, m.Type):
				return errors.New("myna: Facebook takes JPEG or PNG pictures")
			case m.Size > facebookPhotoMax:
				return errors.New("myna: Facebook takes pictures up to 10 MB")
			}
		}
	case "reel":
		m := media[0]
		if m.Duration > 0 && (m.Duration < 3 || m.Duration > 90) {
			return fmt.Errorf("myna: A Facebook Reel is 3 to 90 seconds and this video is %s. Post it as a video instead", length(m))
		}
		if m.Width > 0 && m.Height > 0 && m.Width >= m.Height {
			return errors.New("myna: A Facebook Reel is a vertical video. Post this one as a video instead")
		}
	}
	return nil
}

func (facebook) Publish(ctx context.Context, j Job) (Result, error) {
	if j.Owner == "" {
		return Result{}, errors.New("myna: Myna does not know this Page. Reconnect Facebook Pages.")
	}
	kind := facebookKind(j.Options, j.Media)
	if j.Link != nil {
		kind = "link"
	}
	if kind != "link" {
		if err := facebookFits(kind, j.Media); err != nil {
			return Result{}, err
		}
	}
	switch {
	case j.ScheduleAt != nil && kind == "story":
		return Result{}, errors.New("myna: Facebook cannot schedule a story. Myna sends it at its time.")
	case j.ScheduleAt != nil && time.Until(*j.ScheduleAt) < facebookMinAhead:
		return Result{}, errTooClose
	}
	access, err := j.Access(ctx)
	if err != nil {
		return Result{}, err
	}
	switch {
	case kind == "link":
		form := url.Values{"message": {j.Description}}
		if j.Link != nil {
			form.Set("link", j.Link.URL)
		}
		return facebookFeed(ctx, access, j, form)
	case kind == "story" && j.Media[0].Kind == "video":
		return facebookReel(ctx, access, j, "video_stories")
	case kind == "story":
		return facebookPhotoStory(ctx, access, j)
	case kind == "photos":
		return facebookPhotoPost(ctx, access, j)
	case kind == "reel":
		return facebookReel(ctx, access, j, "video_reels")
	}
	return facebookVideo(ctx, access, j)
}

func facebookGraph(path string) string { return facebookAPI + "/" + facebookVersion + path }

// facebookWhen asks Facebook to hold the post until the job's time, when there is one.
func facebookWhen(form url.Values, at *time.Time, reel bool) error {
	if at == nil {
		return nil
	}
	if time.Until(*at) < facebookMinAhead {
		return errTooClose
	}
	form.Set("scheduled_publish_time", strconv.FormatInt(at.Unix(), 10))
	if reel {
		form.Set("video_state", "SCHEDULED")
		return nil
	}
	form.Set("published", "false")
	form.Set("unpublished_content_type", "SCHEDULED")
	return nil
}

func facebookStatus(at *time.Time) string {
	if at != nil {
		return StatusScheduled
	}
	return StatusPublished
}

// facebookMaybe keeps a refusal as it is and marks any other failure of the request that posts as one that may
// have posted.
func facebookMaybe(err error) error {
	var ae *web.APIError
	var rl *web.RateLimitError
	switch {
	case err == nil, errors.As(err, &rl), errors.As(err, &ae) && ae.Status < 500:
		return err
	}
	return fmt.Errorf("%w (%w)", errMaybePosted, err)
}

// facebookFeed makes a post in the Page's feed, with a link card or pictures, and reads its link back.
func facebookFeed(ctx context.Context, access string, j Job, form url.Values) (Result, error) {
	if err := facebookWhen(form, j.ScheduleAt, false); err != nil {
		return Result{}, err
	}
	if j.Processing != nil {
		j.Processing()
	}
	var r struct {
		ID string `json:"id"`
	}
	if err := facebookMaybe(facebookDo(ctx, http.MethodPost, facebookGraph("/"+url.PathEscape(j.Owner)+"/feed"), access, form, &r)); err != nil {
		return Result{}, err
	}
	if r.ID == "" {
		return Result{}, fmt.Errorf("%w (Facebook gave no post ID)", errMaybePosted)
	}
	return Result{Status: facebookStatus(j.ScheduleAt), ExternalID: r.ID, URL: facebookPermalink(ctx, access, r.ID)}, nil
}

// facebookPermalink is the post's link as Facebook gives it, or the usual one when it gives none yet.
func facebookPermalink(ctx context.Context, access, id string) string {
	var p struct {
		Permalink string `json:"permalink_url"`
	}
	if facebookDo(ctx, http.MethodGet, facebookGraph("/"+url.PathEscape(id)+"?fields=permalink_url"), access, nil, &p) == nil && p.Permalink != "" {
		return p.Permalink
	}
	return "https://www.facebook.com/" + id
}

// facebookPhotoPost uploads the pictures unpublished, then posts them together in the feed.
func facebookPhotoPost(ctx context.Context, access string, j Job) (Result, error) {
	form := url.Values{}
	if c := strings.TrimSpace(j.Description); c != "" {
		form.Set("message", c)
	}
	var sent, total int64
	for _, m := range j.Media {
		total += m.Size
	}
	for i, m := range j.Media {
		id, err := facebookPhoto(ctx, access, j.Owner, m.Path, j.ScheduleAt != nil)
		if err != nil {
			return Result{}, err
		}
		b, _ := json.Marshal(map[string]string{"media_fbid": id})
		form.Set(fmt.Sprintf("attached_media[%d]", i), string(b))
		sent += m.Size
		j.Progress(sent, total)
	}
	return facebookFeed(ctx, access, j, form)
}

func facebookPhotoStory(ctx context.Context, access string, j Job) (Result, error) {
	m := j.Media[0]
	id, err := facebookPhoto(ctx, access, j.Owner, m.Path, false)
	if err != nil {
		return Result{}, err
	}
	j.Progress(m.Size, m.Size)
	j.Processing()
	var r struct {
		PostID string `json:"post_id"`
	}
	if err := facebookMaybe(facebookDo(ctx, http.MethodPost, facebookGraph("/"+url.PathEscape(j.Owner)+"/photo_stories"), access, url.Values{"photo_id": {id}}, &r)); err != nil {
		return Result{}, err
	}
	if r.PostID == "" {
		return Result{}, fmt.Errorf("%w (Facebook gave no story ID)", errMaybePosted)
	}
	return Result{Status: StatusPublished, ExternalID: facebookStory + r.PostID, URL: facebookPermalink(ctx, access, r.PostID)}, nil
}

// facebookStory marks the ID of a story, which Facebook removes after 24 hours: Myna never reads it as deleted.
const facebookStory = "story:"

// facebookPhoto uploads one picture from this computer without publishing it, for a post or a story to use;
// temporary keeps it for a scheduled post.
func facebookPhoto(ctx context.Context, access, owner, path string, temporary bool) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	fields := map[string]string{"published": "false"}
	if temporary {
		fields["temporary"] = "true"
	}
	var r struct {
		ID string `json:"id"`
	}
	if err := facebookMultipart(ctx, facebookGraph("/"+url.PathEscape(owner)+"/photos"), access, fields, "source", f, &r); err != nil {
		return "", err
	}
	if r.ID == "" {
		return "", errors.New("myna: Facebook did not take the picture")
	}
	return r.ID, nil
}

type facebookState struct {
	VideoStatus string `json:"video_status"`
	Uploading   struct {
		Bytes int64 `json:"bytes_transfered"`
	} `json:"uploading_phase"`
	Publishing struct {
		PublishStatus string       `json:"publish_status"`
		PublishTime   facebookTime `json:"publish_time"`
	} `json:"publishing_phase"`
}

// facebookTime reads a time Facebook gives as a Unix time, in a number or a string, or as ISO 8601.
type facebookTime struct{ time.Time }

func (t *facebookTime) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		if n > 0 {
			t.Time = time.Unix(n, 0).UTC()
		}
		return nil
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05-0700"} {
		if at, err := time.Parse(layout, s); err == nil {
			t.Time = at.UTC()
			return nil
		}
	}
	return nil
}

func facebookVideoState(ctx context.Context, access, id string) (facebookState, error) {
	var r struct {
		Status facebookState `json:"status"`
	}
	err := facebookDo(ctx, http.MethodGet, facebookGraph("/"+url.PathEscape(id)+"?fields=status"), access, nil, &r)
	return r.Status, err
}

// facebookReel sends a Reel or a video story from this computer, continuing a cut upload where Facebook says it
// stopped, then publishes it, or schedules it on Facebook for a Reel.
func facebookReel(ctx context.Context, access string, j Job, edge string) (Result, error) {
	m := j.Media[0]
	reel := edge == "video_reels"
	se := j.Session
	var offset int64
	if se != nil {
		st, err := facebookVideoState(ctx, access, se.ID)
		var ae *web.APIError
		switch {
		case errors.As(err, &ae) && ae.Reason == facebookGone:
			se = nil
		case err != nil:
			return Result{}, err
		case !reel && st.Publishing.PublishStatus == "published":
			return Result{Status: StatusPublished, ExternalID: facebookStory + se.ID, Note: "Facebook had already posted the story."}, nil
		case reel && (st.Publishing.PublishStatus == "published" || st.Publishing.PublishStatus == "scheduled"):
			return Result{Status: facebookStatus(j.ScheduleAt), ExternalID: se.ID, URL: "https://www.facebook.com/reel/" + se.ID}, nil
		case st.VideoStatus == "error" || st.VideoStatus == "expired" || st.VideoStatus == "upload_failed":
			se = nil
		default:
			offset = st.Uploading.Bytes
		}
	}
	if se == nil {
		var r struct {
			VideoID   string `json:"video_id"`
			UploadURL string `json:"upload_url"`
		}
		if err := facebookDo(ctx, http.MethodPost, facebookGraph("/"+url.PathEscape(j.Owner)+"/"+edge), access, url.Values{"upload_phase": {"start"}}, &r); err != nil {
			return Result{}, err
		}
		if r.VideoID == "" || r.UploadURL == "" {
			return Result{}, errors.New("myna: Facebook did not start the upload")
		}
		se = &Session{ID: r.VideoID, URL: r.UploadURL, ExpiresAt: time.Now().Add(23 * time.Hour)}
		j.SaveSession(se)
	}
	if se.URL != "" {
		if err := facebookSend(ctx, access, se, m.Path, offset, j.Progress); err != nil {
			return Result{}, err
		}
		se.URL = ""
		j.SaveSession(se)
	}
	j.Processing()
	form := url.Values{"upload_phase": {"finish"}, "video_id": {se.ID}}
	if reel {
		form.Set("video_state", "PUBLISHED")
		if d := strings.TrimSpace(j.Description); d != "" {
			form.Set("description", d)
		}
		if err := facebookWhen(form, j.ScheduleAt, true); err != nil {
			return Result{}, err
		}
	}
	var r struct {
		Success bool   `json:"success"`
		PostID  string `json:"post_id"`
	}
	if err := facebookMaybe(facebookDo(ctx, http.MethodPost, facebookGraph("/"+url.PathEscape(j.Owner)+"/"+edge), access, form, &r)); err != nil {
		return Result{}, err
	}
	if !r.Success {
		return Result{}, fmt.Errorf("%w (Facebook did not confirm the post)", errMaybePosted)
	}
	if !reel {
		id := cmp.Or(r.PostID, se.ID)
		return Result{Status: StatusPublished, ExternalID: facebookStory + id, URL: facebookPermalink(ctx, access, id)}, nil
	}
	return Result{Status: facebookStatus(j.ScheduleAt), ExternalID: se.ID, URL: "https://www.facebook.com/reel/" + se.ID}, nil
}

// facebookSend sends the file from offset to Facebook's upload host, asking where it stopped after a failure.
func facebookSend(ctx context.Context, access string, se *Session, path string, offset int64, progress func(sent, total int64)) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	size := fi.Size()
	for try := 1; offset < size; try++ {
		err := facebookPut(ctx, access, se.URL, f, offset, size, progress)
		var ae *web.APIError
		if err == nil || try >= 3 || ctx.Err() != nil || errors.As(err, &ae) && ae.Status < 500 {
			return err
		}
		if err := backoff(ctx, try); err != nil {
			return err
		}
		if st, err := facebookVideoState(ctx, access, se.ID); err == nil {
			offset = st.Uploading.Bytes
		}
	}
	return nil
}

func facebookPut(ctx context.Context, access, upload string, f *os.File, offset, size int64, progress func(sent, total int64)) error {
	ctx, cancel := context.WithTimeout(ctx, time.Hour)
	defer cancel()
	body := &instagramProgress{r: io.NewSectionReader(f, offset, size-offset), sent: offset, told: offset, total: size, tell: progress}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, upload, body)
	if err != nil {
		return err
	}
	req.ContentLength = size - offset
	req.Header.Set("Authorization", "OAuth "+access)
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header["offset"] = []string{strconv.FormatInt(offset, 10)}
	req.Header["file_size"] = []string{strconv.FormatInt(size, 10)}
	resp, err := web.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := facebookError(resp); err != nil {
		var ae *web.APIError
		if errors.As(err, &ae) && ae.Status < 500 && ae.Reason != "access_token_invalid" {
			ae.Message = "Facebook did not take the video sent from this computer. The details are in the history."
		}
		return err
	}
	var r struct {
		Success bool `json:"success"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&r) != nil || !r.Success {
		return errors.New("myna: Facebook did not confirm the upload. Retry.")
	}
	return nil
}

// facebookOffset reads the byte offsets Facebook gives as strings.
type facebookOffset int64

func (o *facebookOffset) UnmarshalJSON(b []byte) error {
	n, err := strconv.ParseInt(strings.Trim(string(b), `"`), 10, 64)
	*o = facebookOffset(n)
	return err
}

// facebookVideo sends a video in the parts Facebook asks for, each tried again after a failure, then publishes it
// or schedules it on Facebook.
func facebookVideo(ctx context.Context, access string, j Job) (Result, error) {
	m := j.Media[0]
	if m.Type != "video/mp4" && m.Type != "video/quicktime" {
		return Result{}, errors.New("myna: Facebook takes MP4 or MOV videos")
	}
	f, err := os.Open(m.Path)
	if err != nil {
		return Result{}, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return Result{}, err
	}
	size := fi.Size()
	endpoint := facebookVideoAPI + "/" + facebookVersion + "/" + url.PathEscape(j.Owner) + "/videos"
	var r struct {
		VideoID string         `json:"video_id"`
		Session string         `json:"upload_session_id"`
		Start   facebookOffset `json:"start_offset"`
		End     facebookOffset `json:"end_offset"`
	}
	if err := facebookDo(ctx, http.MethodPost, endpoint, access, url.Values{"upload_phase": {"start"}, "file_size": {strconv.FormatInt(size, 10)}}, &r); err != nil {
		return Result{}, err
	}
	if r.VideoID == "" || r.Session == "" {
		return Result{}, errors.New("myna: Facebook did not start the upload")
	}
	video, session := r.VideoID, r.Session
	for start, end := int64(r.Start), int64(r.End); start < end; {
		fields := map[string]string{"upload_phase": "transfer", "upload_session_id": session, "start_offset": strconv.FormatInt(start, 10)}
		for try := 1; ; try++ {
			err = facebookMultipart(ctx, endpoint, access, fields, "video_file_chunk", io.NewSectionReader(f, start, end-start), &r)
			var ae *web.APIError
			if err == nil || try >= 3 || ctx.Err() != nil || errors.As(err, &ae) && ae.Status < 500 {
				break
			}
			if err = backoff(ctx, try); err != nil {
				break
			}
		}
		if err != nil {
			return Result{}, err
		}
		if next := int64(r.Start); next <= start && next < int64(r.End) {
			return Result{}, errors.New("myna: Facebook did not take the next part of the video. Retry.")
		}
		start, end = int64(r.Start), int64(r.End)
		j.Progress(min(start, size), size)
	}
	j.Processing()
	form := url.Values{"upload_phase": {"finish"}, "upload_session_id": {session}}
	if d := strings.TrimSpace(j.Description); d != "" {
		form.Set("description", d)
	}
	if t := strings.TrimSpace(j.Title); t != "" {
		form.Set("title", t)
	}
	if err := facebookWhen(form, j.ScheduleAt, false); err != nil {
		return Result{}, err
	}
	var done struct {
		Success bool `json:"success"`
	}
	if err := facebookMaybe(facebookDo(ctx, http.MethodPost, endpoint, access, form, &done)); err != nil {
		return Result{}, err
	}
	if !done.Success {
		return Result{}, fmt.Errorf("%w (Facebook did not confirm the video)", errMaybePosted)
	}
	return Result{Status: facebookStatus(j.ScheduleAt), ExternalID: video, URL: "https://www.facebook.com/" + j.Owner + "/videos/" + video}, nil
}

// facebookMultipart streams form fields and one file part, as Facebook takes pictures and the parts of a video.
func facebookMultipart(ctx context.Context, endpoint, access string, fields map[string]string, part string, file io.Reader, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		var err error
		for _, k := range slices.Sorted(maps.Keys(fields)) {
			if err == nil {
				err = mw.WriteField(k, fields[k])
			}
		}
		var w io.Writer
		if err == nil {
			w, err = mw.CreateFormFile(part, "file")
		}
		if err == nil {
			_, err = io.Copy(w, file)
		}
		if err == nil {
			err = mw.Close()
		}
		pw.CloseWithError(err)
	}()
	defer pr.Close()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, pr)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+access)
	resp, err := web.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := facebookError(resp); err != nil {
		return err
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// facebookPost tells a post in the feed, whose ID is the Page's and the post's, from a video.
func facebookPost(id string) bool { return strings.Contains(id, "_") }

// Live tells whether a post or a video is public, with its picture.
func (facebook) Live(ctx context.Context, access, id string) (bool, string, error) {
	if id == "" {
		return false, "", errors.New("myna: Facebook gave no link to this post")
	}
	id = strings.TrimPrefix(id, facebookStory)
	if facebookPost(id) {
		var r struct {
			Published *bool  `json:"is_published"`
			Permalink string `json:"permalink_url"`
			Picture   string `json:"full_picture"`
		}
		if err := facebookDo(ctx, http.MethodGet, facebookGraph("/"+url.PathEscape(id)+"?fields=is_published,permalink_url,full_picture"), access, nil, &r); err != nil {
			return false, "", err
		}
		return r.Published != nil && *r.Published && r.Permalink != "", r.Picture, nil
	}
	var r struct {
		Status  facebookState `json:"status"`
		Picture string        `json:"picture"`
	}
	if err := facebookDo(ctx, http.MethodGet, facebookGraph("/"+url.PathEscape(id)+"?fields=status,picture"), access, nil, &r); err != nil {
		return false, "", err
	}
	st := r.Status
	return st.VideoStatus == "ready" && (st.Publishing.PublishStatus == "" || st.Publishing.PublishStatus == "published"), r.Picture, nil
}

// SetSchedule moves a feed post to a time 1 hour to 28 days ahead, or publishes it now. Anything else, a cancel or
// any change of a video, deletes it on Facebook for Myna to send it again: the API cannot change a scheduled video.
func (f facebook) SetSchedule(ctx context.Context, access, id string, at time.Time, privacy string) error {
	if !f.Resends(id, at, privacy) {
		endpoint := facebookGraph("/" + url.PathEscape(id))
		if at.IsZero() {
			return facebookDo(ctx, http.MethodPost, endpoint, access, url.Values{"is_published": {"true"}}, nil)
		}
		return facebookDo(ctx, http.MethodPost, endpoint, access, url.Values{"scheduled_publish_time": {strconv.FormatInt(at.Unix(), 10)}}, nil)
	}
	id = strings.TrimPrefix(id, facebookStory)
	if err := facebookDelete(ctx, access, id); err != nil {
		return err
	}
	return errResend
}

// Resends is true for every change but moving a feed post to 1 hour to 28 days ahead or publishing it now.
func (facebook) Resends(id string, at time.Time, privacy string) bool {
	if strings.HasPrefix(id, facebookStory) || !facebookPost(id) {
		return true
	}
	ahead := time.Until(at)
	return !(at.IsZero() && privacy == "public" || !at.IsZero() && ahead >= facebookEarliest && ahead <= facebookLatest)
}

func (facebook) Delete(ctx context.Context, access, id string) error {
	return facebookDelete(ctx, access, strings.TrimPrefix(id, facebookStory))
}

// facebookDelete deletes a post or a video; one already gone counts as deleted.
func facebookDelete(ctx context.Context, access, id string) error {
	var r struct {
		Success *bool `json:"success"`
	}
	err := facebookDo(ctx, http.MethodDelete, facebookGraph("/"+url.PathEscape(id)), access, nil, &r)
	var ae *web.APIError
	switch {
	case errors.As(err, &ae) && ae.Reason == facebookGone:
		return nil
	case err == nil && r.Success != nil && !*r.Success:
		return errors.New("myna: Facebook did not delete it. Delete it in Meta Business Suite.")
	}
	return err
}

// Check says what became of each post. One the Page's own login no longer finds was deleted, so Myna first checks
// that the login still reads the Page.
func (facebook) Check(ctx context.Context, access string, ids []string) (map[string]Found, error) {
	out := map[string]Found{}
	if len(ids) == 0 {
		return out, nil
	}
	if _, err := (facebook{}).Profile(ctx, access); err != nil {
		return out, err
	}
	for _, id := range ids {
		if strings.HasPrefix(id, facebookStory) {
			continue
		}
		f, err := facebookFound(ctx, access, id)
		var ae *web.APIError
		switch {
		case errors.As(err, &ae) && ae.Reason == facebookGone:
			out[id] = Found{State: FoundRemoved}
		case errors.As(err, &ae) && ae.Status < 500 && ae.Reason != "access_token_invalid" && !facebookDenied(ae):
		case err != nil:
			return out, err
		case f.State != "":
			out[id] = f
		}
	}
	return out, nil
}

func facebookFound(ctx context.Context, access, id string) (Found, error) {
	if facebookPost(id) {
		var r struct {
			Published *bool   `json:"is_published"`
			At        float64 `json:"scheduled_publish_time"`
		}
		if err := facebookDo(ctx, http.MethodGet, facebookGraph("/"+url.PathEscape(id)+"?fields=is_published,scheduled_publish_time"), access, nil, &r); err != nil {
			return Found{}, err
		}
		switch {
		case r.Published == nil:
			return Found{}, nil
		case *r.Published:
			return Found{State: FoundPublic}, nil
		case r.At > 0:
			at := time.Unix(int64(r.At), 0).UTC()
			return Found{State: FoundScheduled, At: &at}, nil
		}
		return Found{State: FoundPrivate}, nil
	}
	st, err := facebookVideoState(ctx, access, id)
	if err != nil {
		return Found{}, err
	}
	switch {
	case st.Publishing.PublishStatus == "scheduled" && !st.Publishing.PublishTime.IsZero():
		return Found{State: FoundScheduled, At: &st.Publishing.PublishTime.Time}, nil
	case st.Publishing.PublishStatus == "scheduled":
		return Found{}, nil
	case st.VideoStatus == "processing" || st.VideoStatus == "uploading" || st.VideoStatus == "upload_complete":
		return Found{State: FoundProcessing}, nil
	case st.Publishing.PublishStatus == "draft":
		return Found{State: FoundPrivate}, nil
	case st.VideoStatus == "ready" && st.Publishing.PublishStatus == "published":
		return Found{State: FoundPublic}, nil
	}
	return Found{}, nil
}

// Counting gives reactions, comments, shares and followers with the Page's login; views need read_insights.
func (facebook) Counting(scope string) StatsAccess {
	gives := []string{NumLikes, NumComments, NumReposts, NumFollowers}
	note := "Likes count every reaction on feed posts, and likes on Reels and videos. Shares are counted on feed posts only."
	if hasScopes(scope, facebookInsights) {
		return StatsAccess{Gives: append(gives, NumViews), Note: note}
	}
	return StatsAccess{Gives: gives, Note: note, Missing: []StatsNeed{{Key: facebookStatsKey, Label: "Allow Facebook views", CanAsk: true, Numbers: []string{NumViews},
		Text: "Views need the read_insights permission: add it to your Meta app first, then allow it here. Posting is not affected."}}}
}

// AllowStats logs in again asking for read_insights too: Facebook asks the person only for what is new.
func (facebook) AllowStats(ctx context.Context, k Keys, key string) (token, error) {
	if key != facebookStatsKey {
		return token{}, errors.New("myna: Facebook has no numbers named " + key)
	}
	return facebookLogin(ctx, k, facebookScopes+","+facebookInsights)
}

type facebookTotal struct {
	Summary struct {
		Total int64 `json:"total_count"`
	} `json:"summary"`
}

// Count reads the Page's followers and each post's reactions, comments and shares, and with deep its views.
func (facebook) Count(ctx context.Context, access string, ids []string, deep bool) (Count, error) {
	c := Count{Posts: map[string]Numbers{}}
	var page struct {
		Followers int64 `json:"followers_count"`
	}
	if err := facebookDo(ctx, http.MethodGet, facebookGraph("/me?fields=followers_count"), access, nil, &page); err != nil {
		return c, err
	}
	c.Totals = Totals{Followers: page.Followers}
	var missed error
	for _, id := range ids {
		var r struct {
			Reactions facebookTotal `json:"reactions"`
			Likes     facebookTotal `json:"likes"`
			Comments  facebookTotal `json:"comments"`
			Shares    struct {
				Count int64 `json:"count"`
			} `json:"shares"`
		}
		if strings.HasPrefix(id, facebookStory) {
			continue
		}
		fields := "likes.summary(total_count).limit(0),comments.summary(total_count).limit(0)"
		if facebookPost(id) {
			fields = "reactions.summary(total_count).limit(0),comments.summary(total_count).limit(0),shares"
		}
		err := facebookDo(ctx, http.MethodGet, facebookGraph("/"+url.PathEscape(id)+"?fields="+url.QueryEscape(fields)), access, nil, &r)
		var ae *web.APIError
		switch {
		case errors.As(err, &ae) && ae.Status < 500 && ae.Reason != "access_token_invalid" && !facebookDenied(ae):
			missed = err
			continue
		case err != nil:
			return c, err
		}
		n := Numbers{Likes: r.Reactions.Summary.Total + r.Likes.Summary.Total, Comments: r.Comments.Summary.Total, Reposts: r.Shares.Count}
		if deep {
			// a post whose views could not be read keeps its last reading rather than a 0
			if n.Views, err = facebookViews(ctx, access, id); err != nil {
				missed = err
				continue
			}
		}
		c.Posts[id] = n
	}
	if missed != nil {
		c.Note = "Some posts could not be read: " + plain(missed)
	}
	return c, nil
}

// facebookViews reads a post's views from Insights: a Reel counts its plays, a video its views.
func facebookViews(ctx context.Context, access, id string) (int64, error) {
	metrics := []string{"/video_insights?metric=blue_reels_play_count", "/video_insights?metric=total_video_views"}
	if facebookPost(id) {
		metrics = []string{"/insights?metric=post_media_view"}
	}
	var last error
	for _, m := range metrics {
		var r struct {
			Data []struct {
				Values []struct {
					Value json.Number `json:"value"`
				} `json:"values"`
			} `json:"data"`
		}
		if last = facebookDo(ctx, http.MethodGet, facebookGraph("/"+url.PathEscape(id)+m), access, nil, &r); last != nil {
			continue
		}
		if len(r.Data) > 0 && len(r.Data[0].Values) > 0 {
			return r.Data[0].Values[0].Value.Int64()
		}
		last = errors.New("myna: Facebook gave no views for it")
	}
	return 0, last
}

// facebookGone is the reason of an answer about an object that does not exist, or that the login cannot see.
const facebookGone = "100/33"

// facebookReasons says Facebook's errors in plain words, by code, or code and subcode.
var facebookReasons = map[string]string{
	"368":    "Facebook blocked this for now as against its rules. Check the Page's notifications on Facebook, then retry later.",
	"506":    "Facebook refused it as a copy of a post the Page just made. Change the text and retry.",
	"100/33": "Facebook could not find it. It may have been deleted.",
}

// facebookDo calls the Graph API with the token in a header, and keeps the query, which can hold a secret, out of
// any error.
func facebookDo(ctx context.Context, method, endpoint, access string, form url.Values, out any) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return errors.New("myna: Myna could not build the Facebook request")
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
	if err := facebookError(resp); err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func facebookError(resp *http.Response) error {
	if resp.StatusCode/100 == 2 {
		return nil
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return web.HTTPError(resp)
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	var body struct {
		Error struct {
			Code    int    `json:"code"`
			Subcode int    `json:"error_subcode"`
			Message string `json:"message"`
			User    string `json:"error_user_msg"`
		} `json:"error"`
	}
	json.Unmarshal(b, &body)
	code, sub := body.Error.Code, body.Error.Subcode
	switch {
	case code == 4, code == 17, code == 32, code == 341, code == 613, code >= 80001 && code <= 80014:
		return &web.RateLimitError{Wait: time.Hour}
	}
	reason := strconv.Itoa(code)
	switch {
	case code == 190:
		reason = "access_token_invalid"
	case code == 0:
		reason = ""
	case sub != 0:
		reason += "/" + strconv.Itoa(sub)
	}
	e := web.NewAPIError(resp.StatusCode, reason, strings.TrimSpace(string(b)))
	switch {
	case facebookReasons[reason] != "":
		e.Message = facebookReasons[reason]
	case facebookReasons[strconv.Itoa(code)] != "":
		e.Message = facebookReasons[strconv.Itoa(code)]
	case code == 190 || resp.StatusCode == http.StatusUnauthorized:
		e.Message = "Facebook refused the login. Reconnect Facebook Pages in Accounts, then retry."
	case code == 10 || code >= 200 && code < 300 || resp.StatusCode == http.StatusForbidden:
		e.Message = "Facebook did not allow it. Check that your Meta app has the Page permissions and that you let Myna post on this Page, then reconnect Facebook Pages."
	case resp.StatusCode < 500:
		e.Message = "Facebook refused it."
		if why := strings.TrimSpace(cmp.Or(body.Error.User, body.Error.Message)); why != "" {
			e.Message = "Facebook refused it: " + strings.TrimSuffix(why, ".") + "."
		}
	}
	return e
}

// facebookDenied is a refusal for a missing permission, which says something about the whole account.
func facebookDenied(ae *web.APIError) bool {
	code, _, _ := strings.Cut(ae.Reason, "/")
	n, err := strconv.Atoi(code)
	return err == nil && (n == 10 || n >= 200 && n < 300)
}
