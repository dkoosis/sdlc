package main

import "testing"

// A PR title needs a standard type and no scope.
func TestTitleFault(t *testing.T) {
	for title, bad := range map[string]bool{
		"fix: banner shows the handoff after an epic closes":        false,
		"feat!: sdloop plugin loads three rules into every session": false,
		"banner shows the handoff":                                  true,
		"doc: SPEC.md replaces assignment.md":                       true,
		"feat(wrap): sdloop wrap writes the handoff":                true,
	} {
		if got := titleFault(title); (got != "") != bad {
			t.Errorf("titleFault(%q) = %q, want a fault: %v", title, got, bad)
		}
	}
}
