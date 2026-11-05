package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
)

// Words the engine compares in many files; one name each.
const (
	statusClosed     = "closed"
	statusDeferred   = "deferred"
	statusInProgress = "in_progress"
	typeEpic         = "epic"
	branchMain       = "main"
	levelHigh        = "high"
	levelMedium      = "medium"
	levelNone        = "none"
	stateUnknown     = "unknown"
	stateUsable      = "usable"
	stateBenched     = "benched"
	stageTest        = "test"
)

// bead is the part of a bd issue the engine reads.
type bead struct {
	ID          string         `json:"id"`
	Title       string         `json:"title"`
	Description string         `json:"description"`
	Acceptance  string         `json:"acceptance_criteria"`
	Status      string         `json:"status"`
	Assignee    string         `json:"assignee"`
	Type        string         `json:"issue_type"`
	Labels      []string       `json:"labels"`
	Parent      string         `json:"parent"`
	CreatedAt   string         `json:"created_at"`
	ClosedAt    string         `json:"closed_at"`
	UpdatedAt   string         `json:"updated_at"`
	DeferUntil  string         `json:"defer_until"`
	Metadata    map[string]any `json:"metadata"`
	Estimate    int            `json:"estimated_minutes"`
}

// comment is a note on a bead. A handoff, which sessions once wrote, is a
// comment that starts with "handoff:"; --outcomes still reads them.
type comment struct {
	Text      string `json:"text"`
	CreatedAt string `json:"created_at"`
}

// beads is what bd holds, read once: every bead but events (allBeads),
// and the ready ones, those open with no blocker.
type beads struct{ all, ready []bead }

// readBeads reads every bead and the ready ones, side by side.
func readBeads(ctx context.Context) (beads, error) {
	var bs beads
	var rerr error
	read := make(chan struct{})
	go func() {
		rerr = bdJSON(ctx, &bs.ready, "ready", "--limit", "0")
		close(read)
	}()
	all, err := allBeads(ctx)
	<-read
	bs.all = all
	return bs, errors.Join(err, rerr)
}

// epic is the epic in progress, else the first ready one.
func (bs beads) epic() (bead, bool) {
	for ib := range bs.all {
		b := &bs.all[ib]
		if b.Type == typeEpic && b.Status == statusInProgress {
			return *b, true
		}
	}
	for ib := range bs.ready {
		b := &bs.ready[ib]
		if b.Type == typeEpic {
			return *b, true
		}
	}
	return bead{}, false
}

// open is the beads not closed.
func (bs beads) open() []bead {
	return slices.DeleteFunc(slices.Clone(bs.all), func(b bead) bool { return b.Status == statusClosed })
}

// epicState is the epic's beads, those directly under it, and its ready
// beads, those anywhere beneath it, for me, the bd actor (actor). A
// question dk has answered is a closed needs-dk bead, and is not work.
func epicState(me string, epic bead, bs beads) state {
	s := state{epic: epic, me: me}
	parent := map[string]string{}
	for ib := range bs.all {
		b := &bs.all[ib]
		parent[b.ID] = b.Parent
		if b.Parent != epic.ID || b.Status == statusClosed && needsDK(*b) {
			continue
		}
		s.total++
		if b.Status != statusClosed {
			s.open = append(s.open, *b)
		}
	}
	for ib := range bs.ready {
		b := &bs.ready[ib]
		for p := b.Parent; p != ""; p = parent[p] {
			if p == epic.ID {
				s.ready = append(s.ready, *b)
				break
			}
		}
	}
	return s
}

// actor is who bd claims as, as bd finds it: $BEADS_ACTOR, git's
// user.name, then $USER (bd --help).
func actor(ctx context.Context) string {
	if a := os.Getenv("BEADS_ACTOR"); a != "" {
		return a
	}
	if n, _ := command(ctx, "git", "config", "user.name"); n != "" {
		return n
	}
	return os.Getenv("USER")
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

// allBeads is every bead but events, open or closed; pre, such as -C dir,
// goes before bd's list.
func allBeads(ctx context.Context, pre ...string) ([]bead, error) {
	var all []bead
	err := bdJSON(ctx, &all, append(pre, "list", "--all", "--exclude-type", "event", "--limit", "0")...)
	return all, err
}

// openWork is the open epics, and the open beads that serve none: a bead
// serves an open epic when its parent, or a parent of that, is one. A
// closed or deferred parent still links a bead to the epic above it.
// Deferred beads are parked on purpose and are not read.
func openWork(all []bead) (epics, drift []bead) {
	byID := map[string]bead{}
	for ib := range all {
		b := &all[ib]
		byID[b.ID] = *b
	}
	active := func(b bead) bool { return b.Status != statusClosed && b.Status != statusDeferred }
	for ib := range all {
		b := &all[ib]
		switch {
		case !active(*b):
		case b.Type == typeEpic:
			epics = append(epics, *b)
		default:
			p, ok := byID[b.Parent]
			for ok && (p.Type != typeEpic || !active(p)) {
				p, ok = byID[p.Parent]
			}
			if !ok {
				drift = append(drift, *b)
			}
		}
	}
	return epics, drift
}

// charter is the nug id of the epic's charter, from its bd metadata; "" when it
// has none. Nothing in a bead's body or comments names it (SPEC.md R24).
func (b bead) charter() string {
	id, _ := b.Metadata["charter"].(string)
	return strings.TrimSpace(id)
}

// goal is the line under an epic in the banner: the first sentence of the
// paragraph under its ## Goal heading (skills/epic/assets/template.md),
// however it wraps; "" when it has none.
func goal(desc string) string {
	_, after, ok := strings.Cut(desc, "## Goal\n")
	if !ok {
		return ""
	}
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
