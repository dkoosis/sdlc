package main

import (
	"context"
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
	"syscall"
	"time"
)

// A replay is a measurement too long for a builder's time limit, as
// mnemd's ~40-minute recall replays are: a bead names it on a line of its
// acceptance criteria or description, "Replay: `<command>`". The command
// exits 0 when its reading meets the bead's criteria and non-zero when it
// misses; its last lines are the reading. The builder writes the code and
// ships under its own limit; the sweep then runs the replay on the PR, with
// a limit of its own, posts the reading on the PR, and merges only a PR
// whose head met it (sdlc-e5w7). mn-phvx.4 shipped
// as mnemd #747 before its replay, which then showed precision fall from
// 0.762 to 0.670. The command is the line's first span in backticks, so
// prose after it is read as prose; a line with none names no command, and
// the sweep holds its PR rather than run prose as shell (sdlc-nk2y).
var (
	replayLine = regexp.MustCompile("(?m)^[ \t]*(?:[-*] (?:\\[[ x]\\] )?)?Replay:(.*)$")
	backticked = regexp.MustCompile("`([^`\n]+)`")
)

// replayOf is the replay command bead b names, "" for none. A Replay line
// with no command in backticks is returned as prose, its text.
func replayOf(b bead) (cmd, prose string) {
	for _, text := range []string{b.Acceptance, b.Description} {
		m := replayLine.FindStringSubmatch(text)
		if m == nil {
			continue
		}
		if c := backticked.FindStringSubmatch(m[1]); len(c) == 2 && strings.TrimSpace(c[1]) != "" {
			return strings.TrimSpace(c[1]), ""
		}
		if rest := strings.TrimSpace(m[1]); rest != "" {
			return "", rest
		}
	}
	return "", ""
}

// replayMark is the head of a reading's comment on the PR: the bead, the
// commit it ran on and whether it met the criteria.
var replayMark = regexp.MustCompile(`(?m)^Replay of (\S+) at ([0-9a-f]{7,40}): (met|missed)\b`)

// lastReading is what the newest reading of bead id on p says for p's head:
// "met", "missed", or "" when none was read there, so a reading stands until
// a push moves the head.
func lastReading(p pr, id string) string {
	if p.Head == "" {
		return ""
	}
	for _, c := range slices.Backward(p.Comments) {
		for _, m := range replayMark.FindAllStringSubmatch(c.Body, -1) {
			if m[1] == id && strings.HasPrefix(p.Head, m[2]) {
				return m[3]
			}
		}
	}
	return ""
}

// replayGate says whether p may merge: each bead p closes that names a
// replay has a reading at p's head that met its criteria, read again from
// the PR or run now. It returns what the sweep's line says, and why not when
// p may not, and whether it ran one. A bead it cannot read keeps p from
// merging, as its replay is unknown.
func (s Sweep) replayGate(ctx context.Context, out io.Writer, head string, p pr) (said []string, ran bool, why string) {
	for _, id := range closes(p.Body) {
		b, err := readBead(ctx, id)
		if err != nil {
			return said, ran, "its bead " + id + " not read for a replay: " + err.Error()
		}
		cmd, prose := replayOf(b)
		if prose != "" {
			return said, ran, "the Replay line of " + id + " names no command in backticks, so none ran: " + prose
		}
		if cmd == "" {
			continue
		}
		switch lastReading(p, id) {
		case "met":
			said = append(said, replayMet(p, id))
			continue
		case "missed":
			return said, ran, "the replay of " + id + " missed its criteria at its head; push a fix and the sweep replays it"
		}
		if err := write(out, head+"replaying "+id+", limit "+limitText(s.Replay)+"\n"); err != nil {
			return said, ran, err.Error()
		}
		at, reading, met, err := s.replay(ctx, p, cmd)
		ran = true
		if err != nil {
			return said, ran, "the replay of " + id + " did not run: " + err.Error()
		}
		if p.Head != "" && at != p.Head {
			return said, ran, "the replay of " + id + " ran on " + shortSHA(at) + ", not its head " + shortSHA(p.Head)
		}
		verdict := map[bool]string{true: "met", false: "missed"}[met]
		body := fmt.Sprintf("Replay of %s at %s: %s its criteria\n\n`%s`\n\n```\n%s\n```\n", id, shortSHA(at), verdict, cmd, reading)
		if _, err := command(ctx, "gh", "pr", "comment", strconv.Itoa(p.Number), "--body", body); err != nil {
			return said, ran, "the replay of " + id + " " + verdict + " its criteria, but its reading is not posted: " + err.Error()
		}
		if !met {
			return said, ran, "the replay of " + id + " missed its criteria: " + tail(reading, 1)
		}
		said = append(said, replayMet(p, id))
	}
	return said, ran, ""
}

