package main

import (
	"slices"
	"testing"
)

// beadIDInProse reads whole bead IDs, a hyphenated prefix and a child number
// included, so a bead is not matched inside another's ID (sdlc-xotn).
func TestBeadIDInProse(t *testing.T) {
	for prose, want := range map[string][]string{
		"The second half of my-app-x1y2's goal.": {"my-app-x1y2"},
		"that sits in mn-41re.2, as planned":     {"mn-41re.2"},
		"(mn-y3ma) and sdlc-xotn.":               {"mn-y3ma", "sdlc-xotn"},
	} {
		if got := beadIDInProse.FindAllString(prose, -1); !slices.Equal(got, want) {
			t.Errorf("%q: got %q, want %q", prose, got, want)
		}
	}
}
