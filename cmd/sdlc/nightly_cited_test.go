package main

import "testing"

// citedClosed reads a closed bead's ID in a verdict only where the ID ends,
// so a closed x-1 is not read in x-1.2 or x-12 (sdlc-5lkt).
func TestCitedClosed(t *testing.T) {
	bs := []bead{{ID: "x-1", Status: statusClosed}, {ID: "x-2", Status: "open"}}
	for why, want := range map[string]string{
		"cut x-1, it serves none":     "x-1",
		"x-1.":                        "x-1",
		"x-1":                         "x-1",
		"cut x-1.2 instead":           "",
		"x-12 serves none":            "",
		"x-2 serves none of the goal": "",
		"x-12 and x-1 both":           "x-1",
	} {
		if got := citedClosed(why, bs); got != want {
			t.Errorf("citedClosed(%q) = %q, want %q", why, got, want)
		}
	}
}
