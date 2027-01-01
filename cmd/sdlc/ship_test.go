package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// shorten sets the wait v to d for the test, so a test that reaches it
// does not sit out the production wait.
func shorten(t *testing.T, v *time.Duration, d time.Duration) {
	t.Helper()
	old := *v
	*v = d
	t.Cleanup(func() { *v = old })
}

// Ship pushes when the pre-push review judges a bead's clause met in its words
// without its trailing test name, and lists the verdict under the bead's
// words; a verdict on any other text, or one it cannot read, leaves the clause
// not judged and stops the push, saying which (sdlc-6pf2, sdlc-il72).
func TestScenarioShipJudgesClauseWithoutTestName(t *testing.T) {
	const title = "feat: ship gates the push"
	setup := func(t *testing.T) (*world, string) {
		t.Helper()
		w, bead := gateWorld(t, `{"findings":0}`) // its answer judges "ship reviews first."
		w.bd("update", bead, "--acceptance", "ship reviews first. `TestShip`")
		return w, bead
	}
	pushed := func(w *world, bead string) bool {
		rev, _ := w.run(w.dir, "", "git", "--git-dir=origin.git", "rev-parse", "--verify", "-q", bead+"-gate")
		return rev == w.git("rev-parse", "HEAD")
	}
	t.Run("test name dropped", func(t *testing.T) {
		w, bead := setup(t)
		got, err := w.sdlc(shape, "ship", "--closes", bead, "--title", title)
		if err != nil || !pushed(w, bead) || strings.Contains(got, "not judged") {
			t.Fatalf("a verdict without the test name stopped the push: %v\n%s", err, got)
		}
		if c := w.calls(); !strings.Contains(c, "\n- met: ship reviews first. `TestShip`: TestShip; tests: fit\n") {
			t.Errorf("the body lacks the verdict under the bead's words; calls:\n%s", c)
		}
	})
	t.Run("other text", func(t *testing.T) {
		w, bead := setup(t)
		w.write("answer", `{"type":"result","total_cost_usd":0.12,"result":"{\"clause\":\"ship reviews\",\"met\":true,\"proof\":\"p\",\"tests\":\"fit\"}\n{\"findings\":0}"}`+"\n")
		got, err := w.sdlc(shape, "ship", "--closes", bead, "--title", title)
		if err == nil || pushed(w, bead) || !strings.Contains(got, "not judged: ship reviews first. `TestShip` (1 verdict was printed, none on these words)") {
			t.Fatalf("a verdict on other text did not stop the push, or not with its reason: %v\n%s", err, got)
		}
	})
	t.Run("unreadable verdict", func(t *testing.T) {
		w, bead := setup(t)
		w.write("answer", `{"type":"result","total_cost_usd":0.12,"result":"{\"clause\":\"ship reviews first.\",\"met\":true}\n{\"findings\":0}"}`+"\n")
		got, err := w.sdlc(shape, "ship", "--closes", bead, "--title", title)
		if err == nil || pushed(w, bead) || !strings.Contains(got, "not judged: ship reviews first. `TestShip` (1 verdict was printed, 1 of them unreadable; no readable one is on these words)") {
			t.Fatalf("an unreadable verdict did not stop the push, or vanished from its reason: %v\n%s", err, got)
		}
	})
	t.Run("only an unreadable verdict", func(t *testing.T) { // no findings line: the read did not run, refuses nothing, and still counts it
		w, bead := setup(t)
		w.write("answer", `{"type":"result","total_cost_usd":0.12,"result":"{\"clause\":\"ship reviews first.\",\"met\":true}"}`+"\n")
		got, err := w.sdlc(shape, "ship", "--closes", bead, "--title", title)
		if err != nil || !pushed(w, bead) || !strings.Contains(w.calls(), "\n- not judged: ship reviews first. `TestShip` (1 verdict was printed, 1 of them unreadable; no readable one is on these words)\n") {
			t.Fatalf("a read of only an unreadable verdict stopped the push, or dropped its count: %v\n%s\ncalls:\n%s", err, got, w.calls())
		}
	})
}

