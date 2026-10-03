package main

import (
	"strings"
	"testing"
)

// Merge merges only a PR whose CI is green, whose findings are all answered,
// which dk does not review (R14) and which the bot its score calls for has
// reviewed.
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
	tests := []struct {
		name    string
		pr      pr
		threads []thread
		want    string
	}{
		{"green and quiet: merge", pr{Checks: green, Files: code}, nil, ""},
		{"CI failing", pr{Number: 9, Checks: []check{{Status: "COMPLETED", Conclusion: "FAILURE"}}, Files: code}, nil, "CI is failing: gh pr checks 9"},
		{"changes requested", pr{Checks: green, Files: code, ReviewDecision: "CHANGES_REQUESTED"}, nil, "a reviewer asked for changes"},
		{"dk reviews it", pr{Checks: green, Files: []file{{Path: "SPEC.md"}}}, nil, "dk reviews and merges"},
		{"a hook: dk reviews it", pr{Checks: green, Files: []file{{Path: "hooks/hooks.json"}}}, nil, "dk reviews and merges"},
		{"bin/sdlc: dk reviews it", pr{Checks: green, Files: []file{{Path: "bin/sdlc"}}}, nil, "dk reviews and merges"},
		{"a version bump: merge", pr{Checks: green, Files: []file{{Path: ".claude-plugin/plugin.json"}}}, nil, ""},
		{"medium score, no review", pr{Number: 9, Checks: green, Score: at(0.3), Files: []file{{Path: "cmd/x.go", Additions: 60}}}, nil, "snipe scores it 0.30 and it changes 60 lines of code: ask cubic to review #9"},
		{"medium score, reviewed: merge", pr{Checks: green, Score: at(0.3), Files: []file{{Path: "cmd/x.go", Additions: 60}}, Reviews: []say{by("cubic-dev-ai", "")}}, nil, ""},
		{"high score: dk reviews it", pr{Checks: green, Score: at(0.35), Files: []file{{Path: "cmd/x.go", Additions: 60}}}, nil, "dk reviews and merges"},
		{"a finding with no reply", pr{Checks: green, Files: code}, inline(false, "cubic-dev-ai"), "the finding on cmd/x.go by cubic-dev-ai has no reply"},
		{"a finding replied to: merge", pr{Checks: green, Files: code}, inline(false, "cubic-dev-ai", "dkoosis"), ""},
		{"a finding resolved: merge", pr{Checks: green, Files: code}, inline(true, "cubic-dev-ai"), ""},
	}
	for _, tt := range tests {
		got := refusal(tt.pr, tt.threads, nil)
		if (got == "") != (tt.want == "") || !strings.Contains(got, tt.want) {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// Merge closes the beads ship named in the PR's body, and only those.
func TestCloses(t *testing.T) {
	body, _ := prBody("what changed", []bead{{ID: "sdlc-a.1"}, {ID: "sdlc-a.2"}})
	if got := closes(body); strings.Join(got, " ") != "sdlc-a.1 sdlc-a.2" {
		t.Errorf("closes(ship's body) = %q", got)
	}
	if got := closes("no beads here; Closes: x mid-line"); got != nil {
		t.Errorf("closes(no Closes line) = %q", got)
	}
}
