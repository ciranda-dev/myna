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
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"
	"golang.org/x/text/unicode/norm"

	"github.com/ciranda-dev/myna/internal/oauth"
	"github.com/ciranda-dev/myna/internal/web"
)

var (
	xAuthURL = "https://x.com/i/oauth2/authorize"
	xAPI     = "https://api.x.com"
)

const (
	xScopes   = "tweet.read tweet.write users.read media.write offline.access"
	xCallback = "/x/callback"
	xMaxText  = 280
	xMaxImage = 5_000_000
	xChunk    = 4 << 20
)

// X only accepts callback URLs registered in advance, so the login always comes back to this port.
var xPort = 53920

var xPoll = time.Second

const xCredits = "Your X developer account has no credits left. Add credits in the X Developer Console (console.x.com), then retry."

var xDescription = Description{
	ID:       "x",
	Name:     "X",
	Keys:     []string{"Client ID", "Client Secret"},
	SetupURL: "https://console.x.com",
	Setup: []string{
		"Open the X Developer Console and create an app. X charges for the API by use: buy a few dollars of credits there first.",
		"In the app's User authentication settings, turn on OAuth 2.0, choose the type \"Web App, Automated App or Bot\" and the permissions \"Read and write\".",
		"Add exactly this callback URL: http://127.0.0.1:53920/x/callback",
		"In Keys and tokens, copy the OAuth 2.0 Client ID and Client Secret here.",
	},
	Media:       []string{"video", "image"},
	Text:        true,
	Hashtags:    true,
	MaxBytes:    8 << 30,
	Types:       []string{"video/mp4", "video/quicktime", "image/jpeg", "image/png", "image/webp"},
	Pictures:    4,
	ChunkSize:   xChunk,
	Body:        Limit{Max: xMaxText, Weighted: true},
	Schedule:    ScheduleApp,
	Action:      "post it on X",
	Refreshes:   true,
	Links:       true,
	LinkExample: "https://x.com/i/status/1900000000000000000",
	LinkInText:  true,
	Note: "X charges your developer account for each call, from the credits you buy: about $0.015 for a post and $0.20 for a post with a link " +
		"(so a follow-up costs $0.20), $0.001 for each of your own posts Myna reads back ($0.005 when the account is not the one that owns the developer app), and $0.01 a day to read the account itself. " +
		"The first sync reads your latest posts once, up to 3,200; later ones read only new posts, and the numbers of the last 30 days. " +
		"A post has up to 280 characters (a link counts for 23, Chinese, Japanese, Korean and emoji for 2), one MP4 or MOV video up to 20 minutes and 512 MB (6 hours and 16 GB with X Premium), or up to 4 pictures. " +
		"The login comes back to this computer on port 53920.",
	Notices: []Hint{{Text: "Without X Premium, X takes videos up to 20 minutes and 512 MB."}},
	Fields: []Field{
		{Key: "reply_settings", Label: "Who can reply", Type: "select", Default: "everyone", API: "reply_settings",
			Options: []Option{{Value: "everyone", Label: "Everyone"}, {Value: "following", Label: "Accounts you follow"},
				{Value: "mentionedUsers", Label: "Only accounts you mention"}, {Value: "verified", Label: "Verified accounts"},
				{Value: "subscribers", Label: "Your subscribers"}}},
		{Key: "made_with_ai", Label: "Made with AI", Type: "toggle", Default: false, API: "made_with_ai",
			Help: "Tells people the video or pictures were made with AI."},
		{Key: "paid_partnership", Label: "Paid partnership", Type: "toggle", Default: false, Advanced: true, API: "paid_partnership",
			Help: "Tells people the post is paid for by a brand."},
	},
}

type xPlatform struct{}

func (xPlatform) Describe() Description { return xDescription }

