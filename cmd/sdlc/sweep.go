package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/dkoosis/sdlc"
)

// builderDollars is a builder's default cap, the Dollars default below; sdlc
// health keeps one for Bruce's sweep (a test holds the two equal).
const builderDollars = 5

// Sweep works while dk is away: it gives each open PR the step merge and
// the banner give it, then builds the beads the banner would name, up to
// --builders at once, and says what it did, one line each (epic sdlc-4w6).
type Sweep struct {
	ID string        `arg:"" optional:"" help:"An epic's id: work only on its beads and their PRs, check the epic once they close, and stop; or a bead's id: only that bead and its PR."`
	T  time.Duration `name:"time" short:"t" default:"2h" help:"How long the sweep keeps starting beads with no PR merged: each merge before it runs out starts it again, whole. 0 merges PRs and builds nothing. A builder may run past it, by up to --minutes, and by 30 minutes more to ship what it left. It is also the longest the sweep first waits for one already running in the repo to exit, and that wait counts against it."`
	// Within is for a sweep whose own caller is cut off at a set time, as a
	// headless Claude's Bash call is: no merge moves it.
	Within  time.Duration `help:"The longest the sweep keeps starting beads, however many PRs merge; 0, no such limit."`
	Minutes float64       `default:"90" help:"The longest one builder may run, in minutes."`
	// PR is how landElsewhere has a sweep in another repo see to a PR there
	// that closes a bead here: fixed, answered and merged as one of its own
	// (sdlc-ldcv).
	PR []int `name:"pr" hidden:"" help:"Give only these PRs their step, and build nothing."`
	// Silence is the one place the silence limit is set; tests alone change it.
	// The longest gap between lines in 396 builders' transcripts of 21 days to
	// 2026-10-31 was 17.4 minutes, a stalled API; the longest in a sdlc ship, 17
	// (sdlc-5cjn). Past a Bash timeout a command moves to the background and the
	// stream speaks, so reviewWait and clauseWait do not add up to a silence.
	Silence time.Duration `default:"30m" hidden:"" help:"The longest one builder may print nothing."`
	// Heartbeat is how often the sweep renews a building bead's lease, well
	// inside bd's five-minute lease; tests alone change it (sdlc-dlq6).
	Heartbeat time.Duration `default:"1m" hidden:"" help:"How often the sweep renews the lease on a bead its builder works."`
	Dollars   float64       `default:"5" help:"The most one builder may spend, in dollars. One that spends most of it and opens no PR gets one more run, of $2 at most, to ship the work it committed."`
	// Total is how sdlc health keeps the sweep Bruce runs within its own
	// --dollars: it hands the cap down in the environment (sdlc-6oce.9).
	Total float64 `name:"total-dollars" env:"SDLC_SWEEP_TOTAL_DOLLARS" help:"The most the whole sweep's builders may spend, in dollars; 0, no cap. It starts no builder once less than --dollars is left under it."`
	// Spent is the file Bruce's sweeps share the cap through: he may start
	// more than one, and each new one must not get the cap anew.
	Spent string `name:"total-spent" env:"SDLC_SWEEP_TOTAL_SPENT" type:"path" hidden:"" help:"A file holding what the sweeps under one --total-dollars have spent; each adds its own."`
	// Replay is a replay's own limit: it runs after its builder, so a
	// measurement of ~40 minutes neither shares nor lengthens the build's
	// (sdlc-e5w7; dk declined an hour for the build).
	Replay  time.Duration `default:"60m" help:"The longest the replay a bead names may run before its PR merges, and the longest the sweep waits for a PR's CI that holds back the last bead, or, once its time is up or in a sweep of -t 0, for the open PRs' running CI, all of them together."`
	Builder string        `default:"opus" enum:"opus,fable,sonnet,haiku" help:"The model Claude Code builds on: opus by default, good enough for everyday coding at less than fable; fable for tougher work; sonnet or haiku for less. A bead labelled model:<one of these> builds on that one."`
	// Builders is how many build at once in this repo; the machine runs at
	// most machineBuilders in all.
	Builders int `default:"3" help:"How many builders run at once in this repo, each on a bead of another epic; a sweep of one id runs one. At most 5 run on the machine, across every repo."`
	status   *progress
	reserved bool // a running builder's copy: its cap is among those overTotal counts
	// startRun, in a running builder's copy, runs its argument, which starts a
	// ship run, and says whether it did: not once a builder left changes
	startRun func(func()) bool
	busy     bool      // builders still run: a newer sdlc waits to take over (handOn)
	triage   bool      // a triage run's builder (builder)
	fixLater bool      // a PR pass's first round: a fix is put off until every other PR has had its step (sdlc-vcgj, sdlc-vejz)
	oneFix   bool      // a timed sweep's opening PR pass: a PR gets one round of fixes, its CI not waited for, and the build comes back to it (sdlc-vejz)
	ciLater  bool      // a -t 0 PR pass's first round: a PR whose CI runs is put off, and its CI waited for (sdlc-5rqp)
	waited   bool      // a -t 0 sweep's wait for this PR's CI is over: one whose CI still runs is skipped
	noFix    bool      // a timed sweep's last pass over PRs it did not ship: one that needs a fix gets no builder
	final    bool      // a timed sweep's time's-up pass: no later pass sees to a PR it does not read
	ciEnd    time.Time // when a -t 0 sweep's one wait for its PRs' CI ends; zero, not yet begun
	lock     *os.File  // the repo's sweep lock (holdSweep)
	vault    string    // where the project's terms are read (--vault)
	end      time.Time // when it stops starting beads if nothing merges (ends)
	tree     string    // the worktree of its own it works from (ownTree)
	leave    func()    // goes back to the checkout it was started in and removes tree
	// lateWaits is the heads whose CI the sweep waited for once its time
	// was up, so none is waited for twice
	lateWaits map[string]bool
	shipped   map[int]bool // the PRs this sweep's builders shipped
	fixed     map[int]bool // the PRs the opening pass fixed without waiting for their CI (oneFix)
	// leftBatch is the batch PR the opening pass left to its CI, nil when
	// none waits: the build reads its CI while builders run (batchDue)
	leftBatch *atomic.Pointer[string]
	// unread says a pass skipped the PRs, as GitHub did not list them: a
	// sweep that ends before its time's-up pass sees to them first (reread)
	unread *atomic.Bool
	// keeps is the beads whose claim the sweep holds on to as it exits
	// (release): each has work left in its worktree for takeUp
	keeps map[string]bool
}

func (s Sweep) run(ctx context.Context, out io.Writer) error {
	if len(s.PR) > 0 {
		// it builds nothing, and waits for no other sweep: two repos' sweeps
		// that each land a PR in the other would wait for each other
		s.T = 0
	}
	began := time.Now()
	wait := s.T
	if s.Within > 0 {
		wait = min(wait, s.Within)
	}
	held, err := holdSweep(ctx, out, wait)
	if err != nil {
		return err
	}
	defer func() { _ = held.Close() }()
	s.lock = held
	if s.tree, s.leave, err = ownTree(ctx); err != nil {
		return err
	}
	defer s.leave()
	limit := s.T // whole again after each merge, whatever the wait took of the first
	if s.T > 0 { // the wait counts, so the sweep ends when its caller expects; never 0, which builds nothing
		s.T = max(s.T-time.Since(began), time.Second)
	}
	defer keepAwake(ctx)()
	// a builder runs in its own process group, out of reach of the terminal's
	// ^C, so the sweep stops it when it is stopped itself, as when the
	// session it runs under quits (SIGHUP)
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	// its builders claim as this sweep, so bd refuses another sweep the same bead
	if err := os.Setenv("BEADS_ACTOR", "sweep-"+strconv.Itoa(os.Getpid())); err != nil {
		return err
	}
	s.keeps = map[string]bool{}
	defer s.release(ctx)
	s.status = newProgress(ctx)
	s.status.ledger = s.Spent
	s.end = time.Now().Add(s.T)
	if s.T > 0 {
		var most time.Time
		if s.Within > 0 { // from the start, the wait too, as its caller's own limit runs
			most = began.Add(s.Within)
		}
		s.status.timed(s.end, limit, most)
	}
	s.lateWaits, s.shipped, s.fixed = map[string]bool{}, map[int]bool{}, map[int]bool{}
	s.leftBatch, s.unread = new(atomic.Pointer[string]), new(atomic.Bool)
	if !s.status.handed && len(s.PR) == 0 { // a sweep reads its --pr sweep's output for the PR's own line (landElsewhere)
		if err := write(out, budgetLine(ctx)); err != nil {
			return err
		}
	}
	rounds := s.status.Rounds
	var only map[int]bool // every PR, for a sweep with no id
	if s.ID != "" {
		if only, err = s.scopePRs(ctx); err != nil {
			return s.stop(ctx, out, "", "build stopped: "+err.Error())
		}
	}
	// one PR whose CI keeps failing holds up the beads by one round of
	// fixes at most; the build's own passes over what it shipped see to
	// the rest (sdlc-vejz)
	opening := s
	opening.oneFix = s.T > 0
	err = opening.sweepPRs(ctx, out, only, rounds)
	if err == nil {
		err = s.build(ctx, out, rounds)
	}
	switch {
	case err != nil:
		why := "stopped: " + err.Error()
		if left := s.leftOpen(ctx, why); len(left) > 0 {
			why += "; " + strings.Join(left, "; ")
			_ = write(out, why+"\n") // err is what the sweep ends on
		}
		s.status.end(why)
	case s.status.Ended == nil: // -t 0 builds nothing and says nothing more
		s.status.end(timeIsUp)
	}
	return err
}

// ownTree moves this process into a locked worktree of its own at
// origin/main, so a sweep neither reads nor writes the files of the checkout
// it was started in, which may hold a session's edits (sdlc-l9ng). leave
// goes back there and removes the tree; tidy removes one a killed sweep
// left. A fetch that fails leaves origin/main as last fetched: each
// builder's worktree fetches its own.
func ownTree(ctx context.Context) (tree string, leave func(), err error) {
	home, err := os.Getwd()
	if err != nil {
		return "", nil, err
	}
	_, _ = command(ctx, "git", "fetch", "-q", "origin", "+main:"+originMain)
	tree, remove, err := lockedWorktree(ctx, "sdlc-sweep-", originMain)
	if err != nil {
		return "", nil, err
	}
	if err := os.Chdir(tree); err != nil {
		remove()
		return "", nil, err
	}
	startDir = home
	return tree, sync.OnceFunc(func() {
		_ = os.Chdir(home) // else git runs in the folder it is to remove
		startDir = ""
		remove()
	}), nil
}

// originMain is origin's main as last fetched.
const originMain = "refs/remotes/origin/main"

// startDir is the folder a sweep was started in while it works from its own
// tree, else "", this one: a plugin installed for a project is listed under
// that project's folder alone.
var startDir string

// startedIn is startDir, or the current folder when no sweep has left it.
func startedIn() string {
	if startDir != "" {
		return startDir
	}
	dir, _ := os.Getwd()
	return dir
}

// keepAwake holds the Mac out of idle sleep while the sweep runs: asleep on
// battery, builders' clocks ran on while they did no work (sdlc-ofv7). The
// caffeinate waits on the sweep's pid, so a crash drops the assertion too;
// the func it returns drops it at once. Where there is no caffeinate, as on
// Linux, it does nothing.
func keepAwake(ctx context.Context) func() {
	cmd := exec.CommandContext(ctx, "caffeinate", "-i", "-w", strconv.Itoa(os.Getpid())) //nolint:gosec // fixed command and flags; the one argument is this process's own pid
	if cmd.Start() != nil {
		return func() {}
	}
	return func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}
}

// holdSweep shares a lock across the repo's worktrees. The kernel frees it
// when the sweep exits, including a crash; its record names the holder.
// While another sweep holds it, it says so once on out and waits, up to wait.
func holdSweep(ctx context.Context, out io.Writer, wait time.Duration) (*os.File, error) {
	common, err := commonDir(ctx)
	if err != nil {
		return nil, err
	}
	path := sweepStatus(common) + ".lock"
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err == nil && f.Fd() == 3 {
		// bin/sdlc reuses descriptor 3, which would drop the lock handOn
		// keeps; closed before the lock is taken, as any close frees it
		low := f
		f, err = os.OpenFile(path, os.O_RDWR, 0o644)
		_ = low.Close()
	}
	if err != nil {
		return nil, err
	}
	said, end := false, time.Now().Add(wait)
	for {
		record := syscall.Flock_t{Type: syscall.F_WRLCK, Whence: io.SeekStart}
		err = syscall.FcntlFlock(f.Fd(), syscall.F_SETLK, &record)
		if err == nil {
			return f, nil
		}
		if !errors.Is(err, syscall.EAGAIN) && !errors.Is(err, syscall.EACCES) {
			break
		}
		if err = syscall.FcntlFlock(f.Fd(), syscall.F_GETLK, &record); err != nil {
			break
		}
		if record.Type == syscall.F_UNLCK {
			continue // the holder exited between the two calls; try taking it
		}
		left := time.Until(end)
		if left <= 0 {
			err = fmt.Errorf("sweep %d is already running in %s (%s); this one waited %s for it to exit", record.Pid, filepath.Dir(common), sweepProcess(ctx, int(record.Pid)), wait)
			break
		}
		if !said {
			said = true
			if err = write(out, fmt.Sprintf("sweep %d is running in %s (%s); this one waits up to %s for it to exit, then runs\n", record.Pid, filepath.Dir(common), sweepProcess(ctx, int(record.Pid)), wait)); err != nil {
				break
			}
		}
		select {
		case <-ctx.Done():
			err = ctx.Err()
		case <-time.After(min(left, time.Second)):
			continue
		}
		break
	}
	_ = f.Close()
	return nil, err
}

