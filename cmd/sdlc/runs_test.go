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
		`{"type":"user","message":{"content":[{"type":"tool_result","content":[{"type":"text","text":"cold read: $0.05, fable: not flagged\nreview: $0.30 2m0s, sonnet: 0 findings\nreview: $0.10 5s, haiku: 2 findings, posted on #9\nnot posted, claude's review: HTTP 502\nreview: $0.20, posted nothing\nhttps://github.com/o/r/pull/9"}]}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","content":"  82\t// form, review: $0.12 1m2s, which the sweep finds\ncmd/sdlc/fresh.go:83:// review: $0.12 1m2s, sonnet: 1 findings"}]}}`,
	}
	must(t, os.WriteFile(log, []byte(strings.Join(lines, "\n")+"\n"), 0o644))
	if got := strconv.FormatFloat(reviewCost(log), 'f', 2, 64); got != "0.77" {
		t.Errorf("got $%s, want $0.77", got)
	}
}

// A stopped builder's replies are priced from their usage, each once, even a
// tool call whose input quotes what marks a recap, a queued turn or a turn
// of dk's: the stream carries tool input as raw JSON.
func TestUsageCost(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	reply := func(id, input string) string {
		return `{"type":"assistant","message":{"id":"` + id + `","model":"claude-opus-5-5","usage":{"input_tokens":100000,"output_tokens":5000},"content":[{"type":"tool_use","id":"t` + id + `","name":"Grep","input":` + input + `}]}}`
	}
	lines := []string{
		reply("m1", `{"pattern":"away_summary"}`),
		reply("m2", `{"x":{"type":"queued_command","origin":{"kind":"human"}}}`),
		reply("m3", `{"x":{"type":"user","message":{"role":"user","content":"hi"}}}`),
		reply("m4", `{"pattern":"first"}`),
		reply("m4", `{"pattern":"the same reply again"}`),
	}
	must(t, os.WriteFile(log, []byte(strings.Join(lines, "\n")+"\n"), 0o644))
	if got := strconv.FormatFloat(usageCost(log), 'f', 2, 64); got != "2.00" {
		t.Errorf("got $%s, want $2.00", got)
	}
}