func (xPlatform) Login(ctx context.Context, k Keys) (token, error) {
	code, redirect, verifier, err := browserLogin(ctx, xPort, xCallback, func(redirect, state, verifier string) string {
		return xAuthURL + "?" + url.Values{
			"response_type":         {"code"},
			"client_id":             {k.ClientID},
			"redirect_uri":          {redirect},
			"scope":                 {xScopes},
			"state":                 {state},
			"code_challenge":        {oauth.ChallengeS256(verifier)},
			"code_challenge_method": {"S256"},
		}.Encode()
	})
	if oauth.PortInUse(err) {
		return token{}, fmt.Errorf("myna: Myna finishes the X login on port %d, which another app is using. Close that app and try again.", xPort)
	}
	if err != nil {
		return token{}, err
	}
	t, err := xToken(ctx, k, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirect}, "code_verifier": {verifier}})
	if err == nil && t.Refresh == "" {
		err = errors.New("myna: X gave no refresh token. Check that the app's permissions are \"Read and write\" and connect again.")
	}
	return t, err
}

// Refresh gets a new refresh token each time and the old one stops working; the caller keeps the new one.
func (xPlatform) Refresh(ctx context.Context, k Keys, refresh string) (token, error) {
	t, err := xToken(ctx, k, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}})
	var ae *web.APIError
	if errors.As(err, &ae) && (ae.Status == http.StatusBadRequest || ae.Status == http.StatusUnauthorized) {
		return token{}, web.NewAPIError(ae.Status, "invalid_grant", ae.Raw)
	}
	return t, err
}

func (xPlatform) Revoke(ctx context.Context, k Keys, refresh string) {
	xForm(ctx, xAPI+"/2/oauth2/revoke", k, url.Values{"token": {refresh}, "token_type_hint": {"refresh_token"}}, nil)
}

func xToken(ctx context.Context, k Keys, form url.Values) (token, error) {
	var t token
	err := xForm(ctx, xAPI+"/2/oauth2/token", k, form, &t)
	if err == nil && t.Access == "" {
		err = errors.New("myna: X gave no access token")
	}
	return t, err
}

// xForm calls X's OAuth endpoints as a confidential client: the keys go in a Basic header.
func xForm(ctx context.Context, endpoint string, k Keys, form url.Values, out any) error {
	form.Set("client_id", k.ClientID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(url.QueryEscape(k.ClientID), url.QueryEscape(k.Secret))
	return xSend(req, out)
}

type xUser struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Username string `json:"username"`
	Photo    string `json:"profile_image_url"`
	Metrics  struct {
		Followers int64 `json:"followers_count"`
		Posts     int64 `json:"tweet_count"`
	} `json:"public_metrics"`
}

func xMe(ctx context.Context, access string) (xUser, error) {
	var r struct {
		Data xUser `json:"data"`
	}
	err := xDo(ctx, http.MethodGet, xAPI+"/2/users/me?user.fields=profile_image_url,public_metrics", access, nil, &r)
	if err == nil && r.Data.ID == "" {
		err = errors.New("myna: X did not say who logged in")
	}
	return r.Data, err
}

func (xPlatform) Profile(ctx context.Context, access string) (Profile, error) {
	u, err := xMe(ctx, access)
	if err != nil {
		return Profile{}, err
	}
	return Profile{ExternalID: u.ID, Name: cmp.Or(strings.TrimSpace(u.Name), "@"+u.Username), Photo: u.Photo}, nil
}

func (xPlatform) Choices(context.Context, string, string) ([]Option, error) {
	return nil, errors.New("myna: X has no lists")
}

func (xPlatform) SetSchedule(context.Context, string, string, time.Time, string) error {
	return errors.New("myna: X posts cannot be scheduled or changed after they are posted")
}

func (xPlatform) Delete(ctx context.Context, access, id string) error {
	return xDo(ctx, http.MethodDelete, xAPI+"/2/tweets/"+url.PathEscape(id), access, nil, nil)
}

