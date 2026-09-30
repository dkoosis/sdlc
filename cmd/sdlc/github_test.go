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

// The first open PR's step comes ahead of any bead, and nothing asks a
// reviewer while routing is on hold.
func TestPRNext(t *testing.T) {
	var (
		green   = []check{{Status: "COMPLETED", Conclusion: "SUCCESS"}, {State: "SUCCESS"}}
		failing = []check{{Status: "COMPLETED", Conclusion: "FAILURE"}, {State: "SUCCESS"}}
		running = []check{{Status: "IN_PROGRESS"}, {State: "SUCCESS"}}
	)
	tests := []struct {
		name   string
		prs    []pr
		want   string
		serves string
	}{
		{"no PR", nil, "", ""},
		{"CI failing", []pr{{Number: 9, Checks: failing}}, "fix CI on #9", "build"},
		{"changes requested", []pr{{Number: 9, Checks: green, ReviewDecision: "CHANGES_REQUESTED"}}, "answer the review on #9", "test"},
		{"CI running", []pr{{Number: 9, Checks: running}}, "wait for CI on #9", "build"},
		{"no checks yet", []pr{{Number: 9}}, "wait for CI on #9", "build"},
		{"green: merge, no reviewer asked", []pr{{Number: 9, Checks: green}}, "merge #9: gh pr merge 9", "ship"},
		{"first PR decides", []pr{{Number: 9, Checks: green}, {Number: 8, Checks: failing}}, "merge #9", "ship"},
	}
	for _, tt := range tests {
		got, ok := prNext(tt.prs)
		if ok != (tt.want != "") || !strings.HasPrefix(got.do, tt.want) || got.stage != tt.serves || ok && got.why == "" {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}
