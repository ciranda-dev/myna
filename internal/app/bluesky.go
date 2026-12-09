// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/ciranda-dev/myna/internal/photo"
	"github.com/ciranda-dev/myna/internal/web"
	"golang.org/x/image/draw"
)

var (
	blueskyService = "https://bsky.social"
	blueskyPublic  = "https://public.api.bsky.app"
	blueskyPLC     = "https://plc.directory"
	blueskyVideo   = "https://video.bsky.app"
)

const (
	blueskyVideoDID = "did:web:video.bsky.app"
	blueskyPost     = "app.bsky.feed.post"
	blueskyMaxText  = 300
	blueskyMaxBytes = 3000
	blueskyMaxImage = 2_000_000
	blueskyMaxThumb = 1_000_000
	blueskyMaxVideo = 10 * 60
)

var blueskyPoll = 2 * time.Second

const blueskyAppPassword = "Use an app password, not your account password. Create one in Bluesky under Settings, Privacy and security, App passwords."

var blueskyDescription = Description{
	ID:       "bluesky",
	Name:     "Bluesky",
	Keys:     []string{},
	SignIn:   []string{"Handle or email", "App password"},
	SetupURL: "https://bsky.app/settings/app-passwords",
	Setup: []string{
		"In Bluesky, open Settings, Privacy and security, App passwords.",
		"Add an app password named Myna and copy it.",
		"Paste it here with your handle, such as name.bsky.social. Nothing else is needed: no developer keys.",
	},
	Media:       []string{"video", "image"},
	Text:        true,
	Hashtags:    true,
	MaxBytes:    300_000_000,
	Types:       []string{"video/mp4", "image/jpeg", "image/png", "image/webp"},
	Pictures:    4,
	MaxSeconds:  blueskyMaxVideo,
	Body:        Limit{Max: blueskyMaxText, Graphemes: true},
	Schedule:    ScheduleApp,
	Action:      "post it on Bluesky",
	Refreshes:   true,
	Links:       true,
	LinkExample: "https://bsky.app/profile/name.bsky.social/post/3lxxxxxxxxxxx",
	Note: "Myna signs in with an app password and keeps only Bluesky's login, in this computer's keychain. " +
		"A post has up to 300 characters, one MP4 video up to 10 minutes and 300 MB, or up to 4 pictures (larger than 2 MB, Myna makes them smaller). " +
		"Videos need the account's email verified, up to 25 a day.",
	Fields: []Field{
		{Key: "alt", Label: "Alt text", Type: "longtext", API: "embed.images[].alt, embed.video.alt",
			Help: "Describes the video or the pictures for people who cannot see them. With several pictures, write one line for each, in order."},
		{Key: "langs", Label: "Language", Type: "text", Max: 35, From: "language", Advanced: true, API: "langs",
			Help: "A language code such as en or pt-BR. Empty uses the post's language."},
		{Key: "label", Label: "Adult content", Type: "select", Default: "none", Advanced: true, API: "labels (self-labels)",
			Options: []Option{{Value: "none", Label: "None"}, {Value: "sexual", Label: "Suggestive"}, {Value: "nudity", Label: "Nudity"},
				{Value: "porn", Label: "Adult"}, {Value: "graphic-media", Label: "Graphic media"}},
			Help: "Bluesky hides it behind a warning for people who chose so."},
	},
}

// passwordPlatform signs in with the account's own name and password instead of a browser login.
type passwordPlatform interface {
	Platform
	SignIn(ctx context.Context, id, password string) (token, error)
}

type bluesky struct{}

func (bluesky) Describe() Description { return blueskyDescription }

func (bluesky) Login(context.Context, Keys) (token, error) {
	return token{}, errors.New("myna: Bluesky signs in with your handle and an app password")
}

type blueskySession struct {
	Access  string          `json:"accessJwt"`
	Refresh string          `json:"refreshJwt"`
	Handle  string          `json:"handle"`
	DID     string          `json:"did"`
	DIDDoc  json.RawMessage `json:"didDoc"`
}

