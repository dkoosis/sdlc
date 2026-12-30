package main

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Health is the weekly review of every repo that changed (R56): lintbrush's
// judgment reviews run where main's code moved, and their findings land as
// beads the sweep can build. A repo that did not change costs nothing.
type Health struct {
	Root            string        `default:"~/Projects" type:"path" help:"The folder whose */* git repos are reviewed; a *-wt* folder is a worktree copy, not reviewed, and removed once its work is on GitHub."`
	Days            int           `default:"7" help:"How many days of main's history count."`
	Lines           int           `default:"100" help:"The fewest code lines changed on main in --days for a repo to be reviewed. Only non-test Go source counts: not tests, config, scripts, docs/, .beads/, testdata/, generated files, or the commits of bots and of chore, ci, build, docs, style and test."`
	Dollars         float64       `default:"30" help:"The most the whole run may spend, in dollars: it stops before a review when less than $1 is left."`
	RunDollars      float64       `default:"5" help:"The most one review may spend, in dollars."`
	Arete           float64       `name:"arete-dollars" default:"10" help:"The most one arete review, run in a repo once 25 PRs have merged to its main since it last ran there, may spend, in dollars."`
	Bruce           float64       `name:"bruce-dollars" default:"10" help:"The most Bruce, started on a repo's health epic when it holds a bead to build, may spend, in dollars: reviews stop at --dollars less this and less one builder's $5 cap, so he starts and his sweep's builders may spend what is left once his is kept, at least one builder's cap."`
	Minutes         float64       `default:"30" help:"The longest one review but test-altitude may run, in minutes."`
	AltitudeMinutes float64       `name:"altitude-minutes" default:"90" help:"The longest test-altitude may run, in minutes: its script runs each test of a package alone, and on sdlc's cmd/sdlc outran 30 minutes under the weekly run's load."`
	GoReleases      string        `name:"go-releases" default:"https://go.dev/dl/?mode=json" help:"Where the newest stable Go is read, for the weekly stay-current bump."`
	Tournaments     []string      `name:"tournaments" placeholder:"REPO" help:"Run only the nightly checks, in each repo named (launchd runs them each night, R56). No review, North Star reading, clutter check or bump runs."`
	Due             bool          `help:"Run the loop check, pull each repo's beads from its Dolt remote, then start whichever of the nightly checks, in the repos --tournaments names, and the weekly run is due: the weekly run after Sunday 22:00, the nightly checks after 02:00 each night but Monday's, each once (launchd's one sdlc-health job runs it every 15 min). The first run marks both started and starts neither."`
	Loops           bool          `help:"Run only the loop check, which stops each loop an agent left waiting on a finished job, in a closed session or repeating a newer loop (launchd runs it every 15 min), and nothing else."`
	ReadingsTimeout time.Duration `name:"readings-timeout" default:"3m" hidden:"" help:"How long make northstar-readings may run in a repo: sdlc's own took 78s on 2026-11-18."`
	DayLine         string        `name:"day-line" placeholder:"DATE" help:"Run nothing: on a Monday, print one line for each repo the last run read, for dk's day page: how many asks of dk's the ask check filed, each North Star measure better, worse, same, new or not read since 7 days before, and the worst. Nothing on another day; with no run in the 8 days before DATE, a line on stderr and exit 1."`
	DryRun          bool          `help:"Say which repos are active, what would run in each and where Bruce would start, and what clutter would be cleared and kept, and read each repo's North Star but keep no reading, and run no review, remove nothing and file nothing. It still fetches origin, so main is current."`

	fetched map[string]fetched // each repo's fetch this run, by its dir
	vault   string             // where the project's terms are read (--vault)
	failed  *[]string          // the lines said this run that hold a job failure mark, when kept
	clock   func() time.Time   // when the run starts, time.Now when nil, so a test can run at 02:00
	spawn   spawner            // starts a run --due finds due, spawnHealth when nil
}

// fetched is one repo's fetch from origin: its output and error.
type fetched struct {
	out string
	err error
}

// fetch fetches the repo at dir from origin, pruning gone branches, once a
// run: each later call is the first one's output and error, so the clutter
// check, the reviews and stay current read one fetch.
func (h Health) fetch(ctx context.Context, dir string) (string, error) {
	if f, ok := h.fetched[dir]; ok {
		return f.out, f.err
	}
	fetch, cancel := context.WithTimeout(ctx, time.Minute)
	out, err := commandIn(fetch, dir, "git", "fetch", "-q", "--prune", "origin")
	cancel()
	if h.fetched != nil {
		h.fetched[dir] = fetched{out, err}
	}
	return out, err
}

// repoBeads is the beads of the repo at dir but its events: the closed ones
// too when all.
func repoBeads(ctx context.Context, dir string, all bool) ([]bead, error) {
	args := []string{"-C", dir, "list", "--exclude-type", "event", "--limit", "0"}
	if all {
		args = append(args, "--all")
	}
	var beads []bead
	err := bdJSON(ctx, &beads, args...)
	return beads, err
}

// healthEpic is the title of the standing epic each repo's findings land under.
const healthEpic = "Repo health: weekly review findings land"

// bruceHours is the longest Bruce may run on one repo's health epic.
const bruceHours = 6

// auditPkgs is the most packages one bug-audit pass reads: past that one
// review's budget runs out before it has read them.
const auditPkgs = 8

// countsAsCode reports whether a changed line in path counts toward --lines.
func countsAsCode(path string) bool {
	for seg := range strings.SplitSeq(filepath.Dir(path), "/") {
		switch seg {
		case "docs", ".beads", "testdata", "vendor", "node_modules":
			return false
		}
	}
	base := filepath.Base(path)
	for _, gen := range []string{"_gen.go", ".gen.go", ".pb.go", "_generated.go", ".min.js"} {
		if strings.HasSuffix(base, gen) {
			return false
		}
	}
	return strings.HasSuffix(base, ".go") && !strings.HasSuffix(base, "_test.go") && !strings.HasPrefix(base, "zz_generated")
}

// chores is the conventional-commit types that are upkeep, not change to the
// code: a repo with only these commits stays quiet.
var chores = map[string]bool{"chore": true, "ci": true, "build": true, "docs": true, "style": true, "test": true}

// isChore reports whether a commit subject's conventional-commit type is one of chores.
func isChore(subject string) bool {
	typ, _, ok := strings.Cut(subject, ":")
	if !ok {
		return false
	}
	typ, _, _ = strings.Cut(typ, "(")
	return chores[strings.ToLower(strings.TrimSuffix(strings.TrimSpace(typ), "!"))]
}

// repoWeek is what a repo's main did in the window.
type repoWeek struct {
	dir, name, ref, tip string         // tip is main's commit when read
	lines               int            // code lines changed, bots' commits left out
	pkgs                map[string]int // Go package dir → lines changed in it
	tested, built       map[string]bool
	changed             map[string]int // each file changed, bots' and chores' left out → lines changed in it
	specialists         []healthReview // what runs in a repo without go.mod
	goRepo, beads       bool
}

// healthReview is one headless run over a repo.
type healthReview struct {
	name, file, scope string // what it is called, the lintbrush file it follows, what it reads
	note              string // what its line says beside its findings: a probe that failed
}

