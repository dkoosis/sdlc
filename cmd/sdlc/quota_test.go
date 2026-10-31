package main

import (
	"context"
	"fmt"
	"maps"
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
	fakeBins(t, dir, fake)
	t.Setenv("LOG", log)

	t.Setenv("KEY", "")
	if q := cubicQuota(context.Background(), cubic, time.Now()); q.state != "unknown" || !strings.Contains(q.why, "empty") {
		t.Errorf("empty key: got %s, %q", q.state, q.why)
	}

	t.Setenv("KEY", "k")
	day := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC).Local().Format(time.RFC3339)
	if q := cubicQuota(context.Background(), cubic, time.Now()); q.state != "usable" || q.used != 0.1 || q.resets != day || !aMonth(q.window) {
		t.Errorf("a live key: got %s, %q, used %g, resets %q, window %d; want usable, used 0.1, resets %s, a month's window", q.state, q.why, q.used, q.resets, q.window, day)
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

// aMonth is whether s seconds is 30 or 31 days, give or take a DST hour.
func aMonth(s int64) bool {
	d := time.Duration(s) * time.Second
	return d >= 30*24*time.Hour-time.Hour && d <= 31*24*time.Hour+time.Hour
}

// A month before the 31st, after a shorter month, is that month's last day.
func TestMonthWindow(t *testing.T) {
	for reset, days := range map[string]int64{"2026-03-31": 31, "2026-10-31": 31, "2026-03-15": 28, "2028-03-30": 30} {
		r, _ := time.Parse(time.DateOnly, reset)
		if got := monthWindow(r); got != days*86400 {
			t.Errorf("monthWindow(%s) = %d days, want %d", reset, got/86400, days)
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
	fakeBin(t, dir, "gh", `echo '{"copilot_plan":"individual","quota_reset_date":"2026-11-01","quota_snapshots":{"premium_interactions":{"entitlement":300,"remaining":150,"percent_remaining":50}}}'`)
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
		fakeBin(t, dir, name, script)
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

// A month's window short by the hour a DST change takes still has a pace:
// February less an hour is a month, not a week (sdlc-syni).
func TestPacesDST(t *testing.T) {
	now := time.Date(2027, 3, 10, 12, 0, 0, 0, time.Local)
	reset := time.Date(2027, 3, 23, 0, 0, 0, 0, time.Local).Format(time.RFC3339)
	writeQuotas(t, "cubic\tusable\t\tpro plan\t"+now.Format(time.RFC3339)+"\t0.5\t"+reset+"\t"+cubic.page+"\t"+strconv.Itoa(28*24*60*60-60*60))
	if got := paces(now, true); len(got) != 1 || !strings.HasPrefix(got[0], "cubic: 50% of quota used") {
		t.Errorf("got %q, want cubic's pace", got)
	}
}

// writeQuotas puts lines in quotaFile, under a state dir of t's own.
func writeQuotas(t *testing.T, lines ...string) {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	must(t, os.MkdirAll(stateDir(), 0o755))
	must(t, os.WriteFile(quotaFile(), []byte(strings.Join(lines, "\n")+"\n"), 0o644))
}

// A bot has headroom when its last check found it usable and under pace:
// on the 11th of a 30-day month, a third gone, 20% used is under and 50%
// over. An idle codex has headroom though its window starts at the check;
// unknown, benched, a reset past and no window give none (sdlc-7uxt).
func TestHeadroom(t *testing.T) {
	at := time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC)
	month := "2026-12-01T00:00:00Z\tpage\t2592000"
	line := func(name, state, used, rest string) string {
		return strings.Join([]string{name, state, "", "why", at.Format(time.RFC3339), used, rest}, "\t")
	}
	writeQuotas(t,
		line("cubic", "usable", "0.2", month),
		line("copilot", "usable", "0.5", month),
		line("codex", "usable", "0", at.Add(5*time.Hour).Format(time.RFC3339)+"\tpage\t18000"),
		line("claude", "unknown", "0.1", month),
		line("surmado", "benched", "0.1", month),
		line("coderabbit", "usable", "0.1", "2026-12-01T00:00:00Z\tpage\t"),
		line("old", "usable", "0.1", "2026-11-10T00:00:00Z\tpage\t2592000"),
	)
	got := headroom(at.Add(time.Hour))
	want := map[string]bool{"cubic": true, "codex": true}
	if !maps.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestOrdinal(t *testing.T) {
	for n, want := range map[int]string{1: "1st", 2: "2nd", 3: "3rd", 4: "4th", 11: "11th", 12: "12th", 13: "13th", 21: "21st", 22: "22nd", 31: "31st"} {
		if got := ordinal(n); got != want {
			t.Errorf("ordinal(%d) = %q, want %q", n, got, want)
		}
	}
}

// claude's seven-day share and reset day come from the last rate_limit_event
// in the newest log a headless claude wrote, a review's or the sweep's; the
// share is as of that log. A spent window benches it until the day after
// it resets; no log is unknown. quota.tsv then has a claude line with a
// share and a reset day, and every line ends in its bot's usage page
// (sdlc-c6t.6). Its week gets no month's pace, as codex's does not.
func TestClaudeQuota(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	t.Setenv("HOME", dir)
	fakeBins(t, dir, map[string]string{"keyring": "exit 3", "gh": "exit 1", "curl": "exit 7"})
	now := time.Date(2026, 10, 18, 14, 0, 0, 0, time.Local)
	if q := claudeQuota(context.Background(), claude, now); q.state != "unknown" || q.resets != "" {
		t.Errorf("no log: got %s, %q, resets %q; want unknown", q.state, q.why, q.resets)
	}
	reset := time.Date(2026, 10, 24, 9, 0, 0, 0, time.Local)
	event := func(used float64) string {
		return `{"type":"system","subtype":"init"}` + "\n" +
			fmt.Sprintf(`{"type":"rate_limit_event","rate_limit_info":{"unifiedWindows":{"five_hour":{"utilization":0.5,"resetsAt":1},"seven_day":{"utilization":%g,"resetsAt":%d}}}}`, used, reset.Unix()) + "\n" +
			`{"type":"result","result":"{\"findings\":0}"}` + "\n"
	}
	must(t, os.MkdirAll(filepath.Join(dir, "sdlc", "review"), 0o755))
	must(t, os.MkdirAll(filepath.Join(dir, "sdlc", "sweep"), 0o755))
	noShare := fmt.Sprintf(`{"type":"rate_limit_event","rate_limit_info":{"unifiedWindows":{"seven_day":{"resetsAt":%d}}}}`, reset.Unix())
	must(t, os.WriteFile(filepath.Join(dir, "sdlc", "review", "x.log"), []byte(noShare), 0o644))
	if q := claudeQuota(context.Background(), claude, now); q.state != "unknown" {
		t.Errorf("a window with no utilization: got %s, %q; want unknown", q.state, q.why)
	}
	must(t, os.WriteFile(filepath.Join(dir, "sdlc", "review", "x.log"), []byte(event(0.14)), 0o644))
	must(t, os.Chtimes(filepath.Join(dir, "sdlc", "review", "x.log"), now.Add(-time.Hour), now.Add(-time.Hour)))
	if q := claudeQuota(context.Background(), claude, now); q.state != "usable" || q.used != 0.14 || q.resets != time.Date(2026, 10, 24, 9, 0, 0, 0, time.Local).Format(time.RFC3339) || !q.at.Equal(now.Add(-time.Hour)) || q.window != 604800 {
		t.Errorf("one log: got %s, %q, used %g, resets %q, at %s, window %d; want usable, used 0.14, resets 2026-10-24 09:00, at the log's time, window 604800", q.state, q.why, q.used, q.resets, q.at, q.window)
	}
	must(t, os.WriteFile(filepath.Join(dir, "sdlc", "sweep", "y.log"), []byte(event(1)), 0o644))
	must(t, os.Chtimes(filepath.Join(dir, "sdlc", "sweep", "y.log"), now, now))
	if q := claudeQuota(context.Background(), claude, now); q.state != "benched" || q.until != "2026-10-25" || q.used != 1 || q.resets != time.Date(2026, 10, 24, 9, 0, 0, 0, time.Local).Format(time.RFC3339) {
		t.Errorf("a newer spent log: got %s, until %q, %q, used %g, resets %q; want benched until 2026-10-25, used 1, resets 2026-10-24 09:00", q.state, q.until, q.why, q.used, q.resets)
	}
	must(t, os.Remove(filepath.Join(dir, "sdlc", "sweep", "y.log")))
	checkQuotas(context.Background(), now)
	data, err := os.ReadFile(quotaFile())
	must(t, err)
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	for _, line := range lines {
		if f := strings.Split(line, "\t"); len(f) != 9 || f[7] != page(f[0]) || f[0] != agy.name && !strings.HasPrefix(f[7], "https://") {
			t.Errorf("no usage page on %q", line)
		}
	}
	if i := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, "claude\t") }); i < 0 || !strings.Contains(lines[i], "\t0.14\t"+time.Date(2026, 10, 24, 9, 0, 0, 0, time.Local).Format(time.RFC3339)+"\thttps://claude.ai/settings/usage\t604800") {
		t.Errorf("no claude line with a share, a reset time and its usage page:\n%s", data)
	}
	if got := paces(now, true); got != nil {
		t.Errorf("claude's week got a month's pace: %q", got)
	}
}

// fakeBins puts each script in dir as an executable named for it, and puts
// dir first on PATH.
func fakeBins(t *testing.T, dir string, scripts map[string]string) {
	t.Helper()
	for name, script := range scripts {
		fakeBin(t, dir, name, script)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
}

// fakeBin puts a shell script in dir as an executable named name.
func fakeBin(t *testing.T, dir, name, script string) {
	t.Helper()
	must(t, linkFake(dir, name, script))
}

// linkFake puts script in dir as a hidden body, and links dir/name to one
// shell that sources the body named for how it was called. macOS scans an
// executable the first time it runs, up to half a second under load, so the
// fakes share one, scanned once per machine.
func linkFake(dir, name, script string) error {
	link := filepath.Join(dir, name)
	body := filepath.Join(filepath.Dir(link), "."+filepath.Base(link))
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(body, []byte(script+"\n"), 0o644); err != nil {
		return err
	}
	// one left by another run is reused only if it is this shell
	shell, src := filepath.Join(os.TempDir(), "sdlc-fake"), "#!/bin/sh\n. \"${0%/*}/.${0##*/}\"\n"
	if have, err := os.ReadFile(shell); err != nil || string(have) != src {
		tmp := fmt.Sprintf("%s.%d", shell, os.Getpid())
		if err := os.WriteFile(tmp, []byte(src), 0o755); err != nil {
			return err
		}
		if err := os.Rename(tmp, shell); err != nil {
			return err
		}
	}
	if err := os.Remove(link); err != nil && !os.IsNotExist(err) {
		return err
	}
	return os.Symlink(shell, link)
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
			return strings.HasPrefix(n, "cubic benched") && strings.Contains(n, "billing page, "+cubic.page)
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
	writeBench(bench{name: "copilot", until: "2026-10-19", why: "has not reviewed #9 in 2h", kind: silentBench})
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
		if q := cubicQuota(context.Background(), cubic, time.Now()); q.state != "unknown" {
			t.Errorf("%s: got %s, %q, want unknown", sub, q.state, q.why)
		}
	}
}

// codex under its limit is usable, with the share used of the window most
// ahead of its pace and its reset (sdlc-u5x, sdlc-7uxt); a reply with no
// limit_reached is unknown, never usable.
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
		if q := codexQuota(context.Background(), codex, time.Now()); q.state != want {
			t.Errorf("%s: got %s, %q, want %s", reply, q.state, q.why, want)
		}
	}

	week := time.Date(2026, 10, 24, 9, 0, 0, 0, time.Local)
	t.Setenv("REPLY", `{"plan_type":"plus","rate_limit":{"limit_reached":false,"primary_window":{"used_percent":12,"reset_at":1},"secondary_window":{"used_percent":37,"reset_at":`+strconv.FormatInt(week.Unix(), 10)+`}}}`)
	if q := codexQuota(context.Background(), codex, time.Now()); q.state != "usable" || q.used != 0.37 || q.resets != week.Format(time.RFC3339) || q.window != 0 {
		t.Errorf("under the limit: got %s, used %g, resets %q, window %d; want usable, used 0.37, resets 2026-10-24 09:00, no window", q.state, q.used, q.resets, q.window)
	}

	// the window furthest ahead of its pace is recorded, not the fuller: a
	// week 60% used a day in runs out before 5 hours 70% used with half an
	// hour left, so headroom sees the week (sdlc-7uxt)
	t.Setenv("REPLY", `{"plan_type":"plus","rate_limit":{"limit_reached":false,"primary_window":{"used_percent":70,"limit_window_seconds":18000,"reset_after_seconds":1800},"secondary_window":{"used_percent":60,"limit_window_seconds":604800,"reset_after_seconds":518400}}}`)
	if q := codexQuota(context.Background(), codex, week); q.used != 0.6 || q.window != 604800 {
		t.Errorf("a week ahead of pace beside a fuller 5 hours: got used %g, window %d; want the week's 0.6 and 604800", q.used, q.window)
	}

	// a window with no used_percent gives no share, not none used, so the
	// line has no reset and headroom finds none (cubic on #336)
	t.Setenv("REPLY", `{"plan_type":"plus","rate_limit":{"limit_reached":false,"primary_window":{"limit_window_seconds":18000,"reset_after_seconds":1800}}}`)
	if q := codexQuota(context.Background(), codex, week); q.state != "usable" || q.used != 0 || q.resets != "" {
		t.Errorf("no used_percent: got %s, used %g, resets %q; want usable with no share or reset", q.state, q.used, q.resets)
	}

	// reset_at absent: reset_after_seconds counts from the read (sdlc quota.tsv
	// had codex usable with no share or reset day)
	now := time.Date(2026, 10, 20, 23, 30, 0, 0, time.Local)
	t.Setenv("REPLY", `{"plan_type":"plus","rate_limit":{"limit_reached":false,"primary_window":{"used_percent":40,"limit_window_seconds":18000,"reset_after_seconds":3600}}}`)
	if q := codexQuota(context.Background(), codex, now); q.state != "usable" || q.used != 0.4 || q.resets != now.Add(time.Hour).Format(time.RFC3339) || q.window != 18000 {
		t.Errorf("reset_after_seconds only: got %s, used %g, resets %q, window %d; want usable, used 0.4, resets an hour on, window 18000", q.state, q.used, q.resets, q.window)
	}
	t.Setenv("REPLY", `{"plan_type":"plus","rate_limit":{"limit_reached":true,"primary_window":{"used_percent":100,"limit_window_seconds":18000,"reset_after_seconds":3600},"secondary_window":{"used_percent":60,"limit_window_seconds":604800,"reset_after_seconds":86400}}}`)
	if q := codexQuota(context.Background(), codex, now); q.state != "benched" || q.until != "2026-10-22" || q.window != 18000 {
		t.Errorf("benched, reset_after_seconds only: got %s, until %q, %q, window %d; want benched until 2026-10-22, the spent window's 18000", q.state, q.until, q.why, q.window)
	}
}

