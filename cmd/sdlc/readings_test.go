package main

import (
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// readingsWorld is a world whose projects/dk/<name> repos each have a
// Makefile whose northstar-readings target runs recipe, and the root.
func readingsWorld(t *testing.T, recipes map[string]string) (*world, string) {
	t.Helper()
	w := newWorld(t)
	root := w.dir + "/projects"
	for name, recipe := range recipes {
		dir := root + "/dk/" + name
		w.must(w.dir, "mkdir", "-p", dir)
		w.must(dir, "git", "init", "-q", "-b", "main")
		if recipe != "" {
			w.write("projects/dk/"+name+"/Makefile", "northstar-readings:\n\t@"+recipe+"\n")
		} else {
			w.write("projects/dk/"+name+"/Makefile", "check:\n\t@true\n")
		}
	}
	return w, root
}

// days is the date n days before today.
func days(n int) string { return time.Now().AddDate(0, 0, -n).Format(time.DateOnly) }

// starLine is a line of make northstar-readings, read today unless read is set.
func starLine(name, value, direction, read string) string {
	if read == "" {
		read = days(0)
	}
	return strings.Join([]string{name, value, direction, read, "git", "bin/sdlc --outcomes", ""}, "\t") + "\n"
}

// TestScenarioHealthReadings runs sdlc health over repos whose make
// northstar-readings prints their readings: each run appends them to the
// ledger, and each repo's line names its worst measure (R62). A reading not
// read, or read 15 days ago, is named and ranked with none, so the others
// are still ranked; two readings on different question sets are not
// compared; a repo with no target gets the skip line and no row;
// --dry-run keeps none. A row 6 days old, from a run the Mac slept through
// until Monday, is the week before, not the row 13 days old.
func TestScenarioHealthReadings(t *testing.T) {
	w, root := readingsWorld(t, map[string]string{
		"alpha": "cat readings", "beta": "cat readings", "gamma": "cat readings", "delta": "cat readings", "epsilon": "cat readings", "zeta": "cat readings", "eta": "cat readings", "nomake": "",
	})
	releases := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(releases.Close)
	w.write("projects/dk/alpha/readings", starLine("throughput", "12", "up", "")+starLine("cost", "$2.50", "down", "")+starLine("lands as meant (%)", "12244", "flat", ""))
	w.write("projects/dk/beta/readings", starLine("a", "5", "up", "")+starLine("b", "7", "up", days(15)))
	w.write("projects/dk/gamma/readings", starLine("throughput", "12", "up", "")+starLine("dk minutes per closed bead", "not read: no reader", "down", ""))
	w.write("projects/dk/delta/readings", starLine("throughput", "12", "up", "")+starLine("cost", "$2", "down", ""))
	w.write("projects/dk/epsilon/readings", starLine("throughput", "12", "up", ""))
	// a fall on changed questions is the bench's move, not the measure's
	w.write("projects/dk/zeta/readings", starLine("throughput", "12", "up", "")+starLine("hit@5", "0.5 set bbbbbbbb", "up", ""))
	w.write("projects/dk/eta/readings", starLine("throughput", "12", "up", ""))
	alpha, beta, delta, zeta, eta := root+"/dk/alpha", root+"/dk/beta", root+"/dk/delta", root+"/dk/zeta", root+"/dk/eta"
	var ledger strings.Builder
	for _, row := range []struct {
		dir     string
		ago     int
		name, v string
	}{
		{alpha, 9, "throughput", "10"}, {alpha, 9, "cost", "$3.00"}, {alpha, 28, "lands as meant (%)", "5491"},
		{alpha, 21, "lands as meant (%)", "5600"}, {alpha, 14, "lands as meant (%)", "5900"}, {alpha, 7, "lands as meant (%)", "6000"},
		{beta, 9, "a", "10"}, {beta, 9, "b", "7"},
		// an unread value is no figure: its "30 days" is not a reading of 30
		{delta, 9, "throughput", "not read: no session time in the last 30 days"}, {delta, 9, "cost", "$3"},
		{zeta, 9, "throughput", "10"}, {zeta, 9, "hit@5", "0.9 set aaaaaaaa"},
		{eta, 13, "throughput", "10"}, {eta, 6, "throughput", "20"},
	} {
		ledger.WriteString(days(row.ago) + "\t" + row.dir + "\t" + strings.TrimSuffix(starLine(row.name, row.v, "up", days(row.ago)), "\n") + "\n")
	}
	w.write("state/sdlc/health/readings.tsv", ledger.String())
	ledgerPath := w.dir + "/state/sdlc/health/readings.tsv"
	want := []string{
		"dk/alpha: North Star: 2 of 3 readings moving the right way; worst: lands as meant (%), 6000 to 12244; weekly swing 300.",
		"dk/beta: North Star: not read: b (last read " + days(15) + "); 0 of 1 readings moving the right way; worst: a, 10 to 5; weekly swing unknown.",
		"dk/gamma: North Star: not read: dk minutes per closed bead (no reader); no reading from 7 days before to compare with yet.",
		"dk/delta: North Star: every reading holds.",
		"dk/epsilon: North Star: no reading from 7 days before to compare with yet.",
		"dk/zeta: North Star: every reading holds.",
		"dk/eta: North Star: 0 of 1 readings moving the right way; worst: throughput, 20 to 12; weekly swing unknown.",
		"dk/nomake: North Star not read: no make northstar-readings.",
	}
	health := func(args ...string) string {
		t.Helper()
		out, err := w.run(w.work, "", sdlcBin, append([]string{"health", "--root", root, "--go-releases", releases.URL}, args...)...)
		if err != nil {
			t.Fatalf("sdlc health: %v\n%s", err, out)
		}
		for _, line := range want {
			if !strings.Contains(out, line+"\n") {
				t.Errorf("no line %q:\n%s", line, out)
			}
		}
		return out
	}
	health("--dry-run")
	if got, _ := os.ReadFile(ledgerPath); string(got) != ledger.String() {
		t.Errorf("--dry-run changed the ledger:\n%s", got)
	}
	health()
	rows := map[string]int{}
	for _, l := range readLines(ledgerPath) {
		if len(l) == 9 && l[0] == days(0) {
			rows[strings.TrimPrefix(l[1], root+"/dk/")]++
		}
	}
	if rows["alpha"] != 4 || rows["beta"] != 3 || rows["gamma"] != 3 || rows["delta"] != 3 || rows["epsilon"] != 2 || rows["zeta"] != 3 || rows["eta"] != 2 || rows["nomake"] != 1 { // each with its documents row
		t.Errorf("today's ledger rows by repo: %v", rows)
	}
	// a ledger with no header gains it once, above the rows it held, and the
	// next run reads past it
	if out, err := w.run(w.work, "", sdlcBin, "health", "--root", root, "--go-releases", releases.URL, "--dry-run"); err != nil || strings.Contains(out, "cannot be read") {
		t.Errorf("a ledger under its header is not read: %v\n%s", err, out)
	}
	got, _ := os.ReadFile(ledgerPath)
	head, rest, _ := strings.Cut(string(got), "\n")
	if !strings.HasPrefix(head, "# A weekly snapshot") || !strings.Contains(head, "bin/sdlc --outcomes") || strings.Count(string(got), "# A weekly") != 1 {
		t.Errorf("the ledger does not say once that it is a snapshot:\n%s", got)
	}
	if !strings.HasPrefix(rest, ledger.String()) {
		t.Errorf("the earlier rows were not kept:\n%s", got)
	}
}

// TestScenarioHealthCutsStalledLoop: a loop line whose measure did not move
// its way in 7 days files one bead naming the loop a candidate to cut, and a
// second run files no second; a loop whose measure moved, and a leading
// reading, file none and are never the worst measure (R62).
func TestScenarioHealthCutsStalledLoop(t *testing.T) {
	w, root := readingsWorld(t, map[string]string{})
	releases := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(releases.Close)
	dir := root + "/dk/app"
	w.must(w.dir, "mkdir", "-p", root+"/dk")
	w.must(w.dir, "cp", "-R", w.work, dir)
	w.write("projects/dk/app/Makefile", "northstar-readings:\n\t@cat readings\n")
	w.write("projects/dk/app/readings", starLine("hit@5", "0.8", "up", "")+starLine("loop: tend", "0.7", "up", "")+starLine("loop: learn", "0.3", "down", "")+starLine("lead: landed", "1", "up", "")+starLine("loop: stale", "0.7", "up", days(20)))
	var ledger strings.Builder
	for _, r := range [][2]string{{"hit@5", "0.7"}, {"loop: tend", "0.7"}, {"loop: learn", "0.5"}, {"lead: landed", "100"}, {"loop: stale", "0.7"}} {
		ledger.WriteString(days(8) + "\t" + dir + "\t" + strings.TrimSuffix(starLine(r[0], r[1], "up", days(8)), "\n") + "\n")
	}
	w.write("state/sdlc/health/readings.tsv", ledger.String())
	health := func() string {
		t.Helper()
		out, err := w.run(w.work, "", sdlcBin, "health", "--root", root, "--go-releases", releases.URL)
		if err != nil {
			t.Fatalf("sdlc health: %v\n%s", err, out)
		}
		return out
	}
	out := health()
	title := "The tend loop moves its measure in a week, or is cut"
	if !strings.Contains(out, "dk/app: North Star: every reading holds.\n") {
		t.Errorf("a loop or leading line was ranked as a measure:\n%s", out)
	}
	if !strings.Contains(out, "dk/app: North Star: the tend loop's measure did not move its way in 7 days (0.7 to 0.7): filed ") || strings.Contains(out, "learn loop") || strings.Contains(out, "stale loop") {
		t.Errorf("no cut bead for tend alone:\n%s", out)
	}
	if again := health(); !strings.Contains(again, "already open.") {
		t.Errorf("second run:\n%s", again)
	}
	if n := strings.Count(w.must(dir, "bd", "list", "--all", "--json", "--limit", "0"), title); n != 1 {
		t.Errorf("the loop was filed %d times", n)
	}
}

// TestScenarioHealthReadingsFailSafe: a target that exits non-zero, prints a
// line of five fields or runs past its time, or a ledger line it cannot
// read, appends no row for the repo, keeps the earlier rows, and its line
// says why.
func TestScenarioHealthReadingsFailSafe(t *testing.T) {
	tests := []struct{ name, recipe, want string }{
		{"exits", "echo no go toolchain >&2; exit 2", "North Star not read: make northstar-readings failed: exit status 2: no go toolchain."},
		{"five", "printf 'a\\t1\\tup\\t" + days(0) + "\\tgit\\n'", "North Star not read: make northstar-readings printed a line of 5 fields, not 7."},
		{"slow", "sleep 10", "North Star not read: make northstar-readings ran past 1s."},
		{"badledger", "cat readings", "North Star not read: line 3 of "},
	}
	recipes := map[string]string{}
	for _, tt := range tests {
		recipes[tt.name] = tt.recipe
	}
	w, root := readingsWorld(t, recipes)
	releases := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(releases.Close)
	w.write("projects/dk/badledger/readings", starLine("a", "1", "up", ""))
	earlier := days(7) + "\t" + root + "/dk/exits\t" + strings.TrimSuffix(starLine("a", "1", "up", days(7)), "\n") + "\n" +
		days(7) + "\t" + root + "/dk/badledger\ta\t1\n"
	w.write("state/sdlc/health/readings.tsv", earlier)
	out, err := w.run(w.work, "", sdlcBin, "health", "--root", root, "--go-releases", releases.URL, "--readings-timeout", "1s")
	if err != nil {
		t.Fatalf("sdlc health: %v\n%s", err, out)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !strings.Contains(out, "dk/"+tt.name+": "+tt.want) {
				t.Errorf("no line says %q:\n%s", tt.want, out)
			}
		})
	}
	got, _ := os.ReadFile(w.dir + "/state/sdlc/health/readings.tsv")
	kept := slices.DeleteFunc(strings.SplitAfter(string(got), "\n"), func(l string) bool { return strings.Contains(l, "\tdocuments hold: dead references\t") }) // read from the documents, not the target
	if strings.Join(kept, "") != ledgerHeader+earlier {
		t.Errorf("the ledger is not as it was:\n%s", got)
	}
}

