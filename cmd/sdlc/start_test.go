package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBranchName(t *testing.T) {
	for title, want := range map[string]string{
		"sdlc start claims a bead and branches from main": "e.1-sdlc-start-claims-a",
		"Fix: the banner's PR #12 line":                   "e.1-fix-the-banner-s",
		"Go":                                              "e.1-go",
	} {
		if got := branchName(bead{ID: "e.1", Title: title}); got != want {
			t.Errorf("branchName(%q) = %q, want %q", title, got, want)
		}
	}
}

// sdlc start prints the bead, claims it and makes its branch from
// origin/main, not a stale local main, in a worktree of its own; the main
// checkout stays on main (R27, sdlc-i5kk.3).
func TestScenarioStart(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	w.write("work/new.go", "package main\n")
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "two")
	w.git("push", "-q", "origin", "main")
	w.git("reset", "-q", "--hard", "HEAD~1") // main is behind origin
	out, err := w.sdlc("", "start", bead)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	dir := w.work + "/.claude/worktrees/" + bead + "-build-it"
	if !strings.Contains(out, "Build it") || !strings.Contains(out, "on branch "+bead+"-build-it, from origin/main, in "+dir) ||
		!strings.Contains(out, "EnterWorktree path="+dir) {
		t.Errorf("start prints the bead, its branch and its worktree: got\n%s", out)
	}
	if got := w.git("branch", "--show-current"); got != "main" {
		t.Errorf("the main checkout is on %q, want main", got)
	}
	if got := w.must(dir, "git", "branch", "--show-current"); got != bead+"-build-it" {
		t.Errorf("the worktree is on %q, want the bead's branch", got)
	}
	if head, origin := w.must(dir, "git", "rev-parse", "HEAD"), w.git("rev-parse", "origin/main"); head != origin {
		t.Errorf("branch is at %s, not origin/main %s", head, origin)
	}
	if got := w.bd("show", bead, "--json"); !strings.Contains(got, `"status": "in_progress"`) || !strings.Contains(got, `"assignee"`) {
		t.Errorf("bead is not claimed: %s", got)
	}
}

// sdlc start refuses, naming the cause, and leaves the branch and the claim
// as they were (R27).
func TestScenarioStartRefuses(t *testing.T) {
	for _, c := range []struct {
		name, want string
		set        func(w *world, bead string)
	}{
		{"uncommitted", "uncommitted changes", func(w *world, _ string) { w.write("work/main.go", "package main\n// edited\n") }},
		{"closed", "is closed", func(w *world, bead string) { w.bd("close", bead) }},
		{"claimed", "already claimed", func(w *world, bead string) { w.bd("update", bead, "--claim", "--actor", "someone") }},
		{"not a worktree", "is not a worktree", func(w *world, bead string) { w.write("work/.claude/worktrees/"+bead+"-build-it/x", "") }},
		{"worktree edited", "has uncommitted changes", func(w *world, bead string) {
			dir := w.work + "/.claude/worktrees/" + bead + "-build-it"
			w.git("worktree", "add", "-q", "--detach", dir, "main")
			w.write("work/.claude/worktrees/"+bead+"-build-it/main.go", "package main\n// edited\n")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			_, bead := w.epic()
			c.set(w, bead)
			claim := func() string {
				return w.must(w.work, "sh", "-c", "bd show "+bead+" --json | jq -c '.[0] | [.status, .assignee]'")
			}
			before, trees := claim(), w.git("worktree", "list")
			out, err := w.sdlc("", "start", bead)
			if err == nil || !strings.Contains(out, c.want) {
				t.Errorf("want a refusal naming %q: got %v\n%s", c.want, err, out)
			}
			if got := w.git("branch", "--list", bead+"-*"); w.git("branch", "--show-current") != "main" || got != "" {
				t.Errorf("want main and no new branch: on %q, made %q", w.git("branch", "--show-current"), got)
			}
			if got := w.git("worktree", "list"); got != trees {
				t.Errorf("want no new worktree: got\n%s", got)
			}
			if after := claim(); after != before {
				t.Errorf("the bead changed:\nbefore %s\nafter %s", before, after)
			}
		})
	}
}

