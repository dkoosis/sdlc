package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// pr is the part of a PR the engine reads: the metric reads merged ones,
// the banner open ones.
type pr struct {
	Number         int       `json:"number"`
	State          string    `json:"state"`
	Branch         string    `json:"headRefName"`
	Base           string    `json:"baseRefName"`
	Head           string    `json:"headRefOid"`
	Title          string    `json:"title"`
	Draft          bool      `json:"isDraft"`
	MergedAt       time.Time `json:"mergedAt"`
	CreatedAt      time.Time `json:"createdAt"`
	Files          []file    `json:"files"`
	Checks         []check   `json:"statusCheckRollup"`
	ReviewDecision string    `json:"reviewDecision"`
	Body           string    `json:"body"`
	Comments       []say     `json:"comments"`
	Reviews        []say     `json:"reviews"`
	// ReviewRequests is who is asked to review and has not yet answered.
	ReviewRequests []struct {
		Login string `json:"login"`
	} `json:"reviewRequests"`
	// Mergeable is CONFLICTING when the PR conflicts with main; GitHub then
	// runs no CI on it, as it has no merge commit to run on. It is UNKNOWN
	// while GitHub is still working that out, seconds after a push.
	Mergeable string `json:"mergeable"`
	URL       string `json:"url"`
	// Score is snipe's 0-1 risk score for the diff, nil when it gave none,
	// and Unscored is why (score, review.go).
	Score    *float64 `json:"-"`
	Unscored string   `json:"-"`
	// Rating is the rating on the PR's head, "<level>: <why>" (rated,
	// review.go); "" when the head carries none.
	Rating string `json:"-"`
	// Rules is the rules the diff changes, "" for none (rules, review.go).
	Rules string `json:"-"`
	// Leaf is whether the diff's edit to the module map only adds leaf
	// entries, which rate reads like code (leavesOnly, review.go).
	Leaf bool `json:"-"`
	// Requested is when a bot asked by review request was last requested,
	// from the PR's timeline (requested, review.go); zero when unread.
	Requested time.Time `json:"-"`
	// Behind is how many commits main has that the head lacks (readPR,
	// merge.go); 0 when the banner lists PRs, which does not ask.
	Behind int `json:"-"`
	// Unreplayed is a bead it closes whose replay has no met reading at its
	// head, "" for none (unreplayed, unmetReplay).
	Unreplayed string `json:"-"`
	// Threads is the PR's review threads: the banner reads them only for
	// the PR it would merge (readThreads).
	Threads []thread `json:"-"`
	// Elsewhere is whether the PR is in another of the owner's repos
	// (elsewherePRs), where this checkout's number would name another PR.
	Elsewhere bool `json:"-"`
}

type file struct {
	Path      string `json:"path"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
}

// check is one CI check on a PR: a check run has a status and, once
// completed, a conclusion; a commit status has only a state.
type check struct {
	Name       string `json:"name"`
	Context    string `json:"context"`
	StartedAt  string `json:"startedAt"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	State      string `json:"state"`
}

// ci is the PR's checks in one word: failing, running or green. A PR with
// no checks yet is running: main requires the check job. A run that a newer
// run of the same check replaced is not read: GitHub cancels the first of
// two runs started together, and a re-run answers a failure. The rating
// (ratingStatus) is not a check: a PR that has only it is still running.
func (p pr) ci() string {
	running := !slices.ContainsFunc(p.Checks, func(c check) bool { return c.Context != ratingStatus })
	for _, c := range p.Checks {
		switch {
		case c.Name != "" && slices.ContainsFunc(p.Checks, func(o check) bool { return o.Name == c.Name && o.StartedAt > c.StartedAt }):
		case slices.Contains([]string{"FAILURE", "CANCELLED", "TIMED_OUT", "ACTION_REQUIRED", "STARTUP_FAILURE"}, c.Conclusion),
			c.State == "FAILURE", c.State == "ERROR":
			return "failing"
		case c.State == "PENDING", c.State == "" && c.Status != "COMPLETED":
			running = true
		}
	}
	if running {
		return "running"
	}
	return "green"
}

