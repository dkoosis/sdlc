package main

import "testing"

// A close reason that only begins with the letters of a not-built word
// still posts a result (#1008's pre-push review).
func TestDroppedNeedsTheWholeWord(t *testing.T) {
	for r, want := range map[string]bool{
		"Dropped the unused index":       false,
		"Duplicated the export path":     false,
		"dropped: the store moved":       true,
		"duplicate of ex-e.7":            true,
		"split into ex-e.16 and ex-e.17": true,
	} {
		if got := dropped.MatchString(r); got != want {
			t.Errorf("dropped(%q) = %v, want %v", r, got, want)
		}
	}
}