// sweepPRs gives each open PR, oldest first, drafts skipped, its step; with
// only, just the PRs it names. rounds counts each PR's rounds of fixes
// across the sweep. A merge that installs a newer sdlc hands the sweep to
// it before the next PR (handOn). A sweep of -t 0 waits, up to --replay in
// all, for the CI of each PR whose CI runs once every other PR has had its
// step, and gives it its step; one whose CI still runs it says it skipped.
// A list of the open PRs GitHub does not give in three tries costs this
// pass, not the sweep, as a PR not read costs only its own step: three
// GitHub failures in two minutes ended a sweep with green PRs open
// (sdlc-j0bc). A sweep of -t 0, or the time's-up pass over PRs it shipped,
// fails on it, as before; a sweep that ends before its time is up says the
// PRs were not read and stops as it would (reread).
func (s Sweep) sweepPRs(ctx context.Context, out io.Writer, only map[int]bool, rounds map[int]int) error {
	nums, err := slices.Clone(s.PR), error(nil)
	if len(nums) == 0 {
		nums, err = sweepable(ctx)
	}
	if err != nil {
		if ctx.Err() != nil || s.T == 0 || s.final {
			return err
		}
		if s.unread != nil {
			s.unread.Store(true)
		}
		return write(out, "open PRs not read: "+err.Error()+"; this pass is skipped\n")
	}
	slices.Sort(nums)
	bench := benched(time.Now())
	// a fix runs only once every other PR has had its step, so neither a
	// busy machine nor a PR whose CI keeps failing holds up a green PR's
	// merge (sdlc-vcgj, sdlc-vejz)
	first, later, ciLater := s, []int{}, []item{}
	first.fixLater = true
	// a sweep of -t 0 builds nothing, so it has no later pass to merge a PR
	// whose CI still runs: it waits for that CI once the others are seen to
	first.ciLater = s.T == 0
	// the PRs it would merge anyway land on one CI run, not one each
	landed, err := s.batch(ctx, out, nums, only, bench)
	if err != nil {
		return err
	}
	for _, n := range nums {
		if only != nil && !only[n] || landed[n] {
			continue
		}
		if err := s.handOn(); err != nil {
			return err
		}
		line, d := first.sweepPR(ctx, out, strconv.Itoa(n), bench, rounds)
		switch d.Outcome {
		case putOff:
			later = append(later, n)
			continue
		case ciPutOff:
			ciLater = append(ciLater, d)
			continue
		}
		if err := s.sweptPR(ctx, out, line, d); err != nil {
			return err
		}
	}
	for _, n := range later {
		if err := s.handOn(); err != nil {
			return err
		}
		line, d := s.sweepPR(ctx, out, strconv.Itoa(n), bench, rounds)
		if err := s.sweptPR(ctx, out, line, d); err != nil {
			return err
		}
	}
	// the PRs share one wait of --replay, so a sweep with many does not
	// wait --replay for each in turn
	deadline := time.Now().Add(s.ciLimit())
	for _, d := range ciLater {
		if err := s.handOn(); err != nil {
			return err
		}
		sw := s
		sw.waited, sw.ciEnd = true, deadline // a later step's own wait, as an update's, keeps to it
		if limit := time.Until(deadline); limit > 0 {
			if err := write(out, fmt.Sprintf("#%d %s: waiting for its CI, limit %s\n", d.PR, d.Title, limitText(limit.Round(time.Second)))); err != nil {
				return err
			}
			wctx, cancel := context.WithTimeout(ctx, limit)
			watchChecks(wctx, d.ID)
			cancel()
			if err := ctx.Err(); err != nil { // the sweep was stopped mid-wait
				return err
			}
		}
		line, d := sw.sweepPR(ctx, out, d.ID, bench, rounds)
		if err := s.sweptPR(ctx, out, line, d); err != nil {
			return err
		}
	}
	return nil
}

// putOff is the outcome of a PR that needs a fix in a PR pass's first
// round; it is not printed, and the pass comes back to it.
const putOff = "put off"

// ciPutOff is the outcome of a PR whose CI runs in a -t 0 sweep's first
// round; it is not printed, and the sweep waits for that CI and comes back.
const ciPutOff = "CI put off"

// sweptPR prints a PR's line and records it; errLeft once its builder left
// changes. A merge moves the sweep's own tree up to main.
func (s Sweep) sweptPR(ctx context.Context, out io.Writer, line string, d item) error {
	if err := write(out, line+"\n"); err != nil {
		return err
	}
	s.status.done(d)
	if d.Outcome == outcomeMerged && s.tree != "" { // the merge fetched main
		_, _ = command(ctx, "git", "-C", s.tree, "switch", "-q", "--detach", originMain)
	}
	if d.Why == "stopped: "+errLeft.Error() {
		return errLeft
	}
	return nil
}

// scopePRs is the open PRs of the beads a sweep of one id works on
// (inScope); bd's error when it knows no such bead.
func (s Sweep) scopePRs(ctx context.Context) (map[int]bool, error) {
	_, in, err := scope(ctx, s.ID)
	if err != nil {
		return nil, err
	}
	if len(in) == 0 {
		if err := bdJSON(ctx, &[]bead{}, "show", s.ID); err != nil {
			return nil, err
		}
	}
	prs, note := openPRs(ctx)
	if note != "" {
		return nil, errors.New(note)
	}
	only := map[int]bool{}
	for id := range in {
		if p := prFor(prs, id); p != nil {
			only[p.Number] = true
		}
	}
	return only, nil
}

// handOn runs the sweep on in the newest installed sdlc, with the time it
// has left, once this copy is old (outdated); it returns only when that
// cannot run, with why.
func (s Sweep) handOn() error {
	old := selfOutdated()
	// an exec now would orphan the running builders, or forget the usage limit
	if old == "" || s.busy || s.status.limited() != "" {
		return nil
	}
	// the lock is this process's and outlives the exec while its file stays
	// open, so a sweep that waits for this one does not start in between
	if s.lock != nil {
		_ = syscall.FcntlFlock(s.lock.Fd(), syscall.F_SETFD, nil) // no close-on-exec; syscall's one exported fcntl
	}
	if s.leave != nil {
		s.leave() // the newer copy makes its own
	}
	args := os.Args[1:]
	if s.Within > 0 { // what is left of it; 0 would lift it
		args = append(slices.Clone(args), "--within", max(time.Until(s.status.most), time.Second).Round(time.Second).String())
	}
	selfHandOff(sweepArgs(args, time.Until(s.ends())))
	return errors.New(old)
}

// sweepArgs is args with -t set to left, as the sweep it hands on to has
// only the time this one has left.
func sweepArgs(args []string, left time.Duration) []string {
	return append(slices.Clone(args), "-t", max(left, 0).Round(time.Second).String())
}

// awaitSlot waits for one of the machine's builder slots until the sweep's
// time is up (errNoSlot), or ctx's error when it is cancelled first. A
// sweep with a bead to build waits so, its own builders running or not, or
// a sweep already running elsewhere would take back each slot it frees and
// this one would never start another.
func (s Sweep) awaitSlot(ctx context.Context) (*os.File, error) {
	wctx, cancel := context.WithDeadline(ctx, s.ends())
	defer cancel()
	f, err := waitSlot(wctx)
	if ctx.Err() != nil { // a slot taken as the sweep is cancelled is let go
		if f != nil {
			_ = f.Close()
		}
		return nil, ctx.Err()
	}
	return f, err
}