// prNext is the step the first open PR needs, ahead of any bead: finish
// what is shipping before starting more. benched is the reviewers out of
// budget.
func prNext(prs []pr, benched map[string]bool) (step, bool) {
	if len(prs) == 0 {
		return step{}, false
	}
	p := prs[0]
	w, b, why := bannerWait(p, benched)
	return waitRules[w].step(p, strconv.Itoa(p.Number), b, why), true
}

// waits says p waits on dk or on CI, so the agent can do nothing on it
// now (waitRule.idle). A title to fix is the agent's. The sweep (sweepStep)
// also passes over a draft and a hung check, which a session can act on.
func waits(p pr, benched map[string]bool) bool {
	w, _, _ := bannerWait(p, benched)
	return waitRules[w].idle
}

// wait is what an open PR waits on before it may merge (waitsOn);
// onNothing is nothing, and onTitle is the banner's alone (bannerWait).
type wait int

const (
	onNothing   wait = iota
	onDraft          // it is a draft
	onConflicts      // it conflicts with main
	onFailing        // CI is failing
	onChanges        // a reviewer asked for changes
	onTitle          // its title needs fixing, before it becomes the commit subject
	onHung           // a check has run over hangsAfter
	onUnknown        // GitHub has not yet ruled out a conflict, and CI runs
	onRunning        // CI is running
	onAsk            // the bot its rating calls for is to be asked
	onBot            // that bot was asked and has not reviewed
	onFinding        // a finding has no reply or resolution
	onDK             // dk reviews it
	onBehind         // its head is behind main
	onReplay         // a bead it closes names a replay with no met reading at its head
)

// waitRule is what sdlc does with a PR that waits on one thing: the
// banner's step (prNext), the sweep's action (sweepStep: merge, ask, wait,
// update, fix, skip or dk), whether the agent can do nothing on it now
// (waits), and whether a title to fix comes ahead of it (bannerWait).
type waitRule struct {
	step  func(p pr, n string, b bot, why string) step
	sweep string
	idle  bool
	title bool
}

// sweepMerge is the sweep's action on a PR it may merge (sweepPR).
const sweepMerge = "merge"

// waitRules is the one table the banner, waits and the sweep read.
var waitRules = [...]waitRule{
	onNothing: {sweep: sweepMerge, title: true, step: func(p pr, n string, _ bot, _ string) step {
		why := "CI is green and no review is pending: an agent merges it, unasked, and that makes it live"
		if strings.HasPrefix(p.weight(), "snipe could not") && p.codeLines() > 0 {
			why += "; " + p.weight()
		}
		return step{stage: stageShip, do: "merge #" + n + ": sdlc merge " + n, why: why}
	}},
	// the sweep's merge runs the replay first, and merges on a met reading (replayGate)
	onReplay: {sweep: sweepMerge, step: func(p pr, n string, _ bot, _ string) step {
		return step{stage: stageShip, do: "replay #" + n + ": sdlc sweep -t 0", why: "its bead " + p.Unreplayed + " names a replay with no met reading at its head: the sweep runs it, posts the reading and merges only when it meets the criteria"}
	}},
	onDraft: {sweep: "skip", step: func(_ pr, n string, _ bot, _ string) step {
		return step{stage: stageBuild, do: "finish #" + n + " and mark it ready: gh pr ready " + n, why: "#" + n + " is a draft, and GitHub merges no draft"}
	}},
	onConflicts: {sweep: "fix", step: func(p pr, n string, _ bot, _ string) step {
		return step{stage: stageBuild, do: "rebase " + p.Branch + " onto main and push #" + n, why: "#" + n + " conflicts with main, so GitHub runs no CI on it"}
	}},
	onFailing: {sweep: "fix", step: func(_ pr, n string, _ bot, _ string) step {
		return step{stage: stageBuild, do: "fix CI on #" + n + ": gh pr checks " + n, why: "a failing check means it doesn't work yet, and main takes only green PRs"}
	}},
	onChanges: {sweep: "fix", step: func(_ pr, n string, _ bot, _ string) step {
		return step{stage: stageTest, do: "answer the review on #" + n, why: "a reviewer asked for changes", skill: "sdlc:findings"}
	}},
	onTitle: {step: func(_ pr, n string, _ bot, why string) step {
		return step{stage: stageTest, do: "retitle #" + n + ": gh pr edit " + n + " --title …", why: why + ", and the title becomes the commit subject", skill: "sdlc:ship"}
	}},
	onHung: {sweep: "dk", title: true, step: func(_ pr, n string, _ bot, why string) step {
		return step{stage: stageBuild, do: "see why CI hangs on #" + n + ": gh pr checks " + n, why: why}
	}},
	onUnknown: {sweep: "wait", idle: true, title: true, step: func(_ pr, n string, _ bot, _ string) step {
		return step{stage: stageBuild, do: "run sdlc again for #" + n, why: "GitHub has not yet said whether #" + n + " conflicts with main, and runs no CI until it has"}
	}},
	onRunning: {sweep: "wait", idle: true, title: true, step: func(_ pr, n string, _ bot, _ string) step {
		return step{stage: stageBuild, do: "wait for CI on #" + n + "; sdlc watch wakes the session when it ends", why: "CI has not yet shown that it works"}
	}},
	onAsk: {sweep: "ask", title: true, step: func(p pr, _ string, b bot, _ string) step {
		return reviewStep(p, b, false)
	}},
	onBot: {sweep: "wait", idle: true, title: true, step: func(p pr, _ string, b bot, _ string) step {
		return reviewStep(p, b, true)
	}},
	onFinding: {sweep: "fix", title: true, step: func(_ pr, n string, _ bot, why string) step {
		return step{stage: stageTest, do: "answer the findings on #" + n, why: why, skill: "sdlc:findings"}
	}},
	onDK: {sweep: "dk", idle: true, title: true, step: func(p pr, n string, _ bot, _ string) step {
		return step{stage: stageTest, do: "dk reviews and merges #" + n + ", on GitHub", why: dkWhy(p)}
	}},
	onBehind: {sweep: pluginUpdate, title: true, step: func(_ pr, n string, _ bot, why string) step {
		return step{stage: stageBuild, do: "bring #" + n + " up to main: gh pr update-branch " + n, why: why}
	}},
}

