package main

import (
	"errors"
	"os"
	"slices"
	"strings"
	"time"
)

// silences is the bots asked to review p over overdue ago that have not,
// whatever they said there: a reply sdlc cannot read as a review is no
// review, so a hung bot does not hold p. awaits passes over each for the
// next bot in turn; nothing is written.
func silences(p pr, now time.Time) []string {
	if reviewedBy(p) != "" {
		return nil
	}
	var out []string
	for ib := range bots {
		b := &bots[ib]
		if dated, at := askedAt(p, *b); dated && now.Sub(at) >= overdue {
			out = append(out, b.name)
		}
	}
	return out
}

// recordAsk adds to asksFile that b was asked to review p at at. It appends
// one line in one write, so two sweeps' asks do not mix.
func recordAsk(p pr, b bot, at time.Time) error {
	if err := os.MkdirAll(stateDir(), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(asksFile(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(p.URL + "\t" + b.name + "\t" + at.UTC().Format(time.RFC3339) + "\n")
	return errors.Join(err, f.Close())
}

// recordedAsk is when asksFile says b was last asked to review p, or zero.
func recordedAsk(p pr, b bot) (last time.Time) {
	for _, f := range readLines(asksFile()) {
		if len(f) == 3 && f[0] == p.URL && f[1] == b.name {
			if at, err := time.Parse(time.RFC3339, f[2]); err == nil {
				last = at
			}
		}
	}
	return last
}

// benchStamp is how a bench's end is written when it is a time, not a day:
// local, so it sorts with a day, which is that day's start, and with now
// written the same way.
const benchStamp = "2006-01-02 15:04"

// overdue is how long a bot may take to review once asked before sdlc
// passes over it (silences). Cubic answers in minutes (#339 waited on a run that hung).
const overdue = 20 * time.Minute

// bench is one line of benchFile: a bot out until a day, and why, if the
// line says.
type bench struct {
	name, until, why string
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
		out = append(out, b)
	}
	return out
}

// writeBenches puts bs in benchFile.
func writeBenches(bs []bench) error {
	lines := make([][]string, 0, len(bs))
	for _, b := range bs {
		lines = append(lines, []string{b.name, b.until, strings.NewReplacer("\t", " ", "\n", " ").Replace(b.why)})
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
			n := bench{name: b.name, until: b.until(s.Body, s.At), why: firstLine(s.Body, 200)}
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
