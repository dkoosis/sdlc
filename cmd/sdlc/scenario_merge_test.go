package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// GitHub refuses a merge asked for just after its gate was written, with
// its --admin words: sdlc merge asks again, and merges when GitHub allows
// it; a third refusal stops it, and it never passes --admin. A merge gh
// reports failed is read again, and reported merged if GitHub made it.
func TestScenarioMergeAsksAgain(t *testing.T) {
	wait := mergeWait
	mergeWait = 0
	t.Cleanup(func() { mergeWait = wait })
	w := newWorld(t)
	w.epic()
	w.branch()
	w.write("gh/pr-view-7", pull(7, ""))
	w.git("push", "-q", "origin", "feat:main")
	w.write("gh/merge-refused", "1\n2\n3\n")
	if got, err := w.sdlc("", "merge", "7"); err == nil || !strings.Contains(got, "--admin") {
		t.Errorf("three refusals did not stop the merge: %v\n%s", err, got)
	}
	if n := strings.Count(w.calls(), "pr merge 7"); n != 3 {
		t.Errorf("gh was asked to merge %d times, want 3", n)
	}
	w.write("gh/merge-refused", "1\n2\n")
	if got, err := w.sdlc("", "merge", "7"); err != nil || !strings.HasPrefix(got, "merged #7 feat: x\n") {
		t.Errorf("a merge refused twice was not asked for a third time: %v\n%s", err, got)
	}
	if strings.Contains(w.calls(), "pr merge 7 --admin") || strings.Contains(w.calls(), " --admin") {
		t.Errorf("gh was passed --admin:\n%s", w.calls())
	}
	// GitHub merged the PR, but gh lost the reply: the PR's state says merged (sdlc-uh5m)
	w.write("gh/pr-view-7", pull(7, ""))
	w.write("gh/merge-resets", "")
	if got, err := w.sdlc("", "merge", "7"); err != nil || !strings.HasPrefix(got, "merged #7 feat: x\n") {
		t.Errorf("a merge gh reported failed after GitHub made it was not reported merged: %v\n%s", err, got)
	}
	if n := strings.Count(w.calls(), "pr merge 7"); n != 7 {
		t.Errorf("gh was asked to merge %d times in all, want 7: a merged PR is not asked again", n)
	}
	// GitHub answers with a 502, then not at all: each is asked again (sdlc-xckw)
	w.env = append(w.env, "SDLC_MERGE_CALL_LIMIT=1s")
	w.write("gh/pr-view-7", pull(7, ""))
	if err := os.Remove(filepath.Join(w.dir, "gh", "merge-resets")); err != nil {
		t.Fatal(err)
	}
	w.write("gh/merge-502", "1\n")
	w.write("gh/merge-hangs", "")
	began := time.Now()
	if got, err := w.sdlc("", "merge", "7"); err != nil || !strings.HasPrefix(got, "merged #7 feat: x\n") {
		t.Errorf("a merge GitHub answered with a 502, then not at all, was not asked again: %v\n%s", err, got)
	}
	if n := strings.Count(w.calls(), "pr merge 7"); n != 10 {
		t.Errorf("gh was asked to merge %d times in all, want 10", n)
	}
	if took := time.Since(began); took > 20*time.Second {
		t.Errorf("a merge GitHub did not answer held sdlc merge %s", took)
	}
}

// GitHub fails the sweep's list of open PRs: it is asked again, twice, and a
// list still not given costs that pass, not the sweep, which builds nothing
// for it and lands the PRs in a later pass that reads the list, its last
// pass when it runs out of beads before its time is up. A list its
// time's-up pass cannot read leaves it to those it shipped, as before; a
// sweep of -t 0, which has no later pass, fails on it, as before (sdlc-j0bc).
func TestScenarioSweepListsOpenPRsAgain(t *testing.T) {
	for name, tt := range map[string]struct {
		fails    int
		args     []string
		want     []string
		unmerged bool
		exits1   bool
	}{
		"it fails twice":                 {2, []string{"sweep", "-t", "0"}, []string{"#7 feat: x: merged\n"}, false, false},
		"a sweep of -t 0 never reads it": {3, []string{"sweep", "-t", "0"}, []string{"sdlc: gh pr list --state open --limit 1000 --json number,isDraft: exit status 1: HTTP 502: Bad Gateway"}, true, true},
		"it fails each try of the opening pass": {3, []string{"sweep", "-t", "1m"}, []string{
			"open PRs not read: gh pr list --state open --limit 1000 --json number,isDraft: exit status 1: HTTP 502: Bad Gateway; this pass is skipped\n",
			"#7 feat: x: merged\nno bead left to build"}, false, false},
		// a sweep that runs out of beads reads the list once more (reread)
		"it fails every try": {99, []string{"sweep", "-t", "1m"}, []string{
			"open PRs not read: gh pr list --state open --limit 1000 --json number,isDraft: exit status 1: HTTP 502: Bad Gateway; this pass is skipped\n",
			"no bead left to build"}, true, false},
		"it fails each try of the opening pass as time runs out": {3, []string{"sweep", "-t", "1s"}, []string{
			"; this pass is skipped\n",
			"#7 feat: x: merged\ntime's up, nothing merged in 1s"}, false, false},
		"it fails in the time's-up pass too": {6, []string{"sweep", "-t", "1s"}, []string{
			"; this pass is skipped\n",
			"open PRs not read: gh pr list --state open --limit 1000 --json number,isDraft: exit status 1: HTTP 502: Bad Gateway; only those it shipped are seen to\ntime's up, nothing merged in 1s"}, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.branch()
			w.write("gh/pr-view-7", pull(7, ""))
			w.write("gh/pr-list-open", `[{"number":7,"isDraft":false}]`)
			w.write("gh/list-502", strings.Repeat("x\n", tt.fails))
			w.script("claude", noPlugins+`touch "$WORLD/built"`)
			w.script("gh", `if [ "$*" = "pr list --state open --limit 1000 --json number,isDraft" ] && [ -s "$WORLD/gh/list-502" ]; then
  echo "$*" >> "$WORLD/gh.log"; sed -i.bak 1d "$WORLD/gh/list-502"; echo 'HTTP 502: Bad Gateway' >&2; exit 1
fi
`+fakes["gh"])
			got, err := w.sdlc("", tt.args...)
			if (err != nil) != tt.exits1 {
				t.Errorf("the sweep exited %v, want an error: %v\n%s", err, tt.exits1, got)
			}
			for _, want := range tt.want {
				if !strings.Contains(got+"\n", want) {
					t.Errorf("want %q in\n%s", want, got)
				}
			}
			if merged := strings.Contains(w.calls(), "pr merge 7"); merged == tt.unmerged {
				t.Errorf("#7 merged: %v, want %v\n%s", merged, !tt.unmerged, got)
			}
			if tt.fails == 2 && strings.Contains(got, "not read") {
				t.Errorf("a list given on its third try was reported not read:\n%s", got)
			}
			if exists(w.dir + "/built") {
				t.Errorf("a builder started for a list not read:\n%s", got)
			}
		})
	}
}

// The bead is claimed by a sweep, not this session: bd refuses a plain close
// of a bead another actor holds, and a merged PR is the fact (sdlc-4ojl).
func TestScenarioMerge(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	w.must(w.work, "env", "BEADS_ACTOR=sweep-1", "bd", "update", bead, "--claim")
	w.branch()
	w.write("gh/pr-view-7", pull(7, "What.\n\nCloses: "+bead+"\n"))
	w.git("push", "-q", "origin", "feat:main") // GitHub squashes the PR into main
	if got, err := w.sdlc("", "merge", "7"); err != nil || got != "merged #7 feat: x\nclosed "+bead+"\nmain is fast-forwarded\nthe PR is merged: stop each monitor and background task you started for it, then report once" {
		t.Fatalf("got %v\n%s", err, got)
	}
	if !strings.Contains(w.calls(), "pr merge 7 --squash") {
		t.Errorf("gh was not asked to squash-merge; calls:\n%s", w.calls())
	}
	if w.git("rev-parse", "main") != w.git("rev-parse", "origin/main") {
		t.Error("local main did not move to origin/main")
	}
	if got := w.bd("show", bead, "--json"); !strings.Contains(got, `"status": "closed"`) {
		t.Errorf("the bead is still open: %s", got)
	}
}