// healthFinding is one line of a review's answer.
type healthFinding struct {
	Title      string `json:"title"`
	Severity   string `json:"severity"`
	Where      string `json:"where"`
	Problem    string `json:"problem"`
	Fix        string `json:"fix"`
	DKQuestion string `json:"dk_question"`
}

func (h Health) run(ctx context.Context, out io.Writer) (err error) {
	start := clockNow()
	if h.clock != nil {
		start = h.clock()
	}
	h.fetched = map[string]fetched{}
	if h.Loops || h.Due { // the 15-minute job's check alone; the weekly run leaves processes be
		loops, err := h.loops(ctx, out, realLoopHost())
		if err == nil && loops.read && !h.DryRun {
			err = saveLoops(loops, start) // what the banner shows
		}
		if jerr := h.jobs(ctx, out, realJobHost()); jerr != nil { // the same job checks dk's other jobs
			_ = write(out, "job check: "+jerr.Error()+"\n")
			err = errors.Join(err, jerr) // so launchd records that the check went blind
		}
		if h.Due {
			var perr error
			if !h.DryRun { // a pull merges into bd's database
				perr = h.pullBeads(ctx)
			}
			if perr != nil { // a failed pull is a banner line; only an unwritten line is an error here
				_ = write(out, "beads pull: "+perr.Error()+"\n")
			}
			spawn := h.spawn
			if spawn == nil {
				spawn = spawnHealth
			}
			err = errors.Join(err, h.scheduled(out, start, spawn))
		}
		return err
	}
	if len(h.Tournaments) > 0 { // the nightly job's checks alone
		var failed []string
		h.failed = &failed
		h.nightly(ctx, out, start)
		if len(failed) > 0 { // so launchd records the failure, and the job check tells dk
			return fmt.Errorf("the nightly checks failed in %d repos: %s", len(failed), strings.Join(failed, "; "))
		}
		return nil
	}
	defer func() { // the weekly run starts apart from launchd's job, so its failure is logged for the job check
		if err != nil && !h.DryRun {
			appendHealthLog(start, h.Root, weeklyFailed+err.Error())
		}
	}()
	// The checks, in order: clutter, beads compaction, the North Star readings, the ask check,
	// the weekly reviews, arete, stay current. Bruce starts after them all, so he builds
	// what every review filed.
	h.clutter(ctx, out, start)
	h.compact(ctx, out, start)
	h.northStar(ctx, out, start)
	weeks, state := h.active(ctx, out, start), readHealthState(h.DryRun)
	var reviewed []repoWeek
	lintbrush, stop, spent, most := "", "", 0.0, 0.0
	var failed error
	h.asks(ctx, out, start, &spent, &most) // what dk asked for that no bead carries (R79)
	// review runs a review check in each repo where it is due, each review
	// capped at dollars: key names it in the state file, prs is how many PRs
	// merged to main since it last ran make it due, 0 for any change.
	review := func(key, label string, prs int, dollars float64, reviews func(repoWeek) []healthReview) {
		if stop != "" || failed != nil {
			return // the cap is spent, or no review can run
		}
		weekly := key == "reviewed"
		due := h.due(ctx, out, start, key, label, prs, weeks, state)
		if !h.DryRun && len(due) > 0 && lintbrush == "" {
			if lintbrush, failed = findLintbrush(ctx); failed != nil {
				return
			}
		}
		for i := range due {
			wk := &due[i]
			rs, head := reviews(*wk), label
			if len(rs) == 0 && !weekly {
				continue
			}
			if weekly {
				head = fmt.Sprintf("active, %d code lines changed", wk.lines)
				reviewed = append(reviewed, *wk)
			}
			if h.DryRun {
				most += float64(len(rs)) * dollars
				line := head + " due; would run " + reviewNames(rs)
				if weekly {
					most += h.Bruce
					line = head + "; would run " + reviewNames(rs) + fmt.Sprintf(", then start Bruce (up to $%.2f) when its health epic holds a bead to build", h.Bruce)
				}
				h.say(out, start, wk.dir, line)
				continue
			}
			said, cost, why := h.reviewRepo(ctx, *wk, key, dollars, rs, lintbrush, start, &spent)
			h.say(out, start, wk.dir, fmt.Sprintf("%s; %s ($%.2f)", head, said, cost))
			if stop = why; stop != "" {
				return
			}
		}
	}
	review("reviewed", "weekly reviews", 0, h.RunDollars, h.reviews)
	const aretePRs = 25 // arete runs after every 25 PRs merged to a repo's main (R56)
	review("arete", "arete", aretePRs, h.Arete, func(wk repoWeek) []healthReview {
		if !wk.goRepo {
			return nil // arete reads Go only
		}
		return []healthReview{{name: "arete", file: "skills/arete/SKILL.md", scope: "whole repo"}}
	})
	h.current(ctx, out, start) // so a run the cap stopped still does it
	if failed != nil {
		return failed
	}
	if h.DryRun {
		for i := range reviewed {
			wk := &reviewed[i]
			if epic, work, err := healthWork(ctx, wk.dir, true); err == nil && work > 0 {
				h.say(out, start, wk.dir, fmt.Sprintf("would start Bruce on %s: %s to build", epic, plural(work, "bead")))
			}
		}
		return write(out, fmt.Sprintf("would spend at most $%.2f; --dollars stops the run at $%.2f and its reviews at $%.2f\n", most, h.Dollars, h.reviewDollars()))
	}
	// Bruce starts last, so he builds what every review of the repo filed.
	for i := range reviewed {
		wk := &reviewed[i]
		if line := h.startBruce(ctx, *wk, start, &spent); line != "" {
			h.say(out, start, wk.dir, line)
		}
	}
	if stop != "" {
		return write(out, stop+"\n")
	}
	return nil
}

// gcTimeout is the longest one repo's beads compaction may take.
const gcTimeout = 5 * time.Minute

// compact collects the Dolt garbage in each repo's beads store, changed or not:
// every bead write stays as loose data until then. --skip-decay keeps bd from
// deleting beads closed over 90 days ago. Only a failure says anything.
func (h Health) compact(ctx context.Context, out io.Writer, start time.Time) {
	if h.DryRun {
		return
	}
	repos, _ := h.repos()
	for _, dir := range repos {
		if !exists(filepath.Join(dir, ".beads")) {
			continue
		}
		gc, cancel := context.WithTimeout(ctx, gcTimeout)
		_, err := command(gc, "bd", "-C", dir, "--sandbox", "gc", "--skip-decay", "--full", "--force")
		cancel()
		if err != nil { // one line, as the health log holds it
			h.say(out, start, dir, "beads not compacted: "+strings.Join(strings.Fields(err.Error()), " "))
		}
	}
}

