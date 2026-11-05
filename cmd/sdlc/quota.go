package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// quota is what a vendor says of a bot's plan and usage, as last read:
// usable, benched until a day and why, or unknown and why. Unknown never
// benches: a limit notice on the PR still does (benchNotices). A bot whose
// vendor reports its quota has the share used and when it resets: the time,
// in RFC 3339, when the vendor gives one, else the day, and the length in
// seconds of the window they describe (0 when the vendor gives none).
type quota struct {
	name, state, until, why string
	unpaid                  bool // benched for an unpaid plan, not spent quota
	at                      time.Time
	used                    float64
	resets                  string
	window                  int64
}

// quotaFile is the record of each vendor read, a line
// "name<TAB>state<TAB>until<TAB>why<TAB>read at<TAB>used<TAB>resets<TAB>usage page<TAB>window"
// each, beside benchFile; window is the length in whole seconds of the
// window used and resets describe, empty when unknown. The banner reads these files, never a vendor;
// glance draws them.
func quotaFile() string {
	return filepath.Join(stateDir(), "quota.tsv")
}

// checkQuotas reads each bot's plan and usage from its vendor (bot.read)
// at once, and claude's from its last log, before ship, the
// sweep or merge asks any, records what each said, and benches a bot out
// of quota until its reset day. A read that comes back unknown keeps the
// bot's share used, reset and window from its last line while that reset is still
// ahead, so a vendor that times out does not blank the figure glance draws;
// a reset already past is dropped.
func checkQuotas(ctx context.Context, now time.Time) {
	all := everyone()
	qs := make([]quota, len(all))
	var wg sync.WaitGroup
	for i := range all {
		b := &all[i]
		wg.Go(func() { qs[i] = b.read(ctx, *b, now) })
	}
	wg.Wait()
	last := map[string]quota{}
	rows := readQuotas()
	for i := range rows {
		q := &rows[i]
		last[q.name] = *q
	}
	lines := make([][]string, 0, len(qs))
	for iq := range qs {
		q := &qs[iq]
		if p, ok := last[q.name]; ok && q.state == stateUnknown && q.resets == "" && p.resets != "" {
			if to, err := resetTime(p.resets); err == nil && to.After(now) {
				q.used, q.resets, q.window = p.used, p.resets, p.window
			}
		}
		q.why = strings.NewReplacer("\t", " ", "\n", " ").Replace(q.why)
		used := ""
		if q.resets != "" {
			used = strconv.FormatFloat(q.used, 'g', -1, 64)
		}
		window := ""
		if q.window > 0 {
			window = strconv.FormatInt(q.window, 10)
		}
		lines = append(lines, []string{q.name, q.state, q.until, q.why, q.at.Format(time.RFC3339), used, q.resets, page(q.name), window})
		if q.state == stateUsable {
			// the vendor says the bot has quota, so a quota bench ends now,
			// not at the end of its reset day; a silence bench stays
			liftBench(q.name)
			forget(q.name) // a bench, as for silence, is said once all the same
		}
		if q.state == stateBenched && q.until > now.Local().Format(benchStamp) {
			kind := quotaBench
			if q.unpaid {
				kind = unpaidBench
			}
			writeBench(bench{name: q.name, until: q.until, why: q.why, kind: kind})
		}
	}
	_ = writeLines(quotaFile(), lines)
}

// copilotQuota reads gh api /copilot_internal/user (undocumented): no
// premium requests remaining benches Copilot until quota_reset_date.
func copilotQuota(ctx context.Context, b bot, now time.Time) quota {
	ctx, cancel := context.WithTimeout(ctx, sourceWait)
	defer cancel()
	q := quota{name: b.name, state: stateUnknown, at: now}
	raw, err := command(ctx, "gh", "api", "/copilot_internal/user")
	if err != nil {
		q.why = "gh api /copilot_internal/user: " + why(ctx, err)
		return q
	}
	var reply struct {
		Plan  string `json:"copilot_plan"`
		Reset string `json:"quota_reset_date"`
		Snaps struct {
			Premium *struct {
				Remaining *float64 `json:"remaining"`
				Percent   *float64 `json:"percent_remaining"`
				Unlimited bool     `json:"unlimited"`
			} `json:"premium_interactions"`
		} `json:"quota_snapshots"`
	}
	if decode(raw, &reply) != nil || reply.Snaps.Premium == nil || reply.Snaps.Premium.Remaining == nil {
		q.why = "gh api /copilot_internal/user gave no quota_snapshots.premium_interactions.remaining"
		return q
	}
	day, err := time.ParseInLocation(time.DateOnly, reply.Reset[:min(len(reply.Reset), 10)], time.Local)
	if err == nil {
		q.window = monthWindow(day)
	}
	if p := reply.Snaps.Premium; p.Unlimited || *p.Remaining > 0 {
		q.state, q.why = stateUsable, fmt.Sprintf("%s plan, %.0f premium requests left", reply.Plan, *p.Remaining)
		if !p.Unlimited && p.Percent != nil && err == nil {
			q.used, q.resets = 1-*p.Percent/100, day.Format(time.DateOnly)
		}
		return q
	}
	if err != nil {
		q.why = b.name + " has no premium requests left and gave no quota_reset_date"
		return q
	}
	q.state, q.until, q.why = stateBenched, day.Format(time.DateOnly), reply.Plan+" plan: no premium requests left until "+day.Format(time.DateOnly)
	return q
}

