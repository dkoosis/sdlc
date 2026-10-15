package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// cubicQuota records an empty key as unknown, and every request after
// initialize names the protocol version the server agreed to.
func TestCubicQuota(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "headers")
	fake := map[string]string{
		"keyring": `printf "$KEY"`,
		// the request's headers come on stdin; each call's are logged after a ---
		"curl": `{ echo ---; cat; } >> "$LOG"
case "$*" in
*initialize\"*) printf 'HTTP/1.1 200 OK\r\nMcp-Session-Id: s1\r\n\r\n{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18"}}' ;;
*get_subscription*) printf 'HTTP/1.1 200 OK\r\n\r\n{"result":{"structuredContent":{"plan":"pro","status":"active","reviewUsage":{"used":1,"limit":10,"resetsAt":"2026-11-01T12:00:00Z"}}}}' ;;
*) printf 'HTTP/1.1 202 Accepted\r\n\r\n' ;;
esac`,
	}
	for name, script := range fake {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("LOG", log)

	t.Setenv("KEY", "")
	if q := cubicQuota(context.Background(), time.Now()); q.state != "unknown" || !strings.Contains(q.why, "empty") {
		t.Errorf("empty key: got %s, %q", q.state, q.why)
	}

	t.Setenv("KEY", "k")
	day := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC).Local().Format(time.DateOnly)
	if q := cubicQuota(context.Background(), time.Now()); q.state != "usable" || q.used != 0.1 || q.resets != day {
		t.Errorf("a live key: got %s, %q, used %g, resets %q; want usable, used 0.1, resets %s", q.state, q.why, q.used, q.resets, day)
	}
	raw, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	calls := strings.Split(string(raw), "---\n")[1:]
	if len(calls) != 3 || strings.Contains(calls[0], "MCP-Protocol-Version") {
		t.Fatalf("got %d calls, or initialize sent a version: %q", len(calls), calls)
	}
	for _, c := range calls[1:] {
		if !strings.Contains(c, "MCP-Protocol-Version: 2025-06-18") {
			t.Errorf("a call after initialize has no MCP-Protocol-Version: %q", c)
		}
	}
}

// A cubic and a Copilot result each with half its quota used, checked on the 3rd of a
// 31-day month, is on pace to run out and names the day, and still does on
// the 20th with no new check: the pace is as of the check. Checked on the
// 20th it is not, and only --outcomes (all) shows its pace. After the
// reset, the old check has no pace.
func TestPaces(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	t.Setenv("PATH", dir)
	t.Setenv("HOME", dir)
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte("#!/bin/sh\necho '{\"copilot_plan\":\"individual\",\"quota_reset_date\":\"2026-11-01\",\"quota_snapshots\":{\"premium_interactions\":{\"entitlement\":300,\"remaining\":150,\"percent_remaining\":50}}}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	reset := time.Date(2026, 11, 1, 0, 0, 0, 0, time.Local).Format(time.RFC3339)
	fake := map[string]string{
		"keyring": "echo k",
		"curl": `case "$*" in
*get_subscription*) printf 'HTTP/1.1 200 OK\r\n\r\n{"result":{"structuredContent":{"plan":"pro","status":"active","reviewUsage":{"used":5,"limit":10,"resetsAt":"` + reset + `"}}}}' ;;
*) printf 'HTTP/1.1 200 OK\r\n\r\n{}' ;;
esac`,
	}
	for name, script := range fake {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	third := time.Date(2026, 10, 3, 12, 0, 0, 0, time.Local)
	twentieth := time.Date(2026, 10, 20, 12, 0, 0, 0, time.Local)
	checkQuotas(context.Background(), third)
	want := []string{"cubic: 50% of quota used, 8% of the month gone; out by about the 6th", "copilot: 50% of quota used, 8% of the month gone; out by about the 6th"}
	for _, now := range []time.Time{third, twentieth} {
		if got := paces(now, false); !slices.Equal(got, want) {
			t.Errorf("checked on the 3rd, read on the %s: got %q, want %q", ordinal(now.Day()), got, want)
		}
	}
	if got := paces(time.Date(2026, 11, 2, 12, 0, 0, 0, time.Local), true); got != nil {
		t.Errorf("after the reset: got %q, want no pace", got)
	}
	checkQuotas(context.Background(), twentieth)
	if got := paces(twentieth, false); got != nil {
		t.Errorf("checked on the 20th: got %q, want no pace line", got)
	}
	want = []string{"cubic: 50% of quota used, 63% of the month gone", "copilot: 50% of quota used, 63% of the month gone"}
	if got := paces(twentieth, true); !slices.Equal(got, want) {
		t.Errorf("--outcomes, checked on the 20th: got %q, want %q", got, want)
	}
}

func TestOrdinal(t *testing.T) {
	for n, want := range map[int]string{1: "1st", 2: "2nd", 3: "3rd", 4: "4th", 11: "11th", 12: "12th", 13: "13th", 21: "21st", 22: "22nd", 31: "31st"} {
		if got := ordinal(n); got != want {
			t.Errorf("ordinal(%d) = %q, want %q", n, got, want)
		}
	}
}