// Live is true once the post exists; the picture is its video's or first picture's.
func (xPlatform) Live(ctx context.Context, access, id string) (bool, string, error) {
	q := url.Values{"expansions": {"attachments.media_keys"}, "media.fields": {"preview_image_url,url"}}
	var r struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
		Includes struct {
			Media []xMedia `json:"media"`
		} `json:"includes"`
	}
	if err := xDo(ctx, http.MethodGet, xAPI+"/2/tweets/"+url.PathEscape(id)+"?"+q.Encode(), access, nil, &r); err != nil {
		return false, "", err
	}
	if r.Data.ID == "" {
		return false, "", errors.New("myna: the post is no longer on X")
	}
	thumb := ""
	if len(r.Includes.Media) > 0 {
		thumb = r.Includes.Media[0].picture()
	}
	return true, thumb, nil
}

func (xPlatform) Publish(ctx context.Context, j Job) (Result, error) {
	text := strings.TrimSpace(j.Description)
	if n := xDescription.Body.length(text); n > xMaxText {
		return Result{}, fmt.Errorf("myna: The text counts %d characters and X takes %d", n, xMaxText)
	}
	post := map[string]any{}
	if text != "" {
		post["text"] = text
	}
	if v := optString(j.Options, "reply_settings"); v != "" && v != "everyone" {
		post["reply_settings"] = v
	}
	for _, k := range []string{"made_with_ai", "paid_partnership"} {
		if optBool(j.Options, k) {
			post[k] = true
		}
	}
	if j.Link == nil && len(j.Media) > 0 {
		ids, err := xUploadAll(ctx, j)
		if err != nil {
			return Result{}, err
		}
		post["media"] = map[string]any{"media_ids": ids}
	}
	if post["text"] == nil && post["media"] == nil {
		return Result{}, errors.New("myna: An X post needs text, a video or pictures")
	}
	// a long upload can outlive the login it started with
	access, err := j.Access(ctx)
	if err != nil {
		return Result{}, err
	}
	var r struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	err = xDo(ctx, http.MethodPost, xAPI+"/2/tweets", access, post, &r)
	var ae *web.APIError
	var rl *web.RateLimitError
	switch {
	case errors.As(err, &rl), errors.As(err, &ae) && ae.Status < 500:
		return Result{}, err
	case err != nil:
		return Result{}, fmt.Errorf("%w (%w)", errMaybePosted, err)
	case r.Data.ID == "":
		return Result{}, fmt.Errorf("%w (X gave no post ID)", errMaybePosted)
	}
	return Result{Status: StatusPublished, ExternalID: r.Data.ID, URL: "https://x.com/i/status/" + r.Data.ID}, nil
}

