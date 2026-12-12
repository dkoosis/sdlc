package main

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// betGh stands in for gh: PR 1052 merged two days ago at head h1052. gh's
// pr view prints the fields --json names, as its own docs show; the world
// cannot reach GitHub, so no contract test runs it against the real gh.
func betGh(merged time.Time) string {
	return `case "$*" in "pr view 1052 --json state,mergedAt,headRefOid,baseRefName") echo '{"state":"MERGED","mergedAt":"` + merged.UTC().Format(time.RFC3339) + `","headRefOid":"h1052","baseRefName":"main"}'; exit;; esac; exit 1`
}

// betWorld is tournamentWorld with a closed tournament whose winner shipped
// #1052 with a held-back score of 0.74, merged two days ago; offer precision
// reads 0.66 against a weekly swing of 0.03, and vault hit@5 0.8 with a swing
// of 0. Its first run places the bet; then the bet's day is moved to today
// and the readings are set to now. It returns the world, the repo, the
// tournament's epic, the bets file and a run of sdlc health.
func betWorld(t *testing.T, now string) (w *world, app, epic, bets string, health func(args ...string) string) {
	t.Helper()
	w, app, _, health = tournamentWorld(t)
	merged := time.Now().AddDate(0, 0, -2)
	w.script("gh", betGh(merged))
	epic = w.must(app, "bd", "create", "Tournament: offer precision moves up", "-t", "epic", "--labels", "tournament", "--silent")
	w.write("state/sdlc/health/tournaments.tsv", app+"\t"+epic+"\toffer precision\tabc123\tclosed\tv-1\tv-1-branch\twon #1052 "+days(2)+" 0.74\tv-2\tv-2-branch\tlost\n")
	betReadings(w, app)
	bets = w.dir + "/state/sdlc/health/bets.tsv"
	check := time.Now().AddDate(0, 0, 5).Format(time.DateOnly)

	out := health()
	if want := "dk/app: North Star: bet on #1052 placed: offer precision, live 0.66, expected over 0.69, read on " + check + ".\n"; !strings.Contains(out, want) {
		t.Fatalf("no line %q:\n%s", want, out)
	}
	row, _ := os.ReadFile(bets)
	if want := app + "\t" + epic + "\t#1052\t" + days(2) + "\toffer precision\tup\tgit\t0.66\tover 0.69\t" + check + "\th1052\t0.74\topen\tvault hit@5=0.8\n"; string(row) != want {
		t.Fatalf("the bet's row:\n%q\nwant\n%q", row, want)
	}
	var shown []struct {
		Metadata map[string]string `json:"metadata"`
	}
	must(t, json.Unmarshal([]byte(w.must(app, "bd", "show", epic, "--json")), &shown))
	if len(shown) != 1 || !strings.Contains(shown[0].Metadata["bet"], `"check":"`+check+`"`) || !strings.Contains(shown[0].Metadata["bet"], `"expected":"over 0.69"`) {
		t.Errorf("the bet was not copied to the epic's metadata: %+v", shown)
	}
	if want := "dk/app: North Star: no tournament on offer precision: the bet on #1052 is unsettled until " + check + ".\n"; !strings.Contains(out, want) {
		t.Errorf("a tournament was not refused with a bet unsettled; no line %q:\n%s", want, out)
	}
	// dk edits the metadata; the row is the bet, and the next run reads it
	w.must(app, "bd", "update", epic, "--set-metadata", `bet={"check":"2020-01-01"}`)
	if out := health(); strings.Contains(out, "bet on #1052 placed") || strings.Contains(out, "bet on #1052 not") {
		t.Errorf("the run read the edited metadata, not the row:\n%s", out)
	}
	if again, _ := os.ReadFile(bets); !bytes.Equal(again, row) {
		t.Fatalf("the row changed:\n%s", again)
	}
	// 26 days on: its day has come
	w.write("state/sdlc/health/bets.tsv", strings.Replace(string(row), "\t"+check+"\t", "\t"+days(0)+"\t", 1))
	w.write("projects/dk/app/readings", now)
	return w, app, epic, bets, health
}

