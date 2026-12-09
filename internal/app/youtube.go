// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/ciranda-dev/myna/internal/media"
	"github.com/ciranda-dev/myna/internal/oauth"
	"github.com/ciranda-dev/myna/internal/web"
	"github.com/wailsapp/wails/v3/pkg/application"
)

var (
	googleAuthURL   = "https://accounts.google.com/o/oauth2/v2/auth"
	googleTokenURL  = "https://oauth2.googleapis.com/token"
	googleRevokeURL = "https://oauth2.googleapis.com/revoke"
	youtubeAPI      = "https://www.googleapis.com/youtube/v3"
	youtubeUpload   = "https://www.googleapis.com/upload/youtube/v3"
)

// force-ssl is what playlists, thumbnails and changing a scheduled video need besides the upload.
const youtubeScopes = "https://www.googleapis.com/auth/youtube.upload https://www.googleapis.com/auth/youtube.force-ssl"

var youtubeDescription = Description{
	ID:       "youtube",
	Name:     "YouTube",
	Keys:     []string{"Client ID", "Client secret"},
	SetupURL: "https://console.cloud.google.com/",
	Setup: []string{
		"Open Google Cloud Console and create a project.",
		"In APIs & Services, enable \"YouTube Data API v3\".",
		"In OAuth consent screen, pick External, add your Google account as a test user, then publish the app (In production) so the login does not expire every 7 days.",
		"In Credentials, create an OAuth client ID of type \"Desktop app\" and copy its Client ID and Client secret here.",
	},
	Media:       []string{"video"},
	MaxBytes:    256 << 30,
	ChunkSize:   32 << 20,
	Title:       Limit{Max: 100, Required: true},
	Body:        Limit{Max: 5000, Bytes: true},
	Forbidden:   "<>",
	Schedule:    ScheduleNative,
	Action:      "upload it to YouTube",
	Refreshes:   true,
	Links:       true,
	LinkExample: "https://youtu.be/xxxxxxxxxxx",
	Fields: []Field{
		{Key: "privacyStatus", Label: "Visibility", Type: "select", Default: "public", API: "status.privacyStatus",
			Options: []Option{{Value: "public", Label: "Public"}, {Value: "unlisted", Label: "Unlisted"}, {Value: "private", Label: "Private", Private: true}},
			Help:    "A scheduled video is uploaded as private and YouTube makes it public at the time."},
		{Key: "tags", Label: "Tags", Type: "tags", Max: 500, From: "tags", API: "snippet.tags"},
		{Key: "categoryId", Label: "Category", Type: "select", Default: "22", API: "snippet.categoryId", Options: []Option{
			{Value: "1", Label: "Film & Animation"}, {Value: "2", Label: "Autos & Vehicles"}, {Value: "10", Label: "Music"},
			{Value: "15", Label: "Pets & Animals"}, {Value: "17", Label: "Sports"}, {Value: "19", Label: "Travel & Events"},
			{Value: "20", Label: "Gaming"}, {Value: "22", Label: "People & Blogs"}, {Value: "23", Label: "Comedy"},
			{Value: "24", Label: "Entertainment"}, {Value: "25", Label: "News & Politics"}, {Value: "26", Label: "Howto & Style"},
			{Value: "27", Label: "Education"}, {Value: "28", Label: "Science & Technology"}, {Value: "29", Label: "Nonprofits & Activism"},
		}},
		{Key: "selfDeclaredMadeForKids", Label: "Made for kids", Type: "toggle", Default: false, API: "status.selfDeclaredMadeForKids"},
		{Key: "containsSyntheticMedia", Label: "Altered or synthetic content", Type: "toggle", Default: false, API: "status.containsSyntheticMedia",
			Help: "Realistic content made or changed with AI or other tools."},
		{Key: "thumbnail", Label: "Thumbnail", Type: "image", Max: 2 << 20, Accept: []string{"image/jpeg", "image/png"}, API: "thumbnails.set",
			Help: "JPEG or PNG up to 2 MB, 1280x720 is best. Custom thumbnails need a verified channel."},
		{Key: "playlistId", Label: "Playlist", Type: "select", Dynamic: true, Max: 64, API: "playlistItems.insert snippet.playlistId"},
		{Key: "notifySubscribers", Label: "Notify subscribers", Type: "toggle", Default: true, Advanced: true, API: "notifySubscribers"},
		{Key: "hasPaidProductPlacement", Label: "Paid promotion", Type: "toggle", Default: false, Advanced: true,
			API: "paidProductPlacementDetails.hasPaidProductPlacement"},
		{Key: "defaultLanguage", Label: "Title and description language", Type: "select", Dynamic: true, Max: 35, Advanced: true,
			From: "language", API: "snippet.defaultLanguage"},
		{Key: "defaultAudioLanguage", Label: "Audio language", Type: "select", Dynamic: true, Max: 35, Advanced: true,
			From: "language", API: "snippet.defaultAudioLanguage"},
		{Key: "license", Label: "License", Type: "select", Default: "youtube", Advanced: true, API: "status.license",
			Options: []Option{{Value: "youtube", Label: "Standard YouTube License"}, {Value: "creativeCommon", Label: "Creative Commons, Attribution"}}},
		{Key: "embeddable", Label: "Allow embedding", Type: "toggle", Default: true, Advanced: true, API: "status.embeddable"},
		{Key: "publicStatsViewable", Label: "Show the number of likes", Type: "toggle", Default: true, Advanced: true, API: "status.publicStatsViewable"},
		{Key: "recordingDate", Label: "Recording date", Type: "datetime", Advanced: true, API: "recordingDetails.recordingDate"},
	},
}

