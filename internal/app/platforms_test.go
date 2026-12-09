// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ciranda-dev/myna/internal/secret"
)

// fakeGoogle stands in for Google's login and the YouTube channel list. Each login code picks a channel: c1 and c3
// are the same channel, c2 a brand channel of the same Google account.
type fakeGoogle struct {
	mu      sync.Mutex
	logins  int
	revoked []string
}

func (g *fakeGoogle) serve(t *testing.T) {
	channels := map[string][2]string{"c1": {"UC1", "Main"}, "c2": {"UC2", "Brand"}, "c3": {"UC1", "Main renamed"}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		defer g.mu.Unlock()
		switch r.URL.Path {
		case "/token":
			r.ParseForm()
			switch {
			case r.Form.Get("client_secret") != "secret":
				http.Error(w, `{"error":"invalid_client"}`, 401)
			case r.Form.Get("grant_type") == "authorization_code":
				code := r.Form.Get("code")
				json.NewEncoder(w).Encode(map[string]any{"access_token": "acc-" + code, "refresh_token": "ref-" + code, "expires_in": 3599})
			case strings.HasPrefix(r.Form.Get("refresh_token"), "revoked"):
				http.Error(w, `{"error":"invalid_grant","error_description":"Token has been expired or revoked."}`, 400)
			default:
				json.NewEncoder(w).Encode(map[string]any{"access_token": "acc-" + strings.TrimPrefix(r.Form.Get("refresh_token"), "ref-"), "expires_in": 3599})
			}
		case "/revoke":
			r.ParseForm()
			g.revoked = append(g.revoked, r.Form.Get("token"))
		case "/api/channels":
			ch := channels[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer acc-")]
			json.NewEncoder(w).Encode(map[string]any{"items": []any{map[string]any{"id": ch[0], "snippet": map[string]any{"title": ch[1]}}}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	oldToken, oldRevoke, oldAPI, oldOpen := googleTokenURL, googleRevokeURL, youtubeAPI, openBrowser
	googleTokenURL, googleRevokeURL, youtubeAPI = srv.URL+"/token", srv.URL+"/revoke", srv.URL+"/api"
	openBrowser = func(auth string) {
		u, _ := url.Parse(auth)
		q := u.Query()
		g.mu.Lock()
		g.logins++
		code := []string{"c1", "c2", "c3"}[(g.logins-1)%3]
		g.mu.Unlock()
		go http.Get(q.Get("redirect_uri") + "?" + url.Values{"state": {q.Get("state")}, "code": {code}}.Encode())
	}
	t.Cleanup(func() {
		googleTokenURL, googleRevokeURL, youtubeAPI, openBrowser = oldToken, oldRevoke, oldAPI, oldOpen
	})
}

func platformsFor(t *testing.T) (*AccountService, *PlatformService, *keychain, string) {
	acc, kc := newService(t)
	me, err := acc.Create("Daniel")
	if err != nil {
		t.Fatal(err)
	}
	return acc, newPlatformService(acc.store, acc), kc, me.Person
}

func TestSeveralYouTubeChannels(t *testing.T) {
	g := &fakeGoogle{}
	g.serve(t)
	acc, ps, kc, person := platformsFor(t)
	ctx := context.Background()
	if _, err := ps.Connect(ctx, "youtube"); err == nil {
		t.Fatal("connected without keys")
	}
	if _, err := ps.SetKeys("youtube", " client ", " secret "); err != nil {
		t.Fatal(err)
	}
	main, err := ps.Connect(ctx, "youtube")
	if err != nil {
		t.Fatal(err)
	}
	brand, err := ps.Connect(ctx, "youtube")
	if err != nil {
		t.Fatal(err)
	}
	again, err := ps.Connect(ctx, "youtube")
	if err != nil {
		t.Fatal(err)
	}
	if main.ExternalID != "UC1" || brand.ExternalID != "UC2" || main.ID == brand.ID || again.ID != main.ID || again.Name != "Main renamed" {
		t.Fatalf("accounts %+v %+v %+v", main, brand, again)
	}
	all, _ := ps.Accounts()
	if len(all) != 2 || all[0].Status != AccountOK || all[1].Status != AccountOK {
		t.Fatalf("accounts %+v", all)
	}
	if kc.get(tokenName(person, main.ID)) != "ref-c3" || kc.get(tokenName(person, brand.ID)) != "ref-c2" {
		t.Fatal("each account keeps its own login")
	}

	ps.forgetToken(brand.ID)
	kc.set(tokenName(person, brand.ID), "revoked")
	if _, err := ps.access(ctx, brand.ID); err == nil || !strings.Contains(err.Error(), "Brand on YouTube needs to be reconnected") {
		t.Fatalf("revoked login: %v", err)
	}
	all, _ = ps.Accounts()
	if all[0].ID != brand.ID || all[0].Status != AccountNeedsReconnect {
		t.Fatalf("after revoke %+v", all)
	}
	if a, err := ps.access(ctx, main.ID); err != nil || a != "acc-c3" {
		t.Fatalf("the other channel: %q %v", a, err)
	}

	if _, err := ps.Disconnect(ctx, main.ID); err != nil {
		t.Fatal(err)
	}
	if kc.get(tokenName(person, main.ID)) != "" || len(g.revoked) != 1 || g.revoked[0] != "ref-c3" {
		t.Fatalf("disconnect left the login: %v", g.revoked)
	}
	if _, err := ps.access(ctx, main.ID); err == nil {
		t.Fatal("a disconnected account still posts")
	}

	if _, err := ps.SetKeys("youtube", "other-client", "secret"); err != nil {
		t.Fatal(err)
	}
	if err := acc.LogOut(); err != nil {
		t.Fatal(err)
	}
	if kc.len() != 0 {
		t.Fatalf("log out left %d secrets", kc.len())
	}
}

func TestGoogleTestingReconnect(t *testing.T) {
	g := &fakeGoogle{}
	g.serve(t)
	_, ps, kc, person := platformsFor(t)
	ctx := context.Background()
	ps.SetKeys("youtube", "client", "secret")
	a, err := ps.Connect(ctx, "youtube")
	if err != nil {
		t.Fatal(err)
	}
	if a.ConnectedAt == nil || time.Since(*a.ConnectedAt) > time.Minute {
		t.Fatalf("connected at %v", a.ConnectedAt)
	}

	ps.forgetToken(a.ID)
	kc.set(tokenName(person, a.ID), "revoked")
	if _, err := ps.access(ctx, a.ID); err == nil || !strings.Contains(err.Error(), "probably still in Testing") {
		t.Fatalf("a login ended within a week: %v", err)
	}
	if all, _ := ps.Accounts(); all[0].Status != AccountNeedsReconnect || all[0].Reason != googleTesting {
		t.Fatalf("after the week %+v", all[0])
	}
	if a, err = ps.Connect(ctx, "youtube"); err != nil || a.Reason != "" {
		t.Fatalf("reconnect kept the reason: %+v %v", a, err)
	}

	old := time.Now().Add(-9 * 24 * time.Hour)
	a.ConnectedAt = &old
	ps.store.Put("account/"+a.ID, *a)
	ps.forgetToken(a.ID)
	kc.set(tokenName(person, a.ID), "revoked")
	if _, err := ps.access(ctx, a.ID); err == nil || strings.Contains(err.Error(), "Testing") {
		t.Fatalf("an older login: %v", err)
	}
	if all, _ := ps.Accounts(); all[0].Reason != "" {
		t.Fatalf("an older login has a reason: %+v", all[0])
	}
}

func TestNewKeysDisconnectOldLogins(t *testing.T) {
	g := &fakeGoogle{}
	g.serve(t)
	_, ps, kc, person := platformsFor(t)
	ps.SetKeys("youtube", "client", "secret")
	a, err := ps.Connect(context.Background(), "youtube")
	if err != nil {
		t.Fatal(err)
	}
	ps.SetKeys("youtube", "client", "secret")
	if kc.get(tokenName(person, a.ID)) == "" {
		t.Fatal("pasting the same keys again dropped the login")
	}
	ps.SetKeys("youtube", "another", "secret")
	all, _ := ps.Accounts()
	if kc.get(tokenName(person, a.ID)) != "" || all[0].Status != AccountNeedsReconnect {
		t.Fatal("a login of the old client was kept")
	}
	if _, err := ps.RemoveKeys(context.Background(), "youtube"); err != nil {
		t.Fatal(err)
	}
	if kc.get(secretName(person, "youtube")) != "" {
		t.Fatal("the secret stayed")
	}
}

func TestExpiringLogins(t *testing.T) {
	_, ps, _, _ := platformsFor(t)
	soon, past := time.Now().Add(3*24*time.Hour), time.Now().Add(-time.Hour)
	ps.store.Put("account/a", Account{ID: "a", Platform: "youtube", Name: "A", Connected: true, ExpiresAt: &soon})
	ps.store.Put("account/b", Account{ID: "b", Platform: "youtube", Name: "B", Connected: true, ExpiresAt: &past})
	all, _ := ps.Accounts()
	if all[0].Status != AccountExpiresSoon || all[1].Status != AccountNeedsReconnect {
		t.Fatalf("%+v", all)
	}
	if _, err := ps.access(context.Background(), "b"); err == nil || !strings.Contains(err.Error(), "B on YouTube needs to be reconnected") {
		t.Fatal(err)
	}
}

func TestTikTokKeepsItsNewRefreshToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		json.NewEncoder(w).Encode(map[string]any{"access_token": "a2", "refresh_token": "r2", "expires_in": 86400})
	}))
	defer srv.Close()
	old := tiktokAPI
	tiktokAPI = srv.URL
	defer func() { tiktokAPI = old }()
	_, ps, kc, person := platformsFor(t)
	ps.SetKeys("tiktok", "key", "secret")
	kc.set(tokenName(person, "t1"), "r1")
	ps.store.Put("account/t1", Account{ID: "t1", Platform: "tiktok", Name: "T", Connected: true})
	if a, err := ps.access(context.Background(), "t1"); err != nil || a != "a2" || kc.get(tokenName(person, "t1")) != "r2" {
		t.Fatalf("%q %v %q", a, err, kc.get(tokenName(person, "t1")))
	}
}

// oldFiles writes what the first version of Myna left on the owner's Mac.
func oldFiles(t *testing.T, acc *AccountService, kc *keychain, person string) {
	me, _ := acc.Current()
	old := map[string]any{"name": "Daniel", "person": person, "device": me.Device, "words": "checked", "photo": "data:image/png;base64,AAAA"}
	b, _ := json.Marshal(old)
	os.WriteFile(filepath.Join(acc.dir, "account.json"), b, 0o600)
	os.RemoveAll(acc.store.dir)
	os.WriteFile(filepath.Join(acc.dir, "platforms.json"), []byte(`{
  "youtube": {"id": "youtube", "clientId": "yt-client", "hasKeys": true, "connected": true, "name": "Daniel Channel", "photo": "https://yt/p.jpg"},
  "tiktok": {"id": "tiktok", "clientId": "tt-key", "hasKeys": true, "connected": false, "name": "", "photo": ""}
}`), 0o600)
	os.WriteFile(filepath.Join(acc.dir, "posts.json"), []byte(`[
  {"id": "p1", "title": "First", "description": "d", "video": "first.mp4", "createdAt": "2026-11-30T10:00:00Z", "publishAt": "",
   "targets": [{"platform": "youtube", "status": "published", "progress": 1, "url": "https://youtu.be/abc", "note": "Unlisted"},
               {"platform": "tiktok", "status": "failed", "progress": 0, "url": "", "note": "TikTok: spam"}]},
  {"id": "p2", "title": "Later", "description": "", "video": "later.mp4", "createdAt": "2026-11-30T11:00:00Z", "publishAt": "2026-12-24T18:00:00Z",
   "targets": [{"platform": "youtube", "status": "scheduled", "progress": 1, "url": "https://youtu.be/xyz", "note": ""}]}
]`), 0o600)
	kc.set(person+"/youtube.secret", "yt-secret")
	kc.set(person+"/youtube.refresh", "yt-refresh")
	kc.set(person+"/tiktok.secret", "tt-secret")
}

func TestMigrationKeepsTheOwnersConnection(t *testing.T) {
	acc, ps, kc, person := platformsFor(t)
	oldFiles(t, acc, kc, person)
	if err := migrate(acc.dir, acc.store); err != nil {
		t.Fatal(err)
	}
	me, _ := acc.Current()
	if me.Name != "Daniel" || me.Photo == "" {
		t.Fatalf("profile %+v", me)
	}
	if b, _ := os.ReadFile(filepath.Join(acc.dir, "account.json")); strings.Contains(string(b), "Daniel") {
		t.Fatal("the name stayed in the device file")
	}
	infos, _ := ps.Platforms()
	if infos[0].ClientID != "yt-client" || !infos[0].HasKeys || infos[1].ClientID != "tt-key" {
		t.Fatalf("keys %+v", infos)
	}
	all, _ := ps.Accounts()
	if len(all) != 1 || all[0].ID != "youtube" || all[0].Name != "Daniel Channel" || all[0].Status != AccountOK || all[0].ExternalID != "" {
		t.Fatalf("accounts %+v", all)
	}
	if kc.get(tokenName(person, "youtube")) != "yt-refresh" || kc.get(person+"/youtube.refresh") != "" ||
		kc.get(person+"/youtube.secret") != "yt-secret" || kc.get(person+"/tiktok.secret") != "tt-secret" {
		t.Fatalf("keychain %v", kc.items)
	}
	posts := newPostService(acc.store, acc.dir, acc, ps)
	list, _ := posts.Posts(PostFilter{})
	if len(list) != 2 || list[1].ID != "p1" || list[0].ID != "p2" {
		t.Fatalf("posts %+v", list)
	}
	p1, p2 := list[1], list[0]
	yt, tt := p1.Targets[0], p1.Targets[1]
	if yt.AccountID != "youtube" || yt.Status != StatusPublished || yt.URL != "https://youtu.be/abc" || yt.ExternalID != "abc" || yt.Note != "Unlisted" {
		t.Fatalf("youtube target %+v", yt)
	}
	if tt.AccountID != "" || tt.Status != StatusFailed || p1.Media[0].Name != "first.mp4" || p1.Status != "failed" || p1.OwnerDevice != me.Device {
		t.Fatalf("post %+v", p1)
	}
	if p2.ScheduleAt == nil || !p2.Targets[0].NextRun.Equal(*p2.ScheduleAt) || p2.Targets[0].Status != StatusScheduled {
		t.Fatalf("scheduled post %+v", p2)
	}
	for _, f := range []string{"platforms.json", "posts.json"} {
		if _, err := os.Stat(filepath.Join(acc.dir, f)); err == nil {
			t.Fatalf("%s is still there", f)
		}
	}
	before := kc.len()
	if err := migrate(acc.dir, acc.store); err != nil || kc.len() != before {
		t.Fatal("a second run changed something")
	}

	g := &fakeGoogle{}
	g.serve(t)
	kc.set(person+"/youtube.secret", "secret")
	kc.set(tokenName(person, "youtube"), "ref-c1")
	ps.fillMissing(context.Background())
	if all, _ = ps.Accounts(); all[0].ExternalID != "UC1" {
		t.Fatal("the channel ID was not filled in")
	}
	g.mu.Lock()
	g.logins = 0
	g.mu.Unlock()
	if a, err := ps.Connect(context.Background(), "youtube"); err != nil || a.ID != "youtube" {
		t.Fatalf("reconnecting made another account: %+v %v", a, err)
	}
}

func TestMigrationNeverLosesTheLogin(t *testing.T) {
	acc, _, kc, person := platformsFor(t)
	oldFiles(t, acc, kc, person)
	real := secret.Save
	secret.Save = func(service, account, value string) error { return os.ErrPermission }
	if err := migrate(acc.dir, acc.store); err == nil {
		t.Fatal("the migration went on without saving the login")
	}
	secret.Save = real
	if kc.get(person+"/youtube.refresh") != "yt-refresh" {
		t.Fatal("the old login was deleted")
	}
	kc.set(tokenName(person, "youtube"), "yt-refresh")
	kc.mu.Lock()
	delete(kc.items, person+"/youtube.refresh")
	kc.mu.Unlock()
	if err := migrate(acc.dir, acc.store); err != nil {
		t.Fatal(err)
	}
	var a Account
	if acc.store.Get("account/youtube", &a); !a.Connected || kc.get(tokenName(person, "youtube")) != "yt-refresh" {
		t.Fatalf("after a crash between steps: %+v", a)
	}
}
