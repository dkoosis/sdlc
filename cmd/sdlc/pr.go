package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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
	Author         struct {
		Login string `json:"login"`
	} `json:"author"` // who opened it: with the repo's owner, the logins whose dkSaid comment counts
	Reviews []say `json:"reviews"`
	// ReviewRequests is who is asked to review and has not yet answered.
	ReviewRequests []struct {
		Login string `json:"login"`
	} `json:"reviewRequests"`
	// Mergeable is CONFLICTING when the PR conflicts with main; GitHub then
	// runs no CI on it, as it has no merge commit to run on. It is UNKNOWN
	// while GitHub is still working that out, seconds after a push.
	Mergeable string `json:"mergeable"`
	URL       string `json:"url"`
	// Rating is the rating on the PR's head, "<level>: <why>" (rated,
	// rating.go); "" when the head carries none.
	Rating string `json:"-"`
	// Rules is the rules the diff changes, "" for none (rules, rules.go).
	Rules string `json:"-"`
	// Requested is when a bot asked by review request was last requested,
	// from the PR's timeline or sdlc's record (requested, review.go); zero
	// when neither says.
	Requested time.Time `json:"-"`
	// Behind is how many commits main has that the head lacks (readPR,
	// merge.go); 0 when the banner lists PRs, which does not ask.
	Behind int `json:"-"`
	// Unreplayed is a bead it closes whose replay has no met reading at its
	// head, "" for none (unreplayed).
	Unreplayed string `json:"-"`
	// ReplayProse is true when that bead's Replay line names no command in
	// backticks, so no sweep can run it (sdlc-nk2y).
	ReplayProse bool `json:"-"`
	// RatingUnread is true when the head's rating exists but GitHub did not
	// give it, so the gate is not written.
	RatingUnread bool `json:"-"`
	// Threads is the PR's review threads: the banner reads them only for
	// the PR it would merge (readThreads).
	Threads []thread `json:"-"`
	// Elsewhere is whether the PR is in another repo
	// (searchElsewhereIn), where this checkout's number would name another PR.
	Elsewhere bool `json:"-"`
	// Foreign is whether that repo is another owner's, where the sweep
	// merges nothing (sdlc-aeyw).
	Foreign bool `json:"-"`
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
	// DetailsURL is a check run's page; an Actions run's names the run
	// (stalledRun).
	DetailsURL string `json:"detailsUrl"`
}

// notCI says whether c is one of sdlc's own statuses, the rating
// (ratingStatus) or the gate (gateStatus), not a check CI ran.
func notCI(c check) bool { return c.Context == ratingStatus || c.Context == gateStatus }

// replaces says whether run o of a check replaces run c of it: o has not
// finished and c has, else o started later. A queued re-run has no start time
// yet (gh gives 0001-01-01), so its start alone would leave the failure it
// answers standing.
func replaces(o, c check) bool {
	if done(o) != done(c) {
		return done(c)
	}
	return o.StartedAt > c.StartedAt
}

// done says whether a check run has finished. A status context (State) has
// no run status, so it counts as finished.
func done(c check) bool { return c.Status == "" || c.Status == "COMPLETED" }

// hasCI says whether any check on the PR's head is CI's: not sdlc's own, nor
// one skipped outside Actions. A review bot posts its skip seconds after a
// push, before CI shows, and GitHub refuses a merge asked for then
// (sdlc-83oo). A job its workflow skipped is an Actions run, so it counts.
func (p pr) hasCI() bool {
	return slices.ContainsFunc(p.Checks, func(c check) bool {
		return !notCI(c) && (c.Conclusion != "SKIPPED" || actionsRun.MatchString(c.DetailsURL))
	})
}

// counts says whether ci reads c: a check CI ran that no newer run of the
// same check replaced.
func (p pr) counts(c check) bool {
	return !notCI(c) && (c.Name == "" || !slices.ContainsFunc(p.Checks, func(o check) bool { return o.Name == c.Name && replaces(o, c) }))
}

// failed says whether a check ended any way that makes CI fail.
func failed(c check) bool {
	return slices.Contains([]string{"FAILURE", "CANCELLED", "TIMED_OUT", "ACTION_REQUIRED", "STARTUP_FAILURE"}, c.Conclusion) ||
		c.State == "FAILURE" || c.State == "ERROR"
}

