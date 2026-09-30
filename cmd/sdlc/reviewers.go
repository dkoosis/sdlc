package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
)

// reviewer is one row of reviewers.tsv: a bot, the paths it serves, how it
// is summoned, and the date it is benched until ("-" for available).
type reviewer struct {
	name, summon, benched string
	paths                 []string
}

var errNoReviewer = errors.New("no reviewer could be summoned")

// loadReviewers reads reviewers.tsv at the repo root, in file order, which
// is dk's order of preference.
func loadReviewers(root string) ([]reviewer, error) {
	b, err := os.ReadFile(root + "/reviewers.tsv")
	if err != nil {
		return nil, fmt.Errorf("reviewers: %w", err)
	}
	var rs []reviewer
	for line := range strings.SplitSeq(string(b), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != 4 {
			return nil, fmt.Errorf("reviewers.tsv: %w: want 4 tab-separated fields, got %q", errNoReviewer, line)
		}
		rs = append(rs, reviewer{name: f[0], paths: strings.Split(f[1], ","), summon: f[2], benched: f[3]})
	}
	return rs, nil
}

// available is the reviewers serving path that are not benched today.
func available(rs []reviewer, path string, today string) []reviewer {
	var out []reviewer
	for _, r := range rs {
		if slices.Contains(r.paths, path) && (r.benched == "-" || r.benched < today) {
			out = append(out, r)
		}
	}
	return out
}

// reviewerLine says who would review at path, in order.
func reviewerLine(rs []reviewer, path string) string {
	avail := available(rs, path, time.Now().Format(time.DateOnly))
	names := make([]string, 0, len(avail))
	for _, r := range avail {
		names = append(names, r.name)
	}
	line := "reviewer: " + strings.Join(names, ", else ")
	if len(names) == 0 {
		line = "reviewer: none available (reviewers.tsv)"
	}
	if path == dkPath {
		line += "; dk merges"
	}
	return line
}

// summon asks the first available reviewer for path to review pr. One that
// cannot be summoned is reported and the next tried.
func summon(ctx context.Context, rs []reviewer, path, pr string) (string, error) {
	var b strings.Builder
	for _, r := range available(rs, path, time.Now().Format(time.DateOnly)) {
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
		fmt.Fprintf(&b, "summoned %s\n", r.name)
		return b.String(), nil
	}
	return b.String(), fmt.Errorf("%w for the %s path", errNoReviewer, path)
}