// SignIn logs in where the account lives: Bluesky's entryway for its own accounts, the account's server otherwise.
func (bluesky) SignIn(ctx context.Context, id, password string) (token, error) {
	id, password = strings.TrimPrefix(strings.TrimSpace(id), "@"), strings.TrimSpace(password)
	if id == "" || password == "" {
		return token{}, errors.New("myna: Write your Bluesky handle and an app password.")
	}
	if !strings.ContainsAny(id, ".@") {
		id += ".bsky.social"
	}
	service := blueskyService
	if !strings.Contains(id, "@") && !strings.HasSuffix(strings.ToLower(id), ".bsky.social") {
		did, err := blueskyResolve(ctx, id)
		if err != nil {
			return token{}, err
		}
		pds, err := blueskyPDS(ctx, did, nil)
		if err != nil {
			return token{}, err
		}
		if u, _ := url.Parse(pds); !strings.HasSuffix(u.Hostname(), ".bsky.network") {
			service = pds
		}
	}
	var s blueskySession
	err := blueskyDo(ctx, http.MethodPost, xrpc(service, "com.atproto.server.createSession"), "", map[string]string{"identifier": id, "password": password}, &s)
	var ae *web.APIError
	if errors.As(err, &ae) && (ae.Status == http.StatusUnauthorized || ae.Reason == "InvalidRequest") {
		ae.Message = "Bluesky did not accept this handle and password. Use an app password, not your account password."
	}
	if err != nil {
		return token{}, err
	}
	if _, scope := blueskyClaims(s.Access); scope == "com.atproto.access" {
		blueskyDo(ctx, http.MethodPost, xrpc(service, "com.atproto.server.deleteSession"), s.Refresh, nil, nil)
		return token{}, errors.New("myna: " + blueskyAppPassword)
	}
	return s.token(ctx, service)
}

// token keeps where to post (the account's server, its DID and handle) in the access token Myna passes around,
// and where to refresh in the refresh token: both are only read by this file.
func (s blueskySession) token(ctx context.Context, service string) (token, error) {
	pds, err := blueskyPDS(ctx, s.DID, s.DIDDoc)
	if err != nil {
		return token{}, err
	}
	exp, _ := blueskyClaims(s.Access)
	expires := 10 * 60
	if left := int(exp - time.Now().Unix()); exp > 0 && left > 0 {
		expires = left
	}
	return token{Access: strings.Join([]string{pds, s.DID, s.Handle, s.Access}, " "), Refresh: service + " " + s.Refresh, ExpiresIn: expires}, nil
}

func (bluesky) Refresh(ctx context.Context, _ Keys, refresh string) (token, error) {
	service, jwt, ok := strings.Cut(refresh, " ")
	if !ok {
		return token{}, web.NewAPIError(http.StatusUnauthorized, "invalid_grant", "")
	}
	var s blueskySession
	err := blueskyDo(ctx, http.MethodPost, xrpc(service, "com.atproto.server.refreshSession"), jwt, nil, &s)
	var ae *web.APIError
	if errors.As(err, &ae) && (ae.Status == http.StatusUnauthorized || ae.Reason == "ExpiredToken" || ae.Reason == "InvalidToken") {
		return token{}, web.NewAPIError(ae.Status, "invalid_grant", ae.Raw)
	}
	if err != nil {
		return token{}, err
	}
	return s.token(ctx, service)
}

func (bluesky) Revoke(ctx context.Context, _ Keys, refresh string) {
	if service, jwt, ok := strings.Cut(refresh, " "); ok {
		blueskyDo(ctx, http.MethodPost, xrpc(service, "com.atproto.server.deleteSession"), jwt, nil, nil)
	}
}

type blueskyAccount struct{ pds, did, handle, jwt string }

func blueskyParse(access string) (blueskyAccount, error) {
	f := strings.Fields(access)
	if len(f) != 4 {
		return blueskyAccount{}, errors.New("myna: The Bluesky login is incomplete. Reconnect the account.")
	}
	return blueskyAccount{f[0], f[1], f[2], f[3]}, nil
}

