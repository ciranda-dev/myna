// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ciranda-dev/myna/internal/secret"
	"github.com/ciranda-dev/myna/internal/web"
)

type pagesWorld struct {
	li      *fakeLinkedIn
	plats   *PlatformService
	authURL atomic.Value
	deny    atomic.Bool
}

func newPagesWorld(t *testing.T) *pagesWorld {
	w := &pagesWorld{li: newFakeLinkedIn(t)}
	w.li.orgs = map[string]string{
		"100000001": `{"id":100000001,"localizedName":"Ciranda","logoV2":{"original":"urn:li:digitalmediaAsset:LOGO1","cropped":"urn:li:digitalmediaAsset:LOGO1"}}`,
		"2414183":   `{"id":2414183,"localizedName":"Kolo"}`,
	}
	w.li.acls = `{"role":"ADMINISTRATOR","organization":"urn:li:organization:100000001","roleAssignee":"urn:li:person:p1","state":"APPROVED"},
		{"role":"ADMINISTRATOR","organizationTarget":"urn:li:organization:2414183","roleAssignee":"urn:li:person:p1","state":"APPROVED"}`
	acc, _ := newService(t)
	if _, err := acc.Create("Daniel"); err != nil {
		t.Fatal(err)
	}
	w.plats = newPlatformService(acc.store, acc)
	if _, err := w.plats.SetKeys("linkedin-pages", "pages-client", "pages-secret"); err != nil {
		t.Fatal(err)
	}
	oldPort, oldOpen := linkedinPort, openBrowser
	linkedinPort = 0
	openBrowser = func(u string) {
		w.authURL.Store(u)
		go func() {
			q, _ := url.Parse(u)
			back := q.Query().Get("redirect_uri") + "?state=" + url.QueryEscape(q.Query().Get("state")) + "&code=c1"
			if w.deny.Load() {
				back += "&error=unauthorized_scope_error&error_description=" + url.QueryEscape("Scope \"w_organization_social\" is not authorized for your application")
			}
			if resp, err := http.Get(back); err == nil {
				resp.Body.Close()
			}
		}()
	}
	t.Cleanup(func() { linkedinPort, openBrowser = oldPort, oldOpen })
	return w
}

func TestLinkedInPagesConnectAddsEveryPageOnce(t *testing.T) {
	w := newPagesWorld(t)
	first, err := w.plats.Connect(context.Background(), "linkedin-pages")
	if err != nil {
		t.Fatal(err)
	}
	if first.Name != "Ciranda" || first.ExternalID != "100000001" || first.Platform != "linkedin-pages" {
		t.Fatalf("first %+v", first)
	}
	q, _ := url.Parse(w.authURL.Load().(string))
	if q.Query().Get("scope") != "rw_organization_admin w_organization_social" || q.Query().Get("client_id") != "pages-client" ||
		!strings.HasSuffix(q.Query().Get("redirect_uri"), "/linkedin/callback") {
		t.Fatalf("authorize %s", q)
	}
	if w.li.form.Get("client_secret") != "pages-secret" {
		t.Fatalf("token request %v", w.li.form)
	}
	w.li.mu.Lock()
	w.li.orgs["2414183"] = `{"id":2414183,"localizedName":"Kolo Labs"}`
	w.li.mu.Unlock()
	if _, err := w.plats.Connect(context.Background(), "linkedin-pages"); err != nil {
		t.Fatal(err)
	}
	all, _ := w.plats.Accounts()
	if len(all) != 2 {
		t.Fatalf("%d accounts after reconnecting", len(all))
	}
	byPage := map[string]Account{}
	for _, a := range all {
		byPage[a.ExternalID] = a
		if a.Platform != "linkedin-pages" || a.AuthorizedBy != "urn:li:person:p1" || a.Status != AccountOK {
			t.Fatalf("account %+v", a)
		}
		if a.ExpiresAt == nil || time.Until(*a.ExpiresAt) < 59*24*time.Hour || time.Until(*a.ExpiresAt) > 61*24*time.Hour {
			t.Fatalf("expires %v", a.ExpiresAt)
		}
		if tok, err := w.plats.access(context.Background(), a.ID); err != nil || tok != "li-token" {
			t.Fatalf("access %q %v", tok, err)
		}
	}
	ciranda, kolo := byPage["100000001"], byPage["2414183"]
	if ciranda.ID != first.ID || ciranda.Name != "Ciranda" || ciranda.Photo != "https://media.example/ciranda.png" || kolo.Name != "Kolo Labs" || kolo.Photo != "" {
		t.Fatalf("pages %+v", byPage)
	}
	infos, _ := w.plats.Platforms()
	i := slices.IndexFunc(infos, func(p PlatformInfo) bool { return p.ID == "linkedin" })
	if i < 0 || infos[i].HasKeys {
		t.Fatal("the pages keys changed the personal LinkedIn")
	}
}

