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
	)
	tests := []struct {
		name    string
		stage   string
		epic    bead
		total   int
		open    []bead
		ready   []bead
		handoff bool
		want    string
		serves  string
	}{
		{"no stage", "", goal, 0, nil, nil, false, "the epic has no stage: set it to plan", "plan"},
		{"goal written, still discover", "discover", goal, 0, nil, nil, false, "move the epic to plan", "plan"},
		{"beads made, still plan", "plan", goal, 2, []bead{ready}, []bead{ready}, false, "move the epic to build", "build"},
		{"all closed, still build", "build", goal, 3, nil, nil, false, "move the epic to learn", "learn"},
		{"bead reopened after learn", "learn", goal, 3, []bead{ready}, []bead{ready}, false, "move the epic to build", "build"},
		{"no goal", "discover", bead{}, 0, nil, nil, false, "write the epic's goal", "discover"},
		{"no beads", "plan", goal, 0, nil, nil, false, "break the epic into beads", "plan"},
		{"beads gone, still build", "build", goal, 0, nil, nil, false, "move the epic to plan", "plan"},
		{"finish claimed first", "build", goal, 2, []bead{claimed, ready}, []bead{ready}, false, "continue e.1", "build"},
		{"start ready", "build", goal, 2, []bead{ask, ready}, []bead{ask, ready}, false, "start e.2", "build"},
		{"ask dk", "build", goal, 2, []bead{blocked, ask}, []bead{ask}, false, "ask dk e.4", "plan"},
		{"blocked", "build", goal, 1, []bead{blocked}, nil, false, "blocked", "build"},
		{"all closed, no handoff", "learn", goal, 3, nil, nil, false, "leave a handoff", "learn"},
		{"all closed", "learn", goal, 3, nil, nil, true, "check the epic against its goal, then close it", "learn"},
		{"all closed, Spec: none", "learn", bead{Description: goal.Description + "\nSpec: none\n"}, 3, nil, nil, true, "check the epic against its goal, then close it", "learn"},
		{"all closed, a spec change", "learn", bead{Description: goal.Description + "\nSpec: adds R16, sweep\n"}, 3, nil, nil, true, "open its Spec: line as a PR to SPEC.md", "learn"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := state{stage: tt.stage, epic: tt.epic, total: tt.total, open: tt.open, ready: tt.ready, handoff: tt.handoff}
			got := s.next()
			if !strings.Contains(got.do, tt.want) || got.stage != tt.serves || got.why == "" {
				t.Errorf("next = %+v, want it to contain %q, serve %s and say why", got, tt.want, tt.serves)
			}
		})
	}
}

// A question in the epic's newest comment with no needs-dk bead open is the
// step: label it, so dk's count of what waits on him can see it.
func TestNextQuestion(t *testing.T) {
	var (
		ready    = bead{ID: "e.2", Title: "B", Status: "open"}
		ask      = bead{ID: "e.4", Title: "Where?", Status: "open", Labels: []string{"needs-dk"}}
		question = []comment{{Text: "a note"}, {Text: "handoff:\nwhere: PR 9 is open. Should the rule go?\nnext: e.2"}}
	)
	for _, tt := range []struct {
		name     string
		open     []bead
		comments []comment
		want     string
	}{
		{"a question, no needs-dk bead", []bead{ready}, question, "--parent e --labels needs-dk"},
		{"a question with its bead", []bead{ready, ask}, question, "start e.2"},
		{"an older question, answered since", []bead{ready}, append(question, comment{Text: "dk: yes."}), "start e.2"},
	} {
		s := state{stage: "build", epic: bead{ID: "e", Description: "Goal: x. North Star measure: y"}, total: 2, open: tt.open, ready: []bead{ready}, comments: tt.comments}
		if got := s.next(); !strings.Contains(got.do, tt.want) || got.why == "" {
			t.Errorf("%s: next = %+v, want %q", tt.name, got, tt.want)
		}
	}
}