// xUploadAll sends the video, or each picture, and gives their media IDs in order.
func xUploadAll(ctx context.Context, j Job) ([]string, error) {
	if j.Media[0].Kind == "video" {
		if len(j.Media) > 1 {
			return nil, errors.New("myna: An X post takes one video")
		}
		m := j.Media[0]
		if m.Type != "video/mp4" && m.Type != "video/quicktime" {
			return nil, errors.New("myna: X takes MP4 and MOV videos")
		}
		f, err := os.Open(m.Path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		id, err := xUpload(ctx, j, f, m.Size, m.Type, "tweet_video", j.Progress)
		return []string{id}, err
	}
	if len(j.Media) > 4 {
		return nil, fmt.Errorf("myna: An X post takes up to 4 pictures and this one has %d", len(j.Media))
	}
	var total, sent int64
	for _, m := range j.Media {
		total += m.Size
	}
	var ids []string
	for _, m := range j.Media {
		b, err := os.ReadFile(m.Path)
		if err != nil {
			return nil, err
		}
		b, kind, err := blueskyFit(b, m.Type, xMaxImage)
		if err != nil {
			return nil, fmt.Errorf("myna: X takes pictures up to 5 MB and Myna could not make %s smaller. Make it smaller and retry", m.Name)
		}
		id, err := xUpload(ctx, j, bytes.NewReader(b), int64(len(b)), kind, "tweet_image", nil)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
		sent += m.Size
		if j.Progress != nil {
			j.Progress(sent, total)
		}
	}
	return ids, nil
}

// xUpload sends one file in parts of 4 MB (initialize, append, finalize), then waits while X processes it.
func xUpload(ctx context.Context, j Job, r io.Reader, size int64, kind, category string, progress func(sent, total int64)) (string, error) {
	access, err := j.Access(ctx)
	if err != nil {
		return "", err
	}
	var init struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	err = xDo(ctx, http.MethodPost, xAPI+"/2/media/upload/initialize", access,
		map[string]any{"media_type": kind, "total_bytes": size, "media_category": category}, &init)
	if err != nil {
		return "", err
	}
	id := init.Data.ID
	if id == "" {
		return "", errors.New("myna: X gave no media ID for the upload")
	}
	buf := make([]byte, xChunk)
	var sent int64
	for i := 0; sent < size; i++ {
		n, err := io.ReadFull(r, buf[:min(int64(xChunk), size-sent)])
		if err != nil {
			return "", err
		}
		if err := xAppend(ctx, j, id, i, buf[:n]); err != nil {
			return "", err
		}
		sent += int64(n)
		if progress != nil {
			progress(sent, size)
		}
	}
	if access, err = j.Access(ctx); err != nil {
		return "", err
	}
	var fin xUploadStatus
	if err := xDo(ctx, http.MethodPost, xAPI+"/2/media/upload/"+url.PathEscape(id)+"/finalize", access, nil, &fin); err != nil {
		return "", err
	}
	if fin.Data.Processing == nil {
		return id, nil
	}
	if j.Processing != nil && category == "tweet_video" {
		j.Processing()
	}
	return id, xProcessed(ctx, j, id, fin)
}

// xAppend sends one part, trying a part that failed on X's side or on the way up to 3 times.
func xAppend(ctx context.Context, j Job, id string, index int, part []byte) error {
	var err error
	for try := 0; try < 3; try++ {
		if try > 0 {
			if err := backoff(ctx, try); err != nil {
				return err
			}
		}
		var access string
		if access, err = j.Access(ctx); err != nil {
			return err
		}
		var body bytes.Buffer
		w := multipart.NewWriter(&body)
		w.WriteField("segment_index", strconv.Itoa(index))
		fw, _ := w.CreateFormFile("media", "part")
		fw.Write(part)
		w.Close()
		actx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		req, rerr := http.NewRequestWithContext(actx, http.MethodPost, xAPI+"/2/media/upload/"+url.PathEscape(id)+"/append", &body)
		if rerr != nil {
			cancel()
			return rerr
		}
		req.Header.Set("Authorization", "Bearer "+access)
		req.Header.Set("Content-Type", w.FormDataContentType())
		err = xSend(req, nil)
		cancel()
		var ae *web.APIError
		var rl *web.RateLimitError
		if err == nil || errors.As(err, &rl) || errors.As(err, &ae) && ae.Status < 500 || ctx.Err() != nil {
			return err
		}
	}
	return err
}

type xUploadStatus struct {
	Data struct {
		Processing *struct {
			State      string `json:"state"`
			CheckAfter int    `json:"check_after_secs"`
			Error      struct {
				Message string `json:"message"`
			} `json:"error"`
		} `json:"processing_info"`
	} `json:"data"`
}

// xProcessed waits up to 20 minutes for X to process a video, as X asks before it is attached to a post.
func xProcessed(ctx context.Context, j Job, id string, st xUploadStatus) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	for {
		p := st.Data.Processing
		switch {
		case p == nil || p.State == "succeeded":
			return nil
		case p.State == "failed":
			e := web.NewAPIError(0, "media_processing_failed", p.Error.Message)
			e.Message = "X could not process the file: " + cmp.Or(p.Error.Message, "it gave no reason") + "."
			return e
		}
		wait := max(time.Duration(p.CheckAfter)*xPoll, xPoll)
		select {
		case <-ctx.Done():
			return errors.New("myna: X was still processing the video after 20 minutes. Retry later")
		case <-time.After(wait):
		}
		access, err := j.Access(ctx)
		if err != nil {
			return err
		}
		q := url.Values{"command": {"STATUS"}, "media_id": {id}}
		if err := xDo(ctx, http.MethodGet, xAPI+"/2/media/upload?"+q.Encode(), access, nil, &st); err != nil {
			return err
		}
	}
}

