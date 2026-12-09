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
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ciranda-dev/myna/internal/oauth"
	"github.com/ciranda-dev/myna/internal/web"
)

var (
	linkedinAuthURL  = "https://www.linkedin.com/oauth/v2/authorization"
	linkedinTokenURL = "https://www.linkedin.com/oauth/v2/accessToken"
	linkedinAPI      = "https://api.linkedin.com"
)

const (
	linkedinScopes      = "openid profile w_member_social"
	linkedinPagesScopes = "rw_organization_admin w_organization_social"
	linkedinVersion     = "202611"
	linkedinCallback    = "/linkedin/callback"
)

// LinkedIn only accepts redirect URLs registered in advance, so the login always comes back to this port.
var linkedinPort = 53917

var linkedinPoll = 5 * time.Second

var linkedinDescription = Description{
	ID:       "linkedin",
	Name:     "LinkedIn",
	Keys:     []string{"Client ID", "Primary Client Secret"},
	SetupURL: "https://www.linkedin.com/developers/apps/new",
	Setup: []string{
		"Have a LinkedIn Company Page: LinkedIn links every app to one. Create one first if you have none.",
		"Open LinkedIn Developers and create an app with your Company Page, a logo and the legal terms accepted.",
		"In Products, add \"Share on LinkedIn\" and \"Sign In with LinkedIn using OpenID Connect\".",
		"In Auth, under Authorized redirect URLs for your app, add exactly http://127.0.0.1:53917/linkedin/callback",
		"In Auth, copy the Client ID and the Primary Client Secret here.",
	},
	Media:       []string{"video", "image"},
	Text:        true,
	Hashtags:    true,
	MaxBytes:    5 << 30,
	Types:       []string{"video/mp4", "image/jpeg", "image/png"},
	Pictures:    20,
	MinSeconds:  3,
	MaxSeconds:  30 * 60,
	ChunkSize:   4 << 20,
	Body:        Limit{Max: 3000},
	Schedule:    ScheduleApp,
	Action:      "post it on LinkedIn",
	Links:       true,
	LinkExample: "https://www.linkedin.com/feed/update/urn:li:share:7000000000000000000/",
	Note: "LinkedIn logins last 60 days and do not renew on their own: Myna asks you to reconnect before they end. " +
		"The login comes back to this computer on port 53917. Videos are MP4 of 3 seconds to 30 minutes; pictures are JPEG or PNG, up to 20 in a post.",
	Fields: []Field{
		{Key: "visibility", Label: "Visibility", Type: "select", Default: "PUBLIC", API: "visibility",
			Options: []Option{{Value: "PUBLIC", Label: "Anyone"}, {Value: "CONNECTIONS", Label: "Connections only", Private: true}}},
		{Key: "videoTitle", Label: "Video title", Type: "text", From: "title", API: "content.media.title",
			Help: "Shown with a video. Empty uses the post's title."},
		{Key: "thumbnail", Label: "Video thumbnail", Type: "image", Accept: []string{"image/jpeg", "image/png"},
			API: "videos initializeUpload uploadThumbnail"},
		{Key: "isReshareDisabledByAuthor", Label: "Turn off reposts", Type: "toggle", Default: false, Advanced: true,
			API: "isReshareDisabledByAuthor"},
	},
}

// The Community Management API, which posts as a page, must be the only product of its app, so pages are a
// second platform with their own keys.
var linkedinPagesDescription = func() Description {
	d := linkedinDescription
	d.ID, d.Name, d.Action = "linkedin-pages", "LinkedIn Pages", "post it on your LinkedIn Page"
	d.Setup = []string{
		"Be an administrator of the LinkedIn Page you want to post as.",
		"Open LinkedIn Developers and create a second app, only for pages, with your Company Page, a logo and the legal terms accepted.",
		"In Products, request \"Community Management API\" and add no other product: LinkedIn reviews the request and gives it only to an app without other products.",
		"In Auth, under Authorized redirect URLs for your app, add exactly http://127.0.0.1:53917/linkedin/callback",
		"Once LinkedIn approves it, copy the Client ID and the Primary Client Secret here.",
	}
	d.Note = "Connecting adds every LinkedIn Page you administer, one account each: remove the ones you do not want. " +
		"Logins last 60 days and do not renew on their own: Myna asks you to reconnect before they end. " +
		"The login comes back to this computer on port 53917. Videos are MP4 of 3 seconds to 30 minutes; pictures are JPEG or PNG, up to 20 in a post. " +
		"Until LinkedIn moves the app to its Standard tier, it allows 500 calls a day for the app and 100 for each person."
	d.Fields = slices.DeleteFunc(slices.Clone(d.Fields), func(f Field) bool { return f.Key == "visibility" })
	return d
}()

