package main

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
)

// fixWindow is how long after a merge a fix to its lines counts against it.
const fixWindow = 14 * 24 * time.Hour

const clean = "clean"

// outcomes is the review metric: for each of the last 50 merged PRs, whether
// a fix within fixWindow changed lines it wrote. A fixed PR means the review
// brief (AGENTS.md, Review) missed something; the tally is what to refine.
// Last, each checked bot's pace, from its last recorded quota.
func outcomes(ctx context.Context) (string, error) {
	var prs []pr
	err := ghJSON(ctx, &prs, "pr", "list", "--state", "merged", "--limit", "50", "--json", "number,title,mergedAt,reviews,comments,headRefOid,statusCheckRollup")
	for i := 0; err == nil && i < len(prs); i++ {
		prs[i], err = rating(ctx, prs[i]) // a failed read is not "unrated"
	}
	var fixes []fix
	if err == nil && len(prs) > 0 {
		fixes, err = readFixes(ctx, prs[len(prs)-1].MergedAt)
	}
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString(prLines(prs, fixes))
	b.WriteString(botRates(prs, fixes))
	hs, byID, err := readHandoffs(ctx)
	var all []pr // every merged PR a handoff could name, not only the last 50
	if err == nil {
		err = ghJSON(ctx, &all, "pr", "list", "--state", "merged", "--limit", "500", "--json", "number,mergedAt")
	}
	if err != nil {
		return "", err
	}
	b.WriteString(followed(hs, byID, all, time.Now()))
	for _, line := range paces(time.Now(), true) {
		b.WriteString(line + "\n")
	}
	return b.String(), nil
}

// prLines is a line for each PR: its snipe score and rating level, and
// whether a fix touched its lines later; a dash where it has none. Then,
// for each level, how many of its PRs were fixed later, so dk can tune the
// thresholds (high, medium) from evidence.
func prLines(prs []pr, fixes []fix) string {
	var b strings.Builder
	fixed := 0
	rated, rfixed := map[string]int{}, map[string]int{}
	for _, p := range prs {
		by := fixedBy(p, fixes)
		level, why, _ := strings.Cut(p.Rating, ": ")
		rated[level]++
		if by != clean {
			fixed++
			rfixed[level]++
		}
		s := "-"
		if m := scored.FindStringSubmatch(why); m != nil {
			s = m[1]
		}
		fmt.Fprintf(&b, "#%d %s: %s %s, %s\n", p.Number, p.Title, s, cmp.Or(level, "-"), by)
	}
	fmt.Fprintf(&b, "fixed after merge: %d of the last %d\n", fixed, len(prs))
	for _, level := range slices.Sorted(maps.Keys(rated)) {
		if level != "" {
			fmt.Fprintf(&b, "rated %s: %d of %d fixed later\n", level, rfixed[level], rated[level])
		}
	}
	return b.String()
}

// scored finds the score in a rating's reason (weight, review.go).
var scored = regexp.MustCompile(`snipe scores it (\d+\.\d+)`)

// botRates is, for each bot that reviewed any of prs, how many of those PRs
// were fixed later, and the same for the PRs no bot reviewed, so dk can see
// which bot's reviews hold up. Each line says how many PRs it rests on.
func botRates(prs []pr, fixes []fix) string {
	reviewed, fixed := map[string]int{}, map[string]int{}
	for _, p := range prs {
		name := reviewedBy(p)
		reviewed[name]++
		if fixedBy(p, fixes) != clean {
			fixed[name]++
		}
	}
	var b strings.Builder
	for _, name := range slices.Sorted(maps.Keys(reviewed)) {
		if name != "" {
			fmt.Fprintf(&b, "%s: %d of %d reviewed PRs fixed later\n", name, fixed[name], reviewed[name])
		}
	}
	fmt.Fprintf(&b, "no bot: %d of %d unreviewed PRs fixed later\n", fixed[""], reviewed[""])
	return b.String()
}

// handoff is a handoff comment: when it was written and the step its next:
// line names.
type handoff struct {
	at   time.Time
	next string
}