// TestScenarioHealthReadsAgainAfterATimeout: a target that runs past its
// time is run once more; its answer is kept, and one that runs past it twice
// appends no row and is named as before (sdlc-5pl4).
func TestScenarioHealthReadsAgainAfterATimeout(t *testing.T) {
	w, root := readingsWorld(t, map[string]string{
		"once":   "test -f tried && cat readings || (touch tried; sleep 10)",
		"always": "echo run >>calls; sleep 10",
	})
	releases := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(releases.Close)
	w.write("projects/dk/once/readings", starLine("a", "1", "up", ""))
	out, err := w.run(w.work, "", sdlcBin, "health", "--root", root, "--go-releases", releases.URL, "--readings-timeout", "3s")
	if err != nil {
		t.Fatalf("sdlc health: %v\n%s", err, out)
	}
	if want := "dk/always: North Star not read: make northstar-readings ran past 3s."; !strings.Contains(out, want) {
		t.Errorf("no line says %q:\n%s", want, out)
	}
	if calls := readLines(root + "/dk/always/calls"); len(calls) != 2 {
		t.Errorf("the target that ran past its time twice ran %d times, want 2", len(calls))
	}
	got, _ := os.ReadFile(w.dir + "/state/sdlc/health/readings.tsv")
	if row := days(0) + "\t" + root + "/dk/once\t" + starLine("a", "1", "up", ""); !strings.Contains(string(got), row) {
		t.Errorf("the second run's row %q is not in the ledger:\n%s", row, got)
	}
	for line := range strings.SplitSeq(string(got), "\n") {
		if strings.Contains(line, "/dk/always\t") && !strings.Contains(line, "\tdocuments hold: dead references\t") { // read from the documents, not the target
			t.Errorf("a target past its time twice left a row: %q", line)
		}
	}
}

