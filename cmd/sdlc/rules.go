package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

// rules is the rules the diff of head against base changes, which the
// rating's reason names: "R9 and R11 in SPEC.md", "a rule in AGENTS.md",
// or "" when it changes none or the branch is not fetched. They rate
// nothing (rate): dk reads the ones he would notice after the merge, in
// the weekly digest (Digest).
func rules(ctx context.Context, base, head string) string {
	ctx, cancel := context.WithTimeout(ctx, sourceWait)
	defer cancel()
	base, err := command(ctx, "git", "merge-base", base, head)
	if err != nil {
		return ""
	}
	diff, _ := command(ctx, "git", "diff", "-U0", "--no-renames", base, head, "--", ":/SPEC.md", ":/spec/", ":/AGENTS.md")
	return rulesIn(diff)
}

// ruleLine is a numbered rule or question in SPEC.md, added or removed.
var ruleLine = regexp.MustCompile(`^[+-]\*\*([RQ]\d+)\.`)

// ruleEdit is a rule line a -U0 diff adds or removes: its file, the line
// with its sign, and at, its line number in the file it is in: the new
// file for an added line, the old one for a removed line.
type ruleEdit struct {
	file, line string
	at         int
}

// ruleEdits is each rule line a -U0 diff of the spec (SPEC.md and the files
// under spec/) and AGENTS.md adds or removes, in order: the spec's numbered rules and questions and its bullets,
// and AGENTS.md's bullets. A deleted file's lines count under its old path:
// "+++ /dev/null" names none.
func ruleEdits(diff string) []ruleEdit {
	var edits []ruleEdit
	for d := range diffLines(diff) {
		file, at := cmp.Or(d.newPath, d.oldPath), d.new
		if d.sign == '-' {
			at = d.old
		}
		line := string(d.sign) + d.text
		spec := file == "SPEC.md" || strings.HasPrefix(file, "spec/")
		if d.sign != ' ' && (spec && ruleLine.MatchString(line) ||
			(spec || file == "AGENTS.md") && (strings.HasPrefix(line, "+- ") || strings.HasPrefix(line, "-- "))) {
			edits = append(edits, ruleEdit{file, line, at})
		}
	}
	return edits
}

// rulesIn is the rules a -U0 diff of SPEC.md and AGENTS.md changes
// (ruleEdits): SPEC.md's numbered rules and questions, named, and its
// bullets, which a -U0 diff cannot tie to their rule, as one; AGENTS.md's
// bullets, as one rule.
func rulesIn(diff string) string {
	var named []string
	agents, spec := false, false
	for _, e := range ruleEdits(diff) {
		switch m := ruleLine.FindStringSubmatch(e.line); {
		case e.file == "AGENTS.md":
			agents = true
		case m != nil:
			if !slices.Contains(named, m[1]) {
				named = append(named, m[1])
			}
		default:
			spec = true
		}
	}
	var what []string
	if len(named) > 0 {
		what = append(what, list(named)+" in SPEC.md")
	} else if spec {
		what = append(what, "a rule in SPEC.md")
	}
	if agents {
		what = append(what, "a rule in AGENTS.md")
	}
	return strings.Join(what, " and ")
}

// ruleCommit is a commit on main that changes a rule line (ruleEdits): its
// subject, the number of the PR it merged and the rule lines it adds or
// removes, each with its sign.
type ruleCommit struct {
	sha, subject, pr string
	lines            []string
}

// rulesSince is each commit on main, in the repo checked out at dir, since
// the commit seen that changes a rule line in SPEC.md or AGENTS.md, oldest
// first. Main takes only squash merges, each subject ending in its PR's
// "(#n)": a commit pushed straight to main has no PR to link, and is left
// out. A seen commit the repo lacks lists none; any other failed read is an
// error, so the caller keeps seen and the rules are read next time.
func rulesSince(ctx context.Context, dir, seen, main string) ([]ruleCommit, error) {
	ctx, cancel := context.WithTimeout(ctx, sourceWait)
	defer cancel()
	out, err := commandIn(ctx, dir, "git", "log", "--reverse", "--no-merges", "-p", "-U0", "--no-renames", "--format=%x00%H%x09%s", seen+".."+main, "--", ":/SPEC.md", ":/spec/", ":/AGENTS.md") // from the root, wherever the session is
	if err != nil {
		if _, known := commandIn(ctx, dir, "git", "cat-file", "-e", seen+"^{commit}"); known != nil && ctx.Err() == nil {
			return nil, nil // a seen commit this repo lacks: start again from main
		}
		return nil, err
	}
	var changes []ruleCommit
	for commit := range strings.SplitSeq(out, "\x00") {
		head, diff, _ := strings.Cut(commit, "\n")
		sha, subject, _ := strings.Cut(head, "\t")
		m := mergedAs.FindStringSubmatch(subject)
		if sha == "" || m == nil {
			continue
		}
		c := ruleCommit{sha: sha, subject: subject, pr: m[1]}
		for _, e := range ruleEdits(diff) {
			c.lines = append(c.lines, e.line)
		}
		if len(c.lines) > 0 {
			changes = append(changes, c)
		}
	}
	return changes, nil
}

