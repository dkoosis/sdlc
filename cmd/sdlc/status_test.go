package main

import (
	"slices"
	"testing"
)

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

// A held epic's line names a question filed under its held child, since the
// child's own line is skipped (PR #1045 review).
func TestHeldLinesQuestionUnderHeldChild(t *testing.T) {
	all := []bead{
		{ID: "e", Title: "Epic", Status: "open", Type: typeEpic, Labels: []string{hold}},
		{ID: "c", Title: "Child", Status: "open", Parent: "e", Labels: []string{hold}},
		{ID: "q", Title: "Which one?", Status: "open", Parent: "c", Labels: []string{"needs-dk"}},
	}
	got := heldLines(all, nil, "")
	want := []string{"held: e Epic: labelled hold until dk closes q Which one?"}
	if !slices.Equal(got, want) {
		t.Errorf("heldLines = %q, want %q", got, want)
	}
}
