package main

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

// A builder that meets a check that does not fit objects to it and goes on:
// its work is committed, and the sweep builds the epic's next bead. The
// objections to one check, however its name is cased or spaced, gather on one
// bead for dk with their count in its title, which no sweep builds; another
// check, or one whose bead dk has closed, gets a bead of its own (sdlc-1j1x).
func TestScenarioObject(t *testing.T) {
	w := newWorld(t)
	epic, first := w.epic()
	second := w.bd("create", "Build the next", "--parent", epic, "--silent")
	w.script("claude", noPlugins+`id=$(sed -n 's/^Build bead \([^ ]*\).*/\1/p')
[ -n "$id" ] || exit 0
echo "$id" >> "$WORLD/built"
"`+sdlcBin+`" object 'Epic  Check' --on "$id" --why "it asks for a word,
not for work" >> "$WORLD/objected" 2>&1 || exit 1
echo "// $id" >> main.go && git add -A && git commit -q -m "work on $id" && echo "$id" >> "$WORLD/committed"`)
	if got, err := w.sdlc("", "sweep"); err != nil {
		t.Fatalf("the sweep failed: %v\n%s", err, got)
	}
	read := func(name string) string { b, _ := os.ReadFile(w.dir + "/" + name); return string(b) }
	if want := first + "\n" + second + "\n"; read("built") != want || read("committed") != want {
		t.Fatalf("built %q, committed after the objection %q, want both %q\n%s", read("built"), read("committed"), want, read("objected"))
	}

	type objection struct {
		bead
		said []comment
	}
	gathered := func() map[string]objection {
		t.Helper()
		var all []bead
		must(t, json.Unmarshal([]byte(w.bd("list", "--label", "objection", "--json")), &all))
		by := map[string]objection{}
		for _, b := range all {
			o := objection{bead: b}
			must(t, json.Unmarshal([]byte(w.bd("comments", b.ID, "--json")), &o.said))
			by[b.Title] = o
		}
		return by
	}
	got := gathered()
	o, ok := got["dk rules on Epic Check: 2 objections"]
	if len(got) != 1 || !ok || !needsDK(o.bead) || len(o.said) != 2 {
		t.Fatalf("want one needs-dk bead with two objections, got %+v", got)
	}
	for _, id := range []string{first, second} {
		if !slices.ContainsFunc(o.said, func(c comment) bool { return c.Text == "Objection on "+id+": it asks for a word, not for work" }) {
			t.Errorf("no objection names %s and why: %+v", id, o.said)
		}
	}
	if st, err := w.sdlc("", "status", o.ID); err != nil || !strings.Contains(st, "waiting on dk") {
		t.Errorf("status does not show dk the objections: %v\n%s", err, st)
	}

	object := func(check, on string) string {
		t.Helper()
		out, err := w.sdlc("", "object", check, "--on", on, "--why", "no fit")
		if err != nil {
			t.Fatalf("sdlc object: %v\n%s", err, out)
		}
		return out
	}
	w.bd("comments", "add", o.ID, "a note, not an objection")
	if out := object("epic check", "PR #9"); !strings.HasPrefix(out, "recorded on "+o.ID+" for dk: 3 objections to epic check. Go on with the work") {
		t.Errorf("the third objection: %s", out)
	}
	if _, ok := gathered()["dk rules on Epic Check: 3 objections"]; !ok {
		t.Errorf("the title does not hold the new count: %+v", gathered())
	}
	object("unchecked cut "+strings.Repeat("long ", 30), first)
	if st, err := w.sdlc("", "status"); err != nil || strings.Contains(st, "unchecked cut: ") {
		t.Errorf("status takes a check's name for a cut recommended to dk: %v\n%s", err, st)
	}
	w.bd("close", o.ID, "--reason", "dk changed it")
	object("epic check", first)
	got = gathered()
	if _, ok := got["dk rules on epic check: 1 objection"]; !ok || len(got) != 2 {
		t.Errorf("want a new bead for the closed one's check and one for the long name, got %+v", got)
	}
	for title := range got {
		if len([]rune(title)) > maxTitle || !strings.HasSuffix(title, ": 1 objection") {
			t.Errorf("title %q is over %d characters or hides its count", title, maxTitle)
		}
	}
	if out, err := w.sdlc("", "object", "epic check", "--on", first, "--why", " "); err == nil {
		t.Errorf("an objection with no reason was recorded: %s", out)
	}
	w.script("bd", "echo 'database is locked' >&2; exit 1")
	if out, err := w.sdlc("", "object", "epic check", "--on", first, "--why", "no fit"); err == nil || !strings.Contains(out, "go on with the work") {
		t.Errorf("an objection bd did not take: %v\n%s", err, out)
	}
}

// Each headless run of a sweep is told when to object to a check, on the bead
// or PR at hand, and which checks are not open to it; the triage run's tools
// let it (sdlc-1j1x). The commands and the named exceptions are checked, not
// the prose.
func TestPromptsSayWhenToObject(t *testing.T) {
	b := bead{ID: "e.7"}
	prompts := map[string]string{
		"build":  buildPrompt(b, "", "", ""),
		"ship":   shipPrompt(b, ""),
		"check":  checkPrompt(b),
		"triage": triagePrompt(b, "e", "stopped twice", false),
	}
	for name, p := range map[string]pr{"rebase": {Number: 9, Mergeable: conflicting}, "answer": {Number: 9}} {
		_, prompts[name] = fixPrompt(p, "")
	}
	for name, prompt := range prompts {
		on := "--on 'e.7'"
		if name == "rebase" || name == "answer" {
			on = "--on 'PR #9'"
		}
		for _, want := range []string{"sdlc object '", on, "secrets, real rows in git, sharing, deleting"} {
			if !strings.Contains(prompt, want) {
				t.Errorf("the %s prompt lacks %q", name, want)
			}
		}
	}
	if !slices.Contains(triageTools, "Bash(sdlc object:*)") {
		t.Error("a triage run is told to object and may not run sdlc object")
	}
	if skill := readRepoFile(t, "skills/bruce/SKILL.md"); !strings.Contains(skill, "sdlc object '") || !strings.Contains(skill, "secrets, real rows in git, sharing, deleting") {
		t.Error("skills/bruce/SKILL.md does not say when to object to a check")
	}
}