// A clause that is dk's to decide is true once his go on it is recorded, so
// the bead closes though its box is unticked: on sdlc merge, and on the
// report after a merge on GitHub, in an organization's repo, where only the
// PR's author names him (sdlc-765w).
func TestScenarioMergeClosesBeadOverDecidedClause(t *testing.T) {
	const clause = "dk decides the name first."
	for _, how := range []string{"merge", "report"} {
		t.Run(how, func(t *testing.T) {
			w := newWorld(t)
			_, bead := w.epic()
			w.bd("update", bead, "--acceptance", clause)
			w.branch()
			w.git("push", "-q", "origin", "feat:main")
			view := strings.Replace(pull(7, "- [ ] "+clause+"\n\nCloses: "+bead+"\n"), "{",
				`{"url":"https://github.com/acme/r/pull/7","author":{"login":"dkoosis"},"comments":[{"author":{"login":"dkoosis"},"body":"`+dkSaid+clause+`: call it x"}],`, 1)
			w.write("gh/pr-view-7", view)
			args := []string{"merge", "7"}
			if how == "report" {
				args = nil
				w.write("gh/pr-list-merged", "["+view+"]")
			}
			got, err := w.sdlc("", args...)
			if strings.Contains(got, "stays open") || !strings.Contains(w.bd("show", bead, "--json"), `"status": "closed"`) {
				t.Errorf("dk's go on the clause did not close %s: %v\n%s", bead, err, got)
			}
			// the fake gives every field, asked for or not
			if !regexp.MustCompile(`(?m)^pr view 7 --json \S*\bauthor\b`).MatchString(w.calls()) {
				t.Errorf("the PR's author was not asked for; calls:\n%s", w.calls())
			}
		})
	}
}

// A merged PR that leaves one of its bead's clauses unticked, as one only a
// deploy makes true, keeps the bead open: merge prints the clause and notes
// it on the bead once, and no later sweep closes or builds that bead, even
// once the PR is older than the merged PRs a sweep reads. A newer PR with
// every clause ticked closes it, as one does a bead never held (sdlc-6fht).
func TestScenarioMergeKeepsBeadOverUntickedClause(t *testing.T) {
	const kept, deployed = "the page loads.", "the page loads on the live site and dk signs in."
	w := newWorld(t)
	epic, bead := w.epic()
	w.bd("update", bead, "--acceptance", "- [ ] "+kept+"\n- [ ] "+deployed)
	w.must(w.work, "env", "BEADS_ACTOR=sweep-999999", "bd", "update", bead, "--claim")
	next := w.bd("create", "The next one", "--parent", epic, "--silent")
	body := "What.\n\n- [x] " + kept + " `TestPage`\n- [ ] " + deployed + " (after the merge)\n- [ ] Not a clause of the bead.\n\nCloses: " + bead + "\n"
	w.branch()
	w.write("gh/pr-view-7", pull(7, body))
	w.git("push", "-q", "origin", "feat:main")
	line := bead + " stays open until this is true: " + deployed + "; then close it: bd close " + bead + "\n"
	closed := func() bool { return strings.Contains(w.bd("show", bead, "--json"), `"status": "closed"`) }
	if got, err := w.sdlc("", "merge", "7"); err != nil || !strings.HasPrefix(got, "merged #7 feat: x\n#7 merged, but "+line+"main is fast-forwarded\n") || closed() {
		t.Fatalf("merge did not keep %s open over its clause: %v\n%s", bead, err, got)
	}

	w.script("claude", noPlugins+`sed -n 's/^Build bead \([^ ]*\).*/\1/p' >> "$WORLD/built"`)
	merged := func(n int, at time.Time, body string) string {
		return strings.Replace(pull(n, body), "{", `{"mergedAt":"`+at.UTC().Format(time.RFC3339)+`",`, 1)
	}
	first := merged(7, time.Now().Add(-time.Hour), body)
	for _, tc := range []struct{ name, list, want string }{
		{"its PR is among those read", "[" + first + "]", "#7 merged, but " + line},
		{"its PR is too old to be read", "[]", line},
	} {
		w.write("gh/pr-list-merged", tc.list)
		w.write("built", "")
		got, _ := w.sdlc("", "sweep")
		if strings.Count(got, tc.want) != 1 || closed() {
			t.Errorf("%s: want once %q, and the bead open; got\n%s", tc.name, tc.want, got)
		}
		built, err := os.ReadFile(filepath.Join(w.dir, "built"))
		must(t, err)
		if string(built) != next+"\n" {
			t.Errorf("%s: the sweep built %q, want only %s:\n%s", tc.name, built, next, got)
		}
	}
	if notes := w.bd("comments", bead, "--json"); strings.Count(notes, "merged with this unticked, so the bead stays open: "+deployed) != 1 {
		t.Errorf("want one comment naming the clause; got\n%s", notes)
	}

	w.bd("close", next)
	if got, _ := w.sdlc(""); !strings.Contains(got, "once this is true, close "+bead) {
		t.Errorf("the banner does not say what %s waits for:\n%s", bead, got)
	}
	w.write("gh/pr-list-merged", "["+first+","+merged(8, time.Now(), strings.ReplaceAll(body, "- [ ] "+deployed, "- [x] "+deployed))+"]")
	if got, _ := w.sdlc("", "sweep"); !strings.Contains(got, "closed "+bead+": #8 merged\n") || strings.Contains(got, "stays open") || !closed() {
		t.Errorf("a newer PR with every clause ticked did not close %s:\n%s", bead, got)
	}

	// reopened for another round, it waits for that clause no more
	w.bd("reopen", bead)
	w.write("gh/pr-list-merged", "[]")
	w.write("built", "")
	got, _ := w.sdlc("", "sweep")
	built, err := os.ReadFile(filepath.Join(w.dir, "built"))
	must(t, err)
	if string(built) != bead+"\n" || strings.Contains(got, "stays open") {
		t.Errorf("the sweep built %q, want %s, reopened:\n%s", built, bead, got)
	}
}

// A bead whose acceptance is reworded after its PR merged stays open, whether
// the sweep reads the new words first or had noted the old ones, as mnemd's
// friction log of dw-20ml tells: no box of the PR holds the new words
// (sdlc-r0by). A list mark the rewording changes is no rewording.
func TestScenarioSweepKeepsRewordedBead(t *testing.T) {
	const met, owed, reworded = "the page loads.", "dk signs in.", "dk signs in on the live site, once."
	for _, tc := range []struct {
		name, acceptance, want string // want "" closes the bead
		noted                  bool   // a sweep read the PR before the rewording
	}{
		{"reworded before a sweep", "- [ ] " + met + "\n- [ ] " + reworded, reworded, false},
		{"reworded after a sweep noted it", "- [ ] " + met + "\n- [ ] " + reworded, reworded, true},
		{"owed clause dropped after a sweep noted it", "- [ ] " + met, owed, true},
		{"bullets changed", "• " + met + "\n• " + owed, owed, false},
		{"a clause met, its bullet changed", "• " + met, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			_, bead := w.epic()
			w.bd("update", bead, "--acceptance", "- [ ] "+met+"\n- [ ] "+owed)
			merged := pull(7, "What.\n\n- [x] "+met+"\n- [ ] "+owed+"\n\nCloses: "+bead+"\n")
			w.write("gh/pr-view-7", merged)
			w.write("gh/pr-list-merged", "["+merged+"]")
			w.script("claude", noPlugins+`grep -q "^Build bead" && touch "$WORLD/built"`)
			if tc.noted {
				_, _ = w.sdlc("", "sweep")
			}
			w.bd("update", bead, "--acceptance", tc.acceptance)
			for range 2 { // the second reads what the first noted
				got, _ := w.sdlc("", "sweep")
				show := w.bd("show", bead, "--json")
				if tc.want == "" {
					if !strings.Contains(show, `"status": "closed"`) {
						t.Errorf("%s is open:\n%s", bead, got)
					}
					return
				}
				if !strings.Contains(got, "#7 merged, but "+bead+" stays open until this is true: "+tc.want+";") || strings.Contains(show, `"status": "closed"`) {
					t.Errorf("want %s open until %q; got\n%s", bead, tc.want, got)
				}
				if !strings.Contains(show, `"waits_for": "`+tc.want+`"`) {
					t.Errorf("waits_for is not %q:\n%s", tc.want, show)
				}
			}
			if exists(filepath.Join(w.dir, "built")) {
				t.Errorf("the sweep built %s, whose PR merged", bead)
			}
		})
	}
}

