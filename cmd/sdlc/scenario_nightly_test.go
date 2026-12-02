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
// #2, which no one reviewed), bd lint's findings on open epics, a bead
// deferred with no date or owner, an epic whose beads do not add up to its
// goal or that no longer serves the North Star (judged against the North
// Star's own text), and mnemd lint's findings on
// the vault; each is in the health line and lands as a bead under the health
// epic. A night whose beads fail to file (an injected fault) reads them all
// again the next night; a second good night files none again and reads no
// escape twice (sdlc-tj6p).
func TestScenarioHealthNightlyChecks(t *testing.T) {
	w := newWorld(t)
	for _, c := range []struct{ subject, a, b string }{{"feat: a (#1)", "1", ""}, {"feat: b (#2)", "1", "1"}, {"fix: a (#3)", "2", "2"}} {
		w.write("work/a.go", "package main\n\nfunc A() int {\n\treturn "+c.a+"\n}\n")
		if c.b != "" {
			w.write("work/b.go", "package main\n\nfunc B() int {\n\treturn "+c.b+"\n}\n")
		}
		w.git("add", "-A")
		w.git("commit", "-q", "-m", c.subject)
	}
	w.git("push", "-q", "origin", "main")
	ago := func(h int) string { return time.Now().UTC().Add(-time.Duration(h) * time.Hour).Format(time.RFC3339) }
	w.write("gh/pr-list-merged", `[{"number":3,"title":"fix: a","mergedAt":"`+ago(1)+`"},
{"number":2,"title":"feat: b","mergedAt":"`+ago(2)+`"},
{"number":1,"title":"feat: a","mergedAt":"`+ago(3)+`","reviews":[{"author":{"login":"cubic-dev-ai"},"body":"ok"}]}]`)
	epic, _ := w.epic()
	iced := w.bd("create", "Ice it", "--parent", epic, "-t", "task", "--acceptance", "x", "--silent")
	w.bd("defer", iced)
	w.script("claude", noPlugins+`p=$(cat); case "$p" in *"You check epics"*"the work ships"*)
printf '%s\n' '{"type":"result","total_cost_usd":0.03,"result":"[{\"epic\":\"`+epic+`\",\"adds_up\":false,\"why\":\"no bead ships it\",\"serves\":false,\"serves_why\":\"it moves no measure\"}]"}';; esac`)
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
	if out := night(); !strings.Contains(out, "fix #3 blames #1") || !strings.Contains(out, "not filed") {
		t.Fatalf("a night whose beads fail to file:\n%s", out)
	}
	must(t, os.Remove(w.dir+"/bd-create.fail"))
	out := night()
	for _, want := range []string{
		"review escapes: fix #3 blames #1, reviewed by cubic",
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
	if strings.Contains(out, "blames #2") {
		t.Errorf("an escape no one reviewed was listed:\n%s", out)
	}
	if log, _ := os.ReadFile(w.dir + "/state/sdlc/health/log.tsv"); !strings.Contains(string(log), "nightly: review escapes: fix #3 blames #1") {
		t.Errorf("the health log holds no nightly escape line:\n%s", log)
	}
	filed := w.bd("list", "--title-contains", "", "--limit", "0")
	for _, want := range []string{"Review escape: fix #3 blames #1", "bd lint: " + epic, iced + " under", epic + "'s beads do not add up", "The vault passes mnemd lint"} {
		if !strings.Contains(filed, want) {
			t.Errorf("no bead %q filed:\n%s", want, filed)
		}
	}
	out = night()
	if strings.Contains(out, "filed under") || strings.Contains(out, "blames #1") {
		t.Errorf("a second night filed again or read an escape twice:\n%s", out)
	}
}
