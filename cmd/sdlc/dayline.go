package main

import (
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// dayLineStale is how long after the last health run its readings still go
// on dk's Monday page.
const dayLineStale = 8 * 24 * time.Hour

// betDays is how long after a winner ships its live reading is checked.
const betDays = 28

// dayLine prints, when h.DayLine is a Monday, one line for each repo the last
// health run read, for dk's day page (R68): each measure better, worse, same,
// new or not read, the worst, and the tournament or bet running on it. It
// reads the ledger and the tournaments file and nothing else, and follows
// mnemd's scripts/northstar --day-line: nothing on another day, and with no
// run in the 8 days before, a line on stderr and exit 1.
func (h Health) dayLine(out, errOut io.Writer) int {
	day, err := time.Parse(time.DateOnly, h.DayLine)
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "sdlc: --day-line %q is not a date like 2026-11-30.\n", h.DayLine)
		return 2
	}
	if day.Weekday() != time.Monday {
		return 0
	}
	ledger, _ := readLedger() // a line it cannot read is health's to say
	var last time.Time
	for _, rs := range ledger {
		for _, r := range rs {
			if !r.run.After(day) && r.run.After(last) {
				last = r.run
			}
		}
	}
	switch {
	case last.IsZero():
		_, _ = fmt.Fprintln(errOut, "North Star not read: health has not run.")
		return 1
	case day.Sub(last) > dayLineStale:
		_, _ = fmt.Fprintf(errOut, "North Star not read: health last ran on %s.\n", last.Format("01-02"))
		return 1
	}
	rows, rowsErr := readTournaments()
	for _, repo := range slices.Sorted(maps.Keys(ledger)) {
		now, earlier := []ledgerReading{}, []ledgerReading{}
		for _, r := range ledger[repo] {
			switch {
			case r.run.Equal(last):
				if i := slices.IndexFunc(now, func(n ledgerReading) bool { return n.name == r.name }); i >= 0 {
					now[i] = r // a second run that day: its reading stands
				} else {
					now = append(now, r)
				}
			case r.run.Before(last):
				earlier = append(earlier, r)
			}
		}
		if len(now) == 0 {
			continue // the last run did not read it
		}
		running := "Nothing running."
		if rowsErr != nil {
			running = "Tournament not read: " + rowsErr.Error() + "."
		} else if s := runningOn(repo, rows, day); s != "" {
			running = s
		}
		_, _ = fmt.Fprintf(out, "%s North Star: %s %s\n", filepath.Base(repo), readingsSaid(now, earlier, last), running)
	}
	return 0
}

// readingsSaid is how each of the last run's readings moved since 28 days
// before, and the worst, or "every reading holds." when none is worse, new
// or not read.
func readingsSaid(now, earlier []ledgerReading, last time.Time) string {
	said, notRead, held := make([]string, len(now)), "", true
	for i, r := range now {
		move := moved(r, earlier, last)
		said[i] = r.name + " " + move
		if move == "not read" && notRead == "" {
			notRead = r.name
		}
		held = held && (move == "better" || move == "same")
	}
	if held {
		return "every reading holds."
	}
	line := strings.Join(said, ", ") + "."
	if notRead != "" {
		return line + " Worst: " + notRead + "."
	}
	if _, worst, then := worstLine(now, earlier, last); worst >= 0 {
		line += fmt.Sprintf(" Worst: %s, %s to %s.", now[worst].name, then, now[worst].value)
	}
	return line
}

// moved is r's move since its reading 28 days before the run: better, worse
// or same against its direction, new with no reading that old, not read when
// it was not read or was read over 14 days before the run.
func moved(r ledgerReading, earlier []ledgerReading, last time.Time) string {
	read, err := time.Parse(time.DateOnly, r.read)
	b, ok := figure(r.value)
	if err != nil || last.Sub(read) > staleReading || !ok {
		return "not read"
	}
	before, found := monthBefore(earlier, r.name, last)
	a, okA := figure(before.value)
	if !found || !okA {
		return "new"
	}
	switch m := against(r.direction, a, b); {
	case m > 0:
		return "worse"
	case m < 0:
		return "better"
	}
	return "same"
}

// runningOn is what runs on repo's measures on day: its open tournament, else
// the bet its newest winner carries until its live reading is checked, else "".
func runningOn(repo string, rows []tRow, day time.Time) string {
	for _, r := range slices.Backward(rows) {
		if r.repo != repo || r.state == tClosed {
			continue
		}
		switch {
		case r.state == tHeld:
			return fmt.Sprintf("Tournament: %s, held for next week's spend.", r.epic)
		case len(r.variants) == 0:
			return fmt.Sprintf("Tournament: %s, its variants being named.", r.epic)
		case r.stopped():
			return fmt.Sprintf("Tournament: %s, %d variants built, scored next run.", r.epic, len(r.variants))
		}
		return fmt.Sprintf("Tournament: %s, %d variants being built.", r.epic, len(r.variants))
	}
	for _, r := range slices.Backward(rows) {
		if r.repo != repo {
			continue
		}
		for _, v := range r.variants {
			f := strings.Fields(v.state) // "won #12 2026-11-28"
			if len(f) != 3 || f[0] != vWon {
				continue
			}
			shipped, err := time.Parse(time.DateOnly, f[2])
			if checked := shipped.AddDate(0, 0, betDays); err == nil && !day.Before(shipped) && !day.After(checked) {
				return fmt.Sprintf("Bet: %s's winner shipped %s, live reading checked %s.", r.epic, shipped.Format("01-02"), checked.Format("01-02"))
			}
			return ""
		}
	}
	return ""
}
