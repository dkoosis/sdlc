package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// benchGh stands in for gh: repo view prints the visibility in
// $WORLD/visibility, and fails with none. gh repo view --json visibility
// prints {"visibility":"PUBLIC"} as its docs show; the world cannot reach
// GitHub, so no contract test runs it against the real gh.
const benchGh = `case "$*" in "repo view --json visibility") [ -e "$WORLD/visibility" ] || exit 1; printf '{"visibility":"%s"}' "$(cat "$WORLD/visibility")";; *) exit 1;; esac`

// testBenchSh is the test bench a builder made: it prints its cases path,
// cases/, and scores the setup at $STATE by the score file there; it prints
// no number while the repo holds nonumber.
const testBenchSh = `[ -n "$CASES_PATH" ] && { echo cases/; exit 0; }
[ -e nonumber ] && { echo no score; exit 0; }
cat "${STATE:-.}/score"
`

// benchStates commits a setup scoring each of scores in the repo at app,
// the first dated 17 days ago, and is their commits.
func benchStates(w *world, app string, scores ...string) []string {
	commits := make([]string, 0, len(scores))
	for i, s := range scores {
		w.write(strings.TrimPrefix(app, w.dir+"/")+"/score", s+"\n")
		w.must(app, "git", "add", "score")
		args := []string{"commit", "-q", "-m", "setup " + s}
		if i == 0 {
			args = append(args, "--date", days(17)+"T12:00:00")
		}
		w.must(app, "git", args...)
		commits = append(commits, w.must(app, "git", "rev-parse", "HEAD"))
	}
	return commits
}

// benchEpicsIn is the epics labelled test-bench in the repo at dir, open or closed.
func benchEpicsIn(t *testing.T, w *world, dir string) []bead {
	t.Helper()
	var epics []bead
	must(t, json.Unmarshal([]byte(w.must(dir, "bd", "list", "--type", "epic", "--label", labelTestBench, "--all", "--json", "--limit", "0")), &epics))
	return epics
}

// childrenOf is the beads under epic in the repo at dir.
func childrenOf(t *testing.T, w *world, dir, epic string) []bead {
	t.Helper()
	var bs []bead
	must(t, json.Unmarshal([]byte(w.must(dir, "bd", "list", "--parent", epic, "--all", "--json", "--limit", "0")), &bs))
	return bs
}

// repairWorld is tournamentWorld whose offer precision test bench, sh
// tb.sh, is marked broken by tournament T-1's bet on #9, not held: its
// winner c4 scores 0.7 and its control c3 0.5. Bad state c1 scores 0.41
// and good c2 0.58. Its first run starts the repair epic; it returns the
// world, the repo, the epic, the bets file and the states.
func repairWorld(t *testing.T) (w *world, app, epic, bets string, c []string, health func(args ...string) string) {
	t.Helper()
	w, app, _, health = tournamentWorld(t)
	w.script("gh", benchGh)
	w.write("visibility", "PRIVATE")
	w.write("projects/dk/app/tb.sh", testBenchSh)
	c = benchStates(w, app, "0.41", "0.58", "0.5", "0.7")
	w.write("projects/dk/app/readings", "offer precision\t40\tup\t"+days(0)+"\tgit\tcat evidence\tsh tb.sh\n")
	w.write("state/sdlc/health/tournaments.tsv", app+"\tT-1\toffer precision\t"+c[2]+"\tclosed\n")
	bets = w.dir + "/state/sdlc/health/bets.tsv"
	w.write("state/sdlc/health/bets.tsv", app+"\tT-1\t#9\t"+days(30)+"\toffer precision\tup\tgit\t0.5\tover 0.6\t"+days(2)+"\t"+c[3]+"\t0.8\tnot held rv-1\n")
	out := health()
	epics := benchEpicsIn(t, w, app)
	if len(epics) != 1 {
		t.Fatalf("want one test bench epic, got %v:\n%s", epics, out)
	}
	epic = epics[0].ID
	if want := "dk/app: North Star: offer precision's test bench is marked broken; started " + epic + " to repair it.\n"; !strings.Contains(out, want) {
		t.Fatalf("no line %q:\n%s", want, out)
	}
	if m := epics[0].Metadata; m["winner"] != c[3] || m["control"] != c[2] {
		t.Errorf("the repair epic does not keep the reverted winner and the control: %v", m)
	}
	return w, app, epic, bets, c, health
}

