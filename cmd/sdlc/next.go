package main

import (
	"slices"
	"strings"
)

// The stages the engine has rules for (assignment.md, The map).
const (
	discover = "discover"
	plan     = "plan"
	build    = "build"
	test     = "test"
)

// bead is the part of a bd issue the engine reads.
type bead struct {
	ID     string   `json:"id"`
	Title  string   `json:"title"`
	Status string   `json:"status"`
	Type   string   `json:"issue_type"`
	Labels []string `json:"labels"`
}

// comment is a note on the epic. A handoff is a comment that starts with
// "handoff:" (AGENTS.md, Working).
type comment struct {
	Text      string `json:"text"`
	CreatedAt string `json:"created_at"`
}

// withoutNext is a handoff's text up to its own "next:", so the engine's
// next is the only one shown.
func withoutNext(text string) string {
	done, _, _ := strings.Cut(text, "next:")
	return strings.TrimRight(done, " ;.")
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

// assessment is where an epic stands: its stage, its pieces split into
// settled and open (assignment.md, The unit), and the next step.
type assessment struct {
	Stage   string
	Settled []bead
	Open    []bead
	Next    string
}

// assess splits the epic's open children into settled pieces and open
// questions (labeled needs-dk), then names the next step.
func assess(stage string, children, ready []bead) assessment {
	a := assessment{Stage: stage}
	for _, b := range children {
		if needsDK(b) {
			a.Open = append(a.Open, b)
		} else {
			a.Settled = append(a.Settled, b)
		}
	}
	a.Next = next(a, ready)
	return a
}

// exitStep is what finishes each stage once no piece can move
// (assignment.md, The map: done when…).
var exitStep = map[string]string{
	discover: "write the epic's goal and the North Star measure it moves, then move it to plan",
	plan:     "break the epic into settled pieces (beads), then move it to build",
	build:    "every piece is done: move the epic to test",
	test:     "have someone who didn't build it (a fresh session or dk) check the epic against its goal, filing findings as child beads; once none are open, move it to ship",
}

// next is the first step toward done, in the same order at every stage:
// finish claimed work, start ready work, ask dk, then take the stage's exit
// step.
func next(a assessment, ready []bead) string {
	if a.Stage == "" {
		return "the epic has no stage: bd set-state <epic> stage=discover"
	}
	for _, b := range a.Settled {
		if b.Status == "in_progress" {
			return "continue " + b.ID + ": " + b.Title + "; ship it as a PR at the path sdlc --review names"
		}
	}
	for _, b := range ready {
		if !needsDK(b) {
			return "do " + b.ID + ": " + b.Title
		}
	}
	if len(a.Open) > 0 {
		return ask(a.Open[0])
	}
	if len(a.Settled) > 0 {
		return "every settled piece is blocked: see bd blocked"
	}
	if step, ok := exitStep[a.Stage]; ok {
		return step
	}
	return "no rule for stage " + a.Stage + " yet: decide the next step with dk"
}

func ask(b bead) string {
	return "answer " + b.ID + ": " + b.Title + " (needs dk)"
}

func needsDK(b bead) bool {
	return slices.Contains(b.Labels, "needs-dk")
}
