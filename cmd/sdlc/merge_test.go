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
			for _, l := range logins {
				th.Comments.Nodes = append(th.Comments.Nodes, by(l, ""))
			}
			return []thread{th}
		}
		// claudeThread is a finding the Claude reviewer posted from dk's login, and the replies in it.
		claudeThread = func(replies int) []thread {
			th := inline(false, "dkoosis")[0]
			th.Opener.Nodes = []say{by("dkoosis", "Review: claude/sonnet · P2 · x")}
			for range replies {
				th.Comments.Nodes = append(th.Comments.Nodes, by("dkoosis", "fixed in abc"))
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
		{"dk reviews it", pr{Checks: green, Files: []file{{Path: "CLAUDE.md"}}}, nil, "dk reviews and merges"},
		{"medium score, no review", pr{Number: 9, Checks: green, Score: at(0.3), Files: []file{{Path: "cmd/x.go", Additions: 60}}}, nil, "snipe scores it 0.30 and it changes 60 lines of code: ask cubic to review #9"},
		{"medium score, reviewed: merge", pr{Checks: green, Score: at(0.3), Files: []file{{Path: "cmd/x.go", Additions: 60}}, Reviews: []say{by("cubic-dev-ai", "")}}, nil, ""},
		{"medium score, claude has reviewed: merge", pr{Checks: green, Score: at(0.3), Files: []file{{Path: "cmd/x.go", Additions: 60}}, Reviews: []say{posted}}, nil, ""},
		{"claude's finding with no reply", pr{Checks: green, Score: at(0.3), Files: []file{{Path: "cmd/x.go", Additions: 60}}, Reviews: []say{posted}}, claudeThread(0), "the finding on cmd/x.go by dkoosis has no reply"},
		{"claude's finding replied to from dk's login: merge", pr{Checks: green, Score: at(0.3), Files: []file{{Path: "cmd/x.go", Additions: 60}}, Reviews: []say{posted}}, claudeThread(1), ""},
		{"deletes test lines, no review", pr{Number: 9, Checks: green, Files: []file{{Path: "cmd/x_test.go", Deletions: 5}}}, nil, "it deletes test lines: ask cubic to review #9"},
		{"deletes test lines, reviewed: merge", pr{Checks: green, Files: []file{{Path: "cmd/x_test.go", Deletions: 5}}, Reviews: []say{by(codex.login, "")}}, nil, ""},
		{"rated high on the PR, whatever its score: the bot first", pr{Number: 9, Checks: green, Score: at(0.1), Files: []file{{Path: "cmd/x.go", Additions: 3}}, Rating: "high: snipe scores it 0.40 and it changes 3 lines of code"}, nil, "ask cubic to review #9"},
		{"rated high, the bot has reviewed: dk", pr{Checks: green, Score: at(0.1), Files: []file{{Path: "cmd/x.go", Additions: 3}}, Rating: "high: snipe scores it 0.40 and it changes 3 lines of code", Reviews: []say{by(cubic.login, "")}}, nil, "dk reviews and merges"},
		{"rated none on the PR, whatever its score: merge", pr{Checks: green, Score: at(0.9), Files: []file{{Path: "cmd/x.go", Additions: 60}}, Rating: "none: snipe scores it 0.10 and it changes 3 lines of code"}, nil, ""},
		{"rated medium on the PR: its reason is the PR's", pr{Number: 9, Checks: green, Files: code, Rating: "medium: snipe scores it 0.27 and it changes 78 lines of code"}, nil, "snipe scores it 0.27 and it changes 78 lines of code: ask cubic to review #9"},
		{"a finding with no reply", pr{Checks: green, Files: code}, inline(false, "cubic-dev-ai"), "the finding on cmd/x.go by cubic-dev-ai has no reply"},
		{"rated high, the bot has reviewed, a finding with no reply: the finding before dk", pr{Checks: green, Files: code, Rating: "high: snipe scores it 0.40 and it changes 3 lines of code", Reviews: []say{by(cubic.login, "")}}, inline(false, "cubic-dev-ai"), "the finding on cmd/x.go by cubic-dev-ai has no reply"},
		{"a finding replied to: merge", pr{Checks: green, Files: code}, inline(false, "cubic-dev-ai", "dkoosis"), ""},
		{"a finding resolved: merge", pr{Checks: green, Files: code}, inline(true, "cubic-dev-ai"), ""},
		{"behind main", pr{Number: 9, Checks: green, Files: code, Behind: 2}, nil, "it is 2 commits behind main, so its CI did not run on main as it is: gh pr update-branch 9"},
	}
	for _, tt := range tests {
		_, _, got := waitsOn(tt.pr, tt.threads, nil)
		if (got == "") != (tt.want == "") || !strings.Contains(got, tt.want) {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// After the PR merged on GitHub, a step that fails does not stop the others:
// land closes the beads when git cannot move main, and moves main when bd
// cannot close a bead, and its error names what is not done. A PR merged
// into a branch other than main closes no bead (sdlc-itj).
func TestLandKeepsGoing(t *testing.T) {
	dir := t.TempDir()
	script := `[ "$(basename $0)" = "$FAILS" ] || exit 0; [ "$1" = branch ] && echo main || exit 1`
	for _, name := range []string{"gh", "bd", "git", "claude"} {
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
		msg, err := land(context.Background(), pr{Number: 7, Title: "x", Base: "main", Body: "Closes: a.1\nCloses: a.2\n"})
		if err == nil || !strings.Contains(err.Error(), want[1]) || !strings.Contains(msg, want[0]) {
			t.Errorf("%s fails: got %q, %v", fails, msg, err)
		}
	}
	// a PR merged into another branch shipped nothing, so its beads stay open
	t.Setenv("FAILS", "")
	msg, _ := land(context.Background(), pr{Number: 8, Title: "y", Base: "a", Body: "Closes: a.3\n"})
	if !strings.Contains(msg, "left a.3 open: #8 merged into a, not main") || strings.Contains(msg, "closed a.3") {
		t.Errorf("merged into a branch: got %q", msg)
	}
}

// land merges with --repo, so gh deletes only the remote branch: a local
// branch switch or delete, which loto refuses while a peer shares the
// checkout, would fail the merge after GitHub made it and skip settle.
func TestLandLeavesCheckout(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "gh.log")
	gh := `[ "$1" = repo ] && echo https://ghe.example/o/r && exit 0; echo "$@" >> ` + log
	for name, body := range map[string]string{"gh": gh, "bd": "exit 0", "git": "echo main", "claude": "exit 1"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	if _, err := land(context.Background(), pr{Number: 7, Title: "x"}); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(log)
	if !strings.Contains(string(got), "pr merge 7 --squash --delete-branch --repo ghe.example/o/r") {
		t.Errorf("gh calls %q: the merge does not name its repo", got)
	}
}

// Merge closes only the beads on a Closes line (TestPRBody: those ship named).
func TestCloses(t *testing.T) {
	if got := closes("no beads here; Closes: x mid-line"); got != nil {
		t.Errorf("closes(no Closes line) = %q", got)
	}
}

// The banner, merge and the sweep read one order of what a PR waits on:
// with CI running and changes requested, all three name the review.
func TestOnePRCascade(t *testing.T) {
	p := pr{Number: 9, Title: "feat: x", Checks: []check{{Status: "IN_PROGRESS"}}, Files: []file{{Path: "cmd/x.go"}}, ReviewDecision: "CHANGES_REQUESTED"}
	next, _ := prNext([]pr{p}, nil)
	do, _, _ := sweepStep(p, nil, nil)
	if _, _, got := waitsOn(p, nil, nil); !strings.HasPrefix(next.do, "answer the review") || got != "a reviewer asked for changes" || do != "fix" {
		t.Errorf("banner %q, merge %q, sweep %q", next.do, got, do)
	}
}
