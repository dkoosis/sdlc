package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

// Without gh, the open and the merged PRs give way to a note; the banner
// still prints, and says it could not check for a bead left open.
func TestPRsWithoutGH(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if prs, note := openPRs(context.Background()); prs != nil || note != "GitHub unavailable: not installed" {
		t.Errorf("open: got %v, %q", prs, note)
	}
	if prs, note := mergedPRs(context.Background()); prs != nil || !strings.HasSuffix(note, ": not installed") {
		t.Errorf("merged: got %v, %q", prs, note)
	}
}

// A merged PRs' read that runs out names its own wait, not sourceWait.
func TestMergedReadNamesItsWait(t *testing.T) {
	shorten(t, &mergedWait, time.Millisecond)
	ctx, cancel := mergedRead(context.Background())
	defer cancel()
	<-ctx.Done()
	if got := why(ctx, ctx.Err()); got != "no answer in 1ms" {
		t.Errorf("got %q", got)
	}
}

// The first open PR's step comes ahead of any bead. A PR dk reviews waits
// for dk; one whose score calls for a bot is asked of it, then waits for
// it; any other green PR merges. Who reviews what is TestReviewer's.
func TestPRNext(t *testing.T) {
	rotating(t)
	var (
		green   = []check{{Status: "COMPLETED", Conclusion: "SUCCESS"}, {State: "SUCCESS"}}
		failing = []check{{Status: "COMPLETED", Conclusion: "FAILURE"}, {State: "SUCCESS"}}
		running = []check{{Status: "IN_PROGRESS"}, {State: "SUCCESS"}}
		risky   = []file{{Path: "cmd/sdlc/next.go", Additions: 60}}
		rerun   = func(first, last string) []check {
			return []check{{Name: "lint", Status: "COMPLETED", Conclusion: first, StartedAt: "2026-10-04T04:36:48Z"}, {Name: "lint", Status: "COMPLETED", Conclusion: last, StartedAt: "2026-10-04T04:36:59Z"}}
		}
	)
	tests := []struct {
		name    string
		prs     []pr
		benched map[string]bool
		want    string
		serves  string
	}{
		{"no PR", nil, nil, "", ""},
		{"CI failing", []pr{{Number: 9, Checks: failing}}, nil, "fix CI on #9", "build"},
		{"changes requested", []pr{{Number: 9, Checks: green, ReviewDecision: "CHANGES_REQUESTED"}}, nil, "answer the review on #9", "test"},
		{"a cancelled run, replaced by one that passed: green", []pr{{Number: 9, Checks: rerun("CANCELLED", "SUCCESS")}}, nil, "merge #9", "ship"},
		{"a passing run, replaced by one that failed", []pr{{Number: 9, Checks: rerun("SUCCESS", "FAILURE")}}, nil, "fix CI on #9", "build"},
		{"CI running: sdlc watch, not gh pr checks --watch", []pr{{Number: 9, Checks: running}}, nil, "wait for CI on #9; sdlc watch wakes the session when it ends", "build"},
		{"no checks yet", []pr{{Number: 9}}, nil, "wait for CI on #9", "build"},
		{"no check yet but the rating", []pr{{Number: 9, Checks: []check{{Context: ratingStatus, State: "SUCCESS"}}}}, nil, "wait for CI on #9", "build"},
		{"green: merge, no reviewer asked", []pr{{Number: 9, Checks: green, Files: []file{{Path: "cmd/sdlc/next.go"}}}}, nil, "merge #9: sdlc merge 9", "ship"},
		{"the gate: dk", []pr{{Number: 9, Checks: green, Files: []file{{Path: ".github/workflows/check.yml"}}}}, nil, "dk reviews and merges #9", "test"},
		{"the module map: dk", []pr{{Number: 9, Checks: green, Files: []file{{Path: "docs/module-map.yaml"}}}}, nil, "dk reviews and merges #9", "test"},
		{"another doc: merge", []pr{{Number: 9, Checks: green, Files: []file{{Path: "docs/ROADMAP.md"}}}}, nil, "merge #9", "ship"},
		{"first PR decides", []pr{{Number: 9, Checks: green}, {Number: 8, Checks: failing}}, nil, "merge #9", "ship"},
		{"high score: ask its turn's bot", []pr{{Number: 9, Checks: green, Rules: "R16 in SPEC.md", Score: at(0.5), Files: risky}}, nil, `ask cubic to review #9: gh pr comment 9 --body "@cubic-dev-ai review this PR"`, "test"},
		{"asked: wait", []pr{{Number: 9, Checks: green, Rules: "R16 in SPEC.md", Score: at(0.5), Files: risky, Comments: []say{by("dkoosis", cubic.ask)}}}, nil, "wait for cubic's review on #9", "test"},
		{"reviewed: merge", []pr{{Number: 9, Checks: green, Score: at(0.3), Files: risky, Reviews: []say{by(cubic.login, "")}}}, nil, "merge #9", "ship"},
		{"conflicts with main, only the rating: rebase", []pr{{Number: 9, Branch: "feat", Mergeable: "CONFLICTING", Checks: []check{{Context: ratingStatus, State: "SUCCESS"}}}}, nil, "rebase feat onto main and push #9", "build"},
		{"conflicts with main, CI failing: rebase first", []pr{{Number: 9, Branch: "feat", Mergeable: "CONFLICTING", Checks: failing}}, nil, "rebase feat onto main and push", "build"},
		{"mergeability unknown, only the rating: run again, not 'CI is running'", []pr{{Number: 9, Mergeable: "UNKNOWN", Checks: []check{{Context: ratingStatus, State: "SUCCESS"}}}}, nil, "run sdlc again for #9", "build"},
		{"mergeability unknown, CI failing: fix CI", []pr{{Number: 9, Mergeable: "UNKNOWN", Checks: failing}}, nil, "fix CI on #9", "build"},
		{"a title with a scope: retitle", []pr{{Number: 9, Title: "feat(wrap): x", Checks: green}}, nil, "retitle #9", "test"},
		{"a draft, green: mark it ready, not merge", []pr{{Number: 9, Draft: true, Checks: green}}, nil, "finish #9 and mark it ready: gh pr ready 9", "build"},
	}
	for _, tt := range tests {
		for i := range tt.prs {
			if tt.prs[i].Title == "" {
				tt.prs[i].Title = "feat: x"
			}
		}
		got, ok := prNext(tt.prs, tt.benched)
		if ok != (tt.want != "") || !strings.HasPrefix(got.do, tt.want) || got.stage != tt.serves || ok && got.why == "" {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// A PR that waits for dk says why: the file on the dk list it changes, or
// the score that rated it high, never a category to interpret; and which
// bot has reviewed it, or why none did.
func TestPRNextNamesWhyDK(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	green := []check{{Name: "check", Status: "COMPLETED", Conclusion: "SUCCESS"}}
	code := []file{{Path: "cmd/x.go", Additions: 40}}
	reviewed := []say{by(cubic.login, "")}
	for _, tt := range []struct {
		name    string
		p       pr
		benched map[string]bool
		want    string
	}{
		{"a dk file, no code", pr{Number: 9, Title: "feat: x", Checks: green, Files: []file{{Path: ".github/workflows/check.yml"}}}, nil, "rated high: it changes .github/workflows/check.yml, which only dk reviews; no bot reviews it, as it changes no code"},
		{"a high score, cubic has reviewed", pr{Number: 9, Title: "feat: x", Checks: green, Files: code, Reviews: reviewed, Rating: "high: snipe scores it 0.80 and it changes 40 lines of code"}, nil, "rated high: snipe scores it 0.80 and it changes 40 lines of code; cubic has reviewed it"},
	} {
		if got, _ := prNext([]pr{tt.p}, tt.benched); got.why != tt.want {
			t.Errorf("%s: why %q, want %q", tt.name, got.why, tt.want)
		}
	}
	// Every bot benched: a PR that gets a bot gets the Claude review
	// instead, and its step is sdlc review --pr, which posts it.
	all := map[string]bool{"cubic": true, "codex": true, "copilot": true}
	p := pr{Number: 9, Title: "feat: x", Checks: green, Files: code, Rating: "high: snipe scores it 0.80 and it changes 40 lines of code"}
	if got, _ := prNext([]pr{p}, all); !strings.HasPrefix(got.do, "post the Claude review on #9") || !strings.Contains(got.why, "no bot is free") {
		t.Errorf("high, every bot benched: got %q", got)
	}
	p.Rating, p.Files = "low: snipe scores it 0.10 and it changes 0 lines of code", []file{{Path: "cmd/x_test.go", Deletions: 5}}
	if got, _ := prNext([]pr{p}, all); !strings.HasPrefix(got.do, "post the Claude review on #9") {
		t.Errorf("deletes test lines, every bot benched: got %q", got)
	}
	p.Rating, p.Files = "medium: snipe scores it 0.30 and it changes 40 lines of code", code
	if got, _ := prNext([]pr{p}, all); !strings.HasPrefix(got.do, "post the Claude review on #9") {
		t.Errorf("medium, every bot benched: got %q", got)
	}
}
