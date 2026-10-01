package main

import (
	"strings"
	"testing"
	"time"
)

// Merge merges only a PR whose CI is green, whose findings are all answered
// and which dk does not review (R14).
func TestMergeRefusal(t *testing.T) {
	var (
		green  = []check{{Status: "COMPLETED", Conclusion: "SUCCESS"}}
		code   = []file{{Path: "cmd/sdlc/merge.go"}}
		inline = func(resolved bool, logins ...string) []thread {
			th := thread{Resolved: resolved, Path: "cmd/x.go"}
			th.Comments.Nodes = make([]struct {
				Author struct {
					Login string `json:"login"`
				} `json:"author"`
			}, len(logins))
			for i, l := range logins {
				th.Comments.Nodes[i].Author.Login = l
			}
			return []thread{th}
		}
	)
	now := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	ask := say{Body: "@cubic-dev-ai review this PR", At: now}
	tests := []struct {
		name    string
		pr      pr
		threads []thread
		want    string
		budget  bool // a reviewer has budget left
	}{
		{name: "code, a reviewer has budget, none asked", pr: pr{Number: 9, Checks: green, Files: code}, want: "bin/sdlc review 9 asks cubic", budget: true},
		{name: "asked, no answer", pr: pr{Checks: green, Files: code, Comments: []say{ask}}, want: "cubic was asked to review it and has not answered", budget: true},
		{name: "a version bump, a reviewer has budget: merge", pr: pr{Checks: green, Files: []file{{Path: ".claude-plugin/plugin.json"}}}, budget: true},
		{"green and quiet: merge", pr{Checks: green, Files: code}, nil, "", false},
		{"CI failing", pr{Number: 9, Checks: []check{{Status: "COMPLETED", Conclusion: "FAILURE"}}, Files: code}, nil, "CI is failing: gh pr checks 9", false},
		{"changes requested", pr{Checks: green, Files: code, ReviewDecision: "CHANGES_REQUESTED"}, nil, "a reviewer asked for changes", false},
		{"dk reviews it", pr{Checks: green, Files: []file{{Path: "SPEC.md"}}}, nil, "dk reviews and merges", false},
		{"a hook: dk reviews it", pr{Checks: green, Files: []file{{Path: "hooks/hooks.json"}}}, nil, "dk reviews and merges", false},
		{"bin/sdlc: dk reviews it", pr{Checks: green, Files: []file{{Path: "bin/sdlc"}}}, nil, "dk reviews and merges", false},
		{"a version bump: merge", pr{Checks: green, Files: []file{{Path: ".claude-plugin/plugin.json"}}}, nil, "", false},
		{"a finding with no reply", pr{Checks: green, Files: code}, inline(false, "cubic-dev-ai"), "the finding on cmd/x.go by cubic-dev-ai has no reply", false},
		{"a finding replied to: merge", pr{Checks: green, Files: code}, inline(false, "cubic-dev-ai", "dkoosis"), "", false},
		{"a finding resolved: merge", pr{Checks: green, Files: code}, inline(true, "cubic-dev-ai"), "", false},
	}
	for _, tt := range tests {
		got := refusal(tt.pr, tt.threads, map[string]bool{"cubic": !tt.budget, "codex": !tt.budget}, now)
		if (got == "") != (tt.want == "") || !strings.Contains(got, tt.want) {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// Merge closes the beads ship named in the PR's body, and only those.
func TestCloses(t *testing.T) {
	body := prBody("what changed", []bead{{ID: "sdlc-a.1"}, {ID: "sdlc-a.2"}})
	if got := closes(body); strings.Join(got, " ") != "sdlc-a.1 sdlc-a.2" {
		t.Errorf("closes(ship's body) = %q", got)
	}
	if got := closes("no beads here; Closes: x mid-line"); got != nil {
		t.Errorf("closes(no Closes line) = %q", got)
	}
}
