package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// outcomes is the review metric: for each reviewer, on the last ownWindow
// PRs it reviewed and split by how it was invoked, its addressed findings,
// their cost and its escape ratio (addressed); then, over the last 50 merged
// PRs, the escapes on PRs no one reviewed and the rework rate by rating:
// whether a revert or a bug fix that blames it came within escapeWindow. A
// fix is a merged PR titled fix: … or one that closed a bug bead. Last, a
// line for each North Star measure (starLines).
func outcomes(ctx context.Context) (string, error) {
	var prs []pr
	if err := ghJSON(ctx, &prs, "pr", "list", "--state", "merged", "--limit", "50", "--json", "number,title,mergedAt,body,reviews,comments,headRefOid,statusCheckRollup"); err != nil {
		return "", err
	}
	if err := inParallel(len(prs), func(i int) (err error) {
		prs[i], err = rating(ctx, prs[i])
		return err // a failed read is not "unrated"
	}); err != nil {
		return "", err
	}
	const allFields = "number,title,mergedAt,body,reviews,comments,headRefName"
	var all []pr // every merged PR a fix could name, not only the last 50
	if err := ghJSON(ctx, &all, "pr", "list", "--state", "merged", "--limit", "500", "--json", allFields); err != nil {
		return "", err
	}
	// gh lists by creation, so the 500 may end inside the windows: those
	// merged in each are read by merge date, as mergedPRs reads its 14 days,
	// one search a window, as a search returns 1000 at most
	now := time.Now()
	day := func(d int) string { return now.AddDate(0, 0, -d).UTC().Format(time.DateOnly) }
	var cut []string
	for _, merged := range []string{"merged:>=" + day(30), "merged:" + day(60) + ".." + day(30)} {
		var windows []pr
		if err := ghJSON(ctx, &windows, "pr", "list", "--state", "merged", "--search", merged, "--limit", "1000", "--json", allFields); err != nil {
			return "", err
		}
		if len(windows) == 1000 {
			cut = append(cut, merged)
		}
		for ip := range windows {
			if p := &windows[ip]; !slices.ContainsFunc(all, func(q pr) bool { return q.Number == p.Number }) {
				all = append(all, *p)
			}
		}
	}
	beads, err := allBeads(ctx)
	if err != nil {
		return "", err
	}
	byID := indexBeads(beads)
	var recent []pr // the North Star's two 30-day windows
	for ip := range all {
		p := &all[ip]
		if now.Sub(p.MergedAt) < 60*24*time.Hour {
			recent = append(recent, *p)
		}
	}
	read := prs // the last 50 and each reviewer's own window
	for _, ps := range lastReviewed(all, nil) {
		for ip := range ps {
			p := &ps[ip]
			if !slices.ContainsFunc(read, func(q pr) bool { return q.Number == p.Number }) {
				read = append(read, *p)
			}
		}
	}
	fixes, err := readFixes(ctx, bugFixes(all, append(recent, read...), byID))
	if err != nil {
		return "", err
	}
	log, err := command(ctx, "git", "log", branchMain, "--first-parent", "--format=%H%x1f%cI%x1f%s%x1f%b%x1e")
	if err != nil {
		return "", err
	}
	remarks, commits, err := readFindings(ctx, read)
	if err != nil {
		return "", err
	}
	own := lastReviewed(all, remarks) // again, so dk's inline findings count, on the PRs read
	es := blamed(all, fixes)          // escaped and reworked count only those on the PRs they are given
	var b strings.Builder
	for _, c := range cut {
		b.WriteString("the North Star's PRs " + c + " stop at GitHub's 1000 a search: the rework window may be short\n")
	}
	undone := reverts(log, all)
	rework := reworked(prs, undone, es)
	b.WriteString(prLines(prs, rework))
	b.WriteString(costLines(prs))
	b.WriteString(addressed(own, all, remarks, commits, es))
	b.WriteString(noReviewer(prs, remarks, es))
	b.WriteString(simplified(all))
	b.WriteString(stoppedCost())
	b.WriteString(triageRuns())
	var closed []bead
	if err := bdJSON(ctx, &closed, "list", "--status", "closed", "--closed-after", now.AddDate(0, 0, -60).Format(time.RFC3339), "--limit", "0"); err != nil {
		return "", err
	}
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	ss := readSessions(transcripts(os.Getenv("HOME"), dir), now)
	b.WriteString(starLines(
		valueMeasure(ss, closed, now),
		reworkMeasure(recent, reworked(recent, undone, es), now),
		asksMeasure(ss, now),
		sizeMeasure(ctx, now),
	))
	return b.String(), nil
}

// prLines is a line for each PR: its snipe score and rating level, and
// what reworked it (reworked); a dash where it has none. Then, for each
// level, how many of its PRs were reworked, so dk can tune the line
// thresholds (small, large) from evidence.
func prLines(prs []pr, rework map[int]string) string {
	var b strings.Builder
	rated, redone := map[string]int{}, map[string]int{}
	for ip := range prs {
		p := &prs[ip]
		level, why, _ := strings.Cut(p.Rating, ": ")
		rated[level]++
		by, ok := rework[p.Number]
		if ok {
			redone[level]++
		}
		s := "-"
		if m := scored.FindStringSubmatch(why); m != nil {
			s = m[1]
		}
		fmt.Fprintf(&b, "#%d %s: %s %s, %s\n", p.Number, p.Title, s, cmp.Or(level, "-"), cmp.Or(by, "clean"))
	}
	fmt.Fprintf(&b, "reworked within %d days: %d of the last %d\n", int(escapeWindow.Hours()/24), len(rework), len(prs))
	for _, level := range slices.Sorted(maps.Keys(rated)) {
		if level != "" {
			fmt.Fprintf(&b, "rated %s: %d of %d reworked\n", level, redone[level], rated[level])
		}
	}
	return b.String()
}

