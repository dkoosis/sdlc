package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The engine names the one next step from the epic and its beads, the
// stage it serves and why.
func TestNext(t *testing.T) {
	var (
		goal    = bead{Description: "Goal: x.\n\nNorth Star measure: fewer restatements. Today dk restates."}
		claimed = bead{ID: "e.1", Title: "A", Status: "in_progress"}
		ready   = bead{ID: "e.2", Title: "B", Status: "open"}
		blocked = bead{ID: "e.3", Title: "C", Status: "open"}
		ask     = bead{ID: "e.4", Title: "Where?", Status: "open", Labels: []string{"needs-dk"}}
		sooner  = bead{ID: "e.6", Title: "E", Status: "deferred", DeferUntil: "2026-10-20T00:00:00Z"}
		iced    = bead{ID: "e.7", Title: "F", Status: "deferred"}
	)
	tests := []struct {
		name   string
		epic   bead
		total  int
		open   []bead
		ready  []bead
		want   string
		serves string
	}{
		{"no stage, one bead ready", goal, 3, []bead{ready}, []bead{ready}, "start e.2", "build"},
		{"goal written, still discover", goal, 0, nil, nil, "break the epic into beads", "plan"},
		{"no goal", bead{}, 0, nil, nil, "write the epic's goal", "discover"},
		{"no beads", goal, 0, nil, nil, "break the epic into beads", "plan"},
		{"finish claimed first", goal, 2, []bead{claimed, ready}, []bead{ready}, "continue e.1", "build"},
		{"start ready", goal, 2, []bead{ask, ready}, []bead{ask, ready}, "start e.2", "build"},
		{"ask dk", goal, 2, []bead{blocked, ask}, []bead{ask}, "ask dk e.4", "plan"},
		{"blocked", goal, 1, []bead{blocked}, nil, "blocked", "build"},
		{"blocked and deferred", goal, 2, []bead{blocked, sooner}, nil, "blocked", "build"},
		{"all deferred, none dated", goal, 6, []bead{iced}, nil, "wait for e.7", "build"},
		{"all closed, no Spec: line", goal, 3, nil, nil, "check the epic against its goal, open its requirements as a PR to SPEC.md for dk when SPEC.md does not hold them yet, then close it", "learn"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := state{epic: tt.epic, total: tt.total, open: tt.open, ready: tt.ready}
			got := s.next()
			if !strings.Contains(got.do, tt.want) || got.stage != tt.serves || got.why == "" {
				t.Errorf("next = %+v, want it to contain %q, serve %s and say why", got, tt.want, tt.serves)
			}
		})
	}
}

// A question in the epic's newest comment does not steer the step: the
// engine reads no words in comments (SPEC.md R24), so the report names the
// step it names with no comment.
func TestScenarioNextIgnoresQuestion(t *testing.T) {
	w := newWorld(t)
	epic, bead := w.epic()
	before, err := w.sdlc("")
	must(t, err)
	w.bd("comments", "add", epic, "handoff:\nwhere: PR 9 is open. Should the rule go?")
	after, err := w.sdlc("")
	must(t, err)
	want := "▶ Next (build): start " + bead
	if !strings.Contains(before, want) || !strings.Contains(after, want) {
		t.Errorf("want %q with and without the question; got\n%s\nthen\n%s", want, before, after)
	}
}

// The stage is the epic's, not one PR's: while an open bead has no PR the
// epic stays in build, whatever its PRs say; a closed bead counts as built,
// PR or not. With every open bead in a PR it is test, then ship once each
// PR is green and needs no dk review; build again when a bead is left
// without a PR, and learn when none is open. While GitHub cannot answer, an
// open bead counts as build.
func TestDue(t *testing.T) {
	var (
		goal    = bead{ID: "e", Description: "Goal: x. North Star measure: y"}
		a       = bead{ID: "e.1", Title: "A", Status: "in_progress"}
		b       = bead{ID: "e.2", Title: "B", Status: "open"}
		green   = []check{{Status: "COMPLETED", Conclusion: "SUCCESS"}}
		running = []check{{Status: "IN_PROGRESS"}}
		prA     = func(c []check) []pr { return []pr{{Number: 9, Branch: "e.1-a", Checks: c}} }
	)
	tests := []struct {
		name      string
		open      []bead
		prs       []pr
		prUnknown bool
		want      string
	}{
		{"green PR, a bead left to build", []bead{a, b}, prA(green), false, "build"},
		{"a closed bead had no PR, the open one is in a PR", []bead{a}, prA(running), false, "test"},
		{"every PR green", []bead{a}, prA(green), false, "ship"},
		{"green, changes requested", []bead{a}, []pr{{Number: 9, Branch: "e.1-a", Checks: green, ReviewDecision: "CHANGES_REQUESTED"}}, false, "test"},
		{"green, dk reviews", []bead{a}, []pr{{Number: 9, Branch: "e.1-a", Checks: green, Files: []file{{Path: "Makefile"}}}}, false, "test"},
		{"a bead lost its PR", []bead{a, b}, prA(running), false, "build"},
		{"merged, none left", nil, nil, false, "learn"},
		{"a PR for e.10 is not e.1's", []bead{a}, []pr{{Number: 9, Branch: "e.10-a", Checks: green}}, false, "build"},
		{"GitHub silent", []bead{a}, nil, true, "build"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := state{epic: goal, total: 2, open: tt.open, prs: tt.prs, prUnknown: tt.prUnknown}
			if got, why := s.due(); got != tt.want || why == "" {
				t.Errorf("due = %s (%q), want %s and why", got, why, tt.want)
			}
		})
	}
}

