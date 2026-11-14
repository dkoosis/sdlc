package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// rules is the rules the diff of head against base changes, which the
// rating's reason names: "R9 and R11 in SPEC.md", "a rule in AGENTS.md",
// or "" when it changes none or the branch is not fetched. They rate
// nothing (rate): dk reads them after the merge, in his review queue
// (fileRules). leaf is whether its edit to the module map only adds leaf
// entries (leavesOnly).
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

// ruleCommit is a commit on main that changes a rule line (ruleEdits): its
// sha, its subject, the number of the PR it merged, and whether it adds
// rule lines and removes them.
type ruleCommit struct {
	sha, subject, pr string
	adds, removes    bool
}

// rulesSince is each commit on main since the commit seen that changes a
// rule line in SPEC.md or AGENTS.md, oldest first. Main takes only squash
// merges, each subject ending in its PR's "(#n)": a commit pushed straight
// to main has no PR to link, and is left out. A seen commit the repo lacks
// lists none; any other failed read is an error, so the caller keeps seen
// and the rules are filed next time.
func rulesSince(ctx context.Context, seen, main string) ([]ruleCommit, error) {
	ctx, cancel := context.WithTimeout(ctx, sourceWait)
	defer cancel()
	out, err := command(ctx, "git", "log", "--reverse", "--no-merges", "-p", "-U0", "--no-renames", "--format=%x00%H%x09%s", seen+".."+main, "--", ":/SPEC.md", ":/AGENTS.md") // from the root, wherever the session is
	if err != nil {
		if _, known := command(ctx, "git", "cat-file", "-e", seen+"^{commit}"); known != nil && ctx.Err() == nil {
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
			c.adds = c.adds || e.line[0] == '+'
			c.removes = c.removes || e.line[0] == '-'
		}
		if c.adds || c.removes {
			changes = append(changes, c)
		}
	}
	return changes, nil
}

// fileRules files each rule changed on main since dk's last session start
// in his review queue, in vault, one item a PR, and marks main seen up to
// the last one filed, so each change is filed once. It stops at the first
// it cannot file and returns a line naming that PR for the session's
// context; the next session start files it and those after it. With no
// seen commit yet, it files none and records main. It takes at most
// fileWait, so the banner is not held up by GitHub or mnemd.
func fileRules(ctx context.Context, vault string) string {
	ctx, cancel := context.WithTimeout(ctx, fileWait)
	defer cancel()
	repo, _ := commonDir(ctx)
	tip, err := command(ctx, "git", "rev-parse", "origin/main")
	if err != nil || tip == "" {
		return ""
	}
	seen := rulesSeen(repo)
	if seen == "" {
		_ = markRulesSeen(repo, tip)
		return ""
	}
	if seen == tip {
		return ""
	}
	changes, err := rulesSince(ctx, seen, tip)
	if err != nil {
		return "" // a failed read keeps seen: the next session start files them
	}
	for i, c := range changes {
		if err := fileRule(ctx, vault, c); err != nil {
			if i > 0 {
				_ = markRulesSeen(repo, changes[i-1].sha)
			}
			return fmt.Sprintf("PR #%s changed a rule, and is not yet in dk's review queue (%v); the next session start files it", c.pr, err)
		}
	}
	_ = markRulesSeen(repo, tip)
	return ""
}

// fileWait is how long a session start spends filing rule changes.
var fileWait = 2 * sourceWait

// reviewQuestion is an item in dk's review queue, as mnemd-refine ask
// takes it: mnemd writes it under the headings What changes, Why, If you
// say no and Your answer, which holds its Accept box and reason.
type reviewQuestion struct {
	Filer string `json:"filer"`
	Title string `json:"title"`
	What  string `json:"what"`
	Why   string `json:"why"`
	IfNo  string `json:"if_no"`
}

// fileRule files c in dk's review queue in vault, its words read from its
// PR on GitHub. mnemd files a refused item not at all; one already in the
// queue, filed by a run that stopped before it marked it seen, is filed.
func fileRule(ctx context.Context, vault string, c ruleCommit) error {
	var p pr
	if err := ghJSON(ctx, &p, "pr", "view", c.pr, "--json", "url,body"); err != nil {
		return err
	}
	in, err := json.Marshal(reviewItem(c, p.URL, p.Body))
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "mnemd-refine", "ask", "--nugbase", vault)
	cmd.Stdin, cmd.WaitDelay = bytes.NewReader(in), time.Second
	if out, err := cmd.CombinedOutput(); err != nil && !strings.Contains(string(out), "already in the queue") {
		return fmt.Errorf("mnemd-refine ask: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// ruleNumber is a rule's or question's number, which dk does not read.
var ruleNumber = regexp.MustCompile(`\b[RQ]\d+\b`)

// reviewItem is the review item for c, its PR at url with body: what
// changes is the PR's subject without its type and number, the rule
// numbers in it said as "a rule"; why is the body's first paragraph,
// written for dk (sdlc ship); if you say no names what an agent undoes.
// What and why link to the PR.
func reviewItem(c ruleCommit, url, body string) reviewQuestion {
	what := strings.TrimSpace(mergedAs.ReplaceAllString(c.subject, ""))
	if kind, rest, ok := strings.Cut(what, ": "); ok && !strings.Contains(kind, " ") {
		what = rest // the Conventional Commits type
	}
	what = ruleNumber.ReplaceAllString(what, "a rule")
	if r, n := utf8.DecodeRuneInString(what); n > 0 {
		what = string(unicode.ToUpper(r)) + what[n:]
	}
	why, _, _ := strings.Cut(strings.TrimSpace(strings.ReplaceAll(body, "\r\n", "\n")), "\n\n")
	if why = oneLine(why); why == "" {
		why = "The PR gives no reason."
	}
	undo := "puts the rules back as they were before PR " + c.pr
	switch {
	case !c.removes:
		undo = "takes out what PR " + c.pr + " added to the rules"
	case !c.adds:
		undo = "puts back what PR " + c.pr + " removed from the rules"
	}
	// the PR number comes first, as mnemd cuts a long title
	repo := strings.TrimSuffix(url, "/pull/"+c.pr)
	return reviewQuestion{
		Filer: "sdlc",
		Title: "Rule change in PR " + c.pr + " of " + path.Base(repo) + " (" + path.Base(path.Dir(repo)) + ")",
		What:  "[" + strings.TrimRight(what, ".") + "](" + url + ").",
		Why:   why + " ([PR " + c.pr + "](" + url + "))",
		IfNo:  "An agent opens a PR that " + undo + ".",
	}
}

// rulesSeen is the main commit up to which repo's rule changes are filed
// in dk's review queue (fileRules), or "".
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
