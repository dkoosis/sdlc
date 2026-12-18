package main

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// An epic whose beads have all closed is checked by a session given only
// the epic, once; the gap bead it files is built in the same sweep
// (sdlc-2o8).
func TestScenarioSweepChecksEpic(t *testing.T) {
	w := newWorld(t)
	epic, bead := w.epic()
	w.bd("close", bead)
	w.write("gh/pr-list-open", `[]`)
	w.script("claude", noPlugins+`p=$(cat)
case "$p" in "Check epic"*) echo "$p" > "$WORLD/check-prompt"; echo >> "$WORLD/checks"; bd create "Fill the gap" --parent `+epic+` --silent > "$WORLD/gap";;
*) echo "$p" | head -1 >> "$WORLD/built";; esac
`)
	got, err := w.sdlc("", "sweep")
	gap, _ := os.ReadFile(w.dir + "/gap")
	g := strings.TrimSpace(string(gap))
	want := epic + " Ship it: checking\n" + epic + " Ship it: opus: gaps filed: " + g + "\n" + g + " Fill the gap: building, limit 1h30m0s\n"
	if err != nil || g == "" || !strings.HasPrefix(got, want) {
		t.Fatalf("got %v\n%s\nwant it to start\n%s", err, got, want)
	}
	if p, _ := os.ReadFile(w.dir + "/check-prompt"); !strings.Contains(string(p), "bd show "+epic) || strings.Contains(string(p), bead) {
		t.Errorf("the checker was not given the epic alone:\n%s", p)
	}
	if c, _ := os.ReadFile(w.dir + "/checks"); len(c) != 1 {
		t.Errorf("the epic was checked %d times, want once:\n%s", len(c), got)
	}
	if b, _ := os.ReadFile(w.dir + "/built"); !strings.Contains(string(b), g) {
		t.Errorf("the gap bead was not built: %q", b)
	}
}

// An epic whose checker finds its work has not yet run is kept open with a
// dated comment, which the sweep prints as still open, and it gets no check
// before that date; a comment whose date does not parse is a check that did
// nothing, and the next sweep checks the epic again (sdlc-qbyb).
func TestScenarioSweepKeepsEpicOpen(t *testing.T) {
	w := newWorld(t)
	epic, bead := w.epic()
	w.bd("close", bead)
	w.write("gh/pr-list-open", `[]`)
	w.write("kept", "kept open until "+time.Now().AddDate(0, 0, 2).Format(time.DateOnly)+": the learn pass has not run since the epic merged.")
	w.script("claude", noPlugins+`p=$(cat)
case "$p" in "Check epic"*) echo >> "$WORLD/checks"; bd comments add `+epic+` "$(cat "$WORLD/kept")" >/dev/null;; esac
`)
	checks := func() int {
		c, _ := os.ReadFile(w.dir + "/checks")
		return len(c)
	}
	got, err := w.sdlc("", "sweep")
	if want := epic + " Ship it: opus: still open: the learn pass has not run since the epic merged.\n"; err != nil || !strings.Contains(got, want) || checks() != 1 {
		t.Fatalf("got %v, %d checks\n%s\nwant one check and\n%s", err, checks(), got, want)
	}
	got, err = w.sdlc("", "sweep")
	if err != nil || checks() != 1 || !strings.Contains(got, epic+" Ship it: skipped, kept open until ") {
		t.Fatalf("an epic kept open until a later day was checked again before it: %v, %d checks\n%s", err, checks(), got)
	}
	// a bd that cannot read the comments holds the check: it may be before the day
	w.script("bd", `case "$*" in "comments `+epic+` --json") echo "bd: database is locked" >&2; exit 1;; esac; PATH=${PATH#"$WORLD/bin:"} exec bd "$@"`)
	got, err = w.sdlc("", "sweep")
	if err != nil || checks() != 1 || !strings.Contains(got, epic+" Ship it: skipped, its comments not read: ") {
		t.Fatalf("an epic whose comments were not read was checked: %v, %d checks\n%s", err, checks(), got)
	}
	must(t, os.Remove(w.dir+"/bin/bd"))

	w.write("kept", "kept open until the pass runs: the learn pass has not run.")
	w.bd("comments", "add", epic, "kept open until soon: the learn pass has not run.")
	got, _ = w.sdlc("", "sweep")
	if want := epic + " Ship it: opus: checked, but neither closed nor filed a bead"; !strings.Contains(got, want) || checks() != 2 {
		t.Fatalf("got %d checks\n%s\nwant a second check and\n%s", checks(), got, want)
	}
	if _, err = w.sdlc("", "sweep"); checks() != 3 {
		t.Errorf("an epic whose comment names no date was not checked again: %v, %d checks", err, checks())
	}
}

