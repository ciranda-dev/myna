// SPDX-License-Identifier: AGPL-3.0-only

package web

import (
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestErrorsArePlain(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		want   string
	}{
		{403, `{"error":{"code":403,"message":"The request cannot be completed because you have exceeded your quota.","errors":[{"reason":"quotaExceeded"}]}}`, "midnight Pacific"},
		{400, `{"error":{"code":"spam_risk_too_many_pending_share","message":"x"}}`, "5 drafts"},
		{400, `{"error":"invalid_grant","error_description":"Token has been expired or revoked."}`, "Reconnect"},
		{503, `oops`, "on its side"},
		{400, `{"error":{"message":"bad"}}`, "400 Bad Request"},
	} {
		rec := httptest.NewRecorder()
		rec.WriteHeader(tc.status)
		rec.WriteString(tc.body)
		err := HTTPError(rec.Result())
		if !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "exceeded your quota") {
			t.Errorf("%s: %v", tc.body, err)
		}
		if ae, ok := err.(*APIError); !ok || ae.Raw != tc.body {
			t.Errorf("the raw answer was not kept: %v", err)
		}
	}
}

func TestRateLimitWaitsAsAsked(t *testing.T) {
	for header, want := range map[string]time.Duration{"120": 2 * time.Minute, "": 15 * time.Minute, "99999": 6 * time.Hour} {
		rec := httptest.NewRecorder()
		rec.Header().Set("Retry-After", header)
		rec.WriteHeader(429)
		var rl *RateLimitError
		if err := HTTPError(rec.Result()); !errors.As(err, &rl) || rl.Wait != want {
			t.Errorf("Retry-After %q: %v", header, err)
		}
	}
}
