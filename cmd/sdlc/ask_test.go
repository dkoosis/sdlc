package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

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
		"findings": {finds, nil, "", []string{`"body":"Review: claude/sonnet via cli\n\n2 findings, each on its line"`, `{"body":"Review: claude/sonnet via cli · P2 · a wrong sum\n\nx","line":2,"path":"cmd/x.go"}`, `"commit_id":"abc"`, `"event":"COMMENT"`}},
		"none":     {nil, nil, "", []string{`"body":"Review: claude/sonnet via cli\n\nnone found","comments":[]`}},
		"a line GitHub refuses": {finds, []string{"line"}, "", []string{`"line":2`, `{"body":"Review: claude/sonnet via cli · P2 · a wrong sum\n\nx","commit_id":"abc","path":"cmd/x.go","subject_type":"file"}`,
			`","path":"cmd/y.go","subject_type":"file"}`, `"body":"Review: claude/sonnet via cli\n\n2 findings, each a comment of its own","comments":[]`}},
		"a comment GitHub refuses too":      {finds, []string{"line", "y"}, "1 of 2 findings could not be posted: P3 cmd/y.go:9 a lost error", []string{`","path":"cmd/x.go","subject_type":"file"}`}},
		"a comment of each refused":         {finds, []string{"line", "x", "y"}, "2 of 2 findings could not be posted: P2 cmd/x.go:2 a wrong sum: gh api: exit status 1: HTTP 500; P3 cmd/y.go:9 a lost error: gh api: exit status 1: HTTP 500", nil},
		"the post fails for another reason": {finds, []string{"reviews"}, "gh api: exit status 1: HTTP 502", []string{`"body":"Review: claude/sonnet via cli\n\n2 findings, each on its line"`}},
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
			err := postReview(t.Context(), pr{Number: 10, Head: "abc", Files: []file{{Path: "cmd/x.go"}}}, reading{findings: tt.findings, model: "sonnet", mark: claudeMark})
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
