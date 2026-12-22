package main

import (
	"cmp"
	"context"
	"errors"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
)

// statedTest is one bullet of the Tests section of a repo's AGENTS.md: the
// repo's test files that Glob matches, from the repo root, run by Command
// with their paths appended (R81's stated tests).
type statedTest struct{ Glob, Command string }

// statedTests reads the stated tests of the repo at root: each bullet
// - `<glob>`: `<command>` under its AGENTS.md's ## Tests heading. A missing
// AGENTS.md or section reads as none, and a malformed bullet is skipped:
// none means the Go default, never an error.
func statedTests(root string) []statedTest {
	data, err := os.ReadFile(filepath.Join(root, "AGENTS.md"))
	if err != nil {
		return nil
	}
	return parseStatedTests(string(data))
}

// parseStatedTests reads the stated tests from an AGENTS.md's text, as
// statedTests does.
func parseStatedTests(data string) []statedTest {
	var tests []statedTest
	in := false
	for line := range strings.SplitSeq(data, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") {
			in = line == "## Tests"
			continue
		}
		if !in || !strings.HasPrefix(line, "- `") {
			continue
		}
		glob, rest, ok := strings.Cut(strings.TrimPrefix(line, "- `"), "`: `")
		command, tail, closed := strings.Cut(rest, "`")
		if !ok || !closed || strings.TrimSpace(tail) != "" || strings.TrimSpace(glob) == "" || strings.TrimSpace(command) == "" {
			continue
		}
		tests = append(tests, statedTest{strings.TrimSpace(glob), strings.TrimSpace(command)})
	}
	return tests
}

// testRun is how a builder runs one test while it works: with the command
// tests state for its file, else Go's -run of the test alone.
func testRun(tests []statedTest) string {
	if len(tests) == 0 {
		return "go test -run '^TestName$' ./<package>"
	}
	var each []string
	for _, t := range tests {
		each = append(each, "`"+t.Command+"` for "+t.Glob)
	}
	return "the command this repo's AGENTS.md lists for the test's file, with the file's path after it: " + strings.Join(each, "; ")
}

// tickedFiles is each test file a ticked clause of body names in backticks,
// sorted, once each: a path from the repo root that one of tests' globs
// matches, or a bare file name, which stands for each of tracked, the repo's
// files, that has that name and a glob matches. A ::test_name after either is
// dropped. A bare name no file of the repo has, but a glob's last part
// matches, is given as it stands, for its caller to call missing.
func tickedFiles(body string, tests []statedTest, tracked []string) []string {
	var files []string
	for l := range strings.Lines(body) {
		if l = strings.TrimSpace(l); !strings.HasPrefix(l, "- [x]") && !strings.HasPrefix(l, "- [X]") {
			continue
		}
		for _, m := range tickedPath.FindAllStringSubmatch(l, -1) {
			name := m[1]
			if strings.Contains(name, "/") {
				if statedCommand(tests, name) != "" {
					files = append(files, name)
				}
				continue
			}
			held := false
			for _, f := range tracked {
				if path.Base(f) != name {
					continue
				}
				held = true
				if statedCommand(tests, f) != "" {
					files = append(files, f)
				}
			}
			if !held && looksStated(tests, name) {
				files = append(files, name)
			}
		}
	}
	slices.Sort(files)
	return slices.Compact(files)
}

// looksStated says the last part of one of tests' globs matches the bare
// name. A last part of wildcards alone, as in dir/*, matches any word, so it
// says nothing.
func looksStated(tests []statedTest, name string) bool {
	return slices.ContainsFunc(tests, func(t statedTest) bool {
		base := path.Base(t.Glob)
		ok, _ := path.Match(base, name)
		return ok && strings.Trim(base, "*?") != ""
	})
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

// runStated runs file with its stated command, its path appended, from dir,
// through sh, so the command runs as written, quotes and env prefix and all,
// as a builder runs it. Its caller bounds the whole set of runs with one
// clauseWait on ctx (NFR-7). Exit 0 is a pass; sdlc reads no runner's output.
// late says ctx ran out first; err is set only when the run could not start,
// as why.
func runStated(ctx context.Context, dir, file string, tests []statedTest) (pass, late bool, err error) {
	stated := statedCommand(tests, file)
	cmd := exec.CommandContext(ctx, "sh", "-c", stated+` "$1"`, "sh", file) //nolint:gosec // the command is the repo's own AGENTS.md
	cmd.Dir, cmd.WaitDelay = dir, time.Second
	// a late run's whole tree is killed, so a child the shell or runner forked
	// cannot hold the output open past clauseWait
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	out, rerr := cmd.CombinedOutput()
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return false, true, nil //nolint:nilerr // late is how a run past the wait is said

	case rerr == nil:
		return true, false, nil
	case errors.As(rerr, &exit) && (exit.ExitCode() == 127 || exit.ExitCode() == 126): // sh could not find or run it
		return false, false, errors.New(program(stated) + ": command not found")
	case errors.As(rerr, &exit):
		return false, false, nil
	}
	return false, false, errors.New(lastLine(string(out), rerr))
}

// program is the program stated runs: its first word that is not an
// environment assignment.
func program(stated string) string {
	for w := range strings.FieldsSeq(stated) {
		if !strings.Contains(w, "=") {
			return w
		}
	}
	return stated
}