// betReadings has offer precision read 0.66 in the repo app against a weekly
// swing of 0.03, and vault hit@5 0.8 with a swing of 0.
func betReadings(w *world, app string) {
	w.write("projects/dk/app/readings", "offer precision\t0.66\tup\t"+days(0)+"\tgit\tcat evidence\tsh bench.sh\nvault hit@5\t0.8\tup\t"+days(0)+"\tgit\t\t\n")
	var ledger strings.Builder
	for i, d := range []int{30, 23, 16, 9} {
		offer := []string{"0.69", "0.66"}[i%2]
		ledger.WriteString(days(d) + "\t" + app + "\toffer precision\t" + offer + "\tup\t" + days(d) + "\tgit\tcat evidence\tsh bench.sh\n")
		ledger.WriteString(days(d) + "\t" + app + "\tvault hit@5\t0.8\tup\t" + days(d) + "\tgit\t\t\n")
	}
	w.write("state/sdlc/health/readings.tsv", ledger.String())
}

// revertBeads is the beads titled as #1052's revert, open or closed, by status.
func revertBeads(t *testing.T, w *world, app string) []bead {
	t.Helper()
	var all, found []bead
	must(t, json.Unmarshal([]byte(w.must(app, "bd", "list", "--all", "--json", "--limit", "0")), &all))
	for i := range all {
		if b := all[i]; b.Title == "Revert #1052: the live offer precision reading contradicts its tournament win" {
			found = append(found, b)
		}
	}
	return found
}

// readingsNow is the repo's readings: offer precision at offer with its
// direction, and vault hit@5 at vault.
func readingsNow(offer, direction, vault string) string {
	return "offer precision\t" + offer + "\t" + direction + "\t" + days(0) + "\tgit\tcat evidence\tsh bench.sh\nvault hit@5\t" + vault + "\tup\t" + days(0) + "\tgit\t\t\n"
}

