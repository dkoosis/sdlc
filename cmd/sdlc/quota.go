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

// candidatesFile is the outside-model reviewers dk wants to try on easy
// tasks, a line "name<TAB>harness<TAB>model<TAB>state<TAB>why" each, state
// usable, missing or unknown. checkQuotas writes it beside quotaFile, in
// parallel with the vendor reads. It is display only: glance draws it, and
// nothing routes, benches or gives a turn to a candidate (REVIEWERS.md).
func candidatesFile() string {
	return filepath.Join(stateDir(), "candidates.tsv")
}

// candidate is a reviewer to try: the label dk reads, the harness that runs
// it and the model as that harness's probe lists it.
type candidate struct{ name, harness, model string }

// candidateProbes is each harness's probe: the command that lists its models.
var candidateProbes = map[string][]string{"pi": {"pi", "--list-models"}, agy.name: {agy.name, "models"}}

var candidateList = []candidate{
	{"qwen3.8-max", "pi", "alibaba-plan/qwen3.8-max"},
	{"qwen3.7-max", "pi", "alibaba-plan/qwen3.7-max"},
	{"glm-5.3", "pi", "alibaba-plan/glm-5.3"},
	{"deepseek-v4-pro", "pi", "alibaba-plan/deepseek-v4-pro"},
	{"deepseek-direct", "pi", "deepseek/deepseek-v4-pro"},
	{"kimi-k3", "pi", "alibaba-cloud/kimi-k3"},
	{"argon", agy.name, agyModel},
}

