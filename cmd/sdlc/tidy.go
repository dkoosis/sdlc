package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// tidier is a tidy in progress: what it has removed and what it kept.
type tidier struct {
	ctx           context.Context //nolint:containedctx // a tidy run is one short-lived value; its ctx cancels every git call it makes
	dir           string
	prs           func(branch, state string) (heads []string, err error)
	removed, kept []string
	held          []string
	dirty         bool
	current       string
	mainUnpushed  bool
	unattended    bool                         // never switch the checked-out branch
	unforced      bool                         // remove a worktree only as git allows, with no --force
	refused       [][2]string                  // each worktree git would not remove unforced, and why
	occupied      func(wt, branch string) bool // a session may be in worktree wt, on branch
	guessed       bool                         // occupied is a guess, not asked of a done worktree
	closed        func(branch string) bool     // the bead the branch is named for is closed (nil: none)
	here          string                       // the worktree tidy runs in
	fetch         bool
	dry           bool // say what would go, and change nothing
}

func (t *tidier) git(args ...string) (string, error) {
	return command(t.ctx, "git", append([]string{"-C", t.dir}, args...)...)
}

// tidy leaves the checkout in dir matching origin/main: it deletes the
// branches whose PR is merged or whose upstream is gone, removes every
// worktree but dir, and moves main up to origin/main. Work not on GitHub
// (changes, a stash, commits no remote has and main lacks) is never lost;
// tidy names it. prs gives the head commits of a branch's PRs in a state
// (merged, closed, open). A worktree under .claude/worktrees whose PR merged
// or closed, with none open, goes even with uncommitted changes, which tidy
// first saves to refs/wip/<branch>. With no origin
// there is nothing to tidy against; tidy says so and touches nothing.
// It keeps the worktree it runs in, one on a branch with no commit of its own, every one locked by a live process or for
// no named one (lockLive), and every one not done that occupied says a
// session may be in (nil: none): a done worktree goes on that fact, whatever
// occupied would guess. Unattended, it never switches the
// checked-out branch, so a merged branch that is checked out stays. Without
// fetch, it tidies against origin as last fetched.
func tidy(ctx context.Context, dir string, prs func(branch, state string) ([]string, error), unattended bool, occupied func(wt, branch string) bool, fetch bool, closed func(branch string) bool) (removed, unsaved []string, err error) {
	t := &tidier{ctx: ctx, dir: dir, prs: prs, unattended: unattended, occupied: occupied, guessed: true, fetch: fetch, closed: closed}
	t.here, _ = repoRoot(ctx)
	remotes, rerr := t.git("remote")
	if rerr != nil {
		return nil, nil, rerr
	}
	if !slices.Contains(strings.Fields(remotes), "origin") {
		return []string{"nothing: no remote to tidy against"}, nil, nil
	}
	return t.run()
}

// run tidies t.dir, whose origin is known to exist.
func (t *tidier) run() (removed, unsaved []string, err error) {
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
	// a worktree whose folder is gone holds no work: git forgets it
	if _, err := t.git("worktree", "prune"); err != nil {
		return err
	}
	porcelain, err := t.git("worktree", "list", "--porcelain")
	if err != nil {
		return err
	}
	for _, w := range worktrees(porcelain) {
		wt, branch, reason, locked := w.path, w.branch, w.reason, w.locked
		if wt == t.dir {
			continue
		}
		if _, err := os.Stat(wt); errors.Is(err, fs.ErrNotExist) {
			// a locked worktree whose folder is gone holds no work and no live
			// session, but prune skips it: unlock it, then forget it. One whose
			// parent folder is gone too may sit on a volume not mounted: leave it.
			if _, perr := os.Stat(filepath.Dir(wt)); perr == nil {
				_, _ = t.git("worktree", "unlock", wt)
				_, _ = t.git("worktree", "prune")
			}
			continue
		}
		inUse := locked && lockLive(reason) || wt == t.here
		finished := !inUse && t.done(wt, branch)
		inUse = inUse || (!finished || !t.guessed) && t.occupied != nil && t.occupied(wt, branch)
		unstarted := !inUse && t.unstarted(wt, branch)
		inUse = inUse || unstarted
		// a worktree tidy cannot read may hold work: keep it (NFR-12)
		dirty, err := command(t.ctx, "git", "-C", wt, "status", "--porcelain")
		if err != nil {
			t.kept = append(t.kept, fmt.Sprintf("worktree %s: %v", wt, err))
			t.held = append(t.held, branch)
			continue
		}
		if dirty != "" && !inUse && finished {
			if err = t.saveWIP(wt, branch); err != nil {
				t.kept = append(t.kept, fmt.Sprintf("worktree %s: %v", wt, err))
				t.held = append(t.held, branch)
				continue
			}
			dirty = ""
		}
		if dirty != "" {
			t.kept = append(t.kept, "uncommitted changes in worktree "+wt)
			t.held = append(t.held, branch)
			continue
		}
		if n, _ := t.git("rev-list", "--count", w.head, "--not", "--branches", "--remotes"); n != "0" {
			t.kept = append(t.kept, fmt.Sprintf("worktree %s: %s commits on no branch", wt, n))
			continue
		}
		if inUse {
			if unstarted {
				t.kept = append(t.kept, fmt.Sprintf("worktree %s: branch %s has no commit of its own, and its bead is not known to be closed", wt, branch))
			}
			t.held = append(t.held, branch)
			continue
		}
		if t.dry {
			t.removed = append(t.removed, "worktree "+wt)
			continue
		}
		if t.unforced {
			// no one is there to ask: without --force, git refuses a worktree
			// with an uncommitted or untracked file, or a lock, and it stays
			if _, err = t.git("worktree", "remove", wt); err != nil {
				t.refused = append(t.refused, [2]string{wt, lastLine("", err)})
				t.held = append(t.held, branch)
				continue
			}
		} else if _, err = t.git("worktree", "remove", "--force", "--force", wt); err != nil {
			return err
		}
		t.removed = append(t.removed, "worktree "+wt)
	}
	return nil
}

