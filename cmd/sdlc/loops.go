package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// The loop check stops the loops an agent left sleeping on this machine
// (sdlc-6oce.8): each that waits on a process already gone, belongs to a
// Claude session that ended, or repeats a newer loop's command. It reads ps,
// so a misread must never kill a live job: it stops nothing it cannot read.

// loopHost is how the check reaches the machine, so a test runs it over a
// fixture process table and touches no real process.
type loopHost struct {
	ps      func(ctx context.Context) (string, error)          // the table: pid, ppid, lstart, command
	started func(ctx context.Context, pid int) (string, error) // one process's lstart, read again just before its stop
	alive   func(pid int) bool                                 // whether kill -0 finds it
	term    func(pid int) error                                // SIGTERM
	now     func() time.Time
}

// realLoopHost reads the real process table and signals real processes.
func realLoopHost() loopHost {
	return loopHost{
		ps: func(ctx context.Context) (string, error) {
			return commandRaw(ctx, "ps", "-Awwo", "pid,ppid,lstart,command")
		},
		started: func(ctx context.Context, pid int) (string, error) {
			return command(ctx, "ps", "-o", "lstart=", "-p", strconv.Itoa(pid))
		},
		alive: alive,
		term:  func(pid int) error { return syscall.Kill(pid, syscall.SIGTERM) },
		now:   time.Now,
	}
}

// commandRaw is command with its output untrimmed, so a table keeps its first column.
func commandRaw(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return string(out), nil
}

// proc is one row of the process table.
type proc struct {
	pid, ppid int
	start     string // ps's lstart, as printed
	at        time.Time
	cmd       string
}

const lstartLayout = "Mon Jan 2 15:04:05 2006"

