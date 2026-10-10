package main

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// fixWindow is how long after a merge a fix to its lines counts against it.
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

// outcomes is the review metric: for each of the last 50 merged PRs, whether
// a fix within fixWindow changed lines it wrote. A fixed PR means the review
// brief (AGENTS.md, Review) missed something; the tally is what to refine.
func outcomes(ctx context.Context) (string, error) {
	var prs []pr
	err := ghJSON(ctx, &prs, "pr", "list", "--state", "merged", "--limit", "50", "--json", "number,title,mergedAt")
	var fixes []fix
	if err == nil && len(prs) > 0 {
		fixes, err = readFixes(ctx, prs[len(prs)-1].MergedAt)
	}
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fixed := 0
	for _, p := range prs {
		by := fixedBy(p, fixes)
		if by != clean {
			fixed++
		}
		fmt.Fprintf(&b, "#%d %s: %s\n", p.Number, p.Title, by)
	}
	fmt.Fprintf(&b, "fixed after merge: %d of the last %d\n", fixed, len(prs))
	return b.String(), nil
}

// fix is a fix commit on main: its hash and subject, when it landed, and
// the PRs that wrote the lines it changed or removed, each as "(#N)".
type fix struct {
	line  string
	at    time.Time
	wrote []string
}

// readFixes reads the fix commits on main since a time, each with the PRs
// that wrote the lines it changed or removed, by blame at its parent.
func readFixes(ctx context.Context, since time.Time) ([]fix, error) {
	log, err := command(ctx, "git", "log", "main", "--first-parent", "--format=%cI %h %s", "--grep=^fix[(:]", "--since="+since.Format(time.RFC3339))
	if err != nil {
		return nil, err
	}
	var fixes []fix
	for line := range strings.Lines(log) {
		date, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
		hash, _, _ := strings.Cut(rest, " ")
		at, _ := time.Parse(time.RFC3339, date)
		f := fix{line: rest, at: at}
		diff, err := command(ctx, "git", "diff", "-U0", "--no-renames", hash+"^", hash)
		for path, ranges := range changed(diff) {
			var blame string
			if err == nil {
				blame, err = command(ctx, "git", append(append([]string{"blame", "--porcelain"}, ranges...), hash+"^", "--", path)...)
			}
			for _, m := range wroteBy.FindAllStringSubmatch(blame, -1) {
				f.wrote = append(f.wrote, m[1])
			}
		}
		if err != nil {
			return nil, err
		}
		fixes = append(fixes, f)
	}
	return fixes, nil
}

// changed is, for each file a diff -U0 changes, the -L ranges of the old
// lines it changed or removed; a hunk that only adds lines has none.
func changed(diff string) map[string][]string {
	out, path := map[string][]string{}, ""
	for line := range strings.Lines(diff) {
		if p, ok := strings.CutPrefix(line, "--- a/"); ok {
			path = strings.TrimSpace(p)
		}
		start, n := 0, 1 // "@@ -14 +14 @@" is one line
		_, _ = fmt.Sscanf(line, "@@ -%d,%d", &start, &n)
		if start > 0 && n > 0 {
			out[path] = append(out[path], "-L", fmt.Sprintf("%d,%d", start, start+n-1))
		}
	}
	return out
}

// wroteBy finds, in git blame --porcelain, the "(#N)" that ends the summary
// of each merge commit that wrote a line.
var wroteBy = regexp.MustCompile(`(?m)^summary .*(\(#\d+\))$`)

// fixedBy is the first fix within fixWindow after p merged that changed
// lines p wrote, or "clean". fixes are newest first, as git log gives them.
func fixedBy(p pr, fixes []fix) string {
	for _, f := range slices.Backward(fixes) {
		if f.at.After(p.MergedAt) && !f.at.After(p.MergedAt.Add(fixWindow)) && slices.Contains(f.wrote, fmt.Sprintf("(#%d)", p.Number)) {
			return "fixed by " + f.line
		}
	}
	return clean
}
