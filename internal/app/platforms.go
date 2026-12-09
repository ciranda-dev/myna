// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ciranda-dev/myna/internal/secret"
	arsync "github.com/ciranda-dev/myna/internal/sync"
	"github.com/ciranda-dev/myna/internal/web"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const platformService = "dev.ciranda.myna.platforms"

const rotationWait = 5 * time.Second

var errUnknownPlatform = codeErr("unknown_platform", "Myna does not post there yet")

const (
	AccountOK             = "ok"
	AccountExpiresSoon    = "expiresSoon"
	AccountNeedsReconnect = "needsReconnect"
)

// Account is one login on a platform; a person can have several on the same one. Status is worked out when the
// accounts are listed.
type Account struct {
	ID         string `json:"id"`
	Platform   string `json:"platform"`
	Name       string `json:"name"`
	Photo      string `json:"photo"`
	ExternalID string `json:"externalId"`
	// AuthorizedBy is the person whose login posts for the account, such as a LinkedIn Page's administrator.
	AuthorizedBy string     `json:"authorizedBy,omitempty"`
	Connected    bool       `json:"connected"`
	ExpiresAt    *time.Time `json:"expiresAt,omitempty"`
	// ConnectedAt is when the person last gave the login: Google ends it 7 days later while its app is in Testing.
	ConnectedAt *time.Time `json:"connectedAt,omitempty"`
	Status      string     `json:"status"`
	// Reason says why it needs a reconnect, such as a missing permission; Scope is what the login granted.
	Reason string `json:"reason,omitempty"`
	Scope  string `json:"scope,omitempty"`
	// AgentsMayPublish lets the CLI and MCP post on this account without the owner approving each post.
	AgentsMayPublish bool `json:"agentsMayPublish"`
}

type PlatformInfo struct {
	Description
	ClientID string `json:"clientId"`
	HasKeys  bool   `json:"hasKeys"`
}

type keysRecord struct {
	ClientID string `json:"clientId"`
}

type cachedToken struct {
	access string
	until  time.Time
}

// PlatformService keeps one set of developer keys per platform and the accounts connected with them. Client
// secrets and tokens go to the keychain, the rest to the store.
type PlatformService struct {
	store    *Store
	accounts *AccountService
	// notify shows a system notification; the app sets it. muted are the kinds the person turned off on this device.
	notify  func(title, body string)
	mutedMu sync.Mutex
	muted   map[string]bool
	mu      sync.Mutex
	// refresh lets one refresh run at a time: TikTok's new refresh token must be saved before the next one.
	refresh sync.Mutex
	tokenMu sync.Mutex
	tokens  map[string]cachedToken
	// checked is closed once every login was checked after startup.
	checked chan struct{}
	// logins holds the browser login in progress for each platform; a new one replaces it.
	loginMu sync.Mutex
	logins  map[string]*login
}

type login struct {
	cancel context.CancelFunc
	done   chan struct{}
	mu     sync.Mutex
	url    string
}

type loginKey struct{}

// openLogin opens a login's page in the browser and keeps its address, so the same login can be opened again.
func openLogin(ctx context.Context, url string) {
	if l, ok := ctx.Value(loginKey{}).(*login); ok {
		l.mu.Lock()
		l.url = url
		l.mu.Unlock()
	}
	openBrowser(url)
}

func newPlatformService(store *Store, accounts *AccountService) *PlatformService {
	return &PlatformService{store: store, accounts: accounts, tokens: map[string]cachedToken{}, checked: make(chan struct{}), logins: map[string]*login{}}
}

func secretName(person, platform string) string { return person + "/" + platform + ".secret" }

func tokenName(person, account string) string { return person + "/account/" + account + ".refresh" }

// ServiceStartup checks every login now and once a day, so the window can ask to reconnect before a post fails.
func (s *PlatformService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	go func() {
		s.fillMissing(ctx)
		for first := true; ; first = false {
			s.checkAccounts(ctx)
			if first {
				close(s.checked)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(24 * time.Hour):
			}
		}
	}()
	return nil
}

