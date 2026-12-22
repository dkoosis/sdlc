package main

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// escapeWindow is how long before a bug fix a PR that wrote its lines
// merged, for the fix to count as a bug that escaped the PR's review
// (R30's 30 days).
const escapeWindow = 30 * 24 * time.Hour

// escape is a bug fix and a PR it blames, by number.
type escape struct{ fix, pr int }

// mergedEscapes is every merged PR a fix could name, and the escapes
// blamed on the PRs on picks from them: the last 500 gh lists, then those
// merged in the North Star's two 30-day windows. gh lists by creation, so
// the 500 may end inside the windows: those merged in each are read by
// merge date, as mergedPRs reads its 14 days, one search a window, as a
// search returns 1000 at most; cut names each window that hit it. --outcomes
// and wrap both read merged PRs and their escapes here.
func mergedEscapes(ctx context.Context, on func(all []pr) []pr) (all []pr, es []escape, cut []string, err error) {
	const fields = "number,title,mergedAt,body,reviews,comments,headRefName"
	if err := ghJSON(ctx, &all, "pr", "list", "--state", "merged", "--limit", "500", "--json", fields); err != nil {
		return nil, nil, nil, err
	}
	now := time.Now()
	day := func(d int) string { return now.AddDate(0, 0, -d).UTC().Format(time.DateOnly) }
	for _, merged := range []string{"merged:>=" + day(30), "merged:" + day(60) + ".." + day(30)} {
		var window []pr
		if err := ghJSON(ctx, &window, "pr", "list", "--state", "merged", "--search", merged, "--limit", "1000", "--json", fields); err != nil {
			return nil, nil, nil, err
		}
		if len(window) == 1000 {
			cut = append(cut, merged)
		}
		for ip := range window {
			if p := &window[ip]; !slices.ContainsFunc(all, func(q pr) bool { return q.Number == p.Number }) {
				all = append(all, *p)
			}
		}
	}
	beads, err := allBeads(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	fixes, err := readFixes(ctx, bugFixes(all, on(all), indexBeads(beads)))
	if err != nil {
		return nil, nil, nil, err
	}
	return all, blamed(all, fixes), cut, nil
}

// blamed is each fix and each of prs it blames, by fix then PR: the PR
// merged within escapeWindow before the fix and wrote a code line the fix
// deleted or changed (readFixes).
func blamed(prs []pr, fixes []fix) []escape {
	var out []escape
	for _, f := range fixes {
		for ip := range prs {
			p := &prs[ip]
			if p.MergedAt.Before(f.at) && f.at.Sub(p.MergedAt) <= escapeWindow && slices.Contains(f.wrote, fmt.Sprintf("(#%d)", p.Number)) {
				out = append(out, escape{f.number, p.Number})
			}
		}
	}
	slices.SortFunc(out, func(a, b escape) int { return cmp.Or(cmp.Compare(a.fix, b.fix), cmp.Compare(a.pr, b.pr)) })
	return out
}

// reviewers is everyone who reviewed p: each bot or Claude review on it
// (reviewOn, one review at a time), the pre-push review when its body
// records one, and whoever left a finding on it (rs).
func reviewers(p pr, rs []remark) []string {
	var names []string
	add := func(name string) {
		if name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	for _, s := range p.Reviews {
		add(reviewedBy(pr{Reviews: []say{s}}))
	}
	for _, s := range p.Comments {
		add(reviewedBy(pr{Comments: []say{s}}))
	}
	for _, m := range prePush.FindAllStringSubmatch(p.Body, -1) {
		add(prePushBy(m))
	}
	for _, r := range rs {
		if r.ReplyTo == 0 {
			add(r.reviewer())
		}
	}
	return names
}

// noReviewer is the line for the escapes on prs no one reviewed: a reviewer's
// own escapes are on its line (addressed).
func noReviewer(prs []pr, remarks map[int][]remark, es []escape) string {
	missed, n := 0, 0
	for ip := range prs {
		p := &prs[ip]
		if len(reviewers(*p, remarks[p.Number])) > 0 {
			continue
		}
		n++
		for _, e := range es {
			if e.pr == p.Number {
				missed++
			}
		}
	}
	return fmt.Sprintf("no reviewer: %d escaped, on %d PRs\n", missed, n)
}

// near is whether hs, the old lines a later diff changed in a file, come
// within 3 lines of line.
func near(hs []hunk, line int) bool {
	return slices.ContainsFunc(hs, func(h hunk) bool { return line >= h.start-3 && line <= h.start+max(h.n, 1)+2 })
}

// fix is a merged PR titled fix: … or that closed a bug bead: its number, when it merged,
// and the PRs that wrote the code lines it changed or removed, each as
// "(#N)".
type fix struct {
	number int
	at     time.Time
	wrote  []string
}

// bugFixes is the PRs among all, merged after the oldest of prs, whose
// title's type is fix or whose body closes a bead of type bug. gh lists PRs by when they were opened, so a fix
// opened before the oldest of prs can still have merged after it.
func bugFixes(all, prs []pr, byID map[string]bead) []pr {
	var since time.Time
	for ip := range prs {
		p := &prs[ip]
		if since.IsZero() || p.MergedAt.Before(since) {
			since = p.MergedAt
		}
	}
	var out []pr
	for ip := range all {
		p := &all[ip]
		if p.MergedAt.After(since) && (strings.HasPrefix(p.Title, "fix:") || slices.ContainsFunc(closes(p.Body), func(id string) bool { return byID[id].Type == "bug" })) {
			out = append(out, *p)
		}
	}
	return out
}

// readFixes blames each PR in prs at its squash-merge commit on main, the
// one whose subject ends "(#N)": the PRs that wrote the code lines it
// changed or removed (unwidened), by blame at its parent, SZZ style; of a
// line it changed in part, the PR that wrote that part (past). Both
// the diff and the blame ignore whitespace, so a reindent blames no one,
// and a line the fix only widened blames no one (unwidened).
// The blame follows a line that a split moved to another file, in a block
// of 20 letters or more counting blamePad lines either side, back to the
// PR that wrote it. A PR with no such commit is skipped.
func readFixes(ctx context.Context, prs []pr) ([]fix, error) {
	if len(prs) == 0 {
		return nil, nil
	}
	merges, err := squashMerges(ctx)
	if err != nil {
		return nil, err
	}
	var fixes []fix
	for ip := range prs {
		p := &prs[ip]
		hash, ok := merges[fmt.Sprintf("(#%d)", p.Number)]
		if !ok {
			continue
		}
		diff, err := command(ctx, "git", "diff", "-U0", "-w", "--no-renames", hash+"^", hash)
		if err != nil {
			return nil, err
		}
		f := fix{number: p.Number, at: p.MergedAt}
		lines, err := fixBlame(ctx, hash, diff)
		if err != nil {
			return nil, err
		}
		for _, path := range slices.Sorted(maps.Keys(lines)) {
			var wrote []string
			for _, l := range lines[path] {
				if m := mergedAs.FindString(l.summary); m != "" && !slices.Contains(wrote, m) {
					wrote = append(wrote, m)
				}
			}
			f.wrote = append(f.wrote, wrote...)
		}
		fixes = append(fixes, f)
	}
	return fixes, nil
}

// squashMerges is each "(#N)" that ends a squash-merge subject on main, to
// its commit's hash.
func squashMerges(ctx context.Context) (map[string]string, error) {
	log, err := command(ctx, "git", "log", branchMain, "--first-parent", "--format=%h %s")
	if err != nil {
		return nil, err
	}
	merges := map[string]string{}
	for line := range strings.Lines(log) {
		hash, subject, _ := strings.Cut(strings.TrimSpace(line), " ")
		if m := mergedAs.FindStringSubmatch(subject); m != nil {
			merges[m[0]] = hash
		}
	}
	return merges, nil
}

// fixBlame is, for each file diff (the fix merged as hash) changed, the
// lines it deleted or changed (unwidened), each blamed at hash's parent,
// SZZ style, on the commit that wrote it, or of a line changed in part, on
// the commit that wrote that part (past). readFixes blames here.
func fixBlame(ctx context.Context, hash, diff string) (map[string][]blameLine, error) {
	spans := edits(diff)
	out := map[string][]blameLine{}
	for path, hunks := range changed(diff, unwidened(diff)) {
		// blame -C finds a move only in a block of 20 letters or more of the
		// lines it is asked about, so each run is blamed with blamePad lines
		// either side and only its own lines are kept: a short line a split
		// moved inside a longer block blames the PR that wrote it (sdlc's
		// fix #838 blamed #786's move of `return star, say + "\n"`).
		old, _ := command(ctx, "git", "show", hash+"^:"+path) // a file it cannot read is blamed unpadded
		last := strings.Count(old, "\n")
		args := []string{"blame", "--line-porcelain", "-w", "-C20"}
		var asked [][2]int
		for _, h := range hunks {
			lo, hi := min(h.start, h.start+h.n-1), max(h.start, h.start+h.n-1)
			asked = append(asked, [2]int{lo, hi})
			args = append(args, "-L", padded(lo, hi, last))
		}
		blame, err := command(ctx, "git", append(args, hash+"^", "--", path)...)
		if err != nil {
			return nil, err
		}
		for _, l := range blameLines(blame) {
			if !slices.ContainsFunc(asked, func(r [2]int) bool { return l.final >= r[0] && l.final <= r[1] }) {
				continue
			}
			if span, ok := spans[path][l.final]; ok {
				if l, err = past(ctx, l, span); err != nil {
					return nil, err
				}
			}
			out[path] = append(out[path], l)
		}
	}
	return out, nil
}

// blamePad is how many lines either side of a changed run fixBlame blames
// with it, so blame -C sees the block a split moved it in.
const blamePad = 5

// mergedAs finds the "(#N)" (m[0]; its number is m[1]) that ends a squash-merge commit's subject.
var mergedAs = regexp.MustCompile(`\(#(\d+)\)$`)

// hunk is a run of old lines a diff changed or removed: the first and how
// many; a run of added lines is 0 lines after the one it follows.
type hunk struct{ start, n int }

// changed is, for each file a unified diff changes, its hunks of the
// changed lines keep takes ("-" or "+" in front, with its old line
// number), or of every changed line
// when keep is nil, read from the lines diffLines numbers, so git's -U0
// and GitHub's diffs, with 3 lines of context, read the same. A new file
// changes no old line.
func changed(diff string, keep func(path, line string, old int) bool) map[string][]hunk {
	out := map[string][]hunk{}
	for d := range diffLines(diff) {
		path, line := d.oldPath, string(d.sign)+d.text
		if path == "" || d.sign == ' ' || keep != nil && !keep(path, line, d.old) {
			continue
		}
		hs := out[path]
		last := hunk{}
		if len(hs) > 0 {
			last = hs[len(hs)-1]
		}
		switch {
		case d.sign == '+':
			if len(hs) == 0 || last.start+max(last.n, 1) != d.old {
				out[path] = append(hs, hunk{d.old - 1, 0})
			}
		case len(hs) > 0 && last.n > 0 && last.start+last.n == d.old:
			hs[len(hs)-1].n++
		default:
			out[path] = append(hs, hunk{d.old, 1})
		}
	}
	return out
}

// blamable is whether line, a line of path a git diff -U0 changes, is an
// old line it deleted or changed that a fix can blame (Herbold et al.):
// code, not in a test or a doc, and not blank or a comment in its file's
// language.
func blamable(path, line string) bool {
	text := strings.TrimSpace(line[1:])
	return strings.HasPrefix(line, "-") && code(path) && text != "" && !commented(path, text) && !bumped(path, text)
}

// unwidened is blamable, less each old Go line the added lines of one
// hunk, read as one line, keep whole but for "|| x" inserted, where x calls
// a function the fix adds (widened): the old condition holds where it did,
// and the new case exists only because the fix added it, so the PR that
// wrote the line let no bug through (sdlc's fix #817 added
// "|| ... listed(old, a)" to the return #816 wrote). So too one narrowed by
// "&& x": the case x sets apart is one only the fix's new function names,
// which the old line's author had no word for (sdlc's fix #843 added
// "&& !moved(path, old)" to the "})" #817 wrote). A condition changed with
// no new function, as a missed case is, still blames.
//
// A deleted duplicate still blames too. A rule that spared a deleted block
// whose text stands elsewhere after the fix would change none of the last 50
// PRs: a real clean-up (#1045) rewords the copy it keeps. And it would clear
// #627 and #631, whose block fix #651 moved to where the dry run reaches it
// (sdlc-2bwd).
func unwidened(diff string) func(path, line string, at int) bool {
	funcs := map[string]bool{}      // the functions the fix adds
	runs := map[string][][]string{} // by Go file, each hunk's added lines, trimmed
	prevHunk := -1
	for d := range diffLines(diff) {
		if d.sign != '+' || filepath.Ext(d.oldPath) != ".go" {
			continue
		}
		if m := newFunc.FindStringSubmatch(d.text); m != nil {
			funcs[m[1]+m[2]] = true
		}
		r, t := runs[d.oldPath], strings.TrimSpace(d.text)
		if d.hunk != prevHunk || len(r) == 0 {
			r = append(r, []string{t})
		} else {
			r[len(r)-1] = append(r[len(r)-1], t)
		}
		runs[d.oldPath], prevHunk = r, d.hunk
	}
	// fresh is whether Go code x calls a function the fix adds: a case only
	// the fix has a word for.
	fresh := func(x string) bool {
		return slices.ContainsFunc(called.FindAllStringSubmatch(x, -1), func(m []string) bool { return funcs[m[1]] })
	}
	// widened is whether a keeps old whole but for "|| x" or "&& x"
	// inserted, or "x ||" or "x &&", where x calls a function the fix adds.
	widened := func(old, a string) bool {
		if len(a) <= len(old) || a[0] != old[0] {
			return false
		}
		p := 0
		for p < len(old) && p < len(a) && old[p] == a[p] {
			p++
		}
		q := 0
		for q < len(old)-p && old[len(old)-1-q] == a[len(a)-1-q] {
			q++
		}
		if p+q != len(old) {
			return false
		}
		// An insertion before text it ends with reads as one later: "x && !"
		// put in after "&& !" is "&& !x" put in before it, as sdlc's fix
		// #851 put "&& !split(…)" before #843's "&& !moved(…)". Slide the
		// insertion back until it opens with "||" or "&&" outside a string,
		// or, put before the first clause, ends with one.
		for s, e := p, len(a)-q; ; s, e = s-1, e-1 {
			in := strings.TrimSpace(a[s:e])
			x, ok := strings.CutPrefix(in, "||")
			if !ok {
				x, ok = strings.CutPrefix(in, "&&")
			}
			if !ok {
				x, ok = strings.CutSuffix(in, "||")
			}
			if !ok {
				x, ok = strings.CutSuffix(in, "&&")
			}
			ok = ok && !inLiteral(a[:s]) && !inLiteral(a[:e])
			if ok {
				return fresh(x)
			}
			if s == 0 || a[s-1] != a[e-1] {
				return false
			}
		}
	}
	return func(path, line string, at int) bool {
		return blamable(path, line) && !split(runs[path], strings.TrimSpace(line[1:]), widened)
	}
}

// split is whether some run of up to 10 lines in one hunk of runs, read
// as one line, is one that is (old, a), so a line the fix split over
// several still matches.
func split(runs [][]string, old string, is func(old, a string) bool) bool {
	for _, r := range runs {
		for i := range r {
			for j := i + 1; j <= min(i+10, len(r)); j++ {
				if is(old, strings.Join(r[i:j], " ")) {
					return true
				}
			}
		}
	}
	return false
}

// inLiteral is whether Go code ends inside a string or rune literal.
func inLiteral(code string) bool {
	var open byte // the quote that opened the literal it is in, or 0
	for i := 0; i < len(code); i++ {
		switch c := code[i]; {
		case open == 0 && (c == '"' || c == '\'' || c == '`'):
			open = c
		case open != 0 && open != '`' && c == '\\':
			i++
		case c == open:
			open = 0
		}
	}
	return open != 0
}

// newFunc finds the name of a Go function an added line declares, at the
// left margin as "func name(" or inside one as "name := func(": m[1]+m[2].
var newFunc = regexp.MustCompile(`^(?:func (?:\([^)]*\) )?([A-Za-z_]\w*)\(|\s*([A-Za-z_]\w*) := func\()`)

// called finds each name a Go expression calls: m[1] in "name(".
var called = regexp.MustCompile(`\b([A-Za-z_]\w*)\(`)

// code is whether path holds code, not a test or a doc: a fix's change to
// a test or a doc blames no one, and their lines buy no reviewer. A test is
// Go's _test.go, TypeScript's .test.ts or under testdata/. A doc is a file
// under docs/ or any markdown, a skill's SKILL.md and its references too.
func code(path string) bool {
	return !strings.HasPrefix(path, "docs/") && filepath.Ext(path) != ".md" && !test(path)
}

// test is whether path is a test: Go's _test.go, TypeScript's .test.ts or
// under testdata/.
func test(path string) bool {
	return strings.HasSuffix(path, "_test.go") || strings.HasSuffix(path, ".test.ts") || strings.Contains("/"+path, "/testdata/")
}

// commented is whether text, a line of path, is a comment: "//" or "/*" in Go
// and TypeScript, "#" in shell, YAML and the Makefile.
func commented(path, text string) bool {
	switch filepath.Ext(path) {
	case ".go", ".ts":
		return strings.HasPrefix(text, "//") || strings.HasPrefix(text, "/*")
	}
	return strings.HasPrefix(text, "#")
}

// bumped is whether text, a line of path, is a JSON manifest's version, which
// every release rewrites: a fix that bumps it blames no one.
func bumped(path, text string) bool {
	return filepath.Ext(path) == ".json" && strings.HasPrefix(text, `"version":`)
}

// blameLine is one line of git blame --line-porcelain: the commit that
// wrote it, its line there and in the blamed file, the file it was in at
// that commit, the commit's subject and the line's text.
type blameLine struct {
	sha, file, summary, text string
	orig, final              int
}

// blameLines reads git blame --line-porcelain, which gives each line its
// commit's headers in full.
func blameLines(porcelain string) []blameLine {
	var out []blameLine
	var l blameLine
	for line := range strings.Lines(porcelain) {
		line = strings.TrimSuffix(line, "\n")
		if text, ok := strings.CutPrefix(line, "\t"); ok {
			l.text = text
			out = append(out, l)
			l = blameLine{}
			continue
		}
		key, value, _ := strings.Cut(line, " ")
		switch key {
		case "summary":
			l.summary = value
		case "filename":
			l.file = value
		default:
			if f := strings.Fields(line); len(f) >= 3 && len(f[0]) == 40 && strings.Trim(f[0], "0123456789abcdef") == "" {
				l.sha = f[0]
				l.orig, _ = strconv.Atoi(f[1])
				l.final, _ = strconv.Atoi(f[2])
			}
		}
	}
	return out
}

// span is the part of a line a diff changed: its text from lo to hi.
type span struct{ lo, hi int }

// edited is the part of to that differs from from, once their common
// start and end are set aside; a pure deletion is an empty span.
func edited(from, to string) span {
	p := 0
	for p < len(from) && p < len(to) && from[p] == to[p] {
		p++
	}
	s := 0
	for s < len(from)-p && s < len(to)-p && from[len(from)-1-s] == to[len(to)-1-s] {
		s++
	}
	return span{p, len(to) - s}
}

// touches is whether a and b share a character, or either is empty: an
// insertion says the line left something out, which its last writer did,
// and a deletion may have been the bug.
func (a span) touches(b span) bool {
	return a.lo == a.hi || b.lo == b.hi || a.lo < b.hi && b.lo < a.hi
}

// pair is an old line a diff changed and the line that took its place:
// its file, its number on each side and its text on each side.
type pair struct {
	path     string
	old, new int
	from, to string
}

// pairs is each old line diff changed into one new line: in a hunk that
// deletes as many lines as it adds, the nth deleted line and the nth
// added one, blank lines and comments set aside, as blame sets them aside
// (sdlc's #442 added a comment above the line it changed). A hunk of
// uneven sides pairs none, so a line it added is not read as another's
// edit.
func pairs(diff string) []pair {
	var out []pair
	var olds, news []diffLine
	flush := func() {
		if len(olds) == len(news) {
			for k := range olds {
				out = append(out, pair{olds[k].oldPath, olds[k].old, news[k].new, olds[k].text, news[k].text})
			}
		}
		olds, news = nil, nil
	}
	last := 0
	for d := range diffLines(diff) {
		if d.hunk != last {
			flush()
			last = d.hunk
		}
		if text := strings.TrimSpace(d.text); text == "" || commented(d.oldPath, text) {
			continue
		}
		switch d.sign {
		case '-':
			olds = append(olds, d)
		case '+':
			news = append(news, d)
		}
	}
	flush()
	return out
}

// edits is, for each file of a diff and each old line it changed into
// one new line (pairs), the part of the old line it changed.
func edits(diff string) map[string]map[int]span {
	out := map[string]map[int]span{}
	for _, p := range pairs(diff) {
		if out[p.path] == nil {
			out[p.path] = map[int]span{}
		}
		out[p.path][p.old] = edited(p.to, p.from)
	}
	return out
}

// past is who wrote the part of l, a line at a fix's parent, that the fix
// changed (fixed): l's commit when it wrote any of that part, as SZZ
// blames; else, when it changed only another part of the line, the
// commit blame finds past it, and so on back. sdlc's fix #805 changed
// s.Minutes < s.full in a line #514 had only extended with + seen, and
// #442 before it with why == atLimit &&; #805 blames neither.
func past(ctx context.Context, l blameLine, fixed span) (blameLine, error) {
	text := l.text
	for range 10 {
		diff, err := command(ctx, "git", "show", "-U0", "-w", "--no-renames", "--format=", l.sha, "--", l.file)
		if err != nil {
			return l, err
		}
		// blame -w passes over a reindent, so the line may sit at another
		// indent in l's commit: match it without, and move the part fixed
		// by the difference
		var p *pair
		for _, q := range pairs(diff) {
			if q.new == l.orig && strings.TrimLeft(q.to, " \t") == strings.TrimLeft(text, " \t") {
				p = &q
			}
		}
		if p == nil {
			return l, nil // l's commit added the line, or changed it with others
		}
		shift := len(p.to) - len(text)
		fixed = span{max(fixed.lo+shift, 0), max(fixed.hi+shift, 0)}
		from, wrote := p.from, edited(p.from, p.to)
		if wrote.touches(fixed) {
			return l, nil // l's commit wrote the part fixed
		}
		if fixed.lo >= wrote.hi { // the part fixed sits after the commit's change
			fixed.lo, fixed.hi = fixed.lo+len(from)-len(p.to), fixed.hi+len(from)-len(p.to)
		}
		// blame the line as it stood before l's commit, at that commit's
		// parent, so -C20 follows a split that moved it there; blame with
		// --ignore-rev at the fix's parent does not (sdlc's fix #845 stepped
		// past #515's -C20 and blamed #511's move of the line)
		text = from
		prior, err := command(ctx, "git", "show", l.sha+"^:"+p.path)
		if err != nil {
			return l, err
		}
		blame, err := command(ctx, "git", "blame", "--line-porcelain", "-w", "-C20",
			"-L", padded(p.old, p.old, strings.Count(prior, "\n")), l.sha+"^", "--", p.path)
		if err != nil {
			return l, err
		}
		ls := blameLines(blame)
		i := slices.IndexFunc(ls, func(b blameLine) bool { return b.final == p.old })
		if i < 0 || i >= len(ls) {
			return l, nil
		}
		next := ls[i]
		next.final = l.final
		l = next
	}
	return l, nil
}

// padded is the -L range of lines lo to hi with blamePad lines either
// side, clamped to a file of last lines, so blame -C sees the block a
// split moved them in.
func padded(lo, hi, last int) string {
	return fmt.Sprintf("%d,%d", max(min(lo, 1), lo-blamePad), max(hi, min(last, hi+blamePad)))
}