// bannerWait is what p waits on as the banner reads it, with the threads
// it has: waitsOn's wait, or onTitle, with the title's fault as why, ahead
// of a wait that leaves the agent free to fix the title.
func bannerWait(p pr, benched map[string]bool) (wait, bot, string) {
	w, b, why := waitsOn(p, p.Threads, benched)
	if fault := titleFault(p.Title); fault != "" && waitRules[w].title {
		return onTitle, bot{}, fault
	}
	return w, b, why
}

// waitsOn is what an open PR waits on before it may merge, the bot to ask
// or wait for, and why, in merge's words; it is onNothing when it may
// merge. It is the one order the banner (prNext), merge and the sweep
// (sweepStep) read: a draft, a conflict with main, failing CI, changes
// requested, a check running over hangsAfter (hung), a conflict GitHub has
// not yet ruled out (unknown), running CI, the bot its rating calls for
// (ask, or wait on it once asked), a finding with no reply or resolution,
// dk's review, then a head behind main, whose green CI ran on an older
// main. The banner has threads only for the PR it would merge
// (readThreads) and does not ask how far behind a head is.
func waitsOn(p pr, threads []thread, benched map[string]bool) (w wait, b bot, why string) {
	n := strconv.Itoa(p.Number)
	now := time.Now()
	b, asked, due := awaits(p, benched, now)
	ci, hung := p.ci(), p.hung(now)
	switch {
	case p.Draft:
		return onDraft, bot{}, "it is a draft: gh pr ready " + n + " once it is done"
	case p.Mergeable == "CONFLICTING":
		return onConflicts, bot{}, "conflicts with main: rebase " + p.Branch + " onto main and push"
	case ci == "failing":
		return onFailing, bot{}, "CI is failing: gh pr checks " + n
	case p.ReviewDecision == "CHANGES_REQUESTED":
		return onChanges, bot{}, "a reviewer asked for changes"
	case ci == "running" && hung != "":
		return onHung, bot{}, hung + ", so it may never finish: gh pr checks " + n
	case p.Mergeable == "UNKNOWN" && ci == "running":
		return onUnknown, bot{}, "GitHub has not yet said whether it conflicts with main: run sdlc again"
	case ci == "running":
		return onRunning, bot{}, "CI is running: gh pr checks " + n
	case due:
		w := onAsk
		if asked {
			w = onBot
		}
		return w, b, p.weight() + ": " + reviewStep(p, b, asked).do
	}
	// dk is last: a bot's findings are answered before the PR is his
	for _, t := range threads {
		if t.unanswered() {
			return onFinding, bot{}, "the finding on " + t.Path + " by " + t.Comments.Nodes[0].Author.Login + " has no reply and is not resolved"
		}
	}
	if p.level() == "high" {
		return onDK, bot{}, dkWhy(p) + ": dk reviews and merges it, on GitHub"
	}
	if p.Behind > 0 {
		return onBehind, bot{}, fmt.Sprintf("it is %d commits behind main, so its CI did not run on main as it is: gh pr update-branch %s", p.Behind, n)
	}
	if p.Unreplayed != "" {
		return onReplay, bot{}, "the replay of " + p.Unreplayed + " has not met its criteria at its head; sdlc sweep runs it"
	}
	return onNothing, bot{}, ""
}

