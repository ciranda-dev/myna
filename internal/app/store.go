// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/ciranda-dev/myna/internal/secret"
	arsync "github.com/ciranda-dev/myna/internal/sync"
)

var storeKey = regexp.MustCompile(`^[a-z0-9-]+(/[a-z0-9-]+)*$`)

const storeWait = 15 * time.Second

// Store keeps the state a person's devices share (profile, platform keys, accounts, posts, their secrets) as one
// JSON record per key, such as "post/<id>". Once the account syncs, every record lives in the replicated state,
// sealed with the data key; before that, and in tests, in files. "version" is about this folder and stays a file.
type Store struct {
	dir  string
	mu   sync.RWMutex
	node *arsync.Node
}

func (s *Store) use(n *arsync.Node) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.node = n
}

func (s *Store) synced(key string) *arsync.Node {
	if key == "version" {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.node
}

func (s *Store) path(key string) (string, error) {
	if !storeKey.MatchString(key) {
		return "", fmt.Errorf("myna: bad record key %q", key)
	}
	return filepath.Join(s.dir, filepath.FromSlash(key)+".json"), nil
}

// Get reports whether the record exists and decodes it into v.
func (s *Store) Get(key string, v any) (bool, error) {
	path, err := s.path(key)
	if err != nil {
		return false, err
	}
	var b []byte
	if n := s.synced(key); n != nil {
		b, err = n.Get(key)
		if missing(err) {
			return false, nil
		}
	} else {
		b, err = os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
	}
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal(b, v)
}

func (s *Store) Put(key string, v any) error {
	path, err := s.path(key)
	if err != nil {
		return err
	}
	if n := s.synced(key); n != nil {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), storeWait)
		defer cancel()
		return syncErr(n.Put(ctx, key, b))
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return writeFile(path, b)
}

func (s *Store) Delete(key string) error {
	path, err := s.path(key)
	if err != nil {
		return err
	}
	if n := s.synced(key); n != nil {
		ctx, cancel := context.WithTimeout(context.Background(), storeWait)
		defer cancel()
		return syncErr(n.Delete(ctx, key))
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// List returns the records directly under prefix, keyed by the last part of their key.
func (s *Store) List(prefix string) (map[string]json.RawMessage, error) {
	if !storeKey.MatchString(prefix) {
		return nil, fmt.Errorf("myna: bad record prefix %q", prefix)
	}
	if n := s.synced(prefix); n != nil {
		items, err := n.List(prefix + "/")
		if errors.Is(err, arsync.ErrNotReady) {
			return map[string]json.RawMessage{}, nil
		}
		if err != nil {
			return nil, err
		}
		out := make(map[string]json.RawMessage, len(items))
		for _, it := range items {
			name := strings.TrimPrefix(it.Key, prefix+"/")
			if !strings.Contains(name, "/") {
				out[name] = it.Value
			}
		}
		return out, nil
	}
	entries, err := os.ReadDir(filepath.Join(s.dir, filepath.FromSlash(prefix)))
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]json.RawMessage{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := make(map[string]json.RawMessage, len(entries))
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || e.IsDir() || !storeKey.MatchString(name) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(s.dir, filepath.FromSlash(prefix), e.Name()))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out[name] = b
	}
	return out, nil
}

// secretKey is where a keychain secret such as "<person>/account/<id>.refresh" lives in the replicated state: the
// state is the person's, so the person is left out.
func secretKey(name string) string {
	_, rest, _ := strings.Cut(name, "/")
	return "secret/" + strings.ReplaceAll(rest, ".", "/")
}

// secret reads a developer secret or a login. With sync on it comes from the replicated state, so every device of
// the person can post; the version counts rotations of a refresh token.
func (s *Store) secret(name string) (string, uint64, error) {
	key := secretKey(name)
	if n := s.synced(key); n != nil {
		v, b, err := n.GetVersioned(key)
		if missing(err) {
			return "", 0, secret.ErrNotFound
		}
		return string(b), v, err
	}
	v, err := loadSecret(platformService, name)
	return v, 0, err
}

// setSecret saves a secret; a version above 0 writes it as a rotation, which loses to a higher one written by
// another device (arsync.ErrStale).
func (s *Store) setSecret(name, value string, version uint64) error {
	key := secretKey(name)
	n := s.synced(key)
	if n == nil {
		return secret.Save(platformService, name, value)
	}
	ctx, cancel := context.WithTimeout(context.Background(), storeWait)
	defer cancel()
	if version == 0 {
		return syncErr(n.Put(ctx, key, []byte(value)))
	}
	return syncErr(n.PutVersioned(ctx, key, version, []byte(value)))
}

func (s *Store) deleteSecret(name string) error {
	key := secretKey(name)
	n := s.synced(key)
	if n == nil {
		return deleteSecret(platformService, name)
	}
	ctx, cancel := context.WithTimeout(context.Background(), storeWait)
	defer cancel()
	return syncErr(n.Delete(ctx, key))
}

func missing(err error) bool {
	return errors.Is(err, arsync.ErrNotFound) || errors.Is(err, arsync.ErrNoKey) || errors.Is(err, arsync.ErrNotReady)
}

var errJoining = codeErr("not_ready", "this device is still joining your account. Try again once your posts show up")

func syncErr(err error) error {
	switch {
	case errors.Is(err, arsync.ErrNotApplied):
		return nil
	case errors.Is(err, arsync.ErrNotReady):
		return errJoining
	case errors.Is(err, arsync.ErrRemoved):
		return codeErr("device_removed", "this device was removed from your account")
	}
	return err
}

// writeFile replaces path atomically: a crash leaves the old file or the new one, never half of one.
func writeFile(path string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}