// unstarted reports whether wt's branch has no commit beyond origin/main and
// no merged or closed PR: nothing has shipped from it, and its owner may have
// just begun.
func (t *tidier) unstarted(wt, branch string) bool {
	n, err := t.git("rev-list", "--count", branch, "--not", "origin/main")
	return branch != "" && err == nil && n == "0" && !t.done(wt, branch) && !t.beadClosed(branch)
}

// beadClosed reports whether the bead branch is named for, <prefix>-<id>-…,
// is closed: nothing more is coming from a branch with no commit.
func (t *tidier) beadClosed(branch string) bool {
	return t.closed != nil && t.closed(branch)
}

// branchBeadClosed reads branch's bead from bd in dir: the first two
// dash-separated words of the name.
func branchBeadClosed(ctx context.Context, dir, branch string) bool {
	f := strings.SplitN(branch, "-", 3)
	if len(f) < 3 {
		return false
	}
	var bs []bead
	return bdJSON(ctx, &bs, "-C", dir, "show", f[0]+"-"+f[1]) == nil && len(bs) == 1 && bs[0].Status == statusClosed
}

// lockLive reports whether a worktree lock may belong to a running process.
// A reason that names one, "(pid N" as Claude Code and sdlc write it, is
// stale only once no process has that pid. Any other lock, with no reason or
// one tidy cannot read, is live. The start time in Claude Code's reason is
// not compared with the process's: it is written in UTC and ps prints local
// time, and a reused pid reading live is the safe side.
func lockLive(reason string) bool {
	pid, ok := lockPid(reason)
	return !ok || alive(pid)
}

// lockPid is the pid a lock reason names, "(pid N", if it names one.
func lockPid(reason string) (int, bool) {
	_, rest, ok := strings.Cut(reason, "(pid ")
	if !ok {
		return 0, false
	}
	num, _, _ := strings.Cut(rest, ")")
	num, _, _ = strings.Cut(num, " ")
	pid, err := strconv.Atoi(num)
	return pid, err == nil && pid > 0
}

// alive reports whether a process has pid.
func alive(pid int) bool { return !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) }

// done reports whether wt is one of sdlc's worktrees and its branch has a
// merged or closed PR that holds its tip, and no open one. A PR query that
// fails says not done.
func (t *tidier) done(wt, branch string) bool {
	if branch == "" || filepath.Dir(wt) != filepath.Join(t.dir, ".claude", "worktrees") {
		return false
	}
	open, err := t.prs(branch, "open")
	if err != nil || len(open) > 0 {
		return false
	}
	merged, merr := t.prs(branch, "merged")
	closed, cerr := t.prs(branch, "closed")
	return merr == nil && cerr == nil && t.shipped(branch, append(merged, closed...))
}