func (s *PlatformService) checkAccounts(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("myna: checking accounts: %v", r)
		}
	}()
	all, err := s.Accounts()
	if err != nil {
		return
	}
	for _, a := range all {
		if a.Status == AccountNeedsReconnect || platformByID(a.Platform) == nil {
			continue
		}
		ctx, cancel := context.WithTimeout(ctx, time.Minute)
		_, err := s.access(ctx, a.ID)
		cancel()
		if b, _ := s.account(a.ID); err != nil && !b.Connected {
			body := "Open Myna and reconnect it in Accounts."
			if b.Reason != "" {
				body = b.Reason
			}
			s.tell("expiring", a.Name+" on "+describe(a.Platform).Name+" needs to be reconnected.", body)
		} else if a.Status == AccountExpiresSoon {
			s.tell("expiring", "The login of "+a.Name+" on "+describe(a.Platform).Name+" ends soon.", "Reconnect it in Accounts to keep posting.")
		}
	}
}

// tell shows a notification of a kind Settings > Notifications can turn off: published, failed, followup or
// expiring.
func (s *PlatformService) tell(kind, title, body string) {
	s.mutedMu.Lock()
	if s.muted == nil {
		s.muted = loadMuted(s.mutedFile())
	}
	muted := s.muted[kind]
	s.mutedMu.Unlock()
	if s.notify != nil && !muted {
		s.notify(title, body)
	}
}

// SetNotificationsOff takes the kinds of notification the person turned off in Settings; the window sends them when
// it opens and when a switch changes. They are kept on this device, so they hold before the window opens.
func (s *PlatformService) SetNotificationsOff(kinds []string) error {
	muted := map[string]bool{}
	for _, k := range kinds {
		muted[k] = true
	}
	s.mutedMu.Lock()
	defer s.mutedMu.Unlock()
	s.muted = muted
	b, err := json.Marshal(kinds)
	if err != nil {
		return err
	}
	return writeFile(s.mutedFile(), b)
}

func (s *PlatformService) mutedFile() string {
	return filepath.Join(s.accounts.dir, "notifications.json")
}

func loadMuted(path string) map[string]bool {
	muted := map[string]bool{}
	var kinds []string
	if b, err := os.ReadFile(path); err == nil && json.Unmarshal(b, &kinds) == nil {
		for _, k := range kinds {
			muted[k] = true
		}
	}
	return muted
}

// fillMissing asks the platform for the ID of accounts that came from the old one-login-per-platform model, so a
// later reconnect finds them.
func (s *PlatformService) fillMissing(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("myna: filling account IDs: %v", r)
		}
	}()
	all, err := s.Accounts()
	if err != nil {
		return
	}
	for _, a := range all {
		p := platformByID(a.Platform)
		if a.ExternalID != "" || !a.Connected || p == nil {
			continue
		}
		ctx, cancel := context.WithTimeout(ctx, time.Minute)
		access, err := s.access(ctx, a.ID)
		var prof Profile
		if err == nil {
			prof, err = p.Profile(ctx, access)
		}
		cancel()
		if err != nil || prof.ExternalID == "" {
			continue
		}
		s.mu.Lock()
		var cur Account
		if ok, err := s.store.Get("account/"+a.ID, &cur); ok && err == nil {
			cur.ExternalID = prof.ExternalID
			s.store.Put("account/"+a.ID, cur)
		}
		s.mu.Unlock()
	}
}

func (s *PlatformService) Platforms() ([]PlatformInfo, error) {
	out := make([]PlatformInfo, 0, len(registered))
	for _, p := range registered {
		d := p.Describe()
		var k keysRecord
		if _, err := s.store.Get("platform/"+d.ID, &k); err != nil {
			return nil, err
		}
		out = append(out, PlatformInfo{Description: d, ClientID: k.ClientID, HasKeys: k.ClientID != "" || len(d.Keys) == 0})
	}
	return out, nil
}

// SetKeys saves the developer keys. Logins made with another client stop working, so those accounts are marked
// disconnected.
func (s *PlatformService) SetKeys(id, clientID, secret string) (*PlatformInfo, error) {
	clientID, secret = strings.TrimSpace(clientID), strings.TrimSpace(secret)
	if clientID == "" || secret == "" || len(clientID) > 512 || len(secret) > 512 {
		return nil, errors.New("myna: paste both keys")
	}
	p := platformByID(id)
	if p == nil {
		return nil, errUnknownPlatform
	}
	person, err := s.person()
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var old keysRecord
	if _, err := s.store.Get("platform/"+id, &old); err != nil {
		return nil, err
	}
	if old.ClientID != "" && old.ClientID != clientID {
		all, err := s.list()
		if err != nil {
			return nil, err
		}
		for _, a := range all {
			if a.Platform != id || !a.Connected {
				continue
			}
			if err := s.store.deleteSecret(tokenName(person, a.ID)); err != nil {
				return nil, err
			}
			a.Connected = false
			s.forgetToken(a.ID)
			if err := s.store.Put("account/"+a.ID, a); err != nil {
				return nil, err
			}
		}
	}
	if err := s.store.setSecret(secretName(person, id), secret, 0); err != nil {
		return nil, err
	}
	if err := s.store.Put("platform/"+id, keysRecord{ClientID: clientID}); err != nil {
		return nil, err
	}
	return &PlatformInfo{Description: p.Describe(), ClientID: clientID, HasKeys: true}, nil
}

