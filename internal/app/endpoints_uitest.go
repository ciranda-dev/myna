// SPDX-License-Identifier: AGPL-3.0-only

//go:build uitest

package app

import (
	"net/http"
	"net/url"
	"os"
	"time"
)

// Browser tests of the whole window against fake platforms, with the keychain in memory (uitest.go).
// MYNA_FAKE_YOUTUBE, MYNA_FAKE_TIKTOK, MYNA_FAKE_LINKEDIN, MYNA_FAKE_INSTAGRAM, MYNA_FAKE_FACEBOOK, MYNA_FAKE_BLUESKY and MYNA_FAKE_X give the base URL of a local server for each. A
// login fetches the authorization URL instead of opening a browser, so the fake redirects straight to Myna's
// loopback callback. The sync stays on 127.0.0.1 unless MYNA_BOOTSTRAP names entry nodes.
func init() {
	if base := os.Getenv("MYNA_FAKE_YOUTUBE"); base != "" {
		googleAuthURL, googleTokenURL, googleRevokeURL = base+"/o/oauth2/v2/auth", base+"/token", base+"/revoke"
		youtubeAPI, youtubeUpload = base+"/youtube/v3", base+"/upload/youtube/v3"
	}
	if base := os.Getenv("MYNA_FAKE_TIKTOK"); base != "" {
		tiktokAuthURL, tiktokAPI = base+"/v2/auth/authorize/", base
	}
	if base := os.Getenv("MYNA_FAKE_LINKEDIN"); base != "" {
		linkedinAuthURL, linkedinTokenURL, linkedinAPI = base+"/oauth/v2/authorization", base+"/oauth/v2/accessToken", base
	}
	if base := os.Getenv("MYNA_FAKE_INSTAGRAM"); base != "" {
		instagramAuthURL, instagramTokenURL, instagramAPI, instagramUpload = base+"/oauth/authorize", base+"/oauth/access_token", base, base+"/ig-api-upload"
	}
	if base := os.Getenv("MYNA_FAKE_FACEBOOK"); base != "" {
		facebookAuthURL, facebookAPI, facebookVideoAPI = base+"/dialog/oauth", base, base
	}
	if base := os.Getenv("MYNA_FAKE_BLUESKY"); base != "" {
		blueskyService, blueskyPublic, blueskyPLC, blueskyVideo = base, base, base+"/plc", base
	}
	if base := os.Getenv("MYNA_FAKE_X"); base != "" {
		xAuthURL, xAPI = base+"/i/oauth2/authorize", base
	}
	if os.Getenv("MYNA_BOOTSTRAP") == "" {
		os.Setenv("MYNA_LOCAL", "1")
	}
	openBrowser = func(raw string) {
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost" {
			return
		}
		go func() {
			defer report("opening a fake login")
			c := &http.Client{Timeout: 30 * time.Second}
			if res, err := c.Get(raw); err == nil {
				res.Body.Close()
			}
		}()
	}
}
