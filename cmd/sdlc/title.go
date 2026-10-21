package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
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
	said, flagged := readTitle(ctx, t.Parent, t.Text)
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
func readTitle(ctx context.Context, parent, title string) (said string, flagged bool) {
	epic := "none"
	if parent != "" {
		var e []bead
		err := bdJSON(ctx, &e, "show", parent)
		if err == nil && len(e) == 0 {
			err = errors.New("no such bead")
		}
		if err != nil { // a read under no epic would pass what its epic flags
			return fmt.Sprintf("title read: $0.00, %s: not read: parent %s: %v\n", coldReadModel, parent, err), false
		}
		epic = e[0].Title
	}
	root, _ := command(ctx, "git", "rev-parse", "--show-toplevel")
	reasons, cost, err := readTitles(ctx, northStar(ctx, root).text, []titled{{"title", epic, title}})
	said = fmt.Sprintf("title read: $%.2f, %s: ", cost, coldReadModel)
	if err != nil {
		return said + "not read: " + err.Error() + "\n", false
	}
	if len(reasons) == 0 {
		return said + "not flagged\n", false
	}
	for _, why := range reasons { // one title, so a flag under any id is its
		said += "flagged: " + why + "\n"
	}
	return said, true
}
