package main

import (
	"context"
	"fmt"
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
	CreatedAt   string   `json:"created_at"`
	ClosedAt    string   `json:"closed_at"`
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
	s := state{epic: epic}
	stage, err := command(ctx, "bd", "state", epic.ID, "stage")
	if err != nil {
		return s, err
	}
	if stage != "(no stage state set)" {
		s.stage = stage
	}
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