// TestScenarioHealthBuildsBench: a worst measure with no test bench, or one
// marked broken, gets an epic and a first bead to build or repair it, with
// Bruce started on it, in place of a tournament, and one epic a measure;
// a later run accepts the test bench when it scores the named bad state
// worse than the good, and the reverted winner no better than the control,
// clearing the broken mark; it refuses one whose cases sit in a public repo
// unmarked (R66).
func TestScenarioHealthBuildsBench(t *testing.T) {
	w, app, _, health := tournamentWorld(t)
	w.script("gh", benchGh)
	w.write("projects/dk/app/readings", "offer precision\t40\tup\t"+days(0)+"\tgit\tcat evidence\t\n")
	out := health()
	epics := benchEpicsIn(t, w, app)
	if len(epics) != 1 {
		t.Fatalf("want one test bench epic, got %v:\n%s", epics, out)
	}
	epic := epics[0].ID
	for _, want := range []string{
		"dk/app: North Star: offer precision has no test bench; started " + epic + " to build one.\n",
		"dk/app: North Star: Bruce started on " + epic + " ($1.00).\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no line %q:\n%s", want, out)
		}
	}
	first := childrenOf(t, w, app, epic)
	if len(first) != 1 || !strings.Contains(first[0].Description, "bad=<commit>") || !strings.Contains(first[0].Description, "outside the repo") {
		t.Errorf("want one first bead asking for the cases, the held-back part and the two states, got %+v", first)
	}
	if len(tournamentEpics(t, w, app)) != 0 || exists(w.dir+"/first.prompt") {
		t.Errorf("a tournament started on a measure with no test bench:\n%s", out)
	}
	// no second epic on the measure while one is open
	if out := health(); !strings.Contains(out, "dk/app: North Star: no second test bench epic on offer precision: "+epic+" is open.\n") || len(benchEpicsIn(t, w, app)) != 1 {
		t.Errorf("a second run did not keep to one epic:\n%s", out)
	}

	// the builder's test bench: accepted when it scores bad worse than good
	w.write("projects/dk/app/tb.sh", testBenchSh)
	c := benchStates(w, app, "0.41", "0.58")
	w.write("projects/dk/app/readings", "offer precision\t40\tup\t"+days(0)+"\tgit\tcat evidence\tsh tb.sh\n")
	// named in the readings, its states not yet: the line says what the run waits for
	now := time.Now()
	next := time.Date(now.Year(), now.Month(), now.Day(), 22, 0, 0, 0, now.Location())
	for next.Weekday() != time.Sunday || !next.After(now) {
		next = next.AddDate(0, 0, 1)
	}
	waits := "its test bench is not yet accepted, " + epic + ", which the weekly run judges, not the nightly, next " + next.Format("01-02")
	if want := "dk/app: North Star: no tournament on offer precision: " + waits + ", once the epic names its bad and good states.\n"; !strings.Contains(out+health("--tournament-dollars", "0"), want) {
		t.Errorf("no line %q", want)
	}
	w.must(app, "bd", "update", epic, "--set-metadata", "bad="+c[0], "--set-metadata", "good="+c[1])
	w.write("visibility", "PUBLIC")
	out = health("--tournament-dollars", "0")
	if !strings.Contains(out, "dk/app: North Star: test bench for offer precision refused: its cases are in app, a public repo, and its epic does not mark them public.") {
		t.Errorf("a test bench with cases in a public repo was not refused:\n%s", out)
	}
	// the tournament it holds back says which run judges the bench, and when
	if want := "dk/app: North Star: no tournament on offer precision: " + waits + ".\n"; !strings.Contains(out, want) {
		t.Errorf("no line %q:\n%s", want, out)
	}
	w.write("visibility", "PRIVATE")
	out = health("--tournament-dollars", "0")
	if want := "dk/app: North Star: test bench for offer precision accepted: it scores the setup of " + days(17)[5:] + " at 0.41 and today's at 0.58.\n"; !strings.Contains(out, want) {
		t.Errorf("no line %q:\n%s", want, out)
	}
	if e := benchEpicsIn(t, w, app); len(e) != 1 || e[0].Status != statusClosed {
		t.Errorf("the accepted test bench's epic is not closed: %+v", e)
	}
	t.Run("repair", repairsBench)
}