// scored finds the score in a rating's reason (weight, rating.go).
var scored = regexp.MustCompile(`snipe scores it (\d+\.\d+)`)

// undo is a revert: the PR it reverts, what reverted it and when.
type undo struct {
	pr int
	by string
	at time.Time
}

// reverts is each revert: a merged PR among all titled "Revert" whose body
// names the PR it reverts ("Reverts o/r#N", GitHub's revert button), and a
// commit on main, as git log gives them in log ("%H\x1f%cI\x1f%s\x1f%b"
// each, ended by \x1e), that git revert made ("This reverts commit <hash>")
// of a PR's merge commit.
func reverts(log string, all []pr) []undo {
	var out []undo
	for ip := range all {
		p := &all[ip]
		if m := revertsPR.FindStringSubmatch(p.Body); m != nil && strings.HasPrefix(p.Title, "Revert") {
			n, _ := strconv.Atoi(m[1])
			out = append(out, undo{n, fmt.Sprintf("#%d", p.Number), p.MergedAt})
		}
	}
	type commit struct{ hash, at, subject, body string }
	var commits []commit
	merged := map[string]int{} // a merge commit's hash to its PR
	for rec := range strings.SplitSeq(log, "\x1e") {
		f := strings.SplitN(strings.TrimSpace(rec), "\x1f", 4)
		if len(f) < 4 {
			continue
		}
		c := commit{f[0], f[1], f[2], f[3]}
		commits = append(commits, c)
		if m := mergedAs.FindStringSubmatch(c.subject); m != nil {
			merged[c.hash], _ = strconv.Atoi(m[1])
		}
	}
	for _, c := range commits {
		m := revertsCommit.FindStringSubmatch(c.body)
		if len(m) < 2 || merged[m[1]] == 0 {
			continue
		}
		by := c.hash[:min(7, len(c.hash))]
		if n := merged[c.hash]; n != 0 {
			by = fmt.Sprintf("#%d", n)
		}
		at, _ := time.Parse(time.RFC3339, c.at)
		out = append(out, undo{merged[m[1]], by, at})
	}
	return out
}

var (
	revertsPR     = regexp.MustCompile(`Reverts [^\s#]+#(\d+)`)
	revertsCommit = regexp.MustCompile(`This reverts commit ([0-9a-f]+)`)
)

// reworked is, for each of prs reworked within escapeWindow of its merge,
// what reworked it: "reverted by" its revert, or else "fixed by" the first
// bug fix that blames it (es). A PR reverted and fixed is reworked once; a
// PR outside prs is not counted.
func reworked(prs []pr, undone []undo, es []escape) map[int]string {
	out := map[int]string{}
	for _, e := range slices.Backward(es) {
		if slices.ContainsFunc(prs, func(p pr) bool { return p.Number == e.pr }) {
			out[e.pr] = fmt.Sprintf("fixed by #%d", e.fix)
		}
	}
	for ip := range prs {
		p := &prs[ip]
		for _, u := range undone {
			if u.pr == p.Number && u.at.After(p.MergedAt) && u.at.Sub(p.MergedAt) <= escapeWindow {
				out[p.Number] = "reverted by " + u.by
			}
		}
	}
	return out
}

// inParallel runs f for each i below n, at most 8 at a time, since each is
// a gh round trip, and is the error of the lowest i that failed.
func inParallel(n int, f func(i int) error) error {
	errs, slots := make([]error, n), make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			slots <- struct{}{}
			errs[i] = f(i)
			<-slots
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// costLines is what the last prs cost per merged bead, and how many beads
// they closed. The source is the runs file (record): a bead's cost is the sum
// of every builder run for it, builds and rebuilds by its id and fix rounds by
// pr-N for the PR that closed it, each with the review cost it carried. A bead
// with no run (built in a session) is left out of the cost, and the line says
// how many beads it covers.
func costLines(prs []pr) string {
	bead := map[string]string{} // run name -> merged bead
	merged := map[string]bool{}
	for ip := range prs {
		p := &prs[ip]
		ids := closes(p.Body)
		for _, id := range ids {
			merged[id] = true
			bead[id] = id
		}
		if len(ids) > 0 {
			bead[fmt.Sprintf("pr-%d", p.Number)] = ids[0]
		}
	}
	cost := map[string]float64{} // merged bead -> sum of its runs
	data, _ := os.ReadFile(runsFile())
	for line := range strings.Lines(string(data)) {
		var r runRecord
		if json.Unmarshal([]byte(line), &r) == nil && bead[r.Bead] != "" {
			cost[bead[r.Bead]] += r.Cost
		}
	}
	out := fmt.Sprintf("merged beads: %d, closed by the last %d merged PRs\n", len(merged), len(prs))
	if len(cost) == 0 {
		return out + "build plus review cost per merged bead: no data, no sweep log\n"
	}
	var spent float64
	for _, c := range cost {
		spent += c
	}
	return out + fmt.Sprintf("build plus review cost per merged bead: $%.2f, over the %d of %d with a sweep log\n", spent/float64(len(cost)), len(cost), len(merged))
}
