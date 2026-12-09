// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/ciranda-dev/myna/internal/oauth"
	"github.com/ciranda-dev/myna/internal/web"
)

var (
	tiktokAuthURL = "https://www.tiktok.com/v2/auth/authorize/"
	tiktokAPI     = "https://open.tiktokapis.com"
)

const tiktokScopes = "user.info.basic,video.upload,video.publish"

// tiktokPort is fixed because the redirect URI is registered in advance in TikTok's portal, one exact address.
const tiktokPort = 53918

var tiktokPoll = 5 * time.Second

var tiktokDescription = Description{
	ID:       "tiktok",
	Name:     "TikTok",
	Keys:     []string{"Client key", "Client secret"},
	SetupURL: "https://developers.tiktok.com/apps/",
	Setup: []string{
		"Open TikTok for Developers and create an app.",
		"Add Login Kit for Desktop with exactly this redirect URI: http://127.0.0.1:53918/callback/",
		"Add Content Posting API, turn on Direct Post in its settings, and add the scopes user.info.basic, video.upload and video.publish.",
		"In Sandbox, add your TikTok account as a target user. Copy the Client key and Client secret here.",
		"Until TikTok audits your app, it only posts to private TikTok accounts and every post stays visible only to you. Submit the app for TikTok's audit to post publicly.",
	},
	Media:       []string{"video"},
	Hashtags:    true,
	MaxBytes:    4 << 30,
	ChunkSize:   32 << 20,
	Types:       []string{"video/mp4", "video/quicktime", "video/webm"},
	Body:        Limit{Max: 2200, UTF16: true},
	Schedule:    ScheduleApp,
	LateOK:      true,
	Links:       true,
	LinkExample: "https://www.tiktok.com/@username/video/7000000000000000000",
	Action:      "post it on TikTok",
	Refreshes:   true,
	Note: "Post now publishes on TikTok with the choices below. Save as draft sends the video to your TikTok inbox, " +
		"where you add the caption and settings in the TikTok app. A follow-up needs a public post: a private post or a draft has no link.",
	Creator: true,
	Fields: []Field{
		{Key: "mode", Label: "How to send", Type: "select", Default: "post", API: "post/publish/video/init or post/publish/inbox/video/init",
			Options: []Option{{Value: "post", Label: "Post now"}, {Value: "draft", Label: "Save as draft"}}},
		{Key: "privacy_level", Label: "Who can view this video", Type: "select", Options: tiktokPrivacy, Dynamic: true, Max: 32,
			Required: true, When: "mode=post", API: "post_info.privacy_level",
			Help: "Until TikTok audits your developer app, TikTok keeps every post visible only to you."},
		{Key: "allow_comment", Label: "Allow comments", Type: "toggle", When: "mode=post", API: "post_info.disable_comment"},
		{Key: "allow_duet", Label: "Allow Duet", Type: "toggle", When: "mode=post", API: "post_info.disable_duet"},
		{Key: "allow_stitch", Label: "Allow Stitch", Type: "toggle", When: "mode=post", API: "post_info.disable_stitch"},
		{Key: "disclose", Label: "Disclose video content", Type: "toggle", When: "mode=post", API: "post_info.brand_organic_toggle, brand_content_toggle",
			Help: "Turn on to disclose that this video promotes goods or services in exchange for something of value. It could promote yourself, a third party, or both."},
		{Key: "brand_organic", Label: "Your brand", Type: "toggle", When: "mode=post,disclose=true", API: "post_info.brand_organic_toggle",
			Help: "You are promoting yourself or your own business."},
		{Key: "brand_content", Label: "Branded content", Type: "toggle", When: "mode=post,disclose=true", API: "post_info.brand_content_toggle",
			Off: "privacy_level=SELF_ONLY", OffWhy: "Branded content visibility cannot be set to private.",
			Help: "You are promoting another brand or a third party.",
			Notes: []Hint{
				{When: "brand_organic=true,brand_content=false", Text: "Your video will be labeled as 'Promotional content'"},
				{When: "brand_content=true", Text: "Your video will be labeled as 'Paid partnership'"},
				{When: "brand_organic=false,brand_content=false", Text: "You need to indicate if your content promotes yourself, a third party, or both.", Stop: true},
			}},
		{Key: "is_aigc", Label: "AI-generated content", Type: "toggle", When: "mode=post", API: "post_info.is_aigc",
			Help: "TikTok adds the label \"Creator labeled as AI-generated\"."},
		{Key: "cover_ms", Label: "Cover frame (ms)", Type: "number", Advanced: true, When: "mode=post", API: "post_info.video_cover_timestamp_ms",
			Help: "The moment of the video used as its cover, in milliseconds from the start. Empty: the first frame."},
	},
	Notices: []Hint{
		{When: "mode=post,brand_content=false", Text: "By posting, you agree to TikTok's Music Usage Confirmation.",
			Links: []HintLink{{Text: "Music Usage Confirmation", URL: tiktokMusicPolicy}}},
		{When: "mode=post,brand_content=true", Text: "By posting, you agree to TikTok's Branded Content Policy and Music Usage Confirmation.",
			Links: []HintLink{{Text: "Branded Content Policy", URL: tiktokBrandPolicy}, {Text: "Music Usage Confirmation", URL: tiktokMusicPolicy}}},
		{When: "mode=post", Text: "After it is sent, TikTok can take a few minutes to show it on your profile."},
		{When: "mode=draft", Text: "It goes to your TikTok inbox. Open TikTok to add the caption and post it."},
	},
}

