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
		{"deletes test lines, no review", pr{Number: 9, Checks: green, Files: []file{{Path: "cmd/x_test.go", Deletions: 5}}}, nil, "it deletes test lines: ask codex to review #9"},
		{"deletes test lines, reviewed: merge", pr{Checks: green, Files: []file{{Path: "cmd/x_test.go", Deletions: 5}}, Reviews: []say{by(codex.login, "")}}, nil, ""},
		{"rated high on the PR, whatever its score: dk", pr{Checks: green, Score: at(0.1), Files: code, Rating: "high: snipe scores it 0.40 and it changes 3 lines of code"}, nil, "dk reviews and merges"},
		{"rated none on the PR, whatever its score: merge", pr{Checks: green, Score: at(0.9), Files: []file{{Path: "cmd/x.go", Additions: 60}}, Rating: "none: snipe scores it 0.10 and it changes 3 lines of code"}, nil, ""},
		{"rated medium on the PR: its reason is the PR's", pr{Number: 9, Checks: green, Files: code, Rating: "medium: snipe scores it 0.27 and it changes 78 lines of code"}, nil, "snipe scores it 0.27 and it changes 78 lines of code: ask cubic to review #9"},
		{"a finding with no reply", pr{Checks: green, Files: code}, inline(false, "cubic-dev-ai"), "the finding on cmd/x.go by cubic-dev-ai has no reply"},
		{"a finding replied to: merge", pr{Checks: green, Files: code}, inline(false, "cubic-dev-ai", "dkoosis"), ""},
		{"a finding resolved: merge", pr{Checks: green, Files: code}, inline(true, "cubic-dev-ai"), ""},
		{"behind main", pr{Number: 9, Checks: green, Files: code, Behind: 2}, nil, "it is 2 commits behind main, so its CI did not run on main as it is: gh pr update-branch 9"},
	}
	for _, tt := range tests {
		got := refusal(tt.pr, tt.threads, nil)
		if (got == "") != (tt.want == "") || !strings.Contains(got, tt.want) {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// After the PR merged on GitHub, a step that fails does not stop the others:
// land closes the beads when git cannot move main, and moves main when bd
// cannot close a bead, and its error names what is not done.
func TestLandKeepsGoing(t *testing.T) {
	dir := t.TempDir()
	script := `[ "$(basename $0)" = "$FAILS" ] || exit 0; [ "$1" = branch ] && echo main || exit 1`
	for _, name := range []string{"gh", "bd", "git"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	for fails, want := range map[string][2]string{
		"git": {"closed a.1\nclosed a.2\n", "main is not fast-forwarded"},
		"bd":  {"main is fast-forwarded", "a.2 is not closed"},
	} {
		t.Setenv("FAILS", fails)
		msg, err := land(context.Background(), pr{Number: 7, Title: "x", Body: "Closes: a.1\nCloses: a.2\n"})
		if err == nil || !strings.Contains(err.Error(), want[1]) || !strings.Contains(msg, want[0]) {
			t.Errorf("%s fails: got %q, %v", fails, msg, err)
		}
	}
}

// Merge closes only the beads on a Closes line (TestPRBody: those ship named).
func TestCloses(t *testing.T) {
	if got := closes("no beads here; Closes: x mid-line"); got != nil {
		t.Errorf("closes(no Closes line) = %q", got)
	}
}

// Merging in the plugin's own repo refreshes the installed plugin; in any
// other repo it does nothing.
func TestRefreshPlugin(t *testing.T) {
	dir, repo, log := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "log")
	for name, body := range map[string]string{
		"git":    "echo " + repo,
		"claude": `echo "$@" >> ` + log,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	manifest := filepath.Join(repo, ".claude-plugin", "plugin.json")
	if err := os.MkdirAll(filepath.Dir(manifest), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, []byte(`{"name": "other"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if msg := refreshPlugin(context.Background()); msg != "" {
		t.Errorf("in another plugin's repo: %q", msg)
	}
	if err := os.WriteFile(manifest, []byte(`{"name": "sdlc"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if msg := refreshPlugin(context.Background()); !strings.Contains(msg, "refreshed") {
		t.Errorf("in the plugin repo: %q", msg)
	}
	got, _ := os.ReadFile(log)
	if want := "plugin marketplace update sdlc\nplugin update sdlc@sdlc\n"; string(got) != want {
		t.Errorf("claude ran %q, want %q", got, want)
	}
}

// The banner, merge and the sweep read one order of what a PR waits on:
// with CI running and changes requested, all three name the review.
func TestOnePRCascade(t *testing.T) {
	p := pr{Number: 9, Title: "feat: x", Checks: []check{{Status: "IN_PROGRESS"}}, Files: []file{{Path: "cmd/x.go"}}, ReviewDecision: "CHANGES_REQUESTED"}
	next, _ := prNext([]pr{p}, nil)
	do, _, _ := sweepStep(p, nil, nil)
	if got := refusal(p, nil, nil); !strings.HasPrefix(next.do, "answer the review") || got != "a reviewer asked for changes" || do != "fix" {
		t.Errorf("banner %q, merge %q, sweep %q", next.do, got, do)
	}
}
