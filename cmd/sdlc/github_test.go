package main

import (
	"context"
	"strings"
	"testing"
)

// Without gh, the open PRs give way to a note; the banner still prints.
func TestOpenPRsWithoutGH(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	prs, note := openPRs(context.Background())
	if prs != nil || note != "GitHub unavailable: not installed" {
		t.Errorf("got %v, %q", prs, note)
	}
}

// The first open PR's step comes ahead of any bead. A PR touching the spec,
// the gate or what steers agents waits for dk; one whose score calls for a
// bot is asked of it, then waits for it; any other green PR merges.
func TestPRNext(t *testing.T) {
	var (
		green   = []check{{Status: "COMPLETED", Conclusion: "SUCCESS"}, {State: "SUCCESS"}}
		failing = []check{{Status: "COMPLETED", Conclusion: "FAILURE"}, {State: "SUCCESS"}}
		running = []check{{Status: "IN_PROGRESS"}, {State: "SUCCESS"}}
		risky   = []file{{Path: "cmd/sdlc/next.go", Additions: 60}}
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
		{"CI running", []pr{{Number: 9, Checks: running}}, nil, "wait for CI on #9", "build"},
		{"no checks yet", []pr{{Number: 9}}, nil, "wait for CI on #9", "build"},
		{"green: merge, no reviewer asked", []pr{{Number: 9, Checks: green, Files: []file{{Path: "cmd/sdlc/next.go"}}}}, nil, "merge #9: bin/sdlc merge 9", "ship"},
		{"steers agents: dk", []pr{{Number: 9, Checks: green, Files: []file{{Path: "README.md"}, {Path: "AGENTS.md"}}}}, nil, "dk reviews and merges #9", "test"},
		{"the gate: dk", []pr{{Number: 9, Checks: green, Files: []file{{Path: ".github/workflows/check.yml"}}}}, nil, "dk reviews and merges #9", "test"},
		{"a file named like one: merge", []pr{{Number: 9, Checks: green, Files: []file{{Path: "cmd/cc/main.go"}, {Path: "docs/.claude/x"}}}}, nil, "merge #9", "ship"},
		{"first PR decides", []pr{{Number: 9, Checks: green}, {Number: 8, Checks: failing}}, nil, "merge #9", "ship"},
		{"medium score: ask cubic", []pr{{Number: 9, Checks: green, Score: 4, Files: risky}}, nil, `ask cubic to review #9: gh pr comment 9 --body "@cubic-dev-ai review this PR"`, "test"},
		{"cubic benched: ask codex", []pr{{Number: 9, Checks: green, Score: 4, Files: risky}}, map[string]bool{"cubic": true}, `ask codex to review #9: gh pr comment 9 --body "@codex review"`, "test"},
		{"asked: wait", []pr{{Number: 9, Checks: green, Score: 4, Files: risky, Comments: []say{by("dkoosis", cubic.ask)}}}, nil, "wait for cubic's review on #9", "test"},
		{"reviewed: merge", []pr{{Number: 9, Checks: green, Score: 4, Files: risky, Reviews: []say{by(cubic.login, "")}}}, nil, "merge #9", "ship"},
		{"high score: dk", []pr{{Number: 9, Checks: green, Score: 7, Files: risky}}, nil, "dk reviews and merges #9", "test"},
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
