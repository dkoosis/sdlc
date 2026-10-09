package main

import (
	"io"
	"strings"
	"testing"
)

// A sweep merges what merge allows, asks the bot the routing table names
// once, waits on CI or an asked bot, and leaves the rest for dk, a PR dk
// reviews above all. Who reviews what is TestReviewer's.
func TestSweepStep(t *testing.T) {
	var (
		green = []check{{Status: "COMPLETED", Conclusion: "SUCCESS"}}
		code  = []file{{Path: "cmd/sdlc/next.go", Additions: 60}}
	)
	tests := []struct {
		name, want, bot string
		pr              pr
	}{
		{"green, no review due: merge", "merge", "", pr{Checks: green, Files: code}},
		{"CI running: wait", "wait", "", pr{Files: code}},
		{"CI failing: dk", "dk", "", pr{Checks: []check{{Conclusion: "FAILURE"}}, Files: code}},
		{"a bot is due: ask it", "ask", "cubic", pr{Checks: green, Score: at(0.3), Files: code}},
		{"asked: wait for it", "wait", "cubic", pr{Checks: green, Score: at(0.3), Files: code, Comments: []say{by("dkoosis", cubic.ask)}}},
		{"dk reviews it: never merged", "dk", "", pr{Checks: green, Files: []file{{Path: "SPEC.md"}}}},
		{"changes requested, a bot due: fix, not ask", "fix", "", pr{Checks: green, Score: at(0.3), Files: code, ReviewDecision: "CHANGES_REQUESTED"}},
		{"a finding with no reply: fix", "fix", "", pr{Checks: green, Files: code}},
		{"dk reviews it, changes requested: never fixed", "dk", "", pr{Checks: green, Files: []file{{Path: "SPEC.md"}}, ReviewDecision: "CHANGES_REQUESTED"}},
		{"CI failing, a finding with no reply: dk", "dk", "", pr{Checks: []check{{Conclusion: "FAILURE"}}, Files: code}},
		{"green, behind main: update", "update", "", pr{Checks: green, Files: code, Behind: 1}},
	}
	finding := []thread{{Path: "cmd/x.go"}}
	finding[0].Comments.Nodes = make([]struct {
		Author struct {
			Login string `json:"login"`
		} `json:"author"`
	}, 1)
	for _, tt := range tests {
		do, b, why := sweepStep(tt.pr, finding[:strings.Count(tt.name, "finding")], nil)
		if do != tt.want || b.name != tt.bot || do != "merge" && why == "" {
			t.Errorf("%s: got %s %q %q", tt.name, do, b.name, why)
		}
	}
}

// A sweep skips a bead it tried or one in a PR; the order is TestNext's.
func TestToBuild(t *testing.T) {
	started, ready := bead{ID: "e.1", Status: "in_progress"}, bead{ID: "e.2", Status: "open"}
	s := state{open: []bead{started, ready}, ready: []bead{ready}}
	if got, _ := s.toBuild(map[string]bool{"e.1": true}); got.ID != "e.2" {
		t.Errorf("got %q, want e.2", got.ID)
	}
}

// A result with no cost gives the time alone, not $0.00.
func TestNarrateUnknownCost(t *testing.T) {
	if got := narrate(strings.NewReader(`{"type":"result","duration_ms":61000,"total_cost_usd":null}`), io.Discard); got != " (1m1s)" {
		t.Errorf("got %q", got)
	}
}

// The builder is told the bead, and to take it through make check to a PR.
func TestBuildPrompt(t *testing.T) {
	for _, want := range []string{"bd show e.7", "--claim", "make check passes", "bin/sdlc ship --closes e.7", "Do not merge"} {
		if !strings.Contains(buildPrompt(bead{ID: "e.7"}), want) {
			t.Errorf("the prompt lacks %q", want)
		}
	}
}