// A bead whose branch an earlier start made is taken up on that branch,
// with its commits, so a sweep can build it again (R27).
func TestScenarioStartResumes(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	w.git("switch", "-q", "-c", bead+"-build-it")
	w.write("work/half.go", "package main\n")
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "half")
	half := w.git("rev-parse", "HEAD")
	w.git("switch", "-q", "main")
	w.git("remote", "set-url", "origin", w.dir+"/gone.git") // taking up a branch needs no fetch
	out, err := w.sdlc("", "start", bead)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "on branch "+bead+"-build-it, which it already had") {
		t.Errorf("start says it took up the branch: got\n%s", out)
	}
	if got := w.must(w.work+"/.claude/worktrees/"+bead+"-build-it", "git", "rev-parse", "HEAD"); got != half {
		t.Errorf("HEAD is %s, want the branch's commit %s", got, half)
	}
}

// A bead whose branch is checked out in a worktree elsewhere, as an
// earlier start or dk left it, is taken up there (sdlc-i5kk.3).
func TestScenarioStartTakesUpCheckedOutBranch(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	dir := w.dir + "/elsewhere"
	w.git("worktree", "add", "-q", "-b", bead+"-build-it", dir, "main")
	out, err := w.sdlc("", "start", bead)
	if err != nil || !strings.Contains(out, "EnterWorktree path="+dir) {
		t.Fatalf("start did not take up the branch in %s: %v\n%s", dir, err, out)
	}
	if got := w.git("branch", "--show-current"); got != "main" {
		t.Errorf("the main checkout is on %q, want main", got)
	}
}

// A branch the main checkout is on, as the start before worktrees left
// it, is not taken up there: start says to switch it to main (sdlc-i5kk.3).
func TestScenarioStartRefusesMainOnBranch(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	w.git("switch", "-q", "-c", bead+"-build-it")
	if out, err := w.sdlc("", "start", bead); err == nil || !strings.Contains(out, "the main checkout is on "+bead+"-build-it") {
		t.Errorf("want a refusal naming the main checkout: %v\n%s", err, out)
	}
}

// A builder runs sdlc start in the worktree its sweep made, detached at
// main where the bead's branch goes; start makes the branch there and
// makes no other (sdlc-i5kk.3).
func TestScenarioStartInSweptWorktree(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	dir := w.work + "/.claude/worktrees/" + bead + "-build-it"
	w.git("worktree", "add", "-q", "--detach", dir, "main")
	out, err := w.run(dir, "", sdlcBin, "start", bead)
	if err != nil || !strings.Contains(out, "EnterWorktree path="+dir) {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := w.must(dir, "git", "branch", "--show-current"); got != bead+"-build-it" {
		t.Errorf("the worktree is on %q, want the bead's branch", got)
	}
	if got := w.git("worktree", "list"); strings.Count(got, "\n") != 1 {
		t.Errorf("want only the sweep's worktree: got\n%s", got)
	}
}

// A person's start in a worktree a sweep left, or at a path a sweep once
// listed, takes it off the swept list, so a later sweep's fix does not
// run a builder in it.
func TestScenarioStartTakesUpSweptWorktree(t *testing.T) {
	for name, left := range map[string]bool{"left": true, "removed": false} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			state := w.dir + "/state"
			w.env = append(w.env, "XDG_STATE_HOME="+state, "SDLC_HEADLESS=") // a person's session, even under a sweep
			_, bead := w.epic()
			dir := w.work + "/.claude/worktrees/" + bead + "-build-it"
			if left {
				w.git("worktree", "add", "-q", "--detach", dir, "main")
			}
			startUnlists(t, w, bead, dir, state+"/sdlc/sweep/worktrees")
		})
	}
}

