package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Ship pushes the branch and opens its PR from its bead (SPEC.md, R15).
// Run again on a branch whose PR is open, it pushes and, given a body,
// checks it and replaces the PR's; given none, it replaces the body's
// Pre-push review section. It pushes nothing while make check fails
// or a test a ticked clause names fails (clauseTests), or passes on
// origin/main though the branch adds or changes it (redFirst), or a line it
// adds holds a phrase the project's terms avoid (vocabulary), or a pre-push review
// has a P1 or P2, or judges an acceptance clause not met, that is neither
// fixed nor declined (sdlc-c6t.3, R26). Given --commit, it
// first commits what is staged, so the check and the review read that
// commit; a refusal after it keeps it. After the review, on a medium or high
// diff, agy reads it beside Claude (pairedRead); then a simplify read on each
// of simplifyModels says what the diff could cut. Each goes in the body and on
// stdout, and neither refuses anything.
type Ship struct {
	Commit  string   `type:"existingfile" placeholder:"FILE" help:"A file holding a commit message: commit what is staged with it first."`
	Closes  []string `required:"" help:"The beads the PR closes, or none."`
	Title   string   `required:"" help:"The PR's title: the bead's title behind its type, as in 'feat: …'. Another title gets a cold read against the bead's goal."`
	Despite []string `sep:"none" help:"A finding of the review declined, as '<finding title>: <why it stands>', or an acceptance clause it judges not met, as '<the clause>: <why>', or 'title: <why>' for a title the cold read flags, or 'tests: <why>' for a clause's test that passes on origin/main, or '<phrase>: <why>' for a phrase the project's terms avoid; once for each."`
	vault   string   // where the project's terms are read (--vault)
}

func (s Ship) run(ctx context.Context, in io.Reader, out io.Writer) (err error) {
	var titleErr error
	if fault := titleFault(s.Title); fault != "" {
		titleErr = errors.New("not shipped: the title is not in the house style: " + fault)
	}
	branch, err := command(ctx, "git", "branch", "--show-current")
	if err != nil {
		return err
	}
	if branch == "main" || branch == "" {
		return errors.New("not shipped: ship from the work's branch, not main")
	}
	root, err := repoRoot(ctx)
	if err != nil {
		return err
	}
	// make check reads the tree and the push sends HEAD, so the tree must be
	// HEAD once any --commit is made.
	_, unstaged := command(ctx, "git", "diff", "--quiet")
	_, staged := command(ctx, "git", "diff", "--cached", "--quiet")
	switch {
	case unstaged != nil:
		return errors.New("not shipped: tracked files have unstaged changes: stage or stash them, so the check runs on what is pushed")
	case s.Commit != "" && staged == nil:
		return errors.New("not shipped: --commit, but nothing is staged: git add the work's paths first")
	case s.Commit == "" && staged != nil:
		return errors.New("not shipped: staged changes are not committed: ship with --commit <file> to commit them")
	}
	var open []pr
	if err := ghJSON(ctx, &open, "pr", "list", "--head", branch, "--state", "open", "--json", "number,body"); err != nil {
		return err
	}
	var onPR []string // the beads the open PR closes
	if len(open) > 0 {
		onPR = closes(open[0].Body)
	}
	var closes []bead
	if !slices.Equal(s.Closes, []string{"none"}) {
		if err := bdJSON(ctx, &closes, append([]string{"show"}, s.Closes...)...); err != nil {
			return err
		}
	}
	judge := closes // a re-push with --closes none judges the clauses of the beads its PR closes
	if len(judge) == 0 && len(onPR) > 0 {
		if err := bdJSON(ctx, &judge, append([]string{"show"}, onPR...)...); err != nil {
			return err
		}
	}
	text, err := io.ReadAll(in)
	if err != nil {
		return fmt.Errorf("read the PR body from stdin: %w", err)
	}
	fresh := len(open) == 0 || strings.TrimSpace(string(text)) != "" // the session wrote the body
	if fresh {
		err = checkBody(string(text), closes)
	}
	if err = errors.Join(titleErr, err); err != nil {
		return err
	}
	if len(open) == 0 { // a re-push leaves the title as it is
		said, err := s.checkTitle(ctx, closes)
		if werr := write(out, said); err != nil || werr != nil { // said now, so a later refusal does not lose it
			return cmp.Or(err, werr)
		}
	}
	if s.Commit != "" {
		if _, err := command(ctx, "git", "commit", "-q", "-F", s.Commit); err != nil {
			return err
		}
		defer func() { // a second --commit would find nothing staged
			if err != nil {
				err = fmt.Errorf("%w; the commit is made, so ship again with --commit and a new message for a fix, or without it to decline", err)
			}
		}()
	}
	if err := bumpPlugins(ctx, root); err != nil {
		return err
	}
	if err := makeCheck(ctx, root); err != nil {
		return err
	}
	ticked := string(text)
	if !fresh {
		ticked = open[0].Body
	}
	names := tickedTests(ticked)
	ran, err := clauseTests(ctx, root, names)
	if werr := write(out, ran); err != nil || werr != nil {
		return cmp.Or(err, werr)
	}
	ran, err = s.redFirst(ctx, root, names)
	if werr := write(out, ran); err != nil || werr != nil {
		return cmp.Or(err, werr)
	}
	ts := projectTerms(ctx, s.vault)
	if len(ts) > 0 {
		diff, err := command(ctx, "git", "diff", "-U0", "--no-color", "--no-ext-diff", "origin/main...HEAD")
		said, refused := s.vocabulary(diff, err, ts)
		if werr := write(out, said); refused || werr != nil {
			return cmp.Or(werr, errors.New("not shipped: an added line holds a phrase the project's terms avoid: say the term, or ship again with --despite '<phrase>: <why it stands>'"))
		}
	}
	var clauses []string
	for _, c := range judge {
		clauses = append(clauses, acceptance(c)...)
	}
	section, reviewed, read, refused := s.review(ctx, branch, clauses)
	if refused {
		_ = write(out, reviewed)
		return errors.New("not shipped: fix each in a commit, or ship again with --despite '<finding title or clause>: <why it stands>' for each you decline")
	}
	was := "" // the open PR's body, which keeps an earlier paired read
	if len(open) > 0 {
		was = open[0].Body
	}
	besides := pairedRead(ctx, branch, ticked, read, was) // reports; never refuses
	section += besides
	reviewed += besides
	simple, err := simplify(ctx, "origin/main", branch) // reports; never refuses
	if err != nil {
		reviewed += "a simplify read did not happen: " + err.Error() + "\n"
	}
	reviewed += simple
	var body string
	if fresh {
		body = withCloses(strings.TrimSpace(string(text))+"\n\n## Pre-push review\n\n"+section+simple, closes)
	} else {
		body = withSection(open[0].Body, section+simple)
	}
	// A branch rebased on main replaces its own commits. The lease, with
	// --force-if-includes, still refuses to drop a commit pushed by anyone
	// else, even one a tidy or sweep has fetched since.
	if _, err := command(ctx, "git", "push", "--force-with-lease", "--force-if-includes", "-u", "origin", branch); err != nil {
		return err
	}
	var said string
	switch {
	case len(open) == 0:
		url, err := command(ctx, "gh", "pr", "create", "--head", branch, "--title", s.Title, "--body", body)
		if err != nil {
			return err
		}
		said = url + "\n"
	case body != "":
		n := fmt.Sprint(open[0].Number)
		if _, err := command(ctx, "gh", "pr", "edit", n, "--body", body); err != nil {
			return err
		}
		said = fmt.Sprintf("pushed %s to #%s and replaced its body\n", branch, n)
	default:
		said = fmt.Sprintf("pushed %s to #%d\n", branch, open[0].Number)
	}
	said += reviewed
	p, err := rateHead(ctx, branch)
	switch {
	case err != nil:
		said += "not rated: " + err.Error() + "; sdlc merge rates it\n"
	case p.Rating == "":
		said += "not rated: GitHub did not take its rating; sdlc merge rates it\n"
		fallthrough
	default:
		said += askBot(ctx, p)
	}
	return write(out, said+shipped(ctx, branch, p))
}