// replayMet is the sweep's line for a replay of bead id that met its
// criteria at p's head. Its exit says only that the command passed, so when
// p's body leaves a clause other than its Replay line unticked, the line
// says the command exited 0 and names that clause, not "met": mnemd #1310's
// replay exited 0 while the run its clauses asked for had never happened,
// and "met" was relayed to dk as the bead's acceptance (sdlc-u2xl).
func replayMet(p pr, id string) string {
	var open []string
	for l := range strings.Lines(p.Body) {
		if c, ok := strings.CutPrefix(strings.TrimSpace(l), "- [ ] "); ok && !replayLine.MatchString(l) {
			open = append(open, strings.TrimSpace(c))
		}
	}
	if len(open) == 0 {
		return "replay of " + id + " met"
	}
	return fmt.Sprintf("replay of %s exited 0, but #%d leaves %d of its clauses unticked, first: %s", id, p.Number, len(open), clip(open[0], 80))
}

// unreplayed is the first bead p closes that names a replay with no met
// reading at p's head, as sdlc merge runs no replay. Each bead is taken from
// all, the beads the banner has read, else read with readBead, as one of the
// repo beside this one (sdlc-qzd0). A bead it cannot read is passed over and
// its error, the first, returned: its replay is unknown. prose is true when
// that bead's Replay line names no command, which no sweep can run.
func unreplayed(ctx context.Context, p pr, all []bead) (id string, prose bool, err error) {
	var first error
	byID := indexBeads(all)
	for _, id := range closes(p.Body) {
		b, found := byID[id]
		if !found {
			var err error
			if b, err = readBead(ctx, id); err != nil && first == nil {
				first = errors.New("its bead " + id + " not read for a replay: " + err.Error())
			}
		}
		if cmd, text := replayOf(b); (cmd != "" || text != "") && lastReading(p, id) != "met" {
			return id, text != "", first
		}
	}
	return "", false, first
}

// readBead reads bead id here, else in the repo beside this one that holds
// it, as a PR in one repo can close another's bead (sdlc-qzd0).
func readBead(ctx context.Context, id string) (bead, error) {
	var bs []bead
	err := bdJSON(ctx, &bs, "show", id)
	if err != nil && (notHere.MatchString(err.Error())) {
		if dir := beadHome(ctx, id); dir != "" {
			err = bdJSON(ctx, &bs, "-C", dir, "show", id)
		}
	}
	if err != nil {
		return bead{}, err
	}
	if len(bs) == 0 {
		return bead{}, errors.New("bd showed no bead")
	}
	return bs[0], nil
}

// showBeads is readBead for each of ids, in order: a PR here can close a
// bead held beside this repo, as an escape bead the nightly files in
// cc-plugins is answered in sdlc (sdlc-4ydm).
func showBeads(ctx context.Context, ids []string) ([]bead, error) {
	bs := make([]bead, 0, len(ids))
	for _, id := range ids {
		b, err := readBead(ctx, id)
		if err != nil {
			return nil, err
		}
		bs = append(bs, b)
	}
	return bs, nil
}

// replay runs cmd in a sweep worktree at p's branch, for s.Replay at most,
// and returns the commit it ran on, its reading, and whether it met the
// criteria. A replay past its limit is stopped, with what it started, and
// missed. Its whole output goes to the sweep's log for the PR's replay, a
// file and not a pipe, so a child it leaves running, as a server it measured
// against, does not hold the run open; that child is stopped with the rest
// of its process group when the replay exits. The worktree is put back to
// its commit after, for the next replay.
func (s Sweep) replay(ctx context.Context, p pr, cmd string) (at, reading string, met bool, err error) {
	name := "replay-" + p.Branch
	held, err := lock("worktree-"+name, syscall.LOCK_EX|syscall.LOCK_NB)
	if err != nil {
		return "", "", false, errors.New("another sweep is replaying it")
	}
	defer func() { _ = held.Close() }()
	dir, err := worktree(ctx, name, p.Branch)
	if err != nil {
		return "", "", false, err
	}
	if at, err = command(ctx, "git", "-C", dir, "rev-parse", "HEAD"); err != nil {
		return "", "", false, err
	}
	log := sweepLog(fmt.Sprintf("replay-%d", p.Number))
	if err := os.MkdirAll(filepath.Dir(log), 0o755); err != nil {
		return "", "", false, err
	}
	f, err := os.OpenFile(log, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return "", "", false, err
	}
	defer func() { _ = f.Close() }()
	run, cancel := context.WithTimeout(ctx, s.Replay)
	defer cancel()
	c := exec.CommandContext(run, "sh", "-c", cmd)
	c.Dir = dir
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
	c.WaitDelay = 5 * time.Second
	c.Stdout, c.Stderr = f, f
	runErr := c.Run()
	if c.Process != nil {
		_ = syscall.Kill(-c.Process.Pid, syscall.SIGKILL) // what it left running
	}
	_, _ = command(context.WithoutCancel(ctx), "git", "-C", dir, "reset", "-q", "--hard", at)
	output, err := os.ReadFile(log)
	if err != nil {
		return "", "", false, err
	}
	reading = tail(strings.TrimRight(string(output), " \t\r\n"), 10)
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return "", "", false, ctx.Err()
	case run.Err() != nil:
		return at, strings.TrimSpace(reading + "\nstopped at its limit, " + limitText(s.Replay)), false, nil
	case errors.As(runErr, &exit):
		return at, reading, false, nil
	case runErr != nil:
		return "", "", false, runErr
	}
	return at, reading, true, nil
}

// shortSHA is a commit's first seven characters.
func shortSHA(sha string) string { return sha[:min(len(sha), 7)] }
