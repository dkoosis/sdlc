package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Watch parks until a session has something to act on: an open PR's step
// changes, or the repo's sweep ends. It then prints what changed on stderr,
// one line each, and exits 2, which wakes an idle session from a background
// Stop hook (epic sdlc-dsv). It reads gh and the sweep's status file and
// takes no step and writes nothing to GitHub: no merge, no ask, no
// rating, no bd write, no vendor call.
type Watch struct {
	Every time.Duration `default:"90s" help:"How often it reads the open PRs through gh; it reads the sweep's status file every 5s, or as often as this when that is sooner."`
	For   time.Duration `name:"for" default:"7h59m" help:"How long it watches before it exits 0 with nothing to say; under the Stop hook's 8-hour timeout, as a hook killed at its timeout wakes no one."`
}

// Validate refuses a watch that would never read anything: a tick of zero
// or less never comes.
func (w Watch) Validate() error {
	if w.Every <= 0 || w.For <= 0 {
		return errors.New("--every and --for must be more than 0")
	}
	return nil
}

// statusEvery is how often a watch reads the sweep's status file and
// checks its parent.
const statusEvery = 5 * time.Second

// run watches the repo the working directory is in, for the session the
// Stop hook's input, in, names, and is the exit code: 2 with lines on out,
// else 0. Never 1: a hook's exit 1 shows dk a hook error, and a watch that
// cannot read gh has nothing to say; the next Stop starts another. Outside
// an sdlc session (sdlcSession) it exits at once: a headless claude has no
// one to wake, and would wait for the hook and be woken by it, up to nine
// times.
func (w Watch) run(ctx context.Context, in io.Reader, out io.Writer) int {
	if !sdlcSession(ctx) {
		return 0
	}
	common, err := commonDir(ctx)
	if err != nil {
		return 0
	}
	// a newer watch's SIGTERM ends this one quietly, unless it has lines
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGTERM)
	defer stop()
	// one watch per session in each repo: a newer one replaces only its own
	id := session(in)
	key := filepath.Join(common, id)
	lock, ok := watchLock(key)
	if !ok {
		return 0
	}
	defer func() { _ = lock.Close() }()
	lines := watch(ctx, watcher{
		every:   w.Every,
		status:  min(statusEvery, w.Every),
		until:   time.Now().Add(w.For),
		open:    func(ctx context.Context) ([]int, error) { return ownPRs(ctx, key) },
		step:    prStepOf,
		sweep:   func() *progress { return readSweep(common) },
		parent:  os.Getppid,
		session: id,
	})
	if len(lines) == 0 {
		return 0
	}
	_ = write(out, strings.Join(lines, "\n")+"\n")
	return 2
}

// watcher is what a watch reads, so a test can stand in for gh, the status
// file and the parent.
type watcher struct {
	every, status time.Duration
	until         time.Time
	open          func(context.Context) ([]int, error)
	step          func(context.Context, int) (prStep, error)
	sweep         func() *progress // this repo's sweep, or nil
	parent        func() int
	session       string // the sweep whose end wakes it is the one this session started
}

// watch is the lines to wake the session with, or none: at until, when a
// gh call fails, or when its parent is gone (Claude Code has exited, and
// the watch is handed to launchd or init). It compares what each PR open at
// the start is to have done (do) with what it was then, not why, whose
// text can change with nothing to do: a hung check's hours count up. It
// compares the sweep with how it stood then, if this session started it.
// While any sweep of this repo runs, PRs are not compared: the sweep is
// taking their steps, and its end wakes the session that started it.
func watch(ctx context.Context, w watcher) []string {
	ctx, cancel := context.WithDeadline(ctx, w.until)
	defer cancel()
	ppid := w.parent()
	nums, err := w.open(ctx)
	if err != nil {
		return nil
	}
	start := map[int]prStep{}
	for _, n := range nums {
		if start[n], err = w.step(ctx, n); err != nil {
			return nil
		}
	}
	slices.Sort(nums)
	before := w.sweep()
	prTick, statusTick := time.Tick(w.every), time.Tick(w.status)
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-statusTick:
			if w.parent() != ppid {
				return nil
			}
			if s := w.sweep(); ended(before, s) && s.Session == w.session {
				return sweepLines(s)
			}
		case <-prTick:
			// a sweep that ended since the last status read wakes with its
			// lines, not with a PR it changed
			if s := w.sweep(); ended(before, s) && s.Session == w.session {
				return sweepLines(s)
			} else if running(s) {
				continue
			}
			var lines []string
			for _, n := range nums {
				now, err := w.step(ctx, n)
				if err != nil {
					return nil
				}
				if now.do != start[n].do {
					lines = append(lines, now.line(n))
				}
			}
			if len(lines) > 0 {
				return lines
			}
		}
	}
}

// prStep is the step sweepStep gives a PR, with its title; a merged or
// closed PR's do is merged or closed.
type prStep struct{ title, do, why string }

// line is the PR's line in a wake: "#5 feat: x: dk: CI is failing: …".
func (s prStep) line(n int) string {
	line := fmt.Sprintf("#%d %s: %s", n, s.title, s.do)
	if s.why != "" {
		line += ": " + s.why
	}
	return line
}

