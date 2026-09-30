package main

import (
	"strings"
	"testing"
)

// The engine names the one next step from the epic and its beads, the
// stage it serves and why.
func TestNext(t *testing.T) {
	var (
		goal    = bead{Description: "Goal: x"}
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
		{"no goal", "build", bead{}, 0, nil, nil, false, "write the epic's goal", "discover"},
		{"no beads", "build", goal, 0, nil, nil, false, "break the epic into beads", "plan"},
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