// hangsAfter is how long a CI check may run before sdlc stops waiting on it.
const hangsAfter = time.Hour

// hung says which of p's checks has run longest over hangsAfter without
// finishing, and for how long, or is "". A check with no start time, as a
// queued one, is waited on.
func (p pr) hung(now time.Time) string {
	var name string
	var longest time.Duration
	for _, c := range p.Checks {
		at, err := time.Parse(time.RFC3339, c.StartedAt)
		if err != nil || at.IsZero() || c.Status == "COMPLETED" || c.State != "" && c.State != "PENDING" {
			continue
		}
		if ran := now.Sub(at); ran > hangsAfter && ran > longest {
			name, longest = cmp.Or(c.Name, c.Context), ran
		}
	}
	if longest == 0 {
		return ""
	}
	return fmt.Sprintf("CI check %s has run for %dh without finishing", name, int(longest.Hours()))
}

// sourceWait is how long a source other than bd may take before the banner
// goes on without it, well inside the hook's 30s.
var sourceWait = 3 * time.Second

// mergedWait is sourceWait for the merged PRs' reads: GitHub takes about 6s
// to give twenty PRs' checks, files and reviews.
var mergedWait = 12 * time.Second

// openPRs reads the repo's open PRs from GitHub. When gh cannot answer, it
// returns a one-line note instead, so the banner still prints.
func openPRs(ctx context.Context) ([]pr, string) {
	// the wait is gh's alone: each rating read has its own (rating)
	gh, cancel := context.WithTimeout(ctx, sourceWait)
	defer cancel()
	var prs []pr
	if err := ghJSON(gh, &prs, "pr", "list", "--state", "open", "--limit", "1000", "--json", prFields); err != nil {
		return nil, "GitHub unavailable: " + why(gh, err)
	}
	var wg sync.WaitGroup
	for i := range prs {
		wg.Go(func() {
			prs[i] = rateRequested(ctx, prs[i], func(ctx context.Context, p pr) pr { r, _ := rating(ctx, p); return r })
		})
	}
	wg.Wait()
	return prs, ""
}

// elsewhereQuery finds the PRs in the owner's other repos that close a
// bead, as ship writes the line, 100 a page.
const elsewhereQuery = `query($q: String!, $endCursor: String) {
  search(query: $q, type: ISSUE, first: 100, after: $endCursor) { pageInfo { hasNextPage endCursor }
    nodes { ... on PullRequest { number title body url headRefName baseRefName } } }
}`

// elsewherePRs reads the open PRs in the owner's other repos whose body has
// a Closes line: a bead of this repo can ship from another, as a mnemd bead
// ships in cc-plugins, and prFor finds it by that line (sdlc-qzd0).
func elsewherePRs(ctx context.Context) ([]pr, error) {
	gh, cancel := context.WithTimeout(ctx, sourceWait)
	defer cancel()
	prs, err := searchElsewhere(gh, "is:open")
	if err != nil {
		return nil, errors.New("PRs in other repos unavailable: " + why(gh, err))
	}
	for i := range prs {
		prs[i].State = "OPEN"
	}
	return prs, nil
}

