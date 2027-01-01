package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// makeCheck runs make check in the checkout at root, when it has a
// Makefile, once per commit in a worktree: a HEAD whose check passed runs
// none, and one whose check a ship is running waits for it and takes its
// result. A pass is recorded in the worktree's git dir; a check that failed,
// was killed or left a record that cannot be written is not (sdlc-87t5). When
// it fails it says so with the last 20 lines it printed, the failing
// target's; the heavy lock's waiting lines go to out as they come. A ship
// that another ship is ahead of in the test lock's queue runs none and
// leaves the check to CI, when the repo's CI runs make check.
func makeCheck(ctx context.Context, out io.Writer, root string) error {
	if _, err := os.Stat(filepath.Join(root, "Makefile")); errors.Is(err, fs.ErrNotExist) {
		return nil // no Makefile, no make check
	} else if err != nil {
		return fmt.Errorf("cannot tell whether %s has a Makefile, so make check did not run: %w", root, err)
	}
	if ciSkipsDocs(root) && onlyDocs(ctx, root) {
		fmt.Fprintln(out, "make check skipped: only docs changed; CI reports it")
		return nil
	}
	head, _ := command(ctx, "git", "rev-parse", "HEAD")
	short, _ := command(ctx, "git", "rev-parse", "--short", "HEAD")
	gitDir, _ := command(ctx, "git", "rev-parse", "--absolute-git-dir")
	passed, running := filepath.Join(gitDir, "sdlc-check-passed"), filepath.Join(gitDir, "sdlc-check-running")
	read := func(path string) string { b, _ := os.ReadFile(path); return strings.TrimSpace(string(b)) }
	already := func() bool {
		if head == "" || read(passed) != head {
			return false
		}
		fmt.Fprintf(out, "make check passed at %s already: not run again\n", short)
		return true
	}
	up := func(pid string) bool { n, err := strconv.Atoi(pid); return err == nil && n > 0 && alive(n) }
	if already() {
		return nil
	}
	// a record names the HEAD, make's pid and this ship's: the check is running
	// while the record stands and either lives, so a ship killed alone leaves
	// make's pid to hold the next ship off
	live := func() bool {
		f := strings.Fields(read(running))
		info, err := os.Stat(running)
		// a record older than staleAfter outlived its pids, which may be reused
		return len(f) == 3 && f[0] == head && err == nil && time.Since(info.ModTime()) < staleAfter && (up(f[1]) || up(f[2]))
	}
	if live() {
		for live() {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
			}
		}
		if already() {
			return nil
		}
		return fmt.Errorf("not shipped: make check did not pass at %s in the ship that was running it", short)
	}
	ahead, leave := queue()
	defer leave()
	if ahead > 0 && ciChecks(root) {
		verb := "ships wait"
		if ahead == 1 {
			verb = "ship waits"
		}
		fmt.Fprintf(out, "make check skipped: %d %s on the test lock; CI runs it\n", ahead, verb)
		return nil
	}
	var got bytes.Buffer
	cmd := exec.CommandContext(ctx, "make", "-C", root, "check")
	cmd.Env = append(os.Environ(), "HEAVY_LOCK_STDERR=1") // the lock's waiting line comes here, not to a tty
	cmd.Stdout = io.MultiWriter(&got, waitingLines{out: out})
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return err
	}
	if os.WriteFile(running, []byte(fmt.Sprintf("%s %d %d", head, cmd.Process.Pid, os.Getpid())), 0o600) == nil {
		defer os.Remove(running)
	}
	if err := cmd.Wait(); err != nil {
		return errors.New("not shipped: make check failed:\n" + tail(got.String(), 20))
	}
	_ = os.WriteFile(passed, []byte(head), 0o600)
	return nil
}

// checkPassed reports whether makeCheck recorded a pass at HEAD, which a
// check it skipped does not.
func checkPassed(ctx context.Context) bool {
	head, _ := command(ctx, "git", "rev-parse", "HEAD")
	gitDir, _ := command(ctx, "git", "rev-parse", "--absolute-git-dir")
	b, _ := os.ReadFile(filepath.Join(gitDir, "sdlc-check-passed"))
	return head != "" && strings.TrimSpace(string(b)) == head
}