// A bead's clause may end in the test that proves it, and a pre-push review may
// judge the clause without that name: its verdict still counts, printed with
// the bead's words so a --despite can name them. A verdict on any other text
// leaves the clause not judged, and the line says why: no verdict, or how
// many, unreadable ones counted, and none on its words (sdlc-6pf2, sdlc-il72).
func TestShipMatchesVerdictWithoutTestName(t *testing.T) {
	met, notMet := true, false
	verdictOn := func(clause string, m *bool) []verdict {
		return []verdict{{Clause: clause, Met: m, Proof: "p", Tests: "fit"}}
	}
	const clause = "ship refuses. `TestA`"
	for _, tt := range []struct {
		name, clause, section, unmet string
		vs                           []verdict
		despite                      []string
		unread                       int
	}{
		{"word for word", clause, "- met: ship refuses. `TestA`: p; tests: fit\n", "", verdictOn(clause, &met), nil, 0},
		{"test name dropped", clause, "- met: ship refuses. `TestA`: p; tests: fit\n", "", verdictOn("ship refuses.", &met), nil, 0},
		{"several test names dropped", "ship refuses. `TestA`, `TestB` `TestC`", "- met: ship refuses. `TestA`, `TestB` `TestC`: p; tests: fit\n", "", verdictOn("ship refuses.", &met), nil, 0},
		{"dropped, not met", clause, "- not met: ship refuses. `TestA`: p; tests: fit\n", "not met: ship refuses. `TestA`: p; tests: fit\n", verdictOn("ship refuses.", &notMet), nil, 0},
		{"dropped, not met, declined by the bead's words", clause, "- declined, not met: ship refuses. `TestA`: p; tests: fit: dk tests it\n", "", verdictOn("ship refuses.", &notMet), []string{clause + ": dk tests it"}, 0},
		{"not met on the bare clause after met on the bead's words", clause, "- not met: ship refuses. `TestA`: p; tests: fit\n", "not met: ship refuses. `TestA`: p; tests: fit\n", append(verdictOn(clause, &met), verdictOn("ship refuses.", &notMet)...), nil, 0},
		{"not met on the bead's words after met on the bare clause", clause, "- not met: ship refuses. `TestA`: p; tests: fit\n", "not met: ship refuses. `TestA`: p; tests: fit\n", append(verdictOn("ship refuses.", &met), verdictOn(clause, &notMet)...), nil, 0},
		{"other text", clause, "- not judged: ship refuses. `TestA` (1 verdict was printed, none on these words)\n", "not judged: ship refuses. `TestA` (1 verdict was printed, none on these words)\n", verdictOn("ship refuses", &met), nil, 0},
		{"another test named", clause, "- not judged: ship refuses. `TestA` (1 verdict was printed, none on these words)\n", "not judged: ship refuses. `TestA` (1 verdict was printed, none on these words)\n", verdictOn("ship refuses. `TestB`", &met), nil, 0},
		{"a name mid-clause stays", "`TestA` fails first.", "- not judged: `TestA` fails first. (1 verdict was printed, none on these words)\n", "not judged: `TestA` fails first. (1 verdict was printed, none on these words)\n", verdictOn("fails first.", &met), nil, 0},
		{"a clause that is only a test name", "`TestA`", "- not judged: `TestA` (1 verdict was printed, none on these words)\n", "not judged: `TestA` (1 verdict was printed, none on these words)\n", verdictOn("", &met), nil, 0},
		{"no verdict printed", clause, "- not judged: ship refuses. `TestA` (no verdict was printed)\n", "not judged: ship refuses. `TestA` (no verdict was printed)\n", nil, nil, 0},
		{"verdicts on other words", clause, "- not judged: ship refuses. `TestA` (2 verdicts were printed, none on these words)\n", "not judged: ship refuses. `TestA` (2 verdicts were printed, none on these words)\n", append(verdictOn("ship", &met), verdictOn("refuses", &met)...), nil, 0},
		{"only an unreadable verdict", clause, "- not judged: ship refuses. `TestA` (1 verdict was printed, 1 of them unreadable; no readable one is on these words)\n", "not judged: ship refuses. `TestA` (1 verdict was printed, 1 of them unreadable; no readable one is on these words)\n", nil, nil, 1},
		{"an unreadable verdict beside one on other words", clause, "- not judged: ship refuses. `TestA` (2 verdicts were printed, 1 of them unreadable; no readable one is on these words)\n", "not judged: ship refuses. `TestA` (2 verdicts were printed, 1 of them unreadable; no readable one is on these words)\n", verdictOn("ship", &met), nil, 1},
		{"an unreadable verdict beside a match", clause, "- met: ship refuses. `TestA`: p; tests: fit\n", "", verdictOn(clause, &met), nil, 1},
		{"no verdict printed, declined", clause, "- declined, not judged: ship refuses. `TestA` (no verdict was printed): dk tests it\n", "", nil, []string{clause + ": dk tests it"}, 0},
	} {
		section, unmet := Ship{Despite: tt.despite}.judged([]string{tt.clause}, tt.vs, unjudged(tt.vs, tt.unread))
		if section != tt.section || unmet != tt.unmet {
			t.Errorf("%s: got section %q, unmet %q; want %q, %q", tt.name, section, unmet, tt.section, tt.unmet)
		}
	}
}

// Ship reads a branch at most twice before it pushes: with a P2 found on every
// read, the first two calls refuse, and the third pushes and opens the PR
// without a read, its body listing the P2 still open; the reviewer runs
// twice (sdlc-kmjg.9). The list says the commit the last read reached and
// that the commit after it was not read, since it may have fixed the P2
// (sdlc-r50k).
func TestScenarioShipStopsAtTwoRounds(t *testing.T) {
	w, bead := gateWorld(t, `{"path":"cmd/x.go","line":2,"severity":"P2","title":"the gate leaks","body":"it does"}`)
	w.script("claude", noPlugins+`cat > /dev/null
echo read >> "$WORLD/reads"
cat "$WORLD/answer"`)
	ship := func() (string, error) {
		return w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship gates the push")
	}
	var read string
	for i := range 2 {
		if got, err := ship(); err == nil || strings.Contains(w.calls(), "pr create") {
			t.Fatalf("call %d: the P2 did not stop the push: %v\n%s", i+1, err, got)
		}
		read = w.git("rev-parse", "--short=12", "HEAD")
		w.fixed("cmd/x.go")
	}
	got, err := ship()
	if err != nil || !strings.Contains(w.calls(), "pr create") {
		t.Fatalf("the third call did not open the PR: %v\n%s", err, got)
	}
	if body, _ := os.ReadFile(w.dir + "/gh/body"); !strings.Contains(string(body), "\n- open cmd/x.go:2 P2: the gate leaks\n") {
		t.Errorf("the body does not list the open P2:\n%s", body)
	}
	if body, _ := os.ReadFile(w.dir + "/gh/body"); !strings.Contains(string(body), capOpen+"\nlast read at "+strings.TrimSpace(read)+"; 1 commit since was not read, so a finding below may be fixed already\n- open") {
		t.Errorf("the body does not say which commit the open list was read at:\n%s", body)
	}
	if !strings.Contains(got, "last read at "+strings.TrimSpace(read)) {
		t.Errorf("ship does not say which commit the open list was read at:\n%s", got)
	}
	if reads, _ := os.ReadFile(w.dir + "/reads"); strings.Count(string(reads), "read\n") != 2 {
		t.Errorf("the reviewer ran %d times, want 2", strings.Count(string(reads), "read\n"))
	}
}