// TestScenarioHealthReadingWithNoDataIsNoFailure: a reading with no data yet
// is named in the weekly line but does not make the job fail; a reading
// whose source did not answer is read once more, and counts as the job's
// failure only when it fails again, or the second run fails (sdlc-0ldn).
func TestScenarioHealthReadingWithNoDataIsNoFailure(t *testing.T) {
	w, root := readingsWorld(t, map[string]string{
		"once":   "test -f tried && cat answered || (touch tried; cat timedout)",
		"always": "cat timedout",
		"broke":  "test -f tried && exit 2 || (touch tried; cat timedout)",
	})
	releases := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(releases.Close)
	noData := starLine("relapses", "not read: no held bet names a pattern", "down", "") + starLine("improvements held", "not read: no bet settled yet", "up", "")
	timedOut := starLine("repeat correction rate", "not read: trixi did not answer in 3 s", "down", "") + noData
	for _, repo := range []string{"once", "always", "broke"} {
		w.write("projects/dk/"+repo+"/timedout", timedOut)
	}
	w.write("projects/dk/once/answered", starLine("repeat correction rate", "0.12", "down", "")+noData)
	out, err := w.run(w.work, "", sdlcBin, "health", "--root", root, "--go-releases", releases.URL)
	if err != nil {
		t.Fatalf("sdlc health: %v\n%s", err, out)
	}
	if want := "dk/once: North Star: not read: relapses (no held bet names a pattern), improvements held (no bet settled yet); no reading from 7 days before to compare with yet.\n"; !strings.Contains(out, want) {
		t.Errorf("the reading that did not answer was not read again, or the no-data readings not named; want %q:\n%s", want, out)
	}
	if want := "dk/always: North Star: not read: repeat correction rate (trixi did not answer in 3 s), relapses"; !strings.Contains(out, want) {
		t.Errorf("a reading that failed twice was not named; want %q:\n%s", want, out)
	}
	if want := "dk/broke: North Star: not read: repeat correction rate (trixi did not answer in 3 s), relapses"; !strings.Contains(out, want) {
		t.Errorf("a retry that failed lost the first run's readings; want %q:\n%s", want, out)
	}
	var failed []string // the logged lines the job check counts as the job's failure
	for _, l := range readLines(w.dir + "/state/sdlc/health/log.tsv") {
		if len(l) == 3 && slices.ContainsFunc(jobFailMarks, func(m string) bool { return strings.Contains(l[2], m) }) {
			failed = append(failed, filepath.Base(l[1])+": "+l[2])
		}
	}
	slices.Sort(failed)
	if len(failed) != 2 || !strings.HasPrefix(failed[0], "always: North Star: not read: repeat correction rate") || !strings.HasPrefix(failed[1], "broke: North Star: not read: repeat correction rate") {
		t.Errorf("the job's failures are %q, want the two repos whose source failed and was not read again", failed)
	}
}

