package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/alecthomas/kong"
)

// --outcomes reads the PRs merged in its two 30-day windows by merge date: a
// PR merged 40 days ago, opened before 500 newer ones, counts in the 30
// before, though gh lists by creation and the fake keeps the first --limit
// of them (sdlc-ty5p).
func TestScenarioOutcomesReadsWindowsByMergeDate(t *testing.T) {
	w := newWorld(t)
	at := func(days int) string { return time.Now().AddDate(0, 0, -days).UTC().Format(time.RFC3339) }
	prs := make([]string, 0, 501)
	for i := range 500 {
		prs = append(prs, fmt.Sprintf(`{"number":%d,"title":"feat: n","baseRefName":"main","body":"","mergedAt":%q}`, 1000-i, at(1)))
	}
	prs = append(prs, `{"number":100,"title":"feat: old","baseRefName":"main","body":"","mergedAt":"`+at(40)+`"}`)
	w.write("gh/pr-list-merged", "["+strings.Join(prs, ",")+"]")
	out, err := w.sdlc("", "--outcomes")
	if err != nil || !strings.Contains(out, "500 of 500 PRs landed as meant in the last 30 days (0 reworked, 0 corrected by dk); 1 of 1 in the 30 before") {
		t.Errorf("want 500 PRs in the last 30 days and #100 in the 30 before: %v\n%s", err, out)
	}
	day := func(d int) string { return time.Now().AddDate(0, 0, -d).UTC().Format(time.DateOnly) }
	for _, q := range []string{"--search merged:>=" + day(30) + " ", "--search merged:" + day(60) + ".." + day(30) + " "} {
		if !strings.Contains(w.calls(), q) {
			t.Errorf("no search %q:\n%s", q, w.calls())
		}
	}
	// a window that fills GitHub's 1000 a search says it may be cut
	for i := range 500 {
		prs = append(prs, fmt.Sprintf(`{"number":%d,"title":"feat: n","baseRefName":"main","body":"","mergedAt":%q}`, 2000-i, at(1)))
	}
	w.write("gh/pr-list-merged", "["+strings.Join(prs, ",")+"]")
	if out, err := w.sdlc("", "--outcomes"); err != nil || !strings.Contains(out, "stop at GitHub's 1000 a search") {
		t.Errorf("a full window is not named: %v\n%s", err, out)
	}
}

// sdlc --outcomes prints rework and each North Star measure, however empty the history.
func TestScenarioOutcomes(t *testing.T) {
	w := newWorld(t)
	got, err := w.sdlc("", "--outcomes")
	if err != nil || !strings.Contains(got, "reworked within 30 days: 0 of the last 0\nnew-reviewer gate: open (0 of 0 reworked, limit 4)\n") || !strings.Contains(got, "North Star, lands as meant:") || !strings.Contains(got, "North Star, lead time for changes:") {
		t.Fatalf("got %v\n%s", err, got)
	}
	if strings.Contains(got, "proposed step taken") {
		t.Errorf("--outcomes still scores handoffs:\n%s", got)
	}
	// --outcomes after a command prints the outcomes and runs no command:
	// sdlc merge 1 --outcomes merges nothing (sdlc-84cp)
	after, err := w.sdlc("", "merge", "1", "--outcomes")
	if err != nil || !strings.Contains(after, "reworked within 30 days: 0 of the last 0") {
		t.Errorf("merge 1 --outcomes did not print the outcomes: %v\n%s", err, after)
	}
	if c := w.calls(); strings.Contains(c, "pr merge") || strings.Contains(c, "pr view 1") {
		t.Errorf("merge 1 --outcomes ran merge:\n%s", c)
	}
	// so do --outcomes' own flags, which mean nothing without it: merge 1
	// --readings prints the readings and merges nothing (sdlc-v2y3.44)
	for _, flag := range []string{"--readings", "--attention"} {
		after, err := w.sdlc("", "merge", "1", flag)
		if err != nil || !strings.Contains(after, "\tbin/sdlc --outcomes\t") {
			t.Errorf("merge 1 %s did not print the readings: %v\n%s", flag, err, after)
		}
		if c := w.calls(); strings.Contains(c, "pr merge") || strings.Contains(c, "pr view 1") {
			t.Errorf("merge 1 %s ran merge:\n%s", flag, c)
		}
	}
	// and so does every switch the shared flags gain: one only the report
	// reads, taken after a command and ignored, runs it (#800's --attention
	// merged PR 1; sdlc-v2y3.66). --hook alone must run the command it
	// follows: hooks.json runs sdlc --hook wip, --hook delegate and --hook lease.
	k, err := kong.New(&CLI{})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range k.Model.Flags {
		if f.IsBool() && f.Name != "help" && f.Name != "version" && f.Name != "hook" {
			if _, err := w.sdlc("", "merge", "1", "--"+f.Name); err != nil {
				t.Errorf("merge 1 --%s: %v", f.Name, err)
			}
			if c := w.calls(); strings.Contains(c, "pr merge") || strings.Contains(c, "pr view 1") {
				t.Errorf("merge 1 --%s ran merge, ignoring the flag:\n%s", f.Name, c)
			}
		}
	}
}