// searchElsewhere is the PRs in the owner's other repos that match state,
// GitHub search qualifiers, and close a bead of this repo's prefix, every
// page: the owner's repos merge hundreds of PRs in 14 days, and few close
// this repo's beads. With no prefix read, it is those closing any bead.
func searchElsewhere(ctx context.Context, state string) ([]pr, error) {
	var pages []struct {
		Data struct {
			Search struct {
				Nodes []pr `json:"nodes"`
			} `json:"search"`
		} `json:"data"`
	}
	closing := `"Closes:"`
	if prefix, err := command(ctx, "bd", "config", "get", "issue_prefix"); err == nil && prefix != "" {
		closing = `"Closes: ` + prefix + `-"`
	}
	q := `user:{owner} is:pr ` + state + ` -repo:{owner}/{repo} ` + closing
	err := ghJSON(ctx, &pages, "api", "graphql", "--paginate", "--slurp", "-F", "q="+q, "-f", "query="+elsewhereQuery)
	var prs []pr
	for _, p := range pages {
		prs = append(prs, p.Data.Search.Nodes...)
	}
	for i := range prs {
		prs[i].Elsewhere = true
	}
	return prs, err
}

// readThreads reads the review threads of the PR the banner would name to
// merge: the first the agent can act on, when it waits on nothing else. It
// is one read inside sourceWait; when it fails the PR keeps none, and the
// banner names the step it would without them.
func readThreads(ctx context.Context, prs []pr, benched map[string]bool) {
	i := slices.IndexFunc(prs, func(p pr) bool { return !waits(p, benched) })
	if i < 0 {
		return
	}
	if w, _, _ := waitsOn(prs[i], nil, benched); w != onNothing {
		return
	}
	gh, cancel := context.WithTimeout(ctx, sourceWait)
	defer cancel()
	if threads, err := prThreads(gh, strconv.Itoa(prs[i].Number)); err == nil {
		prs[i].Threads = threads
	}
}

// mainRed is the job that failed in the last finished run of check.yml on
// main that was not cancelled (the workflow's name when no job says it
// failed), or "" while main is green or when gh cannot say: a read that fails
// stops nothing (epic sdlc-gtj, R31; NFR-6).
func mainRed(ctx context.Context) string {
	gh, cancel := context.WithTimeout(ctx, sourceWait)
	defer cancel()
	type ghRun struct {
		DatabaseID int `json:"databaseId"`
		Conclusion string
	}
	var runs []ghRun
	if ghJSON(gh, &runs, "run", "list", "--workflow", "check.yml", "--branch", "main", "--status", "completed", "--limit", "10", "--json", "databaseId,conclusion") != nil {
		return ""
	}
	// a run a newer one cancelled says nothing of main (R40)
	runs = slices.DeleteFunc(runs, func(r ghRun) bool { return r.Conclusion == "cancelled" })
	if len(runs) == 0 || runs[0].Conclusion != "failure" {
		return ""
	}
	var run struct {
		Jobs []struct{ Name, Conclusion string }
	}
	if ghJSON(gh, &run, "run", "view", strconv.Itoa(runs[0].DatabaseID), "--json", "jobs") != nil {
		return ""
	}
	for _, j := range run.Jobs {
		if j.Conclusion == "failure" {
			return j.Name
		}
	}
	return "check.yml"
}

// mergedPRs reads the PRs merged in the last 14 days, for the beads they
// close: the window mergedFindings reads, chosen by merge date, since gh
// lists by creation and a PR dk merges days after it opened would fall past
// a count (sdlc-8okz.7). It reads only what says which beads; closeMerged
// reads the rest of a PR that closes one (about 2s for 240 PRs, against
// 10s with reviews and checks). When gh cannot answer, it returns a
// one-line note instead, so the banner says it could not check.
func mergedPRs(ctx context.Context) ([]pr, string) {
	gh, cancel := mergedRead(ctx)
	defer cancel()
	var prs []pr
	since := "merged:>=" + time.Now().Add(-14*24*time.Hour).UTC().Format(time.DateOnly)
	// 1000 is the most a GitHub search returns
	if err := ghJSON(gh, &prs, "pr", "list", "--state", "merged", "--search", since, "--limit", "1000", "--json", "number,body,baseRefName"); err != nil {
		return nil, "merged PRs unavailable, so a bead they closed may still show open: " + why(gh, err)
	}
	// a bead of this repo shipped from another closes when that PR merges
	// on GitHub, where nothing closes it (sdlc-qzd0)
	elsewhere, err := searchElsewhere(gh, "is:merged "+since)
	if err != nil {
		return nil, "merged PRs in other repos unavailable, so a bead they closed may still show open: " + why(gh, err)
	}
	return slices.Concat(prs, elsewhere), ""
}

