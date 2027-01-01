package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Merge merges only a PR whose CI is green, whose findings are all answered,
// which dk does not review (R14) and which the bot its score calls for has
// reviewed. Who reviews what is TestReviewer's; here one row per outcome.
func TestMergeRefusal(t *testing.T) {
	rotating(t)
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
		{"a draft, green and quiet", pr{Number: 9, Draft: true, Checks: green, Files: code}, nil, "it is a draft: gh pr ready 9 once its lead has read it"},
		{"CI failing", pr{Number: 9, Checks: []check{{Status: "COMPLETED", Conclusion: "FAILURE"}}, Files: code}, nil, "CI is failing: gh pr checks 9"},
		{"rerun after a failure, queued with no start: pending, not failing", pr{Number: 9, Checks: []check{{Name: "test", Status: "COMPLETED", Conclusion: "FAILURE", StartedAt: "2026-12-02T10:00:00Z"}, {Name: "test", Status: "QUEUED", StartedAt: "0001-01-01T00:00:00Z"}}, Files: code}, nil, "CI is running: gh pr checks 9"},
		{"rerun after a failure, queued with no start field: pending, not failing", pr{Number: 9, Checks: []check{{Name: "test", Status: "COMPLETED", Conclusion: "FAILURE", StartedAt: "2026-12-02T10:00:00Z"}, {Name: "test", Status: "QUEUED"}}, Files: code}, nil, "CI is running: gh pr checks 9"},
		{"only a bot's skipped check: CI is still to come", pr{Number: 9, Checks: []check{{Context: gateStatus, State: "SUCCESS"}, {Name: "CodeRabbit", Status: "COMPLETED", Conclusion: "SKIPPED", DetailsURL: "https://app.coderabbit.ai/change-stack/o/r/pull/9"}}, Files: code}, nil, "CI is running: gh pr checks 9"},
		{"only skipped Actions jobs: merge", pr{Checks: []check{{Name: "check", Status: "COMPLETED", Conclusion: "SKIPPED", DetailsURL: "https://github.com/o/r/actions/runs/55/job/9"}}, Files: code}, nil, ""},
		{"changes requested", pr{Checks: green, Files: code, ReviewDecision: "CHANGES_REQUESTED"}, nil, "a reviewer asked for changes"},
		{"CLAUDE.md, green and quiet: merge", pr{Checks: green, Files: []file{{Path: "CLAUDE.md"}}}, nil, ""},
		{"medium score, no review", pr{Number: 9, Checks: green, Files: []file{{Path: "cmd/x.go", Additions: 60}}}, nil, "it changes 60 lines of code: post the Claude review on #9: sdlc review --pr 9"},
		{"medium score, reviewed: merge", pr{Checks: green, Files: []file{{Path: "cmd/x.go", Additions: 60}}, Reviews: []say{by("cubic-dev-ai", "")}}, nil, ""},
		{"medium score, claude has reviewed: merge", pr{Checks: green, Files: []file{{Path: "cmd/x.go", Additions: 60}}, Reviews: []say{posted}}, nil, ""},
		{"claude's finding with no reply", pr{Checks: green, Files: []file{{Path: "cmd/x.go", Additions: 60}}, Reviews: []say{posted}}, claudeThread(0), "the finding on cmd/x.go by dkoosis has no reply"},
		{"claude's finding replied to from dk's login: merge", pr{Checks: green, Files: []file{{Path: "cmd/x.go", Additions: 60}}, Reviews: []say{posted}}, claudeThread(1), ""},
		{"deletes test lines, no review", pr{Number: 9, Checks: green, Files: []file{{Path: "cmd/x_test.go", Deletions: 5}}}, nil, "it deletes test lines: ask copilot to review #9"},
		{"deletes test lines, reviewed: merge", pr{Checks: green, Files: []file{{Path: "cmd/x_test.go", Deletions: 5}}, Reviews: []say{by(cubic.login, "")}}, nil, ""},
		{"rated medium on the PR, whatever its lines: the bot first", pr{Number: 9, Checks: green, Files: []file{{Path: "cmd/x.go", Additions: 3}}, Rating: "medium: it changes 3 lines of code"}, nil, "ask copilot to review #9"},
		{"rated none on the PR, whatever its score: merge", pr{Checks: green, Files: []file{{Path: "cmd/x.go", Additions: 60}}, Rating: "none: it changes 3 lines of code"}, nil, ""},
		{"rated medium on the PR: its reason is the PR's", pr{Number: 9, Checks: green, Files: code, Rating: "medium: it changes 78 lines of code"}, nil, "it changes 78 lines of code: ask copilot to review #9"},
		{"a finding with no reply", pr{Checks: green, Files: code}, inline(false, "cubic-dev-ai"), "the finding on cmd/x.go by cubic-dev-ai has no reply"},
		{"rated high before high went: rated again, with its lines as the reason", pr{Number: 9, Checks: green, Files: []file{{Path: "cmd/x.go", Additions: 120}}, Rating: "high: it changes Makefile, which only dk reviews"}, nil, "it changes 120 lines of code: ask copilot to review #9"},
		{"a finding replied to: merge", pr{Checks: green, Files: code}, inline(false, "cubic-dev-ai", "dkoosis"), ""},
		{"a finding resolved: merge", pr{Checks: green, Files: code}, inline(true, "cubic-dev-ai"), ""},
		{"behind main", pr{Number: 9, Checks: green, Files: code, Behind: 2}, nil, "it is 2 commits behind main, so its CI did not run on main as it is: sdlc merge 9 brings it up to main"},
	}
	for _, tt := range tests {
		_, _, got := waitsOn(tt.pr, tt.threads, nil)
		if (got == "") != (tt.want == "") || !strings.Contains(got, tt.want) {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// land merges with --repo, so gh deletes only the remote branch: a local
// branch switch or delete, which loto refuses while a peer shares the
// checkout, would fail the merge after GitHub made it and skip settle.
// It merges only the head merge judged (R41).
func TestLandLeavesCheckout(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "gh.log")
	gh := `echo "$@" >> ` + log
	fakeBins(t, dir, map[string]string{"gh": gh, "bd": "exit 0", "git": "echo main", "claude": "exit 1"})
	if _, err := land(context.Background(), pr{Number: 7, Title: "x", Head: "abc123", URL: "https://ghe.example/o/r/pull/7"}); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(log)
	if !strings.Contains(string(got), "pr merge 7 --squash --delete-branch --repo ghe.example/o/r --match-head-commit abc123") {
		t.Errorf("gh calls %q: the merge does not name its repo and the head it judged", got)
	}
}

// A head pushed after merge judged the PR is not merged: gh refuses, land
// fails with its error, and settle closes no bead (R41).
func TestLandRefusesMovedHead(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "bd.log")
	// gh refuses only when told which head to match; told nothing, it merges the moved head
	gh := `case "$*" in *"--match-head-commit abc123"*) echo "head branch was modified" >&2; exit 1;; esac`
	fakeBins(t, dir, map[string]string{"gh": gh, "bd": "echo \"$@\" >> " + log, "git": "echo main", "claude": "exit 1"})
	_, err := land(context.Background(), pr{Number: 7, Title: "x", Base: "main", Head: "abc123", Body: "Closes: a.1\n"})
	if err == nil || !strings.Contains(err.Error(), "head branch was modified") {
		t.Errorf("got %v, want gh's refusal", err)
	}
	if got, _ := os.ReadFile(log); len(got) > 0 {
		t.Errorf("settle ran after the refusal: bd %q", got)
	}
}