// active is each repo whose main changed enough to review; it says why each other is skipped.
func (h Health) active(ctx context.Context, out io.Writer, start time.Time) []repoWeek {
	repos, skipped := h.repos()
	weeks := make([]repoWeek, 0, len(repos))
	var lb string
	var lbErr error
	lintbrush := func() (string, error) { // looked up once, and only for a repo without go.mod
		if lb == "" && lbErr == nil {
			lb, lbErr = findLintbrush(ctx)
		}
		return lb, lbErr
	}
	for _, dir := range repos {
		wk, why := h.week(ctx, dir, lintbrush)
		if why != "" {
			skipped = append(skipped, [2]string{dir, why})
			continue
		}
		weeks = append(weeks, wk)
	}
	for _, s := range skipped {
		line := "skipped, " + s[1]
		if strings.HasPrefix(s[1], "not reviewed: ") {
			line = s[1]
		}
		h.say(out, start, s[0], line)
	}
	return weeks
}

// due is the repos of weeks where the check key is due, the one it ran in longest ago
// first, then the most changed, so a cap that covers few repos a week still
// reaches each in turn. A dry run says why each other is not due.
func (h Health) due(ctx context.Context, out io.Writer, start time.Time, key, label string, prs int, weeks []repoWeek, state [][]string) []repoWeek {
	var due []repoWeek
	for i := range weeks {
		wk := &weeks[i]
		if why := notDue(ctx, *wk, key, prs, state, start); why == "" {
			due = append(due, *wk)
		} else if h.DryRun {
			h.say(out, start, wk.dir, label+" not due: "+why)
		}
	}
	at := func(wk repoWeek) time.Time { t, _ := stateAt(state, wk.dir, key); return t }
	slices.SortStableFunc(due, func(a, b repoWeek) int { return cmp.Or(at(a).Compare(at(b)), cmp.Compare(b.lines, a.lines)) })
	return due
}

// notDue is why the check key is not due in wk's repo at now, or "" when it
// is: it is due once prs PRs have merged to main since it last ran there, or
// with prs 0, once main has changed since. How long ago it ran does not count.
func notDue(ctx context.Context, wk repoWeek, key string, prs int, state [][]string, now time.Time) string {
	at, tip := stateAt(state, wk.dir, key)
	if at.IsZero() {
		return ""
	}
	ago := plural(int(now.Sub(at)/(24*time.Hour)), "day") + " ago"
	// each commit on main's first-parent line is a PR merged, or squashed, to it
	count := []string{"rev-list", "--count", "--first-parent", tip + ".." + wk.ref}
	if tip == "" {
		count = []string{"rev-list", "--count", "--first-parent", "--since=" + at.Format(time.RFC3339), wk.ref}
	}
	n, err := commandIn(ctx, wk.dir, "git", count...)
	merged, convErr := strconv.Atoi(n)
	switch {
	case err != nil || convErr != nil:
		return "" // main no longer holds the commit it ran on
	case prs == 0 && merged == 0:
		return "main unchanged since it ran " + ago
	case merged < prs:
		return fmt.Sprintf("%d of %d PRs merged since it ran %s", merged, prs, ago)
	}
	return ""
}

// findLintbrush is where lintbrush is installed, which the linters' commands
// name as CLAUDE_PLUGIN_ROOT.
func findLintbrush(ctx context.Context) (string, error) {
	have, _ := installedPlugins(ctx, "")
	for id, p := range have {
		if strings.HasPrefix(id, "lintbrush@") {
			return p.Path, os.Setenv("CLAUDE_PLUGIN_ROOT", p.Path)
		}
	}
	return "", errors.New("lintbrush is not installed (claude plugin list), so no review can run")
}

// reviewDollars is what the reviews may spend: --dollars less Bruce's cap and
// one builder's, so his sweep has a builder to start.
func (h Health) reviewDollars() float64 { return h.Dollars - h.Bruce - builderDollars }

// builders is what Bruce's sweep's builders may spend once reviews spent
// spent: what is left under --dollars once his cap is kept.
func (h Health) builders(spent float64) float64 { return h.Dollars - spent - h.Bruce }

// startBruce starts Bruce in the repo at wk.dir on its health epic, when the
// epic holds an open bead that does not wait on dk, no sweep already runs
// there and his cap and one builder's are left under --dollars; it says what it did, or "" when
// there is nothing for him to build.
func (h Health) startBruce(ctx context.Context, wk repoWeek, start time.Time, spent *float64) string {
	epic, work, err := healthWork(ctx, wk.dir, false)
	switch {
	case err != nil:
		return "Bruce not started: " + err.Error()
	case work == 0:
		return ""
	}
	if err := sweepBusy(ctx, wk.dir); err != nil {
		return "Bruce not started on " + epic + ": " + err.Error()
	}
	// with less than his cap and one builder's left, his sweep starts no
	// builder, and his run costs money and files nothing; spent is shared
	// across repos, so an earlier repo's Bruce can use up the reserve the
	// reviews kept (sdlc-sxwz.7).
	if left := h.Dollars - *spent; left < h.Bruce+builderDollars {
		return fmt.Sprintf("Bruce not started on %s: $%.2f left under --dollars, less than his $%.2f cap plus one builder's $%.2f", epic, left, h.Bruce, float64(builderDollars))
	}
	cost, log, err := h.runBruce(ctx, wk.dir, filepath.Base(filepath.Dir(wk.dir))+"-"+wk.name+"-bruce", epic, h.builders(*spent), start)
	*spent += cost
	if err != nil {
		if log == "" {
			return "Bruce not started on " + epic + ": " + err.Error()
		}
		return fmt.Sprintf("Bruce started on %s, failed (%v), see %s ($%.2f)", epic, err, log, cost)
	}
	return fmt.Sprintf("Bruce started on %s ($%.2f)", epic, cost)
}

// sweepBusy is why Bruce may not start in the repo at dir: a sweep already
// runs there, or its git folder cannot be read; nil when he may.
func sweepBusy(ctx context.Context, dir string) error {
	common, err := commandIn(ctx, dir, "git", "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return err
	}
	if _, running := sweepRunning(common); running {
		return errors.New("a sweep already runs in this repo")
	}
	return nil
}

// runBruce runs Bruce on epic in the repo at dir, capped at --bruce-dollars,
// his sweeps' builders sharing builders dollars, and is what he and they
// spent, his log, and why he failed; with no log, he did not start.
func (h Health) runBruce(ctx context.Context, dir, name, epic string, builders float64, start time.Time) (float64, string, error) {
	settings, err := sdlcOnly(ctx)
	if err != nil {
		return 0, "", err
	}
	argv := claudeArgv(settings, reviewDefault, h.Bruce, bypass...) // Edit and Write allowed: Bruce's sweep builds
	log := healthLog(name)
	prompt := "/sdlc:bruce " + epic
	// his sweeps' builders spend outside his own cap, so they share what is
	// left once his is kept, through one file each adds its spend to; the
	// env reaches each sweep he starts through him
	ledger := log + ".spent"
	total := strconv.FormatFloat(builders, 'f', -1, 64) // unrounded: 0.001 must not read as 0
	env := map[string]string{"SDLC_SWEEP_TOTAL_DOLLARS": total, "SDLC_SWEEP_TOTAL_SPENT": ledger}
	defer func() {
		for k := range env {
			_ = os.Unsetenv(k)
		}
	}()
	run, cancel := context.WithTimeout(ctx, bruceHours*time.Hour)
	defer cancel()
	r, err := runLogged(run, dir, log, argv, prompt, io.Discard, func(f io.Writer) (io.Writer, error) {
		_, _ = fmt.Fprintf(f, "%s: started %q in %s: %s\n", start.Format(time.RFC3339), prompt, dir, strings.Join(argv, " ")) // what was started, and where
		if err := os.WriteFile(ledger, []byte("0"), 0o600); err != nil {
			return nil, err
		}
		for k, v := range env {
			if err := os.Setenv(k, v); err != nil {
				return nil, err
			}
		}
		return f, nil
	})
	if err != nil {
		return 0, "", err
	}
	// what the builders of every sweep he ran spent counts in his cost
	return r.cost + readSpent(ledger), log, r.err
}

