package main

import (
	"bufio"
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
	"syscall"
	"time"
)

// Sweep works while dk is away: it gives each open PR the step merge and
// the banner give it, then builds the beads the banner would name, one at a
// time, and says what it did, one line each (epic sdlc-4w6; dk, 2026-10-03,
// nug 6428044cb5c6).
type Sweep struct {
	T       time.Duration `name:"time" short:"t" default:"2h" help:"How long the sweep keeps starting beads; 0 merges PRs and builds nothing."`
	Minutes float64       `default:"30" help:"The longest one builder may run, in minutes, unless its bead has an estimate."`
	// Silence is the one place the silence limit is set; tests alone change it.
	// The longest gap between lines in 396 builders' transcripts of 21 days to
	// 2026-10-31 was 17.4 minutes, a stalled API; the longest in a sdlc ship, 17
	// (sdlc-5cjn). Past a Bash timeout a command moves to the background and the
	// stream speaks, so reviewWait and clauseWait do not add up to a silence.
	Silence time.Duration `default:"30m" hidden:"" help:"The longest one builder may print nothing."`
	Dollars float64       `default:"5" help:"The most one builder may spend, in dollars."`
	Builder string        `default:"opus" enum:"opus,fable,sonnet,haiku" help:"The model Claude Code builds on: opus by default, good enough for everyday coding at less than fable; fable for tougher work; sonnet or haiku for less."`
	status  *progress
	vault   string    // where the project's terms are read (--vault)
	end     time.Time // when it stops starting beads
	full    float64   // the longest this sweep can give a builder; build gives less near end
}

func (s Sweep) run(ctx context.Context, out io.Writer) error {
	if leftChanges(ctx, ".") {
		return errors.New("the checkout has uncommitted changes or is not a git repo: a sweep starts clean")
	}
	held, err := holdSweep(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = held.Close() }()
	// a builder runs in its own process group, out of reach of the terminal's
	// ^C, so the sweep stops it when it is stopped itself
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	// its builders claim as this sweep, so bd refuses another sweep the same bead
	if err := os.Setenv("BEADS_ACTOR", "sweep-"+strconv.Itoa(os.Getpid())); err != nil {
		return err
	}
	s.status = newProgress(ctx)
	s.end, s.full = time.Now().Add(s.T), min(s.Minutes, s.T.Minutes())
	rounds := s.status.Rounds
	err = s.sweepPRs(ctx, out, nil, rounds)
	if err == nil {
		err = s.build(ctx, out, rounds)
	}
	switch {
	case err != nil:
		s.status.end("stopped: " + err.Error())
	case s.status.Ended == nil: // -t 0 builds nothing and says nothing more
		s.status.end("time's up")
	}
	return err
}

// holdSweep shares a lock across the repo's worktrees. The kernel frees it
// when the sweep exits, including a crash; its record names the holder.
func holdSweep(ctx context.Context) (*os.File, error) {
	common, err := commonDir(ctx)
	if err != nil {
		return nil, err
	}
	path := sweepStatus(common) + ".lock"
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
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
		err = fmt.Errorf("sweep %d is already running in %s", record.Pid, filepath.Dir(common))
		break
	}
	_ = f.Close()
	return nil, err
}

// sweepPRs gives each open PR, oldest first, drafts skipped, its step; with
// only, just the PRs it names. rounds counts each PR's rounds of fixes
// across the sweep. A merge that installs a newer sdlc hands the sweep to
// it before the next PR (handOn).
func (s Sweep) sweepPRs(ctx context.Context, out io.Writer, only map[int]bool, rounds map[int]int) error {
	nums, err := watchedPRs(ctx)
	if err != nil {
		return err
	}
	slices.Sort(nums)
	checkQuotas(ctx, time.Now())
	bench := benched(time.Now())
	for _, n := range nums {
		if only != nil && !only[n] {
			continue
		}
		if err := s.handOn(); err != nil {
			return err
		}
		line, d := s.sweepPR(ctx, out, strconv.Itoa(n), bench, rounds)
		if err := write(out, line+"\n"); err != nil {
			return err
		}
		s.status.done(d)
		if d.Why == "stopped: "+errLeft.Error() {
			return errLeft
		}
	}
	return nil
}

// handOn runs the sweep on in the newest installed sdlc, with the time it
// has left, once this copy is old (outdated); it returns only when that
// cannot run, with why.
func (s Sweep) handOn() error {
	old := selfOutdated()
	if old == "" {
		return nil
	}
	selfHandOff(sweepArgs(os.Args[1:], time.Until(s.end)))
	return errors.New(old)
}

// sweepArgs is args with -t set to left, as the sweep it hands on to has
// only the time this one has left.
func sweepArgs(args []string, left time.Duration) []string {
	return append(slices.Clone(args), "-t", max(left, 0).Round(time.Second).String())
}

