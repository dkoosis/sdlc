package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var prTitle = regexp.MustCompile(`^(feat|fix|docs|refactor|test|chore|perf|build|ci|style|revert)(\([^)]*\))?!?: (.+)$`)

// titleFault is what is wrong with a PR's title, which a squash merge makes
// the commit subject: it needs a Conventional Commits type and no scope
// (skills/task/references/title.md). "" when nothing is wrong.
func titleFault(title string) string {
	m := prTitle.FindStringSubmatch(title)
	switch {
	case m == nil:
		return "it has no Conventional Commits type in front"
	case m[2] != "":
		return "it has a scope in brackets, which nothing reads"
	}
	return ""
}

// Title is `sdlc title`: the cold read sdlc ship and sdlc wrap give a
// title, for a recipe to give it as it writes one.
type Title struct {
	Text   string `arg:"" help:"The title, with no type in front."`
	Parent string `help:"The epic the bead goes under, so the reader sees its title."`
}

// run prints what the read says and returns 1 when the reader flags the
// title, 0 when it passes or the read cannot run.
func (t Title) run(ctx context.Context, out io.Writer) int {
	said, flagged := readTitle(ctx, t.Parent, t.Text, flagFile{}) // each title a recipe reads is new work
	_ = write(out, said)
	if flagged {
		return 1
	}
	return 0
}

// readTitle gives one title a cold read (readTitles) under the North Star
// of the repo it runs in and the title of its parent epic, or "none"; a
// parent bd cannot show is "not read", with no model run. It
// says, in one line, the read's cost, in a form the sweep adds to what it
// spent (reviewCost), then "not flagged", "not read" with why, or
// "flagged" with the reader's reason, which gives a better title.
//
// A new cold read can flag the better title it gave a moment before, so ship
// passes last, its branch's flag file (lastFlag): the better title the last
// read gave, or a title that passed or was declined, passes with no model
// run, so a ship refused later, by its review, keeps its title; any other
// title is read with the last flag, so the reader judges it against its own
// suggestion. The title last flagged is flagged again with no model run, and
// after maxTitleFlags flags on the branch, any other title passes with no
// model run (dk, 2026-11-01). A zero last keeps nothing.
func readTitle(ctx context.Context, parent, title string, last flagFile) (said string, flagged bool) {
	epic := "none"
	if parent != "" {
		var e []bead
		err := bdJSON(ctx, &e, "show", parent)
		if err == nil && len(e) == 0 {
			err = errors.New("no such bead")
		}
		if err != nil { // a read under no epic would pass what its epic flags
			return fmt.Sprintf("cold read: $0.00, %s: not read: parent %s: %v\n", coldReadModel, parent, err), false
		}
		epic = e[0].Title
	}
	same := func(a, b string) bool { return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b)) }
	prior, _ := last.read()
	if prior.Better != "" && same(prior.Better, title) {
		return fmt.Sprintf("cold read: $0.00, %s: not flagged: the last read on this branch gave or passed it\n", coldReadModel), false
	}
	if prior.Reason != "" && same(prior.Title, title) { // the same objection, unpaid: it is no new one
		return fmt.Sprintf("cold read: $0.00, %s: flagged: %s\n", coldReadModel, prior.Reason), true
	}
	if prior.Flags >= maxTitleFlags {
		last.settle(title)
		return fmt.Sprintf("cold read: $0.00, %s: not read: %d flags on this branch are all a title gets\n", coldReadModel, maxTitleFlags), false
	}
	earlier := ""
	if prior.Reason != "" {
		earlier = fmt.Sprintf("This title replaces %q, which an earlier read flagged: %s\n", prior.Title, prior.Reason)
		if prior.Better != "" {
			earlier = strings.TrimSuffix(earlier, "\n") + fmt.Sprintf(" It gave the better title %q. Flag this title only for a fault that better title does not share.\n", prior.Better)
		}
	}
	root, _ := repoRoot(ctx)
	flags, cost, err := readTitles(ctx, northStar(ctx, root).text, []titled{{"title", epic, title}}, earlier)
	said = fmt.Sprintf("cold read: $%.2f, %s: ", cost, coldReadModel)
	if err != nil {
		return said + "not read: " + err.Error() + "\n", false
	}
	if len(flags) == 0 {
		last.settle(title)
		return said + "not flagged\n", false
	}
	for _, f := range flags { // one title, so a flag under any id is its
		said += "flagged: " + f.Reason + "\n"
		last.keep(flaggedTitle{Title: title, Reason: f.Reason, Better: f.Better, Flags: prior.Flags + 1})
	}
	return said, true
}

// maxTitleFlags is how many flags a branch's titles take before the next
// title stands unread: past two, readers' objections conflict (#452 drew five).
const maxTitleFlags = 2

// flaggedTitle is a title the reader flagged, its reason and better title,
// and Flags, how many flags the branch has taken; a settled title has no
// Title or Reason.
type flaggedTitle struct {
	Title, Reason, Better, Branch string
	Flags                         int
}

// flagFile is where the worktree's last title flag is kept, and the branch
// checked out, whose flag alone it reads; path is "" where none is kept.
type flagFile struct{ path, branch string }

// lastFlag is the worktree's flag file: sdlc-title-flag.json in its git dir.
func lastFlag(ctx context.Context) flagFile {
	dir, err := command(ctx, "git", "rev-parse", "--path-format=absolute", "--git-dir")
	if err != nil {
		return flagFile{}
	}
	branch, _ := command(ctx, "git", "branch", "--show-current")
	return flagFile{filepath.Join(dir, "sdlc-title-flag.json"), branch}
}

// read is the flag kept on this branch, ok false when none is: a flag kept
// on another branch was for other work.
func (f flagFile) read() (t flaggedTitle, ok bool) {
	if f.path == "" {
		return t, false
	}
	if readJSON(f.path, &t) != nil || t.Branch != f.branch {
		return flaggedTitle{}, false
	}
	return t, true
}

// keep keeps t as the last flag; a flag it cannot keep is only not remembered.
func (f flagFile) keep(t flaggedTitle) {
	t.Branch = f.branch
	if data, err := json.Marshal(t); f.path != "" && err == nil {
		_ = os.WriteFile(f.path, data, 0o644)
	}
}

// settle keeps title, which passed or was declined, as the branch's title.
func (f flagFile) settle(title string) {
	prior, _ := f.read()
	f.keep(flaggedTitle{Better: title, Flags: prior.Flags})
}
