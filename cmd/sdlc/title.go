package main

import (
	"context"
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

// run prints the reader's reason, with a better title, and returns 1 when
// it flags the title. It prints nothing when the title passes, and says so
// and returns 0 when the read cannot run.
func (t Title) run(ctx context.Context, out io.Writer) int {
	why, _, err := readTitle(ctx, t.Parent, t.Text)
	switch {
	case err != nil:
		_ = write(out, "title not read: "+err.Error()+"\n")
	case why != "":
		_ = write(out, "flagged: "+why+"\n")
		return 1
	}
	return 0
}

// readTitle gives one title a cold read (readTitles) under the North Star
// of the repo it runs in and the title of its parent epic, or "none", and
// returns the reader's reason when it flags it, and what the read cost.
func readTitle(ctx context.Context, parent, title string) (why string, cost float64, err error) {
	epic := "none"
	if parent != "" {
		var e []bead
		if bdJSON(ctx, &e, "show", parent) == nil && len(e) > 0 {
			epic = e[0].Title
		}
	}
	root, _ := command(ctx, "git", "rev-parse", "--show-toplevel")
	reasons, cost, err := readTitles(ctx, northStar(ctx, root).text, []titled{{"title", epic, title}})
	for _, r := range reasons { // one title, so a flag under any id is its
		why = r
	}
	return why, cost, err
}