// A bead labelled hold stays open though its merged PR ticks every clause,
// at a sweep and at a merge, and the PR closes it once the label is off. One
// whose label comes off after the PR is too old to be read is not built
// again (sdlc-r0by). A question dk's go answered closes though bd copied the
// hold onto it; one asked after that go stays open, and the bead over it.
func TestScenarioMergedHeldBeadStaysOpen(t *testing.T) {
	for name, tc := range map[string]struct {
		args []string
		late bool // the label comes off once the PR is too old to be read
		asks bool // a question is asked after dk's go
	}{
		"sweep": {[]string{"sweep"}, false, false}, "merge": {[]string{"merge", "7"}, false, false},
		"label off late": {[]string{"sweep"}, true, false}, "a later question": {[]string{"sweep"}, false, true},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			_, bead := w.epic()
			w.bd("update", bead, "--acceptance", "- [ ] dk signs in.")
			w.bd("label", "add", bead, "hold")
			w.bd("create", "Which login?", "--parent", bead, "--labels", "needs-dk", "--silent")
			merged := strings.Replace(pull(7, "What.\n\n- [x] dk signs in.\n\nCloses: "+bead+"\n"), "{", `{"author":{"login":"dk"},"comments":[{"author":{"login":"dk"},"body":"dk said go on it: yes"}],`, 1)
			w.branch()
			w.git("push", "-q", "origin", "feat:main")
			w.write("gh/pr-view-7", merged)
			w.write("gh/pr-list-merged", "["+merged+"]")
			w.script("claude", noPlugins+`grep -q "^Build bead" && touch "$WORLD/built"`)
			closed := func() bool { return strings.Contains(w.bd("show", bead, "--json"), `"status": "closed"`) }
			line := bead + " stays open until this is true: the bead is no longer labelled hold; then close it: bd close " + bead + "\n"
			if got, _ := w.sdlc("", tc.args...); !strings.Contains(got, "#7 merged, but "+line) || closed() {
				t.Errorf("want %s open and\n%s\ngot\n%s", bead, line, got)
			}
			w.bd("label", "remove", bead, "hold")
			want := "closed " + bead + ": #7 merged"
			if tc.late {
				w.write("gh/pr-list-merged", "[]")
				want = line
			}
			if tc.asks {
				q := w.bd("create", "Which date?", "--parent", bead, "--labels", "needs-dk", "--silent")
				want = "1 open child issue(s); finish or close " + q + ","
			}
			if got, _ := w.sdlc("", "sweep"); !strings.Contains(got, want) || closed() == (tc.late || tc.asks) || exists(filepath.Join(w.dir, "built")) {
				t.Errorf("with the hold off, want %q and no build; got\n%s", want, got)
			}
			if tc.args[0] == "merge" { // run again, it leaves a closed bead closed
				w.bd("label", "add", bead, "hold")
				if got, err := w.sdlc("", tc.args...); err != nil || strings.Contains(got, "stays open") || !closed() {
					t.Errorf("a second merge did not leave %s closed: %v\n%s", bead, err, got)
				}
			}
		})
	}
}

// blockedBead leaves bead open behind an open blocker, or over an open child,
// and gives the line sdlc says of it once PR 7, which closes it, merges. in
// is bd's flags for a bead held in another repo.
func blockedBead(w *world, bead, by string, in ...string) string {
	if by == "child" {
		on := w.bd(append(in, "create", "A part", "--parent", bead, "--silent")...)
		return "#7 merged, but " + bead + " is not closed: 1 open child issue(s); finish or close " + on + ", and sdlc then closes " + bead
	}
	on := w.bd("create", "First this", "--defer", "2099-01-01", "--silent")
	w.bd("dep", "add", bead, on)
	return "#7 merged, but " + bead + " is not closed: blocked by " + on + "; finish or close " + on + ", and sdlc then closes " + bead
}

// A merged PR whose bead bd keeps open, behind a blocker or over a child, is
// merged: merge says in one line what settles the bead, and exits 0
// (sdlc-ke3m).
func TestScenarioMergeKeepsBlockedBead(t *testing.T) {
	for _, tc := range []struct {
		name, by string
		beside   bool // the bead is held in the repo beside this one
	}{{"blocker", "blocker", false}, {"child", "child", false}, {"child in another repo", "child", true}} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			_, bead := w.epic()
			var in []string
			if tc.beside {
				other := w.dir + "/other"
				w.must(w.dir, "git", "init", "-q", other)
				w.must(other, "bd", "init", "--quiet", "--setup-exclude", "--non-interactive")
				in = []string{"-C", other}
				bead = w.bd("-C", other, "create", "Held there", "--silent")
			}
			line := blockedBead(w, bead, tc.by, in...)
			w.branch()
			w.write("gh/pr-view-7", pull(7, "What.\n\nCloses: "+bead+"\n"))
			w.git("push", "-q", "origin", "feat:main")
			if got, err := w.sdlc("", "merge", "7"); err != nil || !strings.HasPrefix(got, "merged #7 feat: x\n"+line+"\nmain is fast-forwarded\n") {
				t.Errorf("got %v\n%s\nwant exit 0 and\n%s", err, got, line)
			}
			if s := w.bd(slices.Concat(in, []string{"show", bead, "--json"})...); strings.Contains(s, `"status": "closed"`) {
				t.Errorf("%s is closed:\n%s", bead, s)
			}
		})
	}
}

// A PR that closes two beads holds open only the one whose box it leaves
// unticked, though the other's shorter clause is part of that box's text
// (sdlc-6fht).
func TestScenarioMergeClosesBeadBesideUntickedOne(t *testing.T) {
	const deployed, loads = "the page loads on the live site", "the page loads"
	w := newWorld(t)
	epic, held := w.epic()
	w.bd("update", held, "--acceptance", "- [ ] "+deployed)
	done := w.bd("create", "The page", "--parent", epic, "--acceptance", "- [ ] "+loads, "--silent")
	w.branch()
	w.write("gh/pr-view-7", pull(7, "What.\n\n- [ ] "+deployed+"\n- [x] "+loads+" `TestPage`\n\nCloses: "+held+"\nCloses: "+done+"\n"))
	w.git("push", "-q", "origin", "feat:main")
	if got, err := w.sdlc("", "merge", "7"); err != nil || !strings.Contains(got, held+" stays open until this is true: "+deployed+";") || !strings.Contains(got, "closed "+done+"\n") {
		t.Errorf("want %s open and %s closed: %v\n%s", held, done, err, got)
	}
}

