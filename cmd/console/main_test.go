// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestMain stands in for myna.exe when the test runs itself as the target.
func TestMain(m *testing.M) {
	if code := os.Getenv("MYNA_TEST_EXIT"); code != "" {
		time.Sleep(time.Duration(len(os.Getenv("MYNA_TEST_SLOW"))) * time.Second)
		os.Stdout.WriteString(strings.Join(os.Args[1:], " ") + "|" + os.Getenv("MYNA_CONSOLE"))
		n, _ := strconv.Atoi(code)
		os.Exit(n)
	}
	os.Exit(m.Run())
}

func TestOnlyNoArgumentsLeaveAtOnce(t *testing.T) {
	for _, args := range [][]string{{"--version"}, {"doctor"}, {"help"}, {"not-a-command"}, {"posts", "list"}} {
		if !waits(args) {
			t.Errorf("%v is waited for", args)
		}
	}
	if waits(nil) {
		t.Error("no arguments opens the window without waiting")
	}
}

func TestCommandsGiveBackOutputAndExitCode(t *testing.T) {
	for _, code := range []int{0, 2, 5} {
		t.Setenv("MYNA_TEST_EXIT", strconv.Itoa(code))
		var out, errs bytes.Buffer
		got := run(os.Args[0], []string{"doctor", "--json"}, strings.NewReader(""), &out, &errs)
		if got != code {
			t.Errorf("exit %d, want %d (%s)", got, code, errs.String())
		}
		if out.String() != "doctor --json|1" {
			t.Errorf("myna.exe saw %q, want its arguments and MYNA_CONSOLE=1", out.String())
		}
	}
}

func TestTheWindowIsNotWaitedFor(t *testing.T) {
	t.Setenv("MYNA_TEST_EXIT", "3")
	t.Setenv("MYNA_TEST_SLOW", "xx")
	start := time.Now()
	if got := run(os.Args[0], nil, nil, nil, nil); got != 0 {
		t.Fatalf("exit %d", got)
	}
	if d := time.Since(start); d > 1500*time.Millisecond {
		t.Errorf("myna.com waited %v for the window", d)
	}
}

func TestAMissingMynaExeSaysSo(t *testing.T) {
	var errs bytes.Buffer
	if got := run("/nowhere/myna.exe", []string{"doctor"}, nil, nil, &errs); got != 1 || !strings.Contains(errs.String(), "myna:") {
		t.Errorf("exit %d, %q", got, errs.String())
	}
}
