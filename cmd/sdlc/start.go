package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"
)

// Start prints a bead, claims it and makes its branch from origin/main, in
// one call (SPEC.md R27): the five steps a session took to start work. The
// branch is checked out in .claude/worktrees/<branch>, never in the main
// checkout (sdlc-i5kk.3). A branch of that name already there is taken up,
// not made.
type Start struct {
	Bead string `arg:"" help:"The bead to start."`
}

func (s Start) run(ctx context.Context, out io.Writer) error {
	if leftChanges(ctx, ".") {
		return errors.New("not started: the checkout has uncommitted changes or is not a git repo")
	}
	b, err := readBead(ctx, s.Bead)
	if err != nil {
		return err
	}
	if b.Status == statusClosed {
		return fmt.Errorf("not started: %s is closed", b.ID)
	}
	// a branch an earlier start made, whose work did not reach a PR, is
	// taken up again with its commits, and needs nothing from origin
	name, made := roundName(ctx, b)
	base, said := "origin/main", "from origin/main"
	if !made {
		said = "which it already had"
	} else if _, err := command(ctx, "git", "remote", "get-url", "origin"); err != nil {
		base, said = branchMain, "from main; there is no origin to fetch"
	} else if _, err := command(ctx, "git", "fetch", "-q", "origin", "main"); err != nil {
		return err
	}
	// the branch goes in its own worktree, so the main checkout keeps its
	// branch; one already there, as a sweep makes for its builder, is used,
	// and so is the one the branch is already checked out in
	dir, err := worktreeDir(ctx, name)
	if err != nil {
		return err
	}
	if at, err := checkedOut(ctx, name); err != nil {
		return err
	} else if root := filepath.Dir(filepath.Dir(filepath.Dir(dir))); at != "" && sameDir(at, root) {
		return errors.New("not started: the main checkout is on " + name + "; switch it to main first")
	} else if at != "" {
		dir = at
	}
	_, there := os.Lstat(dir)
	if there == nil {
		// a folder that is not a worktree's root would have git switch the
		// checkout above it; edits a builder left there stay for dk
		top, err := command(ctx, "git", "-C", dir, "rev-parse", "--show-toplevel")
		if err != nil || !sameDir(top, dir) {
			return errors.New("not started: " + dir + " is not a worktree")
		}
		if leftChanges(ctx, dir) {
			return errors.New("not started: " + dir + " has uncommitted changes")
		}
	}
	// read before the switch below touches it; what a builder did in a
	// worktree its sweep already marked for it is no session's work
	free := there != nil || marked(ctx, dir, b.ID) || inUse(ctx, dir) == ""
	if err := claim(ctx, b, false); err != nil {
		return fmt.Errorf("not started: %w", err)
	}
	switch {
	case there == nil && made:
		_, err = command(ctx, "git", "-C", dir, "switch", "-q", "-c", name, "--no-track", base)
	case there == nil:
		_, err = command(ctx, "git", "-C", dir, "switch", "-q", name)
	case made:
		_, err = command(ctx, "git", "worktree", "add", "-q", "--no-track", "-b", name, dir, base)
	default:
		_, err = command(ctx, "git", "worktree", "add", "-q", dir, name)
	}
	// a hook may fail after HEAD moved, or refuse the move after git wrote
	// the tree, so where HEAD is, not git's exit, says whether it switched
	if cur, _ := command(ctx, "git", "-C", dir, "branch", "--show-current"); cur != name {
		if there == nil {
			_, _ = command(ctx, "git", "-C", dir, "read-tree", "--reset", "-u", "HEAD")
		} else {
			_, _ = command(ctx, "git", "worktree", "remove", "-f", dir)
		}
		if made {
			_, _ = command(ctx, "git", "branch", "-q", "-D", name)
		}
		// the bead goes back as it was; a claim already this session's is unchanged
		_, _ = command(ctx, "bd", "update", b.ID, "--status", b.Status, "--assignee", b.Assignee)
		return fmt.Errorf("not started: %w", cmp.Or(err, errors.New("git did not switch to "+name)))
	}
	// a worktree a person's session starts in is its, even at a path a
	// sweep once listed, so a sweep's fix leaves it alone; a builder's
	// stays the sweep's
	if os.Getenv("SDLC_HEADLESS") == "" {
		if err := unmarkSwept(dir); err != nil {
			return err
		}
		if builtBy(b.ID) { // a session takes up a bead a builder ran on: a rescue
			rescued(b.ID)
		}
	}
	// a builder's worktree is marked as its, and a person's as no builder's
	markBuilder(ctx, dir, b.ID, free && os.Getenv("SDLC_HEADLESS") != "")
	shown, err := command(ctx, "bd", "show", b.ID)
	if err != nil {
		return err
	}
	return write(out, shown+"\n\nclaimed "+b.ID+"; on branch "+name+", "+said+", in "+dir+"\nMove in: EnterWorktree path="+dir+"\n")
}

