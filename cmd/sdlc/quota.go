package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// quota is what a vendor says of a bot's plan and usage, as last read:
// usable, benched until a day and why, or unknown and why. Unknown never
// benches: a limit notice on the PR still does (benchNotices).
type quota struct {
	name, state, until, why string
	at                      time.Time
}

// quotaFile is the record of each vendor read, a line
// "name<TAB>state<TAB>until<TAB>why<TAB>read at" each, beside benchFile.
// The banner reads benchFile, never a vendor.
func quotaFile() string {
	return filepath.Join(filepath.Dir(benchFile()), "quota.tsv")
}

// checkQuotas reads codex's and Copilot's plan and usage from each vendor
// at once, before the sweep or merge asks either, records what each said,
// and benches a bot out of quota until its reset day.
func checkQuotas(ctx context.Context, now time.Time) []quota {
	qs := make([]quota, 2)
	var wg sync.WaitGroup
	wg.Go(func() { qs[0] = codexQuota(ctx, now) })
	wg.Go(func() { qs[1] = copilotQuota(ctx, now) })
	wg.Wait()
	var lines []string
	for _, q := range qs {
		q.why = strings.NewReplacer("\t", " ", "\n", " ").Replace(q.why)
		lines = append(lines, strings.Join([]string{q.name, q.state, q.until, q.why, q.at.Format(time.RFC3339)}, "\t"))
		if q.state == "benched" && q.until > now.Format(time.DateOnly) {
			writeBench(bench{name: q.name, until: q.until, why: q.why})
		}
	}
	if os.MkdirAll(filepath.Dir(quotaFile()), 0o755) == nil {
		_ = os.WriteFile(quotaFile(), []byte(strings.Join(lines, "\n")+"\n"), 0o644)
	}
	return qs
}

// copilotQuota reads gh api /copilot_internal/user (undocumented): no
// premium requests remaining benches Copilot until quota_reset_date.
func copilotQuota(ctx context.Context, now time.Time) quota {
	ctx, cancel := context.WithTimeout(ctx, sourceWait)
	defer cancel()
	q := quota{name: copilot.name, state: "unknown", at: now}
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
				Unlimited bool     `json:"unlimited"`
			} `json:"premium_interactions"`
		} `json:"quota_snapshots"`
	}
	if decode(raw, &reply) != nil || reply.Snaps.Premium == nil || reply.Snaps.Premium.Remaining == nil {
		q.why = "gh api /copilot_internal/user gave no quota_snapshots.premium_interactions.remaining"
		return q
	}
	if p := reply.Snaps.Premium; p.Unlimited || *p.Remaining > 0 {
		q.state, q.why = "usable", fmt.Sprintf("%s plan, %.0f premium requests left", reply.Plan, *p.Remaining)
		return q
	}
	day, err := time.Parse(time.DateOnly, reply.Reset[:min(len(reply.Reset), 10)])
	if err != nil {
		q.why = "Copilot has no premium requests left and gave no quota_reset_date"
		return q
	}
	q.state, q.until, q.why = "benched", day.Format(time.DateOnly), reply.Plan+" plan: no premium requests left until "+day.Format(time.DateOnly)
	return q
}

// codexUsage is the codex CLI's own usage call (undocumented).
const codexUsage = "https://chatgpt.com/backend-api/wham/usage"

// codexQuota reads codex's usage with the token in ~/.codex/auth.json,
// sent to curl on stdin so it is never in an argument, an error or a log:
// rate_limit.limit_reached benches codex until its spent window resets. A
// null code_review_rate_limit, as on Plus, says nothing either way.
func codexQuota(ctx context.Context, now time.Time) quota {
	ctx, cancel := context.WithTimeout(ctx, sourceWait)
	defer cancel()
	q := quota{name: codex.name, state: "unknown", at: now}
	var auth struct {
		Tokens struct {
			Access  string `json:"access_token"`
			Account string `json:"account_id"`
		} `json:"tokens"`
	}
	data, err := os.ReadFile(filepath.Join(os.Getenv("HOME"), ".codex", "auth.json"))
	if err != nil || decode(string(data), &auth) != nil || auth.Tokens.Access == "" {
		q.why = "~/.codex/auth.json holds no tokens.access_token"
		return q
	}
	cmd := exec.CommandContext(ctx, "curl", "-sS", "--fail", "-H", "@-", codexUsage)
	cmd.WaitDelay = time.Second
	cmd.Stdin = strings.NewReader("Authorization: Bearer " + auth.Tokens.Access + "\nChatGPT-Account-Id: " + auth.Tokens.Account + "\n")
	out, err := cmd.Output()
	if err != nil {
		q.why = "curl " + codexUsage + ": " + why(ctx, err)
		return q
	}
	type window struct {
		Used  float64 `json:"used_percent"`
		Reset int64   `json:"reset_at"`
	}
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
		return q
	}
	// the latest reset among the spent windows, or among all when none says so
	var reset int64
	for _, spent := range []bool{true, false} {
		for _, w := range []*window{reply.Limit.Primary, reply.Limit.Secondary} {
			if w != nil && (w.Used >= 100 || !spent) {
				reset = max(reset, w.Reset)
			}
		}
		if reset > 0 {
			break
		}
	}
	if reset == 0 {
		q.why = "codex has reached its limit and gave no window's reset_at"
		return q
	}
	// the day it resets on is still out, unless it resets at its start
	day := time.Unix(reset, 0).Add(24*time.Hour - time.Nanosecond).Format(time.DateOnly)
	q.state, q.until, q.why = "benched", day, reply.Plan+" plan: limit reached until "+time.Unix(reset, 0).Format(time.RFC3339)
	return q
}
