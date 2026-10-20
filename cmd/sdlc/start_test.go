package main

import (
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
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			_, bead := w.epic()
			c.set(w, bead)
			before := w.bd("show", bead, "--json")
			out, err := w.sdlc("", "start", bead)
			if err == nil || !strings.Contains(out, c.want) {
				t.Errorf("want a refusal naming %q: got %v\n%s", c.want, err, out)
			}
			if got := w.git("branch", "--show-current"); got != "main" {
				t.Errorf("branch: got %q, want main", got)
			}
			if after := w.bd("show", bead, "--json"); after != before {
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
