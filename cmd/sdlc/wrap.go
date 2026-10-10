package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Wrap is the end-of-session gate (SPEC.md, R2): it prints what
// the session changed since the epic's last handoff, then, once the session
// has answered for it, records the stage the facts support and writes the
// handoff.
type Wrap struct {
	Where   string `help:"What landed and where things stand, with the command for anything that can change."`
	Added   string `help:"What was added, and what was removed or refused."`
	Aligned string `help:"Does the epic still serve the North Star, and do its beads add up to its goal; why."`
	Next    string `help:"The likely next step."`
	Drop    bool   `help:"Write the handoff although work is not on GitHub; dk said to drop it. wrap still keeps it."`
}

// emptyTree is git's empty tree, the base when no commit predates the session.
const emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

// gate is what wrap shows of a session.
type gate struct {
	lint             string
	removed, unsaved []string // what tidy removed; work it kept that is not on GitHub
	changes          string   // each change, by group, for the session to judge
}

// render lays the gate out one fact per line.
func (g gate) render() string {
	return "bd lint: " + g.lint + "\n" + tidied(g.removed, g.unsaved) + g.changes
}

// tidied lists what tidy removed and the work it kept that is not on GitHub.
func tidied(removed, unsaved []string) string {
	var b strings.Builder
	for _, r := range removed {
		fmt.Fprintf(&b, "removed: %s\n", r)
	}
	for _, u := range unsaved {
		fmt.Fprintf(&b, "not on GitHub, kept: %s\n", u)
	}
	return b.String()
}

var addedFunc = regexp.MustCompile(`^\+func (?:\([^)]*\) )?(\w+)`)

// changes lists what was added since base, from git, one a line under its
// group: Go functions, tests, lines of always-on context, and the hook and
// settings files touched. A group with nothing is not shown. The session
// judges each line (skills/wrap/SKILL.md); nothing here refuses one.
func changes(ctx context.Context, base string) string {
	diff, _ := command(ctx, "git", "diff", "-U0", base, "--", "*.go", "AGENTS.md", "CLAUDE.md", ".claude/rules")
	var code, tests, steer []string
	file := ""
	for line := range strings.SplitSeq(diff, "\n") {
		m, test := addedFunc.FindStringSubmatch(line), strings.HasSuffix(file, "_test.go")
		switch {
		case strings.HasPrefix(line, "+++ "):
			file = strings.TrimPrefix(line, "+++ b/")
		case m != nil && test && strings.HasPrefix(m[1], "Test"):
			tests = append(tests, file+":"+m[1])
		case m != nil && !test:
			code = append(code, file+": "+m[1])
		case !strings.HasSuffix(file, ".go") && strings.HasPrefix(line, "+") && strings.TrimSpace(line[1:]) != "":
			steer = append(steer, file+": "+strings.TrimSpace(line[1:]))
		}
	}
	hooks, _ := command(ctx, "git", "diff", "--name-only", base, "--", "hooks", ".claude/settings.json", ".claude/settings.local.json", ".claude-plugin")
	return group("code", code) + group("tests", tests) + group("always-on context", steer) + group("hooks and settings", strings.Fields(hooks))
}

// group is a heading and its items, or nothing when there are none.
func group(name string, items []string) string {
	if len(items) == 0 {
		return ""
	}
	return name + ":\n  " + strings.Join(items, "\n  ") + "\n"
}

// tracked lists the beads opened and the PRs opened or merged since the
// handoff, from bd and GitHub.
func tracked(ctx context.Context, since string) string {
	var opened []bead
	_ = bdJSON(ctx, &opened, "list", "--all", "--created-after", since) // a source that cannot answer adds no group
	var beads, prs []string
	for _, b := range opened {
		if b.Type != "event" {
			beads = append(beads, b.ID+" "+b.Title)
		}
	}
	var all []struct {
		Number                            int
		Title, State, CreatedAt, MergedAt string
	}
	_ = ghJSON(ctx, &all, "pr", "list", "--state", "all", "--limit", "50", "--json", "number,title,state,createdAt,mergedAt")
	for _, p := range all {
		if p.CreatedAt > since || p.MergedAt > since {
			prs = append(prs, fmt.Sprintf("#%d %s (%s)", p.Number, p.Title, strings.ToLower(p.State)))
		}
	}
	return group("beads opened", beads) + group("PRs opened or merged", prs)
}

