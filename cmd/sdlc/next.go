package main

import (
	"slices"
	"strconv"
	"strings"
)

// stages is the map, in order (assignment.md, The map).
var stages = []string{"discover", "plan", "build", "test", "ship", "learn"}

// state is what the engine knows about the current epic: its stage, how many
// beads it has, which are still open, which bd says can start, whether a
// handoff was written after its last bead closed, and the open PR for its
// work, unless GitHub could not say.
type state struct {
	epic        bead
	stage       string // "" when none is set
	total       int
	open, ready []bead
	comments    []comment
	handoff     bool
	pr          *pr
	prUnknown   bool
}

// due is the stage the facts support and the fact that supports it, and
// whether the epic's stage must move there: a goal written is plan's door,
// beads is build's, a PR for the work open is test's until it is green and
// has no changes requested, then ship's; every bead closed is learn's. The
// stage follows the facts both ways, so a merge with beads left sends the
// epic back to build; while GitHub cannot answer, test and ship hold.
func (s state) due() (want, why string, move bool) {
	switch {
	case s.prUnknown && (s.stage == "test" || s.stage == "ship"):
		want, why = s.stage, "GitHub can't say where the PR stands"
	case s.pr != nil && s.pr.ci() == "green" && s.pr.ReviewDecision != "CHANGES_REQUESTED":
		want, why = "ship", "#"+strconv.Itoa(s.pr.Number)+" for the epic's work is green and waiting to merge"
	case s.pr != nil:
		want, why = "test", "#"+strconv.Itoa(s.pr.Number)+" for the epic's work is open and not yet green"
	case s.total > 0 && len(s.open) == 0:
		want, why = "learn", "every bead is closed"
	case s.total > 0:
		want, why = "build", "the epic has beads still open and no PR for them"
	case strings.TrimSpace(s.epic.Description) != "":
		want, why = "plan", "the epic's goal is written"
	default:
		want, why = "discover", "the epic has no goal yet"
	}
	return want, why, s.stage != want
}

// epicPR is the first open PR whose title or branch names the epic or one
// of its open beads.
func epicPR(prs []pr, s state) *pr {
	ids := []string{s.epic.ID}
	for _, b := range s.open {
		ids = append(ids, b.ID)
	}
	for i, p := range prs {
		for _, id := range ids {
			if strings.Contains(p.Title, id) || strings.Contains(p.Branch, id) {
				return &prs[i]
			}
		}
	}
	return nil
}

// step is a next step: what to do, the stage it serves and why
// (assignment.md, The engine).
type step struct {
	stage, do, why string
}

// next is the one step toward closing the epic, one exit rule per stage of
// assignment.md's done-when table: discover, the epic has a goal; plan, it
// has beads; build, test and ship, each bead is built, then its PR goes
// green and merges (prNext names those steps); learn, a handoff is
// written; then the epic is checked against its goal and closed. A stage
// out of step with the facts is moved first.
func (s state) next() step {
	if to, why, move := s.due(); move {
		verb := "move the epic to "
		if s.stage == "" {
			verb = "the epic has no stage: set it to "
		}
		return step{to, verb + to + ": bd set-state " + s.epic.ID + " stage=" + to + ` --reason "` + why + `"`, why + ", so the stage should say " + to}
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