// A held bead claimed again keeps that claim while its merged PR is read
// again, and loses it when a newer PR merges with the same clause unticked,
// with no second comment (sdlc-6fht).
func TestScenarioMergeEndsNextClaimOverSameClause(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	w.bd("update", bead, "--acceptance", "- [ ] dk signs in.")
	body := "What.\n\n- [ ] dk signs in.\n\nCloses: " + bead + "\n"
	w.branch()
	at := func(n int) string {
		return strings.Replace(pull(n, body), "{", fmt.Sprintf(`{"url":"https://github.com/dkoosis/r/pull/%d",`, n), 1)
	}
	w.write("gh/pr-view-7", at(7))
	w.write("gh/pr-view-8", at(8))
	w.write("gh/pr-list-merged", "["+pull(7, body)+"]") // the list reads no url
	w.git("push", "-q", "origin", "feat:main")
	claimed := func() bool { return strings.Contains(w.bd("show", bead, "--json"), `"assignee": "sweep-2"`) }
	for _, tc := range []struct {
		args []string
		kept bool
	}{{[]string{"merge", "7"}, false}, {nil, true}, {[]string{"merge", "7"}, true}, {[]string{"merge", "8"}, false}} {
		w.must(w.work, "env", "BEADS_ACTOR=sweep-2", "bd", "update", bead, "--claim")
		if got, err := w.sdlc("", tc.args...); err != nil || !strings.Contains(got, bead+" stays open until") || claimed() != tc.kept {
			t.Errorf("sdlc %v: the claim stands: %v, want %v: %v\n%s", tc.args, claimed(), tc.kept, err, got)
		}
	}
	if notes := w.bd("comments", bead, "--json"); strings.Count(notes, "merged with this unticked") != 1 {
		t.Errorf("want one comment; got\n%s", notes)
	}
}

// When bd refuses the update that sets the bead waiting, each later try
// finds the comment already made and adds none (sdlc-6fht).
func TestScenarioMergeCommentsClauseOnceWhenUpdateFails(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	w.bd("update", bead, "--acceptance", "- [ ] dk signs in.")
	w.branch()
	w.write("gh/pr-view-7", pull(7, "What.\n\n- [ ] dk signs in.\n\nCloses: "+bead+"\n"))
	w.git("push", "-q", "origin", "feat:main")
	w.script("bd", `case "$*" in *waits_for=*) echo "bd: database is locked" >&2; exit 1;; esac; PATH=${PATH#"$WORLD/bin:"} exec bd "$@"`)
	for range 2 {
		if got, err := w.sdlc("", "merge", "7"); err == nil || !strings.Contains(got, "database is locked") {
			t.Errorf("the failed update is not reported: %v\n%s", err, got)
		}
	}
	if notes := w.bd("comments", bead, "--json"); strings.Count(notes, "merged with this unticked") != 1 {
		t.Errorf("want one comment; got\n%s", notes)
	}
}

// The first banner after a merge made on GitHub, which leaves a clause
// unticked, says what the bead waits for, not to start it (sdlc-6fht).
func TestScenarioReportKeepsBeadOverUntickedClause(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	w.bd("update", bead, "--acceptance", "- [ ] dk signs in.")
	merged := pull(7, "What.\n\n- [ ] dk signs in.\n\nCloses: "+bead+"\n")
	w.write("gh/pr-view-7", merged)
	w.write("gh/pr-list-merged", "["+merged+"]")
	if got, _ := w.sdlc(""); !strings.Contains(got, "once this is true, close "+bead+": dk signs in.") || strings.Contains(got, "start "+bead) {
		t.Errorf("got\n%s", got)
	}
	w.bd("update", bead, "--acceptance", "- [ ] dk signs in twice.") // the next banner has the new words (sdlc-r0by)
	if got, _ := w.sdlc(""); !strings.Contains(got, "once this is true, close "+bead+": dk signs in twice.") {
		t.Errorf("reworded: got\n%s", got)
	}
}

// sdlc merge runs no replay, so it lands a PR whose bead names one only
// once a reading at its head met the criteria. Until then the banner names
// the sweep's replay, not the merge, or after a missed reading a fix to
// push, as the sweep does not replay the same head again (sdlc-e5w7).
func TestScenarioMergeWaitsForReplay(t *testing.T) {
	for name, tt := range map[string]struct {
		comment, next, refusal string
		replay                 string // the Replay line, else "Replay: `exit 0`"
	}{
		"no reading is refused":       {"", "ship · #7's replay of @B@ has no reading  →  replay #7: sdlc sweep -t 0", "the replay of @B@ has not met its criteria at its head: sdlc sweep runs it", ""},
		"a missed reading is refused": {"Replay of @B@ at @SHA@: missed its criteria", "build · #7's replay of @B@ missed its criteria  →  fix #7 so the replay of @B@ meets its criteria, and push", "the replay of @B@ missed its criteria at its head: the sweep replays it after a push", ""},
		"a met reading merges":        {"Replay of @B@ at @SHA@: met its criteria", "ship · #7 is green, no review pending  →  merge #7: sdlc merge 7", "", ""},
		// no sweep runs prose, so the banner names the bead's fix, not a sweep (sdlc-nk2y)
		"a Replay in prose names its fix": {"", "build · #7's bead @B@ names its replay in prose  →  put the command on @B@'s Replay line in backticks with bd update @B@", "the Replay line of @B@ names no command in backticks, so no sweep can run it", "Replay: the command exits 0 when the cut holds"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			_, bead := w.epic()
			if tt.replay == "" {
				tt.replay = "Replay: `exit 0`"
			}
			w.bd("update", bead, "--acceptance", tt.replay)
			w.branch()
			sha := w.git("rev-parse", "feat")
			sub := strings.NewReplacer("@B@", bead, "@SHA@", sha[:7])
			view := strings.Replace(pull(7, "What.\n\nCloses: "+bead+"\n"), `"number":7,`, fmt.Sprintf(`"number":7,"headRefOid":%q,"comments":[{"body":%q}],`, sha, sub.Replace(tt.comment)), 1)
			w.write("gh/pr-view-7", view)
			w.write("gh/pr-list-open", "["+view+"]")
			banner, _ := w.sdlc("")
			if want := sub.Replace(tt.next); !strings.Contains(banner, "▶ "+want) {
				t.Errorf("want the banner's Next %q; got\n%s", want, banner)
			}
			got, err := w.sdlc("", "merge", "7")
			want := tt.refusal == ""
			if merged := strings.Contains(w.calls(), "pr merge 7"); merged != want || (err == nil) != want {
				t.Fatalf("want merged %v; got %v\n%s", want, err, got)
			}
			if !want && !strings.Contains(got, sub.Replace(tt.refusal)) {
				t.Errorf("the refusal does not name the replay:\n%s", got)
			}
		})
	}
}

// A PR here can close a bead held in the repo beside this one (sdlc-qzd0).
// When that bead names a replay, the banner reads it as merge does, and
// names the replay, not a merge that merge refuses; such a bead with no
// replay does not stop the merge (sdlc-e5w7).
func TestScenarioReplayOfAnotherRepoBead(t *testing.T) {
	w := newWorld(t)
	other := w.dir + "/other"
	w.must(w.dir, "git", "init", "-q", other)
	w.must(other, "bd", "init", "--quiet", "--setup-exclude", "--non-interactive")
	bead := strings.TrimSpace(w.must(other, "bd", "create", "x", "--acceptance", "Replay: `exit 0`", "--silent"))
	w.branch()
	view := strings.Replace(pull(7, "What.\n\nCloses: "+bead+"\n"), `"number":7,`, fmt.Sprintf(`"number":7,"headRefOid":%q,`, w.git("rev-parse", "feat")), 1)
	w.write("gh/pr-view-7", view)
	w.write("gh/pr-list-open", "["+view+"]")
	if banner, _ := w.sdlc(""); !strings.Contains(banner, "  →  replay #7: sdlc sweep -t 0") {
		t.Errorf("want the banner to name the replay of %s; got\n%s", bead, banner)
	}
	if got, err := w.sdlc("", "merge", "7"); err == nil || !strings.Contains(got, "the replay of "+bead+" has not met its criteria at its head") {
		t.Errorf("merge did not refuse the replay of %s: %v\n%s", bead, err, got)
	}
	// such a bead with no replay is read there too, and its PR merges
	plain := strings.TrimSpace(w.must(other, "bd", "create", "y", "--silent"))
	w.write("gh/pr-view-7", strings.Replace(view, bead, plain, 1))
	if got, err := w.sdlc("", "merge", "7"); err != nil || !strings.Contains(w.calls(), "pr merge 7") {
		t.Errorf("merge refused a PR whose bead %s, held beside this repo, names no replay: %v\n%s", plain, err, got)
	}
}

