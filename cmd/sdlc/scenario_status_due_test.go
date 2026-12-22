package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// pinClock pins the clock of the sdlc w runs to one second before a midnight
// UTC, and is that time: the test dates its beads from it, so no run's result
// hangs on when it runs (sdlc-26uv). The day is long past, so an sdlc that
// reads the real clock fails the test, and bd's own stamps, which are real,
// never read as older than the pin.
func pinClock(w *world) time.Time {
	at := time.Date(2026, 1, 15, 23, 59, 59, 0, time.UTC).Local()
	w.env = append(w.env, "SDLC_NOW="+at.Format(time.RFC3339))
	return at
}

// sdlc status --due lists, oldest first and across every repo under
// ~/Projects/*/*, each bet whose date has passed or comes within 2 days and
// each stalled bead; a repo whose bd does not answer in time (30 s, which
// the test sets to 3 s) prints as not read and the rest still print, and a
// repo whose bd is slow but answers in 30 s is read (sdlc-jg91.8). --count prints the past-due bets and
// stalled beads as one number. A stalled bead whose PR merged, in this
// repo or another, and has no work on its branch since, is listed as owed a
// close, not as stalled (sdlc-e2rp). It reads bd's fields, never a bead's words
// (R24, R99, R100, sdlc-jg91.1).
func TestStatusDue(t *testing.T) {
	w := newWorld(t)
	now := pinClock(w)
	if got, err := w.sdlc("", "status", "--due"); err != nil || got != "Nothing is due." {
		t.Fatalf("with no repos: %v\n%s", err, got)
	}
	app := w.dir + "/Projects/dk/app"
	w.must(w.dir, "mkdir", "-p", w.dir+"/Projects/dk")
	w.must(w.dir, "cp", "-R", bdTemplate, app)
	w.must(app, "git", "remote", "add", "origin", w.dir+"/origin.git") // so GitHub is asked for its PRs
	// a repo whose bd hangs: an injected fault, which the real bd cannot raise
	w.must(w.dir, "mkdir", "-p", w.dir+"/Projects/dk/slow/.git", w.dir+"/Projects/dk/slow/.beads")
	realBd, err := exec.LookPath("bd")
	must(t, err)
	w.script("bd", `case "$*" in *"/slow "*) exec sleep 10;; esac
exec `+realBd+` "$@"`)

	day := func(d int) string { return now.AddDate(0, 0, d).Format(time.DateOnly) }
	md := func(d int) string { return now.AddDate(0, 0, d).Format("01-02") }
	create := func(title string, args ...string) string {
		return w.must(app, "bd", append([]string{"create", title, "--silent"}, args...)...)
	}
	betDue := create("saves rise with the reminder", "-l", "bet", "--defer", day(-1),
		"--metadata", `{"replay":"python3 count.py --count","baseline":"1 use a week (12-01)","expected":"more in the reminded arm"}`)
	create("a bet read in 3 days", "-l", "bet", "--defer", day(3), "--metadata", `{"replay":"echo 1","baseline":"1","expected":"2"}`)
	betBare := create("a bet with no replay", "-l", "bet", "--defer", day(-2), "--metadata", `{"baseline":"1","expected":"2"}`)
	betUndated := create("a bet with no date", "-l", "bet", "--metadata", `{"replay":"echo 1","baseline":"1","expected":"2"}`)
	started := func(title string, args ...string) string {
		id := create(title)
		w.must(app, "bd", append([]string{"update", id, "--status", "in_progress"}, args...)...)
		return id
	}
	// each started bead has a branch whose last commit is as old as ago
	branch := func(id string, ago time.Duration) string {
		name := id + "-work"
		w.must(app, "git", "switch", "-q", "-c", name)
		env := w.env
		w.env = append(slices.Clone(env), "GIT_COMMITTER_DATE="+now.Add(-ago).Format(time.RFC3339))
		w.must(app, "git", "commit", "-q", "--allow-empty", "-m", "work")
		w.env = env
		w.must(app, "git", "switch", "-q", "-")
		return name
	}
	// main's last commit is 5 days old; a branch still at it holds no work, so its bead counts from its update
	old := w.env
	w.env = append(slices.Clone(old), "GIT_COMMITTER_DATE="+now.AddDate(0, 0, -5).Format(time.RFC3339))
	w.must(app, "git", "commit", "-q", "--allow-empty", "-m", "one")
	w.env = old
	fresh := started("a bead just started")
	w.must(app, "git", "branch", fresh+"-work")
	// main moves on: the fresh branch now sits on an older main, and still holds no work
	w.must(app, "git", "commit", "-q", "--allow-empty", "-m", "two")
	stalled := started("note title is trimmed", "--assignee", "sweep-999999") // its sweep has ended
	stalledBranch := branch(stalled, 4*24*time.Hour)
	branch(started("a bead worked on 2 hours ago"), 2*time.Hour)
	// a session's claim whose lease has run out holds nothing; one whose lease runs holds it
	left := started("a bead a session left")
	w.must(app, "bd", "update", left, "--assignee", "dk")
	leftBranch := branch(left, 3*24*time.Hour)
	branch(started("a bead a session holds", "--claim"), 4*24*time.Hour)
	branch(started("a deferred bead", "--defer", day(5)), 4*24*time.Hour)
	lapsed := started("a bead whose defer date has passed", "--defer", day(-1))
	lapsedBranch := branch(lapsed, 4*24*time.Hour+time.Minute)
	epic := create("an epic started as a whole", "-t", "epic")
	w.must(app, "bd", "update", epic, "--status", "in_progress")
	branch(epic, 4*24*time.Hour)
	withPR := started("a bead in review")
	// a bead whose PR is in another repo, found by its Closes line
	shipsElsewhere := started("a bead shipped from another repo")
	branch(shipsElsewhere, 4*24*time.Hour)
	w.write("gh/elsewhere", `[{"data":{"search":{"nodes":[{"number":3,"title":"feat: x","headRefName":"x","body":"Closes: `+shipsElsewhere+`"}]}}}]`)
	// a bead whose last PR merged after its branch's work, in this repo or another, is owed a close,
	// whichever order the search lists them in; a merged PR that only mentions a bead, or one older
	// than the work on its branch, leaves it stalled (sdlc-e2rp)
	mergedHere := started("a bead whose PR merged")
	branch(mergedHere, 7*24*time.Hour)
	mergedThere := started("a bead whose PR merged in another repo")
	branch(mergedThere, 8*24*time.Hour)
	w.write("gh/merged-named", `[{"data":{"search":{"nodes":[`+
		`{"number":11,"title":"feat: y, a first part","headRefName":"`+mergedHere+`-first","body":"Closes: `+mergedHere+`","url":"https://github.com/o/app/pull/11","mergedAt":"`+now.AddDate(0, 0, -9).Format(time.RFC3339)+`"},`+
		`{"number":12,"title":"feat: y","headRefName":"`+mergedHere+`-work","body":"Closes: `+mergedHere+`","url":"https://github.com/o/app/pull/12","mergedAt":"`+now.AddDate(0, 0, -6).Format(time.RFC3339)+`"},`+
		`{"number":4,"title":"feat: z","headRefName":"z","body":"Closes: `+mergedThere+`","url":"https://github.com/o/cc/pull/4","mergedAt":"`+now.AddDate(0, 0, -7).Format(time.RFC3339)+`"},`+
		`{"number":6,"title":"fix: v","headRefName":"v","body":"Closes: `+stalled+`","url":"https://github.com/o/app/pull/6","mergedAt":"`+now.AddDate(0, 0, -10).Format(time.RFC3339)+`"},`+
		`{"number":5,"title":"docs: w","headRefName":"w","body":"`+left+` stays open","url":"https://github.com/o/app/pull/5","mergedAt":"`+now.AddDate(0, 0, -8).Format(time.RFC3339)+`"}]}}}]`)
	w.write("gh/pr-list-open", `[{"number":7,"title":"feat: a bead in review","headRefName":"`+branch(withPR, 4*24*time.Hour)+`"}]`)

	quick := w.env
	w.env = append(slices.Clone(quick), "SDLC_DUE_WAIT=3s")
	got, err := w.sdlc("", "status", "--due")
	want := []string{
		mergedThere + " · work merged in cc#4 on " + md(-7) + ", bead still open: close it or say what is left · a bead whose PR merged in another repo",
		mergedHere + " · work merged in app#12 on " + md(-6) + ", bead still open: close it or say what is left · a bead whose PR merged",
		lapsed + " · stalled since " + md(-4) + " · branch " + lapsedBranch + ", no PR · a bead whose defer date has passed",
		stalled + " · stalled since " + md(-4) + " · branch " + stalledBranch + ", no PR · note title is trimmed",
		left + " · stalled since " + md(-3) + " · branch " + leftBranch + ", no PR · a bead a session left",
		betBare + " · bet due " + md(-2) + " · bet incomplete: no replay command",
		betDue + " · bet due " + md(-1) + " · run `python3 count.py --count` · baseline 1 use a week (12-01), expected more in the reminded arm",
		betUndated + " · bet incomplete: no date",
		"slow · not read: bd did not answer in 3 s",
	}
	if err != nil || got != strings.Join(want, "\n") {
		t.Errorf("sdlc status --due: %v\ngot\n%s\nwant\n%s", err, got, strings.Join(want, "\n"))
	}
	if got, err := w.sdlc("", "status", "--due", "--count"); err != nil || got != "7\nslow · not read: bd did not answer in 3 s" {
		t.Errorf("sdlc status --due --count: %v\n%s", err, got)
	}
	w.env = quick
	// a repo whose bd waits its turn behind other sessions, as mnemd's does, answers in 4 s
	w.must(w.dir, "rm", "-rf", w.dir+"/Projects/dk/slow")
	w.script("bd", `case "$*" in *"/app "*) sleep 4;; esac
exec `+realBd+` "$@"`)
	if got, err := w.sdlc("", "status", "--due"); err != nil || got != strings.Join(want[:len(want)-1], "\n") {
		t.Errorf("sdlc status --due, app's bd 4 s slow: %v\n%s", err, got)
	}
	src, err := os.ReadFile("due.go")
	must(t, err)
	if m := regexp.MustCompile(`\.Description|\.Acceptance|comments`).Find(src); m != nil {
		t.Errorf("due.go reads a bead's words: %s", m)
	}
}

