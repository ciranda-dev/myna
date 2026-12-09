// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ciranda-dev/myna/internal/secret"
)

const storeVersion = 2

// migrate turns the files of the first version (one login per platform in platforms.json, posts.json, the name
// in account.json) into store records, once. Each step can run again after a crash, and the old secrets are
// deleted only after the new ones are saved.
func migrate(dir string, store *Store) error {
	var version int
	if _, err := store.Get("version", &version); err != nil || version >= storeVersion {
		return err
	}
	b, err := os.ReadFile(filepath.Join(dir, "account.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var me Identity
	if err := json.Unmarshal(b, &me); err != nil {
		return err
	}
	if ok, err := store.Get("profile", &profile{}); err != nil {
		return err
	} else if !ok {
		if err := store.Put("profile", profile{Name: me.Name, Photo: me.Photo}); err != nil {
			return err
		}
	}

	var old map[string]struct {
		ClientID  string `json:"clientId"`
		Connected bool   `json:"connected"`
		Name      string `json:"name"`
		Photo     string `json:"photo"`
	}
	if err := readOld(filepath.Join(dir, "platforms.json"), &old); err != nil {
		return err
	}
	var moved []string
	for _, id := range slices.Sorted(maps.Keys(old)) {
		p := old[id]
		if !storeKey.MatchString(id) {
			continue
		}
		if p.ClientID != "" {
			if err := store.Put("platform/"+id, keysRecord{ClientID: p.ClientID}); err != nil {
				return err
			}
		}
		if !p.Connected {
			continue
		}
		oldName := me.Person + "/" + id + ".refresh"
		refresh, err := loadSecret(platformService, oldName)
		switch {
		case err == nil:
			if err := secret.Save(platformService, tokenName(me.Person, id), refresh); err != nil {
				return err
			}
			moved = append(moved, oldName)
		case errors.Is(err, secret.ErrNotFound):
			_, err = loadSecret(platformService, tokenName(me.Person, id))
			p.Connected = err == nil
		default:
			return err
		}
		// the account takes the platform's ID: a second run finds the same record and secret
		a := Account{ID: id, Platform: id, Name: p.Name, Photo: p.Photo, Connected: p.Connected}
		if err := store.Put("account/"+id, a); err != nil {
			return err
		}
	}

	var posts []struct {
		ID          string    `json:"id"`
		Title       string    `json:"title"`
		Description string    `json:"description"`
		Video       string    `json:"video"`
		CreatedAt   time.Time `json:"createdAt"`
		PublishAt   string    `json:"publishAt"`
		Targets     []struct {
			Platform string  `json:"platform"`
			Status   string  `json:"status"`
			Progress float64 `json:"progress"`
			URL      string  `json:"url"`
			Note     string  `json:"note"`
		} `json:"targets"`
	}
	if err := readOld(filepath.Join(dir, "posts.json"), &posts); err != nil {
		return err
	}
	for _, o := range posts {
		if !storeKey.MatchString(o.ID) {
			continue
		}
		p := Post{ID: o.ID, OwnerDevice: me.Device, CreatedAt: o.CreatedAt.UTC(), Title: o.Title, Description: o.Description,
			Origin: OriginWindow, Approval: Approval{State: ApprovalApproved, By: OriginWindow, At: o.CreatedAt.UTC()}}
		if o.Video != "" {
			p.Media = []Media{{Name: o.Video, Kind: "video"}}
		}
		if at, err := time.Parse(time.RFC3339, o.PublishAt); err == nil {
			at = at.UTC()
			p.ScheduleAt = &at
		}
		for _, ot := range o.Targets {
			t := Target{ID: o.ID + "-" + ot.Platform, Platform: ot.Platform, OwnerDevice: me.Device, Status: ot.Status,
				Progress: ot.Progress, URL: ot.URL, Note: ot.Note, ScheduleAt: p.ScheduleAt}
			if ok, _ := store.Get("account/"+ot.Platform, &Account{}); ok {
				t.AccountID = ot.Platform
			}
			if id, ok := strings.CutPrefix(ot.URL, "https://youtu.be/"); ok {
				t.ExternalID = id
			}
			if t.Status == StatusScheduled {
				t.PublicAt, t.NextRun = p.ScheduleAt, p.ScheduleAt
			}
			t.log(p.CreatedAt, "Brought over from the first version of Myna.")
			p.Targets = append(p.Targets, t)
		}
		p.Status = p.status()
		if err := store.Put("post/"+p.ID, p); err != nil {
			return err
		}
	}

	// the login is safe under its new name: an old item the keychain keeps must not stop Myna from starting
	for _, name := range moved {
		deleteSecret(platformService, name)
	}
	for _, f := range []string{"platforms.json", "posts.json"} {
		if err := os.Remove(filepath.Join(dir, f)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if err := writeAccount(dir, &me); err != nil {
		return err
	}
	return store.Put("version", storeVersion)
}

func readOld(path string, v any) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}