// The bead a PR here closes can be held by a repo under another of dk's
// owners, ~/Projects/<owner>/<repo>, not beside this one: merge reads it
// there for the same replay check and closes it there. When no repo on this
// machine has the bead's prefix, merge refuses and names the prefix it looked
// for (sdlc-c6hh).
func TestScenarioMergeReadsAnotherOwnersBead(t *testing.T) {
	w := newWorld(t)
	other := w.dir + "/Projects/acme/far"
	w.must(w.dir, "mkdir", "-p", filepath.Dir(other))
	w.must(w.dir, "git", "init", "-q", other)
	w.must(other, "bd", "init", "--quiet", "--setup-exclude", "--non-interactive")
	gated := strings.TrimSpace(w.must(other, "bd", "create", "x", "--acceptance", "Replay: `exit 0`", "--silent"))
	plain := strings.TrimSpace(w.must(other, "bd", "create", "y", "--silent"))
	w.branch()
	closing := func(bead string) {
		w.write("gh/pr-view-7", strings.Replace(pull(7, "What.\n\nCloses: "+bead+"\n"), `"number":7,`, fmt.Sprintf(`"number":7,"headRefOid":%q,`, w.git("rev-parse", "feat")), 1))
	}
	for bead, want := range map[string]string{
		gated:    "the replay of " + gated + " has not met its criteria at its head",
		"qq-abc": "its bead qq-abc not read for a replay: no repo with the bead prefix qq beside this one or in " + w.dir + "/Projects",
	} {
		closing(bead)
		if got, err := w.sdlc("", "merge", "7"); err == nil || !strings.Contains(got, want) || strings.Contains(w.calls(), "pr merge 7") {
			t.Errorf("merge of a PR closing %s: %v\n%s\nwant it refused with %q", bead, err, got, want)
		}
	}
	closing(plain)
	if got, err := w.sdlc("", "merge", "7"); err != nil || !strings.Contains(got, "closed "+plain+"\n") {
		t.Errorf("merge did not land the PR and close %s: %v\n%s", plain, err, got)
	}
	if got := w.must(other, "bd", "show", plain, "--json"); !strings.Contains(got, `"status": "closed"`) {
		t.Errorf("%s is still open in the repo that holds it:\n%s", plain, got)
	}
}

// Run from a worktree while main is checked out in the main checkout, merge
// moves main there, tree and all; git refuses to fetch into it.
func TestScenarioMergeFromWorktree(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	w.branch()
	w.git("worktree", "add", "-q", w.dir+"/wt", "feat")
	w.write("gh/pr-view-7", pull(7, "What.\n\nCloses: "+bead+"\n"))
	w.git("push", "-q", "origin", "feat:main")
	if got, err := w.run(w.dir+"/wt", "", sdlcBin, "merge", "7"); err != nil || !strings.Contains(got, "main is fast-forwarded\n") {
		t.Fatalf("got %v\n%s", err, got)
	}
	if w.git("rev-parse", "main") != w.git("rev-parse", "origin/main") || w.git("status", "--porcelain") != "" {
		t.Error("main and its tree did not move to origin/main")
	}
}

// A PR merged outside sdlc is not merged again: merge says so, closes its
// beads and fast-forwards main. A closed PR that never merged is refused.
func TestScenarioMergeAlreadyMerged(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	w.branch()
	w.git("push", "-q", "origin", "feat:main") // someone else squashed it into main
	w.write("gh/pr-view-7", strings.Replace(pull(7, "What.\n\nCloses: "+bead+"\n"), "{", `{"state":"MERGED",`, 1))
	if got, err := w.sdlc("", "merge", "7"); err != nil || got != "#7 was already merged\nclosed "+bead+"\nmain is fast-forwarded\nthe PR is merged: stop each monitor and background task you started for it, then report once" {
		t.Fatalf("got %v\n%s", err, got)
	}
	if strings.Contains(w.calls(), "pr merge") {
		t.Errorf("gh was asked to merge a merged PR; calls:\n%s", w.calls())
	}
	if w.git("rev-parse", "main") != w.git("rev-parse", "origin/main") {
		t.Error("local main did not move to origin/main")
	}
	if got := w.bd("show", bead, "--json"); !strings.Contains(got, `"status": "closed"`) {
		t.Errorf("the bead is still open: %s", got)
	}
	w.write("gh/pr-view-8", strings.Replace(pull(8, ""), "{", `{"state":"CLOSED",`, 1))
	if got, err := w.sdlc("", "merge", "8"); err == nil || !strings.Contains(got, "#8 not merged: it is closed") {
		t.Fatalf("a closed PR was not refused: %v\n%s", err, got)
	}
}

// A PR merged on GitHub whose rating called for a bot, with no bot review,
// gets the note from the next report, once; one a bot reviewed gets none,
// nor does one merged into a branch other than main (sdlc-b9um.3). merge
// finding it already merged, and noted, does not note it again.
func TestScenarioReportNotesMergeWithNoBot(t *testing.T) {
	const merged = `{"number":%d,"title":"feat: x","baseRefName":"main","headRefOid":"abc","statusCheckRollup":[{"context":"sdlc/review","state":"SUCCESS"}],"files":[{"path":"cmd/x.go","additions":10}],"body":"Closes: %s\n",%s}`
	w := newWorld(t)
	_, bead := w.epic()
	other := w.bd("create", "Other", "--silent")
	stacked := w.bd("create", "Stacked", "--silent")
	w.write("gh/rating", "medium: it changes 10 lines of code\n")
	w.write("gh/pr-list-merged", "["+fmt.Sprintf(merged, 7, bead, `"reviews":[]`)+","+fmt.Sprintf(merged, 8, other, `"reviews":[{"author":{"login":"cubic-dev-ai"}}]`)+","+
		strings.Replace(fmt.Sprintf(merged, 9, stacked, `"reviews":[]`), `"main"`, `"sdlc-4wx-a"`, 1)+"]")
	for range 2 {
		if _, err := w.sdlc(""); err != nil {
			t.Fatal(err)
		}
	}
	if c := w.calls(); strings.Count(c, "pr comment") != 1 || !strings.Contains(c, "pr comment 7 --body Merged with no bot review\n") {
		t.Errorf("want one note, on #7; calls:\n%s", c)
	}
	w.write("gh/pr-view-7", `{"state":"MERGED",`+strings.TrimPrefix(fmt.Sprintf(merged, 7, bead, `"comments":[{"body":"Merged with no bot review"}]`), "{"))
	if _, err := w.sdlc("", "merge", "7"); err != nil {
		t.Fatal(err)
	}
	if c := w.calls(); strings.Count(c, "pr comment") != 1 {
		t.Errorf("merge noted a PR already noted; calls:\n%s", c)
	}
}

