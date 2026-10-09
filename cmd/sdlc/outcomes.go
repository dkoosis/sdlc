package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

// fixWindow is how long after a merge a fix to the same files counts
// against the review that let it through.
const fixWindow = 14 * 24 * time.Hour

const clean = "clean"

// pr is the part of a PR the engine reads: the metric reads merged ones,
// the banner open ones.
type pr struct {
	Number         int       `json:"number"`
	State          string    `json:"state"`
	Branch         string    `json:"headRefName"`
	Head           string    `json:"headRefOid"`
	Title          string    `json:"title"`
	Draft          bool      `json:"isDraft"`
	MergedAt       time.Time `json:"mergedAt"`
	Files          []file    `json:"files"`
	Checks         []check   `json:"statusCheckRollup"`
	ReviewDecision string    `json:"reviewDecision"`
	Body           string    `json:"body"`
	Comments       []say     `json:"comments"`
	Reviews        []say     `json:"reviews"`
	// Score is snipe's 0-1 risk score for the diff, nil when it gave none,
	// and Unscored is why (score, review.go).
	Score    *float64 `json:"-"`
	Unscored string   `json:"-"`
	// Rating is the rating on the PR's head, "<level>: <why>" (rated,
	// review.go); "" when the head carries none.
	Rating string `json:"-"`
	// Behind is how many commits main has that the head lacks (readPR,
	// merge.go); 0 when the banner lists PRs, which does not ask.
	Behind int `json:"-"`
}

type file struct {
	Path      string `json:"path"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
}

// outcomes is the review metric: for each of the last 50 merged PRs,
// whether a fix commit touched its files within fixWindow. A fixed PR means
// the review brief (AGENTS.md, Review) missed something; the tally is what
// to refine.
func outcomes(ctx context.Context) (string, error) {
	var prs []pr
	raw, err := command(ctx, "gh", "pr", "list", "--state", "merged", "--limit", "50", "--json", "number,title,mergedAt,files")
	if err != nil {
		return "", err
	}
	if err := decode(raw, &prs); err != nil {
		return "", err
	}
	var b strings.Builder
	fixed := 0
	for _, p := range prs {
		by, err := fixAfter(ctx, p)
		if err != nil {
			return "", err
		}
		if by != clean {
			fixed++
		}
		fmt.Fprintf(&b, "#%d %s: %s\n", p.Number, p.Title, by)
	}
	fmt.Fprintf(&b, "fixed after merge: %d of the last %d\n", fixed, len(prs))
	return b.String(), nil
}

// fixAfter is the first fix commit that touched p's files within fixWindow
// of its merge, or "clean".
func fixAfter(ctx context.Context, p pr) (string, error) {
	log, err := command(ctx, "git", "log", "main", "--first-parent", "--format=%x00%h %s", "--name-only",
		"--grep=^fix[(:]", "--since="+p.MergedAt.Format(time.RFC3339), "--until="+p.MergedAt.Add(fixWindow).Format(time.RFC3339))
	if err != nil {
		return "", err
	}
	return fixIn(log, p), nil
}

// fixIn reads git log output where each commit line starts with a NUL and
// its files follow, one per line. A fix that is p's own merge does not
// count.
func fixIn(log string, p pr) string {
	commit := ""
	for line := range strings.SplitSeq(log, "\n") {
		if rest, ok := strings.CutPrefix(line, "\x00"); ok {
			commit = rest
			continue
		}
		if line == "" {
			continue
		}
		if slices.ContainsFunc(p.Files, func(f file) bool { return f.Path == line }) && !strings.Contains(commit, fmt.Sprintf("(#%d)", p.Number)) {
			return "fixed by " + commit
		}
	}
	return clean
}