// TestScenarioHealthEpicProgress: the weekly run names each epic closed in
// the last 7 days beside the readings its measure line names, from the
// newest ledger reading on or before the day it started to now, and counts
// the PRs merged that week whose epic moved no measure. A limit is no
// epic's measure, so one that moved its way justifies no work (R92).
func TestScenarioHealthEpicProgress(t *testing.T) {
	w, root := readingsWorld(t, map[string]string{})
	releases := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(releases.Close)
	dir := root + "/dk/app"
	w.must(w.dir, "mkdir", "-p", root+"/dk")
	w.must(w.dir, "cp", "-R", w.work, dir)
	w.write("projects/dk/app/Makefile", "northstar-readings:\n\t@cat readings\n")
	w.write("projects/dk/app/readings", starLine("rework (%)", "10", "down", "")+starLine("dk's attention: minutes per closed bead", "4.1", "down", "")+starLine("dk's attention: replies that only confirmed (%)", "3", "down", "")+starLine("limit: cost", "4", "down", "")+starLine("limit: lead time for changes (hours)", "2", "down", ""))
	var ledger strings.Builder
	for _, r := range [][3]string{{"9", "rework (%)", "20"}, {"40", "rework (%)", "50"}, {"9", "limit: cost", "3"}, {"9", "limit: lead time for changes (hours)", "3"}, {"9", "dk's attention: minutes per closed bead", "6.2"}, {"9", "dk's attention: replies that only confirmed (%)", "3"}} {
		ago, _ := strconv.Atoi(r[0])
		ledger.WriteString(days(ago) + "\t" + dir + "\t" + strings.TrimSuffix(starLine(r[1], r[2], "down", days(ago)), "\n") + "\n")
	}
	w.write("state/sdlc/health/readings.tsv", ledger.String())
	epic := func(title, body string) (string, string) {
		id := w.must(dir, "bd", "create", title, "-t", "epic", "--description", body, "--silent")
		kid := w.must(dir, "bd", "create", "work on "+title, "--parent", id, "--silent")
		w.must(dir, "bd", "close", kid)
		w.must(dir, "bd", "close", id)
		return id, kid
	}
	rework, reworkKid := epic("Fewer fixes", "## Goal\n\nx\n\nNorth Star measure: rework, and lead time for changes")
	cost, costKid := epic("Cheaper builds", "## Goal\n\nx\n\nNorth Star measure: dk's attention, and cost")
	none, _ := epic("No measure", "## Goal\n\nx")
	faster, fasterKid := epic("Faster merges", "## Goal\n\nx\n\nNorth Star measure: lead time for changes, kept under its limit")
	w.write("gh/pr-list-merged", `[{"number":3,"body":"Closes: `+reworkKid+`"},{"number":2,"body":"Closes: `+costKid+`"},{"number":1,"body":"Closes: none"},{"number":4,"body":"Closes: `+none+`"},{"number":5,"body":"Closes: `+fasterKid+`"}]`)
	out, err := w.run(w.work, "", sdlcBin, "health", "--root", root, "--go-releases", releases.URL)
	if err != nil {
		t.Fatalf("sdlc health: %v\n%s", err, out)
	}
	for _, want := range []string{
		"dk/app: North Star: " + rework + " closed, named rework (%) 20 to 10, its way.\n",
		"dk/app: North Star: " + cost + " closed, named dk's attention: minutes per closed bead 6.2 to 4.1, its way; replies that only confirmed (%) 3 to 3, held.\n",
		"dk/app: North Star: " + none + " closed, names no measure health reads.\n",
		"dk/app: North Star: " + faster + " closed, names no measure health reads.\n",
		"dk/app: North Star: 2 of 4 PRs merged in the last 7 days went to epics that moved no measure.\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no line %q:\n%s", want, out)
		}
	}
}