// mergedThreadsQuery reads the review threads of the PRs its search $q
// finds, 100 PRs a page: 50 threads of 50 comments each keeps a page under
// GitHub's 500,000 nodes, and a page costs a round trip.
const mergedThreadsQuery = `query($q: String!, $endCursor: String) {
  search(query: $q, type: ISSUE, first: 100, after: $endCursor) { pageInfo { hasNextPage endCursor }
    nodes { ... on PullRequest { number mergedAt
      reviewThreads(first: 50) { nodes { ` + threadFields + ` } } } } }
}`

// mergedPR is a merged PR and its review threads.
type mergedPR struct {
	Number   int       `json:"number"`
	MergedAt time.Time `json:"mergedAt"`
	Threads  struct {
		Nodes []thread `json:"nodes"`
	} `json:"reviewThreads"`
}

// mergedRead is ctx for a merged PRs' read: it ends after mergedWait, and why
// then names that wait.
func mergedRead(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeoutCause(ctx, mergedWait, errors.New("no answer in "+mergedWait.String()))
}

// mergedFindings is one line for each PR merged in the 14 days before now
// with a finding unanswered, naming its file: merge sees only open PRs, so
// a finding posted after the merge, or a PR dk merged first, would
// otherwise go unanswered. When gh cannot answer, it returns a note.
func mergedFindings(ctx context.Context, now time.Time) []string {
	gh, cancel := mergedRead(ctx)
	defer cancel()
	// the search finds only PRs merged in the window, so its pages are few
	var pages []struct {
		Data struct {
			Search struct {
				Nodes []mergedPR `json:"nodes"`
			} `json:"search"`
		} `json:"data"`
	}
	q := "repo:{owner}/{repo} is:pr is:merged merged:>=" + now.Add(-14*24*time.Hour).UTC().Format(time.DateOnly)
	if err := ghJSON(gh, &pages, "api", "graphql", "--paginate", "--slurp", "-F", "q="+q, "-f", "query="+mergedThreadsQuery); err != nil {
		return []string{"merged PRs' findings unavailable: " + why(gh, err)}
	}
	var prs []mergedPR
	for _, p := range pages {
		prs = append(prs, p.Data.Search.Nodes...)
	}
	return unansweredMerged(prs, now)
}

// unansweredMerged is mergedFindings' lines for prs.
func unansweredMerged(prs []mergedPR, now time.Time) []string {
	var lines []string
	for _, p := range prs {
		if now.Sub(p.MergedAt) > 14*24*time.Hour {
			continue
		}
		if i := slices.IndexFunc(p.Threads.Nodes, thread.unanswered); i >= 0 {
			lines = append(lines, fmt.Sprintf("#%d merged with a finding unanswered on %s: /sdlc:findings %d", p.Number, p.Threads.Nodes[i].Path, p.Number))
		}
	}
	return lines
}

