// SPDX-License-Identifier: AGPL-3.0-only

package oauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"
)

var ErrState = errors.New("oauth: state does not match")

// ProviderError is the error the provider sent back to the redirect, such as access_denied.
type ProviderError struct {
	Code, Description string
}

func (e *ProviderError) Error() string { return "oauth: " + e.Code + ": " + e.Description }

func Verifier() string { return random(64) }

func State() string { return random(32) }

func ChallengeS256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// ChallengeHex is what TikTok's desktop Login Kit expects instead of base64url.
func ChallengeHex(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return hex.EncodeToString(sum[:])
}

func random(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

type Loopback struct {
	ln   net.Listener
	path string
}

func Listen(path string) (*Loopback, error) { return ListenPort(0, path) }

// ListenPort listens on a fixed port, for platforms that only accept a redirect URL registered in advance.
func ListenPort(port int, path string) (*Loopback, error) {
	ln, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	// a login that was just replaced may still be closing its listener
	for i := 0; i < 20 && port != 0 && PortInUse(err); i++ {
		time.Sleep(100 * time.Millisecond)
		ln, err = net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	}
	if err != nil {
		return nil, fmt.Errorf("oauth: listen: %w", err)
	}
	return &Loopback{ln: ln, path: path}, nil
}

func (l *Loopback) RedirectURI() string { return "http://" + l.ln.Addr().String() + l.path }

func (l *Loopback) Close() error { return l.ln.Close() }

func (l *Loopback) Wait(ctx context.Context, state string) (string, error) {
	type result struct {
		code string
		err  error
	}
	done := make(chan result, 1)
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second}
	srv.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != l.path {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		var res result
		switch {
		case subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(state)) != 1:
			res.err = ErrState
		case q.Get("error") != "":
			res.err = &ProviderError{Code: q.Get("error"), Description: q.Get("error_description")}
		case q.Get("code") == "":
			res.err = errors.New("oauth: no code")
		default:
			res.code = q.Get("code")
		}
		if res.err != nil {
			http.Error(w, "Myna could not connect. Go back to the app.", http.StatusBadRequest)
		} else {
			fmt.Fprint(w, "Connected. You can close this tab and go back to Myna.")
		}
		select {
		case done <- res:
		default:
		}
	})
	go srv.Serve(l.ln)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		srv.Shutdown(ctx)
	}()
	select {
	case res := <-done:
		return res.code, res.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}