// build runs the builder on the bead to build next, one at a time, each in
// its own worktree (worktree), starting another while s.T has time left; a builder
// gets its bead's estimate (estimated), else the shorter of s.Minutes and what
// is left. After each bead it gives
// the PRs it has shipped their step again, so findings bots left on them
// while it ran are answered before it ends (sdlc-sow.22). Before each, it
// closes the beads merged PRs close. It hands on to a newer sdlc, as a
// merge in sdlc's own repo installs (handOn). It stops while main's CI is
// red, and at the first bead whose builder leaves the checkout dirty.
func (s Sweep) build(ctx context.Context, out io.Writer, rounds map[int]int) error {
	tried, shipped := s.status.Tried, map[int]bool{}
	s.status.ends(s.end)
	for left := s.T; left > 0; left = time.Until(s.end) {
		if err := s.handOn(); err != nil {
			return err
		}
		s.Minutes = min(s.Minutes, left.Minutes())
		closed, err := closeMergedBeads(ctx)
		if err := write(out, strings.Join(append(closed, ""), "\n")); err != nil {
			return err
		}
		if err != nil {
			return s.stop(out, "", "no bead built: "+err.Error())
		}
		if job := mainRed(ctx); job != "" {
			return s.stop(out, "", "no bead built: main is red: "+redMain(job))
		}
		b, ok, skipped, err := sweepBead(ctx, tried)
		if err != nil {
			return s.stop(out, "", "build stopped: "+err.Error())
		}
		if !ok {
			for _, d := range skipped {
				if err := write(out, d.ID+" "+d.Title+": skipped, "+d.Why+"\n"); err != nil {
					return err
				}
				s.status.done(d)
			}
			return s.stop(out, "", "no bead left to build")
		}
		tried[b.ID] = true
		run, fits := s.estimated(b)
		if !fits {
			d := item{Kind: "bead", ID: b.ID, Title: b.Title, Outcome: "left", Why: fmt.Sprintf("its estimate %v is more than the %v the sweep has left",
				time.Duration(b.Estimate)*time.Minute, time.Until(s.end).Truncate(time.Second))}
			if err := write(out, b.ID+" "+b.Title+": skipped, "+d.Why+"\n"); err != nil {
				return err
			}
			s.status.done(d)
			continue
		}
		// it claims the bead before it makes the worktree, so a second sweep
		// that picked it too passes it over (bd refuses its claim)
		if b.Type != typeEpic {
			if err := claim(ctx, b); err != nil {
				d := item{Kind: "bead", ID: b.ID, Title: b.Title, Outcome: "left", Why: "not claimed: " + err.Error()}
				if err := write(out, b.ID+" "+b.Title+": skipped, "+d.Why+"\n"); err != nil {
					return err
				}
				s.status.done(d)
				continue
			}
		}
		limit := time.Duration(run.Minutes * float64(time.Minute)).Round(100 * time.Millisecond)
		doing, work := "building, limit "+limit.String(), run.built
		if b.Type == typeEpic {
			doing, work = "checking", run.checked
		}
		if err := write(out, b.ID+" "+b.Title+": "+doing+"\n"); err != nil {
			return err
		}
		s.status.doing("bead", b.ID, b.Title)
		name := branchName(b)
		if b.Type == typeEpic {
			name = b.ID + "-check"
		}
		var said string
		n, ok := 0, false
		// a sweep that holds the worktree's lock is working in it: an epic
		// has no claim, so this alone stops a second check of it
		held, err := lock("worktree-"+name, syscall.LOCK_EX|syscall.LOCK_NB)
		dir := ""
		if err == nil {
			dir, err = worktree(ctx, name, "main")
		} else {
			err = errors.New("another sweep is working in it")
		}
		if err != nil {
			said = "not built: " + err.Error()
		} else {
			said, n, ok = work(ctx, out, dir, b)
		}
		if held != nil {
			_ = held.Close()
		}
		line := b.ID + " " + b.Title + ": " + s.Builder + ": " + said
		d := item{Kind: "bead", ID: b.ID, Title: b.Title, Outcome: "shipped", PR: n}
		switch {
		case !ok:
			d.Outcome, d.Why = "failed", said
		case b.Type == typeEpic:
			d.Outcome, d.Why = "checked", said
		}
		if err == nil && leftChanges(ctx, dir) {
			s.status.done(d)
			return s.stop(out, line+"; ", "stopped: "+errLeft.Error())
		}
		if err := write(out, line+"\n"); err != nil {
			return err
		}
		s.status.done(d)
		if n != 0 {
			shipped[n] = true
		}
		if len(shipped) > 0 {
			if err := s.sweepPRs(ctx, out, shipped, rounds); err != nil {
				return err
			}
		}
	}
	if s.T > 0 {
		return s.stop(out, "", "time's up")
	}
	return nil
}

// estimated is the sweep b's builder runs under: with a limit of b's estimate
// when b has one, and false when that is more than the sweep has left. A builder
// that fits needs no cut from -t, and its stop always counts (full). An epic's
// estimate is for its beads, not for the check of it.
func (s Sweep) estimated(b bead) (Sweep, bool) {
	if b.Estimate <= 0 || b.Type == typeEpic {
		return s, true
	}
	s.Minutes, s.full = float64(b.Estimate), float64(b.Estimate)
	return s, time.Duration(b.Estimate)*time.Minute <= time.Until(s.end)
}

// errLeft stops the sweep when a builder leaves uncommitted changes, so dk
// finds them in its worktree before a later builder, with
// bypassPermissions, stashes, discards or commits them (sdlc-8okz.4).
var errLeft = errors.New("the builder left uncommitted changes")

// leftChanges says whether the checkout at dir has uncommitted changes. It
// asks git even once ctx is cancelled, and a status git cannot give counts
// as changes.
func leftChanges(ctx context.Context, dir string) bool {
	dirty, err := command(context.WithoutCancel(ctx), "git", "-C", dir, "status", "--porcelain", "--untracked-files=no")
	return err != nil || dirty != ""
}

// checkedOut is the worktree branch is checked out in, "" when none.
func checkedOut(ctx context.Context, branch string) (string, error) {
	list, err := command(ctx, "git", "worktree", "list", "--porcelain")
	for wt := range strings.SplitSeq(list, "\n\n") {
		if slices.Contains(strings.Split(wt, "\n"), "branch refs/heads/"+branch) {
			path, _, _ := strings.Cut(strings.TrimPrefix(wt, "worktree "), "\n")
			return path, nil
		}
	}
	return "", err
}

// worktreeDir is .claude/worktrees/name at the main checkout's root.
func worktreeDir(ctx context.Context, name string) (string, error) {
	common, err := command(ctx, "git", "rev-parse", "--path-format=absolute", "--git-common-dir")
	return filepath.Join(filepath.Dir(common), ".claude", "worktrees", name), err
}

// sweptPath lists the worktrees sweeps have made, one path a line, so fix
// takes up a builder's worktree but never another session's.
func sweptPath() string { return filepath.Join(stateDir(), "sweep", "worktrees") }

