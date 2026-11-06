package main

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// silences is a bench for each bot asked to review p over
// overdue ago that has not, whatever it said there: a reply sdlc cannot
// read as a review is no review, so a new wording is not waited on for
// good. Each lasts silentBench past overdue, counted from the ask, so
// reading the PR again does not stretch it, and only an ask under a day old
// benches, so an old PR still open does not bench its bots again; its why
// names the PR and quotes what the bot last said there.
func silences(p pr, now time.Time) []bench {
	if reviewedBy(p) != "" {
		return nil
	}
	var out []bench
	for ib := range bots {
		b := &bots[ib]
		dated, at := askedAt(p, *b)
		if since := now.Sub(at); !dated || since < overdue || since >= 24*time.Hour {
			continue
		}
		why := "has not reviewed " + p.name() + " since it was asked on " + at.Local().Format("Jan 2 at 15:04")
		var last *say
		for _, c := range slices.Concat(p.Comments, p.Reviews) {
			if c.Author.Login == b.login && !c.At.Before(at) && (last == nil || !c.At.Before(last.At)) {
				last = &c
			}
		}
		if last != nil {
			why += fmt.Sprintf("; it said %q", firstLine(uncommented(last.Body), 100))
		}
		out = append(out, bench{name: b.name, until: at.Add(overdue + silentFor).Local().Format(benchStamp), why: why, kind: silentBench})
	}
	return out
}

// silentFor is how long a bot silent past overdue stays benched (dk,
// 2026-10-25: a hung run is not a day's outage).
const silentFor = 4 * time.Hour

// The kinds of bench, what sdlc does with one turns on: a bot's own limit
// notice (benchNotices), its silence on a PR (silences), its vendor's
// quota check, or an unpaid plan the check found (checkQuotas).
const (
	limitBench  = "limit"
	silentBench = "silent"
	quotaBench  = "quota"
	unpaidBench = "unpaid"
)

// oldKind is the kind of a bench written before benchFile had one, by its
// why as sdlc read it then.
func oldKind(name, why string) string {
	switch {
	case strings.HasPrefix(why, "has not reviewed "):
		return silentBench
	case page(name) != "" && strings.Contains(why, page(name)):
		return unpaidBench
	}
	return limitBench
}

// benchStamp is how a bench's end is written when it is a time, not a day:
// local, so it sorts with a day, which is that day's start, and with now
// written the same way.
const benchStamp = "2006-01-02 15:04"

// benchSilences writes silences' benches for p that hold past today and
// is those it wrote, as benchNotices does for limit notices.
func benchSilences(p pr, now time.Time) []bench {
	var out []bench
	for _, n := range silences(p, now) {
		if n.until > now.Local().Format(benchStamp) && writeBench(n) {
			out = append(out, n)
		}
	}
	return out
}

// overdue is how long a bot may take to review once asked before sdlc
// benches it (silences). Cubic answers in minutes (dk,
// 2026-10-25: #339 waited on a run that hung).
const overdue = 20 * time.Minute

// bench is one line of benchFile: a bot out until a day, why, if the line
// says, and its kind.
type bench struct {
	name, until, why, kind string
}

// String is the bench as a PR comment names it: "cubic benched until
// 2026-10-23 (monthly limit)".
func (b bench) String() string {
	s := b.name + " benched until " + b.until
	if b.why != "" {
		s += " (" + b.why + ")"
	}
	return s
}

// benches is the bots benched past now, in the file's order. No file, no one.
func benches(now time.Time) []bench {
	var out []bench
	for _, b := range readBenches() {
		if b.until > now.Local().Format(benchStamp) {
			out = append(out, b)
		}
	}
	return out
}

// readBenches is every line of benchFile, ended or not.
func readBenches() []bench {
	var out []bench
	for _, f := range readLines(benchFile()) {
		if len(f) < 2 {
			continue
		}
		b := bench{name: f[0], until: f[1]}
		if len(f) > 2 {
			b.why = f[2]
		}
		b.kind = oldKind(b.name, b.why)
		if len(f) > 3 {
			b.kind = f[3]
		}
		out = append(out, b)
	}
	return out
}

// writeBenches puts bs in benchFile.
func writeBenches(bs []bench) error {
	lines := make([][]string, 0, len(bs))
	for _, b := range bs {
		lines = append(lines, []string{b.name, b.until, strings.NewReplacer("\t", " ", "\n", " ").Replace(b.why), b.kind})
	}
	return writeLines(benchFile(), lines)
}

// benched is the reviewers benched past today, by name.
func benched(now time.Time) map[string]bool {
	out := map[string]bool{}
	for _, b := range benches(now) {
		out[b.name] = true
	}
	return out
}

// benchNotices benches each bot whose own comment or review
// on p is its limit notice, until the day the notice gives (bot.until), with
// the notice's first line as why, and is the benches it wrote. Anyone else
// quoting a notice benches no one, and a notice whose day has come is
// passed by.
func benchNotices(p pr, now time.Time) []bench {
	var out []bench
	for _, s := range append(slices.Clone(p.Comments), p.Reviews...) {
		for ib := range bots {
			b := &bots[ib]
			if b.limit == nil || s.Author.Login != b.login || !b.limit.MatchString(s.Body) {
				continue
			}
			n := bench{name: b.name, until: b.until(s.Body, s.At), why: firstLine(s.Body, 200), kind: limitBench}
			if n.until > now.Local().Format(benchStamp) && writeBench(n) {
				out = append(out, n)
			}
		}
	}
	return out
}

// writeBench puts n in benchFile in place of its bot's line, unless that
// line holds n's day or a later one, so a bench is never shortened, and is
// whether it did.
func writeBench(n bench) bool {
	var bs []bench
	for _, b := range readBenches() {
		if b.name == n.name && b.until >= n.until {
			return false
		}
		if b.name != n.name {
			bs = append(bs, b)
		}
	}
	return writeBenches(append(bs, n)) == nil
}

// liftBench drops name's bench from benchFile, unless it is a silence,
// which the bot's quota says nothing about.
func liftBench(name string) {
	_ = writeBenches(slices.DeleteFunc(readBenches(), func(b bench) bool { return b.name == name && b.kind != silentBench }))
}