// digestEvery is how often dk reads what changed in the rules.
const digestEvery = 7 * 24 * time.Hour

// noteRules is the session start's part in the digest of rule changes
// (Digest). It enters this repo in the rules seen file at origin/main the
// first time a session starts in it, and starts the digest in the
// background when one is due, so the banner never waits for GitHub or a
// model. It returns a line for the session's context when the last digest
// failed, or "", and each digest he declined that no session start has shown
// (declinedFile), which the caller forgets once its banner is built
// (forgetDeclined).
func noteRules(ctx context.Context, vault string) (failed string, declined [][]string) {
	ctx, cancel := context.WithTimeout(ctx, sourceWait)
	defer cancel()
	if repo, err := commonDir(ctx); err == nil && repo != "" && rulesSeen(repo) == "" {
		if tip, err := command(ctx, "git", "rev-parse", "origin/main"); err == nil && tip != "" {
			_ = markRulesSeen(repo, tip)
		}
	}
	declined = readLines(declinedFile())
	if digestDue(time.Now()) {
		startDigest(ctx, vault)
	}
	if why, err := os.ReadFile(digestFailedFile()); err == nil {
		failed = "The weekly digest of rule changes for dk failed: " + oneLine(string(why))
	}
	return failed, declined
}

// digestDue reports whether a week has passed since the last digest. With
// no digest yet, it records now, so the first one comes a week on and
// covers the rules changed since each repo was seen.
func digestDue(now time.Time) bool {
	b, err := os.ReadFile(digestFile())
	last, perr := time.Parse(time.RFC3339, strings.TrimSpace(string(b)))
	if err != nil || perr != nil {
		_ = markDigest(now)
		return false
	}
	return now.Sub(last) >= digestEvery
}

// markDigest records at as the time of the last digest.
func markDigest(at time.Time) error {
	return writeLines(digestFile(), [][]string{{at.UTC().Format(time.RFC3339)}})
}