func (bluesky) Profile(ctx context.Context, access string) (Profile, error) {
	a, err := blueskyParse(access)
	if err != nil {
		return Profile{}, err
	}
	var r struct {
		Handle      string `json:"handle"`
		DisplayName string `json:"displayName"`
		Avatar      string `json:"avatar"`
	}
	if err := blueskyDo(ctx, http.MethodGet, xrpc(a.pds, "app.bsky.actor.getProfile?actor="+url.QueryEscape(a.did)), a.jwt, nil, &r); err != nil {
		return Profile{}, err
	}
	return Profile{ExternalID: a.did, Name: cmp.Or(strings.TrimSpace(r.DisplayName), r.Handle, a.handle), Photo: r.Avatar}, nil
}

func (bluesky) Choices(context.Context, string, string) ([]Option, error) {
	return nil, errors.New("myna: Bluesky has no lists")
}

func (bluesky) SetSchedule(context.Context, string, string, time.Time, string) error {
	return errors.New("myna: Bluesky posts cannot be scheduled or changed after they are posted")
}

func (bluesky) Delete(ctx context.Context, access, id string) error {
	a, err := blueskyParse(access)
	if err != nil {
		return err
	}
	repo, rkey := blueskyRecordID(id)
	return blueskyDo(ctx, http.MethodPost, xrpc(a.pds, "com.atproto.repo.deleteRecord"), a.jwt,
		map[string]string{"repo": repo, "collection": blueskyPost, "rkey": rkey}, nil)
}

// Live is true once the post's record exists; the picture is the one Bluesky shows for it, when it has one.
func (bluesky) Live(ctx context.Context, access, id string) (bool, string, error) {
	a, err := blueskyParse(access)
	if err != nil {
		return false, "", err
	}
	ok, err := blueskyExists(ctx, a, id)
	if err != nil || !ok {
		return false, "", cmp.Or(err, errors.New("myna: the post is no longer on Bluesky"))
	}
	var r struct {
		Posts []struct {
			Embed struct {
				Images []struct {
					Fullsize string `json:"fullsize"`
				} `json:"images"`
				Thumbnail string `json:"thumbnail"`
				External  struct {
					Thumb string `json:"thumb"`
				} `json:"external"`
			} `json:"embed"`
		} `json:"posts"`
	}
	if blueskyDo(ctx, http.MethodGet, xrpc(a.pds, "app.bsky.feed.getPosts?uris="+url.QueryEscape(id)), a.jwt, nil, &r) != nil || len(r.Posts) == 0 {
		return true, "", nil
	}
	e := r.Posts[0].Embed
	thumb := cmp.Or(e.Thumbnail, e.External.Thumb)
	if len(e.Images) > 0 {
		thumb = e.Images[0].Fullsize
	}
	return true, thumb, nil
}

// Check asks the app view about 25 posts at a time. One it leaves out may be hidden rather than deleted, so the
// account's server says whether its record is gone.
func (bluesky) Check(ctx context.Context, access string, ids []string) (map[string]Found, error) {
	out := map[string]Found{}
	a, err := blueskyParse(access)
	if err != nil {
		return out, err
	}
	for batch := range slices.Chunk(ids, 25) {
		var r struct {
			Posts []struct {
				URI string `json:"uri"`
			} `json:"posts"`
		}
		if err := blueskyDo(ctx, http.MethodGet, xrpc(a.pds, "app.bsky.feed.getPosts?"+url.Values{"uris": batch}.Encode()), a.jwt, nil, &r); err != nil {
			return out, err
		}
		for _, p := range r.Posts {
			out[p.URI] = Found{State: FoundPublic}
		}
		for _, id := range batch {
			if _, ok := out[id]; ok {
				continue
			}
			ok, err := blueskyExists(ctx, a, id)
			if err != nil {
				return out, err
			}
			if !ok {
				out[id] = Found{State: FoundRemoved}
			}
		}
	}
	return out, nil
}

// blueskyRecordID splits a post's at:// URI into the account's DID and the record key.
func blueskyRecordID(uri string) (repo, rkey string) {
	rest := strings.TrimPrefix(uri, "at://")
	repo, _, _ = strings.Cut(rest, "/")
	return repo, path.Base(rest)
}

func blueskyExists(ctx context.Context, a blueskyAccount, uri string) (bool, error) {
	repo, rkey := blueskyRecordID(uri)
	q := url.Values{"repo": {repo}, "collection": {blueskyPost}, "rkey": {rkey}}
	err := blueskyDo(ctx, http.MethodGet, xrpc(a.pds, "com.atproto.repo.getRecord?"+q.Encode()), a.jwt, nil, nil)
	var ae *web.APIError
	if errors.As(err, &ae) && ae.Reason == "RecordNotFound" {
		return false, nil
	}
	return err == nil, err
}

