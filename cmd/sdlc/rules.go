package main

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// rules is the rules the diff of head against base changes, which the
// rating's reason names: "R9 and R11 in SPEC.md", "a rule in AGENTS.md",
// or "" when it changes none or the branch is not fetched. They rate
// nothing (rate): dk reads them after the merge, in the banner. leaf is whether its edit to the
// module map only adds leaf entries (leavesOnly).
func rules(ctx context.Context, base, head string) (what string, leaf bool) {
	ctx, cancel := context.WithTimeout(ctx, sourceWait)
	defer cancel()
	base, err := command(ctx, "git", "merge-base", base, head)
	if err != nil {
		return "", false
	}
	diff, _ := command(ctx, "git", "diff", "-U0", "--no-renames", base, head, "--", ":/SPEC.md", ":/AGENTS.md", ":/"+moduleMap)
	return rulesIn(diff), leavesOnly(diff)
}

// moduleMap is the file that holds a repo's walls (dkReviews, pr.go).
const moduleMap = "docs/module-map.yaml"

// repoDKReviews is the paths the module map at ref lists under its top-level
// dkReviews key, a block list or a flow list; a name ending in "/" is a
// directory. It reads the map on the base, so a PR cannot drop its own
// path. It is nil when the repo has no map or the key.
func repoDKReviews(ctx context.Context, ref string) []string {
	ctx, cancel := context.WithTimeout(ctx, sourceWait)
	defer cancel()
	out, err := command(ctx, "git", "show", ref+":"+moduleMap)
	if err != nil {
		return nil
	}
	return dkReviewsIn(out)
}

// dkReviewsIn is the dkReviews list in the text of a module map.
func dkReviewsIn(text string) []string {
	var paths []string
	in := false
	for line := range strings.Lines(text) {
		line = strings.TrimRight(line, " \t\r\n")
		trim := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "dkReviews:"):
			rest := strings.TrimSpace(strings.TrimPrefix(line, "dkReviews:"))
			rest, _, _ = strings.Cut(rest, " #")
			in = rest == ""
			if list, ok := strings.CutPrefix(strings.TrimSpace(rest), "["); ok {
				for n := range strings.SplitSeq(strings.TrimSuffix(list, "]"), ",") {
					paths = append(paths, unquote(n))
				}
			}
		case !in, trim == "", strings.HasPrefix(trim, "#"):
		case strings.HasPrefix(trim, "- "):
			n, _, _ := strings.Cut(strings.TrimPrefix(trim, "- "), " #")
			paths = append(paths, unquote(n))
		default:
			in = false
		}
	}
	return slices.DeleteFunc(paths, func(n string) bool { return n == "" })
}

// unquote is a list entry without its spaces and quotes.
func unquote(n string) string { return strings.Trim(strings.TrimSpace(n), `"'`) }