type youtube struct{}

func (youtube) Describe() Description { return youtubeDescription }

// loginWait is how long a login in the browser may take before Myna stops waiting.
var loginWait = 5 * time.Minute

var openBrowser = func(url string) {
	if app := application.Get(); app != nil {
		app.Browser.OpenURL(url)
	}
}

func browserLogin(ctx context.Context, port int, path string, authURL func(redirect, state, verifier string) string) (code, redirect, verifier string, err error) {
	lb, err := oauth.ListenPort(port, path)
	if err != nil {
		return "", "", "", err
	}
	defer lb.Close()
	verifier, state := oauth.Verifier(), oauth.State()
	openLogin(ctx, authURL(lb.RedirectURI(), state, verifier))
	wctx, cancel := context.WithTimeout(ctx, loginWait)
	defer cancel()
	code, err = lb.Wait(wctx, state)
	var pe *oauth.ProviderError
	switch {
	case errors.As(err, &pe) && pe.Code == "access_denied":
		err = codeErr("login_refused", "the permission was not given in the browser, so nothing changed")
	case errors.As(err, &pe):
		err = codeErr("login_refused", "the login was refused in the browser: "+cmp.Or(pe.Description, pe.Code))
	case ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded):
		err = codeErr("login_timeout", "the browser did not finish the login in time, so nothing changed. Try again")
	}
	return code, lb.RedirectURI(), verifier, err
}

func (youtube) Login(ctx context.Context, k Keys) (token, error) {
	return googleLogin(ctx, k, url.Values{"scope": {youtubeScopes}})
}

// AllowStats asks for the Analytics scopes on top of what the login has: Google keeps the scopes granted before.
func (youtube) AllowStats(ctx context.Context, k Keys, key string) (token, error) {
	if key != youtubeAnalyticsKey {
		return token{}, errors.New("myna: YouTube has no numbers named " + key)
	}
	return googleLogin(ctx, k, url.Values{"scope": {youtubeAnalyticsScopes}, "include_granted_scopes": {"true"}})
}

func googleLogin(ctx context.Context, k Keys, extra url.Values) (token, error) {
	code, redirect, verifier, err := browserLogin(ctx, 0, "/", func(redirect, state, verifier string) string {
		q := url.Values{
			"client_id":             {k.ClientID},
			"redirect_uri":          {redirect},
			"response_type":         {"code"},
			"state":                 {state},
			"code_challenge":        {oauth.ChallengeS256(verifier)},
			"code_challenge_method": {"S256"},
			"access_type":           {"offline"},
			"prompt":                {"select_account consent"},
		}
		for key, v := range extra {
			q[key] = v
		}
		return googleAuthURL + "?" + q.Encode()
	})
	if err != nil {
		return token{}, err
	}
	var t token
	err = web.PostForm(ctx, googleTokenURL, url.Values{
		"client_id":     {k.ClientID},
		"client_secret": {k.Secret},
		"code":          {code},
		"code_verifier": {verifier},
		"grant_type":    {"authorization_code"},
		"redirect_uri":  {redirect},
	}, &t)
	if err == nil && t.Refresh == "" {
		err = errors.New("myna: Google gave no refresh token")
	}
	return t, err
}

