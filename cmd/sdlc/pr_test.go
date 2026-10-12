package main

import (
	"context"
	"strings"
	"testing"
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

// The first open PR's step comes ahead of any bead. A PR dk reviews waits
// for dk; one whose score calls for a bot is asked of it, then waits for
// it; any other green PR merges. Who reviews what is TestReviewer's.
func TestPRNext(t *testing.T) {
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
		{"CI running", []pr{{Number: 9, Checks: running}}, nil, "wait for CI on #9", "build"},
		{"no checks yet", []pr{{Number: 9}}, nil, "wait for CI on #9", "build"},
		{"no check yet but the rating", []pr{{Number: 9, Checks: []check{{Context: ratingStatus, State: "SUCCESS"}}}}, nil, "wait for CI on #9", "build"},
		{"green: merge, no reviewer asked", []pr{{Number: 9, Checks: green, Files: []file{{Path: "cmd/sdlc/next.go"}}}}, nil, "merge #9: sdlc merge 9", "ship"},
		{"the gate: dk", []pr{{Number: 9, Checks: green, Files: []file{{Path: ".github/workflows/check.yml"}}}}, nil, "dk reviews and merges #9", "test"},
		{"the module map: dk", []pr{{Number: 9, Checks: green, Files: []file{{Path: "docs/module-map.yaml"}}}}, nil, "dk reviews and merges #9", "test"},
		{"another doc: merge", []pr{{Number: 9, Checks: green, Files: []file{{Path: "docs/ROADMAP.md"}}}}, nil, "merge #9", "ship"},
		{"first PR decides", []pr{{Number: 9, Checks: green}, {Number: 8, Checks: failing}}, nil, "merge #9", "ship"},
		{"medium score: ask cubic", []pr{{Number: 9, Checks: green, Score: at(0.3), Files: risky}}, nil, `ask cubic to review #9: gh pr comment 9 --body "@cubic-dev-ai review this PR"`, "test"},
		{"asked: wait", []pr{{Number: 9, Checks: green, Score: at(0.3), Files: risky, Comments: []say{by("dkoosis", cubic.ask)}}}, nil, "wait for cubic's review on #9", "test"},
		{"reviewed: merge", []pr{{Number: 9, Checks: green, Score: at(0.3), Files: risky, Reviews: []say{by(cubic.login, "")}}}, nil, "merge #9", "ship"},
		{"a title with a scope: retitle", []pr{{Number: 9, Title: "feat(wrap): x", Checks: green}}, nil, "retitle #9", "test"},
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

// A bead that a merged PR closes but bd still holds open is closed first,
// with the PR named: dk merges his PRs on GitHub, where nothing closes the
// bead. A bead closed already, or a PR with no Closes line, adds no step.
func TestMergedNext(t *testing.T) {
	merged := []pr{
		{Number: 47, Title: "build: ceilings", Body: "What.\n\nCloses: e.1\n"},
		{Number: 46, Title: "feat: one shape", Body: "What.\n\nCloses: e.2\nCloses: e.3\n"},
		{Number: 45, Title: "feat: no bead", Body: "Closes: none mentioned mid-line"},
		{Number: 44, Title: `fix: "it's" $(rm -rf x)`, Body: "Closes: e.4\n"},
	}
	tests := []struct {
		name string
		open []bead
		want string
	}{
		{"merged, still open", []bead{{ID: "e.3", Status: "in_progress"}}, `close e.3: bd close e.3 --reason 'Merged as PR 46: feat: one shape'`},
		{"merged and closed", []bead{{ID: "e.9"}}, ""},
		{"a title with quotes and $(…) stays one word", []bead{{ID: "e.4"}}, `--reason 'Merged as PR 44: fix: "it'\''s" $(rm -rf x)'`},
		{"nothing open", nil, ""},
	}
	for _, tt := range tests {
		got, ok := mergedNext(merged, tt.open)
		if ok != (tt.want != "") || !strings.Contains(got.do, tt.want) || ok && (got.stage != "ship" || got.why == "") {
			t.Errorf("%s: got %+v, %v; want %q", tt.name, got, ok, tt.want)
		}
	}
}

// A PR that waits for dk says why: the file on the dk list it changes, or
// the score that rated it high, never a category to interpret.
func TestPRNextNamesWhyDK(t *testing.T) {
	green := []check{{Name: "check", Status: "COMPLETED", Conclusion: "SUCCESS"}}
	for _, tt := range []struct {
		name string
		p    pr
		want string
	}{
		{"a dk file", pr{Number: 9, Title: "feat: x", Checks: green, Files: []file{{Path: ".github/workflows/check.yml"}}}, "rated high: it changes .github/workflows/check.yml, which only dk reviews"},
		{"a high score", pr{Number: 9, Title: "feat: x", Checks: green, Rating: "high: snipe scores it 0.80 and it changes 40 lines of code"}, "rated high: snipe scores it 0.80 and it changes 40 lines of code"},
	} {
		if got, _ := prNext([]pr{tt.p}, nil); got.why != tt.want {
			t.Errorf("%s: why %q, want %q", tt.name, got.why, tt.want)
		}
	}
}
