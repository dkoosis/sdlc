package main

import (
	"slices"
	"strings"
)

// bead is the part of a bd issue the engine reads.
type bead struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Status      string   `json:"status"`
	Type        string   `json:"issue_type"`
	Labels      []string `json:"labels"`
	ClosedAt    string   `json:"closed_at"`
}

// comment is a note on the epic. A handoff is a comment that starts with
// "handoff:" (AGENTS.md, Working).
type comment struct {
	Text      string `json:"text"`
	CreatedAt string `json:"created_at"`
}

// state is what the engine knows about the current epic: how many beads it
// has, which are still open, which bd says can start, and whether a handoff
// was written after its last bead closed.
type state struct {
	epic        bead
	total       int
	open, ready []bead
	comments    []comment
	handoff     bool
}

// next is the one step toward closing the epic, one exit rule per stage of
// assignment.md's done-when table: discover, the epic has a goal; plan, it
// has beads; build, test and ship, each bead is built, reviewed and merged
// by the PR path (AGENTS.md, Working), which closes it; learn, a handoff is
// written; then the epic is checked against its goal and closed.
func (s state) next() string {
	switch {
	case strings.TrimSpace(s.epic.Description) == "":
		return "write the epic's goal: what will be true, and the North Star measure it moves"
	case s.total == 0:
		return "break the epic into beads, each titled with what will be true when it's done"
	}
	for _, b := range s.open {
		if b.Status == "in_progress" && !needsDK(b) {
			return "continue " + b.ID + ": " + b.Title
		}
	}
	for _, b := range s.ready {
		if !needsDK(b) {
			return "start " + b.ID + ": " + b.Title
		}
	}
	for _, b := range s.open {
		if needsDK(b) {
			return "ask dk " + b.ID + ": " + b.Title
		}
	}
	switch {
	case len(s.open) > 0:
		return "every open bead is blocked: see bd blocked"
	case !s.handoff:
		return "every bead is closed: leave a handoff on the epic, what was decided and what comes next"
	}
	return "every bead is closed: have someone who didn't build it check the epic against its goal, then close it"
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