// watchedPRs is the numbers of the repo's open PRs, drafts left out: the
// PRs a watch and a sweep take.
func watchedPRs(ctx context.Context) ([]int, error) {
	var open []pr
	if err := ghJSON(ctx, &open, "pr", "list", "--state", "open", "--limit", "1000", "--json", "number,isDraft"); err != nil {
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

// ownPRs is the open PRs of watchedPRs that the session whose watch key is
// key shipped (ownPR): a PR another session shipped wakes that one, not
// this.
func ownPRs(ctx context.Context, key string) ([]int, error) {
	nums, err := watchedPRs(ctx)
	if err != nil {
		return nil, err
	}
	b, _ := os.ReadFile(watchPath(key, ".prs"))
	own := strings.Fields(string(b))
	return slices.DeleteFunc(nums, func(n int) bool { return !slices.Contains(own, strconv.Itoa(n)) }), nil
}

// ownPR records PR n as shipped by this session in this repo, for its
// watch to wake it on (ownPRs). A record that cannot be written leaves the
// session unwoken for n, not the ship failed.
func ownPR(ctx context.Context, n int) {
	common, err := commonDir(ctx)
	if err != nil {
		return
	}
	path := watchPath(filepath.Join(common, session(nil)), ".prs")
	if os.MkdirAll(filepath.Dir(path), 0o755) != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	_, _ = fmt.Fprintln(f, n)
	_ = f.Close()
}

// watchPath is the file under the state directory for watch key key, a
// repo's git common dir and a session, ending in ext.
func watchPath(key, ext string) string {
	return filepath.Join(stateDir(), "watch", strings.ReplaceAll(strings.Trim(key, "/"), "/", "-")+ext)
}

// prStepOf reads PR n as merge does, but rating nothing (peekPR), and is
// the step a sweep would give it, with the bench as last written: a watch
// benches no one.
func prStepOf(ctx context.Context, n int) (prStep, error) {
	p, threads, err := peekPR(ctx, strconv.Itoa(n))
	if err != nil {
		return prStep{}, err
	}
	if p.State == "MERGED" || p.State == "CLOSED" {
		return prStep{title: p.Title, do: strings.ToLower(p.State)}, nil
	}
	do, _, why := sweepStep(p, threads, benched(time.Now()))
	return prStep{title: p.Title, do: do, why: why}, nil
}

// readSweep is the status file of the sweep of the repo whose common git
// dir is common; a missing or half-written file is none.
func readSweep(common string) *progress {
	var p progress
	if readJSON(sweepStatus(common), &p) != nil || p.Common != common {
		return nil
	}
	return &p
}

// ended reports whether now is a sweep that has ended since before was read.
func ended(before, now *progress) bool {
	if now == nil || now.Ended == nil {
		return false
	}
	return before == nil || before.Ended == nil || before.PID != now.PID || *before.Ended != *now.Ended
}

// running reports whether s is a sweep still at work: not ended, its pid alive.
func running(s *progress) bool {
	return s != nil && s.Ended == nil && alive(s.PID)
}

// sweepLines is an ended sweep's closing line, then each PR and bead it
// did, with its outcome and why.
func sweepLines(s *progress) []string {
	lines := make([]string, 1, 1+len(s.Done))
	lines[0] = "sweep ended: " + *s.Ended
	for _, d := range s.Done {
		id := d.ID
		if d.Kind == "pr" {
			id = "#" + id
		}
		said := d.Outcome
		switch {
		case d.Why != "" && strings.HasPrefix(d.Why, d.Outcome):
			said = d.Why // "left for dk: …", not "left: left for dk: …"
		case d.Why != "":
			said += ": " + d.Why
		case d.Kind == kindBead && d.PR != 0:
			said += fmt.Sprintf(" as #%d", d.PR)
		}
		lines = append(lines, id+" "+d.Title+": "+said)
	}
	return lines
}

// alive reports whether process pid runs (or runs as another user).
func alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// lockWait is how long a watch waits for the watch it replaces to let go.
var lockWait = 5 * time.Second

// watchLock takes the watch lock for key, a repo's git common dir and a
// session: a file under the state directory holding the watcher's pid. It
// is the open file, which holds it until closed, and whether it was taken. The pid is a beacon for anyone looking;
// the lock is an flock, which the kernel lets go when the watcher dies, so
// a dead watcher's file is taken over and no two watchers can both take it.
// A live watcher is sent SIGTERM and replaced: it read the open PRs and
// their steps at an earlier turn's end, so it misses a PR opened since and
// would wake the session with a step the session took itself.
func watchLock(key string) (*os.File, bool) {
	path := watchPath(key, ".pid")
	if os.MkdirAll(filepath.Dir(path), 0o755) != nil {
		return nil, false
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return nil, false
	}
	take := func() bool { return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil }
	if !take() {
		b, _ := os.ReadFile(path)
		if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && pid != os.Getpid() {
			_ = syscall.Kill(pid, syscall.SIGTERM)
		}
		for until := time.Now().Add(lockWait); !take(); time.Sleep(50 * time.Millisecond) {
			if time.Now().After(until) {
				_ = f.Close()
				return nil, false
			}
		}
	}
	if f.Truncate(0) != nil {
		_ = f.Close()
		return nil, false
	}
	if _, err := f.WriteAt([]byte(strconv.Itoa(os.Getpid())+"\n"), 0); err != nil {
		_ = f.Close()
		return nil, false
	}
	return f, true
}

const kindBead = "bead"
