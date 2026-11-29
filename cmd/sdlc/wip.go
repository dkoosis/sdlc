package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Wip is `sdlc --hook wip`, the Stop hook run each time a turn ends: in a
// worktree under .claude/worktrees/ on a branch, it saves the uncommitted
// files to refs/wip/<branch>, locally, so a session that dies loses
// nothing. It changes no file and no index, prints nothing and never fails
// the turn.
type Wip struct{}

// wipWait bounds a save, inside the hook's 5-second timeout.
const wipWait = 4 * time.Second

// run saves the worktree the Stop hook's cwd names, if it is one to save.
// Every error is dropped: a turn end is never blocked or reported on.
func (Wip) run(ctx context.Context, in io.Reader) {
	var hook struct {
		Cwd string `json:"cwd"`
	}
	if json.NewDecoder(in).Decode(&hook) != nil || hook.Cwd == "" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, wipWait)
	defer cancel()
	wt, branch, ok := sdlcWorktree(ctx, hook.Cwd)
	if !ok {
		return
	}
	// no git status first: it would take the worktree's index.lock, which a
	// killed status leaves behind; a clean worktree's tree matches HEAD, and
	// saveWIP writes nothing for it
	_ = saveWIP(ctx, wt, branch)
}

// sdlcWorktree is the top of the linked worktree dir is in and its branch,
// when that worktree sits in .claude/worktrees/ of its main checkout and is
// on a branch; else ok is false.
func sdlcWorktree(ctx context.Context, dir string) (wt, branch string, ok bool) {
	out, err := command(ctx, "git", "-C", dir, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-dir", "--git-common-dir")
	if err != nil {
		return "", "", false
	}
	f := strings.Split(out, "\n")
	if len(f) != 3 || f[1] == f[2] { // the main checkout's git dir is the common one
		return "", "", false
	}
	if filepath.Dir(f[0]) != filepath.Join(filepath.Dir(f[2]), ".claude", "worktrees") {
		return "", "", false
	}
	branch, err = command(ctx, "git", "-C", f[0], "symbolic-ref", "-q", "--short", "HEAD")
	if err != nil || branch == "" {
		return "", "", false // a detached HEAD has no branch to save under
	}
	return f[0], branch, true
}

// saveWIP saves worktree wt's uncommitted changes, untracked files too, as a
// commit at refs/wip/<branch> on top of HEAD, which outlives the worktree. An
// earlier save there stays reachable, as the new one's second parent; when the
// files match the last save, none is added. The tree is built in a scratch
// copy of the index, so the worktree's files and index are never touched: a
// save cut off, or a git command run beside it, finds them as they were. A
// nested repo, new or committed, which a commit holds only as a pointer, is
// not saved.
func saveWIP(ctx context.Context, wt, branch string) error {
	git := func(args ...string) (string, error) {
		return command(ctx, "git", append([]string{"-C", wt}, args...)...)
	}
	index, err := git("rev-parse", "--path-format=absolute", "--git-path", "index")
	if err != nil {
		return err
	}
	scratch, err := os.MkdirTemp("", "sdlc-wip")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(scratch) }()
	tmp := filepath.Join(scratch, "index")
	if b, err := os.ReadFile(index); err == nil {
		if err := os.WriteFile(tmp, b, 0o600); err != nil { //nolint:gosec // tmp is in a folder MkdirTemp made
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	staged := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", wt}, args...)...) // #nosec G204 -- git with fixed args, as argv, never a shell
		cmd.Env, cmd.WaitDelay = append(os.Environ(), "GIT_INDEX_FILE="+tmp), time.Second
		out, err := cmd.Output()
		if err != nil {
			return "", fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
		}
		return strings.TrimSpace(string(out)), nil
	}
	if _, err := staged("add", "-A"); err != nil {
		return err
	}
	if stage, err := staged("ls-files", "--stage"); err != nil || strings.HasPrefix(stage, "160000 ") || strings.Contains(stage, "\n160000 ") {
		return errors.New("a nested repo a save would not hold")
	}
	tree, err := staged("write-tree")
	if err != nil {
		return err
	}
	ref := "refs/wip/" + branch
	args := []string{"commit-tree", tree, "-m", "wip " + branch}
	head, herr := git("rev-parse", "-q", "--verify", "HEAD")
	if herr == nil {
		args = append(args, "-p", head)
	}
	if prev, err := git("rev-parse", "-q", "--verify", ref); err == nil {
		if last, _ := git("rev-parse", prev+"^{tree}"); last == tree {
			return nil
		}
		args = append(args, "-p", prev)
	} else if base, _ := git("rev-parse", "-q", "--verify", "HEAD^{tree}"); base == tree {
		return nil // nothing differs from HEAD
	}
	sha, err := git(args...)
	if err != nil {
		return err
	}
	_, err = git("update-ref", ref, sha)
	return err
}