// The stage is the epic's, not one PR's: while a bead has no PR the epic
// stays in build, whatever its PRs say. With every open bead in a PR it is
// test, then ship once each PR is green and needs no dk review; build again
// when a bead is left without a PR, and learn when none is open. While
// GitHub cannot answer, the stage holds.
func TestNextPR(t *testing.T) {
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
		stage     string
		open      []bead
		prs       []pr
		prUnknown bool
		want      string
		serves    string
	}{
		{"green PR, a bead left to build: no move", "build", []bead{a, b}, prA(green), false, "continue e.1", "build"},
		{"PR for every bead", "build", []bead{a}, prA(running), false, "move the epic to test", "test"},
		{"every PR green", "test", []bead{a}, prA(green), false, "move the epic to ship", "ship"},
		{"green, changes requested", "ship", []bead{a}, []pr{{Number: 9, Branch: "e.1-a", Checks: green, ReviewDecision: "CHANGES_REQUESTED"}}, false, "move the epic to test", "test"},
		{"green, dk reviews", "ship", []bead{a}, []pr{{Number: 9, Branch: "e.1-a", Checks: green, Files: []file{{Path: "Makefile"}}}}, false, "move the epic to test", "test"},
		{"a bead lost its PR", "test", []bead{a, b}, prA(running), false, "move the epic to build", "build"},
		{"merged, none left", "ship", nil, nil, false, "move the epic to learn", "learn"},
		{"a PR for e.10 is not e.1's", "build", []bead{a}, []pr{{Number: 9, Branch: "e.10-a", Checks: green}}, false, "continue e.1", "build"},
		{"GitHub silent", "test", []bead{a}, nil, true, "continue e.1", "build"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := state{stage: tt.stage, epic: goal, total: 2, open: tt.open, prs: tt.prs, prUnknown: tt.prUnknown}
			got := s.next()
			if !strings.Contains(got.do, tt.want) || got.stage != tt.serves || got.why == "" {
				t.Errorf("next = %+v, want it to contain %q, serve %s and say why", got, tt.want, tt.serves)
			}
		})
	}
}

// At a move into plan, build or learn, the step asks whether the epic still
// moves its North Star measure, and from build on whether its beads add up
// to its goal. A goal with no measure names one first.
func TestNextAligns(t *testing.T) {
	var (
		goal    = bead{Description: "Goal: x.\nNorth Star measure: fewer restatements. Today dk restates."}
		noMeas  = bead{Description: "Goal: x"}
		ready   = []bead{{ID: "e.1", Status: "open"}}
		running = []pr{{Number: 9, Branch: "e.1-a", Checks: []check{{Status: "IN_PROGRESS"}}}}
	)
	tests := []struct {
		name  string
		stage string
		epic  bead
		total int
		open  []bead
		prs   []pr
		want  string
		ask   []string
		noAsk []string
	}{
		{"into plan, no measure", "discover", noMeas, 0, nil, nil, "name the North Star measure", nil, nil},
		{"into build, no measure", "plan", noMeas, 1, ready, nil, "name the North Star measure", nil, nil},
		{"into plan", "discover", goal, 0, nil, nil, "move the epic to plan", []string{"still move the North Star measure: fewer restatements?"}, []string{"beads"}},
		{"into build", "plan", goal, 1, ready, nil, "move the epic to build", []string{"fewer restatements?", "beads add up"}, nil},
		{"into learn", "ship", goal, 1, nil, nil, "move the epic to learn", []string{"fewer restatements?", "beads add up"}, nil},
		{"into test: no question", "build", noMeas, 1, ready, running, "move the epic to test", nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := state{stage: tt.stage, epic: tt.epic, total: tt.total, open: tt.open, prs: tt.prs}
			got := s.next()
			if !strings.Contains(got.do, tt.want) || got.why == "" || (tt.ask == nil) != (got.ask == "") {
				t.Errorf("next = %+v, want it to contain %q and ask %v", got, tt.want, tt.ask)
			}
			for _, q := range tt.ask {
				if !strings.Contains(got.ask, q) {
					t.Errorf("ask = %q, want %q", got.ask, q)
				}
			}
			for _, q := range tt.noAsk {
				if strings.Contains(got.ask, q) {
					t.Errorf("ask = %q, want no %q", got.ask, q)
				}
			}
		})
	}
}

// The report shows the newest handoff, not other notes.
func TestLastHandoff(t *testing.T) {
	comments := []comment{{Text: "handoff: old"}, {Text: "handoff: newest"}, {Text: "a note"}}
	if h, ok := lastHandoff(comments); !ok || h.Text != "handoff: newest" {
		t.Errorf("lastHandoff = %q, %v; want the newest handoff", h.Text, ok)
	}
	if _, ok := lastHandoff(comments[2:]); ok {
		t.Error("lastHandoff found a handoff among notes that have none")
	}
}

// The engine's next is the only one shown, however the handoff spells it.
func TestWithoutNext(t *testing.T) {
	for _, text := range []string{"handoff: built it; next: ship", "handoff: built it. Next: ship", "handoff: built it; NEXT: ship"} {
		if got := withoutNext(text); got != "handoff: built it" {
			t.Errorf("withoutNext(%q) = %q", text, got)
		}
	}
}

// Every skill a step names has its folder under skills/, so the banner
// never points at a recipe that is not there.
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
			if _, err := os.Stat(filepath.Join("..", "..", "skills", m[1], "SKILL.md")); err != nil {
				t.Errorf("%s names skill %q, but skills/%s/SKILL.md is missing", f, m[1], m[1])
			}
		}
	}
	if n == 0 {
		t.Error("no step names a skill")
	}
}