func startUnlists(t *testing.T, w *world, bead, dir, list string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(list), 0o755); err != nil {
		t.Fatal(err)
	}
	resolved, _ := filepath.EvalSymlinks(w.work)
	listed := resolved + strings.TrimPrefix(dir, w.work)
	if err := os.WriteFile(list, []byte(dir+"\n"+listed+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	at := dir
	if _, err := os.Stat(dir); err != nil {
		at = w.work
	}
	if out, err := w.run(at, "", sdlcBin, "start", bead); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	b, _ := os.ReadFile(list)
	for l := range strings.SplitSeq(string(b), "\n") {
		if l == dir || l == listed {
			t.Errorf("the worktree is still listed as a sweep's: %q", b)
		}
	}
}

// A bead labelled needs-dk-words starts like any other: no build waits on dk
// for wording.
func TestScenarioStartIgnoresWordsLabel(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	w.bd("update", bead, "--add-label", "needs-dk-words")
	if out, err := w.sdlc("", "start", bead); err != nil {
		t.Errorf("a bead with the old words label did not start: %v\n%s", err, out)
	}
}

// A bead reopened after its PR merged starts on the next round's branch,
// so ship does not refuse it as merged and its pre-push review reads, not
// the earlier round's capped state (sdlc-v2y3.2).
func TestScenarioStartReopened(t *testing.T) {
	w, bead := gateWorld(t, `{"findings":0}`)
	w.git("switch", "-q", "main")
	old := bead + "-build-it"
	w.write("gh/head-"+old, `[{"number":5,"state":"MERGED"}]`)
	w.write("state/sdlc/review/"+old+".answered", `{"Rounds":2,"Section":"the earlier round's"}`)
	out, err := w.sdlc("", "start", bead)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	name := old + "-2"
	dir := w.work + "/.claude/worktrees/" + name
	if !strings.Contains(out, "on branch "+name+", from origin/main, in "+dir) {
		t.Fatalf("start does not make the next round's branch: got\n%s", out)
	}
	w.write("work/.claude/worktrees/"+name+"/cmd/x.go", "package main\n// again\n")
	w.must(dir, "git", "add", "-A")
	w.must(dir, "git", "commit", "-q", "-m", "again")
	w.write("gh/pr-view-"+name, strings.Replace(pull(9, ""), "{", `{"headRefOid":"`+w.must(dir, "git", "rev-parse", "HEAD")+`",`, 1))
	got, err := w.run(dir, shape, sdlcBin, "ship", "--closes", bead, "--title", "fix: it again")
	if err != nil || strings.Contains(got, "already merged") || strings.Contains(got, "rounds ran") || !strings.Contains(got, "pull/9\nreview: $0.12") {
		t.Errorf("ship on the new round's branch: %v\n%s", err, got)
	}
}

// A branch with an open PR beside its merged one is taken up, not left for
// a new round: ship still ships it (sdlc-v2y3.2).
func TestScenarioStartKeepsOpenPR(t *testing.T) {
	w, bead := gateWorld(t, `{"findings":0}`)
	w.git("switch", "-q", "main")
	old := bead + "-build-it"
	w.write("gh/head-"+old, `[{"number":5,"state":"MERGED"},{"number":8,"state":"OPEN"}]`)
	out, err := w.sdlc("", "start", bead)
	if err != nil || !strings.Contains(out, "on branch "+old+", from") {
		t.Errorf("start left a branch with an open PR: %v\n%s", err, out)
	}
}

// sdlc start in a session on a bead a sweep's builder ran on records a
// rescue of it; on a bead no builder ran on it records none (sdlc-4o2t.4).
func TestScenarioStartRecordsRescue(t *testing.T) {
	w := newWorld(t)
	_, built := w.epic()
	fresh := w.bd("create", "Fresh", "--silent")
	w.write("state/sdlc/sweep/runs.jsonl", `{"bead":"`+built+`","outcome":"limit","cost":1,"time":"2026-12-01T00:00:00Z"}`+"\n")
	if out, err := w.sdlc("", "start", fresh); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if runs, _ := os.ReadFile(w.dir + "/state/sdlc/sweep/runs.jsonl"); strings.Contains(string(runs), "rescued") {
		t.Errorf("a start of a bead no builder ran on recorded a rescue:\n%s", runs)
	}
	if out, err := w.sdlc("", "start", built); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if runs, _ := os.ReadFile(w.dir + "/state/sdlc/sweep/runs.jsonl"); !strings.Contains(string(runs), `"bead":"`+built+`","outcome":"rescued"`) {
		t.Errorf("a start of a bead a builder ran on recorded no rescue:\n%s", runs)
	}
}
