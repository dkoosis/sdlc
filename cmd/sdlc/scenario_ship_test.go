package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestScenarioShip(t *testing.T) {
	const shape = "Ship checks the title.\n\nMeets R1.\n\n- [x] ship refuses a bad title. `TestShip`\n"
	w := newWorld(t)
	_, bead := w.epic()
	w.bd("update", bead, "--acceptance", "ship refuses a bad title.")
	w.git("switch", "-q", "-c", bead+"-ship")
	view := func() {
		w.write("gh/pr-view-"+bead+"-ship", strings.Replace(strings.Replace(pullMedium(9, ""), `"headRefName":"feat"`, `"headRefName":"`+bead+`-ship"`, 1), "{", `{"headRefOid":"`+w.git("rev-parse", "HEAD")+`",`, 1))
	}
	view()
	got, err := w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship opens PRs")
	if err != nil || !strings.Contains(got, "https://github.com/o/r/pull/9\n") || !strings.Contains(got, "\nasked copilot: ") {
		t.Fatalf("got %v\n%s", err, got)
	}
	if c := w.calls(); !strings.Contains(c, "pr create --head "+bead+"-ship --title feat: ship opens PRs --body "+shape) || !strings.Contains(c, "\nCloses: "+bead) {
		t.Errorf("gh was not asked for the PR with its body and Closes line; calls:\n%s", c)
	}
	if !strings.Contains(w.calls(), "\nshipped by dk-sdlc "+strings.TrimSpace(w.must(w.work, sdlcBin, "--version"))+"\n") {
		t.Errorf("the PR does not name the sdlc that shipped it; calls:\n%s", w.calls())
	}
	if w.must(w.dir, "git", "--git-dir=origin.git", "rev-parse", bead+"-ship") != w.git("rev-parse", "HEAD") {
		t.Error("the branch is not on origin at its head")
	}
	if want := "statuses/" + w.git("rev-parse", "HEAD") + " -f state=success -f context=sdlc/review -f description=medium: "; !strings.Contains(w.calls(), want) {
		t.Errorf("ship did not rate the PR it opened; want %q in calls:\n%s", want, w.calls())
	}
	// a second push, while GitHub goes on showing the old head and its files:
	// not rated, and ship says so
	w.write("gh/pr-list-open", `[{"number":9,"body":"Why.\n\nCloses: `+bead+`\n"}]`)
	w.write("work/cmd/y.go", "package main\n")
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "more")
	if got, err := w.sdlc("", "ship", "--closes", bead, "--title", "feat: ship opens PRs"); err != nil || !strings.Contains(got, "to #9\n") || !strings.Contains(got, "\nnot rated: GitHub did not show its new head within 10s") || !strings.Contains(got, "\nnext: GitHub does not show the pushed head yet; run sdlc") {
		t.Fatalf("got %v\n%s", err, got)
	}
	if strings.Contains(w.calls(), "statuses/"+w.git("rev-parse", "HEAD")) {
		t.Errorf("ship rated the new head from the old head's files; calls:\n%s", w.calls())
	}
	// a third push, GitHub showing the old head at first: the new head is
	// rated before ship returns
	old := w.git("rev-parse", "HEAD")
	w.write("work/cmd/z.go", "package main\n")
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "more")
	w.write("gh/pr-view-"+bead+"-ship", strings.Replace(pullMedium(9, ""), "{", `{"headRefOid":"`+old+`",`, 1))
	w.write("gh/pr-view-"+bead+"-ship.next", strings.Replace(pullMedium(9, ""), "{", `{"headRefOid":"`+w.git("rev-parse", "HEAD")+`",`, 1))
	if got, err := w.sdlc("", "ship", "--closes", bead, "--title", "feat: ship opens PRs"); err != nil || strings.Contains(got, "not rated") || !strings.Contains(w.calls(), "statuses/"+w.git("rev-parse", "HEAD")) {
		t.Errorf("ship did not rate the new head once GitHub showed it: %v\n%s\ncalls:\n%s", err, got, w.calls())
	}
	if strings.Contains(w.calls(), "pr edit 9 --body") {
		t.Errorf("ship with no body edited the PR; calls:\n%s", w.calls())
	}
	// a body on stdin, with the PR open: checked, then it replaces the PR's
	if got, err := w.sdlc("## Goal\n", "ship", "--closes", bead, "--title", "feat: ship opens PRs"); err == nil || strings.Contains(w.calls(), "pr edit 9 --body") {
		t.Errorf("ship took a bad body for the open PR: %v\n%s", err, got)
	}
	second := strings.Replace(shape, "R1", "R2", 1)
	if got, err := w.sdlc(second, "ship", "--closes", bead, "--title", "feat: ship opens PRs"); err != nil || !strings.Contains(got, "replaced its body") || !strings.Contains(w.calls(), "pr edit 9 --body "+second) {
		t.Errorf("ship did not replace the open PR's body: %v\n%s\ncalls:\n%s", err, got, w.calls())
	}
}

// A review escape the nightly files as a bead in another repo is answered
// by a PR in this one: ship reads that bead beside this repo for its
// clauses and Closes line, and the merge closes it there, with no hand
// step (sdlc-4ydm).
func TestScenarioShipClosesAnotherRepoBead(t *testing.T) {
	w := newWorld(t)
	other := w.dir + "/other"
	w.must(w.dir, "git", "init", "-q", other)
	w.must(other, "bd", "init", "--quiet", "--setup-exclude", "--non-interactive")
	bead := strings.TrimSpace(w.must(other, "bd", "create", "Review escape: x", "--acceptance", "the escape is caught.", "--silent"))
	w.branch()
	w.git("switch", "-q", "feat")
	w.write("gh/pr-view-feat", strings.Replace(pull(9, ""), "{", `{"headRefOid":"`+w.git("rev-parse", "HEAD")+`",`, 1))
	body := "Catches the escape.\n\n- [x] the escape is caught.\n"
	if got, err := w.sdlc(body, "ship", "--closes", bead, "--title", "fix: the escape is caught"); err != nil || !strings.Contains(w.calls(), "\nCloses: "+bead) {
		t.Fatalf("ship did not open a PR closing %s, held beside this repo: %v\n%s\ncalls:\n%s", bead, err, got, w.calls())
	}
	w.git("switch", "-q", "main")
	w.write("gh/pr-view-9", pull(9, body+"\nCloses: "+bead+"\n"))
	if got, err := w.sdlc("", "merge", "9"); err != nil || !strings.Contains(got, "closed "+bead+"\n") {
		t.Fatalf("merge did not close %s: %v\n%s", bead, err, got)
	}
	if got := w.must(other, "bd", "show", bead, "--json"); !strings.Contains(got, `"status": "closed"`) {
		t.Errorf("%s is still open in the repo that holds it:\n%s", bead, got)
	}
}

// ship --commit commits what is staged with the file's message before it
// checks and pushes, and refuses, committing and pushing nothing, when
// nothing is staged or a tracked file has unstaged changes; without
// --commit, it refuses a staged change, which the push would not carry. After the push it gives the head's line, the files
// left uncommitted and the PR's next step as the report words it.
func TestScenarioShipCommits(t *testing.T) {
	const shape = "Ship commits.\n\nMeets R15.\n\n- [x] ship commits. `TestScenarioShipCommits`\n"
	w := newWorld(t)
	_, bead := w.epic()
	w.bd("update", bead, "--acceptance", "ship commits.")
	w.git("switch", "-q", "-c", bead+"-commit")
	msg := w.dir + "/msg"
	w.write("msg", "feat: ship commits\n\nThe body.\n")
	before := w.git("rev-parse", "HEAD")
	w.write("work/cmd/x.go", "package main\n")
	got, err := w.sdlc(shape, "ship", "--commit", msg, "--closes", bead, "--title", "feat: ship commits")
	if err == nil || !strings.Contains(got, "nothing is staged") || w.git("rev-parse", "HEAD") != before || strings.Contains(w.calls(), "pr create") {
		t.Fatalf("ship with nothing staged did not refuse cleanly: %v\n%s", err, got)
	}
	if rev, _ := w.run(w.dir, "", "git", "--git-dir=origin.git", "rev-parse", bead+"-commit"); !strings.Contains(rev, "fatal") {
		t.Error("ship with nothing staged pushed the branch")
	}
	w.git("add", "cmd/x.go")
	w.write("work/cmd/x.go", "package main // unstaged\n")
	got, err = w.sdlc(shape, "ship", "--commit", msg, "--closes", bead, "--title", "feat: ship commits")
	if err == nil || !strings.Contains(got, "unstaged changes") || w.git("rev-parse", "HEAD") != before {
		t.Fatalf("ship with a staged file changed again did not refuse cleanly: %v\n%s", err, got)
	}
	w.write("work/cmd/x.go", "package main\n")
	if got, err := w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship commits"); err == nil || !strings.Contains(got, "staged changes are not committed") {
		t.Fatalf("ship without --commit and a staged change did not refuse: %v\n%s", err, got)
	}
	w.write("work/left.txt", "x\n")
	w.write("gh/pr-view-"+bead+"-commit", strings.Replace(strings.Replace(pullMedium(9, ""), `"headRefName":"feat"`, `"headRefName":"`+bead+`-commit"`, 1), "{", `{"headRefOid":"@HEAD@",`, 1))
	w.write("gh/pr-view-9", pullMedium(9, "")) // where GitHub shows the request ship makes
	got, err = w.sdlc(shape, "ship", "--commit", msg, "--closes", bead, "--title", "feat: ship commits")
	if err != nil || !strings.Contains(w.calls(), "pr create --head "+bead+"-commit") {
		t.Fatalf("got %v\n%s", err, got)
	}
	if n := w.git("rev-list", "--count", before+"..HEAD"); n != "1" || w.git("log", "-1", "--format=%B") != "feat: ship commits\n\nThe body." {
		t.Errorf("want one new commit with the file's message; %s commits, message %q", n, w.git("log", "-1", "--format=%B"))
	}
	if w.must(w.dir, "git", "--git-dir=origin.git", "rev-parse", bead+"-commit") != w.git("rev-parse", "HEAD") {
		t.Error("the commit is not on origin")
	}
	if want := "head: " + w.git("log", "--oneline", "-1") + "\nuncommitted:\n?? left.txt\n▶ test · #9 has no review  →  ask copilot to review #9"; !strings.Contains(got, want) {
		t.Errorf("want %q in\n%s", want, got)
	}
}

// ship asks the bot whose turn the PR is as soon as it opens it, so a PR
// dk merges on GitHub has had its bot asked before any sweep or merge runs
// (sdlc-sow.12); TestReviewer and TestBenchNotices hold which bot, if any.
func TestScenarioShipAsksBot(t *testing.T) {
	const shape = "Ship checks the title.\n\nMeets R1.\n\n- [x] ship asks a bot. `TestShip`\n"
	askCubic, askCopilot := "pr comment 10 --body "+cubic.ask, "pr edit 10 --add-reviewer @copilot"
	for name, tt := range map[string]struct{ rotation, owner, said, ask, not string }{
		"a bare name": {"cubic\ncopilot\n", "o", "\nasked cubic: ", askCubic, askCopilot},
		// a push keeps the time of an ask GitHub dropped, 21 minutes ago here (sdlc-sf2z)
		"a dropped ask overdue":    {"copilot\ncubic\n", "dropped", "\nasked cubic: ", askCubic, askCopilot},
		"the owner its line names": {"cubic octocat\ncopilot\n", "Octocat", "\nasked cubic: ", askCubic, askCopilot},
		"another owner":            {"cubic octocat\ncopilot\n", "o", "\nasked copilot: ", askCopilot, askCubic},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.write("state/sdlc/rotation", tt.rotation)
			w.write("state/sdlc/asks.tsv", "https://github.com/dropped/r/pull/10\tcopilot\t"+time.Now().Add(-overdue-time.Minute).UTC().Format(time.RFC3339)+"\n")
			_, bead := w.epic()
			w.bd("update", bead, "--acceptance", "ship asks a bot.")
			w.git("switch", "-q", "-c", "feat")
			w.write("gh/pr-view-feat", strings.Replace(pullMedium(10, ""), "{", `{"url":"https://github.com/`+tt.owner+`/r/pull/10","headRefOid":"`+w.git("rev-parse", "HEAD")+`",`, 1))
			got, err := w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship asks a bot")
			if c := w.calls(); err != nil || !strings.Contains(got, tt.said) || strings.Count(c, tt.ask) != 1 || strings.Contains(c, tt.not) {
				t.Errorf("want one %q: %v\n%s\ncalls:\n%s", tt.ask, err, got, c)
			}
		})
	}
}

// gateWorld is a world on a branch, bead-gate, whose pre-push review answers
// answer at $0.12, and whose PR, once open, is #9.
func gateWorld(t *testing.T, answer string) (*world, string) {
	t.Helper()
	w := newWorld(t)
	_, bead := w.epic()
	w.bd("update", bead, "--acceptance", "ship reviews first.")
	w.script("claude", noPlugins+`cat > /dev/null
cat "$WORLD/answer"`)
	readAnswers(w, 0.12, answer)
	w.git("switch", "-q", "-c", bead+"-gate")
	w.write("work/cmd/x.go", "package main\n// gate\n"+strings.Repeat("//\n", large)) // over large lines: medium
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "gate")
	view := strings.Replace(pull(9, ""), `"additions":10`, `"additions":102`, 1) // medium, as the diff is
	w.write("gh/pr-view-"+bead+"-gate", strings.Replace(view, "{", `{"headRefOid":"`+w.git("rev-parse", "HEAD")+`",`, 1))
	return w, bead
}

// readAnswers sets the next pre-push review to answer a at cost, with the
// gate's clause judged met.
func readAnswers(w *world, cost float64, a string) {
	a += "\n" + `{"clause":"ship reviews first.","met":true,"proof":"TestShip","tests":"fit"}`
	e := marshalOrPanic(map[string]any{"type": "result", "duration_ms": 1000, "total_cost_usd": cost, "result": a})
	w.write("answer", string(e)+"\n")
}

