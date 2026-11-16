package main

import (
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A worktree is made at ref as fetched, even when another sweep's fetch
// overwrites the shared FETCH_HEAD between the fetch and its read
// (sdlc-i5kk.1).
func TestWorktreeIgnoresFetchHead(t *testing.T) {
	dir := t.TempDir()
	realGit, err := exec.LookPath("git")
	must(t, err)
	git := func(in string, args ...string) string {
		t.Helper()
		out, err := exec.Command(realGit, append([]string{"-C", in}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git(dir, "init", "-q", "--bare", "origin.git")
	git(dir, "clone", "-q", "origin.git", "work")
	work := dir + "/work"
	git(work, "commit", "-q", "--allow-empty", "-m", "main")
	git(work, "push", "-q", "origin", "HEAD:main")
	main := git(work, "rev-parse", "HEAD")
	git(work, "commit", "-q", "--allow-empty", "-m", "feat")
	git(work, "push", "-q", "origin", "HEAD:feat")
	// another sweep fetches feat right after this one fetches main
	fakeBins(t, dir+"/bin", map[string]string{"git": realGit + ` "$@" || exit
case "$*" in "fetch -q origin "*main*) ` + realGit + ` fetch -q origin feat ;; esac`})
	t.Chdir(work)
	wt, err := worktree(t.Context(), "e-check", "main")
	must(t, err)
	if got := git(wt, "rev-parse", "HEAD"); got != main {
		t.Errorf("the worktree is at %s, want main's %s", got, main)
	}
}

// unmarkSwept rewrites the swept list only under the lock markSwept
// takes, so it cannot drop a line a sweep appends meanwhile.
func TestUnmarkSweptWaitsForTheLock(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	if err := markSwept("/a"); err != nil {
		t.Fatal(err)
	}
	held, err := lock("swept", syscall.LOCK_EX)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error)
	go func() { done <- unmarkSwept("/a") }()
	select {
	case err := <-done:
		t.Fatalf("unmarkSwept rewrote the list while another held its lock (err %v)", err)
	case <-time.After(200 * time.Millisecond):
	}
	_ = held.Close()
	if err := <-done; err != nil || swept("/a") {
		t.Errorf("unmarkSwept: %v; still listed: %v", err, swept("/a"))
	}
}