// healthWork is the id of the open health epic in the repo at dir, "" when
// it has none, and how many of its open beads Bruce can build (buildable).
// First it closes each question whose hold ended on GitHub (endHolds), so
// a PR dk merged or closed without answering stops blocking its bead; a dry
// run closes none but counts as if it had.
func healthWork(ctx context.Context, dir string, dryRun bool) (epic string, work int, err error) {
	all, err := repoBeads(ctx, dir, false)
	if err != nil {
		return "", 0, err
	}
	for i := range all {
		if all[i].Type == typeEpic && all[i].Title == healthEpic && all[i].Status != statusClosed {
			epic = all[i].ID
		}
	}
	if epic == "" {
		return "", 0, nil
	}
	if err := endHolds(ctx, dir, all, epic, dryRun); err != nil {
		return epic, 0, err
	}
	for i := range all {
		if all[i].Parent == epic && buildable(all, all[i]) {
			work++
		}
	}
	return epic, work, nil
}

// heldPRs are the PRs a closing question holds: the #12 its title opens
// with, as the sweep's entry for a PR does ("#12 its title: left for dk: …"),
// after the "no bead left to build: " its last line puts first, and the #13
// of each further "; #13 …" entry that line joins on. A PR the question only
// cites, inside an entry or in its description, is not one.
func heldPRs(title string) []string {
	var ns []string
	for i, e := range strings.Split(strings.TrimPrefix(title, "no bead left to build: "), "; ") {
		if m := heldPR.FindStringSubmatch(e); m != nil {
			ns = append(ns, m[1])
		} else if i == 0 {
			return nil
		}
	}
	return ns
}

var heldPR = regexp.MustCompile(`^#(\d+)\b`)

// endHolds closes each open needs-dk question under a bead of epic whose
// held PRs (heldPRs) are each now merged or closed on GitHub, and every open
// needs-dk copy with its title under another bead of epic, with "hold ended:
// PR #n merged" (or closed, one clause per PR) as the reason, marking each
// closed in all. A PR gh cannot read, or one still open, leaves its question
// open.
func endHolds(ctx context.Context, dir string, all []bead, epic string, dryRun bool) error {
	under := map[string]bool{}
	for i := range all {
		if b := &all[i]; b.Parent == epic && b.Status != statusClosed {
			under[b.ID] = true
		}
	}
	states := map[string]string{}
	ended := map[string]string{} // a question's title: how its hold ended
	for i := range all {
		q := &all[i]
		if !under[q.Parent] || q.Status == statusClosed || !needsDK(*q) {
			continue
		}
		ns := heldPRs(q.Title)
		var hows []string
		for _, n := range ns {
			if _, read := states[n]; !read {
				var p struct {
					State string `json:"state"`
				}
				if raw, err := commandIn(ctx, dir, "gh", "pr", "view", n, "--json", "state"); err == nil && json.Unmarshal([]byte(raw), &p) == nil {
					states[n] = p.State
				} else {
					states[n] = ""
				}
			}
			s := states[n]
			if s != prMerged && s != prClosed {
				hows = nil
				break
			}
			hows = append(hows, "PR #"+n+" "+strings.ToLower(s))
		}
		if len(hows) > 0 {
			ended[q.Title] = "hold ended: " + strings.Join(hows, ", ")
		}
	}
	for i := range all {
		how, ok := ended[all[i].Title]
		if !ok || !under[all[i].Parent] || all[i].Status == statusClosed || !needsDK(all[i]) {
			continue
		}
		if !dryRun {
			if _, err := commandIn(ctx, dir, "bd", "close", all[i].ID, "--reason", how); err != nil {
				return fmt.Errorf("closing %s (%s): %w", all[i].ID, how, err)
			}
		}
		all[i].Status = statusClosed
	}
	return nil
}

// buildable says whether Bruce can build b: it is open, not labelled
// needs-dk, not held, and waits on no open needs-dk question under it, which he asked
// and mailed already, so starting him again would mail it again (sdlc-620r).
func buildable(all []bead, b bead) bool {
	return b.Status != statusClosed && !needsDK(b) && holdOf(indexBeads(all), b) == "" && !slices.ContainsFunc(all, func(q bead) bool {
		return q.Parent == b.ID && q.Status != statusClosed && needsDK(q)
	})
}

// reviewNames is each review and what it reads, for a dry run's line.
func reviewNames(rs []healthReview) string {
	names := make([]string, len(rs))
	for i, r := range rs {
		names[i] = r.name + " (" + r.scope + ")"
	}
	return strings.Join(names, ", ")
}

// say prints one repo's line and, on a real run, appends it to the health log.
func (h Health) say(out io.Writer, start time.Time, dir, line string) {
	rel, err := filepath.Rel(h.Root, dir)
	if err != nil {
		rel = dir
	}
	_ = write(out, rel+": "+line+"\n")
	if h.failed != nil {
		for _, mark := range jobFailMarks {
			if strings.Contains(line, mark) {
				*h.failed = append(*h.failed, rel+": "+line)
				break
			}
		}
	}
	if !h.DryRun {
		if len(h.Tournaments) > 0 {
			line = nightlyLine + line
		}
		appendHealthLog(start, dir, line)
	}
}

// repos is each git repo under h.Root/*/*, and the worktree copies skipped.
func (h Health) repos() (repos []string, skipped [][2]string) {
	dirs, _ := filepath.Glob(filepath.Join(h.Root, "*", "*"))
	for _, dir := range dirs {
		if fi, err := os.Stat(filepath.Join(dir, ".git")); err != nil || !fi.IsDir() {
			continue // not a repo, or a worktree, whose .git is a file
		}
		if strings.Contains(filepath.Base(dir), "-wt") {
			skipped = append(skipped, [2]string{dir, "a worktree copy"})
			continue
		}
		repos = append(repos, dir)
	}
	return repos, skipped
}