// markSwept adds dir to sweptPath's list, under the lock unmarkSwept takes.
func markSwept(dir string) error {
	held, err := lock("swept", syscall.LOCK_EX)
	if err != nil {
		return err
	}
	defer func() { _ = held.Close() }()
	_ = os.MkdirAll(filepath.Dir(sweptPath()), 0o755) // OpenFile says why if it failed
	f, err := os.OpenFile(sweptPath(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.WriteString(dir + "\n")
	return errors.Join(err, f.Close())
}

// unmarkSwept takes dir off sweptPath's list. It rewrites the list, so it
// holds the lock markSwept takes and drops no line a sweep adds meanwhile.
func unmarkSwept(dir string) error {
	held, err := lock("swept", syscall.LOCK_EX)
	if err != nil {
		return err
	}
	defer func() { _ = held.Close() }()
	b, err := os.ReadFile(sweptPath())
	if err != nil {
		return nil // no list, so nothing to take off
	}
	keep := slices.DeleteFunc(strings.Split(string(b), "\n"), func(l string) bool { return l == dir })
	return os.WriteFile(sweptPath(), []byte(strings.Join(keep, "\n")), 0o600) //nolint:gosec // sweptPath is sdlc's own state file
}

// swept says whether a sweep made the worktree at dir.
func swept(dir string) bool {
	b, _ := os.ReadFile(sweptPath())
	return slices.Contains(strings.Split(string(b), "\n"), dir)
}

// worktree is .claude/worktrees/name at the main checkout's root, where a
// builder works, so a sweep never moves the main checkout's branch or
// files (sdlc-i5kk.1). It is made detached at ref, fetched from origin.
// One already there is used again: a detached one moves to ref, as a
// check reads main's code; one on a branch stays for sdlc start, which
// takes up its commits, and a builder's sdlc start makes its branch here. One with uncommitted changes is left for dk.
func worktree(ctx context.Context, name, ref string) (string, error) {
	dir, err := worktreeDir(ctx, name)
	if err != nil {
		return "", err
	}
	// FETCH_HEAD is the main checkout's, which another sweep's fetch may
	// overwrite before it is read; the ref named for ref is ref's alone
	track := "refs/remotes/origin/" + ref
	if _, err := command(ctx, "git", "fetch", "-q", "origin", "+"+ref+":"+track); err != nil {
		return "", err
	}
	at, err := command(ctx, "git", "rev-parse", track)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(dir); err != nil {
		if _, err = command(ctx, "git", "worktree", "add", "-q", "--detach", dir, at); err != nil {
			return "", err
		}
		return dir, markSwept(dir)
	}
	if leftChanges(ctx, dir) {
		return "", errors.New(dir + " has uncommitted changes")
	}
	if on, _ := command(ctx, "git", "-C", dir, "branch", "--show-current"); on == "" {
		_, err = command(ctx, "git", "-C", dir, "switch", "-q", "--detach", at)
	}
	return dir, err
}

// stop prints the sweep's last line, its closing reason after head, and
// keeps that line as how the sweep ended.
func (s Sweep) stop(out io.Writer, head, why string) error {
	s.status.end(head + why)
	return write(out, head+why+"\n")
}

// closeMergedBeads closes each bead a merged PR closes, as the report does,
// so a PR dk merged on GitHub since the last banner is not built again
// (sdlc-sow.21). When gh or bd cannot say, or bd cannot close one, it says
// why and nothing is built: the bead would be built again.
func closeMergedBeads(ctx context.Context) ([]string, error) {
	merged, note := mergedPRs(ctx)
	if note != "" {
		return nil, errors.New(note)
	}
	var open []bead
	if err := bdJSON(ctx, &open, "list", "--limit", "0"); err != nil {
		return nil, err
	}
	said, ok := closeMerged(ctx, merged, open)
	if !ok {
		return said, errors.New("a merged PR's bead is still open")
	}
	return said, nil
}

// sweepBead is the bead to build next: the one the banner would name on
// the epic, else any ready bead in the repo (sdlc-ta5: a bead with no epic
// is work too), else an epic whose beads have all closed, to check against
// its goal (sdlc-2o8). Left out: other epics, needs-dk beads, those tried
// this sweep, those already in an open PR and those whose epic has
// another bead in progress or in an open PR. When nothing is left,
// skipped says why each open bead not built this sweep was passed over,
// one each.
func sweepBead(ctx context.Context, tried map[string]bool) (b bead, ok bool, skipped []item, err error) {
	bs, err := readBeads(ctx)
	if err != nil {
		return bead{}, false, nil, err
	}
	prs, note := openPRs(ctx)
	if note != "" {
		return bead{}, false, nil, fmt.Errorf("%s", note)
	}
	// a bead shipped from another repo is in review there, not to build again
	elsewhere, err := elsewherePRs(ctx)
	if err != nil {
		return bead{}, false, nil, err
	}
	prs = append(prs, elsewhere...)
	st := state{me: actor(ctx)}
	if epic, found := bs.epic(); found {
		st = epicState(st.me, epic, bs)
	}
	b, ok, skipped = pickBead(st, bs.ready, prs, tried, bs.all)
	return b, ok, skipped, nil
}

// beadsClosed is the epics that have beads, every one of them closed,
// counting beads beneath a bead as well as those directly under the epic.
func beadsClosed(all []bead) map[string]bool {
	parent := map[string]string{}
	for k := range all {
		b := &all[k]
		parent[b.ID] = b.Parent
	}
	done := map[string]bool{}
	for k := range all {
		b := &all[k]
		seen := map[string]bool{}
		for p := b.Parent; p != "" && !seen[p]; p = parent[p] {
			seen[p] = true
			if _, ok := done[p]; !ok {
				done[p] = true
			}
			if b.Status != statusClosed {
				done[p] = false
			}
		}
	}
	return done
}

// epicOf is each bead's nearest epic above it, through beads beneath
// beads; a bead with none is left out.
func epicOf(all []bead) map[string]string {
	byID := map[string]bead{}
	for k := range all {
		b := &all[k]
		byID[b.ID] = *b
	}
	of := map[string]string{}
	for k := range all {
		b := &all[k]
		seen := map[string]bool{}
		for p := b.Parent; p != "" && !seen[p]; p = byID[p].Parent {
			seen[p] = true
			if byID[p].Type == typeEpic {
				of[b.ID] = p
				break
			}
		}
	}
	return of
}

// busyEpics is, for each epic with a bead in progress or in an open PR,
// that bead and why: a second bead built beside it conflicts on main
// (sdlc-i5kk.2). A bead tried this sweep, or claimed by a sweep that has
// ended, holds nothing: its build failed and no one is on it.
func busyEpics(all []bead, prs []pr, epic map[string]string, tried map[string]bool) map[string][2]string {
	busy := map[string][2]string{}
	for k := range all {
		b := &all[k]
		e := epic[b.ID]
		if e == "" || b.Type == typeEpic || b.Status == statusClosed {
			continue
		}
		if p := prFor(prs, b.ID); p != nil {
			busy[e] = [2]string{b.ID, "in PR " + p.ref()}
		} else if _, ok := busy[e]; !ok && b.Status == "in_progress" && !tried[b.ID] && !sweepGone(b.Assignee) {
			busy[e] = [2]string{b.ID, "in progress"}
		}
	}
	return busy
}

// pickBead chooses from the epic's state first, then from every ready
// bead, then an epic whose beads have all closed. It passes over a bead
// whose epic already has another bead in progress or in an open PR.
func pickBead(st state, ready []bead, prs []pr, tried map[string]bool, all []bead) (bead, bool, []item) {
	epic := epicOf(all)
	done, busy := beadsClosed(all), busyEpics(all, prs, epic, tried)
	sibling := func(b bead) string {
		by, ok := busy[epic[b.ID]]
		if !ok || by[0] == b.ID || b.Type == typeEpic {
			return ""
		}
		return "its epic has " + by[0] + " " + by[1]
	}
	skip := maps.Clone(tried)
	if skip == nil {
		skip = map[string]bool{}
	}
	bs := slices.Concat(st.open, ready)
	for k := range bs {
		b := &bs[k]
		if sibling(*b) != "" || prFor(prs, b.ID) != nil || st.heldElsewhere(*b) || slices.Contains(b.Labels, stoppedTwice) {
			skip[b.ID] = true
		}
	}
	if b, ok := st.toBuild(skip); ok {
		return b, true, nil
	}
	for k := range ready {
		b := &ready[k]
		if b.Type != typeEpic && !needsDK(*b) && !skip[b.ID] {
			return *b, true, nil
		}
	}
	bsE := append([]bead{st.epic}, ready...)
	for k := range bsE {
		b := &bsE[k]
		if b.Type == typeEpic && done[b.ID] && !skip[b.ID] {
			return *b, true, nil
		}
	}
	var skipped []item
	seen := map[string]bool{}
	bsC := slices.Concat(st.open, ready)
	for k := range bsC {
		b := &bsC[k]
		if seen[b.ID] || tried[b.ID] {
			continue
		}
		seen[b.ID] = true
		why := "blocked"
		switch bp := prFor(prs, b.ID); {
		case bp != nil:
			why = "in PR " + bp.ref()
		case needsDK(*b):
			why = "waits on dk"
		case st.heldElsewhere(*b):
			why = "claimed by " + b.Assignee
		case slices.Contains(b.Labels, stoppedTwice):
			why = "stopped twice; build it in a session"
		case sibling(*b) != "":
			why = sibling(*b)
		case b.Status == "deferred":
			why = "deferred"
		case b.Type == typeEpic:
			why = "an epic; its beads are the work"
		}
		skipped = append(skipped, item{Kind: "bead", ID: b.ID, Title: b.Title, Outcome: "left", Why: why})
	}
	return bead{}, false, skipped
}

// builder is the headless session a sweep builds with, given its prompt on
// stdin, on the model --builder names: opus unless dk names fable, which
// costs too much for every bead, or sonnet or haiku (sdlc-sow.24). It prints one JSON
// event a line as it works and takes --max-budget-usd (claude -p --help).
func (s Sweep) builder(ctx context.Context) ([]string, error) {
	settings, err := sdlcOnly(ctx)
	if err != nil {
		return nil, err
	}
	return []string{"claude", "-p", "--permission-mode", "bypassPermissions", "--output-format", "stream-json", "--verbose",
		"--strict-mcp-config", "--settings", settings, "--model", s.Builder,
		"--max-budget-usd", strconv.FormatFloat(s.Dollars, 'f', -1, 64)}, nil
}

// sdlcOnly is the --settings a headless claude starts with: sdlc's own
// plugins only, and with --strict-mcp-config no MCP servers. The others'
// hooks and skills cost it some 8k tokens it does not use (sdlc-fq8). When
// it cannot read the plugin list, it says so, and no claude starts with them all.
func sdlcOnly(ctx context.Context) (string, error) {
	cwd, _ := os.Getwd()
	have, err := installedPlugins(ctx, cwd)
	if err != nil {
		return "", err
	}
	off := map[string]bool{}
	for id, p := range have {
		if p.Enabled && !strings.HasSuffix(id, "@sdlc") {
			off[id] = false
		}
	}
	settings, err := json.Marshal(map[string]any{"enabledPlugins": off})
	if err != nil {
		return "", err
	}
	return string(settings), nil
}

// event is a line of the builder's output: an assistant event carries what
// it says between tool calls, and the last, the result, how long it ran and
// what it cost (field names read from a run on 2026-10-03).
type event struct {
	Type    string `json:"type"`
	Message struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"message"`
	Result     string   `json:"result"` // what it answered, in the result event
	DurationMS int64    `json:"duration_ms"`
	Cost       *float64 `json:"total_cost_usd"` // null when the builder cannot say
}

// narrate prints what the builder says as it says it, each cut to its first
// line, whole, and dimmed, and returns how long it ran and what it cost, or "" when it
// printed no result, its answer, and what it cost; a cost it does not know
// is left out, not shown as $0, and counts 0. Tool calls are not shown;
// there are too many.
func narrate(stream io.Reader, out io.Writer) (took, result string, cost float64) {
	sc := bufio.NewScanner(stream)
	sc.Buffer(nil, 64<<20)
	for sc.Scan() {
		var e event
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		for _, c := range e.Message.Content {
			line, _, _ := strings.Cut(strings.TrimSpace(c.Text), "\n") // whole: a clipped line hides what the builder decided
			if e.Type == "assistant" && c.Type == blockText && line != "" {
				_ = write(out, "  "+bannerStyle().dim(line)+"\n") // the closing line still prints
			}
		}
		if e.Type == "result" {
			result = e.Result
			took = " (" + (time.Duration(e.DurationMS) * time.Millisecond).Round(time.Second).String()
			if e.Cost != nil {
				took += fmt.Sprintf(", $%.2f", *e.Cost)
				cost = *e.Cost
			}
			took += ")"
		}
	}
	_, _ = io.Copy(io.Discard, stream) // a line too long to scan must not block the builder
	return took, result, cost
}

// buildPrompt is what a builder is told: one bead, through to its PR, with
// no one to ask, and terms, the project's terms as termsPrompt lists them.
// stopped is the note keep left when a limit stopped the bead's last
// builder, "" when none did, so this one goes on from that builder's work.
func buildPrompt(b bead, stopped, terms string) string {
	if stopped != "" {
		stopped = "An earlier builder was stopped before it finished. Its work is committed on the bead's branch, which sdlc start takes up: read what it did there and go on from it. Its note: " + stopped + "\n"
	}
	return "Build bead " + b.ID + " (" + b.Title + ") through to its PR. No one is watching, so ask no questions.\n" + stopped +
		"1. Start it: sdlc start " + b.ID + ". It prints the bead, claims it and makes its branch from origin/main in the worktree whose path it prints; work there.\n" +
		"2. Write the tests its acceptance criteria name, then the code, until they pass. While you work, run only the tests you write or touch (go test -run '^TestName$' ./<package>); sdlc ship runs make check, the one full run (R40). " +
		"When a criterion's letter and its \"so that\" conflict, serve the \"so that\", say so in the PR body, and ship with --despite '<the clause>: <why>'. " +
		"Test at the highest boundary that proves the behaviour: the binary's run(), else the exported API. " +
		"Test an internal function only for a parser, an injected fault or a race. " +
		"Add a case to a boundary test before adding a test. " +
		"Each fake of an external system has a contract test against the real thing, or a stated reason it cannot.\n" +
		"3. Stage the work, write its message and body with /sdlc:ship, and commit and open the PR: sdlc ship --commit <file> --closes " + b.ID + ". Do not merge it. " + shipGate + "\n" +
		"4. If it cannot be built without a decision from dk, build nothing; add a comment saying what is needed: bd comments add " + b.ID + " \"…\".\n" +
		"Leave no uncommitted changes.\n" + terms
}

// shipGate is what a builder is told of ship's refusals (sdlc-c6t.3).
const shipGate = "sdlc ship runs make check and a pre-push review first, and pushes nothing while make check fails, the review prints a P1 or P2, or it judges an acceptance clause not met: " +
	"fix each in a commit, or ship again with --despite '<finding title or the clause>: <why it stands>' for each you decline."

// fixPrompt is what the sweep says it is doing on the branch of a PR merge
// refuses, and what the builder is told: rebase it onto main when it
// conflicts, fix CI when it fails, else answer every finding; then push.
func fixPrompt(p pr) (doing, prompt string) {
	n := strconv.Itoa(p.Number)
	title := strings.ReplaceAll(p.Title, "'", `'\''`)
	checkedOut := " (" + p.Title + "). Its branch, " + p.Branch + ", is checked out. No one is watching, so ask no questions.\n"
	tail := " Do not merge the PR. " + shipGate + "\nLeave no uncommitted changes."
	switch {
	case p.Mergeable == "CONFLICTING":
		return "rebasing it onto main", "Rebase PR #" + n + checkedOut +
			"1. Rebase it onto main: git fetch origin main, then git rebase origin/main. Resolve each conflict so both sides' changes stand, and run the tests of the files you resolved; sdlc ship runs make check (R40).\n" +
			"2. Push: sdlc ship --closes none --title '" + title + "' < /dev/null." + tail
	case p.ci() == "failing":
		return "fixing its CI", "Fix the failing CI on PR #" + n + checkedOut +
			"1. Read why it fails: gh pr checks " + n + ", then gh run view <run id> --log-failed. Reproduce it with the failing test alone (go test -run '^TestName$' ./<package>), not make check, and fix the cause, not the check. If the failure is not in the code (a flaky check, an outage), change nothing: rerun it with gh run rerun <run id> --failed, wait for it with gh run watch <run id>, and stop.\n" +
			"2. Stage the fix, write its message with /sdlc:ship, then commit and push: sdlc ship --commit <file> --closes none --title '" + title + "' < /dev/null." + tail
	}
	return "answering its review", "Answer every review finding on PR #" + n + checkedOut +
		"1. Follow /sdlc:findings for each finding: check it against the code, then fix it, file it or say why it is wrong, and reply in its thread.\n" +
		"2. Stage each fix, write its message with /sdlc:ship, then commit and push: sdlc ship --commit <file> --closes none --title '" + title + "' < /dev/null." + tail
}

// fix runs the builder on p's branch, in its worktree, to take fixPrompt's
// task, and waits for CI on what was pushed. It returns why it could not;
// errLeft's text when the builder left changes.
func (s Sweep) fix(ctx context.Context, out io.Writer, p pr) string {
	n := strconv.Itoa(p.Number)
	// the lock is the one build takes for this branch's worktree, so two
	// sweeps never run builders on one PR at once
	held, err := lock("worktree-"+p.Branch, syscall.LOCK_EX|syscall.LOCK_NB)
	if err != nil {
		return "another sweep is working on its branch"
	}
	defer func() { _ = held.Close() }()
	// a worktree a sweep made, as a builder that shipped the branch left it,
	// is used again; one any other session made is left to it
	dir, err := checkedOut(ctx, p.Branch)
	switch {
	case err != nil:
		return err.Error()
	case dir != "" && !swept(dir):
		return "its branch is checked out in " + dir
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
	if stops >= 2 {
		return "stopped twice; fix it in a session"
	}
	_, prompt := fixPrompt(p)
	if onTop {
		prompt = "An earlier builder was stopped before it finished. Its work is on this branch, up to the wip commit on top: read it and go on from it.\n" + prompt
	}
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
		_ = commitStopped(back, dir, p.Branch, msg, true) // what it could not commit, leftChanges finds
	}
	if leftChanges(back, dir) {
		return errLeft.Error()
	}
	if _, onTop := fixStops(back, dir); why != "" && onTop {
		fail += "; a wip commit on " + p.Branch + " marks where it stopped"
	}
	watchChecks(ctx, n) // the next round reads what CI said
	return fail
}

// runBuilder runs the builder in dir with prompt, narrating it to out, and returns
// why it failed, if it did, and its time and cost. Its output goes to a log
// named name under the state directory as it arrives, so tail -f shows
// progress. A builder past s.Minutes, or silent for s.Silence, is stopped,
// whatever builder it is, with what it started; s.Dollars is Claude's own
// flag, and past it claude exits non-zero, a failed builder. What it cost goes
// to the sweep's status.
func (s Sweep) runBuilder(ctx context.Context, out io.Writer, dir, name, prompt string) (fail, took string) {
	log := sweepLog(name)
	_ = os.MkdirAll(filepath.Dir(log), 0o755) // Create says why if it failed
	f, err := os.Create(log)
	if err != nil {
		return "not built: " + err.Error(), ""
	}
	defer func() { _ = f.Close() }()
	limit := time.Duration(s.Minutes * float64(time.Minute))
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	argv, err := s.builder(ctx)
	if err != nil {
		return "not built: " + err.Error(), ""
	}
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	var into io.Writer = f
	if s.Silence > 0 {
		quiet := time.AfterFunc(s.Silence, func() { stop(errSilent) })
		defer quiet.Stop()
		into = heard{f, func() { quiet.Reset(s.Silence) }}
	}
	took, _, cost, err := headless(ctx, dir, argv, prompt, into, out)
	if cost == 0 { // a builder that was stopped printed no result; price what it used
		cost = usageCost(log)
	}
	if r := reviewCost(log); r > 0 {
		cost += r
		took = strings.Replace(took, ")", fmt.Sprintf(", review $%.2f)", r), 1)
	}
	s.status.spend(cost)
	record(name, err, context.Cause(ctx), cost)
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return atLimit + " (" + limit.String() + "), see " + log, ""
	case err != nil && errors.Is(context.Cause(ctx), errSilent):
		return wentSilent + " (" + s.Silence.String() + "), see " + log, ""
	case err != nil:
		return "the builder failed (" + err.Error() + "), see " + log + took, took
	}
	return "", took
}

// runRecord is one line of the runs file: a builder run's bead (pr-N for a fix
// round), how it ended (done, failed, limit, silent), what it cost and when.
type runRecord struct {
	Bead    string    `json:"bead"`
	Outcome string    `json:"outcome"`
	Cost    float64   `json:"cost"`
	Time    time.Time `json:"time"`
}

func runsFile() string { return filepath.Join(stateDir(), "sweep", "runs.jsonl") }

// record appends the run to the runs file. Unlike the run's log, which the
// next run of its bead overwrites, the file keeps every run. A write that
// fails loses the record, not the run.
func record(name string, err, cause error, cost float64) {
	r := runRecord{name, "done", cost, time.Now().UTC()}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		r.Outcome = "limit"
	case err != nil && errors.Is(cause, errSilent):
		r.Outcome = "silent"
	case err != nil:
		r.Outcome = "failed"
	}
	line, merr := json.Marshal(r)
	if merr != nil {
		return // a NaN cost cannot be written; the record is lost, not the run
	}
	f, err := os.OpenFile(runsFile(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	_, _ = f.Write(append(line, '\n')) // one write, so two sweeps' lines do not mix
	_ = f.Close()
}

// stoppedCost is the line --outcomes prints of the cost of runs the time
// limit or silence stopped, as a share of all builder cost, from the runs file; "" when
// no run is recorded.
func stoppedCost() string {
	data, _ := os.ReadFile(runsFile())
	var n, stopped int
	var all, lost float64
	for line := range strings.Lines(string(data)) {
		var r runRecord
		if json.Unmarshal([]byte(line), &r) != nil {
			continue
		}
		n++
		all += r.Cost
		if r.Outcome == "limit" || r.Outcome == "silent" { // R18: a silence stop counts like a limit stop
			stopped++
			lost += r.Cost
		}
	}
	if n == 0 {
		return ""
	}
	share := "no cost recorded"
	if all > 0 {
		share = fmt.Sprintf("%.0f%% of $%.2f builder cost", 100*lost/all, all)
	}
	return fmt.Sprintf("builder runs stopped at the limit: %d of %d, $%.2f, %s\n", stopped, n, lost, share)
}

// heard is a builder's log, and says when the builder printed anything. spawn
// writes its stdout and stderr to it at once.
type heard struct {
	io.Writer
	printed func()
}

func (h heard) Write(p []byte) (int, error) {
	h.printed()
	return h.Writer.Write(p)
}

// errSilent ends a builder's context when it has printed nothing for s.Silence.
var errSilent = errors.New(wentSilent)

// usageCost prices the assistant replies in a builder's log from their token
// usage, as --outcomes prices a session; a reply the stream repeats counts once.
func usageCost(log string) float64 {
	data, _ := os.ReadFile(log)
	cost := map[string]float64{}
	n := 0
	for line := range strings.Lines(string(data)) {
		var e struct {
			Type    string `json:"type"`
			Message struct {
				ID    string  `json:"id"`
				Model string  `json:"model"`
				Usage *tokens `json:"usage"`
			} `json:"message"`
		}
		if json.Unmarshal([]byte(line), &e) != nil || e.Type != "assistant" || e.Message.Usage == nil {
			continue
		}
		id := e.Message.ID
		if id == "" {
			n++
			id = fmt.Sprint("line ", n)
		}
		cost[id] = e.Message.Usage.price(e.Message.Model)
	}
	var sum float64
	for _, c := range cost {
		sum += c
	}
	return sum
}

// reviewCost is what the reviews ship ran for a builder cost, read from
// the builder's log: each line of a tool's result that is a whole closing
// line (reading.String) or a cold read's (readTitle). What the
// builder says, and a file it reads that quotes one, are not counted.
func reviewCost(log string) float64 {
	data, _ := os.ReadFile(log)
	var sum float64
	for line := range strings.Lines(string(data)) {
		var e struct {
			Type    string `json:"type"`
			Message struct {
				Content []struct {
					Content json.RawMessage `json:"content"` // a string, or text blocks
				} `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal([]byte(line), &e) != nil || e.Type != "user" { // a tool's result comes back as the user's
			continue
		}
		for _, c := range e.Message.Content {
			for _, m := range reviewLine.FindAllStringSubmatch(toolText(c.Content), -1) {
				c, _ := strconv.ParseFloat(m[1]+m[2], 64) // one of the two is empty
				sum += c
			}
		}
	}
	return sum
}

var reviewLine = regexp.MustCompile(`(?m)^(?:review: \$([0-9]+\.[0-9]{2}) \S+, \S+: [0-9]+ findings|cold read: \$([0-9]+\.[0-9]{2}), \S+: .*)$`)

// headless runs argv, a claude -p that prints stream-json, with prompt on
// stdin, its output to log as it arrives and what it says narrated to out,
// and returns what narrate read and why it failed: context.DeadlineExceeded
// when it ran past ctx's deadline and was stopped.
func headless(ctx context.Context, dir string, argv []string, prompt string, log, out io.Writer) (took, result string, cost float64, err error) {
	err = spawn(ctx, dir, argv, prompt, log, func(stream io.Reader) { took, result, cost = narrate(stream, out) })
	return took, result, cost, err
}

// spawn runs argv in dir with in on its stdin, logs its output and hands its
// stdout to read, which reads to its end. The error is
// context.DeadlineExceeded when ctx's time ran out.
func spawn(ctx context.Context, dir string, argv []string, in string, log io.Writer, read func(io.Reader)) error {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...) //nolint:gosec // argv is built by sdlc from its own builder command
	cmd.Dir = dir                                         // "" is this checkout
	cmd.Env = append(os.Environ(),
		"SDLC_HEADLESS=1", // its banner stays quiet; no one reads it
		// claude -p stops background tasks 10 minutes after the last turn, which killed
		// rypz.7's ship mid-review. At 0 only the sweep's limits end a builder. One they
		// stop behind a hung task after it shipped is kept like any stop; its PR stays open.
		"CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS=0",
	)
	// It runs in its own process group, so at the limit the tools it started
	// are asked to end with it, and after WaitDelay stop waiting for them.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = 10 * time.Second
	stream, w := io.Pipe()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(in), io.MultiWriter(log, w), log
	said := make(chan struct{})
	go func() { read(stream); close(said) }()
	err := cmd.Run()
	if ctx.Err() != nil && cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) // nothing of a stopped claude may go on editing the checkout
	}
	_ = w.Close()
	<-said
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		err = context.DeadlineExceeded
	}
	return err
}