// An epic's beads count as merged when closed, in review when open with
// an open PR, and to build when open with none.
func TestCounts(t *testing.T) {
	open := []bead{{ID: "e.2"}, {ID: "e.3"}, {ID: "e.4"}}
	s := state{total: 4, open: open, prs: []pr{{Number: 9, Branch: "e.2-a"}, {Number: 10, Title: "feat: x (e.4)"}}}
	if m, r, b := s.counts(); m != 1 || r != 2 || b != 1 {
		t.Errorf("counts = %d merged, %d in review, %d to build; want 1, 2, 1", m, r, b)
	}
}

// A handoff splits at its own next, however it spells it.
func TestCutNext(t *testing.T) {
	for _, text := range []string{"handoff: built it; next: ship", "handoff: built it. Next: ship", "handoff: built it; NEXT: ship"} {
		if before, next := cutNext(text); before != "handoff: built it" || next != "ship" {
			t.Errorf("cutNext(%q) = %q, %q", text, before, next)
		}
	}
}

// Every sdlc skill a step names has its folder under skills/, so the banner
// never points at a recipe that is not there. A skill from another plugin
// is named by its plugin and not checked here.
func TestStepSkillsExist(t *testing.T) {
	src, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	named := regexp.MustCompile(`skill: "([^"]*)"`)
	n := 0
	for _, f := range src {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range named.FindAllStringSubmatch(string(data), -1) {
			n++
			plugin, name, ok := strings.Cut(m[1], ":")
			if !ok {
				t.Errorf("%s names skill %q without its plugin", f, m[1])
				continue
			}
			if plugin != "sdlc" {
				continue
			}
			if _, err := os.Stat(filepath.Join("..", "..", "skills", name, "SKILL.md")); err != nil {
				t.Errorf("%s names skill %q, but skills/%s/SKILL.md is missing", f, m[1], name)
			}
		}
	}
	if n == 0 {
		t.Error("no step names a skill")
	}
}

// With every open bead deferred, the step names the wait and its date, not
// a block: bd blocked lists nothing then.
func TestNextDeferred(t *testing.T) {
	s := state{epic: bead{Description: "Goal: x."}, total: 6, open: []bead{
		{ID: "e.7", Status: "deferred"},
		{ID: "e.5", Status: "deferred", DeferUntil: "2026-10-27T00:00:00Z"},
		{ID: "e.6", Status: "deferred", DeferUntil: "2026-10-20T00:00:00Z"},
	}}
	got := s.next()
	if !strings.Contains(got.do, "e.6") || !strings.Contains(got.why, "deferred until 2026-10-20") || strings.Contains(got.do+got.why, "blocked") {
		t.Errorf("next = %+v, want the wait for e.6 until 2026-10-20 and no block", got)
	}
}

// While the last check.yml run on main failed, the banner's next step is to
// fix main, naming the job that failed, ahead of the checkout's own; when gh
// cannot say, the step is what it was (epic sdlc-gtj, R31; NFR-6).
func TestMainRed(t *testing.T) {
	s := state{epic: bead{Description: "Goal: x."}, total: 1, open: []bead{{ID: "b-1", Title: "x"}}, ready: []bead{{ID: "b-1", Title: "x"}}}
	w := work{branch: "b-1-x", changed: 2}
	before := nextStep(s, true, w)
	bin := t.TempDir()
	fakeBins(t, bin, map[string]string{"gh": `case "$1 $2" in
"run list") echo '[{"databaseId":41,"conclusion":"failure"}]';;
"run view") [ "$3" = 41 ] && echo '{"jobs":[{"name":"lint","conclusion":"success"},{"name":"test","conclusion":"failure"}]}';;
esac`})
	s.red = mainRed(t.Context())
	if got := nextStep(s, true, w); got.do != "fix main: check.yml's job test failed on main" {
		t.Errorf("main red: got %+v", got)
	}
	for name, gh := range map[string]string{"gh fails": "exit 1", "main green": `echo '[{"databaseId":41,"conclusion":"success"}]'`, "no run": `echo '[]'`} {
		fakeBin(t, bin, "gh", gh)
		s.red = mainRed(t.Context())
		if got := nextStep(s, true, w); got != before {
			t.Errorf("%s: got %+v, want %+v", name, got, before)
		}
	}
}