// week reads what dir's main did in the window, or why the repo is skipped;
// lintbrush is where lintbrush is, which a repo without go.mod needs for its
// specialists.
func (h Health) week(ctx context.Context, dir string, lintbrush func() (string, error)) (repoWeek, string) {
	wk := repoWeek{dir: dir, name: filepath.Base(dir), pkgs: map[string]int{}, tested: map[string]bool{}, built: map[string]bool{}, changed: map[string]int{}}
	if _, err := commandIn(ctx, dir, "git", "remote", "get-url", "origin"); err == nil {
		_, _ = h.fetch(ctx, dir) // a stale main is read as it is
	}
	wk.ref = mainRef(ctx, dir)
	if wk.ref == "" {
		return wk, "no main branch"
	}
	wk.tip, _ = commandIn(ctx, dir, "git", "rev-parse", wk.ref)
	log, err := commandIn(ctx, dir, "git", "log", wk.ref, "--since="+strconv.Itoa(h.Days)+".days", "--no-merges", "--numstat", "--format=@%an <%ae>%x09%s")
	if err != nil {
		return wk, "git log failed: " + err.Error()
	}
	// a file whose header says it is generated, at main, is not code someone wrote
	generated := map[string]bool{}
	gen, _ := commandIn(ctx, dir, "git", "grep", "-l", "-E", `^// Code generated .* DO NOT EDIT\.$`, wk.ref, "--", "*.go")
	for l := range strings.SplitSeq(gen, "\n") {
		generated[strings.TrimPrefix(l, wk.ref+":")] = true
	}
	bot := false // the commit being read is a bot's or a chore, so its files do not count
	for line := range strings.SplitSeq(log, "\n") {
		if head, ok := strings.CutPrefix(line, "@"); ok {
			author, subject, _ := strings.Cut(head, "\t")
			bot = strings.Contains(author, "[bot]") || isChore(subject)
			continue
		}
		f := strings.SplitN(line, "\t", 3)
		if bot || len(f) != 3 {
			continue
		}
		added, _ := strconv.Atoi(f[0]) // a binary file says "-"
		deleted, _ := strconv.Atoi(f[1])
		wk.changed[newPath(f[2])] += added + deleted
		if !countsAsCode(newPath(f[2])) || generated[newPath(f[2])] {
			continue
		}
		wk.lines += added + deleted
		if p := newPath(f[2]); filepath.Ext(p) == ".go" && goPackage(filepath.Dir(p)) {
			wk.pkgs[filepath.Dir(p)] += added + deleted
		}
	}
	files, err := commandIn(ctx, dir, "git", "ls-tree", "-r", "--name-only", wk.ref)
	if err != nil {
		return wk, "git ls-tree failed: " + err.Error()
	}
	atMain := map[string]bool{}
	for f := range strings.SplitSeq(files, "\n") {
		atMain[f] = true
		switch {
		case f == "go.mod":
			wk.goRepo = true
		case !goPackage(filepath.Dir(f)):
		case strings.HasSuffix(f, "_test.go"):
			wk.tested[filepath.Dir(f)] = true
		case strings.HasSuffix(f, ".go"):
			wk.built[filepath.Dir(f)] = true
		}
	}
	wk.beads = exists(filepath.Join(dir, ".beads"))
	if !wk.goRepo {
		lb, err := lintbrush()
		if err != nil {
			return wk, "not reviewed: " + err.Error()
		}
		// only .go lines count as code, so here the code is what the specialists read
		if wk.specialists, wk.lines = h.specialists(ctx, wk, lb, atMain); len(wk.specialists) == 0 {
			return wk, "not reviewed: no lintbrush specialist matches this repo"
		}
	}
	switch {
	case wk.lines < h.Lines:
		return wk, fmt.Sprintf("%d code lines changed on main in %d days, under %d", wk.lines, h.Days, h.Lines)
	case !wk.beads:
		return wk, fmt.Sprintf("no beads to file findings in (%d code lines changed)", wk.lines)
	}
	return wk, ""
}

// specialists is what runs in wk, a repo without go.mod: one review for each
// lintbrush specialist whose paths: match files its main changed in the
// window and still holds, and whose applies_when probe, run at the repo's
// root, exits 0 (HARNESS.md §4b). A probe's exit 1 skips it; any other
// failure runs it anyway, and its line says so. Its scope is the files it
// matched, most changed first, capped as the bug audit caps its packages.
// lines is what changed in the files any of them matched.
func (h Health) specialists(ctx context.Context, wk repoWeek, lintbrush string, atMain map[string]bool) (rs []healthReview, lines int) {
	var remove func()
	files, _ := filepath.Glob(filepath.Join(lintbrush, "linters", "*.md")) // sorted by name
	counted := map[string]bool{}
	// the probes run in a scratch tree of main, which the reviews read, made for the first
	var tree string
	var treeErr error
	defer func() {
		if remove != nil {
			remove()
		}
	}()
	for _, f := range files {
		paths, err := specialistPaths(f)
		if err != nil || len(paths) == 0 {
			continue // not a specialist, or one whose paths: cannot be read
		}
		args := []string{"log", wk.ref, "--since=" + strconv.Itoa(h.Days) + ".days", "--no-merges", "--format=", "--name-only", "--"}
		for _, p := range paths {
			args = append(args, ":(top,glob)"+p)
		}
		names, err := commandIn(ctx, wk.dir, "git", args...)
		if err != nil {
			continue
		}
		var mine []string
		for n := range strings.SplitSeq(names, "\n") {
			if _, ok := wk.changed[n]; ok && atMain[n] && !slices.Contains(mine, n) {
				mine = append(mine, n)
			}
		}
		if len(mine) == 0 {
			continue
		}
		r := healthReview{name: strings.TrimSuffix(filepath.Base(f), ".md"), file: filepath.Join("linters", filepath.Base(f))}
		if probe := specialistProbe(f); probe != "" {
			if tree == "" && treeErr == nil {
				tree, remove, treeErr = scratchTree(ctx, wk.dir, "sdlc-probe-", wk.ref)
			}
			err := treeErr
			if err == nil {
				_, err = commandIn(ctx, tree, "sh", "-c", probe)
			}
			if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == 1 {
				continue
			} else if err != nil {
				r.note = "ran though its applies_when probe failed (" + oneLine(err.Error()) + ")"
			}
		}
		for _, n := range mine {
			if !counted[n] {
				counted[n] = true
				lines += wk.changed[n]
			}
		}
		slices.SortFunc(mine, func(a, b string) int { return cmp.Or(cmp.Compare(wk.changed[b], wk.changed[a]), strings.Compare(a, b)) })
		r.scope = strings.Join(mine[:min(len(mine), auditPkgs)], " ")
		rs = append(rs, r)
	}
	return rs, lines
}

// goPackage reports whether the go tool builds dir: it skips a directory
// whose name starts with "." or "_", as .golangci-rules.
func goPackage(dir string) bool {
	for seg := range strings.SplitSeq(dir, "/") {
		if seg != "." && (strings.HasPrefix(seg, ".") || strings.HasPrefix(seg, "_")) {
			return false
		}
	}
	return true
}

// newPath is the path a numstat line names after a rename: "a/{x => y}/b"
// is "a/y/b", "x => y" is "y".
func newPath(p string) string {
	if pre, rest, ok := strings.Cut(p, "{"); ok {
		if mid, post, ok := strings.Cut(rest, "}"); ok {
			_, to, _ := strings.Cut(mid, " => ")
			return filepath.Clean(pre + to + post)
		}
	}
	if _, to, ok := strings.Cut(p, " => "); ok {
		return to
	}
	return p
}

