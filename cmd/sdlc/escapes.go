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
// The blame follows a line of 20 letters or more that a split moved to
// another file back to the PR that wrote it; a shorter one blames the
// split. A PR with no such commit is skipped.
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
	for path, hunks := range changed(diff, unextended(diff, src)) {
		args := []string{"blame", "--line-porcelain", "-w", "-C20"}
		for _, h := range hunks {
			args = append(args, "-L", fmt.Sprintf("%d,%d", h.start, h.start+h.n-1))
		}
		blame, err := command(ctx, "git", append(args, hash+"^", "--", path)...)
		if err != nil {
			return nil, err
		}
		for _, l := range blameLines(blame) {
			if span, ok := spans[path][l.final]; ok {
				if l, err = past(ctx, hash, path, l, span); err != nil {
					return nil, err
				}
			}
			out[path] = append(out[path], l)
		}
	}
	return out, nil
}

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
// Go line an added line keeps whole, or with defer in front, inside a
// function the fix adds (lifted): the fix moved it there, and it does what
// it did (sdlc's fix #801 moved #793's three bd dolt pull lines into
// doltPull). Each added line excuses one old line, and a line with no
// letter, as a lone "}", none. A line moved within its function, as a
// reorder does, still blames. So too a Go line the added lines of one hunk,
// read as one line, keep whole but for "|| x" inserted, where x calls a
// function the fix adds (widened): the old condition holds where it did,
// and the new case exists only because the fix added it (sdlc's fix #817
// added "|| ... listed(old, a)" to the return #816 wrote). A condition
// widened with no new function, as a missed case is, still blames. So too
// a Go line the fix changes into one new line only to carry a new value
// (carried): a return, or an assignment from a call, that keeps its items in order and
// gains only zeros or names the fix declares, or a function line that
// keeps its name and parameters and gains results. The old line does what
// it did; the new value exists only because the fix added it (sdlc's fix
// #834 carried a running run's ID through the lines #617 wrote). A return
// that gains a name the fix does not declare still blames.
func unextended(diff string, src func(path string) string) func(path, line string, at int) bool {
	added := map[string][]string{}
	declared := map[string]bool{}
	targets, rewritten := map[string]bool{}, map[string]bool{}
	lifted := map[string]map[string]int{} // by file, the lines added inside a function the fix adds, and how many of each
	inFunc, last := false, diffLine{}
	prevHunk := -1
	runs := map[string][][]string{} // by Go file, each hunk's added lines, trimmed
	funcs := map[string]bool{}      // the functions the fix adds
	type decl struct {
		path, name string
		at         int // its line in the fixed file, or the one a deleted line came before
		added      bool
	}
	var decls []decl // each name a changed Go line declares
	for d := range diffLines(diff) {
		// A function the fix adds is a run of added lines, from one that
		// opens "func " to the "}" that closes it at the left margin.
		if d.sign != '+' || last.sign != '+' || d.hunk != last.hunk {
			inFunc = false
		}
		last = d
		switch {
		case d.sign == '+' && strings.HasPrefix(d.text, "func "):
			inFunc = true
		case d.sign == '+' && d.text == "}":
			inFunc = false
		case d.sign == '+' && inFunc && strings.ContainsFunc(d.text, unicode.IsLetter):
			if lifted[d.oldPath] == nil {
				lifted[d.oldPath] = map[string]int{}
			}
			lifted[d.oldPath][strings.TrimSpace(d.text)]++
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
	// widened is whether a keeps old whole but for "|| x" inserted, where
	// x calls a function the fix adds.
	widened := func(old, a string) bool {
		if a == "" || a[0] != old[0] {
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
		if p+q != len(old) || len(a) <= len(old) {
			return false
		}
		x, ok := strings.CutPrefix(strings.TrimSpace(a[p:len(a)-q]), "||")
		return ok && slices.ContainsFunc(called.FindAllStringSubmatch(x, -1), func(m []string) bool { return funcs[m[1]] })
	}
	// moved is whether old, a Go line of path, is one a line in a new
	// function keeps, whole or behind defer, and spends that line so it
	// excuses no other. A defer the fix drops still blames.
	moved := func(path, old string) bool {
		if filepath.Ext(path) != ".go" {
			return false
		}
		for _, a := range []string{old, "defer " + old} {
			if lifted[path][a] > 0 {
				lifted[path][a]--
				return true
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
	for _, p := range pairs(diff) {
		if filepath.Ext(p.path) == ".go" && carried(strings.TrimSpace(p.from), strings.TrimSpace(p.to), fixNames(p.path, p.new)) {
			if carries[p.path] == nil {
				carries[p.path] = map[int]bool{}
			}
			carries[p.path][p.old] = true
		}
	}
	return func(path, line string, at int) bool {
		if !blamable(path, line) || carries[path][at] {
			return false
		}
		old := strings.TrimSpace(line[1:])
		return !slices.ContainsFunc(added[path], func(a string) bool {
			return extends(old, a) || makefile(path) && strings.HasPrefix(old, ".PHONY:") && listed(old, a) ||
				filepath.Ext(path) == ".go" && reshaped(old, a)
		}) && !split(runs[path], old, widened) && !moved(path, old)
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
// function's results.
func carried(old, a string, names map[string]bool) bool {
	if oh, _, or, ok := funcLists(old); ok {
		ah, _, ar, ok := funcLists(a)
		return ok && oh == ah && gains(types(or), types(ar), func(string) bool { return true })
	}
	fresh := func(v string) bool { return zero(v) || names[v] }
	if o, ok := strings.CutPrefix(old, "return "); ok {
		n, ok := strings.CutPrefix(a, "return ")
		return ok && gains(items(o), items(n), fresh)
	}
	split := func(s string) (lhs, rhs string, ok bool) {
		for _, op := range []string{" := ", " = "} {
			if l, r, ok := strings.Cut(s, op); ok {
				return l, r, true
			}
		}
		return "", "", false
	}
	ol, or, ok := split(old)
	al, ar, ok2 := split(a)
	return ok && ok2 && or == ar && call(or) && gains(items(ol), items(al), func(v string) bool { return names[v] })
}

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

// past is who wrote the part of l, a line of path at fix^, that the fix
// changed (fixed): l's commit when it wrote any of that part, as SZZ
// blames; else, when it changed only another part of the line, the
// commit blame finds past it, and so on back. sdlc's fix #805 changed
// s.Minutes < s.full in a line #514 had only extended with + seen, and
// #442 before it with why == atLimit &&; #805 blames neither.
func past(ctx context.Context, fix, path string, l blameLine, fixed span) (blameLine, error) {
	text, ignored := l.text, []string{}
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
		text, ignored = from, append(ignored, "--ignore-rev", l.sha)
		args := append([]string{"blame", "--line-porcelain", "-w", "-C20"}, ignored...)
		blame, err := command(ctx, "git", append(args, "-L", fmt.Sprintf("%d,%d", l.final, l.final), fix+"^", "--", path)...)
		if err != nil {
			return l, err
		}
		ls := blameLines(blame)
		if len(ls) != 1 || slices.Contains(ignored, ls[0].sha) {
			return l, nil
		}
		ls[0].final = l.final
		l = ls[0]
	}
	return l, nil
}