func (youtube) Refresh(ctx context.Context, k Keys, refresh string) (token, error) {
	var t token
	err := web.PostForm(ctx, googleTokenURL, url.Values{
		"client_id":     {k.ClientID},
		"client_secret": {k.Secret},
		"refresh_token": {refresh},
		"grant_type":    {"refresh_token"},
	}, &t)
	return t, err
}

func (youtube) Revoke(ctx context.Context, _ Keys, refresh string) {
	web.PostForm(ctx, googleRevokeURL, url.Values{"token": {refresh}}, nil)
}

func (youtube) Profile(ctx context.Context, access string) (Profile, error) {
	var r struct {
		Items []struct {
			ID      string `json:"id"`
			Snippet struct {
				Title      string `json:"title"`
				Thumbnails struct {
					Default struct {
						URL string `json:"url"`
					} `json:"default"`
				} `json:"thumbnails"`
			} `json:"snippet"`
		} `json:"items"`
	}
	if err := web.GetJSON(ctx, youtubeAPI+"/channels?part=snippet&mine=true", access, &r); err != nil {
		return Profile{}, err
	}
	if len(r.Items) == 0 {
		return Profile{}, errors.New("myna: this Google account has no YouTube channel")
	}
	it := r.Items[0]
	return Profile{ExternalID: it.ID, Name: it.Snippet.Title, Photo: it.Snippet.Thumbnails.Default.URL}, nil
}

func (youtube) Choices(ctx context.Context, access, key string) ([]Option, error) {
	var out []Option
	switch key {
	case "playlistId":
		page := ""
		for {
			var r struct {
				Next  string `json:"nextPageToken"`
				Items []struct {
					ID      string `json:"id"`
					Snippet struct {
						Title string `json:"title"`
					} `json:"snippet"`
				} `json:"items"`
			}
			q := url.Values{"part": {"snippet"}, "mine": {"true"}, "maxResults": {"50"}, "pageToken": {page}}
			if err := web.GetJSON(ctx, youtubeAPI+"/playlists?"+q.Encode(), access, &r); err != nil {
				return nil, err
			}
			for _, it := range r.Items {
				out = append(out, Option{Value: it.ID, Label: it.Snippet.Title})
			}
			if page = r.Next; page == "" || len(out) >= 1000 {
				return out, nil
			}
		}
	case "defaultLanguage", "defaultAudioLanguage":
		var r struct {
			Items []struct {
				Snippet struct {
					HL   string `json:"hl"`
					Name string `json:"name"`
				} `json:"snippet"`
			} `json:"items"`
		}
		if err := web.GetJSON(ctx, youtubeAPI+"/i18nLanguages?part=snippet&hl=en", access, &r); err != nil {
			return nil, err
		}
		for _, it := range r.Items {
			out = append(out, Option{Value: it.Snippet.HL, Label: it.Snippet.Name})
		}
		return out, nil
	}
	return nil, errors.New("myna: YouTube has no list for " + key)
}

