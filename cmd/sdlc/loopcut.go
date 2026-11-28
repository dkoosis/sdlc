package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// cutStalledLoops files one bead in the repo at dir for each loop line of now
// (loopPrefix) whose value, the measure the loop is meant to move, has not
// moved its way since its reading 7 days before: the loop is a candidate to
// cut (R62). A loop with no week-old reading, no figure, or read over 14
// days ago (its value stood still because nothing read it) is passed over.
// It is a line for each.
func (h Health) cutStalledLoops(ctx context.Context, dir string, now, earlier []ledgerReading, start time.Time) []string {
	today := runDay(start)
	var lines []string
	for _, r := range now {
		loop, ok := strings.CutPrefix(r.name, loopPrefix)
		if !ok {
			continue
		}
		before, found := readingBefore(earlier, r.name, today, compareDays)
		a, okA := figure(before.value)
		b, okB := figure(r.value)
		read, err := time.Parse(time.DateOnly, r.read)
		if err != nil || today.Sub(read) > staleReading || !found || !okA || !okB || !sameSet(before.value, r.value) || against(r.direction, a, b) < 0 {
			continue
		}
		title := "The " + loop + " loop moves its measure in a week, or is cut"
		said := fmt.Sprintf("North Star: the %s loop's measure did not move its way in 7 days (%s to %s): ", loop, before.value, r.value)
		if h.DryRun {
			lines = append(lines, said+"not filed: dry run.")
			continue
		}
		body := fmt.Sprintf("## Goal\n\nThe %s loop is cut, or changed until the measure it is meant to move moves. Its readings line says that measure went from %s on %s to %s on %s, %s being better, so in a week the loop did not move it (R62). Cut it, or say in the close reason what change will move it and when the reading will show it.\n\nRuns: %s\n\nFound by: sdlc health, %s",
			loop, before.value, before.run.Format(time.DateOnly), r.value, today.Format(time.DateOnly), r.direction, r.source, today.Format(time.DateOnly))
		lines = append(lines, said+h.fileOnce(ctx, dir, title, body)+".")
	}
	return lines
}

// fileOnce files one task bead in the repo at dir with title and body, unless
// an open bead has the title already. It is what it did.
func (h Health) fileOnce(ctx context.Context, dir, title, body string) string {
	if !exists(filepath.Join(dir, ".beads")) {
		return "no beads to file it in"
	}
	all, err := repoBeads(ctx, dir, true)
	if err != nil {
		return "not filed: " + err.Error()
	}
	for i := range all {
		if x := &all[i]; x.Status != statusClosed && sameTitle(x.Title) == sameTitle(title) {
			return x.ID + " already open"
		}
	}
	id, err := commandIn(ctx, dir, "bd", "create", title, "-t", "task", "-p", "2", "--silent", "--description", body)
	if err != nil {
		return "not filed: " + err.Error()
	}
	return "filed " + id
}