// TestHealthDueReading: each sdlc health run keeps the count of bets and
// stalled beads past due in every repo in its readings ledger, as a lead:
// row under sdlc's own repo; a run where a repo's beads cannot be read
// keeps the row as not read, with why, and the run carries on (R101, sdlc-jg91.2).
func TestHealthDueReading(t *testing.T) {
	w := newWorld(t)
	now := pinClock(w)
	releases := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(releases.Close)
	root := w.dir + "/Projects"
	app := root + "/dk/sdlc"
	w.must(w.dir, "mkdir", "-p", root+"/dk")
	w.must(w.dir, "cp", "-R", bdTemplate, app)
	w.must(app, "git", "commit", "-q", "--allow-empty", "-m", "start")
	id := w.must(app, "bd", "create", "a bead left half done", "--silent")
	w.must(app, "bd", "update", id, "--status", "in_progress")
	w.must(app, "git", "switch", "-q", "-c", id+"-work")
	env := w.env
	w.env = append(slices.Clone(env), "GIT_COMMITTER_DATE="+now.AddDate(0, 0, -4).Format(time.RFC3339))
	w.must(app, "git", "commit", "-q", "--allow-empty", "-m", "work")
	w.env = env
	w.must(app, "git", "switch", "-q", "main")
	// a bet 3 days out by the pinned clock is not yet due
	w.must(app, "bd", "create", "a bet read in 3 days", "--silent", "-l", "bet", "--defer", now.AddDate(0, 0, 3).Format(time.DateOnly),
		"--metadata", `{"replay":"echo 1","baseline":"1","expected":"2"}`)
	ledger := w.dir + "/state/sdlc/health/readings.tsv"
	dueRows := func() []string {
		t.Helper()
		var rows []string
		for _, l := range readLines(ledger) {
			if len(l) == 9 && l[2] == "lead: bets and stalled beads past due" {
				if !strings.HasSuffix(l[1], "/dk/sdlc") || l[0] != now.Format(time.DateOnly) {
					t.Errorf("row not under sdlc's repo today: %q", l)
				}
				rows = append(rows, l[3])
			}
		}
		return rows
	}
	health := func() {
		t.Helper()
		if out, err := w.run(w.work, "", sdlcBin, "health", "--root", root, "--go-releases", releases.URL); err != nil {
			t.Fatalf("sdlc health: %v\n%s", err, out)
		}
	}
	health()
	if got := dueRows(); !slices.Equal(got, []string{"1"}) {
		t.Errorf("due rows after one run: %q, want [1]", got)
	}
	// a repo whose bd fails: an injected fault, which the real bd cannot raise on cue
	w.must(w.dir, "mkdir", "-p", root+"/dk/broken/.git", root+"/dk/broken/.beads")
	realBd, err := exec.LookPath("bd")
	must(t, err)
	w.script("bd", `case "$*" in *"/broken "*) echo "Error: database is locked" >&2; exit 1;; esac
exec `+realBd+` "$@"`)
	health()
	if got := dueRows(); len(got) != 2 || got[1] != "not read: broken · not read: bd: database is locked" {
		t.Errorf("due rows after a run with a broken repo: %q", got)
	}
}