// ciRunning is what ci says of CI that has not finished.
const ciRunning = "running"

// ci is the PR's checks in one word: failing, running or green. A PR with
// no checks yet is running: main requires the check job. A run that a newer
// run of the same check replaced is not read: GitHub cancels the first of
// two runs started together, and a re-run answers a failure, queued or
// started (replaces). The rating (ratingStatus) and the gate (gateStatus)
// are not checks: a PR that has only them, or only them and a bot's skipped
// check (hasCI), is still running, and a failing gate does not make its CI
// fail.
func (p pr) ci() string {
	running := !p.hasCI()
	for _, c := range p.Checks {
		switch {
		case !p.counts(c):
		case failed(c):
			return "failing"
		case c.State == "PENDING", c.State == "" && c.Status != "COMPLETED":
			running = true
		}
	}
	if running {
		return ciRunning
	}
	return "green"
}

// sourceWait is how long a source other than bd may take before the banner
// goes on without it, well inside the hook's 30s. SDLC_SOURCE_WAIT, a
// test's, sets it: on a loaded CI runner a fake gh took over 3s to answer,
// and the banner gained a line a test did not expect (sdlc-c5i6).
var sourceWait = func() time.Duration {
	if d, err := time.ParseDuration(os.Getenv("SDLC_SOURCE_WAIT")); err == nil {
		return d
	}
	return 3 * time.Second
}()

// mergedWait is how long the sweep, which no one waits on, gives each read of
// a long list of PRs: 14 days of a busy repo's merged PRs, 1.6 MB, took 3s to
// 5s on a quiet Mac and over 12s with three builders running (sdlc-da2v).
var mergedWait = 30 * time.Second

// shownWait is mergedWait for a read someone waits on: the banner, inside its
// hook's 30s, sdlc status or one PR's lookup. GitHub takes about 6s to give
// twenty PRs' checks, files and reviews.
var shownWait = 12 * time.Second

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

// prUnread starts what beadPR says when it could not tell.
const prUnread = "its PR on GitHub not read: "

// beadPR is bead b's PR in this repo as GitHub has it now, one merged since
// before an open one, or nil for none: those on b's branch, and those whose
// text names b, as a PR on a branch its builder named itself. A PR merged
// before since is an earlier round's, as a bead reopened after its PR
// merged, and is passed over. unread says why it could not tell, "" when
// it could. Its two reads take about 2s; it runs once a build, so it waits shownWait.
func beadPR(ctx context.Context, b bead, since time.Time) (p *pr, unread string) {
	gh, cancel := within(ctx, shownWait)
	defer cancel()
	reads := [][]string{{"--head", branchName(b)}, {"--search", `"` + b.ID + `"`}}
	found := make([]pr, 0, len(reads))
	var whys []string // each read's failure, once
	for _, by := range reads {
		var prs []pr
		args := append(append([]string{"pr", "list", "--state", "all"}, by...), "--json", "number,state,mergedAt,title,headRefName,body,url")
		raw, err := command(gh, "gh", args...)
		if err == nil {
			err = decode(raw, &prs)
		}
		if err != nil && !slices.Contains(whys, why(gh, err)) {
			whys = append(whys, why(gh, err))
		}
		found = append(found, prs...)
	}
	if len(whys) > 0 {
		unread = prUnread + strings.Join(whys, "; ")
	}
	for i := range found {
		switch q := &found[i]; {
		case prFor(found[i:i+1], b.ID) == nil:
		case q.State == prMerged && !q.MergedAt.Before(since.Truncate(time.Second)): // GitHub gives whole seconds
			return q, ""
		case q.State == prOpen && p == nil:
			p = q
		}
	}
	if p != nil {
		return p, ""
	}
	return nil, unread
}

// searchPRsIn is the PRs GitHub's search q finds in the repo at dir, ""
// for this one, whose {owner} and {repo} gh fills in, every page of 100,
// each read as fields: the one GraphQL search both PRs in other repos and
// merged PRs' findings run.
func searchPRsIn[T any](ctx context.Context, dir, q, fields string) ([]T, error) {
	query := `query($q: String!, $endCursor: String) {
  search(query: $q, type: ISSUE, first: 100, after: $endCursor) { pageInfo { hasNextPage endCursor }
    nodes { ... on PullRequest { ` + fields + ` } } }
}`
	var pages []struct {
		Data struct {
			Search struct {
				Nodes []T `json:"nodes"`
			} `json:"search"`
		} `json:"data"`
	}
	raw, err := commandIn(ctx, dir, "gh", "api", "graphql", "--paginate", "--slurp", "-F", "q="+q, "-f", "query="+query)
	if err == nil {
		err = decode(raw, &pages)
	}
	var nodes []T
	for _, p := range pages {
		nodes = append(nodes, p.Data.Search.Nodes...)
	}
	return nodes, err
}

