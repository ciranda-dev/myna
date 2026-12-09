// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ciranda-dev/myna/internal/web"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	StatusRemoved = "removed"
	syncEvery     = 6 * time.Hour
)

// SyncResult counts the posts checked, the destinations found removed (by platform ID), those whose time,
// visibility or state changed and the videos brought in from the accounts, and says why an account was not checked.
type SyncResult struct {
	Checked    int            `json:"checked"`
	Removed    int            `json:"removed"`
	Changed    int            `json:"changed"`
	Imported   int            `json:"imported"`
	RemovedOn  map[string]int `json:"removedOn"`
	ImportedOn map[string]int `json:"importedOn"`
	Skipped    []SyncSkip     `json:"skipped"`
}

// SyncSkip is an account that was not checked. Reason is reconnect, slowDown, cannotCheck or failed.
type SyncSkip struct {
	AccountID string `json:"accountId"`
	Account   string `json:"account"`
	Platform  string `json:"platform"`
	Reason    string `json:"reason"`
	Text      string `json:"text"`
}

// SyncPlatforms asks the platforms what became of the posts Myna put there, for the accounts given or all of
// them, and marks what was deleted there as removed. Nothing is deleted in Myna on its own. On a platform that
// lists an account's videos it also brings in the ones Myna does not have, as imported posts Myna never changes.
// The numbers of an account that charges per read are read with it, from the same read.
func (s *PostService) SyncPlatforms(ctx context.Context, accountIDs []string) (*SyncResult, error) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	ctx, cancel := context.WithCancel(withXCycle(ctx))
	defer cancel()
	defer context.AfterFunc(s.ctx, cancel)()
	accounts, err := s.platforms.Accounts()
	if err != nil {
		return nil, err
	}
	accounts = slices.DeleteFunc(accounts, func(a Account) bool { return len(accountIDs) > 0 && !slices.Contains(accountIDs, a.ID) })
	s.mu.Lock()
	posts, err := s.all()
	ids := map[string][]string{}
	known := map[string]map[string]bool{}
	busy := map[string]bool{}
	for _, p := range posts {
		for _, t := range p.Targets {
			if _, running := s.running[p.ID+"/"+t.ID]; !running && checkable(t) {
				ids[t.AccountID] = append(ids[t.AccountID], t.ExternalID)
			}
			if t.ExternalID != "" {
				if known[t.AccountID] == nil {
					known[t.AccountID] = map[string]bool{}
				}
				known[t.AccountID][t.ExternalID] = true
			}
			// the video is on the platform before Myna learns its ID: listing now would bring it in twice
			if p.Origin != OriginPlatform && (t.Status == StatusUploading || t.Status == StatusProcessing) {
				busy[t.AccountID] = true
			}
		}
	}
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	res := &SyncResult{RemovedOn: map[string]int{}, ImportedOn: map[string]int{}, Skipped: []SyncSkip{}}
	found := map[string]map[string]Found{}
	listed := map[string][]Listed{}
	for _, a := range accounts {
		pl := platformByID(a.Platform)
		c, checks := pl.(Checker)
		l, lists := pl.(Lister)
		if len(ids[a.ID]) == 0 && !lists || ctx.Err() != nil {
			continue
		}
		d := describe(a.Platform)
		skip := func(reason, text string) {
			res.Skipped = append(res.Skipped, SyncSkip{AccountID: a.ID, Account: a.Name, Platform: a.Platform, Reason: reason, Text: text})
		}
		if !checks && !lists {
			skip("cannotCheck", d.Name+" does not let Myna check its posts.")
			continue
		}
		actx, done := context.WithTimeout(ctx, 5*time.Minute)
		access, err := s.platforms.access(actx, a.ID)
		var got map[string]Found
		if err == nil && checks && len(ids[a.ID]) > 0 {
			slices.Sort(ids[a.ID])
			got, err = c.Check(actx, access, slices.Compact(ids[a.ID]))
		}
		if err == nil && lists && !busy[a.ID] {
			var since time.Time
			s.store.Get("listed/"+a.ID, &since)
			began := s.now()
			if listed[a.ID], err = l.List(actx, access, known[a.ID], since); err == nil {
				s.store.Put("listed/"+a.ID, began)
			}
		}
		done()
		found[a.ID] = got
		var rl *web.RateLimitError
		var ce *codedError
		switch {
		case errors.As(err, &rl):
			skip("slowDown", d.Name+" asked Myna to slow down, so "+a.Name+" was not fully checked. Myna tries again later.")
		case errors.As(err, &ce) && ce.Code == "account_needs_reconnect":
			skip("reconnect", "Reconnect "+a.Name+" to check it.")
		case err != nil && ctx.Err() == nil:
			skip("failed", a.Name+" could not be checked: "+plain(err))
		case err == nil && checks && len(ids[a.ID]) > 0 && len(got) == 0:
			skip("cannotCheck", d.Name+" does not tell Myna whether these posts are still there.")
		}
	}

	now := s.clock()
	s.mu.Lock()
	posts, err = s.all()
	for i := range posts {
		p := &posts[i]
		checked, changed := false, false
		for j := range p.Targets {
			t := &p.Targets[j]
			f, ok := found[t.AccountID][t.ExternalID]
			if _, busy := s.running[p.ID+"/"+t.ID]; busy || !ok || !checkable(*t) {
				continue
			}
			checked = true
			removed, ch := s.reconcile(p, t, f, now)
			if removed {
				res.Removed++
				res.RemovedOn[t.Platform]++
			}
			if ch {
				res.Changed++
			}
			changed = changed || removed || ch
		}
		if checked {
			res.Checked++
		}
		if changed && s.save(p) != nil {
			err = fmt.Errorf("myna: saving post %s", p.ID)
		}
	}
	doubles := map[string]bool{}
	if err == nil {
		doubles, err = s.bringIn(posts, accounts, listed, now, res)
	}
	s.mu.Unlock()
	for id := range doubles {
		if err != nil {
			break
		}
		if err = s.remove(id); err == nil && application.Get() != nil {
			application.Get().Event.Emit("post:removed", id)
		}
	}
	var paid []string
	for _, a := range accounts {
		if paysPerRead(a.Platform) {
			paid = append(paid, a.ID)
		}
	}
	if len(paid) > 0 && ctx.Err() == nil {
		s.refreshStats(ctx, paidDue, paid)
	}
	s.synced = s.now()
	if res.Imported > 0 {
		select {
		case s.statsKick <- struct{}{}:
		default:
		}
	}
	if err != nil {
		return res, err
	}
	s.kick()
	return res, ctx.Err()
}

