package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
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
	PR      int      `help:"Post the review of the reviewer sdlc runs, claude or agy, on this open PR instead, read at its head in a worktree of its own."`
	dir     string   // the checkout claude reads; "" is this one
	branch  string   // the branch read in dir, named to the reviewer when dir is detached at a PR's head
	clauses []string // the acceptance clauses the reviewer judges, word for word (ship's, R26)
	vault   string   // where the project's terms are read; "" gives the reviewer none
	about   string   // what the change means to do, for a reader that cannot run bd
	since   string   // the commit an earlier read reached, so this one reads only what came after; "" reads the whole diff
	earlier []seen   // what the earlier reads found, for this one to check again
	proving bool     // ship's trial: a medium or high diff is read in a scratch copy, with go test (scratchCopy)
	scratch string   // the scratch copy this read runs in, which it may write under; "" is a read-only read
}

// reader is who reads a diff: its name, the model it reads on and the mark
// its review posts under; argv and what goes on its stdin; the extension of
// the log under review/; and how to read its answer and cost from its output.
type reader struct {
	name, model, mark, ext string
	argv                   []string
	in                     string
	answer                 func(io.Reader) (string, float64)
}

// reviewWait is the longest a review may run before it is stopped.
var reviewWait = 10 * time.Minute

// reviewModels is the model that reads a diff at each rating (sdlc-c6t); a
// diff rated none gets no review. Medium gets opus: its PRs were reworked
// more than high's (sdlc-qas).
var reviewModels = map[string]string{"low": "haiku", "medium": "opus", "high": "opus"}