// saveWIP saves worktree wt's uncommitted changes, untracked files too, as a
// stash commit at refs/wip/<branch>, which outlives the worktree. An earlier
// save there stays reachable, as a parent of the new one. A nested repo,
// new or committed, which a stash holds only as a pointer, is not saved:
// the tree stays, and so does its index.
func (t *tidier) saveWIP(wt, branch string) (err error) {
	if t.dry {
		t.removed = append(t.removed, fmt.Sprintf("changes in worktree %s, saved to refs/wip/%s", wt, branch))
		return nil
	}
	index, err := command(t.ctx, "git", "-C", wt, "write-tree")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_, _ = command(t.ctx, "git", "-C", wt, "read-tree", index)
		}
	}()
	if _, err = command(t.ctx, "git", "-C", wt, "add", "-A"); err != nil {
		return err
	}
	if stage, err := command(t.ctx, "git", "-C", wt, "ls-files", "--stage"); err != nil || strings.HasPrefix(stage, "160000 ") || strings.Contains(stage, "\n160000 ") {
		return errors.New("a nested repo a save would not hold")
	}
	sha, err := command(t.ctx, "git", "-C", wt, "stash", "create")
	if err != nil {
		return err
	}
	ref := "refs/wip/" + branch
	if prev, err := t.git("rev-parse", "-q", "--verify", ref); err == nil {
		if sha, err = t.git("commit-tree", sha+"^{tree}", "-p", sha, "-p", prev, "-m", "wip "+branch); err != nil {
			return err
		}
	}
	_, err = t.git("update-ref", ref, sha)
	if err == nil {
		t.removed = append(t.removed, fmt.Sprintf("changes in worktree %s, saved to refs/wip/%s", wt, branch))
	}
	return err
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
	lines := slices.Collect(strings.Lines(refs))
	// each branch's merged PRs, a round trip each, so they are read side by side
	heads := make([][]string, len(lines))
	var wg sync.WaitGroup
	for i, ref := range lines {
		if name, _, _ := strings.Cut(strings.TrimSpace(ref), " "); name != branchMain {
			wg.Go(func() { heads[i], _ = t.prs(name, "merged") })
		}
	}
	wg.Wait()
	main, _ := t.git("rev-parse", "origin/main^{tree}")
	trees, _ := t.git("worktree", "list", "--porcelain")
	for i, ref := range lines {
		name, track, _ := strings.Cut(strings.TrimSpace(ref), " ")
		n, _ := t.git("rev-list", "--count", name, "--not", "--remotes")
		if strings.HasPrefix(name, "worktree-agent-") && n == "0" && !slices.Contains(t.held, name) && !strings.Contains(trees+"\n", "branch refs/heads/"+name+"\n") {
			// an agent's branch with nothing beyond origin/main and no worktree
			if _, err := t.git("merge-base", "--is-ancestor", name, "origin/main"); err == nil {
				if err := t.delete(name); err != nil {
					return err
				}
				continue
			}
		}
		if n == "0" && len(heads[i]) == 0 && t.beadClosed(name) && !slices.Contains(t.held, name) {
			// no commit of its own and its bead closed: nothing is coming from it
			if _, err := t.git("merge-base", "--is-ancestor", name, "origin/main"); err == nil {
				if err := t.delete(name); err != nil {
					return err
				}
				continue
			}
		}
		if (track == "[gone]" || len(heads[i]) > 0) && (n == "0" || t.shipped(name, heads[i]) || t.inMain(name, main)) {
			if slices.Contains(t.held, name) {
				continue
			}
			if err := t.delete(name); err != nil {
				return err
			}
		} else if n != "0" {
			t.kept = append(t.kept, fmt.Sprintf("branch %s: %s commits not on GitHub", name, n))
			t.mainUnpushed = t.mainUnpushed || name == branchMain
		}
	}
	return nil
}

// shipped reports whether branch's tip is in one of the merged PR heads,
// which a squash merge leaves on no remote. A head made on GitHub, such as
// an update-branch merge, was never fetched; tidy fetches it.
func (t *tidier) shipped(branch string, heads []string) bool {
	return slices.ContainsFunc(heads, func(h string) bool {
		if _, err := t.git("cat-file", "-e", h+"^{commit}"); err != nil && t.fetch {
			_, _ = t.git("fetch", "-q", "origin", h)
		}
		_, err := t.git("merge-base", "--is-ancestor", branch, h)
		return err == nil
	})
}

// inMain reports whether merging branch into origin/main, whose tree is
// main, changes nothing: its commits shipped, in its own PR's squash or a
// later one.
func (t *tidier) inMain(branch, main string) bool {
	tree, err := t.git("merge-tree", "--write-tree", "origin/main", branch)
	return err == nil && tree == main
}

