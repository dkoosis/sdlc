package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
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
	if dirty, err := command(ctx, "git", "-C", wt, "status", "--porcelain"); err != nil || dirty == "" {
		return
	}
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
// stash commit at refs/wip/<branch>, which outlives the worktree. An earlier
// save there stays reachable, as a parent of the new one; when the files
// match the last save, none is added. The worktree's
// files and index are left as they were, on success or failure. A nested
// repo, new or committed, which a stash holds only as a pointer, is not
// saved.
func saveWIP(ctx context.Context, wt, branch string) (err error) {
	git := func(args ...string) (string, error) {
		return command(ctx, "git", append([]string{"-C", wt}, args...)...)
	}
	index, err := git("write-tree")
	if err != nil {
		return err
	}
	// restore the index with a context of its own, so a timeout that ends the
	// save does not also stop the restore
	defer func() { _, _ = command(context.WithoutCancel(ctx), "git", "-C", wt, "read-tree", index) }()
	if _, err = git("add", "-A"); err != nil {
		return err
	}
	if stage, err := git("ls-files", "--stage"); err != nil || strings.HasPrefix(stage, "160000 ") || strings.Contains(stage, "\n160000 ") {
		return errors.New("a nested repo a save would not hold")
	}
	sha, err := git("stash", "create")
	if err != nil || sha == "" {
		return err
	}
	ref := "refs/wip/" + branch
	if prev, err := git("rev-parse", "-q", "--verify", ref); err == nil {
		if tree, _ := git("rev-parse", sha+"^{tree}"); tree != "" {
			if last, _ := git("rev-parse", prev+"^{tree}"); last == tree {
				return nil
			}
		}
		if sha, err = git("commit-tree", sha+"^{tree}", "-p", sha, "-p", prev, "-m", "wip "+branch); err != nil {
			return err
		}
	}
	if _, err = git("update-ref", ref, sha); err != nil {
		return err
	}
	return nil
}