// TestScenarioHealthBloatReading: sdlc health keeps, for each repo, the
// share of the week's merged PRs' added lines their simplify step cut; a repo whose merged PRs carry no simplify line keeps not read,
// a repo with no PR merged in the week, or no remote, keeps no row, a gh
// failure keeps not read on one line, and --dry-run keeps none
// (sdlc-4uqt.3). The reading is ranked with the repo's others, so health
// names it worst when it rose most against its direction (sdlc-4o2t.6).
// The fake gh's merged list per repo is
// $WORLD/gh/pr-list-merged-<repo>; merged-fails-<repo> is an injected fault.
func TestScenarioHealthBloatReading(t *testing.T) {
	w, root := readingsWorld(t, map[string]string{"cuts": "cat readings", "bare": "", "quiet": "", "earlier": "", "broken": "", "local": ""})
	for _, name := range []string{"cuts", "bare", "quiet", "earlier", "broken"} {
		w.must(root+"/dk/"+name, "git", "remote", "add", "origin", "https://github.com/dk/"+name+".git")
	}
	releases := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(releases.Close)
	at := func(ago int) string { return time.Now().AddDate(0, 0, -ago).UTC().Format(time.RFC3339) }
	body := func(cut, added int) string {
		return fmt.Sprintf("## Pre-push review\\n\\nsimplify opus, $0.41: cut %d of %d added lines\\n", cut, added)
	}
	w.write("gh/pr-list-merged-cuts", `[{"number":1,"mergedAt":"`+at(1)+`","body":"`+body(12, 184)+`"},`+
		`{"number":2,"mergedAt":"`+at(3)+`","body":"`+body(0, 16)+`"},`+
		`{"number":3,"mergedAt":"`+at(9)+`","body":"`+body(50, 50)+`"}]`) // the week before, not read
	// a simplify line quoted above the Pre-push review is an example, not the step's
	w.write("gh/pr-list-merged-bare", `[{"number":4,"mergedAt":"`+at(2)+`","body":"ship writes\nsimplify opus, $0.41: cut 9 of 10 added lines\n"}]`)
	w.write("gh/pr-list-merged-earlier", `[{"number":6,"mergedAt":"`+at(1)+`","body":"## Pre-push review\n\nsimplify opus: not run: claude timed out; cut 30 of 100 added lines on earlier runs\n"}]`)
	w.write("gh/pr-list-merged-local", `[{"number":7,"mergedAt":"`+at(1)+`","body":"`+body(1, 2)+`"}]`)
	w.write("gh/merged-fails-broken", "")
	w.write("gh/pr-list-merged-quiet", `[{"number":5,"mergedAt":"`+at(10)+`","body":"`+body(1, 10)+`"}]`)
	w.write("projects/dk/cuts/readings", starLine("throughput", "12", "up", ""))
	cuts := root + "/dk/cuts"
	w.write("state/sdlc/health/readings.tsv",
		days(9)+"\t"+cuts+"\t"+strings.TrimSuffix(starLine("throughput", "10", "up", days(9)), "\n")+"\n"+
			days(9)+"\t"+cuts+"\t"+strings.TrimSuffix(starLine("documents hold: dead references", "0", "down", days(9)), "\n")+"\n"+
			days(9)+"\t"+cuts+"\t"+strings.TrimSuffix(starLine("bloat (% of added lines cut)", "3", "down", days(9)), "\n")+"\n")
	ledger := w.dir + "/state/sdlc/health/readings.tsv"
	bloat := func() map[string]string {
		got := map[string]string{}
		for _, l := range readLines(ledger) {
			if len(l) == 9 && l[2] == "bloat (% of added lines cut)" && l[0] == days(0) {
				got[strings.TrimPrefix(l[1], root+"/dk/")] = l[3]
			}
		}
		return got
	}
	health := func(args ...string) string {
		t.Helper()
		out, err := w.run(w.work, "", sdlcBin, append([]string{"health", "--root", root, "--go-releases", releases.URL}, args...)...)
		if err != nil {
			t.Fatalf("sdlc health: %v\n%s", err, out)
		}
		return out
	}
	health("--dry-run")
	if got := bloat(); len(got) != 0 {
		t.Errorf("--dry-run kept bloat rows: %v", got)
	}
	out := health()
	if line := "dk/cuts: North Star: 2 of 3 readings moving the right way; worst: bloat (% of added lines cut), 3 to 6; weekly swing unknown.\n"; !strings.Contains(out, line) {
		t.Errorf("no line %q:\n%s", line, out)
	}
	want := map[string]string{"cuts": "6", "bare": "not read: no PR merged this week carries a simplify line", "earlier": "30",
		"broken": "not read: gh pr list --state merged --search merged:>=" + days(7) + " --limit 500 --json number,body,mergedAt: exit status 4: To get started with GitHub CLI, please run: gh auth login Alternatively, populate the GH_TOKEN"}
	if got := bloat(); !maps.Equal(got, want) {
		t.Errorf("bloat rows: %v, want %v", got, want)
	}
	// a bloat row alone is no North Star read: Monday's line names only
	// the repo with a target
	monday := time.Now()
	for monday.Weekday() != time.Monday {
		monday = monday.AddDate(0, 0, 1)
	}
	day, _ := w.run(w.work, "", sdlcBin, "health", "--day-line", monday.Format(time.DateOnly))
	if !strings.Contains(day, "cuts North Star: ") || strings.Contains(day, "bare North Star") || strings.Contains(day, "earlier North Star") {
		t.Errorf("Monday's line:\n%s", day)
	}
}