func (youtube) Publish(ctx context.Context, j Job) (Result, error) {
	o := j.Options
	privacy := optString(o, "privacyStatus")
	status := map[string]any{
		"privacyStatus":           privacy,
		"selfDeclaredMadeForKids": optBool(o, "selfDeclaredMadeForKids"),
		"containsSyntheticMedia":  optBool(o, "containsSyntheticMedia"),
		"license":                 optString(o, "license"),
		"embeddable":              optBool(o, "embeddable"),
		"publicStatsViewable":     optBool(o, "publicStatsViewable"),
	}
	if j.ScheduleAt != nil {
		privacy = "private"
		status["privacyStatus"], status["publishAt"] = privacy, j.ScheduleAt.UTC().Format(time.RFC3339)
	}
	snippet := map[string]any{"title": j.Title, "description": j.Description, "categoryId": optString(o, "categoryId")}
	if tags, _ := asList(o["tags"]); len(tags) > 0 {
		snippet["tags"] = tags
	} else if len(j.Tags) > 0 {
		snippet["tags"] = j.Tags
	}
	for _, k := range []string{"defaultLanguage", "defaultAudioLanguage"} {
		if lang := cmp.Or(optString(o, k), j.Language); lang != "" {
			snippet[k] = lang
		}
	}
	meta := map[string]any{
		"snippet":                     snippet,
		"status":                      status,
		"paidProductPlacementDetails": map[string]any{"hasPaidProductPlacement": optBool(o, "hasPaidProductPlacement")},
	}
	q := url.Values{"uploadType": {"resumable"}, "part": {"snippet,status,paidProductPlacementDetails"}}
	if d := optString(o, "recordingDate"); d != "" {
		meta["recordingDetails"] = map[string]any{"recordingDate": d}
		q.Set("part", q.Get("part")+",recordingDetails")
	}
	if !optBool(o, "notifySubscribers") {
		q.Set("notifySubscribers", "false")
	}
	v, err := youtubeSend(ctx, j, q, meta)
	if err != nil {
		return Result{}, err
	}
	j.SaveSession(nil)
	res := Result{Status: StatusPublished, ExternalID: v.ID, URL: "https://youtu.be/" + v.ID}
	var notes []string
	j.Processing()
	if err := youtubeProcessed(ctx, j.Access, v.ID); err != nil {
		var ae *web.APIError
		if errors.As(err, &ae) && ae.Status == 0 {
			return Result{}, err
		}
		notes = append(notes, "Myna could not see YouTube finish processing it: "+plain(err))
	}
	switch {
	case j.ScheduleAt != nil:
		res.Status = StatusScheduled
	case v.Status.PrivacyStatus != "" && v.Status.PrivacyStatus != privacy:
		notes = append(notes, "YouTube made it "+v.Status.PrivacyStatus+". Check your channel's settings.")
	case privacy != "public":
		notes = append(notes, strings.ToUpper(privacy[:1])+privacy[1:]+".")
	}
	thumb, list := optString(o, "thumbnail"), optString(o, "playlistId")
	access, err := j.Access(ctx)
	if err != nil && (thumb != "" || list != "") {
		notes = append(notes, "The thumbnail and playlist were not set: "+strings.TrimPrefix(err.Error(), "myna: "))
		thumb, list = "", ""
	}
	if thumb != "" {
		if err := youtubeThumbnail(ctx, access, v.ID, thumb); err != nil {
			notes = append(notes, "The thumbnail was not set: "+strings.TrimPrefix(err.Error(), "myna: "))
		}
	}
	if list != "" {
		item := map[string]any{"snippet": map[string]any{"playlistId": list, "resourceId": map[string]any{"kind": "youtube#video", "videoId": v.ID}}}
		if err := web.SendJSON(ctx, http.MethodPost, youtubeAPI+"/playlistItems?part=snippet", access, item, nil); err != nil {
			notes = append(notes, "It was not added to the playlist: "+err.Error())
		}
	}
	res.Note = strings.Join(notes, " ")
	return res, nil
}

func youtubeThumbnail(ctx context.Context, access, id, path string) error {
	m, err := media.Info(path)
	if err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, youtubeUpload+"/thumbnails/set?uploadType=media&videoId="+url.QueryEscape(id), f)
	if err != nil {
		return err
	}
	req.ContentLength = m.Size
	req.Header.Set("Authorization", "Bearer "+access)
	req.Header.Set("Content-Type", m.Type)
	resp, err := web.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	err = web.HTTPError(resp)
	if ae, ok := err.(*web.APIError); ok && ae.Status == http.StatusForbidden {
		ae.Message = "Custom thumbnails need a verified channel. Verify it at youtube.com/verify, then add the thumbnail in YouTube Studio."
	}
	return err
}

var youtubePoll = 15 * time.Second

var youtubeRejections = map[string]string{
	"duplicate":                "YouTube rejected it as a duplicate of a video already on the channel.",
	"copyright":                "YouTube rejected it for copyright.",
	"claim":                    "YouTube rejected it because of a copyright claim.",
	"length":                   "YouTube rejected it as too long. Verify the channel to upload videos over 15 minutes.",
	"termsOfUse":               "YouTube rejected it for breaking its terms of use.",
	"inappropriate":            "YouTube rejected it as inappropriate.",
	"uploaderAccountSuspended": "YouTube rejected it: the channel is suspended.",
	"codec":                    "YouTube could not read the video's codec.",
	"conversion":               "YouTube could not convert the video.",
	"emptyFile":                "YouTube got an empty file.",
	"invalidFile":              "YouTube could not read the file.",
	"tooSmall":                 "YouTube found the file too small.",
}