// A finding for dk outlives the read that made it: a later read that fails,
// or that prints nothing, still lists it in the body, so the PR still waits
// for dk. The failed read comes second, before the two-round cap would skip
// it (sdlc-v2y3.56).
func TestScenarioShipKeepsDKFinding(t *testing.T) {
	w, bead := gateWorld(t, `{"path":"cmd/x.go","line":2,"severity":"P2","title":"the gate leaks","body":"it does"}`+"\n"+`{"path":"Makefile","line":3,"severity":"dk","kind":"money","title":"it changes what CI costs","body":"b"}`)
	ship := func() (string, error) {
		return w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship gates the push")
	}
	if got, err := ship(); err == nil {
		t.Fatalf("the P2 did not stop the push:\n%s", got)
	}
	held := func(after string) {
		t.Helper()
		body, err := os.ReadFile(w.dir + "/gh/body")
		if err != nil {
			t.Fatalf("%s: no body written: %v", after, err)
		}
		if m := dkLine.FindStringSubmatch(string(body)); len(m) < 3 || m[1]+" "+m[2] != "Makefile it changes what CI costs" {
			t.Errorf("%s dropped the finding for dk from the body:\n%s", after, body)
		}
		if err := os.Remove(w.dir + "/gh/body"); err != nil {
			t.Fatal(err)
		}
	}
	w.fixed("cmd/x.go")
	w.script("claude", noPlugins+"exit 1")
	if got, err := ship(); err != nil || !strings.Contains(got, "not reviewed") {
		t.Fatalf("a ship after a failed read: %v\n%s", err, got)
	}
	held("a failed read")
	w.script("claude", noPlugins+`cat > /dev/null
cat "$WORLD/answer"`)
	w.fixed("cmd/x.go")
	readAnswers(w, 0.12, `{"findings":0}`)
	if got, err := ship(); err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	held("a read that printed nothing")
}

// A finding for dk that names none of his four kinds of decision is the
// builder's: it stops the push as a P2 until he answers it, and the PR does
// not wait for dk (R35).
func TestScenarioShipLeavesDKOnlyHisKinds(t *testing.T) {
	const title = "which build time a panel shows"
	for _, c := range []struct {
		name, kind string
		dks        bool
	}{
		{"no kind", "", false},
		{"a kind that is not his", `"kind":"design",`, false},
		{"his priorities", `"kind":"priorities",`, true},
		{"money", `"kind":"money",`, true},
		{"a send to a person", `"kind":"person",`, true},
		{"an unasked lasting addition, capitalized", `"kind":"Addition",`, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, bead := gateWorld(t, `{"path":"cmd/x.go","line":2,"severity":"dk",`+c.kind+`"title":"`+title+`","body":"b"}`)
			args := []string{"ship", "--closes", bead, "--title", "feat: ship gates the push"}
			got, err := w.sdlc(shape, args...)
			if !c.dks {
				if err == nil || !strings.Contains(got, "P2 cmd/x.go:2 "+title) {
					t.Fatalf("the finding did not stop the push as a P2: %v\n%s", err, got)
				}
				got, err = w.sdlc(shape, append(args, "--despite", title+": the newest one, as the other panels do")...)
			}
			if err != nil {
				t.Fatalf("%v\n%s", err, got)
			}
			body, err := os.ReadFile(w.dir + "/gh/body")
			if err != nil {
				t.Fatal(err)
			}
			if dkLine.Match(body) != c.dks {
				t.Errorf("the PR waits for dk: %v, want %v:\n%s", !c.dks, c.dks, body)
			}
		})
	}
}

// A bead labelled dk-reads gets a PR whose body opens with a line that holds
// it, at the first ship and each later one, whatever body that ship is
// given; a sweep leaves the PR open, and dk's go releases it. A bead without
// the label gets the body as written (sdlc-ebuf).
func TestScenarioShipHoldsForDKReads(t *testing.T) {
	const title = "feat: ship gates the push"
	w, bead := gateWorld(t, `{"findings":0}`)
	ship := func(in, closes string) string {
		t.Helper()
		readAnswers(w, 0.12, `{"findings":0}`)
		if got, err := w.sdlc(in, "ship", "--closes", closes, "--title", title); err != nil {
			t.Fatalf("%v\n%s", err, got)
		}
		calls := w.calls()
		if i := strings.LastIndex(calls, "pr edit 9 --body "); i >= 0 { // an open PR's body, replaced
			return calls[i+len("pr edit 9 --body "):]
		}
		body, err := os.ReadFile(w.dir + "/gh/body")
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}
	openWith := func(body string) {
		w.write("gh/pr-list-open", string(marshalOrPanic([]map[string]any{{"number": 9, "title": "feat: x", "headRefName": bead + "-gate", "body": body}})))
	}
	plain := ship(shape, bead)
	if !strings.HasPrefix(plain, shape) {
		t.Fatalf("a bead without the label did not ship its body as written:\n%s", plain)
	}

	w.bd("label", "add", bead, dkReads)
	first := ship(shape, bead)
	if !strings.HasPrefix(first, dkReadsLine+"\n\n"+shape) {
		t.Fatalf("the PR does not open with the hold:\n%s", first)
	}
	const own = "Do not merge: dk picks the name."
	for _, c := range []struct{ name, open, in, closes, line string }{
		{"no body", first, "", bead, dkReadsLine},
		{"no body, --closes none", first, "", "none", dkReadsLine},
		{"a new body without the line", first, shape, bead, dkReadsLine},
		{"the PR's own body piped back", first, first, bead, dkReadsLine},
		{"labelled after its PR opened", plain, "", bead, dkReadsLine},
		{"labelled after a PR written by hand opened", "By hand.\n\nCloses: " + bead + "\n", "", bead, dkReadsLine},
		{"a hold the writer wrote", first, own + "\n\n" + shape, bead, own},
	} {
		openWith(c.open)
		if got := ship(c.in, c.closes); !strings.HasPrefix(got, c.line+"\n\n") || strings.Count(got, "Do not merge") != 1 || strings.Count(got, "Closes: "+bead) != 1 {
			t.Errorf("%s: want one hold, %q, on the first line; got\n%s", c.name, c.line, got)
		}
	}

	openWith(first)
	view := strings.Replace(strings.Replace(pull(9, first), `"feat"`, `"`+bead+`-gate"`, 1), "{", `{"author":{"login":"dkoosis"},`, 1)
	w.write("gh/pr-view-9", view)
	got, _ := w.sdlc("", "sweep", "-t", "20s", "--replay", "1s")
	if want := "left for dk: it waits for dk: " + dkReadsLine; !strings.Contains(got, want) || strings.Contains(w.calls(), "pr merge 9") {
		t.Fatalf("the sweep did not leave the PR for dk, want %q in\n%s", want, got)
	}
	_, _ = w.sdlc("", "merge", "9", "--dk", "go")
	said := dkSaid + dkReadsLine + ": go"
	if !strings.Contains(w.calls(), "pr comment 9 --body "+said) {
		t.Fatalf("--dk did not post dk's go on the hold; calls:\n%s", w.calls())
	}
	w.write("gh/pr-view-9", strings.Replace(view, "{", `{"comments":[{"author":{"login":"dkoosis"},"body":"`+said+`"}],`, 1)) // as GitHub then shows it
	if got, err := w.sdlc("", "merge", "9"); err != nil || !strings.Contains(w.calls(), "pr merge 9") {
		t.Errorf("dk's go did not release the PR: %v\n%s", err, got)
	}
}