// build builds the next beads, each in its own worktree, until s.T passes
// with nothing merged (ends): up to --builders at once, each of another epic, one at a time
// for a sweep of one id, and each in one of the machine's builder slots
// (takeSlot). Each builder gets the whole of s.Minutes, however little of
// s.T is left: -t bounds when beads start, not when they end (sdlc-ism0.15).
// After each bead it gives its shipped PRs their step again, so findings
// left while it ran are answered (sdlc-sow.22), and while builders run it
// lands a batch left to its CI once that CI ends (batchDue). Between builders it hands
// on to a newer sdlc (handOn). It starts none while main's CI is red or
// once a builder leaves its worktree dirty or hits the usage limit, and stops once those running
// have ended. With the organization's Actions budget spent it starts
// none, and sees to the open PRs as it does with no bead left.
func (s Sweep) build(ctx context.Context, out io.Writer, rounds map[int]int) error {
	out = &syncWriter{w: out} // builders narrate side by side
	tried, shipped, waited := s.status.Tried, s.shipped, map[string]string{}
	if shipped == nil {
		shipped = map[int]bool{}
	}
	s.status.ends(s.ends())
	most := max(s.Builders, 1)
	if s.ID != "" {
		most = 1 // one epic's beads build one after another
	}
	building, ended := map[string]bool{}, make(chan builderEnd)
	// retried is each bead whose worktree a timeout kept from being made,
	// picked once more: once, so a dead network ends the sweep
	retried := map[string]bool{}
	// halt is how the sweep ends once it starts no more builders; it runs
	// once those running have ended
	var halt func() error
	stop := func(why string) {
		if halt == nil {
			halt = func() error { return s.stop(ctx, out, "", why) }
		}
	}
	fail := func(err error) {
		if halt == nil {
			halt = func() error { return err }
		}
	}
	left := false // a builder left changes: that stop names it, over any other
	// a builder's goroutine sets leftEnded as it ends with changes left, so the
	// loop starts no builder while its result waits to be taken
	var leftEnded atomic.Bool
	// starting is held from the loop's last look at leftEnded until its
	// builder runs, and a dirty builder takes it before it sets leftEnded:
	// a builder that ends dirty mid-start says so once that start is done,
	// so no builder starts after its line says none will
	var starting sync.Mutex
	end := func(r builderEnd) {
		delete(building, r.b.ID)
		sw := s
		sw.busy = len(building) > 0
		dirty, err := sw.ended(ctx, out, r, tried, shipped, rounds)
		switch {
		case dirty != "" && left: // the stop names the first; its goroutine printed this one's
		case dirty != "":
			halt = func() error { return s.stop(ctx, out, dirty+"; ", "stopped: "+errLeft.Error()) }
			left = true
		case err != nil:
			fail(err)
		}
	}
	// held is a slot awaitSlot waited for, kept through the next pass's
	// checks, which read the time left, main's CI and the cost cap again
	var held *os.File
	release := func() {
		if held != nil {
			_ = held.Close()
			held = nil
		}
	}
	defer release()
	// a batch left to its CI lands once that CI ends, not when a builder
	// next ends (sdlc-sd79): the loop takes due as it waits on its builders
	due := make(chan *string)
	pctx, quit := context.WithCancel(ctx)
	defer quit()
	go s.batchDue(pctx, due)
	// next waits for a builder to end, or for a waiting batch's CI to end,
	// when it gives the batch's PRs their step as an ended builder does, or,
	// with awaiting, for a builder slot to free, which it leaves in held. It
	// keeps no slot while it waits for another reason, or through a PR's
	// step, whose fix may wait for one.
	next := func(awaiting bool) {
		release()
		var freed chan *os.File // nil, and never ready, unless awaiting
		drop := func() {}
		if awaiting {
			freed = make(chan *os.File, 1)
			wctx, cancel := context.WithCancel(ctx)
			go func() {
				f, _ := s.awaitSlot(wctx) // nil once the time is up or ctx ends, which the loop reads itself
				freed <- f
			}()
			drop = func() {
				cancel()
				if f := <-freed; f != nil {
					_ = f.Close()
				}
			}
			defer cancel()
		}
		select {
		case held = <-freed:
		case r := <-ended:
			drop()
			end(r)
		case bn := <-due:
			drop()
			sw := s
			sw.busy = true
			if err := sw.sweepPRs(ctx, out, shipped, rounds); err != nil {
				fail(err)
			}
			// it had its step: a batch not landed is its PRs' own passes' to see to
			s.leftBatch.CompareAndSwap(bn, nil)
		}
	}
	waitSaid := false // the sweep said it waits for a slot, and has had none since
	take := func() (*os.File, error) {
		f, err := held, error(nil)
		if held = nil; f == nil {
			f, err = takeSlot()
		}
		if err == nil {
			waitSaid = false
		}
		return f, err
	}
	// noSlot settles a slot not taken: wait for one to free, here or in
	// another sweep, or stop
	noSlot := func(err error) {
		if !errors.Is(err, errNoSlot) {
			stop("no bead built: " + err.Error())
			return
		}
		// said, so a sweep that waits is not taken for one that hangs; a
		// waiting line, which the watch does not relay as a milestone
		if !waitSaid {
			waitSaid = true
			if err := write(out, "next bead: waiting: no builder slot free on this machine until "+s.ends().Format("15:04:05")+"\n"); err != nil {
				fail(err)
				return
			}
		}
		if len(building) > 0 {
			next(true)
			return
		}
		f, err := s.awaitSlot(ctx)
		switch {
		case err == nil:
			held = f
		case errors.Is(err, errNoSlot):
			stop("no bead built: " + err.Error())
		default:
			fail(err)
		}
	}
	// timesUp has each open PR in its scope, not only those it shipped,
	// wait for its CI, up to --replay, and merge, then ends the sweep
	// (sdlc-btnl): a green PR whose CI ran on, or whose merge GitHub did not
	// answer, in an earlier pass is not left open (sdlc-xckw). A PR it
	// shipped with a round of fixes left may be fixed; any other gets no
	// builder, as -t has passed. Each CI wait, the first and any after a PR
	// is brought up to main, keeps to one --replay from here. why, if any, is what the PRs
	// and beads it read were left.
	timesUp := func(why string) error {
		up := timeIsUp + s.status.passed() // read now: a merge in this pass comes too late to count
		sw := s
		sw.ciEnd, sw.final = time.Now().Add(s.Replay), true
		fixable, rest := map[int]bool{}, map[int]bool{}
		for n := range shipped {
			if rounds[n] < fixRounds {
				fixable[n] = true
			} else {
				rest[n] = true
			}
		}
		nums, err := s.lastPRs(ctx)
		if err != nil {
			if err := write(out, "open PRs not read: "+err.Error()+"; only those it shipped are seen to\n"); err != nil {
				return err
			}
		}
		for _, n := range nums {
			if !fixable[n] {
				rest[n] = true
			}
		}
		if len(fixable) > 0 {
			if err := sw.sweepPRs(ctx, out, fixable, rounds); err != nil {
				return err
			}
		}
		if len(rest) > 0 {
			sw.noFix = true
			if err := sw.sweepPRs(ctx, out, rest, rounds); err != nil {
				return err
			}
		}
		if limit := s.status.limited(); limit != "" { // a fix in this pass hit it
			return s.stop(ctx, out, "", limit)
		}
		if why != "" {
			return s.stop(ctx, out, "", up+": "+why)
		}
		return s.stop(ctx, out, "", up)
	}
	told := map[string]bool{}                                         // the lines on merged beads already printed: one bd will not close is tried again each pass
	waitedRun := 0                                                    // the newer run on main the sweep said it waits for
	for rest := time.Until(s.ends()); ; rest = time.Until(s.ends()) { // the PR pass used some
		if why := s.status.limited(); why != "" { // it would end every builder
			stop(why)
		}
		if halt != nil || leftEnded.Load() || rest <= 0 || len(building) >= most {
			release() // no builder starts: a PR's last fix may need it
			if len(building) == 0 {
				break
			}
			next(false)
			continue
		}
		if len(building) == 0 { // a newer sdlc takes over only between builders
			if err := s.handOn(); err != nil {
				return err
			}
		}
		closed, unclosed, err := closeMergedBeads(ctx, s.ID)
		closed = slices.DeleteFunc(closed, func(l string) bool { return told[l] })
		for _, l := range closed {
			told[l] = true
		}
		if err := write(out, strings.Join(append(closed, ""), "\n")); err != nil {
			fail(err)
			continue
		}
		if err != nil {
			stop("no bead built: " + err.Error())
			continue
		}
		if job, run := mainRedRunning(ctx); job != "" {
			if run == 0 {
				stop("no bead built: main is red: " + redMain(job))
				continue
			}
			// a newer run may be the fix's: wait for it, not stop (sdlc-ulq0)
			if waitedRun != run {
				waitedRun = run
				if err := write(out, fmt.Sprintf("main is red: %s; waiting for its newer run %d to finish\n", redMain(job), run)); err != nil {
					fail(err)
					continue
				}
			}
			if len(building) > 0 {
				next(false)
				continue
			}
			release() // it waits on CI, not on a builder: another sweep may take the slot
			select {
			case <-ctx.Done():
				stop("no bead built: main is red: " + redMain(job))
			case <-time.After(min(redPoll, rest)):
			}
			continue
		}
		if why := s.overTotal(s.Dollars); why != "" {
			if len(building) > 0 { // a running builder's cap counts until it ends
				next(false)
				continue
			}
			stop("no bead built: " + why)
			continue
		}
		if b, ok := s.toTriage(ctx, unclosed); ok {
			slot, err := take() // its headless run is one of the machine's builders
			if err != nil {
				noSlot(err)
				continue
			}
			last, _ := stopNotes(ctx, b.ID)
			said, settled, err := s.triageRun(ctx, out, b, "its builders were stopped twice; the last note says: "+last, false)
			_ = slot.Close()
			if err != nil { // else the next pass picks the same bead
				stop("no bead built: " + b.ID + " not triaged: " + err.Error())
				continue
			}
			if err := write(out, b.ID+" "+b.Title+": triaged: "+said+"\n"); err != nil {
				fail(err)
				continue
			}
			s.status.done(item{Kind: kindBead, ID: b.ID, Title: b.Title, Outcome: "triaged", Why: said})
			if settled {
				s.status.set(func() { delete(tried, b.ID) }) // built again, from its branch
			}
			continue
		}
		b, ok, skipped, err := sweepBead(ctx, out, tried, unclosed, building, s.status.leftDK(), s.ID)
		if err != nil {
			stop("build stopped: " + err.Error())
			continue
		}
		overBudget := ""
		if ok {
			said := s.status.Budget != ""
			overBudget = actionsSpent(ctx, s.status.Budget)
			s.status.set(func() { s.status.Budget = overBudget; s.status.save() })
			if overBudget != "" && !said { // now, as the open PRs may take an hour yet
				if err := write(out, "next bead: not started: "+overBudget+"\n"); err != nil {
					fail(err)
					continue
				}
			}
		}
		if !ok || overBudget != "" {
			release() // it waits on PRs, not on a builder
			waitSaid = false
			if len(building) > 0 { // an ending builder may free its epic's next bead
				next(false)
				continue
			}
			// a bead left only for an open PR has that PR seen to here, so
			// no session restarts the sweep to merge it (sdlc-8cc3, sdlc-1ilk);
			// so has a PR this sweep shipped, whose bead it tried, until its
			// rounds of fixes are used up and it is left for dk (sdlc-jm9n)
			wait := slices.Clone(skipped)
			for n := range shipped {
				if rounds[n] < fixRounds {
					wait = append(wait, item{PR: n})
				}
			}
			if overBudget != "" { // no bead was skipped to name the PRs still open
				nums, err := s.lastPRs(ctx)
				if err != nil {
					if err := write(out, "open PRs not read: "+err.Error()+"; only those it shipped are seen to\n"); err != nil {
						return err
					}
				}
				leftDK := s.status.leftDK()
				for _, n := range nums {
					if rounds[n] < fixRounds && !leftDK[n] {
						wait = append(wait, item{PR: n})
					}
				}
			}
			acted, stuck, err := s.awaitPRs(ctx, out, wait, waited, rounds)
			if err != nil {
				return err
			} else if acted {
				continue
			}
			// a bead whose fix shipped to another repo holds its epic until
			// that PR merges; the sweep merges it there (sdlc-paeb)
			landed, held, err := s.landElsewhere(ctx, out, waited)
			if err != nil {
				return err
			} else if landed || s.status.limited() != "" {
				continue
			}
			stuck = append(stuck, held...)
			for _, d := range skipped {
				if err := write(out, d.ID+" "+d.Title+": skipped, "+d.Why+"\n"); err != nil {
					return err
				}
				s.status.done(d)
			}
			why := ""
			if s.ID != "" && len(stuck) > 0 {
				why = strings.Join(stuck, "; ")
			}
			if overBudget != "" {
				why = strings.TrimSuffix("no bead built: "+overBudget+"; "+why, "; ")
			}
			if s.late() { // its time ran out while it read them
				return timesUp(why)
			}
			if err := s.reread(ctx, out, rounds); err != nil {
				return err
			}
			if overBudget != "" {
				return s.stop(ctx, out, "", why)
			}
			if why != "" {
				return s.stop(ctx, out, "", "no bead left to build: "+why)
			}
			return s.stop(ctx, out, "", "no bead left to build")
		}
		// the checks above take time too: -t's end, read again, stops a start
		if time.Until(s.ends()) <= 0 {
			release()
			continue
		}
		slot, err := take() // picked first, so a sweep with nothing to build waits for no slot
		if err != nil {
			noSlot(err)
			continue
		}
		starting.Lock()
		// a builder ended dirty, or at the usage limit, during the checks above
		if leftEnded.Load() || s.status.limited() != "" {
			starting.Unlock()
			_ = slot.Close()
			continue
		}
		s.status.set(func() { tried[b.ID] = true })
		// it claims the bead before it makes the worktree, so a second sweep
		// that picked it too passes it over (bd refuses its claim); a bead
		// picked in progress under a lapsed claim is a stalled one (dueBead)
		if b.Type != typeEpic {
			if err := claim(ctx, b, true); err != nil {
				starting.Unlock()
				_ = slot.Close()
				d := item{Kind: kindBead, ID: b.ID, Title: b.Title, Outcome: outcomeLeft, Why: "not claimed: " + err.Error()}
				if err := write(out, b.ID+" "+b.Title+": skipped, "+d.Why+"\n"); err != nil {
					fail(err)
					continue
				}
				s.status.done(d)
				continue
			}
		}
		doing, name := "building, limit "+limitText(time.Duration(s.Minutes*float64(time.Minute))), startName(ctx, b)
		if b.Type == typeEpic {
			doing, name = "checking", b.ID+"-check"
		}
		if err := write(out, b.ID+" "+b.Title+": "+doing+"\n"); err != nil {
			starting.Unlock()
			_ = slot.Close()
			fail(err)
			continue
		}
		s.status.building(b.ID, b.Title)
		building[b.ID] = true
		// the worktree is made here, one at a time, as git locks the repo's
		// config to add one; the builder runs beside the others
		held, dir, err := s.workIn(ctx, name, b)
		if err != nil {
			// an ended sweep's work not taken up stays held, for the next
			// sweep to try again
			if b.Status == statusInProgress && sweepGone(b.Assignee) {
				s.holdOn(b.ID)
			}
			starting.Unlock()
			_ = slot.Close()
			r := builderEnd{b: b, said: "not built: " + err.Error()}
			// an ended sweep's work stays held, above, for the next sweep
			if slow(err.Error()) && !retried[b.ID] && b.Status != statusInProgress {
				retried[b.ID] = true
				if b.Type != typeEpic {
					unclaim(ctx, b)
				}
				delete(building, b.ID)
				s.status.stopped(b.ID)
				s.status.set(func() { delete(tried, b.ID) })
				if err := write(out, s.endLine(r)+"; tried again later in this sweep\n"); err != nil {
					fail(err)
				}
				continue
			}
			r.err = write(out, s.endLine(r)+"\n")
			end(r)
			continue
		}
		sw := s
		sw.reserved = true // its cap is counted among those running
		sw.Builder = s.modelFor(b)
		sw.startRun = func(start func()) bool {
			starting.Lock()
			defer starting.Unlock()
			if leftEnded.Load() {
				return false
			}
			start()
			return true
		}
		go func() {
			defer func() { _ = held.Close() }()
			r := sw.runOne(ctx, out, b, dir)
			// it says it ended now, not once the loop takes r: the loop may
			// be on another builder's PR for as long as that PR's fix runs
			// (sdlc-ixe3)
			// one that left changes has its own line too, so the watch stops
			// naming it while the others finish (sdlc-oe6u); its full line
			// is the sweep's last
			line := sw.endLine(r)
			if r.left {
				starting.Lock()
				leftEnded.Store(true)
				starting.Unlock()
				line = b.ID + " " + b.Title + ": " + sw.Builder + ": stopped, " + errLeft.Error() + "; the sweep starts no more builders"
			}
			r.err = write(out, line+"\n")
			sw.status.stopped(b.ID)
			// its slot frees before it waits to be heard, as its PR's fix
			// may wait for one
			_ = slot.Close()
			ended <- r
		}()
		starting.Unlock()
	}
	if halt != nil {
		// a PR the opening pass fixed has its CI read before the sweep
		// stops, as main went red or the cap ran out; not once a builder
		// left changes, when no builder runs
		if !left && !leftEnded.Load() {
			if len(s.fixed) > 0 {
				for n := range s.fixed { // as a fix's own wait, which oneFix skipped
					s.watchCI(ctx, strconv.Itoa(n))
				}
				if err := s.sweepPRs(ctx, out, s.fixed, rounds); err != nil {
					return err
				}
			}
			if err := s.reread(ctx, out, rounds); err != nil {
				return err
			}
		}
		return halt()
	}
	if s.T > 0 {
		if why := s.status.Budget; why != "" {
			return timesUp("no bead built: " + why)
		}
		return timesUp("")
	}
	return nil
}

// lastPRs is the open PRs a timed sweep sees to once its time is up: every
// one, or in a sweep of one id, those of its beads.
func (s Sweep) lastPRs(ctx context.Context) ([]int, error) {
	if s.ID != "" {
		only, err := s.scopePRs(ctx)
		return slices.Collect(maps.Keys(only)), err
	}
	return sweepable(ctx)
}

// reread is the last pass of a timed sweep that ends before its time is up
// when an earlier pass did not read the list of open PRs: no later pass
// would see to them (sdlc-j0bc). A PR that needs a fix gets no builder. A
// list still not read is said and skipped, as in the time's-up pass: a
// failed listing alone does not end the sweep with exit 1.
func (s Sweep) reread(ctx context.Context, out io.Writer, rounds map[int]int) error {
	if s.unread == nil || !s.unread.Swap(false) {
		return nil
	}
	var only map[int]bool // every PR, for a sweep with no id
	if s.ID != "" {
		var err error
		if only, err = s.scopePRs(ctx); err != nil {
			return err
		}
	}
	s.noFix = true
	return s.sweepPRs(ctx, out, only, rounds)
}

// ends is when the sweep stops starting beads: -t after it began or after
// its last merge, whichever is later (progress.merged).
func (s Sweep) ends() time.Time {
	if s.status == nil { // a Sweep a test builds
		return s.end
	}
	return s.status.endsAt(s.end)
}

// late says a timed sweep's time is up: no later pass will see to a PR. A
// sweep of -t 0 waits for its PRs' CI in sweepPRs instead (sdlc-5rqp).
func (s Sweep) late() bool {
	return s.T > 0 && !time.Now().Before(s.ends())
}

// unclaim gives b back, open and unassigned, while this sweep still holds
// it in progress: a builder that ends with no PR leaves the sweep's claim,
// which bd holds against every other actor until --force (sdlc-tup9). A bead
// its builder closed, or another actor holds, bd leaves as it is; its
// refusal, like any other failure, leaves the claim, which claim and pick
// already treat as free once this sweep has ended.
func unclaim(ctx context.Context, b bead) {
	// a sweep stopped by ^C still gives it back
	giveBack(context.WithoutCancel(ctx), b)
}

// giveBack is unclaim within ctx's own bound.
func giveBack(ctx context.Context, b bead) {
	_, _ = command(ctx, "bd", "update", b.ID, "--status", "open", "--assignee", "",
		"--if-assignee", actor(ctx), "--if-status", statusInProgress)
}

// holdOn has release leave the claim on bead id. A Sweep a test builds has
// no keeps, and no release to read it.
func (s Sweep) holdOn(id string) {
	if s.keeps != nil {
		s.keeps[id] = true
	}
}

// release lets go of every claim the sweep still holds as it exits, so a
// later bd close needs no --force (sdlc-7z3s): a bead in progress goes back
// open (unclaim), and any other loses only its assignee. A bead with changes
// left in its worktree stays held, as takeUp finds them by that claim. A
// sweep killed before this runs leaves claims that claim frees (deadHold).
// bd's failure leaves them so too.
func (s Sweep) release(ctx context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	var held []bead
	if err := bdJSON(ctx, &held, "list", "--assignee", actor(ctx), "--limit", "0"); err != nil {
		return
	}
	for i := range held {
		switch b := &held[i]; {
		case s.keeps[b.ID]:
		case b.Status == statusInProgress:
			giveBack(ctx, *b)
		default:
			_, _ = command(ctx, "bd", "update", b.ID, "--assignee", "", "--if-assignee", actor(ctx))
		}
	}
}

// keepLease renews the lease on b, which the sweep claimed, each
// s.Heartbeat until the func it returns is called: bd lets a lease lapse
// after five minutes with no heartbeat, and a builder runs far longer, so a
// peer read its bead as abandoned (sdlc-dlq6). A refused heartbeat, as once
// the builder's PR merged and closed b, is left: the next tries again. A
// heartbeat of 0 or less, as a Sweep a test builds leaves it, renews none.
func (s Sweep) keepLease(ctx context.Context, b bead) func() {
	if s.Heartbeat <= 0 {
		return func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(s.Heartbeat)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				_, _ = command(ctx, "bd", "heartbeat", b.ID)
			}
		}
	}()
	return func() { cancel(); <-done }
}

// builderEnd is what came of one builder: what it said, the PR it shipped,
// whether it did, whether it left changes in its worktree, and whether its
// line, printed as it ended, failed to write.
type builderEnd struct {
	b    bead
	said string
	// n is the PR it opened, 0 for none in this repo; -n when it failed after,
	// so may hold a commit it never pushed: the closing line names that PR, and
	// this round gives it no step
	n    int
	ok   bool
	left bool
	err  error
}

// endLine is the line that says what came of r's builder.
func (s Sweep) endLine(r builderEnd) string {
	return r.b.ID + " " + r.b.Title + ": " + s.modelFor(r.b) + ": " + r.said
}

// builderModels are the models --builder takes, as its enum lists them.
var builderModels = []string{"opus", "fable", "sonnet", "haiku"}

// modelLabel prefixes the label that names the model a bead builds on, as
// model:sonnet, so one sweep mixes models (sdlc-nx11).
const modelLabel = "model:"

// modelFor is the model b builds on: the one its model label names, else
// --builder. A model label that names no model --builder takes, as
// cc-plugins' model:3, is not one.
func (s Sweep) modelFor(b bead) string {
	for _, l := range b.Labels {
		if m, ok := strings.CutPrefix(l, modelLabel); ok && slices.Contains(builderModels, m) {
			return m
		}
	}
	return s.Builder
}