// built runs the builder on b in dir and says what came of it, the number of
// the PR it shipped, and whether it did.
func (s Sweep) built(ctx context.Context, out io.Writer, dir string, b bead) (string, int, bool) {
	stops, counted := stopNotes(ctx, b.ID)
	last := ""
	if len(stops) > 0 {
		last = stops[len(stops)-1]
	}
	fail, took := s.runBuilder(ctx, out, dir, b.ID, buildPrompt(b, last, termsPrompt(projectTerms(ctx, s.vault))))
	if why := stopOf(fail); why != "" {
		// the sweep's end cuts only the time limit short
		return fail + "; " + keep(ctx, dir, b, why, counted, why == atLimit && s.Minutes < s.full), 0, false
	}
	if fail != "" {
		return fail, 0, false
	}
	prs, _ := openPRs(ctx)
	if p := prFor(prs, b.ID); p != nil {
		return fmt.Sprintf("shipped as #%d", p.Number) + took, p.Number, true
	}
	// shipped from another repo, the PR is that repo's to review and merge
	elsewhere, _ := elsewherePRs(ctx)
	if p := prFor(elsewhere, b.ID); p != nil {
		return "shipped as " + p.ref() + took, 0, true
	}
	return "no PR opened, see " + sweepLog(b.ID) + took, 0, false
}