// elsewherePRs reads the open PRs in other repos whose body has
// a Closes line: a bead of this repo can ship from another, as a mnemd bead
// ships in cc-plugins, and prFor finds it by that line (sdlc-qzd0). It
// waits up to wait: the banner's sourceWait, or the sweep's mergedWait,
// since GitHub's search across repos took over 3s all night and the sweep
// built beads already in review elsewhere (sdlc-khxw). With an error it
// still gives the PRs that one of its two searches found.
func elsewherePRs(ctx context.Context, wait time.Duration) ([]pr, error) {
	prs, err := searchElsewhereIn(ctx, "", "is:open", wait)
	for i := range prs {
		prs[i].State = prOpen
	}
	if err != nil {
		return prs, fmt.Errorf("PRs in other repos unavailable: %w", err)
	}
	return prs, nil
}

// issuePrefix is the bead prefix of the repo at dir, "" for this one: read
// from .beads/config.yaml, where bd keeps it, because a bd call waits on the
// beads database's lock behind every other bd call of a sweep and took 9s
// of the 3s sourceWait, so the read of other repos' PRs never got to ask
// GitHub. When the file has none, bd says. The error is only for a bd that
// gave no answer in ctx's time; one that fails otherwise gives no prefix.
func issuePrefix(ctx context.Context, dir string) (string, error) {
	if v := configPrefix(dir); v != "" {
		return v, nil
	}
	prefix, err := commandIn(ctx, dir, "bd", "config", "get", "issue_prefix")
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "", errors.New("bd config get issue_prefix: " + why(ctx, err))
	}
	return prefix, nil
}

// configPrefix is the bead prefix the .beads/config.yaml of the repo at dir
// gives, or "".
func configPrefix(dir string) string {
	if b, err := os.ReadFile(filepath.Join(dir, ".beads", "config.yaml")); err == nil {
		for line := range strings.SplitSeq(string(b), "\n") {
			if v, ok := strings.CutPrefix(line, "issue-prefix:"); ok {
				if v = strings.Trim(strings.TrimSpace(v), `"'`); v != "" {
					return v
				}
			}
		}
	}
	return ""
}

