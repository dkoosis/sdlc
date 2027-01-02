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

// The checks that need no session run each night, as the nightly checks,
// in each repo --tournaments names (sdlc-tj6p): review escapes since the last
// night, bd lint on the open epics' beads, the epic check and the open GitHub
// issues no bead links, then mnemd lint on the vault. Each says one health line, and what it finds lands as a bead
// under the repo's health epic, as the weekly reviews' findings do.

// nightFinding is one thing a nightly check found, filed as a bead titled
// title unless an open bead already has that title.
type nightFinding struct {
	title, body string
	ref         string // the bead's external ref, when it answers something kept elsewhere
	acceptance  string // when it is not that the title is no longer true
	needsDK     bool   // dk rules before the sweep may build it
}

// nightCheck is what one nightly check said and found, and how it records
// that it read the repo: only once each finding is filed, so a finding whose
// bead failed is found again the next night.
type nightCheck struct {
	said   string
	found  []nightFinding
	record func()
}

// escapeStep is what to do about each review escape (R33).
// It names R33's rework gate by the line sdlc --outcomes prints (prLines),
// so two builders do not read it from different counts.
const escapeStep = "For each bug, give the answer that R33 in sdlc's spec/alignment.md names for a review escape. R33's rework gate reads the line 'reworked within 30 days: N of the last 50' that sdlc --outcomes prints, not the North Star's DORA rework count, which reads the PRs merged in the last 30 days. Make the change in a new worktree of sdlc off origin/main, not sdlc's own checkout, and open the PR with sdlc ship --closes <this bead>, which its merge closes in this repo."

// nightly runs the nightly checks in each repo h.Tournaments names. mergedEscapes
// reads the repo it runs in, so it moves into each and back.
func (h Health) nightly(ctx context.Context, out io.Writer, start time.Time) {
	home, err := os.Getwd()
	if err != nil {
		return
	}
	defer func() { _ = os.Chdir(home) }()
	for i, dir := range h.Tournaments { // absolute, so a relative path still names it once the run moves
		if abs, err := filepath.Abs(dir); err == nil {
			h.Tournaments[i] = abs
		}
	}
	if abs, err := filepath.Abs(h.vault); err == nil && h.vault != "" {
		h.vault = abs
	}
	for _, dir := range h.Tournaments {
		if err := os.Chdir(dir); err != nil {
			h.say(out, start, dir, "nightly checks not run: "+err.Error())
			continue
		}
		all, err := repoBeads(ctx, dir, true)
		if err != nil {
			h.say(out, start, dir, "nightly checks not run: "+oneLine(err.Error()))
			continue
		}
		for _, check := range []func() nightCheck{
			func() nightCheck { return h.escapes(ctx, dir, start) },
			func() nightCheck { said, found := h.lintEpics(ctx, dir, all); return nightCheck{said, found, nil} },
			func() nightCheck { return h.epicCheck(ctx, dir, all, start) },
			func() nightCheck { return issueCheck(ctx, all) },
		} {
			c := check()
			filed, ok := h.fileNight(ctx, dir, c.found)
			if ok && c.record != nil && !h.DryRun {
				c.record()
			}
			h.say(out, start, dir, c.said+filed)
		}
	}
	if len(h.Tournaments) > 0 {
		if said, found := vaultLint(ctx, h.vault); said != "" {
			filed, _ := h.fileNight(ctx, h.Tournaments[0], found)
			h.say(out, start, h.Tournaments[0], said+filed)
		}
	}
}

