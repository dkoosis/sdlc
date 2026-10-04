package main

import "testing"

// Merge closes only the beads on a Closes line (TestPRBody: those ship named).
func TestCloses(t *testing.T) {
	if got := closes("no beads here; Closes: x mid-line"); got != nil {
		t.Errorf("closes(no Closes line) = %q", got)
	}
}