// atLimit starts what runBuilder says of a builder past s.Minutes, and each
// note keep leaves on its bead.
const atLimit = "stopped at the time limit"

// wentSilent starts what runBuilder says of a builder that printed nothing
// for s.Silence, and each note keep leaves on its bead.
const wentSilent = "stopped when it went silent"

// stopOf is the limit that stopped a builder whose runBuilder said fail, or
// "" for none.
func stopOf(fail string) string {
	for _, why := range []string{atLimit, wentSilent} {
		if strings.HasPrefix(fail, why) {
			return why
		}
	}
	return ""
}

// stoppedTwice labels a bead whose builders a limit stopped twice: a
// sweep builds it no more, and leaves it to a session (sdlc-4w9t).
const stoppedTwice = "stopped-twice"

// stopNotes is the notes keep left on bead id, oldest first, and how many
// of them count toward stoppedTwice; none when bd cannot say.
func stopNotes(ctx context.Context, id string) (notes []string, counted int) {
	var cs []comment
	_ = bdJSON(ctx, &cs, "comments", id) // none read is a first build
	for _, c := range cs {
		why := stopOf(c.Text)
		if why != "" {
			notes = append(notes, c.Text)
		}
		if strings.HasPrefix(c.Text, why+", ") && strings.Contains(c.Text, " of 2: ") {
			counted++
		}
	}
	return notes, counted
}