func TestLinkedInPagesConnectWithoutAPage(t *testing.T) {
	w := newPagesWorld(t)
	w.li.acls = ""
	_, err := w.plats.Connect(context.Background(), "linkedin-pages")
	if err == nil || !strings.Contains(err.Error(), "administers no LinkedIn Page") {
		t.Fatal(err)
	}
	if all, _ := w.plats.Accounts(); len(all) != 0 {
		t.Fatalf("accounts %+v", all)
	}
}

func TestLinkedInPagesNotApprovedYet(t *testing.T) {
	w := newPagesWorld(t)
	w.li.aclStatus = http.StatusForbidden
	if _, err := w.plats.Connect(context.Background(), "linkedin-pages"); err == nil || !strings.Contains(err.Error(), "LinkedIn has not approved page posting for this app yet") {
		t.Fatalf("403: %v", err)
	}
	w.deny.Store(true)
	if _, err := w.plats.Connect(context.Background(), "linkedin-pages"); err == nil || !strings.Contains(err.Error(), "LinkedIn has not approved page posting for this app yet") {
		t.Fatalf("scope refused: %v", err)
	}
}

func pageJob() Job {
	j := linkedinJob()
	j.Owner, j.Options = "100000001", map[string]any{}
	return j
}

func TestLinkedInPagesPublish(t *testing.T) {
	f := newFakeLinkedIn(t)
	thumbs := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		w.Write([]byte("\xff\xd8\xff card"))
	}))
	defer thumbs.Close()
	old := thumbClient.Transport
	thumbClient.Transport = thumbs.Client().Transport
	defer func() { thumbClient.Transport = old }()
	page := linkedin{pages: true}

	j := pageJob()
	j.Description = "Hello #go"
	if _, err := page.Publish(context.Background(), j); err != nil {
		t.Fatal(err)
	}
	j = pageJob()
	j.Link = &Link{URL: "https://youtu.be/abc", Title: "My take", Thumbnail: thumbs.URL + "/t.jpg"}
	if res, err := page.Publish(context.Background(), j); err != nil || res.Note != "" {
		t.Fatalf("%+v %v", res, err)
	}
	video := make([]byte, 5<<20)
	j = pageJob()
	j.Title = "My video"
	j.Media = []Media{{Path: writeTemp(t, "v.mp4", video), Kind: "video", Type: "video/mp4", Size: int64(len(video))}}
	res, err := page.Publish(context.Background(), j)
	if err != nil || res.ExternalID != "urn:li:share:3" {
		t.Fatalf("%+v %v", res, err)
	}
	sent := f.sent()
	for _, b := range sent {
		if b["author"] != "urn:li:organization:100000001" || b["visibility"] != "PUBLIC" {
			t.Fatalf("post %v", b)
		}
	}
	if sent[0]["commentary"] != "Hello {hashtag|\\#|go}" || sent[0]["content"] != nil {
		t.Fatalf("text post %v", sent[0])
	}
	if a := sent[1]["content"].(map[string]any)["article"].(map[string]any); a["source"] != "https://youtu.be/abc" || a["thumbnail"] != "urn:li:image:I1" {
		t.Fatalf("link card %v", a)
	}
	if m := sent[2]["content"].(map[string]any)["media"].(map[string]any); m["id"] != "urn:li:video:V1" || m["title"] != "My video" {
		t.Fatalf("video %v", m)
	}
	if len(f.owners) != 2 || f.owners[0] != "urn:li:organization:100000001" || f.owners[1] != "urn:li:organization:100000001" {
		t.Fatalf("uploads owned by %v", f.owners)
	}
	if slices.Contains(f.paths, "GET /v2/userinfo") {
		t.Fatal("a page post asked who the person is")
	}
}

