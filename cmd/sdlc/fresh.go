package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dkoosis/sdlc"
)

// Review has a Claude that wrote none of the branch read its diff against
// Base, as skills/review tells it, and prints the defects it finds, one a
// line (sdlc-c6t.2). It posts nothing; its exit status is what an agent, or
// ship, acts on: 1 for a P1 or P2, 2 when there is no review to read.
type Review struct {
	Base    string   `default:"main" help:"The branch the diff is taken against."`
	PR      int      `help:"Post the review of the Claude review on this open PR instead, read at its head in a worktree of its own."`
	dir     string   // the checkout claude reads; "" is this one
	branch  string   // the branch read in dir, named to the reviewer when dir is detached at a PR's head
	clauses []string // the acceptance clauses the reviewer judges, word for word (ship's, R26)
	words   string   // each bead's Lines dk reads section, which the reviewer compares with its golden file (R44); "" for none
	vault   string   // where the project's terms are read; "" gives the reviewer none
	since   string   // the commit an earlier read reached, so this one reads only what came after; "" reads the whole diff
	earlier []seen   // what the earlier reads found, for this one to check again
	proving bool     // ship's: a medium or high diff is read in a scratch copy, with go test (scratchCopy)
	scratch string   // the scratch copy this read runs in, which it may write under; "" is a read-only read
}

// reader is who reads a diff: its name, the model it reads on and the mark
// its review posts under; argv and what goes on its stdin; the extension of
// the log under review/; and how to read its answer, cost and model ("": model) from its output.
type reader struct {
	name, model, mark, ext string
	argv                   []string
	in                     string
	answer                 func(io.Reader) (text string, cost float64, ranOn string)
}

// reviewWait is the longest a review may run before it is stopped.
// SDLC_REVIEW_WAIT, a test's, shortens it.
var reviewWait = func() time.Duration {
	if d, err := time.ParseDuration(os.Getenv("SDLC_REVIEW_WAIT")); err == nil {
		return d
	}
	return 10 * time.Minute
}()

// reviewModels is the model that reads a diff at each rating (sdlc-c6t); a
// diff rated none gets no review. Medium gets opus: its PRs were reworked
// more than high's (sdlc-qas).
var reviewModels = map[string]string{"low": "haiku", "medium": "opus"}

// reviewTools is all the reviewer may run: reads, and the commands its
// skill names that write nothing. Any other call is refused (dontAsk). bd
// comments, bd list, gh api and git -C stay off it: each has a form that
// writes, and a wildcard cannot leave that form out.
const reviewTools = "Read,Grep,Glob,Bash(git diff *),Bash(git log *),Bash(git show *)," +
	"Bash(gh pr diff *),Bash(gh pr view *),Bash(gh pr list *),Bash(bd show *),Bash(mnemd recall *)," +
	"Bash(snipe impact *),Bash(snipe callers *),Bash(snipe tests *),Bash(snipe pack *),Bash(snipe pkg *)"

// reviewDeny is refused whatever reviewTools allows: git diff, log and show
// write any path given --output, which their wildcards let through. A read
// through dispatch gets dispatch's own deny; each claude -p read passes this.
const reviewDeny = "Bash(git * --output*)"

// proofTools is what a read in the scratch copy at dir may run beyond
// reviewTools: go test, and edits under dir alone, which also cover Write (read
// from a run on 2026-10-31). A test it writes runs as any code does, so this is
// for ship's own read of dk's branches and no other.
func proofTools(dir string) string {
	return reviewTools + ",Bash(go test *),Edit(/" + dir + "/**)"
}

// proofSaid is what a read in the scratch copy at dir is told (skills/review,
// A scratch copy).
func proofSaid(dir string) string {
	return "This read has a scratch copy of the branch: your working directory, " + dir + ".\n"
}

// proofTestLines is the most test lines a diff may change and still be read in
// a scratch copy: #445 changed 1,753 and its read stopped at reviewWait, so the
// PR shipped unreviewed (sdlc-rypz.11).
const proofTestLines = 500

// errNoModule says a branch has no go.mod at its root, so go test cannot prove
// anything in it: not a fault, and its read-only read says nothing of it.
var errNoModule = errors.New("no go.mod")