func (bluesky) Publish(ctx context.Context, j Job) (Result, error) {
	access, err := j.Access(ctx)
	if err != nil {
		return Result{}, err
	}
	a, err := blueskyParse(access)
	if err != nil {
		return Result{}, err
	}
	text := strings.TrimSpace(j.Description)
	if n := graphemes(text); n > blueskyMaxText {
		return Result{}, fmt.Errorf("myna: The text has %d characters and Bluesky takes %d", n, blueskyMaxText)
	}
	if len(text) > blueskyMaxBytes {
		return Result{}, errors.New("myna: The text is too long for Bluesky: emoji and some letters count several times. Shorten it")
	}
	post := map[string]any{"$type": blueskyPost, "text": text, "createdAt": time.Now().UTC().Format("2006-01-02T15:04:05.000Z")}
	if lang := cmp.Or(optString(j.Options, "langs"), j.Language); lang != "" {
		post["langs"] = []string{lang}
	}
	if v := optString(j.Options, "label"); v != "" && v != "none" {
		post["labels"] = map[string]any{"$type": "com.atproto.label.defs#selfLabels", "values": []map[string]string{{"val": v}}}
	}
	if f := blueskyFacets(ctx, a, text); len(f) > 0 {
		post["facets"] = f
	}
	alt := strings.TrimSpace(optString(j.Options, "alt"))
	var notes []string
	switch {
	case j.Link != nil:
		card := map[string]any{"uri": j.Link.URL, "title": j.Link.Title, "description": j.Link.Description}
		if j.Link.Thumbnail == "" {
			notes = append(notes, "The link card has no picture: the post it shares has none.")
		} else if blob, err := blueskyThumb(ctx, a, j.Link.Thumbnail); err != nil {
			notes = append(notes, "The link card has no picture: "+plain(err))
		} else {
			card["thumb"] = blob
		}
		post["embed"] = map[string]any{"$type": "app.bsky.embed.external", "external": card}
	case len(j.Media) > 0 && j.Media[0].Kind == "video":
		if len(j.Media) > 1 {
			return Result{}, errors.New("myna: A Bluesky post takes one video")
		}
		blob, err := blueskyUploadVideo(ctx, a, j)
		if err != nil {
			return Result{}, err
		}
		video := map[string]any{"$type": "app.bsky.embed.video", "video": blob}
		if alt != "" {
			video["alt"] = alt
		}
		if m := j.Media[0]; m.Width > 0 && m.Height > 0 {
			video["aspectRatio"] = map[string]int{"width": m.Width, "height": m.Height}
		}
		post["embed"] = video
	case len(j.Media) > 0:
		if len(j.Media) > 4 {
			return Result{}, fmt.Errorf("myna: A Bluesky post takes up to 4 pictures and this one has %d", len(j.Media))
		}
		alts := strings.Split(alt, "\n")
		var images []map[string]any
		var sent, total int64
		for _, m := range j.Media {
			total += m.Size
		}
		for i, m := range j.Media {
			blob, err := blueskyUploadImage(ctx, a, m)
			if err != nil {
				return Result{}, err
			}
			img := map[string]any{"image": blob, "alt": ""}
			if i < len(alts) {
				img["alt"] = strings.TrimSpace(alts[i])
			}
			if m.Width > 0 && m.Height > 0 {
				img["aspectRatio"] = map[string]int{"width": m.Width, "height": m.Height}
			}
			images = append(images, img)
			sent += m.Size
			if j.Progress != nil {
				j.Progress(sent, total)
			}
		}
		post["embed"] = map[string]any{"$type": "app.bsky.embed.images", "images": images}
	}
	// a long upload can outlive the login it started with
	if access, err = j.Access(ctx); err != nil {
		return Result{}, err
	}
	if a, err = blueskyParse(access); err != nil {
		return Result{}, err
	}
	var r struct {
		URI string `json:"uri"`
	}
	err = blueskyDo(ctx, http.MethodPost, xrpc(a.pds, "com.atproto.repo.createRecord"), a.jwt,
		map[string]any{"repo": a.did, "collection": blueskyPost, "record": post}, &r)
	var ae *web.APIError
	var rl *web.RateLimitError
	switch {
	case errors.As(err, &rl), errors.As(err, &ae) && ae.Status < 500:
		return Result{}, err
	case err != nil:
		return Result{}, fmt.Errorf("%w (%w)", errMaybePosted, err)
	case r.URI == "":
		return Result{}, fmt.Errorf("%w (Bluesky gave no post ID)", errMaybePosted)
	}
	profile := a.handle
	if profile == "handle.invalid" {
		profile = a.did
	}
	_, rkey := blueskyRecordID(r.URI)
	return Result{Status: StatusPublished, ExternalID: r.URI, URL: "https://bsky.app/profile/" + profile + "/post/" + rkey, Note: strings.Join(notes, " ")}, nil
}

