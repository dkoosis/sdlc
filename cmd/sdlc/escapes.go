package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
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
// changed or removed (unextended), by blame at its parent, SZZ style; of a
// line it changed in part, the PR that wrote that part (past). Both
// the diff and the blame ignore whitespace, so a reindent blames no one,
// and a line the fix only extended blames no one (unextended).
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
// lines it deleted or changed (unextended), each blamed at hash's parent,
// SZZ style, on the commit that wrote it, or of a line changed in part, on
// the commit that wrote that part (past). readFixes and the rework bench
// both blame here, so the bench's cases are the escapes --outcomes counts.
func fixBlame(ctx context.Context, hash, diff string) (map[string][]blameLine, error) {
	spans := edits(diff)
	out := map[string][]blameLine{}
	src := func(path string) string {
		out, _ := command(ctx, "git", "show", hash+":"+path) // a file it cannot read carries nothing
		return out
	}
	// seen is whether lit, a Go literal, is anywhere in the tree the fix
	// changed: a const that names it names a case the code had.
	seen := func(lit string) bool {
		_, err := command(ctx, "git", "grep", "-q", "-F", lit, hash+"^")
		var exit *exec.ExitError
		// grep exits 1 for no match; any other failure, as a parent it cannot
		// read, counts as seen, so the line keeps its blame
		return !errors.As(err, &exit) || exit.ExitCode() != 1
	}
	for path, hunks := range changed(diff, unextended(diff, src, seen)) {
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

// movedLetters is how many letters a line needs to count as moved into a
// new function in another file: the bar blame -C20 sets for a moved block.
const movedLetters = 20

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

// unextended is blamable, less each old line diff only extended with a
// field the same diff declares: an added line in its file keeps all of the
// old line, which ends in a closing bracket, and inserts ", name…" before
// that bracket, where name begins another added line as a declaration
// ("name bool"). The old line still does what it did; the new item exists
// only because the fix added it, so the PR that wrote the line let no bug
// through (mnemd's fix #1219 added a field to a literal #988 wrote). So too
// a Makefile's .PHONY line whose words an added line keeps in order,
// inserting only targets the diff declares ("name:"): mnemd's fix #1223
// added body-links to the line #1206 wrote. A prerequisite added to a
// target's own line changes what it runs, and still blames. An item
// the fix did not declare, a missing flag or argument, still blames. So
// too a Go return an added return in its file keeps, its values the same
// once zeros are set aside (reshaped): the fix moved it into a function of
// another shape, and its value is what it was (sdlc's fix #798 moved the
// "failed: " + exitWhy(err) return #757 wrote into readingsOf). So too a
// Go line a line of the fixed file keeps whole, or with defer in front,
// inside a function the fix adds (lifted): the fix moved it there, and it
// does what it did (sdlc's fix #801 moved #793's three bd dolt pull lines
// into doltPull), in its own file or another, even where git kept the new
// function's copy as an unchanged line (sdlc's fix #845 moved #816's
// changed(diff, unextended(diff)) loop from reworkbench.go into fixBlame,
// which took over readFixes' own copy). Each such line excuses one old line, and a line with no
// letter, as a lone "}", none. A line moved within its function, as a
// reorder does, still blames. So too a Go line the added lines of one hunk,
// read as one line, keep whole but for "|| x" inserted, where x calls a
// function the fix adds (widened): the old condition holds where it did,
// and the new case exists only because the fix added it (sdlc's fix #817
// added "|| ... listed(old, a)" to the return #816 wrote), or narrowed by
// "&& x" so: the case x sets apart is one only the fix's new function
// names, which the old line's author had no word for (sdlc's fix #843
// added "&& !moved(path, old)" to the "})" #817 wrote). A condition
// changed with no new function, as a missed case is, still blames. So too
// a Go line the fix changes into one new line only to carry a new value
// (carried): a return, or an assignment from a call, that keeps its items in order and
// gains only zeros or names the fix declares, or a function line that
// keeps its name and parameters and gains results. The old line does what
// it did; the new value exists only because the fix added it (sdlc's fix
// #834 carried a running run's ID through the lines #617 wrote). A return
// that gains a name the fix does not declare still blames. Carried too: an
// if's init that does so; a ":=" turned "=" whose names became results the
// fix added to the function's line; a format string that only gains verbs
// at its end for new last items, each a call to a function the fix adds;
// and a line whose one part the fix names, by an added "name = part" with
// a name it declares (sdlc's fix #836 threaded a held bead's holder
// through the lines #503 wrote, and named it in their error). So too a
// Go line whose one part the fix moves into a function it adds, which
// returns that part (extracted). A new case counts as widened too when it
// names a const or var the fix adds whose literal the tree before it never
// held (seen): a const for a value the old code had, as a missed case is,
// still blames. So too the line that appends to a list, and the return that
// gives the list, when the fix collects the items in a list it declares
// and returns the old one with that on it (detoured), and an assignment
// that gains names the fix declares, each set to true or a zero (flagged):
// the fix put its own step between (sdlc's fix #979 marked the merged
// beads among #941's stalled ones). Two lines that serve only that
// case blame no one: a message whose case name becomes the subject the if
// above it tests (recased), and a named part the fix adds to only inside
// "if … == <new case> {" (named). mnemd's fix #1313 added face-page-size
// so to lines #1118, #1219 and #1147 wrote.
func unextended(diff string, src func(path string) string, seen func(lit string) bool) func(path, line string, at int) bool {
	added := map[string][]string{}
	declared := map[string]bool{}
	targets, rewritten := map[string]bool{}, map[string]bool{}
	lifted := map[string]map[string]int{} // by Go file, the lines inside a function the fix adds, and how many of each
	type funcAt struct {
		name string
		at   int // its "func " line in the fixed file
	}
	newFuncs := map[string][]funcAt{} // by Go file, each "func " line the fix adds
	gone := map[string]bool{}         // each Go file and function name a deleted "func " line held
	prevHunk := -1
	runs := map[string][][]string{}                           // by Go file, each hunk's added lines, trimmed
	funcs := map[string]bool{}                                // the functions the fix adds
	consts, oldConsts := map[string]bool{}, map[string]bool{} // each const or var an added Go line declares at the left margin, true when its literal is new; each a deleted one did
	type decl struct {
		path, name string
		at         int // its line in the fixed file, or the one a deleted line came before
		added      bool
	}
	var decls []decl // each name a changed Go line declares
	type naming struct {
		name, part string
		at         int // its line in the fixed file
	}
	namings := map[string][]naming{} // by Go file, each added "name = part"
	type placed struct {
		text string
		at   int // its line in the fixed file
	}
	goAdded := map[string][]placed{}      // by Go file, each added line, trimmed
	goDeleted := map[string]map[int]int{} // by Go file, each deleted line's number to the fixed file's line before it
	for d := range diffLines(diff) {
		if filepath.Ext(d.oldPath) == ".go" {
			switch d.sign {
			case '+':
				goAdded[d.oldPath] = append(goAdded[d.oldPath], placed{strings.TrimSpace(d.text), d.new})
			case '-':
				if goDeleted[d.oldPath] == nil {
					goDeleted[d.oldPath] = map[int]int{}
				}
				goDeleted[d.oldPath][d.old] = max(d.new-1, 1)
			}
		}
		if m := newFunc.FindStringSubmatch(d.text); len(m) > 1 && m[1] != "" && filepath.Ext(d.oldPath+d.newPath) == ".go" {
			switch d.sign {
			case '+':
				newFuncs[d.newPath] = append(newFuncs[d.newPath], funcAt{m[1], d.new})
			case '-':
				gone[d.oldPath+" "+m[1]] = true
			}
		}
		if m := newConst.FindStringSubmatch(d.text); m != nil && filepath.Ext(d.oldPath+d.newPath) == ".go" {
			switch d.sign {
			case '+':
				consts[m[1]] = m[2] != "" && !seen(m[2])
			case '-':
				oldConsts[m[1]] = true
			}
		}
		if m := makeTarget.FindStringSubmatch(d.text); m != nil && d.sign == '-' && makefile(d.oldPath) {
			rewritten[m[1]] = true
		}
		if d.sign == '+' && filepath.Ext(d.oldPath) == ".go" {
			if m := newFunc.FindStringSubmatch(d.text); m != nil {
				funcs[m[1]+m[2]] = true
			}
			for _, n := range declaredNames(d.text) {
				decls = append(decls, decl{d.oldPath, n, d.new, true})
			}
			if m := naming1.FindStringSubmatch(strings.TrimSpace(d.text)); m != nil {
				namings[d.oldPath] = append(namings[d.oldPath], naming{m[1], m[2], d.new})
			}
			r, t := runs[d.oldPath], strings.TrimSpace(d.text)
			if d.hunk != prevHunk || len(r) == 0 {
				r = append(r, []string{t})
			} else {
				r[len(r)-1] = append(r[len(r)-1], t)
			}
			runs[d.oldPath], prevHunk = r, d.hunk
		}
		if d.sign == '-' && filepath.Ext(d.oldPath) == ".go" {
			for _, n := range declaredNames(d.text) {
				decls = append(decls, decl{d.oldPath, n, d.new, false})
			}
		}
		if d.sign == '+' {
			a := strings.TrimSpace(d.text)
			added[d.oldPath] = append(added[d.oldPath], a)
			if m := declares.FindStringSubmatch(a); m != nil {
				declared[m[1]] = true
			}
			// A rule line declares a target; "name: VAR=value" only sets a
			// variable for a target that may already exist, so it declares none.
			if m := makeTarget.FindStringSubmatch(d.text); m != nil && makefile(d.oldPath) && !strings.Contains(d.text, "=") {
				targets[m[1]] = true
			}
		}
	}
	for n := range oldConsts {
		delete(consts, n) // one the fix only rewrote is not new
	}
	// fresh is whether Go code x calls a function the fix adds or names a
	// const or var it adds set to a literal new to the tree: a case only
	// the fix has a word for.
	fresh := func(x string) bool {
		return slices.ContainsFunc(called.FindAllStringSubmatch(x, -1), func(m []string) bool { return funcs[m[1]] }) ||
			slices.ContainsFunc(goWord.FindAllString(x, -1), func(w string) bool { return consts[w] })
	}
	// A function the fix adds runs from its added "func " line to the "}"
	// that closes it at the left margin, read in the fixed file: git may
	// line an old line up with its copy there, so the copy is not added. A
	// function whose "func " line the fix only changed, as a new result, is
	// not new, and its body moved nowhere.
	returns := map[string]oneReturn{} // each function the fix adds whose body is one return
	for path, fs := range newFuncs {
		lines := strings.Split(src(path), "\n")
		for _, f := range fs {
			n := f.at
			if gone[path+" "+f.name] || n < 1 || n > len(lines) || strings.HasSuffix(lines[n-1], "}") {
				continue // nor does a function on one line hold a line moved into it
			}
			if _, params, _, ok := funcLists(lines[n-1]); ok && n+1 < len(lines) && lines[n+1] == "}" {
				if e, ok := strings.CutPrefix(strings.TrimSpace(lines[n]), "return "); ok {
					names := make([]string, len(params))
					for i, p := range params {
						names[i] = strings.Fields(p)[0]
					}
					returns[f.name] = oneReturn{names, e}
				}
			}
			for i := n; i < len(lines) && lines[i] != "}" && !strings.HasPrefix(lines[i], "func "); i++ {
				if strings.ContainsFunc(lines[i], unicode.IsLetter) {
					if lifted[path] == nil {
						lifted[path] = map[string]int{}
					}
					lifted[path][strings.TrimSpace(lines[i])]++
				}
			}
		}
	}
	// listed is whether a keeps old's words in order and each word it
	// inserts is a new target the diff declares: one whose old line it did
	// not rewrite, so the target did not exist before.
	listed := func(old, a string) bool {
		ow, aw := strings.Fields(old), strings.Fields(a)
		if len(aw) <= len(ow) {
			return false
		}
		i := 0
		for _, w := range aw {
			switch {
			case i < len(ow) && w == ow[i]:
				i++
			case !targets[w] || rewritten[w]:
				return false
			}
		}
		return i == len(ow)
	}
	extends := func(old, a string) bool {
		for k := len(old) - 1; k >= 0 && strings.ContainsRune(")]},;", rune(old[k])); k-- {
			head, tail := old[:k], old[k:]
			if !strings.ContainsAny(tail, ")]}") || len(a) <= len(old) || !strings.HasPrefix(a, head) || !strings.HasSuffix(a, tail) {
				continue
			}
			if m := appended.FindStringSubmatch(a[len(head) : len(a)-len(tail)]); len(m) > 1 && declared[m[1]] {
				return true
			}
		}
		return false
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
	// moved is whether old, a Go line of path, is one a line in a new
	// function keeps, whole or behind defer, and spends that line so it
	// excuses no other. A defer the fix drops still blames. A line in
	// another file's new function counts only with movedLetters letters or
	// more, the block blame -C20 takes for a move, so a common short line
	// such as "return err" does not match a stranger's.
	moved := func(path, old string) bool {
		if filepath.Ext(path) != ".go" {
			return false
		}
		letters := 0
		for _, r := range old {
			if unicode.IsLetter(r) {
				letters++
			}
		}
		for _, a := range []string{old, "defer " + old} {
			if lifted[path][a] > 0 {
				lifted[path][a]--
				return true
			}
		}
		if letters < movedLetters {
			return false
		}
		for _, other := range slices.Sorted(maps.Keys(lifted)) {
			for _, a := range []string{old, "defer " + old} {
				if lifted[other][a] > 0 {
					lifted[other][a]--
					return true
				}
			}
		}
		return false
	}
	// scope is the line of the function that holds line n of path in the
	// fixed file: the last "func " line at or above it, or 0.
	files := map[string][]string{}
	scope := func(path string, n int) int {
		if _, ok := files[path]; !ok {
			files[path] = strings.Split(src(path), "\n")
		}
		lines := files[path]
		for i := min(n, len(lines)); i >= 1; i-- {
			if strings.HasPrefix(lines[i-1], "func ") {
				return i
			}
		}
		return 0
	}
	// fixNames is the names the fix declares in the function that holds
	// line n of path: those an added line there declares and no deleted
	// line there did, so a caller's new name carries nothing into another
	// function.
	fixNames := func(path string, n int) map[string]bool {
		fn, names := scope(path, n), map[string]bool{}
		for _, d := range decls {
			if d.path == path && d.added && scope(path, d.at) == fn {
				names[d.name] = true
			}
		}
		for _, d := range decls {
			if d.path == path && !d.added && scope(path, d.at) == fn {
				delete(names, d.name)
			}
		}
		return names
	}
	// carries is, by Go file, the number of each old line the diff changed
	// into one new line only to carry a new value.
	carries := map[string]map[int]bool{}
	// results is, by Go file and the line of a function line the fix
	// changed, the named results it added there.
	results := map[string]map[int]map[string]bool{}
	ps := pairs(diff)
	for _, p := range ps {
		_, _, or, ok := funcLists(strings.TrimSpace(p.from))
		_, _, ar, ok2 := funcLists(strings.TrimSpace(p.to))
		if !ok || !ok2 || filepath.Ext(p.path) != ".go" {
			continue
		}
		had := declaredNames("func f() (" + strings.Join(or, ", ") + ")")
		for _, n := range declaredNames("func f() (" + strings.Join(ar, ", ") + ")") {
			if !slices.Contains(had, n) {
				if results[p.path] == nil {
					results[p.path] = map[int]map[string]bool{}
				}
				if results[p.path][p.new] == nil {
					results[p.path][p.new] = map[string]bool{}
				}
				results[p.path][p.new][n] = true
			}
		}
	}
	for _, p := range ps {
		if filepath.Ext(p.path) != ".go" {
			continue
		}
		from, to, names := strings.TrimSpace(p.from), strings.TrimSpace(p.to), fixNames(p.path, p.new)
		if carried(from, to, names, results[p.path][scope(p.path, p.new)]) || noted(from, to, func(v string) bool {
			m := callee.FindString(v)
			return names[v] || m != "" && funcs[strings.TrimSuffix(m, "(")] && call(v)
		}) {
			if carries[p.path] == nil {
				carries[p.path] = map[int]bool{}
			}
			carries[p.path][p.old] = true
		}
	}
	// newCase is the subject e of line, a Go "if e == … {" whose condition
	// names a case only the fix has a word for (fresh), or "".
	newCase := func(line string) string {
		m := ifCase.FindStringSubmatch(strings.TrimSpace(line))
		if len(m) < 3 || !fresh(m[1]) {
			return ""
		}
		return m[2]
	}
	// recased is whether an added line of path, the first in the body of
	// an if on a new case (newCase), is old with one word W of its string
	// literal, each time it appears, put in as the if's subject e: the
	// message names whichever case it serves, and reads as it did in the
	// old one (mnemd's fix #1313 turned #1219's "retired-name: …" into
	// u.Code + ": …" under "|| u.Code == codeFacePageSize"). A message the
	// fix rewords still blames.
	recased := func(path, old string) bool {
		if _, ok := files[path]; !ok {
			files[path] = strings.Split(src(path), "\n")
		}
		lines := files[path]
		return slices.ContainsFunc(goAdded[path], func(a placed) bool {
			if a.at < 2 || a.at > len(lines) {
				return false
			}
			e := newCase(lines[a.at-2])
			return e != "" && renamed(old, a.text, e)
		})
	}
	// named is whether the line after an added "name = part" is old
	// with part, each time it appears, replaced by name, where the fix
	// declares name in that function and sets it nowhere else there: the
	// name holds what part was. A name the fix sets again, as a count, or
	// declares elsewhere still blames.
	named := func(path, old string) bool {
		return slices.ContainsFunc(namings[path], func(n naming) bool {
			if n.part == n.name || !strings.Contains(old, n.part) || !fixNames(path, n.at)[n.name] {
				return false
			}
			lines := files[path] // scope, through fixNames, has read it
			fn := scope(path, n.at)
			next := n.at
			if next < len(lines) && newCase(lines[next]) != "" {
				next = blockEnd(lines, next) + 1 // the new case's block sits between them
			}
			if next >= len(lines) || strings.TrimSpace(lines[next]) != strings.ReplaceAll(old, n.part, n.name) {
				return false
			}
			sets := 0
			for i := fn; i < len(lines) && !strings.HasPrefix(lines[i], "func "); i++ {
				if assigns(strings.TrimSpace(lines[i]), n.name) && (i == 0 || newCase(lines[i-1]) == "") {
					sets++
				}
			}
			return sets == 1
		})
	}
	// inScope is the added lines of path in the function that held old
	// line at, so unpacked reads only the fix's own rewrite of that call.
	inScope := func(path string, at int) []string {
		fn := scope(path, goDeleted[path][at])
		var out []string
		for _, a := range goAdded[path] {
			if scope(path, a.at) == fn {
				out = append(out, a.text)
			}
		}
		return out
	}
	// A detour is an "x = append(x, v)" the fix turned into "t =
	// append(t, v)", t a name it declares, in a function whose last
	// statement is now a return that gives "append(x, t...)": each item still
	// reaches x's reader, but by an exit before the end, as a failed step's.
	type detour struct {
		path, list, whole string
		old, fn           int
	}
	var detours []detour
	for _, p := range ps {
		from, to := appendsTo.FindStringSubmatch(strings.TrimSpace(p.from)), appendsTo.FindStringSubmatch(strings.TrimSpace(p.to))
		if filepath.Ext(p.path) != ".go" || from == nil || to == nil || from[1] != from[2] || to[1] != to[2] || from[3] != to[3] || !fixNames(p.path, p.new)[to[1]] {
			continue
		}
		whole := "append(" + from[1] + ", " + to[1] + "...)"
		fn := scope(p.path, p.new) // reads files[p.path]
		lines := files[p.path]
		end := fn
		for end < len(lines) && lines[end] != "}" {
			end++
		}
		if end == 0 || end >= len(lines) {
			continue // no closing brace, so no last statement to read
		}
		if r, ok := strings.CutPrefix(strings.TrimSpace(lines[end-1]), "return "); ok && slices.Contains(items(r), whole) {
			detours = append(detours, detour{p.path, from[1], whole, p.old, fn})
		}
	}
	// detoured is whether old, line at of path, is a detour's append, or a
	// return of its list that an added return keeps, the list whole.
	detoured := func(path, old string, at int) bool {
		return slices.ContainsFunc(detours, func(d detour) bool {
			if d.path != path || d.fn != scope(path, goDeleted[path][at]) {
				return false
			}
			if d.old == at {
				return true
			}
			o, ok := strings.CutPrefix(old, "return ")
			return ok && slices.ContainsFunc(inScope(path, at), func(a string) bool {
				n, ok := strings.CutPrefix(a, "return ")
				was := items(o)
				for i, v := range was {
					if v == d.list {
						was[i] = d.whole
					}
				}
				return ok && slices.Contains(items(o), d.list) && slices.Equal(was, items(n))
			})
		})
	}
	// locals is each name the function that held old line at declares,
	// its parameters too, in the fixed file, so extracted reads a moved
	// part's free name as the one it was there only when it is not local.
	locals := func(path string, at int) map[string]bool {
		fn, out := scope(path, goDeleted[path][at]), map[string]bool{}
		lines := files[path] // scope has read it
		for i := fn - 1; fn > 0 && i < len(lines) && lines[i] != "}" && (i == fn-1 || !strings.HasPrefix(lines[i], "func ")); i++ {
			for _, n := range declaredNames(lines[i]) {
				out[n] = true
			}
		}
		return out
	}
	return func(path, line string, at int) bool {
		if !blamable(path, line) || carries[path][at] {
			return false
		}
		old := strings.TrimSpace(line[1:])
		if filepath.Ext(path) == ".go" && (named(path, old) || recased(path, old) || detoured(path, old, at)) {
			return false
		}
		var local map[string]bool
		if filepath.Ext(path) == ".go" {
			local = locals(path, at)
		}
		return !slices.ContainsFunc(added[path], func(a string) bool {
			return extends(old, a) || makefile(path) && strings.HasPrefix(old, ".PHONY:") && listed(old, a) ||
				filepath.Ext(path) == ".go" && (reshaped(old, a) || extracted(old, a, returns, local))
		}) && !split(runs[path], old, widened) && !moved(path, old) && (filepath.Ext(path) != ".go" || !unpacked(old, inScope(path, at)))
	}
}

// oneReturn is a Go function whose body is one return: its parameters'
// names and the value it returns.
type oneReturn struct {
	params []string
	value  string
}

// extracted is whether a, a Go line, is old with one part replaced by a
// call to a function the fix adds (returns) that returns that part, read
// with the call's arguments, each a name, for its parameters: the fix
// moved the part into the function, and it computes what it did (sdlc's
// fix #869 moved #867's -L range into padded(lo, hi, last)). A part the
// fix changes as it moves it still blames, and so does one whose free
// name the function that held old declares (local): in the new function
// that name is another one.
func extracted(old, a string, returns map[string]oneReturn, local map[string]bool) bool {
calls:
	for _, m := range called.FindAllStringSubmatchIndex(a, -1) {
		f, ok := returns[a[m[2]:m[3]]]
		end := closing(a[m[1]-1:])
		if !ok || end < 0 || inLiteral(a[:m[0]]) {
			continue
		}
		args := items(a[m[1] : m[1]-1+end])
		if len(args) != len(f.params) || slices.ContainsFunc(args, func(v string) bool { return !argName.MatchString(v) }) {
			continue
		}
		var part strings.Builder
		at := 0
		for _, w := range goName.FindAllStringIndex(f.value, -1) {
			i := slices.Index(f.params, f.value[w[0]:w[1]])
			if w[0] > 0 && f.value[w[0]-1] == '.' || inLiteral(f.value[:w[0]]) {
				continue
			}
			if i < 0 {
				if local[f.value[w[0]:w[1]]] {
					continue calls
				}
				continue
			}
			part.WriteString(f.value[at:w[0]] + args[i])
			at = w[1]
		}
		part.WriteString(f.value[at:])
		if a[:m[0]]+part.String()+a[m[1]+end:] == old {
			return true
		}
	}
	return false
}

// argName is a Go name, or a name with its selectors, as "s.lo"; goName
// finds each name in Go code.
var argName, goName = regexp.MustCompile(`^[A-Za-z_][\w.]*$`), regexp.MustCompile(`[A-Za-z_]\w*`)

// unpacked is whether old, a Go line that goes on a call's arguments after
// a closing "}" or ")", hands on values an added line of its file, each,
// sets by name instead, in the function that held old: "name: v" in a
// literal or "x.name = v". The fix
// turned the call's place-held arguments into named fields, and each value
// is what it was (sdlc's fix #855 turned #809's "}, peer != "", func(wt,
// branch string) bool {" into "unattended: peer != """ and "t.occupied =
// func(wt, branch string) bool {"). A value the fix changes still blames.
func unpacked(old string, added []string) bool {
	rest := strings.TrimLeft(old, "})")
	if len(rest) == len(old) || !strings.HasPrefix(rest, ",") {
		return false
	}
	rest = strings.TrimSpace(rest[1:])
	if strings.Count(rest, ")") > strings.Count(rest, "(") {
		rest = strings.TrimSpace(strings.TrimSuffix(rest, ")"))
	}
	vs := items(rest)
	if len(vs) == 0 || !strings.ContainsFunc(rest, unicode.IsLetter) {
		return false
	}
	return !slices.ContainsFunc(vs, func(v string) bool {
		// A value that is not UTF-8 makes no pattern, and is not handed on:
		// the line blames.
		set, err := regexp.Compile(`(?:\b\w+:\s*` + regexp.QuoteMeta(v) + `\s*(?:[,}]|$))|(?:^[\w.]+\s*=\s*` + regexp.QuoteMeta(v) + `$)`)
		return err != nil || !slices.ContainsFunc(added, set.MatchString)
	})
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

// newConst finds the name of a Go const or var a line declares at the
// left margin, m[1], and the string literal it is set to, quotes and
// all, m[2], or "": a number has no quotes to bound a search for it, so a
// number const is never a new case.
var newConst = regexp.MustCompile(`^(?:const|var) ([A-Za-z_]\w*)\b(?:[^=]*= ("(?:[^"\\]|\\.)*")\s*(?://.*)?$)?`)

// goWord finds each Go name or keyword.
var goWord = regexp.MustCompile(`[A-Za-z_]\w*`)

// ifCase finds a Go if line that tests a subject against a case: m[1]
// the whole condition; m[2] the subject, a name, a selector or a call
// with no arguments, as "u.Code" or "r.flag()".
var ifCase = regexp.MustCompile(`^if (([A-Za-z_][\w.]*(?:\(\))?) == .*) \{$`)

// blockEnd is the index of the line that closes the block lines[at] opens:
// the first after it that is "}" at the same indentation, or len(lines).
func blockEnd(lines []string, at int) int {
	indent := lines[at][:len(lines[at])-len(strings.TrimLeft(lines[at], " \t"))]
	for i := at + 1; i < len(lines); i++ {
		if lines[i] == indent+"}" {
			return i
		}
	}
	return len(lines)
}

// renamed is whether a is old with each "\" + e + \"", e + "\"" and "\" + e
// read as one word W of a string literal in old, W the same each time and
// holding a letter.
func renamed(old, a, e string) bool {
	if !strings.Contains(a, e) || strings.Contains(old, e) {
		return false
	}
	q := strings.IndexByte(old, '"')
	for k := q + 1; q >= 0 && k < len(old) && old[k] != '"'; k++ {
		w := old[q+1 : k+1]
		if !strings.ContainsFunc(w, unicode.IsLetter) {
			continue
		}
		r := strings.ReplaceAll(a, `" + `+e+` + "`, w)
		r = strings.ReplaceAll(r, e+` + "`, `"`+w)
		r = strings.ReplaceAll(r, `" + `+e, w+`"`)
		if r == old {
			return true
		}
	}
	return false
}

// newFunc finds the name of a Go function an added line declares, at the
// left margin as "func name(" or inside one as "name := func(": m[1]+m[2].
var newFunc = regexp.MustCompile(`^(?:func (?:\([^)]*\) )?([A-Za-z_]\w*)\(|\s*([A-Za-z_]\w*) := func\()`)

// called finds each name a Go expression calls: m[1] in "name(".
var called = regexp.MustCompile(`\b([A-Za-z_]\w*)\(`)

// reshaped is whether a and old are Go returns of the same values once the
// zeros of each (nil, "", 0, false) are set aside, with one value or more
// left, and of a different count, so a function of another shape: return
// X, nil, nil and return "", X. Two returns of one count with a zero moved,
// return "x", "" and return "", "x", changed the value, and still blame.
func reshaped(old, a string) bool {
	o, ok := strings.CutPrefix(old, "return ")
	n, ok2 := strings.CutPrefix(a, "return ")
	if !ok || !ok2 || o == n {
		return false
	}
	ov, on := values(o)
	nv, nn := values(n)
	return len(ov) > 0 && on != nn && slices.Equal(ov, nv)
}

// zero is whether v is a Go zero value: nil, "", 0 or false.
func zero(v string) bool {
	return slices.Contains([]string{"nil", `""`, "0", "false"}, v)
}

// values is the values a return's list names, split at its top-level
// commas, less each zero, and how many it names in all.
func values(list string) (out []string, all int) {
	for _, v := range items(list) {
		all++
		if !zero(v) {
			out = append(out, v)
		}
	}
	return out, all
}

// carried is whether a, a Go line, is old changed only to carry a new
// value: a return, or an assignment from a function call, whose items a
// keeps in order, with the
// rest of the line the same, gaining only zeros or names (the names the
// fix declares); or a function line that keeps its name and parameters
// and gains results. ":=" may turn to "=", as when the names become a
// function's results, and does so carrying nothing when each name is one
// of results, those the fix added to the function's line. An if's init
// carries as its assignment does when the rest of the if is the same.
func carried(old, a string, names, results map[string]bool) bool {
	if oh, _, or, ok := funcLists(old); ok {
		ah, _, ar, ok := funcLists(a)
		return ok && oh == ah && gains(types(or), types(ar), func(string) bool { return true })
	}
	fresh := func(v string) bool { return zero(v) || names[v] }
	if o, ok := strings.CutPrefix(old, "return "); ok {
		n, ok := strings.CutPrefix(a, "return ")
		return ok && gains(items(o), items(n), fresh)
	}
	if oi, ok := strings.CutPrefix(old, "if "); ok {
		ai, ok := strings.CutPrefix(a, "if ")
		oh, ot, ok1 := strings.Cut(oi, "; ")
		ah, at, ok2 := strings.Cut(ai, "; ")
		// an init's ":=" declares in the if's own scope, so turning it
		// to "=" sets a result it shadowed: it gets no results.
		return ok && ok1 && ok2 && ot == at && carried(oh, ah, names, nil)
	}
	split := func(s string) (lhs, op, rhs string, ok bool) {
		for _, op := range []string{" := ", " = "} {
			if l, r, ok := strings.Cut(s, op); ok {
				return l, op, r, true
			}
		}
		return "", "", "", false
	}
	ol, oop, or, ok := split(old)
	al, aop, ar, ok2 := split(a)
	if ok && ok2 && oop == aop && flagged(items(ol), items(or), items(al), items(ar), names) {
		return true
	}
	if !ok || !ok2 || or != ar || !call(or) {
		return false
	}
	if ol == al && oop == " := " && aop == " = " {
		return !slices.ContainsFunc(items(al), func(v string) bool { return !results[v] })
	}
	return gains(items(ol), items(al), func(v string) bool { return names[v] })
}

// flagged is whether a parallel assignment of the names al the values ar
// keeps each pair of ol and or in order and gains only names (the names the
// fix declares) set to true or a zero: what was set is set the same.
func flagged(ol, or, al, ar []string, names map[string]bool) bool {
	if len(ol) != len(or) || len(al) != len(ar) {
		return false
	}
	zipped := func(l, r []string) []string {
		out := make([]string, len(l))
		for i := range l {
			out[i] = l[i] + "\x00" + r[i]
		}
		return out
	}
	return gains(zipped(ol, or), zipped(al, ar), func(p string) bool {
		n, v, _ := strings.Cut(p, "\x00")
		return names[n] && (v == "true" || zero(v))
	})
}

// appendsTo finds a Go append of one value to a list: m[1] the name set,
// m[2] the list appended to, m[3] the value.
var appendsTo = regexp.MustCompile(`^([A-Za-z_]\w*) = append\(([A-Za-z_]\w*), (.+)\)$`)

// noted is whether a, a Go line, is old with the call that ends it given
// new last items, each of which adds takes, and its format string only
// gaining a verb at its end for each: old's message, whole, with a note
// after it.
func noted(old, a string, adds func(string) bool) bool {
	i := strings.IndexByte(old, '(')
	for i >= 0 && closing(old[i:]) != len(old)-1-i {
		j := strings.IndexByte(old[i+1:], '(')
		if j < 0 {
			return false
		}
		i += j + 1
	}
	if i < 0 || len(a) <= len(old) || a[:i] != old[:i] || closing(a[i:]) != len(a)-1-i {
		return false
	}
	oi, ai := items(old[i+1:len(old)-1]), items(a[i+1:len(a)-1])
	k, was := -1, ""
	for j, v := range oi {
		if len(v) > 1 && v[0] == '"' && v[len(v)-1] == '"' {
			k, was = j, v
			break
		}
	}
	if k < 0 || len(ai) <= len(oi) {
		return false
	}
	lit := ""
	for j, v := range ai {
		switch {
		case j == k:
			lit = v
		case j < len(oi) && v != oi[j]:
			return false
		}
	}
	verbs, ok := strings.CutPrefix(lit, was[:len(was)-1])
	if !ok || !strings.HasSuffix(verbs, `"`) || !formatVerbs.MatchString(strings.TrimSuffix(verbs, `"`)) || strings.Count(verbs, "%") != len(ai)-len(oi) {
		return false
	}
	return !slices.ContainsFunc(ai[len(oi):], func(v string) bool { return !adds(v) })
}

// assigns is whether line, a Go statement, sets name: as one of the names
// before "=" or ":=", for and if inits too, or by "++", "--" or an
// operator's "=".
func assigns(line, name string) bool {
	for _, kw := range []string{"for ", "if ", "} else if "} {
		line = strings.TrimPrefix(line, kw)
	}
	for _, op := range []string{" := ", " = "} {
		if l, _, ok := strings.Cut(line, op); ok && slices.Contains(items(l), name) {
			return true
		}
	}
	rest, ok := strings.CutPrefix(line, name)
	rest = strings.TrimSpace(rest)
	return ok && (rest == "++" || rest == "--" || opAssign.MatchString(rest))
}

// opAssign finds an operator's assignment, as "+= 1" or "<<= n".
var opAssign = regexp.MustCompile(`^(?:[-+*/%|^]|&\^?|<<|>>)= `)

// formatVerbs is one or more Go format verbs, as "%s%v".
var formatVerbs = regexp.MustCompile(`^(?:%[a-z])+$`)

// naming1 finds an assignment of one name: m[1] the name, m[2] what it
// is set to.
var naming1 = regexp.MustCompile(`^([A-Za-z_]\w*) :?= (.+)$`)

// call is whether rhs, a Go right side, is one function call, as
// "workflowRed(gh, wf)": the only one whose count of values a fix can
// change. A type assertion, an index or a receive that gains ", ok",
// even on a call's result as f().(string), changes what the line does.
func call(rhs string) bool {
	m := callee.FindStringIndex(rhs)
	return len(m) == 2 && m[1]-1+closing(rhs[m[1]-1:]) == len(rhs)-1
}

// callee finds a Go call's name and its opening parenthesis.
var callee = regexp.MustCompile(`^[A-Za-z_](?:[\w.]*\w)?\(`)

// gains is whether to keeps from's items in order and adds one or more,
// each of which ok takes.
func gains(from, to []string, ok func(string) bool) bool {
	if len(to) <= len(from) {
		return false
	}
	i := 0
	for _, v := range to {
		switch {
		case i < len(from) && v == from[i]:
			i++
		case !ok(v):
			return false
		}
	}
	return i == len(from)
}

// funcLists is a Go function line split into its head, through its
// parameters' closing parenthesis, its parameters and its results, one
// item each.
func funcLists(line string) (head string, params, results []string, ok bool) {
	rest, ok := strings.CutPrefix(line, "func ")
	if !ok {
		return "", nil, nil, false
	}
	at := len("func ")
	if strings.HasPrefix(rest, "(") { // a method's receiver
		end := closing(rest)
		if end < 0 {
			return "", nil, nil, false
		}
		at += end + 1
	}
	open := strings.IndexByte(line[at:], '(')
	if open < 0 {
		return "", nil, nil, false
	}
	end := closing(line[at+open:])
	if end < 0 {
		return "", nil, nil, false
	}
	params = items(line[at+open+1 : at+open+end])
	at += open + end + 1
	res := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(line[at:]), "{"))
	if r, ok := strings.CutPrefix(res, "("); ok {
		res = strings.TrimSuffix(r, ")")
	}
	return line[:at], params, items(res), true
}

// types is the type of each item of a Go parameter or result list: a
// named list's item is "name type", and a name grouped with the next, as
// running in "running, n int", takes its type.
func types(list []string) []string {
	if !slices.ContainsFunc(list, func(v string) bool { return len(strings.Fields(v)) > 1 }) {
		return list
	}
	out := make([]string, len(list))
	next := ""
	for i, v := range slices.Backward(list) {
		if f := strings.Fields(v); len(f) > 1 {
			next = strings.Join(f[1:], " ")
		}
		out[i] = next
	}
	return out
}

// closing is the index of the parenthesis that closes the one s opens
// with, or -1.
func closing(s string) int {
	depth := 0
	for i, r := range s {
		switch r {
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return -1
}

// declaredNames is each name a Go line declares: before ":=", after var,
// or a function's parameter or named result, grouped ones as "a, b int"
// too.
func declaredNames(line string) []string {
	var out []string
	if m := shortDecl.FindStringSubmatch(line); m != nil {
		out = append(out, items(m[1])...)
	}
	if m := varDecl.FindStringSubmatch(line); m != nil {
		out = append(out, m[1])
	}
	if _, params, results, ok := funcLists(line); ok {
		for _, list := range [][]string{params, results} {
			// a list is named when any of its items holds a name and a type
			if slices.ContainsFunc(list, func(v string) bool { return len(strings.Fields(v)) > 1 }) {
				for _, v := range list {
					out = append(out, strings.Fields(v)[0])
				}
			}
		}
	}
	return out
}

// shortDecl finds the names before a Go ":=": m[1], as "job, run".
var shortDecl = regexp.MustCompile(`((?:[A-Za-z_]\w*\s*,\s*)*[A-Za-z_]\w*)\s*:=`)

// varDecl finds the name a Go var declares: m[1].
var varDecl = regexp.MustCompile(`^\s*var ([A-Za-z_]\w*)\b`)

// items is a list split at its top-level commas, each item trimmed; an
// empty list has none.
func items(list string) []string {
	var out []string
	add := func(v string) {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	depth, quote, escaped, from := 0, rune(0), false, 0
	for i, r := range list {
		switch {
		case escaped:
			escaped = false
		case quote != 0 && quote != '`' && r == '\\':
			escaped = true
		case quote != 0:
			if r == quote {
				quote = 0
			}
		case r == '"' || r == '`' || r == '\'':
			quote = r
		case strings.ContainsRune("([{", r):
			depth++
		case strings.ContainsRune(")]}", r):
			depth--
		case r == ',' && depth == 0:
			add(list[from:i])
			from = i + 1
		}
	}
	add(list[from:])
	return out
}

// makeTarget finds the name a Makefile line declares as a target: "name:" at
// the line's start, not ":=", m[1] the name.
var makeTarget = regexp.MustCompile(`^([A-Za-z0-9_.-]+):([^=]|$)`)

// makefile is whether path is a Makefile or a make include (.mk).
func makefile(path string) bool {
	return filepath.Base(path) == "Makefile" || filepath.Ext(path) == ".mk"
}

// declares finds the name an added line declares as a struct field or a
// var does: "name type", m[1] the name.
var declares = regexp.MustCompile(`^([A-Za-z_]\w*)\s+[*\[\]A-Za-z_]`)

// appended finds the first item text inserted after a list's last one
// names: ", name" or ", name: value", m[1] the name.
var appended = regexp.MustCompile(`^,\s*([A-Za-z_]\w*)\b`)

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