const linkedinPagesRefused = "LinkedIn has not approved page posting for this app yet. Once it approves the Community Management API, reconnect LinkedIn Pages. If it did, check that you are still an administrator of the page."

var errNoPages = errors.New("myna: this LinkedIn member administers no LinkedIn Page. Ask a super admin of the page to make you an administrator, then connect again.")

// linkedin posts as the person, or with pages as the LinkedIn Pages the person administers.
type linkedin struct{ pages bool }

func (l linkedin) Describe() Description {
	if l.pages {
		return linkedinPagesDescription
	}
	return linkedinDescription
}

// Login uses the client secret: LinkedIn turns on PKCE for native apps only on request.
func (l linkedin) Login(ctx context.Context, k Keys) (token, error) {
	scope := linkedinScopes
	if l.pages {
		scope = linkedinPagesScopes
	}
	lb, err := oauth.ListenPort(linkedinPort, linkedinCallback)
	if oauth.PortInUse(err) {
		return token{}, fmt.Errorf("myna: Myna finishes the LinkedIn login on port %d, which another app is using. Close that app and try again.", linkedinPort)
	}
	if err != nil {
		return token{}, err
	}
	defer lb.Close()
	state := oauth.State()
	openLogin(ctx, linkedinAuthURL+"?"+url.Values{
		"response_type": {"code"},
		"client_id":     {k.ClientID},
		"redirect_uri":  {lb.RedirectURI()},
		"state":         {state},
		"scope":         {scope},
	}.Encode())
	wctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	code, err := lb.Wait(wctx, state)
	if l.pages && err != nil && strings.Contains(err.Error(), "unauthorized_scope") {
		return token{}, errors.New("myna: " + linkedinPagesRefused)
	}
	if err != nil {
		return token{}, err
	}
	var t token
	err = web.PostForm(ctx, linkedinTokenURL, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"client_id":     {k.ClientID},
		"client_secret": {k.Secret},
		"redirect_uri":  {lb.RedirectURI()},
	}, &t)
	if err == nil && t.Access == "" {
		err = errors.New("myna: LinkedIn gave no access token")
	}
	return t, err
}

var errLinkedInNoRefresh = errors.New("myna: LinkedIn logins do not renew. Reconnect LinkedIn.")

func (linkedin) Refresh(context.Context, Keys, string) (token, error) {
	return token{}, errLinkedInNoRefresh
}

// Revoke does nothing on LinkedIn: its API has no revoke for standard apps, and forgetting the token is all Myna can do.
func (linkedin) Revoke(context.Context, Keys, string) {}

func (l linkedin) Profile(ctx context.Context, access string) (Profile, error) {
	if l.pages {
		pages, err := linkedinPages(ctx, access)
		if err != nil {
			return Profile{}, err
		}
		return pages[0], nil
	}
	var r struct {
		Sub     string `json:"sub"`
		Name    string `json:"name"`
		Picture string `json:"picture"`
	}
	if _, err := linkedinDo(ctx, http.MethodGet, linkedinAPI+"/v2/userinfo", access, nil, &r); err != nil {
		return Profile{}, err
	}
	if r.Sub == "" {
		return Profile{}, errors.New("myna: LinkedIn did not say who logged in")
	}
	return Profile{ExternalID: r.Sub, Name: r.Name, Photo: r.Picture}, nil
}

var errLinkedInNoChange = errors.New("myna: LinkedIn posts cannot be scheduled or changed through its API")

func (linkedin) Choices(context.Context, string, string) ([]Option, error) {
	return nil, errors.New("myna: LinkedIn has no lists")
}

// Live is true at once: a LinkedIn post is public when it is created.
func (linkedin) Live(context.Context, string, string) (bool, string, error) { return true, "", nil }

func (linkedin) SetSchedule(context.Context, string, string, time.Time, string) error {
	return errLinkedInNoChange
}

func (l linkedin) Delete(ctx context.Context, access, id string) error {
	_, err := linkedinDo(ctx, http.MethodDelete, linkedinAPI+"/rest/posts/"+url.PathEscape(id), access, nil, nil)
	if l.pages {
		return linkedinPagesError(err)
	}
	return err
}