type tiktok struct{}

func (tiktok) Describe() Description { return tiktokDescription }

func (tiktok) Login(ctx context.Context, k Keys) (token, error) {
	return tiktokLogin(ctx, k, tiktokScopes)
}

func tiktokLogin(ctx context.Context, k Keys, scope string) (token, error) {
	code, redirect, verifier, err := browserLogin(ctx, tiktokPort, "/callback/", func(redirect, state, verifier string) string {
		return tiktokAuthURL + "?" + url.Values{
			"client_key":            {k.ClientID},
			"response_type":         {"code"},
			"scope":                 {scope},
			"redirect_uri":          {redirect},
			"state":                 {state},
			"code_challenge":        {oauth.ChallengeHex(verifier)},
			"code_challenge_method": {"S256"},
		}.Encode()
	})
	if err != nil {
		return token{}, err
	}
	var t token
	err = web.PostForm(ctx, tiktokAPI+"/v2/oauth/token/", url.Values{
		"client_key":    {k.ClientID},
		"client_secret": {k.Secret},
		"code":          {code},
		"grant_type":    {"authorization_code"},
		"redirect_uri":  {redirect},
		"code_verifier": {verifier},
	}, &t)
	if err == nil && t.Refresh == "" {
		err = errors.New("myna: TikTok gave no refresh token")
	}
	return t, err
}

// Refresh gets a new refresh token each time; the caller keeps it.
func (tiktok) Refresh(ctx context.Context, k Keys, refresh string) (token, error) {
	var t token
	err := web.PostForm(ctx, tiktokAPI+"/v2/oauth/token/", url.Values{
		"client_key":    {k.ClientID},
		"client_secret": {k.Secret},
		"grant_type":    {"refresh_token"},
		"refresh_token": {refresh},
	}, &t)
	if err == nil && t.Access == "" {
		err = errors.New("myna: TikTok refused the refresh")
	}
	return t, err
}

// Revoke needs an access token, so it refreshes first.
func (p tiktok) Revoke(ctx context.Context, k Keys, refresh string) {
	if t, err := p.Refresh(ctx, k, refresh); err == nil {
		web.PostForm(ctx, tiktokAPI+"/v2/oauth/revoke/", url.Values{"client_key": {k.ClientID}, "client_secret": {k.Secret}, "token": {t.Access}}, nil)
	}
}

type tiktokError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e tiktokError) err() error {
	if e.Code == "" || e.Code == "ok" {
		return nil
	}
	return web.NewAPIError(0, e.Code, e.Code+": "+e.Message)
}

func (tiktok) Profile(ctx context.Context, access string) (Profile, error) {
	var r struct {
		Data struct {
			User struct {
				OpenID string `json:"open_id"`
				Name   string `json:"display_name"`
				Avatar string `json:"avatar_url"`
			} `json:"user"`
		} `json:"data"`
		Error tiktokError `json:"error"`
	}
	if err := web.GetJSON(ctx, tiktokAPI+"/v2/user/info/?fields=open_id,display_name,avatar_url", access, &r); err != nil {
		return Profile{}, err
	}
	u := r.Data.User
	return Profile{ExternalID: u.OpenID, Name: u.Name, Photo: u.Avatar}, r.Error.err()
}

var errTikTokDraft = errors.New("myna: TikTok's API cannot change or delete a post. Do it in the TikTok app")

func (tiktok) Live(_ context.Context, _, id string) (bool, string, error) {
	if id == "" {
		return false, "", errors.New("myna: TikTok gives a link only to public posts. A private post or a draft has none")
	}
	return true, "", nil
}

func (tiktok) SetSchedule(context.Context, string, string, time.Time, string) error {
	return errTikTokDraft
}

func (tiktok) Delete(context.Context, string, string) error { return errTikTokDraft }

func (tiktok) Publish(ctx context.Context, j Job) (Result, error) {
	access, err := j.Access(ctx)
	if err != nil {
		return Result{}, err
	}
	// posts made before Direct Post have no mode and stay drafts
	if optString(j.Options, "mode") == "post" {
		return tiktokPost(ctx, access, j)
	}
	publishID, err := tiktokSend(ctx, access, j, nil)
	if err != nil {
		return Result{}, err
	}
	j.Processing()
	st, err := tiktokWait(ctx, access, publishID)
	if err != nil {
		return Result{}, err
	}
	if st.Data.Status == "PUBLISH_COMPLETE" {
		return Result{Status: StatusPublished}, nil
	}
	return Result{Status: StatusDraft, Note: "In your TikTok inbox. Open TikTok on your phone to add the caption and post it."}, nil
}