// A PR that falls behind main after its CI ran green is brought up to main,
// and merged once the CI on its new head passes; a failing CI or an update
// that conflicts stops it, named (sdlc-0kq1). GitHub moves the head only
// after gh pr update-branch returns: the first read after it still shows
// the old head, abc, and merge waits for the new one, h7, before it watches
// the checks.
func TestScenarioMergeBehind(t *testing.T) {
	updated := strings.Replace(pull(7, ""), `"number":7`, `"number":7,"headRefOid":"h7"`, 1)
	noCI := strings.Replace(updated, green, `[{"context":"sdlc/review","state":"SUCCESS"}]`, 1)
	for name, tt := range map[string]struct {
		updated, reopened, fails string
		want                     string
	}{
		"passes": {updated: updated, want: "#7 is 3 commits behind main: bringing it up to main and waiting for its CI\nmerged #7 feat: x"},
		// GitHub started no CI on the new head until the PR was reopened (sdlc-x8n7)
		"no CI starts": {updated: noCI, reopened: updated, want: "#7: no CI started on its new head: closed and reopened it to start it\nmerged #7 feat: x"},
		"reopen fails": {updated: noCI, reopened: updated, fails: "reopen-fails", want: "#7 not merged: brought up to main, but no CI started on its new head: closed, but not reopened, so dk must reopen it: gh pr reopen 7"},
		"CI fails":     {updated: strings.Replace(updated, "SUCCESS", "FAILURE", 1), want: "#7 not merged: CI is failing: gh pr checks 7"},
		"conflicts":    {fails: "update-fails", want: "#7 not merged: not brought up to main: gh pr update-branch 7: exit status 1: merge conflict between base and head"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.epic()
			w.branch()
			w.write("gh/pr-view-7", strings.Replace(pull(7, ""), `"number":7`, `"number":7,"headRefOid":"abc"`, 1))
			w.write("gh/behind", "3\n")
			if tt.updated != "" {
				w.write("gh/pr-view-7.updated", tt.updated)
			}
			if tt.reopened != "" {
				w.write("gh/pr-view-7.reopened", tt.reopened)
			}
			if tt.fails != "" {
				w.write("gh/"+tt.fails, "")
			}
			w.env = append(w.env, "SDLC_CHECKS_WAIT=1s")
			got, err := w.sdlc("", "merge", "7")
			passes := name == "passes" || name == "no CI starts"
			if !strings.Contains(got, tt.want) || (err == nil) != passes {
				t.Fatalf("got %v\n%s\nwant %q", err, got, tt.want)
			}
			c := w.calls()
			if !strings.Contains(c, "/compare/main...abc") || !strings.Contains(c, "pr update-branch 7") {
				t.Errorf("merge did not compare the head with main and bring it up; calls:\n%s", c)
			}
			if merged := strings.Contains(c, "pr merge 7"); merged != passes {
				t.Errorf("merged %v; calls:\n%s", merged, c)
			}
			if _, after, _ := strings.Cut(c, "pr update-branch 7"); passes && !strings.Contains(after, "pr checks 7 --json") {
				t.Errorf("merge did not watch the new head's checks; calls:\n%s", c)
			}
			if reopened := strings.Contains(c, "pr close 7\npr reopen 7"); reopened != (tt.reopened != "") {
				t.Errorf("closed and reopened %v; calls:\n%s", reopened, c)
			}
			if tries := strings.Count(c, "pr reopen 7"); tt.fails == "reopen-fails" && tries != reopenTries {
				t.Errorf("asked to reopen %d times, want %d; calls:\n%s", tries, reopenTries, c)
			}
		})
	}
}

// The rating is on the PR's head commit: merge follows the one it finds
// there, and a head with none is rated and the rating written.
func TestScenarioRating(t *testing.T) {
	for _, snipe := range []bool{true, false} {
		t.Run(fmt.Sprintf("snipe on PATH %v", snipe), func(t *testing.T) { scenarioRating(t, snipe) })
	}
}

// scenarioRating is TestScenarioRating with snipe on PATH or not: rating
// never runs it, so a PR is rated and merged the same either way.
func scenarioRating(t *testing.T, snipe bool) {
	t.Helper()
	const rated = `{"number":7,"title":"feat: x","headRefName":"feat","headRefOid":"abc","statusCheckRollup":[{"status":"COMPLETED","conclusion":"SUCCESS"},{"context":"sdlc/review","state":"SUCCESS"}],"files":[{"path":"cmd/x.go","additions":10}],"body":""}`
	w := newWorld(t)
	if snipe {
		w.script("snipe", `echo "$*" >> "$WORLD/snipe-calls"; [ "$1" = risk ] && echo '{"results":[{"score":0.9,"degraded":false}]}'
exit 0`)
	} else {
		w.without("snipe")
	}
	w.epic()
	w.branch()
	w.write("gh/pr-view-7", rated)
	w.write("gh/rating", "medium: it changes 10 lines of code\n")
	if got, err := w.sdlc("", "merge", "7"); err == nil || !strings.Contains(got, "ask copilot to review #7") || strings.Contains(w.calls(), "pr merge") {
		t.Fatalf("a PR rated medium on its head merged, or the refusal is wrong: %v\n%s", err, got)
	}
	if c := w.calls(); !strings.Contains(c, "api repos/{owner}/{repo}/commits/abc/statuses") || strings.Contains(c, "context=sdlc/review") {
		t.Errorf("the rating was not read from the head commit, or it was written again; calls:\n%s", c)
	}
	w.write("gh/pr-view-7", strings.Replace(rated, `,{"context":"sdlc/review","state":"SUCCESS"}`, "", 1)) // a new push: the head has no rating
	w.git("push", "-q", "origin", "feat:main")
	if got, err := w.sdlc("", "merge", "7"); err != nil || !strings.Contains(got, "merged #7") {
		t.Fatalf("got %v\n%s", err, got)
	}
	if want := "api repos/{owner}/{repo}/statuses/abc -f state=success -f context=sdlc/review -f description=none: it changes 10 lines of code"; !strings.Contains(w.calls(), want) {
		t.Errorf("the new head was not rated on the PR; want %q in calls:\n%s", want, w.calls())
	}
	if _, err := os.Stat(w.dir + "/snipe-calls"); err == nil {
		t.Error("rating ran snipe")
	}
}

// merge on a green medium PR that sdlc ship opened merges it with no other
// review: its pre-push review stands as the review (R35).
func TestScenarioMergeTakesPrePush(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	w.git("push", "-q", "origin", "feat:main")
	w.write("state/sdlc/benched.tsv", "cubic\t2999-10-23\tmonthly limit\ncopilot\t2999-10-21\n")
	w.write("gh/rating", "medium: it changes 10 lines of code\n")
	w.write("gh/pr-view-7", strings.Replace(pull(7, "Did it.\n\n## Pre-push review\n\nsonnet, $0.24: 0 findings, 0 fixed, 0 declined\n"), `"SUCCESS"}]`, `"SUCCESS"},{"context":"sdlc/review","state":"SUCCESS"}]`, 1))
	if got, err := w.sdlc("", "merge", "7"); err != nil || !strings.Contains(got, "merged #7") {
		t.Fatalf("got %v\n%s", err, got)
	}
	if strings.Contains(w.calls(), "pr comment 7") {
		t.Errorf("merge asked a bot or noted no review; calls:\n%s", w.calls())
	}
}

// An old copy runs the newest installed one in its place, whatever the
// command, and a current copy runs itself (sdlc-we5r).
func TestScenarioOldCopyRunsTheNewest(t *testing.T) {
	w := newWorld(t)
	root := w.dir + "/.claude/plugins/cache/sdlc/sdlc/"
	exe := root + "old/.bin/sdlc"
	w.must(w.dir, "mkdir", "-p", filepath.Dir(exe))
	w.must(w.dir, "cp", sdlcBin, exe)
	w.write(".claude/plugins/cache/sdlc/sdlc/new/bin/sdlc", "#!/bin/sh\necho \"new copy: $*\"\n")
	w.must(w.dir, "chmod", "+x", root+"new/bin/sdlc")
	w.write(".claude/plugins/installed_plugins.json", `{"version":2,"plugins":{"sdlc@sdlc":[{"installPath":"`+root+`new","lastUpdated":"2026-10-17T04:45:49.942Z"}]}}`)
	if got, err := w.run(w.work, "", exe, "merge", "7"); err != nil || got != "new copy: merge 7" {
		t.Errorf("an old copy: got %v\n%q", err, got)
	}
	w.write(".claude/plugins/installed_plugins.json", `{"version":2,"plugins":{"sdlc@sdlc":[{"installPath":"`+root+`old","lastUpdated":"2026-10-17T04:45:49.942Z"}]}}`)
	if got, _ := w.run(w.work, "", exe, "title", "x"); strings.Contains(got, "new copy") {
		t.Errorf("the copy installed ran another: %q", got)
	}
}

