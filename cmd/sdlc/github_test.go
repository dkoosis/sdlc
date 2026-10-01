package main

import (
	"context"
	"strings"
	"testing"
	"time"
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
// the gate or what steers agents waits for dk; any other green PR merges.
func TestPRNext(t *testing.T) {
	var (
		green   = []check{{Status: "COMPLETED", Conclusion: "SUCCESS"}, {State: "SUCCESS"}}
		failing = []check{{Status: "COMPLETED", Conclusion: "FAILURE"}, {State: "SUCCESS"}}
		running = []check{{Status: "IN_PROGRESS"}, {State: "SUCCESS"}}
		now     = time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	)
	ask := say{Body: "@cubic-dev-ai review this PR", At: now}
	tests := []struct {
		name   string
		prs    []pr
		want   string
		serves string
		budget bool // a reviewer has budget left
	}{
		{name: "code, a reviewer has budget: ask", prs: []pr{{Number: 9, Checks: green, Files: []file{{Path: "cmd/sdlc/next.go"}}}}, want: "ask cubic to review #9: bin/sdlc review 9", serves: "test", budget: true},
		{name: "asked, no answer: wait", prs: []pr{{Number: 9, Checks: green, Files: []file{{Path: "cmd/sdlc/next.go"}}, Comments: []say{ask}}}, want: "wait for cubic's review of #9", serves: "test", budget: true},
		{"no PR", nil, "", "", false},
		{"CI failing", []pr{{Number: 9, Checks: failing}}, "fix CI on #9", "build", false},
		{"changes requested", []pr{{Number: 9, Checks: green, ReviewDecision: "CHANGES_REQUESTED"}}, "answer the review on #9", "test", false},
		{"CI running", []pr{{Number: 9, Checks: running}}, "wait for CI on #9", "build", false},
		{"no checks yet", []pr{{Number: 9}}, "wait for CI on #9", "build", false},
		{"green, every reviewer benched: merge", []pr{{Number: 9, Checks: green, Files: []file{{Path: "cmd/sdlc/next.go"}}}}, "merge #9: bin/sdlc merge 9", "ship", false},
		{"steers agents: dk", []pr{{Number: 9, Checks: green, Files: []file{{Path: "README.md"}, {Path: "AGENTS.md"}}}}, "dk reviews and merges #9", "test", false},
		{"the gate: dk", []pr{{Number: 9, Checks: green, Files: []file{{Path: ".github/workflows/check.yml"}}}}, "dk reviews and merges #9", "test", false},
		{"a file named like one: merge", []pr{{Number: 9, Checks: green, Files: []file{{Path: "cmd/cc/main.go"}, {Path: "docs/.claude/x"}}}}, "merge #9", "ship", false},
		{"first PR decides", []pr{{Number: 9, Checks: green}, {Number: 8, Checks: failing}}, "merge #9", "ship", false},
		{"a title with a scope: retitle", []pr{{Number: 9, Title: "feat(wrap): x", Checks: green}}, "retitle #9", "test", false},
	}
	for _, tt := range tests {
		for i := range tt.prs {
			if tt.prs[i].Title == "" {
				tt.prs[i].Title = "feat: x"
			}
		}
		off := map[string]bool{"cubic": !tt.budget, "codex": !tt.budget}
		got, ok := prNext(tt.prs, off, now)
		if ok != (tt.want != "") || !strings.HasPrefix(got.do, tt.want) || got.stage != tt.serves || ok && got.why == "" {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}