// linkedinPages lists the pages the person administers, each with its name, logo and who authorized it.
func linkedinPages(ctx context.Context, access string) ([]Profile, error) {
	var out []Profile
	for start := 0; ; start += 100 {
		var r struct {
			Elements []struct {
				Organization       string `json:"organization"`
				OrganizationTarget string `json:"organizationTarget"`
				RoleAssignee       string `json:"roleAssignee"`
			} `json:"elements"`
		}
		q := url.Values{"q": {"roleAssignee"}, "role": {"ADMINISTRATOR"}, "state": {"APPROVED"}, "start": {strconv.Itoa(start)}, "count": {"100"}}
		if _, err := linkedinDo(ctx, http.MethodGet, linkedinAPI+"/rest/organizationAcls?"+q.Encode(), access, nil, &r); err != nil {
			return nil, linkedinPagesError(err)
		}
		for _, e := range r.Elements {
			id, ok := strings.CutPrefix(cmp.Or(e.Organization, e.OrganizationTarget), "urn:li:organization:")
			if !ok {
				continue
			}
			var o struct {
				Name string `json:"localizedName"`
				Logo struct {
					Original string `json:"original"`
				} `json:"logoV2"`
			}
			if _, err := linkedinDo(ctx, http.MethodGet, linkedinAPI+"/rest/organizations/"+url.PathEscape(id), access, nil, &o); err != nil {
				return nil, linkedinPagesError(err)
			}
			p := Profile{ExternalID: id, Name: cmp.Or(o.Name, "LinkedIn Page "+id), AuthorizedBy: e.RoleAssignee}
			// the logo is a nicety: without it the page still posts
			if asset, ok := strings.CutPrefix(o.Logo.Original, "urn:li:digitalmediaAsset:"); ok {
				var img struct {
					URL string `json:"downloadUrl"`
				}
				if _, err := linkedinDo(ctx, http.MethodGet, linkedinAPI+"/rest/images/urn:li:image:"+url.PathEscape(asset), access, nil, &img); err == nil {
					p.Photo = img.URL
				}
			}
			out = append(out, p)
		}
		if len(r.Elements) < 100 {
			break
		}
	}
	if len(out) == 0 {
		return nil, errNoPages
	}
	return out, nil
}

// linkedinPagesError says what a refusal means for a page: mostly, that LinkedIn has not approved the app yet.
func linkedinPagesError(err error) error {
	var ae *web.APIError
	switch {
	case !errors.As(err, &ae):
	case ae.Status == http.StatusForbidden:
		ae.Message = linkedinPagesRefused
	case ae.Status == http.StatusUnauthorized:
		ae.Message = "LinkedIn refused the login. Reconnect LinkedIn Pages in Accounts, then retry."
	}
	return err
}