// A required check whose Actions run has sat queued or pending past an hour
// is cancelled and run again once, and merge says so; the same run stalled
// again is reported as blocking the PR by name, with no second rerun. A
// young queued run is left to run (sdlc-atx4).
func TestScenarioMergeRerunsStalledRun(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	ago := func(d time.Duration) string { return time.Now().Add(-d).UTC().Format(time.RFC3339) }
	view := func(checks string) string {
		return strings.Replace(pull(7, ""), green, checks, 1)
	}
	pending := fmt.Sprintf(`[{"name":"skill-tiers","status":"IN_PROGRESS","startedAt":%q,"detailsUrl":"https://github.com/o/r/actions/runs/55/job/9"}]`, ago(6*time.Hour))
	// the one call waits for the rerun's CI and merges, so no caller loops on it;
	// GitHub still lists the cancelled attempt a while after the rerun, which
	// is waited on, not called failing (sdlc-53y1)
	w.write("gh/pr-view-7", view(pending))
	w.write("gh/pr-view-7.next", view(strings.Replace(pending, `"status":"IN_PROGRESS"`, `"status":"COMPLETED","conclusion":"CANCELLED"`, 1)))
	w.write("gh/pr-view-7.then", pull(7, ""))
	w.env = append(w.env, "SDLC_CI_POLL=10ms")
	got, err := w.sdlc("", "merge", "7")
	if err != nil || !strings.Contains(got, "#7: CI check skill-tiers sat queued or pending for 6h: cancelled run 55 and ran it again\n#7: CI is running: waiting for it") || !strings.Contains(got, "merged #7") {
		t.Fatalf("a run pending 6h was not cancelled, run again, waited on and merged: %v\n%s", err, got)
	}
	if c := w.calls(); !strings.Contains(c, "run cancel 55") || !strings.Contains(c, "run rerun 55") || !strings.Contains(c, "pr merge 7") {
		t.Fatalf("want run 55 cancelled and rerun, then the PR merged; calls:\n%s", c)
	}
	w.write("gh/pr-view-7", view(pending))
	got, err = w.sdlc("", "merge", "7")
	if err == nil || !strings.Contains(got, "blocked by CI check skill-tiers: its run 55 stalled again after sdlc ran it again") {
		t.Errorf("a rerun that stalled again was not named as blocking: %v\n%s", err, got)
	}
	if n := strings.Count(w.calls(), "run rerun 55"); n != 1 {
		t.Errorf("run 55 was rerun %d times, want once", n)
	}
	// a queued run has no start: its run's creation dates it
	w.write("gh/pr-view-7", view(`[{"name":"lint","status":"QUEUED","detailsUrl":"https://github.com/o/r/actions/runs/56/job/1"}]`))
	w.write("gh/run-view-56", fmt.Sprintf(`{"createdAt":%q,"startedAt":%q}`, ago(3*time.Hour), ago(2*time.Hour)))
	if got, err := w.sdlc("", "merge", "7", "--wait", "0"); err == nil || !strings.Contains(got, "CI check lint sat queued or pending for 2h: cancelled run 56 and ran it again") {
		t.Errorf("a run queued 2h was not cancelled and run again: %v\n%s", err, got)
	}
	// its rerun, queued again, is dated by the rerun's start, not the run's creation
	w.write("gh/run-view-56", fmt.Sprintf(`{"createdAt":%q,"startedAt":%q}`, ago(3*time.Hour), ago(time.Minute)))
	if got, err := w.sdlc("", "merge", "7", "--wait", "0"); err == nil || !strings.Contains(got, "CI is running") {
		t.Errorf("a rerun queued a minute was not left to run: %v\n%s", err, got)
	}
	// a rerun GitHub refused is not recorded, so the next merge tries again
	w.write("gh/pr-view-7", view(`[{"name":"lint","status":"QUEUED","detailsUrl":"https://github.com/o/r/actions/runs/58/job/1"}]`))
	w.write("gh/run-view-58", fmt.Sprintf(`{"startedAt":%q}`, ago(2*time.Hour)))
	w.write("gh/rerun-fails", "")
	w.env = append(w.env, "SDLC_RERUN_PAUSE=1ms")
	if got, err := w.sdlc("", "merge", "7"); err == nil || !strings.Contains(got, "its run 58 was not run again") {
		t.Errorf("a refused rerun was not reported: %v\n%s", err, got)
	}
	_ = os.Remove(filepath.Join(w.dir, "gh", "rerun-fails"))
	if got, err := w.sdlc("", "merge", "7", "--wait", "0"); err == nil || !strings.Contains(got, "cancelled run 58 and ran it again") {
		t.Errorf("a refused rerun was not tried again: %v\n%s", err, got)
	}
	// a run cancelled whose rerun GitHub refused, now CANCELLED and so
	// failing, is run again on the next merge, and not cancelled twice
	w.write("gh/pr-view-7", view(`[{"name":"lint","status":"QUEUED","detailsUrl":"https://github.com/o/r/actions/runs/59/job/1"}]`))
	w.write("gh/run-view-59", fmt.Sprintf(`{"startedAt":%q}`, ago(2*time.Hour)))
	w.write("gh/rerun-fails", "")
	if got, err := w.sdlc("", "merge", "7"); err == nil || !strings.Contains(got, "gh run rerun 59") {
		t.Errorf("a refused rerun did not name the command that reruns it: %v\n%s", err, got)
	}
	_ = os.Remove(filepath.Join(w.dir, "gh", "rerun-fails"))
	w.write("gh/pr-view-7", view(fmt.Sprintf(`[{"name":"lint","status":"COMPLETED","conclusion":"CANCELLED","startedAt":%q,"detailsUrl":"https://github.com/o/r/actions/runs/59/job/1"}]`, ago(2*time.Hour))))
	if got, err := w.sdlc("", "merge", "7", "--wait", "0"); err == nil || !strings.Contains(got, "ran run 59 again") {
		t.Errorf("a run left cancelled was not run again: %v\n%s", err, got)
	}
	if n := strings.Count(w.calls(), "run cancel 59"); n != 1 {
		t.Errorf("run 59 was cancelled %d times, want once", n)
	}
	// a read made before another caller reran the run does not call it stalled again, nor cancel the rerun
	w.write("gh/pr-view-7", view(pending))
	w.write("state/sdlc/ci-reruns", fmt.Sprintf("55\t%d\n", time.Now().Add(time.Hour).Unix()))
	if got, err := w.sdlc("", "merge", "7", "--wait", "0"); err == nil || !strings.Contains(got, "its run 55 runs again since") || strings.Count(w.calls(), "run cancel 55") != 1 {
		t.Errorf("a run another caller reran was taken as stalled again: %v\n%s", err, got)
	}
	w.write("gh/pr-view-7", view(`[{"name":"lint","status":"QUEUED","detailsUrl":"https://github.com/o/r/actions/runs/57/job/1"}]`))
	w.write("gh/run-view-57", fmt.Sprintf(`{"startedAt":%q}`, ago(10*time.Minute)))
	if got, err := w.sdlc("", "merge", "7", "--wait", "0"); err == nil || !strings.Contains(got, "CI is running") || strings.Contains(w.calls(), "run cancel 57") {
		t.Errorf("a run queued 10m was not left to run: %v\n%s", err, got)
	}
}

