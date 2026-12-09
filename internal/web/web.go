// SPDX-License-Identifier: AGPL-3.0-only

package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Uploads can take hours, so the client has no overall timeout: every call has a context with one, and the
// transport bounds connecting and waiting for an answer.
var Client = &http.Client{Transport: &http.Transport{
	Proxy:                 http.ProxyFromEnvironment,
	DialContext:           (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
	TLSHandshakeTimeout:   30 * time.Second,
	ResponseHeaderTimeout: 2 * time.Minute,
	IdleConnTimeout:       90 * time.Second,
	ForceAttemptHTTP2:     true,
}}

type RateLimitError struct {
	Wait time.Duration
}

func (e *RateLimitError) Error() string {
	return fmt.Sprintf("myna: the platform asked to wait %s before trying again", e.Wait)
}

func PostForm(ctx context.Context, endpoint string, form url.Values, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return Send(req, out)
}

func SendJSON(ctx context.Context, method, endpoint, token string, body, out any) error {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, r)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json; charset=UTF-8")
	}
	return Send(req, out)
}

func GetJSON(ctx context.Context, endpoint, token string, out any) error {
	return SendJSON(ctx, http.MethodGet, endpoint, token, nil, out)
}

func Send(req *http.Request, out any) error {
	ctx, cancel := context.WithTimeout(req.Context(), time.Minute)
	defer cancel()
	resp, err := Client.Do(req.WithContext(ctx))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := HTTPError(resp); err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func HTTPError(resp *http.Response) error {
	if resp.StatusCode/100 == 2 {
		return nil
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		wait := 15 * time.Minute
		if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s > 0 {
			wait = time.Duration(s) * time.Second
		} else if at, err := http.ParseTime(resp.Header.Get("Retry-After")); err == nil && time.Until(at) > 0 {
			wait = time.Until(at)
		}
		return &RateLimitError{Wait: min(wait, 6*time.Hour)}
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	var body struct {
		Error any `json:"error"`
	}
	reason := ""
	if json.Unmarshal(b, &body) == nil {
		switch v := body.Error.(type) {
		case string:
			reason = v
		case map[string]any:
			reason, _ = v["code"].(string)
			if list, _ := v["errors"].([]any); len(list) > 0 {
				first, _ := list[0].(map[string]any)
				reason, _ = first["reason"].(string)
			}
		}
	}
	return NewAPIError(resp.StatusCode, reason, strings.TrimSpace(string(b)))
}

// APIError keeps the platform's answer for the post's history and says it in plain words for the window.
type APIError struct {
	Status  int
	Reason  string
	Message string
	Raw     string
}

func (e *APIError) Error() string { return "myna: " + e.Message }

var plainReasons = map[string]string{
	"quotaExceeded":                      "YouTube's daily upload limit was reached. It resets at midnight Pacific time.",
	"uploadLimitExceeded":                "This YouTube channel reached its upload limit for now. Try again in a day.",
	"insufficientPermissions":            "Reconnect the account and allow everything Myna asks for.",
	"ACCESS_TOKEN_SCOPE_INSUFFICIENT":    "Reconnect the account and allow everything Myna asks for.",
	"scope_not_authorized":               "Reconnect TikTok and allow everything Myna asks for.",
	"youtubeSignupRequired":              "This Google account has no YouTube channel. Create one, then reconnect.",
	"invalid_grant":                      "The login expired or was revoked. Reconnect the account.",
	"access_token_invalid":               "The login expired or was revoked. Reconnect the account.",
	"spam_risk_too_many_pending_share":   "TikTok allows 5 drafts waiting in the inbox in 24 hours. Post or delete some in the TikTok app, then retry.",
	"spam_risk_too_many_posts":           "This TikTok account reached its daily posting limit. Retry tomorrow.",
	"spam_risk_user_banned_from_posting": "TikTok does not let this account post right now.",
	"file_format_check_failed":           "TikTok does not take this file. Use an MP4 or MOV video in H.264.",
	"duration_check_failed":              "TikTok does not take a video of this length.",
	"frame_rate_check_failed":            "TikTok does not take a video with this frame rate.",
	"picture_size_check_failed":          "TikTok does not take a video of this size. Use 360 to 4096 pixels on each side.",
	"internal":                           "TikTok had a problem on its side. Retry in a few minutes.",
	"auth_removed":                       "The TikTok login was removed while it was posting. Reconnect TikTok.",
	"spam_risk_text":                     "TikTok flagged the caption as spam and did not post it. Change the caption first.",
	"spam_risk":                          "TikTok flagged this post as risky and did not post it.",
	"publish_cancelled":                  "The post was cancelled on TikTok.",
	"reached_active_user_cap":            "Your TikTok app reached its daily limit of people posting. Retry tomorrow.",
	"privacy_level_option_mismatch":      "TikTok refused this choice of who can view it. Publish it again and choose another.",

	"unaudited_client_can_only_post_to_private_accounts": "TikTok has not approved Myna for public posts yet. Switch your TikTok account to private, or wait for the approval.",
}

func NewAPIError(status int, reason, raw string) *APIError {
	msg, ok := plainReasons[reason]
	switch {
	case ok:
	case status == http.StatusUnauthorized:
		msg = "The platform refused the login. Reconnect the account."
	case status >= 500:
		msg = "The platform had a problem on its side. Retry in a few minutes."
	case status == 0:
		msg = "The platform refused it (" + reason + "). The details are in the history."
	default:
		msg = fmt.Sprintf("The platform refused it (%d %s). The details are in the history.", status, http.StatusText(status))
	}
	return &APIError{Status: status, Reason: reason, Message: msg, Raw: raw}
}
