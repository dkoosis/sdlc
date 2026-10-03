package main

import (
	"strings"
	"testing"
)

// A sweep merges what merge allows, asks the bot the routing table names
// once, waits on CI or an asked bot, and leaves the rest for dk, a PR dk
// reviews above all.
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
		{"reviewed: merge", "merge", "", pr{Checks: green, Score: at(0.3), Files: code, Reviews: []say{by(cubic.login, "")}}},
		{"dk reviews it: never merged", "dk", "", pr{Checks: green, Files: []file{{Path: "SPEC.md"}}}},
		{"high score: dk", "dk", "", pr{Checks: green, Score: at(0.5), Files: code}},
		{"changes requested: dk", "dk", "", pr{Checks: green, Files: code, ReviewDecision: "CHANGES_REQUESTED"}},
	}
	for _, tt := range tests {
		do, b, why := sweepStep(tt.pr, nil, nil)
		if do != tt.want || b.name != tt.bot || do != "merge" && why == "" {
			t.Errorf("%s: got %s %q %q", tt.name, do, b.name, why)
		}
	}
}

// A sweep builds what the banner would: a started bead first, then a ready
// one; never one that waits on dk or one it skips (tried, or in a PR).
func TestToBuild(t *testing.T) {
	var (
		started = bead{ID: "e.1", Status: "in_progress"}
		ready   = bead{ID: "e.2", Status: "open"}
		dk      = bead{ID: "e.3", Status: "open", Labels: []string{"needs-dk"}}
	)
	tests := []struct {
		name string
		s    state
		skip map[string]bool
		want string
	}{
		{"started first", state{open: []bead{started, ready}, ready: []bead{ready}}, nil, "e.1"},
		{"started skipped: the ready one", state{open: []bead{started, ready}, ready: []bead{ready}}, map[string]bool{"e.1": true}, "e.2"},
		{"waits on dk: none", state{open: []bead{dk}, ready: []bead{dk}}, nil, ""},
	}
	for _, tt := range tests {
		if got, _ := tt.s.toBuild(tt.skip); got.ID != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got.ID, tt.want)
		}
	}
}

// The builder is told the bead, and to take it through make check to a PR.
func TestBuildPrompt(t *testing.T) {
	got := buildPrompt(bead{ID: "e.7", Title: "x"})
	for _, want := range []string{"bd show e.7", "--claim", "make check passes", "bin/sdlc ship --closes e.7", "Do not merge"} {
		if !strings.Contains(got, want) {
			t.Errorf("the prompt lacks %q", want)
		}
	}
}