// reviews is what runs in wk each week: test-altitude and test-effectiveness
// on the three most-changed packages with tests, and pass 1 of the bug audit
// on the auditPkgs most-changed packages that still have code.
func (h Health) reviews(wk repoWeek) []healthReview {
	if !wk.goRepo {
		return wk.specialists
	}
	pkgs := make([]string, 0, len(wk.pkgs))
	for p := range wk.pkgs {
		pkgs = append(pkgs, p)
	}
	slices.SortFunc(pkgs, func(a, b string) int { return cmp.Or(cmp.Compare(wk.pkgs[b], wk.pkgs[a]), strings.Compare(a, b)) })
	var tested, built []string
	for _, p := range pkgs {
		if wk.tested[p] && len(tested) < 3 {
			tested = append(tested, "./"+p)
		}
		if wk.built[p] && len(built) < auditPkgs {
			built = append(built, "./"+p)
		}
	}
	var rs []healthReview
	if len(tested) > 0 {
		rs = append(rs, healthReview{name: "test-altitude", file: "linters/test-altitude.md", scope: strings.Join(tested, " ")},
			healthReview{name: "test-effectiveness", file: "linters/test-effectiveness.md", scope: strings.Join(tested, " ")})
	}
	if len(built) > 0 {
		rs = append(rs, healthReview{name: "bug-audit pass 1", file: "agents/pass1-correctness.md", scope: strings.Join(built, " ")})
	}
	return rs
}

// reviewRepo runs rs in a scratch worktree of wk's main and files what they
// find; stop is the line that ends the job when the cap is reached. Each
// review whose claude started, failed or not, is dated start, the time the job began, so
// a failed arete is not paid again until 25 more PRs have merged.
func (h Health) reviewRepo(ctx context.Context, wk repoWeek, key string, dollars float64, rs []healthReview, lintbrush string, start time.Time, spent *float64) (said string, cost float64, stop string) {
	tree, remove, err := scratchTree(ctx, wk.dir, "sdlc-health-", wk.ref)
	if err != nil {
		return "not reviewed: " + err.Error(), 0, ""
	}
	defer remove()
	var found []healthFinding
	var notes []string
	ran := 0
	for i, r := range rs {
		left := h.reviewDollars() - *spent // his cap and one builder's are kept first
		if left < 1 {
			var not []string
			for _, r := range rs[i:] {
				not = append(not, r.name)
			}
			notes = append(notes, "not run: "+strings.Join(not, ", "))
			stop = fmt.Sprintf("stopped: $%.2f of the $%.2f review cap spent (--dollars less Bruce's cap and one builder's); later repos not reviewed", *spent, h.reviewDollars())
			break
		}
		fs, c, fail := h.runReview(ctx, wk, r, tree, lintbrush, min(dollars, left))
		if strings.HasPrefix(fail, "not run: ") { // claude never started: not dated, so still due
			notes = append(notes, r.name+" "+fail)
			continue
		}
		ran++
		*spent += c
		cost += c
		if r.note != "" {
			notes = append(notes, r.name+" "+r.note)
		}
		if fail != "" {
			notes = append(notes, r.name+" "+fail)
		}
		found = append(found, fs...)
	}
	// a repo the cap cut off midway is not dated, so it stays first in line
	if ran > 0 && stop == "" {
		if err := setStateAt(wk.dir, key, start, wk.tip); err != nil {
			notes = append(notes, "date not saved: "+err.Error())
		}
	}
	filed := h.file(ctx, wk, found)
	return strings.Join(slices.Concat([]string{plural(ran, "review") + " ran"}, filed, notes), ", "), cost, stop
}

// runReview runs one review and reads its findings from its answer.
func (h Health) runReview(ctx context.Context, wk repoWeek, r healthReview, tree, lintbrush string, dollars float64) ([]healthFinding, float64, string) {
	settings, err := sdlcOnly(ctx, "lintbrush@")
	if err != nil {
		return nil, 0, "not run: " + err.Error()
	}
	argv := claudeArgv(settings, reviewModel(filepath.Join(lintbrush, r.file)), dollars,
		slices.Concat(bypass, []string{"--disallowedTools", "Edit", "Write", "NotebookEdit", "Bash(git commit:*)", "Bash(git push:*)", "Bash(bd create:*)", "Bash(gh issue:*)"})...)
	log := healthLog(filepath.Base(filepath.Dir(wk.dir)) + "-" + wk.name + "-" + strings.ReplaceAll(r.name, " ", "-"))
	limit := h.Minutes
	if r.name == "test-altitude" {
		limit = h.AltitudeMinutes
	}
	run, cancel := context.WithTimeout(ctx, time.Duration(limit*float64(time.Minute)))
	defer cancel()
	res, err := runLogged(run, tree, log, argv, reviewPrompt(wk, r, lintbrush), io.Discard, nil)
	if err != nil {
		return nil, 0, "not run: " + err.Error()
	}
	result, cost := res.result, res.cost
	if res.err != nil {
		return nil, cost, "failed (" + res.err.Error() + "), see " + log
	}
	fs, err := readHealthFindings(result)
	if err != nil {
		return nil, cost, "gave no findings line, see " + log
	}
	return fs, cost, ""
}

// bypass is the permission mode of a review or Bruce.
var bypass = []string{"--permission-mode", "bypassPermissions"}

// The command rules' digest runs, its model flag, and the model a lintbrush
// file that names none runs on.
const reviewClaude, reviewModelFlag, reviewDefault = "claude", "--model", "opus"

// reviewModel is the model the lintbrush file at path names, else opus.
func reviewModel(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return reviewDefault
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	for n := 0; sc.Scan() && n < 20; n++ {
		if m, ok := strings.CutPrefix(sc.Text(), "model:"); ok {
			if m = strings.TrimSpace(m); slices.Contains([]string{"opus", "sonnet", "haiku", "fable"}, m) {
				return m
			}
		}
	}
	return reviewDefault
}

// reviewPrompt is what one review is told.
func reviewPrompt(wk repoWeek, r healthReview, lintbrush string) string {
	what := "Read " + filepath.Join(lintbrush, r.file) + " and follow it, in report mode, for each of these packages in turn: " + r.scope + "."
	repo := "the Go repo "
	switch {
	case !wk.goRepo:
		repo = "the repo "
		what = "Read " + filepath.Join(lintbrush, r.file) + " and follow it, in report mode, over these files, which changed on main this week: " + r.scope + "."
	case r.name == "bug-audit pass 1":
		what = "Read " + filepath.Join(lintbrush, r.file) + " and follow it as Pass 1 of lintbrush's bug audit (" + filepath.Join(lintbrush, "skills", "bug-audit", "SKILL.md") + " says what it hunts), over these packages: " + r.scope + "."
	case r.name == "arete":
		what = "Read " + filepath.Join(lintbrush, r.file) + " and follow it over the whole repo, as a report: skip each step that files beads or issues or asks a question."
	}
	return "This directory is a checkout of " + repo + wk.name + " at its main branch. sdlc health reviews it once a week, and no one is watching: ask nothing, change no file, commit nothing, push nothing and file nothing (no bd create, no gh issue). sdlc files beads from your answer.\n" +
		"lintbrush is at " + lintbrush + ", which is CLAUDE_PLUGIN_ROOT.\n" + what + "\n" +
		"Report only real findings. P1: a defect, or a test that cannot fail when the code it tests breaks. P2: worth fixing this month. P3: a nit, or an improvement no one asked for, which is not filed. A choice an agent can make and reverse, or that the repo's records of dk's words settle, goes in fix as your recommendation; only a choice that is still dk's puts the question, the options and your recommendation in dk_question, which is otherwise \"\".\n" +
		"title is what will be true once it is fixed, in plain words, 80 characters or fewer, starting with the part that changes: \"store.Save returns the write error\".\n" +
		"End your answer with one line holding only this JSON, with nothing after it, and {\"findings\":[]} when there is none:\n" +
		`{"findings":[{"title":"…","severity":"P1","where":"path/file.go:42","problem":"…","fix":"…, and the test that shows it","dk_question":""}]}`
}

