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
	for name, tt := range map[string]struct{ typ, text, want string }{
		"claude's review":        {"user", "P1 a.go:2 t\n  b\nreview: $0.12 1m2s, sonnet: 1 findings\nsdlc: not shipped", "0.12"},
		"second reader":          {"user", "review: $0.50 2m0s, second-reader: 0 findings", "0.50"},
		"specialist":             {"user", "review: $0.81 1m4s, lintbrush:dbt: 0 findings", "0.81"},
		"simplify":               {"user", "simplify: $0.55 3m2s, opus: cut 12 lines\nsimplify: opus reads the 40 code lines the branch adds", "0.55"},
		"simplify stopped":       {"user", "simplify: $0.40 10m0s, opus: did not finish", "0.40"},
		"a read that failed":     {"user", "not reviewed: stopped at the time limit (10m0s), see x.log\nreview: $0.30 10m0s, opus: did not finish", "0.30"},
		"a PR's review":          {"user", "review: $0.10 5s, haiku: 2 findings, posted on #9\nhttps://github.com/o/r/pull/9", "0.10"},
		"a PR's review unposted": {"user", "not posted, claude's review: HTTP 502\nreview: $0.20, claude: not posted\nreview: $0.20, posted nothing", "0.20"},
		"cold read":              {"user", "cold read: $0.05, fable: not flagged", "0.05"},
		"several":                {"user", "simplify: $0.55 3m2s, opus: cut 12 lines\nreview: $0.50 2m0s, gemini: 0 findings\nreview: $0.30 2m0s, sonnet: 0 findings", "1.35"},
		"what the builder says":  {"assistant", "review: $0.12 1m2s, sonnet: 1 findings", "0.00"},
		"a file that quotes one": {"user", "  82\t// form, review: $0.12 1m2s, which the sweep finds\ncmd/sdlc/fresh.go:83:// review: $0.12 1m2s, sonnet: 1 findings", "0.00"},
		"a PR's body":            {"user", "gemini, $0.50: 2 findings, 0 fixed, 0 declined, via cli\nsimplify opus, $0.51: cut 3 of 40 added lines", "0.00"},
	} {
		t.Run(name, func(t *testing.T) {
			log := filepath.Join(t.TempDir(), "log")
			// a tool's result is a string or a list of parts
			for _, content := range []any{tt.text, []map[string]any{{"type": "text", "text": tt.text}}} {
				part := map[string]any{"type": "tool_result", "content": content}
				if tt.typ == "assistant" {
					part = map[string]any{"type": "text", "text": tt.text}
				}
				line := marshalOrPanic(map[string]any{"type": tt.typ, "message": map[string]any{"content": []any{part}}})
				must(t, os.WriteFile(log, append(line, '\n'), 0o644))
				if got := strconv.FormatFloat(reviewCost(log), 'f', 2, 64); got != tt.want {
					t.Errorf("%s: got $%s, want $%s", line, got, tt.want)
				}
			}
		})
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