// shipped is what a ship that pushed ends with: the head's line, the files
// left uncommitted, and the PR's next step as the report gives it (prNext),
// read again so a bot just asked is waited on, or none while GitHub shows
// an older head. rated is the PR as rated at
// this head, as GitHub may not show the rating yet. It waits for nothing:
// sdlc watch wakes the session when the step changes.
func shipped(ctx context.Context, branch string, rated pr) string {
	head, _ := command(ctx, "git", "log", "--oneline", "-1")
	said := "head: " + head + "\n"
	if left, _ := command(ctx, "git", "status", "--short"); left != "" {
		said += "uncommitted:\n" + left + "\n"
	} else {
		said += "uncommitted: none\n"
	}
	var p pr
	if err := ghJSON(ctx, &p, "pr", "view", branch, "--json", prFields); err != nil {
		return said + "next: not read: " + err.Error() + "; run sdlc\n"
	}
	if at, _ := command(ctx, "git", "rev-parse", "HEAD"); p.Head != at { // the old head's checks say nothing of this one
		return said + "next: GitHub does not show the pushed head yet; run sdlc\n"
	}
	if p.Head == rated.Head && rated.Rating != "" {
		p.Rating = rated.Rating
	} else {
		p, _ = rating(ctx, p)
	}
	n, _ := prNext([]pr{requested(ctx, p)}, benched(time.Now()))
	return said + "Next (" + n.stage + "): " + n.do + "\n  why: " + n.why + "\n"
}

// checkTitle gives the PR's title, the type cut, a cold read (readTitle)
// against the goals of the beads it closes, unless it is one of theirs, read
// at the bead. It refuses a title flagged once: sent again, or with a
// --despite on "title", it goes on. A read that cannot run refuses nothing.
func (s Ship) checkTitle(ctx context.Context, closes []bead) (string, error) {
	_, title, _ := strings.Cut(s.Title, ": ")
	title = strings.TrimSpace(title)
	parent := ""
	if len(closes) > 0 {
		parent = closes[0].Parent
	}
	var goals []string
	for _, b := range closes {
		if strings.EqualFold(strings.TrimSpace(b.Title), title) {
			return fmt.Sprintf("cold read: $0.00, %s: not read: it is its bead's title\n", coldReadModel), nil
		}
		goals = append(goals, b.Description)
	}
	last := lastShipReads(ctx)
	if prior, ok := last.reasons()[title]; ok {
		if prior == "" {
			return fmt.Sprintf("cold read: $0.00, %s: not flagged: read on this branch\n", coldReadModel), nil
		}
		stands := "sent again, it stands"
		if d, ok := s.declined("title"); ok {
			stands = "declined: " + d
		}
		return fmt.Sprintf("cold read: $0.00, %s: flagged: %s; %s\n", coldReadModel, prior, stands), nil
	}
	said, reason, read := readTitle(ctx, parent, strings.Join(goals, "\n\n"), title)
	if !read {
		return said, nil
	}
	last.keep(title, reason)
	if reason == "" {
		return said, nil
	}
	if d, ok := s.declined("title"); ok {
		return strings.Replace(said, reason+"\n", reason+"; declined: "+d+"\n", 1), nil
	}
	return said, errors.New("not shipped: retitle it, send this title again if it stands, or ship again with --despite 'title: <why it stands>'")
}

// withSection is body with its Pre-push review section's text, up to the
// next blank line, and the Simplify section right after it, if any,
// replaced by section; "" when body has no Pre-push review section.
func withSection(body, section string) string {
	const head = "## Pre-push review\n\n"
	before, after, ok := strings.Cut(body, head)
	if !ok {
		return ""
	}
	rest := "" // what follows the sections
	if i := strings.Index(after, "\n\n"); i >= 0 {
		rest = after[i+1:]
	}
	if r, ok := strings.CutPrefix(rest, "\n## Simplify\n\n"); ok {
		rest = ""
		if i := strings.Index(r, "\n\n"); i >= 0 {
			rest = r[i+1:]
		}
	}
	return before + head + section + rest
}