// keep saves the work of b's builder, which the limit why stopped in dir,
// for the next one to go on from: its changes as a wip commit on b's
// branch, made when the builder had not started it, and a note on b of the
// files the branch changes and what the builder last said, which
// buildPrompt tells the next builder. b goes back to open for that one;
// after stops earlier stops, the second labels it stoppedTwice. A builder
// cut short, given only what was left of the sweep, never had the full
// limit, so its stop does not count. It returns what the sweep's line says
// of it. Work it could not commit is noted so, and the stop counts;
// changed files it leaves stop the sweep.
func keep(ctx context.Context, dir string, b bead, why string, stops int, short bool) string {
	ctx = context.WithoutCancel(ctx) // a sweep stopped at its own end still keeps the work
	git := func(args ...string) (string, error) {
		return command(ctx, "git", append([]string{"-C", dir}, args...)...)
	}
	err := commitStopped(ctx, dir, branchName(b), "wip: "+b.ID+" "+why, false)
	did := "it changed nothing"
	if err != nil {
		did = "its work not kept: " + firstLine(err.Error(), 199)
	} else if on, _ := git("branch", "--show-current"); on != "" {
		if files, _ := git("diff", "--name-only", "refs/remotes/origin/main...HEAD"); files != "" {
			did = "it changed " + strings.ReplaceAll(files, "\n", ", ") + ", kept on " + on
		}
	}
	note := fmt.Sprintf("%s, %d of 2: %s.", why, stops+1, did)
	if short {
		note = why + " the sweep had left, so not counted: " + did + "."
	}
	if said := lastSaid(sweepLog(b.ID)); said != "" {
		note += " It last said: " + said
	}
	open, line := []string{pluginUpdate, b.ID, "--status", "open", "--assignee", ""}, did
	if stops > 0 && !short {
		open = append(open, "--add-label", stoppedTwice)
		line += "; stopped twice, so a session builds it"
	}
	if _, err := command(ctx, "bd", "comments", "add", b.ID, note); err != nil {
		return line + "; not noted: " + err.Error()
	}
	if _, err := command(ctx, "bd", open...); err != nil {
		return line + "; not reopened: " + err.Error()
	}
	return line
}