// A pre-push review after the branch's first is told the commit the last read
// reached and each earlier finding; after a rebase it is told neither and
// reads the whole diff. Claude's review of the PR past the cap of two reads
// goes by the same rule (R26, sdlc-m4t8).
func TestScenarioShipReadsOnlyTheChange(t *testing.T) {
	const a = `{"path":"a.go","line":10,"severity":"P2","title":"X","body":"x"}`
	const consult = "claude/plugins/marketplaces/cc-plugins/plugins/dispatch/scripts/consult.sh.gemini" // Gemini reads a whole diff, so again after a rebase (sdlc-hfol)
	consulted := func(w *world) int { c, _ := os.ReadFile(w.dir + "/consulted"); return strings.Count(string(c), "\n") }
	// based is whether the last Claude read through dispatch had base as its --base.
	based := func(t *testing.T, w *world, base string) {
		t.Helper()
		argv, _ := os.ReadFile(w.dir + "/consulted-claude")
		last := string(argv)[strings.LastIndex(string(argv), "--job pre-push")+len("--job pre-push"):]
		if !strings.Contains(last, " --base "+base+" ") {
			t.Errorf("the read's --base is not %s:\n%.300s", base, last)
		}
	}
	// read is a world whose first read, Gemini's among them, has run, its ship, and the last prompt.
	read := func(t *testing.T) (w *world, ship func() error, prompt func() string) {
		t.Helper()
		w, bead := gateWorld(t, a)
		w.script("claude", noPlugins+`cat > "$WORLD/prompt"
cat "$WORLD/answer"`)
		prompt = func() string { p, _ := os.ReadFile(w.dir + "/prompt"); return string(p) }
		ship = func() error {
			_, err := w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship gates the push")
			return err
		}
		w.write(consult, "#!/bin/sh\necho >> \"$WORLD/consulted\"\necho '"+`{"path":"cmd/z.go","line":5,"severity":"P2","title":"W","body":"w"}`+"'\n")
		must(t, os.Chmod(w.dir+"/"+consult, 0o755))
		_ = ship()
		if p := prompt(); strings.Contains(p, "This is a later read") {
			t.Fatalf("a first read was told it is a later one:\n%s", p)
		}
		based(t, w, "origin/main")
		return w, ship, prompt
	}
	t.Run("later", func(t *testing.T) {
		w, ship, prompt := read(t)
		first := w.git("rev-parse", "HEAD")
		w.fixed("cmd/y.go")
		readAnswers(w, 0.12, `{"findings":0}`)
		if err := ship(); err == nil {
			t.Error("a later read that left out a finding in an untouched file let the push through")
		}
		if p := prompt(); !strings.Contains(p, "The earlier read reached "+first) || !strings.Contains(p, "Earlier finding: a.go:10 X\n") {
			t.Errorf("a later read lacks the commit or the finding:\n%s", p)
		}
		based(t, w, first)
		if n := consulted(w); n != 1 {
			t.Errorf("Gemini read a later read's diff: %d reads", n)
		}
	})
	t.Run("nothing changed", func(t *testing.T) {
		w, ship, prompt := read(t)
		first := w.git("rev-parse", "HEAD")
		must(t, os.Remove(w.dir+"/prompt"))
		_ = ship()
		if p := prompt(); !strings.Contains(p, "The earlier read reached "+first) {
			t.Errorf("a later read of no change is not told it is a later one:\n%s", p)
		}
		based(t, w, "origin/main") // dispatch refuses a base HEAD does not differ from
		if argv, _ := os.ReadFile(w.dir + "/consulted-claude"); !strings.Contains(string(argv), "Start from the change:\n  git diff "+first+"..HEAD --\n") {
			t.Errorf("dispatch points a later read of no change at the whole diff:\n%s", argv)
		}
	})
	t.Run("the PR's review", func(t *testing.T) {
		for name, tt := range map[string]struct {
			after func(w *world, state string) // what happens once both reads have run
			later bool
		}{
			"a fix":       {func(w *world, _ string) { w.fixed("cmd/x.go") }, true},
			"rebased":     {func(w *world, _ string) { w.git("commit", "-q", "--amend", "-m", "fix, rewritten") }, false},
			"no state":    {func(_ *world, state string) { must(t, os.Remove(state)) }, false},
			"state broke": {func(_ *world, state string) { must(t, os.WriteFile(state, []byte(`{"Read":`), 0o600)) }, false},
		} {
			t.Run(name, func(t *testing.T) {
				w, _, prompt := read(t)
				branch := w.git("branch", "--show-current")
				w.write("state/sdlc/benched.tsv", "cubic\t2999-10-23\tmonthly limit\ncopilot\t2999-10-21\n")
				w.fixed("cmd/y.go")
				declined := []string{"ship", "--closes", strings.TrimSuffix(branch, "-gate"), "--title", "feat: ship gates the push", "--despite", "X: a.go is never nil"}
				if _, err := w.sdlc(shape, declined...); err == nil { // Gemini's W stays open
					t.Fatal("the second read did not leave W open")
				}
				second := w.git("rev-parse", "HEAD")
				w.git("push", "-q", "origin", "HEAD:release") // the PR's own base is not main
				view := strings.Replace(strings.Replace(pull(9, "## Pre-push review\n\n"+capOpen+"\n- declined P2 a.go:10 X: a.go is never nil\n- open cmd/z.go:5 P2: W\n"), `"additions":10`, `"additions":102`, 1), `"headRefName":"feat","baseRefName":"main"`, `"headRefName":"`+branch+`","baseRefName":"release"`, 1)
				view = strings.Replace(view, "{", `{"headRefOid":"@HEAD@",`, 1)
				w.write("gh/pr-view-"+branch, view)
				w.write("gh/pr-view-9", view)
				tt.after(w, w.dir+"/state/sdlc/review/"+branch+".answered")
				must(t, os.Remove(w.dir+"/prompt"))
				if strings.Contains(name, "state") { // ship would read again, so the review is asked for by itself
					w.git("push", "-q", "-f", "origin", "HEAD")
					if got, err := w.sdlc("", "review", "--pr", "9"); err != nil {
						t.Fatalf("no PR review: %v\n%s", err, got)
					}
				} else if got, err := w.sdlc(shape, declined...); err != nil {
					t.Fatalf("a third ship refused: %v\n%s", err, got)
				} else if c := w.calls(); !strings.Contains(c, "\n- declined P2 a.go:10 X: a.go is never nil\n") || !strings.Contains(c, "\n- open cmd/z.go:5 P2: W\n") {
					t.Errorf("the PR's body does not list X declined and W open, as the view here does:\n%s", c)
				}
				p := prompt()
				if !strings.Contains(p, "The base is origin/release. The branch is "+branch+".") {
					t.Fatalf("the last read is not the PR's review:\n%s", p)
				}
				later := strings.Contains(p, "The earlier read reached "+second) && strings.Contains(p, "Earlier finding: a.go:10 X\n  The builder declined it: a.go is never nil\n") && strings.Contains(p, "Earlier finding: cmd/z.go:5 W\n")
				if later != tt.later || strings.Contains(p, "This is a later read") != tt.later {
					t.Errorf("the PR's review is told of the last read and each finding: %v, want %v:\n%s", later, tt.later, p)
				}
				if tt.later {
					based(t, w, second)
				} else {
					based(t, w, "origin/release")
				}
			})
		}
	})
	t.Run("gemini again", func(t *testing.T) {
		w, ship, _ := read(t)
		readAnswers(w, 0.12, `{"findings":0}`)
		w.git("commit", "-q", "--amend", "-m", "gate, rewritten")
		if err := ship(); err == nil {
			t.Error("after a rebase, Gemini's open P2 in an untouched file let the push through")
		}
		if n := consulted(w); n != 2 {
			t.Errorf("Gemini did not read again after a rebase: %d reads", n)
		}
	})
	t.Run("another model's clean re-read", func(t *testing.T) {
		w, ship, _ := read(t)
		readAnswers(w, 0.12, `{"findings":0}`)
		w.write(consult, "#!/bin/sh\nmkdir -p \"$WORLD/run\"\necho '{\"model\":\"model-b\"}' > \"$WORLD/run/meta.json\"\necho '{\"findings\":0}'\necho \"→ $WORLD/run\"\n")
		w.git("commit", "-q", "--amend", "-m", "gate, rewritten")
		if err := ship(); err == nil {
			t.Error("after a rebase, a clean re-read by another model closed the first model's open P2")
		}
	})
	t.Run("gemini failed", func(t *testing.T) {
		w, ship, _ := read(t)
		readAnswers(w, 0.12, `{"findings":0}`)
		w.write(consult, "#!/bin/sh\nexit 1\n")
		w.git("commit", "-q", "--amend", "-m", "gate, rewritten")
		if err := ship(); err == nil {
			t.Error("after a rebase whose Gemini read failed, Gemini's open P2 let the push through")
		}
	})
	t.Run("rebased", func(t *testing.T) {
		w, ship, prompt := read(t)
		w.git("reset", "-q", "--hard", "HEAD~1")
		w.fixed("cmd/y.go")
		readAnswers(w, 0.12, `{"findings":0}`)
		must(t, os.Remove(w.dir+"/prompt")) // so the first read's prompt cannot pass for the second's
		if err := ship(); err == nil {
			t.Error("a rebase that rates low, so Gemini does not read, let Gemini's open P2 through")
		}
		if p := prompt(); p == "" || strings.Contains(p, "This is a later read") {
			t.Fatalf("after a rebase, no read ran or it was told it is a later one:\n%s", p)
		}
		based(t, w, "origin/main")
		must(t, os.Remove(w.dir+"/prompt"))
		if err := ship(); err != nil || prompt() != "" { // a rebase does not reset the count
			t.Errorf("a third ship after a rebase read again or refused: %v", err)
		}
	})
}

// proofBody is a PR body whose clause names no test, so a world with a go.mod
// runs none.
const proofBody = "Ship gates the push.\n\nMeets R29.\n\n- [x] ship reviews first.\n"

// proofWorld is gateWorld on a Go module, whose claude says where the
// pre-push review ran and what it was told, and there does what a reader in a
// scratch copy might: writes a test, and commits it. The PR's own review is
// left alone. Each claude's argv goes in claude-argvs. moduled commits go.mod on main.
func proofWorld(t *testing.T, answer string, moduled bool) (*world, string) {
	t.Helper()
	w, bead := gateWorld(t, answer)
	if moduled {
		w.git("switch", "-q", "main")
		w.write("work/go.mod", "module w\n\ngo 1.21\n")
		w.git("add", "-A")
		w.git("commit", "-q", "-m", "module")
		w.git("push", "-q", "origin", "main")
		w.git("switch", "-q", bead+"-gate")
		w.git("rebase", "-q", "main")
		view := strings.Replace(pull(9, ""), `"additions":10`, `"additions":102`, 1)
		w.write("gh/pr-view-"+bead+"-gate", strings.Replace(view, "{", `{"headRefOid":"`+w.git("rev-parse", "HEAD")+`",`, 1))
	}
	w.script("claude", noPlugins+`in=$(cat)
printf '%s\n' "$*" >> "$WORLD/claude-argvs"
case "$in" in
*"The branch is feat."*) ;; # the PR's review, after the push
*"The base is origin/main. The branch is "*)
	printf '%s\n' "$in" > "$WORLD/prompt"
	printf '%s\n' "$*" > "$WORLD/argv"
	pwd -P > "$WORLD/cwd"
	if [ -n "$PROVE" ] && grep -q 'This read has a scratch copy' "$WORLD/prompt"; then
		echo 'package w' > proof_test.go
		git add -A
		git commit -q -m proof
		git worktree list --porcelain > "$WORLD/worktrees"
	fi
	;;
esac
cat "$WORLD/answer"`)
	return w, bead
}

// A medium diff's pre-push review runs in a scratch copy, with go test and
// edits there alone. What it writes and commits there leaves the PR's branch and
// worktree as they were, the copy is gone after, and a finding with a failing
// test is counted under the read's own name (sdlc-rypz.4).
func TestScenarioShipProvesInAScratchCopy(t *testing.T) {
	const a = `{"path":"cmd/x.go","line":2,"severity":"P2","title":"a leak","body":"it leaks","failing":"TestProof: nil input: x.go:2 got 1 want 0"}`
	w, bead := proofWorld(t, a, true)
	w.env = append(w.env, "PROVE=1")
	w.testLines("cmd/x_test.go", proofTestLines) // as many as a read with proof tests keeps
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "tests")
	head := w.git("rev-parse", "HEAD")
	got, err := w.sdlc(proofBody, "ship", "--closes", bead, "--title", "feat: ship gates the push")
	if err == nil || !strings.Contains(got, "failing test: TestProof: nil input: x.go:2 got 1 want 0\n") {
		t.Fatalf("a proven P2 did not stop the push with its test: %v\n%s", err, got)
	}
	got, err = w.sdlc(proofBody, "ship", "--closes", bead, "--title", "feat: ship gates the push", "--despite", "a leak: it stands")
	if err != nil {
		t.Fatalf("a declined P2 stopped the push: %v\n%s", err, got)
	}
	read := func(name string) string { b, _ := os.ReadFile(w.dir + "/" + name); return string(b) }
	cwd := strings.TrimSpace(read("cwd"))
	if cwd == w.work || !strings.Contains(cwd, "sdlc-proof-") {
		t.Errorf("the review ran in %s, not a scratch copy", cwd)
	}
	if !strings.Contains(read("prompt"), "This read has a scratch copy of the branch: your working directory, "+cwd+".\n") {
		t.Errorf("the review was not told its scratch copy:\n%s", read("prompt"))
	}
	if argv := read("argv"); !strings.Contains(argv, "Bash(go test *)") || !strings.Contains(argv, "Edit(/"+cwd+"/**)") || !strings.Contains(argv, "Read,Grep,Glob,Bash,Edit,Write") || !strings.Contains(argv, "--disallowedTools "+reviewDeny) {
		t.Errorf("the review lacks go test or edits in its copy, or may write through git --output:\n%s", argv)
	}
	if c := read("consulted-claude"); c != "" {
		t.Errorf("the read in a scratch copy went through dispatch, which reads read-only: %s", c)
	}
	if list := read("worktrees"); !strings.Contains(list, cwd) || !strings.Contains(list, "locked") {
		t.Errorf("the scratch copy is not a locked worktree:\n%s", list)
	}
	if now := w.git("rev-parse", "HEAD"); now != head {
		t.Errorf("the review moved the branch: %s, was %s", now, head)
	}
	if st := w.git("status", "--porcelain"); st != "" {
		t.Errorf("the review left the worktree changed:\n%s", st)
	}
	if list := w.git("worktree", "list"); strings.Count(list, "\n") > 0 {
		t.Errorf("the scratch copy is left:\n%s", list)
	}
	if rev, _ := w.run(w.dir, "", "git", "--git-dir=origin.git", "rev-parse", bead+"-gate"); strings.TrimSpace(rev) != head {
		t.Errorf("the push holds %s, want the branch's %s", rev, head)
	}
	if c := w.calls(); !strings.Contains(c, "## Pre-push review\n\nopus+test, $0.24: 1 findings, 0 fixed, 1 declined, 1 with a failing test, via cli\n") {
		t.Errorf("the section does not count the read apart, with its failing test:\n%s", c)
	}
	// the second read had an earlier finding's failing test to run, so it
	// proved; a later read of a small fix, with none open, reads read-only (R40)
	t.Run("a later read of a small fix", func(t *testing.T) {
		w, bead := proofWorld(t, `{"findings":0}`, true)
		read := func(name string) string { b, _ := os.ReadFile(w.dir + "/" + name); return string(b) }
		if got, err := w.sdlc(proofBody, "ship", "--closes", bead, "--title", "feat: ship gates the push"); err != nil || !strings.Contains(read("cwd"), "sdlc-proof-") {
			t.Fatalf("a first read of a medium diff did not ship from a scratch copy: %v\n%s", err, got)
		}
		w.fixed("cmd/x.go")
		got, err := w.sdlc(proofBody, "ship", "--closes", bead, "--title", "feat: ship gates the push")
		if err != nil || strings.Contains(read("cwd"), "sdlc-proof-") {
			t.Errorf("a later read of a one-line fix made a scratch copy: %v\n%s", err, got)
		}
		if c := w.calls(); !strings.Contains(c, "read-only, no scratch copy: a later read of 1 code lines since the last, which rate none") {
			t.Errorf("the section does not say why the later read had no scratch copy:\n%s", c)
		}
	})
}