// closeMerged closes each bead a merged PR closes and bd still holds open,
// naming the PR, one line each, and is false when one stays open. sdlc
// merge closes a PR's beads, but dk merges on GitHub, where nothing does,
// so the report does it. Such a PR whose rating called for a bot, with no
// bot review, says so on the PR (unreviewed); while it cannot, or cannot
// read the rating, its beads stay open, so the next report tries again. A PR merged into a branch
// other than main shipped nothing (R2): its beads stay open, and it says
// so, unless a PR merged into main closes them too. Such a PR is tried for
// the note while it lacks one, even once main has closed its beads.
func closeMerged(ctx context.Context, merged []pr, open []bead) (said []string, ok bool) {
	ok = true
	type viewed struct {
		p      pr
		ids    []string
		owes   bool   // its note
		failed string // why its view failed, or ""
	}
	vs := make([]viewed, len(merged))
	var wg sync.WaitGroup
	for i := range merged {
		p := &merged[i]
		v := &vs[i]
		v.p = *p
		v.ids = slices.DeleteFunc(closes(p.Body), func(id string) bool {
			return !slices.ContainsFunc(open, func(b bead) bool { return b.ID == id })
		})
		// a PR in another repo is read in full, and noted, by that repo's report
		v.owes = p.Base != branchMain && len(closes(p.Body)) > 0 && !p.Elsewhere
		if (len(v.ids) > 0 || v.owes) && !p.Elsewhere {
			wg.Go(func() { // each a round trip, so they run side by side
				gh, cancel := context.WithTimeout(ctx, sourceWait)
				defer cancel()
				if err := ghJSON(gh, &v.p, "pr", "view", strconv.Itoa(p.Number), "--json", mergedFields); err != nil {
					v.failed = why(gh, err)
				}
			})
		}
	}
	wg.Wait()
	for k := range vs {
		v := &vs[k]
		p, ids := v.p, v.ids
		// a PR that closes no open bead is only owed its note, which
		// the next report tries again: its read stops no sweep
		if v.failed != "" && len(ids) > 0 {
			said, ok = append(said, fmt.Sprintf("#%d merged, but it is not read: %s", p.Number, v.failed)), false
		}
		if v.failed != "" {
			continue
		}
		if (len(ids) > 0 || v.owes && !settled(p)) && !p.Elsewhere {
			r, err := rating(ctx, p)
			if err != nil {
				said, ok = append(said, fmt.Sprintf("#%d merged, but its rating is not read: %s", p.Number, why(ctx, err))), false
				continue
			}
			if err := sayUnreviewed(ctx, r); err != nil {
				said, ok = append(said, err.Error()), false
				continue
			}
		}
		if p.Base != branchMain {
			for _, id := range ids {
				if !slices.ContainsFunc(merged, func(q pr) bool { return q.Base == branchMain && slices.Contains(closes(q.Body), id) }) {
					said = append(said, leftOpen(id, p))
				}
			}
			continue
		}
		for _, id := range ids {
			if err := closeBead(ctx, p, id); err != nil {
				said, ok = append(said, err.Error()), false
				continue
			}
			said = append(said, "closed "+id+": "+p.ref()+" merged")
		}
	}
	return said, ok
}

// mergedFields is what closeMerged reads of a merged PR that closes a bead:
// its rating and whether a bot reviewed it.
const mergedFields = "number,title,body,baseRefName,headRefOid,statusCheckRollup,files,comments,reviews"

// prFields is what the engine reads of a PR.
const prFields = "number,state,isDraft,title,body,headRefName,baseRefName,headRefOid,statusCheckRollup,reviewDecision,mergeable,files,comments,reviews,reviewRequests,url,createdAt"

// why is the short reason a source failed.
func why(ctx context.Context, err error) string {
	var exit *exec.ExitError
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		if c := context.Cause(ctx); !errors.Is(c, ctx.Err()) {
			return c.Error()
		}
		return "no answer in " + sourceWait.String()
	case errors.Is(err, exec.ErrNotFound):
		return "not installed"
	case errors.As(err, &exit) && len(exit.Stderr) > 0:
		line, _, _ := strings.Cut(strings.TrimSpace(string(exit.Stderr)), "\n")
		return line
	}
	return err.Error()
}

// dkReviews is what a PR touches that only dk reviews: the gate, the
// always-on hooks and settings, since a hook runs in every session. rate
// (review.go) reads it. Not SPEC.md or AGENTS.md: there only a changed rule
// is his (rules, review.go). Not .claude-plugin/: a version bump only carries reviewed
// changes. A name ending in "/" is a directory at the root. The module map
// holds a repo's walls and test ceilings (mnemd); a repo without one is not
// affected, and a diff that only adds leaf entries to it is rated like code
// (leavesOnly, review.go).
var dkReviews = []string{"CLAUDE.md", ".claude/", "hooks/", "bin/sdlc", "Makefile", ".golangci.yml", ".github/", moduleMap}

// ref is how a line in this repo names p: "#205", or "cc-plugins#205" for a
// PR in another repo.
func (p pr) ref() string {
	if p.Elsewhere {
		return p.name()
	}
	return "#" + strconv.Itoa(p.Number)
}

// name is p as a note across repos names it, "sdlc#205", or "#205" when
// its URL was not read.
func (p pr) name() string {
	repo, _, _ := strings.Cut(strings.TrimPrefix(p.URL, "https://github.com/"), "/pull/")
	if _, r, ok := strings.Cut(repo, "/"); ok {
		return r + "#" + strconv.Itoa(p.Number)
	}
	return "#" + strconv.Itoa(p.Number)
}