// bringIn saves what the platforms listed as imported posts, and returns the imported posts that a post of Myna
// now holds too, to forget. The caller holds s.mu.
func (s *PostService) bringIn(posts []Post, accounts []Account, listed map[string][]Listed, now time.Time, res *SyncResult) (map[string]bool, error) {
	ours, theirs := map[string]bool{}, map[string]string{}
	for _, p := range posts {
		for _, t := range p.Targets {
			if t.ExternalID == "" {
				continue
			}
			if p.Origin == OriginPlatform {
				theirs[t.AccountID+"/"+t.ExternalID] = p.ID
			} else {
				ours[t.AccountID+"/"+t.ExternalID] = true
			}
		}
	}
	doubles := map[string]bool{}
	for key, id := range theirs {
		if ours[key] {
			doubles[id] = true
		}
	}
	for _, a := range accounts {
		for _, v := range listed[a.ID] {
			key := a.ID + "/" + v.ID
			if ours[key] || theirs[key] != "" {
				continue
			}
			p := importedPost(a, v, now)
			if err := s.save(&p); err != nil {
				return doubles, err
			}
			theirs[key] = p.ID
			res.Imported++
			res.ImportedOn[a.Platform]++
		}
	}
	return doubles, nil
}

// importedPost is a video found on an account. No device owns it, so the engine never acts on it, and its IDs
// come from the account and the video, so two devices that find it make the same post.
func importedPost(a Account, v Listed, now time.Time) Post {
	sum := sha256.Sum256([]byte(a.ID + "/" + v.ID))
	id := hex.EncodeToString(sum[:8])
	d := describe(a.Platform)
	at := v.Published.UTC()
	t := Target{ID: "t" + id[:8], AccountID: a.ID, Platform: a.Platform, Title: v.Title, URL: v.URL, ExternalID: v.ID,
		Thumbnail: v.Thumbnail, Options: map[string]any{"privacyStatus": FoundPrivate}, PublicAt: &at}
	switch v.Found.State {
	case FoundProcessing:
		t.Status, t.PublicAt = StatusProcessing, nil
	case FoundScheduled:
		t.Status, t.ScheduleAt = StatusScheduled, &at
	default:
		t.Status, t.Options["privacyStatus"] = StatusPublished, v.Found.State
	}
	t.log(now, "Found on "+d.Name+".")
	return Post{ID: id, Origin: OriginPlatform, Approval: Approval{State: ApprovalApproved, By: OriginPlatform, At: now},
		CreatedAt: at, Title: v.Title, Description: v.Description, Targets: []Target{t},
		Media: []Media{{Name: v.Title, Kind: "video", Duration: v.Duration}}}
}

