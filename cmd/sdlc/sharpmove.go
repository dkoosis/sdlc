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

// labelInDoubt marks a tournament's first bead that doubts its measure.
const labelInDoubt = "measure-in-doubt"

// sharpShare is how far a reading must move against its direction in a week,
// as a share of its reading a week before, before health asks dk about it
// (R69). In the ledger's week-to-week moves of 2026-10-25 to 2026-12-06,
// the moves against direction were 96%, 59% and 54%, then 22% and less: 30%
// sits in that gap, so the noise of a small figure asks nothing.
const sharpShare = 0.3

// sharpTitle is the title of the question on the repo at dir's measures.
func sharpTitle(dir string) string {
	return "Take health's recommendation on " + filepath.Base(dir) + "'s North Star measures?"
}

// monthlyTitle is the title of the monthly question health filed before
// it asked only on a sharp move: a doubt asked in one is not asked again.
func monthlyTitle(dir string) string {
	return "Do " + filepath.Base(dir) + "'s North Star readings match what you feel, and what do they miss?"
}

// askSharp files one needs-dk bead under the repo at dir's health epic when
// a reading in now moved sharpShare or more against its direction since a
// week before, or a tournament's first bead closed labelled measure-in-doubt
// since the last question (R69, R67). The bead names each, its before and
// after, and health's recommendation on it with a confidence, so dk answers
// yes or no. It files none in a repo with no beads or while an earlier one
// is open. It is the line saying what it did, or "" in a repo with no beads.
// dk's answer is the bead's close reason, and health reads none of it.
func (h Health) askSharp(ctx context.Context, dir string, start time.Time, now, earlier []ledgerReading) string {
	if !exists(filepath.Join(dir, ".beads")) {
		return ""
	}
	all, err := repoBeads(ctx, dir, true)
	if err != nil {
		return "North Star: dk not asked: " + err.Error() + "."
	}
	title, monthly := sharpTitle(dir), monthlyTitle(dir)
	open := ""
	var last time.Time
	for i := range all {
		b := &all[i]
		if b.Title != title && b.Title != monthly {
			continue
		}
		if b.Title == title && b.Status != statusClosed {
			open = b.ID
		}
		if created, _ := time.Parse(time.RFC3339Nano, b.CreatedAt); created.After(last) {
			last = created
		}
	}
	day := runDay(start)
	_, moves := rankLine(now, earlier, start)
	moves = slices.DeleteFunc(moves, func(m move) bool { return m.share < sharpShare })
	doubts := doubtsSince(all, last)
	if len(moves) == 0 && len(doubts) == 0 {
		return fmt.Sprintf("North Star: no reading moved %.0f%% or more against its direction in a week; dk not asked.", sharpShare*100)
	}
	var names []string
	for _, m := range moves {
		names = append(names, now[m.i].name)
	}
	for _, d := range doubts {
		names = append(names, d.measure)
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
	for _, d := range doubts {
		parts = append(parts, fmt.Sprintf("%s: %s's first bead doubts this measure: %s.\nRecommendation: rewrite %s so it answers that doubt. Confidence: high; checked: %s, closed labelled %s.",
			d.measure, d.epic, d.why, d.measure, d.bead, labelInDoubt))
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

// doubt is a tournament's first bead that doubts its measure.
type doubt struct{ measure, epic, bead, why string }

// doubtsSince is each first bead of a tournament in all that closed labelled
// measure-in-doubt since last (R67).
func doubtsSince(all []bead, last time.Time) []doubt {
	titles := map[string]string{}
	for i := range all {
		titles[all[i].ID] = all[i].Title
	}
	var out []doubt
	for i := range all {
		b := &all[i]
		closed, _ := time.Parse(time.RFC3339Nano, b.ClosedAt)
		measure, ok := tournamentMeasure(titles[b.Parent])
		if b.Status != statusClosed || !slices.Contains(b.Labels, labelInDoubt) || !ok || closed.Before(last) {
			continue
		}
		out = append(out, doubt{measure, b.Parent, b.ID, strings.TrimSuffix(strings.TrimSpace(b.CloseReason), ".")})
	}
	return out
}

// recommend is health's recommendation on name after a sharp move, from its
// weekly moves in earlier before day: rewrite a measure that moved
// sharpShare or more either way in at least half of them, since one week's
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
		a, _ := figure(byDay[runs[i-1]])
		b, _ := figure(byDay[runs[i]])
		if !sameSet(byDay[runs[i-1]], byDay[runs[i]]) {
			continue
		}
		n++
		if a == 0 && b != 0 || a != 0 && math.Abs(b-a)/math.Abs(a) >= sharpShare {
			big++
		}
	}
	checked := fmt.Sprintf("its %d earlier weekly moves in the readings ledger", n)
	switch {
	case n < 3:
		return fmt.Sprintf("%s stands: too few weekly readings to tell noise from a change, so read it again next week. Confidence: low; checked: %s.", name, checked)
	case big*2 >= n:
		return fmt.Sprintf("rewrite %s: it moved %.0f%% or more in %d of its %d earlier weeks, so one week's move cannot show a change; read it over more cases or a longer window. Confidence: medium; checked: %s.", name, sharpShare*100, big, n, checked)
	}
	return fmt.Sprintf("%s stands: it moved %.0f%% or more in only %d of its %d earlier weeks, so this move reads as a real change for a tournament to work on. Confidence: medium; checked: %s.", name, sharpShare*100, big, n, checked)
}

// shareSaid is how far a move went against its direction, as a share of
// its reading a week before.
func shareSaid(share float64) string {
	if math.IsInf(share, 1) {
		return "against its direction from 0"
	}
	return fmt.Sprintf("%.0f%% against its direction", share*100)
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
