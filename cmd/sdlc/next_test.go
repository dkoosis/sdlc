package main

import (
	"strings"
	"testing"
)

// The engine names the one next step from the epic and its beads.
func TestNext(t *testing.T) {
	var (
		goal    = bead{Description: "Goal: x"}
		claimed = bead{ID: "e.1", Title: "A", Status: "in_progress"}
		ready   = bead{ID: "e.2", Title: "B", Status: statusOpen}
		blocked = bead{ID: "e.3", Title: "C", Status: statusOpen}
		ask     = bead{ID: "e.4", Title: "Where?", Status: statusOpen, Labels: []string{"needs-dk"}}
	)
	tests := []struct {
		name  string
		epic  bead
		total int
		open  []bead
		ready []bead
		want  string
	}{
		{"no goal", bead{}, 0, nil, nil, "write the epic's goal"},
		{"no beads", goal, 0, nil, nil, "break the epic into beads"},
		{"finish claimed first", goal, 2, []bead{claimed, ready}, []bead{ready}, "continue e.1"},
		{"start ready", goal, 2, []bead{ask, ready}, []bead{ask, ready}, "start e.2"},
		{"ask dk", goal, 2, []bead{blocked, ask}, []bead{ask}, "ask dk e.4"},
		{"blocked", goal, 1, []bead{blocked}, nil, "blocked"},
		{"all closed", goal, 3, nil, nil, "check the epic against its goal"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := next(tt.epic, tt.total, tt.open, tt.ready); !strings.Contains(got, tt.want) {
				t.Errorf("next = %q, want it to contain %q", got, tt.want)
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
