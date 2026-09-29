package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// The engine names the next step toward done from the epic's stage and its
// pieces, as bd reports them.
func TestNextStep(t *testing.T) {
	const (
		claimed = `{"id":"e.1","title":"A","status":"in_progress"}`
		readyB  = `{"id":"e.2","title":"B","status":"open"}`
		blocked = `{"id":"e.3","title":"C","status":"open"}`
		openQ   = `{"id":"e.4","title":"Where?","status":"open","labels":["needs-dk"]}`
		askQ    = "answer e.4"
		doB     = "do e.2"
	)
	tests := []struct {
		name, stage, children, ready, want string
	}{
		{"discover", discover, `[]`, `[]`, "write the epic's goal"},
		{"discover does ready work", discover, `[` + readyB + `]`, `[` + readyB + `]`, doB},
		{"plan asks the open question", plan, `[` + openQ + `]`, `[` + openQ + `]`, askQ},
		{"plan with nothing open", plan, `[]`, `[]`, "break the epic into settled pieces"},
		{"build finishes claimed work first", build, `[` + claimed + `,` + readyB + `]`, `[` + readyB + `]`, "continue e.1"},
		{"build starts ready work", build, `[` + readyB + `,` + openQ + `]`, `[` + openQ + `,` + readyB + `]`, doB},
		{"build waits on dk", build, `[` + blocked + `,` + openQ + `]`, `[` + openQ + `]`, askQ},
		{"build blocked", build, `[` + blocked + `]`, `[]`, "blocked"},
		{"build done", build, `[]`, `[]`, "move the epic to test"},
		{"test asks for a review", test, `[]`, `[]`, "someone who didn't build it"},
		{"test answers a finding", test, `[` + readyB + `]`, `[` + readyB + `]`, doB},
		{"test waits on dk", test, `[` + blocked + `,` + openQ + `]`, `[` + openQ + `]`, askQ},
		{"no stage", "", `[]`, `[]`, "has no stage"},
		{"stage without a rule", "ship", `[]`, `[]`, "decide the next step with dk"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var children, ready []bead
			if err := json.Unmarshal([]byte(tt.children), &children); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(tt.ready), &ready); err != nil {
				t.Fatal(err)
			}
			if got := assess(tt.stage, children, ready).Next; !strings.Contains(got, tt.want) {
				t.Errorf("next = %q, want it to contain %q", got, tt.want)
			}
		})
	}
}

// The banner shows the newest handoff, not stage moves or other notes.
func TestLastHandoff(t *testing.T) {
	comments := []comment{
		{Text: "handoff: old"},
		{Text: "handoff: newest"},
		{Text: "Plan → Build: pieces settled"},
	}
	if h, ok := lastHandoff(comments); !ok || h.Text != "handoff: newest" {
		t.Errorf("lastHandoff = %q, %v; want the newest handoff", h.Text, ok)
	}
	if _, ok := lastHandoff(comments[2:]); ok {
		t.Error("lastHandoff found a handoff among notes that have none")
	}
}