// workIn holds the lock of b's worktree name, takes b up there and makes
// the worktree. A sweep that holds the worktree's lock is working in it:
// an epic has no claim, so this alone stops a second check of it.
func (s Sweep) workIn(ctx context.Context, name string, b bead) (*os.File, string, error) {
	held, err := lock("worktree-"+name, syscall.LOCK_EX|syscall.LOCK_NB)
	if err != nil {
		return nil, "", errors.New("another sweep is working in it")
	}
	// whether a session is using it is read before the sweep touches it
	dir, err := worktreeDir(ctx, name)
	free := err == nil && (!exists(dir) || swept(dir) || inUse(ctx, dir) == "")
	if err == nil {
		err = takeUp(ctx, name, b)
	}
	if err == nil {
		dir, err = worktree(ctx, name, "main")
	}
	if err != nil {
		_ = held.Close()
		return nil, "", err
	}
	markBuilder(ctx, dir, b.ID, free)
	return held, dir, nil
}

// runOne runs b's builder or checker in dir. A builder that ends with no
// PR on GitHub and no changes left gives b back (unclaim); one that left changes
// keeps it held, so the next sweep takes its work up (takeUp).
func (s Sweep) runOne(ctx context.Context, out io.Writer, b bead, dir string) builderEnd {
	work := s.built
	if b.Type == typeEpic {
		work = s.checked
	}
	r := builderEnd{b: b}
	stop := func() {}
	if b.Type != typeEpic { // an epic is checked unclaimed
		stop = s.keepLease(ctx, b)
	}
	r.said, r.n, r.ok = work(ctx, out, dir, b)
	stop()
	r.left = leftChanges(ctx, dir)
	if !r.ok && !r.left && b.Type != typeEpic {
		// a builder may open its PR and still fail; only GitHub, read in
		// full, says no PR holds b's work
		if p, unread := beadPR(ctx, b, time.Time{}); p == nil && unread == "" {
			unclaim(ctx, b)
		}
	}
	return r
}

// ended takes in what came of one builder, whose line its goroutine printed
// as it ended: it records it and gives its shipped PRs their step again.
// When the builder left changes no line was printed, and it returns the
// line, for the sweep's last.
func (s Sweep) ended(ctx context.Context, out io.Writer, r builderEnd, tried map[string]bool, shipped map[int]bool, rounds map[int]int) (string, error) {
	b := r.b
	line := s.endLine(r)
	d := item{Kind: kindBead, ID: b.ID, Title: b.Title, Outcome: "shipped", PR: max(r.n, -r.n)}
	switch {
	case !r.ok && strings.HasPrefix(r.said, usageLimit): // the account's limit, not the bead's failure
		d.Outcome, d.Why = "waiting", "waiting: "+r.said
	case !r.ok:
		d.Outcome, d.Why = "failed", r.said
	case strings.HasPrefix(r.said, deferredSaid):
		d.Outcome, d.Why = "deferred", r.said
	case r.n == 0 && strings.HasPrefix(r.said, shippedAs): // in another repo: the closing line reads it again
		d.Why = r.said
	case b.Type == typeEpic:
		d.Outcome, d.Why = "checked", r.said
		if strings.Contains(r.said, "gaps filed: ") {
			s.status.set(func() { delete(tried, b.ID) }) // checked again once its gaps close (sdlc-8cc3)
		}
	}
	s.status.built(d)
	if r.left { // its stop holds, though its own line did not write
		s.holdOn(b.ID)
		return line, nil
	}
	if r.err != nil {
		return "", r.err
	}
	if r.n > 0 {
		shipped[r.n] = true
	}
	if len(shipped) > 0 {
		return "", s.sweepPRs(ctx, out, shipped, rounds)
	}
	return "", nil
}

// syncWriter writes to w one Write at a time.
type syncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *syncWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// awaitPRs sees to each open PR a skipped bead waits on, or the sweep
// shipped, so it merges and the bead is built in this sweep. It waits, up to --replay and what -t has
// left, for CI that runs (sdlc-8cc3), once for each head, so a hung check is
// not waited on again, and for each bot asked, until it is overdue
// (sdlc-9uri); it gives a PR the sweep can act on (failing CI, a
// finding, a conflict, a merge) its step, once for each head and step
// (sdlc-1ilk), when the PR is the sweep's own. PRs it would merge anyway it
// lands on one CI run first (batch), as a batch the opening pass left to its
// CI (sdlc-neyr). It says whether it acted on
// any, and names each PR it could not act on, with why: another bead's,
// waiting for dk, its rounds of fixes used up, or already seen to at its
// head.
func (s Sweep) awaitPRs(ctx context.Context, out io.Writer, skipped []item, seen map[string]string, rounds map[int]int) (acted bool, stuck []string, err error) {
	nums := map[int]bool{}
	for _, d := range skipped {
		if d.PR != 0 {
			nums[d.PR] = true
		}
	}
	bench := benched(time.Now())
	// a sweep of one id gives a step only to its own beads' PRs (R50)
	var mine map[int]bool
	if s.ID != "" && len(nums) > 0 {
		if mine, err = s.scopePRs(ctx); err != nil {
			return false, nil, err
		}
	}
	// a batch the opening pass left to its CI is waited for and lands here
	landed, err := s.batch(ctx, out, slices.Sorted(maps.Keys(nums)), mine, bench)
	if err != nil {
		return false, nil, err
	}
	for n := range landed {
		delete(nums, n)
		acted = true
	}
	for _, n := range slices.Sorted(maps.Keys(nums)) {
		p, threads, err := readPR(ctx, strconv.Itoa(n))
		if err != nil {
			stuck = append(stuck, fmt.Sprintf("#%d: not read: %s", n, err))
			if err := write(out, fmt.Sprintf("#%d: not seen to: not read: %s\n", n, err)); err != nil {
				return acted, stuck, err
			}
			continue
		}
		if p.State != prOpen && p.State != "" {
			continue
		}
		head := fmt.Sprintf("#%d %s: ", n, p.Title)
		w, b, why := waitsOn(p, threads, bench)
		do := waitRules[w].sweep
		ci := w == onRunning || w == onUnknown
		// a bot asked is waited on until it is overdue, when the next
		// pass goes on to the next bot in turn (silences)
		var botDue time.Duration
		if w == onBot {
			if _, at := askedAt(p, b); !at.IsZero() {
				ci = true
				botDue = time.Until(at.Add(overdue))
			}
		}
		if (w == onHung || w == onFailing) && (mine == nil || mine[n]) { // a stalled run in its scope is rerun once, and its CI waited on (unstick)
			switch line, blocked, err := unstick(ctx, p); {
			case err != nil:
				why = err.Error()
			case blocked:
				why = line
			case line != "":
				if err := write(out, head+line+"\n"); err != nil {
					return acted, stuck, err
				}
				w, do, ci = onRunning, sweepWait, true
			}
		}
		// b is the bot asked or waited on, so neither the CI's wait nor
		// another bot's passes for this one's (sdlc-9uri)
		key := p.Head + "#" + strconv.Itoa(n) + " " + do + " " + b.name
		// a fix past its rounds goes to sweepPR, which triages it once (R48)
		switch said, ok := seen[key]; {
		case ok:
			stuck = append(stuck, head+cmp.Or(said, why))
			continue
		case mine != nil && !mine[n]:
			stuck = append(stuck, head+"not this sweep's to see to: "+why)
			continue
		case w == onDK:
			// a PR that came to wait on dk since the opening pass is left
			// for him here, so it frees its epic's other beads (busyEpics)
			// and the next pass builds them; once a head, as seen says
			left := "left for dk: " + why + p.onceDKSays(threads)
			seen[key] = left
			rescued(closes(p.Body)...)
			if err := write(out, head+left+"\n"); err != nil {
				return acted, stuck, err
			}
			s.status.done(item{Kind: "pr", ID: strconv.Itoa(n), Title: p.Title, Outcome: outcomeLeft, Why: left, PR: n})
			acted = true
			continue
		case !ci && do != "fix" && do != pluginUpdate && do != sweepMerge && do != "ask":
			stuck = append(stuck, head+why)
			continue
		}
		seen[key] = ""
		if ci {
			limit := s.ciLimit()
			if limit <= 0 {
				stuck = append(stuck, head+"no time left to wait: "+why)
				continue
			}
			if w == onBot {
				limit = max(0, min(limit, botDue))
				if err := write(out, head+"waiting for "+b.name+"'s review, limit "+limitText(limit)+"\n"); err != nil {
					return acted, stuck, err
				}
				select {
				case <-ctx.Done():
					return acted, stuck, ctx.Err()
				case <-time.After(limit):
				}
				acted = true
				continue
			}
			if err := write(out, head+"waiting for its CI, limit "+limitText(limit)+"\n"); err != nil {
				return acted, stuck, err
			}
			s.watchCI(ctx, strconv.Itoa(n))
		}
		if err := s.handOn(); err != nil {
			return acted, stuck, err
		}
		line, d := s.sweepPR(ctx, out, strconv.Itoa(n), bench, rounds)
		if err := s.sweptPR(ctx, out, line, d); err != nil {
			return acted, stuck, err
		}
		seen[key], acted = d.Why, true
		// a fix stopped once gets its second try here, at the same head: else
		// its PR, no longer left for dk, would hold its epic to the sweep's
		// end. Once a PR, as a builder may drop the wip commit that counts it
		if again := "again #" + strconv.Itoa(n); strings.HasSuffix(d.Why, tryAgain) {
			if _, had := seen[again]; !had {
				seen[again] = ""
				delete(seen, key)
			}
		}
	}
	return acted, stuck, nil
}

// landElsewhere merges each open PR in another of dk's repos that closes a
// bead this sweep covers, from that repo's checkout beside this one, where
// dk keeps his repos (beadHome): it runs a sweep of that one PR there,
// which waits for its CI, fixes it, answers its findings and merges it,
// closing the bead here. Without it the bead held its
// epic's other beads until someone merged the PR by hand and started the
// sweep again (sdlc-paeb). A PR under another owner it only names
// (sdlc-aeyw). It tries each PR once a head, and says whether
// it merged any and why each other one is not merged. A failed read of the
// other repos is named, and only the PRs it did find are seen to.
func (s Sweep) landElsewhere(ctx context.Context, out io.Writer, seen map[string]string) (landed bool, stuck []string, err error) {
	prs, rerr := elsewherePRs(ctx, mergedWait)
	if rerr != nil { // a later pass or sweep reads the rest again
		stuck = append(stuck, rerr.Error())
		if _, said := seen[rerr.Error()]; !said { // once, not each pass
			seen[rerr.Error()] = ""
			if err := write(out, rerr.Error()+"\n"); err != nil {
				return false, stuck, err
			}
		}
	}
	// a PR merged here closes an open bead this repo holds: the search
	// matches words, not ids; a sweep of one id merges only its own
	// beads' (R50)
	all, in, err := scope(ctx, s.ID)
	if err != nil {
		return false, nil, err
	}
	open := map[string]bool{}
	for k := range all {
		if b := &all[k]; b.Status != statusClosed && (s.ID == "" || in[b.ID]) {
			open[b.ID] = true
		}
	}
	self, err := os.Executable()
	if err != nil {
		return false, nil, err
	}
	for i := range prs {
		p := &prs[i]
		if !slices.ContainsFunc(closes(p.Body), func(id string) bool { return open[id] }) {
			continue
		}
		head := p.ref() + " " + p.Title + ": "
		key := p.URL + " " + p.Head + " " + sweepMerge
		if said, ok := seen[key]; ok {
			stuck = append(stuck, head+said)
			continue
		}
		dir, left := "", "not merged: it waits to be merged there, under another GitHub owner"
		if !p.Foreign {
			dir, left = repoBeside(ctx, *p), "not merged: no checkout of its repo beside this one"
		}
		if dir == "" {
			seen[key] = left
			s.status.set(func() { s.status.away[p.ref()] = left })
			stuck = append(stuck, head+seen[key])
			if err := write(out, head+seen[key]+"\n"); err != nil {
				return landed, stuck, err
			}
			continue
		}
		// a sweep there sees to it as to one of its own: it waits for its CI
		// up to what --replay has left, fixes failing CI, answers findings and
		// merges, where sdlc merge alone refused a PR
		// with a finding open (sdlc-ldcv); its merge closes the bead here
		n := strconv.Itoa(p.Number)
		args := []string{"sweep", "--pr", n, "--dollars", fmt.Sprint(s.Dollars), "--minutes", fmt.Sprint(s.Minutes), "--replay", max(s.ciLimit(), time.Second).String()}
		// the cap is shared: through the ledger when the sweeps keep one,
		// which holds this sweep's spend already, else by what is left of it
		switch spent, _ := s.status.spending(); {
		case s.Total > 0 && s.Spent != "":
			args = append(args, "--total-dollars", fmt.Sprint(s.Total), "--total-spent", s.Spent)
		case s.Total > 0:
			args = append(args, "--total-dollars", fmt.Sprint(max(s.Total-spent, 0.01)))
		}
		ran, err := commandIn(ctx, dir, self, args...)
		said := strings.TrimSpace(ran)
		for line := range strings.Lines(ran) {
			if strings.HasPrefix(line, usageLimit+": ") { // the account's limit, so this sweep's too
				s.status.set(func() { s.status.usage = strings.TrimSpace(line) })
			}
			if strings.HasPrefix(line, "#"+n+" ") {
				said = strings.TrimSpace(strings.TrimPrefix(line, "#"+n+" "+p.Title+": "))
				// sdlc merge takes a bare number, so run here it would act on this repo's #n
				// the last one is the command's: a reason may hold the same words
				if at := strings.LastIndex(said, onceHeSays); at >= 0 {
					at += len(onceHeSays)
					said = said[:at] + "cd '" + strings.ReplaceAll(dir, "'", `'\''`) + "' && " + said[at:]
				}
			}
		}
		// its merge may fail after GitHub merged it, when a later step of
		// settle fails; the bead it closed holds nothing then
		var now pr
		state, serr := commandIn(ctx, dir, "gh", "pr", "view", n, "--json", "state")
		merged := serr == nil && json.Unmarshal([]byte(state), &now) == nil && now.State == prMerged
		switch {
		case merged && err == nil:
			landed = true
		case merged:
			said, landed = "merged, but: "+err.Error(), true
		case err != nil:
			said = "not merged: " + err.Error()
			stuck = append(stuck, head+said)
		default:
			said = "not merged: " + said
			stuck = append(stuck, head+said)
		}
		s.status.set(func() { s.status.away[p.ref()] = strings.TrimSpace(said) })
		seen[key] = said
		if merged { // a merge there is as much the sweep's as one here
			s.status.merged()
		}
		if err := write(out, head+strings.TrimSpace(said)+"\n"); err != nil {
			return landed, stuck, err
		}
		if s.status.limited() != "" {
			break
		}
	}
	return landed, stuck, nil
}

// sessionQuiet is how long a session's worktree must go untouched before a
// sweep takes it over to fix its PR: the session that opened sdlc #989 had
// been quiet an hour when its findings were answered by hand (sdlc-ldcv).
const sessionQuiet = time.Hour