func (l linkedin) Publish(ctx context.Context, j Job) (_ Result, err error) {
	access, err := j.Access(ctx)
	if err != nil {
		return Result{}, err
	}
	var author string
	if l.pages {
		defer func() { err = linkedinPagesError(err) }()
		if j.Owner == "" {
			return Result{}, errors.New("myna: Myna does not know this page. Reconnect LinkedIn Pages.")
		}
		author = "urn:li:organization:" + j.Owner
	} else {
		me, err := (linkedin{}).Profile(ctx, access)
		if err != nil {
			return Result{}, err
		}
		author = "urn:li:person:" + me.ExternalID
	}
	post := map[string]any{
		"author":     author,
		"commentary": littleText(j.Description),
		"visibility": cmp.Or(optString(j.Options, "visibility"), "PUBLIC"),
		"distribution": map[string]any{
			"feedDistribution":               "MAIN_FEED",
			"targetEntities":                 []any{},
			"thirdPartyDistributionChannels": []any{},
		},
		"lifecycleState":            "PUBLISHED",
		"isReshareDisabledByAuthor": optBool(j.Options, "isReshareDisabledByAuthor"),
	}
	var notes []string
	switch {
	case j.Link != nil:
		article := map[string]any{"source": j.Link.URL, "title": j.Link.Title}
		if j.Link.Description != "" {
			article["description"] = j.Link.Description
		}
		if j.Link.Thumbnail == "" {
			notes = append(notes, "The link card has no picture: the post it shares has none.")
		} else if img, err := linkedinThumbnail(ctx, access, author, j.Link.Thumbnail); err != nil {
			notes = append(notes, "The link card has no picture: "+plain(err))
		} else {
			article["thumbnail"] = img
		}
		post["content"] = map[string]any{"article": article}
	case len(j.Media) > 0 && j.Media[0].Kind == "video":
		video, note, err := linkedinVideo(ctx, access, author, j)
		if err != nil {
			return Result{}, err
		}
		if note != "" {
			notes = append(notes, note)
		}
		post["content"] = map[string]any{"media": map[string]any{"id": video, "title": cmp.Or(optString(j.Options, "videoTitle"), j.Title)}}
	case len(j.Media) > 0:
		if len(j.Media) > 20 {
			return Result{}, errors.New("myna: a LinkedIn post takes up to 20 pictures")
		}
		var images []map[string]any
		var sent int64
		total := int64(0)
		for _, m := range j.Media {
			total += m.Size
		}
		for _, m := range j.Media {
			if m.Type != "image/jpeg" && m.Type != "image/png" && m.Type != "image/gif" {
				return Result{}, errors.New("myna: LinkedIn takes JPEG, PNG or GIF pictures")
			}
			b, err := os.ReadFile(m.Path)
			if err != nil {
				return Result{}, err
			}
			id, err := linkedinImage(ctx, access, author, b)
			if err != nil {
				return Result{}, err
			}
			images = append(images, map[string]any{"id": id})
			sent += m.Size
			j.Progress(sent, total)
		}
		if len(images) == 1 {
			post["content"] = map[string]any{"media": images[0]}
		} else {
			post["content"] = map[string]any{"multiImage": map[string]any{"images": images}}
		}
	}
	if j.Processing != nil {
		j.Processing()
	}
	h, err := linkedinDo(ctx, http.MethodPost, linkedinAPI+"/rest/posts", access, post, nil)
	var ae *web.APIError
	var rl *web.RateLimitError
	switch {
	case errors.As(err, &rl), errors.As(err, &ae) && ae.Status < 500:
		return Result{}, err
	case err != nil:
		return Result{}, fmt.Errorf("%w (%w)", errMaybePosted, err)
	}
	id := h.Get("X-RestLi-Id")
	if id == "" {
		return Result{}, fmt.Errorf("%w (LinkedIn gave no post ID)", errMaybePosted)
	}
	return Result{Status: StatusPublished, ExternalID: id, URL: "https://www.linkedin.com/feed/update/" + id + "/", Note: strings.Join(notes, " ")}, nil
}

// linkedinDo calls LinkedIn's versioned API and returns the answer's headers.
func linkedinDo(ctx context.Context, method, endpoint, access string, body, out any) (http.Header, error) {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		r = bytes.NewReader(b)
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, endpoint, r)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+access)
	req.Header.Set("Linkedin-Version", linkedinVersion)
	req.Header.Set("X-Restli-Protocol-Version", "2.0.0")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := web.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if err := linkedinError(resp); err != nil {
		return nil, err
	}
	if out != nil {
		return resp.Header, json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.Header, nil
}

func linkedinError(resp *http.Response) error {
	if resp.StatusCode/100 == 2 {
		return nil
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return web.HTTPError(resp)
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	var body struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	json.Unmarshal(b, &body)
	e := web.NewAPIError(resp.StatusCode, body.Code, strings.TrimSpace(string(b)))
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		e.Message = "LinkedIn refused the login. Reconnect LinkedIn in Accounts, then retry."
	case http.StatusForbidden:
		e.Message = "LinkedIn did not allow it. Check that your LinkedIn app has Share on LinkedIn, then reconnect LinkedIn."
	case http.StatusUnprocessableEntity:
		e.Message = "LinkedIn could not process the post. The details are in the history."
	case http.StatusUpgradeRequired:
		e.Message = "LinkedIn no longer accepts the API version " + linkedinVersion + " that this Myna uses. Update Myna."
	}
	return e
}

var littleReserved = regexp.MustCompile(`[|{}@\[\]()<>#\\*_~]`)

var hashtag = regexp.MustCompile(`#([\p{L}\p{N}]+)`)

