package main

import (
	"slices"
	"strings"
)

// stages is the map, in order (assignment.md, The map).
var stages = []string{"discover", "plan", "build", "test", "ship", "learn"}

// state is what the engine knows about the current epic: its stage, how many
// beads it has, which are still open, which bd says can start, and whether a
// handoff was written after its last bead closed.
type state struct {
	epic        bead
	stage       string // "" when none is set
	total       int
	open, ready []bead
	comments    []comment
	handoff     bool
}

// due is the stage the facts support, when the epic's stage must move to it:
// a goal written is plan's door, beads is build's, every bead closed is
// learn's. A bead reopened after learn sends the epic back. Test and ship are
// the PR path's, so they never come due alone.
func (s state) due() (string, bool) {
	want := "discover"
	switch {
	case s.total > 0 && len(s.open) == 0:
		want = "learn"
	case s.total > 0:
		want = "build"
	case strings.TrimSpace(s.epic.Description) != "":
		want = "plan"
	}
	return want, slices.Index(stages, s.stage) < slices.Index(stages, want) ||
		s.stage == "learn" && want != "learn"
}

// step is a next step: what to do, the stage it serves and why
// (assignment.md, The engine).
type step struct {
	stage, do, why string
}

// dueWhy is the fact that brings each stage due.
var dueWhy = map[string]string{
	"discover": "the epic has no goal yet",
	"plan":     "the epic's goal is written",
	"build":    "the epic has beads still open",
	"learn":    "every bead is closed",
}

// next is the one step toward closing the epic, one exit rule per stage of
// assignment.md's done-when table: discover, the epic has a goal; plan, it
// has beads; build, test and ship, each bead is built, reviewed and merged
// by the PR path (AGENTS.md, Working), which closes it; learn, a handoff is
// written; then the epic is checked against its goal and closed. A stage
// out of step with the facts is moved first.
func (s state) next() step {
	if to, move := s.due(); move {
		verb := "move the epic to "
		if s.stage == "" {
			verb = "the epic has no stage: set it to "
		}
		return step{to, verb + to + ": bd set-state " + s.epic.ID + " stage=" + to + ` --reason "…"`, dueWhy[to] + ", so the stage should say " + to}
	}
	switch {
	case strings.TrimSpace(s.epic.Description) == "":
		return step{"discover", "write the epic's goal: what will be true, and the North Star measure it moves", "without a goal nothing says what done means"}
	case s.total == 0:
		return step{"plan", "break the epic into beads, each titled with what will be true when it's done", "the goal is written but nothing is broken out to build"}
	}
	for _, b := range s.open {
		if b.Status == "in_progress" && !needsDK(b) {
			return step{"build", "continue " + b.ID + ": " + b.Title, "it is already started: finish it before starting more"}
		}
	}
	for _, b := range s.ready {
		if !needsDK(b) {
			return step{"build", "start " + b.ID + ": " + b.Title, "nothing is in progress and bd says this one is ready"}
		}
	}
	for _, b := range s.open {
		if needsDK(b) {
			return step{"plan", "ask dk " + b.ID + ": " + b.Title, "it is an open question, and no settled bead can start"}
		}
	}
	switch {
	case len(s.open) > 0:
		return step{"build", "every open bead is blocked: see bd blocked", "no open bead can start until what blocks it is done"}
	case !s.handoff:
		return step{"learn", "every bead is closed: leave a handoff on the epic, what was decided and what comes next", "the next session carries on from the handoff"}
	}
	return step{"learn", "every bead is closed: have someone who didn't build it check the epic against its goal, then close it", "closed beads don't prove the epic met its goal"}
}

func needsDK(b bead) bool {
	return slices.Contains(b.Labels, "needs-dk")
}

// lastHandoff is the newest handoff among the epic's comments.
func lastHandoff(comments []comment) (comment, bool) {
	for _, c := range slices.Backward(comments) {
		if strings.HasPrefix(c.Text, "handoff:") {
			return c, true
		}
	}
	return comment{}, false
}

// withoutNext is a handoff's text up to its own "next:", however spelled,
// so the engine's next is the only one shown.
func withoutNext(text string) string {
	if i := strings.Index(strings.ToLower(text), "next:"); i >= 0 {
		text = text[:i]
	}
	return strings.TrimRight(text, " ;.")
}