// TestScenarioHealthSettlesBet: when a tournament's winner merges, health
// writes its bet as a row and copies it to the epic's bet metadata, read
// 7 days later; dk's edit to the metadata changes nothing, and no tournament
// starts while it is unsettled (R65, R63). On its day the bet is held, or not
// held, which files one revert bead under the health epic and marks the
// test bench broken; a measure whose direction changed settles nothing and
// asks dk once.
func TestScenarioHealthSettlesBet(t *testing.T) {
	shipped := time.Now().AddDate(0, 0, -2).Format("01-02")
	head := days(0) + " measurement: bet "
	t.Run("held", func(t *testing.T) {
		w, app, epic, bets, health := betWorld(t, readingsNow("0.72", "up", "0.8"))
		out := health()
		if !strings.Contains(out, "dk/app: North Star: bet on #1052 held: offer precision read 0.72, expected over 0.69.\n") {
			t.Errorf("no held line:\n%s", out)
		}
		want := head + "held. #1052 shipped " + shipped + ". offer precision, live: expected over 0.69, read 0.72. No other measure moved against its direction past its swing."
		if c := epicComments(t, w, app, epic); len(c) != 1 || c[0] != want {
			t.Errorf("the epic's comments: %q\nwant %q", c, want)
		}
		if row, _ := os.ReadFile(bets); !strings.Contains(string(row), "\t0.74\theld\t") || len(revertBeads(t, w, app)) != 0 {
			t.Errorf("the row is not held, or a revert was filed:\n%s", row)
		}
	})
	t.Run("held with another measure not read", func(t *testing.T) {
		w, app, epic, _, health := betWorld(t, readingsNow("0.72", "up", "not read: no vault"))
		health()
		want := head + "held. #1052 shipped " + shipped + ". offer precision, live: expected over 0.69, read 0.72. No other measure moved against its direction past its swing. vault hit@5 was not checked: it is not read."
		if c := epicComments(t, w, app, epic); len(c) != 1 || c[0] != want {
			t.Errorf("the epic's comments: %q\nwant %q", c, want)
		}
	})
	for _, tt := range []struct{ name, now, past string }{
		{"not held", readingsNow("0.66", "up", "0.8"), ""},
		{"another measure past its swing", readingsNow("0.72", "up", "0.7"), " vault hit@5 fell to 0.7 from 0.8, past its swing of 0."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w, app, epic, bets, health := betWorld(t, tt.now)
			out := health()
			reverts := revertBeads(t, w, app)
			if len(reverts) != 1 || reverts[0].Status == statusClosed {
				t.Fatalf("want one open revert bead, got %+v:\n%s", reverts, out)
			}
			revert := reverts[0]
			healthEpic, _, _, err := healthEpicIn(t.Context(), app)
			if err != nil || revert.Parent != healthEpic {
				t.Errorf("the revert bead is not under the health epic %s: %+v %v", healthEpic, revert, err)
			}
			read := strings.Fields(tt.now)[2]
			want := head + "not held. #1052 shipped " + shipped + ". offer precision, live: expected over 0.69, read " + read + "." + tt.past + " The test bench scored it 0.74, so the test bench is marked broken. Revert: " + revert.ID + "."
			if c := epicComments(t, w, app, epic); len(c) != 1 || c[0] != want {
				t.Errorf("the epic's comments: %q\nwant %q", c, want)
			}
			if row, _ := os.ReadFile(bets); !strings.Contains(string(row), "\th1052\t0.74\tnot held "+revert.ID+"\t") {
				t.Errorf("the row does not mark the test bench broken, with the winner's commit kept:\n%s", row)
			}
			out = health()
			if n := len(revertBeads(t, w, app)); n != 1 || len(epicComments(t, w, app, epic)) != 1 {
				t.Errorf("a second run filed a second revert or comment: %d reverts", n)
			}
			if !strings.Contains(out, "dk/app: North Star: no tournament on offer precision: its test bench is marked broken: the bet on #1052 did not hold.\n") && tt.name == "not held" {
				t.Errorf("a tournament was not refused on the broken test bench:\n%s", out)
			}
		})
	}
	t.Run("questions changed", func(t *testing.T) {
		w, app, epic, bets, health := betWorld(t, readingsNow("0.72 set bbbbbbbb", "up", "0.8"))
		row, _ := os.ReadFile(bets)
		w.write("state/sdlc/health/bets.tsv", strings.Replace(string(row), "\tgit\t0.66\t", "\tgit\t0.66 set aaaaaaaa\t", 1))
		out := health()
		if want := "dk/app: North Star: bet on #1052 not settled: offer precision was read only on other questions than at the merge.\n"; !strings.Contains(out, want) {
			t.Errorf("no line %q:\n%s", want, out)
		}
		if c := epicComments(t, w, app, epic); len(c) != 0 {
			t.Errorf("a bet was settled across a change of questions: %q", c)
		}
		row, _ = os.ReadFile(bets)
		if !strings.Contains(string(row), "\topen") || len(revertBeads(t, w, app)) != 0 {
			t.Errorf("the row:\n%s", row)
		}
		// past its grace days with no reading on the same questions: not read, and said so
		w.write("state/sdlc/health/bets.tsv", strings.Replace(string(row), "\t"+days(0)+"\t", "\t"+days(20)+"\t", 1))
		health()
		want := head + "not read. #1052 shipped " + shipped + ". offer precision was read only on other questions than at the merge in the 14 days past " + days(20) + ", so nothing is reverted."
		if c := epicComments(t, w, app, epic); len(c) != 1 || c[0] != want || len(revertBeads(t, w, app)) != 0 {
			t.Errorf("the epic's comments: %q\nwant %q", c, want)
		}
	})
	t.Run("direction changed", func(t *testing.T) {
		w, app, epic, bets, health := betWorld(t, readingsNow("0.72", "down", "0.8"))
		title := "offer precision changed its direction under " + epic + "'s bet: keep the change?"
		asked := func() []bead {
			var all, found []bead
			must(t, json.Unmarshal([]byte(w.must(app, "bd", "list", "--all", "--json", "--limit", "0")), &all))
			for i := range all {
				if all[i].Title == title {
					found = append(found, all[i])
				}
			}
			return found
		}
		// the row write fails after dk is asked: the next run asks no second time
		dir := w.dir + "/state/sdlc/health"
		must(t, os.Chmod(dir, 0o500))
		out := health()
		must(t, os.Chmod(dir, 0o755))
		if !strings.Contains(out, "Its row was not written") {
			t.Errorf("the row write did not fail:\n%s", out)
		}
		health()
		a := asked()
		if len(a) != 1 || !strings.Contains(strings.Join(a[0].Labels, ","), "needs-dk") {
			t.Errorf("want one needs-dk bead titled %q, got %+v:\n%s", title, a, out)
		}
		if c := epicComments(t, w, app, epic); len(c) != 0 {
			t.Errorf("a bet was settled though its measure's direction changed: %q", c)
		}
		if row, _ := os.ReadFile(bets); !strings.Contains(string(row), "\tneeds-dk ") || len(revertBeads(t, w, app)) != 0 {
			t.Errorf("the row:\n%s", row)
		}
		if len(a) != 1 {
			return
		}
		// dk answers: the bet is set aside, and no longer holds the repo's tournaments
		w.must(app, "bd", "close", a[0].ID)
		if out := health(); !strings.Contains(out, "dk/app: North Star: bet on #1052 set aside: dk answered "+a[0].ID+".\n") {
			t.Errorf("the answered bet was not set aside:\n%s", out)
		}
		if row, _ := os.ReadFile(bets); !strings.Contains(string(row), "\tset aside\t") || len(revertBeads(t, w, app)) != 0 {
			t.Errorf("the row:\n%s", row)
		}
	})
}