// Merge closes only the beads on a Closes line (TestPRBody: those ship named).
func TestCloses(t *testing.T) {
	if got := closes("no beads here; Closes: x mid-line"); got != nil {
		t.Errorf("closes(no Closes line) = %q", got)
	}
	if got := closes("body\n\nCloses: none\n"); got != nil {
		t.Errorf("closes(Closes: none) = %q, want no beads", got)
	}
	if got := closes("Closes: sd-a\nCloses: sd-b\n"); !slices.Equal(got, []string{"sd-a", "sd-b"}) {
		t.Errorf("closes(two lines) = %q", got)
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

// readPR reads a PR's threads, how far its head is behind main, its rating
// and when Copilot was asked side by side, from the one view, and keeps
// each; go test -race checks the reads share nothing they write.
func TestReadPRWithReadsSideBySide(t *testing.T) {
	gh := `case "$1 $2" in
"pr view") echo '{"number":7,"state":"OPEN","headRefOid":"abc","reviewRequests":[{"login":"copilot-pull-request-reviewer"}]}';;
"api graphql") case "$*" in *ReviewRequestedEvent*) echo 2026-10-20T10:00:00Z;; *) echo '{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"path":"x.go"}]}}}}}';; esac;;
"api repos/{owner}/{repo}/compare/main...abc") echo 3;;
*) exit 1;;
esac`
	fakeBins(t, t.TempDir(), map[string]string{"gh": gh})
	p, threads, err := readPRWith(t.Context(), "7", func(_ context.Context, p pr) pr { p.Rating = "low: x"; return p })
	if err != nil || p.Behind != 3 || p.Rating != "low: x" || p.Requested.IsZero() || len(threads) != 1 {
		t.Errorf("got behind %d, rating %q, requested %v, %d threads, %v", p.Behind, p.Rating, p.Requested, len(threads), err)
	}
}

// After the PR merged on GitHub, a step that fails does not stop the others:
// land closes the beads when git cannot move main, and moves main when bd
// cannot close a bead, and its error names what is not done. A PR merged
// into a branch other than main closes no bead (sdlc-itj).
func TestLandKeepsGoing(t *testing.T) {
	dir := t.TempDir()
	script := `[ "$(basename $0)" = "$FAILS" ] || exit 0; [ "$1" = branch ] && echo main || exit 1`
	fakeBins(t, dir, map[string]string{"gh": script, "bd": `[ "$FAILS" != bd ] && [ "$1" = show ] && echo '[{"id":"a"}]'
` + script, "git": script, "claude": script})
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

// The gate's command posts dk's go on the reason it shows and no other, and
// the close it names for a held bead quotes a name with a space (sdlc-jwvd).
func TestGateAndHeldStepNameTheirCommand(t *testing.T) {
	var a, b thread
	a.Path, b.Path = "Makefile", "ci.yml"
	a.Opener.Nodes = []say{{Body: "P2 · dk · it costs more"}}
	b.Opener.Nodes = []say{{Body: "P2 · dk · it opens a secret"}}
	_, text := gateOf(pr{Number: 7}, []thread{a, b})
	if want := "ask dk in one line, then sdlc merge 7 --dk '<his words>': Makefile it costs more"; text != want {
		t.Errorf("gate: got %q, want %q", text, want)
	}
	if got, want := heldStep("First Last", "/x y", "sdlc-1"), `bd -C "/x y" --actor "First Last" close sdlc-1`; !strings.HasSuffix(got, want) {
		t.Errorf("heldStep: got %q, want it to end %q", got, want)
	}
}