// In sdlc sweep <epic>, a bead stopped twice, or a PR whose findings are
// open after two rounds, goes to one triage run before dk. The run may
// change only beads, and the sweep reads what came of it from their labels
// and the beads under it, not its words: settled is built again, escalated
// waits on its question, and a bead triaged once that stops twice again is
// dk's. A sweep with no id leaves the PR for dk as before (R48).
func TestScenarioSweepTriage(t *testing.T) {
	// claude logs its argv; a triage run does what $WORLD/triage-<id> says and
	// costs $WORLD/cost-<id>; a build records its prompt and closes the bead
	claude := noPlugins + `p=$(cat); id=$(printf %s "$p" | sed -n '1s/^[A-Za-z]* bead \([^ ]*\) .*/\1/p')
case "$p" in
"Triage bead "*) echo "$*" >> "$WORLD/triage-argv"; printf %s "$p" > "$WORLD/triage-prompt"
  [ -e "$WORLD/triage-$id" ] && . "$WORLD/triage-$id"
  echo '{"type":"result","result":"done","total_cost_usd":'"$(cat "$WORLD/cost-$id" 2>/dev/null || echo 0)"'}';;
"Build bead "*) printf %s "$p" > "$WORLD/prompt-$id"; echo "$id" >> "$WORLD/built"; bd close "$id" >/dev/null;;
esac`
	setUp := func(t *testing.T) *world {
		t.Helper()
		w := newWorld(t)
		w.bd("create", "notes app saves and lists notes", "-t", "epic", "--id", "ex-e", "--force", "--silent")
		w.script("claude", claude)
		return w
	}
	bead := func(w *world, id, title string, labels ...string) {
		args := []string{"create", title, "--id", id, "--force", "--silent"}
		if len(labels) > 0 {
			args = append(args, "--labels", strings.Join(labels, ","))
		}
		w.bd(args...)
		w.bd("update", id, "--parent", "ex-e") // bd takes no --parent with --id
		w.bd("comments", "add", id, "stopped at the time limit, 2 of 2: it changed nothing.")
	}
	lines := func(out string) []string {
		var got []string
		for l := range strings.Lines(out) {
			if strings.Contains(l, "triaged") || strings.HasPrefix(l, "triage runs: ") {
				got = append(got, strings.TrimSpace(l))
			}
		}
		return got
	}
	read := func(w *world, f string) string { b, _ := os.ReadFile(w.dir + "/" + f); return string(b) }
	var mu sync.Mutex
	var golden []string
	keep := func(out string) { mu.Lock(); golden = append(golden, lines(out)...); mu.Unlock() }
	t.Cleanup(func() { // the subtests run in parallel, after this function returns
		if t.Failed() || testing.Short() { // -short skips the scenarios
			return
		}
		slices.Sort(golden)
		want, _ := os.ReadFile("testdata/sweep-triage.golden")
		if got := strings.Join(golden, "\n") + "\n"; got != string(want) {
			t.Errorf("the triage lines:\n%s\nwant\n%s", got, want)
		}
	})

	t.Run("beads", func(t *testing.T) {
		w := setUp(t)
		bead(w, "ex-e.4", "note body keeps line breaks", stoppedTwice)
		w.write("triage-ex-e.4", "bd label remove ex-e.4 stopped-twice >/dev/null")
		w.write("cost-ex-e.4", "0.40")
		bead(w, "ex-e.5", "notes sync to the server", stoppedTwice)
		w.write("triage-ex-e.5", `bd create "notes sync to the server: on save or on a timer?" --id ex-e.11 --force --labels needs-dk --silent >/dev/null && bd update ex-e.11 --parent ex-e.5 >/dev/null`)
		w.write("cost-ex-e.5", "0.30")
		bead(w, "ex-e.6", "note search finds a word", stoppedTwice)
		w.write("triage-ex-e.6", `bd create "search finds a word in a title" --id ex-e.9 --force --silent >/dev/null && bd update ex-e.9 --parent ex-e.6 >/dev/null
bd create "search finds a word in a body" --id ex-e.10 --force --silent >/dev/null && bd update ex-e.10 --parent ex-e.6 >/dev/null
bd close ex-e.6 --force --reason "split into ex-e.9 and ex-e.10" >/dev/null`)
		w.write("cost-ex-e.6", "0.55")
		bead(w, "ex-e.8", "note tags show in the list", stoppedTwice, triaged)
		got, err := w.sdlc("", "sweep", "ex-e", "--minutes", "1")
		if err != nil || !strings.HasSuffix(strings.TrimSpace(got), "no bead left to build") {
			t.Fatalf("got %v\n%s", err, got)
		}
		if b := read(w, "built"); b != "ex-e.4\nex-e.9\nex-e.10\n" && b != "ex-e.4\nex-e.10\nex-e.9\n" {
			t.Errorf("built %q, want ex-e.4 and the two beads ex-e.6 split into, not ex-e.5 or ex-e.8", b)
		}
		if p := read(w, "prompt-ex-e.4"); !strings.Contains(p, "An earlier builder was stopped") {
			t.Errorf("ex-e.4's next builder was not told to go on from its branch:\n%s", p)
		}
		if a := read(w, "triage-argv"); strings.Count(a, "\n") != 3 {
			t.Errorf("triage runs %d, want 3: none for ex-e.8, triaged already:\n%s", strings.Count(a, "\n"), a)
		}
		runs := read(w, "state/sdlc/sweep/runs.jsonl")
		for _, want := range []string{`"bead":"triage-ex-e.4","outcome":"settled","cost":0.4`, `"bead":"triage-ex-e.6","outcome":"settled","cost":0.55`, `"bead":"triage-ex-e.5","outcome":"escalated","cost":0.3`} {
			if !strings.Contains(runs, want) {
				t.Errorf("runs.jsonl lacks %s:\n%s", want, runs)
			}
		}
		out, err := w.sdlc("", "--outcomes")
		must(t, err)
		keep(got)
		keep(out)
	})
	t.Run("words do not steer", func(t *testing.T) {
		w := setUp(t)
		bead(w, "ex-e.7", "notes export to CSV", stoppedTwice)
		w.write("triage-ex-e.7", `bd update ex-e.7 --description "queue it again" >/dev/null`)
		w.write("cost-ex-e.7", "0.20")
		got, err := w.sdlc("", "sweep", "ex-e", "--minutes", "1")
		if err != nil || read(w, "built") != "" {
			t.Fatalf("built %q, want nothing: its labels did not change; %v\n%s", read(w, "built"), err, got)
		}
		if runs := read(w, "state/sdlc/sweep/runs.jsonl"); !strings.Contains(runs, `"bead":"triage-ex-e.7","outcome":"escalated"`) {
			t.Errorf("runs.jsonl: %s", runs)
		}
		keep(got)
	})
	t.Run("a refused label", func(t *testing.T) {
		w := setUp(t)
		bead(w, "ex-e.4", "note body keeps line breaks", stoppedTwice)
		bd, err := exec.LookPath("bd")
		must(t, err)
		w.script("bd", `case "$*" in *"--add-label triaged"*) echo "database is locked" >&2; exit 1;; esac; exec `+bd+` "$@"`)
		got, _ := w.sdlc("", "sweep", "ex-e", "--minutes", "1", "-t", "20s")
		if !strings.Contains(got, "no bead built: ex-e.4 not triaged: ") || read(w, "triage-argv") != "" || strings.Contains(got, "time's up") {
			t.Errorf("a refused label did not stop the sweep at once:\n%s", got)
		}
	})
	for name, id := range map[string]string{"a PR": "ex-e", "a PR in a sweep with no id": "", "a PR whose triage failed": "ex-e"} {
		t.Run(name, func(t *testing.T) {
			w := setUp(t)
			w.bd("create", "notes list shows newest first", "--id", "ex-e.2", "--force", "--silent")
			w.bd("update", "ex-e.2", "--parent", "ex-e")
			w.branch()
			p := strings.Replace(pull(12, "Closes: ex-e.2\n"), `"title":"feat: x","headRefName":"feat"`, `"title":"feat: notes list shows newest first","headRefName":"feat"`, 1)
			w.write("gh/pr-list-open", `[{"number":12,"isDraft":false,"headRefName":"ex-e.2-notes","body":"Closes: ex-e.2\n"}]`)
			w.write("gh/pr-view-12", p)
			w.write("gh/threads", `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"path":"cmd/x.go","comments":{"nodes":[{"author":{"login":"cubic-dev-ai"}}]}}]}}}}}`)
			w.write("cost-ex-e.2", "0.35")
			failed := name == "a PR whose triage failed"
			if failed {
				w.write("triage-ex-e.2", "exit 1")
			}
			args := []string{"sweep", "-t", "0"}
			if id != "" {
				args = append(args, id)
			}
			got, err := w.sdlc("", args...)
			left := "left for dk after 2 rounds of fixes"
			if err != nil || !strings.Contains(got, left) {
				t.Fatalf("sweep %q: got %v\n%s", id, err, got)
			}
			triages := strings.Count(read(w, "triage-argv"), "\n")
			if id == "" {
				if triages != 0 || strings.Count(got, "answering its review") != 2 {
					t.Errorf("a sweep with no id triaged %d times, want 0 and two rounds:\n%s", triages, got)
				}
				return
			}
			if failed {
				runs := read(w, "state/sdlc/sweep/runs.jsonl")
				if triages != 1 || strings.Count(got, "answering its review") != 2 || !strings.Contains(got, "not settled; waits on dk") || !strings.Contains(runs, `"bead":"triage-ex-e.2","outcome":"escalated"`) {
					t.Errorf("a failed triage settled the PR:\n%s\n%s", got, runs)
				}
				return
			}
			if triages != 1 || strings.Count(got, "answering its review") != 3 {
				t.Errorf("sdlc sweep ex-e triaged %d times, want 1, then one more round:\n%s", triages, got)
			}
			a, prompt := read(w, "triage-argv"), read(w, "triage-prompt")
			allowed, _, _ := strings.Cut(a, "--disallowedTools")
			if strings.Contains(a, "bypassPermissions") || !strings.Contains(a, "--disallowedTools Edit Write NotebookEdit Bash(git push:*)") || strings.Contains(allowed, "push") {
				t.Errorf("the triage run may change code: %s", a)
			}
			if !strings.Contains(prompt, "skills/triage/SKILL.md") || !strings.Contains(prompt, "Ask each source, in this order") {
				t.Errorf("the triage run was not told to follow the triage skill:\n%s", prompt)
			}
			keep(got)
		})
	}
}

