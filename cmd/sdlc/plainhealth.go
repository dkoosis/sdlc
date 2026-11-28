package main

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// plainMeasures says a North Star measure in words dk can check against
// what he sees, without its name: each a reading as a share, filled with
// the last run's percent, which reads last week. A repo none of whose
// measures is here keeps the detailed health note.
var plainMeasures = []struct{ name, said string }{
	{"vault top-5 hit rate", "Search found the right note on %d%% of the test questions last week"},
	{"repeat correction rate", "Of your corrections to Claude last week, %d%% repeated an earlier one"},
}

// questionSet is the set word a bench reading's value carries after its
// figure: "0.819 set 3fa2c1d0" was read on question set 3fa2c1d0.
var questionSet = regexp.MustCompile(`\bset ([0-9a-f]{8})\b`)

var (
	tourStarted = regexp.MustCompile(`^North Star: tournament on .+ started, ([^:]+):(?: (\d+) variants)?`)
	tourEnded   = regexp.MustCompile(`^North Star: tournament (\S+) on .+: (the control won|\S+ won)`)
)

// plainHealth is the health note of the repo at dir in at most three short
// sentences, with no id or measure name: each plain measure the last
// weekly run read, against the run before it, and what last night's
// tournament did. It is "" when the last run read no plain measure or is
// older than healthStale; the detailed note then stands (sdlc status -v
// prints it always).
func plainHealth(dir string, now time.Time) string {
	ledger, _ := readLedger()
	rows := ledger[realDir(dir)]
	var last time.Time
	for _, r := range rows {
		if r.run.After(last) {
			last = r.run
		}
	}
	// a weekly run newer than the ledger's last row read nothing: the
	// detailed note says why, and last week's figures are not this week's
	weekly, _, _, _ := lastHealth(dir)
	if last.IsZero() || now.Sub(last) > healthStale || weekly > last.Format(time.DateOnly) {
		return ""
	}
	thisRun, earlier := splitRun(rows, last)
	var said []string
	for _, m := range plainMeasures {
		s := plainMeasure(m.said, m.name, thisRun, earlier, last)
		if s != "" {
			said = append(said, s)
		}
	}
	if len(said) == 0 {
		return ""
	}
	if s := plainNight(dir, now); s != "" {
		said = append(said, s)
	}
	return strings.Join(said, " ")
}

// sameSet is whether two readings' values may be compared: both carry the
// same set word, or either carries none. A move between two question sets
// would be the bench's, not the measure's.
func sameSet(a, b string) bool {
	x, y := questionSet.FindStringSubmatch(a), questionSet.FindStringSubmatch(b)
	return x == nil || y == nil || x[1] == y[1]
}

// plainMeasure is the sentence said for the reading of name in thisRun,
// with the last run's reading of it up to 14 days before last; "" when
// thisRun holds no figure for it read within staleReading of its run.
// Two readings on different question sets are not compared: the move
// would be the bench's, not the measure's. A reading with no set word
// compares with any.
func plainMeasure(said, name string, thisRun, earlier []ledgerReading, last time.Time) string {
	pct := func(rs []ledgerReading, from time.Time) (int, string, bool) { // its percent and value
		for _, r := range slices.Backward(rs) {
			read, err := time.Parse(time.DateOnly, r.read)
			if r.name == name && !r.run.Before(from) && err == nil && r.run.Sub(read) <= staleReading {
				if v, ok := figure(r.value); ok {
					return int(math.Round(v * 100)), r.value, true
				}
			}
		}
		return 0, "", false
	}
	now, nowValue, ok := pct(thisRun, last)
	if !ok {
		return ""
	}
	s := fmt.Sprintf(said, now)
	if then, thenValue, ok := pct(earlier, last.Add(-healthStale)); ok {
		if !sameSet(nowValue, thenValue) {
			s += "; the questions changed since the week before, so there is no comparison"
		} else {
			s += fmt.Sprintf(", %d%% the week before", then)
		}
	}
	return s + "."
}

// plainNight is what the newest nightly tournament run said of the repo
// at dir, if it ran today or yesterday: how many variants were tried
// against the control and whether one beat it, or that none could run;
// "" when it said nothing of a tournament.
func plainNight(dir string, now time.Time) string {
	_, _, night, nightly := lastHealth(dir)
	t, err := time.ParseInLocation(time.DateOnly, night, time.Local)
	if err != nil || now.Sub(t) > 48*time.Hour {
		return ""
	}
	tried := map[string]int{} // a tournament's variants beside the control, from any night
	for _, l := range readLines(healthLogFile()) {
		if len(l) == 3 && l[1] == realDir(dir) {
			if m := tourStarted.FindStringSubmatch(strings.TrimPrefix(l[2], nightlyLine)); len(m) > 2 && m[2] != "" {
				n, _ := strconv.Atoi(m[2])
				tried[m[1]] = n - 1
			}
		}
	}
	var started, ended string
	failed, running := false, false
	var n int
	for _, l := range nightly {
		if m := tourEnded.FindStringSubmatch(l); m != nil {
			n = tried[m[1]]
			switch {
			case m[2] == "the control won":
				ended = "none beat what we have"
			case strings.Contains(l, "not shipped"):
				ended = "one beat what we have but did not ship"
			default:
				ended = "one beat what we have and shipped"
			}
		} else if m := tourStarted.FindStringSubmatch(l); m != nil {
			started = m[1]
		} else if strings.HasPrefix(l, "North Star: no tournament") {
			failed = failed || !strings.HasSuffix(l, " is still running.")
			running = running || strings.HasSuffix(l, " is still running.")
		}
	}
	switch {
	case ended != "" && n > 0:
		return fmt.Sprintf("Last night %d experiments ran; %s.", n, ended)
	case ended != "":
		return "Last night's experiments ended; " + ended + "."
	case started != "" && tried[started] > 0:
		return fmt.Sprintf("Last night %d experiments started.", tried[started])
	case started != "":
		return "Last night an experiment started."
	case running:
		return "Last night's experiments were still being built."
	case failed:
		return "Last night no experiment ran; sdlc status -v says why."
	}
	return ""
}
