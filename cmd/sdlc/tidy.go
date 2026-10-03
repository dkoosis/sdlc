package main

import (
	"context"
	"fmt"
	"strings"
)

// tidier is a tidy in progress: what it has removed and what it kept.
type tidier struct {
	ctx           context.Context
	dir           string
	merged        func(branch string) bool
	removed, kept []string
	dirty         bool
	current       string
	mainUnpushed  bool
}

func (t *tidier) git(args ...string) (string, error) {
	return command(t.ctx, "git", append([]string{"-C", t.dir}, args...)...)
}

// tidy leaves the checkout in dir matching origin/main: it deletes the
// branches whose PR is merged or whose upstream is gone, removes every
// worktree but dir, and moves main up to origin/main. Work not on GitHub
// (changes, a stash, commits no remote has) is never touched; tidy names it.
func tidy(ctx context.Context, dir string, merged func(branch string) bool) (removed, unsaved []string, err error) {
	t := &tidier{ctx: ctx, dir: dir, merged: merged}
	for _, step := range []func() error{t.worktrees, t.changes, t.branches, t.moveMain} {
		if err = step(); err != nil {
			break
		}
	}
	return t.removed, t.kept, err
}

func (t *tidier) worktrees() error {
	if _, err := t.git("fetch", "--prune", "origin"); err != nil {
		return err
	}
	porcelain, err := t.git("worktree", "list", "--porcelain")
	if err != nil {
		return err
	}
	for line := range strings.Lines(porcelain) {
		wt, ok := strings.CutPrefix(strings.TrimSpace(line), "worktree ")
		if !ok || wt == t.dir {
			continue
		}
		if dirty, _ := command(t.ctx, "git", "-C", wt, "status", "--porcelain"); dirty != "" {
			t.kept = append(t.kept, "uncommitted changes in worktree "+wt)
			continue
		}
		if _, err = t.git("worktree", "remove", "--force", "--force", wt); err != nil {
			return err
		}
		t.removed = append(t.removed, "worktree "+wt)
	}
	return nil
}

// changes names the checkout's uncommitted changes and its stash.
func (t *tidier) changes() error {
	status, err := t.git("status", "--porcelain")
	if err != nil {
		return err
	}
	if t.dirty = status != ""; t.dirty {
		t.kept = append(t.kept, "uncommitted changes in "+t.dir)
	}
	stash, _ := t.git("stash", "list")
	for s := range strings.Lines(stash) {
		t.kept = append(t.kept, "stash "+strings.TrimSpace(s))
	}
	t.current, err = t.git("rev-parse", "--abbrev-ref", "HEAD")
	return err
}

func (t *tidier) branches() error {
	refs, err := t.git("for-each-ref", "--format=%(refname:short) %(upstream:track)", "refs/heads")
	if err != nil {
		return err
	}
	for ref := range strings.Lines(refs) {
		name, track, _ := strings.Cut(strings.TrimSpace(ref), " ")
		if name != "main" && (track == "[gone]" || t.merged(name)) {
			if err = t.delete(name); err != nil {
				return err
			}
		} else if n, _ := t.git("rev-list", "--count", name, "--not", "--remotes"); n != "0" {
			t.kept = append(t.kept, fmt.Sprintf("branch %s: %s commits not on GitHub", name, n))
			t.mainUnpushed = t.mainUnpushed || name == "main"
		}
	}
	return nil
}

// delete removes a branch, leaving it first for main when it is checked out.
func (t *tidier) delete(name string) error {
	if name == t.current {
		if t.dirty {
			return nil
		}
		if _, err := t.git("checkout", "main"); err != nil {
			return err
		}
		t.current = "main"
	}
	if _, err := t.git("branch", "-D", name); err != nil {
		return err
	}
	t.removed = append(t.removed, "branch "+name)
	return nil
}

// moveMain moves main up to origin/main unless main holds commits no remote has.
func (t *tidier) moveMain() error {
	if t.mainUnpushed {
		return nil
	}
	before, _ := t.git("rev-parse", "main")
	var err error
	if t.current == "main" {
		_, err = t.git("merge", "--ff-only", "origin/main")
	} else {
		_, err = t.git("branch", "-f", "main", "origin/main")
	}
	if after, _ := t.git("rev-parse", "main"); err == nil && after != before {
		t.removed = append(t.removed, "main moved to origin/main")
	}
	return err
}
