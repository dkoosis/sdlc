package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// wipHook ends a turn in cwd: it runs sdlc --hook wip on Stop hook input
// naming cwd, and fails the test unless it exits 0 and prints nothing.
func wipHook(t *testing.T, cwd string) {
	t.Helper()
	if testing.Short() {
		t.Skip("a scenario: it runs the built sdlc, which -short does not build")
	}
	b, err := json.Marshal(map[string]any{"session_id": "s", "hook_event_name": "Stop", "cwd": cwd, "stop_hook_active": false})
	must(t, err)
	cmd := exec.Command(sdlcBin, "--hook", "wip")
	cmd.Stdin = bytes.NewReader(b)
	cmd.Env = append(os.Environ(), "SDLC_HEADLESS=", "GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@b", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@b")
	out, err := cmd.Output()
	if e := (*exec.ExitError)(nil); errors.As(err, &e) {
		t.Fatalf("sdlc --hook wip exited %d: %s", e.ExitCode(), e.Stderr)
	} else if err != nil {
		t.Fatal(err)
	}
	if len(out) > 0 {
		t.Errorf("sdlc --hook wip printed %q, want nothing", out)
	}
}

// wipRepo is a repo with no origin remote, one commit of a.txt on main, and
// a worktree on branch b in .claude/worktrees/b; it returns both folders.
func wipRepo(t *testing.T) (repo, wt string) {
	t.Helper()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	repo, wt = root+"/repo", root+"/repo/.claude/worktrees/b"
	gitIn(t, root, "init", "-q", "-b", "main", repo)
	writeFile(t, repo+"/a.txt", "a\n")
	gitIn(t, repo, "add", "a.txt")
	gitIn(t, repo, "commit", "-q", "-m", "one")
	gitIn(t, repo, "worktree", "add", "-q", wt, "-b", "b")
	return repo, wt
}

func writeFile(t *testing.T, path, s string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	must(t, os.WriteFile(path, []byte(s), 0o644))
}

// wipState is what a save must leave as it was: the worktree's status, its
// index and the refs under refs/wip.
func wipState(t *testing.T, wt string) string {
	t.Helper()
	return gitIn(t, wt, "status", "--porcelain") + "\n--\n" + gitIn(t, wt, "ls-files", "--stage") + "\n--\n" + gitIn(t, wt, "for-each-ref", "refs/wip")
}

// A turn's end in a worktree under .claude/worktrees/ saves its changed,
// staged and untracked files to refs/wip/<branch>, with no origin, leaving
// its status as it was; a second with nothing changed writes nothing.
func TestWipHookSavesWorktree(t *testing.T) {
	t.Parallel()
	_, wt := wipRepo(t)
	writeFile(t, wt+"/a.txt", "changed\n")
	writeFile(t, wt+"/new.txt", "new\n")
	writeFile(t, wt+"/s.txt", "staged\n")
	gitIn(t, wt, "add", "s.txt")
	before := gitIn(t, wt, "status", "--porcelain")
	wipHook(t, wt+"/.") // the hook's cwd may be any folder of the worktree
	stat := gitIn(t, wt, "show", "--stat", "--format=", "refs/wip/b")
	for _, f := range []string{"a.txt", "new.txt", "s.txt"} {
		if !strings.Contains(stat, f) {
			t.Errorf("git show --stat refs/wip/b = %q, want %s in it", stat, f)
		}
	}
	if got := gitIn(t, wt, "show", "refs/wip/b:new.txt"); got != "new" {
		t.Errorf("refs/wip/b:new.txt = %q, want new", got)
	}
	if after := gitIn(t, wt, "status", "--porcelain"); after != before {
		t.Errorf("git status after the save = %q, want it as before, %q", after, before)
	}
	first := gitIn(t, wt, "rev-parse", "refs/wip/b")
	wipHook(t, wt)
	if again := gitIn(t, wt, "rev-parse", "refs/wip/b"); again != first {
		t.Errorf("refs/wip/b moved from %s to %s with nothing changed", first, again)
	}
	writeFile(t, wt+"/a.txt", "changed again\n")
	wipHook(t, wt)
	if got := gitIn(t, wt, "rev-parse", "refs/wip/b^2"); got != first {
		t.Errorf("refs/wip/b^2 = %s, want the first save, %s", got, first)
	}
}

// A turn's end in the main checkout, on a detached HEAD or in a worktree
// outside .claude/worktrees/ writes no ref.
func TestWipHookSkipsOtherCheckouts(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		setup func(t *testing.T, repo, wt string) string // the turn's cwd
	}{
		{"main checkout", func(t *testing.T, repo, _ string) string {
			t.Helper()
			writeFile(t, repo+"/a.txt", "changed\n")
			return repo
		}},
		{"detached HEAD", func(t *testing.T, _, wt string) string {
			t.Helper()
			gitIn(t, wt, "switch", "-q", "--detach")
			writeFile(t, wt+"/a.txt", "changed\n")
			return wt
		}},
		{"outside .claude/worktrees", func(t *testing.T, repo, _ string) string {
			t.Helper()
			other := filepath.Dir(repo) + "/other"
			gitIn(t, repo, "worktree", "add", "-q", other, "-b", "o")
			writeFile(t, other+"/a.txt", "changed\n")
			return other
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			repo, wt := wipRepo(t)
			wipHook(t, tt.setup(t, repo, wt))
			if refs := gitIn(t, repo, "for-each-ref", "refs/wip"); refs != "" {
				t.Errorf("refs/wip = %q, want none", refs)
			}
		})
	}
}

