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
		{"all closed", "learn", goal, 3, nil, nil, true, "check the epic against its goal", "learn"},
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