// RemoveKeys disconnects every account of the platform first, as their logins need the keys.
func (s *PlatformService) RemoveKeys(ctx context.Context, id string) (*PlatformInfo, error) {
	p := platformByID(id)
	if p == nil {
		return nil, errUnknownPlatform
	}
	all, err := s.Accounts()
	if err != nil {
		return nil, err
	}
	for _, a := range all {
		if a.Platform == id && a.Connected {
			if _, err := s.Disconnect(ctx, a.ID); err != nil {
				return nil, err
			}
		}
	}
	person, err := s.person()
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.store.deleteSecret(secretName(person, id)); err != nil {
		return nil, err
	}
	if err := s.store.Delete("platform/" + id); err != nil {
		return nil, err
	}
	return &PlatformInfo{Description: p.Describe()}, nil
}

func (s *PlatformService) Accounts() ([]Account, error) {
	s.mu.Lock()
	all, err := s.list()
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	for i := range all {
		a := &all[i]
		switch {
		case !a.Connected || a.ExpiresAt != nil && !a.ExpiresAt.After(now):
			a.Status = AccountNeedsReconnect
		case a.ExpiresAt != nil && a.ExpiresAt.Sub(now) < 7*24*time.Hour:
			a.Status = AccountExpiresSoon
		default:
			a.Status = AccountOK
		}
		if p, ok := platformByID(a.Platform).(scopedPlatform); ok && a.Status != AccountNeedsReconnect {
			if a.Reason = p.Missing(a.Scope); a.Reason != "" {
				a.Status = AccountNeedsReconnect
			}
		}
	}
	return all, nil
}

// Connect opens the platform's login in the browser. Logging in again to an account Myna already has updates it
// instead of adding a second one. On LinkedIn Pages and Facebook one login adds every Page the person manages and
// returns the first.
func (s *PlatformService) Connect(ctx context.Context, platform string) (*Account, error) {
	p := platformByID(platform)
	if p == nil {
		return nil, errUnknownPlatform
	}
	person, keys, err := s.keys(platform)
	if err != nil {
		return nil, err
	}
	t, err := s.login(ctx, platform, func(ctx context.Context) (token, error) { return p.Login(ctx, keys) })
	if err != nil {
		return nil, err
	}
	return s.add(ctx, p, person, t)
}

// login runs one browser login per platform at a time: a new one cancels the one before.
func (s *PlatformService) login(ctx context.Context, platform string, run func(context.Context) (token, error)) (token, error) {
	ctx, cancel := context.WithCancel(ctx)
	cur := &login{cancel: cancel, done: make(chan struct{})}
	ctx = context.WithValue(ctx, loginKey{}, cur)
	s.loginMu.Lock()
	prev := s.logins[platform]
	if prev != nil {
		prev.cancel()
	}
	s.logins[platform] = cur
	s.loginMu.Unlock()
	if prev != nil {
		<-prev.done
	}
	defer func() {
		cancel()
		close(cur.done)
		s.loginMu.Lock()
		if s.logins[platform] == cur {
			delete(s.logins, platform)
		}
		s.loginMu.Unlock()
	}()
	return run(ctx)
}

// OpenLoginAgain opens the page of the login waiting for the platform once more, for a browser tab that was closed or
// lost: it is the same login, so finishing it in either tab works.
func (s *PlatformService) OpenLoginAgain(platform string) error {
	s.loginMu.Lock()
	l := s.logins[platform]
	s.loginMu.Unlock()
	var url string
	if l != nil {
		l.mu.Lock()
		url = l.url
		l.mu.Unlock()
	}
	if url == "" {
		return codeErr("invalid_state", "no login is waiting for "+describe(platform).Name+". Start it again")
	}
	openBrowser(url)
	return nil
}