// A medium diff's pre-push review in a repo with no go.mod whose AGENTS.md
// states its tests runs in a scratch copy, though go does not run: it may run
// each stated command and not go test, and is told the globs and commands
// (sdlc-ldgq.3).
func TestScenarioShipProvesWithStatedTests(t *testing.T) {
	w, bead := proofWorld(t, `{"findings":0}`, false)
	w.script("go", "exit 1")
	w.write("work/AGENTS.md", "# W\n\n## Tests\n\n- `tests/test_*.py`: `./run-tests`\n")
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "stated tests")
	if got, err := w.sdlc(proofBody, "ship", "--closes", bead, "--title", "feat: ship gates the push"); err != nil {
		t.Fatalf("the push did not go on: %v\n%s", err, got)
	}
	read := func(name string) string { b, _ := os.ReadFile(w.dir + "/" + name); return string(b) }
	cwd := strings.TrimSpace(read("cwd"))
	if !strings.Contains(cwd, "sdlc-proof-") {
		t.Fatalf("the review ran in %s, not a scratch copy", cwd)
	}
	if argv := read("argv"); !strings.Contains(argv, "Bash(./run-tests *)") || strings.Contains(argv, "go test") || !strings.Contains(argv, "Edit(/"+cwd+"/**)") {
		t.Errorf("the review may not run the stated command alone in its copy:\n%s", argv)
	}
	if p := read("prompt"); !strings.Contains(p, "- `tests/test_*.py`: `./run-tests`\n") {
		t.Errorf("the review was not told the stated tests:\n%s", p)
	}
	if c := w.calls(); !strings.Contains(c, "+test") {
		t.Errorf("the section does not count the scratch-copy read:\n%s", c)
	}
}

// A pre-push review in a scratch copy whose claude ignores SIGTERM and runs
// past reviewWait ends within reviewWait and WaitDelay, and says it stopped at
// the time limit. Each read keeps its own log, so a later read of the branch
// leaves a hung read's log (sdlc-7b1c).
func TestScenarioShipStopsAHungRead(t *testing.T) {
	w, bead := proofWorld(t, `{"findings":0}`, true)
	w.script("claude", noPlugins+`in=$(cat)
case "$in" in
*"This read has a scratch copy"*) trap '' TERM; echo hung; sleep 300 ;;
esac
cat "$WORLD/answer"`)
	w.env = append(w.env, "SDLC_REVIEW_WAIT=1s")
	old := time.Now().Add(-31 * 24 * time.Hour) // a read's log past logsKept is removed, its state kept
	for _, f := range []string{"old.log", "old.second", "old.answered"} {
		w.write("state/sdlc/review/"+f, "old")
		must(t, os.Chtimes(w.dir+"/state/sdlc/review/"+f, old, old))
	}
	for i := range 2 {
		start := time.Now()
		got, _ := w.sdlc(proofBody, "ship", "--closes", bead, "--title", "feat: ship gates the push")
		if took := time.Since(start); !strings.Contains(got, "stopped at the time limit (1s)") || took > time.Second+10*time.Second+5*time.Second { // reviewWait, WaitDelay, and ship's own steps
			t.Fatalf("read %d of a claude that ignores SIGTERM did not stop at the limit, after %s:\n%s", i+1, took, got)
		}
	}
	logs, _ := filepath.Glob(w.dir + "/state/sdlc/review/*.log") // a scratch copy is detached: named for the head's commit
	if len(logs) != 2 {
		t.Fatalf("two reads of the branch and a stale log left %d logs, want the reads' 2: %v", len(logs), logs)
	}
	if _, err := os.Stat(w.dir + "/state/sdlc/review/old.second"); err == nil {
		t.Error("a second read's log past logsKept was kept")
	}
	if _, err := os.Stat(w.dir + "/state/sdlc/review/old.answered"); err != nil {
		t.Errorf("pruning removed ship's state: %v", err)
	}
	for _, l := range logs {
		if b, _ := os.ReadFile(l); !strings.Contains(string(b), "hung") {
			t.Errorf("%s lost its read's output: %q", l, b)
		}
	}
}

// Whatever keeps a read from its scratch copy, it reads read-only in the
// checkout and the push goes on; a fault says why, as does a diff with more test
// lines than a read with proof tests finishes in its limit, added or deleted. A
// diff rated below medium never asks for a copy (sdlc-rypz.4, sdlc-rypz.11).
func TestScenarioShipReadsWithoutAScratchCopy(t *testing.T) {
	realGit, err := exec.LookPath("git")
	must(t, err)
	tests := []struct {
		name    string
		moduled bool
		set     func(w *world, bead string)
		says    string // the section's line, "" for none
	}{
		{name: "no go.mod"},
		{name: "no go.mod and no Tests section", set: func(w *world, _ string) {
			w.write("work/AGENTS.md", "# W\n\n## Review\n\n- `tests/test_*.py`: `./run-tests`\n")
			w.git("add", "-A")
			w.git("commit", "-q", "-m", "no stated tests")
		}},
		{name: "go.mod not committed", set: func(w *world, _ string) { w.write("work/go.mod", "module w\n") }},
		{name: "go does not run", moduled: true, set: func(w *world, _ string) { w.script("go", "exit 1") }, says: "read-only, no scratch copy: go does not run"},
		{name: "git refuses the worktree", moduled: true, set: func(w *world, _ string) {
			w.script("git", `case "$*" in *sdlc-proof-*) [ "$1 $2" = "worktree add" ] && { echo refused >&2; exit 1; };; esac
exec `+realGit+` "$@"`)
		}, says: "read-only, no scratch copy: "},
		{name: "over the limit in added test lines", moduled: true, set: func(w *world, _ string) {
			w.testLines("cmd/x_test.go", proofTestLines+1)
			w.git("add", "-A")
			w.git("commit", "-q", "-m", "tests")
		}, says: "read-only, no scratch copy: the diff changes 501 test lines, over the 500 a read with proof tests finishes in its limit"},
		{name: "over the limit in deleted test lines", moduled: true, set: func(w *world, bead string) {
			w.git("switch", "-q", "main")
			w.testLines("cmd/x_test.go", proofTestLines+1)
			w.git("add", "-A")
			w.git("commit", "-q", "-m", "tests")
			w.git("push", "-q", "origin", "main")
			w.git("switch", "-q", bead+"-gate")
			w.git("rebase", "-q", "main")
			w.git("rm", "-q", "cmd/x_test.go")
			w.git("commit", "-q", "-m", "cut")
		}, says: "read-only, no scratch copy: the diff changes 501 test lines"},
		{name: "over the limit with no go.mod", set: func(w *world, _ string) {
			w.testLines("cmd/x_test.go", proofTestLines+1)
			w.git("add", "-A")
			w.git("commit", "-q", "-m", "tests")
		}},
		{name: "over the limit in stated test lines", set: func(w *world, _ string) {
			w.write("work/AGENTS.md", "# W\n\n## Tests\n\n- `tests/test_*.py`: `./run-tests`\n")
			w.write("work/tests/test_big.py", strings.Repeat("#\n", proofTestLines+1))
			w.git("add", "-A")
			w.git("commit", "-q", "-m", "tests")
		}, says: "read-only, no scratch copy: the diff changes 501 test lines"},
		{name: "rated low", moduled: true, set: func(w *world, bead string) {
			w.git("reset", "-q", "--hard", "origin/main")
			w.write("work/cmd/x.go", "package main\n// small\n")
			w.git("add", "-A")
			w.git("commit", "-q", "-m", "small")
			w.write("gh/pr-view-"+bead+"-gate", strings.Replace(pull(9, ""), "{", `{"headRefOid":"`+w.git("rev-parse", "HEAD")+`",`, 1))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, bead := proofWorld(t, `{"findings":0}`, tt.moduled)
			if tt.set != nil {
				tt.set(w, bead)
			}
			got, err := w.sdlc(proofBody, "ship", "--closes", bead, "--title", "feat: ship gates the push")
			if err != nil {
				t.Fatalf("the push did not go on: %v\n%s", err, got)
			}
			read := func(name string) string { b, _ := os.ReadFile(w.dir + "/" + name); return string(b) }
			if cwd := strings.TrimSpace(read("cwd")); cwd != w.work {
				t.Errorf("the review ran in %s, not the checkout", cwd)
			}
			if p := read("prompt"); p == "" || strings.Contains(p, "This read has a scratch copy") {
				t.Errorf("the review was told of a scratch copy, or did not run:\n%s", p)
			}
			if argv := read("argv"); strings.Contains(argv, "go test") || strings.Contains(argv, "Edit") {
				t.Errorf("a read-only read may write:\n%s", argv)
			}
			c := w.calls()
			if strings.Contains(c, "+test") {
				t.Errorf("a read-only read counts as the scratch-copy read's:\n%s", c)
			}
			if tt.says == "" && strings.Contains(c, "no scratch copy") || !strings.Contains(c, tt.says) {
				t.Errorf("the section should say %q:\n%s", tt.says, c)
			}
			if list := w.git("worktree", "list"); strings.Count(list, "\n") > 0 {
				t.Errorf("a worktree is left:\n%s", list)
			}
		})
	}
}