// fileNight files each finding as a bead under dir's health epic, but one an
// open bead of the repo has the title of; a fault that still stands once its
// bead closed is filed again. It says what it filed, and whether each is.
func (h Health) fileNight(ctx context.Context, dir string, found []nightFinding) (string, bool) {
	if len(found) == 0 {
		return "", true
	}
	if h.DryRun {
		return "; would file " + plural(len(found), "bead"), true
	}
	epic, open, _, err := healthEpicIn(ctx, dir)
	if err != nil {
		return "; not filed: " + oneLine(err.Error()), false
	}
	ok := true
	var made []string
	for _, f := range found {
		title := clip(f.title, 80)
		if open[sameTitle(title)] {
			continue
		}
		open[sameTitle(title)] = true
		args := []string{"create", title, "--parent", epic, "-t", "task", "-p", "2", "--silent",
			"--description", "## Goal\n\n" + f.body + "\n\nFound by: sdlc health, nightly, " + time.Now().Format(time.DateOnly),
			"--acceptance", cmp.Or(f.acceptance, "What this bead's title names is no longer true.")}
		if f.ref != "" {
			args = append(args, "--external-ref", f.ref)
		}
		if f.needsDK {
			args = append(args, "--labels", "needs-dk")
		}
		id, err := commandIn(ctx, dir, "bd", args...)
		if err != nil {
			made, ok = append(made, "not filed ("+oneLine(err.Error())+")"), false
			continue
		}
		made = append(made, id)
	}
	if len(made) == 0 {
		return "; each already filed", true
	}
	return fmt.Sprintf("; filed under %s: %s", epic, strings.Join(made, ", ")), ok
}

// escapes lists each review escape over the last 50 merged PRs, as
// --outcomes counts them, whose fix merged since the last night's read, with
// who reviewed the escaped PR; a fix that blames several PRs is one escape,
// one line and one bead. A PR no one reviewed escaped no review, and
// one whose defect a reviewer could not have seen in its diff (unseen) is set
// aside, named in the line but filed as no bead, as is one whose fix adds or
// changes a test (bringsTest). With
// no night read yet it counts from the repo's last wrap, which listed them
// before, else from a day before. Its record keeps the time of the read.
func (h Health) escapes(ctx context.Context, dir string, start time.Time) nightCheck {
	after, _ := stateAt(readLines(healthState()), dir, "escapes")
	if after.IsZero() {
		after = start.AddDate(0, 0, -1)
		if b, err := os.ReadFile(wrapPath(realDir(dir))); err == nil {
			if t, err := time.Parse(time.RFC3339, strings.TrimSpace(string(b))); err == nil {
				after = t
			}
		}
	}
	now := time.Now().UTC() // before the reads, so a fix merged during them is read next night
	// gh lists by when each opened, so the first 50 are --outcomes' prs
	all, blames, _, err := mergedEscapes(ctx, func(all []pr) []pr { return all[:min(50, len(all))] })
	if err != nil {
		return nightCheck{said: "review escapes not read: " + oneLine(err.Error())}
	}
	byNum := map[int]pr{}
	for k := range all {
		byNum[all[k].Number] = all[k]
	}
	var es []escape
	var missed []pr
	for _, e := range blames {
		if !byNum[e.fix].MergedAt.After(after) {
			continue
		}
		es = append(es, e)
		if !slices.ContainsFunc(missed, func(p pr) bool { return p.Number == e.pr }) {
			missed = append(missed, byNum[e.pr])
		}
	}
	remarks, _, err := readFindings(ctx, missed)
	if err == nil {
		err = inParallel(len(missed), func(i int) error {
			return ghJSON(ctx, &missed[i], "pr", "view", strconv.Itoa(missed[i].Number), "--json", "reviews,comments")
		})
	}
	if err != nil {
		return nightCheck{said: "review escapes not read: " + oneLine(err.Error())}
	}
	for k := range missed {
		byNum[missed[k].Number] = missed[k]
	}
	// readFixes reads local main, so a fix merged on GitHub but not yet on it
	// is not seen: the read counts only up to main's tip, and that fix is read
	// the night main has it. The tip's fix counts by GitHub's merge time,
	// which can fall a second after its commit's, so it is not read again
	// (sdlc-v2y3.64: #875, read at main's tip, was filed twice).
	if tip, err := command(ctx, "git", "log", "-1", "--format=%cI %s", "main"); err == nil {
		at, subject, _ := strings.Cut(strings.TrimSpace(tip), " ")
		if t, err := time.Parse(time.RFC3339, at); err == nil {
			if m := mergedAs.FindStringSubmatch(subject); m != nil {
				if n, _ := strconv.Atoi(m[1]); byNum[n].MergedAt.After(t) {
					t = byNum[n].MergedAt
				}
			}
			if t.Before(now) {
				now = t.UTC()
			}
		}
	}
	record := func() { _ = setStateAt(dir, "escapes", now, "") } // a failed write reads these again next night
	tested := bringsTest(ctx, statedTests(dir), es)
	var reviewed, unanswered []escape
	for _, e := range es {
		if len(reviewers(byNum[e.pr], remarks[e.pr])) > 0 {
			reviewed = append(reviewed, e)
			if !tested[e.fix] {
				unanswered = append(unanswered, e)
			}
		}
	}
	unseen, judged := map[escape]string{}, ""
	if len(unanswered) > 0 && !h.DryRun {
		unseen, judged = h.unseen(ctx, unanswered, byNum)
	}
	var lines, aside []string
	var found []nightFinding
	var fixes []int
	blamed := map[int][]string{} // one escape per fix, however many PRs it blames (sdlc-5t2x)
	for _, e := range reviewed {
		if why, ok := unseen[e]; ok {
			aside = append(aside, fmt.Sprintf("#%d on #%d, %s", e.fix, e.pr, why))
			continue
		}
		if _, ok := blamed[e.fix]; !ok {
			fixes = append(fixes, e.fix)
		}
		blamed[e.fix] = append(blamed[e.fix], fmt.Sprintf("#%d\x00%s", e.pr, strings.Join(reviewers(byNum[e.pr], remarks[e.pr]), ", ")))
	}
	for _, fix := range fixes {
		line := fmt.Sprintf("fix #%d blames %s", fix, blamedPRs(blamed[fix]))
		if tested[fix] {
			lines = append(lines, line+", answered by its own test")
			continue
		}
		lines = append(lines, line)
		title := line
		if len(blamed[fix]) > 1 { // the PR numbers, not reviewers, must survive the title's clip
			nums := make([]string, len(blamed[fix]))
			for i, p := range blamed[fix] {
				nums[i], _, _ = strings.Cut(p, "\x00")
			}
			title = fmt.Sprintf("fix #%d blames %s", fix, strings.Join(nums, ", "))
		}
		found = append(found, nightFinding{title: "Review escape: " + title, body: "Review escape: " + line + ".\n\n" + escapeStep})
	}
	said := "no review escapes since " + after.Format(time.DateOnly)
	if len(lines) > 0 {
		said = "review escapes: " + strings.Join(lines, "; ")
	}
	if len(aside) > 0 {
		said += "; set aside as not in its diff: " + strings.Join(aside, "; ")
	}
	return nightCheck{said + judged, found, record}
}

