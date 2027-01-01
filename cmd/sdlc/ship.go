package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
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
// checks it and replaces the PR's, first dropping the Pre-push review
// section and Closes lines it wrote, so the PR's own body may be given back
// (sdlc-ofbz); given none, it replaces the body's
// Pre-push review section and, when --closes names beads other than
// those it closes, its Closes lines. A PR whose bead is labelled dk-reads
// opens with a line that holds it for dk (dkReadsLine), and one whose body
// has an unticked line that marks a decision as dk's (decisions) gets that
// label itself. The PR of a bead labelled draft opens as a draft (draftLabel).
// It pushes nothing while make check fails
// or a test a ticked clause names fails (clauseTests), or passes on
// origin/main though the branch adds or changes it (redFirst), or a line it
// adds holds a phrase the project's terms avoid (vocabulary), or a pre-push review
// has a P1 or P2, or judges an acceptance clause not met, that is neither
// fixed nor declined (sdlc-c6t.3, R26). Before any of these, golangci-lint
// reads the packages the change touches, and its findings stop the ship
// (preLint, sdlc-xh8u). Given --commit, it
// first commits what is staged, so the check and the review read that
// commit; a refusal after it keeps it.
type Ship struct {
	Commit  string   `type:"existingfile" placeholder:"FILE" help:"A file holding a commit message: commit what is staged with it first."`
	Closes  []string `required:"" help:"The beads the PR closes, or none."`
	Title   string   `required:"" help:"The PR's title: the bead's title behind its type, as in 'feat: …'."`
	NoCheck bool     `help:"Push without make check, and let CI run it. A ship does this by itself when another ship holds or waits on the machine's test lock, and when a sweep's builder runs it in a repo whose CI checks every PR."`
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
		if closes, err = showBeads(ctx, s.Closes); err != nil {
			return err
		}
	}
	judge := closes // a re-push with --closes none judges the clauses of the beads its PR closes
	if len(judge) == 0 && len(onPR) > 0 {
		if judge, err = showBeads(ctx, onPR); err != nil {
			return err
		}
	}
	text, err := io.ReadAll(in)
	if err != nil {
		return fmt.Errorf("read the PR body from stdin: %w", err)
	}
	fresh := len(open) == 0 || strings.TrimSpace(string(text)) != "" // the session wrote the body
	// the PR's own body, piped back, holds what ship wrote
	if fresh && len(open) > 0 {
		text = []byte(withoutShipped(string(text), closes))
	}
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
	ts := projectTerms(ctx, s.vault)                   // read once, so a term added while simplify runs waits for the next ship
	if err := s.checkWords(ctx, out, ts); err != nil { // before simplify's model call and make check
		return err
	}
	// a sweep's builder leaves make check to the CI that gates the merge (sdlc-v2lk)
	toCI := os.Getenv("SDLC_HEADLESS") != "" && workflowMatches(root, checksEveryPR)
	noCut := "" // why no make check would verify a cut
	switch {
	case s.NoCheck:
		noCut = "--no-check skips the make check a cut needs"
	case toCI:
		noCut = "make check is left to CI, and a cut needs it"
	}
	cutLine, cutFrom, paid := simplify(ctx, out, root, branch, noCut)
	defer func() { // a ship that stops says what its reads cost too, for the sweep (reviewCost)
		if err != nil {
			_ = write(out, paid)
		}
	}()
	// someone edited since the check above; a cut is applied only on a clean tree, so none is on the branch
	if _, err := command(ctx, "git", "diff", "--quiet", "HEAD"); err != nil && cutFrom == "" {
		return errEdited
	}
	if cutFrom != "" && s.checkWords(ctx, out, ts) != nil { // the branch's own lines passed, so the cut added the phrase
		fmt.Fprintln(out, "simplify: the cuts add a phrase the project's terms avoid, so they are dropped")
		if cutLine, err = dropCuts(ctx, branch, cutFrom, "they add a phrase the project's terms avoid"); err != nil {
			return err
		}
		cutFrom = ""
	}
	if s.NoCheck {
		fmt.Fprintln(out, "make check skipped (--no-check): CI runs it")
	} else if toCI {
		fmt.Fprintln(out, "make check skipped: a sweep's builder leaves it to CI")
	} else if err := makeCheck(ctx, out, root); err != nil {
		if cutFrom == "" {
			return err
		}
		fmt.Fprintf(out, "%v\nsimplify: make check failed on the cuts, so they are dropped and make check runs again\n", err)
		if cutLine, err = dropCuts(ctx, branch, cutFrom, "make check failed on them"); err != nil {
			return err
		}
		if err := makeCheck(ctx, out, root); err != nil {
			return err
		}
	} else if cutFrom != "" && !checkPassed(ctx) { // a check skipped for the test lock or a missing Makefile verified no cut
		fmt.Fprintln(out, "simplify: make check did not run on the cuts, so they are dropped")
		if cutLine, err = dropCuts(ctx, branch, cutFrom, "make check did not run on them"); err != nil {
			return err
		}
	}
	ticked := string(text)
	if !fresh {
		ticked = open[0].Body
	}
	if err := s.tickedClauses(ctx, out, root, branch, ticked); err != nil {
		return err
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
	section, reviewed, refused := s.review(ctx, branch, clauses, words.String())
	paid += reviewed
	if cutLine != "" {
		section += cutLine + "\n"
	}
	if len(judge) > 0 {
		section += builtLine(root, branch, time.Now())
	}
	section += "shipped by dk-sdlc " + version + "\n"
	if refused {
		return errors.New("not shipped: fix each in a commit, or ship again with --despite '<finding title or clause>: <why it stands>' for each you decline")
	}
	var body string
	if fresh {
		body = withCloses(strings.TrimSpace(string(text))+"\n\n## Pre-push review\n\n"+section, closes)
	} else {
		body = withSection(open[0].Body, section)
		if named := beadIDs(closes); len(named) > 0 && !sameBeads(named, onPR) { // the beads named stand for the PR's Closes lines (sdlc-os4o)
			body = withCloses(closesLine.ReplaceAllString(cmp.Or(body, open[0].Body), ""), closes)
		}
	}
	if slices.ContainsFunc(judge, func(b bead) bool { return slices.Contains(b.Labels, dkReads) }) {
		now := body
		if now == "" { // only a re-ship leaves the open PR's body as it is
			now = open[0].Body
		}
		if holdLine(now) == "" {
			body = dkReadsLine + "\n\n" + now
		}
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
		args := []string{"pr", "create", "--head", branch, "--title", s.Title, "--body", body}
		if slices.ContainsFunc(judge, func(b bead) bool { return slices.Contains(b.Labels, draftLabel) }) {
			args = append(args, "--draft")
		}
		url, err := command(ctx, "gh", args...)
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
	p, err := rateHead(ctx, branch)
	p.Body = body // GitHub may not show the new one yet
	if body == "" {
		p.Body = open[0].Body
	}
	said += labelForDK(ctx, branch, p) + paid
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
	if p.Draft { // its lead's to release, not the builder's that shipped it
		return said + fmt.Sprintf("next: none here: #%d is a draft, held until its lead has read it\n", p.Number)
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

// labelForDK labels the branch's PR dkReads when its body has an unticked
// line that marks a decision as dk's (decisions) and lacks his go, making the label in a repo
// that lacks it. It returns what ship prints of it; a label GitHub did not
// take stops nothing, as the line itself holds the PR (dkWaits).
func labelForDK(ctx context.Context, branch string, p pr) string {
	open, _ := decisions(p.Body)
	open = p.unsaid(open)
	if len(open) == 0 {
		return ""
	}
	_, err := command(ctx, "gh", "label", "create", dkReads, "--force", "--color", "B60205", "--description", "Waits for dk's decision before it merges")
	if err == nil {
		_, err = command(ctx, "gh", "pr", "edit", branch, "--add-label", dkReads)
	}
	if err != nil {
		return "not labelled " + dkReads + ": " + err.Error() + "; its line holds it for dk by itself: " + open[0] + "\n"
	}
	return "labelled " + dkReads + ": it leaves dk to decide: " + strings.Join(open, "; ") + "\n"
}

// dkReads is the label of a bead whose PR dk has said he wants to read before
// it merges, and of a PR whose builder marked a decision as his (labelForDK).
const dkReads = "dk-reads"

// draftLabel is the label of a bead whose PR its lead reads before it merges:
// ship opens that PR as a draft, which the sweep leaves until gh pr ready.
const draftLabel = "draft"

// dkReadsLine opens the PR body of a bead labelled dkReads, so sdlc merge
// holds the PR for him (holdLine). Its words stay the same at every ship, as his go
// is on them (dkSaid).
const dkReadsLine = "Do not merge until dk has read this PR."

// withSection is body with its Pre-push review section's text, up to the
// next blank line, replaced by section; "" when body has no Pre-push
// review section.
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
	return before + head + section + rest
}

// withoutShipped is a body a re-run is given without what ship wrote into it
// earlier: its Pre-push review section, up to the blank line that ends it,
// and, when this run names the beads it closes, every Closes line, which
// ship writes again from them.
func withoutShipped(text string, closes []bead) string {
	if before, after, ok := strings.Cut("\n"+text, "\n## Pre-push review\n"); ok {
		after = strings.TrimLeft(after, "\n")
		rest := "" // what follows the section
		if i := strings.Index(after, "\n\n"); i >= 0 {
			rest = after[i+1:]
		}
		text = strings.TrimRight(strings.TrimPrefix(before, "\n"), "\n") + "\n" + rest
	}
	if len(closes) == 0 { // --closes none: the writer's Closes lines stand
		return text
	}
	return closesLine.ReplaceAllString(text, "")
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

// beadIDs is the id of each bead in bs.
func beadIDs(bs []bead) []string {
	ids := make([]string, len(bs))
	for i := range bs {
		ids[i] = bs[i].ID
	}
	return ids
}

// sameBeads is whether a and b hold the same strings, in any order.
func sameBeads(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(slices.Compact(a), slices.Compact(b))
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
		for d := range diffLines(diff) {
			raw := strings.TrimRight(d.text, "\r") // a quote may keep the line's indent
			text := strings.TrimSpace(raw)
			if d.sign == '+' && text != "" && !strings.Contains(said, `"`+text+`"`) && !strings.Contains(said, `"`+raw+`"`) {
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
// mark or check box, so a body's ticked '- [x]' matches a stored '- [ ]'
// (sdlc-bdhh).
func acceptance(b bead) []string {
	var cs []string
	for c := range strings.SplitSeq(b.Acceptance, "\n") {
		c = strings.TrimSpace(c)
		for _, mark := range []string{"- ", "* ", "• ", "[ ] ", "[x] ", "[X] "} {
			c = strings.TrimSpace(strings.TrimPrefix(c, mark))
		}
		if c != "" {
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
		case p.State == prClosed:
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

// sdlc ship is one of the commands; its place orders --help.
var _ = addCommand(60, "ship", "Push the branch and open its PR from its bead; the PR's body is read from stdin.", func() cmd { return &Ship{} })

func (s Ship) do(ctx context.Context, e env) int {
	s.vault = e.vault
	return fail(e, s.run(ctx, e.in, e.out))
}

// tickedClauses runs the tests the ticked clauses of body name and sees
// each the branch adds or changes red on origin/main: with the commands the
// repo's stated tests list, else as Go tests (R29, R82).
func (s Ship) tickedClauses(ctx context.Context, out io.Writer, root, branch, body string) error {
	var ran string
	var err error
	if st := statedTests(root); len(st) > 0 {
		tracked, lerr := command(ctx, "git", "-C", root, "ls-files", "-z")
		if lerr != nil {
			return lerr
		}
		files := tickedFiles(body, st, strings.Split(tracked, "\x00"))
		if ran, err = statedClauseTests(ctx, root, files, st); err == nil {
			if werr := write(out, ran); werr != nil {
				return werr
			}
			ran, err = s.statedRedFirst(ctx, root, branch, files, st)
		}
	} else {
		names := tickedTests(body)
		if ran, err = clauseTests(ctx, root, names); err == nil {
			if werr := write(out, ran); werr != nil {
				return werr
			}
			ran, err = s.redFirst(ctx, root, branch, names)
		}
	}
	if werr := write(out, ran); err != nil || werr != nil {
		return cmp.Or(err, werr)
	}
	return nil
}