// candidateLines probes each harness once, at once, and gives a line a
// candidate: usable when the harness is installed and lists the model,
// missing, naming what was absent, and unknown, with why, when the probe
// fails any other way. pi lists "provider model ..." a line, so its model
// is provider/model; agy's is the first column.
func candidateLines(ctx context.Context) [][]string {
	type probed struct {
		models map[string]bool
		err    error
		why    string // read while its own wait still runs
	}
	got := map[string]*probed{}
	var wg sync.WaitGroup
	for h, argv := range candidateProbes {
		ctx, cancel := context.WithTimeout(ctx, sourceWait)
		defer cancel()
		p := &probed{models: map[string]bool{}}
		got[h] = p
		wg.Go(func() {
			var out string
			if out, p.err = command(ctx, argv[0], argv[1:]...); p.err != nil {
				p.why = why(ctx, p.err)
				return
			}
			for line := range strings.SplitSeq(out, "\n") {
				if f := strings.Fields(line); len(f) > 0 {
					if h == "pi" && len(f) > 1 {
						p.models[f[0]+"/"+f[1]] = true
					} else {
						p.models[f[0]] = true
					}
				}
			}
		})
	}
	wg.Wait()
	var lines [][]string
	for _, c := range candidateList {
		probe := strings.Join(candidateProbes[c.harness], " ")
		p, state, note := got[c.harness], "usable", "listed by "+probe
		switch {
		case errors.Is(p.err, exec.ErrNotFound):
			state, note = "missing", c.harness+" is not installed"
		case p.err != nil:
			state, note = "unknown", probe+": "+p.why
		case !p.models[c.model]:
			state, note = "missing", c.model+" is not in "+probe
		}
		note = strings.NewReplacer("\t", " ", "\n", " ").Replace(note)
		lines = append(lines, []string{c.name, c.harness, c.model, state, note})
	}
	return lines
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
	for i, b := range all {
		wg.Go(func() { qs[i] = b.read(ctx, b, now) })
	}
	var cands [][]string
	wg.Go(func() { cands = candidateLines(ctx) })
	wg.Wait()
	_ = writeLines(candidatesFile(), cands)
	last := map[string]quota{}
	for _, q := range readQuotas() {
		last[q.name] = q
	}
	var lines [][]string
	for _, q := range qs {
		if p, ok := last[q.name]; ok && q.state == "unknown" && q.resets == "" && p.resets != "" {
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
		if q.state == "usable" {
			// the vendor says the bot has quota, so a quota bench ends now,
			// not at the end of its reset day; a silence bench stays. A free
			// bot is usable at every check, which says nothing of its quota
			// and would say its bench at each
			b, _ := named(q.name)
			if !b.free {
				liftBench(q.name)
			}
			if !b.free || !benched(now)[q.name] {
				forget(q.name) // a bench, as for silence, is said once all the same
			}
		}
		if q.state == "benched" && q.until > now.Local().Format(benchStamp) {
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
	q := quota{name: b.name, state: "unknown", at: now}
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
		q.state, q.why = "usable", fmt.Sprintf("%s plan, %.0f premium requests left", reply.Plan, *p.Remaining)
		if !p.Unlimited && p.Percent != nil && err == nil {
			q.used, q.resets = 1-*p.Percent/100, day.Format(time.DateOnly)
		}
		return q
	}
	if err != nil {
		q.why = b.name + " has no premium requests left and gave no quota_reset_date"
		return q
	}
	q.state, q.until, q.why = "benched", day.Format(time.DateOnly), reply.Plan+" plan: no premium requests left until "+day.Format(time.DateOnly)
	return q
}

// codexUsage is the codex CLI's own usage call (undocumented).
const codexUsage = "https://chatgpt.com/backend-api/wham/usage"

// codexQuota reads codex's usage with the token in ~/.codex/auth.json,
// sent to curl on stdin so it is never in an argument, an error or a log:
// rate_limit.limit_reached benches codex until its spent window resets;
// under the limit, the window furthest ahead of its pace gives the share
// used and the reset. A window's reset_at, or reset_after_seconds from the read
// time when reset_at is absent, gives its reset. A null code_review_rate_limit, as on Plus, says nothing either
// way.
func codexQuota(ctx context.Context, b bot, now time.Time) quota {
	ctx, cancel := context.WithTimeout(ctx, sourceWait)
	defer cancel()
	q := quota{name: b.name, state: "unknown", at: now}
	var auth struct {
		Tokens struct {
			Access  string `json:"access_token"`
			Account string `json:"account_id"`
		} `json:"tokens"`
	}
	if readJSON(filepath.Join(os.Getenv("HOME"), ".codex", "auth.json"), &auth) != nil || auth.Tokens.Access == "" {
		q.why = "~/.codex/auth.json holds no tokens.access_token"
		return q
	}
	out, err := curl(ctx, "Authorization: Bearer "+auth.Tokens.Access+"\nChatGPT-Account-Id: "+auth.Tokens.Account, codexUsage)
	if err != nil {
		q.why = "curl " + codexUsage + ": " + why(ctx, err)
		return q
	}
	type window = codexWindow
	var reply struct {
		Plan  string `json:"plan_type"`
		Limit struct {
			Reached   *bool   `json:"limit_reached"`
			Primary   *window `json:"primary_window"`
			Secondary *window `json:"secondary_window"`
		} `json:"rate_limit"`
	}
	if decode(string(out), &reply) != nil || reply.Limit.Reached == nil {
		q.why = codexUsage + " gave no rate_limit.limit_reached"
		return q
	}
	if !*reply.Limit.Reached {
		q.state, q.why = "usable", reply.Plan+" plan, under its limit"
		// the share used is that of the window furthest ahead of its pace,
		// the one to run out first, with when it resets, so headroom never
		// reads an idle 5 hours over a spent week (sdlc-7uxt)
		ahead := 0.0
		for _, w := range []*window{reply.Limit.Primary, reply.Limit.Secondary} {
			at := w.resetAt(now)
			if at.IsZero() || w.Used == nil { // no share given is not none used
				continue
			}
			by := *w.Used / 100 // a window of no length has no share gone to set against it
			if w.Window > 0 {
				by -= 1 - float64(at.Sub(now))/float64(time.Duration(w.Window)*time.Second)
			}
			if q.resets == "" || by > ahead {
				ahead, q.used, q.resets, q.window = by, *w.Used/100, at.Local().Format(time.RFC3339), w.Window
			}
		}
		return q
	}
	// the latest reset among the spent windows, or among all when none says so
	var reset time.Time
	for _, spent := range []bool{true, false} {
		for _, w := range []*window{reply.Limit.Primary, reply.Limit.Secondary} {
			if at := w.resetAt(now); w != nil && (w.Used != nil && *w.Used >= 100 || !spent) && at.After(reset) {
				reset, q.window = at, w.Window
			}
		}
		if !reset.IsZero() {
			break
		}
	}
	if reset.IsZero() {
		q.why = b.name + " has reached its limit and gave no window's reset_at or reset_after_seconds"
		return q
	}
	day := resetDay(reset)
	q.state, q.until, q.why = "benched", day, reply.Plan+" plan: limit reached until "+reset.Format(time.RFC3339)
	return q
}

// codexWindow is one of codex's rate-limit windows. The server may leave
// reset_at out; the codex CLI then counts reset_after_seconds from the read.
// limit_window_seconds is its length; 0 when absent. used_percent is nil
// when absent, so a share not given is never read as none used.
type codexWindow struct {
	Used       *float64 `json:"used_percent"`
	Reset      int64    `json:"reset_at"`
	ResetAfter int64    `json:"reset_after_seconds"`
	Window     int64    `json:"limit_window_seconds"`
}

// resetAt is when w resets: reset_at, else reset_after_seconds from now,
// else zero. A nil window has no reset.
func (w *codexWindow) resetAt(now time.Time) time.Time {
	switch {
	case w == nil:
		return time.Time{}
	case w.Reset > 0:
		return time.Unix(w.Reset, 0)
	case w.ResetAfter > 0:
		return now.Add(time.Duration(w.ResetAfter) * time.Second)
	}
	return time.Time{}
}

// claudeQuota reads Claude Code's seven-day window, the one the statusline
// shows, from the newest log a headless claude wrote (headless: a review's
// under review/, the sweep's under sweep/): its last rate_limit_event has
// unifiedWindows.seven_day.utilization and resetsAt. Claude Code keeps no
// usage file and nothing is called, so the share is as of that log, and at
// is its time. A spent window benches claude until the day after it resets.
func claudeQuota(_ context.Context, b bot, now time.Time) quota {
	q := quota{name: b.name, state: "unknown", at: now}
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
		q.state, q.why = "usable", fmt.Sprintf("%.0f%% of the week's quota used, as of %s", used*100, filepath.Base(newest))
		return q
	}
	day := resetDay(reset)
	q.state, q.until, q.why = "benched", day, "the week's quota is spent until "+reset.Format(time.RFC3339)
	return q
}

// curl runs curl with headers on stdin, so a secret among them is never in
// an argument, an error or a log.
func curl(ctx context.Context, headers string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "curl", append([]string{"-sS", "--fail", "-H", "@-"}, args...)...)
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
	q := quota{name: b.name, state: "unknown", at: now}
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
		if w := ""; err != nil {
			if w = why(ctx, err); strings.Contains(w, "401") {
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
	for line := range strings.Lines(head) {
		if k, v, _ := strings.Cut(line, ":"); strings.EqualFold(k, "Mcp-Session-Id") {
			headers += "\nMcp-Session-Id: " + strings.TrimSpace(v)
		}
	}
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
		q.state, q.until, q.unpaid = "benched", now.AddDate(0, 0, 1).Format(time.DateOnly), true
		q.why = fmt.Sprintf("the %s plan is unpaid, status %s, failed payment %t: pay it on %s's billing page, %s", s.Plan, s.Status, s.Flex.Failed, b.name, b.page)
		return q
	}
	reset, err := time.Parse(time.RFC3339, s.Usage.Resets)
	if err == nil && s.Usage.Limit > 0 {
		q.used, q.resets, q.window = s.Usage.Used/s.Usage.Limit, reset.Local().Format(time.RFC3339), monthWindow(reset.Local())
	}
	if s.Usage.Used < s.Usage.Limit {
		q.state, q.why = "usable", fmt.Sprintf("%s plan, %.0f of %.0f review lines used", s.Plan, s.Usage.Used, s.Usage.Limit)
		return q
	}
	if err != nil {
		q.why = b.name + " has used its review lines and gave no reviewUsage.resetsAt"
		return q
	}
	day := resetDay(reset)
	q.state, q.until, q.why = "benched", day, fmt.Sprintf("%s plan: %.0f of %.0f review lines used until %s", s.Plan, s.Usage.Used, s.Usage.Limit, reset.Local().Format(time.RFC3339))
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
// codex's 5 hours and claude's week: a month's pace would read the week
// nearly gone (sdlc-u5x). The floor is 27 days, so February less the hour
// a DST change takes still counts. An unknown line has no pace: its share
// is the last read's, not as of its read time.
func paces(now time.Time, all bool) []string {
	var lines []string
	for _, q := range readQuotas() {
		to, err := resetTime(q.resets)
		if err != nil || !now.Before(to) || q.state == "unknown" || q.window < 27*24*60*60 {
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
// Nothing used counts as under pace because codex's window starts at its
// first use: idle, its reset is always a window away. A check with no
// window, or unknown or benched, gives none: prepaid quota is spent, not
// saved, but only where the vendor shows it is there (sdlc-7uxt).
func headroom(now time.Time) map[string]bool {
	out := map[string]bool{}
	for _, q := range readQuotas() {
		to, err := resetTime(q.resets)
		if err != nil || q.state != "usable" || q.window <= 0 || !now.Before(to) {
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
