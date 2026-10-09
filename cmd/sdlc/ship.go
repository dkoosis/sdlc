package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
)

// Ship pushes the branch and opens its PR from its bead (SPEC.md, R15).
// Run again on a branch whose PR is open, it pushes and, given a body,
// checks it and replaces the PR's.
type Ship struct {
	Closes []string `required:"" help:"The beads the PR closes, or none."`
	Title  string   `required:"" help:"The PR's title: the bead's title behind its type, as in 'feat: …'."`
}

func (s Ship) run(ctx context.Context, in io.Reader, out io.Writer) error {
	var titleErr error
	if fault := titleFault(s.Title); fault != "" {
		titleErr = errors.New("not shipped: the title is not in the house style: " + fault)
	}
	branch, err := command(ctx, "git", "branch", "--show-current")
	if err != nil {
		return err
	}
	if branch == "main" || branch == "" {
		return errors.New("not shipped: ship from the work's branch, not main")
	}
	var closes []bead
	if !slices.Equal(s.Closes, []string{"none"}) {
		if err := bdJSON(ctx, &closes, append([]string{"show"}, s.Closes...)...); err != nil {
			return err
		}
	}
	var open []pr
	raw, err := command(ctx, "gh", "pr", "list", "--head", branch, "--state", "open", "--json", "number")
	if err == nil {
		err = decode(raw, &open)
	}
	if err != nil {
		return err
	}
	text, err := io.ReadAll(in)
	if err != nil {
		return fmt.Errorf("read the PR body from stdin: %w", err)
	}
	var body string
	if len(open) == 0 || strings.TrimSpace(string(text)) != "" {
		body, err = prBody(string(text), closes)
	}
	if err = errors.Join(titleErr, err); err != nil {
		return err
	}
	if _, err := command(ctx, "git", "push", "-u", "origin", branch); err != nil {
		return err
	}
	var said string
	switch {
	case len(open) == 0:
		url, err := command(ctx, "gh", "pr", "create", "--head", branch, "--title", s.Title, "--body", body)
		if err != nil {
			return err
		}
		said = url + "\n"
	case body != "":
		n := fmt.Sprint(open[0].Number)
		if _, err := command(ctx, "gh", "pr", "edit", n, "--body", body); err != nil {
			return err
		}
		said = fmt.Sprintf("pushed %s to #%s and replaced its body\n", branch, n)
	default:
		said = fmt.Sprintf("pushed %s to #%d\n", branch, open[0].Number)
	}
	rateHead(ctx, branch)
	return write(out, said)
}

// rateHead rates the PR of branch at the head just pushed, and writes the
// rating on it (rated). While GitHub still shows the old head, its files
// are the old diff, so the PR is left for its next reader to rate: the
// banner, merge or the sweep. So is a PR that cannot be read.
func rateHead(ctx context.Context, branch string) {
	var p pr
	raw, err := command(ctx, "gh", "pr", "view", branch, "--json", prFields)
	if head, _ := command(ctx, "git", "rev-parse", "HEAD"); err == nil && decode(raw, &p) == nil && p.Head == head {
		rated(ctx, p)
	}
}

// prBody is the PR's body: what the session wrote, then a Closes line for
// each bead. It refuses a body that lacks one of a bead's acceptance clauses
// (one a line) word for word, so the PR reads without its bead, or one of
// the template's lines. It names every fault, one a line, so one run tells
// the writer all of them. It is the one check of a PR's shape: the guard
// sends gh pr create here.
func prBody(text string, closes []bead) (string, error) {
	var faults []error
	for _, want := range []string{"## Goal\n", "North Star measure:", "## What\n", "Not:", "## Acceptance Criteria\n", "- ["} {
		if !strings.Contains("\n"+text, "\n"+want) {
			faults = append(faults, fmt.Errorf("not shipped: the body lacks the line %q of skills/pr/assets/template.md; write it with /sdlc:pr", strings.TrimSpace(want)))
		}
	}
	var b strings.Builder
	b.WriteString(strings.TrimSpace(text) + "\n")
	for i, c := range closes {
		for clause := range strings.SplitSeq(c.Acceptance, "\n") {
			clause = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(clause), "- "))
			if !strings.Contains(text, clause) {
				faults = append(faults, fmt.Errorf("not shipped: the body lacks an acceptance clause of %s, word for word: %s", c.ID, clause))
			}
		}
		if i == 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "Closes: %s\n", c.ID)
	}
	if len(faults) > 0 {
		return "", errors.Join(faults...)
	}
	return b.String(), nil
}
