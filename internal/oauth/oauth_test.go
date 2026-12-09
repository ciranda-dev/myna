// SPDX-License-Identifier: AGPL-3.0-only

package oauth

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"testing"
	"time"
)

func TestVerifierIsValidAndFresh(t *testing.T) {
	valid := regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)
	a, b := Verifier(), Verifier()
	if !valid.MatchString(a) {
		t.Fatalf("verifier %q is not RFC 7636", a)
	}
	if a == b {
		t.Fatal("two verifiers are equal")
	}
}

func TestChallengeS256(t *testing.T) {
	got := ChallengeS256("abc")
	if want := "ungWv48Bz-pBQUDeXa4iI7ADYaOWF3qctBD_YfIAFa0"; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func TestChallengeHex(t *testing.T) {
	got := ChallengeHex("abc")
	if want := "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func redirect(t *testing.T, l *Loopback, path string, q url.Values) *http.Response {
	t.Helper()
	u, err := url.Parse(l.RedirectURI())
	if err != nil {
		t.Fatal(err)
	}
	u.Path = path
	u.RawQuery = q.Encode()
	resp, err := http.Get(u.String())
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

func wait(t *testing.T, l *Loopback, state string) <-chan error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	errc := make(chan error, 1)
	go func() {
		code, err := l.Wait(ctx, state)
		if err == nil && code != "the-code" {
			err = errors.New("wrong code " + code)
		}
		errc <- err
	}()
	time.Sleep(20 * time.Millisecond)
	return errc
}

func listen(t *testing.T) *Loopback {
	t.Helper()
	l, err := Listen("/callback/")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l
}

func TestLoopbackReturnsTheCode(t *testing.T) {
	l := listen(t)
	if u, _ := url.Parse(l.RedirectURI()); u.Hostname() != "127.0.0.1" || u.Port() == "" || u.Path != "/callback/" {
		t.Fatalf("redirect URI %s", l.RedirectURI())
	}
	errc := wait(t, l, "s1")
	if resp := redirect(t, l, "/other", url.Values{"state": {"s1"}, "code": {"x"}}); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("other path: %d", resp.StatusCode)
	}
	redirect(t, l, "/callback/", url.Values{"state": {"s1"}, "code": {"the-code"}})
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
}

func TestLoopbackRefusesAnotherState(t *testing.T) {
	l := listen(t)
	errc := wait(t, l, "s1")
	redirect(t, l, "/callback/", url.Values{"state": {"s2"}, "code": {"the-code"}})
	if err := <-errc; !errors.Is(err, ErrState) {
		t.Fatalf("got %v, want ErrState", err)
	}
}

func TestLoopbackReportsAProviderError(t *testing.T) {
	l := listen(t)
	errc := wait(t, l, "s1")
	redirect(t, l, "/callback/", url.Values{"state": {"s1"}, "error": {"access_denied"}})
	var pe *ProviderError
	if err := <-errc; !errors.As(err, &pe) || pe.Code != "access_denied" {
		t.Fatalf("got %v, want the provider's error", err)
	}
}

func TestLoopbackNeedsACode(t *testing.T) {
	l := listen(t)
	errc := wait(t, l, "s1")
	redirect(t, l, "/callback/", url.Values{"state": {"s1"}})
	if err := <-errc; err == nil {
		t.Fatal("a redirect without a code was accepted")
	}
}