// readHealthFindings is the findings in a review's answer: the last line that
// holds the findings object.
func readHealthFindings(result string) ([]healthFinding, error) {
	i := strings.LastIndex(result, `{"findings"`)
	if i < 0 {
		return nil, errors.New("no findings line")
	}
	var a struct {
		Findings []healthFinding `json:"findings"`
	}
	if err := json.NewDecoder(strings.NewReader(result[i:])).Decode(&a); err != nil {
		return nil, err
	}
	return a.Findings, nil
}

// file makes a bead for each P1 and P2 finding under wk's health epic, made
// when missing, but one whose title an open bead has; it says what it did.
func (h Health) file(ctx context.Context, wk repoWeek, found []healthFinding) []string {
	var kept []healthFinding
	nits := 0
	for _, f := range found {
		f.Severity = strings.ToUpper(strings.TrimSpace(f.Severity))
		if f.Severity == "P1" || f.Severity == "P2" {
			kept = append(kept, f)
		} else {
			nits++
		}
	}
	var said []string
	if nits > 0 {
		said = append(said, fmt.Sprintf("%d P3 not filed", nits))
	}
	if len(kept) == 0 {
		return append([]string{"no findings to file"}, said...)
	}
	epic, open, _, err := healthEpicIn(ctx, wk.dir)
	if err != nil {
		return append(said, fmt.Sprintf("%d findings not filed: %v", len(kept), err))
	}
	var made []string
	dup := 0
	for _, f := range kept {
		title := clip(f.Title, 80) // as the bead holds it, so next week's dedup matches
		if open[sameTitle(title)] {
			dup++
			continue
		}
		open[sameTitle(title)] = true
		p := "2"
		if f.Severity == "P1" {
			p = "1"
		}
		body := "## Goal\n\n" + f.Problem + "\n\nWhere: " + f.Where + "\nFix: " + f.Fix + "\nFound by: sdlc health, " + time.Now().Format(time.DateOnly)
		// --title= holds a title that starts with "--", which bd would read as a flag
		args := []string{"create", "--title=" + title, "--parent", epic, "-t", "task", "-p", p, "--silent", "--description", body}
		if f.DKQuestion != "" {
			args = append(args, "--labels", "needs-dk", "--acceptance", "dk answers: "+f.DKQuestion)
		}
		id, err := commandIn(ctx, wk.dir, "bd", args...)
		switch {
		case err != nil:
			made = append(made, "not filed ("+err.Error()+"): "+f.Title)
		case f.DKQuestion != "":
			made = append(made, id+" needs dk")
		default:
			made = append(made, id)
		}
	}
	line := "nothing new filed"
	if len(made) > 0 {
		line = fmt.Sprintf("%d filed under %s (%s)", len(made), epic, strings.Join(made, ", "))
	}
	if dup > 0 {
		line += fmt.Sprintf(", %d already open", dup)
	}
	return append([]string{line}, said...)
}

// healthGoalGo is the goal of a Go repo's health epic: lintbrush's weekly
// reviews file there.
const healthGoalGo = "Each week sdlc health runs lintbrush's reviews on the packages that changed on main, and each real finding lands here as a bead the sweep can build."

// healthGoalNotGo is the goal of the health epic in a repo without go.mod:
// it names the checks that file there (ccp-n0mc.8), lintbrush's specialists
// among them (sdlc-ldgq.2).
const healthGoalNotGo = "Each night sdlc health's checks that need no session (review escapes since the last night, bd lint on the open epics' beads, the epic check, and the open GitHub issues no bead links) and each week its clutter check file what they find here as beads the sweep can build. Each week, too, each lintbrush specialist whose applies_when and paths: match this repo reviews the files that changed on main, and its real findings land here."

// healthGoalNotGoBefore is the goal healthGoalNotGo replaced, which did not
// name the GitHub issues; an epic that holds it gets the new one.
const healthGoalNotGoBefore = "## Goal\n\nEach night sdlc health's checks that need no session (review escapes since the last night, bd lint on the open epics' beads, and the epic check) and each week its clutter check file what they find here as beads the sweep can build. Each week, too, each lintbrush specialist whose applies_when and paths: match this repo reviews the files that changed on main, and its real findings land here.\n\nNorth Star measure: dk's attention"

// healthEpicIn is the id of the health epic in the repo at dir, made when
// missing, and the titles of its open beads and of all its beads, as
// sameTitle has them.
func healthEpicIn(ctx context.Context, dir string) (epic string, open, ever map[string]bool, err error) {
	all, err := repoBeads(ctx, dir, true)
	if err != nil {
		return "", nil, nil, err
	}
	open, ever = map[string]bool{}, map[string]bool{}
	// main's go.mod, not the checkout's: the weekly review reads main
	ref := mainRef(ctx, dir)
	_, noModule := commandIn(ctx, dir, "git", "cat-file", "-e", ref+":go.mod")
	goRepo := ref != "" && noModule == nil
	for i := range all {
		b := &all[i]
		ever[sameTitle(b.Title)] = true
		if b.Status == statusClosed {
			continue
		}
		open[sameTitle(b.Title)] = true
		if b.Type == typeEpic && b.Title == healthEpic {
			epic = b.ID
			if b.Description == healthEpicGoal(!goRepo) || b.Description == healthGoalNotGoBefore {
				// go.mod came or went since the epic was made; a goal dk wrote stays.
				// A failed rewrite stops no filing: the next run tries again.
				_, _ = commandIn(ctx, dir, "bd", "update", epic, "--description", healthEpicGoal(goRepo))
			}
		}
	}
	if epic == "" {
		epic, err = commandIn(ctx, dir, "bd", "create", healthEpic, "-t", "epic", "-p", "2", "--silent", "--description", healthEpicGoal(goRepo))
	}
	return epic, open, ever, err
}

// healthEpicGoal is the description of a health epic: the Go goal in a repo
// with go.mod, else the goal naming the checks that do file there.
func healthEpicGoal(goRepo bool) string {
	goal := healthGoalNotGo
	if goRepo {
		goal = healthGoalGo
	}
	return "## Goal\n\n" + goal + "\n\nNorth Star measure: dk's attention"
}

// sameTitle is a title as dedup compares it: case and spacing ignored.
func sameTitle(t string) string { return strings.Join(strings.Fields(strings.ToLower(t)), " ") }

// healthState holds, for each repo and check, when it last ran and main's
// commit then: "<dir><TAB><key><TAB><RFC 3339><TAB><commit>".
func healthState() string { return filepath.Join(stateDir(), "health", "state.tsv") }

// healthLog is where a review's run is logged.
func healthLog(name string) string { return filepath.Join(stateDir(), "health", "runs", name+".log") }