// readHandoffs reads every handoff in bd, oldest first, and the beads by id.
func readHandoffs(ctx context.Context) ([]handoff, map[string]bead, error) {
	var beads []bead
	if err := bdJSON(ctx, &beads, "list", "--all"); err != nil {
		return nil, nil, err
	}
	byID := make(map[string]bead, len(beads))
	var hs []handoff
	for _, b := range beads {
		byID[b.ID] = b
		if b.Comments == 0 {
			continue
		}
		var cs []comment
		if err := bdJSON(ctx, &cs, "comments", b.ID); err != nil {
			return nil, nil, err
		}
		for _, c := range cs {
			if at, err := time.Parse(time.RFC3339, c.CreatedAt); err == nil && strings.HasPrefix(c.Text, "handoff:") {
				_, next := cutNext(c.Text)
				hs = append(hs, handoff{at: at, next: next})
			}
		}
	}
	slices.SortFunc(hs, func(a, b handoff) int { return a.at.Compare(b.at) })
	return hs, byID, nil
}

// prNums finds the PR numbers a next: line names, as "#50" or "PRs 54, 52
// and 53"; beadIDs finds its bead ids, whole ("sdlc-vsq.33") or short
// ("vsq.33"), which steps resolves against the beads it knows.
var (
	prNums  = regexp.MustCompile(`#(\d+)|\bPRs? ((?:\d+(?:,? (?:and )?)?)+)`)
	beadIDs = regexp.MustCompile(`\b(?:[a-z]+-)?[a-z0-9]{3}(?:\.\d+)*\b`)
	digits  = regexp.MustCompile(`\d+`)
)

// steps is the PR numbers and bead ids a next: line names, among the beads
// known. A short id is tried under each prefix the beads use.
func steps(next string, byID map[string]bead) (prs []string, beads []string) {
	for _, m := range prNums.FindAllStringSubmatch(next, -1) {
		prs = append(prs, digits.FindAllString(m[1]+m[2], -1)...)
	}
	var prefixes []string
	for id := range byID {
		if p, _, ok := strings.Cut(id, "-"); ok && !slices.Contains(prefixes, p) {
			prefixes = append(prefixes, p)
		}
	}
	for _, id := range beadIDs.FindAllString(next, -1) {
		if _, ok := byID[id]; ok {
			beads = append(beads, id)
			continue
		}
		for _, p := range prefixes {
			if _, ok := byID[p+"-"+id]; ok {
				beads = append(beads, p+"-"+id)
			}
		}
	}
	return prs, beads
}

// followed is the North Star's first measure, as near as bd and GitHub can
// get it: for each handoff, whether the session after it took the step its
// next: line named. The window runs to the next handoff, or to now. The
// step counts as taken when a bead it names was closed or touched in the
// window, or a PR it names merged then. A next: that names no bead or PR
// is not scored; the tally says how many.
func followed(hs []handoff, byID map[string]bead, prs []pr, now time.Time) string {
	var b strings.Builder
	taken, scored := 0, 0
	for i, h := range hs {
		end := now
		if i+1 < len(hs) {
			end = hs[i+1].at
		}
		in := func(s string) bool {
			t, err := time.Parse(time.RFC3339, s)
			return err == nil && t.After(h.at) && !t.After(end)
		}
		nums, ids := steps(h.next, byID)
		verdict := "not taken"
		for _, n := range nums {
			for _, p := range prs {
				if fmt.Sprint(p.Number) == n && p.MergedAt.After(h.at) && !p.MergedAt.After(end) {
					verdict = "taken"
				}
			}
		}
		for _, id := range ids {
			if in(byID[id].ClosedAt) || in(byID[id].UpdatedAt) {
				verdict = "taken"
			}
		}
		if len(nums)+len(ids) == 0 {
			verdict = "no step named"
		} else {
			scored++
			if verdict == "taken" {
				taken++
			}
		}
		fmt.Fprintf(&b, "%s next: %s: %s\n", h.at.Local().Format("01-02"), h.next, verdict)
	}
	fmt.Fprintf(&b, "proposed step taken: %d of %d scored, %d named no step\n", taken, scored, len(hs)-scored)
	return b.String()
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