func TestLinkedInPagesAnswers(t *testing.T) {
	f := newFakeLinkedIn(t)
	for _, tc := range []struct {
		status int
		want   string
	}{
		{401, "Reconnect LinkedIn Pages"},
		{403, "LinkedIn has not approved page posting for this app yet"},
		{429, "asked to wait 2m0s"},
		{500, "may have been posted"},
	} {
		f.answer(func(int) (int, http.Header) { return tc.status, http.Header{"Retry-After": {"120"}} })
		_, err := linkedin{pages: true}.Publish(context.Background(), pageJob())
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%d: %v", tc.status, err)
		}
		var rl *web.RateLimitError
		if tc.status == 429 && !errors.As(err, &rl) {
			t.Error("429 is not a rate limit")
		}
	}
	j := pageJob()
	j.Owner = ""
	if _, err := (linkedin{pages: true}).Publish(context.Background(), j); err == nil || !strings.Contains(err.Error(), "Reconnect LinkedIn Pages") {
		t.Fatal(err)
	}
}

func newPageFollowWorld(t *testing.T) *linkedinWorld {
	w := newLinkedInWorld(t)
	registered = append(registered, linkedin{pages: true})
	w.addAccount("linkedin-pages", "a-page")
	secret.Save(platformService, tokenName(w.person, "a-page"), "li-token")
	w.setPageExpiry(time.Now().Add(60 * 24 * time.Hour))
	return w
}

func (w *linkedinWorld) setPageExpiry(at time.Time) {
	var a Account
	w.store.Get("account/a-page", &a)
	a.Name, a.ExternalID, a.ExpiresAt = "Ciranda", "100000001", &at
	w.store.Put("account/a-page", a)
	w.plats.forgetToken("a-page")
}

func (w *linkedinWorld) pagePost(at *time.Time) Post {
	return w.publish(NewPost{Media: []string{w.media}, Title: "New video", Description: "About it", ScheduleAt: at,
		Targets: []Target{{ID: "yt", AccountID: "a-yt"}, {ID: "page", AccountID: "a-page", After: "yt", Text: "Out now: {title} {link}"}}})
}

func TestLinkedInPagesFollowsAYouTubeVideo(t *testing.T) {
	w := newPageFollowWorld(t)
	p := w.pagePost(nil)
	p = w.waitFor(p.ID, "the page post", func(p Post) bool { return status(p, "page") == StatusPublished })
	sent := w.li.sent()
	if len(sent) != 1 || sent[0]["author"] != "urn:li:organization:100000001" || sent[0]["commentary"] != "Out now: New video https://youtu.be/vid\\_1" {
		t.Fatalf("posts %v", sent)
	}
	article := sent[0]["content"].(map[string]any)["article"].(map[string]any)
	if article["source"] != "https://youtu.be/vid_1" || article["thumbnail"] != "urn:li:image:I1" || w.li.owners[0] != "urn:li:organization:100000001" {
		t.Fatalf("article %v, owners %v", article, w.li.owners)
	}
	if page := p.target("page"); page.URL != "https://www.linkedin.com/feed/update/urn:li:share:1/" {
		t.Fatalf("target %+v", page)
	}
}

func TestLinkedInPagesRateLimitTriesAgainLater(t *testing.T) {
	w := newPageFollowWorld(t)
	w.li.answer(func(n int) (int, http.Header) {
		if n == 1 {
			return http.StatusTooManyRequests, http.Header{"Retry-After": {"120"}}
		}
		return http.StatusCreated, nil
	})
	p := w.pagePost(nil)
	p = w.waitFor(p.ID, "the wait", func(p Post) bool { return status(p, "page") == StatusScheduled && len(w.li.sent()) == 1 })
	if next := p.target("page").NextRun; next == nil || !next.Equal(w.clock.Now().Add(2*time.Minute)) {
		t.Fatalf("next run %v", next)
	}
	w.clock.Add(2 * time.Minute)
	w.waitFor(p.ID, "the page post", func(p Post) bool { return status(p, "page") == StatusPublished })
}

func TestLinkedInPagesLoginEndedBeforeTheFollowUp(t *testing.T) {
	w := newPageFollowWorld(t)
	at := start.Add(time.Hour)
	p := w.pagePost(&at)
	w.waitFor(p.ID, "the upload", func(p Post) bool { return status(p, "yt") == StatusScheduled })
	w.setPageExpiry(time.Now().Add(-time.Minute))
	w.clock.Add(time.Hour)
	p = w.waitFor(p.ID, "the failure", func(p Post) bool { return status(p, "page") == StatusFailed })
	if note := p.target("page").Note; !strings.Contains(note, "Ciranda on LinkedIn Pages needs to be reconnected") {
		t.Fatalf("note %q", note)
	}
	if len(w.li.sent()) != 0 {
		t.Fatal("posted with an expired login")
	}
}
