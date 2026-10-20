package main

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
)

// tidier is a tidy in progress: what it has removed and what it kept.
type tidier struct {
	ctx           context.Context
	dir           string
	merged        func(branch string) (heads []string)
	removed, kept []string
	held          []string
	dirty         bool
	current       string
	mainUnpushed  bool
	unattended    bool                     // never switch the checked-out branch
	occupied      func(branch string) bool // a session may be in the worktree on branch
	here          string                   // the worktree tidy runs in
	fetch         bool
}

func (t *tidier) git(args ...string) (string, error) {
	return command(t.ctx, "git", append([]string{"-C", t.dir}, args...)...)
}

// tidy leaves the checkout in dir matching origin/main: it deletes the
// branches whose PR is merged or whose upstream is gone, removes every
// worktree but dir, and moves main up to origin/main. Work not on GitHub
// (changes, a stash, commits no remote has and main lacks) is never touched;
// tidy names it.
// merged gives the head commits of a branch's merged PRs. With no origin
// there is nothing to tidy against; tidy says so and touches nothing.
// It keeps the worktree it runs in, every locked one, and every one occupied
// says a session may be in (nil: none) unless its HEAD has not moved for a
// day. Unattended, it never switches the
// checked-out branch, so a merged branch that is checked out stays. Without
// fetch, it tidies against origin as last fetched.
func tidy(ctx context.Context, dir string, merged func(branch string) []string, unattended bool, occupied func(branch string) bool, fetch bool) (removed, unsaved []string, err error) {
	t := &tidier{ctx: ctx, dir: dir, merged: merged, unattended: unattended, occupied: occupied, fetch: fetch}
	t.here, _ = command(ctx, "git", "rev-parse", "--show-toplevel")
	if _, err := t.git("remote", "get-url", "origin"); err != nil {
		return []string{"nothing: no remote to tidy against"}, nil, nil
	}
	for _, step := range []func() error{t.worktrees, t.changes, t.branches, t.moveMain} {
		if err = step(); err != nil {
			break
		}
	}
	return t.removed, t.kept, err
}

func (t *tidier) worktrees() error {
	if t.fetch {
		if _, err := t.git("fetch", "--prune", "origin"); err != nil {
			return err
		}
	}
	porcelain, err := t.git("worktree", "list", "--porcelain")
	if err != nil {
		return err
	}
	for block := range strings.SplitSeq(porcelain, "\n\n") {
		f := map[string]string{}
		for line := range strings.Lines(block) {
			k, v, _ := strings.Cut(strings.TrimSpace(line), " ")
			f[k] = v
		}
		wt := f["worktree"]
		if wt == "" || wt == t.dir {
			continue
		}
		branch := strings.TrimPrefix(f["branch"], "refs/heads/")
		_, locked := f["locked"]
		inUse := locked || wt == t.here || t.occupied != nil && t.occupied(branch) && !abandoned(t.ctx, wt)
		if dirty, _ := command(t.ctx, "git", "-C", wt, "status", "--porcelain"); dirty != "" {
			t.kept = append(t.kept, "uncommitted changes in worktree "+wt)
			t.held = append(t.held, branch)
			continue
		}
		if n, _ := t.git("rev-list", "--count", f["HEAD"], "--not", "--branches", "--remotes"); n != "0" {
			t.kept = append(t.kept, fmt.Sprintf("worktree %s: %s commits on no branch", wt, n))
			continue
		}
		if inUse {
			t.held = append(t.held, branch)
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
	status, err := t.git("status", "--porcelain", "--untracked-files=no")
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
		var heads []string
		if name != "main" {
			heads = t.merged(name)
		}
		n, _ := t.git("rev-list", "--count", name, "--not", "--remotes")
		if (track == "[gone]" || len(heads) > 0) && (n == "0" || t.shipped(name, heads) || t.inMain(name)) {
			if slices.Contains(t.held, name) {
				continue
			}
			if err = t.delete(name); err != nil {
				return err
			}
		} else if n != "0" {
			t.kept = append(t.kept, fmt.Sprintf("branch %s: %s commits not on GitHub", name, n))
			t.mainUnpushed = t.mainUnpushed || name == "main"
		}
	}
	return nil
}

// shipped reports whether branch's tip is in one of the merged PR heads,
// which a squash merge leaves on no remote.
func (t *tidier) shipped(branch string, heads []string) bool {
	return slices.ContainsFunc(heads, func(h string) bool {
		_, err := t.git("merge-base", "--is-ancestor", branch, h)
		return err == nil
	})
}

// inMain reports whether merging branch into origin/main changes nothing:
// its commits shipped, in its own PR's squash or a later one.
func (t *tidier) inMain(branch string) bool {
	tree, err := t.git("merge-tree", "--write-tree", "origin/main", branch)
	main, _ := t.git("rev-parse", "origin/main^{tree}")
	return err == nil && tree == main
}

// abandoned reports whether the HEAD of the worktree at wt has not moved for
// a day. A worktree loto never stamped fails loto check for good, so a clean
// one no commit or checkout has touched since is let go.
func abandoned(ctx context.Context, wt string) bool {
	log, err := command(ctx, "git", "-C", wt, "rev-parse", "--path-format=absolute", "--git-path", "logs/HEAD")
	if err != nil {
		return false
	}
	fi, err := os.Stat(log)
	return err == nil && time.Since(fi.ModTime()) > 24*time.Hour
}

// delete removes a branch, leaving it first for main when it is checked out
// and someone is there.
func (t *tidier) delete(name string) error {
	if name == t.current {
		if t.dirty || t.unattended {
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