// --outcomes counts the beads the last merged PRs closed and what each cost
// to build and review, summed from every run the sweep recorded for it (builds,
// rebuilds and fix rounds); a bead with no run is left out of the cost and the
// line says how many have one (sdlc-rypz.9).
func TestScenarioOutcomesCost(t *testing.T) {
	w := newWorld(t)
	a := w.bd("create", "A", "--silent")
	b := w.bd("create", "B", "--silent")
	c := w.bd("create", "C", "--silent")
	run := func(bead, outcome, cost string) string {
		return `{"bead":"` + bead + `","outcome":"` + outcome + `","cost":` + cost + `,"time":"2026-11-01T00:00:00Z"}` + "\n"
	}
	w.write("state/sdlc/sweep/runs.jsonl",
		run(a, "limit", "1.00")+run(a, "done", "2.00")+run("pr-1", "done", "0.50")+ // A: a build, a rebuild and a fix round
			run(b, "done", "1.50")+
			run("other-9", "done", "9.00")) // another repo's bead: not named by a PR here
	merged := time.Now().Add(-time.Hour).Format(time.RFC3339)
	w.write("gh/pr-list-merged", `[{"number":3,"title":"feat: c","mergedAt":"`+merged+`","body":"Closes: `+c+`\n"},`+
		`{"number":2,"title":"feat: b","mergedAt":"`+merged+`","body":"Closes: `+b+`\n"},`+
		`{"number":1,"title":"feat: a","mergedAt":"`+merged+`","body":"Closes: `+a+`\n"}]`)
	got, err := w.sdlc("", "--outcomes")
	if err != nil {
		t.Fatalf("got %v\n%s", err, got)
	}
	for _, want := range []string{
		"merged beads: 3, closed by the last 3 merged PRs\n",
		"build plus review cost per merged bead: $2.50, over the 2 of 3 with a sweep log\n", // (3.50 + 1.50) / 2
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
}

// --outcomes reads lands without rescue: of three beads the sweep first
// started in the last 30 days, one merged, one was rescued and one is still
// open, so 1 of 3 (33%); a bead first started 40 days back counts nowhere
// (sdlc-4o2t.4).
func TestScenarioOutcomesLandsWithoutRescue(t *testing.T) {
	w := newWorld(t)
	merged := w.bd("create", "Merged", "--silent")
	saved := w.bd("create", "Saved", "--silent")
	open := w.bd("create", "Open", "--silent")
	old := w.bd("create", "Old", "--silent")
	for _, id := range []string{merged, saved} {
		w.bd("close", id, "--reason", "Merged as PR 1: x")
	}
	run := func(bead, outcome string, days int) string {
		at := time.Now().AddDate(0, 0, -days).Format(time.RFC3339)
		return `{"bead":"` + bead + `","outcome":"` + outcome + `","cost":1,"time":"` + at + `"}` + "\n"
	}
	w.write("state/sdlc/sweep/runs.jsonl", run(merged, "done", 2)+run(saved, "limit", 3)+run(saved, outcomeRescued, 2)+
		run(open, "failed", 1)+run(old, "done", 40)+run("pr-1", "done", 1))
	got, err := w.sdlc("", "--outcomes", "--readings")
	if err != nil || !strings.Contains(got, "lands without rescue (%)\t33\tup\t") {
		t.Errorf("--readings: %v\n%s", err, got)
	}
	got, err = w.sdlc("", "--outcomes")
	if want := "lands without rescue: 1 of 3 beads the sweep started in the last 30 days merged with no rescue (33%); rescued: " + saved + "\n"; err != nil || !strings.Contains(got, want) {
		t.Errorf("--outcomes: %v\n%s\nwant %q", err, got, want)
	}
}
