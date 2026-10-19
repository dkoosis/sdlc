package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alecthomas/kong"
)

// A --despite's why keeps its commas: Kong does not split it into two
// findings (sdlc-3m1).
func TestShipDespiteKeepsCommas(t *testing.T) {
	var cli CLI
	k, err := kong.New(&cli)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := k.Parse([]string{"ship", "--closes", "x-1", "--title", "fix: t", "--despite", "a: b, c"}); err != nil {
		t.Fatal(err)
	}
	if got := cli.Ship.Despite; len(got) != 1 || got[0] != "a: b, c" {
		t.Errorf("got %q, want [\"a: b, c\"]", got)
	}
}

// shorten sets the wait v to d for the test, so a test that reaches it
// does not sit out the production wait.
func shorten(t *testing.T, v *time.Duration, d time.Duration) {
	old := *v
	*v = d
	t.Cleanup(func() { *v = old })
}

// A gh pr view that hangs does not hold ship past headWait: rateHead says
// the PR is not shown at its new head.
func TestRateHeadStopsOnHungRead(t *testing.T) {
	shorten(t, &headWait, 300*time.Millisecond)
	fakeBins(t, t.TempDir(), map[string]string{"git": "echo abc", "gh": "exec sleep 5"})
	start := time.Now()
	_, err := rateHead(t.Context(), "feat")
	if took := time.Since(start); took > 2*time.Second || err == nil || !strings.Contains(err.Error(), "did not show its new head within 300ms") {
		t.Errorf("after %s: %v", took, err)
	}
}

// The cause of #147-#174's missing ratings: the time to write the rating
// ran from before snipe scored, so a slow index left the write too little
// and it failed unsaid (sdlc-sow.19). Here the index and the write together
// take longer than the write's own wait.
func TestRatedAfterSlowIndex(t *testing.T) {
	shorten(t, &sourceWait, 600*time.Millisecond)
	fakeBins(t, t.TempDir(), map[string]string{
		"git":   "echo abc",
		"snipe": `[ "$1" = index ] && sleep 0.9` + "\n" + `[ "$1" = risk ] && echo '{"results":[{"score":0.3,"degraded":false}]}'` + "\nexit 0",
		"gh":    "sleep 0.7",
	})
	p := rated(t.Context(), pr{Number: 7, Head: "abc", Branch: "feat", Files: []file{{Path: "cmd/x.go", Additions: 10}}})
	if !strings.HasPrefix(p.Rating, "medium: snipe scores it 0.30") {
		t.Errorf("a slow index cost the PR its rating: %q (%s)", p.Rating, p.Unscored)
	}
}

// The PR reads without its bead: the body holds each of the bead's
// acceptance clauses word for word, in any shape, and names the beads under
// Closes, where merge reads them (R15, R25).
func TestPRBody(t *testing.T) {
	b := bead{ID: "x-1", Acceptance: "ship refuses a bad title.\n- ship pushes the branch.\n"}
	body := "Ship checks titles.\n\nMeets R25.\n\n- [x] ship refuses a bad title. `TestTitleFault`\n- [ ] ship pushes the branch.\n"
	got, err := prBody(body, []bead{b, {ID: "x-2"}})
	if want := body + "\nCloses: x-1\nCloses: x-2\n"; err != nil || got != want || strings.Join(closes(got), " ") != "x-1 x-2" {
		t.Errorf("got %q, %v; want %q", got, err, want)
	}
	_, err = prBody("Ship checks titles.\n\n- [x] ship refuses a bad title.\n", []bead{b})
	if err == nil || !strings.Contains(err.Error(), "x-1") || !strings.Contains(err.Error(), "ship pushes the branch.") {
		t.Errorf("a missing clause: got %v, want a refusal naming the bead and the clause", err)
	}
	if got, err := prBody("What changed.\n", nil); err != nil || got != "What changed.\n" {
		t.Errorf("no bead closed: got %q, %v; want the body, unrefused", got, err)
	}
}

// A PR rated none gets no Claude review: the line says so, with no claude
// call (the model would be ""), no worktree and nothing posted.
func TestClaudeReviewRatedNone(t *testing.T) {
	p := pr{Number: 24, Rating: "none: it changes no code"}
	for name, f := range map[string]func(context.Context, pr) (string, float64){
		"the sweep and review --pr": claudeReviewAt,
		"ship":                      func(ctx context.Context, p pr) (string, float64) { return claudeReview(ctx, p, "") },
	} {
		t.Run(name, func(t *testing.T) {
			if got, cost := f(context.Background(), p); got != "#24 is rated none: no review\n" || cost != 0 {
				t.Errorf("got %q, %v", got, cost)
			}
		})
	}
}