// A bead labelled draft gets its PR opened as a draft, for its lead to read;
// a bead without the label gets it opened ready (sdlc-xcro).
func TestScenarioShipOpensADraft(t *testing.T) {
	w, bead := gateWorld(t, `{"findings":0}`)
	for _, draft := range []bool{false, true} {
		if draft {
			w.bd("label", "add", bead, "draft")
			view, err := os.ReadFile(w.dir + "/gh/pr-view-" + bead + "-gate")
			if err != nil {
				t.Fatal(err)
			}
			w.write("gh/pr-view-"+bead+"-gate", strings.Replace(string(view), `"headRefOid":"`, `"isDraft":true,"headRefOid":"old`, 1)) // GitHub may lag on the head
		}
		before := len(w.calls())
		readAnswers(w, 0.12, `{"findings":0}`)
		got, err := w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship gates the push")
		if err != nil {
			t.Fatalf("%v\n%s", err, got)
		}
		// its builder is not told to release it
		if strings.Contains(got, "#9 is a draft, held until its lead has read it") != draft || strings.Contains(got, "gh pr ready") {
			t.Errorf("labelled draft %v: ship ends with the wrong step:\n%s", draft, got)
		}
		calls := w.calls()[before:]
		if !strings.Contains(calls, "pr create ") || strings.Contains(calls, " --draft") != draft {
			t.Errorf("labelled draft %v: want the PR opened, as a draft only with the label; calls:\n%s", draft, calls)
		}
	}
}

// A PR whose builder left a line for dk to decide unticked is labelled
// dk-reads by ship, and the sweep leaves it open with that line; a body with
// no such line gets no label (sdlc-765w). TestScenarioGate holds each form of the
// line, and what releases it.
func TestScenarioShipHoldsForDKDecides(t *testing.T) {
	const box = "> [!IMPORTANT]\n> **dk decides:** whether a tie is enough. I recommend keeping it.\n\n" + shape
	const line = "dk decides: whether a tie is enough. I recommend keeping it."
	w, bead := gateWorld(t, `{"findings":0}`)
	mark := "pr edit " + bead + "-gate --add-label " + dkReads
	asView := func(more string) string {
		return strings.Replace(strings.Replace(pullMedium(9, box), `"feat"`, `"`+bead+`-gate"`, 1), "{", `{"headRefOid":"@HEAD@",`+more, 1)
	}
	for _, c := range []struct {
		body, more string // more is what GitHub shows of the PR besides
		labels     int
	}{
		{"> dk decides: nothing new.\n\n" + shape, "", 0},
		{box, "", 1},
		{box, `"author":{"login":"dkoosis"},"comments":[{"author":{"login":"dkoosis"},"body":"` + dkSaid + line + `: keep it"}],`, 1}, // decided, so not labelled again
	} {
		w.write("gh/pr-view-"+bead+"-gate", asView(c.more))
		readAnswers(w, 0.12, `{"findings":0}`)
		if got, err := w.sdlc(c.body, "ship", "--closes", bead, "--title", "feat: ship gates the push"); err != nil {
			t.Fatalf("%v\n%s", err, got)
		}
		if n := strings.Count(w.calls(), mark); n != c.labels {
			t.Fatalf("ship labelled the PR %d times, want %d, for the body\n%s\ncalls:\n%s", n, c.labels, c.body, w.calls())
		}
	}
	view := strings.Replace(pull(9, box), `"feat"`, `"`+bead+`-gate"`, 1)
	w.write("gh/pr-list-open", "["+view+"]")
	w.write("gh/pr-view-9", view)
	got, _ := w.sdlc("", "sweep", "-t", "20s", "--replay", "1s")
	if want := "left for dk: it waits for dk: " + line + onceHeSays; !strings.Contains(got, want) || strings.Contains(w.calls(), "pr merge 9") {
		t.Errorf("the sweep did not leave the PR for dk, want %q in\n%s", want, got)
	}
}

// A root plugin.json, which agy reads, moves with its .claude-plugin twin
// only when it named the twin's old version; a lone twin or a drifted root
// is left alone.
func TestBumpTwin(t *testing.T) {
	for _, c := range []struct {
		name, twin, was, want string
		ok                    bool
	}{
		{"same version", `{"name":"p","version":"3.7.0"}`, "3.7.0", `{"name":"p","version":"3.7.1"}`, true},
		{"no root manifest", "", "3.7.0", "", false},
		{"root names another version", `{"version":"2.0.0"}`, "3.7.0", "", false},
		{"twin had no version", `{"name":"p"}`, "", "", false},
	} {
		got, ok := bumpTwin(c.twin, c.was)
		if ok != c.ok || got != c.want {
			t.Errorf("%s: bumpTwin = %q, %v; want %q, %v", c.name, got, ok, c.want, c.ok)
		}
	}
}