// claudeQuota reads Claude Code's seven-day window, the one the statusline
// shows, from the newest log a headless claude wrote (headless: a review's
// under review/, the sweep's under sweep/): its last rate_limit_event has
// unifiedWindows.seven_day.utilization and resetsAt. Claude Code keeps no
// usage file and nothing is called, so the share is as of that log, and at
// is its time. A spent window benches claude until the day after it resets.
func claudeQuota(_ context.Context, b bot, now time.Time) quota {
	q := quota{name: b.name, state: stateUnknown, at: now}
	var newest string
	var at time.Time
	for _, sub := range []string{"review", "sweep"} {
		dir := filepath.Join(stateDir(), sub)
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if info, err := e.Info(); err == nil && strings.HasSuffix(e.Name(), ".log") && info.ModTime().After(at) {
				newest, at = filepath.Join(dir, e.Name()), info.ModTime()
			}
		}
	}
	if newest == "" {
		q.why = "no headless claude log under " + stateDir() + " yet: the next Claude review or sweep writes one"
		return q
	}
	data, _ := os.ReadFile(newest)
	type window struct {
		Used  *float64 `json:"utilization"`
		Reset int64    `json:"resetsAt"`
	}
	var week window
	for line := range strings.SplitSeq(string(data), "\n") {
		var event struct {
			Type string `json:"type"`
			Info struct {
				Windows struct {
					Week *window `json:"seven_day"`
				} `json:"unifiedWindows"`
			} `json:"rate_limit_info"`
		}
		// a window without its share or reset is unknown, not usable at 0%
		if json.Unmarshal([]byte(line), &event) == nil && event.Type == "rate_limit_event" {
			if w := event.Info.Windows.Week; w != nil && w.Used != nil && w.Reset > 0 {
				week = *w
			}
		}
	}
	if week.Used == nil {
		q.why = newest + " holds no rate_limit_event with a seven_day window's utilization and resetsAt"
		return q
	}
	used := *week.Used
	reset := time.Unix(week.Reset, 0)
	q.at, q.used, q.resets, q.window = at, used, reset.Local().Format(time.RFC3339), int64(7*24*time.Hour/time.Second)
	if used < 1 {
		q.state, q.why = stateUsable, fmt.Sprintf("%.0f%% of the week's quota used, as of %s", used*100, filepath.Base(newest))
		return q
	}
	day := resetDay(reset)
	q.state, q.until, q.why = stateBenched, day, "the week's quota is spent until "+reset.Format(time.RFC3339)
	return q
}

// curl runs curl with headers on stdin, so a secret among them is never in
// an argument, an error or a log.
func curl(ctx context.Context, headers string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "curl", append([]string{"-sS", "--fail", "-H", "@-"}, args...)...) //nolint:gosec // curl and its flags are fixed here; args come from sdlc
	cmd.WaitDelay = time.Second
	cmd.Stdin = strings.NewReader(headers + "\n")
	return cmd.Output()
}

// cubicMCP is cubic's MCP server; cubicOrg is dk's organization there, as
// its list_organizations names it.
const (
	cubicMCP = "https://www.cubic.dev/api/mcp"
	cubicOrg = "dkoosis"
)