// youtubeProcessed waits up to 20 minutes for YouTube to process the upload, and returns why it refused it.
// A refusal is a web.APIError with no HTTP status.
func youtubeProcessed(ctx context.Context, access func(context.Context) (string, error), id string) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	for {
		tok, err := access(ctx)
		if err != nil {
			return err
		}
		var r struct {
			Items []struct {
				Status struct {
					UploadStatus    string `json:"uploadStatus"`
					FailureReason   string `json:"failureReason"`
					RejectionReason string `json:"rejectionReason"`
				} `json:"status"`
			} `json:"items"`
		}
		if err := web.GetJSON(ctx, youtubeAPI+"/videos?part=status&id="+url.QueryEscape(id), tok, &r); err != nil {
			return err
		}
		if len(r.Items) == 0 {
			return errors.New("myna: the video is no longer on YouTube")
		}
		st := r.Items[0].Status
		reason := st.RejectionReason + st.FailureReason
		switch st.UploadStatus {
		case "uploaded":
		case "failed", "rejected", "deleted":
			e := web.NewAPIError(0, reason, st.UploadStatus+": "+reason)
			e.Message = cmp.Or(youtubeRejections[reason], "YouTube refused the video ("+cmp.Or(reason, st.UploadStatus)+").")
			return e
		default:
			return nil
		}
		select {
		case <-ctx.Done():
			return errors.New("myna: YouTube is still processing it")
		case <-time.After(youtubePoll):
		}
	}
}

type youtubeThumbnails struct {
	Default  struct{ URL string } `json:"default"`
	Medium   struct{ URL string } `json:"medium"`
	High     struct{ URL string } `json:"high"`
	Standard struct{ URL string } `json:"standard"`
	Maxres   struct{ URL string } `json:"maxres"`
}

func (th youtubeThumbnails) best() string {
	return cmp.Or(th.Maxres.URL, th.Standard.URL, th.High.URL, th.Medium.URL, th.Default.URL)
}

func (youtube) Live(ctx context.Context, access, id string) (bool, string, error) {
	var r struct {
		Items []struct {
			Snippet struct {
				Thumbnails youtubeThumbnails `json:"thumbnails"`
			} `json:"snippet"`
			Status struct {
				PrivacyStatus string `json:"privacyStatus"`
				UploadStatus  string `json:"uploadStatus"`
			} `json:"status"`
			ProcessingDetails struct {
				ProcessingStatus string `json:"processingStatus"`
			} `json:"processingDetails"`
		} `json:"items"`
	}
	if err := web.GetJSON(ctx, youtubeAPI+"/videos?part=snippet,status,processingDetails&id="+url.QueryEscape(id), access, &r); err != nil {
		return false, "", err
	}
	if len(r.Items) == 0 {
		return false, "", errors.New("myna: the video is no longer on YouTube")
	}
	it := r.Items[0]
	processed := it.ProcessingDetails.ProcessingStatus == "succeeded" ||
		it.ProcessingDetails.ProcessingStatus == "" && it.Status.UploadStatus == "processed"
	return it.Status.PrivacyStatus != "private" && processed, it.Snippet.Thumbnails.best(), nil
}

// SetSchedule sends the whole status back, as videos.update clears what it is not given.
func (youtube) SetSchedule(ctx context.Context, access, id string, at time.Time, privacy string) error {
	var r struct {
		Items []struct {
			Status map[string]any `json:"status"`
		} `json:"items"`
	}
	if err := web.GetJSON(ctx, youtubeAPI+"/videos?part=status&id="+url.QueryEscape(id), access, &r); err != nil {
		return err
	}
	if len(r.Items) == 0 {
		return errors.New("myna: the video is no longer on YouTube")
	}
	st := r.Items[0].Status
	for _, k := range []string{"uploadStatus", "failureReason", "rejectionReason", "madeForKids"} {
		delete(st, k)
	}
	st["privacyStatus"] = privacy
	delete(st, "publishAt")
	if !at.IsZero() {
		st["publishAt"] = at.UTC().Format(time.RFC3339)
	}
	return web.SendJSON(ctx, http.MethodPut, youtubeAPI+"/videos?part=status", access, map[string]any{"id": id, "status": st}, nil)
}

func (youtube) Delete(ctx context.Context, access, id string) error {
	return web.SendJSON(ctx, http.MethodDelete, youtubeAPI+"/videos?id="+url.QueryEscape(id), access, nil, nil)
}

type youtubeVideo struct {
	ID     string `json:"id"`
	Status struct {
		PrivacyStatus string `json:"privacyStatus"`
	} `json:"status"`
}