// TestScenarioHealthBetUnmerged: a shipped winner whose PR has not merged
// carries its bet, so no tournament starts in its repo (R63); one whose PR
// closed unmerged has its bet voided, and --dry-run writes no row.
func TestScenarioHealthBetUnmerged(t *testing.T) {
	w, app, _, health := tournamentWorld(t)
	w.script("gh", `case "$*" in "pr view 1052 "*) echo '{"state":"OPEN","mergedAt":null,"headRefOid":"h1052"}'; exit;; esac; exit 1`)
	w.write("state/sdlc/health/tournaments.tsv", app+"\tap-1\toffer precision\tabc123\tclosed\tv-1\tv-1-branch\twon #1052 "+days(2)+" 0.74\n")
	if out := health(); !strings.Contains(out, "dk/app: North Star: no tournament on offer precision: the bet on #1052 is unsettled: its PR has not merged.\n") {
		t.Errorf("a tournament was not refused with a winner unmerged:\n%s", out)
	}
	// its PR closes unmerged: --dry-run writes nothing; a run voids the bet
	w.script("gh", `case "$*" in "pr view 1052 "*) echo '{"state":"CLOSED","mergedAt":null,"headRefOid":"h1052"}'; exit;; esac; exit 1`)
	bets := w.dir + "/state/sdlc/health/bets.tsv"
	if out := health("--dry-run"); !strings.Contains(out, "dk/app: North Star: would void the bet on #1052: its PR closed unmerged.\n") || exists(bets) {
		t.Errorf("--dry-run wrote the void bet, or did not say it would:\n%s", out)
	}
	if out := health(); !strings.Contains(out, "dk/app: North Star: bet on #1052 void: its PR closed unmerged.\n") || strings.Contains(out, "is unsettled") {
		t.Errorf("the closed PR's bet was not voided:\n%s", out)
	}
}