// startDigest runs sdlc digest in its own session, its output in the state
// directory's log, and does not wait for it.
func startDigest(ctx context.Context, vault string) {
	self := os.Getenv("SDLC_BIN") // a test's stand-in for the binary that is running
	if self == "" {
		self, _ = os.Executable()
	}
	log, err := os.OpenFile(filepath.Join(stateDir(), "rules-digest.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer log.Close()
	cmd := exec.CommandContext(context.WithoutCancel(ctx), self, "digest", "--vault", vault) //nolint:gosec // sdlc runs itself; it outlives the hook's context
	cmd.Dir, cmd.Stdout, cmd.Stderr = os.TempDir(), log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // it outlives the hook
	if cmd.Start() == nil {
		_ = cmd.Process.Release()
	}
}

// Digest files, at most once a week, one item in dk's review queue that says
// in plain words what changed in how Claude works for him: a model reads the
// PRs merged since the last digest that change a rule line, in each repo
// the rules seen file holds, drops each change dk would not notice, and
// writes one sentence for each of the rest, linked to its PR. A digest that
// fails files nothing and marks nothing seen; the next session start tries
// again. A repo it cannot read is skipped until next week's digest. Each run
// first clears the digests dk has answered from his review queue
// (clearAnswers).
type Digest struct {
	Dry   bool `help:"Print the digest for the PRs merged since each repo was last seen; file nothing, mark nothing."`
	vault string
}

func (d Digest) run(ctx context.Context, out io.Writer) error {
	f, err := lock("rules-digest", syscall.LOCK_EX|syscall.LOCK_NB)
	if err != nil {
		return nil // another session start's digest is running
	}
	defer f.Close()
	if !d.Dry && !digestDue(time.Now()) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, digestLimit)
	defer cancel()
	var uncleared error
	if !d.Dry {
		uncleared = clearAnswers(ctx, d.vault)
	}
	skipped, err := d.digest(ctx, out)
	if uncleared != nil {
		skipped = append(skipped, "clearing answered digests: "+oneLine(uncleared.Error())) // it holds back no digest
	}
	switch {
	case d.Dry:
		if len(skipped) > 0 {
			fmt.Fprintln(out, "skipped: "+strings.Join(skipped, "; "))
		}
		return err
	case err != nil:
		_ = os.WriteFile(digestFailedFile(), []byte(err.Error()+"; the next session start tries again"), 0o600)
		return err
	case len(skipped) > 0:
		return os.WriteFile(digestFailedFile(), []byte(strings.Join(skipped, "; ")+"; next week's digest tries again"), 0o600)
	}
	_ = os.Remove(digestFailedFile())
	return nil
}

// digestLimit is the most a digest may take, so a hung tool cannot hold its
// lock and stop every digest after it.
var digestLimit = 15 * time.Minute

// prWait is how long the digest waits for GitHub to answer for one PR.
var prWait = 3 * sourceWait

// rulePR is a merged PR that changes a rule line, as the model reads it.
type rulePR struct {
	repo, url, title, body string
	lines                  []string
}

// digest files the digest and marks each repo it read seen. A repo it
// cannot read is skipped, left unmarked and named in skipped, so one repo
// does not hold back the others; when it reads none, or runs out of time,
// or any other step fails, it files nothing and marks nothing.
func (d Digest) digest(ctx context.Context, out io.Writer) (skipped []string, err error) {
	var prs []rulePR
	tips := map[string]string{}
	for _, f := range readLines(rulesSeenFile()) {
		if len(f) != 2 || !exists(f[0]) {
			continue
		}
		repo, dir := f[0], filepath.Dir(f[0])
		tip, found, err := repoPRs(ctx, dir, f[1])
		if ctx.Err() != nil {
			return skipped, fmt.Errorf("over %s: %w", digestLimit, ctx.Err())
		}
		if err != nil {
			skipped = append(skipped, filepath.Base(dir)+": "+oneLine(err.Error()))
			continue
		}
		prs = append(prs, found...)
		if tip != "" {
			tips[repo] = tip
		}
	}
	if len(skipped) > 0 && len(tips) == 0 {
		return nil, errors.New(strings.Join(skipped, "; ")) // GitHub down for all: not a week read
	}
	lines := []string{}
	if len(prs) > 0 {
		if lines, err = digestLines(ctx, prs); err != nil {
			return skipped, err
		}
	}
	if d.Dry {
		return skipped, write(out, strings.Join(lines, "\n"))
	}
	if len(lines) > 0 {
		if err := fileDigest(ctx, d.vault, time.Now(), lines); err != nil {
			return skipped, err
		}
	}
	for repo, tip := range tips {
		if err := markRulesSeen(repo, tip); err != nil {
			return skipped, err
		}
	}
	return skipped, markDigest(time.Now())
}

// repoPRs is the tip of main in the repo checked out at dir, fetched first,
// and the PRs merged since seen that change a rule line; no tip when the
// repo has no main on GitHub.
func repoPRs(ctx context.Context, dir, seen string) (tip string, prs []rulePR, err error) {
	fetch, cancel := context.WithTimeout(ctx, time.Minute)
	_, _ = commandIn(fetch, dir, "git", "fetch", "-q", "origin", "main") // an old origin/main is read as it is
	cancel()
	if tip, _ = commandIn(ctx, dir, "git", "rev-parse", "origin/main"); tip == "" {
		return "", nil, nil // no main on GitHub
	}
	changes, err := rulesSince(ctx, dir, seen, tip)
	if err != nil {
		return "", nil, err
	}
	for _, c := range changes {
		var p struct{ URL, Title, Body string }
		view, cancel := context.WithTimeout(ctx, prWait)
		raw, err := commandIn(view, dir, "gh", "pr", "view", c.pr, "--json", "url,title,body")
		cancel()
		if err == nil {
			err = decode(raw, &p)
		}
		if err != nil {
			return "", nil, fmt.Errorf("PR #%s: %w", c.pr, err)
		}
		prs = append(prs, rulePR{repo: filepath.Base(dir), url: p.URL, title: p.Title, body: p.Body, lines: c.lines})
	}
	return tip, prs, nil
}

// digestModel is the claude -p the digest runs, with no tools: it only reads.
var digestModel = []string{reviewClaude, "-p", reviewModelFlag, "sonnet", "--tools", "", "--no-session-persistence"}

// digestWait is how long the model may take.
var digestWait = 5 * time.Minute

// digestPrompt asks for the changes dk would notice, one plain sentence
// each, as JSON.
const digestPrompt = `You write a short weekly note for dk, who owns these code repos and works with Claude Code agents every day. The pull requests below changed the rules those agents follow. He reads the note cold, in a minute, and has not seen the pull requests.

For each pull request, decide: will dk notice this change in his sessions? Something Claude now says, shows, asks, does or stops doing that he would see. If not, drop it. Drop changes to how agents review, test, build, name or file things that dk does not see; drop rewordings, fixes that put back what he already had, and changes to how well search or ranking works inside. Keep a change only if dk would see it without looking for it. Most weeks keep a few or none; when in doubt, drop it.

For each change you keep, write one plain sentence that says what dk will see differently and why. Write as to a friend who does not code. Use no rule numbers, bead ids, file names, commands, or coined terms from the pull requests: say what the thing does instead. Follow Orwell's six rules: short common words, no jargon, active voice, cut every word you can.

Answer with JSON only, nothing around it:
{"changes":[{"pr":"<the pull request's URL>","sentence":"<one sentence>"}]}
Pull requests that make one change share one sentence, listed once with the URL of the last. If you keep none, answer {"changes":[]}.

Pull requests:
`

// jargon is what a digest sentence must not hold: a rule number, a file
// name or a bead id ("sdlc-o26h", "can-c8a.110"; not "utf-8" or "top-3").
var jargon = regexp.MustCompile(`\b[RQ]\d+\b|\.(md|go|json|ya?ml)\b|\b[a-z]+-([a-z]+\d|\d+[a-z])[a-z0-9]*(\.\d+)?\b`)

// digestLines is the model's sentences for prs, each ending in a link to
// its PR: none when dk would notice none of them. A reply that is not the
// JSON asked for is an error, so nothing is filed and the next session
// start asks again; a sentence that is empty, holds jargon or names a PR
// not given is dropped, and the rest kept.
func digestLines(ctx context.Context, prs []rulePR) ([]string, error) {
	var in strings.Builder
	in.WriteString(digestPrompt)
	byURL := map[string]rulePR{}
	for _, p := range prs {
		byURL[p.url] = p
		fmt.Fprintf(&in, "\n## %s (%s)\nTitle: %s\nBody:\n%s\nRule lines changed (+ added, - removed):\n", p.url, p.repo, p.title, clip(p.body, 1500))
		for _, l := range p.lines[:min(len(p.lines), 20)] {
			in.WriteString(clip(l, 300) + "\n")
		}
	}
	ctx, cancel := context.WithTimeout(ctx, digestWait)
	defer cancel()
	cmd := exec.CommandContext(ctx, digestModel[0], digestModel[1:]...)
	cmd.Dir, cmd.Stdin, cmd.WaitDelay = os.TempDir(), strings.NewReader(in.String()), time.Second
	cmd.Env = append(os.Environ(), "SDLC_HEADLESS=1") // its own session start stays quiet
	reply, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("the model: %w", err)
	}
	s := string(reply)
	i, j := strings.Index(s, "{"), strings.LastIndex(s, "}")
	if i < 0 || j < i {
		return nil, fmt.Errorf("the model answered no JSON: %s", clip(oneLine(s), 200))
	}
	var got struct {
		Changes *[]struct {
			PR       string `json:"pr"`
			Sentence string `json:"sentence"`
		} `json:"changes"`
	}
	if err := json.Unmarshal([]byte(s[i:j+1]), &got); err != nil {
		return nil, fmt.Errorf("the model's JSON: %w", err)
	}
	if got.Changes == nil {
		return nil, fmt.Errorf("the model's JSON holds no changes: %s", clip(oneLine(s), 200))
	}
	var lines []string
	for _, c := range *got.Changes {
		p, ok := byURL[c.PR]
		sentence := oneLine(c.Sentence)
		switch {
		case !ok, sentence == "", jargon.MatchString(sentence):
			fmt.Fprintf(os.Stderr, "sdlc digest: dropped the model's sentence for %s: %q\n", c.PR, sentence) // the rest still reach dk
			continue
		}
		lines = append(lines, fmt.Sprintf("- %s ([%s PR %s](%s))", sentence, p.repo, path.Base(p.url), p.url))
	}
	return lines, nil
}

