package main

import (
	"strings"
	"testing"
)

// Land merges only a PR whose checks all passed, whose findings are all
// answered and whose level permits; what it cannot read goes to dk (R14).
func TestLandRefusal(t *testing.T) {
	var (
		green = []check{{Name: "check", Status: "COMPLETED", Conclusion: "SUCCESS"}, {Context: "CodeRabbit", State: "SUCCESS"}}
		code  = []file{{Path: "cmd/sdloop/land.go"}}
		say   = func(kind, login, at string) remark {
			r := remark{Body: "text", URL: "https://pr/" + at, CreatedAt: at}
			r.Author.Type, r.Author.Login = kind, login
			return r
		}
		inline = func(resolved bool, logins ...string) findings {
			th := thread{Resolved: resolved, Path: "cmd/x.go"}
			for _, l := range logins {
				th.Comments.Nodes = append(th.Comments.Nodes, say("", l, ""))
			}
			var f findings
			f.Threads.Nodes = []thread{th}
			return f
		}
		talk = func(comments, reviews []remark) findings {
			var f findings
			f.Comments.Nodes, f.Reviews.Nodes = comments, reviews
			return f
		}
	)
	tests := []struct {
		name  string
		pr    pr
		f     findings
		want  string
		forDK bool
	}{
		{"green and quiet: merge", pr{Checks: green, Files: code}, findings{}, "", false},
		{"no checks yet", pr{Files: code}, findings{}, "no check has run", false},
		{"a check failed", pr{Checks: append([]check{{Name: "lint", Status: "COMPLETED", Conclusion: "FAILURE"}}, green...), Files: code}, findings{}, "check lint failed", false},
		{"a check is running", pr{Checks: append([]check{{Name: "lint", Status: "IN_PROGRESS"}}, green...), Files: code}, findings{}, "check lint is still running", false},
		{"a check it cannot read: dk", pr{Checks: append([]check{{Name: "cubic", Status: "COMPLETED", Conclusion: "STALE"}}, green...), Files: code}, findings{}, "cannot read check cubic (STALE)", true},
		{"changes requested", pr{Checks: green, Files: code, ReviewDecision: "CHANGES_REQUESTED"}, findings{}, "a reviewer asked for changes", false},
		{"a finding with no reply", pr{Checks: green, Files: code}, inline(false, "cubic-dev-ai"), "the finding on cmd/x.go by cubic-dev-ai has no reply", false},
		{"a finding replied to: merge", pr{Checks: green, Files: code}, inline(false, "cubic-dev-ai", "dkoosis"), "", false},
		{"a finding resolved: merge", pr{Checks: green, Files: code}, inline(true, "cubic-dev-ai"), "", false},
		{"a bot comment no one answered: dk", pr{Checks: green, Files: code}, talk([]remark{say("User", "dkoosis", "1"), say("Bot", "codex", "2")}, nil), "cannot tell whether codex left a finding, and no one answered it: https://pr/2", true},
		{"a bot review no one answered: dk", pr{Checks: green, Files: code}, talk(nil, []remark{say("Bot", "copilot", "2")}), "cannot tell whether copilot left a finding", true},
		{"a bot comment answered: merge", pr{Checks: green, Files: code}, talk([]remark{say("Bot", "codex", "2"), say("User", "dkoosis", "3")}, nil), "", false},
		{"a bot review with no summary: merge", pr{Checks: green, Files: code}, talk(nil, []remark{{}}), "", false},
		{"the level: dk merges", pr{Checks: green, Files: []file{{Path: "SPEC.md"}}}, findings{}, "dk reviews and merges", false},
	}
	for _, tt := range tests {
		got, forDK := refusal(tt.pr, tt.f)
		if (got == "") != (tt.want == "") || !strings.Contains(got, tt.want) || forDK != tt.forDK {
			t.Errorf("%s: got %q (for dk: %v), want %q (for dk: %v)", tt.name, got, forDK, tt.want, tt.forDK)
		}
	}
}