// bringsTest is each fix in es whose squash commit on main adds or changes a
// test file, Go's or one the repo's stated tests match: that test is R33's
// answer to its escape, so no bead asks for one (sdlc-htzp). A deleted or
// only renamed test is not one. A commit it cannot read brings none, so its
// bead is filed.
func bringsTest(ctx context.Context, tests []statedTest, es []escape) map[int]bool {
	out := map[int]bool{}
	merges, err := squashMerges(ctx)
	if err != nil {
		return out
	}
	for _, e := range es {
		hash, ok := merges[fmt.Sprintf("(#%d)", e.fix)]
		if !ok || out[e.fix] {
			continue
		}
		changed, err := command(ctx, "git", "-c", "core.quotePath=false", "diff", "--name-status", "-M", "--diff-filter=AMR", hash+"^", hash)
		if err != nil {
			continue
		}
		for line := range strings.Lines(changed) {
			f := strings.Split(strings.TrimSpace(line), "\t")
			if path := f[len(f)-1]; f[0] != "R100" && (test(path) || statedCommand(tests, path) != "") {
				out[e.fix] = true
			}
		}
	}
	return out
}

// blamedPRs names the PRs one fix blames, each "#n\x00reviewers": one as
// "#1, reviewed by cubic", more as "#1 (reviewed by cubic) and #6 (reviewed
// by copilot)".
func blamedPRs(prs []string) string {
	if len(prs) == 1 {
		return strings.Replace(prs[0], "\x00", ", reviewed by ", 1)
	}
	named := make([]string, len(prs))
	for i, p := range prs {
		num, by, _ := strings.Cut(p, "\x00")
		named[i] = num + " (reviewed by " + by + ")"
	}
	return list(named)
}