func checkable(t Target) bool {
	switch t.Status {
	case StatusPublished, StatusScheduled, StatusProcessing:
		return t.ExternalID != ""
	}
	return false
}

// reconcile applies what the platform said to one destination. The caller holds s.mu.
func (s *PostService) reconcile(p *Post, t *Target, f Found, now time.Time) (removed, changed bool) {
	d := describe(t.Platform)
	if p.Origin == OriginPlatform && f.State != FoundRemoved {
		return false, mirror(t, f, d, now)
	}
	switch {
	case f.State == FoundRemoved:
		t.Status, t.NextRun, t.Queue = StatusRemoved, nil, 0
		t.Note = "Removed on " + d.Name + "."
		t.log(now, t.Note)
		for i := range p.Targets {
			fu := &p.Targets[i]
			if fu.After == t.ID && (fu.Status == StatusWaiting || fu.Status == StatusBlocked || fu.Status == StatusScheduled) {
				s.release(p.ID + "/" + fu.ID)
				fu.Status, fu.NextRun = StatusCancelled, nil
				fu.Note = "Cancelled because the " + d.Name + " post was removed."
				fu.log(now, fu.Note)
			}
		}
		return true, false
	case f.State == FoundProcessing, f.State == FoundScheduled && f.At == nil:
		return false, false
	case f.State == FoundScheduled:
		if t.Status == StatusScheduled && t.ScheduleAt != nil && t.ScheduleAt.Equal(*f.At) {
			return false, false
		}
		at := f.At.UTC()
		t.Status, t.ScheduleAt, t.PublicAt, t.NextRun = StatusScheduled, &at, &at, &at
		t.log(now, "Rescheduled on "+d.Name+" for "+at.Format(time.RFC3339)+".")
		return false, true
	case t.Status == StatusScheduled && f.State == FoundPrivate:
		t.Status, t.NextRun = StatusCancelled, nil
		t.Note = "Unscheduled on " + d.Name + ". It stays there as a private video."
		t.log(now, t.Note)
		return false, true
	case t.Status != StatusPublished:
		t.Status, t.NextRun = StatusPublished, nil
		if t.PublicAt == nil || t.PublicAt.After(now) {
			t.PublicAt = &now
		}
		t.log(now, "Out on "+d.Name+".")
		changed = true
	}
	note := ""
	if f.State != cmp.Or(optString(t.Options, "privacyStatus"), FoundPublic) {
		note = "Made " + f.State + " on " + d.Name + "."
	}
	ours := strings.HasPrefix(t.Note, "Made ") && strings.HasSuffix(t.Note, " on "+d.Name+".")
	if note != t.Note && (note != "" || ours) {
		t.Note = note
		t.log(now, cmp.Or(note, "Back to "+f.State+" on "+d.Name+"."))
		changed = true
	}
	return false, changed
}