// Copilot out of premium requests is benched until its reset day; a read
// that fails, hangs or gives JSON without its fields is unknown, with why.
func TestCopilotQuota(t *testing.T) {
	shorten(t, &sourceWait, 300*time.Millisecond)
	now := time.Now()
	for gh, want := range map[string]quota{
		`echo '{"copilot_plan":"individual","quota_reset_date":"2999-11-01","quota_snapshots":{"premium_interactions":{"entitlement":300,"remaining":0,"percent_remaining":0}}}'`: {state: "benched", until: "2999-11-01", why: "individual plan: no premium requests left until 2999-11-01"},
		"echo 'HTTP 500' >&2; exit 1":          {state: "unknown", why: "gh api /copilot_internal/user: HTTP 500"},
		"exec sleep 5":                         {state: "unknown", why: "gh api /copilot_internal/user: no answer in 300ms"},
		`echo '{"copilot_plan":"individual"}'`: {state: "unknown", why: "gh api /copilot_internal/user gave no quota_snapshots.premium_interactions.remaining"},
	} {
		fakeBins(t, t.TempDir(), map[string]string{"gh": gh})
		if q := copilotQuota(t.Context(), copilot, now); q.state != want.state || q.until != want.until || q.why != want.why || aMonth(q.window) != (want.state == "benched") {
			t.Errorf("gh %s: got %+v, want %+v, a month's window when benched", gh, q, want)
		}
	}
}

