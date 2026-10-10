package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Wrap records the stage the facts support, with their reason, when the
// epic's stage says otherwise; past discover it needs the North Star
// measure the alignment answer is checked against.
func TestWrapRecord(t *testing.T) {
	var (
		goal   = bead{ID: "e", Description: "Goal: x.\nNorth Star measure: fewer restatements."}
		noMeas = bead{ID: "e", Description: "Goal: x"}
		ready  = []bead{{ID: "e.1", Status: "open"}}
	)
	tests := []struct {
		name  string
		stage string
		epic  bead
		total int
		open  []bead
		want  string
		fault string
	}{
		{"no stage, beads", "", goal, 3, ready, "set-state e stage=build --reason an open bead has no PR yet", ""},
		{"all closed, still build", "build", goal, 3, nil, "set-state e stage=learn --reason every bead is closed", ""},
		{"stage already says it", "build", goal, 3, ready, "", ""},
		{"no goal, no stage", "", bead{ID: "e"}, 0, nil, "set-state e stage=discover --reason the epic has no goal yet", ""},
		{"into build, no measure", "plan", noMeas, 1, ready, "", "names no North Star measure"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := state{stage: tt.stage, epic: tt.epic, total: tt.total, open: tt.open}
			set, err := s.record()
			if got := strings.Join(set, " "); got != tt.want || (tt.fault == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), tt.fault) {
				t.Errorf("record = %q, %v; want %q, %q", got, err, tt.want, tt.fault)
			}
		})
	}
}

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

// The handoff starts "handoff:" so the next banner shows it, then has one
// line per answer, its label first; its next is the part the banner drops.
func TestWrapHandoff(t *testing.T) {
	got, err := Wrap{Where: "PR 9 merged.", Added: "wrap; removed cc.", Aligned: "yes.", Next: "vsq.6"}.handoff()
	if err != nil {
		t.Fatal(err)
	}
	want := "handoff:\nwhere: PR 9 merged.\nadded: wrap; removed cc.\naligned: yes.\nnext: vsq.6"
	if got != want {
		t.Errorf("handoff = %q\nwant %q", got, want)
	}
	h, ok := lastHandoff([]comment{{Text: got}})
	if before, _ := cutNext(h.Text); !ok || before != "handoff:\nwhere: PR 9 merged.\nadded: wrap; removed cc.\naligned: yes" {
		t.Errorf("the banner would not show %q without its next", got)
	}
	if got, _ := (Wrap{Where: "x", Added: "y", Aligned: "z"}).handoff(); got != "handoff:\nwhere: x\nadded: y\naligned: z" {
		t.Errorf("with no next: handoff = %q", got)
	}
}

// Wrap writes no handoff while an answer runs past 40 words, and names its
// flag; 40 words pass.
func TestWrapRefusesLongAnswers(t *testing.T) {
	w := Wrap{Where: strings.Repeat("word ", 40), Added: strings.Repeat("word ", 41), Aligned: "yes"}
	if _, err := w.handoff(); err == nil || !strings.Contains(err.Error(), "--added is 41 words") || strings.Contains(err.Error(), "--where") {
		t.Errorf("handoff() error = %v, want it to name --added alone", err)
	}
}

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
	quiet := gate{lint: "no open beads", failed: map[string]int{}}.render()
	for _, line := range []string{"failed tools: none\n"} {
		if !strings.Contains(quiet, line) {
			t.Errorf("render = %q, want %q", quiet, line)
		}
	}
	if got := (gate{}).render(); !strings.Contains(got, "failed tools: no transcript found") {
		t.Errorf("render = %q, want it to say no transcript was found", got)
	}
}

// wrap lists what a session added, by group, from git: a fixture repo with
// one new function, one new test, one new AGENTS.md line and a hook file
// shows each under its group; with nothing changed there are no groups.
func TestChanges(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", gitConfig)
	git := func(args ...string) string {
		out, err := command(t.Context(), "git", args...)
		must(t, err)
		return out
	}
	put := func(path, s string) {
		must(t, os.MkdirAll(filepath.Dir(path), 0o755))
		must(t, os.WriteFile(path, []byte(s), 0o644))
	}
	git("init", "-q")
	put("AGENTS.md", "# a\n")
	put("x.go", "package x\n")
	git("add", "-A")
	git("commit", "-q", "-m", "one")
	base := git("rev-parse", "HEAD")
	if got := changes(t.Context(), base); got != "" {
		t.Errorf("no changes: got %q, want no groups", got)
	}
	put("AGENTS.md", "# a\n- Be brief.\n")
	put("x.go", "package x\n\nfunc (s S) Do() {}\n")
	put("x_test.go", "package x\n\nfunc TestDo(t *testing.T) {}\n\nfunc helper() {}\n")
	put("hooks/hooks.json", "{}")
	git("add", "-A")
	want := "code:\n  x.go: Do\ntests:\n  x_test.go:TestDo\nalways-on context:\n  AGENTS.md: - Be brief.\nhooks and settings:\n  hooks/hooks.json\n"
	if got := changes(t.Context(), base); got != want {
		t.Errorf("got %q\nwant %q", got, want)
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
