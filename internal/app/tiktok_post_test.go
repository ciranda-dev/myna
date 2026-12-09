// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const tiktokCreatorJSON = `{"creator_nickname":"Studio One","creator_username":"studio_one","creator_avatar_url":"https://p.example/a.jpg",
"privacy_level_options":["PUBLIC_TO_EVERYONE","MUTUAL_FOLLOW_FRIENDS","SELF_ONLY"],"comment_disabled":false,"duet_disabled":false,
"stitch_disabled":false,"max_video_post_duration_sec":180}`

// fakeTikTok answers the Content Posting API: creator is the data of creator_info, status the data of each status
// fetch in turn (the last one repeats), initErr an error code for the init.
type fakeTikTok struct {
	mu         sync.Mutex
	creator    string
	creatorErr string
	initErr    string
	status     []string
	paths      []string
	inits      []map[string]any
	ranges     []string
}

func (f *fakeTikTok) serve(t *testing.T) {
	f.creator = cmp.Or(f.creator, tiktokCreatorJSON)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.paths = append(f.paths, r.URL.Path)
		switch r.URL.Path {
		case "/v2/post/publish/creator_info/query/":
			if r.Header.Get("Authorization") != "Bearer access" || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
				t.Errorf("creator info headers %v", r.Header)
			}
			fmt.Fprintf(w, `{"data":%s,"error":{"code":%q,"message":"m","log_id":"l"}}`, f.creator, cmp.Or(f.creatorErr, "ok"))
		case "/v2/post/publish/video/init/", "/v2/post/publish/inbox/video/init/":
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			f.inits = append(f.inits, body)
			if f.initErr != "" {
				w.WriteHeader(http.StatusForbidden)
				fmt.Fprintf(w, `{"error":{"code":%q,"message":"m","log_id":"l"}}`, f.initErr)
				return
			}
			fmt.Fprintf(w, `{"data":{"publish_id":"p1","upload_url":"http://%s/upload?token=x"},"error":{"code":"ok"}}`, r.Host)
		case "/upload":
			f.ranges = append(f.ranges, r.Header.Get("Content-Range"))
			io.Copy(io.Discard, r.Body)
			w.WriteHeader(http.StatusCreated)
		case "/v2/post/publish/status/fetch/":
			st := f.status[0]
			if len(f.status) > 1 {
				f.status = f.status[1:]
			}
			fmt.Fprintf(w, `{"data":%s,"error":{"code":"ok"}}`, st)
		default:
			t.Errorf("unexpected %s", r.URL.Path)
		}
	}))
	old, oldPoll, oldReview := tiktokAPI, tiktokPoll, tiktokReview
	tiktokAPI, tiktokPoll, tiktokReview = srv.URL, time.Millisecond, 50*time.Millisecond
	t.Cleanup(func() {
		srv.Close()
		tiktokAPI, tiktokPoll, tiktokReview = old, oldPoll, oldReview
	})
}

func (f *fakeTikTok) called(path string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Contains(f.paths, path)
}

func tiktokJob(t *testing.T, size int64, opts map[string]any) Job {
	path := filepath.Join(t.TempDir(), "v.mp4")
	f, _ := os.Create(path)
	f.Truncate(size)
	f.Close()
	var session *Session
	j := testJob(path, &session)
	j.Media[0].Duration = 42
	j.Description = "Five birds that pick locks #birds"
	j.Options = opts
	return j
}

func TestTikTokCreatorInfo(t *testing.T) {
	f := &fakeTikTok{creator: strings.Replace(tiktokCreatorJSON, `"comment_disabled":false`, `"comment_disabled":true`, 1)}
	f.serve(t)
	c, err := tiktok{}.Creator(context.Background(), "access")
	if err != nil {
		t.Fatal(err)
	}
	var labels []string
	for _, o := range c.Choices["privacy_level"] {
		labels = append(labels, o.Label)
	}
	if c.Name != "Studio One" || c.Username != "studio_one" || c.MaxDuration != 180 || strings.Join(labels, ",") != "Everyone,Friends,Only me" {
		t.Fatalf("%+v", c)
	}
	if c.Off["allow_comment"] == "" || c.Off["allow_duet"] != "" || c.Off["allow_stitch"] != "" {
		t.Fatalf("off %v", c.Off)
	}
	choices, err := tiktok{}.Choices(context.Background(), "access", "privacy_level")
	if err != nil || len(choices) != 3 || !choices[2].Private {
		t.Fatalf("%v %v", choices, err)
	}
}

func TestTikTokCreatorWhoCannotPostNow(t *testing.T) {
	f := &fakeTikTok{creatorErr: "spam_risk_too_many_posts"}
	f.serve(t)
	_, err := tiktok{}.Publish(context.Background(), tiktokJob(t, 1000, map[string]any{"mode": "post", "privacy_level": "SELF_ONLY"}))
	if err == nil || !strings.Contains(err.Error(), "daily posting limit") {
		t.Fatal(err)
	}
	if f.called("/v2/post/publish/video/init/") {
		t.Fatal("posted although TikTok said the creator cannot post now")
	}
}

func TestTikTokDirectPostChunked(t *testing.T) {
	f := &fakeTikTok{status: []string{
		`{"status":"PROCESSING_UPLOAD"}`,
		`{"status":"PUBLISH_COMPLETE"}`,
		`{"status":"PUBLISH_COMPLETE","publicaly_available_post_id":[7300000000000000001]}`,
	}}
	f.serve(t)
	j := tiktokJob(t, 99_000_000, map[string]any{"mode": "post", "privacy_level": "PUBLIC_TO_EVERYONE", "allow_comment": true,
		"disclose": true, "brand_organic": true, "is_aigc": true, "cover_ms": 1500.0})
	processing := false
	j.Processing = func() { processing = true }
	res, err := tiktok{}.Publish(context.Background(), j)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusPublished || res.ExternalID != "7300000000000000001" || res.URL != "https://www.tiktok.com/@studio_one/video/7300000000000000001" || !processing {
		t.Fatalf("%+v", res)
	}
	if !f.called("/v2/post/publish/creator_info/query/") || !f.called("/v2/post/publish/video/init/") || f.called("/v2/post/publish/inbox/video/init/") {
		t.Fatalf("paths %v", f.paths)
	}
	want := map[string]any{"title": "Five birds that pick locks #birds", "privacy_level": "PUBLIC_TO_EVERYONE", "disable_comment": false,
		"disable_duet": true, "disable_stitch": true, "brand_organic_toggle": true, "brand_content_toggle": false, "is_aigc": true,
		"video_cover_timestamp_ms": 1500.0}
	if got := f.inits[0]["post_info"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("post_info %v", got)
	}
	src := f.inits[0]["source_info"].(map[string]any)
	if src["source"] != "FILE_UPLOAD" || src["video_size"] != 99_000_000.0 || src["chunk_size"] != 33554432.0 || src["total_chunk_count"] != 2.0 {
		t.Fatalf("source_info %v", src)
	}
	if strings.Join(f.ranges, " ") != "bytes 0-33554431/99000000 bytes 33554432-98999999/99000000" {
		t.Fatalf("chunks %v", f.ranges)
	}
}

func TestTikTokDirectPostResumes(t *testing.T) {
	f := &fakeTikTok{status: []string{`{"status":"PROCESSING_UPLOAD","uploaded_bytes":40000000}`, `{"status":"PUBLISH_COMPLETE"}`}}
	f.serve(t)
	j := tiktokJob(t, 99_000_000, map[string]any{"mode": "post", "privacy_level": "SELF_ONLY"})
	j.Session = &Session{URL: tiktokAPI + "/upload", ID: "p1", ExpiresAt: time.Now().Add(time.Hour)}
	res, err := tiktok{}.Publish(context.Background(), j)
	if err != nil || res.Status != StatusPublished || res.Note != "Only you can see it on TikTok." {
		t.Fatalf("%+v %v", res, err)
	}
	if len(f.inits) != 0 || len(f.ranges) != 1 || f.ranges[0] != "bytes 33554432-98999999/99000000" {
		t.Fatalf("inits %v chunks %v", f.inits, f.ranges)
	}
}

func TestTikTokFailReasonsArePlain(t *testing.T) {
	for reason, want := range map[string]string{
		"duration_check_failed":     "length",
		"frame_rate_check_failed":   "frame rate",
		"picture_size_check_failed": "4096 pixels",
		"file_format_check_failed":  "MP4 or MOV",
		"spam_risk_text":            "caption as spam",
		"spam_risk":                 "risky",
		"auth_removed":              "Reconnect TikTok",
		"internal":                  "Retry in a few minutes",
		"publish_cancelled":         "cancelled",
	} {
		f := &fakeTikTok{status: []string{`{"status":"FAILED","fail_reason":"` + reason + `"}`}}
		f.serve(t)
		_, err := tiktok{}.Publish(context.Background(), tiktokJob(t, 1000, map[string]any{"mode": "post", "privacy_level": "SELF_ONLY"}))
		if err == nil || !strings.Contains(plain(err), want) || strings.Contains(plain(err), reason) {
			t.Errorf("%s: %v", reason, err)
		}
	}
}

func TestTikTokUnauditedClient(t *testing.T) {
	f := &fakeTikTok{initErr: "unaudited_client_can_only_post_to_private_accounts"}
	f.serve(t)
	_, err := tiktok{}.Publish(context.Background(), tiktokJob(t, 1000, map[string]any{"mode": "post", "privacy_level": "PUBLIC_TO_EVERYONE"}))
	if err == nil || plain(err) != "TikTok has not approved Myna for public posts yet. Switch your TikTok account to private, or wait for the approval." {
		t.Fatal(err)
	}
}

func TestTikTokPrivateAccount(t *testing.T) {
	f := &fakeTikTok{
		creator: strings.Replace(tiktokCreatorJSON, `["PUBLIC_TO_EVERYONE","MUTUAL_FOLLOW_FRIENDS","SELF_ONLY"]`, `["FOLLOWER_OF_CREATOR","MUTUAL_FOLLOW_FRIENDS","SELF_ONLY"]`, 1),
		status:  []string{`{"status":"PUBLISH_COMPLETE"}`},
	}
	f.serve(t)
	_, err := tiktok{}.Publish(context.Background(), tiktokJob(t, 1000, map[string]any{"mode": "post", "privacy_level": "PUBLIC_TO_EVERYONE"}))
	if err == nil || !strings.Contains(err.Error(), "does not offer") || f.called("/v2/post/publish/video/init/") {
		t.Fatalf("a private account was posted to everyone: %v", err)
	}
	res, err := tiktok{}.Publish(context.Background(), tiktokJob(t, 1000, map[string]any{"mode": "post", "privacy_level": "FOLLOWER_OF_CREATOR"}))
	if err != nil || res.Status != StatusPublished || !strings.Contains(res.Note, "TikTok has not approved Myna for public posts yet") {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestTikTokDurationOverTheLimit(t *testing.T) {
	f := &fakeTikTok{}
	f.serve(t)
	j := tiktokJob(t, 1000, map[string]any{"mode": "post", "privacy_level": "SELF_ONLY"})
	j.Media[0].Duration = 200
	_, err := tiktok{}.Publish(context.Background(), j)
	if err == nil || !strings.Contains(err.Error(), "up to 3:00 and this one is 3:20") || f.called("/v2/post/publish/video/init/") {
		t.Fatal(err)
	}
}

func TestTikTokInteractionsTheCreatorTurnedOff(t *testing.T) {
	off := strings.NewReplacer(`"comment_disabled":false`, `"comment_disabled":true`, `"duet_disabled":false`, `"duet_disabled":true`,
		`"stitch_disabled":false`, `"stitch_disabled":true`)
	f := &fakeTikTok{creator: off.Replace(tiktokCreatorJSON), status: []string{`{"status":"PUBLISH_COMPLETE"}`}}
	f.serve(t)
	j := tiktokJob(t, 1000, map[string]any{"mode": "post", "privacy_level": "SELF_ONLY", "allow_comment": true, "allow_duet": true, "allow_stitch": true})
	if _, err := (tiktok{}).Publish(context.Background(), j); err != nil {
		t.Fatal(err)
	}
	info := f.inits[0]["post_info"].(map[string]any)
	if info["disable_comment"] != true || info["disable_duet"] != true || info["disable_stitch"] != true {
		t.Fatalf("post_info %v", info)
	}
}

func TestTikTokOptionRules(t *testing.T) {
	d := tiktokDescription
	for _, tc := range []struct {
		name string
		in   map[string]any
		bad  string
		out  map[string]any
	}{
		{"privacy has no default", map[string]any{}, "Choose who can view this video", nil},
		{"draft drops the post options", map[string]any{"mode": "draft", "privacy_level": "SELF_ONLY", "allow_comment": true, "disclose": true},
			"", map[string]any{"mode": "draft"}},
		{"plain post", map[string]any{"privacy_level": "PUBLIC_TO_EVERYONE", "allow_duet": true},
			"", map[string]any{"mode": "post", "privacy_level": "PUBLIC_TO_EVERYONE", "allow_duet": true}},
		{"disclosure needs a choice", map[string]any{"privacy_level": "PUBLIC_TO_EVERYONE", "disclose": true}, "You need to indicate", nil},
		{"branded content cannot be private", map[string]any{"privacy_level": "SELF_ONLY", "disclose": true, "brand_content": true}, "cannot be set to private", nil},
		{"your brand can be private", map[string]any{"privacy_level": "SELF_ONLY", "disclose": true, "brand_organic": true}, "", nil},
		{"choices without disclosure are dropped", map[string]any{"privacy_level": "SELF_ONLY", "brand_content": true},
			"", map[string]any{"mode": "post", "privacy_level": "SELF_ONLY"}},
	} {
		out, bad := d.check(tc.in)
		var problems []string
		for _, b := range bad {
			problems = append(problems, b)
		}
		all := strings.Join(problems, " | ")
		if tc.bad == "" && len(bad) > 0 || tc.bad != "" && !strings.Contains(all, tc.bad) {
			t.Errorf("%s: %v", tc.name, bad)
		}
		if tc.out != nil && !reflect.DeepEqual(out, tc.out) {
			t.Errorf("%s: out %v", tc.name, out)
		}
	}
}

func TestTikTokDraftModeIsUnchanged(t *testing.T) {
	f := &fakeTikTok{status: []string{`{"status":"SEND_TO_USER_INBOX"}`}}
	f.serve(t)
	for _, opts := range []map[string]any{{"mode": "draft"}, nil} {
		f.inits = nil
		res, err := tiktok{}.Publish(context.Background(), tiktokJob(t, 1000, opts))
		if err != nil || res.Status != StatusDraft || !strings.Contains(res.Note, "TikTok inbox") {
			t.Fatalf("%v: %+v %v", opts, res, err)
		}
		if len(f.inits) != 1 || f.inits[0]["post_info"] != nil {
			t.Fatalf("init %v", f.inits)
		}
	}
	if f.called("/v2/post/publish/video/init/") || f.called("/v2/post/publish/creator_info/query/") {
		t.Fatalf("a draft went the direct way: %v", f.paths)
	}
}

func TestTikTokLoginWithoutDirectPostNeedsAReconnect(t *testing.T) {
	_, ps, _, _ := platformsFor(t)
	ps.store.Put("account/t-old", Account{ID: "t-old", Platform: "tiktok", Name: "Old", Connected: true, Scope: "user.info.basic,video.upload"})
	ps.store.Put("account/t-new", Account{ID: "t-new", Platform: "tiktok", Name: "New", Connected: true, Scope: "user.info.basic,video.upload,video.publish"})
	ps.store.Put("account/y", Account{ID: "y", Platform: "youtube", Name: "Y", Connected: true})
	all, err := ps.Accounts()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, a := range all {
		got[a.ID] = a.Status + " " + a.Reason
	}
	want := map[string]string{"t-old": "needsReconnect TikTok needs the permission to post directly.", "t-new": "ok ", "y": "ok "}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%v", got)
	}
	if !strings.Contains(tiktokScopes, "video.publish") || !slices.ContainsFunc(tiktokDescription.Setup, func(s string) bool {
		return strings.Contains(s, "Direct Post") && strings.Contains(s, "video.publish")
	}) {
		t.Fatal("the login or the setup steps do not ask for video.publish")
	}
}

func TestTikTokPlansSayHowItGoesOut(t *testing.T) {
	h := newHarness(t)
	h.addAccount("tiktok", "a-tt")
	var a Account
	h.store.Get("account/a-tt", &a)
	a.Scope = "user.info.basic,video.upload,video.publish"
	h.store.Put("account/a-tt", a)
	at := start.Add(3 * time.Hour)
	plans, err := h.posts.Plans(NewPost{Targets: []Target{
		{ID: "post", AccountID: "a-tt"},
		{ID: "draft", AccountID: "a-tt", Options: map[string]any{"mode": "draft"}},
		{ID: "later", AccountID: "a-tt", ScheduleAt: &at, Options: map[string]any{"mode": "post"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if plans[0].Text != "Myna will post it on TikTok now." || plans[1].Text != "Myna will send it to your TikTok drafts now." ||
		!strings.Contains(plans[2].Text, "to post it on TikTok. If it is closed then") {
		t.Fatalf("%+v", plans)
	}
}

func TestTikTokLiveNeedsAPublicPost(t *testing.T) {
	if live, _, err := (tiktok{}).Live(t.Context(), "", "7000000000000000000"); !live || err != nil {
		t.Fatalf("a public post is live: %v %v", live, err)
	}
	if live, _, err := (tiktok{}).Live(t.Context(), "", ""); live || err == nil {
		t.Fatalf("a post with no public ID has no link: %v %v", live, err)
	}
	if !describe("tiktok").Links {
		t.Fatal("TikTok should allow follow-ups")
	}
}
