package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// outcomes is the review metric: each reviewer's addressed findings and
// their cost, over the last ownWindow PRs it reviewed; and over the last 50
// merged PRs, its escape ratio and the rework rate by rating: whether a revert or a bug fix that blames
// it came within escapeWindow. A fix is a merged PR titled fix: … or one
// that closed a bug bead. Then each handoff, and
// then each checked bot's pace, from its last recorded quota; last, a line
// for each North Star measure (starLines).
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
	var all []pr // every merged PR a fix or a handoff could name, not only the last 50
	if err := ghJSON(ctx, &all, "pr", "list", "--state", "merged", "--limit", "500", "--json", "number,title,mergedAt,body,reviews,comments,headRefName"); err != nil {
		return "", err
	}
	hs, byID, err := readHandoffs(ctx)
	if err != nil {
		return "", err
	}
	now := time.Now()
	var recent []pr // the North Star's two 30-day windows
	for _, p := range all {
		if now.Sub(p.MergedAt) < 60*24*time.Hour {
			recent = append(recent, p)
		}
	}
	wide, err := readFixes(ctx, bugFixes(all, append(recent, prs...), byID))
	if err != nil {
		return "", err
	}
	narrow := bugFixes(all, prs, byID)
	fixes := slices.DeleteFunc(slices.Clone(wide), func(f fix) bool {
		return !slices.ContainsFunc(narrow, func(p pr) bool { return p.Number == f.number })
	})
	log, err := command(ctx, "git", "log", "main", "--first-parent", "--format=%H%x1f%cI%x1f%s%x1f%b%x1e")
	if err != nil {
		return "", err
	}
	read := prs
	for _, ps := range lastReviewed(all, nil) {
		for _, p := range ps {
			if !slices.ContainsFunc(read, func(q pr) bool { return q.Number == p.Number }) {
				read = append(read, p)
			}
		}
	}
	remarks, commits, err := readFindings(ctx, read)
	if err != nil {
		return "", err
	}
	own := lastReviewed(all, remarks) // again, so dk's inline findings count, on the PRs read
	t := count(prs, all, remarks, commits)
	es := blamed(all, fixes) // escaped and reworked count only those on prs
	var b strings.Builder
	undone := reverts(log, all)
	rework := reworked(prs, undone, es)
	b.WriteString(prLines(prs, rework))
	b.WriteString(costLines(prs))
	b.WriteString(shapeLines(prs, rework, byID))
	b.WriteString(addressed(own, all, remarks, commits))
	b.WriteString(codexTrial(own, all, remarks, commits))
	b.WriteString(escaped(prs, remarks, t.done, es))
	b.WriteString(paired(prs, commits))
	b.WriteString(simplified(all))
	b.WriteString(stoppedCost())
	b.WriteString(followed(hs, byID, all, now))
	for _, line := range paces(now, true) {
		b.WriteString(line + "\n")
	}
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
		rightWork(ss, all, closed, now),
		reworkMeasure(recent, reworked(recent, undone, blamed(all, wide)), now),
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
	for _, p := range prs {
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

// shapeLines is the rework rate of PRs that closed a bead of shape 2 apart
// from every other PR, one that closes no bead included.
func shapeLines(prs []pr, rework map[int]string, byID map[string]bead) string {
	var redone, total [2]int // [0] new-shape, [1] older
	for _, p := range prs {
		g := 1
		for _, id := range closes(p.Body) {
			if fmt.Sprint(byID[id].Metadata["shape"]) == "2" {
				g = 0
			}
		}
		total[g]++
		if _, ok := rework[p.Number]; ok {
			redone[g]++
		}
	}
	return fmt.Sprintf("rework rate, new-shape beads: %d of %d\nrework rate, older beads: %d of %d\n", redone[0], total[0], redone[1], total[1])
}

// scored finds the score in a rating's reason (weight, review.go).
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
	for _, p := range all {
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
			merged[c.hash], _ = strconv.Atoi(strings.Trim(m[1], "(#)"))
		}
	}
	for _, c := range commits {
		m := revertsCommit.FindStringSubmatch(c.body)
		if m == nil || merged[m[1]] == 0 {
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
	for _, p := range prs {
		for _, u := range undone {
			if u.pr == p.Number && u.at.After(p.MergedAt) && u.at.Sub(p.MergedAt) <= escapeWindow {
				out[p.Number] = "reverted by " + u.by
			}
		}
	}
	return out
}

// remark is an inline review comment on a PR, as gh api pulls/N/comments
// gives it: a finding, or with ReplyTo, a reply in a finding's thread. Line
// is where it was left, which a later commit may have moved.
type remark struct {
	ID      int       `json:"id"`
	ReplyTo int       `json:"in_reply_to_id"`
	Path    string    `json:"path"`
	Line    int       `json:"original_line"`
	Body    string    `json:"body"`
	At      time.Time `json:"created_at"`
	User    struct {
		Login string `json:"login"`
	} `json:"user"`
}

// change is a commit on a PR: when it was authored, and its diff.
type change struct {
	at   time.Time
	diff string
}

// reviewer is who left r (author).
func (r remark) reviewer() string {
	return author(r.User.Login, r.Body)
}

// readFindings reads each PR's inline review comments and, on a PR with a
// finding, the PR's commits authored after its first finding, each with
// its diff. The PR's commits are read as they were merged, by author date:
// a rebase rewrites them and the commit a finding was left on, but keeps
// when each was authored, so a finding's own commit is never counted as a
// change after it.
func readFindings(ctx context.Context, prs []pr) (map[int][]remark, map[int][]change, error) {
	rs, cs := make([][]remark, len(prs)), make([][]change, len(prs))
	if err := inParallel(len(prs), func(i int) (err error) {
		rs[i], cs[i], err = readPRFindings(ctx, prs[i])
		return err
	}); err != nil {
		return nil, nil, err
	}
	remarks, commits := map[int][]remark{}, map[int][]change{}
	for i, p := range prs {
		remarks[p.Number], commits[p.Number] = rs[i], cs[i]
	}
	return remarks, commits, nil
}

// readPRFindings is readFindings for PR p. agy's paired read, in p's body,
// counts as a finding: its findings are no remarks.
func readPRFindings(ctx context.Context, p pr) (remarks []remark, commits []change, err error) {
	n := p.Number
	var pages [][]remark
	if err := ghJSON(ctx, &pages, "api", "--paginate", "--slurp", fmt.Sprintf("repos/{owner}/{repo}/pulls/%d/comments", n)); err != nil {
		return nil, nil, err
	}
	first, _ := pairedAt(p.Body)
	for _, page := range pages {
		remarks = append(remarks, page...)
		for _, r := range page {
			if r.ReplyTo == 0 && (first.IsZero() || r.At.Before(first)) {
				first = r.At
			}
		}
	}
	if first.IsZero() {
		return remarks, nil, nil
	}
	var listed [][]struct {
		SHA    string `json:"sha"`
		Commit struct {
			Author struct {
				Date time.Time `json:"date"`
			} `json:"author"`
		} `json:"commit"`
	}
	if err := ghJSON(ctx, &listed, "api", "--paginate", "--slurp", fmt.Sprintf("repos/{owner}/{repo}/pulls/%d/commits", n)); err != nil {
		return nil, nil, err
	}
	for _, page := range listed {
		for _, c := range page {
			if !c.Commit.Author.Date.After(first) {
				continue
			}
			diff, err := command(ctx, "gh", "api", "-H", "Accept: application/vnd.github.diff", "repos/{owner}/{repo}/commits/"+c.SHA)
			if err != nil {
				return nil, nil, err
			}
			commits = append(commits, change{c.Commit.Author.Date, diff})
		}
	}
	return remarks, commits, nil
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

// prePush finds, in a PR body's Pre-push review section (Ship.review), for
// each mode the branch's reads ran in: the model, whether it read in a scratch
// copy, its cost and findings, how many were fixed and declined, and how many
// have a failing test.
var prePush = regexp.MustCompile(`(?m)^\w+(` + regexp.QuoteMeta(proofMark) + `)?, \$(\d+\.\d+): (\d+) findings, (\d+) fixed, (\d+) declined(?:, (\d+) with a failing test)?`)

// prePushName is what --outcomes calls the pre-push review, and proofReader
// the one read in a scratch copy, measured apart so the trial can be set beside
// the read-only read (nug 97e81be04e06).
const (
	prePushName = "pre-push"
	proofReader = prePushName + proofMark
)

// prePushBy is who wrote the line of the Pre-push review section in m, a match
// of prePush.
func prePushBy(m []string) string {
	if m[1] != "" {
		return proofReader
	}
	return prePushName
}

// simplifyLine finds, in a PR body's Simplify section (simplifySection),
// each read's model, cost and suggestions. A line with no model, from
// before the trial on two models, is haiku's; agy's gives no cost.
var simplifyLine = regexp.MustCompile(`(?m)^simplify(?: (\w+))?, (?:\$(\d+\.\d+)|not priced): (\d+) suggestions`)

// piCost finds what pi's review cost, in its summary (postReview).
var piCost = regexp.MustCompile(`(?m)^cost \$(\d+\.\d+)$`)

// notPriced is what a reader with no dollars to report shows for its cost.
const notPriced = "not priced"

// pairedHead finds, in a PR body's Pre-push review section (pairedSection),
// when agy's paired read was read; pairedFinding each of its findings: how it
// stands to Claude's read, its severity, file, line and title.
var (
	pairedHead    = regexp.MustCompile(`(?m)^` + agy.name + ` \S+, read (\S+): \d+ findings.*\n?`)
	pairedFinding = regexp.MustCompile(`(?m)^- ` + agy.name + ` (only|also|unpaired) (P\d) (.+?):(\d+) (.*)\n?`)
)

// pairedAt is when agy's paired read in body was read, if body holds one.
func pairedAt(body string) (time.Time, bool) {
	m := pairedHead.FindStringSubmatch(body)
	if m == nil {
		return time.Time{}, false
	}
	at, err := time.Parse(time.RFC3339, m[1])
	return at, err == nil
}

// pairedLines is agy's paired read as body holds it, a line each and ending in
// a newline, or "" when it holds none.
func pairedLines(body string) string {
	head := pairedHead.FindString(body)
	if head == "" {
		return ""
	}
	lines := strings.TrimSpace(head) + "\n"
	for _, f := range pairedFinding.FindAllString(body, -1) {
		lines += strings.TrimSpace(f) + "\n"
	}
	return lines
}

// paired is the line for agy's paired read over the newest ownWindow of prs
// (newest first) whose body has one: its findings, how many Claude's read did
// not make, and how many a commit authored after the read addressed, then a
// line naming each of those. "" when no body has one.
func paired(prs []pr, commits map[int][]change) string {
	n, found, only, done := 0, 0, 0, 0
	var which strings.Builder
	for _, p := range prs {
		at, ok := pairedAt(p.Body)
		if !ok || n == ownWindow {
			continue
		}
		n++
		for _, m := range pairedFinding.FindAllStringSubmatch(p.Body, -1) {
			found++
			if m[1] == "only" {
				only++
			}
			line, _ := strconv.Atoi(m[4])
			if slices.ContainsFunc(commits[p.Number], func(c change) bool { return c.at.After(at) && near(changed(c.diff, nil)[m[3]], line) }) {
				done++
				fmt.Fprintf(&which, "  addressed, #%d, %s: %s %s:%s %s\n", p.Number, m[1], m[2], m[3], m[4], strings.TrimSpace(m[5]))
			}
		}
	}
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("%s's paired read, on %d PRs: %d findings, %d Claude's read did not make, %d addressed, %s\n", agy.name, n, found, only, done, notPriced) + which.String()
}

// simplified is a line for each of simplifyModels' simplify reads on the
// newest ownWindow PRs of prs (newest first) whose body has its line: how
// many suggestions it made, and what it cost, or not priced for agy.
func simplified(prs []pr) string {
	n, made, cost := map[string]int{}, map[string]int{}, map[string]float64{}
	for _, p := range prs {
		for _, m := range simplifyLine.FindAllStringSubmatch(p.Body, -1) {
			model := cmp.Or(m[1], "haiku")
			if n[model] == ownWindow {
				continue
			}
			dollars, _ := strconv.ParseFloat(m[2], 64)
			k, _ := strconv.Atoi(m[3])
			n[model], made[model], cost[model] = n[model]+1, made[model]+k, cost[model]+dollars
		}
	}
	var b strings.Builder
	for _, model := range simplifyModels {
		price := fmt.Sprintf("$%.2f", cost[model])
		if model == agy.name {
			price = notPriced
		}
		fmt.Fprintf(&b, "simplify %s, on %d PRs: %d suggestions, %s\n", model, n[model], made[model], price)
	}
	return b.String()
}

// tally is, for each reviewer with a finding on prs, its findings, how
// many were addressed and how many declined, and what its reviews cost.
type tally struct {
	found, done, declined map[string]int
	cost                  map[string]float64
	failing               int // the trial's findings with a failing test
}

// count counts each reviewer's findings on prs. A bot's finding is a remark that is not a reply; it is addressed when a
// commit of the PR authored after it (commits) changed its file within 3
// lines (Bosu, Greiler and Bird 2015, with 3 for drift), else declined
// when a reply answers it. The pre-push review's findings come from the PR body: the
// blocking findings fixed since its first run are addressed. A paid bot
// is priced from its fee (bot.fee); the pre-push review from what claude reported; the
// rest, dk's own review among them, are not priced.
func count(prs, all []pr, remarks map[int][]remark, commits map[int][]change) tally {
	found, done, declined, cost := map[string]int{}, map[string]int{}, map[string]int{}, map[string]float64{}
	failing := 0
	reviews := map[string]int{} // a bot's reviews in a month, by name and month
	// the whole billed month, beyond the window
	for _, p := range all {
		if name, s := reviewOn(p); fee(name) > 0 {
			reviews[name+s.At.Format("2006-01")]++
		}
	}
	for _, p := range prs {
		name, s := reviewOn(p)
		if fee(name) > 0 {
			cost[name] += fee(name) / float64(reviews[name+s.At.Format("2006-01")])
		}
		if name == pi.name {
			if m := piCost.FindStringSubmatch(s.Body); m != nil {
				dollars, _ := strconv.ParseFloat(m[1], 64)
				cost[name] += dollars
			}
		}
		for _, m := range prePush.FindAllStringSubmatch(p.Body, -1) {
			dollars, _ := strconv.ParseFloat(m[2], 64)
			n, _ := strconv.Atoi(m[3])
			fixed, _ := strconv.Atoi(m[4])
			refused, _ := strconv.Atoi(m[5])
			proven, _ := strconv.Atoi(m[6]) // "" counts 0
			name := prePushBy(m)
			found[name] += n
			done[name] += fixed
			declined[name] += refused
			cost[name] += dollars
			failing += proven
		}
		for _, r := range remarks[p.Number] {
			if r.ReplyTo != 0 {
				continue
			}
			name := r.reviewer()
			found[name]++
			switch {
			case slices.ContainsFunc(commits[p.Number], func(c change) bool { return c.at.After(r.At) && near(changed(c.diff, nil)[r.Path], r.Line) }):
				done[name]++
			case slices.ContainsFunc(remarks[p.Number], func(o remark) bool { return o.ReplyTo == r.ID }):
				declined[name]++
			}
		}
	}
	return tally{found, done, declined, cost, failing}
}

// ownWindow is how many of the PRs it reviewed each reviewer is measured
// on. A bot that spends its quota in a day reviews few of the last 50, so
// the last 50 measured it on almost nothing (dk, 2026-10-22).
const ownWindow = 20

// lastReviewed is, for each reviewer, the newest ownWindow PRs of all
// (newest first) that it reviewed, or left a finding on in remarks. A
// reviewer known only by its findings, as dk is, gets only PRs whose
// remarks were read: reading every PR's would cost a gh call each.
func lastReviewed(all []pr, remarks map[int][]remark) map[string][]pr {
	own := map[string][]pr{}
	for _, p := range all {
		for _, name := range reviewers(p, remarks[p.Number]) {
			if len(own[name]) < ownWindow {
				own[name] = append(own[name], p)
			}
		}
	}
	return own
}

// addressed is a line for each reviewer with a finding on its own last
// PRs (lastReviewed): how many PRs and which, its findings, how many were
// addressed, how many declined, and its dollars per addressed finding, so
// dk can compare reviewers on one scale.
func addressed(own map[string][]pr, all []pr, remarks map[int][]remark, commits map[int][]change) string {
	var b strings.Builder
	for _, name := range slices.Sorted(maps.Keys(own)) {
		ps := own[name]
		t := count(ps, all, remarks, commits)
		if t.found[name] == 0 && name != pi.name && name != proofReader { // a review by either that found nothing still cost dollars
			continue
		}
		per := "not priced"
		switch {
		case t.cost[name] > 0 && t.done[name] > 0:
			per = fmt.Sprintf("$%.2f per addressed finding", t.cost[name]/float64(t.done[name]))
		case t.cost[name] > 0:
			per = fmt.Sprintf("$%.2f for none addressed", t.cost[name])
		}
		if name == proofReader {
			per += fmt.Sprintf(", %d with a failing test", t.failing)
		}
		fmt.Fprintf(&b, "%s, on %d PRs it reviewed (#%d to #%d): %d findings, %s, %d declined, %s\n", name, len(ps), ps[len(ps)-1].Number, ps[0].Number, t.found[name], addressedRate(t.done[name], t.found[name]), t.declined[name], per)
	}
	return b.String()
}

// addressedRate says how many of found were addressed and, with any found,
// what share.
func addressedRate(done, found int) string {
	if found == 0 {
		return fmt.Sprintf("%d addressed", done)
	}
	return fmt.Sprintf("%d addressed (%.0f%%)", done, 100*float64(done)/float64(found))
}

// codexTrialFrom is the first PR of codex's trial back in the rotation, and
// codexTrialPRs how many it is judged on (REVIEWERS.md).
const (
	codexTrialFrom = 425
	codexTrialPRs  = 5
)

// codexTrial is a line for codex's trial: the same count as its line in
// addressed, on only the PRs from codexTrialFrom, since its last 20 hold the
// reviews it left the rotation over.
func codexTrial(own map[string][]pr, all []pr, remarks map[int][]remark, commits map[int][]change) string {
	ps := slices.DeleteFunc(slices.Clone(own[codex.name]), func(p pr) bool { return p.Number < codexTrialFrom })
	t := count(ps, all, remarks, commits)
	found := t.found[codex.name]
	return fmt.Sprintf("%s trial from #%d, on %d of %d PRs: %d findings, %s, %d declined\n", codex.name, codexTrialFrom, len(ps), codexTrialPRs, found, addressedRate(t.done[codex.name], found), t.declined[codex.name])
}

// escapeWindow is how long before a bug fix a PR that wrote its lines
// merged, for the fix to count as a bug that escaped the PR's review
// (R30's 14 days).
const escapeWindow = 14 * 24 * time.Hour

// escape is a bug fix and a PR it blames, by number.
type escape struct{ fix, pr int }

// blamed is each fix and each of prs it blames, by fix then PR: the PR
// merged within escapeWindow before the fix and wrote a code line the fix
// deleted or changed (readFixes).
func blamed(prs []pr, fixes []fix) []escape {
	var out []escape
	for _, f := range fixes {
		for _, p := range prs {
			if p.MergedAt.Before(f.at) && f.at.Sub(p.MergedAt) <= escapeWindow && slices.Contains(f.wrote, fmt.Sprintf("(#%d)", p.Number)) {
				out = append(out, escape{f.number, p.Number})
			}
		}
	}
	slices.SortFunc(out, func(a, b escape) int { return cmp.Or(cmp.Compare(a.fix, b.fix), cmp.Compare(a.pr, b.pr)) })
	return out
}

// reviewers is everyone who reviewed p: each bot or Claude review on it
// (reviewOn, one review at a time), the pre-push review when its body
// records one, and whoever left a finding on it (rs).
func reviewers(p pr, rs []remark) []string {
	var names []string
	add := func(name string) {
		if name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	for _, s := range p.Reviews {
		add(reviewedBy(pr{Reviews: []say{s}}))
	}
	for _, s := range p.Comments {
		add(reviewedBy(pr{Comments: []say{s}}))
	}
	for _, m := range prePush.FindAllStringSubmatch(p.Body, -1) {
		add(prePushBy(m))
	}
	for _, r := range rs {
		if r.ReplyTo == 0 {
			add(r.reviewer())
		}
	}
	return names
}

// escaped is each blamed pair, as "fix #n blames #m", so dk can check one
// by hand; then each reviewer's escape ratio, Capers Jones's defect removal
// efficiency: its addressed findings (done) over those plus the escapes
// blamed on PRs it reviewed, with how many PRs it reviewed; last, the
// escapes on PRs no one reviewed. An escape counts against every reviewer
// of its PR.
func escaped(prs []pr, remarks map[int][]remark, done map[string]int, es []escape) string {
	var b strings.Builder
	for _, e := range es {
		fmt.Fprintf(&b, "fix #%d blames #%d\n", e.fix, e.pr)
	}
	reviewed, missed := map[string]int{}, map[string]int{}
	for _, p := range prs {
		names := reviewers(p, remarks[p.Number])
		if len(names) == 0 {
			names = []string{""}
		}
		n := 0
		for _, e := range es {
			if e.pr == p.Number {
				n++
			}
		}
		for _, name := range names {
			reviewed[name]++
			missed[name] += n
		}
	}
	for _, name := range slices.Sorted(maps.Keys(reviewed)) {
		if name != "" {
			fmt.Fprintf(&b, "%s escape ratio: %d addressed of %d, %d escaped, on %d reviewed PRs\n", name, done[name], done[name]+missed[name], missed[name], reviewed[name])
		}
	}
	fmt.Fprintf(&b, "no reviewer: %d escaped, on %d PRs\n", missed[""], reviewed[""])
	return b.String()
}

// near is whether hs, the old lines a later diff changed in a file, come
// within 3 lines of line.
func near(hs []hunk, line int) bool {
	return slices.ContainsFunc(hs, func(h hunk) bool { return line >= h.start-3 && line <= h.start+max(h.n, 1)+2 })
}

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

// fix is a merged PR titled fix: … or that closed a bug bead: its number, when it merged,
// and the PRs that wrote the code lines it changed or removed, each as
// "(#N)".
type fix struct {
	number int
	at     time.Time
	wrote  []string
}

// bugFixes is the PRs among all, merged after the oldest of prs, whose
// title's type is fix or whose body closes a bead of type bug. gh lists PRs by when they were opened, so a fix
// opened before the oldest of prs can still have merged after it.
func bugFixes(all, prs []pr, byID map[string]bead) []pr {
	var since time.Time
	for _, p := range prs {
		if since.IsZero() || p.MergedAt.Before(since) {
			since = p.MergedAt
		}
	}
	var out []pr
	for _, p := range all {
		if p.MergedAt.After(since) && (strings.HasPrefix(p.Title, "fix:") || slices.ContainsFunc(closes(p.Body), func(id string) bool { return byID[id].Type == "bug" })) {
			out = append(out, p)
		}
	}
	return out
}

// readFixes blames each PR in prs at its squash-merge commit on main, the
// one whose subject ends "(#N)": the PRs that wrote the code lines it
// changed or removed (blamable), by blame at its parent, SZZ style. Both
// the diff and the blame ignore whitespace, so a reindent blames no one. A
// PR with no such commit is skipped.
func readFixes(ctx context.Context, prs []pr) ([]fix, error) {
	if len(prs) == 0 {
		return nil, nil
	}
	log, err := command(ctx, "git", "log", "main", "--first-parent", "--format=%h %s")
	if err != nil {
		return nil, err
	}
	merges := map[string]string{} // "(#N)" to the commit hash
	for line := range strings.Lines(log) {
		hash, subject, _ := strings.Cut(strings.TrimSpace(line), " ")
		if m := mergedAs.FindStringSubmatch(subject); m != nil {
			merges[m[1]] = hash
		}
	}
	var fixes []fix
	for _, p := range prs {
		hash, ok := merges[fmt.Sprintf("(#%d)", p.Number)]
		if !ok {
			continue
		}
		diff, err := command(ctx, "git", "diff", "-U0", "-w", "--no-renames", hash+"^", hash)
		if err != nil {
			return nil, err
		}
		f := fix{number: p.Number, at: p.MergedAt}
		for path, hunks := range changed(diff, blamable) {
			args := []string{"blame", "--porcelain", "-w"}
			for _, h := range hunks {
				args = append(args, "-L", fmt.Sprintf("%d,%d", h.start, h.start+h.n-1))
			}
			blame, err := command(ctx, "git", append(args, hash+"^", "--", path)...)
			if err != nil {
				return nil, err
			}
			for _, m := range wroteBy.FindAllStringSubmatch(blame, -1) {
				f.wrote = append(f.wrote, m[1])
			}
		}
		fixes = append(fixes, f)
	}
	return fixes, nil
}

// mergedAs finds the "(#N)" that ends a squash-merge commit's subject.
var mergedAs = regexp.MustCompile(`(\(#\d+\))$`)

// hunk is a run of old lines a diff changed or removed: the first and how
// many; a run of added lines is 0 lines after the one it follows.
type hunk struct{ start, n int }

// changed is, for each file a unified diff changes, its hunks of the
// changed lines keep takes ("-" or "+" in front), or of every changed line
// when keep is nil, read from the lines inside each "@@" rather than its
// header, so git's -U0 and GitHub's diffs, with 3 lines of context, read
// the same. A new file changes no old line.
func changed(diff string, keep func(path, line string) bool) map[string][]hunk {
	out, path, old := map[string][]hunk{}, "", 0
	for line := range strings.Lines(diff) {
		hs := out[path]
		last := hunk{}
		if len(hs) > 0 {
			last = hs[len(hs)-1]
		}
		kept := path != "" && (keep == nil || keep(path, line))
		switch {
		case strings.HasPrefix(line, "--- a/"):
			path = strings.TrimSpace(strings.TrimPrefix(line, "--- a/"))
		case strings.HasPrefix(line, "--- /dev/null"):
			path = ""
		case strings.HasPrefix(line, "+++ "):
		case strings.HasPrefix(line, "@@ -"):
			start, n := 0, 1 // "@@ -14 +14 @@" is one line
			_, _ = fmt.Sscanf(line, "@@ -%d,%d", &start, &n)
			old = start
			if n == 0 {
				old++ // a hunk that only adds names the line before it
			}
		case strings.HasPrefix(line, "-"):
			switch {
			case !kept:
			case last.n > 0 && last.start+last.n == old:
				hs[len(hs)-1].n++
			default:
				out[path] = append(hs, hunk{old, 1})
			}
			old++
		case strings.HasPrefix(line, "+"):
			if kept && (len(hs) == 0 || last.start+max(last.n, 1) != old) {
				out[path] = append(hs, hunk{old - 1, 0})
			}
		default:
			old++
		}
	}
	return out
}

// blamable is whether line, a line of path a git diff -U0 changes, is an
// old line it deleted or changed that a fix can blame (Herbold et al.):
// code, not in a test or a doc, and not blank or a comment in its file's
// language.
func blamable(path, line string) bool {
	text := strings.TrimSpace(line[1:])
	return strings.HasPrefix(line, "-") && code(path) && text != "" && !commented(path, text) && !bumped(path, text)
}

// code is whether path holds code, not a test or a doc: a fix's change to
// a test or a doc blames no one, and their lines buy no reviewer. A test is
// Go's _test.go, TypeScript's .test.ts or under testdata/. A doc is a file
// under docs/ or any markdown, a skill's SKILL.md and its references too
// (dk, 2026-10-27).
func code(path string) bool {
	return !strings.HasPrefix(path, "docs/") && filepath.Ext(path) != ".md" && !test(path)
}

// test is whether path is a test: Go's _test.go, TypeScript's .test.ts or
// under testdata/.
func test(path string) bool {
	return strings.HasSuffix(path, "_test.go") || strings.HasSuffix(path, ".test.ts") || strings.Contains("/"+path, "/testdata/")
}

// commented is whether text, a line of path, is a comment: "//" or "/*" in Go
// and TypeScript, "#" in shell, YAML and the Makefile; markdown has none,
// as its "#" is a heading.
func commented(path, text string) bool {
	switch filepath.Ext(path) {
	case ".md":
		return false
	case ".go", ".ts":
		return strings.HasPrefix(text, "//") || strings.HasPrefix(text, "/*")
	}
	return strings.HasPrefix(text, "#")
}

// bumped is whether text, a line of path, is a JSON manifest's version, which
// every release rewrites: a fix that bumps it blames no one.
func bumped(path, text string) bool {
	return filepath.Ext(path) == ".json" && strings.HasPrefix(text, `"version":`)
}

// wroteBy finds, in git blame --porcelain, the "(#N)" that ends the summary
// of each merge commit that wrote a line.
var wroteBy = regexp.MustCompile(`(?m)^summary .*(\(#\d+\))$`)

// measure is a North Star line: the measure's name and its value over the
// last 30 days and over the 30 before, or, in none, why it has no data;
// note is what the reader should know of how it was counted.
type measure struct {
	name        string
	now, before string
	none        string
	note        string
}

// windows sets now and before to line for the last 30 days (w 0) and the
// 30 before (w 1); span names the window.
func (m *measure) windows(line func(w int, span string) string) {
	m.now, m.before = line(0, "in the last 30 days"), line(1, "in the 30 before")
}

// starLines is a line for each North Star measure in ms, in its order: its
// value over the last 30 days and the 30 before, and its note, or why it
// has no data.
func starLines(ms ...measure) string {
	var b strings.Builder
	for _, m := range ms {
		if m.none != "" {
			fmt.Fprintf(&b, "North Star, %s: no data, %s\n", m.name, m.none)
			continue
		}
		fmt.Fprintf(&b, "North Star, %s: %s", m.name, m.now)
		if m.before != "" {
			fmt.Fprintf(&b, "; %s", m.before)
		}
		if m.note != "" {
			fmt.Fprintf(&b, "; %s", m.note)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// prices is each model's API list price, in dollars a million tokens of
// input and of output. A cache write costs 1.25 times input, 2 times when
// cached for an hour, and a cache read 0.1 times. The rates are those
// Claude Code's own cost-state lines give (2026-10-24).
var prices = map[string][2]float64{
	"claude-fable-5-1":          {10, 50},
	"claude-opus-5-5":           {4, 20},
	"claude-sonnet-5-5":         {2, 10},
	"claude-sonnet-5":           {2, 10},
	"claude-haiku-5-5":          {0.1, 0.5},
	"claude-haiku-4-5-20251001": {1, 5},
}

// price is what the usage u of a reply by model costs at the list prices
// above; 0 for a model not in the table.
func (u *tokens) price(model string) float64 {
	p := prices[model]
	return (float64(u.Input)*p[0] + float64(u.Output)*p[1] + float64(u.Write-u.Cache.Hour)*1.25*p[0] + float64(u.Cache.Hour)*2*p[0] + float64(u.Read)*0.1*p[0]) / 1e6
}

// gapLimit is the longest gap between a transcript's lines that counts as
// session time (a session hour, nug 13d7bbac7fe5).
const gapLimit = 30 * time.Minute

// sessions is what readSessions read of a transcript folder: each
// transcript, by file, those subagents wrote with them, and how many it
// could not read.
type sessions struct {
	files      []string
	ts         []transcript
	unreadable int
}

// withDK reports whether session i is one dk was in: not a subagent's or a
// headless claude's.
func (s sessions) withDK(i int) bool {
	return !s.ts[i].headless && filepath.Base(filepath.Dir(s.files[i])) != "subagents"
}

// readSessions reads each transcript in folder, its sessions' subagents
// with them, last written in the 60 days before now; one it cannot read is
// skipped and counted.
func readSessions(folder string, now time.Time) sessions {
	var s sessions
	top, _ := filepath.Glob(filepath.Join(folder, "*.jsonl"))
	subs, _ := filepath.Glob(filepath.Join(folder, "*", "subagents", "*.jsonl"))
	var files []string
	for _, f := range append(top, subs...) {
		fi, err := os.Stat(f)
		switch {
		case err != nil || !fi.Mode().IsRegular():
			s.unreadable++
		case now.Sub(fi.ModTime()) < 60*24*time.Hour: // older holds no line in either window
			files = append(files, f)
		}
	}
	ts := make([]transcript, len(files))
	errs := make([]error, len(files))
	var wg sync.WaitGroup
	next := make(chan int)
	for range runtime.NumCPU() {
		wg.Go(func() {
			for i := range next {
				ts[i], errs[i] = readTranscript(files[i])
			}
		})
	}
	for i := range files {
		next <- i
	}
	close(next)
	wg.Wait()
	for i, f := range files {
		if errs[i] != nil {
			s.unreadable++
			continue
		}
		s.files = append(s.files, f)
		s.ts = append(s.ts, ts[i])
	}
	return s
}

// window is which 30-day window before now at falls in: 0 the last, 1 the
// one before, -1 neither.
func window(at, now time.Time) int {
	age := now.Sub(at)
	if age < 0 || age >= 60*24*time.Hour {
		return -1
	}
	return int(age / (30 * 24 * time.Hour))
}

// valueMeasure is beads closed per session hour and per notional dollar
// (nug cc1261ad82a6), in the 30 days before now and the 30 before those,
// over the sessions in s, subagents with them, and the beads in closed. A
// gap counts in the window of the line that ends it, a reply's tokens in
// the window of the reply, a bead in that of closed_at. A model not in
// prices, or a reply with no usage, leaves the dollars with no data, saying
// why.
func valueMeasure(s sessions, closed []bead, now time.Time) measure {
	m := measure{name: "value per minute and dollar"}
	var hours, dollars [2]float64
	var beads [2]int
	var noDollars []string
	headless := 0
	for i, t := range s.ts {
		if t.headless {
			headless++
		}
		slices.SortFunc(t.times, time.Time.Compare)
		for j := 1; j < len(t.times); j++ {
			if gap := t.times[j].Sub(t.times[j-1]); gap <= gapLimit {
				if w := window(t.times[j], now); w >= 0 {
					hours[w] += gap.Hours()
				}
			}
		}
		for _, r := range t.replies {
			w := window(r.at, now)
			if w < 0 {
				continue
			}
			_, ok := prices[r.model]
			switch {
			case r.used == nil:
				noDollars = append(noDollars, "a reply in "+filepath.Base(s.files[i])+" has no usage")
			case !ok:
				noDollars = append(noDollars, "model "+r.model+" is not in the price table")
			default:
				dollars[w] += r.used.price(r.model)
			}
		}
	}
	for _, b := range closed {
		if at, err := time.Parse(time.RFC3339, b.ClosedAt); err == nil {
			if w := window(at, now); w >= 0 {
				beads[w]++
			}
		}
	}
	if hours[0]+hours[1] == 0 {
		m.none = "no session time in the last 60 days"
	}
	noDollars = slices.Compact(slices.Sorted(slices.Values(noDollars)))
	m.windows(func(w int, span string) string {
		if hours[w] == 0 {
			return "no session time " + span
		}
		line := fmt.Sprintf("%d beads closed in %.1f session hours, %.2f an hour", beads[w], hours[w], float64(beads[w])/hours[w])
		if len(noDollars) == 0 && dollars[w] > 0 {
			line += fmt.Sprintf(", and %.3f a notional dollar ($%.2f notional)", float64(beads[w])/dollars[w], dollars[w])
		}
		return line + " " + span
	})
	var notes []string
	if len(noDollars) > 0 {
		notes = append(notes, "no data for dollars: "+strings.Join(noDollars, ", "))
	}
	if s.unreadable > 0 {
		notes = append(notes, fmt.Sprintf("%d unreadable transcripts skipped", s.unreadable))
	}
	if headless > 0 {
		notes = append(notes, fmt.Sprintf("%d headless sessions counted in their window, as no transcript names the session that started one", headless))
	}
	m.note = strings.Join(notes, "; ")
	return m
}

// rightWork is the share of sessions whose first work (firstWork) acts on the
// bead or PR their banner's Next named, by when the banner was shown: in
// the 30 days before now and the 30 before those. A session with no first
// work is counted apart, not as a miss; one whose banner has no Next naming
// a bead or PR gives no data and is counted in the note. Headless sessions
// and subagents are not sessions dk opened, and are left out. prs gives the
// bead a PR is for, by its branch, so a merge of the Next's bead's PR acts
// on it. A Next's bead is the first id there under a prefix the beads in
// known use, so a word such as non-nil is not one.
func rightWork(s sessions, prs []pr, known []bead, now time.Time) measure {
	m := measure{name: "right work at start"}
	prefixes := map[string]bool{}
	for _, b := range known {
		if i := strings.LastIndex(b.ID, "-"); i > 0 {
			prefixes[b.ID[:i]] = true
		}
	}
	beadFor := map[int]string{}
	for _, p := range prs {
		beadFor[p.Number] = beadOf(p.Branch)
	}
	var acted, worked, idle [2]int
	apart := 0
	for i, t := range s.ts {
		if !s.withDK(i) {
			continue
		}
		bead, num := "", 0
		for _, id := range beadRef.FindAllString(t.next, -1) {
			if prefixes[id[:strings.LastIndex(id, "-")]] {
				bead = id
				break
			}
		}
		if n := prRef.FindStringSubmatch(t.next); n != nil {
			num, _ = strconv.Atoi(n[1])
		}
		if bead == "" && num == 0 {
			if len(t.times) > 0 && window(slices.MinFunc(t.times, time.Time.Compare), now) >= 0 {
				apart++
			}
			continue
		}
		w := window(t.nextAt, now)
		switch {
		case w < 0:
		case t.first.verb == "":
			idle[w]++
		default:
			worked[w]++
			if bead == "" {
				bead = beadFor[num]
			}
			did := cmp.Or(t.first.bead, beadFor[t.first.pr])
			if (t.first.pr != 0 && t.first.pr == num) || (did != "" && did == bead) {
				acted[w]++
			}
		}
	}
	if apart > 0 {
		m.note = fmt.Sprintf("%d sessions with no Next naming a bead or PR not counted", apart)
	}
	if worked[0]+worked[1]+idle[0]+idle[1] == 0 {
		m.none = "no session with a Next in the last 60 days"
		if m.note != "" {
			m.none += "; " + m.note
		}
		return m
	}
	m.windows(func(w int, span string) string {
		if worked[w]+idle[w] == 0 {
			return "no session with a Next " + span
		}
		return fmt.Sprintf("%d of %d sessions' first work acted on the Next, %d with no first work, %s", acted[w], worked[w], idle[w], span)
	})
	return m
}

// prRef finds a PR named in a Next line: #n.
var prRef = regexp.MustCompile(`#(\d+)`)

// asksMeasure is dk's replies, and the share of them that only confirmed
// the recommendation before them, in the 30 days before now and the 30
// before those, over the sessions in s dk was in: not a subagent's or a
// headless claude's. A reply in a session where sdlc:charter or sdlc:triage
// ran never counts as only confirming (nug 15eb48cf7941). It gives counts,
// never a question's or a reply's text (NFR-11).
func asksMeasure(s sessions, now time.Time) measure {
	m := measure{name: "dk asked only when needed"}
	var replies, unneeded [2]int
	for i, t := range s.ts {
		if !s.withDK(i) {
			continue
		}
		for _, a := range t.answers {
			if w := window(a.at, now); w >= 0 {
				replies[w]++
				if a.confirm && !t.grilled {
					unneeded[w]++
				}
			}
		}
	}
	if s.unreadable > 0 {
		m.note = fmt.Sprintf("%d unreadable transcripts skipped", s.unreadable)
	}
	if replies[0]+replies[1] == 0 {
		m.none = "no reply of dk's in the last 60 days"
		if m.note != "" {
			m.none += "; " + m.note
		}
		return m
	}
	m.windows(func(w int, span string) string {
		if replies[w] == 0 {
			return "no reply " + span
		}
		return fmt.Sprintf("%d of %d replies only confirmed a recommendation (%d%%) %s", unneeded[w], replies[w], unneeded[w]*100/replies[w], span)
	})
	return m
}

// reworkMeasure is the share of prs reworked (rework), by when each merged:
// in the 30 days before now, and in the 30 before those.
func reworkMeasure(prs []pr, rework map[int]string, now time.Time) measure {
	m := measure{name: "changes need no follow-up fix"}
	var redone, total [2]int
	for _, p := range prs {
		w := window(p.MergedAt, now)
		if w < 0 {
			continue
		}
		total[w]++
		if _, ok := rework[p.Number]; ok {
			redone[w]++
		}
	}
	if total[0]+total[1] == 0 {
		m.none = "no PR merged in the last 60 days"
		return m
	}
	m.now, m.before = "no PR merged in the last 30 days", "none in the 30 before"
	if total[0] > 0 {
		m.now = fmt.Sprintf("%d of %d PRs reworked in the last 30 days", redone[0], total[0])
	}
	if total[1] > 0 {
		m.before = fmt.Sprintf("%d of %d in the 30 before", redone[1], total[1])
	}
	return m
}

// sizeMeasure is the system's size at HEAD, each count beside its value at
// the last commit on main 30 days before now or older (size), from git alone.
func sizeMeasure(ctx context.Context, now time.Time) measure {
	m := measure{name: "dk can hold the whole system in mind"}
	at, err := size(ctx, "HEAD")
	if err != nil {
		m.none = err.Error()
		return m
	}
	rev, err := command(ctx, "git", "rev-list", "-1", "--first-parent", "--before="+now.AddDate(0, 0, -30).Format(time.RFC3339), "main")
	if err != nil {
		m.none = err.Error()
		return m
	}
	var then [5]int
	if rev != "" {
		if then, err = size(ctx, rev); err != nil {
			m.none = err.Error()
			return m
		}
	}
	names := []string{"lines of Go", "lines of test Go", "requirements", "words of SPEC.md", "skills"}
	parts := make([]string, len(names))
	for i, name := range names {
		old := "none 30 days ago"
		if rev != "" {
			old = fmt.Sprintf("%d 30 days ago", then[i])
		}
		parts[i] = fmt.Sprintf("%d %s (%s)", at[i], name, old)
	}
	m.now = strings.Join(parts, ", ")
	return m
}

// size is the system's size at rev: the lines of non-test and of test Go in
// cmd/sdlc/, SPEC.md's numbered requirements and words, and the skills,
// each a directory under skills/.
func size(ctx context.Context, rev string) ([5]int, error) {
	var n [5]int
	for i, paths := range [][]string{{"cmd/sdlc/*.go", ":!cmd/sdlc/*_test.go"}, {"cmd/sdlc/*_test.go"}} {
		counts, err := command(ctx, "git", append([]string{"grep", "-c", "", rev, "--"}, paths...)...)
		if err != nil && !strings.Contains(err.Error(), "exit status 1") { // 1: no Go file
			return n, err
		}
		for line := range strings.Lines(counts) {
			c, _ := strconv.Atoi(strings.TrimSpace(line[strings.LastIndex(line, ":")+1:]))
			n[i] += c
		}
	}
	spec, err := command(ctx, "git", "show", rev+":SPEC.md")
	if err != nil {
		return n, err
	}
	skills, err := command(ctx, "git", "ls-tree", "-d", "--name-only", rev, "skills/")
	if err != nil {
		return n, err
	}
	n[2], n[3], n[4] = len(requirement.FindAllString(spec, -1)), len(strings.Fields(spec)), len(strings.Fields(skills))
	return n, nil
}

// requirement finds a numbered requirement in SPEC.md: "**R12.**" at the
// start of a line.
var requirement = regexp.MustCompile(`(?m)^\*\*R\d+\.\*\*`)

// costLines is what the last prs cost per merged bead, and how many beads
// they closed. The source is the runs file (record): a bead's cost is the sum
// of every builder run for it, builds and rebuilds by its id and fix rounds by
// pr-N for the PR that closed it, each with the review cost it carried. A bead
// with no run (built in a session) is left out of the cost, and the line says
// how many beads it covers.
func costLines(prs []pr) string {
	bead := map[string]string{} // run name -> merged bead
	merged := map[string]bool{}
	for _, p := range prs {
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