// A branch's reads can switch between proof and read-only, as a scratch copy
// fails or the rating moves. The section then has a line per mode, whose cost and
// findings come from that mode's reads alone, with a finding two modes both read
// counted in each, and --outcomes reads both lines back (sdlc-rypz.8).
func TestScenarioShipCountsEachModeApart(t *testing.T) {
	realGit, err := exec.LookPath("git")
	must(t, err)
	const (
		proved = `{"path":"a.go","line":10,"severity":"P2","title":"X","body":"x","failing":"TestX: a.go:10 got 1 want 0"}`
		a      = `{"path":"a.go","line":10,"severity":"P2","title":"X","body":"x"}`
		b      = `{"path":"b.go","line":10,"severity":"P2","title":"Y","body":"y"}`
	)
	tests := []struct {
		name          string
		noCopy        [2]bool // whether each read has no scratch copy
		first, second string
		fix           bool
		despite       string
		section       string
		outcomes      []string
		consult       string // what dispatch's consult prints, "" when it is absent, or "fail"
		says          string // a line the body holds
	}{
		{
			name: "proof, then read-only", noCopy: [2]bool{false, true}, first: proved, second: b, fix: true, despite: "Y: it stands",
			section: "opus+test, $0.12: 1 findings, 1 fixed, 0 declined, 1 with a failing test, via cli\nopus, $0.30: 1 findings, 0 fixed, 1 declined, via cli\nrated medium",
			outcomes: []string{
				"pre-push via cli, on 10 PRs (#7 to #16): 10 findings, 0 addressed (0%), 10 declined, $3.00 for none addressed; escape ratio 0 addressed of 0, 0 escaped\n",
				"pre-push+test via cli, on 10 PRs (#7 to #16): 10 findings, 10 addressed (100%), 0 declined, $0.12 per addressed finding, 10 with a failing test; escape ratio 10 addressed of 10, 0 escaped\n",
			},
		},
		{
			name: "read-only, then proof", noCopy: [2]bool{true, false}, first: a, second: b, fix: true, despite: "Y: it stands",
			section: "opus+test, $0.30: 1 findings, 0 fixed, 1 declined, 0 with a failing test, via cli\nopus, $0.12: 1 findings, 1 fixed, 0 declined, via cli\nrated medium",
			outcomes: []string{
				"pre-push via cli, on 10 PRs (#7 to #16): 10 findings, 10 addressed (100%), 0 declined, $0.12 per addressed finding; escape ratio 10 addressed of 10, 0 escaped\n",
				"pre-push+test via cli, on 10 PRs (#7 to #16): 10 findings, 0 addressed (0%), 10 declined, $3.00 for none addressed, 0 with a failing test; escape ratio 0 addressed of 0, 0 escaped\n",
			},
		},
		{
			name: "both read one finding", noCopy: [2]bool{false, true}, first: a, second: a, despite: "X: it stands",
			section: "opus+test, $0.12: 1 findings, 0 fixed, 1 declined, 0 with a failing test, via cli\nopus, $0.30: 1 findings, 0 fixed, 1 declined, via cli\nrated medium",
		},
		{
			name: "the same mode twice is one line", first: a, second: b, fix: true, despite: "Y: it stands",
			section: "opus+test, $0.42: 2 findings, 1 fixed, 1 declined, 0 with a failing test, via cli\nrated medium",
			says:    "\nsecond-reader did not read: second-reader failed (exit status 127)", // no dispatch plugin
		},
		{
			name: "the roster's reader reads once, beside, named by its model", first: a, second: b, fix: true, despite: "Y: it stands",
			consult: "▌ pre-push · default (gpt-6.1-sol)\n" + `{"path":"a.go","line":40,"severity":"P2","title":"W","body":"w"}` + "\n" + `{"path":"d.go","line":1,"severity":"P3","title":"V","body":"v"}` + "\n▌ ✓ pre-push · default — answered",
			section: "opus+test, $0.42: 2 findings, 1 fixed, 1 declined, 0 with a failing test, via cli\ngpt-6.1-sol, $0.50: 2 findings, 1 fixed, 0 declined, via cli\nrated medium",
			says:    "\n- gpt-6.1-sol P3 d.go:1 V\n",
			outcomes: []string{
				"gpt-6.1-sol via cli, on 10 PRs (#7 to #16): 20 findings, 10 addressed (50%), 0 declined, $0.50 per addressed finding; escape ratio 10 addressed of 10, 0 escaped\n",
				"pre-push+test via cli, on 10 PRs (#7 to #16): 20 findings, 10 addressed (50%), 10 declined, $0.42 per addressed finding, 0 with a failing test; escape ratio 10 addressed of 10, 0 escaped\n",
			},
		},
		{
			name: "a failed second read is one line", first: a, second: b, fix: true, despite: "Y: it stands", consult: "fail",
			section: "opus+test, $0.42: 2 findings, 1 fixed, 1 declined, 0 with a failing test, via cli\nrated medium",
			says:    "\nsecond-reader did not read: second-reader failed (exit status 1), see ",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, bead := proofWorld(t, tt.first, true)
			w.script("git", `if [ -e "$WORLD/no-copy" ]; then case "$*" in *sdlc-proof-*) [ "$1 $2" = "worktree add" ] && { echo refused >&2; exit 1; };; esac; fi
exec `+realGit+` "$@"`)
			copies := func(read int) {
				_ = os.Remove(w.dir + "/no-copy")
				if tt.noCopy[read] {
					w.write("no-copy", "")
				}
			}
			copies(0)
			if tt.consult != "" {
				answer := "mkdir -p \"$WORLD/run\" && echo '{\"model\":\"gpt-6.1-sol\"}' > \"$WORLD/run/meta.json\"\nprintf '%s\\n' '" + tt.consult + "'\necho \"→ $WORLD/run\""
				if tt.consult == "fail" {
					answer = "exit 1"
				}
				w.write("claude/plugins/marketplaces/cc-plugins/plugins/dispatch/scripts/consult.sh.gemini", "#!/bin/sh\necho \"$*\" >> \"$WORLD/consulted\"\n"+answer+"\n")
				must(t, os.Chmod(w.dir+"/claude/plugins/marketplaces/cc-plugins/plugins/dispatch/scripts/consult.sh.gemini", 0o755))
			}
			args := []string{"ship", "--closes", bead, "--title", "feat: ship gates the push"}
			if got, err := w.sdlc(proofBody, args...); err == nil {
				t.Fatalf("the first read's P2 did not stop the push:\n%s", got)
			}
			if tt.fix {
				w.fixed("a.go")
			}
			if !tt.noCopy[1] { // a later read proves only a change that rates medium itself (R40)
				w.write("work/big.go", "package main\n"+strings.Repeat("var _ = 0\n", 110))
				w.git("add", "-A")
				w.git("commit", "-q", "-m", "more")
			}
			copies(1)
			readAnswers(w, 0.30, tt.second)
			if got, err := w.sdlc(proofBody, append(args, "--despite", tt.despite)...); err != nil {
				t.Fatalf("the declined finding stopped the push: %v\n%s", err, got)
			}
			body, err := os.ReadFile(w.dir + "/gh/body")
			must(t, err)
			if _, s, _ := strings.Cut(string(body), "## Pre-push review\n\n"); !strings.HasPrefix(s, tt.section) {
				t.Errorf("the section:\n%s\nwant it to start:\n%s", s, tt.section)
			}
			if !strings.Contains(string(body), tt.says) {
				t.Errorf("the body lacks %q:\n%s", tt.says, body)
			}
			if consulted, _ := os.ReadFile(w.dir + "/consulted"); tt.consult != "" && tt.consult != "fail" && string(consulted) != "--job pre-push --base origin/main\n" {
				t.Errorf("consult ran other than once, on the pre-push job: %q", consulted)
			}
			if tt.outcomes == nil {
				return
			}
			var list []map[string]any // ten PRs with this body, so each line is judged
			for n := 16; n >= 7; n-- {
				list = append(list, map[string]any{"number": n, "title": "feat: it", "mergedAt": time.Now().Add(-time.Hour).Format(time.RFC3339), "body": string(body)})
			}
			merged := marshalOrPanic(list)
			w.write("gh/pr-list-merged", string(merged))
			w.script("git", "exec "+realGit+` "$@"`)
			out, err := w.sdlc("", "--outcomes")
			if err != nil {
				t.Fatalf("--outcomes: %v\n%s", err, out)
			}
			for _, want := range tt.outcomes {
				if !strings.Contains(out, want) {
					t.Errorf("--outcomes lacks %q:\n%s", want, out)
				}
			}
		})
	}
	for _, title := range []string{"X", "Z"} { // Z is Gemini's title for Claude's X, which a --despite may name
		t.Run("both readers report one finding, declined as "+title, func(t *testing.T) {
			w, bead := proofWorld(t, a, true)
			const consult = "claude/plugins/marketplaces/cc-plugins/plugins/dispatch/scripts/consult.sh.gemini"
			w.write(consult, "#!/bin/sh\necho '"+`{"path":"a.go","line":12,"severity":"P2","title":"`+title+`","body":"x"}`+"'\n")
			must(t, os.Chmod(w.dir+"/"+consult, 0o755))
			if got, err := w.sdlc(proofBody, "ship", "--closes", bead, "--title", "feat: ship gates the push", "--despite", title+": it stands"); err != nil {
				t.Fatalf("the declined finding stopped the push: %v\n%s", err, got)
			}
			const want = "## Pre-push review\n\nopus+test, $0.12: 1 findings, 0 fixed, 1 declined, 0 with a failing test, via cli\nsecond-reader, $0.50: 1 findings, 0 fixed, 1 declined, via cli\n"
			if body, _ := os.ReadFile(w.dir + "/gh/body"); !strings.Contains(string(body), want) {
				t.Errorf("a finding both readers report counts other than once for each:\n%s\nwant %s", body, want)
			}
		})
	}
	t.Run("a second read that cost nothing keeps its line", func(t *testing.T) {
		w, bead := proofWorld(t, a, true)
		w.write("work/big.go", "package main\n"+strings.Repeat("var _ = 0\n", 30)) // a diff ship's old simplify read would have read
		w.git("add", "-A")
		w.git("commit", "-q", "-m", "more")
		const consult = "claude/plugins/marketplaces/cc-plugins/plugins/dispatch/scripts/consult.sh.gemini"
		w.write(consult, "#!/bin/sh\nmkdir -p \"$WORLD/run\"\necho '{\"model\":\"free-model\",\"cost_usd\":0}' > \"$WORLD/run/meta.json\"\necho '{\"findings\":0}'\necho \"→ $WORLD/run\"\n")
		must(t, os.Chmod(w.dir+"/"+consult, 0o755))
		if got, err := w.sdlc(proofBody, "ship", "--closes", bead, "--title", "feat: ship gates the push", "--despite", "X: it stands"); err != nil {
			t.Fatalf("the declined finding stopped the push: %v\n%s", err, got)
		}
		if body, _ := os.ReadFile(w.dir + "/gh/body"); !strings.Contains(string(body), "\nfree-model, $0.00: 0 findings, 0 fixed, 0 declined, via cli\n") {
			t.Errorf("a second read whose run cost nothing has no line:\n%s", body)
		}
		if body, _ := os.ReadFile(w.dir + "/gh/body"); !strings.Contains(string(body), "## Pre-push review\n\n") || strings.Contains(string(body), "## Simplify") {
			t.Errorf("the body lacks a Pre-push review section or has a Simplify one:\n%s", body)
		}
		if argvs, _ := os.ReadFile(w.dir + "/claude-argvs"); strings.Contains(string(argvs), "--model haiku") {
			t.Errorf("ship started a haiku claude:\n%s", argvs)
		}
	})
	t.Run("a second read that stops after it printed is priced, and tried again on its own line", func(t *testing.T) {
		w, bead := proofWorld(t, a, true)
		const consult = "claude/plugins/marketplaces/cc-plugins/plugins/dispatch/scripts/consult.sh.gemini"
		w.write(consult, "#!/bin/sh\nmkdir -p \"$WORLD/run\"\nif [ -e \"$WORLD/consulted\" ]; then echo '{\"model\":\"model-b\"}' > \"$WORLD/run/meta.json\"; echo '{\"findings\":0}'; echo \"→ $WORLD/run\"; exit 0; fi\ntouch \"$WORLD/consulted\"\necho '{\"model\":\"model-a\"}' > \"$WORLD/run/meta.json\"\necho '▌ pre-push · a'\necho \"→ $WORLD/run\"\nexit 1\n")
		must(t, os.Chmod(w.dir+"/"+consult, 0o755))
		args := []string{"ship", "--closes", bead, "--title", "feat: ship gates the push", "--despite", "X: it stands"}
		if got, err := w.sdlc(proofBody, args...); err != nil {
			t.Fatalf("the declined finding stopped the push: %v\n%s", err, got)
		}
		if body, _ := os.ReadFile(w.dir + "/gh/body"); !strings.Contains(string(body), "\nmodel-a, $0.50: 0 findings, 0 fixed, 0 declined, via cli\n") || !strings.Contains(string(body), "\nmodel-a did not read: ") {
			t.Errorf("the failed second read that ran is not priced or named by its model:\n%s", body)
		}
		readAnswers(w, 0.12, `{"findings":0}`)
		if got, err := w.sdlc(proofBody, args...); err != nil {
			t.Fatalf("the second ship: %v\n%s", err, got)
		}
		if body, _ := os.ReadFile(w.dir + "/gh/body"); !strings.Contains(string(body), "\nmodel-a, $0.50: 0 findings, 0 fixed, 0 declined, via cli\nmodel-b, $0.50: 0 findings, 0 fixed, 0 declined, via cli\n") {
			t.Errorf("the second read did not read again after its failed read, or the two models' reads do not each have their line:\n%s", body)
		}
	})
	const near = `{"path":"a.go","line":18,"severity":"P2","title":"N","body":"n"}`
	for name, answer := range map[string]string{"declined first": a + "\n" + near, "declined second": near + "\n" + a} {
		t.Run("a reader's finding near a declined one stands, "+name, func(t *testing.T) {
			w, bead := proofWorld(t, answer, true)
			got, err := w.sdlc(proofBody, "ship", "--closes", bead, "--title", "feat: ship gates the push", "--despite", "X: it stands")
			if err == nil || !strings.Contains(got, "a.go:18 N") || strings.Contains(got, "declined P2 a.go:18") {
				t.Fatalf("declining X declined N, 8 lines from it (err %v):\n%s", err, got)
			}
		})
	}
}

// Ship knows a pre-push finding across reads by its file and nearby line,
// not its title, which a pre-push reviewer rewords: it counts each fixed once
// (sdlc-hqn), and a --despite declines it however it is worded, but not a
// finding in another file (sdlc-uje).
func TestScenarioShipKnowsAFinding(t *testing.T) {
	const a, b = `{"path":"a.go","line":10,"severity":"P2","title":"X","body":"x"}`, `{"path":"b.go","line":10,"severity":"P2","title":"Y","body":"y"}`
	ship := func(w *world, bead string, despite ...string) (string, error) {
		args := append(make([]string, 0, 5+2*len(despite)), "ship", "--closes", bead, "--title", "feat: ship gates the push")
		for _, d := range despite {
			args = append(args, "--despite", d)
		}
		return w.sdlc(shape, args...)
	}
	section := func(w *world) string {
		body, _ := os.ReadFile(w.dir + "/gh/body")
		_, s, _ := strings.Cut(string(body), "## Pre-push review\n\n")
		return s
	}
	t.Run("reads A then B fix one", func(t *testing.T) {
		w, bead := gateWorld(t, a)
		if got, err := ship(w, bead); err == nil {
			t.Fatalf("A did not stop the push:\n%s", got)
		}
		w.fixed("a.go")
		readAnswers(w, 0.12, b)
		if got, err := ship(w, bead, "Y: it stands"); err != nil {
			t.Fatalf("a declined B stopped the push: %v\n%s", err, got)
		}
		if got := section(w); !strings.HasPrefix(got, "opus, $0.24: 2 findings, 1 fixed, 1 declined, via cli\n") {
			t.Errorf("reads [A], [B]: want 1 fixed, got:\n%s", got)
		}
	})
	t.Run("reads A twice, fixes none", func(t *testing.T) {
		w, bead := gateWorld(t, a)
		if got, err := ship(w, bead); err == nil {
			t.Fatalf("A did not stop the push:\n%s", got)
		}
		if got, err := ship(w, bead, "X: it stands"); err != nil {
			t.Fatalf("a declined A stopped the push: %v\n%s", err, got)
		}
		if got := section(w); !strings.HasPrefix(got, "opus, $0.24: 1 findings, 0 fixed, 1 declined, via cli\n") {
			t.Errorf("reads [A], [A]: want 0 fixed, got:\n%s", got)
		}
	})
	t.Run("a P3 near a fixed A does not hide the fix", func(t *testing.T) {
		w, bead := gateWorld(t, a)
		if got, err := ship(w, bead); err == nil {
			t.Fatalf("A did not stop the push:\n%s", got)
		}
		w.fixed("a.go")
		readAnswers(w, 0.12, `{"path":"a.go","line":12,"severity":"P3","title":"Z","body":"z"}`)
		if got, err := ship(w, bead); err != nil {
			t.Fatalf("a P3 stopped the push: %v\n%s", err, got)
		}
		if got := section(w); !strings.HasPrefix(got, "opus, $0.24: 2 findings, 1 fixed, 0 declined, via cli\n") {
			t.Errorf("reads [A], [P3 near A]: want A fixed, got:\n%s", got)
		}
	})
	t.Run("a P3 read again as a P2 is one finding", func(t *testing.T) {
		w, bead := gateWorld(t, strings.Replace(a, "P2", "P3", 1))
		if got, err := ship(w, bead); err != nil {
			t.Fatalf("a P3 stopped the push: %v\n%s", err, got)
		}
		w.fixed("a.go")
		readAnswers(w, 0.12, a)
		if got, err := ship(w, bead, "X: it stands"); err != nil {
			t.Fatalf("a declined P2 stopped the push: %v\n%s", err, got)
		}
		if got := section(w); !strings.HasPrefix(got, "opus, $0.24: 1 findings, 0 fixed, 1 declined, via cli\n") {
			t.Errorf("reads [P3 X], [P2 X]: want one finding, declined, got:\n%s", got)
		}
	})
	t.Run("a later read printing a near finding first does not decline it", func(t *testing.T) {
		const n = `{"path":"a.go","line":18,"severity":"P2","title":"N","body":"n"}`
		w, bead := gateWorld(t, a+"\n"+n)
		if got, err := ship(w, bead, "X: it stands"); err == nil {
			t.Fatalf("N did not stop the push:\n%s", got)
		}
		w.fixed("a.go")
		readAnswers(w, 0.12, n+"\n"+a)
		if got, err := ship(w, bead, "X: it stands"); err == nil || strings.Contains(got, "declined P2 a.go:18") {
			t.Fatalf("the second read declined N, 8 lines from X (err %v):\n%s", err, got)
		}
	})
	t.Run("a despite declines a reworded finding", func(t *testing.T) {
		w, bead := gateWorld(t, a)
		if got, err := ship(w, bead, "X: it stands"); err != nil {
			t.Fatalf("a declined X stopped the push: %v\n%s", err, got)
		}
		readAnswers(w, 0.12, strings.Replace(a, `"X"`, `"X reworded"`, 1))
		// The why holds a comma: kong must not split it into two despites.
		if got, err := ship(w, bead, "X: it stands, by design"); err != nil {
			t.Fatalf("the --despite on X did not decline 'X reworded' at a.go:10: %v\n%s", err, got)
		}
		if got := section(w); !strings.Contains(got, "- declined P2 a.go:10 X reworded: it stands, by design\n") {
			t.Errorf("the body lacks the reworded finding declined:\n%s", got)
		}
	})
	t.Run("a despite stays in its file", func(t *testing.T) {
		w, bead := gateWorld(t, a)
		if got, err := ship(w, bead, "X: it stands"); err != nil {
			t.Fatalf("a declined X stopped the push: %v\n%s", err, got)
		}
		readAnswers(w, 0.12, strings.Replace(b, `"Y"`, `"X reworded"`, 1))
		if got, err := ship(w, bead, "X: it stands"); err == nil || !strings.Contains(got, "P2 b.go:10 X reworded\n") {
			t.Fatalf("the --despite on X at a.go declined a finding in b.go: %v\n%s", err, got)
		}
	})
	// A golden file's added line the bead does not quote stops the push
	// before any read; the line it quotes passes (R44).
	// a golden line that is not, whole, a quoted line, or a golden file
	// missing at HEAD, stops the push (R44)
	for _, c := range []struct{ name, said, golden, file, want, not string }{
		{"a golden line not quoted on the bead", "Saved.", "words.txt", "Saved.\nSaved it all.\n", "words.txt: Saved it all.\n", "words.txt: Saved.\n"},
		{"a golden line that begins ++", "Saved.", "words.txt", "++ more\n", "words.txt: ++ more\n", "\x00"},
		{"a golden line, shipped from a subdirectory", "Saved.", "words.txt", "Saved it all.\n", "words.txt: Saved it all.\n", "\x00"},
		{"a golden line cut short of the quoted line", "Saved it all.", "words.txt", "Saved it\n", "words.txt: Saved it\n", "\x00"},
		{"a golden file missing at HEAD", "Saved.", "word.txt", "Unapproved.\n", "word.txt: no such file at HEAD\n", "\x00"},
		{"a golden line quoted with its indent", "  Saved it all.", "words.txt", "  Saved it all.\n", "", "words.txt: "},
		{"a quoted golden line that holds quotes", `Type "yes" to go on.`, "words.txt", "Type \"yes\" to go on.\n", "", "words.txt: "},
		{"a golden line its body's Lines dk reads quotes", "Saved.", "words.txt", "Saved.\n", "", "words.txt: "},
		{"a golden line its body's Lines dk reads does not quote", "Saved.", "words.txt", "Saved.\nSaved it all.\n", "words.txt: Saved it all.\n", "words.txt: Saved.\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, bead := gateWorld(t, "")
			says, golden := "It says \""+c.said+"\"", "Golden: `"+c.golden+"`"
			if strings.Contains(c.name, "Lines dk reads") { // the bead's shape since its lines left the acceptance criteria
				w.bd("update", bead, "--description", "## Goal\n\nIt saves.\n\n## Lines dk reads\n\n- \""+c.said+"\"\n\n"+golden+"\n\n## Givens\n\n- none\n", "--acceptance", "ship reviews first.\n"+says)
				w.script("claude", noPlugins+`cat > "$WORLD/prompt"
cat "$WORLD/answer"`)
			} else {
				w.bd("update", bead, "--acceptance", "ship reviews first.\n"+says+"\n"+golden)
			}
			w.write("work/words.txt", c.file)
			w.write("work/sub/x", "")
			w.git("add", "-A")
			w.git("commit", "-q", "-m", "words")
			at := w.work
			if strings.Contains(c.name, "subdirectory") {
				at += "/sub"
			}
			got, err := w.run(at, shape+"- [ ] "+says+"\n- [ ] "+golden+"\n", sdlcBin, "ship", "--closes", bead, "--title", "feat: ship gates the push")
			if prompt, _ := os.ReadFile(w.dir + "/prompt"); c.want == "" && strings.Contains(c.name, "Lines dk reads") &&
				(!strings.Contains(string(prompt), bead+":\n- \""+c.said+"\"\n\n"+golden+"\n") || strings.Contains(string(prompt), "- none")) {
				t.Errorf("the reviewer is not given the bead's Lines dk reads, and only those:\n%s", prompt)
			}
			if c.want == "" && strings.Contains(got, c.not) {
				t.Errorf("want no golden line listed:\n%s", got)
			} else if c.want != "" && (err == nil || !strings.Contains(got, c.want) || strings.Contains(got, c.not) || strings.Contains(w.calls(), "pr create")) {
				t.Errorf("want the push stopped on %q alone: %v\n%s", c.want, err, got)
			}
		})
	}
}