// sdlc merge on a PR whose CI still runs waits for it, up to --wait, and
// then merges, so no caller writes a loop around it; past --wait it says so
// in one line and exits non-zero (sdlc-tew5).
func TestScenarioMergeWaitsForCI(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	running := strings.Replace(pull(7, ""), green, fmt.Sprintf(`[{"name":"test","status":"IN_PROGRESS","startedAt":%q}]`, time.Now().UTC().Format(time.RFC3339)), 1)
	w.write("gh/pr-view-7", running)
	w.env = append(w.env, "SDLC_CI_POLL=50ms", "SDLC_CHECKS_WAIT=100ms")
	if got, err := w.sdlc("", "merge", "7", "--wait", "300ms"); err == nil || !strings.Contains(got, "#7 not merged: its CI still runs after 300ms, the limit --wait set: sdlc merge 7 --wait 1h0m0s") || strings.Contains(w.calls(), "pr merge 7") {
		t.Fatalf("CI running past --wait was not reported as such: %v\n%s", err, got)
	}
	// a head that shows no check in checksWait is refused then: no CI started, so a longer wait cannot help
	w.write("gh/pr-view-7", strings.Replace(pull(7, ""), green, `[]`, 1))
	w.write("gh/pr-view-7.reopened", "")
	if got, err := w.sdlc("", "merge", "7"); err == nil || !strings.Contains(got, "#7 not merged: no CI check showed on its head in 100ms, so no CI started") || strings.Contains(got, "--wait") {
		t.Fatalf("a PR with no CI was not refused once checksWait passed: %v\n%s", err, got)
	}
	_ = os.Remove(filepath.Join(w.dir, "gh", "pr-view-7.reopened"))
	// so is a head that shows only a bot's skipped check
	botSkip := `[{"name":"CodeRabbit","status":"COMPLETED","conclusion":"SKIPPED","detailsUrl":"https://app.coderabbit.ai/change-stack/o/r/pull/7"}]`
	w.write("gh/pr-view-7", strings.Replace(pull(7, ""), green, botSkip, 1))
	if got, err := w.sdlc("", "merge", "7", "--wait", "20s"); err == nil || !strings.Contains(got, "#7 not merged: no CI check showed on its head in 100ms, so no CI started") {
		t.Fatalf("a PR with only a bot's skip was not refused once checksWait passed: %v\n%s", err, got)
	}
	// a --wait that ends before checksWait on a head with no check says no check showed, not that CI runs
	w.env = append(w.env, "SDLC_CHECKS_WAIT=1h")
	if got, err := w.sdlc("", "merge", "7", "--wait", "300ms"); err == nil || !strings.Contains(got, "#7 not merged: no CI check showed on its head in 300ms") {
		t.Fatalf("a short wait on a head with no check said CI runs: %v\n%s", err, got)
	}
	// a head pushed just now shows no check at first; its CI then goes green, and merge merges
	w.write("gh/pr-view-7", strings.Replace(pull(7, ""), green, `[]`, 1))
	w.write("gh/pr-view-7.next", pull(7, ""))
	w.git("push", "-q", "origin", "feat:main")
	if got, err := w.sdlc("", "merge", "7"); err != nil || !strings.HasPrefix(got, "#7: CI is running: waiting for it, limit 30m0s\nmerged #7 feat: x\n") {
		t.Fatalf("merge did not wait for CI and merge: %v\n%s", err, got)
	}
	// a bot posts its skipped check before CI shows: merge waits for CI, and asks GitHub to merge once (sdlc-83oo)
	w.write("gh/pr-view-8", strings.Replace(pull(8, ""), green, botSkip, 1))
	w.write("gh/pr-view-8.next", pull(8, ""))
	if got, err := w.sdlc("", "merge", "8"); err != nil || !strings.HasPrefix(got, "#8: CI is running: waiting for it, limit 30m0s\nmerged #8 feat: x\n") || strings.Count(w.calls(), "pr merge 8") != 1 {
		t.Fatalf("merge did not wait past a bot's skipped check and merge once: %v\n%s\n%s", err, got, w.calls())
	}
}

// A PR whose head shows only sdlc's own statuses, first read over
// checksWait ago in a repo whose CI runs on every PR, has no CI run: merge
// says so and names the reopen that starts one, not that CI is running. A
// head sdlc already reopened is left for dk, and a head first read a moment
// ago is still taken to be starting its CI (sdlc-s81z).
func TestScenarioMergeNamesMissingCIRun(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	w.write("work/.github/workflows/check.yml", "on:\n  pull_request:\n")
	view := strings.Replace(pull(7, ""), `"number":7`, `"number":7,"headRefOid":"h7","mergeable":"MERGEABLE"`, 1)
	w.write("gh/pr-view-7", strings.Replace(view, green, `[{"context":"sdlc/review","state":"SUCCESS"}]`, 1))
	w.write("gh/first-status-h7", time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)+"\n")
	w.env = append(w.env, "SDLC_CHECKS_WAIT=1s")
	got, err := w.sdlc("", "merge", "7")
	if err == nil || !strings.Contains(got, "no CI run started on its head") || !strings.Contains(got, "gh pr close 7 && gh pr reopen 7") || strings.Contains(got, "CI is running") {
		t.Errorf("a head with only sdlc's statuses for an hour was not named as having no CI run: %v\n%s", err, got)
	}
	w.write("state/sdlc/ci-restarted", "h7\n")
	if got, err := w.sdlc("", "merge", "7"); err == nil || !strings.Contains(got, "though sdlc closed and reopened it") {
		t.Errorf("a head reopened before was not left for dk: %v\n%s", err, got)
	}
	w.write("gh/first-status-h7", time.Now().UTC().Format(time.RFC3339)+"\n")
	w.env = append(w.env, "SDLC_CHECKS_WAIT=1m")
	if got, err := w.sdlc("", "merge", "7", "--wait", "0"); err == nil || !strings.Contains(got, "CI is running") {
		t.Errorf("a head first read a moment ago was not left for CI to start: %v\n%s", err, got)
	}
}

// A PR dk said go on (sdlc merge --dk) answers the needs-dk questions under
// each bead it closes: merge closes them, then the bead, which bd refuses
// while a question under it is open (sdlc-7flv). Without his go, the
// question stays open for him.
func TestScenarioMergeDKClosesQuestions(t *testing.T) {
	for name, said := range map[string]bool{"dk said go": true, "no go from dk": false} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			_, bead := w.epic()
			q := strings.TrimSpace(w.must(w.work, "bd", "create", "Keep the old flag?", "--parent", bead, "--labels", "needs-dk", "--silent"))
			w.branch()
			view := pull(7, "What.\n\nCloses: "+bead+"\n")
			args := []string{"merge", "7"}
			if said {
				view = strings.Replace(view, "{", `{"author":{"login":"dkoosis"},"url":"https://github.com/dkoosis/r/pull/7","comments":[{"author":{"login":"dkoosis"},"body":"dk said go on Do not merge until dk reads it: go"}],`, 1)
				args = append(args, "--dk", "go")
			}
			w.write("gh/pr-view-7", view)
			w.git("push", "-q", "origin", "feat:main")
			got, err := w.sdlc("", args...)
			closed := func(id string) bool { return strings.Contains(w.bd("show", id, "--json"), `"status": "closed"`) }
			if said && (err != nil || !closed(q) || !closed(bead) || !strings.Contains(got, "closed "+q+"\nclosed "+bead+"\n")) {
				t.Fatalf("dk's go did not close the question and then the bead: %v\n%s", err, got)
			}
			if !said && (closed(q) || closed(bead)) {
				t.Fatalf("the question was closed without dk's go:\n%s", got)
			}
		})
	}
}
