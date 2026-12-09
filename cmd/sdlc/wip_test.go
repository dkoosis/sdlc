package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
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
	cmd := reaped(t, exec.Command(sdlcBin, "--hook", "wip"))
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
	writeFile(t, wt+"/later.txt", "later\n")
	gitIn(t, wt, "add", "-N", "later.txt") // intent to add: in the index, with no blob
	before := gitIn(t, wt, "status", "--porcelain")
	wipHook(t, wt+"/.") // the hook's cwd may be any folder of the worktree
	stat := gitIn(t, wt, "show", "--stat", "--format=", "refs/wip/b")
	for _, f := range []string{"a.txt", "new.txt", "s.txt", "later.txt"} {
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
	if got := gitIn(t, wt, "rev-parse", "refs/wip/b^3"); got != first {
		t.Errorf("refs/wip/b^3 = %s, want the first save, %s", got, first)
	}
}

// A staged version that differs from the worktree's is saved, in the save's
// second parent, even when the worktree's copy is put back to HEAD's.
func TestWipHookSavesStagedVersion(t *testing.T) {
	t.Parallel()
	_, wt := wipRepo(t)
	writeFile(t, wt+"/a.txt", "staged\n")
	gitIn(t, wt, "add", "a.txt")
	writeFile(t, wt+"/a.txt", "a\n") // status MM: the worktree's copy is HEAD's again
	wipHook(t, wt)
	if got := gitIn(t, wt, "show", "refs/wip/b^2:a.txt"); got != "staged" {
		t.Errorf("refs/wip/b^2:a.txt = %q, want the staged version", got)
	}
	first := gitIn(t, wt, "rev-parse", "refs/wip/b")
	gitIn(t, wt, "add", "a.txt") // the index is HEAD's again; the files are unchanged
	wipHook(t, wt)
	if got := gitIn(t, wt, "rev-parse", "refs/wip/b^3"); got != first {
		t.Errorf("a changed index made no new save: refs/wip/b^3 = %q, want %s", got, first)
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
		setup func(t *testing.T, repo, wt string) string // the turn's cwd
	}{
		{"nested repo", func(t *testing.T, _, wt string) string {
			t.Helper()
			gitIn(t, wt, "init", "-q", "sub")
			gitIn(t, wt+"/sub", "commit", "-q", "--allow-empty", "-m", "sub")
			writeFile(t, wt+"/a.txt", "changed\n")
			return wt
		}},
		{"git write-tree fails", func(t *testing.T, repo, wt string) string {
			t.Helper()
			// a deletion needs no new blob, only a new tree, which the
			// read-only object store refuses
			writeFile(t, wt+"/s.txt", "s\n")
			gitIn(t, wt, "add", "s.txt")
			gitIn(t, wt, "commit", "-q", "-m", "s")
			must(t, os.Remove(wt+"/s.txt"))
			chmodAll(t, repo+"/.git/objects", 0o555)
			return wt
		}},
		{"ref update fails", func(t *testing.T, repo, wt string) string {
			t.Helper()
			writeFile(t, wt+"/a.txt", "changed\n")
			wipHook(t, wt)
			writeFile(t, wt+"/a.txt", "changed again\n")
			writeFile(t, wt+"/new.txt", "new\n")
			writeFile(t, repo+"/.git/refs/wip/b.lock", "") // another update holds the ref
			return wt
		}},
		{"cwd not a repo", func(t *testing.T, _, wt string) string {
			t.Helper()
			writeFile(t, wt+"/a.txt", "changed\n")
			return t.TempDir()
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			repo, wt := wipRepo(t)
			cwd := tt.setup(t, repo, wt)
			a, _ := os.ReadFile(wt + "/a.txt")
			before := wipState(t, wt)
			wipHook(t, cwd)
			if after := wipState(t, wt); after != before {
				t.Errorf("after the failed save:\n%s\nwant as before:\n%s", after, before)
			}
			if got, _ := os.ReadFile(wt + "/a.txt"); !bytes.Equal(got, a) {
				t.Errorf("a.txt = %q, want %q", got, a)
			}
		})
	}
}

