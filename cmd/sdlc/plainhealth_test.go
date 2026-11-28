package main

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestPlainHealth: from a week of mnemd's real readings and health log, the
// banner's health note is three plain sentences with no bead id, PR number
// or measure name; a night that failed says so; last night's sentence goes
// after two days; and a ledger
// gone stale gives the detailed note back. A hit rate read on a changed
// question set says so in place of a comparison; on the same set, or with
// no set word, it compares.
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
	const repeat = "Of your corrections to Claude last week, 30% repeated an earlier one, 62% the week before."
	const week = "health: Search found the right note on 68% of the test questions last week, 81% the week before. " + repeat
	if got, want := note("2026-11-25"), week+" Last night 4 experiments ran; none beat what we have."; got != want {
		t.Errorf("the note is\n%q, want\n%q", got, want)
	}
	if jargon := regexp.MustCompile(`\b[a-z]+-[a-z0-9]+(\.\d+)?\b|#\d+|hit@5|swing|tournament|variant`); jargon.MatchString(note("2026-11-25")) {
		t.Errorf("the note holds an id or measure name: %q", jargon.FindString(note("2026-11-25")))
	}
	if got := note("2026-11-28"); got != week {
		t.Errorf("three days on, the note is %q, want %q", got, week)
	}
	readings, err := os.ReadFile(dir + "/sdlc/health/readings.tsv")
	must(t, err)
	for _, c := range []struct{ was, now, want string }{
		{"0.740 set 3fa2c1d0", "0.819 set 9b07e4aa", "Search found the right note on 82% of the test questions last week; the questions changed since the week before, so there is no comparison."},
		{"0.740 set 3fa2c1d0", "0.819 set 3fa2c1d0", "Search found the right note on 82% of the test questions last week, 74% the week before."},
	} {
		sets := strings.Replace(string(readings), "vault top-5 hit rate\t0.808", "vault top-5 hit rate\t"+c.was, 1)
		sets = strings.Replace(sets, "vault top-5 hit rate\t0.680", "vault top-5 hit rate\t"+c.now, 1)
		must(t, os.WriteFile(dir+"/sdlc/health/readings.tsv", []byte(sets), 0o600))
		if got, want := note("2026-11-28"), "health: "+c.want+" "+repeat; got != want {
			t.Errorf("with hit rates %q then %q, the note is\n%q, want\n%q", c.was, c.now, got, want)
		}
	}
	must(t, os.WriteFile(dir+"/sdlc/health/readings.tsv", readings, 0o600))
	logged, err := os.ReadFile(dir + "/sdlc/health/log.tsv")
	must(t, err)
	before := strings.Join(slices.DeleteFunc(strings.Split(string(logged), "\n"), func(l string) bool { return strings.HasPrefix(l, "2026-11-25") }), "\n")
	must(t, os.WriteFile(dir+"/sdlc/health/log.tsv", []byte(before), 0o600))
	if got, want := note("2026-11-24"), week+" Last night no experiment ran; sdlc status -v says why."; got != want {
		t.Errorf("after a night that failed, the note is %q, want %q", got, want)
	}
	bare := strings.Replace(before, "no tournament on offer precision: mnemd did not answer", "no tournament: tournaments: unexpected EOF", 1)
	must(t, os.WriteFile(dir+"/sdlc/health/log.tsv", []byte(bare), 0o600))
	if got, want := note("2026-11-24"), week+" Last night no experiment ran; sdlc status -v says why."; got != want {
		t.Errorf("after a night the tournament step stopped early, the note is %q, want %q", got, want)
	}
	running := regexp.MustCompile(`no tournament on offer precision: .*`).ReplaceAllString(before, "no tournament: t-1 on offer precision is still running.")
	must(t, os.WriteFile(dir+"/sdlc/health/log.tsv", []byte(running), 0o600))
	if got, want := note("2026-11-24"), week+" Last night's experiments were still being built."; got != want {
		t.Errorf("while a tournament runs, the note is %q, want %q", got, want)
	}
	must(t, os.WriteFile(dir+"/sdlc/health/log.tsv", []byte(before+"\n2026-11-30\t/r\tNorth Star: not read: the target failed\n"), 0o600))
	if got := note("2026-11-30"); strings.HasPrefix(got, "health: ") {
		t.Errorf("a weekly run that read nothing still gives last week's figures: %q", got)
	}
	if got := note("2026-12-20"); regexp.MustCompile(`^health: `).MatchString(got) {
		t.Errorf("a stale ledger still gives the plain note: %q", got)
	}
}