// TestScenarioHealthSettlesBetFailsSafe: a reading not read, a bd comment
// that fails, a missing epic and a bets file it cannot read each leave the
// bet unsettled, nothing reverted and the test bench not marked, and say why.
func TestScenarioHealthSettlesBetFailsSafe(t *testing.T) {
	for _, tt := range []struct {
		name, now string
		setup     func(w *world, app, epic string)
		want      string
	}{
		{"not read", readingsNow("not read: no sessions", "up", "0.8"), nil, "bet on #1052 not settled: offer precision is not read: no sessions.\n"},
		// the real bd cannot be made to fail a write on cue
		{"comment fails", readingsNow("0.66", "up", "0.8"), func(w *world, _, _ string) {
			w.script("bd", `case "$*" in "comments add"*measurement*) echo "bd: database is locked" >&2; exit 1;; esac; PATH=${PATH#"$WORLD/bin:"} exec bd "$@"`)
		}, "bet on #1052 not settled: its measurement was not written, so nothing is reverted: "},
		{"missing epic", readingsNow("0.66", "up", "0.8"), func(w *world, app, epic string) {
			w.must(app, "bd", "delete", epic, "--force")
		}, "bet on #1052 not settled: its epic "},
		{"unreadable", readingsNow("0.66", "up", "0.8"), func(w *world, _, _ string) {
			w.write("state/sdlc/health/bets.tsv", "not a row\n")
		}, "no bet placed or settled: line 1 of "},
		{"cannot open", readingsNow("0.66", "up", "0.8"), func(w *world, _, _ string) {
			must(t, os.Chmod(w.dir+"/state/sdlc/health/bets.tsv", 0))
		}, "no bet placed or settled: open "},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w, app, epic, bets, health := betWorld(t, tt.now)
			was, _ := os.ReadFile(bets)
			must(t, os.WriteFile(bets+".was", was, 0o600))
			if tt.setup != nil {
				tt.setup(w, app, epic)
			}
			if tt.name == "cannot open" {
				t.Cleanup(func() { _ = os.Chmod(bets, 0o600) })
			}
			before, _ := os.ReadFile(bets)
			out := health()
			if tt.name == "cannot open" {
				// the file it could not open is not written over
				before, _ = os.ReadFile(bets + ".was")
				must(t, os.Chmod(bets, 0o600))
			}
			if !strings.Contains(out, "dk/app: North Star: "+tt.want) {
				t.Errorf("no line %q:\n%s", tt.want, out)
			}
			if after, _ := os.ReadFile(bets); !bytes.Equal(after, before) {
				t.Errorf("the bet's row changed:\n%s", after)
			}
			for _, b := range revertBeads(t, w, app) {
				if b.Status != statusClosed {
					t.Errorf("a revert bead is left open: %+v", b)
				}
			}
			if tt.name != "missing epic" {
				w.script("bd", `PATH=${PATH#"$WORLD/bin:"} exec bd "$@"`)
				if c := epicComments(t, w, app, epic); len(c) != 0 {
					t.Errorf("a measurement was written: %q", c)
				}
			}
		})
	}
}

// TestBetBlocksItsMeasure: an unsettled bet, or a winner whose PR has not
// merged, stops a tournament on its own measure and on no other measure of
// the repo; a bet not held marks only its own test bench broken (R65).
func TestBetBlocksItsMeasure(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	must(t, os.MkdirAll(dir+"/sdlc/health", 0o755))
	bet := func(pr, measure, state string) string {
		return "/r\te-" + pr + "\t#" + pr + "\t2026-11-01\t" + measure + "\tup\tgit\t0.6\tover 0.6\t2026-11-29\th\t0.7\t" + state + "\n"
	}
	must(t, os.WriteFile(betsFile(), []byte(bet("1", "offer precision", betOpen)+bet("2", "miss rate", betNotHeld+" r-1")), 0o600))
	must(t, os.WriteFile(tournamentsFile(), []byte("/r\te-3\tcapture latency\tabc\tclosed\tv-1\tv-1-b\twon #3 2026-11-20 0.9\n"), 0o600))
	for measure, want := range map[string]string{
		"offer precision": "the bet on #1 is unsettled until 2026-11-29",
		"miss rate":       "its test bench is marked broken: the bet on #2 did not hold",
		"capture latency": "the bet on #3 is unsettled: its PR has not merged",
		"vault hit@5":     "",
	} {
		if got := betBlocks(t.Context(), dir, "/r", measure); got != want {
			t.Errorf("betBlocks(%q) = %q, want %q", measure, got, want)
		}
	}
	if got := betBlocks(t.Context(), dir, "/other", "offer precision"); got != "" {
		t.Errorf("a bet in another repo blocks: %q", got)
	}
}

