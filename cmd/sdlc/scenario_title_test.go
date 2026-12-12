package main

import (
	"os"
	"strings"
	"testing"
)

const (
	aReading = `[{"reads_as":"a second agent checks each change","unclear":"non-builder","notes":"rule 5: non-builder is made up"}]`
	titleOK  = `[{"verdict":"ok"}]`
	misleads = `[{"verdict":"misleads","reason":"it reads as a check, and the goal is a report"}]`
)

// sdlc title gives a title one cold read, under its parent epic's title and
// against --goal, and says so in the line the sweep counts: the first reader
// never sees the goal, the second never sees the title. A flag is advice, so
// a flagged title, a pass and a read that cannot run each say so and exit 0,
// with any style note. A title over 80 characters exits 1 with no model run.
func TestScenarioTitle(t *testing.T) {
	w := newWorld(t)
	epic, _ := w.epic()
	const goal = "sdlc prints a weekly report."
	const title = "a change is done once a non-builder verifies it"
	w.coldReader(aReading, misleads)
	got, err := w.sdlc("", "title", "--parent", epic, "--goal", goal, title)
	if err != nil || got != "cold read: $0.06, fable: flagged: it reads as a check, and the goal is a report\n  style note: rule 5: non-builder is made up" {
		t.Fatalf("flagged: %v\n%s", err, got)
	}
	if m, _ := os.ReadFile(w.dir + "/mnemd-show"); string(m) != "off\n" {
		t.Errorf("the cold reader ran with MNEMD_SHOW=%q, want off: mnemd shows it no nugs", m)
	}
	if p, _ := os.ReadFile(w.dir + "/reading-prompt"); !strings.Contains(string(p), "epic: Ship it | title: "+title) || !strings.Contains(string(p), "## Orwell's rules") || strings.Contains(string(p), goal) {
		t.Errorf("first prompt: %s", p)
	}
	second, _ := os.ReadFile(w.dir + "/verdict-prompt")
	for _, want := range []string{"reads as: a second agent checks each change", "could not place: non-builder", "goal: " + goal, "Wrong emphasis or missing detail is fine"} {
		if !strings.Contains(string(second), want) {
			t.Errorf("the second reader's prompt has no %q: %s", want, second)
		}
	}
	if strings.Contains(string(second), title) || strings.Contains(string(second), "## Orwell's rules") {
		t.Errorf("the second reader saw the title or the style rules: %s", second)
	}
	w.coldReader(`[{"reads_as":"a report","unclear":"","notes":""}]`, titleOK)
	if got, err := w.sdlc("", "title", "--goal", goal, "sdlc prints a weekly report"); err != nil || got != "cold read: $0.06, fable: not flagged" {
		t.Errorf("passed: %v\n%s", err, got)
	}
	// sdlc title keeps no state: the same title is read each time.
	b, _ := os.ReadFile(w.dir + "/reads")
	for range 2 {
		_, _ = w.sdlc("", "title", "--goal", goal, "the same title")
	}
	if a, _ := os.ReadFile(w.dir + "/reads"); len(a)-len(b) != 8 {
		t.Errorf("two sdlc titles ran %d bytes of reads, want four reads", len(a)-len(b))
	}
	for name, answers := range map[string][3]string{ // a reader that says nothing of the title has not passed it
		"noreading":    {`[]`, titleOK, "reading"},
		"blankreading": {`[{"reads_as":" ","unclear":"","notes":""}]`, titleOK, "reading"},
		"noverdict":    {aReading, `[]`, "verdict"},
		"oddverdict":   {aReading, `[{"verdict":"maybe","reason":"it could go either way"}]`, "verdict"},
	} {
		w.coldReader(answers[0], answers[1])
		if got, err := w.sdlc("", "title", "--goal", goal, title); err != nil || !strings.HasSuffix(got, "not read: its answer has no "+answers[2]) {
			t.Errorf("%s: %v\n%s", name, err, got)
		}
	}
	w.coldReader(`[{"reads_as":"","unclear":"non-builder: I cannot tell what this delivers","notes":""}]`, misleads)
	if got, err := w.sdlc("", "title", "--goal", goal, title); err != nil || !strings.Contains(got, "fable: flagged: ") {
		t.Errorf("a reader that names only what it could not place has read the title: %v\n%s", err, got)
	}
	if got, err := w.sdlc("", "title", "--goal", goal, strings.Repeat("x", 81)); err == nil || got != "not read: it has 81 characters; a title has 80 or fewer" {
		t.Errorf("a long title: %v\n%s", err, got)
	}
	if got, err := w.sdlc("", "title", "--goal", "", "no goal to compare"); err != nil || got != "cold read: $0.00, fable: not read: no goal to compare it with" {
		t.Errorf("no goal: %v\n%s", err, got)
	}
	w.script("claude", noPlugins+"exit 1")
	if got, err := w.sdlc("", "title", "--goal", goal, "SPEC.md requires a second agent"); err != nil || got != "cold read: $0.00, fable: not read: claude: exit status 1" {
		t.Errorf("not read: %v\n%s", err, got)
	}
	// A goal that names a file in no git repo is flagged before the bead is
	// filed: no builder can open a PR for it (sdlc-fa9n). A file in a repo,
	// one under the repo's own path, or no path at all adds no line.
	w.coldReader(`[{"reads_as":"a memo skill","unclear":"","notes":""}]`, titleOK)
	got, err = w.sdlc("", "title", "--goal", "~/.claude/skills/decision-memo/SKILL.md asks for options, and "+w.work+"/SPEC.md names it.", "the decision memo asks for options")
	if err != nil || got != "cold read: $0.06, fable: not flagged\n  outside any git repo: ~/.claude/skills/decision-memo/SKILL.md: no builder can open a PR for it; file the bead in the repo that holds the file, or edit it by hand" {
		t.Errorf("a target in no repo: %v\n%s", err, got)
	}
	must(t, os.MkdirAll(w.work+"/skills", 0o755))
	must(t, os.Symlink(w.work+"/skills", w.dir+"/linked"))
	w.coldReader(`[{"reads_as":"a memo skill","unclear":"","notes":""}]`, titleOK)
	if got, err := w.sdlc("", "title", "--goal", "~/linked/skills/new/SKILL.md asks for options.", "the decision memo asks for options"); err != nil || got != "cold read: $0.06, fable: not flagged" {
		t.Errorf("a target through a link into a repo: %v\n%s", err, got)
	}
	w.coldReader(aReading, titleOK)
	if got, err := w.sdlc("", "title", "--parent", "nope-1", "--goal", goal, "SPEC.md requires a second agent"); err != nil || !strings.HasPrefix(got, "cold read: $0.00, fable: not read: parent nope-1: ") {
		t.Errorf("no parent: %v\n%s", err, got)
	}
}
