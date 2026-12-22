package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

// leftChanges says whether the checkout at dir has uncommitted changes. It
// asks git even once ctx is cancelled, and a status git cannot give counts
// as changes.
func leftChanges(ctx context.Context, dir string) bool {
	dirty, err := command(context.WithoutCancel(ctx), "git", "-C", dir, "status", "--porcelain", "--untracked-files=no")
	return err != nil || dirty != ""
}

// checkedOut is the worktree branch is checked out in, "" when none.
func checkedOut(ctx context.Context, branch string) (string, error) {
	list, err := command(ctx, "git", "worktree", "list", "--porcelain")
	for _, wt := range worktrees(list) {
		if wt.branch == branch {
			return wt.path, nil
		}
	}
	return "", err
}

// worktreeDir is .claude/worktrees/name at the main checkout's root.
func worktreeDir(ctx context.Context, name string) (string, error) {
	common, err := commonDir(ctx)
	return filepath.Join(filepath.Dir(common), ".claude", "worktrees", name), err
}

// markSwept adds dir to sweptPath's list, under the lock unmarkSwept takes.
func markSwept(dir string) error {
	held, err := lock("swept", syscall.LOCK_EX)
	if err != nil {
		return err
	}
	defer func() { _ = held.Close() }()
	_ = os.MkdirAll(filepath.Dir(sweptPath()), 0o755) // OpenFile says why if it failed
	f, err := os.OpenFile(sweptPath(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.WriteString(dir + "\n")
	return errors.Join(err, f.Close())
}

// unmarkSwept takes dir off sweptPath's list. It rewrites the list, so it
// holds the lock markSwept takes and drops no line a sweep adds meanwhile.
func unmarkSwept(dir string) error {
	held, err := lock("swept", syscall.LOCK_EX)
	if err != nil {
		return err
	}
	defer func() { _ = held.Close() }()
	b, err := os.ReadFile(sweptPath())
	if err != nil {
		return nil // no list, so nothing to take off
	}
	keep := slices.DeleteFunc(strings.Split(string(b), "\n"), func(l string) bool { return l == dir })
	return os.WriteFile(sweptPath(), []byte(strings.Join(keep, "\n")), 0o600) //nolint:gosec // sweptPath is sdlc's own state file
}

// swept says whether a sweep made the worktree at dir.
func swept(dir string) bool {
	b, _ := os.ReadFile(sweptPath())
	return slices.Contains(strings.Split(string(b), "\n"), dir)
}

// builderLeft is the file in a worktree's git folder whose time says when a
// sweep's builder last exited there; it goes when the worktree does.
const builderLeft = "sdlc-builder-left"

// markLeft records that a sweep's builder in dir has exited, once the sweep's
// own git commands there are done, so inUse takes no change made up to now
// for a session's. A mark not written leaves the worktree held for
// sessionQuiet, as one a session worked in is.
func markLeft(ctx context.Context, dir string) {
	gitDir, err := command(context.WithoutCancel(ctx), "git", "-C", dir, "rev-parse", "--absolute-git-dir")
	if err == nil {
		_ = os.WriteFile(filepath.Join(gitDir, builderLeft), nil, 0o600)
	}
}

// worktree is .claude/worktrees/name at the main checkout's root, where a
// builder works, so a sweep never moves the main checkout's branch or
// files (sdlc-i5kk.1). It is made detached at ref, fetched from origin.
// One already there is used again: a detached one moves to ref, as a
// check reads main's code; one on a branch stays for sdlc start, which
// takes up its commits, and a builder's sdlc start makes its branch here. One with uncommitted changes is left for dk.
func worktree(ctx context.Context, name, ref string) (string, error) {
	dir, err := worktreeDir(ctx, name)
	if err != nil {
		return "", err
	}
	// FETCH_HEAD is the main checkout's, which another sweep's fetch may
	// overwrite before it is read; the ref named for ref is ref's alone
	track := "refs/remotes/origin/" + ref
	// a fetch that fails is run once more: one dropped connection is no
	// reason to give a bead up (sdlc-8uy8)
	fetch := func() error {
		_, err := command(ctx, "git", "fetch", "-q", "origin", "+"+ref+":"+track)
		return err
	}
	if err := fetch(); err != nil {
		select {
		case <-ctx.Done():
			return "", err
		case <-time.After(ghRetries[0]):
		}
		if err := fetch(); err != nil {
			return "", err
		}
	}
	at, err := command(ctx, "git", "rev-parse", track)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(dir); err != nil {
		if _, err = command(ctx, "git", "worktree", "add", "-q", "--detach", dir, at); err != nil {
			return "", err
		}
		return dir, markSwept(dir)
	}
	if leftChanges(ctx, dir) {
		return "", errors.New(dir + " has uncommitted changes")
	}
	if on, _ := command(ctx, "git", "-C", dir, "branch", "--show-current"); on == "" {
		_, err = command(ctx, "git", "-C", dir, "switch", "-q", "--detach", at)
	}
	return dir, err
}

// scratchTree adds a detached worktree of ref, with the repo's hooks off,
// to a new temp folder named for prefix, for the repo at dir; remove takes
// it away.
func scratchTree(ctx context.Context, dir, prefix, ref string) (tree string, remove func(), err error) {
	tmp, err := os.MkdirTemp("", prefix)
	if err != nil {
		return "", nil, err
	}
	tree = filepath.Join(tmp, filepath.Base(dir))
	if _, err := commandIn(ctx, dir, "git", "-c", "core.hooksPath=/dev/null", "worktree", "add", "-q", "--detach", tree, ref); err != nil {
		_ = os.RemoveAll(tmp)
		return "", nil, err
	}
	return tree, func() {
		_, _ = commandIn(context.WithoutCancel(ctx), dir, "git", "worktree", "remove", "--force", tree)
		_ = os.RemoveAll(tmp)
	}, nil
}