// littleText escapes what LinkedIn reserves in a commentary, keeping hashtags as its hashtag template.
func littleText(s string) string {
	var b strings.Builder
	for len(s) > 0 {
		loc := hashtag.FindStringSubmatchIndex(s)
		if loc == nil {
			b.WriteString(littleReserved.ReplaceAllString(s, `\$0`))
			break
		}
		b.WriteString(littleReserved.ReplaceAllString(s[:loc[0]], `\$0`))
		b.WriteString(`{hashtag|\#|` + s[loc[2]:loc[3]] + "}")
		s = s[loc[1]:]
	}
	return b.String()
}

func linkedinImage(ctx context.Context, access, author string, b []byte) (string, error) {
	var r struct {
		Value struct {
			UploadURL string `json:"uploadUrl"`
			Image     string `json:"image"`
		} `json:"value"`
	}
	if _, err := linkedinDo(ctx, http.MethodPost, linkedinAPI+"/rest/images?action=initializeUpload", access,
		map[string]any{"initializeUploadRequest": map[string]any{"owner": author}}, &r); err != nil {
		return "", err
	}
	_, err := linkedinPut(ctx, r.Value.UploadURL, access, nil, bytes.NewReader(b), int64(len(b)))
	return r.Value.Image, err
}

// linkedinPut uploads bytes and returns the ETag. Only the image upload takes the token.
func linkedinPut(ctx context.Context, upload, access string, header http.Header, body io.Reader, n int64) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, upload, body)
	if err != nil {
		return "", err
	}
	req.ContentLength = n
	req.Header.Set("Content-Type", "application/octet-stream")
	if access != "" {
		req.Header.Set("Authorization", "Bearer "+access)
	}
	for k, v := range header {
		req.Header[k] = v
	}
	resp, err := web.Client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return resp.Header.Get("ETag"), linkedinError(resp)
}

// thumbClient fetches the picture of a shared link: https only, also after a redirect.
var thumbClient = &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
	if req.URL.Scheme != "https" || len(via) >= 5 {
		return errors.New("the picture moved to an address Myna does not follow")
	}
	return nil
}}

const maxThumbnail = 5 << 20

// linkedinThumbnail copies the picture of the shared post to LinkedIn, for the link card.
func linkedinThumbnail(ctx context.Context, access, author, src string) (string, error) {
	b, _, err := fetchPicture(ctx, src)
	if err != nil {
		return "", err
	}
	img, err := linkedinImage(ctx, access, author, b)
	if err != nil {
		return "", fmt.Errorf("myna: LinkedIn did not take the picture (%s)", plain(err))
	}
	return img, nil
}

// fetchPicture downloads the picture of a shared post, for a link card: https only, a JPEG, PNG or GIF up to 5 MB.
func fetchPicture(ctx context.Context, src string) ([]byte, string, error) {
	u, err := url.Parse(src)
	if err != nil || u.Scheme != "https" {
		return nil, "", errors.New("myna: the picture is not at an https address")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src, nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := thumbClient.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("myna: the picture could not be downloaded (%v)", err)
	}
	defer resp.Body.Close()
	kind, _, _ := strings.Cut(resp.Header.Get("Content-Type"), ";")
	switch {
	case resp.StatusCode != http.StatusOK:
		return nil, "", fmt.Errorf("myna: the picture could not be downloaded (%d)", resp.StatusCode)
	case kind != "image/jpeg" && kind != "image/png" && kind != "image/gif":
		return nil, "", errors.New("myna: the picture is not a JPEG, PNG or GIF")
	case resp.ContentLength > maxThumbnail:
		return nil, "", errors.New("myna: the picture is over 5 MB")
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxThumbnail+1))
	if err != nil {
		return nil, "", fmt.Errorf("myna: the picture could not be downloaded (%v)", err)
	}
	if len(b) > maxThumbnail {
		return nil, "", errors.New("myna: the picture is over 5 MB")
	}
	return b, kind, nil
}

