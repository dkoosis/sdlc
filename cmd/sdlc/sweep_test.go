package main

import "testing"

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