// scratchCopy is a locked worktree of HEAD for a read to write a proof test in,
// and the func that removes it: detached, so a commit made there moves no
// branch. Its path has symlinks resolved, as claude's permission rules read one
// (macOS's temp dir is one). It fails when go does not run, the worktree cannot
// be added or HEAD holds no go.mod, and a caller then reads read-only.
func scratchCopy(ctx context.Context) (dir string, remove func(), err error) {
	if _, err := command(ctx, "go", "version"); err != nil {
		return "", nil, fmt.Errorf("go does not run: %w", err)
	}
	dir, remove, err = lockedWorktree(ctx, "sdlc-proof-", "HEAD")
	if err != nil {
		return "", nil, err
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err == nil {
		_, err = os.Stat(filepath.Join(resolved, "go.mod"))
	}
	switch {
	case errors.Is(err, os.ErrNotExist):
		err = errNoModule
	case err == nil:
		return resolved, remove, nil
	}
	remove()
	return "", nil, err
}

// finding is one defect the reviewer reports, one JSON object a line, as
// skills/review/SKILL.md fixes it; the line {"findings":0} says it found none.
type finding struct {
	Path     string `json:"path"`
	Line     int    `json:"line"`
	Severity string `json:"severity"`
	Title    string `json:"title"`
	Body     string `json:"body"`
	Failing  string `json:"failing"` // the proof test that fails on it, from a read in a scratch copy
}

// sevDK is the severity of a finding that leaves the PR for dk, its title
// the reason (SPEC.md R35): not a defect, and it stops no push.
const sevDK = "dk"

// blocks is whether f stops a push: a P1 or a P2.
func (f finding) blocks() bool { return f.Severity == "P1" || f.Severity == "P2" }

// verdict is the reviewer's judgment of one acceptance clause, one JSON
// object a line beside the findings: met or not, its proof, and whether the
// tests under- or over-specify it (R26).
type verdict struct {
	Clause string `json:"clause"`
	Met    *bool  `json:"met"`
	Proof  string `json:"proof"`
	Tests  string `json:"tests"`
}

// String is v as the Pre-push review section lists it, on one line: the
// section ends at a blank line (withSection).
func (v verdict) String() string {
	met := "met"
	if !*v.Met {
		met = "not met"
	}
	return fmt.Sprintf("%s: %s: %s; tests: %s", met, v.Clause, oneLine(v.Proof), oneLine(v.Tests))
}

// run prints each finding, then the review's cost, time and model, and
// returns the exit status: 1 when a finding blocks, 2 when there is no
// review to read, and why.
func (r Review) run(ctx context.Context, out io.Writer) int {
	if r.PR != 0 {
		return r.post(ctx, out)
	}
	rd, err := r.review(ctx)
	if err != nil {
		_ = write(out, "not reviewed: "+err.Error()+"\n")
		return 2
	}
	code := 0
	var b strings.Builder
	for _, f := range rd.findings {
		fmt.Fprintf(&b, "%s %s:%d %s\n", f.Severity, f.Path, f.Line, f.Title)
		if f.blocks() {
			code = 1
		}
	}
	if write(out, b.String()+rd.String()+"\n") != nil {
		return 2
	}
	return code
}

// post is run's --pr: it posts the review of the reviewer the engine runs
// whose turn PR r.PR is (claudeReviewAt) and says what it posted,
// and returns 2 when it posted none.
func (r Review) post(ctx context.Context, out io.Writer) int {
	p, _, err := readPR(ctx, strconv.Itoa(r.PR))
	if err != nil {
		_ = write(out, "not reviewed: "+err.Error()+"\n")
		return 2
	}
	// only a PR that awaits a reviewer the engine runs gets one: not one a
	// paid bot can take, nor one merged or closed
	now := time.Now()
	b, _, ok := awaits(p, benched(now), now)
	var why string
	switch {
	case p.State == prMerged || p.State == prClosed:
		why = "it is " + strings.ToLower(p.State)
	case !ok && reviewedBy(p) != "":
		why = "it is reviewed by " + reviewedBy(p)
	case p.level() == levelNone:
		_ = write(out, "#"+strconv.Itoa(r.PR)+" is rated none: no review\n")
		return 0
	case !ok:
		why = "its rating calls for none"
	case b.name != claude.name:
		why = "it is " + b.name + "'s turn"
	}
	if why != "" {
		_ = write(out, "#"+strconv.Itoa(r.PR)+" gets no Claude review: "+why+"\n")
		return 2
	}
	said, _ := claudeReviewAt(ctx, p)
	if write(out, said) != nil || !strings.Contains(said, "posted on #") {
		return 2
	}
	return 0
}

// laterRead is what a read after the branch's first is told: the commit the
// last read reached and each earlier finding (A later read, in the skill).
func (r Review) laterRead() string {
	if r.since == "" {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "This is a later read. The earlier read reached %s.\n", r.since)
	for _, e := range r.earlier {
		fmt.Fprintf(&b, "Earlier finding: %s:%d %s\n", e.Path, e.Line, strings.Join(e.Titles, " / "))
	}
	return b.String()
}

// fixesSince and fixesCap bound what priorFixes reads: fix: commits from
// the last 90 days, on at most this many hunks, as each costs a git log -L.
const (
	fixesSince = "90 days ago"
	fixesCap   = 40
)

// diffHunk finds a hunk's header in a -U0 diff: its old start and count.
var diffHunk = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+`)

// priorFixes is what the reviewer is told of the earlier fixes to the lines
// the diff changes: for each hunk of HEAD against base, read at their merge
// base, the commits since fixesSince whose subject starts fix: that touched
// those lines (git log -L), with the charge to check the diff neither undoes
// nor repeats them; "" when no hunk has one, or git cannot say. A hunk that
// only adds lines is read at the line before it. Code that was fixed before
// is where the next bug lands (sdlc-5kht.4).
func priorFixes(ctx context.Context, dir, base string) string {
	at, err := commandIn(ctx, dir, "git", "merge-base", base, "HEAD")
	if err != nil {
		return ""
	}
	diff, err := commandIn(ctx, dir, "git", "diff", "-U0", "--no-color", "--no-ext-diff", "--src-prefix=a/", "--dst-prefix=b/", at, "HEAD")
	if err != nil {
		return ""
	}
	type span struct {
		path       string
		start, end int
	}
	var spans []span
	path := ""
	for line := range strings.Lines(diff) {
		line = strings.TrimRight(line, "\n")
		if p, ok := strings.CutPrefix(line, "--- "); ok {
			path, _ = strings.CutPrefix(p, "a/") // /dev/null, a new file, and a quoted path stay unread
			if path == p {
				path = ""
			}
			continue
		}
		m := diffHunk.FindStringSubmatch(line)
		if m == nil || path == "" {
			continue
		}
		start, _ := strconv.Atoi(m[1])
		n := 1
		if m[2] != "" {
			n, _ = strconv.Atoi(m[2])
		}
		start = max(start, 1)
		spans = append(spans, span{path, start, start + max(n, 1) - 1})
	}
	spans = spans[:min(len(spans), fixesCap)]
	said := make([]string, len(spans))
	_ = inParallel(len(spans), func(i int) error {
		s := spans[i]
		log, _ := commandIn(ctx, dir, "git", "log", "--no-patch", "--since="+fixesSince, "--format=%h %s",
			"-L", fmt.Sprintf("%d,%d:%s", s.start, s.end, s.path), at) // a hunk git cannot read names no fix
		var fixes []string
		for l := range strings.Lines(log) {
			hash, subject, _ := strings.Cut(strings.TrimSpace(l), " ")
			if strings.HasPrefix(subject, "fix:") {
				fixes = append(fixes, hash+" "+subject)
			}
		}
		if len(fixes) > 0 {
			said[i] = fmt.Sprintf("- %s:%d-%d: %s\n", s.path, s.start, s.end, strings.Join(fixes, "; "))
		}
		return nil
	})
	list := strings.Join(said, "")
	if list == "" {
		return ""
	}
	return "Earlier fixes to the lines this diff changes, each hunk's lines at the base, with the fix: commits since " + fixesSince +
		" that touched them. Code that was fixed before is where the next bug lands: read each fix (git show), and check the diff neither undoes it nor repeats its mistake on the edge it guarded:\n" + list
}

// reading is what a review found, on which model, and what it cost.
type reading struct {
	findings []finding
	verdicts []verdict
	model    string // "" when the diff is rated none and was not read
	mark     string // what its review posts under
	cost     float64
	took     time.Duration
	rating   string // "<level>: <why>", as rate gives it: the words of the PR's sdlc/review status
	proved   bool   // it read in a scratch copy, with go test (Review.proving)
	readOnly string // why a read meant to have a scratch copy had none; "" when that needs no saying
}

// rated is the Pre-push review section's rating line, "rated <level>:
// <why>", which an analysis reads back from a PR body; "" when the
// diff was not rated.
func (rd reading) rated() string {
	if rd.rating == "" {
		return ""
	}
	return "rated " + rd.rating + "\n"
}

// String is the review's closing line. Its cost comes first, in a fixed
// form, review: $0.12 1m2s, which the sweep finds in its builder's log and
// adds to what it spent (reviewCost).
func (rd reading) String() string {
	if rd.model == "" {
		return "rated none: no review"
	}
	return fmt.Sprintf("review: $%.2f %s, %s: %d findings", rd.cost, rd.took, rd.model, len(rd.findings))
}

// review runs the reviewer on the diff of HEAD against r.Base, on the
// model the diff's rating names, and returns what it read and the rating.
// A diff rated none is not read, unless it has clauses to judge (R26):
// then haiku reads it.
func (r Review) review(ctx context.Context) (reading, error) {
	base, err := command(ctx, "git", "merge-base", r.Base, "HEAD")
	if err != nil {
		return reading{}, fmt.Errorf("HEAD and %s have no merge base: %w", r.Base, err)
	}
	p, err := branchPR(ctx, base)
	if err != nil {
		return reading{}, err
	}
	level, why := rate(p)
	readOnly, prove := "", r.proving && level == levelMedium
	if prove && r.since != "" && !slices.ContainsFunc(r.earlier, func(e seen) bool { return e.Open && e.Failing }) {
		// a later read proves only a change that rates medium itself, or an earlier finding's failing test (R40);
		// a branch with no go.mod never had a copy to skip, so its section says nothing of one
		_, noModule := command(ctx, "git", "cat-file", "-e", "HEAD:go.mod")
		if d, err := diffFiles(ctx, r.since); noModule == nil && err == nil {
			if l, _ := rate(d); l != levelMedium {
				prove, readOnly = false, fmt.Sprintf("a later read of %d code lines since the last, which rate %s, with no earlier finding's failing test to run", d.linesIn(code), l)
			}
		}
	}
	if prove {
		dir, remove, err := scratchCopy(ctx)
		switch n := p.linesIn(test); {
		case err == nil && n > proofTestLines:
			remove()
			readOnly = fmt.Sprintf("the diff changes %d test lines, over the %d a read with proof tests finishes in its limit", n, proofTestLines)
		case err == nil:
			defer remove()
			r.dir, r.scratch = dir, dir
		case !errors.Is(err, errNoModule):
			readOnly = oneLine(err.Error())
		}
	}
	var rd reading
	if r.model(level) != "" {
		rd, err = r.read(ctx, r.model(level))
	}
	rd.rating = level + ": " + why
	rd.proved, rd.readOnly = r.scratch != "", readOnly
	return rd, err
}

// model is the model that reads a diff rated level: reviewModels', or
// haiku for a diff rated none with clauses to judge (R26).
func (r Review) model(level string) string {
	if level == levelNone && len(r.clauses) > 0 {
		return reviewModels["low"]
	}
	return reviewModels[level]
}

// read runs the reviewer on model on the diff of HEAD against r.Base, and
// returns what it found: a PR's review takes the model its rating names. It
// reads through dispatch, as the second read does, except in a scratch copy.
func (r Review) read(ctx context.Context, model string) (reading, error) {
	ctx, cancel := context.WithTimeout(ctx, reviewWait)
	defer cancel()
	prompt, err := r.prompt(ctx)
	if err != nil {
		return reading{}, err
	}
	rd := reader{name: claude.name, model: model, mark: claudeMark, ext: ".log"}
	if r.scratch == "" {
		rd.argv, rd.answer = r.consultArgv(model, prompt), consulted(0)
		return r.readBy(ctx, rd)
	}
	// claude -p, not dispatch: dispatch's reads are read-only, and this one writes tests and runs go test in its scratch copy
	settings, err := sdlcOnly(ctx)
	if err != nil {
		return reading{}, err
	}
	rd.argv = claudeArgv(settings, model, noBudget, "--permission-mode", "dontAsk", "--tools", "Read,Grep,Glob,Bash,Edit,Write", "--allowedTools", proofTools(r.scratch), "--disallowedTools", reviewDeny)
	rd.in, rd.answer = prompt, func(stream io.Reader) (string, float64, string) {
		_, result, cost := narrate(stream, io.Discard)
		return result, cost, ""
	}
	return r.readBy(ctx, rd)
}

// consultArgv is the read through dispatch on model: the pre-push job, with
// prompt as its task.
func (r Review) consultArgv(model, prompt string) []string {
	return []string{consultScript(), "--job", "pre-push", "--agent", claude.name, "--model", model, "--base", r.Base, "--allowed-tools", reviewTools, prompt}
}

// prompt is what the reviewer is told: the review skill and its findings.md,
// the base and branch, the project's terms, what an earlier read found, its
// scratch copy and the clauses to judge.
func (r Review) prompt(ctx context.Context) (string, error) {
	text, err := fs.ReadFile(sdlc.ReviewSkill, "skills/review/SKILL.md")
	if err != nil {
		return "", fmt.Errorf("no review skill: %w", err)
	}
	refs, err := fs.ReadFile(sdlc.ReviewSkill, "skills/review/references/findings.md")
	if err != nil {
		return "", fmt.Errorf("no review skill: %w", err)
	}
	prompt := string(text) + "\nThis skill's references/findings.md:\n\n" + string(refs) + "\nThe base is " + r.Base + "."
	if r.branch != "" {
		prompt += " The branch is " + r.branch + "."
	}
	prompt += "\n" + termsPrompt(projectTerms(ctx, r.vault))
	prompt += r.laterRead()
	prompt += priorFixes(ctx, r.dir, r.Base)
	if r.scratch != "" {
		prompt += proofSaid(r.scratch)
	}
	if r.words != "" {
		prompt += "The lines dk reads, as each bead quotes them (step 6):\n" + r.words
	}
	if len(r.clauses) > 0 {
		prompt += "make check has passed at HEAD. Judge each of these acceptance clauses (Each clause):\n- " + strings.Join(r.clauses, "\n- ") + "\n"
	}
	return prompt, nil
}

// consultScript is dispatch's consult.sh, where the cc-plugins marketplace installs it.
func consultScript() string {
	return cmp.Or(os.Getenv("CLAUDE_CONFIG_DIR"), os.Getenv("HOME")+"/.claude") + "/plugins/marketplaces/cc-plugins/plugins/dispatch/scripts/consult.sh"
}

// colorCode is an ANSI color or style sequence, as emit prints under FORCE_COLOR.
var colorCode = regexp.MustCompile("\x1b\\[[0-9;]*m")

// consulted reads consult.sh's output: all of it is the answer, whose JSON
// lines findings reads. Its cost and model are the cost_usd and model in the meta.json of the run
// directory its closing line names ("→ <dir>", any color codes stripped), else estimate and "". Output with no
// text reached no reader: "" and 0.
func consulted(estimate float64) func(io.Reader) (string, float64, string) {
	return func(out io.Reader) (string, float64, string) {
		b, _ := io.ReadAll(out)
		if strings.TrimSpace(string(b)) == "" {
			return "", 0, ""
		}
		cost, model := estimate, ""
		for line := range strings.Lines(string(b)) {
			var m struct {
				Cost  *float64 `json:"cost_usd"`
				Model string   `json:"model"`
			}
			line = strings.TrimSpace(colorCode.ReplaceAllString(line, ""))
			// the opening line names the model, for a read killed before
			// the closing → line that names its run
			if head, ok := strings.CutPrefix(line, "▌ "); ok && model == "" {
				_, after, _ := strings.Cut(head, " (")
				model, _, _ = strings.Cut(after, ")")
			}
			if dir, ok := strings.CutPrefix(line, "→ "); ok && readJSON(filepath.Join(dir, "meta.json"), &m) == nil {
				cost, model = *cmp.Or(m.Cost, &cost), cmp.Or(m.Model, model)
			}
		}
		return string(b), cost, model
	}
}

// readBy runs rd on the diff in r.dir and returns what it found: an error
// when it fails, stops at the time limit in ctx, or prints no findings to read,
// with what it had cost by then.
func (r Review) readBy(ctx context.Context, rd reader) (reading, error) {
	// the log is named for what is read: the branch, or in a detached
	// worktree of a PR's head (claudeReviewAt), its commit; and for when,
	// so a later read of the branch keeps a hung read's log (sdlc-7b1c)
	dir := cmp.Or(r.dir, ".")
	name, _ := command(ctx, "git", "-C", dir, "branch", "--show-current")
	if name == "" {
		name, _ = command(ctx, "git", "-C", dir, "rev-parse", "--short", "HEAD")
	}
	start := time.Now()
	log := reviewPath(name+start.Format("-20060102-150405.000"), rd.ext)
	pruneLogs(filepath.Dir(log), start.Add(-logsKept))
	f, err := os.Create(log)
	if err != nil {
		return reading{}, err
	}
	defer func() { _ = f.Close() }()
	var result, ranOn string
	var cost float64
	err = spawn(ctx, r.dir, rd.argv, rd.in, f, func(stream io.Reader) { result, cost, ranOn = rd.answer(stream) })
	model := cmp.Or(ranOn, rd.model)
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return reading{model: model, cost: cost}, fmt.Errorf("stopped at the time limit (%s), see %s", reviewWait, log)
	case err != nil:
		return reading{model: model, cost: cost}, fmt.Errorf("%s failed (%w), see %s", rd.name, err, log)
	}
	fs, vs, ok := findings(result)
	if !ok {
		return reading{model: model, cost: cost}, errors.New(rd.name + " printed no findings to read, see " + log)
	}
	return reading{findings: fs, verdicts: vs, model: model, mark: rd.mark, cost: cost, took: time.Since(start).Round(time.Second)}, nil
}

// logsKept is how long a read's log is kept.
const logsKept = 30 * 24 * time.Hour

// pruneLogs removes the logs in dir last written before cutoff, the first
// read's and the second's, so a log a read keeps does not stay for good. The
// .red and .answered files there are state, and stay.
func pruneLogs(dir string, cutoff time.Time) {
	logs, _ := filepath.Glob(filepath.Join(dir, "*.log"))
	second, _ := filepath.Glob(filepath.Join(dir, "*.second"))
	for _, l := range append(logs, second...) {
		if fi, err := os.Stat(l); err == nil && fi.ModTime().Before(cutoff) {
			_ = os.Remove(l)
		}
	}
}

// branchPR is the diff of HEAD against base as rate reads a PR: the files
// it changes and the rules it changes.
func branchPR(ctx context.Context, base string) (pr, error) {
	p, err := diffFiles(ctx, base)
	if err != nil {
		return pr{}, err
	}
	p.Rules = rules(ctx, base, "HEAD")
	return p, nil
}

// diffFiles is the diff of HEAD against base as a PR with only its files.
func diffFiles(ctx context.Context, base string) (pr, error) {
	stat, err := command(ctx, "git", "diff", "--numstat", "--no-renames", base, "HEAD")
	if err != nil {
		return pr{}, err
	}
	var p pr
	for line := range strings.Lines(stat) {
		f := strings.SplitN(strings.TrimSuffix(line, "\n"), "\t", 3)
		if len(f) == 3 {
			add, _ := strconv.Atoi(f[0]) // a binary file's "-" counts 0
			del, _ := strconv.Atoi(f[1])
			p.Files = append(p.Files, file{Path: f[2], Additions: add, Deletions: del})
		}
	}
	return p, nil
}

// findings reads the reviewer's answer: a finding or a clause's verdict on
// each line that holds a JSON object, or the line {"findings":0}. A count
// line after the findings, {"findings":N}, adds nothing. Other lines are
// not read. It is not ok when no line gives a finding or a
// verdict or says none, or a line that holds an object is none of the
// three: a finding that does not parse may be a P1. A verdict that does not
// parse, or lacks met, proof or a tests of fit, under:, over: or low:, is skipped:
// its clause shows as not judged and the findings beside it still count.
func findings(answer string) (fs []finding, vs []verdict, ok bool) {
	for line := range strings.Lines(answer) {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var f struct {
			finding
			verdict
			Findings *int `json:"findings"`
		}
		clauseLine := strings.Contains(line, `"clause"`) && !strings.Contains(line, `"severity"`)
		switch err := json.Unmarshal([]byte(line), &f); {
		case err != nil:
			if !clauseLine {
				return nil, nil, false
			}
		case clauseLine:
			if f.Met != nil && f.Proof != "" && (f.Tests == "fit" || strings.HasPrefix(f.Tests, "under:") || strings.HasPrefix(f.Tests, "over:") || strings.HasPrefix(f.Tests, "low:")) {
				vs, ok = append(vs, f.verdict), true
			}
		case f.Findings != nil && f.Path == "":
			ok = ok || *f.Findings == 0 // a count after the findings adds nothing
		case f.Path == "" || f.Title == "" || !slices.Contains([]string{"P1", "P2", "P3", sevDK}, f.Severity):
			return nil, nil, false
		default:
			fs, ok = append(fs, f.finding), true
		}
	}
	return fs, vs, ok
}

// sdlc review is one of the commands; its place orders --help.
var _ = addCommand(50, "review", "Have a Claude that wrote none of it read the branch's diff and print the bugs it finds; exit 1 for a P1 or P2, 2 when there is no review.", func() cmd { return &Review{} })

func (r Review) do(ctx context.Context, e env) int {
	r.vault = e.vault
	return r.run(ctx, e.out)
}
