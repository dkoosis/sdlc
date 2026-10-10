package main

import (
	"context"
	"fmt"
	"regexp"
	"strings"
)

// bead is the part of a bd issue the engine reads.
type bead struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Acceptance  string   `json:"acceptance_criteria"`
	Status      string   `json:"status"`
	Type        string   `json:"issue_type"`
	Labels      []string `json:"labels"`
	Parent      string   `json:"parent"`
	CreatedAt   string   `json:"created_at"`
	ClosedAt    string   `json:"closed_at"`
	Comments    int      `json:"comment_count"`
}

// comment is a note on a bead. A handoff is a comment that starts with
// "handoff:" (AGENTS.md, Working).
type comment struct {
	Text      string `json:"text"`
	CreatedAt string `json:"created_at"`
}

// epicState reads the epic's beads and comments from bd. Old stage moves
// are recorded as event beads; they are not work.
func epicState(ctx context.Context, epic bead) (state, error) {
	s := state{epic: epic, stage: stageLabel(epic)}
	var beads []bead
	if err := bdJSON(ctx, &beads, "list", "--parent", epic.ID, "--all"); err != nil {
		return s, err
	}
	if err := bdJSON(ctx, &s.ready, "ready", "--parent", epic.ID); err != nil {
		return s, err
	}
	if err := bdJSON(ctx, &s.comments, "comments", epic.ID); err != nil {
		return s, err
	}
	lastClosed := ""
	for _, b := range beads {
		if b.Type == "event" {
			continue
		}
		s.total++
		lastClosed = max(lastClosed, b.ClosedAt) // RFC 3339 sorts as text
		if b.Status != "closed" {
			s.open = append(s.open, b)
		}
	}
	h, ok := lastHandoff(s.comments)
	s.handoff = ok && h.CreatedAt > lastClosed
	return s, nil
}

// currentEpic is the epic in progress, else the first ready one.
func currentEpic(ctx context.Context) (bead, bool, error) {
	var epics []bead
	if err := bdJSON(ctx, &epics, "list", "-t", "epic", "--status", "in_progress"); err != nil {
		return bead{}, false, err
	}
	if len(epics) == 0 {
		if err := bdJSON(ctx, &epics, "ready", "-t", "epic"); err != nil {
			return bead{}, false, err
		}
	}
	if len(epics) == 0 {
		return bead{}, false, nil
	}
	return epics[0], true, nil
}

// bdJSON runs a bd command with --json and decodes its output into v.
func bdJSON(ctx context.Context, v any, args ...string) error {
	out, err := command(ctx, "bd", append(args, "--json")...)
	if err != nil {
		return err
	}
	if err := decode(out, v); err != nil {
		return fmt.Errorf("bd %s: %w", strings.Join(args, " "), err)
	}
	return nil
}

// lastClosed is the most recently closed beads of any type, newest first,
// at most n; stage-move events are not work.
func lastClosed(ctx context.Context, n string) ([]bead, error) {
	var beads []bead
	err := bdJSON(ctx, &beads, "list", "--status", "closed", "--exclude-type", "event", "--sort", "closed", "--limit", n)
	return beads, err
}

// lastHandoffOnClosed is the last handoff on the most recently closed bead
// that has one, among the last 30 to close, and that bead. wrap writes on
// the bead that closed last, so the first found is the newest in practice,
// and merges since the last session do not push it out of reach.
func lastHandoffOnClosed(ctx context.Context) (bead, comment, bool, error) {
	beads, err := lastClosed(ctx, "30")
	if err != nil {
		return bead{}, comment{}, false, err
	}
	for _, b := range beads {
		if b.Comments == 0 {
			continue // no handoff, and no bd call to find that out
		}
		var comments []comment
		if err := bdJSON(ctx, &comments, "comments", b.ID); err != nil {
			return bead{}, comment{}, false, err
		}
		if h, ok := lastHandoff(comments); ok {
			return b, h, true, nil
		}
	}
	return bead{}, comment{}, false, nil
}

// openWork is the open epics, and the open beads that serve none: a bead
// serves an open epic when its parent, or a parent of that, is one. A
// closed or deferred parent still links a bead to the epic above it.
// Deferred beads are parked on purpose and are not read.
func openWork(ctx context.Context) (epics, drift []bead, err error) {
	var all []bead
	if err := bdJSON(ctx, &all, "list", "--all", "--exclude-type", "event", "--limit", "0"); err != nil {
		return nil, nil, err
	}
	byID := map[string]bead{}
	for _, b := range all {
		byID[b.ID] = b
	}
	active := func(b bead) bool { return b.Status != "closed" && b.Status != "deferred" }
	for _, b := range all {
		switch {
		case !active(b):
		case b.Type == "epic":
			epics = append(epics, b)
		default:
			p, ok := byID[b.Parent]
			for ok && (p.Type != "epic" || !active(p)) {
				p, ok = byID[p.Parent]
			}
			if !ok {
				drift = append(drift, b)
			}
		}
	}
	return epics, drift, nil
}

// stageLabel is the stage bd set-state recorded on an epic, as its
// stage:<name> label; "" when it has none.
func stageLabel(b bead) string {
	for _, l := range b.Labels {
		if s, ok := strings.CutPrefix(l, "stage:"); ok {
			return s
		}
	}
	return ""
}

// briefID is the nug id an epic's body names its brief by.
var briefID = regexp.MustCompile(`Brief: nug ([0-9a-f]+)`)

// briefLine is what the epic is for, from the brief its body names, read
// from mnemd within ctx's deadline; "" when it names none.
func briefLine(ctx context.Context, desc string) string {
	m := briefID.FindStringSubmatch(desc)
	if m == nil {
		return ""
	}
	out, err := command(ctx, "mnemd", "recall", "--id", m[1])
	if err != nil {
		return "brief " + m[1] + " unavailable: " + why(ctx, err)
	}
	return outcome(out)
}

// outcome is a brief's one line: the first sentence of the paragraph under
// its Outcome heading (skills/brief/assets/template.md), however it wraps.
func outcome(nug string) string {
	_, after, _ := strings.Cut(nug, "## Outcome")
	var para []string
	for line := range strings.Lines(after) {
		line = strings.TrimSpace(line)
		if line == "" && len(para) > 0 {
			break
		}
		if line != "" {
			para = append(para, line)
		}
	}
	text := strings.Join(para, " ")
	if i := strings.Index(text, ". "); i >= 0 {
		text = text[:i+1]
	}
	return text
}
