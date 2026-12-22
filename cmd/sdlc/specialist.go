package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/dkoosis/sdlc"
)

// What a PR's specialist reads may spend in all, what the cheapest one costs
// (data-warehouse #302 to #341, 2026-12), how many run on one read, and the prefix of each one's seat in the Pre-push review section (R84,
// R85): a specialist's line is "lintbrush:<name>, $…", which --outcomes
// counts as its own reviewer (prePushBy).
const (
	specialistDollars = 1.0
	specialistLeast   = 0.13
	specialistsMost   = 4
	specialistMark    = "lintbrush:"
)

// specialist is a lintbrush review file that lists, under paths: in its
// frontmatter, the changed files it reviews.
type specialist struct {
	name, file string
	paths      []string
}

// seat is the specialist's line's name in the section.
func (s specialist) seat() string { return specialistMark + s.name }

// notRunNoLintbrush is the section's line when lintbrush is not installed.
const notRunNoLintbrush = "specialist reviews not run on this machine: lintbrush is not installed (claude plugin list)\n"

// matchedSpecialists is each lintbrush specialist whose paths the diff of
// HEAD against base changes, by file name, and the section's lines for
// those that could not be looked at: lintbrush missing, a file unreadable,
// a git that failed. None of them refuses the push.
func matchedSpecialists(ctx context.Context, base string) (ss []specialist, notes string) {
	lintbrush, err := findLintbrush(ctx)
	if err != nil {
		return nil, notRunNoLintbrush
	}
	files, _ := filepath.Glob(filepath.Join(lintbrush, "linters", "*.md")) // sorted by name
	var said strings.Builder
	for _, f := range files {
		s := specialist{name: strings.TrimSuffix(filepath.Base(f), ".md"), file: f}
		if s.paths, err = specialistPaths(f); err != nil {
			fmt.Fprintf(&said, "%s did not run, so it refused nothing: %s\n", s.seat(), oneLine(err.Error()))
			continue
		}
		if len(s.paths) == 0 {
			continue // not a specialist
		}
		args := []string{"diff", "--name-only", base + "...HEAD", "--"}
		for _, p := range s.paths {
			args = append(args, ":(top,glob)"+p) // from the repo's root, wherever ship runs
		}
		names, err := command(ctx, "git", args...)
		if err != nil {
			fmt.Fprintf(&said, "%s did not run, so it refused nothing: git diff failed: %s\n", s.seat(), oneLine(err.Error()))
			continue
		}
		if strings.TrimSpace(names) != "" {
			ss = append(ss, s)
		}
	}
	return ss, said.String()
}

// specialistPaths is the paths: of the lintbrush file at path, from its
// frontmatter: a JSON list on the line (paths: ["**/*.x"]) or a YAML list
// under it (- "**/*.x"). A file with no frontmatter, or none, lists none.
func specialistPaths(path string) ([]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(string(b), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return nil, nil
	}
	for i := 1; i < len(lines) && strings.TrimSpace(lines[i]) != "---"; i++ {
		v, ok := strings.CutPrefix(lines[i], "paths:")
		if !ok {
			continue
		}
		var paths []string
		if v = strings.TrimSpace(v); v != "" {
			if err := json.Unmarshal([]byte(v), &paths); err != nil {
				return nil, fmt.Errorf("its paths: is not a list: %s", v)
			}
			return paths, nil
		}
		for _, l := range lines[i+1:] {
			item, ok := strings.CutPrefix(strings.TrimSpace(l), "- ")
			if !ok {
				break
			}
			paths = append(paths, strings.Trim(strings.TrimSpace(item), `"'`))
		}
		return paths, nil
	}
	return nil, nil
}

// specialistProbe is the applies_when of the lintbrush file at path, from
// its frontmatter: the shell command that says whether it applies to a repo,
// or "" when it names none.
func specialistProbe(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	lines := strings.Split(string(b), "\n")
	if strings.TrimSpace(lines[0]) != "---" {
		return ""
	}
	for _, l := range lines[1:] {
		if strings.TrimSpace(l) == "---" {
			break
		}
		if v, ok := strings.CutPrefix(l, "applies_when:"); ok {
			return unquoteYAML(strings.TrimSpace(v))
		}
	}
	return ""
}

// unquoteYAML is a YAML scalar's value: a double-quoted one unescaped, a
// single-quoted one with its ” as ', and a plain one as it is. Only the
// one outer pair of quotes goes, so a probe's own quotes stay.
func unquoteYAML(v string) string {
	switch {
	case len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"':
		if u, err := strconv.Unquote(v); err == nil {
			return u
		}
		return v[1 : len(v)-1] // an escape Go does not know, such as \|, is kept
	case len(v) >= 2 && v[0] == '\'' && v[len(v)-1] == '\'':
		return strings.ReplaceAll(v[1:len(v)-1], "''", "'")
	}
	return v
}