// answerWords is the most words one answer may run to: the banner shows the
// handoff in every session, and bd and git hold the rest (dk, 2026-10-02).
const answerWords = 40

// handoff is the comment wrap leaves: "handoff:", then one line per
// answer, its label first, so the next banner shows it a line each. It
// refuses a blank answer and one over answerWords, and names the flag.
func (w Wrap) handoff() (string, error) {
	var blank, long []string
	s := "handoff:"
	for _, a := range []struct{ label, v string }{{"where", w.Where}, {"added", w.Added}, {"aligned", w.Aligned}, {"next", w.Next}} {
		words := strings.Fields(a.v)
		switch {
		case len(words) == 0 && a.label != "next":
			blank = append(blank, "--"+a.label)
		case len(words) > answerWords:
			long = append(long, fmt.Sprintf("--%s is %d words", a.label, len(words)))
		case len(words) > 0:
			s += "\n" + a.label + ": " + strings.Join(words, " ")
		}
	}
	switch {
	case len(blank) > 0:
		return "", fmt.Errorf("no handoff written: answer %s", strings.Join(blank, ", "))
	case len(long) > 0:
		return "", fmt.Errorf("no handoff written: %s; an answer is at most %d words, and holds only what bd and git cannot show", strings.Join(long, ", "), answerWords)
	}
	return s, nil
}

// questions is what the session must answer before wrap writes the handoff.
const questions = `
Answer, then run wrap again with the answers:
  --where    what landed and where things stand
  --added    what was added, and what was removed or refused
  --aligned  does the epic still serve the North Star? Do its beads add up to its goal?
  --next     the likely next step (optional)
Each is at most 40 words: only what bd and git cannot show.
`

// record is the bd call that sets the epic's stage to the one the facts
// support, with their reason (SPEC.md, R3, R4), or nil when the stage
// already says it. Past discover the alignment answer needs a North Star
// measure to check against, so with none named it refuses (R10).
func (s state) record() ([]string, error) {
	want, why := s.due()
	if want == s.stage {
		return nil, nil
	}
	if _, named := measure(s.epic.Description); !named && want != "discover" {
		return nil, fmt.Errorf("no handoff written: the epic is ready for %s, but its goal names no North Star measure to check it against; add a line North Star measure: … to its description", want)
	}
	return []string{"set-state", s.epic.ID, "stage=" + want, "--reason", why}, nil
}

// wrap prints the gate for the epic in progress and, when the session has
// answered, records the stage and writes the handoff. Answering some but
// not all refuses. With no epic in progress, it writes the handoff on the
// bead that closed last, whatever its type, and records no stage.
func (w Wrap) run(ctx context.Context, out io.Writer) error {
	epic, _, err := currentEpic(ctx)
	if err != nil {
		return err
	}
	if epic.Status != "in_progress" {
		return w.loose(ctx, out)
	}
	s, err := epicState(ctx, epic)
	if err != nil {
		return err
	}
	var note string
	s.prs, note = openPRs(ctx)
	s.prUnknown, s.benched = note != "", benched(time.Now())
	want, why := s.due()
	stage := "stage: " + want + "\n"
	if want != s.stage {
		stage = "stage: " + cmp.Or(s.stage, "none") + " → " + want + ", recorded with the handoff: " + why + "\n"
	}
	since := epic.CreatedAt
	if h, ok := lastHandoff(s.comments); ok {
		since = h.CreatedAt
	}
	return w.finish(ctx, out, s, epic, since, stage)
}

