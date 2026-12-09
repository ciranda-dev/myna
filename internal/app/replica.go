// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/ciranda-dev/myna/internal/secret"
	arsync "github.com/ciranda-dev/myna/internal/sync"
)

var errImport = errors.New("myna: moving your posts into sync did not finish. Myna tries again at the next start")

// importLocal moves the records kept in files and the secrets kept in the keychain into the replicated state, once:
// it writes what differs, reads all of it back, and only then removes the files and the old keychain items. Until
// then the files stay the truth, so a run cut halfway starts over.
func importLocal(ctx context.Context, n *arsync.Node, dir, person string) error {
	records := map[string][]byte{}
	err := filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil || e.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		key, ok := strings.CutSuffix(filepath.ToSlash(rel), ".json")
		if !ok || key == "version" || !storeKey.MatchString(key) {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var buf bytes.Buffer
		if err := json.Compact(&buf, b); err != nil {
			return nil
		}
		records[key] = buf.Bytes()
		return nil
	})
	if err != nil {
		return err
	}
	ids := map[string]bool{}
	for _, p := range registered {
		ids[p.Describe().ID] = true
	}
	var names []string
	for key := range records {
		if id, ok := strings.CutPrefix(key, "platform/"); ok {
			ids[id] = true
		}
		if id, ok := strings.CutPrefix(key, "account/"); ok {
			names = append(names, tokenName(person, id))
		}
	}
	for id := range ids {
		names = append(names, secretName(person, id))
	}
	secrets := map[string]string{}
	for _, name := range names {
		v, err := loadSecret(platformService, name)
		if errors.Is(err, secret.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		secrets[name] = v
		// the synced copy is newer than one the keychain kept after an earlier move
		if _, err := n.Get(secretKey(name)); err == nil {
			continue
		}
		records[secretKey(name)] = []byte(v)
	}
	if len(records) == 0 {
		return nil
	}
	for key, v := range records {
		if cur, err := n.Get(key); err == nil && bytes.Equal(cur, v) {
			continue
		}
		if err := n.Put(ctx, key, v); err != nil && !errors.Is(err, arsync.ErrNotApplied) {
			return err
		}
	}
	for key, v := range records {
		if cur, err := n.Get(key); err != nil || !bytes.Equal(cur, v) {
			return errImport
		}
	}
	for key := range records {
		if !strings.HasPrefix(key, "secret/") {
			os.Remove(filepath.Join(dir, filepath.FromSlash(key)+".json"))
		}
	}
	for name := range secrets {
		deleteSecret(platformService, name)
	}
	return nil
}
