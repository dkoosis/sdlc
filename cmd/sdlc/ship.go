package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
)

// Ship pushes the branch and opens its PR from its bead (SPEC.md, R15).
// Run again on a branch whose PR is open, it only pushes.
type Ship struct {
	Closes []string `required:"" help:"The beads the PR closes, or none."`
	Title  string   `required:"" help:"The PR's title: the bead's title behind its type, as in 'feat: …'."`
}

func (s Ship) run(ctx context.Context, in io.Reader, out io.Writer) error {
	if fault := titleFault(s.Title); fault != "" {
		return errors.New("not shipped: the title is not in the house style: " + fault)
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
	if _, err := command(ctx, "git", "push", "-u", "origin", branch); err != nil {
		return err
	}
	var open []pr
	raw, err := command(ctx, "gh", "pr", "list", "--head", branch, "--state", "open", "--json", "number")
	if err == nil {
		err = decode(raw, &open)
	}
	if err != nil {
		return err
	}
	if len(open) > 0 {
		if err := write(out, fmt.Sprintf("pushed %s to #%d\n", branch, open[0].Number)); err != nil {
			return err
		}
		return Review{PR: open[0].Number}.run(ctx, out)
	}
	text, err := io.ReadAll(in)
	if err != nil {
		return fmt.Errorf("read the PR body from stdin: %w", err)
	}
	url, err := command(ctx, "gh", "pr", "create", "--head", branch, "--title", s.Title, "--body", prBody(string(text), closes))
	if err != nil {
		return err
	}
	if err := write(out, url+"\n"); err != nil {
		return err
	}
	n, err := strconv.Atoi(url[strings.LastIndex(url, "/")+1:])
	if err != nil {
		return fmt.Errorf("the PR is open, but its number is not in %q: %w", url, err)
	}
	return Review{PR: n}.run(ctx, out)
}

// prBody is the PR's body: what the session wrote, then each closed bead's
// Story and Acceptance Criteria, so the PR reads without its bead.
func prBody(text string, closes []bead) string {
	var b strings.Builder
	b.WriteString(strings.TrimSpace(text))
	for _, c := range closes {
		fmt.Fprintf(&b, "\n\n---\n\n%s\n\n## Acceptance criteria\n\n%s\n\nCloses: %s", strings.TrimSpace(c.Description), strings.TrimSpace(c.Acceptance), c.ID)
	}
	return strings.TrimSpace(b.String()) + "\n"
}