// With no key stored or a locked keychain, cubic's read is unknown and says
// what to do.
func TestCubicNoKey(t *testing.T) {
	for exit, want := range map[string]string{"3": "no key: keyring set sdlc cubic", "4": "the keychain is locked"} {
		fakeBins(t, t.TempDir(), map[string]string{"keyring": "exit " + exit})
		if q := cubicQuota(t.Context(), cubic, time.Now()); q.state != "unknown" || !strings.HasPrefix(q.why, want) {
			t.Errorf("keyring exits %s: got %+v, want %q", exit, q, want)
		}
	}
}

// A failed check keeps the bot's last share and reset while that reset is
// ahead: cubic's MCP timed out and glance drew its bar empty though the last
// read said 103% used. A reset already past is dropped.
func TestUnknownKeepsLastFigure(t *testing.T) {
	now := time.Date(2026, 10, 20, 14, 0, 0, 0, time.Local)
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	t.Setenv("HOME", dir)
	fakeBins(t, dir, map[string]string{"keyring": "exit 3", "gh": "exit 1", "curl": "exit 7"})
	ahead := now.Add(72 * time.Hour).Format(time.RFC3339)
	past := now.Add(-time.Hour).Format(time.RFC3339)
	must(t, os.MkdirAll(filepath.Dir(quotaFile()), 0o755))
	must(t, os.WriteFile(quotaFile(), []byte(
		"cubic\tbenched\t2026-10-23\tpro plan\t"+now.Add(-time.Hour).Format(time.RFC3339)+"\t1.03\t"+ahead+"\t"+cubic.page+"\t2678400\n"+
			"copilot\tusable\t\tpro plan\t"+now.Add(-2*time.Hour).Format(time.RFC3339)+"\t0.5\t"+past+"\t"+copilot.page+"\n"), 0o644))
	checkQuotas(context.Background(), now)
	got := map[string]quota{}
	for _, q := range readQuotas() {
		got[q.name] = q
	}
	if q := got["cubic"]; q.state != "unknown" || q.why != "no key: keyring set sdlc cubic" || q.used != 1.03 || q.resets != ahead || q.window != 2678400 {
		t.Errorf("cubic: got %s, %q, used %g, resets %q, window %d; want unknown, the new why, used 1.03, resets %s, window 2678400", q.state, q.why, q.used, q.resets, q.window, ahead)
	}
	if q := got["copilot"]; q.state != "unknown" || q.used != 0 || q.resets != "" {
		t.Errorf("copilot: got %s, used %g, resets %q; want unknown with no figure, its reset past", q.state, q.used, q.resets)
	}
	if p := paces(now, true); p != nil {
		t.Errorf("an unknown line got a pace: %q", p)
	}
}