func blueskyUploadImage(ctx context.Context, a blueskyAccount, m Media) (json.RawMessage, error) {
	b, err := os.ReadFile(m.Path)
	if err != nil {
		return nil, err
	}
	b, kind, err := blueskyFit(b, m.Type, blueskyMaxImage)
	if err != nil {
		return nil, fmt.Errorf("myna: Bluesky takes pictures up to 2 MB and Myna could not make %s smaller. Make it smaller and retry", m.Name)
	}
	return blueskyBlob(ctx, a, kind, b)
}

// blueskyThumb copies the shared post's picture to Bluesky, for the link card.
func blueskyThumb(ctx context.Context, a blueskyAccount, src string) (json.RawMessage, error) {
	b, kind, err := fetchPicture(ctx, src)
	if err != nil {
		return nil, err
	}
	if b, kind, err = blueskyFit(b, kind, blueskyMaxThumb); err != nil {
		return nil, errors.New("myna: the picture is over 1 MB")
	}
	return blueskyBlob(ctx, a, kind, b)
}

func blueskyBlob(ctx context.Context, a blueskyAccount, kind string, b []byte) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, xrpc(a.pds, "com.atproto.repo.uploadBlob"), bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+a.jwt)
	req.Header.Set("Content-Type", kind)
	var r struct {
		Blob json.RawMessage `json:"blob"`
	}
	return r.Blob, blueskySend(req, &r)
}

// blueskyFit makes a picture over max bytes smaller: a JPEG of at most 2000 pixels on its longest side.
func blueskyFit(b []byte, kind string, max int) ([]byte, string, error) {
	if len(b) <= max {
		return b, kind, nil
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || cfg.Width*cfg.Height > photo.MaxPixels {
		return nil, "", errors.New("myna: the picture cannot be read")
	}
	src, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, "", err
	}
	r := src.Bounds()
	scale := min(1, 2000/float64(r.Dx()), 2000/float64(r.Dy()))
	dst := image.NewRGBA(image.Rect(0, 0, int(float64(r.Dx())*scale+0.5), int(float64(r.Dy())*scale+0.5)))
	draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, r, draw.Over, nil)
	for _, q := range []int{85, 70, 55} {
		var out bytes.Buffer
		if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: q}); err != nil {
			return nil, "", err
		}
		if out.Len() <= max {
			return out.Bytes(), "image/jpeg", nil
		}
	}
	return nil, "", errors.New("myna: the picture is still too large")
}

type blueskyJob struct {
	JobID       string          `json:"jobId"`
	State       string          `json:"state"`
	Blob        json.RawMessage `json:"blob"`
	FailureCode string          `json:"failureCode"`
	Error       string          `json:"error"`
}

var blueskyVideoFailures = map[string]string{
	"validation_failure":               "Bluesky could not read the video. Use an MP4 video up to 10 minutes and 300 MB.",
	"encoding_failure":                 "Bluesky could not convert the video.",
	"pds_upload_failure":               "Bluesky could not save the video to the account. Retry in a few minutes.",
	"pds_upload_unsupported_blob_size": "The server of this Bluesky account does not take a video this large.",
}

