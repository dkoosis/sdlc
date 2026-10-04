package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Merge merges only a PR whose CI is green, whose findings are all answered,
// which dk does not review (R14) and which the bot its score calls for has
// reviewed. Who reviews what is TestReviewer's; here one row per outcome.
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
		{"medium score, no review", pr{Number: 9, Checks: green, Score: at(0.3), Files: []file{{Path: "cmd/x.go", Additions: 60}}}, nil, "snipe scores it 0.30 and it changes 60 lines of code: ask cubic to review #9"},
		{"medium score, reviewed: merge", pr{Checks: green, Score: at(0.3), Files: []file{{Path: "cmd/x.go", Additions: 60}}, Reviews: []say{by("cubic-dev-ai", "")}}, nil, ""},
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

// When git cannot fast-forward main after the PR merged on GitHub, land still
// closes each bead the PR names and says main is not fast-forwarded.
func TestLandClosesWhenMainBlocked(t *testing.T) {
	dir := t.TempDir()
	script := `case $(basename $0) in git) [ "$1" = branch ] && echo main || exit 1;; esac`
	for _, name := range []string{"gh", "bd", "git"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	msg, err := land(context.Background(), pr{Number: 7, Title: "x", Body: "Closes: a.1\nCloses: a.2\n"})
	if err == nil || !strings.Contains(err.Error(), "main is not fast-forwarded") || !strings.Contains(msg, "closed a.1\nclosed a.2\n") {
		t.Errorf("got %q, %v", msg, err)
	}
}

// Merge closes only the beads on a Closes line (TestPRBody: those ship named).
func TestCloses(t *testing.T) {
	if got := closes("no beads here; Closes: x mid-line"); got != nil {
		t.Errorf("closes(no Closes line) = %q", got)
	}
}