// tiktokChunks follows TikTok's rules: up to 64 MB in one chunk, otherwise chunks of 5 to 64 MB with the trailing
// bytes added to the last one, which stays under 128 MB (count is the size divided by the chunk, rounded down).
func tiktokChunks(size int64) (chunk, count int64) {
	if size <= 64_000_000 {
		return size, 1
	}
	return tiktokDescription.ChunkSize, size / tiktokDescription.ChunkSize
}

// tiktokSend sends the video to the drafts, or posts it with post (post_info). It continues an upload whose session
// (valid an hour) is still open, from the chunk after the bytes TikTok has.
func tiktokSend(ctx context.Context, access string, j Job, post map[string]any) (string, error) {
	m := j.Media[0]
	if m.Type != "video/mp4" && m.Type != "video/quicktime" && m.Type != "video/webm" {
		return "", errors.New("myna: TikTok takes MP4, MOV or WebM videos")
	}
	f, err := os.Open(m.Path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", err
	}
	size := fi.Size()
	chunk, count := tiktokChunks(size)
	se, first := j.Session, int64(0)
	if se != nil {
		st, err := tiktokStatus(ctx, access, se.ID)
		switch {
		case err != nil:
			return "", err
		case st.Data.Status == "PROCESSING_UPLOAD":
			first = min(st.Data.UploadedBytes/chunk, count-1)
		case st.Data.Status != "FAILED":
			return se.ID, nil
		default:
			se = nil
		}
	}
	if se == nil {
		var r struct {
			Data struct {
				PublishID string `json:"publish_id"`
				UploadURL string `json:"upload_url"`
			} `json:"data"`
			Error tiktokError `json:"error"`
		}
		endpoint := "/v2/post/publish/inbox/video/init/"
		body := map[string]any{"source_info": map[string]any{"source": "FILE_UPLOAD", "video_size": size, "chunk_size": chunk, "total_chunk_count": count}}
		if post != nil {
			endpoint, body["post_info"] = "/v2/post/publish/video/init/", post
		}
		err = web.SendJSON(ctx, http.MethodPost, tiktokAPI+endpoint, access, body, &r)
		if err == nil {
			err = r.Error.err()
		}
		if err != nil {
			return "", err
		}
		se = &Session{URL: r.Data.UploadURL, ID: r.Data.PublishID, ExpiresAt: time.Now().Add(55 * time.Minute)}
		j.SaveSession(se)
	}
	for i := first; i < count; i++ {
		start := i * chunk
		n := chunk
		if i == count-1 {
			n = size - start
		}
		for try := 1; ; try++ {
			err := tiktokChunkPut(ctx, se.URL, f, m.Type, start, n, size)
			var ae *web.APIError
			if err == nil {
				break
			}
			if try >= 5 || ctx.Err() != nil || errors.As(err, &ae) && ae.Status < 500 {
				return "", err
			}
			if err := backoff(ctx, try); err != nil {
				return "", err
			}
		}
		j.Progress(start+n, size)
	}
	return se.ID, nil
}

type tiktokState struct {
	Data struct {
		Status        string  `json:"status"`
		FailReason    string  `json:"fail_reason"`
		UploadedBytes int64   `json:"uploaded_bytes"`
		PostIDs       []int64 `json:"publicaly_available_post_id"`
	} `json:"data"`
	Error tiktokError `json:"error"`
}

func tiktokStatus(ctx context.Context, access, publishID string) (tiktokState, error) {
	var r tiktokState
	err := web.SendJSON(ctx, http.MethodPost, tiktokAPI+"/v2/post/publish/status/fetch/", access, map[string]string{"publish_id": publishID}, &r)
	if err == nil {
		err = r.Error.err()
	}
	return r, err
}

func tiktokChunkPut(ctx context.Context, upload string, f *os.File, kind string, start, n, size int64) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, upload, io.NewSectionReader(f, start, n))
	if err != nil {
		return err
	}
	req.ContentLength = n
	req.Header.Set("Content-Type", kind)
	req.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, start+n-1, size))
	resp, err := web.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return web.HTTPError(resp)
}

func tiktokWait(ctx context.Context, access, publishID string) (tiktokState, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	for {
		r, err := tiktokStatus(ctx, access, publishID)
		if err != nil {
			return r, fmt.Errorf("%w (%v)", errMaybePosted, err)
		}
		switch r.Data.Status {
		case "SEND_TO_USER_INBOX", "PUBLISH_COMPLETE":
			return r, nil
		case "FAILED":
			return r, web.NewAPIError(0, r.Data.FailReason, "FAILED: "+r.Data.FailReason)
		}
		select {
		case <-ctx.Done():
			return r, fmt.Errorf("%w (TikTok was still processing it after 15 minutes)", errMaybePosted)
		case <-time.After(tiktokPoll):
		}
	}
}
