package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode"
)

// Start prints a bead, claims it and makes its branch from origin/main, in
// one call (SPEC.md R27): the five steps a session took to start work. A
// branch of that name already there is switched to, not made.
type Start struct {
	Bead string `arg:"" help:"The bead to start."`
}

func (s Start) run(ctx context.Context, out io.Writer) error {
	dirty, err := command(ctx, "git", "status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return err
	}
	if dirty != "" {
		return errors.New("not started: the checkout has uncommitted changes")
	}
	var bs []bead
	if err := bdJSON(ctx, &bs, "show", s.Bead); err != nil {
		return err
	}
	if len(bs) == 0 {
		return fmt.Errorf("not started: bd has no bead %s", s.Bead)
	}
	b := bs[0]
	if b.Status == "closed" {
		return fmt.Errorf("not started: %s is closed", b.ID)
	}
	base, said := "origin/main", "from origin/main"
	if _, err := command(ctx, "git", "remote", "get-url", "origin"); err != nil {
		base, said = "main", "from main; there is no origin to fetch"
	} else if _, err := command(ctx, "git", "fetch", "-q", "origin", "main"); err != nil {
		return err
	}
	back := []string{"switch", "-q"}
	if cur, err := command(ctx, "git", "branch", "--show-current"); err != nil {
		return err
	} else if cur != "" {
		back = append(back, cur)
	} else if head, err := command(ctx, "git", "rev-parse", "HEAD"); err != nil {
		return err
	} else { // a detached HEAD goes back to its commit
		back = append(back, "--detach", head)
	}
	name := branchName(b)
	// a branch an earlier start made, whose work did not reach a PR, is
	// taken up again with its commits
	_, err = command(ctx, "git", "rev-parse", "--verify", "-q", "refs/heads/"+name)
	made := err != nil
	if made {
		_, err = command(ctx, "git", "switch", "-q", "-c", name, "--no-track", base)
	} else {
		_, err = command(ctx, "git", "switch", "-q", name)
		said = "which it already had"
	}
	if err != nil {
		// git writes the branch's tree before the HEAD move a hook (loto's)
		// may refuse; put HEAD's back, and drop a ref the refused -c wrote,
		// as the sweep does
		_, _ = command(ctx, "git", "read-tree", "--reset", "-u", "HEAD")
		if made {
			_, _ = command(ctx, "git", "branch", "-q", "-D", name)
		}
		return fmt.Errorf("not started: %w", err)
	}
	// bd refuses, writing nothing, a bead another has claimed; then the
	// checkout goes back where it was, without a branch start made
	if _, err := command(ctx, "bd", "update", b.ID, "--claim"); err != nil {
		if _, berr := command(ctx, "git", back...); berr != nil {
			_, _ = command(ctx, "git", "read-tree", "--reset", "-u", "HEAD")
			return fmt.Errorf("not started: %w; the switch back was refused too, so the checkout is on %s: %w", err, name, berr)
		}
		if made {
			_, _ = command(ctx, "git", "branch", "-q", "-D", name)
		}
		return fmt.Errorf("not started: %w", err)
	}
	shown, err := command(ctx, "bd", "show", b.ID)
	if err != nil {
		return err
	}
	return write(out, shown+"\n\nclaimed "+b.ID+"; on branch "+name+", "+said+"\n")
}

// branchName is the bead's id and up to four words of its title, lower
// case, letters and digits only, so the banner finds its PR (prFor).
func branchName(b bead) string {
	words := strings.FieldsFunc(strings.ToLower(b.Title), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	return strings.Join(append([]string{b.ID}, words[:min(4, len(words))]...), "-")
}
