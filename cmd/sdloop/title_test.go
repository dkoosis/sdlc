package main

import "testing"

// A PR title needs a standard type, no scope, and 60 characters or fewer
// after the type.
func TestTitleFault(t *testing.T) {
	long := "docs: REVIEWERS.md is the one page on the review bots: cost, how each is asked, and its switch"
	for title, bad := range map[string]bool{
		"fix: banner shows the handoff after an epic closes":        false,
		"feat!: sdloop plugin loads three rules into every session": false,
		"banner shows the handoff":                                  true,
		"doc: SPEC.md replaces assignment.md":                       true,
		"feat(wrap): sdloop wrap writes the handoff":                true,
		long: true,
	} {
		if got := titleFault(title); (got != "") != bad {
			t.Errorf("titleFault(%q) = %q, want a fault: %v", title, got, bad)
		}
	}
}