// inUse says why a sweep may not take over dir, another session's worktree
// of a PR's branch, or "" when it may: dir is a linked worktree of this
// repo, wherever it sits, no running process holds its lock, and neither its
// git files nor its folder changed within sessionQuiet, but for what a
// builder of a sweep's did before it exited (builderMark), and it holds no
// change, untracked files included. The main checkout, git's first worktree,
// is dk's and never taken. An agent's worktree outside .claude/worktrees left
// #1348 and #1359 for dk until it was removed by hand (sdlc-10su).
func inUse(ctx context.Context, dir string) string {
	list, err := command(ctx, "git", "worktree", "list", "--porcelain")
	if err != nil {
		return "its lock not read: " + err.Error()
	}
	linked := false
	for i, wt := range worktrees(list) {
		if wt.path != dir {
			continue
		}
		if i == 0 {
			return "the main checkout, which a sweep never takes"
		}
		if wt.locked && lockLive(wt.reason) {
			return "locked by a running session (" + wt.reason + ")"
		}
		linked = true
	}
	if !linked {
		return "not a worktree of this repo"
	}
	last, built := lastWorked(ctx, dir)
	if last.IsZero() {
		return "its git files not read"
	}
	// a file it writes and has not added moves none of those times; the
	// status leaves the index as it is, so it does not read as a session
	if st, err := command(ctx, "git", "--no-optional-locks", "-C", dir, "status", "--porcelain", "--untracked-files=all"); err != nil || st != "" {
		return "which holds changes not committed"
	}
	if built {
		return "" // a sweep's builder was the last to work there
	}
	if ago := time.Since(last); ago < sessionQuiet {
		return "where a session worked " + ago.Round(time.Minute).String() + " ago"
	}
	return ""
}

// repoBeside is the checkout of p's repo beside this one, named as the repo
// is, or "" when there is none.
func repoBeside(ctx context.Context, p pr) string {
	common, err := commonDir(ctx)
	if err != nil {
		return ""
	}
	repo, _, _ := strings.Cut(strings.TrimPrefix(p.URL, "https://github.com/"), "/pull/")
	_, name, ok := strings.Cut(repo, "/")
	if !ok || name == "" || strings.Contains(name, "/") {
		return ""
	}
	dir := filepath.Join(filepath.Dir(filepath.Dir(common)), name)
	if !exists(filepath.Join(dir, ".git")) {
		return ""
	}
	return dir
}

// errLeft stops the sweep when a builder leaves uncommitted changes, so dk
// finds them in its worktree before a later builder, with
// bypassPermissions, stashes, discards or commits them (sdlc-8okz.4).
var errLeft = errors.New("the builder left uncommitted changes")

// stop prints the sweep's last line, its closing reason after head, and
// keeps that line as how the sweep ended.
// overTotal says why no builder capped at dollars may start: less than that
// is left under --total-dollars, of what this sweep spent or, given
// --total-spent, what every sweep sharing its file did. It is "" when one
// may, or there is no cap.
func (s Sweep) overTotal(dollars float64) string {
	spent, running := s.status.spending()
	if s.reserved {
		running-- // the builder asking is one of them
	}
	if s.Spent != "" {
		spent = max(spent, readSpent(s.Spent)) // a file it cannot read does not forget its own spend
	}
	// each running builder may yet spend its whole cap
	if left := s.Total - spent - float64(running)*s.Dollars; s.Total > 0 && left < dollars {
		return fmt.Sprintf("$%.2f left under --total-dollars, less than one builder's $%.2f cap", max(left, 0), dollars)
	}
	return ""
}

// stop ends the sweep with one line: head, why, and each PR it shipped that
// is still open, with why it is, unless why names that PR already (sdlc-cnj4).
func (s Sweep) stop(ctx context.Context, out io.Writer, head, why string) error {
	sep := "; "
	if strings.HasPrefix(why, timeIsUp) && !strings.Contains(why, ": ") || why == "no bead left to build" {
		sep = ": "
	}
	for _, left := range s.leftOpen(ctx, head+why) {
		why += sep + left
		sep = "; "
	}
	s.status.end(head + why)
	return write(out, head+why+"\n")
}

// timeIsUp starts how a sweep ends when its time limit passed.
const timeIsUp = "time's up"

// notKnown starts what a builder's line says when GitHub did not say what it shipped.
const notKnown = "not known if a PR opened"

// leftOpen names each PR the sweep shipped that is still open and that said
// does not name, with why it is open.
func (s Sweep) leftOpen(ctx context.Context, said string) []string {
	var left []string
	open, elsewhere := s.status.shippedOpen()
	for _, d := range open {
		n := strconv.Itoa(d.PR)
		head := strings.TrimSpace("#"+n+" "+d.Title) + ": "
		if strings.Contains(said, head) || strings.Contains(said, "#"+n+": not read: ") || d.Title == "" && strings.Contains(said, "#"+n+" ") { // as awaitPRs names them
			continue
		}
		// someone may have merged or closed it since its last step; one
		// GitHub does not give is named with what that step said
		var now pr
		if raw, err := command(ctx, "gh", "pr", "view", n, "--json", "state"); err == nil && decode(raw, &now) == nil && now.State != prOpen && now.State != "" {
			continue
		}
		left = append(left, head+d.Why)
	}
	if len(elsewhere) == 0 {
		return left
	}
	prs, err := elsewherePRs(ctx, mergedWait) // the open ones
	here, note := openPRs(ctx)                // where one not read as its builder ended may be
	if err == nil && note != "" {
		err = errors.New(note)
	}
	for _, d := range elsewhere {
		p := cmp.Or(prFor(prs, d.ID), prFor(here, d.ID))
		switch {
		case p != nil && !strings.Contains(said, p.ref()+" "+p.Title+": "):
			why := "open, and not seen to since it shipped"
			s.status.set(func() { why = cmp.Or(s.status.away[p.ref()], why) })
			left = append(left, p.ref()+" "+p.Title+": "+why)
		case p == nil && err != nil && !strings.Contains(said, d.ID+" "): // the stop may name the bead
			left = append(left, d.ID+" "+d.Title+": "+d.Why+"; not known if it is still open: "+err.Error())
		}
	}
	return left
}

// maxFixStops is how many stopped fixes a PR's branch holds before the sweep
// runs no builder on it and leaves it for dk.
const maxFixStops = 2

// tryAgain ends what fix says of a stopped builder when another may still
// take the PR up, in this sweep or a later one (sdlc-0wdm).
const tryAgain = "; a builder will try once more"

// fix runs the builder on p's branch, in its worktree, to take fixPrompt's
// task, but for a conflict in generated files alone, which regenerate takes,
// and waits for CI on what was pushed; it prints doing once the builder has
// its slot, unless s.oneFix leaves that CI to the build's later
// passes. It returns why it could not; errLeft's text when the builder left
// changes, errNoSlot's when no slot freed by the sweep's end, and errOldHead's
// when GitHub does not show what regenerate pushed.
func (s Sweep) fix(ctx context.Context, out io.Writer, p pr, doing string) string {
	n := strconv.Itoa(p.Number)
	// the lock is the one build takes for this branch's worktree, so two
	// sweeps never run builders on one PR at once
	held, err := lock("worktree-"+p.Branch, syscall.LOCK_EX|syscall.LOCK_NB)
	if err != nil {
		return "another sweep is working on its branch"
	}
	defer func() { _ = held.Close() }()
	// a fix's builder is one of the machine's, and waits for one as build's
	// do, unless its pass has other PRs to step first
	slot, err := s.awaitSlot(ctx)
	if errors.Is(err, errNoSlot) {
		return errNoSlot.Error()
	} else if err != nil {
		return "not started: " + err.Error()
	}
	defer func() { _ = slot.Close() }()
	if err := write(out, doing); err != nil {
		return err.Error()
	}
	// a worktree a sweep made, as a builder that shipped the branch left it,
	// is used again; one another session made is left to it while that
	// session may be in it (inUse). A PR opened by a session gone quiet sat
	// open until someone answered its findings by hand (sdlc-ldcv).
	dir, err := checkedOut(ctx, p.Branch)
	switch {
	case err != nil:
		return err.Error()
	case dir != "" && !swept(dir):
		if why := inUse(ctx, dir); why != "" {
			return "its branch is checked out in " + dir + ", " + why
		}
	case dir == "":
		if dir, err = worktree(ctx, p.Branch, p.Branch); err != nil {
			return err.Error()
		}
	}
	// an earlier builder's changes stay for dk
	if leftChanges(ctx, dir) {
		return "its worktree has uncommitted changes"
	}
	if _, err := command(ctx, "git", "-C", dir, "switch", "-q", p.Branch); err != nil {
		// git writes the branch's tree before the HEAD move a hook (loto's)
		// may refuse; the worktree was clean, so the reset only puts back
		// its HEAD's tree, and a later sweep can use it again
		_, _ = command(ctx, "git", "-C", dir, "read-tree", "--reset", "-u", "HEAD")
		return err.Error()
	}
	// GitHub may hold commits the local branch lacks, as update-branch's
	// merge; without them the builder's push is refused. A branch with
	// commits of its own stays as it is, and ship's push says so.
	if _, err := command(ctx, "git", "-C", dir, "fetch", "-q", "origin", p.Branch); err == nil {
		_, _ = command(ctx, "git", "-C", dir, "merge", "-q", "--ff-only", "FETCH_HEAD")
	}
	stops, onTop := fixStops(ctx, dir)
	if stops >= maxFixStops {
		return "stopped twice; fix it in a session"
	}
	if p.Mergeable == conflicting {
		done, err := s.regenerate(ctx, out, p, dir)
		if done { // the worktree is the sweep's to take again, as after a builder
			markBuilder(context.WithoutCancel(ctx), dir, "pr-"+n, true)
		}
		if err != nil {
			return err.Error()
		}
		if done {
			if !s.oneFix {
				s.watchCI(ctx, n)
			}
			return ""
		}
	}
	_, prompt := fixPrompt(p, limitsPrompt(s.Minutes, s.Dollars), statedTests(dir)...)
	if onTop {
		prompt = "An earlier builder was stopped before it finished. Its work is on this branch, up to the wip commit on top: read it and go on from it.\n" + prompt
	}
	markBuilder(ctx, dir, "pr-"+n, true)
	fail, _ := s.runBuilder(ctx, out, dir, "pr-"+n, prompt)
	// a builder stopped mid-rebase leaves the rebase to abort; nothing it did
	// there was pushed, so the abort loses nothing (none running is git's
	// error). Both run when the sweep is stopped too, so its ctx is not theirs.
	back := context.WithoutCancel(ctx)
	_, _ = command(back, "git", "-C", dir, "rebase", "--abort")
	why := stopOf(fail)
	if why != "" {
		msg := "wip: PR #" + n + " " + why
		if said := lastSaid(sweepLog("pr-" + n)); said != "" {
			msg += "\n\nIt last said: " + said
		}
		// at the usage limit, with nothing left to commit, only a fix not
		// yet pushed is marked: its next builder is told to push it
		ahead, _ := command(back, "git", "-C", dir, "log", "--format=%h", "refs/remotes/origin/"+p.Branch+"..HEAD")
		_ = commitStopped(back, dir, p.Branch, msg, why != usageLimit || ahead != "") // what it could not commit, leftChanges finds
	}
	if leftChanges(back, dir) {
		return errLeft.Error()
	}
	if stops, onTop := fixStops(back, dir); why != "" && onTop {
		fail += "; a wip commit on " + p.Branch + " marks where it stopped"
		if why != usageLimit && stops < maxFixStops {
			fail += tryAgain
		}
	}
	if marked(back, dir, "pr-"+n) { // a person's sdlc start there took it away
		markBuilder(back, dir, "pr-"+n, true)
	}
	if !s.oneFix {
		s.watchCI(ctx, n) // the next round reads what CI said
	}
	return fail
}

// built runs the builder on b in dir and says what came of it, the number of
// the PR it shipped, and whether it did.
func (s Sweep) built(ctx context.Context, out io.Writer, dir string, b bead) (string, int, bool) {
	last, counted := stopNotes(ctx, b.ID)
	began := time.Now()
	fail, cost := s.runBuilder(ctx, out, dir, b.ID, buildPrompt(b, last, termsPrompt(projectTerms(ctx, s.vault)), limitsPrompt(s.Minutes, s.Dollars), statedTests(dir)...))
	markExit(ctx, dir, b.ID, began)
	// GitHub, not the builder's end, says what shipped: dk may merge b's PR
	// while its builder runs, and a wip commit on a merged branch is junk
	// that a session pushes again (sdlc-a4pe)
	p, unread := beadPR(ctx, b, began)
	if p != nil && p.State == prMerged {
		said := "merged as " + p.ref()
		if fail != "" {
			said += "; its builder " + fail
		}
		return cost.on(said), 0, true
	}
	seen, opened := "", 0
	switch {
	case p != nil:
		seen, opened = "; "+p.ref()+" is open on GitHub", p.Number
	case unread != "":
		seen = "; " + unread
	}
	if fail != "" && p == nil { // a stopped builder may have shipped it from another repo
		elsewhere, _ := elsewherePRs(ctx, mergedWait)
		if q := prFor(elsewhere, b.ID); q != nil {
			seen = "; " + shippedAs + q.place()
		}
	}
	why := stopOf(fail)
	if why == usageLimit {
		return cost.on(fail + keepUncounted(ctx, dir, b, usageLimit) + seen), -opened, false
	}
	if fail != "" {
		if why != "" {
			fail += "; " + keep(ctx, dir, b, why, counted)
		}
		if seen == "" { // no PR holds the work, so it may be finished
			said, n, ran, ok := s.shipRun(ctx, out, dir, b, cost)
			if ok {
				return said, n, true
			}
			if ran { // the ship run's words give both runs' sum
				fail = strings.Replace(fail, cost.String(), "", 1)
			}
			fail += said
			if strings.HasPrefix(said, shipUnread) {
				return fail, 0, false
			}
		}
		if why != "" { // b stays claimed until its ship run has ended
			fail += reopen(ctx, b, counted)
		}
		return fail + seen, -opened, false
	}
	prs, note := openPRs(ctx)
	if p := prFor(prs, b.ID); p != nil {
		return fmt.Sprintf("shipped as #%d", p.Number) + cost.String(), p.Number, true
	}
	// shipped from another repo, the PR is merged there once nothing is
	// left to build here (landElsewhere)
	elsewhere, err := elsewherePRs(ctx, mergedWait)
	if p := prFor(elsewhere, b.ID); p != nil {
		return shippedAs + p.place() + cost.String(), 0, true
	}
	if p != nil { // open on GitHub, though the list of open PRs missed it
		return shippedAs + p.ref() + cost.String(), p.Number, true
	}
	// a read that failed may have missed the PR: say so, not that none
	// opened, so no one takes a timeout for a builder that shipped nothing
	// (sdlc-vzfy)
	var unreads []string
	for _, u := range []string{unread, note} {
		if u != "" {
			unreads = append(unreads, u)
		}
	}
	if err != nil {
		unreads = append(unreads, err.Error())
	}
	if len(unreads) > 0 {
		return notKnown + ": " + strings.Join(unreads, "; ") + "; see " + sweepLog(b.ID) + lastWords(sweepLog(b.ID)) + cost.String(), 0, false
	}
	// a bead that waits only on an action outside the repo its builder
	// defers, so no later sweep launches a builder to find that again
	// (sdlc-epeg); bd, not the builder's words, says it did (R24)
	if now, err := readBead(ctx, b.ID); err == nil && now.Status == statusDeferred {
		return deferredSaid + now.DeferUntil[:min(len(now.DeferUntil), 10)] + lastWords(sweepLog(b.ID)) + cost.String(), 0, true
	}
	said, n, ran, ok := s.shipRun(ctx, out, dir, b, cost)
	if ok {
		return said, n, true
	}
	took := cost.String()
	if ran {
		took = "" // said gives both runs' sum
	}
	return "no PR opened, see " + sweepLog(b.ID) + lastWords(sweepLog(b.ID)) + took + said, 0, false
}