// statedClauseTests runs each of files with the command the repo's stated
// tests list for it and refuses the push when one fails or the repo does
// not have it, naming it (R29, R82). A run that cannot start, or runs past
// clauseWait, refuses nothing; what it says so.
func statedClauseTests(ctx context.Context, root string, files []string, tests []statedTest) (string, error) {
	if len(files) == 0 {
		return "", nil
	}
	var failed, missing []string
	unrun := ""                                         // why a run could not start or finish, said only when nothing failed
	run, cancel := context.WithTimeout(ctx, clauseWait) // one bound on every run, as one go test has (NFR-7)
	defer cancel()
	for _, f := range files {
		// literal, so a glob is not expanded; exact, so a directory is not a file
		if tracked, _ := command(ctx, "git", "--literal-pathspecs", "-c", "core.quotePath=false", "-C", root, "ls-files", "--", f); tracked != f { // an untracked file is not the repo's
			missing = append(missing, f)
			continue
		}
		pass, late, err := runStated(run, root, f, tests)
		switch {
		case late:
			unrun = cmp.Or(unrun, "clause tests did not finish in "+clauseWait.String()+": stopped; shipped untested\n")
		case err != nil:
			unrun = cmp.Or(unrun, "clause tests did not run, so this push goes unchecked: "+err.Error()+"\n")
		case !pass:
			failed = append(failed, f)
		}
	}
	if unrun != "" && len(failed)+len(missing) == 0 {
		return unrun, nil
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

// statedRedFirst runs each of files the branch's diff against origin/main
// adds or changes, but for one an earlier ship of branch judged that has not
// changed since (R40), in a temp worktree of origin/main with the branch's
// changed test files copied over, and refuses the push when one passes there,
// unless a --despite on "tests" declines it: each test file is seen red
// before green (R29, R82). A run that cannot start refuses nothing; what it
// says so. The worktree is removed after.
func (s Ship) statedRedFirst(ctx context.Context, root, branch string, files []string, tests []statedTest) (string, error) {
	changed, err := command(ctx, "git", "diff", "--name-only", "--no-renames", "-z", "origin/main...HEAD")
	if err != nil {
		return "red before green not checked: " + err.Error() + "; shipped unchecked\n", nil //nolint:nilerr // advice-only: the report says what was skipped
	}
	all := strings.Split(strings.TrimRight(changed, "\x00"), "\x00") // a path may hold a space
	touched := slices.DeleteFunc(slices.Clone(files), func(f string) bool {
		_, gone := os.Stat(filepath.Join(root, f))
		return !slices.Contains(all, f) || gone != nil
	})
	at := reviewPath(branch, ".red") // the head an earlier ship judged at, then the files it judged
	b, _ := os.ReadFile(at)
	var kept []string // judged before, and not changed since
	if was := strings.Split(strings.TrimSpace(string(b)), "\n"); len(was) > 1 {
		if since, err := command(ctx, "git", "diff", "--name-only", "-z", was[0], "HEAD"); err == nil {
			touched = slices.DeleteFunc(touched, func(f string) bool {
				if slices.Contains(was[1:], f) && !slices.Contains(strings.Split(since, "\x00"), f) {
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
	var ran []string // the files that ran on origin/main, the only ones judged
	judged := func() {
		if head, _ := command(ctx, "git", "rev-parse", "HEAD"); head != "" {
			_ = os.WriteFile(at, []byte(head+"\n"+strings.Join(append(kept, ran...), "\n")+"\n"), 0o600)
		}
	}
	green, unrun, err := statedOnMain(ctx, root, all, touched, tests)
	ran = slices.DeleteFunc(slices.Clone(touched), func(f string) bool { return slices.Contains(unrun, f) })
	if err != nil && len(green) == 0 {
		return "red before green not checked: " + err.Error() + "; shipped unchecked\n", nil
	}
	switch why, ok := s.declined("tests"); {
	case len(green) == 0:
		judged()
		return "red before green: " + strings.Join(touched, ", ") + " fails on origin/main, as it should\n", nil
	case ok:
		judged()
		said := "red before green: " + strings.Join(green, ", ") + " passes on origin/main; declined: " + why + "\n"
		if err != nil {
			said += "red before green not checked: " + strings.Join(unrun, ", ") + ": " + err.Error() + "; shipped unchecked\n"
		}
		return said, nil
	}
	return "", errors.New("not shipped: red before green: " + strings.Join(green, ", ") + ", a ticked clause's test file, also passes on origin/main, so it does not test the change; make it fail there, or ship again with --despite 'tests: <why it passes there>'")
}

// statedOnMain is each of touched that passes in a temp worktree of
// origin/main holding the branch's copy of each changed file a stated glob
// matches, each that could not run there, and why the first could not.
func statedOnMain(ctx context.Context, root string, changed, touched []string, tests []statedTest) (green, unrun []string, err error) {
	dir, remove, err := lockedWorktree(ctx, "sdlc-main-", "origin/main")
	if err != nil {
		return nil, touched, err
	}
	defer remove()
	for _, f := range changed {
		if statedCommand(tests, f) == "" {
			continue
		}
		if err := copyOnto(root, dir, f); err != nil {
			return nil, touched, err
		}
	}
	run, cancel := context.WithTimeout(ctx, clauseWait) // one bound on every run, as one go test has (NFR-7)
	defer cancel()
	var why error // why the first that could not run did not
	for _, f := range touched {
		pass, late, rerr := runStated(run, dir, f, tests)
		if late {
			rerr = errors.New("it did not finish in " + clauseWait.String())
		}
		switch {
		case rerr != nil:
			unrun, why = append(unrun, f), cmp.Or(why, rerr)
		case pass:
			green = append(green, f)
		}
	}
	return green, unrun, why
}

// tickedPath is a path or file name in backticks, without the ::test_name
// after it, which may hold spaces, as a parametrized test's does.
var tickedPath = regexp.MustCompile("`([^`\\s]+?)(?:::[^`]*)?`")