// loose is wrap with no epic in progress: the handoff goes on the bead that
// closed last, and the gate runs since the newest handoff on a closed bead.
func (w Wrap) loose(ctx context.Context, out io.Writer) error {
	closed, err := lastClosed(ctx, "1")
	if err != nil {
		return err
	}
	if len(closed) == 0 {
		removed, unsaved, err := cleanUp(ctx)
		if werr := write(out, tidied(removed, unsaved)+"no epic is in progress and no bead is closed, so no handoff is written\n"); werr != nil {
			return werr
		}
		return err
	}
	_, h, ok, err := lastHandoffOnClosed(ctx)
	if err != nil {
		return err
	}
	since := closed[0].ClosedAt
	if ok {
		since = h.CreatedAt
	}
	return w.finish(ctx, out, state{}, closed[0], since, "")
}

// finish shows the gate since the last handoff and, once answered, records
// the epic's stage, when there is an epic, and writes the handoff on the bead.
func (w Wrap) finish(ctx context.Context, out io.Writer, s state, on bead, since, stage string) error {
	g, err := readGate(ctx, s, since)
	if err != nil {
		return err
	}
	var tidyErr error
	g.removed, g.unsaved, tidyErr = cleanUp(ctx)
	if err := write(out, "wrap "+on.ID+", since "+since+"\n"+stage+g.render()); err != nil {
		return err
	}
	if tidyErr != nil {
		return tidyErr
	}
	if w == (Wrap{}) {
		return write(out, questions)
	}
	if len(g.unsaved) > 0 && !w.Drop {
		return fmt.Errorf("no handoff written: save the work above to GitHub, or run wrap again with --drop if dk said to drop it")
	}
	text, err := w.handoff()
	if err != nil {
		return err
	}
	if s.epic.ID != "" {
		set, err := s.record()
		if err != nil {
			return err
		}
		if set != nil {
			if _, err := command(ctx, "bd", set...); err != nil {
				return err
			}
		}
	}
	if _, err := command(ctx, "bd", "comments", "add", on.ID, text); err != nil {
		return err
	}
	return write(out, "handoff written on "+on.ID+"\n")
}

// cleanUp runs tidy on the checkout and, where loto is installed, loto
// doctor -repair, and returns what they removed and the work kept that is
// not on GitHub.
func cleanUp(ctx context.Context) (removed, unsaved []string, err error) {
	common, err := command(ctx, "git", "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return nil, nil, err
	}
	removed, unsaved, err = tidy(ctx, filepath.Dir(common), func(b string) []string {
		heads, _ := command(ctx, "gh", "pr", "list", "--head", b, "--state", "merged", "--json", "headRefOid", "--jq", ".[].headRefOid")
		return strings.Fields(heads)
	})
	if _, lerr := exec.LookPath("loto"); lerr != nil {
		return removed, unsaved, err
	}
	repair, rerr := exec.CommandContext(ctx, "loto", "doctor", "-repair").CombinedOutput()
	if msg := strings.Join(strings.Fields(string(repair)), " "); rerr != nil {
		err = errors.Join(err, fmt.Errorf("loto doctor -repair: %w %s", rerr, msg))
	} else if msg != "" {
		removed = append(removed, "loto doctor: "+msg)
	}
	return removed, unsaved, err
}

// readGate gathers the gate from bd, git and GitHub.
func readGate(ctx context.Context, s state, since string) (gate, error) {
	var g gate
	ids := make([]string, len(s.open))
	for i, b := range s.open {
		ids[i] = b.ID
	}
	g.lint = "no open beads"
	if len(ids) > 0 {
		out, _ := exec.CommandContext(ctx, "bd", append([]string{"lint"}, ids...)...).CombinedOutput()
		g.lint = strings.TrimSpace(string(out))
	}
	base, err := command(ctx, "git", "rev-list", "-1", "--before="+since, "HEAD")
	if err != nil {
		return g, err
	}
	if base == "" {
		base = emptyTree
	}
	g.changes = changes(ctx, base) + tracked(ctx, since)
	return g, nil
}