// shipDollars and shipMinutes are the most a ship run may spend and take:
// it builds nothing, and the longest sdlc ship took 17 minutes (Silence).
const (
	shipDollars = 2
	shipMinutes = 30
)

// shipFailed starts the note a ship run that opened no PR leaves on its
// bead, which keeps a later sweep from giving the bead another.
const shipFailed = "its ship run failed"

// shipUnread starts what shipRun says when GitHub did not say whether the
// run opened a PR; b then stays claimed unless runOne reads that none did.
const shipUnread = "; not known if its ship run opened a PR: "

// shipRun gives b's branch in dir, where its builder spent cost and opened
// no PR, one run told only to check and ship it, when the branch holds
// committed work and most of the builder's cap, which its reviews do not
// count toward, is spent: a second builder would cost more to find the work
// done (sdlc-ug22). It returns the PR as built does, else what the sweep's
// line adds, "" when none was due, and whether it ran: said then gives both
// runs' time and cost as one. A run that fails leaves its work on the branch
// and a note on b.
func (s Sweep) shipRun(ctx context.Context, out io.Writer, dir string, b bead, cost runCost) (said string, n int, ran, ok bool) {
	files, _ := command(ctx, "git", "-C", dir, "diff", "--name-only", "refs/remotes/origin/main...HEAD")
	if cost.build <= s.Dollars/2 || files == "" || leftChanges(ctx, dir) {
		return "", 0, false, false
	}
	// what cannot be read starts no run: b may be deferred, had its run, or
	// be shipped from another repo
	var cs []comment
	var elsewhere []pr
	now, err := readBead(ctx, b.ID)
	if err == nil {
		err = bdJSON(ctx, &cs, "comments", b.ID)
	}
	if err == nil {
		elsewhere, err = elsewherePRs(ctx, mergedWait)
	}
	switch {
	case err != nil:
		return "; no ship run: " + err.Error(), 0, false, false
	case now.Status == statusDeferred || now.Status == statusClosed || prFor(elsewhere, b.ID) != nil,
		slices.ContainsFunc(cs, func(c comment) bool { return strings.HasPrefix(c.Text, shipFailed) }):
		return "", 0, false, false
	}
	t := s
	t.Dollars, t.Minutes = min(s.Dollars, shipDollars), min(s.Minutes, shipMinutes)
	if over := s.overTotal(t.Dollars); over != "" {
		return "; no ship run: " + over, 0, false, false
	}
	if !s.startRun(func() {
		// indented, as what a builder says, so the watch does not relay it
		err = write(out, "  "+b.ID+": checking and shipping its branch, limit "+limitText(time.Duration(t.Minutes*float64(time.Minute)))+"\n")
	}) {
		return "; no ship run: another builder left uncommitted changes", 0, false, false
	}
	if err != nil {
		return "; no ship run: " + err.Error(), 0, false, false
	}
	began, name := time.Now(), "ship-"+b.ID
	fail, all, r := t.headlessRun(ctx, out, dir, name, shipPrompt(b, limitsPrompt(t.Minutes, t.Dollars), statedTests(dir)...), cost)
	if strings.HasPrefix(fail, notBuilt) { // nothing ran
		return "; no ship run: " + fail, 0, false, false
	}
	r.Bead = b.ID // its cost is the bead's
	record(r)
	markExit(ctx, dir, b.ID, began)
	p, unread := beadPR(ctx, b, began)
	switch {
	case p != nil && p.State == prMerged:
		return "merged as " + p.ref() + all.String(), 0, true, true
	case p != nil && fail == "":
		return shippedAs + p.ref() + all.String(), p.Number, true, true
	case p != nil: // it did its work, then failed; what it left unpushed holds the merge
		did, _ := kept(ctx, dir, startName(ctx, b), b, shipFailed)
		return all.on(shippedAs + p.ref() + "; its ship run " + fail + "; " + did), p.Number, true, true
	case stopOf(fail) == usageLimit: // the account's limit, so a later sweep may give b its run
		return all.on("; " + fail + keepUncounted(ctx, dir, b, usageLimit)), 0, true, false
	case ctx.Err() != nil: // the sweep was stopped, not the run
		return "; its ship run ended with the sweep" + keepUncounted(ctx, dir, b, sweepEnded) + all.String(), 0, true, false
	}
	did, _ := kept(ctx, dir, startName(ctx, b), b, shipFailed)
	why := fail
	if why == "" && unread != "" { // it may have opened one, so no note says it failed
		return shipUnread + unread + "; " + did + all.String(), 0, true, false
	}
	if why == "" {
		why = "it opened no PR, see " + sweepLog(name) + lastWords(sweepLog(name)) + all.String()
	}
	if unread != "" {
		why += "; " + unread
	}
	said = "; " + shipFailed + ": " + why
	if _, err := command(ctx, "bd", "comments", "add", b.ID, shipFailed+": "+did+". "+why); err != nil {
		said += "; not noted: " + err.Error()
	}
	return said, 0, true, false
}

// deferredSaid opens what built says of a bead its builder deferred, as it
// waits only on an action outside the repo, and is followed by the date.
const deferredSaid = "deferred until "

// lastWords is what the builder logged to log last said, for a line that
// says it stopped or opened no PR, so no one reads its raw log to learn
// why (sdlc-mr9u); empty when it said nothing.
func lastWords(log string) string {
	if said := lastSaid(log); said != "" {
		return "; it last said: " + said
	}
	return ""
}

// checked runs a checker on epic e in dir and says what it decided, read back
// from bd: closed, the gaps it filed, or the question it holds for dk; and
// the number of the SPEC.md PR it opened, if it did. In a repo with
// client-facing words, it first files their review (reviewWords), and
// then runs no checker.
func (s Sweep) checked(ctx context.Context, out io.Writer, dir string, e bead) (string, int, bool) {
	// dk reviews the words the epic shows a client's user as one list
	// before it closes, and the lines a gap bead adds in a later one; the
	// bead keeps it open until he does
	// a bd that cannot answer holds the check: one run without the review
	// could close the epic, and no later sweep would file it
	all, err := allBeads(ctx)
	if err != nil {
		return "words review not read: " + err.Error(), 0, false
	}
	if said, ok := reviewWords(ctx, dir, e, all); said != "" {
		return said, 0, ok
	}
	began := time.Now().Truncate(time.Second)
	fail, cost := s.runBuilder(ctx, out, dir, e.ID+"-check", checkPrompt(e))
	n, opened := 0, ""
	prs, _ := openPRs(ctx)
	if ep := prFor(prs, e.ID); ep != nil {
		n, opened = ep.Number, fmt.Sprintf("; its Spec opened as #%d", ep.Number)
	}
	if fail != "" {
		return fail + opened, -n, false
	}
	all, err = allBeads(ctx)
	if err != nil {
		return "checked, but not read back: " + err.Error() + opened, n, false
	}
	var cs []comment
	_ = bdJSON(ctx, &cs, "comments", e.ID) // none read is no epic kept open
	said, ok := checkSaid(e.ID, all, keptOpen(cs, began))
	return said + opened + cost.String(), n, ok
}

// keptPrefix opens the comment a checker leaves on an epic whose work has
// not yet run once since it merged: kept open until <YYYY-MM-DD>: <why>.
const keptPrefix = "kept open until "

// keptOpen is the newest comment in cs, written at or after since, that
// keeps its epic open until a date, else "".
func keptOpen(cs []comment, since time.Time) string {
	kept := ""
	for _, c := range cs {
		at, err := time.Parse(time.RFC3339, c.CreatedAt)
		if err == nil && !at.Before(since) && strings.HasPrefix(c.Text, keptPrefix) {
			kept = c.Text
		}
	}
	return kept
}

// keptUntil is the date a kept-open comment names and what follows it;
// ok is false for a comment whose date does not parse.
func keptUntil(text string) (day, why string, ok bool) {
	day, why, found := strings.Cut(strings.TrimPrefix(text, keptPrefix), ": ")
	if _, err := time.Parse(time.DateOnly, day); !strings.HasPrefix(text, keptPrefix) || !found || err != nil {
		return "", "", false
	}
	return day, strings.TrimSpace(why), true
}

// checkSaid is what a check of epic id decided, from bd's beads after it
// and the kept-open comment it wrote, if any: closed, the open beads under
// it as gaps filed or questions for dk, still open until its work has run,
// or that it did none of these.
func checkSaid(id string, all []bead, kept string) (string, bool) {
	var gaps, held []string
	closed := false
	for k := range all {
		b := &all[k]
		switch {
		case b.ID == id:
			closed = b.Status == statusClosed
		case b.Parent != id || b.Status == statusClosed:
		case needsDK(*b):
			held = append(held, b.ID+" "+b.Title)
		default:
			gaps = append(gaps, b.ID)
		}
	}
	var said []string
	if closed {
		said = append(said, "closed")
	}
	if len(gaps) > 0 {
		said = append(said, "gaps filed: "+strings.Join(gaps, ", "))
	}
	if len(held) > 0 {
		said = append(said, "held for dk: "+strings.Join(held, "; "))
	}
	if _, why, ok := keptUntil(kept); ok && !closed {
		said = append(said, "still open: "+why)
	}
	if len(said) == 0 {
		return "checked, but neither closed nor filed a bead, see " + sweepLog(id+"-check"), false
	}
	return strings.Join(said, "; "), true
}

// fixRounds is how often a sweep has the builder answer a PR's findings
// before it leaves the PR for dk.
const fixRounds = 2