// Fails safe: a save that fails leaves the worktree's files, its index and
// refs/wip/<branch> as they were, and the turn ends as ever.
func TestWipHookFailsSafe(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		setup func(t *testing.T, repo, wt string)
	}{
		{"nested repo", func(t *testing.T, _, wt string) {
			t.Helper()
			gitIn(t, wt, "init", "-q", "sub")
			gitIn(t, wt+"/sub", "commit", "-q", "--allow-empty", "-m", "sub")
			writeFile(t, wt+"/a.txt", "changed\n")
		}},
		{"git write-tree fails", func(t *testing.T, repo, wt string) {
			t.Helper()
			// an unmerged index has no tree to write
			writeFile(t, wt+"/a.txt", "theirs\n")
			gitIn(t, wt, "commit", "-q", "-am", "b's a")
			writeFile(t, repo+"/a.txt", "ours\n")
			gitIn(t, repo, "commit", "-q", "-am", "main's a")
			if _, err := command(t.Context(), "git", "-C", wt, "-c", "user.email=a@b", "-c", "user.name=a", "merge", "-q", "main"); err == nil {
				t.Fatal("the merge did not conflict")
			}
			writeFile(t, wt+"/new.txt", "new\n")
		}},
		{"ref update fails", func(t *testing.T, repo, wt string) {
			t.Helper()
			writeFile(t, wt+"/a.txt", "changed\n")
			wipHook(t, wt)
			writeFile(t, wt+"/a.txt", "changed again\n")
			writeFile(t, wt+"/new.txt", "new\n")
			writeFile(t, repo+"/.git/refs/wip/b.lock", "") // another update holds the ref
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			repo, wt := wipRepo(t)
			tt.setup(t, repo, wt)
			a, _ := os.ReadFile(wt + "/a.txt")
			before := wipState(t, wt)
			wipHook(t, wt)
			if after := wipState(t, wt); after != before {
				t.Errorf("after the failed save:\n%s\nwant as before:\n%s", after, before)
			}
			if got, _ := os.ReadFile(wt + "/a.txt"); !bytes.Equal(got, a) {
				t.Errorf("a.txt = %q, want %q", got, a)
			}
		})
	}
	t.Run("cwd not a repo", func(t *testing.T) {
		t.Parallel()
		wipHook(t, t.TempDir())
	})
}

func TestWipHookInstalled(t *testing.T) {
	t.Parallel()
	var h struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command string `json:"command"`
				Timeout int    `json:"timeout"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	must(t, json.Unmarshal([]byte(readRepoFile(t, "hooks/hooks.json")), &h))
	for _, e := range h.Hooks["Stop"] {
		for _, c := range e.Hooks {
			if strings.HasSuffix(c.Command, "--hook wip") && c.Timeout == 5 {
				return
			}
		}
	}
	t.Fatal("hooks/hooks.json runs no sdlc --hook wip on Stop with a 5-second timeout")
}
