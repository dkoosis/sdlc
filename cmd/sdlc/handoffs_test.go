package main

import (
	"testing"
	"time"
)

// followed scores each handoff by what the next session did with the step
// its next: named: a named bead closed or a named PR merged inside the
// window is taken; nothing named is not scored. PRs read as "#N" or
// "PRs 54, 52 and 53"; a bead as its whole id or its short one.
func TestFollowed(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 10, d, 12, 0, 0, 0, time.UTC) }
	at := func(d int) string { return day(d).Format(time.RFC3339) }
	byID := map[string]bead{
		"sdlc-vsq.1": {ID: "sdlc-vsq.1", ClosedAt: at(2)},
		"sdlc-vsq.2": {ID: "sdlc-vsq.2", UpdatedAt: at(9)},
	}
	prs := []pr{{Number: 50, MergedAt: day(4)}, {Number: 54, MergedAt: day(6)}}
	hs := []handoff{
		{day(1), "start vsq.1; then sdlc-vsq.2"},
		{day(3), "dk merges PR 50"},
		{day(5), "dk merges PRs 54, 52 and 53; then #99"},
		{day(7), "dk merges #50"},
		{day(8), "dk picks the next epic"},
	}
	want := "10-01 next: start vsq.1; then sdlc-vsq.2: taken\n" +
		"10-03 next: dk merges PR 50: taken\n" +
		"10-05 next: dk merges PRs 54, 52 and 53; then #99: taken\n" +
		"10-07 next: dk merges #50: not taken\n" +
		"10-08 next: dk picks the next epic: no step named\n" +
		"proposed step taken: 3 of 4 scored, 1 named no step\n"
	if got := followed(hs, byID, prs, day(10)); got != want {
		t.Errorf("followed =\n%s\nwant\n%s", got, want)
	}
}
