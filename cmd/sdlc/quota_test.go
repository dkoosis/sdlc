package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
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
// reset, the old check has no pace. codex, half through a week that resets
// on the 25th, has no pace at all: its windows are not a month.
func TestPaces(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	t.Setenv("PATH", dir)
	t.Setenv("HOME", dir)
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte("#!/bin/sh\necho '{\"copilot_plan\":\"individual\",\"quota_reset_date\":\"2026-11-01\",\"quota_snapshots\":{\"premium_interactions\":{\"entitlement\":300,\"remaining\":150,\"percent_remaining\":50}}}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	must(t, os.MkdirAll(filepath.Join(dir, ".codex"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, ".codex", "auth.json"), []byte(`{"tokens":{"access_token":"a","account_id":"b"}}`), 0o644))
	reset := time.Date(2026, 11, 1, 0, 0, 0, 0, time.Local).Format(time.RFC3339)
	week := strconv.FormatInt(time.Date(2026, 10, 25, 12, 0, 0, 0, time.Local).Unix(), 10)
	fake := map[string]string{
		"keyring": "echo k",
		"curl": `case "$*" in
*get_subscription*) printf 'HTTP/1.1 200 OK\r\n\r\n{"result":{"structuredContent":{"plan":"pro","status":"active","reviewUsage":{"used":5,"limit":10,"resetsAt":"` + reset + `"}}}}' ;;
*wham/usage*) printf '{"plan_type":"plus","rate_limit":{"limit_reached":false,"secondary_window":{"used_percent":50,"reset_at":` + week + `}}}' ;;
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

// fakeBins writes each script as an executable named for it in dir, and
// puts dir first on PATH.
func fakeBins(t *testing.T, dir string, scripts map[string]string) {
	t.Helper()
	for name, script := range scripts {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
}

// cubicReplies is a fake curl for cubic's MCP server whose get_subscription
// result is $SUB.
const cubicReplies = `case "$*" in
*initialize\"*) printf 'HTTP/1.1 200 OK\r\n\r\n{"result":{"protocolVersion":"2025-06-18"}}' ;;
*get_subscription*) printf 'HTTP/1.1 200 OK\r\n\r\n{"result":{"structuredContent":%s}}' "$SUB" ;;
*) printf 'HTTP/1.1 202 Accepted\r\n\r\n' ;;
esac`

// An unpaid or failed-payment cubic plan benches cubic until the next
// check, with that reason, and the banner says to pay on its billing page.
func TestCubicUnpaid(t *testing.T) {
	now := time.Date(2026, 10, 15, 12, 0, 0, 0, time.Local)
	for _, sub := range []string{
		`{"plan":"pro","status":"past_due","reviewUsage":{"used":1,"limit":10}}`,
		`{"plan":"pro","status":"active","reviewUsage":{"used":1,"limit":10},"flexCapacity":{"hasFailedPayment":true}}`,
	} {
		dir := t.TempDir()
		t.Setenv("XDG_STATE_HOME", dir)
		t.Setenv("HOME", dir)
		t.Setenv("SUB", sub)
		fakeBins(t, dir, map[string]string{"keyring": "echo k", "curl": cubicReplies, "gh": "exit 1"})
		checkQuotas(context.Background(), now)
		if got := benches(now); len(got) != 1 || got[0].name != "cubic" || got[0].until != "2026-10-16" || !strings.Contains(got[0].why, "unpaid") {
			t.Errorf("%s: benches %v, want cubic until 2026-10-16, unpaid", sub, got)
		}
		notes, _ := reviewNotes(nil, now)
		if !slices.ContainsFunc(notes, func(n string) bool {
			return strings.HasPrefix(n, "cubic benched") && strings.Contains(n, "billing page, "+plans["cubic"])
		}) {
			t.Errorf("%s: no banner line names cubic's billing page: %q", sub, notes)
		}
	}
}

// A bot benched for quota is usable from the first check after its reset,
// not from the day after: codex's limit reset at 02:59 and it sat benched all
// day (sdlc-rbl). A silence bench is not a quota matter and stays.
func TestUsableLiftsQuotaBench(t *testing.T) {
	now := time.Date(2026, 10, 18, 14, 0, 0, 0, time.Local)
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	t.Setenv("HOME", dir)
	must(t, os.MkdirAll(filepath.Join(dir, ".codex"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, ".codex", "auth.json"), []byte(`{"tokens":{"access_token":"a","account_id":"b"}}`), 0o644))
	fakeBins(t, dir, map[string]string{"keyring": "exit 3", "gh": "exit 1",
		"curl": `cat > /dev/null; echo '{"plan_type":"plus","rate_limit":{"limit_reached":false,"primary_window":{"used_percent":40,"reset_at":1}}}'`})
	writeBench(bench{name: "codex", until: "2026-10-19", why: "plus plan: limit reached until 2026-10-18T02:59:19-04:00"})
	writeBench(bench{name: "copilot", until: "2026-10-19", why: silentWhy + "#9 in 2h"})
	checkQuotas(context.Background(), now)
	if got := benches(now); len(got) != 1 || got[0].name != "copilot" {
		t.Errorf("benches after codex is usable: %v, want copilot's silence alone", got)
	}
}

// A cubic reply with no reviewUsage or status is unknown, never usable.
func TestCubicChangedReply(t *testing.T) {
	for _, sub := range []string{
		`{"plan":"pro","status":"active"}`,
		`{"plan":"pro","reviewUsage":{"used":1,"limit":10}}`,
	} {
		t.Setenv("SUB", sub)
		fakeBins(t, t.TempDir(), map[string]string{"keyring": "echo k", "curl": cubicReplies})
		if q := cubicQuota(context.Background(), time.Now()); q.state != "unknown" {
			t.Errorf("%s: got %s, %q, want unknown", sub, q.state, q.why)
		}
	}
}

// codex under its limit is usable, with the higher window's share used and
// its reset day (sdlc-u5x); a reply with no limit_reached is unknown, never
// usable.
func TestCodexQuota(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	must(t, os.MkdirAll(filepath.Join(dir, ".codex"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, ".codex", "auth.json"), []byte(`{"tokens":{"access_token":"a","account_id":"b"}}`), 0o644))
	fakeBins(t, dir, map[string]string{"curl": `cat > /dev/null; printf '%s' "$REPLY"`})
	for reply, want := range map[string]string{
		`{"plan_type":"plus","rate_limit":{"limit_reached":false,"primary_window":{"used_percent":40,"reset_at":1}}}`: "usable",
		`{"plan_type":"plus","rate_limit":{"primary_window":{"used_percent":40,"reset_at":1}}}`:                       "unknown",
		`{"plan_type":"plus","usage":{"reached":false}}`:                                                              "unknown",
	} {
		t.Setenv("REPLY", reply)
		if q := codexQuota(context.Background(), time.Now()); q.state != want {
			t.Errorf("%s: got %s, %q, want %s", reply, q.state, q.why, want)
		}
	}

	week := time.Date(2026, 10, 24, 9, 0, 0, 0, time.Local)
	t.Setenv("REPLY", `{"plan_type":"plus","rate_limit":{"limit_reached":false,"primary_window":{"used_percent":12,"reset_at":1},"secondary_window":{"used_percent":37,"reset_at":`+strconv.FormatInt(week.Unix(), 10)+`}}}`)
	if q := codexQuota(context.Background(), time.Now()); q.state != "usable" || q.used != 0.37 || q.resets != "2026-10-24" {
		t.Errorf("under the limit: got %s, used %g, resets %q; want usable, used 0.37, resets 2026-10-24", q.state, q.used, q.resets)
	}
}