// Ship checks its base before make check or a review: a branch whose PR
// merged or closed, or that conflicts with origin/main, is refused; one
// merely behind it ships; a PR that merges during the run takes no push; a
// fetch that fails is said and passed (sdlc-tatu). The lines are the golden
// file's, in order.
func TestScenarioShipChecksBase(t *testing.T) {
	raw, err := os.ReadFile("testdata/ship-base.golden")
	if err != nil {
		t.Fatal(err)
	}
	golden := strings.Split(strings.TrimSpace(string(raw)), "\n")
	const merged, closed, conflict, mergedDuring, noFetch = 0, 1, 2, 3, 4
	type result struct {
		out, branch     string
		pushed, checked bool
	}
	// ship runs ship on a branch with a make check that logs its run, after
	// setup has changed the world.
	ship := func(t *testing.T, setup func(w *world), args ...string) result {
		t.Helper()
		w, bead := gateWorld(t, `{"findings":0}`)
		w.write("work/Makefile", "check:\n\t@echo ran >> \"$$WORLD/checks\"\n")
		w.git("add", "-A")
		w.git("commit", "-q", "-m", "make")
		setup(w)
		branch := bead + "-gate"
		out, _ := w.sdlc(shape, append([]string{"ship", "--closes", bead, "--title", "feat: ship gates the push"}, args...)...)
		rev, _ := w.run(w.dir, "", "git", "--git-dir=origin.git", "rev-parse", "--verify", "-q", branch)
		_, ran := os.Stat(w.dir + "/checks")
		return result{out, branch, rev == w.git("rev-parse", "HEAD"), ran == nil}
	}
	says := func(t *testing.T, r result, line int, n string) {
		t.Helper()
		// the golden line's fixed parts, around its <error>
		for part := range strings.SplitSeq(strings.NewReplacer("<n>", n, "<branch>", r.branch).Replace(golden[line]), "<error>") {
			if !strings.Contains(r.out, part) {
				t.Errorf("the output lacks %q:\n%s", part, r.out)
			}
		}
	}
	// moves puts a commit on main that the branch lacks, as origin has it
	// but this clone has not fetched it.
	moves := func(path string) func(w *world) {
		return func(w *world) {
			branch := w.git("branch", "--show-current")
			stale := w.git("rev-parse", "origin/main")
			w.git("switch", "-q", "main")
			w.write("work/"+path, "package main\n// other\n")
			w.git("add", "-A")
			w.git("commit", "-q", "-m", "main moves")
			w.git("push", "-q", "origin", "main")
			w.git("update-ref", "refs/remotes/origin/main", stale)
			w.git("switch", "-q", branch)
		}
	}
	refused := func(t *testing.T, r result) {
		t.Helper()
		if r.checked || r.pushed || strings.Contains(r.out, "## Pre-push review") {
			t.Errorf("a refused ship ran a check or pushed:\n%s", r.out)
		}
	}
	listed := func(state string) func(w *world) {
		return func(w *world) { w.write("gh/pr-list-all", `[{"number":7,"state":"`+state+`"}]`) }
	}
	t.Run("merged", func(t *testing.T) {
		r := ship(t, listed("MERGED"))
		says(t, r, merged, "7")
		refused(t, r)
	})
	t.Run("closed", func(t *testing.T) {
		r := ship(t, listed("CLOSED"))
		says(t, r, closed, "7")
		refused(t, r)
	})
	for name, args := range map[string][]string{"conflict": nil, "conflict, --no-check": {"--no-check"}} {
		t.Run(name, func(t *testing.T) {
			r := ship(t, moves("cmd/x.go"), args...)
			says(t, r, conflict, "")
			refused(t, r)
		})
	}
	t.Run("behind, clean", func(t *testing.T) {
		if r := ship(t, moves("cmd/y.go")); !r.checked || !r.pushed {
			t.Errorf("a clean branch behind main did not ship:\n%s", r.out)
		}
	})
	t.Run("merged while the check runs", func(t *testing.T) {
		r := ship(t, func(w *world) {
			w.write("gh/pr-list-open", `[{"number":7}]`)
			w.write("work/Makefile", "check:\n\t@echo ran >> \"$$WORLD/checks\"; echo '[{\"number\":7,\"state\":\"MERGED\"}]' > \"$$WORLD/gh/pr-list-all\"\n")
			w.git("add", "-A")
			w.git("commit", "-q", "-m", "make merges")
		})
		says(t, r, mergedDuring, "7")
		if !r.checked || r.pushed {
			t.Errorf("a PR that merged during the check was pushed to, or no check ran:\n%s", r.out)
		}
	})
	t.Run("fetch fails", func(t *testing.T) {
		r := ship(t, func(w *world) { w.git("remote", "set-url", "origin", w.dir+"/gone.git") })
		says(t, r, noFetch, "")
		if !r.checked {
			t.Errorf("a failed fetch stopped the check:\n%s", r.out)
		}
	})
}

