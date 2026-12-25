package main

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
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
// line for each North Star measure (starLines). With readings, it is only
// each North Star reading over the last 30 days, one a line (readingLines);
// with attention too, only dk's two attention readings, read from
// transcripts and closed beads with no PR read from GitHub, which in a large
// repo ran past sdlc health's 3 minutes (sdlc-lwz0).
func outcomes(ctx context.Context, readings, attention bool) (string, error) {
	if readings && attention {
		now := time.Now()
		ss, closed, earlier, err := attentionInputs(ctx, now)
		if err != nil {
			return "", err
		}
		value, asks := valueMeasure(ss, closed, earlier, now), asksMeasure(ss, earlier, now)
		return readingLines(now.Format(time.DateOnly), value.unread()[0], asks.unread()[0]), nil
	}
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
	now := time.Now()
	var recent, read []pr
	all, es, cut, err := mergedEscapes(ctx, func(all []pr) []pr {
		for ip := range all { // the North Star's two 30-day windows
			if p := &all[ip]; now.Sub(p.MergedAt) < 60*24*time.Hour {
				recent = append(recent, *p)
			}
		}
		read = prs // the last 50 and each reviewer's own window
		for _, ps := range lastReviewed(all, nil) {
			for ip := range ps {
				if p := &ps[ip]; !slices.ContainsFunc(read, func(q pr) bool { return q.Number == p.Number }) {
					read = append(read, *p)
				}
			}
		}
		return append(slices.Clone(recent), read...)
	})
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
	var b strings.Builder
	for _, c := range cut {
		b.WriteString("the North Star's PRs " + c + " stop at GitHub's 1000 a search: the rework window may be short\n")
	}
	undone := reverts(log, all)
	rework := reworked(prs, undone, es)
	beads, err := allBeads(ctx)
	if err != nil {
		return "", err
	}
	fixed := corrected(prs, beads)
	b.WriteString(prLines(prs, rework))
	b.WriteString(landsLine(prs, rework, fixed))
	b.WriteString(costLines(prs))
	b.WriteString(addressed(own, all, remarks, commits, es))
	b.WriteString(noReviewer(prs, remarks, es))
	b.WriteString(stoppedCost())
	b.WriteString(rescueLine(beads, now))
	b.WriteString(triageRuns())
	ss, closed, earlier, err := attentionInputs(ctx, now)
	if err != nil {
		return "", err
	}
	ms, err := merges(ctx, now)
	if err != nil {
		return "", err
	}
	delivery := deliveryMeasure(ms, earlier, now)
	value, asks := valueMeasure(ss, closed, earlier, now), asksMeasure(ss, earlier, now)
	if readings {
		vs := value.unread()
		rescue, _, _, _ := rescueReading(records(), beads, now)
		rs := slices.Concat(delivery.unread(), vs[:1], asks.unread(), []starReading{vs[1], landsReading(prs, rework, fixed), rescue})
		return readingLines(now.Format(time.DateOnly), rs...), nil
	}
	b.WriteString(starLines(
		delivery,
		value,
		landsMeasure(recent, reworked(recent, undone, es), corrected(recent, beads), now),
		asks,
	))
	b.WriteString(costliest(ss, closed, now))
	return b.String(), nil
}

// attentionInputs is what dk's attention readings read: this repo's
// sessions, the beads closed in the 60 days before now and the readings
// sdlc health kept.
func attentionInputs(ctx context.Context, now time.Time) (sessions, []bead, []ledgerReading, error) {
	var closed []bead
	if err := bdJSON(ctx, &closed, "list", "--status", "closed", "--closed-after", now.AddDate(0, 0, -60).Format(time.RFC3339), "--limit", "0"); err != nil {
		return sessions{}, nil, nil, err
	}
	dir, err := repoRoot(ctx) // a folder below the top names no transcripts
	if err != nil {
		return sessions{}, nil, nil, err
	}
	return readSessions(now, repoTranscripts(os.Getenv("HOME"), dir)...), closed, keptReadings(ctx), nil
}

// keptReadings is the readings sdlc health kept in its ledger for this
// repo, by its main checkout's path, as health names it; none when the
// ledger cannot be read.
func keptReadings(ctx context.Context) []ledgerReading {
	common, err := commonDir(ctx)
	if err != nil {
		return nil
	}
	ledger, _ := readLedger()
	return ledger[realDir(filepath.Dir(common))]
}

// reworkGate is the most of the last 50 merged PRs that may be reworked
// while a new reviewer or check may still be added (AGENTS.md, Review).
const reworkGate = 4