type xMedia struct {
	Key      string `json:"media_key"`
	Type     string `json:"type"`
	Preview  string `json:"preview_image_url"`
	URL      string `json:"url"`
	Duration int64  `json:"duration_ms"`
}

func (m xMedia) picture() string { return cmp.Or(m.Preview, m.URL) }

// xLength counts the text as X does (its open twitter-text rules): in NFC, a link is 23, an emoji 2 however many
// code points it joins, Latin letters and common punctuation 1, every other character 2.
func xLength(s string) int {
	s = norm.NFC.String(s)
	n, at := 0, 0
	for _, l := range xLinks(s) {
		n += xWeight(s[at:l[0]]) + 23
		at = l[1]
	}
	return n + xWeight(s[at:])
}

func xWeight(s string) int {
	rs, n := []rune(s), 0
	for i := 0; i < len(rs); {
		j := xCluster(rs, i)
		if j-i > 1 || !xLight(rs[i]) {
			n += 2
		} else {
			n++
		}
		i = j
	}
	return n
}

func xLight(r rune) bool {
	return r <= 0x10ff || r >= 0x2000 && r <= 0x200d || r >= 0x2010 && r <= 0x201f || r >= 0x2032 && r <= 0x2037
}

// xCluster returns where the character at i ends, with what joins it into one emoji: a variation selector, a
// keycap, a skin tone, tag letters, another character after a zero-width joiner, or a second flag letter.
func xCluster(rs []rune, i int) int {
	flag := func(r rune) bool { return r >= 0x1f1e6 && r <= 0x1f1ff }
	if flag(rs[i]) {
		if i+1 < len(rs) && flag(rs[i+1]) {
			return i + 2
		}
		return i + 1
	}
	j := i + 1
	for j < len(rs) {
		switch r := rs[j]; {
		case r == 0xfe0f, r == 0x20e3, r >= 0x1f3fb && r <= 0x1f3ff, r >= 0xe0020 && r <= 0xe007f:
			j++
		case r == 0x200d && j+1 < len(rs) && !xLight(rs[i]):
			j += 2
		default:
			return j
		}
	}
	return j
}

// xURL finds what may be a link; xLinks keeps what twitter-text keeps. A bare domain counts too, in Latin letters
// only, and a path stops at a character other than Latin or Cyrillic.
var xURL = regexp.MustCompile(`(?i)(https?://)([\p{L}\p{N}_.-]+)((?::\d+)?(?:[/?#][\p{Latin}\p{Cyrillic}0-9!*';:=+,.$/%#\[\]\-\x{2013}_~&|@()?]*)?)` +
	`|()([a-z0-9_.\x{00c0}-\x{00d6}\x{00d8}-\x{00f6}\x{00f8}-\x{024f}\x{1e00}-\x{1eff}-]+\.[a-z0-9-]+)((?::\d+)?(?:[/?#][\p{Latin}\p{Cyrillic}0-9!*';:=+,.$/%#\[\]\-\x{2013}_~&|@()?]*)?)`)

