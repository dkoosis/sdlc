package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// tickedFiles is each path a ticked clause of body names in backticks that
// one of tests' globs matches, from the repo root, sorted, once each.
func tickedFiles(body string, tests []statedTest) []string {
	var files []string
	for l := range strings.Lines(body) {
		if l = strings.TrimSpace(l); !strings.HasPrefix(l, "- [x]") && !strings.HasPrefix(l, "- [X]") {
			continue
		}
		for _, m := range tickedPath.FindAllStringSubmatch(l, -1) {
			if statedCommand(tests, m[1]) != "" {
				files = append(files, m[1])
			}
		}
	}
	slices.Sort(files)
	return slices.Compact(files)
}

// statedCommand is the command of the first of tests whose glob matches
// file, or "" when none does.
func statedCommand(tests []statedTest, file string) string {
	for _, t := range tests {
		if ok, _ := path.Match(t.Glob, file); ok {
			return t.Command
		}
	}
	return ""
}

// runListed runs file with its stated command, its path appended, from dir,
// under clauseWait. Exit 0 is a pass; sdlc reads no runner's output. late
// says it ran past clauseWait; err is set only when the run could not
// start, as why.
func runListed(ctx context.Context, dir, file string, tests []statedTest) (pass, late bool, err error) {
	argv := append(strings.Fields(statedCommand(tests, file)), file)
	run, cancel := context.WithTimeout(ctx, clauseWait)
	defer cancel()
	cmd := exec.CommandContext(run, argv[0], argv[1:]...) //nolint:gosec // the command is the repo's own AGENTS.md
	cmd.Dir, cmd.WaitDelay = dir, time.Second
	out, rerr := cmd.CombinedOutput()
	var exit *exec.ExitError
	switch {
	case run.Err() != nil:
		return false, true, nil
	case rerr == nil:
		return true, false, nil
	case errors.Is(rerr, exec.ErrNotFound):
		return false, false, errors.New(argv[0] + ": command not found")
	case errors.As(rerr, &exit):
		return false, false, nil
	}
	return false, false, errors.New(lastLine(string(out), rerr))
}

// listedClauseTests runs each of files with the command the repo's stated
// tests list for it and refuses the push when one fails or the repo does
// not have it, naming it (R29, R82). A run that cannot start, or runs past
// clauseWait, refuses nothing; what it says so.
func listedClauseTests(ctx context.Context, root string, files []string, tests []statedTest) (string, error) {
	if len(files) == 0 {
		return "", nil
	}
	var failed, missing []string
	for _, f := range files {
		if _, err := os.Stat(filepath.Join(root, f)); err != nil {
			missing = append(missing, f)
			continue
		}
		pass, late, err := runListed(ctx, root, f, tests)
		switch {
		case late:
			return "clause tests did not finish in " + clauseWait.String() + ": stopped; shipped untested\n", nil
		case err != nil:
			return "clause tests did not run, so this push goes unchecked: " + err.Error() + "\n", nil //nolint:nilerr // advice-only: the report says what was skipped
		case !pass:
			failed = append(failed, f)
		}
	}
	var faults []string
	if len(failed) > 0 {
		faults = append(faults, "a ticked clause's test file fails: "+strings.Join(failed, ", "))
	}
	if len(missing) > 0 {
		faults = append(faults, "a ticked clause names a test file this repo does not have: "+strings.Join(missing, ", "))
	}
	if len(faults) == 0 {
		return "clause tests pass: " + strings.Join(files, ", ") + "\n", nil
	}
	return "", errors.New("not shipped: " + strings.Join(faults, "\nnot shipped: "))
}

