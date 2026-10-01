package main

import (
	"strings"
	"testing"
	"time"
)

// Wrap writes no handoff while an answer is blank, and says which.
func TestWrapRefusesBlankAnswers(t *testing.T) {
	tests := []struct {
		name string
		w    Wrap
		want string
	}{
		{"no added", Wrap{Where: "PR 9 merged", Aligned: "yes"}, "answer --added"},
		{"blank aligned", Wrap{Where: "PR 9 merged", Added: "a test", Aligned: "  "}, "answer --aligned"},
		{"only next", Wrap{Next: "vsq.6"}, "answer --where, --added, --aligned"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := tt.w.handoff(); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("handoff() error = %v, want %q", err, tt.want)
			}
		})
	}
}

// The handoff starts "handoff:" so the next banner shows it, carries both
// answers, and its next is the part the banner drops.
func TestWrapHandoff(t *testing.T) {
	got, err := Wrap{Where: "PR 9 merged.", Added: "wrap; removed cc.", Aligned: "yes.", Next: "vsq.6"}.handoff()
	if err != nil {
		t.Fatal(err)
	}
	want := "handoff: PR 9 merged. Added, removed or refused: wrap; removed cc. Still serves the North Star: yes. Next: vsq.6"
	if got != want {
		t.Errorf("handoff = %q\nwant %q", got, want)
	}
	if h, ok := lastHandoff([]comment{{Text: got}}); !ok || strings.Contains(withoutNext(h.Text), "vsq.6") {
		t.Errorf("the banner would not show %q without its next", got)
	}
}

// The gate prints one line per fact.
func TestGateRender(t *testing.T) {
	g := gate{lint: "✓ clean", long: []string{"e.2"}, testsWas: 14, testsNow: 16, filesWas: 36, filesNow: 30,
		failed: map[string]int{"Edit": 1, "Bash": 3}, steerAdded: 40, steerGone: 2, steerFiles: 3,
		removed: []string{"/tmp/land-prebump.x"}}
	want := "bd lint: ✓ clean\n" +
		"titles over 60 characters: e.2\n" +
		"tests: 14 → 16 (+2) · files: 36 → 30 (-6)\n" +
		"failed tools: Bash ×3, Edit ×1\n" +
		"skills and rules: +40 −2 lines in 3 files\n" +
		"leftover worktree removed: /tmp/land-prebump.x\n"
	if got := g.render(); got != want {
		t.Errorf("render\n got %q\nwant %q", got, want)
	}
	quiet := gate{lint: "no open beads", failed: map[string]int{}}.render()
	for _, line := range []string{"failed tools: none\n", "leftover worktrees: none\n"} {
		if !strings.Contains(quiet, line) {
			t.Errorf("render = %q, want %q", quiet, line)
		}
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

// A worktree under the temp dir is ship's leftover; the checkout and any
// other worktree are not.
func TestLeftover(t *testing.T) {
	porcelain := "worktree /Users/dk/sdloop\nHEAD 1\nbranch refs/heads/main\n\n" +
		"worktree /private/var/tmp/land-prebump.x\nHEAD 2\ndetached\nlocked\n\n" +
		"worktree /Users/dk/sdloop-feature\nHEAD 3\nbranch refs/heads/f\n"
	got := leftover(porcelain, []string{"/var/tmp", "/private/var/tmp"})
	if len(got) != 1 || got[0] != "/private/var/tmp/land-prebump.x" {
		t.Errorf("leftover = %v, want only the temp worktree", got)
	}
}
