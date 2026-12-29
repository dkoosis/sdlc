package main

import (
	"context"
	"fmt"
	"maps"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// sharpShare is how far a reading must move against its direction in a week,
// as a share of its reading a week before, before health asks dk about it
// (R69). In the ledger's week-to-week moves of 2026-10-25 to 2026-12-06,
// the moves against direction were 96%, 59% and 54%, then 22% and less: 30%
// sits in that gap, so the noise of a small figure asks nothing.
const sharpShare = 0.3

// sharpPoints is the least a percent or the count of dead references must also move to be sharp
// (R69), since one point off a figure near 0 is a large share of it. In the
// ledger to 2026-12-27 the replies that only confirmed (%) moved one point a
// week between 0 and 3, and lands as meant (%) moved 2; the smallest percent
// move of 30% or more that was no such noise was rework (%), 12 to 16.
const sharpPoints = 3

// sharpSaid is what counts as a sharp move, in the words dk reads.
var sharpSaid = fmt.Sprintf("%.0f%% or more (and by at least %d, for a percent or dead references)", sharpShare*100, sharpPoints)

// isSharp is whether name's move from before to after, either way, is large
// enough to mean something: sharpShare of before or more and, for a percent
// or the dead references, sharpPoints or more. Any move off 0 passes the
// share. No other whole number counts as one, since a repo may write a share
// of 0 to 1 as a bare 1 or 0, and that move is the largest it can make.
func isSharp(name, before, after string) bool {
	a, _ := figure(before)
	b, _ := figure(after)
	by := math.Abs(b - a)
	points := name == documentsReading || strings.Contains(name+before+after, "%")
	if points && by < sharpPoints-1e-9 { // 4.1 less 1.1 is a hair under 3
		return false
	}
	return by/math.Abs(a) >= sharpShare // off 0 it is +Inf, and 0 to 0 is NaN, never sharp
}

// sharpTitle is the title of the question on the repo at dir's measures.
func sharpTitle(dir string) string {
	return "Take health's recommendation on " + filepath.Base(dir) + "'s North Star measures?"
}

// askSharp files one needs-dk bead under the repo at dir's health epic when
// a reading in now moved sharply (isSharp) against its direction since a
// week before (R69). The bead names each, its before and
// after, and health's recommendation on it with a confidence, so dk answers
// yes or no. It files none in a repo with no beads or while an earlier one
// is open. It is the line saying what it did, or "" in a repo with no beads.
// dk's answer is the bead's close reason, and health reads none of it.
func (h Health) askSharp(ctx context.Context, dir string, start time.Time, now, earlier []ledgerReading) string {
	if !exists(filepath.Join(dir, ".beads")) {
		return ""
	}
	openBeads, err := repoBeads(ctx, dir, false)
	if err != nil {
		return "North Star: dk not asked: " + err.Error() + "."
	}
	title := sharpTitle(dir)
	open := ""
	for i := range openBeads {
		if b := &openBeads[i]; b.Title == title {
			open = b.ID
		}
	}
	day := runDay(start)
	_, moves := rankLine(now, earlier, start)
	moves = slices.DeleteFunc(moves, func(m move) bool { return !isSharp(now[m.i].name, m.then, now[m.i].value) })
	if len(moves) == 0 {
		return "North Star: no reading moved " + sharpSaid + " against its direction in a week; dk not asked."
	}
	var names []string
	for _, m := range moves {
		names = append(names, now[m.i].name)
	}
	said := strings.Join(names, ", ")
	switch {
	case open != "":
		return "North Star: dk not asked again about " + said + " while " + open + " is open."
	case h.DryRun:
		return "North Star: would ask dk about " + said + ", with health's recommendation."
	}
	var parts []string
	for _, m := range moves {
		r := now[m.i]
		before, _ := readingBefore(earlier, r.name, day, compareDays)
		parts = append(parts, fmt.Sprintf("%s: %s on %s to %s on %s, %s.\nRecommendation: %s",
			r.name, before.value, before.read, r.value, r.read, shareSaid(m.share), recommend(r.name, earlier, day)))
	}
	body := "## Goal\n\ndk takes or declines health's recommendation on each North Star measure below: yes or no, as this bead's close reason (R69).\n\n" +
		strings.Join(parts, "\n\n") + "\n\nAsked by: sdlc health, " + day.Format(time.DateOnly)
	epic, _, _, err := healthEpicIn(ctx, dir)
	if err != nil {
		return "North Star: dk not asked: " + err.Error() + "."
	}
	id, err := commandIn(ctx, dir, "bd", "create", title, "--parent", epic, "-t", "task", "-p", "2", "--silent", "--labels", "needs-dk",
		"--description", body, "--acceptance", "dk answers yes or no in the close reason.")
	if err != nil {
		return "North Star: dk not asked: " + err.Error() + "."
	}
	return "North Star: asked dk about " + said + ", with health's recommendation: " + id + "."
}

// recommend is health's recommendation on name after a sharp move, from its
// weekly moves in earlier before day: rewrite a measure that moved
// sharply (isSharp) either way in at least half of them, since one week's
// move cannot show a change in it; else it stands, with low confidence on
// fewer than three moves.
func recommend(name string, earlier []ledgerReading, day time.Time) string {
	byDay := map[time.Time]string{}
	for _, r := range earlier {
		if _, ok := figure(r.value); ok && r.name == name && r.run.Before(day) {
			byDay[r.run] = r.value
		}
	}
	runs := slices.SortedFunc(maps.Keys(byDay), time.Time.Compare)
	n, big := 0, 0
	for i := 1; i < len(runs); i++ {
		if !sameSet(byDay[runs[i-1]], byDay[runs[i]]) {
			continue
		}
		n++
		if isSharp(name, byDay[runs[i-1]], byDay[runs[i]]) {
			big++
		}
	}
	checked := fmt.Sprintf("its %d earlier weekly moves in the readings ledger", n)
	switch {
	case n < 3:
		return fmt.Sprintf("%s stands: too few weekly readings to tell noise from a change, so read it again next week. Confidence: low; checked: %s.", name, checked)
	case big*2 >= n:
		return fmt.Sprintf("rewrite %s: it moved %s in %d of its %d earlier weeks, so one week's move cannot show a change; read it over more cases or a longer window. Confidence: medium; checked: %s.", name, sharpSaid, big, n, checked)
	}
	return fmt.Sprintf("%s stands: it moved %s in only %d of its %d earlier weeks, so this move reads as a real change. Confidence: medium; checked: %s.", name, sharpSaid, big, n, checked)
}

// shareSaid is how far a move went against its direction, as a share of
// its reading a week before.
func shareSaid(share float64) string {
	if math.IsInf(share, 1) {
		return "against its direction from 0"
	}
	return fmt.Sprintf("%.0f%% against its direction", share*100)
}