// blueskyUploadVideo sends the video to Bluesky's video service, which processes it and stores it on the account's
// server, then waits for the result, as Bluesky recommends so the post never shows a video still processing.
func blueskyUploadVideo(ctx context.Context, a blueskyAccount, j Job) (json.RawMessage, error) {
	m := j.Media[0]
	if m.Type != "video/mp4" {
		return nil, errors.New("myna: Bluesky takes MP4 videos")
	}
	if m.Duration > blueskyMaxVideo {
		clock := func(s int) string { return fmt.Sprintf("%d:%02d", s/60, s%60) }
		return nil, fmt.Errorf("myna: Bluesky takes videos up to %s and this one is %s. Trim it first", clock(blueskyMaxVideo), clock(int(m.Duration+0.5)))
	}
	auth, err := blueskyServiceAuth(ctx, a, blueskyVideoDID, "app.bsky.video.getUploadLimits")
	if err != nil {
		return nil, err
	}
	var limits struct {
		CanUpload bool   `json:"canUpload"`
		Message   string `json:"message"`
	}
	if err := blueskyDo(ctx, http.MethodGet, xrpc(blueskyVideo, "app.bsky.video.getUploadLimits"), auth, nil, &limits); err != nil {
		return nil, err
	}
	if !limits.CanUpload {
		e := web.NewAPIError(0, "cannot_upload_video", limits.Message)
		e.Message = "Bluesky does not let this account upload a video now. Videos need the account's email verified, and Bluesky takes up to 25 videos or 10 GB a day."
		return nil, e
	}
	u, err := url.Parse(a.pds)
	if err != nil {
		return nil, err
	}
	if auth, err = blueskyServiceAuth(ctx, a, "did:web:"+u.Hostname(), "com.atproto.repo.uploadBlob"); err != nil {
		return nil, err
	}
	f, err := os.Open(m.Path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	uctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	q := url.Values{"did": {a.did}, "name": {m.Name}}
	req, err := http.NewRequestWithContext(uctx, http.MethodPost, xrpc(blueskyVideo, "app.bsky.video.uploadVideo?"+q.Encode()), &blueskyProgress{r: f, total: fi.Size(), progress: j.Progress})
	if err != nil {
		return nil, err
	}
	req.ContentLength = fi.Size()
	req.Header.Set("Authorization", "Bearer "+auth)
	req.Header.Set("Content-Type", "video/mp4")
	resp, err := web.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var r struct {
		blueskyJob
		Status *blueskyJob `json:"jobStatus"`
	}
	// the same video sent again answers 409 with the job that already has it
	if resp.StatusCode != http.StatusConflict {
		if err := blueskyError(resp); err != nil {
			return nil, err
		}
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&r); err != nil {
		return nil, err
	}
	job := r.blueskyJob
	if r.Status != nil {
		job = *r.Status
	}
	if job.JobID == "" {
		return nil, errors.New("myna: Bluesky's video service gave no job to follow")
	}
	if j.Processing != nil {
		j.Processing()
	}
	return blueskyVideoDone(ctx, job)
}

// blueskyVideoDone waits up to 20 minutes for the video service to process the video and returns it as a blob.
func blueskyVideoDone(ctx context.Context, job blueskyJob) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	for {
		if len(job.Blob) > 0 && string(job.Blob) != "null" {
			return job.Blob, nil
		}
		if job.State == "JOB_STATE_FAILED" {
			e := web.NewAPIError(0, job.FailureCode, job.FailureCode+": "+job.Error)
			e.Message = cmp.Or(blueskyVideoFailures[job.FailureCode], "Bluesky could not process the video.")
			return nil, e
		}
		select {
		case <-ctx.Done():
			return nil, errors.New("myna: Bluesky was still processing the video after 20 minutes. Retry later")
		case <-time.After(blueskyPoll):
		}
		var r struct {
			Status blueskyJob `json:"jobStatus"`
		}
		if err := blueskyDo(ctx, http.MethodGet, xrpc(blueskyVideo, "app.bsky.video.getJobStatus?jobId="+url.QueryEscape(job.JobID)), "", nil, &r); err != nil {
			return nil, err
		}
		job = r.Status
	}
}

