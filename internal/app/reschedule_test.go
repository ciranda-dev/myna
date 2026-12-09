// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"fmt"
	"testing"
	"time"
)

func targetAt(t *testing.T, v map[string]any) time.Time {
	t.Helper()
	targets, _ := dig(v, "post", "targets").([]any)
	if len(targets) != 1 {
		t.Fatalf("targets %v", v)
	}
	s, _ := dig(targets[0], "scheduleAt").(string)
	at, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatalf("scheduleAt %q: %v", s, err)
	}
	return at
}

func TestRescheduleCommand(t *testing.T) {
	h, _, dir := startTestEngine(t)
	zone := time.FixedZone("", 4*3600)
	first := time.Now().Add(48 * time.Hour).Truncate(time.Second).In(zone)
	code, v := runJSON(t, dir, "", "post", "create", h.media, "--to", "app", "--at", first.Format(time.RFC3339), "--idempotency-key", "move-me")
	if code != 3 {
		t.Fatalf("create %d %v", code, v)
	}
	id := dig(v, "post", "id").(string)
	if at := targetAt(t, v); !at.Equal(first) {
		t.Fatalf("created at %v", at)
	}

	if code, v := runJSON(t, dir, "", "posts", "reschedule", id); code != 2 || errorCode(v) != "usage" {
		t.Fatalf("no --at %d %v", code, v)
	}
	if code, v := runJSON(t, dir, "", "posts", "reschedule", id, "--at", "tomorrow"); code != 1 || errorCode(v) != "bad_request" {
		t.Fatalf("bad time %d %v", code, v)
	}
	if code, v := runJSON(t, dir, "", "posts", "reschedule", id, "--at", "2026-12-24T18:00:00"); code != 1 || errorCode(v) != "bad_request" {
		t.Fatalf("time without an offset %d %v", code, v)
	}

	later := first.Add(24 * time.Hour)
	code, v = runJSON(t, dir, "", "posts", "reschedule", id, "--at", later.Format(time.RFC3339))
	if code != 0 || fmt.Sprint(v["results"]) != fmt.Sprintf("[map[postId:%s result:done targetId:app]]", id) {
		t.Fatalf("reschedule %d %v", code, v)
	}
	if at := targetAt(t, v); !at.Equal(later) {
		t.Fatalf("moved to %v, want %v", at, later)
	}
	if code, v := runJSON(t, dir, "", "posts", "get", id); code != 0 || !targetAt(t, v).Equal(later) {
		t.Fatalf("get %d %v", code, v)
	}

	soon := time.Now().Add(20 * time.Second).Format(time.RFC3339)
	code, v = runJSON(t, dir, "", "posts", "reschedule", id, "--at", soon, "--target", "app")
	if results, _ := v["results"].([]any); code != 1 || len(results) != 1 || dig(results[0], "result") != "failed" || dig(results[0], "reason") == "" {
		t.Fatalf("too soon %d %v", code, v)
	}
	if at := targetAt(t, v); !at.Equal(later) {
		t.Fatalf("a refused time moved it to %v", at)
	}

	if code, v := runJSON(t, dir, "", "posts", "reschedule", id, "--at", later.Format(time.RFC3339), "--target", "nope"); code != 4 || errorCode(v) != "not_found" {
		t.Fatalf("unknown target %d %v", code, v)
	}
	if code, v := runJSON(t, dir, "", "posts", "reschedule", "nope", "--at", later.Format(time.RFC3339)); code != 4 || errorCode(v) != "not_found" {
		t.Fatalf("unknown post %d %v", code, v)
	}

	if code, v := runJSON(t, dir, "", "posts", "cancel", id); code != 0 {
		t.Fatalf("cancel %d %v", code, v)
	}
	if code, v := runJSON(t, dir, "", "posts", "reschedule", id, "--at", later.Format(time.RFC3339)); code != 1 || errorCode(v) != "invalid_state" {
		t.Fatalf("nothing left to send %d %v", code, v)
	}
}

func TestRescheduleTool(t *testing.T) {
	h, _, dir := startTestEngine(t)
	first := time.Now().Add(48 * time.Hour).Truncate(time.Second).UTC()
	code, v := runJSON(t, dir, "", "post", "create", h.media, "--to", "app", "--at", first.Format(time.RFC3339))
	if code != 3 {
		t.Fatalf("create %d %v", code, v)
	}
	id := dig(v, "post", "id").(string)
	m := startMCP(t, dir)
	later := first.Add(3 * time.Hour)
	moved, isErr := m.tool("reschedule", map[string]any{"id": id, "at": later.Format(time.RFC3339)}, modern, nil)
	if isErr || fmt.Sprint(dig(moved, "results")) != fmt.Sprintf("[map[postId:%s result:done targetId:app]]", id) || !targetAt(t, moved).Equal(later) {
		t.Fatalf("reschedule %v", moved)
	}
	bad, isErr := m.tool("reschedule", map[string]any{"id": id, "at": "soon"}, modern, nil)
	if !isErr || dig(bad, "error", "code") != "bad_request" {
		t.Fatalf("bad time %v", bad)
	}
}

func TestRescheduleSkipsFollowUps(t *testing.T) {
	h, _, dir := startTestEngine(t)
	first := time.Now().Add(48 * time.Hour).Truncate(time.Second).UTC()
	code, v := runJSON(t, dir, "", "post", "create", h.media, "--to", "vid", "--title", "Hi", "--at", first.Format(time.RFC3339),
		"--follow-up", "txt:Acct a-txt=New {link}")
	if code != 3 {
		t.Fatalf("create %d %v", code, v)
	}
	id := dig(v, "post", "id").(string)
	later := first.Add(24 * time.Hour)
	code, v = runJSON(t, dir, "", "posts", "reschedule", id, "--at", later.Format(time.RFC3339))
	results, _ := v["results"].([]any)
	if code != 0 || len(results) != 1 || dig(results[0], "targetId") != "vid" || dig(results[0], "result") != "done" {
		t.Fatalf("reschedule %d %v", code, v)
	}
	for _, tg := range dig(v, "post", "targets").([]any) {
		s, _ := dig(tg, "scheduleAt").(string)
		at, _ := time.Parse(time.RFC3339, s)
		switch {
		case dig(tg, "after") == nil || dig(tg, "after") == "":
			if !at.Equal(later) {
				t.Fatalf("video at %q", s)
			}
		case s != "" && at.Equal(later):
			t.Fatalf("the follow-up was rescheduled %v", tg)
		}
	}
}
