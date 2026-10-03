package main

import (
	"strings"
	"testing"
	"time"
)

// The gate prints one line per fact.
func TestGateRender(t *testing.T) {
	g := gate{lint: "✓ clean", testsWas: 14, testsNow: 16, filesWas: 36, filesNow: 30,
		failed: map[string]int{"Edit": 1, "Bash": 3}, steerAdded: 40, steerGone: 2, steerFiles: 3,
		removed: []string{"worktree /tmp/x"}, unsaved: []string{"stash 0"}}
	want := "bd lint: ✓ clean\n" +
		"tests: 14 → 16 (+2) · files: 36 → 30 (-6)\n" +
		"failed tools: Bash ×3, Edit ×1\n" +
		"skills and rules: +40 −2 lines in 3 files\n" +
		"removed: worktree /tmp/x\n" +
		"not on GitHub, kept: stash 0\n"
	if got := g.render(); got != want {
		t.Errorf("render\n got %q\nwant %q", got, want)
	}
	if quiet := (gate{failed: map[string]int{}}).render(); !strings.Contains(quiet, "failed tools: none\n") {
		t.Errorf("render = %q, want no failed tools", quiet)
	}
	if got := (gate{}).render(); !strings.Contains(got, "failed tools: no transcript found") {
		t.Errorf("render = %q, want it to say no transcript was found", got)
	}
}

// Test and steering-file counts come from git's own output.
func TestGateCounts(t *testing.T) {
	if n := sumCounts("cmd/a_test.go:3\nb_test.go:4"); n != 7 {
		t.Errorf("sumCounts = %d, want 7", n)
	}
	if n := sumCounts("HEAD~1:cmd/a_test.go:3"); n != 3 {
		t.Errorf("sumCounts at a rev = %d, want 3", n)
	}
	a, d, f := sumNumstat("10\t2\tskills/x/SKILL.md\n-\t-\tskills/x/a.png\n5\t0\tAGENTS.md")
	if a != 15 || d != 2 || f != 3 {
		t.Errorf("sumNumstat = +%d −%d in %d, want +15 −2 in 3", a, d, f)
	}
}

// Only tool calls after the handoff count, by the tool that failed.
func TestFailures(t *testing.T) {
	since := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	transcript := `{"timestamp":"2026-09-30T11:00:00Z","message":{"content":[{"type":"tool_use","id":"a","name":"Bash"}]}}
{"timestamp":"2026-09-30T11:00:01Z","message":{"content":[{"type":"tool_result","tool_use_id":"a","is_error":true}]}}
{"timestamp":"2026-09-30T13:00:00Z","message":{"content":[{"type":"tool_use","id":"b","name":"Bash"},{"type":"tool_use","id":"c","name":"Edit"}]}}
{"timestamp":"2026-09-30T13:00:01Z","message":{"content":[{"type":"tool_result","tool_use_id":"b","is_error":true},{"type":"tool_result","tool_use_id":"c","is_error":false}]}}
{"timestamp":"2026-09-30T13:00:02Z","message":{"content":"plain text"}}`
	got := failures(strings.NewReader(transcript), since)
	if len(got) != 1 || got["Bash"] != 1 {
		t.Errorf("failures = %v, want Bash ×1", got)
	}
}