// mirror keeps an imported destination as the platform has it. It never gets a NextRun: the engine leaves it alone.
func mirror(t *Target, f Found, d Description, now time.Time) bool {
	status, privacy, at := StatusPublished, f.State, (*time.Time)(nil)
	switch f.State {
	case FoundProcessing:
		return false
	case FoundScheduled:
		status, privacy, at = StatusScheduled, FoundPrivate, f.At
	}
	if t.Status == status && optString(t.Options, "privacyStatus") == privacy && equalTimes(t.ScheduleAt, at) {
		return false
	}
	if status == StatusPublished && (t.PublicAt == nil || t.PublicAt.After(now)) {
		t.PublicAt = &now
	}
	if at != nil {
		u := at.UTC()
		at, t.PublicAt = &u, &u
	}
	t.Status, t.ScheduleAt, t.Options = status, at, map[string]any{"privacyStatus": privacy}
	if at != nil {
		t.log(now, "Scheduled on "+d.Name+" for "+at.Format(time.RFC3339)+".")
	} else {
		t.log(now, "Now "+privacy+" on "+d.Name+".")
	}
	return true
}

func equalTimes(a, b *time.Time) bool {
	return a == nil && b == nil || a != nil && b != nil && a.Equal(*b)
}

// syncLoop checks the platforms once the logins were checked at startup, then every 6 hours, counting a check the
// person started. It only notifies when something was removed.
func (s *PostService) syncLoop() {
	select {
	case <-s.ctx.Done():
		return
	case <-s.platforms.checked:
	}
	for {
		s.syncMu.Lock()
		wait := s.synced.Add(syncEvery).Sub(s.now())
		s.syncMu.Unlock()
		if wait > 0 {
			select {
			case <-s.ctx.Done():
				return
			case <-time.After(wait):
			}
			continue
		}
		res, err := s.SyncPlatforms(s.ctx, nil)
		if err != nil || res.Removed == 0 {
			continue
		}
		var where []string
		for id := range res.RemovedOn {
			where = append(where, describe(id).Name)
		}
		slices.Sort(where)
		title := fmt.Sprintf("%d posts were removed on %s.", res.Removed, strings.Join(where, " and "))
		if res.Removed == 1 {
			title = "A post was removed on " + where[0] + "."
		}
		s.platforms.tell("failed", title, "Open Myna to clear it from the list or keep it.")
	}
}

// RemoveFromList forgets a destination that was removed on its platform, with its follow-ups that were cancelled
// for it; a post left with no destination goes too.
func (s *PostService) RemoveFromList(postID, targetID string) error {
	n, err := s.dropRemoved(func(p Post, t Target) bool { return p.ID == postID && t.ID == targetID })
	if err == nil && n == 0 {
		err = codeErr("invalid_state", "only a destination removed on its platform can be taken off the list")
	}
	return err
}

// ClearRemoved forgets every destination removed on its platform and returns how many.
func (s *PostService) ClearRemoved() (int, error) {
	return s.dropRemoved(func(Post, Target) bool { return true })
}

func (s *PostService) dropRemoved(match func(Post, Target) bool) (int, error) {
	s.mu.Lock()
	posts, err := s.all()
	n := 0
	var empty []string
	for i := range posts {
		p := &posts[i]
		gone := map[string]bool{}
		for _, t := range p.Targets {
			if t.Status == StatusRemoved && match(*p, t) {
				gone[t.ID] = true
			}
		}
		if len(gone) == 0 {
			continue
		}
		n += len(gone)
		p.Targets = slices.DeleteFunc(p.Targets, func(t Target) bool { return gone[t.ID] || gone[t.After] && t.Status == StatusCancelled })
		if len(p.Targets) == 0 {
			empty = append(empty, p.ID)
		} else if err = s.save(p); err != nil {
			break
		}
	}
	s.mu.Unlock()
	if err != nil {
		return n, err
	}
	for _, id := range empty {
		if err := s.remove(id); err != nil {
			return n, err
		}
		if app := application.Get(); app != nil {
			app.Event.Emit("post:removed", id)
		}
	}
	return n, nil
}
