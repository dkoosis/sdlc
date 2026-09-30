package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// reviewer is a bot that reviews a PR: how it is summoned, and what one
// review costs dk. A summon "comment:<text>" is posted on the PR;
// "reviewer:<handle>" is added as a GitHub reviewer.
type reviewer struct {
	name, summon, cost string
}

// reviewers is the one table of who reviews at each path, in order of
// preference: the first that can be summoned reviews. dk merges on the dk
// path. Edit here to bench a bot or change what it costs (epic sdloop-i5o).
var reviewers = map[string][]reviewer{
	light:  {cubic},
	deep:   {surmado, codex, cubic},
	dkPath: {surmado, codex, cubic},
}

var (
	cubic   = reviewer{"cubic", "comment:@cubic-dev-ai review this PR", "free"}
	codex   = reviewer{"codex", "comment:@codex review", "free within a shared weekly quota"}
	surmado = reviewer{"surmado", "comment:/rerun-review", "1 of dk's 100 credits a month"}
)

var errNoReviewer = errors.New("no reviewer could be summoned")

// summon asks the first available reviewer for path to review pr, and says
// who it got and what that costs. A reviewer that cannot be summoned is
// reported and the next tried.
func summon(ctx context.Context, path, pr string) (string, error) {
	var b strings.Builder
	for _, r := range reviewers[path] {
		kind, what, _ := strings.Cut(r.summon, ":")
		var err error
		switch kind {
		case "comment":
			_, err = command(ctx, "gh", "pr", "comment", pr, "--body", what)
		case "reviewer":
			_, err = command(ctx, "gh", "pr", "edit", pr, "--add-reviewer", strings.TrimPrefix(what, "@"))
		default:
			return "", fmt.Errorf("%w: %s has an unknown summon %q", errNoReviewer, r.name, r.summon)
		}
		if err != nil {
			fmt.Fprintf(&b, "%s unavailable: %v\n", r.name, err)
			continue
		}
		fmt.Fprintf(&b, "summoned %s (%s)\n", r.name, r.cost)
		return b.String(), nil
	}
	return b.String(), fmt.Errorf("%w for the %s path", errNoReviewer, path)
}

// reviewerLine says who would review at path and what it costs.
func reviewerLine(path string) string {
	names := make([]string, 0, len(reviewers[path]))
	for i, r := range reviewers[path] {
		s := r.name + " (" + r.cost + ")"
		if i > 0 {
			s = "else " + s
		}
		names = append(names, s)
	}
	line := "reviewer: " + strings.Join(names, ", ")
	if path == dkPath {
		line += "; dk merges"
	}
	return line
}