// A push with no body to an open PR replaces the PR body's Pre-push review
// section with the new read's, its clauses those of the beads the PR
// closes, so --outcomes reads every read's cost
// (sdlc-9yf).
func TestScenarioShipUpdatesPrePushOnEmptyStdin(t *testing.T) {
	w, bead := gateWorld(t, `{"findings":0}`)
	if got, err := w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship gates the push"); err != nil {
		t.Fatalf("got %v\n%s", err, got)
	}
	body, _ := os.ReadFile(w.dir + "/gh/body")
	open := marshalOrPanic([]map[string]any{{"number": 9, "body": string(body)}})
	w.write("gh/pr-list-open", string(open))
	readAnswers(w, 0.30, `{"findings":0}`)
	if got, err := w.sdlc("", "ship", "--closes", "none", "--title", "feat: ship gates the push"); err != nil {
		t.Fatalf("got %v\n%s", err, got)
	}
	// each read's log is named for when it started (sdlc-7b1c), so the failed second read's path differs
	stamp := regexp.MustCompile(`-\d{8}-\d{6}\.\d{3}\.second`)
	want := strings.Replace(stamp.ReplaceAllString(string(body), ".second"), "opus, $0.12:", "opus, $0.42:", 1)
	if want == string(body) || !strings.Contains(stamp.ReplaceAllString(w.calls(), ".second"), "pr edit 9 --body "+want) {
		t.Errorf("the PR's section does not show the second read's total; want the body\n%s\ncalls:\n%s", want, w.calls())
	}
	// the PR's own body, as gh gives it, piped back with an edit: ship drops
	// the section and Closes line it wrote and writes them once (sdlc-ofbz)
	readAnswers(w, 0.30, `{"findings":0}`)
	edited := strings.Replace(string(body), "Meets R1.", "Meets R2.", 1) + "Closes: sdlc-old\n" // a bead this run no longer names
	got, err := w.sdlc(edited, "ship", "--closes", bead, "--title", "feat: ship gates the push")
	if err != nil {
		t.Fatalf("ship refused the body it wrote earlier: %v\n%s", err, got)
	}
	calls := w.calls()
	last := calls[strings.LastIndex(calls, "pr edit 9 --body "):]
	if !strings.Contains(last, "Meets R2.") || strings.Count(last, "## Pre-push review") != 1 || strings.Count(last, "Closes: "+bead) != 1 || strings.Contains(last, "sdlc-old") {
		t.Errorf("want the edited body with one section and one Closes line; got\n%s", last)
	}
	// no body, and --closes naming another bead: the PR closes that one, not
	// the old (sdlc-os4o); --closes none above left its Closes lines as they were
	other := w.bd("create", "Other", "--acceptance", "ship reviews first.", "--silent")
	w.write("gh/pr-list-open", string(marshalOrPanic([]map[string]any{{"number": 9, "body": string(body)}})))
	readAnswers(w, 0.30, `{"findings":0}`)
	if got, err := w.sdlc("", "ship", "--closes", other, "--title", "feat: ship gates the push"); err != nil {
		t.Fatalf("got %v\n%s", err, got)
	}
	calls = w.calls()
	last = calls[strings.LastIndex(calls, "pr edit 9 --body "):]
	if strings.Count(last, "Closes: "+other) != 1 || strings.Contains(last, "Closes: "+bead) || strings.Count(last, "## Pre-push review") != 1 || !strings.Contains(last, "Meets R1.") {
		t.Errorf("want the body closing only %s; got\n%s", other, last)
	}
	// nor does a body ship did not write, with no Pre-push review section, keep the old bead
	w.write("gh/pr-list-open", string(marshalOrPanic([]map[string]any{{"number": 9, "body": "By hand.\n\nCloses: " + bead + "\n"}})))
	readAnswers(w, 0.30, `{"findings":0}`)
	if got, err := w.sdlc("", "ship", "--closes", other, "--title", "feat: ship gates the push"); err != nil {
		t.Fatalf("got %v\n%s", err, got)
	}
	calls = w.calls()
	last = calls[strings.LastIndex(calls, "pr edit 9 --body "):]
	if !strings.HasPrefix(last, "pr edit 9 --body By hand.\n\nCloses: "+other+"\n") || strings.Contains(last, "Closes: "+bead) {
		t.Errorf("want the hand-written body closing only %s; got\n%s", other, last)
	}
}

// Before the push, ship runs each test a ticked clause names, without
// -short, and refuses, naming it, when one fails or matches no test; a run that cannot start
// pushes anyway and says the tests did not run (sdlc-gtj.3, R29).
func TestScenarioShipRunsClauseTests(t *testing.T) {
	const body = "Ship runs the clause tests.\n\nMeets R29.\n\n- [x] ship reviews first. `TestRed` `TestLong` `TestNone`\n- [ ] not ticked. `TestUnticked`\n"
	w, bead := gateWorld(t, `{"findings":0}`)
	w.write("work/go.mod", "module w\n\ngo 1.21\n")
	w.write("work/cmd/sdlc/x_test.go", `package main

import "testing"

func TestRed(t *testing.T) { t.Fatal("red") }

func TestLong(t *testing.T) {
	if testing.Short() {
		t.Skip("a scenario")
	}
	t.Fatal("ran without -short")
}

func TestUnticked(t *testing.T) { t.Fatal("unticked ran") }
`)
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "tests")
	ship := func() (string, error) {
		return w.sdlc(body, "ship", "--closes", bead, "--title", "feat: ship gates the push")
	}
	got, err := ship()
	if err == nil || !strings.Contains(got, "a ticked clause's test fails: TestLong, TestRed; a ticked clause names no test in this repo: TestNone") || strings.Contains(got, "TestUnticked") {
		t.Fatalf("ship did not refuse naming each failing ticked test: %v\n%s", err, got)
	}
	if strings.Contains(w.calls(), "pr create") {
		t.Error("a refused ship opened the PR")
	}
	if rev, _ := w.run(w.dir, "", "git", "--git-dir=origin.git", "rev-parse", bead+"-gate"); !strings.Contains(rev, "fatal") {
		t.Error("a refused ship pushed the branch")
	}
	w.git("rm", "-q", "go.mod")
	w.git("commit", "-q", "-m", "no module")
	got, err = ship()
	if err != nil || !strings.Contains(got, "clause tests did not run: ") || !strings.Contains(w.calls(), "pr create") {
		t.Fatalf("a test run that cannot start stopped the ship, or went unsaid: %v\n%s", err, got)
	}
}

// Ship runs each ticked clause's test the branch adds on origin/main, with
// the branch's test files, and refuses one that passes there as
// under-specified, unless --despite 'tests: <why>' declines it; one that
// does not build there fails there; a run that cannot start ships and says
// so. No worktree of origin/main is left (sdlc-gtj.4, R29).
func TestScenarioShipRedBeforeGreen(t *testing.T) {
	const body = "Ship sees each test red first.\n\nMeets R29.\n\n- [x] ship reviews first. `TestGreen`\n"
	setup := func(t *testing.T, mainHasModule bool, test string) *world {
		t.Helper()
		w, bead := gateWorld(t, `{"findings":0}`)
		if mainHasModule {
			w.git("switch", "-q", "main")
			w.write("work/go.mod", "module w\n\ngo 1.21\n")
			w.write("work/cmd/sdlc/main.go", "package main\n\nfunc main() {}\n")
			w.git("add", "-A")
			w.git("commit", "-q", "-m", "module")
			w.git("push", "-q", "origin", "main")
			w.git("switch", "-q", bead+"-gate")
			w.git("rebase", "-q", "main")
		}
		w.write("work/go.mod", "module w\n\ngo 1.21\n")
		w.write("work/cmd/sdlc/main.go", "package main\n\nfunc main() {}\n\nfunc built() bool { return true }\n")
		w.write("work/cmd/sdlc/x_test.go", "package main\n\nimport (\n\t\"os\"\n\t\"os/exec\"\n\t\"strings\"\n\t\"testing\"\n)\n\nvar _, _, _ = os.Getenv, exec.Command, strings.Contains\n\nfunc TestGreen(t *testing.T) {\n"+test+"\n}\n")
		w.git("add", "-A")
		w.git("commit", "-q", "-m", "tests")
		w.write("gh/pr-view-"+bead+"-gate", strings.Replace(pull(9, ""), "{", `{"headRefOid":"`+w.git("rev-parse", "HEAD")+`",`, 1))
		t.Cleanup(func() {
			if list := w.git("worktree", "list"); strings.Count(list, "\n") > 0 {
				t.Errorf("a worktree of origin/main is left:\n%s", list)
			}
		})
		return w
	}
	ship := func(w *world, despite ...string) (string, error) {
		args := append(make([]string, 0, 5+2*len(despite)), "ship", "--closes", beadID, "--title", "feat: ship gates the push")
		for _, d := range despite {
			args = append(args, "--despite", d)
		}
		return w.sdlc(body, args...)
	}
	t.Run("passes on main", func(t *testing.T) {
		w := setup(t, true, "")
		got, err := ship(w)
		if err == nil || !strings.Contains(got, "red before green") || !strings.Contains(got, "under-specified: TestGreen") || strings.Contains(w.calls(), "pr create") {
			t.Fatalf("ship did not refuse a test that passes on origin/main: %v\n%s", err, got)
		}
		got, err = ship(w, "tests: a refactor keeps behaviour")
		if err != nil || !strings.Contains(got, "TestGreen pass on origin/main; declined: a refactor keeps behaviour") || !strings.Contains(w.calls(), "pr create") {
			t.Fatalf("--despite 'tests: …' did not ship it: %v\n%s", err, got)
		}
		// a later push that changes no clause test runs none on main (R40)
		w.write("gh/pr-list-open", `[{"number":9}]`)
		w.fixed("cmd/sdlc/main.go")
		got, err = ship(w)
		if err != nil || strings.Contains(got, "red before green") {
			t.Fatalf("a later push that changes no test ran red before green, or was refused: %v\n%s", err, got)
		}
	})
	t.Run("ticked on a later push", func(t *testing.T) {
		w := setup(t, true, "")
		got, err := w.sdlc(strings.Replace(body, "- [x]", "- [ ]", 1), "ship", "--closes", beadID, "--title", "feat: ship gates the push")
		if err != nil || strings.Contains(got, "red before green") {
			t.Fatalf("an unticked clause's test was run on main, or the ship refused: %v\n%s", err, got)
		}
		w.write("gh/pr-list-open", `[{"number":9}]`)
		w.fixed("cmd/sdlc/main.go")
		if got, err := ship(w); err == nil || !strings.Contains(got, "under-specified: TestGreen") {
			t.Fatalf("a test first ticked on a later push was never seen red: %v\n%s", err, got)
		}
	})
	t.Run("does not build on main", func(t *testing.T) {
		w := setup(t, true, "\tif !built() {\n\t\tt.Fatal(\"not built\")\n\t}")
		got, err := ship(w)
		if err != nil || !strings.Contains(got, "red before green: TestGreen fail on origin/main") || !strings.Contains(w.calls(), "pr create") {
			t.Fatalf("a test that does not build on origin/main did not ship: %v\n%s", err, got)
		}
	})
	t.Run("cannot start on main", func(t *testing.T) {
		w := setup(t, false, "")
		got, err := ship(w)
		if err != nil || !strings.Contains(got, "red before green not checked: ") || !strings.Contains(w.calls(), "pr create") {
			t.Fatalf("a run on origin/main that cannot start stopped the ship, or went unsaid: %v\n%s", err, got)
		}
	})
	// tidy keeps only a locked worktree, so the run's must be locked while
	// it runs, and removed after, whether the test passed or failed there;
	// the failing one passes on the branch, so ship gets as far as main.
	for name, fail := range map[string]string{"locked while it passes": "", "locked while it fails": "\tif wd, _ := os.Getwd(); strings.Contains(wd, \"sdlc-main-\") {\n\t\tt.Fatal(\"red\")\n\t}"} {
		t.Run(name, func(t *testing.T) {
			w := setup(t, true, "\tout, _ := exec.Command(\"git\", \"worktree\", \"list\", \"--porcelain\").Output()\n\tf, _ := os.OpenFile(os.Getenv(\"WORLD\")+\"/wt\", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)\n\t_, _ = f.Write(out)\n"+fail)
			got, _ := ship(w, "tests: it checks the lock")
			list, _ := os.ReadFile(w.dir + "/wt")
			if !lockedTemp(string(list), "sdlc-main-") {
				t.Errorf("the run's worktree was not locked:\n%s\n%s", list, got)
			}
		})
	}
}

// shipRated ships branch feat as PR 10 changing files, and is what ship said
// and the rating it wrote on the head, or "".
func shipRated(t *testing.T, w *world, files string) (said, rating string) {
	t.Helper()
	const shape = "Ship checks the title.\n\nMeets R1.\n\n- [x] ship rates it. `TestShip`\n"
	_, bead := w.epic()
	w.bd("update", bead, "--acceptance", "ship rates it.")
	w.git("switch", "-q", "-C", "feat")
	view := strings.Replace(pull(10, ""), `"files":[{"path":"cmd/x.go","additions":10}]`, `"files":`+files, 1)
	w.write("gh/pr-view-feat", strings.Replace(view, "{", `{"headRefOid":"`+w.git("rev-parse", "HEAD")+`",`, 1))
	said, err := w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship rates it")
	if err != nil {
		t.Fatalf("got %v\n%s", err, said)
	}
	_, rating, _ = strings.Cut(w.calls(), "context=sdlc/review -f description=")
	rating, _, _ = strings.Cut(rating, "\n")
	return said, rating
}

