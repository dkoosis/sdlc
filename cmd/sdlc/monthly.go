package main

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// labelInDoubt marks a tournament's first bead that doubts its measure.
const labelInDoubt = "measure-in-doubt"

// The two lines that close the monthly question (R69).
const (
	askRewrite = "Name a measure to rewrite or cut, or say they match."
	askMissed  = "What would be worth doing that no measure sees?"
)

// monthlyTitle is the title of the monthly question in the repo at dir.
func monthlyTitle(dir string) string {
	return "Do " + filepath.Base(dir) + "'s North Star readings match what you feel, and what do they miss?"
}

// askMonthly files, on the first run of a calendar month, one needs-dk bead
// under the repo at dir's health epic asking dk whether its readings now
// match what he feels and what no measure sees (R69). It files none in a
// repo with no beads, while an earlier question is open, or in a month that
// already has one, open or closed. It is a line saying what it did, or ""
// when it had nothing to do. dk's answer is the bead's close reason, and
// health reads none of it.
func (h Health) askMonthly(ctx context.Context, dir string, start time.Time, now, earlier []ledgerReading) string {
	if !exists(filepath.Join(dir, ".beads")) {
		return ""
	}
	today := start
	if h.Today != "" {
		t, err := time.ParseInLocation(time.DateOnly, h.Today, time.Local)
		if err != nil {
			return fmt.Sprintf("North Star: dk not asked: --today %q is not a date.", h.Today)
		}
		today = t
	}
	all, err := repoBeads(ctx, dir, true)
	if err != nil {
		return "North Star: dk not asked: " + err.Error() + "."
	}
	title := monthlyTitle(dir)
	var last time.Time
	for i := range all {
		b := &all[i]
		if b.Title != title {
			continue
		}
		created, _ := time.Parse(time.RFC3339Nano, b.CreatedAt)
		if b.Status != statusClosed || sameMonth(created.Local(), today) {
			return ""
		}
		if created.After(last) {
			last = created
		}
	}
	if h.DryRun {
		return "North Star: would ask dk whether its readings match what he feels."
	}
	body := monthlyBody(all, now, earlier, runDay(start), last)
	epic, _, _, err := healthEpicIn(ctx, dir)
	if err != nil {
		return "North Star: dk not asked: " + err.Error() + "."
	}
	id, err := commandIn(ctx, dir, "bd", "create", title, "--parent", epic, "-t", "task", "-p", "2", "--silent", "--labels", "needs-dk",
		"--description", body, "--acceptance", "dk answers in the close reason.")
	if err != nil {
		return "North Star: dk not asked: " + err.Error() + "."
	}
	return "North Star: asked dk whether its readings match what he feels: " + id + "."
}

// sameMonth reports whether a and b fall in one calendar month.
func sameMonth(a, b time.Time) bool { return a.Year() == b.Year() && a.Month() == b.Month() }

// monthlyBody is the question's body: a line for each reading in now beside
// its value a week before, then each not read, then each measure a
// tournament's first bead closed since the last question doubted, then the
// two closing lines.
func monthlyBody(all []bead, now, earlier []ledgerReading, day, last time.Time) string {
	var read, unread, doubted []string
	for _, r := range now {
		if strings.HasPrefix(r.value, "not read") {
			unread = append(unread, r.name+": "+strings.TrimSuffix(r.value, ".")+".")
			continue
		}
		if read, _ := time.Parse(time.DateOnly, r.read); day.Sub(read) > staleReading { // as worstLine reads it (R62)
			unread = append(unread, r.name+": not read: last read "+r.read+".")
			continue
		}
		line := r.name + ": " + r.value
		before, ok := readingBefore(earlier, r.name, day, compareDays)
		a, okA := figure(before.value)
		b, okB := figure(r.value)
		switch {
		case !ok:
			line += ", no reading a week ago."
		case !okA || !okB:
			line += ", was " + before.value + " a week ago."
		case !sameSet(before.value, r.value):
			line += ", was " + before.value + " a week ago, on other questions."
		default:
			line += ", was " + before.value + " a week ago (" + movedSaid(against(r.direction, a, b)) + ")."
		}
		read = append(read, line)
	}
	titles := map[string]string{}
	for i := range all {
		titles[all[i].ID] = all[i].Title
	}
	for i := range all {
		b := &all[i]
		closed, _ := time.Parse(time.RFC3339Nano, b.ClosedAt)
		measure, ok := tournamentMeasure(titles[b.Parent])
		if b.Status != statusClosed || !slices.Contains(b.Labels, labelInDoubt) || !ok || closed.Before(last) {
			continue
		}
		doubted = append(doubted, fmt.Sprintf("%s: %s's first bead doubts this measure: %s.", measure, b.Parent, strings.TrimSuffix(strings.TrimSpace(b.CloseReason), ".")))
	}
	lines := slices.Concat(read, unread, doubted, []string{"", askRewrite, askMissed})
	return "## Goal\n\ndk says whether these North Star readings match what he feels, and what would be worth doing that no measure sees. His answer is this bead's close reason (R69).\n\n" +
		strings.Join(lines, "\n") + "\n\nAsked by: sdlc health, " + day.Format(time.DateOnly)
}

// movedSaid is a move against a measure's direction, as dk reads it.
func movedSaid(move float64) string {
	switch {
	case move > 0:
		return "moving against its direction"
	case move < 0:
		return "moving its way"
	}
	return "unchanged"
}

// tournamentMeasure is the measure a tournament epic's title names,
// "Tournament: offer precision moves up", false for another title.
func tournamentMeasure(title string) (string, bool) {
	rest, ok := strings.CutPrefix(title, "Tournament: ")
	i := strings.LastIndex(rest, " moves ")
	if !ok || i < 0 {
		return "", false
	}
	return rest[:i], true
}
