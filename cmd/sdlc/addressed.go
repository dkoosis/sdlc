package main

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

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
	for i := range prs {
		p := &prs[i]
		remarks[p.Number], commits[p.Number] = rs[i], cs[i]
	}
	return remarks, commits, nil
}

// readPRFindings is readFindings for PR p.
func readPRFindings(ctx context.Context, p pr) (remarks []remark, commits []change, err error) {
	n := p.Number
	var pages [][]remark
	if err := ghJSON(ctx, &pages, "api", "--paginate", "--slurp", fmt.Sprintf("repos/{owner}/{repo}/pulls/%d/comments", n)); err != nil {
		return nil, nil, err
	}
	var first time.Time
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

// prePush finds, in a PR body's Pre-push review section (Ship.review), for
// each mode the branch's reads ran in: the model, whether it read in a scratch
// copy, its cost and findings, how many were fixed and declined, how many
// have a failing test, and the path it came by (via), none on a line from
// before the path was written.
var prePush = regexp.MustCompile(`(?m)^[\w.:/-]+(` + regexp.QuoteMeta(proofMark) + `)?, \$(\d+\.\d+): (\d+) findings, (\d+) fixed, (\d+) declined(?:, (\d+) with a failing test)?(?:, via ` + paths + `)?`)

// The paths a review comes by (R36): a bot's own review through its GitHub
// app; a read sdlc runs itself (claude -p, the second read); or one the
// Claude Code session runs, its native review or an sdlc:review subagent.
// A line from before a path was recorded reads as unrecorded.
const (
	viaApp     = "github-app"
	viaCLI     = "cli"
	unrecorded = "unrecorded"
	paths      = `(github-app|harness|cli)`
)

// markVia finds the path on the first line of a Claude review or of its
// comment on a line (postReview).
var markVia = regexp.MustCompile(`^` + regexp.QuoteMeta(claudeMark) + `\S+ via ` + paths)

// via is the path name's review of p came by: a bot's, or an app's inline
// finding from a "[bot]" login, is its GitHub app's;
// the pre-push review's, the second read's and Claude's are the path their line on p
// names (rs are p's remarks), else unrecorded, as a person's is.
func via(name string, p pr, rs []remark) string {
	if b, ok := named(name); ok && b.name != claude.name {
		return viaApp
	}
	for _, m := range prePush.FindAllStringSubmatch(p.Body, -1) {
		if prePushBy(m) == name {
			return cmp.Or(m[7], unrecorded)
		}
	}
	bodies := make([]string, 0, len(p.Reviews)+len(rs))
	for _, s := range p.Reviews {
		bodies = append(bodies, s.Body)
	}
	for _, r := range rs {
		if r.reviewer() == name && strings.HasSuffix(r.User.Login, "[bot]") {
			return viaApp // an app bots does not list, as the codex connector
		}
		bodies = append(bodies, r.Body)
	}
	for _, body := range bodies {
		if m := markVia.FindStringSubmatch(body); m != nil && name == claude.name {
			return m[1]
		}
	}
	return unrecorded
}

// prePushName is what --outcomes calls the pre-push review, and proofReader
// the one read in a scratch copy, measured apart from the read-only read.
const (
	prePushName = "pre-push"
	proofReader = prePushName + proofMark
	secondName  = "second-reader" // the second read, when its run names no model (Ship.review)
)

// prePushBy is who wrote the line of the Pre-push review section in m, a match
// of prePush.
func prePushBy(m []string) string {
	// a line on a model not Claude's is the second read's; Claude's are
	// reviewModels', and sonnet, which read before them
	claude := append(slices.Collect(maps.Values(reviewModels)), "sonnet")
	if by, _, _ := strings.Cut(m[0], ","); !slices.Contains(claude, strings.TrimSuffix(by, proofMark)) {
		return by
	}
	if m[1] != "" {
		return proofReader
	}
	return prePushName
}

// simplifyLine finds, in a PR body's Simplify section (simplifySection),
// each read's model, cost and suggestions. A line with no model, from
// before the trial on two models, is haiku's.
var simplifyLine = regexp.MustCompile(`(?m)^simplify(?: (\w+))?, \$(\d+\.\d+): (\d+) suggestions`)

// simplified is the line for haiku's simplify reads on the newest
// ownWindow PRs of prs (newest first) whose body has its line: how many
// suggestions it made, and what it cost. A line from another model, left
// from the model trial, is not counted.
func simplified(prs []pr) string {
	n, made, cost := 0, 0, 0.0
	for ip := range prs {
		p := &prs[ip]
		for _, m := range simplifyLine.FindAllStringSubmatch(p.Body, -1) {
			if cmp.Or(m[1], "haiku") != "haiku" || n == ownWindow {
				continue
			}
			dollars, _ := strconv.ParseFloat(m[2], 64)
			k, _ := strconv.Atoi(m[3])
			n, made, cost = n+1, made+k, cost+dollars
		}
	}
	return fmt.Sprintf("simplify haiku, on %d PRs: %d suggestions, $%.2f\n", n, made, cost)
}

// tally is, for each reviewer with a finding on prs, its findings, how
// many were addressed and how many declined, and what its reviews cost.
type tally struct {
	found, done, declined map[string]int
	cost                  map[string]float64
	failing               int // the scratch-copy read's findings with a failing test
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
	for ip := range all {
		p := &all[ip]
		if name, s := reviewOn(*p); fee(name) > 0 {
			reviews[name+s.At.Format("2006-01")]++
		}
	}
	for ip := range prs {
		p := &prs[ip]
		name, s := reviewOn(*p)
		if fee(name) > 0 {
			cost[name] += fee(name) / float64(reviews[name+s.At.Format("2006-01")])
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
// the last 50 measured it on almost nothing.
const ownWindow = 20

// lastReviewed is, for each reviewer, the newest ownWindow PRs of all
// (newest first) that it reviewed, or left a finding on in remarks. A
// reviewer known only by its findings, as dk is, gets only PRs whose
// remarks were read: reading every PR's would cost a gh call each.
func lastReviewed(all []pr, remarks map[int][]remark) map[string][]pr {
	own := map[string][]pr{}
	for ip := range all {
		p := &all[ip]
		for _, name := range reviewers(*p, remarks[p.Number]) {
			if len(own[name]) < ownWindow {
				own[name] = append(own[name], *p)
			}
		}
	}
	return own
}

// tooFew is the fewest PRs a reviewer line is judged on: another repo's
// reviewers had 20, 20, 11 and 1, and 10 keeps each with a run of reviews
// and drops one seen once (R36).
const tooFew = 10

// addressed is the reviewer block: a header that states the window, then a
// line for each reviewer on its own last PRs (lastReviewed), split by the
// path each review came by (via): how many PRs and which, its findings, how
// many were addressed and declined, its dollars per addressed finding, and
// its escape ratio, Capers Jones's defect removal efficiency: its addressed
// findings over those plus the escapes blamed on those PRs (es). An escape
// counts against every reviewer of its PR. A line on fewer than tooFew PRs
// is too few to judge.
func addressed(own map[string][]pr, all []pr, remarks map[int][]remark, commits map[int][]change, es []escape) string {
	var b strings.Builder
	fmt.Fprintf(&b, "reviewers, each on the last %d merged PRs it reviewed, by how it was invoked; escapes are fixes within %d days\n", ownWindow, int(escapeWindow.Hours()/24))
	escapes := map[int]int{}
	for _, e := range es {
		escapes[e.pr]++
	}
	for _, name := range slices.Sorted(maps.Keys(own)) {
		byPath := map[string][]pr{}
		for ip := range own[name] {
			p := &own[name][ip]
			v := via(name, *p, remarks[p.Number])
			byPath[v] = append(byPath[v], *p)
		}
		for _, v := range slices.Sorted(maps.Keys(byPath)) {
			ps, label := byPath[v], name+" via "+v
			if len(ps) < tooFew {
				fmt.Fprintf(&b, "%s, on %d PRs: too few to judge\n", label, len(ps))
				continue
			}
			t, missed := count(ps, all, remarks, commits), 0
			for ip := range ps {
				missed += escapes[ps[ip].Number]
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
			fmt.Fprintf(&b, "%s, on %d PRs (#%d to #%d): %d findings, %s, %d declined, %s; escape ratio %d addressed of %d, %d escaped\n",
				label, len(ps), ps[len(ps)-1].Number, ps[0].Number, t.found[name], addressedRate(t.done[name], t.found[name]), t.declined[name], per, t.done[name], t.done[name]+missed, missed)
		}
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