// listedRedFirst runs each of files the branch's diff against origin/main
// adds or changes, but for one an earlier ship of branch judged that has not
// changed since (R40), in a temp worktree of origin/main with the branch's
// changed test files copied over, and refuses the push when one passes there,
// unless a --despite on "tests" declines it: each test file is seen red
// before green (R29, R82). A run that cannot start refuses nothing; what it
// says so. The worktree is removed after.
func (s Ship) listedRedFirst(ctx context.Context, root, branch string, files []string, tests []statedTest) (string, error) {
	changed, err := command(ctx, "git", "diff", "--name-only", "--no-renames", "origin/main...HEAD")
	if err != nil {
		return "red before green not checked: " + err.Error() + "; shipped unchecked\n", nil //nolint:nilerr // advice-only: the report says what was skipped
	}
	all := strings.Fields(changed)
	touched := slices.DeleteFunc(slices.Clone(files), func(f string) bool {
		_, gone := os.Stat(filepath.Join(root, f))
		return !slices.Contains(all, f) || gone != nil
	})
	at := reviewPath(branch, ".red") // the head an earlier ship judged at, then the files it judged
	b, _ := os.ReadFile(at)
	var kept []string // judged before, and not changed since
	if was := strings.Fields(string(b)); len(was) > 1 {
		if since, err := command(ctx, "git", "diff", "--name-only", was[0], "HEAD"); err == nil {
			touched = slices.DeleteFunc(touched, func(f string) bool {
				if slices.Contains(was[1:], f) && !slices.Contains(strings.Fields(since), f) {
					kept = append(kept, f)
					return true
				}
				return false
			})
		}
	}
	if len(touched) == 0 {
		return "", nil
	}
	judged := func() {
		if head, _ := command(ctx, "git", "rev-parse", "HEAD"); head != "" {
			_ = os.WriteFile(at, []byte(head+"\n"+strings.Join(append(kept, touched...), "\n")+"\n"), 0o600)
		}
	}
	green, err := listedOnMain(ctx, root, all, touched, tests)
	if err != nil {
		return "red before green not checked: " + err.Error() + "; shipped unchecked\n", nil //nolint:nilerr // advice-only: the report says what was skipped
	}
	switch why, ok := s.declined("tests"); {
	case len(green) == 0:
		judged()
		return "red before green: " + strings.Join(touched, ", ") + " fails on origin/main, as it should\n", nil
	case ok:
		judged()
		return "red before green: " + strings.Join(green, ", ") + " passes on origin/main; declined: " + why + "\n", nil
	}
	return "", errors.New("not shipped: red before green: " + strings.Join(green, ", ") + ", a ticked clause's test file, also passes on origin/main, so it does not test the change; make it fail there, or ship again with --despite 'tests: <why it passes there>'")
}

// listedOnMain is each of touched that passes in a temp worktree of
// origin/main holding the branch's copy of each changed file a stated glob
// matches, or why a run could not start.
func listedOnMain(ctx context.Context, root string, changed, touched []string, tests []statedTest) ([]string, error) {
	dir, remove, err := lockedWorktree(ctx, "sdlc-main-", "origin/main")
	if err != nil {
		return nil, err
	}
	defer remove()
	for _, f := range changed {
		if statedCommand(tests, f) == "" {
			continue
		}
		b, err := os.ReadFile(filepath.Join(root, f))
		switch {
		case errors.Is(err, os.ErrNotExist): // the branch deletes it
			err = os.Remove(filepath.Join(dir, f))
		case err == nil:
			if err = os.MkdirAll(filepath.Dir(filepath.Join(dir, f)), 0o755); err == nil {
				err = os.WriteFile(filepath.Join(dir, f), b, 0o600) //nolint:gosec // f is a path from the branch's own diff, written under a scratch worktree
			}
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	var green []string
	for _, f := range touched {
		pass, late, err := runListed(ctx, dir, f, tests)
		switch {
		case late:
			return nil, errors.New("it did not finish in " + clauseWait.String())
		case err != nil:
			return nil, err
		case pass:
			green = append(green, f)
		}
	}
	return green, nil
}

var tickedPath = regexp.MustCompile("`([^`\\s]+)`")