// shippedBy finds, in a PR's body, the release of sdlc that shipped it, as
// ship writes it in the Pre-push review section.
var shippedBy = regexp.MustCompile(`(?m)^shipped by dk-sdlc (r\d+)-`)

// prLines is a line for each PR: its rating level,
// what reworked it (reworked), a dash where it has none, and the release of
// sdlc that shipped it, when its body names one (shippedBy). Then the count
// reworked, the verdict of the gate on new reviewers (reworkGate) and, for each
// level, how many of its PRs were reworked, so dk can tune the line
// thresholds (small, large) from evidence.
func prLines(prs []pr, rework map[int]string) string {
	var b strings.Builder
	rated, redone := map[string]int{}, map[string]int{}
	for ip := range prs {
		p := &prs[ip]
		level, _, _ := strings.Cut(p.Rating, ": ")
		rated[level]++
		by, ok := rework[p.Number]
		if ok {
			redone[level]++
		}
		by = cmp.Or(by, "clean")
		if m := shippedBy.FindStringSubmatch(p.Body); m != nil {
			by += ", dk-sdlc " + m[1]
		}
		fmt.Fprintf(&b, "#%d %s: %s, %s\n", p.Number, p.Title, cmp.Or(level, "-"), by)
	}
	fmt.Fprintf(&b, "reworked within %d days: %d of the last %d", int(escapeWindow.Hours()/24), len(rework), len(prs))
	if len(prs) > 0 {
		fmt.Fprintf(&b, " (%d%%)", len(rework)*100/len(prs))
	}
	b.WriteString("\n")
	gate := "open"
	if len(rework) > reworkGate {
		gate = "closed"
	}
	fmt.Fprintf(&b, "new-reviewer gate: %s (%d of %d reworked, limit %d)\n", gate, len(rework), len(prs), reworkGate)
	for _, level := range slices.Sorted(maps.Keys(rated)) {
		if level != "" {
			fmt.Fprintf(&b, "rated %s: %d of %d reworked\n", level, redone[level], rated[level])
		}
	}
	return b.String()
}

// correctionLabel marks the bead a session files when dk says merged work
// is wrong or not what he meant; its goal quotes him and its metadata
// corrects names the PR, as "#N", "N" or the PR's URL (sdlc-4o2t.1).
const correctionLabel = "dk-correction"

var correctsPR = regexp.MustCompile(`(?:^#?|/pull/)(\d+)$`)

// corrected is each of prs a correction from dk names after its merge: a
// bead labelled correctionLabel, filed after the PR merged, whose
// metadata corrects names it.
func corrected(prs []pr, beads []bead) map[int]string {
	out := map[int]string{}
	for ib := range beads {
		b := &beads[ib]
		v, ok := b.Metadata["corrects"]
		if !ok || !slices.Contains(b.Labels, correctionLabel) {
			continue
		}
		m := correctsPR.FindStringSubmatch(strings.TrimSpace(fmt.Sprint(v)))
		at, err := time.Parse(time.RFC3339, b.CreatedAt)
		if m == nil || err != nil {
			continue
		}
		n, _ := strconv.Atoi(m[1])
		for ip := range prs {
			if p := &prs[ip]; p.Number == n && at.After(p.MergedAt) {
				out[n] = "corrected in " + b.ID
			}
		}
	}
	return out
}

// missed is how many of prs were reworked or corrected, each PR once.
func missed(prs []pr, rework, corrected map[int]string) int {
	n := 0
	for ip := range prs {
		_, r := rework[prs[ip].Number]
		_, c := corrected[prs[ip].Number]
		if r || c {
			n++
		}
	}
	return n
}

// landsReading is the North Star's lands as meant: the share, in percent,
// of prs (the last 50 merged) that neither rework nor corrected names.
func landsReading(prs []pr, rework, corrected map[int]string) starReading {
	r := starReading{name: "lands as meant (%)", why: "no merged PR", direction: dirUp, source: "gh merged PRs, git log and bd " + correctionLabel + " beads"}
	if len(prs) > 0 {
		r.value = strconv.Itoa((len(prs) - missed(prs, rework, corrected)) * 100 / len(prs))
	}
	return r
}

// landsLine is landsReading as --outcomes prints it, with both halves'
// counts.
func landsLine(prs []pr, rework, corrected map[int]string) string {
	r := landsReading(prs, rework, corrected)
	if r.value == "" {
		return "lands as meant: " + r.why + "\n"
	}
	return fmt.Sprintf("lands as meant: %d of the last %d (%s%%): %d reworked, %d corrected by dk\n",
		len(prs)-missed(prs, rework, corrected), len(prs), r.value, len(rework), len(corrected))
}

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
	for _, r := range runs() {
		if bead[r.Bead] != "" {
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