// cubicQuota reads cubic's subscription through its MCP server with dk's
// personal key, from keyring at call time: reviewUsage at or over its limit
// benches cubic until it resets, and an unpaid plan until it is paid. The same key can call tools that spend
// money, so only initialize and get_subscription are ever sent.
func cubicQuota(ctx context.Context, b bot, now time.Time) quota {
	ctx, cancel := context.WithTimeout(ctx, sourceWait)
	defer cancel()
	q := quota{name: b.name, state: stateUnknown, at: now}
	key, err := command(ctx, "keyring", "get", "--raw", "sdlc", b.name)
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit) && exit.ExitCode() == 3:
		q.why = "no key: keyring set sdlc " + b.name
		return q
	case errors.As(err, &exit) && exit.ExitCode() == 4:
		q.why = "the keychain is locked: unlock it for keyring get sdlc " + b.name
		return q
	case err != nil:
		q.why = "keyring get sdlc " + b.name + ": " + why(ctx, err)
		return q
	case key == "":
		q.why = "the key is empty: keyring set sdlc " + b.name
		return q
	}
	headers := "Authorization: Bearer " + key + "\nContent-Type: application/json\nAccept: application/json, text/event-stream"
	call := func(body string) (head, reply string, err error) {
		out, err := curl(ctx, headers, "-i", "--data", body, cubicMCP)
		if err != nil {
			w := why(ctx, err)
			if strings.Contains(w, "401") {
				w = "the key is dead: make a new one at cubic.dev, Settings, API, CLI & MCP, and keyring set sdlc " + b.name
			} else {
				w = "curl " + cubicMCP + ": " + w
			}
			return "", "", errors.New(w)
		}
		head, reply, _ = strings.Cut(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n\n")
		// a streamed reply is server-sent events: its JSON is the last data line
		for line := range strings.Lines(reply) {
			if d, ok := strings.CutPrefix(line, "data: "); ok {
				reply = d
			}
		}
		return head, reply, nil
	}
	head, reply, err := call(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"sdlc","version":"1"}}}`)
	if err != nil {
		q.why = err.Error()
		return q
	}
	var headersSb265 strings.Builder
	for line := range strings.Lines(head) {
		if k, v, _ := strings.Cut(line, ":"); strings.EqualFold(k, "Mcp-Session-Id") {
			headersSb265.WriteString("\nMcp-Session-Id: " + strings.TrimSpace(v))
		}
	}
	headers += headersSb265.String()
	// every request after initialize names the version the server agreed to
	var init struct {
		Result struct {
			ProtocolVersion string `json:"protocolVersion"`
		} `json:"result"`
	}
	if decode(reply, &init) == nil && init.Result.ProtocolVersion != "" {
		headers += "\nMCP-Protocol-Version: " + init.Result.ProtocolVersion
	}
	if _, _, err := call(`{"jsonrpc":"2.0","method":"notifications/initialized"}`); err != nil {
		q.why = err.Error()
		return q
	}
	_, reply, err = call(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_subscription","arguments":{"organization":"` + cubicOrg + `"}}}`)
	if err != nil {
		q.why = err.Error()
		return q
	}
	var sub struct {
		Result struct {
			Sub struct {
				Plan   string `json:"plan"`
				Status string `json:"status"`
				Usage  *struct {
					Used   float64 `json:"used"`
					Limit  float64 `json:"limit"`
					Resets string  `json:"resetsAt"`
				} `json:"reviewUsage"`
				Flex struct {
					Failed bool `json:"hasFailedPayment"`
				} `json:"flexCapacity"`
			} `json:"structuredContent"`
		} `json:"result"`
	}
	s := &sub.Result.Sub
	if decode(reply, &sub) != nil || s.Usage == nil || s.Status == "" {
		q.why = cubicMCP + " get_subscription gave no status or reviewUsage"
		return q
	}
	// an unpaid plan is benched a day at a time: each check benches it again
	// until it is paid
	if s.Status != "active" || s.Flex.Failed {
		q.state, q.until, q.unpaid = stateBenched, now.AddDate(0, 0, 1).Format(time.DateOnly), true
		q.why = fmt.Sprintf("the %s plan is unpaid, status %s, failed payment %t: pay it on %s's billing page, %s", s.Plan, s.Status, s.Flex.Failed, b.name, b.page)
		return q
	}
	reset, err := time.Parse(time.RFC3339, s.Usage.Resets)
	if err == nil && s.Usage.Limit > 0 {
		q.used, q.resets, q.window = s.Usage.Used/s.Usage.Limit, reset.Local().Format(time.RFC3339), monthWindow(reset.Local())
	}
	if s.Usage.Used < s.Usage.Limit {
		q.state, q.why = stateUsable, fmt.Sprintf("%s plan, %.0f of %.0f review lines used", s.Plan, s.Usage.Used, s.Usage.Limit)
		return q
	}
	if err != nil {
		q.why = b.name + " has used its review lines and gave no reviewUsage.resetsAt"
		return q
	}
	day := resetDay(reset)
	q.state, q.until, q.why = stateBenched, day, fmt.Sprintf("%s plan: %.0f of %.0f review lines used until %s", s.Plan, s.Usage.Used, s.Usage.Limit, reset.Local().Format(time.RFC3339))
	return q
}