// linkedinVideo uploads the parts LinkedIn asks for, several at a time, then waits until the video is available.
func linkedinVideo(ctx context.Context, access, author string, j Job) (string, string, error) {
	m := j.Media[0]
	if m.Type != "video/mp4" {
		return "", "", errors.New("myna: LinkedIn takes MP4 videos")
	}
	f, err := os.Open(m.Path)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", "", err
	}
	size := fi.Size()
	thumb := optString(j.Options, "thumbnail")
	var r struct {
		Value struct {
			Video        string `json:"video"`
			UploadToken  string `json:"uploadToken"`
			ThumbnailURL string `json:"thumbnailUploadUrl"`
			Instructions []struct {
				UploadURL string `json:"uploadUrl"`
				FirstByte int64  `json:"firstByte"`
				LastByte  int64  `json:"lastByte"`
			} `json:"uploadInstructions"`
		} `json:"value"`
	}
	if _, err := linkedinDo(ctx, http.MethodPost, linkedinAPI+"/rest/videos?action=initializeUpload", access, map[string]any{
		"initializeUploadRequest": map[string]any{"owner": author, "fileSizeBytes": size, "uploadCaptions": false, "uploadThumbnail": thumb != ""},
	}, &r); err != nil {
		return "", "", err
	}
	parts := r.Value.Instructions
	if len(parts) == 0 {
		return "", "", errors.New("myna: LinkedIn gave no upload address")
	}
	etags := make([]string, len(parts))
	errs := make([]error, len(parts))
	var sent int64
	var mu sync.Mutex
	uctx, stop := context.WithCancel(ctx)
	defer stop()
	next := make(chan int)
	var wg sync.WaitGroup
	for range min(4, len(parts)) {
		wg.Go(func() {
			for i := range next {
				p := parts[i]
				n := p.LastByte - p.FirstByte + 1
				for try := 1; ; try++ {
					etags[i], errs[i] = linkedinPut(uctx, p.UploadURL, "", nil, io.NewSectionReader(f, p.FirstByte, n), n)
					var ae *web.APIError
					if errs[i] == nil || try >= 5 || uctx.Err() != nil || errors.As(errs[i], &ae) && ae.Status < 500 {
						break
					}
					if backoff(uctx, try) != nil {
						break
					}
				}
				if errs[i] != nil {
					stop()
					continue
				}
				mu.Lock()
				sent += n
				j.Progress(sent, size)
				mu.Unlock()
			}
		})
	}
	for i := range parts {
		if uctx.Err() != nil {
			break
		}
		next <- i
	}
	close(next)
	wg.Wait()
	var failed error
	for _, err := range errs {
		if err != nil && (failed == nil || errors.Is(failed, context.Canceled)) {
			failed = err
		}
	}
	if failed = cmp.Or(failed, ctx.Err()); failed != nil {
		return "", "", failed
	}
	note := ""
	if thumb != "" {
		if err := linkedinVideoThumbnail(ctx, r.Value.ThumbnailURL, thumb); err != nil {
			note = "The video thumbnail was not set: " + plain(err)
		}
	}
	if _, err := linkedinDo(ctx, http.MethodPost, linkedinAPI+"/rest/videos?action=finalizeUpload", access, map[string]any{
		"finalizeUploadRequest": map[string]any{"video": r.Value.Video, "uploadToken": r.Value.UploadToken, "uploadedPartIds": etags},
	}, nil); err != nil {
		return "", "", err
	}
	if j.Processing != nil {
		j.Processing()
	}
	if err := linkedinVideoReady(ctx, access, r.Value.Video); err != nil {
		var ae *web.APIError
		if errors.As(err, &ae) && ae.Status == http.StatusForbidden {
			return r.Value.Video, note, nil
		}
		return "", "", err
	}
	return r.Value.Video, note, nil
}

func linkedinVideoThumbnail(ctx context.Context, upload, path string) error {
	if upload == "" {
		return errors.New("myna: LinkedIn gave no address for the thumbnail")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	_, err = linkedinPut(ctx, upload, "", http.Header{"Media-Type-Family": {"STILLIMAGE"}}, f, fi.Size())
	return err
}

// linkedinVideoReady waits up to 20 minutes for LinkedIn to process the video, as a post needs it available.
func linkedinVideoReady(ctx context.Context, access, video string) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	for {
		var r struct {
			Status string `json:"status"`
			Reason string `json:"processingFailureReason"`
		}
		if _, err := linkedinDo(ctx, http.MethodGet, linkedinAPI+"/rest/videos/"+url.PathEscape(video), access, nil, &r); err != nil {
			return err
		}
		switch r.Status {
		case "AVAILABLE":
			return nil
		case "PROCESSING_FAILED":
			e := web.NewAPIError(0, r.Reason, "PROCESSING_FAILED: "+r.Reason)
			e.Message = "LinkedIn could not process the video (" + cmp.Or(r.Reason, "no reason given") + ")."
			return e
		}
		select {
		case <-ctx.Done():
			return errors.New("myna: LinkedIn was still processing the video after 20 minutes. Retry later.")
		case <-time.After(linkedinPoll):
		}
	}
}