// xLinks returns the start and end of each link in s.
func xLinks(s string) [][2]int {
	var out [][2]int
	for _, m := range xURL.FindAllStringSubmatchIndex(s, -1) {
		g := 2
		if m[2] < 0 {
			g = 8
		}
		start, protocol := m[0], m[g] < m[g+1]
		if prev, _ := utf8.DecodeLastRuneInString(s[:start]); start > 0 && (prev < 0x80 && (unicode.IsLetter(prev) || unicode.IsDigit(prev)) ||
			strings.ContainsRune("@＠$#＃", prev) || !protocol && strings.ContainsRune("-_./", prev)) {
			continue
		}
		labels := strings.Split(s[m[g+2]:m[g+3]], ".")
		k := len(labels)
		for k >= 2 && !xTLD(labels[k-1]) {
			k--
		}
		// an underscore may be in a subdomain, never in the name itself
		if k < 2 || strings.Contains(labels[k-2], "_") || slices.ContainsFunc(labels[:k], func(l string) bool { return !xLabel(l) }) {
			continue
		}
		end, rest := m[g+3], s[m[g+4]:m[g+5]]
		if k < len(labels) {
			end, rest = m[g+2]+len(strings.Join(labels[:k], ".")), ""
		} else {
			end += len(xTrimPath(rest))
		}
		tld := labels[k-1]
		if !protocol && k == 2 && len(tld) == 2 && !strings.EqualFold(tld, "co") && !strings.EqualFold(tld, "tv") && !strings.Contains(rest, "/") {
			continue
		}
		out = append(out, [2]int{start, end})
	}
	return out
}

func xTLD(l string) bool {
	a, err := idna.ToASCII(strings.ToLower(l))
	if err != nil || a == "" {
		return false
	}
	_, icann := publicsuffix.PublicSuffix(a)
	return icann
}

func xLabel(l string) bool {
	a, err := idna.ToASCII(l)
	return err == nil && a != "" && len(a) <= 63 && !strings.HasPrefix(a, "-") && !strings.HasSuffix(a, "-")
}

// xTrimPath drops what ends a sentence rather than a link: a period, a comma, a quote, an unmatched bracket.
func xTrimPath(p string) string {
	for p != "" {
		r, size := utf8.DecodeLastRuneInString(p)
		if r == ')' && strings.Count(p, "(") >= strings.Count(p, ")") || unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("=_#/+-&", r) {
			return p
		}
		p = p[:len(p)-size]
	}
	return p
}

func xDo(ctx context.Context, method, endpoint, access string, body, out any) error {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(b)
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, endpoint, r)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+access)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return xSend(req, out)
}

func xSend(req *http.Request, out any) error {
	resp, err := web.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := xError(resp); err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out)
}

// xError says X's answer in plain words. X answers with RFC 7807 problems, a list of errors or, on its OAuth
// endpoints, an OAuth error; a rate limit waits until x-rate-limit-reset.
func xError(resp *http.Response) error {
	if resp.StatusCode/100 == 2 {
		return nil
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		if reset, err := strconv.ParseInt(resp.Header.Get("x-rate-limit-reset"), 10, 64); err == nil {
			if wait := time.Until(time.Unix(reset, 0)); wait > 0 {
				return &web.RateLimitError{Wait: min(wait, 6*time.Hour)}
			}
		}
		return web.HTTPError(resp)
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	var body struct {
		Title  string `json:"title"`
		Detail string `json:"detail"`
		Type   string `json:"type"`
		Errors []struct {
			Message string `json:"message"`
			Detail  string `json:"detail"`
		} `json:"errors"`
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	json.Unmarshal(b, &body)
	reason := body.Error
	if body.Type != "" && body.Type != "about:blank" {
		reason = body.Type[strings.LastIndex(body.Type, "/")+1:]
	}
	e := web.NewAPIError(resp.StatusCode, cmp.Or(reason, body.Title), strings.TrimSpace(string(b)))
	said := strings.TrimSpace(cmp.Or(body.Description, body.Detail))
	if len(body.Errors) > 0 {
		said = strings.TrimSpace(cmp.Or(body.Errors[0].Message, body.Errors[0].Detail, said))
	}
	switch {
	case resp.StatusCode == http.StatusPaymentRequired || reason == "credits-depleted":
		e.Message = xCredits
	case resp.StatusCode == http.StatusUnauthorized:
		e.Message = "X refused the login. Reconnect the account in Accounts, then retry."
	case resp.StatusCode < 500 && said != "":
		e.Message = "X refused it: " + strings.TrimSuffix(said, ".") + "."
	}
	return e
}