// unseen asks a model, of each escape in es, whether a reviewer reading the
// escaped PR's diff when it merged could have seen the defect its fix
// repairs, and is each it judges could not, with why, and what the read cost
// (sdlc-cfuf). A defect a change outside the repo made after the merge, or
// systems the diff did not touch acting together, was no review's to catch
// (cc-plugins' fix #630, four systems each sending a morning message, and
// #639, a skill gone stale when Hermes's settings changed). It asks about
// judgeAtOnce at a time, so a night of many stays within askJSON's dollar a
// read. A read that fails sets none of its own aside, and says so; only a
// verdict of seen false sets one aside.
func (h Health) unseen(ctx context.Context, es []escape, byNum map[int]pr) (map[escape]string, string) {
	merges, err := squashMerges(ctx)
	if err != nil {
		return nil, "; not judged: " + oneLine(err.Error())
	}
	out := map[escape]string{}
	var total float64
	var failed strings.Builder
	for batch := range slices.Chunk(es, judgeAtOnce) {
		cost, err := judgeEscapes(ctx, batch, byNum, merges, out)
		total += cost
		if err != nil {
			fmt.Fprintf(&failed, "; %d of %d not judged: %s", len(batch), len(es), oneLine(err.Error()))
		}
	}
	return out, fmt.Sprintf(" (judged, $%.2f)", total) + failed.String()
}

// judgeAtOnce is how many escapes one read judges. Each puts up to 11,000
// characters in the prompt.
const judgeAtOnce = 20

// judgeEscapes runs one of unseen's reads, on es, adds to out each escape it
// judges no reviewer could have seen, with why, and returns what it cost.
func judgeEscapes(ctx context.Context, es []escape, byNum map[int]pr, merges map[string]string, out map[escape]string) (float64, error) {
	var prompt strings.Builder
	for _, e := range es {
		f, p := byNum[e.fix], byNum[e.pr]
		diff := ""
		if hash, ok := merges[fmt.Sprintf("(#%d)", e.fix)]; ok {
			diff, _ = command(ctx, "git", "show", "--format=", "-U3", hash)
		}
		fmt.Fprintf(&prompt, "\n## Fix #%d: %s\n\n%s\n\nIts diff:\n%s\n\nIt blames #%d: %s\n\n%s\n",
			e.fix, f.Title, clip(f.Body, 3000), clip(diff, 6000), e.pr, p.Title, clip(p.Body, 2000))
	}
	var verdicts []struct {
		Fix  int    `json:"fix"`
		PR   int    `json:"pr"`
		Seen *bool  `json:"seen"`
		Why  string `json:"why"`
	}
	cost, err := askJSON(ctx, epicCheckModel, escapeJudgePrompt+prompt.String(), &verdicts)
	if err != nil {
		return cost, err
	}
	for _, v := range verdicts {
		if e := (escape{v.Fix, v.PR}); v.Seen != nil && !*v.Seen && slices.Contains(es, e) {
			out[e] = cmp.Or(oneLine(v.Why), "the model's verdict")
		}
	}
	return cost, nil
}

// escapeJudgePrompt asks whether a reviewer could have seen each escape's
// defect in the diff of the PR its fix blames.
const escapeJudgePrompt = `You judge review escapes. Each fix below repaired a defect in code lines an earlier PR wrote, so the fix blames that PR. Judge whether a reviewer reading the blamed PR's diff when it merged could have seen the defect: it was in the lines that PR wrote and what they did then. It could not when the defect came from a change outside the repo after the PR merged (a setting, a tool, a service, a decision made later), from systems the diff did not touch acting together, or when the fix changes what the code should do rather than repairing what it did wrong. Answer with a JSON array alone, one object per fix and PR: [{"fix":<number>,"pr":<number>,"seen":true|false,"why":"<when seen is false, one short clause on what put the defect outside the diff, else \"\">"}].
`

// openEpics is each open epic in all but the health epic, which sdlc
// writes itself, and each one's beads.
func openEpics(all []bead) (epics []bead, under map[string][]bead) {
	under = map[string][]bead{}
	for i := range all {
		b := &all[i]
		if b.Type == typeEpic && b.Status != statusClosed && b.Title != healthEpic {
			epics = append(epics, *b)
		}
		if b.Parent != "" {
			under[b.Parent] = append(under[b.Parent], *b)
		}
	}
	return epics, under
}