// readQuotas is quotaFile's lines, as checkQuotas last wrote them. No file,
// none.
func readQuotas() []quota {
	var qs []quota
	for _, f := range readLines(quotaFile()) {
		if len(f) < 5 {
			continue
		}
		q := quota{name: f[0], state: f[1], until: f[2], why: f[3]}
		q.at, _ = time.Parse(time.RFC3339, f[4])
		if len(f) >= 7 {
			q.used, _ = strconv.ParseFloat(f[5], 64)
			q.resets = f[6]
		}
		if len(f) >= 9 {
			q.window, _ = strconv.ParseInt(f[8], 10, 64)
		}
		qs = append(qs, q)
	}
	return qs
}

// monthWindow is the length in seconds of the month that ends at reset.
func monthWindow(reset time.Time) int64 {
	return int64(reset.Sub(monthBefore(reset)) / time.Second)
}

// monthBefore is t a month earlier, on the same day or, when that month is
// shorter, its last: March 31 gives February 28, not AddDate's March 3.
func monthBefore(t time.Time) time.Time {
	from := t.AddDate(0, -1, 0)
	if from.Month() == t.Month() {
		from = from.AddDate(0, 0, -from.Day())
	}
	return from
}

// resetTime is a quota line's resets: an RFC 3339 time, or a day's local
// midnight.
func resetTime(s string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	return time.ParseInLocation(time.DateOnly, s, time.Local)
}

// paces is, for each recorded bot whose quota runs by the month, its pace
// as of its last check: the share of quota used against the share of its
// month gone then, the month running to the day it resets. A bot on pace to
// run out before it resets names the day it would; with all false, only
// those bots are given. A check from before the last reset has no pace.
// A bot whose window is shorter than a month, or unknown, has none, as
// claude's week: a month's pace would read the week
// nearly gone (sdlc-u5x). The floor is 27 days, so February less the hour
// a DST change takes still counts. An unknown line has no pace: its share
// is the last read's, not as of its read time.
func paces(now time.Time, all bool) []string {
	var lines []string
	rows := readQuotas()
	for i := range rows {
		q := &rows[i]
		to, err := resetTime(q.resets)
		if err != nil || !now.Before(to) || q.state == stateUnknown || q.window < 27*24*60*60 {
			continue
		}
		from := monthBefore(to)
		gone := float64(q.at.Sub(from)) / float64(to.Sub(from))
		line := fmt.Sprintf("%s: %.0f%% of quota used, %.0f%% of the month gone", q.name, q.used*100, gone*100)
		out := from.Add(time.Duration(float64(q.at.Sub(from)) / q.used))
		fast := q.used > 0 && q.used < 1 && out.Before(to)
		if fast {
			line += "; out by about the " + ordinal(out.Day())
		}
		if fast || all {
			lines = append(lines, line)
		}
	}
	return lines
}

// headroom is the bots whose last check (quotaFile) found them usable and
// under pace: nothing used, or the share of quota used below the share of
// the window gone at the check, with the window's reset still ahead.
// Nothing used counts as under pace because a window may start at its
// first use: idle, its reset is always a window away. A check with no
// window, or unknown or benched, gives none: prepaid quota is spent, not
// saved, but only where the vendor shows it is there (sdlc-7uxt).
func headroom(now time.Time) map[string]bool {
	out := map[string]bool{}
	rows := readQuotas()
	for i := range rows {
		q := &rows[i]
		to, err := resetTime(q.resets)
		if err != nil || q.state != stateUsable || q.window <= 0 || !now.Before(to) {
			continue
		}
		from := to.Add(-time.Duration(q.window) * time.Second)
		if gone := float64(q.at.Sub(from)) / float64(to.Sub(from)); q.used == 0 || q.used < gone {
			out[q.name] = true
		}
	}
	return out
}

// ordinal is n as "1st", "2nd", "3rd" or "11th".
func ordinal(n int) string {
	suffix := "th"
	if n%100 < 11 || n%100 > 13 {
		switch n % 10 {
		case 1:
			suffix = "st"
		case 2:
			suffix = "nd"
		case 3:
			suffix = "rd"
		}
	}
	return strconv.Itoa(n) + suffix
}

// resetDay is the last day a bot that resets at reset is out: the day it
// resets on is still out, unless it resets at its start.
func resetDay(reset time.Time) string {
	return reset.Local().Add(24*time.Hour - time.Nanosecond).Format(time.DateOnly)
}
