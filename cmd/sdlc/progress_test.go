package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
)

// A sweep handed on to a newer sdlc is the same process, and keeps what
// it has done and spent, each PR's fix rounds and the beads it tried; a new sweep, or one after an ended sweep, starts
// empty (sdlc-we5r).
func TestNewProgressKeepsAHandedOnSweep(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	x, _ := filepath.EvalSymlinks(t.TempDir())
	must(t, exec.Command("git", "init", "-q", x).Run())
	t.Chdir(x)
	first := newProgress(t.Context())
	first.spend(0.5)
	first.Rounds[6], first.Tried["b-1"] = 2, true
	first.done(item{Kind: "pr", ID: "5", Outcome: "merged"})
	if p := newProgress(t.Context()); len(p.Done) != 1 || p.Done[0].ID != "5" || p.Spent != 0.5 || p.Rounds[6] != 2 || !p.Tried["b-1"] {
		t.Errorf("a handed-on sweep lost its work: %+v", p)
	}
	ended := newProgress(t.Context())
	ended.end("time's up")
	if p := newProgress(t.Context()); len(p.Done) != 0 || p.Spent != 0 || len(p.Rounds) != 0 || len(p.Tried) != 0 {
		t.Errorf("a sweep after an ended one kept its work: %+v", p)
	}
	(&progress{PID: os.Getpid() + 1, Common: first.Common, Done: []item{{ID: "9"}}}).save()
	if p := newProgress(t.Context()); len(p.Done) != 0 {
		t.Errorf("another process's sweep was kept: %+v", p)
	}
}

// Two repos' sweeps write at once: each has its own status file.
func TestSweepStatusPerRepo(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	for _, c := range []string{"/a/.git", "/b/.git"} {
		(&progress{PID: 1, Common: c}).save()
	}
	if sweepStatus("/a/.git") == sweepStatus("/b/.git") {
		t.Fatal("two repos share a status file")
	}
	for _, c := range []string{"/a/.git", "/b/.git"} {
		var p progress
		if err := readJSON(sweepStatus(c), &p); err != nil || p.Common != c {
			t.Errorf("status of %s = %+v, %v", c, p, err)
		}
	}
	var p progress
	if readJSON(sweepStatus("/c/.git"), &p) == nil {
		t.Error("a repo that never swept read another's")
	}
}

// A builder spends in its own goroutine while the sweep's loop writes the
// beads it tried: spend must not read Tried, or Go aborts the sweep.
func TestSpendBesideTried(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	x, _ := filepath.EvalSymlinks(t.TempDir())
	must(t, exec.Command("git", "init", "-q", x).Run())
	t.Chdir(x)
	p := newProgress(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 300 {
			p.spend(0.01)
		}
	}()
	for i := range 300 {
		p.Tried[strconv.Itoa(i)] = true
		delete(p.Tried, strconv.Itoa(i-1))
	}
	<-done
}
