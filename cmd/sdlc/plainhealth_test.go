package main

import (
	"os"
	"regexp"
	"testing"
	"time"
)

// TestPlainHealth: from a week of mnemd's real readings and health log, the
// banner's health note is three plain sentences with no bead id, PR number
// or measure name; last night's sentence goes after two days; and a ledger
// gone stale gives the detailed note back.
func TestPlainHealth(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	must(t, os.MkdirAll(dir+"/sdlc/health", 0o755))
	for _, f := range []string{"readings.tsv", "log.tsv"} {
		data, err := os.ReadFile("testdata/plain-health/" + f)
		must(t, err)
		must(t, os.WriteFile(dir+"/sdlc/health/"+f, data, 0o600))
	}
	note := func(today string) string {
		t.Helper()
		now, _ := time.ParseInLocation(time.DateOnly, today, time.Local)
		notes := healthNotes("/r", nil, now)
		if len(notes) == 0 {
			return ""
		}
		return notes[0][0]
	}
	const week = "health: Search found the right note 68% of the time this week, 81% last week. " +
		"Of your corrections to Claude, 30% repeated an earlier one this week, 62% last week."
	if got, want := note("2026-11-25"), week+" Last night 4 experiments ran; none beat what we have."; got != want {
		t.Errorf("the note is\n%q, want\n%q", got, want)
	}
	if jargon := regexp.MustCompile(`\b[a-z]+-[a-z0-9]+(\.\d+)?\b|#\d+|hit@5|swing|tournament|variant`); jargon.MatchString(note("2026-11-25")) {
		t.Errorf("the note holds an id or measure name: %q", jargon.FindString(note("2026-11-25")))
	}
	if got := note("2026-11-28"); got != week {
		t.Errorf("three days on, the note is %q, want %q", got, week)
	}
	if got := note("2026-12-20"); regexp.MustCompile(`^health: `).MatchString(got) {
		t.Errorf("a stale ledger still gives the plain note: %q", got)
	}
}