// chmodAll sets mode on dir and each folder in it, and puts it back when
// the test ends, so the temp dir can go.
func chmodAll(t *testing.T, dir string, mode os.FileMode) {
	t.Helper()
	var dirs []string
	must(t, filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			dirs = append(dirs, p)
		}
		return err
	}))
	for _, d := range dirs {
		must(t, os.Chmod(d, mode))
	}
	t.Cleanup(func() {
		for _, d := range dirs {
			_ = os.Chmod(d, 0o755)
		}
	})
}

func TestWipHookInstalled(t *testing.T) {
	t.Parallel()
	type command struct {
		Command string `json:"command"`
		Timeout int    `json:"timeout"`
	}
	var h struct {
		Hooks map[string][]struct {
			Hooks []command `json:"hooks"`
		} `json:"hooks"`
	}
	must(t, json.Unmarshal([]byte(readRepoFile(t, "hooks/hooks.json")), &h))
	for event, hook := range map[string]string{"Stop": "wip", "PreToolUse": "lease"} {
		found := false
		for _, e := range h.Hooks[event] {
			found = found || slices.ContainsFunc(e.Hooks, func(c command) bool {
				return strings.HasSuffix(c.Command, "--hook "+hook) && c.Timeout == 5
			})
		}
		if !found {
			t.Errorf("hooks/hooks.json runs no sdlc --hook %s on %s with a 5-second timeout", hook, event)
		}
	}
}

// An sdlc update while a session is open leaves the session's Stop hook
// working: Claude Code runs a plugin hook only while the folder the session
// loaded is there, and deletes a superseded folder once its .orphaned_at
// marker is 14 days old. Each hook run from that folder stamps the marker
// anew, so a session in use never loses it.
func TestWipHookKeepsOldPluginFolder(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("a scenario: it runs the built sdlc, which -short does not build")
	}
	home, _ := filepath.EvalSymlinks(t.TempDir())
	cache := filepath.Join(home, ".claude", "plugins", "cache", "sdlc", "sdlc")
	old, newer := filepath.Join(cache, "aaaaaaaaaaaa"), filepath.Join(cache, "bbbbbbbbbbbb")
	exe, err := os.ReadFile(sdlcBin)
	must(t, err)
	for _, bin := range []string{old + "/.bin/sdlc", newer + "/bin/sdlc"} {
		must(t, os.MkdirAll(filepath.Dir(bin), 0o755))
		must(t, os.WriteFile(bin, exe, 0o755))
	}
	// the update: the list names the new copy, and Claude Code marks the old one
	writeFile(t, filepath.Join(home, ".claude", "plugins", "installed_plugins.json"),
		`{"version":2,"plugins":{"sdlc@sdlc":[{"scope":"user","installPath":"`+newer+`","version":"bbbbbbbbbbbb","lastUpdated":"2026-12-05T10:00:00Z"}]}}`)
	marker := old + "/.orphaned_at"
	writeFile(t, marker, "1")
	then := time.Now().Add(-13 * 24 * time.Hour)
	must(t, os.Chtimes(marker, then, then))

	b, err := json.Marshal(map[string]any{"session_id": "s", "hook_event_name": "Stop", "cwd": t.TempDir(), "stop_hook_active": false})
	must(t, err)
	cmd := exec.Command(old+"/.bin/sdlc", "--hook", "wip")
	cmd.Stdin = bytes.NewReader(b)
	// no CLAUDE_PLUGIN_ROOT: the hook finds its folder from its own path
	cmd.Env = append(slices.DeleteFunc(os.Environ(), func(v string) bool { return strings.HasPrefix(v, "CLAUDE_PLUGIN_ROOT=") }), "HOME="+home, "SDLC_HEADLESS=")
	if out, err := cmd.CombinedOutput(); err != nil || len(out) > 0 {
		t.Fatalf("sdlc --hook wip from the old copy: %v, %q", err, out)
	}
	fi, err := os.Stat(marker)
	if err != nil {
		t.Fatal(err)
	}
	if age := time.Since(fi.ModTime()); age > time.Minute {
		t.Errorf("the old copy's .orphaned_at is %v old after its hook ran, want stamped now: Claude Code deletes the folder at 14 days", age.Round(time.Hour))
	}
}