// fixStops is how many wip commits builders fixing a PR a limit stopped left
// on the branch in dir, and whether its last commit is one.
func fixStops(ctx context.Context, dir string) (stops int, onTop bool) {
	subjects, _ := command(ctx, "git", "-C", dir, "log", "--format=%s", "refs/remotes/origin/main..HEAD")
	for i, subject := range strings.Split(subjects, "\n") {
		if strings.HasPrefix(subject, "wip: PR #") {
			stops++
			onTop = onTop || i == 0
		}
	}
	return stops, onTop
}

// commitStopped commits what a builder a limit stopped left in dir,
// new files too, with msg, on branch when it was on none. A rebase, merge or
// cherry-pick it left running is aborted first: what it had resolved was
// not pushed, and committing would keep its conflict markers or be refused.
// always commits with nothing left too: a fix stopped after its own commit
// still counts, and its next builder is told. ctx must outlive the sweep.
func commitStopped(ctx context.Context, dir, branch, msg string, always bool) error {
	git := func(args ...string) (string, error) {
		return command(ctx, "git", append([]string{"-C", dir}, args...)...)
	}
	for _, op := range []string{"rebase", "merge", "cherry-pick"} {
		_, _ = git(op, "--abort") // none running is git's error
	}
	if _, err := git("add", "-A"); err != nil || !always && !leftChanges(ctx, dir) {
		return err
	}
	if on, _ := git("branch", "--show-current"); on == "" {
		if _, err := git("switch", "-q", "-c", branch); err != nil {
			return err
		}
	}
	_, err := git("commit", "-q", "--no-verify", "--allow-empty", "-m", msg)
	return err
}

// lastSaid is the last thing the builder whose log is at path said, cut to
// one line.
func lastSaid(path string) string {
	data, _ := os.ReadFile(path)
	said := ""
	for line := range strings.Lines(string(data)) {
		var e event
		if json.Unmarshal([]byte(line), &e) != nil || e.Type != "assistant" {
			continue
		}
		for _, c := range e.Message.Content {
			if l := firstLine(c.Text, 199); c.Type == "text" && l != "" {
				said = l
			}
		}
	}
	return said
}

// checkPrompt is what a checker is told: one epic whose beads have all
// closed, judged against its goal by a session that built none of it
// (SPEC.md R2, Learn).
func checkPrompt(e bead) string {
	return "Check epic " + e.ID + " (" + e.Title + ") against its goal: every bead of it has closed. You built none of it. No one is watching, so ask no questions. Edit no code.\n" +
		"1. Read it: bd show " + e.ID + "; its beads: bd list --parent " + e.ID + " --all; the PRs that merged them: gh pr list --state merged --search " + e.ID + "; and the code they changed.\n" +
		"2. Judge each acceptance criterion, and the North Star measure it names, met or not, each with its proof: a test, a command's output or a line of code. Take proof from what CI and the merged PRs recorded; run no test suite and measure nothing yourself: a figure they did not record is a gap, filed as in step 3 (dk, 2026-11-03: a full suite runs once for a batch of changes, not for one check).\n" +
		"3. For each criterion not met, file a bead for the gap with /sdlc:task: bd create \"…\" --parent " + e.ID + ". For a criterion only dk can judge, such as what he sees or feels, file one whose title asks him the question: bd create \"…\" --parent " + e.ID + " --labels needs-dk.\n" +
		"4. If every criterion is met: when SPEC.md does not hold the epic's requirements yet, open them as a PR to SPEC.md, worded as the epic words them, written and opened with /sdlc:ship; then close it: bd close " + e.ID + ".\n" +
		"Leave no uncommitted changes."
}

// checked runs a checker on epic e in dir and says what it decided, read back
// from bd: closed, the gaps it filed, or the question it holds for dk; and
// the number of the SPEC.md PR it opened, if it did.
func (s Sweep) checked(ctx context.Context, out io.Writer, dir string, e bead) (string, int, bool) {
	fail, took := s.runBuilder(ctx, out, dir, e.ID+"-check", checkPrompt(e))
	if fail != "" {
		return fail, 0, false
	}
	all, err := allBeads(ctx)
	if err != nil {
		return "checked, but not read back: " + err.Error(), 0, false
	}
	said, ok := checkSaid(e.ID, all)
	n := 0
	prs, _ := openPRs(ctx)
	if ep := prFor(prs, e.ID); ep != nil {
		n = ep.Number
		said += fmt.Sprintf("; its Spec opened as #%d", n)
	}
	return said + took, n, ok
}

// checkSaid is what a check of epic id decided, from bd's beads after it:
// closed, the open beads under it as gaps filed or questions for dk, or
// that it did neither.
func checkSaid(id string, all []bead) (string, bool) {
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
	if len(said) == 0 {
		return "checked, but neither closed nor filed a bead, see " + sweepLog(id+"-check"), false
	}
	return strings.Join(said, "; "), true
}

func sweepLog(name string) string {
	return filepath.Join(stateDir(), "sweep", name+".log")
}

