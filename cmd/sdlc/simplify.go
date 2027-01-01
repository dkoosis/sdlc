package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/dkoosis/sdlc"
)

// simplifyFloor is the fewest code lines a branch must add since it was last
// simplified for ship to run the simplify step on it.
const simplifyFloor = 25

// simplifyModel and simplifyDollars are what the simplify step runs on and
// may spend: dk doubts haiku can simplify well (sdlc-4uqt.1).
const (
	simplifyModel   = "opus"
	simplifyDollars = 1.0
)

// simplified is a branch's record of its simplify runs, kept so a re-push
// counts each run once: the code lines cut, the code lines the branch added
// before the cuts, what the runs cost, and the commit last simplified.
type simplified struct {
	Runs  int     `json:"runs"`
	Cut   int     `json:"cut"`
	Last  int     `json:"last"` // the last run's cut, which a failed make check takes back
	Added int     `json:"added"`
	Cost  float64 `json:"cost"`
	At    string  `json:"at"`
}

// line is the Pre-push review's simplify line for the runs so far.
func (st simplified) line() string {
	return fmt.Sprintf("simplify %s, $%.2f: cut %d of %d added lines", simplifyModel, st.Cost, st.Cut, st.Added)
}

// simplify runs the simplify skill in cut mode on Opus over the code lines
// the branch adds, when it adds simplifyFloor or more since the commit last
// simplified, and commits what it cut (R89). It returns the Pre-push
// review's simplify line, and the commit before the cut when it made one,
// so a make check that fails on the cut can drop it (dropCuts). A run that
// fails, times out or changes nothing leaves the branch and its worktree as
// they were: the run works in a scratch worktree of HEAD.
// paid is the closing line of a run that cost anything, which the sweep adds
// to what it spent (reviewCost): this run's cost, where line has the branch's.
// SDLC_SIMPLIFY=off skips it, and its line: the scenarios of other steps set it.
// noCheck skips the run: a cut no make check verifies is not pushed.
func simplify(ctx context.Context, out io.Writer, root, branch string, noCheck bool) (line, before, paid string) {
	if os.Getenv("SDLC_SIMPLIFY") == "off" {
		return "", "", ""
	}
	if noCheck {
		return fmt.Sprintf("simplify %s: not run: --no-check skips the make check a cut needs", simplifyModel), "", ""
	}
	path := reviewPath(branch, ".simplified")
	var st simplified
	_ = readJSON(path, &st)
	since := "origin/main...HEAD"
	if st.At != "" {
		if _, err := command(ctx, "git", "merge-base", "--is-ancestor", st.At, "HEAD"); err == nil {
			since = st.At + "..HEAD"
		}
	}
	if n := addedCode(ctx, since); n < simplifyFloor {
		if st.Runs > 0 {
			return st.line(), "", ""
		}
		return fmt.Sprintf("simplify %s: not run: the branch adds %d code lines, under %d", simplifyModel, n, simplifyFloor), "", ""
	}
	head, err := command(ctx, "git", "rev-parse", "HEAD")
	if err != nil {
		return notSimplified(st, "git rev-parse failed: "+oneLine(err.Error())), "", ""
	}
	base, _ := command(ctx, "git", "merge-base", "origin/main", "HEAD")
	addedBefore := addedCode(ctx, "origin/main...HEAD")
	fmt.Fprintf(out, "simplify: %s reads the %d code lines the branch adds, to cut what its task does not need\n", simplifyModel, addedBefore)
	// the run works in a copy, so what others write in root meanwhile is theirs
	dir, remove, err := lockedWorktree(ctx, "sdlc-simplify-", head)
	if err != nil {
		return notSimplified(st, "no scratch worktree: "+err.Error()), "", ""
	}
	defer remove()
	start := time.Now()
	cost, err := cutRun(ctx, root, dir, branch)
	st.Cost += cost
	closing := func(did string) string {
		return fmt.Sprintf("simplify: $%.2f %s, %s: %s\n", cost, time.Since(start).Round(time.Second), simplifyModel, did)
	}
	if err != nil {
		if cost > 0 {
			paid = closing("did not finish")
		}
		return notSimplified(saveSimplified(path, st), err.Error()), "", paid
	}
	_, _ = command(ctx, "git", "-C", dir, "reset", "-q", "--soft", head) // a commit the run made is ship's to make
	_, _ = command(ctx, "git", "-C", dir, "add", "-A")                   // a cut may move code to a new file
	cut := addedBefore - stagedAdded(ctx, dir, base)
	if cut > 0 {
		if err := applyCut(ctx, dir, fmt.Sprintf("refactor: simplify cuts %d added lines", cut)); err != nil {
			return notSimplified(saveSimplified(path, st), err.Error()), "", closing("its cut does not apply")
		}
	}
	st.Runs, st.Last = st.Runs+1, 0
	st.Added = max(st.Added, addedBefore+st.Cut)
	if cut <= 0 { // a change that cuts no added code line is not a cut
		st.At = head
		return saveSimplified(path, st).line(), "", closing("cut 0 lines")
	}
	st.At, _ = command(ctx, "git", "rev-parse", "HEAD")
	st.Cut, st.Last = st.Cut+cut, cut
	return saveSimplified(path, st).line(), head, closing(fmt.Sprintf("cut %d lines", cut))
}