// sweepPR takes PR n's step and says what it did. A bot's limit notice on
// it benches the bot first, for this PR and the rest. A PR refused for its
// review is given to the builder to answer, then read again, fixRounds
// times at most in the sweep, counted in rounds. A PR behind main is
// brought up to it once, and read again when its CI has run, so a green
// one merges in this sweep (sdlc-pko).
func (s Sweep) sweepPR(ctx context.Context, out io.Writer, n string, bench map[string]bool, rounds map[int]int) (string, item) {
	p, threads, err := readPR(ctx, n)
	if err != nil {
		return "#" + n + ": not read: " + err.Error(), item{Kind: "pr", ID: n, Outcome: "failed", Why: "not read: " + err.Error()}
	}
	s.status.doing("pr", n, p.Title)
	head := fmt.Sprintf("#%d %s: ", p.Number, p.Title)
	var headSb1279 strings.Builder
	for _, n := range benchNotices(p, time.Now()) {
		bench[n.name] = true
		headSb1279.WriteString(n.name + " benched until " + n.until + "; ")
	}
	head += headSb1279.String()
	// posted is the line of the Claude review this step posted, which
	// starts the PR's line from then on
	posted := ""
	// said is the PR's line and its entry in the status
	said := func(outcome, why string) (string, item) {
		if posted != "" {
			why = posted + "; " + why
		}
		if outcome == outcomeLeft && p.Mergeable == conflicting {
			why += conflictFiles(ctx, p.Branch)
		}
		if outcome == outcomeLeft {
			rescued(closes(p.Body)...) // a PR left for dk is a rescue of its bead
		}
		return head + why, item{Kind: "pr", ID: n, Title: p.Title, Outcome: outcome, Why: why, PR: p.Number}
	}
	// comeBack leaves the PR to its CI, which runs while the beads build:
	// the build's passes over what the sweep shipped come back to it
	comeBack := func(what string) (string, item) {
		s.shipped[p.Number], s.fixed[p.Number] = true, true
		return said("waiting", "waiting: "+what+"the sweep builds and comes back to it once its CI has run")
	}
	do, b, why := sweepStep(p, threads, bench)
	w, _, _ := waitsOn(p, threads, bench)
	if mayUnstick(w) { // a stalled run is rerun once, as sdlc merge does
		switch line, blocked, err := unstick(ctx, p); {
		case err != nil:
			return said("failed", err.Error())
		case blocked:
			return said(outcomeLeft, "left for dk: "+line)
		case line != "":
			return said("waiting", line)
		}
	}
	// once a timed sweep's time is up, no later pass would see to a PR
	// whose CI runs: it waits for that CI here, once for each head and up
	// to what is left of time's up's one --replay (ciLimit), so the PR
	// merges in this sweep (sdlc-btnl) and the PRs' waits together keep to
	// one --replay (sdlc-xckw). A PR it shipped is waited for though no
	// check has posted yet; another with no check goes the stuck-CI way below.
	if limit := s.ciLimit(); limit > 0 && (w == onRunning || w == onUnknown) && (p.hasCI() || s.shipped[p.Number]) && s.late() && s.lateWaits != nil && !s.lateWaits[p.Head+"#"+n] {
		s.lateWaits[p.Head+"#"+n] = true
		if err := write(out, head+"waiting for its CI, limit "+limitText(limit)+"\n"); err != nil {
			return said("failed", err.Error())
		}
		wctx, cancel := context.WithTimeout(ctx, limit)
		watchChecks(wctx, n)
		cancel()
		if p, threads, err = readPR(ctx, n); err != nil {
			return said("failed", "not read: "+err.Error())
		}
		do, b, why = sweepStep(p, threads, bench)
	}
	restarted := false
	stuck := func() {
		switch {
		case do != sweepWait || restarted || !stuckCI(ctx, p):
		case slices.Contains(restartedHeads(), p.Head):
			do = ciLeft
		default:
			do = "restart"
		}
	}
	stuck()
	// a posted Claude review ends the ask: the PR's step is taken once more
step:
	// conflicted: update-branch found the conflict, so the rebase runs now;
	// put off, the later pass would bring it up to main again
	for updated, conflicted := false, false; do == "fix" || do == "update" || do == "restart"; {
		s.waited = true // each step here waits for CI: a -t 0 sweep does not wait for it again
		refused := ""
		if w, _, _ := waitsOn(p, threads, bench); w == onFailing {
			refused = actionsSpent(ctx, s.status.Budget)
			if refused == "" && do == "fix" && !s.noFix { // a builder would run
				refused = jobsRefused(ctx, p)
			}
		}
		switch {
		case do == "restart":
			restarted = true
			heads := append(restartedHeads(), p.Head)
			if err := writeLines(restartedFile(), lines(heads[max(0, len(heads)-restartsKept):])); err != nil {
				return said("failed", "no CI started on its head, and its restart is not recorded: "+err.Error())
			}
			if err := restartCI(ctx, n); err != nil {
				return said("failed", "no CI started on its head: "+err.Error())
			}
			if err := write(out, head+ciStuck+"\n"); err != nil {
				return said("failed", err.Error())
			}
			s.watchCI(ctx, n)
		case do == "update" && updated: // main moved again while its CI ran
			return said("waiting", "brought up to main; its CI runs again")
		case do == "update":
			// the opening pass of a timed sweep builds while its CI runs
			later := s.oneFix && rounds[p.Number] < fixRounds
			doing := "bringing it up to main and waiting for its CI"
			if later {
				doing = "bringing it up to main"
			}
			if err := write(out, head+doing+"\n"); err != nil {
				return said("failed", err.Error())
			}
			if _, err := command(ctx, "gh", "pr", "update-branch", n); isConflict(err) {
				// GitHub had not yet marked it CONFLICTING: the builder
				// brings it up to main, as for one it had (sdlc-viza)
				p.Mergeable, conflicted = conflicting, true
				do, b, why = sweepStep(p, threads, bench)
				continue
			} else if err != nil {
				return said("failed", "not brought up to main: "+err.Error())
			}
			// GitHub moves the head after update-branch returns: the old
			// head's green checks say nothing of the new one (sdlc-967p)
			if moved, err := waitForNewHead(ctx, n, p.Head); err != nil {
				return said("failed", "brought up to main, but its head is not read: "+err.Error())
			} else if !moved {
				return said("waiting", fmt.Sprintf("brought up to main, but its head on GitHub is still %s after %s", p.Head, checksWait))
			}
			if later {
				return comeBack("")
			}
			// the read below says what CI said
			if none := s.watchCI(ctx, n); none && p.hasCI() {
				if err := restartCI(ctx, n); err != nil {
					return said("failed", "brought up to main, but no CI started on its new head: "+err.Error())
				}
				if err := write(out, head+ciRestarted+"\n"); err != nil {
					return said("failed", err.Error())
				}
				s.watchCI(ctx, n)
			}
			updated = true
		case s.noFix && rounds[p.Number] >= fixRounds: // still dk's, as an earlier pass left it
			return said(outcomeLeft, fmt.Sprintf("left for dk after %d rounds of fixes: %s", fixRounds, why))
		case s.noFix:
			return said("waiting", "waiting: "+why+"; the sweep's time is up, so no builder fixes it")
		case refused != "": // no fix turns a check green that GitHub will not start
			return said("waiting", "waiting: "+why+", and no builder fixes it: "+refused)
		case s.fixLater && !conflicted:
			return said(putOff, why)
		case rounds[p.Number] >= fixRounds:
			left := fmt.Sprintf("left for dk after %d rounds of fixes: %s", fixRounds, why)
			b, ok := s.prBead(ctx, p)
			if !ok {
				return said(outcomeLeft, left)
			}
			line, settled, err := s.triageRun(ctx, out, b, fmt.Sprintf("its PR #%d is refused after %d rounds of fixes: %s", p.Number, fixRounds, why), true)
			if limit := s.status.limited(); err != nil && limit != "" { // not dk's call: the next sweep triages it
				return said("waiting", "waiting: "+limit)
			}
			if err != nil {
				line = "not triaged: " + err.Error()
			}
			if err := write(out, head+"triaged: "+line+"\n"); err != nil || !settled {
				return said(outcomeLeft, left)
			}
			s.status.set(func() { rounds[p.Number]-- }) // one more round
		default:
			doing, _ := fixPrompt(p, "")
			// the build comes back only to a PR with a round left, so a
			// PR's last round waits for its CI here
			f := s
			f.oneFix = s.oneFix && rounds[p.Number]+1 < fixRounds
			if fail := f.fix(ctx, out, p, head+doing+"\n"); fail == errLeft.Error() {
				return said(outcomeLeft, "stopped: "+fail)
			} else if fail == errNoSlot.Error() { // not dk's call (sdlc-vcgj)
				return said("waiting", "waiting: "+fail+", until the sweep's time was up; its next pass answers it")
			} else if fail == errOldHead.Error() { // its new head's CI is a later pass's
				return said("waiting", "waiting: "+fail)
			} else if stopOf(fail) == usageLimit || strings.HasSuffix(fail, tryAgain) { // nor is this
				return said("waiting", "waiting: "+fail)
			} else if fail != "" {
				return said(outcomeLeft, "left for dk: "+fail)
			}
			s.status.set(func() { rounds[p.Number]++ })
			if f.oneFix {
				return comeBack("its fix is pushed; ")
			}
		}
		if p, threads, err = readPR(ctx, n); err != nil {
			return said("failed", "not read: "+err.Error())
		}
		do, b, why = sweepStep(p, threads, bench)
		stuck()
	}
	switch do {
	case sweepMerge:
		if held := heldLocally(ctx, p); held != "" {
			return said(outcomeLeft, "left for dk: "+held)
		}
		replayed, ran, why := s.replayGate(ctx, out, head, p)
		if why != "" {
			return said(outcomeLeft, strings.Join(append(replayed, "left for dk: "+why), "; "))
		}
		if ran {
			// a replay can run an hour: main, a finding or a bot may have
			// moved since p was read, so the merge reads the PR again
			at := p.Head
			if p, threads, err = readPR(ctx, n); err != nil {
				return said("failed", strings.Join(append(replayed, "not read again: "+err.Error()), "; "))
			}
			if do, _, why = sweepStep(p, threads, bench); p.Head != at {
				return said("waiting", strings.Join(append(replayed, "waiting: pushed to during its replay"), "; "))
			} else if do != sweepMerge {
				return said("waiting", strings.Join(append(replayed, "waiting: "+why), "; "))
			}
		}
		msg, err := land(ctx, p)
		if msg == "" { // land says nothing only when the PR did not merge
			return said("failed", "not merged: "+err.Error())
		}
		return said(outcomeMerged, strings.Join(append(replayed, "merged"+afterMerge(p, msg, err)), "; "))
	case "ask":
		if b.name == claude.name {
			if posted != "" { // the next read sees it
				return said("waiting", "waiting: GitHub does not list its Claude review yet")
			}
			line, cost := claudeReviewAt(ctx, p)
			s.status.spend(cost)
			line = strings.ReplaceAll(strings.TrimSpace(line), "\n", "; ")
			if !strings.Contains(line, "posted on #") {
				return said("waiting", line)
			}
			// posted, it no longer holds the PR: its step is taken again,
			// so a -t 0 sweep merges it, or answers its findings, now
			posted = line
			if p, threads, err = readPR(ctx, n); err != nil {
				return said("failed", "not read again: "+err.Error())
			}
			do, b, why = sweepStep(p, threads, bench)
			stuck()
			goto step
		}
		if _, err := command(ctx, "gh", b.askArgs(n)...); err != nil {
			return said("failed", "not asked: "+err.Error())
		}
		return said("waiting", "asked "+b.name+": "+p.weight())
	case sweepWait:
		// GitHub may not yet say whether it conflicts while CI runs (onUnknown)
		switch w, _, _ := waitsOn(p, threads, bench); {
		case w != onRunning && w != onUnknown || s.T != 0:
		case s.waited:
			return said("skipped", "skipped: CI is still running, and a sweep of -t 0 waits no longer: gh pr checks "+n)
		case s.ciLater:
			return said(ciPutOff, why)
		}
		return said("waiting", "waiting: "+why)
	case ciLeft:
		return said(outcomeLeft, "left for dk: no CI started on its head, though sdlc closed and reopened it: gh pr checks "+n)
	case "skip":
		return said("skipped", "skipped: "+why)
	}
	return said(outcomeLeft, "left for dk: "+why)
}

// isConflict says whether err is gh pr update-branch's refusal of a PR
// that conflicts with main.
func isConflict(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "conflict")
}

// conflictFiles is "; files in conflict: a, b" for the files in which
// branch, on origin, conflicts with origin's main, so a PR left for dk
// names them; "" when git cannot say.
func conflictFiles(ctx context.Context, branch string) string {
	if _, err := command(ctx, "git", "fetch", "-q", "origin", "main", branch); err != nil {
		return ""
	}
	// merge-tree exits 1 on a conflict, so its output is read either way
	out, _ := exec.CommandContext(ctx, "git", "merge-tree", "--write-tree", "--name-only", "--no-messages", "origin/main", "origin/"+branch).Output() // #nosec G204 -- git, with argv never given to a shell
	files := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(files) < 2 { // the first is the merged tree
		return ""
	}
	return "; files in conflict: " + strings.Join(files[1:], ", ")
}

// triaged labels a bead a triage run has had: when it stops again it is
// dk's, with no second triage (R48).
const triaged = "triaged"

// toTriage is, in a sweep of one id, its first open bead stopped twice and
// not yet triaged, but for those unclosed though their PR merged.
func (s Sweep) toTriage(ctx context.Context, unclosed map[string]bool) (bead, bool) {
	all, in := s.scoped(ctx)
	for k := range all {
		b := &all[k]
		if in[b.ID] && !unclosed[b.ID] && b.Status != statusClosed && slices.Contains(b.Labels, stoppedTwice) && !slices.Contains(b.Labels, triaged) {
			return *b, true
		}
	}
	return bead{}, false
}

// prBead is, in a sweep of one id, the bead PR p closes when it is the
// id's and not yet triaged.
func (s Sweep) prBead(ctx context.Context, p pr) (bead, bool) {
	all, in := s.scoped(ctx)
	byID := indexBeads(all)
	for _, id := range closes(p.Body) {
		if b, ok := byID[id]; ok && in[id] && !slices.Contains(b.Labels, triaged) {
			return b, true
		}
	}
	return bead{}, false
}

// scoped is every bead and those a sweep of one id works on (inScope); none
// for a sweep with no id, or when bd cannot be read, which sweepBead says.
func (s Sweep) scoped(ctx context.Context) ([]bead, map[string]bool) {
	if s.ID == "" {
		return nil, nil
	}
	all, in, err := scope(ctx, s.ID)
	if err != nil {
		return nil, nil
	}
	return all, in
}

// triageRun labels b triaged and has one headless run triage it, why being
// what stopped it, then reads what came of it from bd, never from the run's
// words (R24): escalated when a needs-dk bead under b is open; else, for a
// PR, settled; for a bead, settled when it split b or took stoppedTwice off,
// and not settled, so dk's, when it did neither or the run failed. It
// records the run's cost and outcome, and says what came of it; err is bd
// refusing the label, or too little left under --total-dollars, when no run
// starts, or the usage limit, which leaves b to the next sweep's triage.
func (s Sweep) triageRun(ctx context.Context, out io.Writer, b bead, why string, forPR bool) (said string, settled bool, err error) {
	t := s
	t.triage, t.Minutes, t.Dollars = true, min(s.Minutes, 10), 1
	if limit := t.status.limited(); limit != "" {
		return "", false, errors.New(limit)
	}
	if over := s.overTotal(t.Dollars); over != "" {
		return "", false, errors.New(over)
	}
	if _, err := command(ctx, "bd", pluginUpdate, b.ID, "--add-label", triaged); err != nil {
		return "", false, err
	}
	before, _ := allBeads(ctx)
	fail, _, r := t.headlessRun(ctx, out, "", "triage-"+b.ID, triagePrompt(b, s.ID, why, forPR), runCost{})
	if stopOf(fail) == usageLimit { // not triaged, so the next sweep does it
		record(r)
		_, err := command(context.WithoutCancel(ctx), "bd", pluginUpdate, b.ID, "--remove-label", triaged)
		return "", false, errors.Join(errors.New(fail), err)
	}
	after, err := allBeads(ctx)
	said, settled = triageSaid(b.ID, before, after, forPR)
	switch {
	case err != nil:
		said, settled = "not read back: "+err.Error(), false
	case fail != "" && forPR && settled: // a PR's settled is the run's word alone
		said, settled = fail+"; not settled; waits on dk", false
	case fail != "" && !settled:
		said = fail + "; " + said
	}
	r.Outcome = "escalated"
	if settled {
		r.Outcome = "settled"
	}
	record(r)
	return said + fmt.Sprintf(" ($%.2f)", r.Cost), settled, nil
}

// triageSaid is what a triage of bead id did, from bd's beads before and
// after it.
func triageSaid(id string, before, after []bead, forPR bool) (string, bool) {
	had := indexBeads(before)
	var asked, split []string
	after = slices.Clone(after)
	slices.SortFunc(after, func(a, b bead) int { // as made; ids made in one second by their number
		return cmp.Or(strings.Compare(a.CreatedAt, b.CreatedAt), cmp.Compare(len(a.ID), len(b.ID)), strings.Compare(a.ID, b.ID))
	})
	for k := range after {
		c := &after[k]
		switch {
		case c.Parent != id || c.Status == statusClosed:
		case needsDK(*c):
			asked = append(asked, c.ID)
		case had[c.ID].ID == "":
			split = append(split, c.ID)
		}
	}
	switch b := indexBeads(after)[id]; {
	case len(asked) > 0:
		return "escalated to dk as " + strings.Join(asked, " and "), false
	case forPR:
		return "settled, one more round of fixes", true
	case len(split) > 0:
		return "settled, split into " + strings.Join(split, " and "), true
	case !slices.Contains(b.Labels, stoppedTwice):
		return "settled, queued again", true
	}
	return "not settled, no label changed; waits on dk", false
}

// triagePrompt is what a triage run is told: the triage skill's first two
// steps as written, and in place of its last two, act on beads alone.
func triagePrompt(b bead, epic, why string, forPR bool) string {
	settled := "sharpen the bead (bd update " + b.ID + "), split it (bd create \"…\" --parent " + b.ID + " for each part, then bd close " + b.ID + " --force --reason \"split into …\", as bd keeps a bead with open beads under it open) or leave it as it is; then queue it again: bd label remove " + b.ID + " " + stoppedTwice + "."
	if forPR {
		settled = "say on the bead what the next round of fixes should do with the findings (bd comments add " + b.ID + " \"…\"); the sweep gives the PR one more round."
	}
	return "Triage bead " + b.ID + " (" + b.Title + ") of epic " + epic + ": " + why + "\n" +
		"No one is watching, so ask no questions. You may change beads only: edit no file, push nothing, answer no PR thread and run no sdlc merge.\n" +
		"Follow skills/triage/SKILL.md, below, steps 1 and 2 as written. In place of its steps 3 and 4:\n" +
		"- Settled: " + settled + " Add a comment naming the source that settled it, quoting its words, or your reason when none did: bd comments add " + b.ID + " \"…\".\n" +
		"- Not settled: file dk's question under the bead, with what each source says, the options and your recommendation: bd create \"<question>\" --parent " + b.ID + " --labels needs-dk --description \"…; I recommend …\".\n" +
		objectStep(b.ID) +
		"The sweep reads only the bead's labels and the beads under it, not what you say.\n\n" + sdlc.TriageSkill
}

