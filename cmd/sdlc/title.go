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
	"unicode/utf8"
)

var prTitle = regexp.MustCompile(`^(feat|fix|docs|refactor|test|chore|perf|build|ci|style|revert)(\([^)]*\))?!?: (.+)$`)

// maxTitle is how many characters a title has: a list shows about that many.
const maxTitle = 80

// titleFault is what is wrong with a PR's title, which a squash merge makes
// the commit subject: it needs a Conventional Commits type, no scope, and
// the length of a bead's title behind its type
// (skills/task/references/title.md). "" when nothing is wrong.
func titleFault(title string) string {
	m := prTitle.FindStringSubmatch(title)
	switch {
	case m == nil:
		return "it has no Conventional Commits type in front"
	case m[2] != "":
		return "it has a scope in brackets, which nothing reads"
	}
	return titleLength(m[3])
}

// titleLength is what is wrong with title's length, or "".
func titleLength(title string) string {
	if n := utf8.RuneCountInString(title); n > maxTitle {
		return fmt.Sprintf("it has %d characters; a title has %d or fewer", n, maxTitle)
	}
	return ""
}

// Title is `sdlc title`: the cold read sdlc ship and sdlc wrap give a
// title, for a recipe to give it as it writes one.
type Title struct {
	Text   string `arg:"" help:"The title, with no type in front."`
	Parent string `help:"The epic the bead goes under, so the first reader sees its title."`
	Goal   string `required:"" help:"What the bead delivers, for the second reader to compare the first's reading with."`
}

// run prints what the read says and returns 1 when the title is too long or
// its reading misses the goal, 0 when it matches or the read cannot run.
func (t Title) run(ctx context.Context, out io.Writer) int {
	if fault := titleLength(t.Text); fault != "" {
		_ = write(out, "not read: "+fault+"\n")
		return 1
	}
	said, reason, _ := readTitle(ctx, t.Parent, t.Goal, t.Text)
	_ = write(out, said)
	if reason != "" {
		return 1
	}
	return 0
}

// readTitle gives one title a cold read (readTitles) under the North Star
// of the repo it runs in and the title of its parent epic, or "none", against
// goal; a parent bd cannot show or no goal is "not read", with no model run.
// It says, first, the read's cost, in a form the sweep adds to what it spent
// (reviewCost), then "not flagged", "not read" with why, or "flagged" with
// the reader's reason, and on a line each the reader's style notes. reason is
// that reason, "" when the title is not flagged; read is whether a read ran.
func readTitle(ctx context.Context, parent, goal, title string) (said, reason string, read bool) {
	unread := func(why string) (string, string, bool) {
		return fmt.Sprintf("cold read: $0.00, %s: not read: %s\n", coldReadModel, why), "", false
	}
	if strings.TrimSpace(goal) == "" {
		return unread("no goal to compare it with")
	}
	epic := "none"
	if parent != "" {
		var e []bead
		err := bdJSON(ctx, &e, "show", parent)
		if err == nil && len(e) == 0 {
			err = errors.New("no such bead")
		}
		if err != nil { // a read under no epic would pass what its epic flags
			return unread(fmt.Sprintf("parent %s: %v", parent, err))
		}
		epic = e[0].Title
	}
	root, _ := repoRoot(ctx)
	reads, cost, err := readTitles(ctx, northStar(ctx, root).text, []titled{{"title", epic, goal, title}})
	said = fmt.Sprintf("cold read: $%.2f, %s: ", cost, coldReadModel)
	if err != nil {
		return said + "not read: " + err.Error() + "\n", "", false
	}
	r, ok := reads["title"]
	if !ok {
		return said + "not read: its answer has no reading or verdict on it\n", "", false
	}
	if r.Reason == "" {
		said += "not flagged\n"
	} else {
		said += "flagged: " + r.Reason + "\n"
	}
	if r.Notes != "" {
		said += "  style note: " + r.Notes + "\n"
	}
	return said, r.Reason, true
}

// shipReads is where the worktree keeps the titles sdlc ship has read on the
// branch checked out, each with the reason it was flagged, or "": sent again,
// a title stands with no read. path is "" where none is kept.
type shipReads struct{ path, branch string }

// lastShipReads is the worktree's file: sdlc-title-read.json in its git dir.
func lastShipReads(ctx context.Context) shipReads {
	dir, err := command(ctx, "git", "rev-parse", "--path-format=absolute", "--git-dir")
	if err != nil {
		return shipReads{}
	}
	branch, _ := command(ctx, "git", "branch", "--show-current")
	return shipReads{filepath.Join(dir, "sdlc-title-read.json"), branch}
}

// reasons is the titles read on this branch: those kept on another branch
// were for other work.
func (f shipReads) reasons() map[string]string {
	var kept struct {
		Branch string
		Titles map[string]string
	}
	if f.path == "" || readJSON(f.path, &kept) != nil || kept.Branch != f.branch || kept.Titles == nil {
		return map[string]string{}
	}
	return kept.Titles
}

// keep keeps title's read; one it cannot keep is only read again.
func (f shipReads) keep(title, reason string) {
	titles := f.reasons()
	titles[title] = reason
	data, err := json.Marshal(map[string]any{"Branch": f.branch, "Titles": titles})
	if f.path != "" && err == nil {
		_ = os.WriteFile(f.path, data, 0o644)
	}
}