// lintEpics runs bd lint on each open epic and its open beads, and finds one
// bead for each it faults. A bead typed bug but written as a task (its body
// opens with a goal, as the task recipe writes it, not with Happened:, as the
// bug recipe does) lacks Steps to Reproduce only for its type: it is retyped
// task, not filed (sdlc-xotn).
func (h Health) lintEpics(ctx context.Context, dir string, all []bead) (string, []nightFinding) {
	epics, under := openEpics(all)
	byID := map[string]*bead{}
	for i := range all {
		byID[all[i].ID] = &all[i]
	}
	var ids []string
	for i := range epics {
		ids = append(ids, epics[i].ID)
		bs := under[epics[i].ID]
		for j := range bs {
			if bs[j].Status != statusClosed {
				ids = append(ids, bs[j].ID)
			}
		}
	}
	if len(ids) == 0 {
		return "bd lint: no open epic", nil
	}
	var r struct {
		Results []struct {
			ID      string   `json:"id"`
			Missing []string `json:"missing"`
		} `json:"results"`
	}
	raw, err := exec.CommandContext(ctx, "bd", append([]string{"lint", "--json"}, ids...)...).Output() //nolint:gosec // ids come from bd's own list
	if derr := decode(string(raw), &r); derr != nil {
		return "bd lint not read: " + oneLine(fmt.Sprint(err, derr)), nil
	}
	if len(r.Results) == 0 {
		return fmt.Sprintf("bd lint: %s of open epics clean", plural(len(ids), "bead")), nil
	}
	var said, retyped []string
	var found []nightFinding
	for _, f := range r.Results {
		if b := byID[f.ID]; b != nil && writtenAsTask(b) && slices.ContainsFunc(f.Missing, func(m string) bool { return strings.Contains(m, "Steps to Reproduce") }) {
			if h.DryRun {
				retyped = append(retyped, f.ID)
			} else if _, err := commandIn(ctx, dir, "bd", "update", f.ID, "--type", "task"); err == nil {
				retyped = append(retyped, f.ID)
			} else {
				said = append(said, f.ID+" not retyped task: "+oneLine(err.Error()))
			}
			if f.Missing = slices.DeleteFunc(f.Missing, func(m string) bool { return strings.Contains(m, "Steps to Reproduce") }); len(f.Missing) == 0 {
				continue
			}
		}
		line := f.ID + " lacks " + strings.Join(f.Missing, ", ")
		said = append(said, line)
		found = append(found, nightFinding{title: "bd lint: " + line, body: "bd lint finds " + line + ". Add the section, written from the bead's goal."})
	}
	if len(retyped) > 0 {
		verb := "retyped task"
		if h.DryRun {
			verb = "would retype task"
		}
		said = append(said, verb+", written as one: "+strings.Join(retyped, ", "))
	}
	if len(said) == 0 {
		return fmt.Sprintf("bd lint: %s of open epics clean", plural(len(ids), "bead")), nil
	}
	return "bd lint: " + strings.Join(said, "; "), found
}

// writtenAsTask reports whether b, typed bug, is written as a task: its body
// opens with a goal and says nothing of what happened.
func writtenAsTask(b *bead) bool {
	d := strings.TrimSpace(b.Description)
	return b.Type == "bug" && strings.HasPrefix(d, "## Goal") && !strings.Contains(d, "Happened:")
}

// beadIDInProse matches a bead ID in prose: a prefix, which may hold hyphens,
// a hash and any child numbers.
var beadIDInProse = regexp.MustCompile(`\b[a-z][a-z0-9]*(?:-[a-z0-9]+)+(?:\.[0-9]+)*\b`)

// goalLine is the first line of b's goal, clipped: what the bead delivers,
// which its title may name only in part.
func goalLine(b *bead) string {
	for l := range strings.SplitSeq(b.Description, "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			return clip(l, 200)
		}
	}
	return ""
}