// AllowStats asks the platform for the optional permission of the numbers named by key, for an account already
// connected. Saying no there changes nothing: the account keeps its login and what it could do.
func (s *PlatformService) AllowStats(ctx context.Context, accountID, key string) (*Account, error) {
	a, err := s.account(accountID)
	if err != nil {
		return nil, err
	}
	p := platformByID(a.Platform)
	more, ok := p.(statsAsker)
	if !ok || !slices.ContainsFunc(statsAccess(a).Missing, func(n StatsNeed) bool { return n.Key == key && n.CanAsk }) {
		return nil, codeErr("invalid_state", "Myna cannot ask "+describe(a.Platform).Name+" for these numbers")
	}
	person, keys, err := s.keys(a.Platform)
	if err != nil {
		return nil, err
	}
	t, err := s.login(ctx, a.Platform, func(ctx context.Context) (token, error) { return more.AllowStats(ctx, keys, key) })
	if err != nil {
		return nil, err
	}
	pctx, cancel := context.WithTimeout(ctx, time.Minute)
	profs, err := profiles(pctx, p, t.Access)
	cancel()
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(profs, func(prof Profile) bool { return prof.ExternalID == a.ExternalID })
	if i < 0 {
		return nil, codeErr("wrong_account", "that login does not include "+a.Name+". Choose "+a.Name+" when you allow it")
	}
	return s.keep(p, person, t, profs[i:i+1])
}

// SignIn adds an account on a platform that signs in with the account's own name and password, such as Bluesky
// with an app password. The password is sent once and never kept: only the platform's login goes to the keychain.
func (s *PlatformService) SignIn(ctx context.Context, platform, id, password string) (*Account, error) {
	p, ok := platformByID(platform).(passwordPlatform)
	if !ok {
		return nil, errUnknownPlatform
	}
	person, err := s.person()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	t, err := p.SignIn(ctx, id, password)
	if err != nil {
		return nil, err
	}
	return s.add(ctx, p, person, t)
}

// add saves the accounts a login gives, updating those Myna already has, and returns the first.
func (s *PlatformService) add(ctx context.Context, p Platform, person string, t token) (*Account, error) {
	pctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	profs, err := profiles(pctx, p, t.Access)
	if err != nil {
		return nil, err
	}
	return s.keep(p, person, t, profs)
}

// keep saves the accounts of a login, updating those Myna already has, and returns the first.
func (s *PlatformService) keep(p Platform, person string, t token, profs []Profile) (*Account, error) {
	d := p.Describe()
	platform := d.ID
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.list()
	if err != nil {
		return nil, err
	}
	var first *Account
	for _, prof := range profs {
		a := Account{ID: randomID(), Platform: platform}
		for _, b := range all {
			same := b.ExternalID != "" && b.ExternalID == prof.ExternalID
			// accounts from before the ExternalID was kept are matched by name
			old := b.ExternalID == "" && b.Name == prof.Name
			if b.Platform == platform && (same || old) {
				a = b
				break
			}
		}
		a.Name, a.Photo, a.ExternalID, a.AuthorizedBy, a.Connected, a.ExpiresAt = prof.Name, prof.Photo, prof.ExternalID, prof.AuthorizedBy, true, nil
		now := time.Now().UTC()
		a.Scope, a.ConnectedAt, a.Reason = t.Scope, &now, ""
		keep := t.Refresh
		if !d.Refreshes {
			keep = t.Access
			if t.ExpiresIn > 0 {
				at := time.Now().Add(time.Duration(t.ExpiresIn) * time.Second).UTC()
				a.ExpiresAt = &at
			}
		}
		if prof.Access != "" {
			keep, a.ExpiresAt = prof.Access, nil
		}
		_, version, err := s.store.secret(tokenName(person, a.ID))
		if err != nil && !errors.Is(err, secret.ErrNotFound) {
			return nil, err
		}
		if err := s.store.setSecret(tokenName(person, a.ID), keep, version+1); err != nil {
			return nil, err
		}
		if err := s.store.Put("account/"+a.ID, a); err != nil {
			return nil, err
		}
		if prof.Access == "" {
			s.cacheToken(a.ID, t)
		}
		a.Status = AccountOK
		if first == nil {
			first = &a
		}
	}
	return first, nil
}

