package main

import (
	"strings"
	"testing"
)

// A PR title needs a standard type, no scope, and 80 characters behind its
// type, as a bead's title has.
func TestTitleFault(t *testing.T) {
	for title, bad := range map[string]bool{
		"fix: banner shows the handoff after an epic closes":      false,
		"feat!: sdlc plugin loads three rules into every session": false,
		"banner shows the handoff":                                true,
		"doc: SPEC.md replaces assignment.md":                     true,
		"feat(wrap): sdlc wrap writes the handoff":                true,
		"feat: " + strings.Repeat("é", 80):                        false,
		"feat: " + strings.Repeat("é", 81):                        true,
	} {
		if got := titleFault(title); (got != "") != bad {
			t.Errorf("titleFault(%q) = %q, want a fault: %v", title, got, bad)
		}
	}
}