// sameDir says whether paths a and b name one directory, through symlinks.
func sameDir(a, b string) bool {
	a, errA := filepath.EvalSymlinks(a)
	b, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && a == b
}

// claim claims b as this actor. A claim a sweep that has ended still holds
// is let go first, and with freeLapsed, which the sweep gives for the
// stalled bead it takes up, any claim that no longer holds (lapsedHold);
// bd refuses, writing nothing, a bead another has claimed.
// Letting go and claiming run under a lock, on the bead as bd has it then,
// so two sweeps that read the same ended claim cannot both take it: the
// second finds the first's live claim (sdlc-i5kk.1).
func claim(ctx context.Context, b bead, freeLapsed bool) error {
	f, err := lock("claim", syscall.LOCK_EX)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	now, err := readBead(ctx, b.ID)
	if err != nil {
		return err
	}
	if deadHold(now) || freeLapsed && lapsedHold(now, time.Now()) {
		if _, err := command(ctx, "bd", "update", b.ID, "--status", "open", "--assignee", "", "--force"); err != nil {
			return err
		}
	}
	_, err = command(ctx, "bd", "update", b.ID, "--claim")
	return err
}

// deadHold says whether b is held by a sweep that has ended: in progress,
// or open with the dead sweep still its assignee, as a builder that gave a
// bead back without clearing it leaves it (sdlc-u2y1); bd refuses to claim
// either until the hold is let go.
func deadHold(b bead) bool {
	return (b.Status == statusInProgress || b.Status == "open") && sweepGone(b.Assignee)
}

// lapsedHold says whether b is in progress under a claim that no longer
// holds (claimLive): a session's whose lease ran out, as a stalled bead's has.
func lapsedHold(b bead, now time.Time) bool {
	return b.Status == statusInProgress && b.Assignee != "" && !claimLive(b, now)
}

// lock takes flock how on name's lock file in the state directory and
// returns the file, whose close, or the process's end, frees it.
func lock(name string, how int) (*os.File, error) {
	path := lockPath(name)
	_ = os.MkdirAll(filepath.Dir(path), 0o755) // OpenFile says why if it failed
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), how); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// roundName is the branch b is started on, and whether it is still to be
// made. A bead reopened after its PR merged or closed gets the next round's
// name, branchName-2, -3 and on, as ship refuses a head whose PR is done
// and the pre-push review keeps its state by branch name (sdlc-v2y3.2);
// prFor and beadPR still find the PR by the bead id. A name with an open
// PR, or with none, is taken up if its branch is here, else made. A gh that
// cannot answer ends the search at the name it reached, as does the ninth
// round: a gh that lists a done PR for every name must not hold the caller.
func roundName(ctx context.Context, b bead) (string, bool) {
	for n := 1; ; n++ {
		name := branchName(b)
		if n > 1 {
			name = fmt.Sprintf("%s-%d", name, n)
		}
		var all []pr
		err := ghJSON(ctx, &all, "pr", "list", "--state", "all", "--head", name, "--json", "number,state")
		open := slices.ContainsFunc(all, func(p pr) bool { return p.State == prOpen })
		if err != nil || open || len(all) == 0 || n == 9 {
			_, err := command(ctx, "git", "rev-parse", "--verify", "-q", "refs/heads/"+name)
			return name, err != nil
		}
	}
}

// branchName is the bead's id and up to four words of its title, lower
// case, letters and digits only, so the banner finds its PR (prFor).
func branchName(b bead) string {
	words := strings.FieldsFunc(strings.ToLower(b.Title), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	return strings.Join(append([]string{b.ID}, words[:min(4, len(words))]...), "-")
}

// startName is the branch sdlc start would put b on, so a sweep's worktree
// is the one its builder's start takes up.
func startName(ctx context.Context, b bead) string {
	name, _ := roundName(ctx, b)
	return name
}

// sdlc start is one of the commands; its place orders --help.
var _ = addCommand(20, "start", "Start work on a bead: print it, claim it and make its branch from origin/main, named <bead>-<up to four words of its title>, in the worktree .claude/worktrees/<branch>, without changing the main checkout's branch. Refuses, changing nothing, with uncommitted changes, a closed bead or one another has claimed.", func() cmd { return &Start{} })

func (s Start) do(ctx context.Context, e env) int {
	return fail(e, s.run(ctx, e.out))
}