// profiles are the accounts a login gives: on LinkedIn Pages and Facebook every Page the person manages.
func profiles(ctx context.Context, p Platform, access string) ([]Profile, error) {
	switch pl := p.(type) {
	case linkedin:
		if pl.pages {
			return linkedinPages(ctx, access)
		}
	case facebook:
		return facebookPages(ctx, access)
	}
	prof, err := p.Profile(ctx, access)
	return []Profile{prof}, err
}

// Disconnect revokes the login and keeps the account, so its posts still show who posted them.
func (s *PlatformService) Disconnect(ctx context.Context, id string) (*Account, error) {
	a, err := s.account(id)
	if err != nil {
		return nil, err
	}
	person, err := s.person()
	if err != nil {
		return nil, err
	}
	if p := platformByID(a.Platform); p != nil && a.Connected {
		if _, keys, err := s.keys(a.Platform); err == nil {
			if stored, _, err := s.store.secret(tokenName(person, id)); err == nil {
				rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
				p.Revoke(rctx, keys, stored)
				cancel()
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.forgetToken(id)
	if err := s.store.deleteSecret(tokenName(person, id)); err != nil {
		return nil, err
	}
	a.Connected, a.ExpiresAt = false, nil
	err = s.store.Put("account/"+id, a)
	a.Status = AccountNeedsReconnect
	return &a, err
}

func (s *PlatformService) RemoveAccount(ctx context.Context, id string) error {
	if _, err := s.Disconnect(ctx, id); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.store.Delete("listed/" + id)
	return s.store.Delete("account/" + id)
}

// SetAgentsMayPublish lets agents post on the account without asking, or not. Only the window can change it.
func (s *PlatformService) SetAgentsMayPublish(id string, allowed bool) (*Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.account(id)
	if err != nil {
		return nil, err
	}
	a.AgentsMayPublish = allowed
	return &a, s.store.Put("account/"+id, a)
}

// Choices lists the values of a Dynamic field for one account, such as its YouTube playlists.
func (s *PlatformService) Choices(ctx context.Context, accountID, key string) ([]Option, error) {
	a, err := s.account(accountID)
	if err != nil {
		return nil, err
	}
	p := platformByID(a.Platform)
	if p == nil {
		return nil, errUnknownPlatform
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	access, err := s.access(ctx, accountID)
	if err != nil {
		return nil, err
	}
	return p.Choices(ctx, access, key)
}

// access returns a working access token for the account, refreshing it under a lock: TikTok hands out a new
// refresh token each time and it must be saved before anyone refreshes again.
func (s *PlatformService) access(ctx context.Context, id string) (string, error) {
	s.refresh.Lock()
	defer s.refresh.Unlock()
	s.tokenMu.Lock()
	c, ok := s.tokens[id]
	s.tokenMu.Unlock()
	if ok && time.Until(c.until) > 2*time.Minute {
		return c.access, nil
	}
	a, err := s.account(id)
	if err != nil {
		return "", codeErr("account_removed", "the account was removed from Myna. Choose another account and retry.")
	}
	p := platformByID(a.Platform)
	if p == nil {
		return "", errUnknownPlatform
	}
	d := p.Describe()
	reconnect := codeErr("account_needs_reconnect", fmt.Sprintf("%s on %s needs to be reconnected. Reconnect it in Accounts, then retry.", a.Name, d.Name))
	if !a.Connected || a.ExpiresAt != nil && !a.ExpiresAt.After(time.Now()) {
		return "", reconnect
	}
	person, keys, err := s.keys(a.Platform)
	if err != nil {
		return "", err
	}
	name := tokenName(person, id)
	stored, version, err := s.store.secret(name)
	if errors.Is(err, secret.ErrNotFound) {
		return "", reconnect
	}
	if err != nil {
		return "", err
	}
	if !d.Refreshes {
		return stored, nil
	}
	t, err := p.Refresh(ctx, keys, stored)
	// another device may have rotated the token since: try the newer ones it sends, for a little while
	deadline := time.Now().Add(rotationWait)
	for rejected(err) {
		latest, v, ok := s.newerToken(ctx, name, version, deadline)
		if !ok {
			break
		}
		stored, version = latest, v
		t, err = p.Refresh(ctx, keys, stored)
	}
	if rejected(err) {
		if a.Platform == "youtube" && a.ConnectedAt != nil && time.Since(*a.ConnectedAt) < 8*24*time.Hour {
			a.Reason = googleTesting
			reconnect = codeErr("account_needs_reconnect", fmt.Sprintf("%s on %s needs to be reconnected. %s", a.Name, d.Name, googleTesting))
		}
		s.mu.Lock()
		a.Connected = false
		s.store.Put("account/"+id, a)
		s.mu.Unlock()
		return "", reconnect
	}
	if err != nil {
		return "", err
	}
	if t.Refresh != "" && t.Refresh != stored {
		if err := s.store.setSecret(name, t.Refresh, version+1); err != nil && !errors.Is(err, arsync.ErrStale) {
			return "", err
		}
	}
	s.cacheToken(id, t)
	return t.Access, nil
}

// newerToken waits until deadline for a version of the login above version: one rotated on another device may still
// be on its way.
func (s *PlatformService) newerToken(ctx context.Context, name string, version uint64, deadline time.Time) (string, uint64, bool) {
	for {
		latest, v, err := s.store.secret(name)
		if err == nil && v > version {
			return latest, v, true
		}
		if s.store.synced(secretKey(name)) == nil || time.Now().After(deadline) {
			return "", 0, false
		}
		select {
		case <-ctx.Done():
			return "", 0, false
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func (s *PlatformService) cacheToken(id string, t token) {
	if t.ExpiresIn <= 0 || t.Access == "" {
		return
	}
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()
	s.tokens[id] = cachedToken{access: t.Access, until: time.Now().Add(time.Duration(t.ExpiresIn) * time.Second)}
}

func (s *PlatformService) forgetToken(id string) {
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()
	delete(s.tokens, id)
}

// forgetTokens drops every access token kept in memory, when keys or logins changed on another device.
func (s *PlatformService) forgetTokens() {
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()
	clear(s.tokens)
}

const googleTesting = "Google ended the login within a week of connecting, so your Google Cloud app is probably still in Testing, where logins last 7 days. Publish it (Google Auth Platform, Audience, Publish app), then reconnect."

func rejected(err error) bool {
	var ae *web.APIError
	return errors.As(err, &ae) && (ae.Reason == "invalid_grant" || ae.Reason == "access_token_invalid")
}

func (s *PlatformService) person() (string, error) {
	a, err := s.accounts.account()
	if err != nil {
		return "", err
	}
	return a.Person, nil
}

func (s *PlatformService) keys(platform string) (string, Keys, error) {
	person, err := s.person()
	if err != nil {
		return "", Keys{}, err
	}
	if len(describe(platform).Keys) == 0 {
		return person, Keys{}, nil
	}
	var k keysRecord
	if _, err := s.store.Get("platform/"+platform, &k); err != nil {
		return "", Keys{}, err
	}
	if k.ClientID == "" {
		return "", Keys{}, errors.New("myna: add your developer keys first")
	}
	secret, _, err := s.store.secret(secretName(person, platform))
	if err != nil {
		return "", Keys{}, err
	}
	return person, Keys{ClientID: k.ClientID, Secret: secret}, nil
}

func (s *PlatformService) account(id string) (Account, error) {
	var a Account
	ok, err := s.store.Get("account/"+id, &a)
	if err == nil && !ok {
		err = codeErr("not_found", "there is no such account")
	}
	return a, err
}

func (s *PlatformService) list() ([]Account, error) {
	raw, err := s.store.List("account")
	if err != nil {
		return nil, err
	}
	out := make([]Account, 0, len(raw))
	for _, b := range raw {
		var a Account
		if err := json.Unmarshal(b, &a); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	slices.SortFunc(out, func(a, b Account) int { return strings.Compare(a.Platform+a.Name+a.ID, b.Platform+b.Name+b.ID) })
	return out, nil
}

// forgetPlatforms deletes every secret of the person from the keychain, for logging out.
func forgetPlatforms(store *Store, person string) {
	accounts, _ := store.List("account")
	for id := range accounts {
		deleteSecret(platformService, tokenName(person, id))
	}
	ids := []string{}
	for _, p := range registered {
		ids = append(ids, p.Describe().ID)
	}
	keys, _ := store.List("platform")
	for id := range keys {
		ids = append(ids, id)
	}
	for _, id := range ids {
		deleteSecret(platformService, secretName(person, id))
		deleteSecret(platformService, person+"/"+id+".refresh") // the login before accounts
	}
}