// specialistRead runs s on the diff of HEAD against r.Base, under a cap of
// dollars, on the model its file names, and returns what it found. It may
// read the repo and change nothing.
func (r Review) specialistRead(ctx context.Context, s specialist, dollars float64) (reading, error) {
	ctx, cancel := context.WithTimeout(ctx, reviewWait)
	defer cancel()
	direction, err := os.ReadFile(s.file)
	if err != nil {
		return reading{}, err
	}
	skill, err := fs.ReadFile(sdlc.ReviewSkill, "skills/review/SKILL.md")
	if err != nil {
		return reading{}, fmt.Errorf("no review skill: %w", err)
	}
	diff, err := command(ctx, "git", "diff", r.Base+"...HEAD")
	if err != nil {
		return reading{}, fmt.Errorf("git diff failed: %w", err)
	}
	settings, err := sdlcOnly(ctx, "lintbrush@")
	if err != nil {
		return reading{}, err
	}
	model := reviewModel(s.file)
	prompt := "You are the lintbrush specialist " + s.name + ". sdlc ship has you read a branch's diff against " + r.Base + " before it pushes, and no one is watching: ask nothing, change no file.\n" +
		"Your direction, from " + s.file + ":\n\n" + string(direction) + "\n\n" +
		"Report each finding as sdlc's review skill says:\n\n" + skillSection(string(skill), "## A finding") + "\n" + skillSection(string(skill), "## The output") +
		"\nThe diff:\n\n" + diff
	argv := claudeArgv(settings, model, dollars, "--permission-mode", "dontAsk", "--tools", "Read,Grep,Glob")
	return r.readBy(ctx, reader{name: s.seat(), model: model, ext: ".log", argv: argv, in: prompt, answer: func(stream io.Reader) (string, float64, string) {
		_, result, cost := narrate(stream, io.Discard)
		return result, cost, ""
	}})
}

// skillSection is the section of a skill under heading, to the next
// heading of its level.
func skillSection(skill, heading string) string {
	_, after, ok := strings.Cut(skill, "\n"+heading+"\n")
	if !ok {
		return ""
	}
	body, _, _ := strings.Cut(after, "\n## ")
	return heading + "\n" + body
}

// specialistReads runs each specialist in ss, the first specialistsMost by
// file name, but those in done, which read since the last whole read, each
// on an even share of what is left of specialistDollars after spent and the
// reads before it, shared by as many as can finish at dearest, the most one
// has cost on this PR. claude checks its cap only after a turn, and the first
// turn, which sends the whole diff, is most of a read's cost: so a read
// starts only when what is left covers dearest. It returns by seat what each read that ran cost, the
// findings of each that finished, the section's lines for each that did
// not run or finish, and whether one failed. A read that failed refuses
// nothing.
func (r Review) specialistReads(ctx context.Context, ss []specialist, done []string, spent, dearest float64) (costs map[string]float64, found map[string][]finding, notes string, failed bool) {
	costs, found = map[string]float64{}, map[string][]finding{}
	if len(ss) == 0 {
		return costs, found, "", false
	}
	var said strings.Builder
	run := ss[:min(len(ss), specialistsMost)] // the cap is taken before done, so a retry runs no specialist it left out
	for _, s := range ss[len(run):] {
		fmt.Fprintf(&said, "%s not run: %d specialist reviews already share the $%.0f a PR allows\n", s.seat(), specialistsMost, specialistDollars)
	}
	run = slices.DeleteFunc(slices.Clone(run), func(s specialist) bool { return slices.Contains(done, s.seat()) })
	for i, s := range run {
		left, need := max(0, specialistDollars-spent), max(dearest, specialistLeast)
		fit := int((left + 0.005) / need) // to the cent, as the cap is passed
		if fit == 0 {
			fmt.Fprintf(&said, "%s not run: $%.2f is left of the $%.0f a PR allows its specialist reviews, and one may cost $%.2f\n", s.seat(), left, specialistDollars, need)
			continue
		}
		g, err := r.specialistRead(ctx, s, left/float64(min(fit, len(run)-i)))
		if failed = failed || err != nil; err != nil {
			fmt.Fprintf(&said, "%s did not run, so it refused nothing: %s\n", s.seat(), oneLine(err.Error()))
		} else {
			found[s.seat()] = g.findings
		}
		if err == nil || g.cost > 0 { // a failed read that cost nothing never ran
			costs[s.seat()] = g.cost
		}
		spent, dearest = spent+g.cost, max(dearest, g.cost)
	}
	return costs, found, said.String(), failed
}