// delete removes a branch, leaving it first for main when it is checked out
// and someone is there.
func (t *tidier) delete(name string) error {
	if t.dry {
		if name != t.current || !t.dirty && !t.unattended {
			t.removed = append(t.removed, "branch "+name)
		}
		return nil
	}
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
	if t.mainUnpushed || t.dry {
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

// cleanUp runs, where loto is installed, loto doctor -repair, then tidy on
// the checkout, and returns what they removed and the work kept that is not
// on GitHub. The repair goes first, so a dead session's stale lock does not
// read as a peer. A done worktree (tidier.done) goes, its changes saved,
// without asking loto. Of the rest: while loto shows another session holding
// the repo, tidy keeps every worktree and the checked-out branch, as the peer
// may be in one. Otherwise it keeps each worktree loto check --worktree says
// a live session is in, or cannot place, and a subagent's (branch
// worktree-agent-*) touched in the last day: no record names a subagent's
// path, so loto cannot see it. With loto missing, or a check that errors, it
// keeps the worktree and says why.
func cleanUp(ctx context.Context, unattended, fetch bool) (removed, unsaved []string, err error) {
	common, err := commonDir(ctx)
	if err != nil {
		return nil, nil, err
	}
	_, lerr := exec.LookPath("loto")
	var peer string
	var held []string // worktrees kept because loto cannot say they are free
	var rerr error
	if lerr == nil {
		repair, err := exec.CommandContext(ctx, "loto", "doctor", "-repair").CombinedOutput()
		if err != nil {
			msg := oneLine(string(repair))
			rerr = fmt.Errorf("loto doctor -repair: %w %s", err, msg)
		} else {
			removed = doctorRemoved(string(repair))
		}
		status, serr := command(ctx, "loto", "status")
		if serr != nil {
			return removed, nil, errors.Join(rerr, fmt.Errorf("tidy refused: loto status: %w", serr))
		}
		if h := otherHolder(status); h != "" {
			peer = "no unfinished worktree: loto shows another session holding the repo: " + h
		}
	}
	tidied, unsaved, err := tidy(ctx, filepath.Dir(common), func(b, state string) ([]string, error) {
		heads, err := command(ctx, "gh", "pr", "list", "--head", b, "--state", state, "--json", "headRefOid", "--jq", ".[].headRefOid")
		return strings.Fields(heads), err
	}, unattended || peer != "", func(wt, branch string) bool {
		if lerr != nil {
			if len(held) == 0 {
				held = append(held, "every unfinished worktree: loto is missing")
			}
			return true
		}
		if peer != "" {
			return true
		}
		name := cmp.Or(branch, wt)
		if strings.HasPrefix(branch, "worktree-agent-") && !idle(ctx, wt) {
			held = append(held, fmt.Sprintf("worktree %s: a subagent's, touched in the last day", name))
			return true
		}
		if _, err := command(ctx, "loto", "check", "--worktree", wt); err != nil {
			held = append(held, fmt.Sprintf("worktree %s: %v", name, err))
			return true
		}
		return false
	}, fetch, func(b string) bool { return branchBeadClosed(ctx, filepath.Dir(common), b) })
	removed = append(removed, tidied...)
	unsaved = append(unsaved, held...)
	if peer != "" {
		removed = append(removed, peer)
	}
	return removed, unsaved, errors.Join(err, rerr)
}

// idle reports whether no git command has touched worktree wt's index in
// the last day.
func idle(ctx context.Context, wt string) bool {
	index, err := command(ctx, "git", "-C", wt, "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err != nil {
		return false
	}
	fi, err := os.Stat(index)
	return err == nil && fi != nil && time.Since(fi.ModTime()) > 24*time.Hour
}

// doctorRemoved names each lock and worktree stamp loto doctor -repair
// reclaimed, read from the report it prints: a stale lock row is reclaimed
// when the report says repaired, a stale stamp only when it says the stamps
// were repaired too.
func doctorRemoved(report string) []string {
	var locks, stamps []string
	var repaired, stampsRepaired bool
	for line := range strings.SplitSeq(report, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		switch f[1] {
		case "stale":
			if p, ok := between(line, " target=", " owner="); ok {
				locks = append(locks, "lock "+p)
			}
		case "stale_worktree_stamp":
			if p, ok := between(line, " old=", " locks="); ok {
				stamps = append(stamps, "stamp "+p)
			}
		case "repaired":
			repaired = true
		case "repaired-worktree-stamps":
			stampsRepaired = true
		}
	}
	if !repaired {
		return nil
	}
	if !stampsRepaired {
		stamps = nil
	}
	return append(locks, stamps...)
}

// between is the part of line after from and before the last to: loto
// prints paths unquoted, so a path may hold spaces.
func between(line, from, to string) (string, bool) {
	_, rest, ok := strings.Cut(line, from)
	if i := strings.LastIndex(rest, to); ok && i > 0 {
		return rest[:i], true
	}
	return "", false
}

// otherHolder is the first lock or claim in loto status held by another
// session, or "" when there is none.
func otherHolder(status string) string {
	for line := range strings.Lines(status) {
		f := strings.Fields(line)
		if slices.ContainsFunc(f, func(s string) bool { return strings.HasPrefix(s, "owner=") }) && !slices.Contains(f, "self=true") {
			return strings.Join(f[1:min(3, len(f))], " ")
		}
	}
	return ""
}