// epicCheck finds each bead under an open epic deferred with no date or
// owner, and asks a model whether the beads of each epic that changed since
// the last night's check add up to its goal.
func (h Health) epicCheck(ctx context.Context, dir string, all []bead, start time.Time) nightCheck {
	epics, under := openEpics(all)
	if len(epics) == 0 {
		return nightCheck{said: "epic check: no open epic"}
	}
	var record func()
	var said []string
	var found []nightFinding
	for i := range epics {
		bs := under[epics[i].ID]
		for j := range bs {
			if b := &bs[j]; b.Status == "deferred" && b.DeferUntil == "" && b.Assignee == "" {
				line := b.ID + " under " + epics[i].ID + " is deferred with no date or owner"
				said = append(said, line)
				found = append(found, nightFinding{title: line, body: line + ". Date it (bd defer --until), give it an owner, or close it."})
			}
		}
	}
	last, _ := stateAt(readLines(healthState()), dir, "epics")
	var prompt strings.Builder
	asked := 0
	for i := range epics {
		e := &epics[i]
		bs := under[e.ID]
		if !changedAfter(e, last) && !slices.ContainsFunc(bs, func(b bead) bool { return changedAfter(&b, last) }) {
			continue
		}
		asked++
		fmt.Fprintf(&prompt, "\n## Epic %s: %s\n\n%s\n\nIts beads:\n", e.ID, e.Title, e.Description)
		for j := range bs {
			fmt.Fprintf(&prompt, "- %s [%s] %s", bs[j].ID, bs[j].Status, bs[j].Title)
			if g := goalLine(&bs[j]); g != "" {
				fmt.Fprintf(&prompt, ": %s", g)
			}
			prompt.WriteString("\n")
		}
		// a part of the goal a bead outside the epic delivers is not missing:
		// the beads that name the epic, and those its goal names (sdlc-xotn)
		var elsewhere []string
		for k := range all {
			o := &all[k]
			if o.ID == e.ID || o.Parent == e.ID {
				continue
			}
			if slices.Contains(beadIDInProse.FindAllString(o.Description, -1), e.ID) || slices.Contains(beadIDInProse.FindAllString(e.Description, -1), o.ID) {
				elsewhere = append(elsewhere, fmt.Sprintf("- %s [%s] %s: %s\n", o.ID, o.Status, o.Title, goalLine(o)))
			}
		}
		if len(elsewhere) > 0 {
			prompt.WriteString("\nBeads outside it that name it or that its goal names:\n" + strings.Join(elsewhere, ""))
		}
	}
	// the epics are judged against the North Star itself, not only for naming
	// a measure; unread, no epic is said to fail it
	star := ""
	if asked > 0 {
		star = northStarText(ctx, dir, &said)
		if star != "" {
			prompt.WriteString("\n## The project's North Star\n\n" + star)
		}
	}
	if asked > 0 && !h.DryRun {
		var verdicts []struct {
			Epic      string `json:"epic"`
			AddsUp    bool   `json:"adds_up"`
			Why       string `json:"why"`
			Cut       string `json:"cut"`
			Serves    *bool  `json:"serves"`
			ServesWhy string `json:"serves_why"`
		}
		cost, err := askJSON(ctx, epicCheckModel, epicCheckPrompt+prompt.String(), &verdicts)
		switch {
		case err != nil:
			said = append(said, fmt.Sprintf("goals not read ($%.2f): %s", cost, oneLine(err.Error())))
		default:
			record = func() { _ = setStateAt(dir, "epics", start, "") }
			said = append(said, fmt.Sprintf("%s read ($%.2f)", plural(asked, "epic"), cost))
			for _, v := range verdicts {
				if !v.AddsUp && slices.ContainsFunc(epics, func(e bead) bool { return e.ID == v.Epic }) {
					// a bead closed before the run is built: a verdict that would
					// cut one misreads it
					if v.Cut != "" && slices.ContainsFunc(under[v.Epic], func(b bead) bool { return b.ID == v.Cut && b.Status == statusClosed }) {
						said = append(said, v.Epic+"'s verdict would cut "+v.Cut+", closed before the run: set aside")
					} else {
						line := v.Epic + "'s beads do not add up to its goal"
						said = append(said, line+": "+v.Why)
						found = append(found, nightFinding{title: line, body: line + ": " + v.Why + "\n\nAdd the bead that is missing, cut the one that serves no part of the goal, or rewrite the goal."})
					}
				}
				if star != "" && v.Serves != nil && !*v.Serves && slices.ContainsFunc(epics, func(e bead) bool { return e.ID == v.Epic }) {
					line := v.Epic + " no longer serves the North Star"
					said = append(said, line+": "+v.ServesWhy)
					found = append(found, nightFinding{title: line, body: line + ": " + v.ServesWhy + "\n\nName the North Star measure it moves, rewrite its goal so it moves one, or ask dk to close it."})
				}
			}
		}
	} else if asked > 0 {
		said = append(said, "would read "+plural(asked, "epic")+"'s goal")
	}
	if len(said) == 0 {
		return nightCheck{"epic check: each epic as last read", nil, record}
	}
	return nightCheck{"epic check: " + strings.Join(said, "; "), found, record}
}

