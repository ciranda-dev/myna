// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// A file the person picked or dropped can be read by the window for a while through an unguessable URL, so it can
// play a video and grab a thumbnail. Nothing else on the disk is served.
const previewLife = 2 * time.Hour

type pickedFile struct {
	path  string
	until time.Time
}

type previewFiles struct {
	mu     sync.Mutex
	tokens map[string]pickedFile
	now    func() time.Time
}

var previews = &previewFiles{tokens: map[string]pickedFile{}, now: time.Now}

var pickMedia = func() ([]string, error) {
	return application.Get().Dialog.OpenFile().
		SetTitle("Choose a video or pictures").
		AddFilter("Videos and pictures", "*.mp4;*.mov;*.m4v;*.webm;*.jpg;*.jpeg;*.png;*.webp").
		PromptForMultipleSelection()
}

func init() {
	application.RegisterEvent[[]string]("files")
}

func (p *previewFiles) allow(path string) {
	b := make([]byte, 16)
	rand.Read(b)
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	for t, f := range p.tokens {
		if f.path == path || now.After(f.until) {
			delete(p.tokens, t)
		}
	}
	p.tokens[hex.EncodeToString(b)] = pickedFile{path: path, until: now.Add(previewLife)}
}

func (p *previewFiles) url(path string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	for t, f := range p.tokens {
		if f.path == path && p.now().Before(f.until) {
			return "/preview/" + t
		}
	}
	return ""
}

func (p *previewFiles) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, ok := strings.CutPrefix(r.URL.Path, "/preview/")
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		p.mu.Lock()
		f, found := p.tokens[token]
		p.mu.Unlock()
		if !found || p.now().After(f.until) || r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.NotFound(w, r)
			return
		}
		file, err := os.Open(f.path)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil || info.IsDir() {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		http.ServeContent(w, r, info.Name(), info.ModTime(), file)
	})
}

// PreviewURL is a short-lived URL the window can load a picked or dropped file from, or "" for any other path.
func (s *PostService) PreviewURL(path string) string {
	return previews.url(path)
}

// watchDrops makes files dropped on the window previewable and hands their paths to the window as "files".
func watchDrops(app *application.App, w *application.WebviewWindow) {
	w.OnWindowEvent(events.Common.WindowFilesDropped, func(e *application.WindowEvent) {
		files := e.Context().DroppedFiles()
		for _, f := range files {
			previews.allow(f)
		}
		app.Event.Emit("files", files)
	})
}