// searchElsewhereIn is the PRs in the owner's repos other than the one at
// dir, "" for this one, and the signed-in author's in other owners' repos
// (sdlc-aeyw), that match state, GitHub search qualifiers, and
// close a bead of that repo's prefix, every page: the owner's repos merge
// hundreds of PRs in 14 days, and few close the repo's beads. With no
// prefix read, it is those closing any bead. GitHub's search has no "or"
// across the two, so they are two searches, run side by side. The prefix's
// bd lookup and GitHub each have all of wait, and the error says which of the
// two did not answer (sdlc-5jww).
func searchElsewhereIn(ctx context.Context, dir, state string, wait time.Duration) ([]pr, error) {
	bd, cancelBD := within(ctx, wait)
	defer cancelBD()
	prefix, err := issuePrefix(bd, dir)
	if err != nil {
		return nil, err
	}
	gh, cancel := withinGitHub(ctx, wait)
	defer cancel()
	closing := `"Closes:"`
	if prefix != "" {
		closing = `"Closes: ` + prefix + `-"`
	}
	search := func(where string) ([]pr, error) {
		// the fields a Closes line, prFor and busyEpics read
		return searchPRsIn[pr](gh, dir, `is:pr `+state+` `+where+` `+closing, "number isDraft title body url headRefName headRefOid baseRefName mergedAt")
	}
	var foreign []pr
	var ferr error
	var wg sync.WaitGroup
	wg.Go(func() { foreign, ferr = search(`author:@me -user:{owner}`) })
	prs, err := search(`user:{owner} -repo:{owner}/{repo}`)
	wg.Wait()
	own := len(prs)
	prs = append(prs, foreign...)
	for i := range prs {
		prs[i].Elsewhere, prs[i].Foreign = true, i >= own
	}
	if err = cmp.Or(err, ferr); err != nil {
		return prs, errors.New(why(gh, err))
	}
	return prs, nil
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

// mainRed is the job that failed in the last finished run on main that was
// not cancelled of check.yml or of any workflow with a schedule trigger, as
// another repo's daily audit.yml (the workflow's name when no job says it
// failed), or "" while each is green or when gh cannot say: a read that
// fails stops nothing (epic sdlc-gtj, R31; NFR-6).
func mainRed(ctx context.Context) string {
	job, _ := mainRedRunning(ctx)
	return job
}

// mainRedRunning is mainRed and, when a newer run of the red workflow on
// main has not finished, that run's ID: the sweep waits for it, since it may
// be the fix's push run after a red schedule run (sdlc-ulq0).
func mainRedRunning(ctx context.Context) (job string, running int) {
	for _, wf := range redWatched(ctx) {
		// each workflow gets its own wait, so a red audit read third is still read
		gh, cancel := context.WithTimeout(ctx, sourceWait)
		job, running = workflowRed(gh, wf)
		cancel()
		if job != "" {
			return job, running
		}
	}
	return "", 0
}

// redWatched is check.yml and each other workflow of the repo that runs on a
// schedule.
func redWatched(ctx context.Context) []string {
	wfs := []string{"check.yml"}
	root, err := repoRoot(ctx)
	if err != nil {
		return wfs
	}
	files, _ := filepath.Glob(filepath.Join(root, ".github", "workflows", "*.y*ml"))
	for _, f := range files {
		data, err := os.ReadFile(f)
		if name := filepath.Base(f); err == nil && name != "check.yml" && scheduled.Match(data) {
			wfs = append(wfs, name)
		}
	}
	return wfs
}

// scheduled finds a workflow's schedule trigger: a "schedule:" key under on.
var scheduled = regexp.MustCompile(`(?m)^\s+schedule:`)

// workflowRed is the job that failed in wf's last finished run on main that
// was not cancelled, wf when no job says, or "", and the ID of the newest
// run newer than that one that has not finished, or 0.
func workflowRed(gh context.Context, wf string) (string, int) {
	type ghRun struct {
		DatabaseID int `json:"databaseId"`
		Conclusion string
	}
	var runs []ghRun
	if ghJSON(gh, &runs, "run", "list", "--workflow", wf, "--branch", "main", "--limit", "10", "--json", "databaseId,conclusion") != nil {
		return "", 0
	}
	// a run a newer one cancelled says nothing of main (R40)
	runs = slices.DeleteFunc(runs, func(r ghRun) bool { return r.Conclusion == "cancelled" })
	running := 0
	for len(runs) > 0 && runs[0].Conclusion == "" { // not finished: no conclusion yet
		if running == 0 {
			running = runs[0].DatabaseID
		}
		runs = runs[1:]
	}
	if len(runs) == 0 || runs[0].Conclusion != "failure" {
		return "", 0
	}
	var run struct {
		Jobs []struct{ Name, Conclusion string }
	}
	if ghJSON(gh, &run, "run", "view", strconv.Itoa(runs[0].DatabaseID), "--json", "jobs") != nil {
		return "", 0
	}
	for _, j := range run.Jobs {
		if j.Conclusion == "failure" {
			return j.Name, running
		}
	}
	return wf, running
}

// mergedPRs reads the PRs merged in the last 14 days, for the beads they
// close: the window mergedFindings reads, chosen by merge date, since gh
// lists by creation and a PR dk merges days after it opened would fall past
// a count (sdlc-8okz.7). It reads only what says which beads; closeMerged
// reads the rest of a PR that closes one (about 2s for 240 PRs, against
// 10s with reviews and checks). When gh cannot answer, it returns a
// one-line note instead, so the banner says it could not check. Its two
// reads run side by side, each with all of wait, so a slow list takes no time
// from the search of other repos (sdlc-da2v).
func mergedPRs(ctx context.Context, wait time.Duration) ([]pr, string) {
	var prs, elsewhere []pr
	var elsewhereNote string
	since := "merged:>=" + time.Now().Add(-14*24*time.Hour).UTC().Format(time.DateOnly)
	var wg sync.WaitGroup
	wg.Go(func() {
		// a bead of this repo shipped from another closes when that PR merges
		// on GitHub, where nothing closes it (sdlc-qzd0)
		var err error
		if elsewhere, err = searchElsewhereIn(ctx, "", "is:merged "+since, wait); err != nil {
			elsewhereNote = "merged PRs in other repos unavailable, so a bead they closed may still show open: " + err.Error()
		}
	})
	gh, cancel := withinGitHub(ctx, wait)
	defer cancel()
	// 1000 is the most a GitHub search returns
	err := ghJSON(gh, &prs, "pr", "list", "--state", "merged", "--search", since, "--limit", "1000", "--json", "number,body,baseRefName,mergedAt,headRefName,headRefOid")
	note := ""
	if err != nil {
		note = "merged PRs unavailable, so a bead they closed may still show open: " + why(gh, err)
	}
	wg.Wait()
	if note = cmp.Or(note, elsewhereNote); note != "" {
		return nil, note
	}
	return slices.Concat(prs, elsewhere), ""
}

// mergedThreadsFields reads a merged PR's review threads: 50 threads of 50
// comments each keeps a page of 100 PRs under GitHub's 500,000 nodes, and a
// page costs a round trip.
const mergedThreadsFields = `number mergedAt
      reviewThreads(first: 50) { nodes { ` + threadFields + ` } }`

// mergedPR is a merged PR and its review threads.
type mergedPR struct {
	Number   int       `json:"number"`
	MergedAt time.Time `json:"mergedAt"`
	Threads  struct {
		Nodes []thread `json:"nodes"`
	} `json:"reviewThreads"`
}

// within is ctx for one read: it ends after wait, and why then names that
// wait.
func within(ctx context.Context, wait time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeoutCause(ctx, wait, errors.New("no answer in "+wait.String()))
}

// withinGitHub is within for a read of GitHub, and why then says it was
// GitHub that did not answer.
func withinGitHub(ctx context.Context, wait time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeoutCause(ctx, wait, errors.New("GitHub: no answer in "+wait.String()))
}

// mergedFindings is one line for each PR merged in the 14 days before now
// with a finding unanswered, naming its file: merge sees only open PRs, so
// a finding posted after the merge, or a PR dk merged first, would
// otherwise go unanswered. When gh cannot answer, it returns a note.
func mergedFindings(ctx context.Context, now time.Time) []string {
	gh, cancel := within(ctx, shownWait)
	defer cancel()
	// the search finds only PRs merged in the window, so its pages are few
	q := "repo:{owner}/{repo} is:pr is:merged merged:>=" + now.Add(-14*24*time.Hour).UTC().Format(time.DateOnly)
	prs, err := searchPRsIn[mergedPR](gh, "", q, mergedThreadsFields)
	if err != nil {
		return []string{"merged PRs' findings unavailable: " + why(gh, err)}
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
// naming the PR, one line each. unclosed is the beads bd did not close,
// each said with what settles it (staysOpen), or with the clause its PR
// left unticked (unmet); ok is false when a PR could not be read or noted,
// so which beads it closes is not settled. sdlc
// merge closes a PR's beads, but dk merges on GitHub, where nothing does,
// so the report does it. A bead closed since its PR merged and open
// again, reopened for another round, stays open (reopenedSince), and so does
// one whose history bd did not give within historyWait. Such a PR whose rating called for a bot, with no
// bot review, says so on the PR (unreviewed); while it cannot, or cannot
// read the rating, its beads stay open, so the next report tries again. A PR merged into a branch
// other than main shipped nothing (R2), so it is passed over; one in
// another repo, whose default branch may not be main, leaves its beads
// open and says so, unless a PR merged into main closes them too.
func closeMerged(ctx context.Context, merged []pr, open []bead, historyWait time.Duration) (said []string, unclosed map[string]bool, ok bool) {
	unclosed, ok = map[string]bool{}, true
	merged = slices.DeleteFunc(slices.Clone(merged), func(p pr) bool { return p.Base != branchMain && !p.Elsewhere })
	type viewed struct {
		p      pr
		ids    []string
		failed string            // why its view failed, or ""
		unread map[string]string // why bd did not give each id's history, or ""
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
		// a PR in another repo is read in full, and noted, by that repo's
		// report; decided before the goroutine below may change v.ids
		view := len(v.ids) > 0 && !p.Elsewhere
		if len(v.ids) > 0 && !p.MergedAt.IsZero() {
			wg.Go(func() { // a bead reopened since is an earlier round's
				v.unread = map[string]string{}
				v.ids = slices.DeleteFunc(v.ids, func(id string) (again bool) {
					again, v.unread[id] = reopenedSince(ctx, id, p.MergedAt, historyWait)
					return again
				})
			})
		}
		if view {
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
		unread := func(line string) { // its beads merged, so none is to build
			said, ok = append(said, line), false
			for _, id := range ids {
				unclosed[id] = true
			}
		}
		if v.failed != "" {
			unread(fmt.Sprintf("#%d merged, but it is not read: %s", p.Number, v.failed))
			continue
		}
		if len(ids) > 0 && !p.Elsewhere {
			r, err := rating(ctx, p)
			if err != nil {
				unread(fmt.Sprintf("#%d merged, but its rating is not read: %s", p.Number, why(ctx, err)))
				continue
			}
			if err := sayUnreviewed(ctx, r); err != nil {
				unread(err.Error())
				continue
			}
		}
		if p.Base != branchMain { // another repo's, as the filter above leaves only those
			for _, id := range ids {
				if !slices.ContainsFunc(merged, func(q pr) bool { return q.Base == branchMain && slices.Contains(closes(q.Body), id) }) {
					said = append(said, leftOpen(id, p))
				}
			}
			continue
		}
		for _, id := range ids {
			// the newest PR's boxes say whether the bead is done, not an earlier round's
			if slices.ContainsFunc(merged, func(q pr) bool {
				return q.Base == branchMain && q.MergedAt.After(p.MergedAt) && slices.Contains(closes(q.Body), id)
			}) {
				continue
			}
			if u := v.unread[id]; u != "" { // it may be reopened for more work, and the next pass asks again (sdlc-da2v)
				said = append(said, id+" stays open: whether it was reopened since "+p.ref()+" merged: not read: bd history: "+u)
				unclosed[id] = true
				continue
			}
			qs, err := closeBead(ctx, p, id)
			for _, q := range qs {
				said = append(said, "closed "+q+": dk said go on "+p.ref())
			}
			if u, held := errors.AsType[unmet](err); held {
				said = append(said, u.Error())
				unclosed[id] = true
				continue
			}
			if err != nil {
				line, _ := staysOpen(ctx, p, id, err)
				said = append(said, line)
				unclosed[id] = true
				continue
			}
			said = append(said, "closed "+id+": "+p.ref()+" merged")
		}
	}
	return said, unclosed, ok
}

// mergedOpen is the open beads of all that a PR of merged closes on main, but
// one reopened since: closeMerged closes them, or says bd will not, before
// the sweep picks a bead, so none is built. A bead whose history bd did not
// give is left out, and unread says so.
func mergedOpen(ctx context.Context, merged []pr, all []bead) (out map[string]bool, unread string) {
	byID := indexBeads(all)
	var late []string
	out = map[string]bool{}
	for i := range merged {
		p := &merged[i]
		if p.Base != branchMain {
			continue
		}
		for _, id := range closes(p.Body) {
			if b, ok := byID[id]; !ok || b.Status == statusClosed || out[id] {
				continue
			}
			again, unread := false, ""
			if !p.MergedAt.IsZero() {
				again, unread = reopenedSince(ctx, id, p.MergedAt, sourceWait)
			}
			if unread != "" {
				late = append(late, "whether "+id+" was reopened since "+p.ref()+" merged: not read: bd history: "+unread)
			} else if !again {
				out[id] = true
			}
		}
	}
	return out, strings.Join(late, "\n")
}

// openChild and openBlocker find bd's refusal to close a bead over its open
// children, whose number it gives, or its open blockers, whose ids it gives.
// The refusal ends the error, which starts with the PR's title in --reason.
var (
	openChild   = regexp.MustCompile(`cannot close \S+: (\d+ open child issue\(s\)); [^;]*\s*$`)
	openBlocker = regexp.MustCompile(`cannot close blocked issue: \S+ is blocked by \[([^\]]+)\] \([^)]*\)\s*$`)
)

// staysOpen is the line for bead id, which the merged p closes and bd did
// not, err being closeBead's: bd's reason and the one step that settles it.
// It leaves out bd's own advice to use --force, which would close the bead
// over open work. held is whether bd keeps the bead open over a blocker or a
// child; for any other failure it is false and the line is err's own.
func staysOpen(ctx context.Context, p pr, id string, err error) (line string, held bool) {
	refusal := err.Error()
	if cause := errors.Unwrap(err); cause != nil { // without the step closeBead adds after it
		refusal = cause.Error()
	}
	var reason, on string
	if m := openBlocker.FindStringSubmatch(refusal); m != nil {
		on = strings.Join(strings.Fields(m[1]), ", ")
		reason = "blocked by " + on
	} else if m := openChild.FindStringSubmatch(refusal); m != nil {
		reason, on = m[1], "each bead bd list --parent "+id+" shows"
		ids := openUnder(ctx, id)
		if len(ids) == 0 { // bd counted one, so the bead is held beside this repo
			if dir := beadHome(ctx, id); dir != "" {
				ids = openUnder(ctx, id, "-C", dir)
			}
		}
		if len(ids) > 0 {
			on = strings.Join(ids, ", ")
		}
	} else {
		return err.Error(), false
	}
	return fmt.Sprintf("%s merged, but %s is not closed: %s; finish or close %s, and sdlc then closes %s", p.ref(), id, reason, on, id), true
}

// openUnder is the ids of bead id's open children, sorted, as bd run with
// the flags in gives them; none when bd cannot say.
func openUnder(ctx context.Context, id string, in ...string) (ids []string) {
	var under []bead
	if bdJSON(ctx, &under, append(in, "list", "--parent", id, "--limit", "0")...) != nil {
		return nil
	}
	for i := range under {
		if under[i].Status != statusClosed {
			ids = append(ids, under[i].ID)
		}
	}
	slices.Sort(ids)
	return ids
}

// reopened is whether bead id was closed at or after at, its PR's merge,
// and is open again: a bead reopened for another round, whose merge is an
// earlier round's, as beadPR passes it over. bd's history says; an edit
// alone is no reopening. When bd cannot say, it is not reopened, so a caller
// that would close the bead asks reopenedSince.
func reopened(ctx context.Context, id string, at time.Time) bool {
	again, _ := reopenedSince(ctx, id, at, sourceWait)
	return again
}

// reopenedSince is reopened, with why bd could not say, "" when it could.
func reopenedSince(ctx context.Context, id string, at time.Time, wait time.Duration) (again bool, unread string) {
	bd, cancel := within(ctx, wait)
	defer cancel()
	var snaps []struct{ Issue bead }
	if err := bdJSON(bd, &snaps, "history", id); err != nil {
		return false, why(bd, err)
	}
	return slices.ContainsFunc(snaps, func(s struct{ Issue bead }) bool {
		closed, err := time.Parse(time.RFC3339, s.Issue.ClosedAt)
		return err == nil && !closed.Before(at) // bd and GitHub give whole seconds
	}), ""
}

// mergedFields is what closeMerged reads of a merged PR that closes a bead:
// its rating, whether a bot reviewed it, and the url its name comes from.
const mergedFields = "author,number,url,title,body,baseRefName,headRefOid,statusCheckRollup,files,comments,reviews"

// prFields is what the engine reads of a PR.
const prFields = "author,number,state,isDraft,title,body,headRefName,baseRefName,headRefOid,statusCheckRollup,reviewDecision,mergeable,files,comments,reviews,reviewRequests,url,createdAt"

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

// ref is how a line in this repo names p: "#205", or "cc-plugins#205" for a
// PR in another repo, and its URL for one under another owner.
func (p pr) ref() string {
	if p.Foreign {
		return p.URL
	}
	if p.Elsewhere {
		return p.name()
	}
	return "#" + strconv.Itoa(p.Number)
}

// place is ref, and for a PR under another owner that it waits there.
func (p pr) place() string {
	if p.Foreign {
		return p.ref() + ", which waits to be merged there"
	}
	return p.ref()
}

// owner is the GitHub owner of p's repo, or "" when its URL was not read.
func (p pr) owner() string {
	owner, _, _ := strings.Cut(strings.TrimPrefix(p.URL, "https://github.com/"), "/")
	return owner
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

// conflicting is a PR's Mergeable when it conflicts with main.
const conflicting = "CONFLICTING"
