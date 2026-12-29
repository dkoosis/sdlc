package main

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// openBoxes is the text of each unticked box in a PR's body but a Replay
// line's, which the sweep runs before the merge.
func openBoxes(body string) []string {
	return boxes(body, "- [ ] ")
}

// boxes is the text of each box in body that opens with one of marks, but a
// Replay line's.
func boxes(body string, marks ...string) []string {
	var found []string
	for l := range strings.Lines(body) {
		for _, m := range marks {
			if c, ok := strings.CutPrefix(strings.TrimSpace(l), m); ok && !replayLine.MatchString(l) {
				found = append(found, strings.TrimSpace(c))
			}
		}
	}
	return found
}

// standsFor is the longest of clauses in box, "" for none, so one clause that
// is part of another is not taken for it.
func standsFor(box string, clauses []string) string {
	longest := ""
	for _, c := range clauses {
		if len(c) > len(longest) && strings.Contains(box, c) {
			longest = c
		}
	}
	return longest
}

// unticked is each acceptance clause of b that an unticked box of a PR's body
// stands for, or that the body lacks, as one reworded or added since the PR
// was written: no box of it says that clause is met (sdlc-r0by). A clause the
// body gives outside a box counts as met, as checkBody takes it so; a Replay
// or Golden line names a command or a file, and is none. others is the
// clauses of the other beads the PR closes: a box that stands for a longer
// one of those is that bead's, and leaves b's own clause ticked when a ticked
// box stands for it. A clause two beads share word for word, ticked once and
// unticked once, is unticked for both, as the body does not say whose box is
// whose.
func unticked(body string, b bead, others []string) []string {
	mine := acceptance(b)
	all := slices.Concat(mine, others)
	done := boxes(body, "- [x] ", "- [X] ")
	ticked := func(c string) bool {
		return slices.ContainsFunc(done, func(box string) bool { return standsFor(box, all) == c })
	}
	var left []string
	for _, box := range openBoxes(body) {
		c := standsFor(box, mine)
		if c == "" || slices.Contains(left, c) || (standsFor(box, all) != c && ticked(c)) {
			continue
		}
		left = append(left, c)
	}
	for _, c := range mine {
		if !strings.Contains(body, c) && !slices.Contains(left, c) && !replayLine.MatchString(c) && !goldenLine.MatchString(c) {
			left = append(left, c)
		}
	}
	return left
}

// othersClauses is the acceptance clauses of the beads p closes but id. One
// bd cannot show adds none, so its box may hold id open, never close it.
func othersClauses(ctx context.Context, p pr, id string) []string {
	var cs []string
	for _, o := range closes(p.Body) {
		if o == id {
			continue
		}
		if b, err := readBead(ctx, o); err == nil {
			cs = append(cs, acceptance(b)...)
		}
	}
	return cs
}

// waitsKey is the bead metadata that holds the clauses its merged PR left
// unticked. It parks the bead (parkedBy) past the 14 days of merged PRs a
// sweep reads (mergedPRs).
const waitsKey = "waits_for"

// waitsSince is the bead metadata that dates waitsKey: a bead closed since
// and open again is in another round (freeReopened).
const waitsSince = "waits_since"

// waitsPR is the bead metadata that names the merged PR (name) that left
// waitsKey: read again, that PR changes nothing on the bead, a claim made
// since included, while a newer PR ends the claim it was built under.
const waitsPR = "waits_pr"

// freeReopened ends the wait of each bead of open that was closed after the
// wait began and is open again, so its next round can be built, and says
// whether it ended one. bd keeps metadata through a close and a reopening.
// A wait it cannot end stands until the next call.
func freeReopened(ctx context.Context, open []bead) bool {
	freed := false
	for i := range open {
		b := &open[i]
		since, _ := b.Metadata[waitsSince].(string)
		at, err := time.Parse(time.RFC3339, since)
		if waitsFor(*b) == "" || err != nil || !reopened(ctx, b.ID, at) {
			continue
		}
		if _, err := command(ctx, "bd", "update", b.ID, "--unset-metadata", waitsKey, "--unset-metadata", waitsSince, "--unset-metadata", waitsPR); err == nil {
			delete(b.Metadata, waitsKey)
			freed = true
		}
	}
	return freed
}

// waitsFor is those clauses of b, "" for none.
func waitsFor(b bead) string {
	s, _ := b.Metadata[waitsKey].(string)
	return s
}

