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
// beads is build's, a PR for the work open is test's until it is green, has
// no changes requested and waits on no dk review, then ship's; every bead
// closed is learn's. The stage follows the facts both ways, so a merge with
// beads left sends the epic back to build; while GitHub cannot answer, test
// and ship hold.
func (s state) due() (want, why string, move bool) {
	switch {
	case s.prUnknown && (s.stage == "test" || s.stage == "ship"):
		want, why = s.stage, "GitHub can't say where the PR stands"
	case s.pr != nil && s.pr.ci() == "green" && s.pr.ReviewDecision != "CHANGES_REQUESTED" && reviewer(*s.pr) == "":
		want, why = "ship", "#"+strconv.Itoa(s.pr.Number)+" for the epic's work is green and waiting to merge"
	case s.pr != nil:
		want, why = "test", "#"+strconv.Itoa(s.pr.Number)+" for the epic's work is open and not ready to merge"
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
// (assignment.md, The engine), the skill that writes the artifact it
// produces, if any (a folder under skills/), and at a stage move the
// alignment question to answer first.
type step struct {
	stage, do, why string
	skill          string
	ask            string
}

// measure is the North Star measure the epic's goal names, from the text
// after "North Star measure …:" to the end of that sentence.
func measure(desc string) (string, bool) {
	i := strings.Index(strings.ToLower(desc), "north star measure")
	if i < 0 {
		return "", false
	}
	_, rest, ok := strings.Cut(desc[i:], ":")
	rest = strings.TrimSpace(rest)
	if j := strings.IndexAny(rest, ".\n"); j >= 0 {
		rest = rest[:j]
	}
	return rest, ok && rest != ""
}

// align is the alignment question at a move into plan, build or learn
// (assignment.md, Alignment): upward, does the epic still move its measure;
// downward, from build on, do its beads add up to its goal.
func align(to, m string) string {
	q := "does this epic still move the North Star measure: " + m + "?"
	if to != "plan" {
		q += " Do its beads add up to its goal?"
	}
	return q
}

// next is the one step toward closing the epic, one exit rule per stage of
// assignment.md's done-when table: discover, the epic has a goal; plan, it
// has beads; build, test and ship, each bead is built, then its PR goes
// green and merges (prNext names those steps); learn, a handoff is
// written; then the epic is checked against its goal and closed. A stage
// out of step with the facts is moved first.
func (s state) next() step {
	if to, why, move := s.due(); move {
		m, named := measure(s.epic.Description)
		checked := to == "plan" || to == "build" || to == "learn"
		if checked && !named {
			return step{stage: "discover", do: "name the North Star measure this epic moves, in its goal: North Star measure: …", why: "the epic is ready for " + to + ", but its goal names no measure to check it against", skill: "epic"}
		}
		verb := "move the epic to "
		if s.stage == "" {
			verb = "the epic has no stage: set it to "
		}
		st := step{stage: to, do: verb + to + ": bd set-state " + s.epic.ID + " stage=" + to + ` --reason "` + why + `"`, why: why + ", so the stage should say " + to}
		if checked {
			st.ask = align(to, m)
		}
		return st
	}
	switch {
	case strings.TrimSpace(s.epic.Description) == "":
		return step{stage: "discover", do: "write the epic's goal: what will be true, and a line North Star measure: … naming the measure it moves", why: "without a goal nothing says what done means", skill: "epic"}
	case s.total == 0:
		return step{stage: "plan", do: "break the epic into beads, each titled with what will be true when it's done", why: "the goal is written but nothing is broken out to build", skill: "task"}
	}
	for _, b := range s.open {
		if b.Status == "in_progress" && !needsDK(b) {
			return step{stage: "build", do: "continue " + b.ID + ": " + b.Title, why: "it is already started: finish it before starting more"}
		}
	}
	for _, b := range s.ready {
		if !needsDK(b) {
			return step{stage: "build", do: "start " + b.ID + ": " + b.Title, why: "nothing is in progress and bd says this one is ready"}
		}
	}
	for _, b := range s.open {
		if needsDK(b) {
			return step{stage: "plan", do: "ask dk " + b.ID + ": " + b.Title, why: "it is an open question, and no settled bead can start", skill: "decision"}
		}
	}
	switch {
	case len(s.open) > 0:
		return step{stage: "build", do: "every open bead is blocked: see bd blocked", why: "no open bead can start until what blocks it is done"}
	case !s.handoff:
		return step{stage: "learn", do: "every bead is closed: leave a handoff on the epic, what was decided and what comes next", why: "the next session carries on from the handoff", skill: "wrap"}
	}
	return step{stage: "learn", do: "every bead is closed: have someone who didn't build it check the epic against its goal, then close it", why: "closed beads don't prove the epic met its goal"}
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