// Ship runs make check once per commit in a worktree: at a HEAD whose check
// passed it runs none; at a new HEAD it runs again; one that is running
// gives its result to a second ship, which waits; a check that failed, was
// killed, or left a record that cannot be read or written never counts as
// passed; the waiting line of the heavy lock reaches ship's output
// (sdlc-87t5). The lines are the golden file's, in order.
func TestScenarioShipChecksOncePerCommit(t *testing.T) {
	raw, err := os.ReadFile("testdata/ship-check.golden")
	if err != nil {
		t.Fatal(err)
	}
	golden := strings.Split(strings.TrimSpace(string(raw)), "\n")
	const passed, didNot = 0, 2
	const check = "check:\n\t@echo ran >> \"$$WORLD/checks\"\n"
	// world is a branch with a make check that logs its runs.
	branch := func(t *testing.T, makefile string) (w *world, ship func() (string, error), runs func() int, gitDir string) {
		t.Helper()
		w, bead := gateWorld(t, `{"findings":0}`)
		w.write("work/Makefile", makefile)
		w.git("add", "-A")
		w.git("commit", "-q", "-m", "make")
		gitDir = w.git("rev-parse", "--absolute-git-dir")
		ship = func() (string, error) {
			return w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship gates the push")
		}
		runs = func() int { b, _ := os.ReadFile(w.dir + "/checks"); return strings.Count(string(b), "ran\n") }
		return w, ship, runs, gitDir
	}
	short := func(w *world) string { return w.git("rev-parse", "--short", "HEAD") }
	says := func(t *testing.T, out string, line int, sha string) {
		t.Helper()
		if want := strings.ReplaceAll(golden[line], "<short sha>", sha); !strings.Contains(out, want) {
			t.Errorf("the output lacks %q:\n%s", want, out)
		}
	}
	t.Run("passed at this HEAD, new at the next", func(t *testing.T) {
		w, ship, runs, _ := branch(t, check)
		if out, err := ship(); err != nil || runs() != 1 {
			t.Fatalf("the first ship: %v, %d runs\n%s", err, runs(), out)
		}
		w.write("gh/pr-list-open", `[{"number":9}]`)
		out, err := ship()
		if err != nil || runs() != 1 {
			t.Fatalf("a second ship at one HEAD ran make check again: %v, %d runs\n%s", err, runs(), out)
		}
		says(t, out, passed, short(w))
		w.fixed("cmd/x.go")
		if out, err := ship(); err != nil || runs() != 2 {
			t.Errorf("a ship at a new HEAD did not run make check: %v, %d runs\n%s", err, runs(), out)
		}
	})
	t.Run("a running check gives its result", func(t *testing.T) {
		for _, pass := range []bool{true, false} {
			t.Run(strconv.FormatBool(pass), func(t *testing.T) {
				w, ship, runs, gitDir := branch(t, check)
				sleeper := exec.Command("sleep", "120")
				if err := sleeper.Start(); err != nil {
					t.Fatal(err)
				}
				must(t, os.WriteFile(gitDir+"/sdlc-check-running", []byte(fmt.Sprintf("%s %[2]d %[2]d", w.git("rev-parse", "HEAD"), sleeper.Process.Pid)), 0o644))
				go func() {
					// ship has read its base and, within seconds even under load, reaches make check
					for range 120 {
						if strings.Contains(w.calls(), "--state all --head") {
							break
						}
						time.Sleep(time.Second)
					}
					time.Sleep(10 * time.Second)
					if pass {
						_ = os.WriteFile(gitDir+"/sdlc-check-passed", []byte(w.git("rev-parse", "HEAD")), 0o644)
					}
					_ = sleeper.Process.Kill()
					_ = sleeper.Wait()
				}()
				out, err := ship()
				if runs() != 0 {
					t.Errorf("pass=%v: the second ship ran make check of its own:\n%s", pass, out)
				}
				if pass {
					says(t, out, passed, short(w))
					if err != nil {
						t.Errorf("a first ship that passed did not let the second push: %v\n%s", err, out)
					}
				} else {
					says(t, out, didNot, short(w))
					if err == nil {
						t.Errorf("a first ship that did not pass let the second push:\n%s", out)
					}
				}
			})
		}
	})
	t.Run("a second ship on the machine leaves the check to CI", func(t *testing.T) {
		// a check holds while $WORLD/hold stands, so the first ship's waits
		// for the second; a second worktree has its own check records
		w, ship, runs, _ := branch(t, "check:\n\t@echo ran >> \"$$WORLD/checks\"; touch \"$$WORLD/started\"; while [ -f \"$$WORLD/hold\" ]; do sleep 0.1; done\n")
		w.write("work/.github/workflows/check.yml", "jobs:\n  check:\n    steps:\n      - run: make check\n")
		w.git("add", "-A")
		w.git("commit", "-q", "-m", "ci")
		hold := w.dir + "/hold"
		must(t, os.WriteFile(hold, nil, 0o644))
		release := time.AfterFunc(2*time.Minute, func() { _ = os.Remove(hold) }) // a check that should not have run ends
		defer release.Stop()
		second := w.dir + "/second"
		w.git("worktree", "add", "-q", "-b", "second", second)
		ship2 := func() (string, error) {
			return w.run(second, shape, sdlcBin, "ship", "--closes", "none", "--title", "feat: ship gates the push")
		}
		done := make(chan error, 1)
		var first string
		go func() { var err error; first, err = ship(); done <- err }()
		for range 600 {
			if _, err := os.Stat(w.dir + "/started"); err == nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		out, err := ship2()
		if err != nil || runs() != 1 || !strings.Contains(out, "make check skipped: 1 ship waits on the test lock; CI runs it") {
			t.Errorf("the second ship did not leave make check to CI: %v, %d runs\n%s", err, runs(), out)
		}
		// a repo whose CI runs no make check runs its own, queue or not
		for _, args := range [][]string{{"rm", "-q", ".github/workflows/check.yml"}, {"commit", "-q", "-m", "no ci"}} {
			if out, err := w.run(second, "", "git", args...); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
		went := make(chan string, 1)
		go func() { out, _ := ship2(); went <- out }()
		for i := 0; i < 600 && runs() < 2; i++ {
			time.Sleep(100 * time.Millisecond)
		}
		_ = os.Remove(hold)
		if out := <-went; runs() != 2 || strings.Contains(out, "make check skipped") {
			t.Errorf("a ship with no CI to leave it to skipped make check: %d runs\n%s", runs(), out)
		}
		if err := <-done; err != nil || strings.Contains(first, "make check skipped") {
			t.Errorf("the first ship did not run its make check: %v\n%s", err, first)
		}
	})
	t.Run("a sweep's builder leaves the check to CI that checks every PR", func(t *testing.T) {
		const onPR, step = "on:\n  pull_request:\n", "jobs:\n  check:\n    steps:\n      - run: make check\n"
		const skipped = "make check skipped: a sweep's builder leaves it to CI\n"
		const headless = "SDLC_HEADLESS=1"
		for _, c := range []struct {
			name, env, workflow string
			runs                int // after a first push and one at a new HEAD
		}{
			{"a sweep's builder", headless, onPR + step, 0},
			{"a ship by hand", "", onPR + step, 2},
			{"CI is a secrets scan", headless, onPR + "jobs:\n  gitleaks:\n    steps:\n      - run: gitleaks\n", 2},
			{"CI filters by paths", headless, "on:\n  pull_request:\n    paths: ['src/**']\n" + step, 2},
			{"no workflow", headless, "", 2},
		} {
			t.Run(c.name, func(t *testing.T) {
				w, ship, runs, _ := branch(t, check)
				if c.env != "" {
					w.env = append(w.env, c.env)
				}
				if c.workflow != "" {
					w.write("work/.github/workflows/check.yml", c.workflow)
					w.git("add", "-A")
					w.git("commit", "-q", "-m", "ci")
				}
				w.script("claude", noPlugins+"cat > \"$WORLD/prompt\"\ncat \"$WORLD/answer\"")
				for push := range 2 {
					out, err := ship()
					if err != nil || runs() != c.runs*(push+1)/2 || strings.Contains(out, skipped) != (c.runs == 0) {
						t.Fatalf("push %d: %v, %d runs\n%s", push+1, err, runs(), out)
					}
					if pushed := w.must(w.dir, "git", "--git-dir=origin.git", "rev-parse", w.git("branch", "--show-current")); pushed != w.git("rev-parse", "HEAD") {
						t.Errorf("push %d did not reach origin", push+1)
					}
					p, _ := os.ReadFile(w.dir + "/prompt")
					if strings.Contains(string(p), "make check has passed at HEAD") != (c.runs > 0) || strings.Contains(string(p), "CI runs it after the push, and") != (c.runs == 0) {
						t.Errorf("push %d: the reviewer is not told whether make check passed:\n%s", push+1, p)
					}
					w.write("gh/pr-list-open", `[{"number":9}]`)
					w.fixed("cmd/x.go")
				}
			})
		}
		t.Run("a ship by hand refuses a red check", func(t *testing.T) {
			w, ship, runs, _ := branch(t, "check:\n\t@echo ran >> \"$$WORLD/checks\"; exit 1\n")
			w.write("work/.github/workflows/check.yml", onPR+step)
			w.git("add", "-A")
			w.git("commit", "-q", "-m", "ci")
			if out, err := ship(); err == nil || runs() != 1 || !strings.Contains(out, "not shipped: make check failed:") {
				t.Errorf("%v, %d runs\n%s", err, runs(), out)
			}
		})
	})
	t.Run("the heavy lock's waiting line reaches the output", func(t *testing.T) {
		_, ship, _, _ := branch(t, "check:\n\t@echo 'heavy-locked: waiting for pid 7 (/r: go test), held 3 min' >&2\n")
		out, err := ship()
		if err != nil || !strings.Contains(out, "heavy-locked: waiting for pid 7 (/r: go test), held 3 min") {
			t.Errorf("the waiting line did not reach ship's output: %v\n%s", err, out)
		}
	})
	t.Run("fails safe", func(t *testing.T) {
		for _, c := range []struct {
			name, makefile string
			prep           func(w *world, gitDir string)
			again          int // runs after a second ship at the same HEAD
		}{
			{"check failed", "check:\n\t@echo ran >> \"$$WORLD/checks\"; exit 1\n", func(*world, string) {}, 2},
			{"killed", check, func(w *world, gitDir string) {
				must(t, os.WriteFile(gitDir+"/sdlc-check-running", []byte(w.git("rev-parse", "HEAD")+" 2147483 2147483"), 0o644))
			}, 1},
			{"record older than a check can run, its pids alive", check, func(w *world, gitDir string) {
				rec := gitDir + "/sdlc-check-running"
				must(t, os.WriteFile(rec, []byte(fmt.Sprintf("%s %d %[2]d", w.git("rev-parse", "HEAD"), os.Getpid())), 0o644))
				old := time.Now().Add(-4 * time.Hour)
				must(t, os.Chtimes(rec, old, old))
			}, 1},
			{"record unreadable or unwritable", check, func(_ *world, gitDir string) { must(t, os.Mkdir(gitDir+"/sdlc-check-passed", 0o755)) }, 2},
		} {
			t.Run(c.name, func(t *testing.T) {
				w, ship, runs, gitDir := branch(t, c.makefile)
				c.prep(w, gitDir)
				_, _ = ship()
				_, _ = ship()
				if got := runs(); got != c.again {
					t.Errorf("%d runs after two ships, want %d", got, c.again)
				}
			})
		}
	})
}

// Ship runs golangci-lint on the Go packages the change touches before it
// commits or starts make check: what is staged with --commit, else what the
// branch changes. Its findings stop the ship with no commit and no make
// check; a repo with no golangci-lint config or a change with no Go file skips
// it, and a golangci-lint that crashes prints one line and ships as today
// (sdlc-xh8u). The fake's contract is TestGolangciLintContract.
func TestScenarioShipLintsBeforeCommit(t *testing.T) {
	const finding = "cmd/y.go:1:1: Error return value of `os.Remove` is not checked (errcheck)"
	type result struct {
		out, lint string
		err       error
		committed bool
		checked   bool
	}
	// ship ships the gate's branch, whose commit changes cmd/x.go, with a
	// make check that logs its run and a golangci-lint that logs its args and
	// answers code with said; stage, if any, is staged and shipped with --commit.
	ship := func(t *testing.T, config bool, code int, said string, stage ...string) result {
		t.Helper()
		w, bead := gateWorld(t, `{"findings":0}`)
		w.write("work/Makefile", "check:\n\t@echo ran >> \"$$WORLD/checks\"\n")
		if config {
			w.write("work/.golangci.yml", "version: \"2\"\n")
		}
		w.git("add", "-A")
		w.git("commit", "-q", "-m", "make")
		w.write("lint-out", said)
		w.script("golangci-lint", fmt.Sprintf(`echo "$*" >> "$WORLD/lint.log"
cat "$WORLD/lint-out"
exit %d`, code))
		args := []string{"ship", "--closes", bead, "--title", "feat: ship gates the push"}
		before := w.git("rev-parse", "HEAD")
		if len(stage) > 0 {
			for _, p := range stage {
				w.write("work/"+p, "package main\n")
			}
			w.git("add", "-A")
			w.write("msg", "feat: ship gates the push\n")
			args = append(args, "--commit", w.dir+"/msg")
		}
		out, err := w.sdlc(shape, args...)
		lint, _ := os.ReadFile(w.dir + "/lint.log")
		_, ran := os.Stat(w.dir + "/checks")
		return result{out, string(lint), err, w.git("rev-parse", "HEAD") != before, ran == nil}
	}
	t.Run("staged findings stop it before the commit", func(t *testing.T) {
		r := ship(t, true, 1, finding+"\n1 issues:\n", "cmd/y.go", "internal/z/z.go", "README.md")
		if r.err == nil || !strings.Contains(r.out, "not shipped: golangci-lint found problems in ./cmd ./internal/z") || !strings.Contains(r.out, finding) {
			t.Fatalf("lint findings did not stop the ship with them: %v\n%s", r.err, r.out)
		}
		if r.committed || r.checked || r.lint != "run ./cmd ./internal/z\n" {
			t.Errorf("want no commit, no make check and one lint of the staged packages; committed %v, checked %v, lint %q", r.committed, r.checked, r.lint)
		}
	})
	t.Run("the branch's findings stop it before make check without --commit", func(t *testing.T) {
		r := ship(t, true, 1, finding+"\n")
		if r.err == nil || !strings.Contains(r.out, finding) || r.checked || r.lint != "run ./cmd\n" {
			t.Fatalf("lint findings on the branch did not stop the ship before make check: %v, checked %v, lint %q\n%s", r.err, r.checked, r.lint, r.out)
		}
	})
	t.Run("no golangci-lint config: no lint", func(t *testing.T) {
		r := ship(t, false, 1, finding+"\n", "cmd/y.go")
		if r.lint != "" || !r.committed || !r.checked {
			t.Fatalf("a repo without a golangci-lint config was linted or stopped: lint %q, committed %v, checked %v\n%s", r.lint, r.committed, r.checked, r.out)
		}
	})
	t.Run("no Go change: no lint", func(t *testing.T) {
		r := ship(t, true, 1, finding+"\n", "README.md", "cmd/testdata/t.go", ".golangci-rules/r.go")
		if r.lint != "" || !r.committed || !r.checked {
			t.Fatalf("a change with no Go package was linted or stopped: lint %q, committed %v, checked %v\n%s", r.lint, r.committed, r.checked, r.out)
		}
	})
	t.Run("a crash ships as today", func(t *testing.T) {
		r := ship(t, true, 3, "Error: unknown linters: 'nosuch'\nThe command is terminated due to an error\n", "cmd/y.go")
		want := "pre-commit lint skipped: golangci-lint failed (exit status 3: Error: unknown linters: 'nosuch'); make check lints\n"
		if !strings.Contains(r.out+"\n", want) || strings.Contains(r.out, "terminated") || !r.committed || !r.checked {
			t.Fatalf("a crashing golangci-lint did not say so in one line and ship on: committed %v, checked %v\n%s", r.committed, r.checked, r.out)
		}
	})
}

// The fake golangci-lint above answers as the real one does: findings on
// stdout and exit 1; a clean package exits 0; a fault, here a bad config,
// exits with another code.
func TestGolangciLintContract(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the real golangci-lint: make audit runs it")
	}
	if _, err := exec.LookPath("golangci-lint"); err != nil {
		t.Skip("golangci-lint is not installed; make check needs it, so CI has it")
	}
	dir := t.TempDir()
	put := func(p, s string) {
		must(t, os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o755))
		must(t, os.WriteFile(filepath.Join(dir, p), []byte(s), 0o644))
	}
	put("go.mod", "module m\n\ngo 1.24\n")
	put("a/a.go", "package a\n\nimport \"os\"\n\nfunc F() { os.Remove(\"x\") }\n")
	put("b/b.go", "package b\n")
	put(".golangci.yml", "version: \"2\"\nlinters:\n  default: none\n  enable: [errcheck]\n")
	lint := func(pkg string) (string, int) {
		cmd := exec.Command("golangci-lint", "run", pkg)
		cmd.Dir, cmd.Env = dir, append(os.Environ(), "GOLANGCI_LINT_CACHE="+t.TempDir())
		out, _ := cmd.CombinedOutput()
		return string(out), cmd.ProcessState.ExitCode()
	}
	if out, code := lint("./a"); code != 1 || !strings.Contains(out, "a/a.go:5:") || !strings.Contains(out, "(errcheck)") {
		t.Errorf("findings: want exit 1 with the finding; exit %d\n%s", code, out)
	}
	if out, code := lint("./b"); code != 0 {
		t.Errorf("clean: want exit 0; exit %d\n%s", code, out)
	}
	put(".golangci.yml", "version: \"2\"\nlinters:\n  enable: [nosuch]\n")
	if out, code := lint("./b"); code == 0 || code == 1 || !strings.HasPrefix(out, "Error: ") {
		t.Errorf("fault: want an exit other than 0 and 1, its first line an error; exit %d\n%s", code, out)
	}
}

// A re-run given its PR's own body drops the Pre-push review section up to
// the blank line that ends it, keeps the text set off after it, and drops
// the Closes lines only when the run names beads to close.
func TestWithoutShipped(t *testing.T) {
	body := "Why.\n\n## Pre-push review\n\nhaiku, $0.10: 1 findings, 0 fixed, 0 declined\nrated low\n\nNotes stay.\n\nCloses: sdlc-a\n"
	if got, want := withoutShipped(body, nil), "Why.\n\nNotes stay.\n\nCloses: sdlc-a\n"; got != want {
		t.Errorf("--closes none: got %q, want %q", got, want)
	}
	if got := withoutShipped(body, []bead{{ID: "sdlc-a"}}); strings.Contains(got, "Closes:") || strings.Contains(got, "rated low") || !strings.Contains(got, "Notes stay.") {
		t.Errorf("with closes: got %q", got)
	}
	if got, want := withoutShipped("Why.\n\n## Pre-push review\n\nrated low\n", nil), "Why.\n"; got != want {
		t.Errorf("section last: got %q, want %q", got, want)
	}
}
