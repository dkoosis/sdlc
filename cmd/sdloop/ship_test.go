package main

import "testing"

// The PR reads without its bead: the body carries the bead's Story and
// Acceptance Criteria and names it under Closes (R15).
func TestPRBody(t *testing.T) {
	b := bead{ID: "x-1", Description: "## Story\n\nAs a session, I ship with one call.", Acceptance: "ship refuses a bad title."}
	want := "What changed.\n\n---\n\n## Story\n\nAs a session, I ship with one call.\n\n## Acceptance criteria\n\nship refuses a bad title.\n\nCloses: x-1\n"
	if got := prBody("What changed.\n", []bead{b}); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := prBody("What changed.\n", nil); got != "What changed.\n" {
		t.Errorf("closes none: got %q", got)
	}
}
