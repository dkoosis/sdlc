package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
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

// A session or agent working in a started bead's worktree keeps its lease
// live: each tool call's hook renews it, at most once a minute, so a long
// build is not read as abandoned (sdlc-dlq6).
func TestScenarioStartedBeadKeepsLease(t *testing.T) {
	w := newWorld(t)
	id := w.bd("create", "Long", "--silent")
	got, err := w.sdlc("", "start", id)
	_, dir, ok := strings.Cut(got, ", in ")
	dir, _, _ = strings.Cut(dir, "\n")
	if err != nil || !ok {
		t.Fatalf("start: %v\n%s", err, got)
	}
	lease := func() string {
		var bs []bead
		must(t, json.Unmarshal([]byte(w.bd("show", id, "--json")), &bs))
		return bs[0].LeaseUntil
	}
	before := lease()
	time.Sleep(1100 * time.Millisecond) // bd writes the lease to the second
	in, err := json.Marshal(map[string]string{"session_id": "s", "hook_event_name": "PreToolUse", "cwd": dir, "tool_name": "Bash"})
	must(t, err)
	if out, err := w.run(dir, string(in), sdlcBin, "--hook", "lease"); err != nil || out != "" {
		t.Fatalf("sdlc --hook lease: %v, printed %q", err, out)
	}
	if after := lease(); before == "" || after <= before {
		t.Errorf("the lease went from %q to %q on a tool call, want it moved on", before, after)
	}
}