// heldLocally says why p must not merge yet: its local branch holds commits
// GitHub's lacks, which a merge would lose, as keep and fix leave them when a
// limit stops a builder that has shipped. A branch it cannot compare counts.
// It says "" for no local branch, or one at p's head, with no fetch. The fetch
// names its ref, as another sweep's may overwrite the shared FETCH_HEAD.
func heldLocally(ctx context.Context, p pr) string {
	local := "refs/heads/" + p.Branch
	remote := "refs/remotes/origin/" + p.Branch
	unsure := "its local branch " + p.Branch + " not compared with its head: "
	at, err := command(ctx, "git", "for-each-ref", "--format=%(objectname)", local)
	if err != nil {
		return unsure + err.Error()
	}
	if at == "" || at == p.Head {
		return ""
	}
	if _, err := command(ctx, "git", "fetch", "-q", "origin", "+"+local+":"+remote); err != nil {
		return unsure + err.Error()
	}
	raw, err := command(ctx, "git", "rev-list", "--count", remote+".."+local)
	if err != nil {
		return unsure + err.Error()
	}
	switch raw {
	case "0":
		return ""
	case "1":
		return "its local branch " + p.Branch + " holds 1 commit its head lacks: push or drop it"
	}
	return "its local branch " + p.Branch + " holds " + raw + " commits its head lacks: push or drop them"
}

// sweepStep is what a sweep does with what p waits on (waitsOn), as
// waitRules says: merge it, ask bot b, wait, bring it up to main, fix it,
// skip a draft, or leave it for dk. A builder rebases a conflict, fixes
// failing CI and answers a bot's findings. The why of a PR that waits for
// dk ends with the command that releases it.
func sweepStep(p pr, threads []thread, benched map[string]bool) (do string, b bot, why string) {
	w, b, why := waitsOn(p, threads, benched)
	if w == onDK {
		why += p.onceDKSays(threads)
	}
	return waitRules[w].sweep, b, why
}

// redPoll is how often a sweep reads main's CI again while it waits for a
// newer run on a red main to finish. SDLC_RED_POLL, a test's, shortens it.
var redPoll = func() time.Duration {
	if d, err := time.ParseDuration(os.Getenv("SDLC_RED_POLL")); err == nil {
		return d
	}
	return 30 * time.Second
}()

// checksWait is how long watchChecks waits for GitHub to show a check on a
// PR's new head. SDLC_CHECKS_WAIT, a test's, shortens it.
var checksWait = func() time.Duration {
	if d, err := time.ParseDuration(os.Getenv("SDLC_CHECKS_WAIT")); err == nil {
		return d
	}
	return 2 * time.Minute
}()

// newHeadPoll is how often waitForNewHead asks whether a PR's head has moved.
var newHeadPoll = time.Second

// waitForNewHead waits, checksWait at most, for PR n's head on GitHub to move
// off old, as it does a moment after gh pr update-branch returns, and says
// whether it moved. A PR read with no head has none to compare, so it does
// not wait. Its error is a failed read, or ctx ending.
func waitForNewHead(ctx context.Context, n, old string) (bool, error) {
	if old == "" {
		return true, nil
	}
	stop := time.Now().Add(checksWait)
	for {
		var now pr
		if err := ghJSON(ctx, &now, "pr", "view", n, "--json", "headRefOid"); err != nil {
			return false, err
		}
		if now.Head != old {
			return true, nil
		}
		if time.Now().After(stop) {
			return false, nil
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(newHeadPoll):
		}
	}
}

// ciRestarted is the line sdlc writes when it closes and reopens a PR to
// start the CI that its update did not.
const ciRestarted = "no CI started on its new head: closed and reopened it to start it"

// restartCI closes and reopens PR n, which starts the CI its update did
// not. GitHub at times fires no pull_request event for the merge commit gh
// pr update-branch makes, so the required checks never report and the merge
// is refused; reopening the PR fires one (sdlc-x8n7). A caller restarts only
// a PR whose old head had CI and whose new head showed none in all of
// watchChecks' wait. A reopen that fails is tried again, since a PR left
// closed drops out of every later sweep.
func restartCI(ctx context.Context, n string) error {
	if _, err := command(ctx, "gh", "pr", "close", n); err != nil {
		return err
	}
	var err error
	for range reopenTries {
		if _, err = command(ctx, "gh", "pr", "reopen", n); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("closed, but not reopened, so dk must reopen it: %w", ctx.Err())
		case <-time.After(reopenPause):
		}
	}
	return fmt.Errorf("closed, but not reopened, so dk must reopen it: gh pr reopen %s: %w", n, err)
}

// ciStuck is the line sdlc writes when it closes and reopens a PR level
// with main whose head has shown no CI for longer than checksWait.
const ciStuck = "no CI started on its head: closed and reopened it to start it"

// ciLeft is the sweep's step for a PR whose head showed no CI even after
// sdlc closed and reopened it: a second reopen would start none either, so
// the PR goes to dk.
const ciLeft = "ci-left"

// restartedFile holds the heads sdlc has closed and reopened a PR on to
// start its CI, one a line, the newest restartsKept, so a reopen that
// starts nothing is not repeated each sweep.
func restartedFile() string { return filepath.Join(stateDir(), "ci-restarted") }

// restartsKept is how many restarted heads restartedFile keeps.
const restartsKept = 200

// restartedHeads is the heads in restartedFile.
func restartedHeads() []string {
	ls := readLines(restartedFile())
	heads := make([]string, 0, len(ls))
	for _, l := range ls {
		heads = append(heads, l[0])
	}
	return heads
}

// lines is each of ss as a line of one field, for writeLines.
func lines(ss []string) [][]string {
	out := make([][]string, len(ss))
	for i, s := range ss {
		out[i] = []string{s}
	}
	return out
}

// stuckCI says whether p is level with main and its head shows no CI,
// though sdlc first read the head over checksWait ago and the repo's CI runs
// on every PR. A sweep that ran out of time while it watched the CI of a PR
// it brought up to main restarted none, and the PR, no longer behind main,
// never takes that path again; a head with no CI reads as running, so
// without a restart it waits forever (sdlc-o5na). The head's age is its
// oldest status's, the rating sdlc writes on the first read of a head: a
// commit's own date says nothing of when it was pushed. A head whose age is
// not read is not stuck.
func stuckCI(ctx context.Context, p pr) bool {
	if p.hasCI() || p.Behind > 0 || p.Mergeable == conflicting || p.Head == "" || !ciOnPRs(ctx) {
		return false
	}
	raw, err := command(ctx, "gh", "api", "repos/{owner}/{repo}/commits/"+p.Head+"/statuses", "--jq", ".[-1].created_at // empty")
	if err != nil {
		return false
	}
	at, err := time.Parse(time.RFC3339, strings.TrimSpace(raw))
	return err == nil && time.Since(at) > checksWait
}

// ciOnPRs says whether a workflow of the checkout runs on every pull
// request: one filtered by paths may run on none of a PR's files, and a
// reopen would start nothing.
func ciOnPRs(ctx context.Context) bool {
	root, err := repoRoot(ctx)
	return err == nil && workflowMatches(root, onEveryPR)
}

// onEveryPR says whether workflow b has a pull_request trigger, as a name
// in on's list or a key under on with no filter beneath it that leaves out a
// PR to main or a push to one. A filter on another trigger, as push, does not
// count. One written inline, as {paths: …}, is not read: it counts as a filter.
func onEveryPR(b []byte) bool {
	lines := strings.Split(string(b), "\n")
	for i, l := range lines {
		if onList.MatchString(l) && !inlineFilter.MatchString(l) {
			return true
		}
		if !onKey.MatchString(l) {
			continue
		}
		indent := len(l) - len(strings.TrimLeft(l, " \t-"))
		var beneath strings.Builder
		for _, under := range lines[i+1:] {
			if text := strings.TrimSpace(under); text == "" || text[0] == '#' {
				continue
			}
			if len(under)-len(strings.TrimLeft(under, " \t")) <= indent {
				break
			}
			said, _, _ := strings.Cut(under, " #") // less its comment
			beneath.WriteString(said + "\n")
		}
		if !leavesOutPRs(beneath.String()) {
			return true
		}
	}
	return false
}

// leavesOutPRs says whether the keys beneath a pull_request trigger keep the
// workflow off some PR to main: a paths or branches-ignore filter, branches
// that do not list main, * or ** or that exclude one with !, or types without synchronize, a push to the PR.
func leavesOutPRs(keys string) bool {
	return skipFilter.MatchString(keys) ||
		branchFilter.MatchString(keys) && (!mainOrAny.MatchString(keys) || strings.Contains(keys, "!")) ||
		typeFilter.MatchString(keys) && !strings.Contains(keys, "synchronize")
}

var (
	// onList finds pull_request named in an on: line, as on: [push, pull_request].
	onList = regexp.MustCompile(`^on:.*\bpull_request\b`)
	// onKey finds a pull_request trigger as a key, or a list item, under on.
	onKey = regexp.MustCompile(`^\s+-?\s*pull_request(?:_target)?\s*:?\s*$`)
	// inlineFilter finds a pull_request trigger with its filters on on's line.
	inlineFilter = regexp.MustCompile(`\bpull_request\s*:\s*\{`)
	// skipFilter, branchFilter and typeFilter find a trigger's filters, and
	// mainOrAny a branch list with main, * or ** as an entry of its own.
	skipFilter   = regexp.MustCompile(`(?m)^\s+(?:paths|paths-ignore|branches-ignore)\s*:`)
	branchFilter = regexp.MustCompile(`(?m)^\s+branches\s*:`)
	typeFilter   = regexp.MustCompile(`(?m)^\s+types\s*:`)
	mainOrAny    = regexp.MustCompile(`(?m)(?:^|[\s\[,'"])(?:main|\*\*?)(?:$|[\s\],'"])`)
)

// reopenTries is how often restartCI asks GitHub to reopen a PR it closed,
// reopenPause apart.
const reopenTries = 3

var reopenPause = 2 * time.Second

// checkRun is one check as gh pr checks --json gives it.
type checkRun struct{ Name, Bucket string }

// checksPoll is how often watchChecks asks GitHub for a PR's checks.
var checksPoll = 10 * time.Second

// checksReadTries is how many failed reads in a row end watchChecks' wait:
// about a minute of them at checksPoll.
const checksReadTries = 6

// watchChecks waits for PR n's CI to finish, asking GitHub every 10s, as gh
// pr checks --watch does. sdlc's own statuses (sdlc/review, sdlc/gate) are not
// CI, and the watch waits on CI alone. Right after a push GitHub may show no
// check yet, so it asks again each second until a check shows or checksWait
// passes. Once checks show, it waits as
// long as CI runs or ctx lasts. A gh call that fails, as on a 502 or a TLS
// timeout, is tried again at the next poll; only checksReadTries failed in a
// row end the wait, since a batch that quit on one would land its PRs one at
// a time just as its run passed (sdlc-vd36). It says none when each read it
// made worked and no check showed in checksWait: no CI started.
func watchChecks(ctx context.Context, n string) (none bool) {
	stop := time.Now().Add(checksWait)
	failed := 0
	for {
		var checks []checkRun
		raw, err := command(ctx, "gh", "pr", "checks", n, "--json", "name,bucket")
		switch {
		//nolint:gocritic // gh reports no checks only as text; it has no typed error
		case err != nil && !strings.Contains(err.Error(), "no checks reported"):
			if failed++; failed >= checksReadTries || ctx.Err() != nil {
				return false // the read after says what CI said
			}
			select {
			case <-ctx.Done():
				return false
			case <-time.After(checksPoll):
			}
			continue
		case err == nil && decode(raw, &checks) != nil:
			return false // the read after says what CI said
		}
		failed = 0
		checks = slices.DeleteFunc(checks, func(c checkRun) bool { return strings.HasPrefix(c.Name, "sdlc/") })
		// a bot posts its skip seconds after a head moves, before CI shows,
		// so a skip alone ends the wait only once checksWait has passed
		skips := len(checks) > 0 && !slices.ContainsFunc(checks, func(c checkRun) bool { return c.Bucket != "skipping" })
		switch {
		case len(checks) == 0 && time.Now().After(stop):
			return true
		case skips && time.Now().After(stop):
			return false
		case skips:
		case len(checks) > 0 && !slices.ContainsFunc(checks, func(c checkRun) bool { return c.Bucket == "pending" }):
			return false
		}
		wait := checksPoll
		if len(checks) == 0 {
			wait = time.Second
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(wait):
		}
	}
}

// ciLimit is how long the sweep waits for a PR's CI: up to --replay and what
// -t has left, or once -t has passed, what the last pass's wait has left. A sweep of -t 0 has no time left to keep, so it waits up to
// --replay, and once its one wait for its PRs' CI has begun, to that wait's end.
func (s Sweep) ciLimit() time.Duration {
	if s.T == 0 {
		if !s.ciEnd.IsZero() {
			return min(s.Replay, time.Until(s.ciEnd))
		}
		return s.Replay
	}
	if !s.ciEnd.IsZero() { // its time is up: the last pass's own wait
		return min(s.Replay, time.Until(s.ciEnd))
	}
	return min(s.Replay, time.Until(s.ends()))
}

// watchCI waits for PR n's CI as watchChecks does, for ciLimit at most, and
// says as it does whether no CI started.
func (s Sweep) watchCI(ctx context.Context, n string) (none bool) {
	limit := s.ciLimit()
	if limit <= 0 {
		return false
	}
	wctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	return watchChecks(wctx, n)
}

// sweepable is the numbers of the repo's open PRs, drafts left out: the PRs
// a sweep takes. GitHub is asked up to three times.
func sweepable(ctx context.Context) ([]int, error) {
	var open []pr
	if err := ghJSON(withGHRetries(ctx, 2), &open, "pr", "list", "--state", "open", "--limit", "1000", "--json", "number,isDraft"); err != nil {
		return nil, err
	}
	var nums []int
	for i := range open {
		o := &open[i]
		if !o.Draft {
			nums = append(nums, o.Number)
		}
	}
	return nums, nil
}

// sdlc sweep is one of the commands; its place orders --help.
// Its help states the real concurrency: a "one at a time" here had Claude
// tell dk the wrong order twice (sdlc-pgcz).
var _ = addCommand(80, "sweep", "Work while dk is away: merge each open PR that merge allows, ask the bot the routing table names, build the beads the banner would name, its next bead first, up to --builders at once, each on a bead of another epic, so an epic's beads build one after another, and at most "+strconv.Itoa(machineBuilders)+" on the machine; and say what was done, one line each.", func() cmd { return &Sweep{} })

func (s Sweep) do(ctx context.Context, e env) int {
	s.vault = e.vault
	return fail(e, s.run(ctx, e.out))
}