// reviewTools is all the reviewer may run: reads, and the commands its
// skill names that write nothing. Any other call is refused (dontAsk). bd
// comments, bd list, gh api and git -C stay off it: each has a form that
// writes, and a wildcard cannot leave that form out.
const reviewTools = "Read,Grep,Glob,Bash(git diff *),Bash(git log *),Bash(git show *)," +
	"Bash(gh pr diff *),Bash(gh pr view *),Bash(gh pr list *),Bash(bd show *),Bash(mnemd recall *)," +
	"Bash(snipe impact *),Bash(snipe callers *),Bash(snipe tests *),Bash(snipe pack *),Bash(snipe pkg *)"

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
// whose turn PR r.PR is (claudeReviewAt, agyReview) and says what it posted,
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
	case p.State == "MERGED" || p.State == "CLOSED":
		why = "it is " + strings.ToLower(p.State)
	case !ok && reviewedBy(p) != "":
		why = "it is reviewed by " + reviewedBy(p)
	case p.level() == "none":
		_ = write(out, "#"+strconv.Itoa(r.PR)+" is rated none: no review\n")
		return 0
	case !ok:
		why = "its rating calls for none"
	case b.mark == "":
		why = "it is " + b.name + "'s turn"
	}
	if why != "" {
		_ = write(out, "#"+strconv.Itoa(r.PR)+" gets no Claude review: "+why+"\n")
		return 2
	}
	var said string
	if b.name == claude.name {
		said, _ = claudeReviewAt(ctx, p)
		more, _ := piStandsIn(ctx, p, benched(now), said)
		said += more
	} else {
		said, _ = agyReview(ctx, p)
	}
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
	var readOnly string
	if r.proving && (level == "medium" || level == "high") {
		dir, remove, err := scratchCopy(ctx)
		switch n := p.testLines(); {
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
	if level == "none" && len(r.clauses) > 0 {
		return reviewModels["low"]
	}
	return reviewModels[level]
}

// read runs the reviewer on model on the diff of HEAD against r.Base, and
// returns what it found: a PR's review takes the model its rating names.
func (r Review) read(ctx context.Context, model string) (reading, error) {
	tmp, err := os.MkdirTemp("", "sdlc-review-")
	if err != nil {
		return reading{}, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	if err := os.CopyFS(tmp, sdlc.ReviewSkill); err != nil {
		return reading{}, fmt.Errorf("no review skill: %w", err)
	}
	skill := filepath.Join(tmp, "skills", "review")
	text, err := os.ReadFile(filepath.Join(skill, "SKILL.md"))
	if err != nil {
		return reading{}, fmt.Errorf("no review skill: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, reviewWait)
	defer cancel()
	settings, err := sdlcOnly(ctx)
	if err != nil {
		return reading{}, err
	}
	tools, allowed := "Read,Grep,Glob,Bash", reviewTools
	if r.scratch != "" {
		tools, allowed = tools+",Edit,Write", proofTools(r.scratch)
	}
	argv := []string{"claude", "-p", "--permission-mode", "dontAsk", "--tools", tools, "--allowedTools", allowed,
		"--add-dir", skill, "--output-format", "stream-json", "--verbose", "--strict-mcp-config", "--settings", settings, "--model", model}
	prompt := string(text) + "\nThis skill's folder is " + skill + ". The base is " + r.Base + "."
	if r.branch != "" {
		prompt += " The branch is " + r.branch + "."
	}
	prompt += "\n" + termsPrompt(projectTerms(ctx, r.vault))
	prompt += r.laterRead()
	if r.scratch != "" {
		prompt += proofSaid(r.scratch)
	}
	if len(r.clauses) > 0 {
		prompt += "make check has passed at HEAD. Judge each of these acceptance clauses (Each clause):\n- " + strings.Join(r.clauses, "\n- ") + "\n"
	}
	return r.readBy(ctx, reader{name: claude.name, model: model, mark: claude.mark, ext: ".log", argv: argv, in: prompt, answer: func(stream io.Reader) (string, float64) {
		_, result, cost := narrate(stream, io.Discard)
		return result, cost
	}})
}

// readBy runs rd on the diff in r.dir and returns what it found: an error
// when it fails, stops at the time limit in ctx, or prints no findings to read,
// with what it had cost by then.
func (r Review) readBy(ctx context.Context, rd reader) (reading, error) {
	// the log is named for what is read: the branch, or in a detached
	// worktree of a PR's head (claudeReviewAt), its commit
	dir := cmp.Or(r.dir, ".")
	name, _ := command(ctx, "git", "-C", dir, "branch", "--show-current")
	if name == "" {
		name, _ = command(ctx, "git", "-C", dir, "rev-parse", "--short", "HEAD")
	}
	log := reviewPath(name, rd.ext)
	f, err := os.Create(log)
	if err != nil {
		return reading{}, err
	}
	defer func() { _ = f.Close() }()
	start := time.Now()
	var result string
	var cost float64
	err = spawn(ctx, r.dir, rd.argv, rd.in, f, func(stream io.Reader) { result, cost = rd.answer(stream) })
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return reading{cost: cost}, fmt.Errorf("stopped at the time limit (%s), see %s", reviewWait, log)
	case err != nil:
		return reading{cost: cost}, fmt.Errorf("%s failed (%w), see %s", rd.name, err, log)
	}
	fs, vs, ok := findings(result)
	if !ok {
		return reading{cost: cost}, errors.New(rd.name + " printed no findings to read, see " + log)
	}
	return reading{findings: fs, verdicts: vs, model: rd.model, mark: rd.mark, cost: cost, took: time.Since(start).Round(time.Second)}, nil
}

// reviewPath is the file under the state directory where the review of
// branch keeps what ext names: its log, or ship's count of its first read.
func reviewPath(branch, ext string) string {
	p := filepath.Join(stateDir(), "review", strings.ReplaceAll(cmp.Or(branch, "HEAD"), "/", "-")+ext)
	_ = os.MkdirAll(filepath.Dir(p), 0o755) // a write there says why if it failed
	return p
}

// branchPR is the diff of HEAD against base as rate reads a PR: the files
// it changes, snipe's score and the rules it changes.
func branchPR(ctx context.Context, base string) (pr, error) {
	p, err := diffFiles(ctx, base)
	if err != nil {
		return pr{}, err
	}
	p.Score, p.Unscored = score(ctx, base, "HEAD")
	p.Rules, p.Leaf = rules(ctx, base, "HEAD")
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

// simplifyLines is the fewest code lines a diff has for ship's simplify
// read to run: a smaller one has little to cut (a trial, dk, 2026-10-27).
const simplifyLines = 25

// suggestion is one cut the simplify read proposes (skills/simplify).
type suggestion struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Text string `json:"text"`
}

// simplifyModels are who the simplify read runs on, one after the other, so
// dk can see which earns its cost (a ten-PR trial, dk, 2026-10-27). agy took
// the second read from opus: on the trial's ten PRs opus gave fewer
// suggestions than haiku for 30 times the dollars (decision 2363449bae7a). agy
// reads only while the rotation names it and never in a client repo, and each
// name is one word, as simplifyLine reads it.
var simplifyModels = []string{"haiku", agy.name}

// cuts is what one simplify read proposed, on model, and what it cost.
type cuts struct {
	model string
	ss    []suggestion
	cost  float64
}

// simplify has each of simplifyModels read the diff of HEAD against base as
// skills/simplify tells it, Claude with reviewTools and agy in plan mode in a
// worktree of its own, so it edits nothing, and
// returns the PR body's Simplify section, from its heading: for each read
// that ran, a line for each suggestion, then its model, cost and count, in
// the form --outcomes reads back (simplified). It returns "" when the diff
// has under simplifyLines code lines, and an error for each read that
// fails or, for agy in a client repo, does not run; ship pushes either way.
func simplify(ctx context.Context, base, branch string) (string, error) {
	at, err := command(ctx, "git", "merge-base", base, "HEAD")
	if err != nil {
		return "", err
	}
	p, err := diffFiles(ctx, at)
	if err != nil || p.codeLines() < simplifyLines {
		return "", err
	}
	settings, err := sdlcOnly(ctx)
	if err != nil {
		return "", err
	}
	var rs []cuts
	var errs []error
	for _, model := range simplifyModels {
		if model == agy.name && agyBarred {
			errs = append(errs, fmt.Errorf("%s: %s", model, agyNoClient))
			continue
		}
		if model == agy.name && !inRotation(agy) {
			continue
		}
		read := simplifyRead
		if model == agy.name {
			read = agySimplify
		}
		r, err := read(ctx, base, branch, settings, model)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", model, err))
			continue
		}
		rs = append(rs, r)
	}
	if len(rs) == 0 {
		return "", errors.Join(errs...)
	}
	return simplifySection(rs), errors.Join(errs...)
}

// simplifyRead is one simplify read of the diff of HEAD against base, on
// model; its log is the branch's .simplify-<model>.log.
func simplifyRead(ctx context.Context, base, branch, settings, model string) (cuts, error) {
	ctx, cancel := context.WithTimeout(ctx, reviewWait)
	defer cancel()
	argv := []string{"claude", "-p", "--permission-mode", "dontAsk", "--tools", "Read,Grep,Glob,Bash", "--allowedTools", reviewTools,
		"--output-format", "stream-json", "--verbose", "--strict-mcp-config", "--settings", settings, "--model", model}
	log := reviewPath(branch, ".simplify-"+model+".log")
	f, err := os.Create(log)
	if err != nil {
		return cuts{}, err
	}
	defer func() { _ = f.Close() }()
	_, result, cost, err := headless(ctx, "", argv, sdlc.SimplifySkill+"\nThe base is "+base+".\n", f, io.Discard)
	if err != nil {
		return cuts{}, fmt.Errorf("claude failed (%w), see %s", err, log)
	}
	ss, ok := suggestions(result)
	if !ok {
		return cuts{}, errors.New("claude printed no suggestions to read, see " + log)
	}
	return cuts{model, ss, cost}, nil
}

// agySimplify is simplifyRead on agy, at HEAD in a locked worktree that is
// then removed, as agyReview reads a PR. Its log is not a .log (agyReader).
// While agy is benched it does not run; a read that fails benches it, as any
// failed agy read does, so the rotation's next turn does not wait on it too.
func agySimplify(ctx context.Context, base, branch, _, model string) (cuts, error) {
	if benched(time.Now())[agy.name] {
		return cuts{}, errors.New("benched")
	}
	dir, remove, err := lockedWorktree(ctx, "sdlc-review-", "HEAD")
	if err != nil {
		return cuts{}, err
	}
	defer remove()
	read, cancel := context.WithTimeout(ctx, reviewWait)
	defer cancel()
	rd, err := Review{Base: base, dir: dir}.agyCutter(read)
	if err != nil {
		return cuts{}, err
	}
	log := reviewPath(branch, rd.ext)
	f, err := os.Create(log)
	if err != nil {
		return cuts{}, err
	}
	defer func() { _ = f.Close() }()
	var answer string
	if err := spawn(read, dir, rd.argv, rd.in, f, func(stream io.Reader) { answer, _ = rd.answer(stream) }); err != nil {
		err = fmt.Errorf("%s failed (%w), see %s", agy.name, err, log)
		_, _ = agyFailed(ctx, "a simplify of "+branch, err)
		return cuts{}, err
	}
	ss, ok := suggestions(answer)
	if !ok {
		err := errors.New(agy.name + " printed no suggestions to read, see " + log)
		_, _ = agyFailed(ctx, "a simplify of "+branch, err)
		return cuts{}, err
	}
	return cuts{model: model, ss: ss}, nil
}

// simplifySection is the PR body's Simplify section for rs, from its
// heading: each read's suggestions, prefixed by its model, then its line,
// which gives agy, who reports no dollars, as not priced. It ends at a blank
// line, as the Pre-push review's does (withSection).
func simplifySection(rs []cuts) string {
	var b strings.Builder
	b.WriteString("\n## Simplify\n\n")
	for _, r := range rs {
		for _, s := range r.ss {
			fmt.Fprintf(&b, "- %s %s:%d %s\n", r.model, s.Path, s.Line, oneLine(s.Text))
		}
		price := fmt.Sprintf("$%.3f", r.cost)
		if r.model == agy.name {
			price = notPriced
		}
		fmt.Fprintf(&b, "simplify %s, %s: %d suggestions\n", r.model, price, len(r.ss))
	}
	return b.String()
}

// suggestions reads the simplify read's answer: a suggestion on each line
// that holds a JSON object, and the line done. Other lines are not read.
// It is not ok when no line gives a suggestion or says done, or a line
// that holds an object is not a suggestion.
func suggestions(answer string) (ss []suggestion, ok bool) {
	for line := range strings.Lines(answer) {
		line = strings.TrimSpace(line)
		if line == "done" {
			ok = true
			continue
		}
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var s suggestion
		if json.Unmarshal([]byte(line), &s) != nil || s.Path == "" || s.Text == "" {
			return nil, false
		}
		ss, ok = append(ss, s), true
	}
	return ss, ok
}

// findings reads the reviewer's answer: a finding or a clause's verdict on
// each line that holds a JSON object, or the line {"findings":0}. Other
// lines are not read. It is not ok when no line gives a finding or a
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
		case f.Findings != nil && *f.Findings == 0 && f.Path == "":
			ok = true
		case f.Path == "" || f.Title == "" || f.Severity != "P1" && f.Severity != "P2" && f.Severity != "P3":
			return nil, nil, false
		default:
			fs, ok = append(fs, f.finding), true
		}
	}
	return fs, vs, ok
}