// Ship rates a PR by its lines of code alone, with no snipe on PATH, and a
// slow write of the rating (2.5s) still lands (sdlc-sow.19, sdlc-b9um.2).
func TestScenarioShipRatesByLines(t *testing.T) {
	for _, tt := range []struct{ files, want string }{
		{`[{"path":"cmd/x.go","additions":40}]`, "low: it changes 40 lines of code"},
		{`[{"path":"cmd/x.go","additions":30},{"path":"cmd/x_test.go","deletions":4}]`, "medium: it changes 30 lines of code, and it deletes test lines"},
	} {
		t.Run(tt.want, func(t *testing.T) {
			w := newWorld(t)
			w.without("snipe")
			w.write("gh/slow", "")
			said, rating := shipRated(t, w, tt.files)
			if strings.Contains(said, "not rated") || rating != tt.want {
				t.Errorf("rating = %q, want %q\n%s", rating, tt.want, said)
			}
		})
	}
}

// Ship pushes nothing while the pre-push review has a P1 that is neither
// fixed nor declined; declined with --despite, it pushes and the body
// carries the why; a review that finds none, or cannot run, pushes too
// (sdlc-c6t.3).
func TestScenarioShipRefusesUnreviewed(t *testing.T) {
	setup := gateWorld
	pushed := func(w *world, bead string) bool {
		rev, _ := w.run(w.dir, "", "git", "--git-dir=origin.git", "rev-parse", "--verify", "-q", bead+"-gate")
		return rev == w.git("rev-parse", "HEAD")
	}

	t.Run("declined", func(t *testing.T) {
		w, bead := setup(t, `{"path":"cmd/x.go","line":2,"severity":"P1","title":"the gate leaks","body":"it does"}`+"\n"+`{"path":"cmd/x.go","line":3,"severity":"P3","title":"a loose name","body":"rename it"}`)
		got, err := w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship gates the push")
		if err == nil || pushed(w, bead) || !strings.Contains(got, "P1 cmd/x.go:2 the gate leaks\n  it does\n") || // every finding the closing line counts is printed (sdlc-2bnv)
			!strings.Contains(got, "\n- P3 cmd/x.go:3 a loose name\n") || !strings.Contains(got, "review: $0.12 ") ||
			!strings.Contains(got, "fix each in a commit, or ship again with --despite '<finding title or clause>: <why it stands>' for each you decline") {
			t.Fatalf("an unanswered P1 did not stop the push: %v\n%s", err, got)
		}
		got, err = w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship gates the push", "--despite", "the gate leaks: it is closed by the caller", "--despite", "gone: no longer printed")
		if err != nil || !pushed(w, bead) {
			t.Fatalf("a declined P1 still stopped the push: %v\n%s", err, got)
		}
		if c := w.calls(); !strings.Contains(c, "## Pre-push review\n\nopus, $0.24: 2 findings, 0 fixed, 1 declined, via cli\nrated medium: it changes 102 lines of code\nsecond-reader did not read: ") || // no dispatch plugin
			!strings.Contains(c, "\n- declined P1 cmd/x.go:2 the gate leaks: it is closed by the caller\n") || strings.Contains(c, "gone") {
			t.Errorf("the body lacks the rating, the declined finding and its why, or keeps a dropped one; calls:\n%s", c)
		}
	})
	t.Run("a later read", func(t *testing.T) {
		w, bead := setup(t, `{"findings":0}`)
		if got, err := w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship gates the push"); err != nil || !pushed(w, bead) {
			t.Fatalf("a read that found none stopped the push: %v\n%s", err, got)
		}
		w.write("gh/pr-list-open", `[{"number":9}]`)
		w.fixed("cmd/y.go")
		readAnswers(w, 0.12, `{"path":"cmd/y.go","line":40,"severity":"P2","title":"a later leak","body":"found on a later read"}`)
		if got, err := w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship gates the push"); err == nil || pushed(w, bead) {
			t.Fatalf("a P2 found on a later read did not stop the push:\n%s", got)
		}
	})
	t.Run("not run", func(t *testing.T) {
		w, bead := setup(t, "")
		e := marshalOrPanic(map[string]any{"type": "result", "total_cost_usd": 0.12, "result": "Looks good to me."}) // no verdict either
		w.write("answer", string(e)+"\n")
		got, err := w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship gates the push")
		if err != nil || !pushed(w, bead) || !strings.Contains(got, "not reviewed: claude printed no findings to read") ||
			!strings.Contains(w.calls(), "## Pre-push review\n\nreview did not run: claude printed no findings to read") || //nolint:dupword // pinned output text
			!strings.Contains(w.calls(), "\n- not judged: ship reviews first.\n") {
			t.Errorf("a review that could not run stopped the push or went unsaid: %v\n%s\ncalls:\n%s", err, got, w.calls())
		}
	})
}

// Ship pushes nothing while make check fails, and prints the failing
// target's last lines (sdlc-c6t.3); after --commit made its commit, it says
// to ship again without it.
func TestScenarioShipRefusesRedCheck(t *testing.T) {
	w := newWorld(t)
	w.write("work/Makefile", "check:\n\t@seq 1 30; echo boom; exit 1\n")
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "make")
	w.git("switch", "-q", "-c", "red")
	got, err := w.sdlc("", "ship", "--closes", "none", "--title", "feat: red check")
	if err == nil || !strings.Contains(got, "not shipped: make check failed:\n") || !strings.Contains(got, "\n30\nboom\n") || strings.Contains(got, "\n11\n") {
		t.Errorf("a red make check did not stop ship with its last 20 lines: %v\n%s", err, got)
	}
	if rev, _ := w.run(w.dir, "", "git", "--git-dir=origin.git", "rev-parse", "--verify", "-q", "red"); rev != "" {
		t.Error("the branch is on origin after a red make check")
	}
	w.write("msg", "feat: red check\n")
	w.write("work/x.txt", "x\n")
	w.git("add", "x.txt")
	if got, err := w.sdlc("", "ship", "--commit", w.dir+"/msg", "--closes", "none", "--title", "feat: red check"); err == nil || !strings.Contains(got, "the commit is made, so ship again with --commit and a new message for a fix") {
		t.Errorf("a red make check after --commit did not say to leave it out: %v\n%s", err, got)
	}
}

func TestScenarioShipRefusesBadBodyBeforePushing(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	w.bd("update", bead, "--acceptance", "the body is not checked when a PR is open.")
	w.git("switch", "-q", "-c", bead+"-bad")
	badBody := "Ship checks the body.\n\nMeets R1.\n\n- [x] test\n"
	got, err := w.sdlc(badBody, "ship", "--closes", bead, "--title", "feat(x): bad body")
	if err == nil {
		t.Fatalf("ship should refuse a body lacking a clause, but got %q", got)
	}
	// one run names every fault: the title's and the body's
	if !strings.Contains(got, "not shipped: the body lacks an acceptance clause of") || !strings.Contains(got, "scope in brackets") {
		t.Errorf("the refusal should name the missing clause and the title's scope, got: %s", got)
	}
	rev, _ := w.run(w.dir, "", "git", "--git-dir=origin.git", "rev-parse", bead+"-bad")
	if rev != "" && !strings.Contains(rev, "fatal") {
		t.Error("the branch should not be on origin after a refused body")
	}
	// a clause the bead stores as a '- [ ]' box matches the body's ticked box (sdlc-bdhh)
	w.bd("update", bead, "--acceptance", "- [ ] the body is checked.")
	if got, _ := w.sdlc("Ship checks the body.\n\nMeets R1.\n\n- [x] the body is checked.\n", "ship", "--closes", bead, "--title", "feat(x): bad body"); strings.Contains(got, "lacks an acceptance clause") || !strings.Contains(got, "scope in brackets") {
		t.Errorf("a ticked '- [x]' clause was refused against the bead's '- [ ]' box: %s", got)
	}
	w.write("gh/pr-list-open", `[{"number":99,"isDraft":false}]`)
	w.write("gh/pr-view-"+bead+"-bad", strings.Replace(pull(99, ""), "{", `{"headRefOid":"`+w.git("rev-parse", "HEAD")+`",`, 1))
	goodGot, goodErr := w.sdlc("", "ship", "--closes", "none", "--title", "feat: already open")
	if goodErr != nil || !strings.HasPrefix(goodGot, "pushed "+bead+"-bad to #99\n") || strings.Contains(w.calls(), "pr edit") {
		t.Fatalf("ship with no body should only push to an already-open PR; got %v\n%s", goodErr, goodGot)
	}
}

// ship, after the push, with every bot benched, has a fresh claude read the
// PR on the model its rating names and posts what it finds on the head it
// pushed (TestPostReview holds how); a review that cannot run posts nothing
// and says why.
func TestScenarioShipPostsClaudeReview(t *testing.T) {
	const shape = "Ship checks the title.\n\nMeets R1.\n\n- [x] ship posts a review. `TestShip`\n"
	e := marshalOrPanic(map[string]any{"type": "result", "duration_ms": 12000, "total_cost_usd": 0.03, "result": `{"path":"cmd/x.go","line":2,"severity":"P2","title":"a wrong sum","body":"x"}`})
	for name, tt := range map[string]struct {
		answer, said string
		marked       bool // the branch also changes a file marked generated
	}{
		"findings":      {string(e) + "\n", "review: $0.03 ", false},
		"a marked file": {string(e) + "\n", "review: $0.03 ", true},
		"claude fails":  {"", "not reviewed by claude: claude failed (exit status 1)", false},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			_, bead := w.epic() // no acceptance clause, so the empty diff, rated none, gets no pre-push review
			if tt.answer != "" {
				w.write("answer", tt.answer)
			}
			w.write("state/sdlc/benched.tsv", "cubic\t2999-10-23\tmonthly limit\ncopilot\t2999-10-21\n")
			w.script("claude", noPlugins+`cat > "$WORLD/prompt"
cat "$WORLD/answer"`)
			w.git("switch", "-q", "-c", "feat")
			if tt.marked {
				w.write("work/.gitattributes", "gen.md linguist-generated\n")
				w.write("work/gen.md", "made\n")
				w.write("work/notes.md", "written\n") // no code, so still rated none before the push
				w.git("add", "-A")
				w.git("commit", "-q", "-m", "docs")
			}
			head := w.git("rev-parse", "HEAD")
			view := strings.Replace(pull(10, ""), `"additions":10`, `"additions":101`, 1) // medium
			w.write("gh/pr-view-feat", strings.Replace(view, "{", `{"headRefOid":"`+head+`",`, 1))
			got, err := w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship posts a review")
			if err != nil || !strings.Contains(got, tt.said) {
				t.Fatalf("got %v\n%s\nwant %q", err, got, tt.said)
			}
			posted, _ := os.ReadFile(w.dir + "/gh/posted")
			if tt.answer == "" {
				if len(posted) > 0 {
					t.Errorf("ship posted a review: %s", posted)
				}
				return
			}
			if argv, _ := os.ReadFile(w.dir + "/consulted-claude"); !strings.Contains(string(argv), "--agent claude --model opus") || !strings.Contains(string(posted), `"commit_id":"`+head+`"`) || !strings.Contains(string(posted), "a wrong sum") {
				t.Errorf("not the model the rating names, or not on the head pushed: %s\n%s", argv, posted)
			}
			prompt, _ := os.ReadFile(w.dir + "/prompt")
			if left := strings.Contains(string(prompt), "left out of this review:\n- gen.md\n") && strings.Contains(string(prompt), "...HEAD -- ':(top,exclude,literal)gen.md'\n"); left != tt.marked {
				t.Errorf("the PR review left out the marked file: %v, want %v:\n%s", left, tt.marked, prompt)
			}
		})
	}
}

