package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// The nightly health run, in each repo --tournaments names, reports each
// review escape since its last read with who reviewed the escaped PR (not
// #2, which no one reviewed, nor #4, whose fix a model judges a reviewer
// could not have seen in its diff: it sets that one aside, sdlc-cfuf), bd lint's findings on open epics, a bead
// deferred with no date or owner, an epic whose beads do not add up to its
// goal or that no longer serves the North Star (judged against the North
// Star's own text; a verdict that would cut a bead closed before the run is
// set aside, sdlc-5lkt), and mnemd lint's findings on
// the vault; each is in the health line and lands as a bead under the health
// epic. A night whose beads fail to file (an injected fault) reads them all
// again the next night; a second good night files none again and reads no
// escape twice (sdlc-tj6p), not even the fix at main's tip, which GitHub
// dates a second after its commit (sdlc-v2y3.64). Fix #3 blames #1 and #6, both reviewed: one
// escape, so one line and one bead (sdlc-5t2x). A bead typed bug but
// written as a task is retyped task, not filed as lacking Steps to Reproduce,
// and the epic check sees each bead's goal and the beads elsewhere that name
// the epic, so a part covered outside it is not called missing (sdlc-xotn).
// Fix #7 brings a test of its own, which answers it: listed, and no bead
// (sdlc-htzp); #3, which brings none, files one.
func TestScenarioHealthNightlyChecks(t *testing.T) {
	w := newWorld(t)
	for _, c := range []struct{ subject, file, name, v string }{
		{"feat: a (#1)", "a", "A", "1"}, {"feat: b (#2)", "b", "B", "1"}, {"feat: d (#6)", "d", "D", "1"},
		{"fix: a (#3)", "a", "A", "2"}, {"fix: d (#3)", "d", "D", "2"}, {"fix: b (#3)", "b", "B", "2"},
		{"feat: e (#8)", "e", "E", "1"}, {"fix: e (#7)", "e", "E", "2"},
		{"feat: c (#4)", "c", "C", "1"}, {"fix: c (#5)", "c", "C", "2"},
	} {
		w.write("work/"+c.file+".go", "package main\n\nfunc "+c.name+"() int {\n\treturn "+c.v+"\n}\n")
		if c.subject == "fix: e (#7)" {
			w.write("work/e_test.go", "package main\n")
		}
		w.git("add", "-A")
		if c.subject == "fix: a (#3)" || c.subject == "fix: d (#3)" { // #3 fixes a, d and b in one commit
			continue
		}
		w.git("commit", "-q", "-m", c.subject)
	}
	w.git("push", "-q", "origin", "main")
	ago := func(h int) string { return time.Now().UTC().Add(-time.Duration(h) * time.Hour).Format(time.RFC3339) }
	// GitHub dates #5, main's tip, a second after its commit: the night that
	// read up to the tip has read #5 (sdlc-v2y3.64: #875 was filed twice)
	tip, err := time.Parse(time.RFC3339, strings.TrimSpace(w.git("log", "-1", "--format=%cI")))
	must(t, err)
	w.write("gh/pr-list-merged", `[{"number":6,"title":"feat: d","mergedAt":"`+ago(2)+`","reviews":[{"author":{"login":"copilot-pull-request-reviewer"},"body":"ok"}]},
{"number":5,"title":"fix: c","body":"a setting changed after #4 merged","mergedAt":"`+tip.Add(time.Second).UTC().Format(time.RFC3339)+`"},
{"number":4,"title":"feat: c","mergedAt":"`+ago(2)+`","reviews":[{"author":{"login":"cubic-dev-ai"},"body":"ok"}]},
{"number":8,"title":"feat: e","mergedAt":"`+ago(3)+`","reviews":[{"author":{"login":"cubic-dev-ai"},"body":"ok"}]},
{"number":7,"title":"fix: e","mergedAt":"`+ago(1)+`"},
{"number":3,"title":"fix: a","mergedAt":"`+ago(1)+`"},
{"number":2,"title":"feat: b","mergedAt":"`+ago(2)+`"},
{"number":1,"title":"feat: a","mergedAt":"`+ago(3)+`","reviews":[{"author":{"login":"cubic-dev-ai"},"body":"ok"}]}]`)
	epic, _ := w.epic()
	iced := w.bd("create", "Ice it", "--parent", epic, "-t", "task", "--acceptance", "x", "--silent")
	w.bd("defer", iced)
	// a second epic whose verdict cites a bead closed before the run: it is
	// built, so no finding asks to cut it (sdlc-5lkt)
	built := w.bd("create", "Built epic", "-t", "epic", "-d", "Ship the other thing.\n\n## Success Criteria\n\n- It ships.", "--silent")
	done := w.bd("create", "Done part", "--parent", built, "-t", "task", "--acceptance", "x", "--silent")
	w.bd("close", done)
	mistyped := w.bd("create", "Typed bug in error", "--parent", epic, "-t", "bug", "--acceptance", "x", "--silent",
		"--description", "## Goal\n\nThe settle step reads a fix's bead state.")
	w.bd("create", "Confirm the lesson was shown", "-t", "task", "--acceptance", "x", "--silent",
		"--description", "## Goal\n\nThe second half of "+epic+"'s goal.")
	w.script("claude", noPlugins+`p=$(cat); case "$p" in *"You check epics"*"The settle step reads a fix's bead state"*"Confirm the lesson was shown"*"the work ships"*)
printf '%s\n' '{"type":"result","total_cost_usd":0.03,"result":"[{\"epic\":\"`+epic+`\",\"adds_up\":false,\"why\":\"no bead ships it\",\"serves\":false,\"serves_why\":\"it moves no measure\"},{\"epic\":\"`+built+`\",\"adds_up\":false,\"why\":\"`+done+` serves none of the goal; cut it\",\"cut\":\"`+done+`\",\"serves\":true,\"serves_why\":\"ok\"}]"}';;
*"You judge review escapes"*"a setting changed after #4 merged"*"+	return 2"*)
printf '%s\n' '{"type":"result","total_cost_usd":0.02,"result":"[{\"fix\":3,\"pr\":1,\"seen\":true,\"why\":\"\"},{\"fix\":5,\"pr\":4,\"seen\":false,\"why\":\"a setting outside the repo changed\"}]"}';; esac`)
	w.write("vault/.mnemd/.keep", "")
	w.write("vault-lint", "ab12\tpeople/x.md\tmissing-field\tno kind\n")

	night := func() string {
		t.Helper()
		out, err := w.run(w.work, "", sdlcBin, "health", "--root", w.dir+"/projects", "--tournaments", w.work)
		if err != nil {
			t.Fatalf("sdlc health --tournaments: %v\n%s", err, out)
		}
		return out
	}
	bdPath, err := exec.LookPath("bd")
	must(t, err)
	w.script("bd", `[ "$1" = create ] && [ -e "$WORLD/bd-create.fail" ] && { echo "bd: create: broken" >&2; exit 1; }
exec `+bdPath+` "$@"`)
	w.write("bd-create.fail", "")
	if out := night(); !strings.Contains(out, "fix #3 blames #1") || !strings.Contains(out, "not filed") || !strings.Contains(out, "retyped task, written as one: "+mistyped) {
		t.Fatalf("a night whose beads fail to file:\n%s", out)
	}
	must(t, os.Remove(w.dir+"/bd-create.fail"))
	out := night()
	for _, want := range []string{
		"review escapes: fix #3 blames #1 (reviewed by cubic) and #6 (reviewed by copilot)",
		"bd lint: " + epic + " lacks ## Success Criteria",
		iced + " under " + epic + " is deferred with no date or owner",
		epic + "'s beads do not add up to its goal: no bead ships it",
		epic + " no longer serves the North Star: it moves no measure",
		"mnemd lint: 1 finding in the vault, first ab12",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in the run:\n%s", want, out)
		}
	}
	if strings.Contains(out, built+"'s beads do not add up") || !strings.Contains(out, built+"'s verdict would cut "+done+", closed before the run: set aside") {
		t.Errorf("a finding citing a closed bead was raised, or not set aside:\n%s", out)
	}
	if !strings.Contains(out, "fix #7 blames #8, reviewed by cubic, answered by its own test") {
		t.Errorf("an escape whose fix brings a test was not listed as answered:\n%s", out)
	}
	if strings.Contains(out, "blames #2") {
		t.Errorf("an escape no one reviewed was listed:\n%s", out)
	}
	if strings.Contains(out, "fix #5 blames #4") || !strings.Contains(out, "set aside as not in its diff: #5 on #4, a setting outside the repo changed") {
		t.Errorf("an escape no reviewer could have seen in the diff was listed, or not set aside:\n%s", out)
	}
	if log, _ := os.ReadFile(w.dir + "/state/sdlc/health/log.tsv"); !strings.Contains(string(log), "nightly: review escapes: fix #3 blames #1 (reviewed by cubic) and #6") {
		t.Errorf("the health log holds no nightly escape line:\n%s", log)
	}
	filed := w.bd("list", "--title-contains", "", "--limit", "0")
	if n := strings.Count(filed, "Review escape: fix #3"); n != 1 {
		t.Errorf("fix #3, blaming #1 and #6, filed %d beads, not one:\n%s", n, filed)
	}
	escape := w.bd("list", "--title-contains", "Review escape: fix #3", "--json")
	printed, _, _ := strings.Cut(prLines(nil, nil), "0 of the last 0") // what sdlc --outcomes prints
	if printed != "reworked within 30 days: " || !strings.Contains(escape, "'"+printed+"N of the last 50'") || !strings.Contains(escape, "not the North Star's DORA rework count") {
		t.Errorf("the escape bead does not name R33's rework gate by the line sdlc --outcomes prints:\n%s", escape)
	}
	for _, want := range []string{"Review escape: fix #3 blames #1, #6", "bd lint: " + epic, iced + " under", epic + "'s beads do not add up", "The vault passes mnemd lint"} {
		if !strings.Contains(filed, want) {
			t.Errorf("no bead %q filed:\n%s", want, filed)
		}
	}
	if strings.Contains(filed, built+"'s beads do not add up") {
		t.Errorf("a bead was filed asking to cut a closed bead:\n%s", filed)
	}
	if strings.Contains(filed, "bd lint: "+mistyped) || !strings.Contains(w.bd("show", mistyped, "--json"), `"issue_type": "task"`) {
		t.Errorf("a bead typed bug but written as a task was filed as lacking Steps to Reproduce, or not retyped:\n%s", filed)
	}
	if strings.Contains(filed, "fix #7") {
		t.Errorf("a bead was filed for a fix that brings its own test:\n%s", filed)
	}
	if strings.Contains(filed, "blames #4") {
		t.Errorf("a bead was filed for an escape set aside:\n%s", filed)
	}
	out = night()
	if strings.Contains(out, "filed under") || strings.Contains(out, "blames #1") || strings.Contains(out, "#5 on #4") {
		t.Errorf("a second night filed again or read an escape twice:\n%s", out)
	}
}