func blueskyServiceAuth(ctx context.Context, a blueskyAccount, aud, lxm string) (string, error) {
	q := url.Values{"aud": {aud}, "lxm": {lxm}, "exp": {strconv.FormatInt(time.Now().Add(30*time.Minute).Unix(), 10)}}
	var r struct {
		Token string `json:"token"`
	}
	err := blueskyDo(ctx, http.MethodGet, xrpc(a.pds, "com.atproto.server.getServiceAuth?"+q.Encode()), a.jwt, nil, &r)
	return r.Token, err
}

type blueskyProgress struct {
	r        io.Reader
	sent     int64
	total    int64
	progress func(sent, total int64)
}

func (p *blueskyProgress) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	p.sent += int64(n)
	if p.progress != nil {
		p.progress(p.sent, p.total)
	}
	return n, err
}

var (
	blueskyLink    = regexp.MustCompile(`(?:^|[\s(])(https?://\S+)`)
	blueskyTag     = regexp.MustCompile(`(?:^|\s)([#＃][^\s#＃]+)`)
	blueskyMention = regexp.MustCompile(`(?:^|[\s(])(@[a-zA-Z0-9-]+(?:\.[a-zA-Z0-9-]+)+)`)
	blueskyEnd     = regexp.MustCompile(`\pP+$`)
)

// blueskyFacets marks the links, hashtags and mentions of the text, by their byte offsets in UTF-8 as Bluesky
// wants. A mention whose handle does not resolve stays plain text.
func blueskyFacets(ctx context.Context, a blueskyAccount, text string) []map[string]any {
	var out []map[string]any
	var taken [][2]int
	add := func(start, end int, feature map[string]any) {
		for _, t := range taken {
			if start < t[1] && t[0] < end {
				return
			}
		}
		taken = append(taken, [2]int{start, end})
		out = append(out, map[string]any{"index": map[string]int{"byteStart": start, "byteEnd": end}, "features": []map[string]any{feature}})
	}
	for _, m := range blueskyLink.FindAllStringSubmatchIndex(text, -1) {
		start, end := m[2], m[3]
		uri := strings.TrimRight(text[start:end], ".,;:!?\"'")
		if strings.HasSuffix(uri, ")") && !strings.Contains(uri, "(") {
			uri = uri[:len(uri)-1]
		}
		add(start, start+len(uri), map[string]any{"$type": "app.bsky.richtext.facet#link", "uri": uri})
	}
	for _, m := range blueskyTag.FindAllStringSubmatchIndex(text, -1) {
		start, end := m[2], m[3]
		tag := blueskyEnd.ReplaceAllString(text[start:end], "")
		name := strings.TrimLeft(tag, "#＃")
		if name == "" || unicode.IsDigit([]rune(name)[0]) || graphemes(name) > 64 {
			continue
		}
		add(start, start+len(tag), map[string]any{"$type": "app.bsky.richtext.facet#tag", "tag": name})
	}
	for _, m := range blueskyMention.FindAllStringSubmatchIndex(text, -1) {
		start, end := m[2], m[3]
		if did, err := blueskyResolve(ctx, text[start+1:end]); err == nil {
			add(start, end, map[string]any{"$type": "app.bsky.richtext.facet#mention", "did": did})
		}
	}
	return out
}

// graphemes counts the characters a reader sees, as Bluesky counts its 300: a letter with its accents, an emoji
// with its skin tone or joined emoji, or a flag is one. It covers what posts meet, not every rule of Unicode.
func graphemes(s string) int {
	n, ri := 0, 0
	prev := rune(-1)
	for _, r := range s {
		flag := r >= 0x1f1e6 && r <= 0x1f1ff
		switch {
		case prev == '\r' && r == '\n',
			unicode.In(r, unicode.Mn, unicode.Me, unicode.Mc),
			r == 0x200d, prev == 0x200d,
			r >= 0x1f3fb && r <= 0x1f3ff,
			r >= 0xe0020 && r <= 0xe007f,
			flag && ri%2 == 1:
		default:
			n++
		}
		if flag {
			ri++
		} else {
			ri = 0
		}
		prev = r
	}
	return n
}

