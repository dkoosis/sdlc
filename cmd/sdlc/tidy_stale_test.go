package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// gitIn runs git in dir with a throwaway identity and fails the test on error.
func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := command(t.Context(), "git", append([]string{"-C", dir, "-c", "user.email=a@b", "-c", "user.name=a", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// A lock whose reason names a pid that is gone is stale: tidy removes the clean
// worktree and its shipped branch. A live pid or a lock with no reason keeps it. A
// locked worktree whose folder is gone goes quietly. A worktree-agent-* branch with
// no commit beyond origin/main and no worktree goes; no other branch does.
func TestTidyStaleLocksAndEmptyAgentBranches(t *testing.T) {
	t.Parallel()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	done := exec.Command("true")
	if err := done.Run(); err != nil {
		t.Fatal(err)
	}
	dead := fmt.Sprintf("claude agent x (pid %d start Tue Nov 10 11:53:41 2026)", done.Process.Pid)
	live := fmt.Sprintf("claude agent x (pid %d)", os.Getpid())
	origin, work := root+"/origin.git", root+"/work"
	gitIn(t, root, "init", "-q", "--bare", "-b", "main", origin)
	gitIn(t, root, "clone", "-q", origin, work)
	gitIn(t, work, "commit", "-q", "--allow-empty", "-m", "one")
	gitIn(t, work, "push", "-q", "origin", "main")
	heads := map[string][]string{}
	for b, reason := range map[string]string{"stale": dead, "alive": live, "bare": "", "gone": dead, "worktree-agent-held": live} {
		gitIn(t, work, "worktree", "add", "-q", "--lock", "--reason", reason, root+"/"+b, "-b", b, "main")
		gitIn(t, root+"/"+b, "commit", "-q", "--allow-empty", "-m", b)
		heads[b] = []string{gitIn(t, root+"/"+b, "rev-parse", "HEAD")}
	}
	if err := os.RemoveAll(root + "/gone"); err != nil {
		t.Fatal(err)
	}
	gitIn(t, work, "branch", "worktree-agent-empty", "main")
	gitIn(t, work, "branch", "plain-empty", "main")
	gitIn(t, work, "switch", "-q", "-c", "worktree-agent-ahead", "main")
	gitIn(t, work, "commit", "-q", "--allow-empty", "-m", "ahead")
	gitIn(t, work, "switch", "-q", "main")

	removed, kept, err := tidy(t.Context(), work, func(b, state string) ([]string, error) {
		if state == "merged" && (b == "stale" || b == "alive") {
			return heads[b], nil
		}
		return nil, nil
	}, true, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"worktree " + root + "/stale", "branch stale", "branch worktree-agent-empty"} {
		if !slices.Contains(removed, want) {
			t.Errorf("removed = %q, want %q", removed, want)
		}
	}
	for _, name := range []string{"alive", "bare", "worktree-agent-held"} {
		if _, err := os.Stat(root + "/" + name); err != nil {
			t.Errorf("worktree %s was removed: %v", name, err)
		}
	}
	if list := gitIn(t, work, "worktree", "list", "--porcelain"); strings.Contains(list, root+"/gone") {
		t.Errorf("worktree list still holds the folderless worktree: %q", list)
	}
	if strings.Contains(strings.Join(kept, "\n"), root+"/gone") {
		t.Errorf("kept = %q, want no line for the folderless worktree", kept)
	}
	branches := strings.Fields(gitIn(t, work, "branch", "--format=%(refname:short)"))
	for _, b := range []string{"worktree-agent-ahead", "worktree-agent-held", "plain-empty", "alive"} {
		if !slices.Contains(branches, b) {
			t.Errorf("branches = %q, want %s kept", branches, b)
		}
	}
	for _, b := range []string{"worktree-agent-empty", "stale"} {
		if slices.Contains(branches, b) {
			t.Errorf("branches = %q, want %s gone", branches, b)
		}
	}
}

// The temp worktree sdlc makes for a review is locked with a reason naming
// sdlc's pid, so tidy can tell a stopped run's from a running one's.
func TestLockedWorktreeNamesItsPid(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	gitIn(t, root, "init", "-q", "-b", "main", root+"/r")
	gitIn(t, root+"/r", "commit", "-q", "--allow-empty", "-m", "one")
	t.Chdir(root + "/r")
	dir, remove, err := lockedWorktree(t.Context(), "sdlc-test-", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	defer remove()
	if list := gitIn(t, root+"/r", "worktree", "list", "--porcelain"); !strings.Contains(list, fmt.Sprintf("(pid %d", os.Getpid())) {
		t.Errorf("worktree %s lock reason lacks the pid: %q", dir, list)
	}
}

// Only a gone pid, or a start time that parses and differs from the process's,
// makes a lock stale: a live agent's lock, as Claude Code writes it, never is.
func TestLockLiveNeverCallsALiveLockStale(t *testing.T) {
	t.Parallel()
	pid := os.Getpid()
	began, err := command(t.Context(), "ps", "-o", "lstart=", "-p", strconv.Itoa(pid))
	if err != nil {
		t.Fatal(err)
	}
	done := exec.Command("true")
	if err := done.Run(); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, reason string
		live         bool
	}{
		{"its own start time", fmt.Sprintf("claude agent x (pid %d start %s)", pid, began), true},
		{"no start time", fmt.Sprintf("claude agent x (pid %d)", pid), true},
		{"a start time in a layout tidy cannot read", fmt.Sprintf("claude agent x (pid %d start 11/10/2026 11:53)", pid), true},
		{"no reason", "", true},
		{"a reason with no pid", "claude agent x", true},
		{"another start time: the pid was reused", fmt.Sprintf("claude agent x (pid %d start Tue Nov 10 11:53:41 2001)", pid), false},
		{"a gone pid", fmt.Sprintf("claude agent x (pid %d start Tue Nov 10 11:53:41 2026)", done.Process.Pid), false},
	} {
		if got := lockLive(t.Context(), c.reason); got != c.live {
			t.Errorf("%s: lockLive = %v, want %v", c.name, got, c.live)
		}
	}
}