// leavesOnly is whether a -U0 diff changes the module map only by adding
// entries that may import none of the repo's packages: it removes no line,
// and each added entry says "mayImport: []". A new leaf moves no wall, so
// it is rated like the code beside it (mn-eo54.7).
func leavesOnly(diff string) bool {
	var file string
	entries, leaves := 0, 0
	for line := range strings.Lines(diff) {
		switch {
		case strings.HasPrefix(line, "--- a/"), strings.HasPrefix(line, "+++ b/"):
			file = strings.TrimSpace(line[len("--- a/"):])
		case strings.HasPrefix(line, "---"), strings.HasPrefix(line, "+++"), strings.HasPrefix(line, "@@"), file != moduleMap:
		case !strings.HasPrefix(line, "+"):
			return false
		default:
			field := strings.TrimSpace(line[1:])
			switch {
			case field == "":
			case strings.HasPrefix(line, "+  - path:"):
				entries++
			case field == "mayImport: []":
				leaves++
			case !strings.HasPrefix(line, "+    ") || strings.HasPrefix(field, "mayImport:"):
				return false
			}
		}
	}
	return entries > 0 && entries == leaves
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

// ruleEdits is each rule line a -U0 diff of SPEC.md and AGENTS.md adds or
// removes, in order: SPEC.md's numbered rules and questions and its bullets,
// and AGENTS.md's bullets. A deleted file's lines count under its old path:
// "+++ /dev/null" names none.
func ruleEdits(diff string) []ruleEdit {
	var file string
	var edits []ruleEdit
	old, at := 0, 0
	for line := range strings.Lines(diff) {
		switch {
		case strings.HasPrefix(line, "--- a/"), strings.HasPrefix(line, "+++ b/"):
			file = strings.TrimSpace(line[len("--- a/"):])
		case strings.HasPrefix(line, "@@"):
			// "@@ -a,b +c,d @@": the hunk's removed lines start at a, its added at c
			var minus, plus string
			_, _ = fmt.Sscanf(line, "@@ -%s +%s", &minus, &plus)
			minus, _, _ = strings.Cut(minus, ",")
			plus, _, _ = strings.Cut(plus, ",")
			old, _ = strconv.Atoi(minus)
			at, _ = strconv.Atoi(plus)
		case strings.HasPrefix(line, "---"), strings.HasPrefix(line, "+++"):
		default:
			n := at
			if line[0] == '-' {
				n = old
			}
			if file == "SPEC.md" && ruleLine.MatchString(line) ||
				(file == "SPEC.md" || file == "AGENTS.md") && (strings.HasPrefix(line, "+- ") || strings.HasPrefix(line, "-- ")) {
				edits = append(edits, ruleEdit{file, strings.TrimRight(line, "\n"), n})
			}
			if line[0] == '+' {
				at++
			}
			if line[0] == '-' {
				old++
			}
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

// ruleChange is a rule changed on main, as the banner lists it: what it
// is ("R16 in SPEC.md", or the file of a bullet no rule holds), the PRs
// that changed it, and its first line now, or "removed".
type ruleChange struct {
	what string
	prs  []string
	text string
}

// rulesSince is each rule changed on main since the commit seen, read
// from main's commits to SPEC.md and AGENTS.md, oldest first, so a rule's
// line is its latest and each PR that changed it is named. A SPEC.md
// bullet is tied to the rule above it in the file as that commit left it.
// A seen commit the repo lacks lists none; any other failed read is an
// error, so the caller keeps seen and the rules are shown next time.
func rulesSince(ctx context.Context, seen, main string) ([]ruleChange, error) {
	ctx, cancel := context.WithTimeout(ctx, sourceWait)
	defer cancel()
	out, err := command(ctx, "git", "log", "--reverse", "--no-merges", "-p", "-U0", "--no-renames", "--format=%x00%H%x09%s", seen+".."+main, "--", ":/SPEC.md", ":/AGENTS.md") // from the root, wherever the session is
	if err != nil {
		if _, known := command(ctx, "git", "cat-file", "-e", seen+"^{commit}"); known != nil && ctx.Err() == nil {
			return nil, nil // a seen commit this repo lacks: start again from main
		}
		return nil, err
	}
	var changes []ruleChange
	index := map[string]int{} // a change's key to its place in changes
	note := func(key, what, pr, text string) {
		i, ok := index[key]
		if !ok {
			i = len(changes)
			index[key] = i
			changes = append(changes, ruleChange{what: what})
		}
		c := &changes[i]
		if pr != "" && !slices.Contains(c.prs, pr) {
			c.prs = append(c.prs, pr)
		}
		c.text = text
	}
	for commit := range strings.SplitSeq(out, "\x00") {
		head, diff, _ := strings.Cut(commit, "\n")
		sha, subject, _ := strings.Cut(head, "\t")
		if sha == "" {
			continue
		}
		pr := ""
		if m := mergedAs.FindStringSubmatch(subject); m != nil {
			pr = "#" + m[1]
		}
		// SPEC.md as this commit left it, and before it, read once a bullet
		// needs them; a file the commit added or deleted reads as empty
		var before, after []string
		read := func(rev string) ([]string, error) {
			file, err := command(ctx, "git", "show", rev+":SPEC.md")
			if ctx.Err() != nil {
				return nil, err
			}
			return strings.Split(file, "\n"), nil
		}
		edits := ruleEdits(diff)
		// removals first, so a rule rewritten in place ends with its new line
		slices.SortStableFunc(edits, func(a, b ruleEdit) int { return cmp.Compare(b.line[0], a.line[0]) })
		for _, e := range edits {
			gone, body := e.line[0] == '-', strings.TrimSpace(e.line[1:])
			if m := ruleLine.FindStringSubmatch(e.line); m != nil {
				text := strings.TrimSpace(strings.TrimPrefix(body, "**"+m[1]+".**"))
				if gone {
					text = "removed"
				}
				note(m[1], m[1]+" in SPEC.md", pr, text)
				continue
			}
			if e.file == "SPEC.md" {
				var err error
				if after == nil {
					after, err = read(sha)
				}
				if before == nil && err == nil {
					before, err = read(sha + "^")
				}
				if err != nil {
					return nil, err
				}
				// a removed bullet's rule is the one above it before; its
				// line is the rule's now, or "removed"
				in := after
				if gone {
					in = before
				}
				if name := ruleAbove(in, e.at); name != "" {
					note(name, name+" in SPEC.md", pr, ruleFirst(after, name))
					continue
				}
			}
			text := strings.TrimPrefix(body, "- ")
			if gone {
				text = "removed: " + text // a rewrite shows as its old line removed and its new one
			}
			note(e.file+":"+text, e.file, pr, text)
		}
	}
	return changes, nil
}

// ruleFirst is the first line of SPEC.md's rule name, without its number,
// or "removed" when spec has none.
func ruleFirst(spec []string, name string) string {
	for _, line := range spec {
		if first, ok := strings.CutPrefix(line, "**"+name+".**"); ok {
			return strings.TrimSpace(first)
		}
	}
	return "removed"
}

// ruleAbove is the numbered rule a SPEC.md line at (1-based) sits under;
// "" when a heading comes first.
func ruleAbove(spec []string, at int) string {
	for _, line := range slices.Backward(spec[:min(at, len(spec))]) {
		if strings.HasPrefix(line, "#") {
			return ""
		}
		if m := ruleLine.FindStringSubmatch("+" + line); m != nil {
			return m[1]
		}
	}
	return ""
}

// rulesSeen is the main commit dk last saw in repo's banner, or "".
func rulesSeen(repo string) string {
	for _, f := range readLines(rulesSeenFile()) {
		if len(f) == 2 && f[0] == repo {
			return f[1]
		}
	}
	return ""
}

// markRulesSeen records sha as the main commit dk last saw in repo's banner.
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