// parseProcs reads ps's table, header first. A row it cannot read stops the
// whole parse, naming the row, so the check stops nothing on a guess.
func parseProcs(table string) ([]proc, error) {
	var procs []proc
	for line := range strings.Lines(table) {
		line = strings.TrimRight(line, "\r\n")
		if strings.TrimSpace(line) == "" || strings.HasPrefix(strings.TrimSpace(line), "PID ") {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 8 {
			return nil, fmt.Errorf("a row it could not read: %q", line)
		}
		pid, err1 := strconv.Atoi(f[0])
		ppid, err2 := strconv.Atoi(f[1])
		start := strings.Join(f[2:7], " ")
		at, err3 := time.Parse(lstartLayout, start)
		if err1 != nil || err2 != nil || err3 != nil || pid <= 0 {
			return nil, fmt.Errorf("a row it could not read: %q", line)
		}
		rest := line
		for range 7 { // past the seven fields before the command
			rest = strings.TrimLeft(rest, " \t")
			_, rest, _ = strings.Cut(rest, " ")
		}
		procs = append(procs, proc{pid: pid, ppid: ppid, start: start, at: at, cmd: strings.TrimSpace(rest)})
	}
	return procs, nil
}

var (
	evalText   = regexp.MustCompile(`eval '(.*)'`)
	loopSleep  = regexp.MustCompile(`\b(?:for|while|until)\b.*;\s*do\b.*\bsleep\b|\b(?:while|until)\s+sleep\b`)
	longSleep  = regexp.MustCompile(`\bsleep\s+(\d+)`)
	tailFollow = regexp.MustCompile(`\btail\s+(?:-\w+\s+)*-[a-zA-Z]*[fF]\b`)
	seqBounds  = regexp.MustCompile(`\$\(\s*seq [^)]*\)`)
	pidTarget  = regexp.MustCompile(`\b(?:kill -0|wait|ps -p)\s+(\d+)`)
	prTarget   = regexp.MustCompile(`\bgh pr (?:checks|view|status)\s+#?(\d+)`)
	tailFile   = regexp.MustCompile(`\btail\s+(?:-\S+\s+)*(\S+)`)
	pathTarget = regexp.MustCompile(`(?:^|\s)((?:~|/)[^\s;&|<>'"]+)`)
)

// loopText is the command an agent's Bash call ran, from inside the eval
// quotes of Claude Code's wrapper, or "" when the process is not one of
// those wrappers: a shell the agent started, with its shell snapshot.
func loopText(cmd string) string {
	first, _, _ := strings.Cut(cmd, " ")
	switch filepath.Base(first) {
	case "bash", "sh", "zsh":
	default:
		return ""
	}
	if !strings.Contains(cmd, "shell-snapshots/") {
		return ""
	}
	if m := evalText.FindStringSubmatch(cmd); m != nil {
		return m[1]
	}
	return ""
}

// isLoop reports whether text waits: sleep inside for, while or until; a
// tail -f; or a sleep of more than a minute. A builder, sdlc ship and make
// check are none of these.
func isLoop(text string) bool {
	if loopSleep.MatchString(text) || tailFollow.MatchString(text) {
		return true
	}
	for _, m := range longSleep.FindAllStringSubmatch(text, -1) {
		if n, _ := strconv.Atoi(m[1]); n > 60 {
			return true
		}
	}
	return false
}

// target is what a loop waits on, in a few words: a pid, a file or a PR's
// checks; the start of its command when it names none.
func target(text string) string {
	switch {
	case pidTarget.MatchString(text):
		return "pid " + pidTarget.FindStringSubmatch(text)[1]
	case prTarget.MatchString(text):
		return "the checks of PR #" + prTarget.FindStringSubmatch(text)[1]
	case tailFollow.MatchString(text) && tailFile.MatchString(text):
		return tailFile.FindStringSubmatch(text)[1]
	case pathTarget.MatchString(text):
		return pathTarget.FindStringSubmatch(text)[1]
	}
	return "`" + clip(strings.Join(strings.Fields(text), " "), 40) + "`"
}

// watchedPID is the pid a loop's command names to wait on, or 0.
func watchedPID(text string) int {
	if m := pidTarget.FindStringSubmatch(text); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	return 0
}

// sameLoop is text as two loops compare: the $(seq …) bounds stripped and
// the spacing collapsed.
func sameLoop(text string) string {
	return strings.Join(strings.Fields(seqBounds.ReplaceAllString(text, "")), " ")
}

// sameKey is what makes two loops repeat each other: one session's, and one
// command. Two sessions may run the same text on different files.
func sameKey(p proc, text string) string { return strconv.Itoa(p.ppid) + " " + sameLoop(text) }

// strayLoop is one loop to stop, and the line that says why.
type strayLoop struct {
	p    proc
	kids []int // its pipeline's subshells, stopped with it
	line string
}

// loopsRun is what one check found.
type loopsRun struct {
	running, stopped int
	read             bool // the table was read, so the counts are true
}

// loops is the loop check: it finds each loop an agent left, stops the stray
// ones with SIGTERM and says what it did, one line a stop. Any failure to
// read the machine stops nothing and says why. With --dry-run it stops none.
func (h Health) loops(ctx context.Context, out io.Writer, host loopHost) (loopsRun, error) {
	table, err := host.ps(ctx)
	if err != nil {
		return loopsRun{}, write(out, fmt.Sprintf("No loops stopped: ps failed: %v.\n", err))
	}
	procs, err := parseProcs(table)
	if err != nil {
		return loopsRun{}, write(out, fmt.Sprintf("No loops stopped: ps gave %v.\n", err))
	}
	byPID := map[int]proc{}
	for _, p := range procs {
		byPID[p.pid] = p
	}
	type loop struct {
		p    proc
		text string
	}
	var loops []loop
	forked := map[int][]int{} // a loop's pid, and the subshells its pipeline forked
	for _, p := range procs {
		// a pipeline forks a subshell with the wrapper's argv: only the wrapper is the loop,
		// but its subshell stops with it
		if parent, ok := byPID[p.ppid]; ok && loopText(parent.cmd) != "" && loopText(p.cmd) == loopText(parent.cmd) {
			forked[p.ppid] = append(forked[p.ppid], p.pid)
			continue
		}
		if text := loopText(p.cmd); text != "" && isLoop(text) {
			loops = append(loops, loop{p, text})
		}
	}
	var strays []strayLoop
	var live []loop
	for _, l := range loops {
		what := target(l.text)
		switch parent, hasParent := byPID[l.p.ppid]; {
		case watchedPID(l.text) > 0 && !host.alive(watchedPID(l.text)):
			strays = append(strays, strayLoop{l.p, forked[l.p.pid], "Stopped a loop waiting on " + what + ": that job finished."})
		case l.p.ppid <= 1 || !hasParent || !strings.Contains(strings.ToLower(parent.cmd), "claude"):
			strays = append(strays, strayLoop{l.p, forked[l.p.pid], "Stopped a loop waiting on " + what + ": its session closed."})
		default:
			live = append(live, l)
		}
	}
	// of loops with one command, the newest stays
	newest := map[string]proc{}
	for _, l := range live {
		key := sameKey(l.p, l.text)
		if n, ok := newest[key]; !ok || l.p.at.After(n.at) || (l.p.at.Equal(n.at) && l.p.pid > n.pid) {
			newest[key] = l.p
		}
	}
	running := 0
	for _, l := range live {
		// a command that names no pid, absolute file or PR may name a file relative to
		// its own worktree, so it is never read as another loop's duplicate
		if newest[sameKey(l.p, l.text)].pid == l.p.pid || strings.HasPrefix(target(l.text), "`") {
			running++
			continue
		}
		strays = append(strays, strayLoop{l.p, forked[l.p.pid], "Stopped a duplicate loop waiting on " + target(l.text) + "."})
	}
	slices.SortFunc(strays, func(a, b strayLoop) int { return a.p.pid - b.p.pid })
	res := loopsRun{running: running, read: true}
	for _, s := range strays {
		switch now, err := host.started(ctx, s.p.pid); {
		case err != nil:
			continue // it ended by itself since ps was read
		case strings.Join(strings.Fields(now), " ") != s.p.start:
			// the pid was reused since ps was read; it is no longer the loop
			if werr := write(out, fmt.Sprintf("Left pid %d running: its start time is not the one ps read.\n", s.p.pid)); werr != nil {
				return res, werr
			}
			res.running++
			continue
		case h.DryRun:
			if err := write(out, "would: "+s.line+"\n"); err != nil {
				return res, err
			}
			continue
		}
		if err := host.term(s.p.pid); err != nil && !errors.Is(err, syscall.ESRCH) {
			if werr := write(out, fmt.Sprintf("Left pid %d running: %v.\n", s.p.pid, err)); werr != nil {
				return res, werr
			}
			res.running++
			continue
		}
		for _, kid := range s.kids {
			_ = host.term(kid)
		}
		res.stopped++
		if err := write(out, s.line+"\n"); err != nil {
			return res, err
		}
	}
	return res, nil
}

// loopsFile holds the last loop check: "<running><TAB><stopped><TAB><RFC 3339>".
func loopsFile() string { return filepath.Join(stateDir(), "health", "loops.tsv") }

// saveLoops records what the loop check found, for the banner.
func saveLoops(r loopsRun, at time.Time) error {
	return writeLines(loopsFile(), [][]string{{strconv.Itoa(r.running), strconv.Itoa(r.stopped), at.UTC().Format(time.RFC3339)}})
}

// loopsStale is how old the last loop check may be and still show: the check
// runs every 15 minutes, so an older result would be read as now.
const loopsStale = time.Hour

// loopNote is the banner's line on loops, "3 waiting loops running. Health
// stopped 2.", or "" when the last check found none and stopped none, or is
// too old to trust.
func loopNote(now time.Time) string {
	for _, l := range readLines(loopsFile()) {
		if len(l) != 3 {
			continue
		}
		running, err1 := strconv.Atoi(l[0])
		stopped, err2 := strconv.Atoi(l[1])
		at, err3 := time.Parse(time.RFC3339, l[2])
		if err1 != nil || err2 != nil || err3 != nil || now.Sub(at) > loopsStale || running+stopped == 0 {
			return ""
		}
		return fmt.Sprintf("%d waiting loops running. Health stopped %d.", running, stopped)
	}
	return ""
}
