package main

import (
	"bytes"
	"cmp"
	"context"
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
// fixed nor declined (sdlc-c6t.3, R26). Before any of these, golangci-lint
// reads the packages the change touches, and its findings stop the ship
// (preLint, sdlc-xh8u). Given --commit, it
// first commits what is staged, so the check and the review read that
// commit; a refusal after it keeps it. After the review, a simplify read on
// haiku says what the diff could cut. It goes in the body and
// on stdout, and refuses nothing.
type Ship struct {
	Commit  string   `type:"existingfile" placeholder:"FILE" help:"A file holding a commit message: commit what is staged with it first."`
	Closes  []string `required:"" help:"The beads the PR closes, or none."`
	Title   string   `required:"" help:"The PR's title: the bead's title behind its type, as in 'feat: …'."`
	NoCheck bool     `help:"Push without make check, and let CI run it. A ship does this by itself when another ship holds or waits on the machine's test lock."`
	Despite []string `sep:"none" help:"A finding of the review declined, as '<finding title>: <why it stands>', or an acceptance clause it judges not met, as '<the clause>: <why>', or 'tests: <why>' for a clause's test that passes on origin/main, or '<phrase>: <why>' for a phrase the project's terms avoid; once for each."`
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
	if branch == branchMain || branch == "" {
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
	if err := errors.Join(titleErr, err); err != nil {
		return err
	}
	if err := preLint(ctx, out, root, s.Commit != ""); err != nil {
		return err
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
	if err := checkBase(ctx, out, branch, open); err != nil {
		return err
	}
	if err := bumpPlugins(ctx, root); err != nil {
		return err
	}
	if s.NoCheck {
		fmt.Fprintln(out, "make check skipped (--no-check): CI runs it")
	} else if err := makeCheck(ctx, out, root); err != nil {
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
	ran, err = s.redFirst(ctx, root, branch, names)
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
	var loose, words strings.Builder
	for ic := range judge {
		c := &judge[ic]
		clauses = append(clauses, acceptance(*c)...)
		words.WriteString(linesDkReads(*c))
		for _, l := range unquoted(ctx, *c) {
			if _, ok := s.declined(l); !ok {
				fmt.Fprintf(&loose, "%s\n", l)
			}
		}
	}
	if loose.Len() > 0 {
		_ = write(out, loose.String())
		return errors.New("not shipped: a golden file adds a line its bead does not quote: quote it on the bead for dk's yes, or ship again with --despite '<path>: <line>: <why it stands>'")
	}
	section, reviewed, refused, capped := s.review(ctx, branch, clauses, words.String())
	if refused {
		_ = write(out, reviewed)
		return errors.New("not shipped: fix each in a commit, or ship again with --despite '<finding title or clause>: <why it stands>' for each you decline")
	}
	var simple string
	if !capped { // past the cap, a ship spends nothing on a model
		simple, err = simplify(ctx, "origin/main", branch) // reports; never refuses
		if err != nil {
			reviewed += "a simplify read did not happen: " + err.Error() + "\n"
		}
		reviewed += simple
	}
	var body string
	if fresh {
		body = withCloses(strings.TrimSpace(string(text))+"\n\n## Pre-push review\n\n"+section+simple, closes)
	} else {
		body = withSection(open[0].Body, section+simple)
	}
	if len(open) > 0 { // #689 on mnemd merged while its ship ran
		if p, _ := finished(ctx, branch, open[0].Number); p.State == prMerged { // a gh error here stops nothing: the push goes
			return fmt.Errorf("not shipped: #%d merged while this ship ran: the commit is kept; put it on a new branch from origin/main", p.Number)
		}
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
		n := strconv.Itoa(open[0].Number)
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
// this head, as GitHub may not show the rating yet. It waits for nothing.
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
	return said + stepLine(n.stage, n.why, n.do, plain, 1000)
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

// docsSet is repo-standard's docs-only set (rule ci-docs-skip), the same
// pattern as the repo's CI detect job in .github/workflows/check.yml: a diff
// whose every path matches it runs no make check.
var docsSet = regexp.MustCompile(`(\.md$|^docs/|^\.beads/|^\.claude/|^\.gitignore$|^LICENSE$)`)

// gateInputs are paths in the docs set that make check reads: skill text,
// the spec and the always-on files are inputs of its tests and budget, so a
// change to one is not docs. Keep it in step with check.yml's detect job.
var gateInputs = regexp.MustCompile(`^(skills/|SPEC\.md$|README\.md$|AGENTS\.md$|CLAUDE\.md$|REVIEWERS\.md$)`)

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
func ciChecks(root string) bool {
	files, _ := filepath.Glob(filepath.Join(root, ".github", "workflows", "*.y*ml"))
	for _, f := range files {
		if b, err := os.ReadFile(f); err == nil && runsCheck.Match(b) {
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

// bumpPlugins readies each plugin the branch changes, in the checkout at
// root, for its merge: claude
// must validate it, and a manifest that names a version gets its patch
// number bumped, once per branch, in a commit of its own; claude keeps a
// cached copy whose version did not move. A manifest with no version is
// versioned by its commit, so every merge moves it.
func bumpPlugins(ctx context.Context, root string) error {
	diff, _ := command(ctx, "git", "diff", "--name-only", "origin/main...HEAD")
	read := func(p string) string { b, _ := os.ReadFile(filepath.Join(root, p)); return string(b) }
	plugins := ownedPlugins(read(".claude-plugin/marketplace.json"), read(".claude-plugin/plugin.json"))
	var bumped []string
	for _, o := range touched(plugins, diff) {
		if msg, err := exec.CommandContext(ctx, "claude", "plugin", "validate", filepath.Join(root, o.dir)).CombinedOutput(); err != nil { //nolint:gosec // claude and its subcommand are fixed; the dir is a plugin dir of this repo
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
		if err := os.WriteFile(filepath.Join(root, manifest), []byte(next), 0o644); err != nil { //nolint:gosec // a file in the checkout, as readable as its neighbors
			return err
		}
		bumped = append(bumped, manifest)
		// agy reads a second manifest at the plugin's root; it moves with
		// claude's when it named the same version.
		twin := filepath.Join(o.dir, "plugin.json")
		if next, ok := bumpTwin(read(twin), manifestVersion(have)); ok {
			if err := os.WriteFile(filepath.Join(root, twin), []byte(next), 0o644); err != nil { //nolint:gosec // a file in the checkout, as readable as its neighbors
				return err
			}
			bumped = append(bumped, twin)
		}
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

// bumpTwin is a root plugin.json bumped as its .claude-plugin twin was, when
// it names the version the twin had; false for no file or another version.
func bumpTwin(twin, was string) (string, bool) {
	if was == "" || manifestVersion(twin) != was {
		return "", false
	}
	return bumpPatch(twin)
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

// checkBody refuses a PR body, as the session wrote it, that lacks one of a
// bead's acceptance clauses word for word, so the PR reads without its
// bead, and one that holds a Pre-push review section, which ship alone
// writes, so the builder cannot write the verdicts (R26). It names every fault, one a line, so one run
// tells the writer all of them.
func checkBody(text string, closes []bead) error {
	var faults []error
	if slices.ContainsFunc(strings.Split(text, "\n"), func(l string) bool { return strings.TrimSpace(l) == "## Pre-push review" }) { // the heading, not the words in prose
		faults = append(faults, errors.New("not shipped: the body holds a Pre-push review section; ship writes it, so leave it out"))
	}
	for ic := range closes {
		c := &closes[ic]
		for _, clause := range acceptance(*c) {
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
	for i := range closes {
		c := &closes[i]
		if i == 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "Closes: %s\n", c.ID)
	}
	return b.String()
}

// goldenLine finds a bead's golden file, "Golden: `<path>`", the repo's
// file that pins the lines a person reads (R44): in its body's Lines dk
// reads section, or, on a bead filed before that section, its acceptance
// criteria.
var goldenLine = regexp.MustCompile("(?m)^[ \t]*(?:[-*] )?Golden: *`?([^`\n]*[^`\n \t])`?[ \t]*$")

// unquoted is each line the branch adds to b's golden file, a path from the
// repo's root, that b's body and acceptance criteria do not quote whole, in
// double quotes, as "<path>: <line>", and a golden file missing at HEAD, or
// whose diff fails, as "<path>: <why>".
func unquoted(ctx context.Context, b bead) []string {
	var out []string
	said := b.Description + "\n" + b.Acceptance
	for _, m := range goldenLine.FindAllStringSubmatch(said, -1) {
		if _, err := command(ctx, "git", "cat-file", "-e", "HEAD:"+m[1]); err != nil {
			out = append(out, m[1]+": no such file at HEAD")
			continue
		}
		diff, err := command(ctx, "git", "diff", "-U0", "--no-color", "--no-ext-diff", "origin/main...HEAD", "--", ":/"+m[1])
		if err != nil {
			out = append(out, m[1]+": "+err.Error())
			continue
		}
		_, hunks, _ := strings.Cut(diff, "\n@@") // past the +++ header
		for line := range strings.Lines(hunks) {
			raw := strings.TrimRight(strings.TrimPrefix(line, "+"), "\r\n") // a quote may keep the line's indent
			text := strings.TrimSpace(raw)
			if strings.HasPrefix(line, "+") && text != "" && !strings.Contains(said, `"`+text+`"`) && !strings.Contains(said, `"`+raw+`"`) {
				out = append(out, m[1]+": "+text)
			}
		}
	}
	return out
}

// linesDkReads is the section of b's body headed "## Lines dk reads": the
// lines a person reads that b's change adds or alters, quoted, and the
// Golden line that pins them; "" when b's body has none.
func linesDkReads(b bead) string {
	_, rest, ok := strings.Cut("\n"+b.Description, "\n## Lines dk reads\n")
	if !ok {
		return ""
	}
	if i := strings.Index(rest, "\n## "); i >= 0 {
		rest = rest[:i]
	}
	return b.ID + ":\n" + strings.TrimSpace(rest) + "\n"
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

// finished is the PR for branch, numbered n or of any number when n is 0,
// that is no longer open, or the zero pr.
func finished(ctx context.Context, branch string, n int) (pr, error) {
	var all []pr
	if err := ghJSON(ctx, &all, "pr", "list", "--state", "all", "--head", branch, "--json", "number,state"); err != nil {
		return pr{}, err
	}
	for i := range all {
		if all[i].State != prOpen && (n == 0 || all[i].Number == n) {
			return all[i], nil
		}
	}
	return pr{}, nil
}

// checkBase refuses, before make check or a review, a branch whose PR merged
// or closed, with no open PR beside it, or that conflicts with origin/main
// as just fetched. A branch merely behind main merges clean: sdlc merge
// brings it up. A fetch that fails says so and checks no conflict (sdlc-tatu).
func checkBase(ctx context.Context, out io.Writer, branch string, open []pr) error {
	if len(open) == 0 {
		p, err := finished(ctx, branch, 0)
		switch {
		case err != nil:
			return err
		case p.State == prMerged:
			return fmt.Errorf("not shipped: #%d for %s already merged: put the new commits on a new branch from origin/main", p.Number, branch)
		case p.State == "CLOSED":
			return fmt.Errorf("not shipped: #%d for %s was closed unmerged: gh pr reopen %[1]d, or ship from a new branch", p.Number, branch)
		}
	}
	if _, err := command(ctx, "git", "fetch", "origin"); err != nil {
		return write(out, fmt.Sprintf("origin not fetched: %v; the base is not checked\n", err))
	}
	_, err := command(ctx, "git", "merge-tree", "--write-tree", "origin/main", "HEAD")
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return fmt.Errorf("not shipped: %[1]s conflicts with origin/main: rebase %[1]s onto origin/main, then ship again", branch)
	}
	return nil
}