// docsSet is repo-standard's docs-only set (rule ci-docs-skip), the same
// pattern as scripts/changes-code, which the repo's CI asks: a diff
// whose every path matches it runs no make check.
var docsSet = regexp.MustCompile(`(\.md$|^docs/|^\.beads/|^\.claude/|^\.gitignore$|^LICENSE$)`)

// gateInputs are paths in the docs set that make check reads: skill text,
// the spec and the always-on files are inputs of its tests and budget, so a
// change to one is not docs. Keep it in step with scripts/changes-code.
var gateInputs = regexp.MustCompile(`^(skills/|spec/|SPEC\.md$|README\.md$|AGENTS\.md$|CLAUDE\.md$|REVIEWERS\.md$)`)

// docsOnly reports whether every path is docs: in the docs set and not an
// input of the gate. No paths is not docs.
func docsOnly(paths []string) bool {
	for _, p := range paths {
		if !docsSet.MatchString(p) || gateInputs.MatchString(p) {
			return false
		}
	}
	return len(paths) > 0
}

// ciSkipsDocs reports whether the repo's CI runs make check and skips it on
// a docs-only diff (a workflow naming ci-docs-skip), so only then is "CI
// reports it" true and the docs set this file holds the repo's.
func ciSkipsDocs(root string) bool {
	if !ciChecks(root) {
		return false
	}
	files, _ := filepath.Glob(filepath.Join(root, ".github", "workflows", "*.y*ml"))
	for _, f := range files {
		if b, err := os.ReadFile(f); err == nil && bytes.Contains(b, []byte("ci-docs-skip")) {
			return true
		}
	}
	return false
}

// onlyDocs reports whether the branch at root, against its merge base with
// origin/main, changed docs only; any doubt says no, so the check runs.
func onlyDocs(ctx context.Context, root string) bool {
	base, err := commandIn(ctx, root, "git", "merge-base", "origin/main", "HEAD")
	if err != nil || base == "" {
		return false
	}
	names, err := commandIn(ctx, root, "git", "diff", "--name-only", "--no-renames", base, "HEAD")
	if err != nil {
		return false
	}
	return docsOnly(strings.Fields(names))
}

// queue enters this ship in the machine's queue for the test lock, the
// directory beside heavy-locked's lock, and says how many live ships entered
// it before: those hold the lock or wait on it, so this ship's make check
// would only wait behind them (sdlc-1dxc). leave takes the entry out. An
// entry is a ticket, a file whose number is one past the highest it saw,
// made with O_EXCL, so two ships never share a number and a lower one was
// made first; it holds its ship's pid. A ticket whose pid is gone, or older
// than staleAfter, is cleared; one still empty counts for a minute, being
// written. A queue that cannot be read or written counts nobody ahead.
func queue() (ahead int, leave func()) {
	none := func() {}
	dir := os.Getenv("HEAVY_LOCK_DIR")
	if dir == "" {
		cache, err := os.UserCacheDir()
		if err != nil {
			return 0, none
		}
		dir = filepath.Join(cache, "dk-heavy.lock")
	}
	dir += ".ships"
	if os.MkdirAll(dir, 0o700) != nil { //nolint:gosec // the queue's path is the heavy lock's, from the user's own env or cache dir
		return 0, none
	}
	tickets := func() map[int]string {
		got := map[int]string{}
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if n, err := strconv.Atoi(e.Name()); err == nil && n > 0 {
				got[n] = filepath.Join(dir, e.Name())
			}
		}
		return got
	}
	var mine int
	var f *os.File
	for range 100 { // a ship that takes the number first sends this one past it
		mine = 1
		for n := range tickets() {
			mine = max(mine, n+1)
		}
		var err error
		f, err = os.OpenFile(filepath.Join(dir, strconv.Itoa(mine)), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec // a ticket in the heavy lock's queue, from the user's own env or cache dir
		if err == nil {
			break
		}
		if !errors.Is(err, fs.ErrExist) {
			return 0, none
		}
	}
	if f == nil {
		return 0, none
	}
	path := f.Name()
	_, werr := f.WriteString(strconv.Itoa(os.Getpid()))
	if cerr := f.Close(); werr != nil || cerr != nil {
		_ = os.Remove(path) //nolint:gosec // a ticket in the heavy lock's queue, from the user's own env or cache dir
		return 0, none
	}
	for n, p := range tickets() {
		if n >= mine {
			continue
		}
		info, err := os.Stat(p)
		if err != nil {
			continue // taken out as we look
		}
		b, _ := os.ReadFile(p)
		pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
		switch {
		case time.Since(info.ModTime()) > staleAfter, err == nil && (pid <= 0 || !alive(pid)):
			_ = os.Remove(p)
		case err == nil || time.Since(info.ModTime()) < time.Minute:
			ahead++
		}
	}
	return ahead, func() { _ = os.Remove(path) } //nolint:gosec // a ticket in the heavy lock's queue, from the user's own env or cache dir
}