// sdlc sweep <id> builds only that epic's beads, then checks the epic, or
// only that bead, and gives a step only to their PRs. Started again after a
// sweep that held a bead has ended, it takes that bead up from its branch and
// builds none whose PR is open or merged (R50).
func TestScenarioSweepOneEpic(t *testing.T) {
	// the fake builder notes what it was given and closes it
	const builder = noPlugins + `p=$(cat)
id=$(echo "$p" | sed -n 's/^Build bead \([^ ]*\).*/\1/p; s/^Check epic \([^ ]*\).*/check \1/p' | head -1)
echo "$id" >> "$WORLD/built"; echo "$p" > "$WORLD/prompt-${id#check }"
bd close "${id#check }" >/dev/null
`
	setUp := func(t *testing.T) (w *world, other, epic, b string) {
		t.Helper()
		w = newWorld(t)
		_, other = w.epic() // a ready bead under the epic in progress
		epic = w.bd("create", "Notes", "-t", "epic", "--description", "Goal: y.\nNorth Star measure: m", "--silent")
		b = w.bd("create", "Note saves", "--parent", epic, "--silent")
		w.write("gh/pr-list-open", `[]`)
		w.script("claude", builder)
		return w, other, epic, b
	}
	built := func(w *world) string { got, _ := os.ReadFile(w.dir + "/built"); return string(got) }
	t.Run("an epic", func(t *testing.T) {
		w, _, epic, b := setUp(t)
		got, err := w.sdlc("", "sweep", epic)
		if err != nil || !strings.HasSuffix(got, "no bead left to build") {
			t.Fatalf("got %v\n%s", err, got)
		}
		if got := built(w); got != b+"\ncheck "+epic+"\n" {
			t.Errorf("built %q, want %s and then its epic %s checked, nothing else", got, b, epic)
		}
	})
	// a check that files a gap leaves the epic open; once the gap closes the
	// same sweep checks it again, and the second check closes it (sdlc-8cc3)
	t.Run("an epic whose check files a gap", func(t *testing.T) {
		w, _, epic, b := setUp(t)
		w.script("claude", noPlugins+`p=$(cat)
case "$p" in "Check epic"*) echo check >> "$WORLD/built"
  if [ -e "$WORLD/gap" ]; then bd close `+epic+` >/dev/null; else bd create "Fill the gap" --parent `+epic+` --silent > "$WORLD/gap"; fi;;
*) id=$(echo "$p" | sed -n 's/^Build bead \([^ ]*\).*/\1/p' | head -1); echo "$id" >> "$WORLD/built"; bd close "$id" >/dev/null;; esac
`)
		got, err := w.sdlc("", "sweep", epic)
		gap, _ := os.ReadFile(w.dir + "/gap")
		g := strings.TrimSpace(string(gap))
		if err != nil || !strings.Contains(got, epic+" Notes: opus: closed") || built(w) != b+"\ncheck\n"+g+"\ncheck\n" {
			t.Fatalf("built %q, want %s, the check, its gap %s, the check again; got %v\n%s", built(w), b, g, err, got)
		}
		if s := w.bd("show", epic, "--json"); !strings.Contains(s, `"status": "closed"`) {
			t.Errorf("the epic %s is still open after one sweep:\n%s", epic, got)
		}
	})
	// the only bead left waits on its sibling's PR: the sweep waits for its
	// CI while it runs (sdlc-8cc3), has the builder fix it once it has failed
	// (sdlc-1ilk), merges the PR and builds the bead. Left for dk after its
	// rounds of fixes, the PR is named as why the sweep stops. A bead that
	// depends on a claimed bead in a PR is in no bd ready, and waits on that
	// PR too (sdlc-4ma3). A bead an ended sweep claimed and shipped is in no
	// bd ready; when its PR is the only work left, the sweep waits for that
	// PR's CI too (sdlc-sse3).
	for name, tc := range map[string]struct {
		failed, unfixed, bead, late, bot, dep, claimed bool
		want                                           string
	}{
		"a bead depends on a claimed bead's PR, whose CI runs": {dep: true, want: "#5 feat: x: waiting for its CI, limit 1h0m0s\n#5 feat: x: merged\n"},
		"a claimed bead's own PR, whose CI runs":               {claimed: true, want: "#5 feat: x: waiting for its CI, limit 1h0m0s\n#5 feat: x: merged\n"},
		"a bead waits on its sibling's review bot":             {bot: true, want: "#5 feat: x: waiting for cubic's review, limit 3"},
		"a bead waits on its sibling's CI":                     {want: "#5 feat: x: waiting for its CI, limit 1h0m0s\n#5 feat: x: merged\n"},
		"a bead waits on its sibling's failed CI":              {failed: true, want: "#5 feat: x: fixing its CI\n#5 feat: x: merged\n"},
		"a bead waits on its sibling's CI, which fails":        {failed: true, late: true, want: "#5 feat: x: waiting for its CI, limit 1h0m0s\n#5 feat: x: fixing its CI\n#5 feat: x: merged\n"},
		"a bead's sweep leaves its sibling's PR":               {failed: true, bead: true, want: "no bead left to build: #5 feat: x: not this sweep's to see to: CI is failing: gh pr checks 5"},
		"a bead builds beside a PR left for dk":                {failed: true, unfixed: true, want: "no bead left to build: #5 feat: x: left for dk after 2 rounds of fixes: CI is failing: gh pr checks 5"},
	} {
		t.Run(name, func(t *testing.T) {
			w, other, epic, b := setUp(t)
			parent := []string{"--parent", epic}
			if tc.dep || tc.claimed { // a bead of no epic, in the whole repo's sweep
				parent = nil
			}
			sib := w.bd(append([]string{"create", "Note lists", "--silent"}, parent...)...)
			if tc.dep { // its builder's sweep shipped it and ended
				w.must(w.work, "env", "BEADS_ACTOR=other-session", "bd", "update", sib, "--claim")
				w.bd("dep", "add", b, sib)
			}
			if tc.claimed { // its sweep shipped it and ended; nothing else is open
				w.must(w.work, "env", "BEADS_ACTOR=sweep-999999", "bd", "update", sib, "--claim")
				w.bd("close", other, b)
			}
			w.git("switch", "-q", "-c", sib+"-note")
			w.write("work/cmd/x.go", "package main\n// feat\n")
			w.git("add", "-A")
			w.git("commit", "-q", "-m", "feat")
			w.git("push", "-q", "-u", "origin", sib+"-note")
			w.git("switch", "-q", "main")
			w.write("gh/pr-list-open", `[{"number":5,"isDraft":false,"title":"feat: x","headRefName":"`+sib+`-note"}]`)
			w.write("state/sdlc/benched.tsv", "cubic\t2999-10-23\tmonthly limit\ncopilot\t2999-10-21\n")
			w.write("gh/rating", "medium: it changes 10 lines of code\n")
			mk := pull
			if tc.bot { // cubic reviews only a PR over 1,147 lines of code
				mk = pullMedium
			}
			view := strings.Replace(mk(5, "Did it.\n\n## Pre-push review\n\nsonnet, $0.24: 0 findings, 0 fixed, 0 declined\n\nCloses: "+sib+"\n"), `"SUCCESS"}]`, `"SUCCESS"},{"context":"sdlc/review","state":"SUCCESS"}]`, 1)
			view = strings.Replace(view, `"feat"`, `"`+sib+`-note"`, 1)
			running := strings.Replace(view, `{"status":"COMPLETED","conclusion":"SUCCESS"}`, `{"name":"check","status":"IN_PROGRESS","startedAt":"`+time.Now().UTC().Format(time.RFC3339)+`"}`, 1)
			failing := strings.Replace(view, `"conclusion":"SUCCESS"`, `"conclusion":"FAILURE"`, 1)
			if tc.bot { // cubic was asked and has 40s left before it is overdue
				w.write("state/sdlc/benched.tsv", "copilot\t2999-10-21\n")
				asked := time.Now().Add(40*time.Second - overdue).UTC().Format(time.RFC3339)
				view = strings.Replace(view, `"number":5,`, `"number":5,"comments":[{"body":"`+cubic.ask+`","createdAt":"`+asked+`"}],`, 1)
				running = view
			}
			w.write("gh/pr-view-5", running)
			w.write("gh/pr-view-5-green", view)
			w.write("gh/pr-list-merged-5", `[{"number":5,"title":"feat: x","baseRefName":"main","body":"Closes: `+sib+`\n"}]`)
			watch := `cp "$WORLD/gh/pr-view-5-green" "$WORLD/gh/pr-view-5"`
			if tc.failed {
				watch = ""
				switch {
				case tc.late: // CI fails while the sweep waits on it
					w.write("gh/pr-view-5-failing", failing)
					watch = `[ -f "$WORLD/failed" ] || { touch "$WORLD/failed"; cp "$WORLD/gh/pr-view-5-failing" "$WORLD/gh/pr-view-5"; }`
				case tc.bead: // a bead's sweep reads no PR before the skip
					w.write("gh/pr-view-5", failing)
				default: // CI fails between the sweep's first read of #5 and the bead's skip
					w.write("gh/pr-view-5.next", failing)
				}
				fix := `cp "$WORLD/gh/pr-view-5-green" "$WORLD/gh/pr-view-5"`
				if tc.unfixed {
					fix = ":"
				}
				w.script("claude", noPlugins+`p=$(cat)
case "$p" in "Fix the failing CI"*) `+fix+`;; *) id=$(echo "$p" | sed -n 's/^Build bead \([^ ]*\).*/\1/p' | head -1); [ -z "$id" ] || { echo "$id" >> "$WORLD/built"; bd close "$id" >/dev/null; };; esac
`)
			}
			// the merge lists #5 merged
			w.script("gh", `case "$*" in "pr checks 5 --json name,bucket") echo watched >> "$WORLD/watched"; `+watch+`;;
"pr merge 5"*) cp "$WORLD/gh/pr-list-merged-5" "$WORLD/gh/pr-list-merged"; echo '[]' > "$WORLD/gh/pr-list-open";; esac
`+fakes["gh"])
			id := epic
			switch {
			case tc.bead:
				id = b
			case tc.dep:
				id = ""
				w.bd("close", other)
			case tc.claimed:
				id = ""
			}
			got, err := w.sdlc("", slices.DeleteFunc([]string{"sweep", id}, func(a string) bool { return a == "" })...)
			if tc.claimed {
				if err != nil || !strings.Contains(got, tc.want) {
					t.Fatalf("want #5's CI waited for and #5 merged; got %v\n%s", err, got)
				}
				return
			}
			if tc.unfixed { // a PR left for dk holds no epic, so its sibling builds (sdlc-3lyd)
				if err != nil || !strings.HasSuffix(got, tc.want) || built(w) != b+"\n" {
					t.Fatalf("want #5 left for dk and %s built beside it; built %q; got %v\n%s", b, built(w), err, got)
				}
				return
			}
			if tc.bead {
				if err != nil || !strings.HasSuffix(got, tc.want) || built(w) != "" || strings.Contains(got, "fixing its CI") {
					t.Fatalf("want the sweep to stop naming #5 and why, nothing built; built %q; got %v\n%s", built(w), err, got)
				}
				return
			}
			if err != nil || !strings.Contains(got, tc.want) || !strings.HasPrefix(built(w), b+"\n") && (!tc.dep || !strings.Contains(built(w), "\n"+b+"\n")) {
				t.Fatalf("want #5's CI seen to, #5 merged and %s built; built %q; got %v\n%s", b, built(w), err, got)
			}
			if wd, _ := os.ReadFile(w.dir + "/watched"); !tc.failed && !tc.bot && string(wd) != "watched\n" {
				t.Errorf("#5's CI was watched %q, want once", wd)
			}
		})
	}
	t.Run("a bead", func(t *testing.T) {
		w, _, _, b := setUp(t)
		got, err := w.sdlc("", "sweep", b)
		if err != nil || !strings.HasSuffix(got, "no bead left to build") || built(w) != b+"\n" {
			t.Fatalf("built %q, want %s alone; got %v\n%s", built(w), b, err, got)
		}
	})
	t.Run("a bead beside a busy sibling", func(t *testing.T) {
		w, _, epic, b := setUp(t)
		busy := w.bd("create", "Note lists", "--parent", epic, "--silent")
		w.must(w.work, "env", "BEADS_ACTOR=other-session", "bd", "update", busy, "--claim")
		got, err := w.sdlc("", "sweep", b)
		if err != nil || !strings.Contains(got, b+" Note saves: skipped, its epic has "+busy+" in progress") || built(w) != "" {
			t.Fatalf("built %q, want nothing beside %s; got %v\n%s", built(w), busy, err, got)
		}
	})
	t.Run("only its PRs", func(t *testing.T) {
		w, other, epic, b := setUp(t)
		w.write("gh/pr-list-open", `[{"number":5,"isDraft":false,"title":"feat: a","headRefName":"`+b+`-note"},{"number":6,"isDraft":false,"title":"feat: b","headRefName":"`+other+`-it"}]`)
		w.write("gh/pr-view-5", strings.Replace(pull(5, ""), `"feat"`, `"`+b+`-note"`, 1))
		w.write("gh/pr-view-6", pull(6, ""))
		w.write("gh/pr-list-merged", `[{"number":7,"title":"feat: c","baseRefName":"main","body":"Closes: `+other+`\n"},{"number":4,"title":"feat: d","baseRefName":"other","body":"Closes: `+other+`\n"}]`)
		w.write("gh/rating-fails", "") // another epic's PR merged off main is not rated
		got, err := w.sdlc("", "sweep", epic)
		if err != nil || !strings.Contains(got, "#5 feat: x: ") || strings.Contains(got, "#6") || strings.Contains(got, "#7") || strings.Contains(got, "#4") || built(w) != "" {
			t.Fatalf("want a line for #5, none for #6 or the merged #7 and #4, and %s not built while #5 is open; built %q; got %v\n%s", b, built(w), err, got)
		}
		if s := w.bd("show", other, "--json"); strings.Contains(s, `"status": "closed"`) {
			t.Errorf("a sweep of %s closed %s, another epic's bead", epic, other)
		}
	})
	t.Run("started again", func(t *testing.T) {
		w, _, epic, b := setUp(t)
		merged := w.bd("create", "Note lists", "--parent", epic, "--silent")
		w.write("gh/pr-list-merged", `[{"number":7,"title":"feat: note lists","baseRefName":"main","body":"Closes: `+merged+`\n"}]`)
		w.must(w.work, "env", "BEADS_ACTOR=sweep-999999", "bd", "update", b, "--claim") // a sweep that has ended
		w.bd("comments", "add", b, "stopped at the time limit, 1 of 2: it changed x.go, kept on "+b+"-note-saves.")
		got, err := w.sdlc("", "sweep", epic)
		if err != nil || built(w) != b+"\ncheck "+epic+"\n" {
			t.Fatalf("built %q, want %s again and not %s, whose PR merged; got %v\n%s", built(w), b, merged, err, got)
		}
		if p, _ := os.ReadFile(w.dir + "/prompt-" + b); !strings.Contains(string(p), "An earlier builder was stopped") {
			t.Errorf("the builder of %s was not told to go on from its branch:\n%s", b, p)
		}
	})
}