// northStarText is the text of the repo at dir's North Star nug, or "" with
// why it was not read added to said.
func northStarText(ctx context.Context, dir string, said *[]string) string {
	path, err := northStarNug(ctx, dir)
	if err == nil {
		var src []byte
		if src, err = os.ReadFile(path); err == nil {
			return string(src)
		}
	}
	*said = append(*said, "North Star not read: "+oneLine(err.Error()))
	return ""
}

// changedAfter reports whether b was written after t.
func changedAfter(b *bead, t time.Time) bool {
	at, err := time.Parse(time.RFC3339, b.UpdatedAt)
	return err != nil || at.After(t)
}

// epicCheckModel reads whether an epic's beads add up to its goal: a judgment
// a cheaper model makes well, each night.
const epicCheckModel = "sonnet"

const epicCheckPrompt = `You check epics. For each epic below, read its goal and the titles of its beads, and judge whether the beads, once built, add up to the goal: no part of the goal is left with no bead, and no bead serves none of it. Read each bead by its goal, given after its title, not by its title alone. A part of the goal that a bead outside the epic delivers, listed under it, is not missing. A bead marked [closed] is built: count what it delivered toward the goal, and never name it as the bead to cut. Judge too whether the epic still serves the project's North Star, given at the end: its goal names a measure of that North Star ("North Star measure:") and, once met, would move that measure in its direction; an epic that names no measure, or one the North Star does not hold, does not. Answer with a JSON array alone, one object per epic: [{"epic":"<id>","adds_up":true|false,"why":"<one sentence naming the part of the goal with no bead, or the bead that serves none>","cut":"<the id of the bead that serves none of the goal, else \"\">","serves":true|false,"serves_why":"<one sentence on the measure it moves, or why it moves none>"}].
`

// vaultLint runs mnemd lint in the vault, when it is a nugbase, and finds one
// bead while it faults any nug; the vault has no CI, so this is where its
// drift is caught. It says nothing when there is no vault.
func vaultLint(ctx context.Context, vault string) (string, []nightFinding) {
	if vault == "" {
		return "", nil
	}
	if _, err := os.Stat(filepath.Join(vault, ".mnemd")); err != nil {
		return "", nil
	}
	c := exec.CommandContext(ctx, "mnemd", "lint")
	c.Dir = vault
	raw, err := c.Output()
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	switch {
	case err == nil:
		return "mnemd lint: the vault is clean", nil
	case len(raw) == 0:
		return "mnemd lint did not run: " + oneLine(err.Error()), nil
	}
	return fmt.Sprintf("mnemd lint: %s in the vault, first %s", plural(len(lines), "finding"), lines[0]),
		[]nightFinding{{title: "The vault passes mnemd lint", body: "mnemd lint, run in " + vault + ", finds:\n\n" + strings.Join(lines, "\n") + "\n\nFix each nug, then run mnemd lint again."}}
}

// northStarNug is the path of the repo at dir's North Star nug.
func northStarNug(ctx context.Context, dir string) (string, error) {
	raw, err := command(ctx, "mnemd", "--json", "recall", "--kind", "project/north-star", "--limit", "0")
	if err != nil {
		return "", fmt.Errorf("mnemd did not answer: %w", err)
	}
	for line := range strings.Lines(raw) {
		var nug struct{ Path string }
		if decode(line, &nug) == nil && nug.Path != "" && frontmatter(nug.Path)["project"] == filepath.Base(dir) {
			return nug.Path, nil
		}
	}
	return "", errors.New("it has no North Star nug")
}
