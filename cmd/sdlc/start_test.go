package main

import (
	"os"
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
// origin/main, not a stale local main (R27).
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
	if !strings.Contains(out, "Build it") || !strings.Contains(out, "on branch "+bead+"-build-it, from origin/main") {
		t.Errorf("start prints the bead and its branch: got\n%s", out)
	}
	if got := w.git("branch", "--show-current"); got != bead+"-build-it" {
		t.Errorf("branch: got %q", got)
	}
	if head, origin := w.git("rev-parse", "HEAD"), w.git("rev-parse", "origin/main"); head != origin {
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
		{"switch refused", "would be overwritten", untrackedClash},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			_, bead := w.epic()
			c.set(w, bead)
			claim := func() string {
				return w.must(w.work, "sh", "-c", "bd show "+bead+" --json | jq -c '.[0] | [.status, .assignee]'")
			}
			before := claim()
			out, err := w.sdlc("", "start", bead)
			if err == nil || !strings.Contains(out, c.want) {
				t.Errorf("want a refusal naming %q: got %v\n%s", c.want, err, out)
			}
			if got := w.git("branch", "--list", bead+"-*"); w.git("branch", "--show-current") != "main" || got != "" {
				t.Errorf("want main and no new branch: on %q, made %q", w.git("branch", "--show-current"), got)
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
	if got := w.git("rev-parse", "HEAD"); got != half {
		t.Errorf("HEAD is %s, want the branch's commit %s", got, half)
	}
}

// untrackedClash gives origin/main a file the checkout holds untracked, so
// git refuses the switch after the claim.
func untrackedClash(w *world, _ string) {
	w.write("work/new.go", "package main\n")
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "two")
	w.git("push", "-q", "origin", "main")
	w.git("reset", "-q", "HEAD~1")
}

// A sweep whose read of a bead is stale, naming a sweep that has ended,
// does not let go of the claim a live sweep has made since: claim reads
// the bead again under its lock, and bd refuses the second claim
// (sdlc-i5kk.1).
func TestClaimRereadsStaleBead(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	fakeBins(t, dir, map[string]string{"bd": `case "$*" in
show*) echo '[{"id":"e.1","status":"in_progress","assignee":"sweep-1"}]' ;;
*--force*) echo forced >> ` + dir + `/calls ;;
*--claim*) exit 1 ;;
esac`})
	if err := claim(t.Context(), bead{ID: "e.1", Status: "in_progress", Assignee: "sweep-999999"}); err == nil {
		t.Error("claim took a bead a live sweep holds")
	}
	if b, _ := os.ReadFile(dir + "/calls"); len(b) > 0 {
		t.Errorf("claim let go of a live sweep's claim: %s", b)
	}
}
