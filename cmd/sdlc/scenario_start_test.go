package main

import (
	"testing"
)

// sdlc start takes up a bead a sweep that has ended still claims
// (sdlc-i5kk.1).
func TestScenarioStartTakesEndedSweepsBead(t *testing.T) {
	w := newWorld(t)
	id := w.bd("create", "Left", "--silent")
	w.must(w.work, "env", "BEADS_ACTOR=sweep-999999", "bd", "update", id, "--claim")
	if got, err := w.sdlc("", "start", id); err != nil {
		t.Fatalf("start refused an ended sweep's bead: %v\n%s", err, got)
	}
}
