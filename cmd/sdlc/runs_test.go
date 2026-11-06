package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The reviews ship ran for a builder are counted from what its tools
// printed, each closing line once; the builder quoting one is not, nor a
// source file it reads that quotes one.
func TestReviewCost(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	lines := []string{
		`{"type":"user","message":{"content":[{"type":"tool_result","content":"P1 a.go:2 t\n  b\nreview: $0.12 1m2s, sonnet: 1 findings\nsdlc: not shipped"}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"The review said review: $0.12 1m2s, so I fix it."}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","content":[{"type":"text","text":"cold read: $0.05, fable: not flagged\nreview: $0.30 2m0s, sonnet: 0 findings\nhttps://github.com/o/r/pull/9"}]}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","content":"  82\t// form, review: $0.12 1m2s, which the sweep finds\ncmd/sdlc/fresh.go:83:// review: $0.12 1m2s, sonnet: 1 findings"}]}}`,
	}
	must(t, os.WriteFile(log, []byte(strings.Join(lines, "\n")+"\n"), 0o644))
	if got := strconv.FormatFloat(reviewCost(log), 'f', 2, 64); got != "0.47" {
		t.Errorf("got $%s, want $0.47", got)
	}
}
