package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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
	live := fmt.Sprintf("claude agent x (pid %d start Wed Nov 11 00:48:58 2026)", os.Getpid())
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
	// a folderless worktree whose parent folder is gone too may sit on a volume not mounted: it stays
	gitIn(t, work, "worktree", "add", "-q", "--lock", "--reason", dead, root+"/mnt/vol", "-b", "unmounted", "main")
	if err := os.RemoveAll(root + "/mnt"); err != nil {
		t.Fatal(err)
	}
	// a live agent's worktree on a branch with nothing beyond main keeps its branch
	gitIn(t, work, "worktree", "add", "-q", "--lock", "--reason", live, root+"/open", "-b", "worktree-agent-open", "main")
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
	}, true, nil, false, nil)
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
	if list := gitIn(t, work, "worktree", "list", "--porcelain"); !strings.Contains(list, root+"/mnt/vol") {
		t.Errorf("worktree list lost the worktree whose volume may be unmounted: %q", list)
	}
	branches := strings.Fields(gitIn(t, work, "branch", "--format=%(refname:short)"))
	for _, b := range []string{"worktree-agent-ahead", "worktree-agent-held", "worktree-agent-open", "plain-empty", "alive"} {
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

// Only a gone pid makes a lock stale: a live agent's lock, as Claude Code
// writes it, never is, whatever zone its start time is written in.
func TestLockLiveNeverCallsALiveLockStale(t *testing.T) {
	t.Parallel()
	pid := os.Getpid()
	done := exec.Command("true")
	if err := done.Run(); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, reason string
		live         bool
	}{
		{"Claude Code's reason, its start time in UTC", fmt.Sprintf("claude agent agent-ab5091785c667f544 (pid %d start Wed Nov 11 00:48:58 2026)", pid), true},
		{"a start time hours off the process's", fmt.Sprintf("claude agent x (pid %d start Tue Nov 10 11:53:41 2001)", pid), true},
		{"no start time", fmt.Sprintf("claude agent x (pid %d)", pid), true},
		{"no reason", "", true},
		{"a reason with no pid", "claude agent x", true},
		{"a pid that is not a number", "claude agent x (pid abc)", true},
		{"a gone pid", fmt.Sprintf("claude agent x (pid %d start Tue Nov 10 11:53:41 2026)", done.Process.Pid), false},
	} {
		if got := lockLive(c.reason); got != c.live {
			t.Errorf("%s: lockLive = %v, want %v", c.name, got, c.live)
		}
	}
}

// A worktree on a new branch with no commit beyond origin/main has shipped
// nothing: tidy keeps it, clean or with an uncommitted edit.
func TestTidyKeepsWorktreeOfBranchWithNoCommit(t *testing.T) {
	t.Parallel()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	origin, work := root+"/origin.git", root+"/work"
	gitIn(t, root, "init", "-q", "--bare", "-b", "main", origin)
	gitIn(t, root, "clone", "-q", origin, work)
	if err := os.WriteFile(work+"/f", []byte("one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, work, "add", "f")
	gitIn(t, work, "commit", "-q", "-m", "one")
	gitIn(t, work, "push", "-q", "origin", "main")
	wt := work + "/.claude/worktrees/fresh"
	gitIn(t, work, "worktree", "add", "-q", wt, "-b", "fresh", "origin/main")
	gitIn(t, work, "worktree", "add", "-q", work+"/.claude/worktrees/edited", "-b", "edited", "origin/main")
	edit := work + "/.claude/worktrees/edited/f"
	if err := os.WriteFile(edit, []byte("two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	removed, _, err := tidy(t.Context(), work, func(string, string) ([]string, error) { return nil, nil }, true, nil, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{wt, edit} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s was removed: %v (removed = %q)", p, err, removed)
		}
	}
}

// A branch with no commit and no PR whose bead is closed goes, worktree and
// branch; one whose bead is open stays, and tidy says why.
func TestTidyClearsUnstartedBranchOfClosedBead(t *testing.T) {
	t.Parallel()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	origin, work := root+"/origin.git", root+"/work"
	gitIn(t, root, "init", "-q", "--bare", "-b", "main", origin)
	gitIn(t, root, "clone", "-q", origin, work)
	gitIn(t, work, "commit", "-q", "--allow-empty", "-m", "one")
	gitIn(t, work, "push", "-q", "origin", "main")
	for _, b := range []string{"sdlc-done-a-title", "sdlc-open-a-title"} {
		gitIn(t, work, "worktree", "add", "-q", work+"/.claude/worktrees/"+b, "-b", b, "origin/main")
	}
	closed := func(b string) bool { return strings.HasPrefix(b, "sdlc-done-") }
	removed, kept, err := tidy(t.Context(), work, func(string, string) ([]string, error) { return nil, nil }, true, nil, false, closed)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"worktree " + work + "/.claude/worktrees/sdlc-done-a-title", "branch sdlc-done-a-title"} {
		if !slices.Contains(removed, want) {
			t.Errorf("removed = %q, want %q", removed, want)
		}
	}
	if len(kept) != 1 || !strings.Contains(kept[0], "sdlc-open-a-title has no commit of its own, and its bead is not known to be closed") {
		t.Errorf("kept = %q, want one line naming sdlc-open-a-title", kept)
	}
}

// tidy runs a tidier built from its arguments, as sdlc wrap builds one.
func tidy(ctx context.Context, dir string, prs func(branch, state string) ([]string, error), unattended bool, occupied func(wt, branch string) bool, fetch bool, closed func(branch string) bool) (removed, unsaved []string, err error) {
	t := &tidier{ctx: ctx, dir: dir, prs: prs, unattended: unattended, occupied: occupied, guessed: true, fetch: fetch, closed: closed}
	return t.tidy()
}
