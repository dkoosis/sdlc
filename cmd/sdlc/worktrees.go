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
// as changes. It leaves the index as it is, so inUse does not read it as a
// session's work.
func leftChanges(ctx context.Context, dir string) bool {
	dirty, err := command(context.WithoutCancel(ctx), "git", "--no-optional-locks", "-C", dir, "status", "--porcelain", "--untracked-files=no")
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

// builderMark is the file in a worktree's git folder that names the bead or
// PR a sweep's builder has the worktree for, and whose time says when the
// builder took it or, later, exited; it goes when the worktree does.
const builderMark = "sdlc-builder"

// markOf is what builderMark holds for the builder this sweep, whose name a
// builder's sdlc start has too, runs on the bead or PR id.
func markOf(id string) string { return id + " " + os.Getenv("BEADS_ACTOR") }

// markPath is builderMark's path for the worktree at dir, "" when git cannot
// say. It is read even once ctx is cancelled, as a stopped sweep still marks.
func markPath(ctx context.Context, dir string) string {
	gitDir, err := command(context.WithoutCancel(ctx), "git", "-C", dir, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return ""
	}
	return filepath.Join(gitDir, builderMark)
}

// lastWorked is when the git files or folder of the worktree at dir last
// changed, zero when git cannot say, and whether a sweep's builder made that
// change: its mark is no older.
func lastWorked(ctx context.Context, dir string) (last time.Time, built bool) {
	mark := markPath(ctx, dir)
	if mark == "" {
		return last, false
	}
	gitDir := filepath.Dir(mark)
	for _, f := range []string{dir, filepath.Join(gitDir, "HEAD"), filepath.Join(gitDir, "index"), filepath.Join(gitDir, "logs", "HEAD")} {
		if fi, err := os.Stat(f); err == nil && fi.ModTime().After(last) {
			last = fi.ModTime()
		}
	}
	fi, err := os.Stat(mark)
	if err != nil {
		return last, false
	}
	return last, !last.After(fi.ModTime())
}

// marked says whether dir is marked as id's builder's in this sweep.
func marked(ctx context.Context, dir, id string) bool {
	had, err := os.ReadFile(markPath(ctx, dir))
	return err == nil && string(had) == markOf(id)
}

// markBuilder marks dir as id's builder's as of now, so inUse takes no change
// made there until now for a session's. When a session was using dir as the
// builder came (free is false), it takes any older mark away instead. A mark
// not written leaves dir held for sessionQuiet, as a session's is.
func markBuilder(ctx context.Context, dir, id string, free bool) {
	path := markPath(ctx, dir)
	switch {
	case path == "":
	case free:
		_ = os.WriteFile(path, []byte(markOf(id)), 0o600) //nolint:gosec // path is git's own folder for the worktree, never input from outside
	default:
		_ = os.Remove(path)
	}
}

// markExit marks, as id's builder exits, each worktree it had: dir, and one
// sdlc start sent it to since began. A mark left by an earlier builder of id
// elsewhere stays as it is.
func markExit(ctx context.Context, dir, id string, began time.Time) {
	list, _ := command(context.WithoutCancel(ctx), "git", "worktree", "list", "--porcelain")
	for _, wt := range worktrees(list) {
		if !marked(ctx, wt.path, id) {
			continue
		}
		if fi, err := os.Stat(markPath(ctx, wt.path)); err == nil && (wt.path == dir || !fi.ModTime().Before(began)) {
			markBuilder(ctx, wt.path, id, true)
		}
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