// In a repo whose AGENTS.md lists its stated tests, ship runs each test file
// a ticked clause names with the stated command and refuses one that fails or
// that the repo does not have; it refuses a file the branch changes that also
// passes on origin/main, unless --despite 'tests: …' declines it, and judges
// such a file there once while it is unchanged; a stated command that is not
// installed ships and says so (sdlc-pyx5.2, R82). A clause may name a file by
// its bare name, or with ::test_name after it (sdlc-pyx5.4).
func TestScenarioShipRunsStatedTests(t *testing.T) {
	setup := func(t *testing.T, runner string) *world {
		t.Helper()
		w, bead := gateWorld(t, `{"findings":0}`)
		// the stub runner runs a test file as shell, and logs where it ran
		w.script("runtest", `pwd >> "$WORLD/runs"; exec sh "$1"`)
		w.write("work/AGENTS.md", "# Agents\n\n## Tests\n\n- `tests/test_*.py`: `"+runner+"`\n")
		w.write("work/src/load.py", "loaded\n")
		w.write("work/tests/test_load.py", "grep -q loaded src/load.py\n") // fails on main, which has no src/load.py
		w.write("work/tests/test_green.py", "exit 0\n")
		w.write("work/tests/test_fail.py", "exit 1\n")
		w.git("add", "-A")
		w.git("commit", "-q", "-m", "tests")
		w.write("gh/pr-view-"+bead+"-gate", strings.Replace(pull(9, ""), "{", `{"headRefOid":"`+w.git("rev-parse", "HEAD")+`",`, 1))
		return w
	}
	ship := func(w *world, files string, despite ...string) (string, error) {
		args := append(make([]string, 0, 5+2*len(despite)), "ship", "--closes", beadID, "--title", "feat: ship gates the push")
		for _, d := range despite {
			args = append(args, "--despite", d)
		}
		return w.sdlc("Ship runs the stated tests.\n\nMeets R82.\n\n- [x] ship reviews first. "+files+"\n- [ ] not ticked. `tests/test_fail.py`\n", args...)
	}
	onMain := func(w *world) int {
		runs, _ := os.ReadFile(w.dir + "/runs")
		return strings.Count(string(runs), "sdlc-main-")
	}
	t.Run("fails or missing", func(t *testing.T) {
		w := setup(t, "runtest")
		got, err := ship(w, "`tests/test_fail.py` `tests/test_gone.py`")
		if err == nil || !strings.Contains(got, "not shipped: a ticked clause's test file fails: tests/test_fail.py") ||
			!strings.Contains(got, "not shipped: a ticked clause names a test file this repo does not have: tests/test_gone.py") || strings.Contains(w.calls(), "pr create") {
			t.Fatalf("ship did not refuse a failing and a missing test file: %v\n%s", err, got)
		}
	})
	t.Run("fails beside a runner that cannot start", func(t *testing.T) {
		w := setup(t, "runtest")
		w.write("work/AGENTS.md", "# Agents\n\n## Tests\n\n- `tests/test_*.py`: `runtest`\n- `other/test_*.py`: `sdlc-no-such-runner`\n")
		w.write("work/other/test_x.py", "exit 0\n")
		w.write("work/tests/test_untracked.py", "exit 0\n")
		w.git("add", "AGENTS.md", "other")
		w.git("commit", "-q", "-m", "a second runner")
		got, err := ship(w, "`tests/test_fail.py` `other/test_x.py` `tests/test_untracked.py`")
		if err == nil || !strings.Contains(got, "a ticked clause's test file fails: tests/test_fail.py") ||
			!strings.Contains(got, "this repo does not have: tests/test_untracked.py") || strings.Contains(w.calls(), "pr create") {
			t.Fatalf("a runner that cannot start let a failing or untracked test file ship: %v\n%s", err, got)
		}
	})
	t.Run("passes on main", func(t *testing.T) {
		w := setup(t, "runtest")
		got, err := ship(w, "`tests/test_green.py`")
		if err == nil || !strings.Contains(got, "not shipped: red before green: tests/test_green.py, a ticked clause's test file, also passes on origin/main, so it does not test the change; make it fail there, or ship again with --despite 'tests: <why it passes there>'") || strings.Contains(w.calls(), "pr create") {
			t.Fatalf("ship did not refuse a test file that passes on origin/main: %v\n%s", err, got)
		}
		got, err = ship(w, "`tests/test_green.py`", "tests: it pins today's behaviour")
		if err != nil || !strings.Contains(w.calls(), "pr create") {
			t.Fatalf("--despite 'tests: …' did not ship it: %v\n%s", err, got)
		}
	})
	t.Run("declined judges only what ran", func(t *testing.T) {
		w := setup(t, "runtest")
		w.write("work/AGENTS.md", "# Agents\n\n## Tests\n\n- `tests/test_*.py`: `runtest`\n- `other/test_*.py`: `sdlc-later-runner`\n")
		w.write("work/other/test_x.py", "exit 0\n")
		w.git("add", "-A")
		w.git("commit", "-q", "-m", "a second runner")
		w.write("gh/pr-view-"+w.git("branch", "--show-current"), strings.Replace(pull(9, ""), "{", `{"headRefOid":"`+w.git("rev-parse", "HEAD")+`",`, 1))
		const files = "`tests/test_green.py` `other/test_x.py`"
		got, err := ship(w, files, "tests: it pins today's behaviour")
		if err != nil || !strings.Contains(got, "red before green not checked: other/test_x.py") || !strings.Contains(w.calls(), "pr create") {
			t.Fatalf("a declined ship did not say a file went unchecked on origin/main: %v\n%s", err, got)
		}
		w.script("sdlc-later-runner", `exec sh "$1"`)
		w.write("gh/pr-list-open", `[{"number":9}]`)
		w.fixed("cmd/x.go")
		got, err = ship(w, files)
		if err == nil || !strings.Contains(got, "not shipped: red before green: other/test_x.py, a ticked clause") {
			t.Fatalf("a file whose runner could not start was recorded as judged: %v\n%s", err, got)
		}
	})
	t.Run("red before green", func(t *testing.T) {
		w := setup(t, "runtest")
		got, err := ship(w, "`tests/test_load.py`")
		if err != nil || !strings.Contains(got, "clause tests pass: tests/test_load.py") || !strings.Contains(got, "red before green: tests/test_load.py fails on origin/main, as it should") || !strings.Contains(w.calls(), "pr create") {
			t.Fatalf("a test file red on main and green on the branch did not ship: %v\n%s", err, got)
		}
		if onMain(w) != 1 {
			t.Fatalf("want one run on origin/main, got %d", onMain(w))
		}
		w.write("gh/pr-list-open", `[{"number":9}]`)
		w.fixed("cmd/x.go")
		got, err = ship(w, "`tests/test_load.py`")
		if err != nil || onMain(w) != 1 {
			t.Fatalf("a second ship ran the unchanged test file on origin/main again (%d runs there): %v\n%s", onMain(w), err, got)
		}
	})
	t.Run("by bare name", func(t *testing.T) {
		w := setup(t, "runtest")
		w.write("work/AGENTS.md", "# Agents\n\n## Tests\n\n- `tests/test_*.py`: `runtest`\n- `other/test_*.py`: `runtest`\n- `any/*`: `runtest`\n- `more tests/test_*.py`: `runtest`\n")
		w.write("work/tests/test_twin.py", "grep -q loaded src/load.py\n")
		w.write("work/other/test_twin.py", "grep -q loaded src/load.py\n")
		w.write("work/more tests/test_space.py", "exit 0\n")
		w.write("work/test_stray.py", "exit 1\n") // in the repo, but no glob lists it
		w.git("add", "-A")
		w.git("commit", "-q", "-m", "twins")
		w.write("gh/pr-view-"+w.git("branch", "--show-current"), strings.Replace(pull(9, ""), "{", `{"headRefOid":"`+w.git("rev-parse", "HEAD")+`",`, 1))
		for files, want := range map[string]string{
			"`test_fail.py::test_name`":                 "a ticked clause's test file fails: tests/test_fail.py\n",
			"`tests/test_fail.py::test_name`":           "a ticked clause's test file fails: tests/test_fail.py\n",
			"`test_green.py::test_name[a b]`":           "red before green: tests/test_green.py, a ticked clause's test file, also passes on origin/main",
			"`test_space.py`":                           "red before green: more tests/test_space.py, a ticked clause's test file, also passes on origin/main",
			"`test_gone.py::test_name` `test_stray.py`": "a ticked clause names a test file this repo does not have: test_gone.py\n",
		} {
			got, err := ship(w, files)
			if err == nil || !strings.Contains(got+"\n", "not shipped: "+want) || strings.Contains(w.calls(), "pr create") {
				t.Errorf("a clause naming %s: want a refusal saying %q: %v\n%s", files, want, err, got)
			}
		}
		got, err := ship(w, "`test_load.py::test_name` `test_twin.py` `make`")
		if err != nil || !strings.Contains(got, "clause tests pass: other/test_twin.py, tests/test_load.py, tests/test_twin.py\n") || !strings.Contains(w.calls(), "pr create") {
			t.Fatalf("a bare name did not run each listed file it matches: %v\n%s", err, got)
		}
	})
	t.Run("not installed", func(t *testing.T) {
		w := setup(t, "sdlc-no-such-runner -q")
		got, err := ship(w, "`tests/test_load.py`")
		if err != nil || !strings.Contains(got, "clause tests did not run, so this push goes unchecked: sdlc-no-such-runner: command not found") || !strings.Contains(w.calls(), "pr create") {
			t.Fatalf("a stated command not installed stopped the ship, or went unsaid: %v\n%s", err, got)
		}
	})
}

// lintbrushClaude is a claude with lintbrush installed under the world,
// whose specialist reads log their name and argv to specialists and answer
// specialist-answer, or fail once while fail-<name> is there; every other
// read answers answer.
const lintbrushClaude = `case "$*" in plugin*--json) printf '[{"id":"lintbrush@cc-plugins","version":"1","enabled":true,"installPath":"%s/lintbrush","scope":"user"}]' "$WORLD"; exit;; plugin*) exit;; esac
in=$(cat)
case "$in" in
*"You are the lintbrush specialist "*)
	name=${in#*You are the lintbrush specialist }
	name=${name%%.*}
	printf '%s %s\n' "$name" "$*" >> "$WORLD/specialists"
	[ -e "$WORLD/fail-$name" ] && { rm "$WORLD/fail-$name"; exit 1; }
	cat "$WORLD/specialist-answer"
	exit;;
esac
cat "$WORLD/answer"`

// specialistWorld is gateWorld, its branch rated medium, plus a Python file
// on the branch and a lintbrush with two specialists, one whose paths the
// branch changes and one whose paths it does not, and a file with no paths.
func specialistWorld(t *testing.T) (*world, string) {
	t.Helper()
	w, bead := gateWorld(t, "")
	w.script("claude", lintbrushClaude)
	w.write("lintbrush/linters/python.md", "---\nname: python\nmodel: sonnet\npaths: [\"**/*.py\"]\n---\n\nYou review Python code.\n")
	w.write("lintbrush/linters/dbt.md", "---\nname: dbt\npaths:\n  - \"**/models/**/*.sql\"\n---\n\nYou review a dbt project.\n")
	w.write("lintbrush/linters/craft.md", "---\nname: craft\n---\n\nYou review Go code.\n")
	specialistCosts(w, 0.31)
	w.write("work/load.py", "def load():\n    pass\n")
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "load")
	view := strings.Replace(pull(9, ""), `"additions":10`, `"additions":102`, 1)
	w.write("gh/pr-view-"+bead+"-gate", strings.Replace(view, "{", `{"headRefOid":"`+w.git("rev-parse", "HEAD")+`",`, 1))
	return w, bead
}

// specialistCosts has each specialist read of w find one P2 and cost
// dollars, whatever its cap.
func specialistCosts(w *world, dollars float64) {
	e := marshalOrPanic(map[string]any{"type": "result", "duration_ms": 1000, "total_cost_usd": dollars, "result": `{"path":"load.py","line":2,"severity":"P2","title":"load returns the read error","body":"the except swallows it"}`})
	w.write("specialist-answer", string(e)+"\n")
}

// Before the push of a medium branch, ship runs each lintbrush specialist
// whose paths the branch changes, on its share of $1, on its file's model;
// its P2 refuses the push until fixed or declined, its line in the Pre-push
// review section is its own, and --outcomes counts it as its own reviewer
// (sdlc-ldgq.1).
func TestScenarioShipRunsSpecialists(t *testing.T) {
	realGit, err := exec.LookPath("git")
	must(t, err)
	w, bead := specialistWorld(t)
	args := []string{"ship", "--closes", bead, "--title", "feat: ship gates the push"}
	got, err := w.sdlc(proofBody, args...)
	if err == nil || !strings.Contains(got, "load returns the read error") {
		t.Fatalf("the specialist's P2 did not stop the push: %v\n%s", err, got)
	}
	if n := len(regexp.MustCompile(`(?m)^review: \$0\.31 \S+, lintbrush:python: 1 findings$`).FindAllString(got, -1)); n != 1 {
		t.Errorf("want one closing line, with its cost, for the specialist's read, got %d:\n%s", n, got)
	}
	ran, _ := os.ReadFile(w.dir + "/specialists")
	if lines := strings.Split(strings.TrimSpace(string(ran)), "\n"); len(lines) != 1 || !strings.HasPrefix(lines[0], "python ") ||
		!strings.Contains(lines[0], "--model sonnet") || !strings.Contains(lines[0], "--max-budget-usd 1.00") {
		t.Fatalf("want python alone run, on sonnet under $1.00:\n%s", ran)
	}
	if got, err := w.sdlc(proofBody, append(args, "--despite", "load returns the read error: it stands")...); err != nil {
		t.Fatalf("the declined finding stopped the push: %v\n%s", err, got)
	}
	if again, _ := os.ReadFile(w.dir + "/specialists"); !bytes.Equal(again, ran) {
		t.Errorf("the specialist read again with nothing new to read:\n%s", again)
	}
	body, err := os.ReadFile(w.dir + "/gh/body")
	must(t, err)
	const line = "\nlintbrush:python, $0.31: 1 findings, 0 fixed, 1 declined, via cli\nrated medium"
	if !strings.Contains(string(body), line) || strings.Contains(string(body), "lintbrush:dbt") {
		t.Errorf("the body lacks %q, or names dbt:\n%s", line, body)
	}
	var list []map[string]any
	for n := 16; n >= 7; n-- {
		list = append(list, map[string]any{"number": n, "title": "feat: it", "mergedAt": time.Now().Add(-time.Hour).Format(time.RFC3339), "body": string(body)})
	}
	w.write("gh/pr-list-merged", string(marshalOrPanic(list)))
	w.script("git", "exec "+realGit+` "$@"`)
	out, err := w.sdlc("", "--outcomes")
	if err != nil || !strings.Contains(out, "\nlintbrush:python via cli, on 10 PRs (#7 to #16): 10 findings, 0 addressed (0%), 10 declined") {
		t.Errorf("--outcomes does not count lintbrush:python as its own reviewer: %v\n%s", err, out)
	}
}

// Each reader of a branch leaves out the files git marks linguist-generated:
// the pre-push review and the second read are told which and given the git
// diff command that excludes them, a specialist is given the rest of the diff,
// and a marked file starts no specialist. With every file marked, all is read
// (sdlc-bjqt, R26).
func TestScenarioReviewersSkipGenerated(t *testing.T) {
	reviewed := func(t *testing.T) (w *world, ship func() (string, error), read func(string) string) {
		t.Helper()
		w, bead := specialistWorld(t)
		w.script("claude", strings.Replace(strings.Replace(lintbrushClaude, "\tname=${name%%.*}\n", "\tname=${name%%.*}\n\tprintf '%s' \"$in\" > \"$WORLD/prompt-$name\"\n", 1),
			"cat \"$WORLD/answer\"", "case \"$in\" in *'The base is origin/main.'*) printf '%s' \"$in\" > \"$WORLD/prompt\";; esac\ncat \"$WORLD/answer\"", 1))
		w.write("lintbrush/linters/made.md", "---\nname: made\npaths: [\"made/**\"]\n---\n\nYou review it.\n")
		w.write(fakeConsult+".gemini", "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$WORLD/second\"\necho '{\"findings\":0}'\n")
		must(t, os.Chmod(w.dir+"/"+fakeConsult+".gemini", 0o755))
		ship = func() (string, error) {
			return w.sdlc(proofBody, "ship", "--closes", bead, "--title", "feat: ship gates the push")
		}
		read = func(name string) string { b, _ := os.ReadFile(w.dir + "/" + name); return string(b) }
		return w, ship, read
	}
	commit := func(w *world, files ...string) {
		for i := 0; i < len(files); i += 2 {
			w.write("work/"+files[i], files[i+1])
		}
		w.git("add", "-A")
		w.git("commit", "-q", "-m", "files")
	}
	const specs = " -- ':(top,exclude,literal)made/it'\\''s a.md' ':(top,exclude,literal)made/set.md'"
	const left = "left out of this review:\n- made/it's a.md\n- made/set.md\n"
	t.Run("some marked", func(t *testing.T) {
		w, ship, read := reviewed(t)
		commit(w, ".gitattributes", "made/* linguist-generated=true\nmade/set.md linguist-generated\n.gitattributes linguist-generated\noff.py -linguist-generated\nno.py linguist-generated=false\n",
			"made/it's a.md", "MADE-TRUE\n", "made/set.md", "MADE-SET\n", "off.py", "HAND-OFF\n", "no.py", "HAND-FALSE\n")
		_, _ = ship() // the specialist's P2 stops it
		const cmd = "git diff origin/main...HEAD" + specs
		for _, name := range []string{"prompt", "second"} {
			if p := read(name); !strings.Contains(p, left) || !strings.Contains(p, "\n"+cmd+"\n") {
				t.Errorf("%s does not name the marked files as left out, or lacks %q:\n%s", name, cmd, p)
			}
		}
		for _, name := range []string{"consulted-claude", "second"} {
			if _, after, ok := strings.Cut(read(name), "--pointers"); !ok || !strings.HasPrefix(strings.TrimSpace(after), "Start from the change:\n  "+cmd+"\n  git log ") {
				t.Errorf("%s: dispatch's --pointers does not name the diff less the marked files:\n%s", name, read(name))
			}
		}
		if p := read("second"); strings.Contains(p, "git diff origin/main...HEAD\n") {
			t.Errorf("the second read is pointed at the unfiltered diff:\n%s", p)
		}
		given := w.must(w.work, "sh", "-c", cmd)
		for name, diff := range map[string]string{"the command given": given, "the specialist's prompt": read("prompt-python")} {
			if strings.Contains(diff, "MADE-") || !strings.Contains(diff, "+def load()") || !strings.Contains(diff, "+HAND-OFF") || !strings.Contains(diff, "+HAND-FALSE") || !strings.Contains(diff, "b/.gitattributes") {
				t.Errorf("%s holds a marked file's lines, or lacks another's:\n%s", name, diff)
			}
		}
		if ran := read("specialists"); !strings.HasPrefix(ran, "python ") || strings.Count(ran, "\n") != 1 {
			t.Errorf("want python alone run, as made's paths match only marked files:\n%s", ran)
		}
		first := w.git("rev-parse", "HEAD")
		commit(w, "made/set.md", "MADE-AGAIN\n", "load.py", "def load():\n    return 1\n")
		_, _ = ship()
		if p := read("prompt"); !strings.Contains(p, "\ngit diff "+first+"..HEAD -- ':(top,exclude,literal)made/set.md'\n") {
			t.Errorf("a later read is not given its own diff less the marked file:\n%s", p)
		}
	})
	t.Run("all marked", func(t *testing.T) {
		w, ship, read := reviewed(t)
		w.write("made.attrs", "* linguist-generated\n")
		w.git("config", "core.attributesFile", w.dir+"/made.attrs")
		commit(w, "made/set.md", "MADE-SET\n")
		_, _ = ship()
		for _, name := range []string{"prompt", "second", "consulted-claude"} {
			if p := read(name); p == "" || strings.Contains(p, "left out of this review") || strings.Contains(p, "--pointers") {
				t.Errorf("%s: no read, or one not of the whole diff:\n%s", name, p)
			}
		}
		if p := read("prompt-made"); !strings.Contains(p, "+MADE-SET") || !strings.Contains(p, "+def load()") {
			t.Errorf("the specialist was not given the whole diff:\n%s", p)
		}
	})
}