// makeCheck runs make check in the checkout at root, when it has a
// Makefile, and when it fails says so with the last 20 lines it printed,
// the failing target's.
func makeCheck(ctx context.Context, root string) error {
	if _, err := os.Stat(filepath.Join(root, "Makefile")); err != nil {
		return nil // no Makefile, no make check
	}
	got, err := exec.CommandContext(ctx, "make", "-C", root, "check").CombinedOutput()
	if err == nil {
		return nil
	}
	return errors.New("not shipped: make check failed:\n" + tail(string(got), 20))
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
// refuses nothing; what it says says so.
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
// or changes, in a temp worktree of origin/main with the branch's
// *_test.go files copied over, and refuses the push when one passes
// there, as under-specified, unless a --despite on "tests" declines it:
// each test is seen red before green (R29). A test that does not build
// there fails there. A run that cannot start refuses nothing; what it says
// says so. The worktree is removed after.
func (s Ship) redFirst(ctx context.Context, root string, names []string) (string, error) {
	diff, err := command(ctx, "git", "diff", "-U0", "origin/main...HEAD", "--", "*_test.go")
	if err != nil {
		return "red before green not checked: " + err.Error() + "; shipped unchecked\n", nil
	}
	touched := changedTests(root, diff, names)
	if len(touched) == 0 {
		return "", nil
	}
	got, err := onMain(ctx, root, touched)
	if err != nil {
		return "red before green not checked: " + err.Error() + "; shipped unchecked\n", nil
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
		return "red before green: " + strings.Join(touched, ", ") + " fail on origin/main\n", nil
	case ok:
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
		src, err := os.ReadFile(path)
		if err != nil {
			return nil //nolint:nilerr // as above
		}
		for l := range strings.Lines(string(src)) {
			if m := testFunc.FindStringSubmatch(l); m != nil && slices.Contains(names, m[1]) {
				rel, _ := filepath.Rel(root, path)
				dirs = append(dirs, pkgDir(rel))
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

// pkgDir is the package of the file at rel, a path from the repo root, as
// go test names it: ./dir/, or ./ at the root.
func pkgDir(rel string) string {
	if d := filepath.ToSlash(filepath.Dir(rel)); d != "." {
		return "./" + d + "/"
	}
	return "./"
}

// changedTests is each of names whose func, in the branch's copy of its
// file under root, holds a line a hunk of diff (-U0) adds, changes or
// deletes, sorted.
func changedTests(root, diff string, names []string) []string {
	var touched []string
	var spans map[string][2]int // the file's Test funcs, by first and last line
	for line := range strings.SplitSeq(diff, "\n") {
		if f, ok := strings.CutPrefix(line, "+++ b/"); ok {
			spans = map[string][2]int{}
			src, _ := os.ReadFile(filepath.Join(root, f))
			name := "" // the func being read, from its line to its gofmt'd closing brace
			for i, l := range strings.Split(string(src), "\n") {
				if m := testFunc.FindStringSubmatch(l); m != nil && slices.Contains(names, m[1]) {
					name, spans[m[1]] = m[1], [2]int{i + 1, i + 1}
				}
				if name != "" && (l == "}" || strings.HasPrefix(l, "func ") && strings.HasSuffix(l, "}")) { // a one-line func closes on its line
					spans[name], name = [2]int{spans[name][0], i + 1}, ""
				}
			}
			continue
		}
		if !strings.HasPrefix(line, "@@ -") {
			continue
		}
		var old string
		start, n := 0, 1 // "+14 @@" is one line
		_, _ = fmt.Sscanf(line, "@@ -%s +%d,%d", &old, &start, &n)
		for name, sp := range spans {
			in := start <= sp[1] && start+n-1 >= sp[0]
			if n == 0 { // lines deleted after start: inside when the func holds both sides
				in = sp[0] <= start && start < sp[1]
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
	for _, f := range strings.Fields(files) {
		b, err := os.ReadFile(filepath.Join(root, f))
		switch {
		case errors.Is(err, os.ErrNotExist): // the branch deletes it
			err = os.Remove(filepath.Join(dir, f))
		case err == nil:
			if err = os.MkdirAll(filepath.Dir(filepath.Join(dir, f)), 0o755); err == nil {
				err = os.WriteFile(filepath.Join(dir, f), b, 0o644)
			}
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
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

// review has a fresh Claude read the branch against origin/main before
// the push, and returns the PR body's Pre-push review section, what to
// print, and whether the push is refused: while a P1 or P2 is not declined
// by a --despite naming one of its titles, or one of clauses is judged not
// met, or not judged, and not declined by a --despite naming it word for
// word (R26). The section lists each clause's verdict. What it prints ends in the
// review's closing line, which carries its cost for the sweep. A review that
// cannot run refuses nothing; the section says why. Each read's cost, and
// each P1 and P2 found (seen), are kept by branch: one an earlier read found
// that this read does not was fixed. On a medium or high diff the read is the
// trial's: it runs in a scratch copy, its model carries proofMark and its line
// ends in how many findings have a failing test (scratchCopy); the epic's
// deferred bead keeps or reverts it. One with no scratch copy is the read-only
// read, which says why. The section starts with a line for each mode the
// branch's reads ran in (modeReads): the model, what that mode's reads cost, the
// findings they made (this read's and those fixed), and how many were fixed and
// declined, in the form --outcomes reads back (prePush); the next is the
// branch's rating (reading.rated). rd is the read itself, with each P1 and P2 an
// earlier read found among its findings, for what agy's paired read is set
// beside: one since fixed is still one Claude made.
func (s Ship) review(ctx context.Context, branch string, clauses []string) (section, said string, rd reading, refused bool) {
	answered := reviewPath(branch, ".answered")
	var st struct {
		Spent float64 // what reads cost before Modes was kept, which the next read's mode takes
		Modes map[string]*modeReads
		Seen  []seen
		Read  string // the commit the last read reached
	}
	if readJSON(answered, &st) != nil {
		n, _ := os.ReadFile(answered)
		_, _ = fmt.Sscan(string(n), new(int), &st.Spent) // an older file holds a count and the cost
	}
	r := Review{Base: "origin/main", branch: branch, clauses: clauses, vault: s.vault, proving: true}
	if st.Read != "" {
		if _, err := command(ctx, "git", "merge-base", "--is-ancestor", st.Read, "HEAD"); err == nil { // a rebase gets a whole read
			r.since, r.earlier = st.Read, st.Seen
		}
	}
	head, _ := command(ctx, "git", "rev-parse", "HEAD") // "" gets the next read a whole one
	rd, err := r.review(ctx)
	if err != nil { // an outage refuses nothing, but the section shows each clause unjudged
		judged, _ := s.judged(clauses, nil)
		return "review did not run: " + err.Error() + "\n" + rd.rated() + judged, "not reviewed: " + err.Error() + "\n", rd, false
	}
	if rd.model == "" {
		return rd.rated(), "", rd, false // nothing ran, so nothing to say
	}
	mark := ""
	if rd.proved {
		mark = proofMark
	}
	if st.Modes == nil {
		st.Modes = map[string]*modeReads{}
	}
	if st.Modes[mark] == nil {
		st.Modes[mark] = &modeReads{}
	}
	st.Modes[mark].Model = rd.model
	st.Modes[mark].Spent += rd.cost + st.Spent
	st.Spent = 0
	for i := range st.Seen {
		if st.Seen[i].By == nil { // kept before By was
			st.Seen[i].By = []string{mark}
		}
	}
	count := func(by []string, found, fixed, declined int) {
		for _, m := range by {
			st.Modes[m].found += found
			st.Modes[m].fixed += fixed
			st.Modes[m].declined += declined
		}
	}
	st.Read = head
	still := make([]bool, len(st.Seen)) // whether this read found it again
	var found, listed strings.Builder
	for _, f := range rd.findings {
		at := fmt.Sprintf("%s %s:%d %s", f.Severity, f.Path, f.Line, f.Title)
		if !f.blocks() {
			count([]string{mark}, 1, 0, 0)
			fmt.Fprintf(&listed, "- %s\n", at)
			continue
		}
		i := slices.IndexFunc(st.Seen, func(e seen) bool { return e.is(f) })
		if i >= 0 && i < len(still) {
			still[i] = true
		}
		if i < 0 {
			i, st.Seen = len(st.Seen), append(st.Seen, seen{Path: f.Path})
		}
		e := &st.Seen[i]
		e.Line = f.Line // lines shift with each fix
		e.Open = true
		e.Failing = e.Failing || rd.proved && f.Failing != ""
		if !slices.Contains(e.By, mark) {
			e.By = append(e.By, mark)
		}
		count(e.By, 1, 0, 0)
		if !slices.Contains(e.Titles, f.Title) {
			e.Titles = append(e.Titles, f.Title)
		}
		if why, ok := s.declined(e.Titles...); ok {
			count(e.By, 0, 0, 1)
			e.Open = false
			fmt.Fprintf(&listed, "- declined %s: %s\n", at, why)
		} else {
			refused = true
			fmt.Fprintf(&found, "%s\n  %s\n", at, f.Body)
			if f.Failing != "" {
				fmt.Fprintf(&found, "  failing test: %s\n", oneLine(f.Failing))
			}
		}
	}
	// A later read does not see a file no commit touched, so a finding left
	// open there stands, printed or not (R26).
	touched := map[string]bool{}
	if r.since != "" {
		names, _ := command(ctx, "git", "diff", "--name-only", r.since+"..HEAD")
		for name := range strings.Lines(names) {
			touched[strings.TrimSpace(name)] = true
		}
	}
	for i, again := range still {
		e := &st.Seen[i]
		switch {
		case again:
		case r.since != "" && e.Open && !touched[e.Path]:
			count(e.By, 1, 0, 0)
			at := fmt.Sprintf("%s:%d %s", e.Path, e.Line, e.Titles[len(e.Titles)-1])
			if why, ok := s.declined(e.Titles...); ok {
				count(e.By, 0, 0, 1)
				e.Open = false
				fmt.Fprintf(&listed, "- declined %s: %s\n", at, why)
			} else {
				refused = true
				fmt.Fprintf(&found, "%s\n  an earlier read found it and no commit since touched its file\n", at)
			}
		default:
			e.Open = false
			count(e.By, 1, 1, 0)
		}
	}
	j, _ := json.Marshal(st)
	_ = os.WriteFile(answered, j, 0o644) // unwritten, they go uncounted
	judged, unmet := s.judged(clauses, rd.verdicts)
	found.WriteString(unmet)
	if rd.readOnly != "" {
		listed.WriteString("read-only, no scratch copy: " + rd.readOnly + "\n")
	}
	var modes strings.Builder
	for _, m := range []string{proofMark, ""} {
		c := st.Modes[m]
		if c == nil {
			continue
		}
		fmt.Fprintf(&modes, "%s%s, $%.2f: %d findings, %d fixed, %d declined", c.Model, m, c.Spent, c.found, c.fixed, c.declined)
		if m == proofMark {
			failing := 0
			for _, e := range st.Seen {
				if e.Failing {
					failing++
				}
			}
			fmt.Fprintf(&modes, ", %d with a failing test", failing)
		}
		modes.WriteString("\n")
	}
	section = modes.String() + rd.rated() + listed.String() + judged
	said = found.String() + rd.String() + "\n"
	for _, e := range st.Seen {
		rd.findings = append(rd.findings, finding{Path: e.Path, Line: e.Line})
	}
	return section, said, rd, refused || unmet != ""
}

// proofMark follows the model on the section's line for reads in a scratch
// copy, so --outcomes counts those reads apart (proofReader).
const proofMark = "+test"

// modeReads is a branch's reads in one mode, in a scratch copy or read-only: the
// last one's model and what they all cost. The counts are this read's tally for
// the section's line, from the seen findings those reads made; they are not kept.
type modeReads struct {
	Model                  string
	Spent                  float64
	found, fixed, declined int
}

// pairedRead is the lines the Pre-push review section gains from agy reading
// the diff of HEAD against origin/main beside by, Claude's read, so --outcomes
// shows what a reader outside Claude's family adds (paired): on a medium or
// high diff, once a PR, while the rotation names agy. A later push keeps the
// lines in was, the open PR's body; a read that did not happen is tried again.
// It reads in a locked worktree that is then removed, and never refuses the
// push: it runs after Claude's read has passed, and a read that fails says so
// here and benches agy (agyFailed). In a client repo it says so and reads
// nothing (agyBarred). about is what the change means to do, a PR
// body; its Pre-push review section stays out, or agy would read Claude's
// findings before it judges the diff, and the read would measure nothing.
func pairedRead(ctx context.Context, branch, about string, by reading, was string) string {
	if kept := pairedLines(was); kept != "" {
		return kept
	}
	level, _, _ := strings.Cut(by.rating, ": ")
	if level != "medium" && level != "high" {
		return ""
	}
	if agyBarred {
		return pairedUnread + agyNoClient + "\n"
	}
	if !inRotation(agy) {
		return ""
	}
	if benched(time.Now())[agy.name] {
		return pairedUnread + "benched\n"
	}
	dir, remove, err := lockedWorktree(ctx, "sdlc-review-", "HEAD")
	if err != nil {
		return pairedUnread + oneLine(err.Error()) + "\n"
	}
	defer remove()
	about, _, _ = strings.Cut(about, "## Pre-push review")
	r := Review{Base: "origin/main", dir: dir, about: about}
	rd, err := r.agyReader(ctx)
	if err != nil {
		return pairedUnread + oneLine(err.Error()) + "\n"
	}
	read, cancel := context.WithTimeout(ctx, reviewWait)
	defer cancel()
	got, err := r.readBy(read, rd)
	if err != nil {
		said, _ := agyFailed(ctx, branch, err)
		return pairedUnread + oneLine(said) + "\n"
	}
	return pairedSection(got, by, time.Now())
}

// pairedUnread starts the line that says agy's paired read did not happen.
var pairedUnread = agy.name + " did not read it: "

// agyNoClient says why agy read nothing in a client repo.
const agyNoClient = "it reads no client repo"

// pairedSection is got, agy's read, as lines of the Pre-push review section
// that --outcomes reads back (pairedHead, pairedFinding): its model and when
// it was read, then each finding under agy's name, tagged only when by,
// Claude's read, has none at that place (seen.is), also when it has, and
// unpaired when Claude did not read the diff.
func pairedSection(got, by reading, at time.Time) string {
	var list strings.Builder
	only := 0
	for _, f := range got.findings {
		tag := "unpaired"
		if by.model != "" {
			tag = "also"
			if !slices.ContainsFunc(by.findings, func(c finding) bool { return seen{Path: c.Path, Line: c.Line}.is(f) }) {
				tag = "only"
				only++
			}
		}
		fmt.Fprintf(&list, "- %s %s %s %s:%d %s\n", agy.name, tag, f.Severity, f.Path, f.Line, oneLine(f.Title))
	}
	head := fmt.Sprintf("%s %s, read %s: %d findings", agy.name, got.model, at.UTC().Format(time.RFC3339), len(got.findings))
	if by.model != "" {
		head += fmt.Sprintf(", %d Claude's read did not make", only)
	}
	return head + "\n" + list.String()
}

// judged is the section's line for each clause, its verdict from vs, and
// what to print for each clause not met, or not judged, that no --despite
// names word for word; "" when there is none, so the push goes ahead. A
// verdict counts for a clause in the clause's words, or without its trailing
// test names, and prints the clause's words, which a --despite must name. Of
// several verdicts on a clause, one not met wins, whatever their order.
func (s Ship) judged(clauses []string, vs []verdict) (section, unmet string) {
	var b, u strings.Builder
	for _, c := range clauses {
		bare := trailingTests.ReplaceAllString(c, "")
		on := func(v verdict) bool { return v.Clause == c || v.Clause == bare }
		i := slices.IndexFunc(vs, func(v verdict) bool { return on(v) && !*v.Met })
		if i < 0 {
			i = slices.IndexFunc(vs, on)
		}
		line := "not judged: " + c
		if i >= 0 {
			v := vs[i]
			v.Clause = c
			line = v.String()
		}
		switch why, ok := s.declined(c); {
		case i >= 0 && *vs[i].Met:
			fmt.Fprintf(&b, "- %s\n", line)
		case ok:
			fmt.Fprintf(&b, "- declined, %s: %s\n", line, why)
		default:
			fmt.Fprintf(&b, "- %s\n", line)
			fmt.Fprintf(&u, "%s\n", line)
		}
	}
	return b.String(), u.String()
}

// seen is a P1 or P2 a read of the branch found: where it was last read,
// and each title it was read under, as the reviewer rewords it each read.
type seen struct {
	Path    string
	Line    int
	Titles  []string
	Open    bool     // the last read found it
	Failing bool     // a read proved it with a failing test
	By      []string // the modes whose reads found it (modeReads); it counts in each
}

// is reports whether f is the finding e: in its file, within 10 lines.
// Its limit: two findings within 10 lines of each other in one file are one.
func (e seen) is(f finding) bool { return e.Path == f.Path && max(e.Line-f.Line, f.Line-e.Line) <= 10 }

// declined is the why of the --despite that names one of titles, if one does.
func (s Ship) declined(titles ...string) (string, bool) {
	for _, d := range s.Despite {
		for _, t := range titles {
			if why, ok := strings.CutPrefix(d, t+":"); ok && strings.TrimSpace(why) != "" {
				return strings.TrimSpace(why), true
			}
		}
	}
	return "", false
}

// bumpPlugins readies each plugin the branch changes, in the checkout at
// root, for its merge: claude
// must validate it, and a manifest that names a version gets its patch
// number bumped, once per branch, in a commit of its own; claude keeps a
// cached copy whose version did not move. A manifest with no version is
// versioned by its commit, so every merge moves it.
func bumpPlugins(ctx context.Context, root string) error {
	diff, _ := command(ctx, "git", "diff", "--name-only", "origin/main...HEAD")
	var files []file
	for f := range strings.Lines(diff) {
		files = append(files, file{Path: strings.TrimSpace(f)})
	}
	read := func(p string) string { b, _ := os.ReadFile(filepath.Join(root, p)); return string(b) }
	plugins := ownedPlugins(read(".claude-plugin/marketplace.json"), read(".claude-plugin/plugin.json"))
	var bumped []string
	for _, o := range plugins {
		if !slices.Contains(touched([]owned{o}, files), o.name) {
			continue
		}
		if msg, err := exec.CommandContext(ctx, "claude", "plugin", "validate", filepath.Join(root, o.dir)).CombinedOutput(); err != nil {
			return fmt.Errorf("not shipped: claude plugin validate %s: %s", o.name, strings.TrimSpace(string(msg)))
		}
		manifest := filepath.Join(o.dir, ".claude-plugin", "plugin.json")
		have := read(manifest)
		was, _ := command(ctx, "git", "show", "origin/main:"+manifest)
		if v := manifestVersion(have); v == "" || v != manifestVersion(was) {
			continue
		}
		next, ok := bumpPatch(have)
		if !ok {
			return fmt.Errorf("not shipped: %s names a version that is not x.y.z", manifest)
		}
		if err := os.WriteFile(filepath.Join(root, manifest), []byte(next), 0o644); err != nil {
			return err
		}
		bumped = append(bumped, manifest)
	}
	if len(bumped) == 0 {
		return nil
	}
	if _, err := command(ctx, "git", append([]string{"-C", root, "add", "--"}, bumped...)...); err != nil {
		return err
	}
	_, err := command(ctx, "git", "-C", root, "commit", "-q", "-m", "chore: bump the version of each plugin this branch changes")
	return err
}

// manifestVersion is the version a plugin.json names, "" for none.
func manifestVersion(manifest string) string {
	var m struct{ Version string }
	_ = decode(manifest, &m)
	return m.Version
}

// bumpPatch is manifest with its x.y.z version's z one higher, the rest of
// the file as it was.
func bumpPatch(manifest string) (string, bool) {
	v := manifestVersion(manifest)
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return "", false
	}
	z, err := strconv.Atoi(parts[2])
	if err != nil {
		return "", false
	}
	next := parts[0] + "." + parts[1] + "." + strconv.Itoa(z+1)
	return strings.Replace(manifest, `"`+v+`"`, `"`+next+`"`, 1), true
}

// rateHead rates the PR of branch at the head just pushed, and writes the
// rating on it (rated), and is the PR so rated. GitHub can show the old head
// and its files, the old diff, for a few seconds after a push, so the PR is
// read again until it shows this head, for headWait. It says why when it
// cannot read the PR at this head; merge or the sweep rates it then.
func rateHead(ctx context.Context, branch string) (pr, error) {
	head, err := command(ctx, "git", "rev-parse", "HEAD")
	if err != nil {
		return pr{}, err
	}
	poll, cancel := context.WithTimeout(ctx, headWait)
	defer cancel()
	var last error // the last read's error, but for one cut off by headWait
	for {
		var p pr
		err := ghJSON(poll, &p, "pr", "view", branch, "--json", prFields)
		if err == nil && p.Head == head {
			return rated(ctx, p), nil
		}
		if poll.Err() == nil {
			last = err
		}
		select {
		case <-poll.Done():
			return p, cmp.Or(last, errors.New("GitHub did not show its new head within "+headWait.String()))
		case <-time.After(time.Second):
		}
	}
}

// headWait is how long ship waits for GitHub to show the head it pushed.
var headWait = 10 * time.Second

// askBot asks the bot whose turn p is (awaits) to review it, once, as soon
// as it is open, so a PR dk merges on GitHub has had its bot asked; merge
// and the sweep ask only when they run. A benched bot, or one whose limit
// notice is on p (benchNotices), is not asked. When no bot is free it
// runs the Claude reviewer instead (claudeReview). It says whom it asked,
// one line, or nothing.
func askBot(ctx context.Context, p pr) string {
	now := time.Now()
	checkQuotas(ctx, now)
	benchNotices(p, now)
	return askFree(ctx, p, benched(now))
}

// askFree is askBot once bench is known. agy, on its turn, reads p here; a
// read that fails benches it and p goes to whoever is next.
func askFree(ctx context.Context, p pr, bench map[string]bool) string {
	b, asked, ok := awaits(p, bench, time.Now())
	switch {
	case !ok || asked:
		return ""
	case b.name == claude.name:
		var said string
		if !bench[b.name] { // a spent week: its read would only fail
			said, _ = claudeReview(ctx, p, "") // its line carries the cost, for a sweep's builder (reviewCost)
		}
		more, _ := piStandsIn(ctx, p, bench, said)
		return said + more
	case b.name == agy.name:
		said, failed := agyReview(ctx, p)
		if failed {
			bench[b.name] = true
			return said + askFree(ctx, p, bench)
		}
		return said
	}
	if _, err := command(ctx, "gh", b.askArgs(strconv.Itoa(p.Number))...); err != nil {
		return "not asked " + b.name + ": " + err.Error() + "\n"
	}
	return "asked " + b.name + ": " + p.weight() + "\n"
}

// claudeReview has a fresh Claude read p's head checked out in dir ("" is
// this checkout) (Review), on the model p's rating names, and posts what it
// finds as one review. It says what it posted, with the review's cost and
// time, one line, or why it posted nothing, and what the read cost.
func claudeReview(ctx context.Context, p pr, dir string) (string, float64) {
	n := strconv.Itoa(p.Number)
	if by := reviewedBy(p); by != "" {
		return "#" + n + " is reviewed by " + by + ": posted nothing\n", 0
	}
	model := reviewModels[p.level()]
	if model == "" {
		return "#" + n + " is rated " + p.level() + ": no review\n", 0
	}
	// the diff against p's own base, so a stacked PR is read without its parent
	rd, err := Review{Base: "origin/" + p.Base, dir: dir, branch: p.Branch}.read(ctx, model)
	if err != nil {
		return claudeUnread + err.Error() + "; the next sweep, or sdlc review --pr " + n + ", tries again\n", rd.cost
	}
	return postRead(ctx, p, claude.name, rd), rd.cost
}

// postRead posts name's read rd on p and says so, one line, or why it did
// not: the read takes minutes, in which a sweep or another session may have
// posted its own, and with one reviewer per PR the later read posts nothing.
func postRead(ctx context.Context, p pr, name string, rd reading) string {
	n := strconv.Itoa(p.Number)
	if fresh, _, err := readPR(ctx, n); err == nil {
		if by := reviewedBy(fresh); by != "" {
			return "#" + n + " was reviewed by " + by + " while " + name + " read it: posted nothing\n"
		}
	}
	if err := postReview(ctx, p, rd); err != nil {
		return "not posted, " + name + "'s review: " + err.Error() + "; the next sweep, or sdlc review --pr " + n + ", tries again\n"
	}
	return rd.String() + ", posted on #" + n + "\n"
}

// agyReview has agy read p's head in a locked worktree of its own, which it
// removes after, and posts what it finds as one review: agy edits nothing,
// and anything it did edit goes with the worktree. It says what it posted, or
// why not, one line. A read that fails or prints no findings to read
// benches agy for silentFor, as a silence does, and failed is true, so the
// caller passes p on; a PR or repo sdlc could not prepare benches no one.
func agyReview(ctx context.Context, p pr) (said string, failed bool) {
	dir, remove, err := headWorktree(ctx, p)
	if err != nil {
		return "not reviewed by " + agy.name + ": " + err.Error() + "\n", false
	}
	defer remove()
	r := Review{Base: "origin/" + p.Base, dir: dir, about: p.Body}
	rd, err := r.agyReader(ctx)
	if err != nil {
		return "not reviewed by " + agy.name + ": " + err.Error() + "\n", false
	}
	read, cancel := context.WithTimeout(ctx, reviewWait)
	defer cancel()
	got, err := r.readBy(read, rd)
	if err != nil {
		return agyFailed(ctx, p.name(), err)
	}
	return postRead(ctx, p, agy.name, got), false
}

// agyFailed benches agy for silentFor for a read of what, a PR or a branch,
// that ended in err, or until its quota resets when the read ended on that
// (agySpent), and says so. A read stopped because ctx, the caller's,
// ended is no fault of agy's: it benches no one and a PR is not passed on.
func agyFailed(ctx context.Context, what string, err error) (said string, failed bool) {
	if ctx.Err() != nil {
		return "not reviewed by " + agy.name + ": stopped: " + err.Error() + "\n", false
	}
	b := bench{name: agy.name, until: time.Now().Add(silentFor).Local().Format(benchStamp), why: "its read of " + what + " failed: " + err.Error(), kind: silentBench}
	said = err.Error()
	if left, words := agySpent(err); left > 0 {
		b.until, b.why, b.kind = time.Now().Add(left).Local().Format(benchStamp), words, limitBench
		said = words
	}
	writeBench(b)
	return agy.name + " benched until " + b.until + ": " + said + "\n", true
}

// agyQuotaOut is agy's error when its quota is spent: "Individual quota
// reached. ... Resets in 127h50m43s."
var agyQuotaOut = regexp.MustCompile(`quota reached.*Resets in ([0-9hms]+)\b`)

// agySpent is how long until agy's quota resets, and agy's words for it, when
// the read that ended in err ended on agyQuotaOut in the result its log, named
// after err's "see", holds. Only a result is read: agy's answer may quote the
// words, as on a diff of this code.
func agySpent(err error) (time.Duration, string) {
	_, log, _ := strings.Cut(err.Error(), ", see ")
	data, _ := os.ReadFile(log)
	for line := range strings.Lines(string(data)) {
		var e struct {
			Event  string `json:"event"`
			Result struct {
				Status string `json:"status"`
				Error  string `json:"error"`
			} `json:"result"`
		}
		if json.Unmarshal([]byte(line), &e) != nil || e.Event != "result" || e.Result.Status == "SUCCESS" {
			continue
		}
		if m := agyQuotaOut.FindStringSubmatch(e.Result.Error); m != nil {
			if left, err := time.ParseDuration(m[1]); err == nil {
				return left, e.Result.Error
			}
		}
	}
	return 0, ""
}

// claudeReviewAt is claudeReview on p's head checked out in a locked worktree of
// its own, which it removes after, so the sweep's checkout stays as it is.
func claudeReviewAt(ctx context.Context, p pr) (string, float64) {
	if reviewModels[p.level()] == "" {
		return claudeReview(ctx, p, "") // rated none: it says so, with no worktree and no claude
	}
	dir, remove, err := headWorktree(ctx, p)
	if err != nil {
		return claudeUnread + err.Error() + "\n", 0
	}
	defer remove()
	return claudeReview(ctx, p, dir)
}

// claudeUnread starts the line that says Claude's read of a PR did not happen.
const claudeUnread = "not reviewed by claude: "

// piStandsIn is pi's review of p (piReview) when no preferred reader can run:
// said is what Claude's read said, "" when its spent week kept it from running,
// and every bot in the rotation is benched or passed over for its silence on p
// (silences, as awaits passes it over). Otherwise it does nothing: a Claude
// review that ran, or a stopped caller, leaves pi unasked.
func piStandsIn(ctx context.Context, p pr, out map[string]bool, said string) (string, float64) {
	silent := silences(p, time.Now())
	free := func(b bot) bool {
		return !out[b.name] && !slices.ContainsFunc(silent, func(s bench) bool { return s.name == b.name })
	}
	if said != "" && !strings.HasPrefix(said, claudeUnread) || ctx.Err() != nil || slices.ContainsFunc(rotation, free) {
		return "", 0
	}
	return piReview(ctx, p)
}

// piReview has pi read p's head in a locked worktree of its own, which it
// removes after, on each of piModels until one answers, and posts what it finds
// as one review. It says what it posted, with what it cost. In a client repo
// it runs nothing, and with no answer from any model it posts nothing: in
// both, p says that no reviewer was free (noneFree), and with every model
// failed pi sits out silentFor, recorded in benchFile as a bot's bench is. What it cost counts a model that billed
// and then failed.
func piReview(ctx context.Context, p pr) (string, float64) {
	if clientRepo(ctx) {
		return noneFree(ctx, p, "pi reads no client repo"), 0
	}
	if benched(time.Now())[pi.name] {
		return noneFree(ctx, p, "pi's models failed and it sits out four hours"), 0
	}
	dir, remove, err := headWorktree(ctx, p)
	if err != nil {
		return "not reviewed by " + pi.name + ": " + err.Error() + "\n", 0
	}
	defer remove()
	r := Review{Base: "origin/" + p.Base, dir: dir, about: p.Body}
	var said string
	var spent float64
	for _, model := range piModels {
		rd, err := r.piReader(ctx, model)
		if err != nil {
			return said + "not reviewed by " + pi.name + ": " + err.Error() + "\n", spent
		}
		read, cancel := context.WithTimeout(ctx, reviewWait)
		got, err := r.readBy(read, rd)
		cancel()
		spent += got.cost
		if err == nil {
			got.cost = spent
			return said + postRead(ctx, p, pi.name, got), spent
		}
		said += "not reviewed by " + pi.name + "/" + rd.model + ": " + err.Error() + "\n"
		if ctx.Err() != nil {
			return said, spent
		}
	}
	// a pass that bills and fails is not bought again by each sweep, as a
	// failed agy read is not; the note says what it cost, as no review will
	writeBench(bench{name: pi.name, until: time.Now().Add(silentFor).Local().Format(benchStamp), why: "its models failed on " + p.name(), kind: silentBench})
	return said + noneFree(ctx, p, fmt.Sprintf("pi's models failed, for $%.2f", spent)), spent
}

// noneFreeNote starts the comment that says no reviewer was free for a PR.
const noneFreeNote = "No reviewer was free"

// noneFree posts, once, the comment that says p has no reviewer: each bench,
// that Claude could not review it, and why, which is pi's part. It says so,
// one line.
func noneFree(ctx context.Context, p pr, why string) string {
	n := strconv.Itoa(p.Number)
	said := "no reviewer free for #" + n + ": " + why + "\n"
	if settled(p) {
		return said
	}
	var out []string
	for _, b := range benches(time.Now()) {
		out = append(out, b.String())
	}
	out = append(out, "Claude could not review it", why)
	if _, err := command(ctx, "gh", "pr", "comment", n, "--body", noneFreeNote+": "+strings.Join(out, ", ")); err != nil {
		return said + "not posted, that no reviewer was free: " + err.Error() + "\n"
	}
	return said
}

// headWorktree fetches p, its base too so the diff is p's alone, and adds a
// locked worktree of its head, and returns it and the func that removes it.
func headWorktree(ctx context.Context, p pr) (dir string, remove func(), err error) {
	if _, err := command(ctx, "git", "fetch", "-q", "origin", p.Base, p.Branch); err != nil {
		return "", nil, err
	}
	return lockedWorktree(ctx, "sdlc-review-", p.Head)
}

// lockedWorktree adds a temp worktree of rev, detached and locked so that
// tidy keeps it while a review or test run reads it, and returns it and the
// func that removes it; a locked one takes --force twice.
func lockedWorktree(ctx context.Context, prefix, rev string) (dir string, remove func(), err error) {
	dir, err = os.MkdirTemp("", prefix)
	if err != nil {
		return "", nil, err
	}
	remove = func() {
		_, _ = command(context.WithoutCancel(ctx), "git", "worktree", "remove", "--force", "--force", dir)
		_ = os.RemoveAll(dir)
		_, _ = command(context.WithoutCancel(ctx), "git", "worktree", "prune")
	}
	if _, err = command(ctx, "git", "worktree", "add", "-q", "--lock", "--detach", dir, rev); err != nil {
		remove()
		return "", nil, err
	}
	return dir, remove, nil
}

// postReview posts rd on p as one review from dk's login whose first
// line names the reviewer (rd.mark), with a comment on each finding's line. GitHub
// refuses the whole review (HTTP 422) when a finding's line is not in the diff; then
// each finding goes up as a comment of its own: on its line, else on its
// file, else on p's first file, saying where it is. Each is so a thread,
// which merge waits on (unanswered). The summary review, which marks p as
// reviewed, goes up last, and only when every finding is on p. When one
// cannot be posted, no summary is, and the error names it, so nothing marks
// p reviewed and the next read posts again; a finding already up may then
// be posted twice, each copy a thread that gets answered.
func postReview(ctx context.Context, p pr, rd reading) error {
	mark := rd.mark + rd.model
	post := func(path string, payload map[string]any) error {
		payload["commit_id"] = p.Head
		in, _ := json.Marshal(payload)
		cmd := exec.CommandContext(ctx, "gh", "api", "--method", "POST", "repos/{owner}/{repo}/pulls/"+strconv.Itoa(p.Number)+path, "--input", "-")
		cmd.Stdin = bytes.NewReader(in)
		if msg, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("gh api: %w: %s", err, strings.TrimSpace(string(msg)))
		}
		return nil
	}
	comments := []map[string]any{} // GitHub takes [] for no comments, not null
	for _, f := range rd.findings {
		comments = append(comments, map[string]any{"path": f.Path, "line": f.Line, "body": mark + " · " + f.Severity + " · " + f.Title + "\n\n" + f.Body})
	}
	head := mark
	if rd.mark == pi.mark { // pi bills per call, so --outcomes reads its cost from here (piCost)
		head += fmt.Sprintf("\n\ncost $%.4f", rd.cost)
	}
	body := head + "\n\nnone found"
	if len(comments) > 0 {
		body = fmt.Sprintf("%s\n\n%d findings, each on its line", head, len(comments))
	}
	err := post("/reviews", map[string]any{"event": "COMMENT", "body": body, "comments": comments})
	if err == nil || len(comments) == 0 || !strings.Contains(err.Error(), "HTTP 422") {
		return err // only a refused line falls back; any other failure posted nothing, so the next read posts it all
	}
	var failed []string
	for i, c := range comments {
		f := rd.findings[i]
		err := post("/comments", c)
		if err != nil {
			err = post("/comments", map[string]any{"path": f.Path, "subject_type": "file", "body": c["body"]})
		}
		if err != nil && len(p.Files) > 0 {
			err = post("/comments", map[string]any{"path": p.Files[0].Path, "subject_type": "file", "body": fmt.Sprintf("%s\n\nat %s:%d, outside this PR's diff", c["body"], f.Path, f.Line)})
		}
		if err != nil {
			failed = append(failed, fmt.Sprintf("%s %s:%d %s: %s", f.Severity, f.Path, f.Line, f.Title, oneLine(err.Error())))
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("%d of %d findings could not be posted: %s", len(failed), len(comments), strings.Join(failed, "; "))
	}
	return post("/reviews", map[string]any{"event": "COMMENT", "body": fmt.Sprintf("%s\n\n%d findings, each a comment of its own", head, len(comments)), "comments": []any{}})
}

// checkBody refuses a PR body, as the session wrote it, that lacks one of a
// bead's acceptance clauses word for word, so the PR reads without its
// bead, and one that holds a Pre-push review section, which ship alone
// writes, so the builder cannot write the verdicts (R26). It names every fault, one a line, so one run
// tells the writer all of them. It is the one check of a PR's shape: the
// guard sends gh pr create here.
func checkBody(text string, closes []bead) error {
	var faults []error
	if slices.ContainsFunc(strings.Split(text, "\n"), func(l string) bool { return strings.TrimSpace(l) == "## Pre-push review" }) { // the heading, not the words in prose
		faults = append(faults, errors.New("not shipped: the body holds a Pre-push review section; ship writes it, so leave it out"))
	}
	for _, c := range closes {
		for _, clause := range acceptance(c) {
			if !strings.Contains(text, clause) {
				faults = append(faults, fmt.Errorf("not shipped: the body lacks an acceptance clause of %s, word for word: %s", c.ID, clause))
			}
		}
	}
	return errors.Join(faults...)
}

// withCloses is text with a Closes line for each bead under it.
func withCloses(text string, closes []bead) string {
	var b strings.Builder
	b.WriteString(strings.TrimSpace(text) + "\n")
	for i, c := range closes {
		if i == 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "Closes: %s\n", c.ID)
	}
	return b.String()
}

// acceptance is b's acceptance clauses, one a line, each without its list
// mark.
func acceptance(b bead) []string {
	var cs []string
	for c := range strings.SplitSeq(b.Acceptance, "\n") {
		if c = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(c), "- ")); c != "" {
			cs = append(cs, c)
		}
	}
	return cs
}