// unmet is why a merged PR's bead stays open: a clause the PR left unticked,
// or the bead's hold label.
type unmet struct{ line string }

func (u unmet) Error() string { return u.line }

// staysUntil says what bead id, held by bd in dir, "" for this checkout,
// waits for, and the close to run then.
func staysUntil(dir, id, waits string) string {
	args := []string{"bd"}
	if dir != "" {
		args = append(args, "-C", dir)
	}
	return id + " stays open until this is true: " + waits + "; then close it: " + shellWords(append(args, "close", id))
}

// staysHeld says that bead id, held by bd in dir, "" for this checkout, is
// labelled hold, and the step after which sdlc closes it.
func staysHeld(dir, id string) string {
	args := []string{"bd"}
	if dir != "" {
		args = append(args, "-C", dir)
	}
	return id + " stays open, as it is labelled " + hold + "; once nothing holds it: " + shellWords(append(args, "label", "remove", id, hold)) + ", and sdlc then closes it"
}

// tickedTests is each test a ticked clause of body names in backticks,
// sorted, once each.
func tickedTests(body string) []string {
	var names []string
	for l := range strings.Lines(body) {
		if l = strings.TrimSpace(l); strings.HasPrefix(l, "- [x]") || strings.HasPrefix(l, "- [X]") {
			for _, m := range testName.FindAllStringSubmatch(l, -1) {
				names = append(names, m[1])
			}
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// clauseTests runs names, as one go test in the packages under root that hold them and without
// -short, so the scenarios run too, and refuses the push when one fails, or matches no test,
// naming it (R29). A run that cannot start, or runs past clauseWait,
// refuses nothing; what it says so.
func clauseTests(ctx context.Context, root string, names []string) (string, error) {
	if len(names) == 0 {
		return "", nil
	}
	got, late, err := goTest(ctx, root, names, testDirs(root, names))
	if late {
		return "clause tests did not finish in " + clauseWait.String() + ": stopped; shipped untested\n", nil
	}
	ran := results(got)
	var failed, missing []string
	for _, n := range names {
		switch ran[n] {
		case "FAIL":
			failed = append(failed, n)
		case "":
			missing = append(missing, n)
		}
	}
	if err != nil && len(failed) == 0 {
		return "clause tests did not run: " + lastLine(got, err) + "\n", nil
	}
	var faults []string
	if len(failed) > 0 {
		faults = append(faults, "a ticked clause's test fails: "+strings.Join(failed, ", "))
	}
	if len(missing) > 0 {
		faults = append(faults, "a ticked clause names no test in this repo: "+strings.Join(missing, ", "))
	}
	if len(faults) == 0 {
		return "clause tests pass: " + strings.Join(names, ", ") + "\n", nil
	}
	return "", errors.New("not shipped: " + strings.Join(faults, "; ") + "\n" + tail(got, 20))
}

// goTest runs names in dirs as one go test from dir, verbose and uncached;
// late says it ran past clauseWait and was stopped.
func goTest(ctx context.Context, dir string, names, dirs []string) (out string, late bool, err error) {
	run, cancel := context.WithTimeout(ctx, clauseWait)
	defer cancel()
	args := append([]string{"test", "-v", "-count=1", "-run", "^(" + strings.Join(names, "|") + ")$"}, dirs...)
	cmd := exec.CommandContext(run, "go", args...)
	cmd.Dir, cmd.WaitDelay = dir, time.Second // the test binary may outlive a killed go
	got, err := cmd.CombinedOutput()
	return string(got), run.Err() != nil, err
}

// lastLine is the last line out printed, or err when it printed nothing, on one line.
func lastLine(out string, err error) string {
	return oneLine(cmp.Or(tail(out, 1), err.Error()))
}

// tail is out's last n lines.
func tail(out string, n int) string {
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	return strings.Join(lines[max(0, len(lines)-n):], "\n")
}

// redFirst runs each of names the branch's diff against origin/main adds
// or changes, but for one an earlier ship of branch judged whose lines have
// not changed since (R40), in a temp worktree of origin/main with the branch's
// *_test.go files copied over, and refuses the push when one passes
// there, as under-specified, unless a --despite on "tests" declines it:
// each test is seen red before green (R29). A test that does not build
// there fails there. A run that cannot start refuses nothing; what it says
// so. The worktree is removed after.
func (s Ship) redFirst(ctx context.Context, root, branch string, names []string) (string, error) {
	diff, err := command(ctx, "git", "diff", "-U0", "origin/main...HEAD", "--", "*_test.go")
	if err != nil {
		return "red before green not checked: " + err.Error() + "; shipped unchecked\n", nil //nolint:nilerr // advice-only: the report says what was skipped
	}
	touched := changedTests(root, diff, names)
	path := reviewPath(branch, ".red") // the head an earlier ship judged at, then the tests it judged
	b, _ := os.ReadFile(path)
	var kept []string // judged before, and not changed since
	if was := strings.Fields(string(b)); len(was) > 1 {
		if since, err := command(ctx, "git", "diff", "-U0", was[0], "HEAD", "--", "*_test.go"); err == nil {
			changed := changedTests(root, since, names)
			touched = slices.DeleteFunc(touched, func(n string) bool {
				if slices.Contains(was[1:], n) && !slices.Contains(changed, n) {
					kept = append(kept, n)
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
		head, _ := command(ctx, "git", "rev-parse", "HEAD")
		if head != "" {
			_ = os.WriteFile(path, []byte(head+"\n"+strings.Join(append(kept, touched...), "\n")+"\n"), 0o600)
		}
	}
	got, err := onMain(ctx, root, touched)
	if err != nil {
		return "red before green not checked: " + err.Error() + "; shipped unchecked\n", nil //nolint:nilerr // advice-only: the report says what was skipped
	}
	var green []string
	ran := results(got)
	for _, n := range touched {
		if ran[n] == "PASS" {
			green = append(green, n)
		}
	}
	switch why, ok := s.declined("tests"); {
	case len(green) == 0:
		judged()
		return "red before green: " + strings.Join(touched, ", ") + " fail on origin/main\n", nil
	case ok:
		judged()
		return "red before green: " + strings.Join(green, ", ") + " pass on origin/main; declined: " + why + "\n", nil
	}
	return "", errors.New("not shipped: red before green: a ticked clause's test passes on origin/main, so it is under-specified: " + strings.Join(green, ", ") + "; make it fail there, or ship again with --despite 'tests: <why it stands>'")
}

// testDirs is each package under root, as ./dir/, whose *_test.go files
// declare one of names, sorted; ./... when none does, so go test still
// runs and a name it matches nowhere reads as missing.
func testDirs(root string, names []string) []string {
	var dirs []string
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // an unreadable dir holds no test to run
		}
		if d.IsDir() {
			if n := d.Name(); path != root && (strings.HasPrefix(n, ".") || n == "vendor" || n == "testdata") {
				return filepath.SkipDir
			}
			if _, err := os.Stat(filepath.Join(path, "go.mod")); path != root && err == nil {
				return filepath.SkipDir // another module: go test from root cannot load it
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path) //nolint:gosec // path walks the branch's own checkout
		if err != nil {
			return nil //nolint:nilerr // as above
		}
		for l := range strings.Lines(string(src)) {
			if m := testFunc.FindStringSubmatch(l); len(m) > 1 && slices.Contains(names, m[1]) {
				rel, _ := filepath.Rel(root, path)
				if d := pkgDir(rel); d != "" { // a dir go test skips, as _x/, holds no package to name
					dirs = append(dirs, d)
				}
				break
			}
		}
		return nil
	})
	if len(dirs) == 0 {
		return []string{"./..."}
	}
	slices.Sort(dirs)
	return slices.Compact(dirs)
}

// results is each test go test -v printed in out, by name: PASS, FAIL or
// SKIP. A name two packages declare fails if either copy fails.
func results(out string) map[string]string {
	ran := map[string]string{}
	for _, m := range testResult.FindAllStringSubmatch(out, -1) {
		if ran[m[2]] != "FAIL" {
			ran[m[2]] = m[1]
		}
	}
	return ran
}

// pkgDir is the package of the Go file at rel, a path from the repo root,
// as goPackages finds it, with a trailing slash: ./dir/, or ./ at the root.
// A file in no package Go builds gives "".
func pkgDir(rel string) string {
	pkgs := goPackages([]string{filepath.ToSlash(rel)})
	switch {
	case len(pkgs) == 0:
		return ""
	case pkgs[0] == ".":
		return "./"
	}
	return pkgs[0] + "/"
}

// changedTests is each of names whose func, in the branch's copy of its
// file under root, holds a line a hunk of diff (-U0) adds, changes or
// deletes, sorted.
func changedTests(root, diff string, names []string) []string {
	var touched []string
	path, spans := "", map[string][2]int{} // the file's Test funcs, by first and last line
	for d := range diffLines(diff) {
		if d.newPath != path {
			path, spans = d.newPath, map[string][2]int{}
			src := []byte{}
			if path != "" { // a deleted file holds no func
				src, _ = os.ReadFile(filepath.Join(root, path))
			}
			name := "" // the func being read, from its line to its gofmt'd closing brace
			for i, l := range strings.Split(string(src), "\n") {
				if m := testFunc.FindStringSubmatch(l); len(m) > 1 && slices.Contains(names, m[1]) {
					name, spans[m[1]] = m[1], [2]int{i + 1, i + 1}
				}
				if name != "" && (l == "}" || strings.HasPrefix(l, "func ") && strings.HasSuffix(l, "}")) { // a one-line func closes on its line
					spans[name], name = [2]int{spans[name][0], i + 1}, ""
				}
			}
		}
		for name, sp := range spans {
			in := sp[0] <= d.new && d.new <= sp[1]
			if d.sign == '-' { // deleted before d.new: inside when the func holds both sides
				in = sp[0] <= d.new-1 && d.new-1 < sp[1]
			}
			if in && !slices.Contains(touched, name) {
				touched = append(touched, name)
			}
		}
	}
	slices.Sort(touched)
	return touched
}

// onMain is what go test -v printed running tests, in the packages the
// branch holds them in, in a
// temp worktree of origin/main holding the branch's *_test.go files, or
// why the run could not start; a file the branch renames leaves its old
// path. A build that fails is a run that started.
func onMain(ctx context.Context, root string, tests []string) (string, error) {
	files, err := command(ctx, "git", "diff", "--name-only", "--no-renames", "origin/main...HEAD", "--", "*_test.go")
	if err != nil {
		return "", err
	}
	dir, remove, err := lockedWorktree(ctx, "sdlc-main-", "origin/main")
	if err != nil {
		return "", err
	}
	defer remove()
	for f := range strings.FieldsSeq(files) {
		if err := copyOnto(root, dir, f); err != nil {
			return "", err
		}
	}
	var dirs []string // only the packages the branch changed: a same-named test elsewhere is not the branch's
	for _, d := range testDirs(root, tests) {
		if slices.ContainsFunc(strings.Fields(files), func(f string) bool { return pkgDir(f) == d }) {
			dirs = append(dirs, d)
		}
	}
	if len(dirs) == 0 {
		dirs = []string{"./..."}
	}
	out, late, err := goTest(ctx, dir, tests, dirs)
	var exit *exec.ExitError
	switch {
	case late:
		return "", errors.New("it did not finish in " + clauseWait.String())
	case err == nil, errors.As(err, &exit) && (testResult.MatchString(out) || strings.Contains(out, "[build failed]") || strings.Contains(out, "[setup failed]")):
		return out, nil
	}
	return "", errors.New(lastLine(out, err))
}

var (
	testFunc = regexp.MustCompile(`^func (Test\w+)\(`)
	testName = regexp.MustCompile("`(Test\\w+)`")
	// trailingTests is the test names that end a clause, after its words.
	trailingTests = regexp.MustCompile("(?:[\\s,]+`Test\\w+`)+$")
	testResult    = regexp.MustCompile(`(?m)^\s*--- (PASS|FAIL|SKIP): (Test\w+) \(`)
	clauseWait    = 5 * time.Minute // a run past it ships untested (NFR-7)
)

// copyOnto writes the branch's copy of f, a path from root, at the same path
// under dir, or removes it there when the branch deletes it.
func copyOnto(root, dir, f string) error {
	b, err := os.ReadFile(filepath.Join(root, f))
	switch {
	case errors.Is(err, os.ErrNotExist): // the branch deletes it
		err = os.Remove(filepath.Join(dir, f))
	case err == nil:
		to := filepath.Join(dir, f)
		if err = os.MkdirAll(filepath.Dir(to), 0o755); err == nil {
			err = os.WriteFile(to, b, 0o600) //nolint:gosec // f is a path from the branch's own diff, written under a scratch worktree
		}
		if info, serr := os.Stat(filepath.Join(root, f)); err == nil && serr == nil {
			err = os.Chmod(to, info.Mode().Perm()) // an executable test stays executable
		}
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