// reviewQuestion is an item in dk's review queue, as mnemd-refine ask
// takes it: mnemd writes it under the headings What changes, Why, If you
// say no and Your answer.
type reviewQuestion struct {
	Filer string `json:"filer"`
	Title string `json:"title"`
	What  string `json:"what"`
	Why   string `json:"why"`
	IfNo  string `json:"if_no"`
}

// digestItem is the digest of lines, filed at now, as a review item: it
// asks nothing of each change, which is merged, and says how to undo one.
func digestItem(now time.Time, lines []string) reviewQuestion {
	n := fmt.Sprintf("%d changes", len(lines))
	if len(lines) == 1 {
		n = "One change"
	}
	return reviewQuestion{
		Filer: "sdlc",
		Title: "What changed in how Claude works for you, week to " + now.Format("2006-01-02"),
		What:  n + " to how Claude works for you merged in the week to " + now.Format("Jan 2") + ", each below with its PR.",
		Why:   strings.Join(lines, "\n"),
		IfNo:  "If any of these is wrong, say so in a session and an agent will undo it.",
	}
}

// fileDigest files lines in dk's review queue in vault. One already in the
// queue, filed by a run that stopped before it marked the rules seen, is
// filed.
func fileDigest(ctx context.Context, vault string, now time.Time, lines []string) error {
	in, err := json.Marshal(digestItem(now, lines))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "mnemd-refine", "ask", "--nugbase", vault)
	cmd.Stdin, cmd.WaitDelay = bytes.NewReader(in), time.Second
	if out, err := cmd.CombinedOutput(); err != nil && !strings.Contains(string(out), "already in the queue") {
		return fmt.Errorf("mnemd-refine ask: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// clearAnswers deletes each digest question dk has answered from his review
// queue in vault; one he has not touched stays. A declined one asks for an
// undo, so it is read and kept (keepDeclined) before anything is deleted,
// and what the delete prints is kept too: he may answer between the two.
func clearAnswers(ctx context.Context, vault string) error {
	if err := keepDeclined(ctx, vault); err != nil {
		return err
	}
	return keepDeclined(ctx, vault, "--clear")
}

// keepDeclined runs mnemd-refine answers on sdlc's questions, with flags,
// and records each declined one's title and dk's reason in declinedFile.
func keepDeclined(ctx context.Context, vault string, flags ...string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "mnemd-refine", append([]string{"answers", "--nugbase", vault, "--filer", "sdlc", "--json"}, flags...)...) //nolint:gosec // the vault is dk's own folder
	cmd.WaitDelay = time.Second
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("mnemd-refine answers: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	f, err := lock("rules-declined", syscall.LOCK_EX) // a session start may be forgetting some
	if err != nil {
		return err
	}
	defer f.Close()
	kept := readLines(declinedFile())
	for line := range strings.Lines(string(out)) {
		var a struct {
			Title    string `json:"title"`
			Accepted bool   `json:"accepted"`
			Reason   string `json:"reason"`
		}
		if err := json.Unmarshal([]byte(line), &a); err != nil {
			return fmt.Errorf("mnemd-refine answers: %w", err)
		}
		said := []string{oneLine(a.Title), oneLine(a.Reason)}
		if !a.Accepted && !slices.ContainsFunc(kept, func(k []string) bool { return slices.Equal(k, said) }) {
			kept = append(kept, said)
		}
	}
	return writeLines(declinedFile(), kept)
}

// forgetDeclined drops the declined digests a session start's banner shows,
// so each is shown once; one recorded since stays for the next. A failure
// leaves them to be shown again.
func forgetDeclined(shown [][]string) {
	if len(shown) == 0 {
		return
	}
	f, err := lock("rules-declined", syscall.LOCK_EX)
	if err != nil {
		return
	}
	defer f.Close()
	_ = writeLines(declinedFile(), slices.DeleteFunc(readLines(declinedFile()), func(l []string) bool {
		return slices.ContainsFunc(shown, func(s []string) bool { return slices.Equal(s, l) })
	}))
}

// rulesSeen is the main commit up to which repo's rule changes are filed
// in dk's weekly digest (Digest), or "".
func rulesSeen(repo string) string {
	for _, f := range readLines(rulesSeenFile()) {
		if len(f) == 2 && f[0] == repo {
			return f[1]
		}
	}
	return ""
}

// markRulesSeen records sha as the main commit up to which repo's rule
// changes are filed.
func markRulesSeen(repo, sha string) error {
	lines := slices.DeleteFunc(readLines(rulesSeenFile()), func(f []string) bool { return f[0] == repo })
	return writeLines(rulesSeenFile(), append(lines, []string{repo, sha}))
}

// list is names as prose: "R9", "R9 and R11", "R9, R11 and R14".
func list(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// sdlc digest is one of the commands; its place orders --help.
var _ = addCommand(100, "digest", "File the week's digest of rule changes in dk's review queue, when one is due; a session start runs it.", func() cmd { return &Digest{} }, `hidden:""`)

func (d Digest) do(ctx context.Context, e env) int {
	d.vault = e.vault
	return fail(e, d.run(ctx, e.out))
}