// repairsBench: a repaired test bench that scores the
// reverted winner better than the control stays broken, with one bead
// saying which check failed; one that scores it no better is accepted and
// the broken mark cleared (R66).
func repairsBench(t *testing.T) {
	w, app, epic, bets, c, health := repairWorld(t)
	if len(tournamentEpics(t, w, app)) != 0 {
		t.Error("a tournament started on a test bench marked broken")
	}
	w.must(app, "bd", "update", epic, "--set-metadata", "bad="+c[0], "--set-metadata", "good="+c[1])
	out := health()
	if want := "North Star: test bench for offer precision not accepted: it scores the reverted winner " + c[3] + " at 0.7, better than the control " + c[2] + " at 0.5."; !strings.Contains(out, want) {
		t.Errorf("no line %q:\n%s", want, out)
	}
	health()
	var checks []bead
	kids := childrenOf(t, w, app, epic)
	for i := range kids {
		if b := kids[i]; strings.Contains(b.Title, "passes sdlc health's check") {
			checks = append(checks, b)
		}
	}
	if len(checks) != 1 || !strings.Contains(checks[0].Description, "the reverted winner") {
		t.Errorf("want one bead saying which check failed, got %+v", checks)
	}
	if row, _ := os.ReadFile(bets); !strings.HasSuffix(string(row), "\tnot held rv-1\n") {
		t.Errorf("the broken mark was cleared:\n%s", row)
	}
	// the repair: the winner now scores no better than the control
	w.must(app, "bd", "update", epic, "--set-metadata", "winner="+c[2])
	if out := health("--tournament-dollars", "0"); !strings.Contains(out, "North Star: test bench for offer precision accepted:") {
		t.Errorf("the repaired test bench was not accepted:\n%s", out)
	}
	if row, _ := os.ReadFile(bets); !strings.HasSuffix(string(row), "\trepaired rv-1\n") {
		t.Errorf("the broken mark was not cleared:\n%s", row)
	}
}

// TestScenarioHealthBuildsBenchFailsSafe: a gh call that fails, a test bench
// that prints no number and a named state that cannot be checked out each
// leave the test bench not accepted, the broken mark kept, and say why.
func TestScenarioHealthBuildsBenchFailsSafe(t *testing.T) {
	for _, tc := range []struct {
		name, why string
		set       func(w *world, app, epic string, c []string)
	}{
		{"gh fails", "gh did not say whether app is public", func(w *world, _, _ string, _ []string) { must(t, os.Remove(w.dir+"/visibility")) }},
		{"no number", "it printed no number for", func(w *world, _, _ string, _ []string) { w.write("projects/dk/app/nonumber", "") }},
		{"no control", "the reverted winner ", func(w *world, app, epic string, _ []string) {
			w.must(app, "bd", "update", epic, "--set-metadata", "control=")
		}},
		{"no checkout", "deadbeef cannot be checked out", func(w *world, app, epic string, _ []string) {
			w.must(app, "bd", "update", epic, "--set-metadata", "bad=deadbeef")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, app, epic, bets, c, health := repairWorld(t)
			w.must(app, "bd", "update", epic, "--set-metadata", "bad="+c[0], "--set-metadata", "good="+c[1], "--set-metadata", "winner="+c[2])
			tc.set(w, app, epic, c)
			out := health()
			if want := "North Star: test bench for offer precision not accepted: " + tc.why; !strings.Contains(out, want) {
				t.Errorf("no line %q:\n%s", want, out)
			}
			if row, _ := os.ReadFile(bets); !strings.HasSuffix(string(row), "\tnot held rv-1\n") {
				t.Errorf("the broken mark was cleared:\n%s", row)
			}
			if e := benchEpicsIn(t, w, app); len(e) != 1 || e[0].Status == statusClosed {
				t.Errorf("the epic closed: %+v", e)
			}
		})
	}
}