// applyCut commits what is staged in the scratch worktree dir and moves the
// branch to that commit. It leaves the branch alone when a tracked file
// changed during the run, or when git cannot fast-forward: someone committed,
// or wrote a file the cut adds.
func applyCut(ctx context.Context, dir, msg string) error {
	if _, err := command(ctx, "git", "-C", dir, "commit", "-q", "-m", msg); err != nil {
		return fmt.Errorf("git commit failed: %w", err)
	}
	commit, err := command(ctx, "git", "-C", dir, "rev-parse", "HEAD")
	if err != nil {
		return fmt.Errorf("git rev-parse failed: %w", err)
	}
	if _, err := command(ctx, "git", "diff", "--quiet", "HEAD"); err != nil {
		return errors.New("tracked files changed during the run")
	}
	if _, err := command(ctx, "git", "merge", "-q", "--ff-only", commit); err != nil {
		return fmt.Errorf("the cut does not apply: %w", err)
	}
	return nil
}

// errEdited is a ship that stops on an edit made while it ran.
var errEdited = errors.New("not shipped: tracked files changed since this ship began, and are left as they are: commit or undo the changes, then ship again")

// dropCuts resets the branch to before, the commit before the simplify
// commit, when make check failed on the cut or did not run on it, or the
// cut adds a phrase the terms avoid, and keeps the run with 0 cut; why ends
// its line. An edit made since is kept and stops the ship; one to a file the
// cut changed stops the drop too.
func dropCuts(ctx context.Context, branch, before, why string) (string, error) {
	path := reviewPath(branch, ".simplified")
	var st simplified
	_ = readJSON(path, &st)
	if _, err := command(ctx, "git", "reset", "-q", "--keep", before); err != nil {
		return "", fmt.Errorf("not shipped: the simplify commit is still on the branch: %w; commit or undo your edits, then git reset --keep %s to drop it", err, before)
	}
	st.Cut -= st.Last
	st.Last = 0
	st.At = before
	st = saveSimplified(path, st)
	if _, err := command(ctx, "git", "diff", "--quiet", "HEAD"); err != nil { // make check would read what the push does not send
		return "", errEdited
	}
	return st.line() + "; cuts dropped, " + why, nil
}

// notSimplified is the line for a run that did not cut: why, then what
// earlier runs cut.
func notSimplified(st simplified, why string) string {
	line := fmt.Sprintf("simplify %s: not run: %s", simplifyModel, oneLine(why))
	if st.Runs > 0 {
		line += fmt.Sprintf("; cut %d of %d added lines on earlier runs", st.Cut, st.Added)
	}
	return line
}

func saveSimplified(path string, st simplified) simplified {
	if b, err := json.Marshal(st); err == nil {
		_ = os.WriteFile(path, b, 0o600)
	}
	return st
}

// cutRun runs claude on simplifyModel in dir, a scratch worktree of the branch
// checked out at root, with the simplify skill in cut mode, under reviewWait
// and simplifyDollars, and returns what it cost.
func cutRun(ctx context.Context, root, dir, branch string) (float64, error) {
	settings, err := sdlcOnly(ctx)
	if err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(ctx, reviewWait)
	defer cancel()
	log, err := os.Create(reviewPath(branch+time.Now().Format("-20060102-150405.000"), ".simplify"))
	if err != nil {
		return 0, err
	}
	defer func() { _ = log.Close() }()
	prompt := "You are sdlc ship's simplify step, before its make check and pre-push review. No one is watching: ask nothing. " +
		"Follow this skill in its cut mode. The base is origin/main. Run tests with " + testRun(statedTests(root)) + ". " +
		"Your working directory is a scratch copy of the branch: change files only there. " +
		"Commit nothing and push nothing: ship commits what you change.\n\n" + sdlc.SimplifySkill
	argv := claudeArgv(settings, simplifyModel, simplifyDollars, "--permission-mode", "bypassPermissions",
		"--disallowedTools", "Bash(git commit:*)", "Bash(git push:*)", "Bash(git reset:*)", "Bash(git checkout:*)")
	var cost float64
	err = spawn(ctx, dir, argv, prompt, log, func(stream io.Reader) { _, cost = narrate(stream, io.Discard) })
	if err != nil && cost == 0 { // a stopped run printed no result; price what it used
		cost = usageCost(log.Name())
	}
	var exit *exec.ExitError
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return cost, fmt.Errorf("stopped at the time limit (%s)", reviewWait)
	case errors.As(err, &exit):
		return cost, fmt.Errorf("claude exited %d", exit.ExitCode())
	case err != nil:
		return cost, fmt.Errorf("claude failed: %s", oneLine(err.Error()))
	}
	return cost, nil
}

// addedCode is the code lines the diff of what adds, by git diff --numstat
// over the files code accepts.
func addedCode(ctx context.Context, what string) int {
	stat, _ := command(ctx, "git", "diff", "--numstat", "--no-renames", what)
	return sumCode(stat)
}

// stagedAdded is the code lines the branch adds against base, its merge
// base with origin/main, with what is staged in the worktree dir.
func stagedAdded(ctx context.Context, dir, base string) int {
	stat, _ := command(ctx, "git", "-C", dir, "diff", "--numstat", "--no-renames", "--cached", base)
	return sumCode(stat)
}

func sumCode(stat string) int {
	n := 0
	for line := range strings.Lines(stat) {
		f := strings.SplitN(strings.TrimSuffix(line, "\n"), "\t", 3)
		if len(f) == 3 && code(f[2]) {
			a, _ := strconv.Atoi(f[0])
			n += a
		}
	}
	return n
}
