package main

import (
	"strings"
	"testing"
)

// Merge merges only a PR whose CI is green, whose findings are all answered
// and which dk does not review (R14).
func TestMergeRefusal(t *testing.T) {
	var (
		green  = []check{{Status: "COMPLETED", Conclusion: "SUCCESS"}}
		code   = []file{{Path: "cmd/sdloop/merge.go"}}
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
		{"CI running", pr{Checks: []check{{Status: "IN_PROGRESS"}}, Files: code}, nil, "CI is running"},
		{"changes requested", pr{Checks: green, Files: code, ReviewDecision: "CHANGES_REQUESTED"}, nil, "a reviewer asked for changes"},
		{"dk reviews it", pr{Checks: green, Files: []file{{Path: "SPEC.md"}}}, nil, "dk reviews and merges"},
		{"a finding with no reply", pr{Checks: green, Files: code}, inline(false, "cubic-dev-ai"), "the finding on cmd/x.go by cubic-dev-ai has no reply"},
		{"a finding replied to: merge", pr{Checks: green, Files: code}, inline(false, "cubic-dev-ai", "dkoosis"), ""},
		{"a finding resolved: merge", pr{Checks: green, Files: code}, inline(true, "cubic-dev-ai"), ""},
	}
	for _, tt := range tests {
		got := refusal(tt.pr, tt.threads)
		if (got == "") != (tt.want == "") || !strings.Contains(got, tt.want) {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}