// ciChecks reports whether a CI workflow of the checkout at root runs make
// check, so a ship that skips it leaves it to CI.
func ciChecks(root string) bool { return workflowMatches(root, runsCheck.Match) }

// ciGates reports whether a CI workflow of the checkout at root checks every
// pull request, so a sweep's builder leaves make check to it (sdlc-v2lk).
func ciGates(root string) bool { return workflowMatches(root, checksEveryPR) }

// checksEveryPR says whether workflow b runs on every pull request and
// either runs make check in a step or has a job named check that waits on
// others, as a repo that splits make check over several jobs does. A secrets
// scan has neither.
func checksEveryPR(b []byte) bool {
	return onEveryPR(b) && (runsCheck.Match(b) || checkJobWaits(b))
}

// checkJobWaits says whether the job named check in workflow b has a needs key.
func checkJobWaits(b []byte) bool {
	_, jobs, _ := strings.Cut("\n"+string(b), "\njobs:")
	_, jobs, _ = strings.Cut(jobs, "\n") // what follows jobs: on its line
	job, key, in := -1, -1, false        // the indents of a job's name and of its keys; whether this is check's
	for l := range strings.Lines(jobs) {
		text := strings.TrimSpace(l)
		if text == "" || text[0] == '#' {
			continue
		}
		indent := len(l) - len(strings.TrimLeft(l, " "))
		if job < 0 {
			job = indent
		}
		switch {
		case indent < job:
			return false // past the jobs
		case indent == job:
			in, key = strings.HasPrefix(text, "check:"), -1
		case in && key < 0:
			key = indent
		}
		if in && indent == key && strings.HasPrefix(text, "needs:") {
			return true
		}
	}
	return false
}

// workflowMatches says whether a workflow of the checkout at root is one
// that match says yes to.
func workflowMatches(root string, match func([]byte) bool) bool {
	files, _ := filepath.Glob(filepath.Join(root, ".github", "workflows", "*.y*ml"))
	for _, f := range files {
		if b, err := os.ReadFile(f); err == nil && match(b) {
			return true
		}
	}
	return false
}

// runsCheck is a workflow step that runs make check: a commented-out one
// is not.
var runsCheck = regexp.MustCompile(`(?m)^[ \t]*(?:-[ \t]*)?run:[ \t]*make check[ \t]*$`)

// staleAfter is how long a check's record may stand before a ship stops
// waiting on it.
const staleAfter = 3 * time.Hour

// waitingLines passes on each line the heavy lock prints while it waits.
type waitingLines struct {
	out io.Writer
}

func (w waitingLines) Write(p []byte) (int, error) {
	for line := range strings.Lines(string(p)) {
		if strings.HasPrefix(line, "heavy-locked:") {
			_, _ = io.WriteString(w.out, line)
		}
	}
	return len(p), nil
}