// fixRounds is how often a sweep has the builder answer a PR's findings
// before it leaves the PR for dk (dk, 2026-10-03, nug 6428044cb5c6).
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
	for _, n := range append(benchNotices(p, time.Now()), benchSilences(p, time.Now())...) {
		bench[n.name] = true
		headSb1279.WriteString(n.name + " benched until " + n.until + "; ")
	}
	head += headSb1279.String()
	// said is the PR's line and its entry in the status
	said := func(outcome, why string) (string, item) {
		return head + why, item{Kind: "pr", ID: n, Title: p.Title, Outcome: outcome, Why: why, PR: p.Number}
	}
	do, b, why := sweepStep(p, threads, bench)
	for updated := false; do == "fix" || do == "update"; {
		switch {
		case do == "update" && updated: // main moved again while its CI ran
			return said("waiting", "brought up to main; its CI runs again")
		case do == "update":
			if err := write(out, head+"bringing it up to main and waiting for its CI\n"); err != nil {
				return said("failed", err.Error())
			}
			if _, err := command(ctx, "gh", "pr", "update-branch", n); err != nil {
				return said("failed", "not brought up to main: "+err.Error())
			}
			watchChecks(ctx, n) // the read below says what CI said
			updated = true
		case rounds[p.Number] >= fixRounds:
			return said("left", fmt.Sprintf("left for dk after %d rounds of fixes: %s", fixRounds, why))
		default:
			doing, _ := fixPrompt(p)
			if err := write(out, head+doing+"\n"); err != nil {
				return said("failed", err.Error())
			}
			if fail := s.fix(ctx, out, p); fail == errLeft.Error() {
				return said("left", "stopped: "+fail)
			} else if fail != "" {
				return said("left", "left for dk: "+fail)
			}
			rounds[p.Number]++
		}
		if p, threads, err = readPR(ctx, n); err != nil {
			return said("failed", "not read: "+err.Error())
		}
		do, b, why = sweepStep(p, threads, bench)
	}
	switch do {
	case "merge":
		if held := heldLocally(ctx, p); held != "" {
			return said("left", "left for dk: "+held)
		}
		if _, err := land(ctx, p); err != nil {
			return said("failed", "not merged: "+err.Error())
		}
		return said("merged", "merged")
	case "ask":
		if b.name == claude.name {
			line, cost := claudeReviewAt(ctx, p)
			s.status.spend(cost)
			return said("waiting", strings.ReplaceAll(strings.TrimSpace(line), "\n", "; "))
		}
		if _, err := command(ctx, "gh", b.askArgs(n)...); err != nil {
			return said("failed", "not asked: "+err.Error())
		}
		return said("waiting", "asked "+b.name+": "+p.weight())
	case "wait":
		return said("waiting", "waiting: "+why)
	case "skip":
		return said("skipped", "skipped: "+why)
	}
	return said("left", "left for dk: "+why)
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
// failing CI and answers a bot's findings before dk sees the PR; a PR dk
// reviews alone (R16) is never fixed.
func sweepStep(p pr, threads []thread, benched map[string]bool) (do string, b bot, why string) {
	w, b, why := waitsOn(p, threads, benched)
	if do = waitRules[w].sweep; do == "fix" && p.level() == "high" && reviewer(p, nil) == "" {
		do = "dk"
	}
	return do, b, why
}

// progress is what a running sweep is doing and has done, for the /glance
// pane (sdlc-v0s.1). It is rewritten at each line the sweep prints and
// stays after the sweep, with Ended set. Each repo has its own file
// (sweepStatus), so one repo's sweep never hides another's.
type progress struct {
	PID     int     `json:"pid"`               // a dead pid with no Ended is a sweep that died
	Repo    string  `json:"repo"`              // the main root of the checkout
	Common  string  `json:"common"`            // the repo's common dir: a watch reads only its own repo's sweep
	Session string  `json:"session,omitempty"` // the session that started it, whose watch counts the steps it took as told
	Ends    string  `json:"ends,omitempty"`    // RFC 3339: when it starts no more beads; unset until build starts (sdlc-v0s.2)
	Doing   *item   `json:"doing"`
	Done    []item  `json:"done"`
	Spent   float64 `json:"spent"` // the finished builders' cost; one that cannot say adds 0
	Ended   *string `json:"ended"` // the closing line, as the sweep prints it
	// what the sweep must not do again, which a hand-on carries over: each
	// PR's rounds of fixes, and the beads it has tried
	Rounds map[int]int     `json:"rounds,omitempty"`
	Tried  map[string]bool `json:"tried,omitempty"`
}

// item is a PR or bead the sweep is on, with when it started, or is done
// with, with its outcome: merged, shipped, checked, waiting, left or failed.
type item struct {
	Kind    string `json:"kind"` // bead or pr
	ID      string `json:"id"`
	Title   string `json:"title"`
	Since   string `json:"since,omitempty"`
	Outcome string `json:"outcome,omitempty"`
	Why     string `json:"why,omitempty"`
	PR      int    `json:"pr,omitempty"`
}

// sweepStatus is the status file of the sweep in the repo whose common git
// dir is common (`git rev-parse --path-format=absolute --git-common-dir`):
// sweep/<common with each "/" a "%">.json beside the logs. sdlc watch and
// glance (plugins/glance/hooks/pane.tsx) build the same name.
func sweepStatus(common string) string {
	return filepath.Join(filepath.Dir(sweepLog("")), strings.ReplaceAll(common, "/", "%")+".json")
}

// newProgress starts the sweep's status file. A sweep handed on (handOn)
// is the same process, its file not ended, and keeps what it has done,
// spent, fixed and tried.
func newProgress(ctx context.Context) *progress {
	common, _ := commonDir(ctx)
	p := &progress{PID: os.Getpid(), Repo: filepath.Dir(common), Common: common, Session: session(nil), Done: []item{}, Rounds: map[int]int{}, Tried: map[string]bool{}}
	var was progress
	if readJSON(sweepStatus(common), &was) == nil && was.PID == p.PID && was.Ended == nil {
		p.Done, p.Spent = append(p.Done, was.Done...), was.Spent
		maps.Copy(p.Rounds, was.Rounds)
		maps.Copy(p.Tried, was.Tried)
	}
	p.save()
	return p
}

func (p *progress) ends(t time.Time) { p.Ends = t.Format(time.RFC3339); p.save() }

func (p *progress) doing(kind, id, title string) {
	p.Doing = &item{Kind: kind, ID: id, Title: title, Since: time.Now().Format(time.RFC3339)}
	p.save()
}

func (p *progress) done(d item) { p.Doing, p.Done = nil, append(p.Done, d); p.save() }

func (p *progress) spend(cost float64) { p.Spent += cost; p.save() }

func (p *progress) end(why string) { p.Doing, p.Ended = nil, &why; p.save() }

// save writes the file whole, to a temporary file renamed over it, so a
// reader never sees half of it. A file it cannot write does not stop the
// sweep: only the pane reads it.
func (p *progress) save() {
	path := sweepStatus(p.Common)
	data, merr := json.Marshal(p)
	if merr != nil {
		return // the pane keeps the last status it could read
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	if os.WriteFile(path+".tmp", data, 0o600) == nil {
		_ = os.Rename(path+".tmp", path)
	}
}

// checksWait is how long watchChecks waits for GitHub to show a check on a
// PR's new head.
var checksWait = 2 * time.Minute

// watchChecks waits for PR n's CI to finish. Right after a push GitHub may
// show no check yet, and gh then exits at once, so it asks again until a
// check shows or checksWait passes. Once checks show, the watch runs as
// long as CI does.
func watchChecks(ctx context.Context, n string) {
	stop := time.Now().Add(checksWait)
	for {
		_, err := command(ctx, "gh", "pr", "checks", n, "--watch")
		//nolint:gocritic // gh reports no checks only as text; it has no typed error
		if err == nil || !strings.Contains(err.Error(), "no checks reported") || time.Now().After(stop) {
			return // the read after says what CI said
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}
