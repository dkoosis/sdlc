package main

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// escapeWindow is how long before a bug fix a PR that wrote its lines
// merged, for the fix to count as a bug that escaped the PR's review
// (R30's 30 days).
const escapeWindow = 30 * 24 * time.Hour

// escape is a bug fix and a PR it blames, by number.
type escape struct{ fix, pr int }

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

// escaped is each blamed pair, as "fix #n blames #m", so dk can check one
// by hand; then each reviewer's escape ratio, Capers Jones's defect removal
// efficiency: its addressed findings (done) over those plus the escapes
// blamed on PRs it reviewed, with how many PRs it reviewed; last, the
// escapes on PRs no one reviewed. An escape counts against every reviewer
// of its PR.
func escaped(prs []pr, remarks map[int][]remark, done map[string]int, es []escape) string {
	var b strings.Builder
	for _, e := range es {
		fmt.Fprintf(&b, "fix #%d blames #%d\n", e.fix, e.pr)
	}
	reviewed, missed := map[string]int{}, map[string]int{}
	for ip := range prs {
		p := &prs[ip]
		names := reviewers(*p, remarks[p.Number])
		if len(names) == 0 {
			names = []string{""}
		}
		n := 0
		for _, e := range es {
			if e.pr == p.Number {
				n++
			}
		}
		for _, name := range names {
			reviewed[name]++
			missed[name] += n
		}
	}
	for _, name := range slices.Sorted(maps.Keys(reviewed)) {
		if name != "" {
			fmt.Fprintf(&b, "%s escape ratio: %d addressed of %d, %d escaped, on %d reviewed PRs\n", name, done[name], done[name]+missed[name], missed[name], reviewed[name])
		}
	}
	fmt.Fprintf(&b, "no reviewer: %d escaped, on %d PRs\n", missed[""], reviewed[""])
	return b.String()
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
// changed or removed (blamable), by blame at its parent, SZZ style. Both
// the diff and the blame ignore whitespace, so a reindent blames no one.
// The blame follows a line of 20 letters or more that a split moved to
// another file back to the PR that wrote it; a shorter one blames the
// split. A PR with no such commit is skipped.
func readFixes(ctx context.Context, prs []pr) ([]fix, error) {
	if len(prs) == 0 {
		return nil, nil
	}
	log, err := command(ctx, "git", "log", branchMain, "--first-parent", "--format=%h %s")
	if err != nil {
		return nil, err
	}
	merges := map[string]string{} // "(#N)" to the commit hash
	for line := range strings.Lines(log) {
		hash, subject, _ := strings.Cut(strings.TrimSpace(line), " ")
		if m := mergedAs.FindStringSubmatch(subject); m != nil {
			merges[m[1]] = hash
		}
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
		for path, hunks := range changed(diff, blamable) {
			args := []string{"blame", "--porcelain", "-w", "-C20"}
			for _, h := range hunks {
				args = append(args, "-L", fmt.Sprintf("%d,%d", h.start, h.start+h.n-1))
			}
			blame, err := command(ctx, "git", append(args, hash+"^", "--", path)...)
			if err != nil {
				return nil, err
			}
			for _, m := range wroteBy.FindAllStringSubmatch(blame, -1) {
				f.wrote = append(f.wrote, m[1])
			}
		}
		fixes = append(fixes, f)
	}
	return fixes, nil
}

// mergedAs finds the "(#N)" that ends a squash-merge commit's subject.
var mergedAs = regexp.MustCompile(`(\(#\d+\))$`)

// hunk is a run of old lines a diff changed or removed: the first and how
// many; a run of added lines is 0 lines after the one it follows.
type hunk struct{ start, n int }

// changed is, for each file a unified diff changes, its hunks of the
// changed lines keep takes ("-" or "+" in front), or of every changed line
// when keep is nil, read from the lines inside each "@@" rather than its
// header, so git's -U0 and GitHub's diffs, with 3 lines of context, read
// the same. A new file changes no old line.
func changed(diff string, keep func(path, line string) bool) map[string][]hunk {
	out, path, old := map[string][]hunk{}, "", 0
	for line := range strings.Lines(diff) {
		hs := out[path]
		last := hunk{}
		if len(hs) > 0 {
			last = hs[len(hs)-1]
		}
		kept := path != "" && (keep == nil || keep(path, line))
		switch {
		case strings.HasPrefix(line, "--- a/"):
			path = strings.TrimSpace(strings.TrimPrefix(line, "--- a/"))
		case strings.HasPrefix(line, "--- /dev/null"):
			path = ""
		case strings.HasPrefix(line, "+++ "):
		case strings.HasPrefix(line, "@@ -"):
			start, n := 0, 1 // "@@ -14 +14 @@" is one line
			_, _ = fmt.Sscanf(line, "@@ -%d,%d", &start, &n)
			old = start
			if n == 0 {
				old++ // a hunk that only adds names the line before it
			}
		case strings.HasPrefix(line, "-"):
			switch {
			case !kept:
			case len(hs) > 0 && last.n > 0 && last.start+last.n == old:
				hs[len(hs)-1].n++
			default:
				out[path] = append(hs, hunk{old, 1})
			}
			old++
		case strings.HasPrefix(line, "+"):
			if kept && (len(hs) == 0 || last.start+max(last.n, 1) != old) {
				out[path] = append(hs, hunk{old - 1, 0})
			}
		default:
			old++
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

// code is whether path holds code, not a test or a doc: a fix's change to
// a test or a doc blames no one, and their lines buy no reviewer. A test is
// Go's _test.go, TypeScript's .test.ts or under testdata/. A doc is a file
// under docs/ or any markdown, a skill's SKILL.md and its references too
// (dk, 2026-10-27).
func code(path string) bool {
	return !strings.HasPrefix(path, "docs/") && filepath.Ext(path) != ".md" && !test(path)
}

// test is whether path is a test: Go's _test.go, TypeScript's .test.ts or
// under testdata/.
func test(path string) bool {
	return strings.HasSuffix(path, "_test.go") || strings.HasSuffix(path, ".test.ts") || strings.Contains("/"+path, "/testdata/")
}

// commented is whether text, a line of path, is a comment: "//" or "/*" in Go
// and TypeScript, "#" in shell, YAML and the Makefile; markdown has none,
// as its "#" is a heading.
func commented(path, text string) bool {
	switch filepath.Ext(path) {
	case ".md":
		return false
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

// wroteBy finds, in git blame --porcelain, the "(#N)" that ends the summary
// of each merge commit that wrote a line.
var wroteBy = regexp.MustCompile(`(?m)^summary .*(\(#\d+\))$`)