// A P3 counts as fixed on its reader's line once a commit after the read
// changes its file within 3 lines, whether the next ship reads again or the
// cap of two reads has passed; one no commit came near does not, and neither
// refuses the push (sdlc-ldgq.6).
func TestScenarioShipCountsAFixedP3(t *testing.T) {
	w, bead := specialistWorld(t)
	p3 := func(path string, line int, title string) string {
		return fmt.Sprintf(`{"path":%q,"line":%d,"severity":"P3","title":%q,"body":"b"}`, path, line, title)
	}
	both := func(path string) string { return p3(path, 10, "fixed") + "\n" + p3(path, 40, "left") }
	files := []string{"claude.go", "second.go", "load.py"} // one a reader
	edit := func(line int) {
		for _, f := range files {
			src, err := os.ReadFile(w.work + "/" + f)
			must(t, err)
			lines := strings.Split(string(src), "\n")
			lines[line-1] += " // changed"
			w.write("work/"+f, strings.Join(lines, "\n"))
		}
		w.git("commit", "-q", "-a", "-m", "fix", "--date", time.Now().Add(time.Minute).Format(time.RFC3339)) // git keeps whole seconds, and the read ended in this one
	}
	for _, f := range files {
		w.write("work/"+f, strings.Repeat("//\n", 60))
	}
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "files")
	readAnswers(w, 0.12, both("claude.go"))
	w.write("specialist-answer", string(marshalOrPanic(map[string]any{"type": "result", "duration_ms": 1000, "total_cost_usd": 0.31, "result": both("load.py")}))+"\n")
	const consult = "claude/plugins/marketplaces/cc-plugins/plugins/dispatch/scripts/consult.sh.gemini"
	w.write(consult, "#!/bin/sh\nprintf '%s\\n' '"+both("second.go")+"'\n")
	must(t, os.Chmod(w.dir+"/"+consult, 0o755))
	for _, tt := range []struct {
		name   string
		edit   int  // the line changed before this ship, if any
		rename bool // whether a commit before this ship only renames Claude's file
		drop   bool // whether the last two commits left the branch before this ship
		spent  string
		claude int // the P3s Claude's reads found; the others' found 2
		fixed  int
	}{
		{name: "first read", spent: "0.12", claude: 2},
		{name: "second read, after a change 3 lines off one", edit: 13, spent: "0.24", claude: 5, fixed: 1},
		{name: "past the cap, after a change 4 lines off the other", edit: 44, spent: "0.24", claude: 5, fixed: 1},
		{name: "past the cap, after a change 3 lines off the other", edit: 43, spent: "0.24", claude: 5, fixed: 2},
		{name: "past the cap, after a rename of the file with one left", rename: true, spent: "0.24", claude: 5, fixed: 2},
		{name: "past the cap, after the rename and the last fix left the branch", drop: true, spent: "0.24", claude: 5, fixed: 1},
	} {
		if tt.edit > 0 {
			edit(tt.edit)
			readAnswers(w, 0.12, p3("claude.go", 18, "new")+"\n"+p3("claude.go", 48, "new too")+"\n"+p3("claude.go", 58, "fixed")) // one near each of the first read's, and one with a title of theirs: none is theirs
		}
		if tt.drop {
			w.git("reset", "-q", "--hard", "HEAD~2")
		}
		if tt.rename {
			w.git("mv", "claude.go", "renamed.go")
			w.git("commit", "-q", "-m", "rename", "--date", time.Now().Add(time.Minute).Format(time.RFC3339))
		}
		if got, err := w.sdlc(proofBody, "ship", "--closes", bead, "--title", "feat: ship gates the push"); err != nil {
			t.Fatalf("%s: a P3 stopped the push: %v\n%s", tt.name, err, got)
		}
		body, err := os.ReadFile(w.dir + "/gh/body")
		must(t, err)
		line := func(found int) string {
			return fmt.Sprintf("%d findings, %d fixed, 0 declined, via cli\n", found, tt.fixed)
		}
		want := "## Pre-push review\n\nopus, $" + tt.spent + ": " + line(tt.claude) + "second-reader, $0.50: " + line(2) + "lintbrush:python, $0.31: " + line(2) + "rated medium"
		if !strings.Contains(string(body), want) || strings.Count(string(body), " left\n") != 3 {
			t.Errorf("%s: want each P3 left listed once a reader, and:\n%s\ngot:\n%s", tt.name, want, body)
		}
	}
}

// When more than four specialists match, the four first by name run, and
// the line for the one not run stays in the section on each later ship.
func TestScenarioShipKeepsSpecialistNotRun(t *testing.T) {
	w, bead := specialistWorld(t)
	specialistCosts(w, 0.2)
	for _, n := range []string{"a1", "a2", "a3", "a4"} {
		w.write("lintbrush/linters/"+n+".md", "---\nname: "+n+"\npaths: [\"**/*.py\"]\n---\n\nYou review it.\n")
	}
	args := []string{"ship", "--closes", bead, "--title", "feat: ship gates the push", "--despite", "load returns the read error: it stands"}
	const line = "\nlintbrush:python not run: 4 specialist reviews already share the $1 a PR allows\n"
	for read := range 2 {
		if got, err := w.sdlc(proofBody, args...); err != nil {
			t.Fatalf("ship %d: %v\n%s", read, err, got)
		}
		if body, _ := os.ReadFile(w.dir + "/gh/body"); !strings.Contains(string(body), line) {
			t.Errorf("ship %d: the body lacks %q:\n%s", read, line, body)
		}
	}
	// each takes an even share of what is left: $0.25, then $0.80 / 3
	if ran, _ := os.ReadFile(w.dir + "/specialists"); strings.Count(string(ran), "\n") != 4 || !strings.Contains(string(ran), "--max-budget-usd 0.25\n") || !strings.Contains(string(ran), "--max-budget-usd 0.27\n") {
		t.Errorf("want four runs, the first on $0.25 and the next on $0.27:\n%s", ran)
	}
}

// The specialist reads on one PR cost at most $1 over all its ships, though
// claude lets a read pass its cap: one that would cost more than is left does
// not start, and the section names it (sdlc-ldgq.7).
func TestScenarioShipKeepsSpecialistsUnderADollar(t *testing.T) {
	for _, tt := range []struct {
		cost   float64
		ran    [2]string // the specialists run by the end of each ship
		notRun [2]string // the section's lines for the others
	}{
		{cost: 0.45, ran: [2]string{"a1 python", "a1 python"}, notRun: [2]string{
			"lintbrush:z1 not run: $0.10 is left of the $1 a PR allows its specialist reviews, and one may cost $0.45\n",
			"lintbrush:a1 not run: $0.10 is left of the $1 a PR allows its specialist reviews, and one may cost $0.45\n" +
				"lintbrush:python not run: $0.10 is left of the $1 a PR allows its specialist reviews, and one may cost $0.45\n" +
				"lintbrush:z1 not run: $0.10 is left of the $1 a PR allows its specialist reviews, and one may cost $0.45\n",
		}},
		{cost: 0.2, ran: [2]string{"a1 python z1", "a1 python z1 a1 python"}, notRun: [2]string{
			"", "lintbrush:z1 not run: $0.00 is left of the $1 a PR allows its specialist reviews, and one may cost $0.20\n",
		}},
	} {
		t.Run(fmt.Sprintf("$%.2f a read", tt.cost), func(t *testing.T) {
			w, bead := specialistWorld(t)
			specialistCosts(w, tt.cost)
			for _, n := range []string{"a1", "z1"} {
				w.write("lintbrush/linters/"+n+".md", "---\nname: "+n+"\npaths: [\"**/*.py\"]\n---\n\nYou review it.\n")
			}
			for ship := range 2 {
				if ship == 1 { // a rewritten commit gets a whole read, every specialist's too
					w.git("commit", "-q", "--amend", "-m", "load, rewritten")
				}
				if got, err := w.sdlc(proofBody, "ship", "--closes", bead, "--title", "feat: ship gates the push", "--despite", "load returns the read error: it stands"); err != nil {
					t.Fatalf("ship %d: %v\n%s", ship+1, err, got)
				}
				log, _ := os.ReadFile(w.dir + "/specialists")
				var ran []string
				for line := range strings.Lines(string(log)) {
					name, _, _ := strings.Cut(line, " ")
					ran = append(ran, name)
				}
				if got := strings.Join(ran, " "); got != tt.ran[ship] {
					t.Errorf("ship %d: ran %q, want %q", ship+1, got, tt.ran[ship])
				}
				body, err := os.ReadFile(w.dir + "/gh/body")
				must(t, err)
				var notRun strings.Builder
				var total float64
				for line := range strings.Lines(string(body)) {
					if strings.HasPrefix(line, "lintbrush:") && strings.Contains(line, " not run: ") {
						notRun.WriteString(line)
					}
					if _, after, ok := strings.Cut(line, ", $"); ok && strings.HasPrefix(line, "lintbrush:") {
						dollars, _, _ := strings.Cut(after, ":")
						d, err := strconv.ParseFloat(dollars, 64)
						must(t, err)
						total += d
					}
				}
				if notRun.String() != tt.notRun[ship] {
					t.Errorf("ship %d: the section names as not run:\n%s\nwant:\n%s", ship+1, notRun.String(), tt.notRun[ship])
				}
				if want := tt.cost * float64(len(ran)); total > 1.001 || total < want-0.001 {
					t.Errorf("ship %d: the section's specialist reads cost $%.2f, want the $%.2f they spent, at most $1", ship+1, total, want)
				}
			}
		})
	}
}

// A specialist whose read failed reads again on the next ship, on what is
// left of the $1; one that finished does not, nor one the cap of four left
// out, whose line stays (sdlc-ldgq.1).
func TestScenarioShipRetriesAFailedSpecialist(t *testing.T) {
	w, bead := specialistWorld(t)
	specialistCosts(w, 0.2)
	for _, n := range []string{"py2", "z1", "z2", "z3"} { // z3 is the fifth by name, which the cap of four leaves out
		w.write("lintbrush/linters/"+n+".md", "---\nname: "+n+"\npaths: [\"**/*.py\"]\n---\n\nYou review it.\n")
	}
	w.write("fail-py2", "")
	args := []string{"ship", "--closes", bead, "--title", "feat: ship gates the push", "--despite", "load returns the read error: it stands"}
	if got, err := w.sdlc(proofBody, args...); err != nil {
		t.Fatalf("a failed specialist stopped the push: %v\n%s", err, got)
	}
	if body, _ := os.ReadFile(w.dir + "/gh/body"); !strings.Contains(string(body), "\nlintbrush:py2 did not run, so it refused nothing: ") {
		t.Fatalf("the body does not say py2 did not run:\n%s", body)
	}
	if got, err := w.sdlc(proofBody, args...); err != nil {
		t.Fatalf("the second ship: %v\n%s", err, got)
	}
	ran, _ := os.ReadFile(w.dir + "/specialists")
	lines := strings.Split(strings.TrimSpace(string(ran)), "\n")
	if len(lines) != 5 || !strings.HasPrefix(lines[4], "py2 ") || !strings.Contains(lines[4], "--max-budget-usd 0.40") || strings.Contains(string(ran), "z3 ") {
		t.Errorf("want py2 alone again, on the $0.40 left, and z3 never:\n%s", ran)
	}
	if body, _ := os.ReadFile(w.dir + "/gh/body"); strings.Contains(string(body), "did not run") || !strings.Contains(string(body), "\nlintbrush:py2, $0.20: ") ||
		!strings.Contains(string(body), "\nlintbrush:z3 not run: 4 specialist reviews already share the $1 a PR allows\n") {
		t.Errorf("the body does not show py2's read:\n%s", body)
	}
}

// A branch rated low runs no specialist, and with no lintbrush installed a
// medium branch pushes, its section saying why none ran (sdlc-ldgq.1).
func TestScenarioShipRunsNoSpecialist(t *testing.T) {
	t.Run("rated low", func(t *testing.T) {
		w, bead := specialistWorld(t)
		w.git("switch", "-q", "main")
		w.git("switch", "-q", "-c", "low")
		w.write("work/cmd/y.go", "package main\n"+strings.Repeat("var _ = 0\n", 40))
		w.write("work/load.py", "def load():\n    pass\n")
		w.git("add", "-A")
		w.git("commit", "-q", "-m", "low")
		view := strings.Replace(pull(9, ""), `"additions":10`, `"additions":42`, 1)
		w.write("gh/pr-view-low", strings.Replace(view, "{", `{"headRefOid":"`+w.git("rev-parse", "HEAD")+`",`, 1))
		if got, err := w.sdlc(proofBody, "ship", "--closes", bead, "--title", "feat: ship gates the push"); err != nil || !strings.Contains(w.calls(), "description=low:") {
			t.Fatalf("the low branch did not push as low: %v\n%s", err, got)
		}
		if ran, err := os.ReadFile(w.dir + "/specialists"); err == nil {
			t.Errorf("a low branch ran a specialist:\n%s", ran)
		}
	})
	t.Run("no lintbrush", func(t *testing.T) {
		w, bead := gateWorld(t, "")
		if got, err := w.sdlc(proofBody, "ship", "--closes", bead, "--title", "feat: ship gates the push"); err != nil {
			t.Fatalf("no lintbrush stopped the push: %v\n%s", err, got)
		}
		if body, _ := os.ReadFile(w.dir + "/gh/body"); !strings.Contains(string(body), "\nspecialist reviews not run on this machine: lintbrush is not installed (claude plugin list)\n") {
			t.Errorf("the body does not say lintbrush is missing:\n%s", body)
		}
	})
}
