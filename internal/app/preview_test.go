// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPreviewServesOnlyPickedFiles(t *testing.T) {
	dir := t.TempDir()
	picked := filepath.Join(dir, "clip.mp4")
	other := filepath.Join(dir, "secret.txt")
	os.WriteFile(picked, []byte("0123456789"), 0o600)
	os.WriteFile(other, []byte("nope"), 0o600)
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	p := &previewFiles{tokens: map[string]pickedFile{}, now: func() time.Time { return now }}
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "asset") })
	h := p.middleware(next)
	get := func(path string, header ...string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		if len(header) == 2 {
			r.Header.Set(header[0], header[1])
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	if p.url(other) != "" {
		t.Fatal("a file nobody picked has a URL")
	}
	p.allow(picked)
	u := p.url(picked)
	if !strings.HasPrefix(u, "/preview/") || len(u) != len("/preview/")+32 {
		t.Fatalf("url = %q", u)
	}
	if w := get(u); w.Code != http.StatusOK || w.Body.String() != "0123456789" {
		t.Fatalf("picked file: %d %q", w.Code, w.Body.String())
	}
	if w := get(u, "Range", "bytes=2-4"); w.Code != http.StatusPartialContent || w.Body.String() != "234" {
		t.Fatalf("range: %d %q", w.Code, w.Body.String())
	}
	if w := get("/preview/" + strings.Repeat("0", 32)); w.Code != http.StatusNotFound {
		t.Fatalf("unknown token: %d", w.Code)
	}
	if w := get("/index.html"); w.Body.String() != "asset" {
		t.Fatal("other paths must reach the assets")
	}
	p.allow(picked)
	if w := get(u); w.Code != http.StatusNotFound {
		t.Fatal("picking a file again must retire its old URL")
	}
	u = p.url(picked)
	now = now.Add(previewLife + time.Second)
	if w := get(u); w.Code != http.StatusNotFound || p.url(picked) != "" {
		t.Fatal("an expired URL must stop working")
	}
}
