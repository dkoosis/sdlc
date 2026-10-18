package main

import (
	"strings"
	"testing"
)

// The PR reads without its bead: the body holds each of the bead's
// acceptance clauses word for word, in any shape, and names the beads under
// Closes, where merge reads them (R15, R25).
func TestPRBody(t *testing.T) {
	b := bead{ID: "x-1", Acceptance: "ship refuses a bad title.\n- ship pushes the branch.\n"}
	body := "Ship checks titles.\n\nMeets R25.\n\n- [x] ship refuses a bad title. `TestTitleFault`\n- [ ] ship pushes the branch.\n"
	got, err := prBody(body, []bead{b, {ID: "x-2"}})
	if want := body + "\nCloses: x-1\nCloses: x-2\n"; err != nil || got != want || strings.Join(closes(got), " ") != "x-1 x-2" {
		t.Errorf("got %q, %v; want %q", got, err, want)
	}
	_, err = prBody("Ship checks titles.\n\n- [x] ship refuses a bad title.\n", []bead{b})
	if err == nil || !strings.Contains(err.Error(), "x-1") || !strings.Contains(err.Error(), "ship pushes the branch.") {
		t.Errorf("a missing clause: got %v, want a refusal naming the bead and the clause", err)
	}
	if got, err := prBody("What changed.\n", nil); err != nil || got != "What changed.\n" {
		t.Errorf("no bead closed: got %q, %v; want the body, unrefused", got, err)
	}
}