// TestScenarioHealthDeadReferences: each health run counts the references in
// a repo's documents to a path, an sdlc command or flag, or a rule number
// that no longer exists, keeps the count as "documents hold: dead
// references" and each one in the repo's evidence file, and ranks the row
// with the repo's other readings (sdlc-4o2t.5). A placeholder, a glob, a
// URL, a bare file name and a line naming another repo's SPEC count none,
// and a skill's exemplar and assets are not read (sdlc-ism0.6); a repo with no SPEC
// counts no R-number; a repo with no target still gets the row.
func TestScenarioHealthDeadReferences(t *testing.T) {
	w, root := readingsWorld(t, map[string]string{"docs": "cat readings", "specs": "", "broken": "exit 2", "sdlc": ""}) // sdlc, so "sdlc SPEC" names a repo
	releases := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(releases.Close)
	w.write("projects/dk/docs/readings", starLine("throughput", "12", "up", ""))
	w.write("projects/dk/docs/docs/kept.md", "kept\n")
	w.write("projects/dk/docs/README.md", "# docs\n\n"+
		"See `docs/kept.md` and [the layout](docs/kept.md#top).\n"+
		"The old map was `docs/layout.md`.\n"+
		"Skip review with `sdlc ship --no-review`, or ship with `sdlc ship --commit <file>`.\n"+
		"Not paths: `<file>.md`, `skills/*.md`, `$HOME/x.md`, [site](https://example.com/gone.md).\n"+
		"R12 is no rule here: this repo has no SPEC.\n"+
		"Not sdlc's: `mnemd-refine answers --filer sdlc --clear`; a top-level flag first: `sdlc --vault v health --dry-run`; a second command: `sdlc status; sdlc health --dry-run`.\n"+
		"Go, not paths: `./...`, `docs/...`, `docs/llm.Client`, `docs/review.Reviewer.Run`.\n"+
		"Written at runtime, so no paths: `garden.jsonl`, [meta](meta.json).\n")
	w.write("projects/dk/docs/skills/x/references/exemplar.md", "Another repo's `docs/index.go`.\n")
	w.write("projects/dk/docs/skills/x/assets/template.md", "Fill in `docs/yours.md`.\n")
	w.write("projects/dk/docs/skills/x/SKILL.md", "In a repo with `docs/voice.md`, write in that voice.\nReview the words in\na repo with\n`docs/words.md`; the engine never writes `docs/voice.md` or `docs/words.md`.\n") // optional files
	w.write("projects/dk/specs/SPEC.md", "**R1.** A rule.\n")
	w.write("projects/dk/specs/docs/kept.md", "kept\n")
	w.write("projects/dk/specs/CLAUDE.md", "In a repo with `docs/voice.md`, read `docs/voice.md`, not `docs/voise.md` or [the voice](docs/voice.md).\n") // a mistyped path and a link still count
	w.write("projects/dk/specs/REVIEWERS.md", "```\nIn a repo with `docs/voice.md`\n```\nRead `docs/voice.md`.\n")                                       // optional only in the document that says so, outside a fence
	w.write("projects/dk/specs/spec/sub/more.md", "**R2.** A nested rule.\n")
	w.write("projects/dk/specs/AGENTS.md", "R1 holds; R12 does not.\nsdlc SPEC R61 is another repo's.\nRun `sdlc nosuch`.\nSee SPEC.md R13 and R2, and `./missing.md`, `./gone.tsx`.\nPer SPEC R14; `sdlc status | sdlc ship --gone`.\n")
	alpha := root + "/dk/docs"
	w.write("state/sdlc/health/readings.tsv",
		days(9)+"\t"+alpha+"\t"+strings.TrimSuffix(starLine("throughput", "10", "up", days(9)), "\n")+"\n"+
			days(9)+"\t"+alpha+"\t"+strings.TrimSuffix(starLine("documents hold: dead references", "0", "down", days(9)), "\n")+"\n")
	ledger := w.dir + "/state/sdlc/health/readings.tsv"
	evidence := func(repo string) string { return w.dir + "/state/sdlc/health/documents/" + repo + ".txt" }
	health := func(args ...string) string {
		t.Helper()
		out, err := w.run(w.work, "", sdlcBin, append([]string{"health", "--root", root, "--go-releases", releases.URL}, args...)...)
		if err != nil {
			t.Fatalf("sdlc health: %v\n%s", err, out)
		}
		return out
	}
	rows := func() map[string][]string {
		got := map[string][]string{}
		for _, l := range readLines(ledger) {
			if len(l) == 9 && l[0] == days(0) && l[2] == "documents hold: dead references" {
				got[strings.TrimPrefix(l[1], root+"/dk/")] = l[3:]
			}
		}
		return got
	}
	health("--dry-run")
	if got := rows(); len(got) != 0 {
		t.Errorf("--dry-run kept rows: %v", got)
	}
	if _, err := os.Stat(evidence("docs")); err == nil {
		t.Error("--dry-run wrote the evidence file")
	}
	out := health()
	got := rows()
	if r := got["docs"]; len(r) != 6 || r[0] != "2" || r[1] != "down" || r[3] != "repo documents" || r[4] != evidence("docs") {
		t.Errorf("docs row: %v", r)
	}
	if r := got["specs"]; len(r) != 6 || r[0] != "10" {
		t.Errorf("specs row, a repo with no target: %v", r)
	}
	for repo, want := range map[string]string{
		"docs": "README.md:4: `docs/layout.md`: no such file\nREADME.md:5: `sdlc ship --no-review`: sdlc ship has no --no-review flag\n",
		"specs": "AGENTS.md:1: R12: no rule R12 in SPEC.md or spec/\nAGENTS.md:3: `sdlc nosuch`: sdlc has no nosuch command\nAGENTS.md:4: `./missing.md`: no such file\nAGENTS.md:4: `./gone.tsx`: no such file\nAGENTS.md:4: R13: no rule R13 in SPEC.md or spec/\nAGENTS.md:5: `sdlc ship --gone`: sdlc ship has no --gone flag\nAGENTS.md:5: R14: no rule R14 in SPEC.md or spec/\n" +
			"CLAUDE.md:1: `docs/voise.md`: no such file\nCLAUDE.md:1: `docs/voice.md`: no such file\nREVIEWERS.md:4: `docs/voice.md`: no such file\n",
	} {
		if b, _ := os.ReadFile(evidence(repo)); string(b) != want {
			t.Errorf("%s evidence:\n%s\nwant:\n%s", repo, b, want)
		}
	}
	if line := "dk/docs: North Star: 1 of 2 readings moving the right way; worst: documents hold: dead references, 0 to 2; weekly swing unknown.\n"; !strings.Contains(out, line) {
		t.Errorf("no line %q:\n%s", line, out)
	}
	// a documents row alone is no North Star read: Monday's line names
	// neither the repo with no target nor the one whose target failed
	monday := time.Now()
	for monday.Weekday() != time.Monday {
		monday = monday.AddDate(0, 0, 1)
	}
	day, _ := w.run(w.work, "", sdlcBin, "health", "--day-line", monday.Format(time.DateOnly))
	if !strings.Contains(day, "docs North Star: ") || strings.Contains(day, "specs North Star") || strings.Contains(day, "broken North Star") {
		t.Errorf("Monday's line:\n%s", day)
	}
}