// TestScenarioHealthBetsHandMergedWinner: a winner sdlc ship refused whose
// PR is open has no bet placed yet but stops a tournament on its measure,
// as a shipped winner's does (R63), a merged PR that only names its bead
// counting for nothing, and once its PR merges by hand into main, and not
// into another branch, it gets a bet row as a shipped winner does, with no
// held-back score, which its row does not keep (R65, sdlc-3jha). The fake
// gh answers handPR's two lists in the shape TestBeadPRContract holds to
// GitHub, and pr view as betGh does.
func TestScenarioHealthBetsHandMergedWinner(t *testing.T) {
	w, app, _, health := tournamentWorld(t)
	merged := time.Now().AddDate(0, 0, -2)
	mergedAt := `"` + merged.UTC().Format(time.RFC3339) + `"`
	// the winner's PR, and a merged one that only names its bead, as its
	// ship bead's PR may: the second is another's
	list := func(state, at string) {
		w.write("gh/list", `[{"number":1099,"state":"MERGED","mergedAt":`+mergedAt+`,"title":"Winner v-1 ships as one PR","headRefName":"x-9-other","baseRefName":"main","body":""},`+
			`{"number":1052,"state":"`+state+`","mergedAt":`+at+`,"title":"a winner","headRefName":"v-1-branch","baseRefName":"main","body":""}]`)
	}
	gh := `case "$1 $2" in "pr list") case "$*" in *v-1*) cat "$WORLD/gh/list";; *) echo '[]';; esac; exit 0;; esac
` + betGh(merged)
	w.script("gh", strings.Replace(gh, `"baseRefName":"main"`, `"baseRefName":"staging"`, 1))
	epic := w.must(app, "bd", "create", "Tournament: offer precision moves up", "-t", "epic", "--labels", "tournament", "--silent")
	w.write("state/sdlc/health/tournaments.tsv", app+"\t"+epic+"\toffer precision\tabc123\tclosed\tv-1\tv-1-branch\tunshipped: sdlc: not shipped: the title has 108 characters\tv-2\tv-2-branch\tlost\n")
	betReadings(w, app)
	bets := w.dir + "/state/sdlc/health/bets.tsv"

	list(prOpen, "null")
	if out := health(); strings.Contains(out, "bet on #1052 placed") || exists(bets) {
		t.Errorf("a bet was placed while the refused winner's PR is open:\n%s", out)
	} else if !strings.Contains(out, "dk/app: North Star: no tournament on offer precision: the bet on #1052 is unsettled: its PR has not merged.\n") {
		t.Errorf("a tournament was not refused with the refused winner's PR open:\n%s", out)
	}
	list(prMerged, mergedAt)
	// pr view still says it merged into staging: the change is not on trial
	if out := health(); exists(bets) || !strings.Contains(out, "dk/app: North Star: bet on #1052 not placed: its PR merged into staging, not main.\n") {
		t.Errorf("a bet on a PR merged off main:\n%s", out)
	}
	w.script("gh", gh)
	out := health()
	check := time.Now().AddDate(0, 0, 5).Format(time.DateOnly)
	if want := "dk/app: North Star: bet on #1052 placed: offer precision, live 0.66, expected over 0.69, read on " + check + ".\n"; !strings.Contains(out, want) {
		t.Errorf("no line %q:\n%s", want, out)
	}
	row, _ := os.ReadFile(bets)
	if want := app + "\t" + epic + "\t#1052\t" + days(2) + "\toffer precision\tup\tgit\t0.66\tover 0.69\t" + check + "\th1052\t\topen\tvault hit@5=0.8\n"; string(row) != want {
		t.Errorf("the bet's row:\n%q\nwant\n%q", row, want)
	}
}