// postReview posts the Claude review as one review, a comment on each
// finding's line; with none, a body that says so. GitHub refusing a line
// makes each finding a comment on its file; a finding no comment can hold
// is named, and no summary marks the PR reviewed. Any other failure posts
// nothing more, so the next read posts it all.
func TestPostReview(t *testing.T) {
	const gh = `p=$(cat); printf "%s\n" "$p" >> "$D/posted"
fail() { [ -e "$D/$1" ] && { echo "$2" >&2; exit 1; }; }
case "$p" in *'"event"'*) fail reviews 'HTTP 502: Bad Gateway';; *'a wrong sum'*) fail x 'HTTP 500';; esac
case "$p" in *'"line":'*) fail line 'HTTP 422: Line could not be resolved';; esac
case "$p" in *'a lost error'*) fail y 'HTTP 500';; esac
exit 0`
	finds := []finding{{Path: "cmd/x.go", Line: 2, Severity: "P2", Title: "a wrong sum", Body: "x"}, {Path: "cmd/y.go", Line: 9, Severity: "P3", Title: "a lost error", Body: "y"}}
	for name, tt := range map[string]struct {
		findings []finding
		fails    []string
		err      string
		posts    []string // what each post holds, in order
	}{
		"findings": {finds, nil, "", []string{`"body":"Review: claude/sonnet\n\n2 findings, each on its line"`, `{"body":"Review: claude/sonnet · P2 · a wrong sum\n\nx","line":2,"path":"cmd/x.go"}`, `"commit_id":"abc"`, `"event":"COMMENT"`}},
		"none":     {nil, nil, "", []string{`"body":"Review: claude/sonnet\n\nnone found","comments":[]`}},
		"a line GitHub refuses": {finds, []string{"line"}, "", []string{`"line":2`, `{"body":"Review: claude/sonnet · P2 · a wrong sum\n\nx","commit_id":"abc","path":"cmd/x.go","subject_type":"file"}`,
			`","path":"cmd/y.go","subject_type":"file"}`, `"body":"Review: claude/sonnet\n\n2 findings, each a comment of its own","comments":[]`}},
		"a comment GitHub refuses too":      {finds, []string{"line", "y"}, "1 of 2 findings could not be posted: P3 cmd/y.go:9 a lost error", []string{`","path":"cmd/x.go","subject_type":"file"}`}},
		"a comment of each refused":         {finds, []string{"line", "x", "y"}, "2 of 2 findings could not be posted: P2 cmd/x.go:2 a wrong sum: gh api: exit status 1: HTTP 500; P3 cmd/y.go:9 a lost error: gh api: exit status 1: HTTP 500", nil},
		"the post fails for another reason": {finds, []string{"reviews"}, "gh api: exit status 1: HTTP 502", []string{`"body":"Review: claude/sonnet\n\n2 findings, each on its line"`}},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("D", dir)
			fakeBins(t, dir, map[string]string{"gh": gh})
			for _, f := range tt.fails {
				if err := os.WriteFile(filepath.Join(dir, f), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			err := postReview(t.Context(), pr{Number: 10, Head: "abc", Files: []file{{Path: "cmd/x.go"}}}, reading{findings: tt.findings, model: "sonnet"})
			if tt.err == "" && err != nil || tt.err != "" && (err == nil || !strings.Contains(err.Error(), tt.err)) {
				t.Fatalf("got %v, want %q", err, tt.err)
			}
			posted, _ := os.ReadFile(filepath.Join(dir, "posted"))
			if tt.err != "" && strings.Contains(string(posted), "each a comment of its own") {
				t.Errorf("a summary marks the PR reviewed with a finding lost:\n%s", posted)
			}
			if n := strings.Count(string(posted), "\n"); name == "the post fails for another reason" && n != 1 {
				t.Errorf("%d posts, want the one that failed:\n%s", n, posted)
			}
			for _, want := range tt.posts {
				if !strings.Contains(string(posted), want) {
					t.Errorf("the review lacks %s:\n%s", want, posted)
				}
			}
		})
	}
}