// blueskyResolve finds the DID of a handle through Bluesky's public app view, which checks the handle's DNS or
// web address.
func blueskyResolve(ctx context.Context, handle string) (string, error) {
	var r struct {
		DID string `json:"did"`
	}
	err := blueskyDo(ctx, http.MethodGet, xrpc(blueskyPublic, "com.atproto.identity.resolveHandle?handle="+url.QueryEscape(handle)), "", nil, &r)
	var ae *web.APIError
	if errors.As(err, &ae) && ae.Status == http.StatusBadRequest {
		ae.Message = "Bluesky has no account with the handle " + handle + ". Check it: it looks like name.bsky.social."
	}
	if err == nil && r.DID == "" {
		err = errors.New("myna: Bluesky has no account with the handle " + handle)
	}
	return r.DID, err
}

// blueskyPDS reads the address of the account's server from its DID document, fetched when not given.
func blueskyPDS(ctx context.Context, did string, doc json.RawMessage) (string, error) {
	if len(doc) == 0 || string(doc) == "null" {
		var endpoint string
		switch {
		case strings.HasPrefix(did, "did:plc:"):
			endpoint = blueskyPLC + "/" + url.PathEscape(did)
		case strings.HasPrefix(did, "did:web:"):
			endpoint = "https://" + strings.TrimPrefix(did, "did:web:") + "/.well-known/did.json"
		default:
			return "", errors.New("myna: Myna does not know this kind of Bluesky account (" + did + ")")
		}
		if err := blueskyDo(ctx, http.MethodGet, endpoint, "", nil, &doc); err != nil {
			return "", err
		}
	}
	var d struct {
		Service []struct {
			ID       string `json:"id"`
			Endpoint string `json:"serviceEndpoint"`
		} `json:"service"`
	}
	json.Unmarshal(doc, &d)
	for _, s := range d.Service {
		u, err := url.Parse(s.Endpoint)
		if strings.HasSuffix(s.ID, "#atproto_pds") && err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" {
			return strings.TrimRight(s.Endpoint, "/"), nil
		}
	}
	return "", errors.New("myna: Bluesky did not say where this account lives. Try again later")
}

// blueskyClaims reads the expiry and scope of a Bluesky token. Reading them checks nothing: Bluesky does.
func blueskyClaims(jwt string) (exp int64, scope string) {
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		return 0, ""
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return 0, ""
	}
	var c struct {
		Exp   int64  `json:"exp"`
		Scope string `json:"scope"`
	}
	json.Unmarshal(b, &c)
	return c.Exp, c.Scope
}

func xrpc(base, method string) string { return base + "/xrpc/" + method }

func blueskyDo(ctx context.Context, method, endpoint, jwt string, body, out any) error {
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
	if jwt != "" {
		req.Header.Set("Authorization", "Bearer "+jwt)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return blueskySend(req, out)
}

func blueskySend(req *http.Request, out any) error {
	resp, err := web.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := blueskyError(resp); err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

var blueskyReasons = map[string]string{
	"ExpiredToken":            "The Bluesky login expired. Reconnect the account in Accounts.",
	"InvalidToken":            "The Bluesky login was revoked. Reconnect the account in Accounts.",
	"AuthFactorTokenRequired": blueskyAppPassword,
	"AccountTakedown":         "Bluesky has taken this account down, so Myna cannot post on it.",
	"BlobTooLarge":            "Bluesky refused a file as too large.",
}

// blueskyError says Bluesky's answer in plain words; a rate limit waits until the time in RateLimit-Reset.
func blueskyError(resp *http.Response) error {
	if resp.StatusCode/100 == 2 {
		return nil
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		if reset, err := strconv.ParseInt(resp.Header.Get("RateLimit-Reset"), 10, 64); err == nil {
			if wait := time.Until(time.Unix(reset, 0)); wait > 0 {
				return &web.RateLimitError{Wait: min(wait, 6*time.Hour)}
			}
		}
		return web.HTTPError(resp)
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	var body struct {
		Error string `json:"error"`
	}
	json.Unmarshal(b, &body)
	e := web.NewAPIError(resp.StatusCode, body.Error, strings.TrimSpace(string(b)))
	switch msg, ok := blueskyReasons[body.Error]; {
	case ok:
		e.Message = msg
	case resp.StatusCode == http.StatusUnauthorized:
		e.Message = "Bluesky refused the login. Reconnect the account in Accounts, then retry."
	case resp.StatusCode == http.StatusBadRequest:
		e.Message = "Bluesky refused it. The details are in the history."
	}
	return e
}
