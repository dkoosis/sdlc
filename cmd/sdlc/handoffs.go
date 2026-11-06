package main

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// handoff is a handoff comment: when it was written and the step its next:
// line names.
type handoff struct {
	at   time.Time
	next string
}

// readHandoffs reads every handoff in bd, oldest first, and the beads by id,
// from one bd export: a line per bead, its comments with it.
func readHandoffs(ctx context.Context) ([]handoff, map[string]bead, error) {
	raw, err := command(ctx, "bd", "export")
	if err != nil {
		return nil, nil, err
	}
	byID := map[string]bead{}
	var hs []handoff
	for line := range strings.Lines(raw) {
		var b struct {
			bead
			Notes []comment `json:"comments"`
		}
		if err := decode(line, &b); err != nil {
			return nil, nil, fmt.Errorf("bd export: %w", err)
		}
		byID[b.ID] = b.bead
		for _, c := range b.Notes {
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
			for ip := range prs {
				p := &prs[ip]
				if strconv.Itoa(p.Number) == n && p.MergedAt.After(h.at) && !p.MergedAt.After(end) {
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