// youtubeSend uploads the video in chunks. A session saved by a cut upload (Google keeps it a week) continues
// from the bytes YouTube already has.
func youtubeSend(ctx context.Context, j Job, q url.Values, meta map[string]any) (*youtubeVideo, error) {
	f, err := os.Open(j.Media[0].Path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := fi.Size()
	tok, err := j.Access(ctx)
	if err != nil {
		return nil, err
	}
	var session string
	var off int64
	if j.Session != nil {
		v, next, err := youtubeChunkPut(ctx, tok, j.Session.URL, nil, 0, 0, size)
		var ae *web.APIError
		switch {
		case err == nil && v != nil:
			j.Progress(size, size)
			return v, nil
		case err == nil:
			session, off = j.Session.URL, next
		case !errors.As(err, &ae) || ae.Status != http.StatusNotFound && ae.Status != http.StatusGone:
			// the upload may be complete: a new session would put the video on YouTube twice
			return nil, err
		}
	}
	if session == "" {
		if session, err = youtubeSession(ctx, tok, q, meta, size); err != nil {
			return nil, err
		}
		j.SaveSession(&Session{URL: session, ExpiresAt: time.Now().Add(6 * 24 * time.Hour)})
	}
	chunk, wins, fails := youtubeDescription.ChunkSize, 0, 0
	for {
		if tok, err = j.Access(ctx); err != nil {
			return nil, err
		}
		n := min(chunk, size-off)
		v, next, err := youtubeChunkPut(ctx, tok, session, f, off, n, size)
		switch {
		case err == nil && v != nil:
			j.Progress(size, size)
			return v, nil
		case err == nil:
			off, fails = next, 0
			if wins++; wins >= 3 && chunk < youtubeDescription.ChunkSize {
				chunk, wins = chunk*2, 0
			}
			j.Progress(off, size)
		case ctx.Err() != nil:
			return nil, ctx.Err()
		default:
			var rl *web.RateLimitError
			var ae *web.APIError
			if errors.As(err, &rl) || errors.As(err, &ae) && ae.Status < 500 {
				return nil, err
			}
			if fails++; fails > 5 {
				if off+n == size {
					return nil, fmt.Errorf("%w (%w)", errMaybePosted, err)
				}
				return nil, err
			}
			// a slow or flaky link gets smaller chunks, which grow back after three that go through
			chunk, wins = max(chunk/2, 1<<20), 0
			if err := backoff(ctx, fails); err != nil {
				return nil, err
			}
			if v, next, err = youtubeChunkPut(ctx, tok, session, nil, 0, 0, size); err == nil {
				if v != nil {
					j.Progress(size, size)
					return v, nil
				}
				off = next
			}
		}
	}
}

func youtubeSession(ctx context.Context, access string, q url.Values, meta map[string]any, size int64) (string, error) {
	body, err := json.Marshal(meta)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, youtubeUpload+"/videos?"+q.Encode(), bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+access)
	req.Header.Set("Content-Type", "application/json; charset=UTF-8")
	req.Header.Set("X-Upload-Content-Length", strconv.FormatInt(size, 10))
	req.Header.Set("X-Upload-Content-Type", "video/*")
	resp, err := web.Client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if err := web.HTTPError(resp); err != nil {
		return "", err
	}
	if resp.Header.Get("Location") == "" {
		return "", errors.New("myna: YouTube gave no upload session")
	}
	return resp.Header.Get("Location"), nil
}

// youtubeChunkPut sends n bytes from off, or asks how much YouTube has when r is nil. It returns the video when
// the upload is complete, or the next offset.
func youtubeChunkPut(ctx context.Context, access, session string, r io.ReaderAt, off, n, size int64) (*youtubeVideo, int64, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	var body io.Reader
	rng := fmt.Sprintf("bytes */%d", size)
	if r != nil {
		body, rng = io.NewSectionReader(r, off, n), fmt.Sprintf("bytes %d-%d/%d", off, off+n-1, size)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, session, body)
	if err != nil {
		return nil, 0, err
	}
	req.ContentLength = n
	req.Header.Set("Authorization", "Bearer "+access)
	req.Header.Set("Content-Range", rng)
	resp, err := web.Client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode/100 == 2:
		var v youtubeVideo
		return &v, 0, json.NewDecoder(resp.Body).Decode(&v)
	case resp.StatusCode == 308:
		next, err := nextOffset(resp.Header.Get("Range"))
		return nil, next, err
	}
	return nil, 0, web.HTTPError(resp)
}

// nextOffset reads the Range header of a 308 answer ("bytes=0-N").
func nextOffset(rng string) (int64, error) {
	if rng == "" {
		return 0, nil
	}
	last, ok := strings.CutPrefix(rng, "bytes=0-")
	n, err := strconv.ParseInt(last, 10, 64)
	if !ok || err != nil || n < 0 {
		return 0, fmt.Errorf("myna: unexpected Range %q", rng)
	}
	return n + 1, nil
}