// healthLogFile holds one line per repo per run: "<date><TAB><dir><TAB><line>".
func healthLogFile() string { return filepath.Join(stateDir(), "health", "log.tsv") }

// readHealthState is the state file's lines. A file holding a line it cannot
// read is read as none, so each check is due, and unless dry it is written
// again, by rename, without that line.
func readHealthState(dry bool) [][]string {
	lines := readLines(healthState())
	good := slices.DeleteFunc(slices.Clone(lines), func(l []string) bool {
		_, err := time.Parse(time.RFC3339, l[min(2, len(l)-1)])
		return len(l) < 3 || len(l) > 4 || err != nil
	})
	if len(good) == len(lines) {
		return lines
	}
	if !dry {
		_ = writeLines(healthState(), good)
	}
	return nil
}

// stateAt is when the check key last ran on the repo at dir, the zero time
// when never, and main's commit then, "" when not kept.
func stateAt(state [][]string, dir, key string) (time.Time, string) {
	for _, l := range state {
		if len(l) >= 3 && l[0] == dir && l[1] == key {
			t, _ := time.Parse(time.RFC3339, l[2])
			return t, strings.Join(l[3:], "")
		}
	}
	return time.Time{}, ""
}

// setStateAt records that the check key ran on dir at t on main's commit tip.
func setStateAt(dir, key string, t time.Time, tip string) error {
	lines := slices.DeleteFunc(readLines(healthState()), func(l []string) bool { return len(l) >= 3 && l[0] == dir && l[1] == key })
	return writeLines(healthState(), append(lines, []string{dir, key, t.UTC().Format(time.RFC3339), tip}))
}

func appendHealthLog(start time.Time, dir, line string) {
	_ = os.MkdirAll(filepath.Dir(healthLogFile()), 0o755)
	f, err := os.OpenFile(healthLogFile(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	_, _ = fmt.Fprintf(f, "%s\t%s\t%s\n", start.Format(time.DateOnly), realDir(dir), strings.ReplaceAll(line, "\t", " "))
}

// healthLine is the lines the health log holds for the repo at dir from its
// last date, the weekly reviews' and arete's, as sdlc status prints them, or "".
func healthLine(dir string) string {
	return healthSaid(lastHealth(dir))
}

// nightlyLine starts a health log line the nightly checks wrote
// (--tournaments): it adds to the last weekly run's lines and replaces none.
const nightlyLine = "nightly: "

// lastHealth is the last date the health log holds a weekly run's lines
// for the repo at dir, and those lines; then the date and lines of the
// newest nightly checks after it. Each date is "" with none.
func lastHealth(dir string) (date string, lines []string, night string, nightly []string) {
	dir = realDir(dir)
	for _, l := range readLines(healthLogFile()) {
		if len(l) != 3 || l[1] != dir {
			continue
		}
		if said, ok := strings.CutPrefix(l[2], nightlyLine); ok {
			if l[0] != night {
				night, nightly = l[0], nil
			}
			nightly = append(nightly, said)
			continue
		}
		if l[0] != date {
			date, lines, night, nightly = l[0], nil, "", nil // a weekly run stands in place of the nights before it
		}
		lines = append(lines, l[2])
	}
	return date, lines, night, nightly
}

// healthSaid is the health note of a weekly run on date and a nightly run
// on night, each left out when its date is "": "health (<date>): <the
// weekly lines>; 11-24 <a nightly line>", the night's date in the head
// when it stands alone. It is "" with neither.
func healthSaid(date string, lines []string, night string, nightly []string) string {
	switch {
	case date == "" && night == "":
		return ""
	case date == "":
		return "health (" + night + "): " + strings.Join(nightly, "; ")
	}
	said := slices.Clone(lines)
	if night != "" {
		for _, l := range nightly {
			said = append(said, night[max(0, len(night)-5):]+" "+l) // 2026-11-24 is 11-24
		}
	}
	return "health (" + date + "): " + strings.Join(said, "; ")
}

// healthStale is how old a health run may be and still show in the banner:
// an older result would be read as today's.
const healthStale = 14 * 24 * time.Hour

// healthNotes is what the banner says of health: the failing jobs
// (jobNotes), each repo's nightly notes (repoNotes) and the waiting loops
// (loopNote); then of the repo at dir (R59) its readings in plain words
// (plainHealth), and the oldest open needs-dk bead under its health epic,
// "health waits on you: sdlc-ab1 old-spike: keep or delete? (and 2 more:
// sdlc status)". None when it has none, so the banner grows only when there
// is something to say; the last run's own log is left to sdlc status. Each
// is a note and its tail, the count, which a clipped line keeps.
func healthNotes(dir string, all []bead, now time.Time) [][2]string {
	notes := jobNotes() // a failing job first: dk learns of it nowhere else
	notes = append(notes, repoNotes(dir, now)...)
	if loops := loopNote(now); loops != "" {
		notes = append(notes, [2]string{loops})
	}
	if plain := plainHealth(dir, now); plain != "" {
		notes = append(notes, [2]string{"health: " + plain})
	}
	epics := map[string]bool{}
	for i := range all {
		if b := &all[i]; b.Type == typeEpic && b.Title == healthEpic && b.Status != statusClosed {
			epics[b.ID] = true
		}
	}
	var asks []bead
	for i := range all {
		if b := all[i]; epics[b.Parent] && needsDK(b) && b.Status != statusClosed {
			asks = append(asks, b)
		}
	}
	if len(asks) == 0 {
		return notes
	}
	// bd stamps created_at to the second, so the questions one health run
	// files tie; bd numbers an epic's children in the order made, epic.1,
	// epic.2, which breaks the tie
	created := func(b bead) time.Time { t, _ := time.Parse(time.RFC3339Nano, b.CreatedAt); return t }
	child := func(b bead) int { n, _ := strconv.Atoi(b.ID[strings.LastIndex(b.ID, ".")+1:]); return n }
	slices.SortStableFunc(asks, func(a, b bead) int {
		return cmp.Or(created(a).Compare(created(b)), cmp.Compare(child(a), child(b)), strings.Compare(a.ID, b.ID))
	})
	line := [2]string{"health waits on you: " + asks[0].ID + " " + asks[0].Title}
	if len(asks) > 1 {
		line[1] = fmt.Sprintf(" (and %d more: sdlc status)", len(asks)-1)
	}
	return append(notes, line)
}

// realDir is dir with its links followed, so a repo reads the same however
// its path was reached; dir when it cannot be.
func realDir(dir string) string {
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		return resolved
	}
	return dir
}

// sdlc health is one of the commands; its place orders --help.
var _ = addCommand(90, "health", "Review each repo whose main changed: for each git repo under --root/*/* with --lines code lines changed in --days, run lintbrush's test-altitude, test-effectiveness and bug-audit pass 1 on the packages that changed, and arete once 25 PRs have merged to a repo's main since it last ran there, and file each real finding as a bead under the repo's health epic. One line a repo, also kept for sdlc status.", func() cmd { return &Health{} })

func (h Health) do(ctx context.Context, e env) int {
	h.vault = e.vault
	if h.DayLine != "" {
		return h.dayLine(e.out, e.err)
	}
	return fail(e, h.run(ctx, e.out))
}