// Each candidate is usable when its harness is installed and lists its
// model, missing when the harness or the model is absent, and unknown, with
// why, when a probe fails or hangs; candidates.tsv holds one line each.
func TestCandidates(t *testing.T) {
	shorten(t, &sourceWait, 500*time.Millisecond)
	const pi = "provider model context\nalibaba-plan qwen3.8-max 1M\nalibaba-plan glm-5.3 1M\ndeepseek deepseek-v4-pro 1M\n"
	const agy = "Fetching available models...\ngemini-4-argon-high\tGemini 4 Argon (High)\n"
	for name, tc := range map[string]struct {
		bins map[string]string
		want map[string]string // candidate name: state and why, tab-separated
	}{
		"listed": {map[string]string{"pi": "printf '" + strings.ReplaceAll(pi, "\n", "\\n") + "'", "agy": "printf '" + strings.ReplaceAll(agy, "\n", "\\n") + "'"}, map[string]string{
			"qwen3.8-max":     "usable\tlisted by pi --list-models",
			"qwen3.7-max":     "missing\talibaba-plan/qwen3.7-max is not in pi --list-models",
			"deepseek-direct": "usable\tlisted by pi --list-models",
			"deepseek-v4-pro": "missing\talibaba-plan/deepseek-v4-pro is not in pi --list-models",
			"kimi-k3":         "missing\talibaba-cloud/kimi-k3 is not in pi --list-models",
			"argon":           "usable\tlisted by agy models",
		}},
		"no harness": {map[string]string{"pi": "exit 0", "agy": "exit 0"}, map[string]string{
			"glm-5.3": "missing\talibaba-plan/glm-5.3 is not in pi --list-models",
			"argon":   "missing\tgemini-4-argon-high is not in agy models",
		}},
		"probe fails": {map[string]string{"pi": "echo 'boom' >&2; exit 1", "agy": "exec sleep 5"}, map[string]string{
			"glm-5.3": "unknown\tpi --list-models: boom",
			"argon":   "unknown\tagy models: no answer in 500ms",
		}},
	} {
		dir := t.TempDir()
		fakeBins(t, dir, tc.bins)
		t.Setenv("XDG_STATE_HOME", dir)
		t.Setenv("HOME", dir)
		checkQuotas(t.Context(), time.Now())
		got := map[string]string{}
		for _, f := range readLines(candidatesFile()) {
			if len(f) != 5 {
				t.Fatalf("%s: line %q has %d fields, want 5", name, f, len(f))
			}
			got[f[0]] = f[3] + "\t" + f[4]
		}
		if len(got) != len(candidateList) {
			t.Errorf("%s: %d lines, want %d", name, len(got), len(candidateList))
		}
		for c, want := range tc.want {
			if got[c] != want {
				t.Errorf("%s: %s: got %q, want %q", name, c, got[c], want)
			}
		}
	}
	// a harness not on PATH is missing, not unknown
	t.Setenv("PATH", t.TempDir())
	for _, l := range candidateLines(t.Context()) {
		if l[3] != "missing" || !strings.HasSuffix(l[4], " is not installed") {
			t.Errorf("no binary: got %q, want missing, not installed", l)
		}
	}
}
