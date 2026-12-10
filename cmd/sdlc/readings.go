package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// readingsLedger holds every repo's North Star readings, one a line, as each
// health run read them: "<run date><TAB><repo><TAB>" and the seven fields
// make northstar-readings prints (R62).
func readingsLedger() string { return filepath.Join(stateDir(), "health", "readings.tsv") }

// readingFields is how many fields make northstar-readings prints a line.
const readingFields = 7

// dirDown is the direction of a measure that should fall.
const dirDown = "down"

// dirFlat is the direction of a guardrail, a measure that should hold.
const dirFlat = "flat"

// ledgerFields is how many fields a ledger line holds: the run's date, the
// repo, and a reading's seven.
const ledgerFields = 2 + readingFields

// staleReading is how old a reading's date may be and still count as read.
const staleReading = 14 * 24 * time.Hour

// ledgerReading is one reading of a repo's measure on a run's date.
type ledgerReading struct {
	run                                  time.Time
	name, value, direction, read, source string
}

// northStar runs make northstar-readings in each repo that has it, keeps its
// readings in the ledger unless dry, and says the repo's worst measure. With
// --tournaments it reads only the repos named, keeps no reading, since the
// ledger's rows are a week apart (R62), and runs the tournament step alone.
func (h Health) northStar(ctx context.Context, out io.Writer, start time.Time) {
	repos, _ := h.repos()
	nightly := len(h.Tournaments) > 0
	if nightly {
		repos = h.Tournaments
	}
	ledger, bad := readLedger()
	for _, dir := range repos {
		if nightly {
			_, _ = h.fetch(ctx, dir) // a tournament starts from origin/main
		}
		line, worse, cands, now := h.repoNorthStar(ctx, dir, start, ledger, bad)
		if nightly {
			if lines := h.tournament(ctx, dir, cands, start); lines != "" {
				for line := range strings.SplitSeq(lines, "\n") {
					h.say(out, start, dir, line)
				}
			} else if !hasReadings(dir) || len(now) == 0 {
				h.say(out, start, dir, line) // why it has no readings
			}
			continue
		}
		unbenched := unbenchedWorst(worse)
		h.say(out, start, dir, line)
		if len(now) > 0 {
			for _, said := range progressLines(ctx, dir, now, ledger[realDir(dir)], start) {
				h.say(out, start, dir, said)
			}
		}
		if hasReadings(dir) {
			for _, said := range h.bets(ctx, dir, now, ledger[realDir(dir)], start) {
				h.say(out, start, dir, said)
			}
		}
		for _, said := range h.closeWon(ctx, dir) {
			h.say(out, start, dir, said)
		}
		for _, said := range h.cutStalledLoops(ctx, dir, now, ledger[realDir(dir)], start) {
			h.say(out, start, dir, said)
		}
		if now := measuresOf(now); len(now) > 0 {
			if asked := h.askSharp(ctx, dir, start, now, ledger[realDir(dir)]); asked != "" {
				h.say(out, start, dir, asked)
			}
		}
		for _, said := range h.testBenches(ctx, dir, unbenched, start) {
			h.say(out, start, dir, said)
		}
		if lines := h.tournament(ctx, dir, cands, start); lines != "" {
			for line := range strings.SplitSeq(lines, "\n") {
				h.say(out, start, dir, line)
			}
		}
	}
	if !nightly && !h.DryRun {
		h.keepDue(ctx, repos, start)
	}
}

// dueReading is the leading reading of the bets and stalled beads past due
// in every repo (sdlc status --due --count), kept under sdlc's own repo.
const dueReading = leadPrefix + "bets and stalled beads past due"

// keepDue appends the count of bets and stalled beads past due in every repo
// to the ledger, under sdlc's own repo among repos, or "not read: <why>"
// when a repo's beads could not be read, so the count is not whole. It says
// nothing: the reading is for the epic's target, read week by week.
func (h Health) keepDue(ctx context.Context, repos []string, start time.Time) {
	var self string
	for _, dir := range repos {
		if filepath.Base(dir) == "sdlc" {
			self = dir
			break
		}
	}
	if self == "" {
		return
	}
	all, notes := dueIn(ctx, h.Root, start)
	value := strconv.Itoa(pastDue(all))
	if len(notes) > 0 {
		value = "not read: " + strings.ReplaceAll(strings.Join(notes, "; "), "\t", " ") // a tab would split the row
	}
	day := start.Format(time.DateOnly)
	_ = appendLedger([][]string{{day, realDir(self), dueReading, value, dirDown, day, "bd", "sdlc status --due --count", ""}}) // unsaid, as the bead asks: a row not written shows as a week missing
}

// worstReading is a repo's worst measure that moved against its direction:
// the seven fields make northstar-readings printed for it, and its value 28
// days before.
type worstReading struct {
	fields []string
	then   string
}

// tournamentMeasures is each measure of now a tournament may run on: one read, with a
// figure and a test bench not marked broken, not a guardrail, whether or not it moved
// against its direction. Those that moved come first, the worst first, then
// the rest in the target's order, each with its value 7 days before, ""
// with none.
func tournamentMeasures(now []ledgerReading, printed [][]string, moves []move, earlier []ledgerReading, start time.Time) []worstReading {
	today := runDay(start)
	var out []worstReading
	add := func(i int, then string) {
		if w := (worstReading{printed[i], then}); w.benched() && !w.guardrail() {
			out = append(out, w)
		}
	}
	moved := map[int]bool{}
	for _, m := range moves {
		moved[m.i] = true
		add(m.i, m.then)
	}
	for i, r := range now {
		_, ok := figure(r.value)
		read, _ := time.Parse(time.DateOnly, r.read)
		if moved[i] || !isMeasure(r.name) || !ok || today.Sub(read) > staleReading {
			continue
		}
		before, _ := readingBefore(earlier, r.name, today, compareDays)
		add(i, before.value)
	}
	return out
}

// repoNorthStar reads the repo at dir's North Star, appends its readings to
// the ledger unless dry or run with --tournaments, and is its line, the
// measures that moved against their direction, the worst first, each
// measure a tournament may run on (tournamentMeasures), and the readings it took. A
// reading it cannot take appends nothing.
func (h Health) repoNorthStar(ctx context.Context, dir string, start time.Time, ledger map[string][]ledgerReading, bad map[string]int) (string, []worstReading, []worstReading, []ledgerReading) {
	if !hasReadings(dir) {
		return "North Star not read: no make northstar-readings.", nil, nil, nil
	}
	repo := realDir(dir)
	if n, ok := bad[repo]; ok {
		return fmt.Sprintf("North Star not read: line %d of %s cannot be read.", n, readingsLedger()), nil, nil, nil
	}
	if n, ok := bad[""]; ok {
		return fmt.Sprintf("North Star not read: line %d of %s cannot be read.", n, readingsLedger()), nil, nil, nil
	}
	printed, why := h.readingsOf(ctx, dir)
	if why == "" && failedReading(printed) { // a source that did not answer gets one more try (sdlc-0ldn)
		if again, whyAgain := h.readingsOf(ctx, dir); whyAgain == "" {
			printed = again
		} // a second run that fails keeps the first's readings, its failure named
	}
	if why != "" {
		return why, nil, nil, nil
	}
	day := start.Format(time.DateOnly)
	var rows [][]string
	var now []ledgerReading
	printedRows := [][]string{}
	for line := range strings.SplitSeq(printed, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != readingFields {
			return fmt.Sprintf("North Star not read: make northstar-readings printed a line of %d fields, not %d.", len(f), readingFields), nil, nil, nil
		}
		if _, err := time.Parse(time.DateOnly, f[3]); err != nil {
			return fmt.Sprintf("North Star not read: make northstar-readings printed a date it cannot read, %q.", f[3]), nil, nil, nil
		}
		rows = append(rows, append([]string{day, repo}, f...))
		now = append(now, ledgerReading{runDay(start), f[0], f[1], f[2], f[3], f[4]})
		printedRows = append(printedRows, f)
	}
	if len(now) == 0 {
		return "North Star not read: make northstar-readings printed no reading.", nil, nil, nil
	}
	if !h.DryRun && len(h.Tournaments) == 0 {
		if err := appendLedger(rows); err != nil {
			return "North Star not read: the ledger was not written: " + err.Error() + ".", nil, nil, nil
		}
	}
	line, moves := rankLine(now, ledger[repo], start)
	worse := make([]worstReading, 0, len(moves))
	for _, m := range moves {
		worse = append(worse, worstReading{printedRows[m.i], m.then})
	}
	return line, worse, tournamentMeasures(now, printedRows, moves, ledger[repo], start), now
}

// readingsOf is what make northstar-readings prints in the repo at dir, or
// the North Star line saying why it printed nothing.
func (h Health) readingsOf(ctx context.Context, dir string) (printed, why string) {
	run, cancel := context.WithTimeout(ctx, h.ReadingsTimeout)
	defer cancel()
	cmd := exec.CommandContext(run, "make", "-s", "northstar-readings")
	cmd.Dir, cmd.WaitDelay = dir, time.Second
	raw, err := cmd.Output() // not trimmed: a line's last field may be empty
	if errors.Is(run.Err(), context.DeadlineExceeded) {
		return "", fmt.Sprintf("North Star not read: make northstar-readings ran past %s.", h.ReadingsTimeout)
	}
	if err != nil {
		return "", "North Star not read: make northstar-readings failed: " + exitWhy(err) + "."
	}
	return string(raw), ""
}

// failedReading is whether a line of printed is a reading not read because
// its source failed, its why holding a job failure mark ("trixi did not
// answer in 3 s"), as against one with no data yet ("no bet settled yet"),
// which is no failure.
func failedReading(printed string) bool {
	for line := range strings.SplitSeq(printed, "\n") {
		f := strings.Split(line, "\t")
		if len(f) < 2 {
			continue
		}
		if why, ok := strings.CutPrefix(f[1], "not read: "); ok && slices.ContainsFunc(jobFailMarks, func(m string) bool { return strings.Contains(why, m) }) {
			return true
		}
	}
	return false
}

// benched is whether w's reading names a test bench not marked broken.
func (w worstReading) benched() bool {
	bench := strings.TrimSpace(w.fields[6])
	return bench != "" && !strings.HasPrefix(bench, "broken")
}

// guardrail is whether w's measure is held flat, a guardrail: no tournament
// or test bench moves it, as it has no better way to go.
func (w worstReading) guardrail() bool { return w.fields[2] == dirFlat }

// unbenchedWorst is the measures of worse, guardrails aside, from the worst down to the
// first whose reading names a test bench (R63): a worse measure with no bench
// gets one built and stops no tournament on the others. When none has a
// bench, it is every one of worse.
func unbenchedWorst(worse []worstReading) []worstReading {
	worse = slices.DeleteFunc(slices.Clone(worse), worstReading.guardrail)
	for i := range worse {
		if worse[i].benched() {
			return worse[:i+1]
		}
	}
	return worse
}

// worstLine is the line naming the worst of the readings now, against the
// repo's earlier ones: the one that moved furthest against its direction since
// its reading 7 days before, as a share of that reading, with its weekly
// swing. A reading not read or read over 14 days ago is named first and
// ranked with none, so one measure with no reader stops no work on the
// others. Loop and leading lines (isMeasure) are no measures and are passed
// over. It is also the index in now of the one that moved, -1 when none did,
// and its value then.
func worstLine(now, earlier []ledgerReading, start time.Time) (string, int, string) {
	line, moves := rankLine(now, earlier, start)
	if len(moves) == 0 {
		return line, -1, ""
	}
	return line, moves[0].i, moves[0].then
}

// move is a reading in now that moved against its direction: its index, its
// value 7 days before and how far it moved as a share of that value.
type move struct {
	i     int
	then  string
	share float64
}

// rankLine is worstLine's line and every reading that moved against its
// direction, the worst first.
func rankLine(now, earlier []ledgerReading, start time.Time) (string, []move) {
	today := runDay(start)
	var unread []string
	var moves []move
	right, compared := 0, 0
	for i, r := range now {
		if !isMeasure(r.name) {
			continue
		}
		if why, ok := strings.CutPrefix(r.value, "not read: "); ok {
			unread = append(unread, fmt.Sprintf("%s (%s)", r.name, strings.TrimSuffix(why, ".")))
			continue
		}
		if read, _ := time.Parse(time.DateOnly, r.read); today.Sub(read) > staleReading {
			unread = append(unread, fmt.Sprintf("%s (last read %s)", r.name, r.read))
			continue
		}
		before, ok := readingBefore(earlier, r.name, today, compareDays)
		if !ok {
			continue
		}
		a, okA := figure(before.value)
		b, okB := figure(r.value)
		if !okA || !okB || !sameSet(before.value, r.value) {
			continue
		}
		compared++
		by := against(r.direction, a, b)
		if by <= 0 {
			right++
			continue
		}
		share := math.Inf(1)
		if a != 0 {
			share = by / math.Abs(a)
		}
		moves = append(moves, move{i, before.value, share})
	}
	slices.SortStableFunc(moves, func(a, b move) int { return cmp.Compare(b.share, a.share) })
	prefix := "North Star: "
	if len(unread) > 0 {
		prefix += "not read: " + strings.Join(unread, ", ") + "; "
	}
	if compared == 0 {
		return prefix + "no reading from 7 days before to compare with yet.", nil
	}
	if len(moves) == 0 {
		if len(unread) > 0 {
			return prefix + "every other reading holds.", nil
		}
		return everyHolds, nil
	}
	r := now[moves[0].i]
	return fmt.Sprintf("%s%d of %d readings moving the right way; worst: %s, %s to %s; weekly swing %s.", prefix, right, compared, r.name, moves[0].then, r.value, swing(earlier, r.name, r.direction)), moves
}

// Lines of make northstar-readings that are no measure (R61): a loop, whose
// value is that of the measure it is meant to move, and a leading reading.
const (
	loopPrefix = "loop: "
	leadPrefix = "lead: "
)

// isMeasure is whether a readings line named name is a North Star measure.
func isMeasure(name string) bool {
	return !strings.HasPrefix(name, loopPrefix) && !strings.HasPrefix(name, leadPrefix)
}

// measuresOf is the readings in rs that are measures.
func measuresOf(rs []ledgerReading) []ledgerReading {
	return slices.DeleteFunc(slices.Clone(rs), func(r ledgerReading) bool { return !isMeasure(r.name) })
}

// everyHolds is worstLine's line when no reading moved against its direction.
const everyHolds = "North Star: every reading holds."

// lastReadings is what the last health run that read a repo found (repoStar):
// no readings and no target to read them, every reading holding, or the
// worst measure with its reading 7 days before and now. The zero value is
// none of these.
type lastReadings struct {
	none, held       bool
	worst, then, now string
}

// repoStar is the repo at dir's North Star as the last health run that read
// it found, from the readings ledger alone: the banner runs no target.
func repoStar(dir string) lastReadings {
	ledger, _ := readLedger() // a line it cannot read is health's to say
	rows := ledger[realDir(dir)]
	if len(rows) == 0 {
		return lastReadings{none: !hasReadings(dir)} // with the target, health has yet to read it
	}
	var last time.Time
	for _, r := range rows {
		if r.run.After(last) {
			last = r.run
		}
	}
	now, earlier := splitRun(rows, last)
	line, worst, then := worstLine(now, earlier, last)
	if worst >= 0 {
		return lastReadings{worst: now[worst].name, then: then, now: now[worst].value}
	}
	return lastReadings{held: line == everyHolds}
}

// hasReadings is whether the repo at dir's Makefile has make northstar-readings.
func hasReadings(dir string) bool {
	mk, err := os.ReadFile(filepath.Join(dir, "Makefile"))
	return err == nil && regexp.MustCompile(`(?m)^northstar-readings:`).Match(mk)
}

// splitRun is rows' readings on the run of day last, a second reading of a
// measure that day standing, and those from runs before it.
func splitRun(rows []ledgerReading, last time.Time) (now, earlier []ledgerReading) {
	now, earlier = []ledgerReading{}, []ledgerReading{}
	for _, r := range rows {
		switch {
		case r.run.Equal(last):
			if i := slices.IndexFunc(now, func(n ledgerReading) bool { return n.name == r.name }); i >= 0 {
				now[i] = r
			} else {
				now = append(now, r)
			}
		case r.run.Before(last):
			earlier = append(earlier, r)
		}
	}
	return now, earlier
}

// runDay is the run's date, as the ledger keeps it.
func runDay(start time.Time) time.Time {
	day, _ := time.Parse(time.DateOnly, start.Format(time.DateOnly))
	return day
}

// compareDays is how far back a reading is compared (R62): the ledger gets
// a row a week, so a week back is the shortest window that holds two readings.
const compareDays = 7

// readingBefore is the newest of earlier's readings of name days-1 to days+6
// days before day: one ledger row back, since it gets one a week. Rows are
// dated by the day they ran, so a run the Mac slept through until Monday is
// still the week before the next Sunday's, not two weeks before.
func readingBefore(earlier []ledgerReading, name string, day time.Time, days int) (ledgerReading, bool) {
	var found ledgerReading
	ok := false
	from, to := time.Duration(days-1)*24*time.Hour, time.Duration(days+6)*24*time.Hour
	for _, r := range earlier {
		if age := day.Sub(r.run); r.name == name && age >= from && age <= to && (!ok || r.run.After(found.run)) {
			found, ok = r, true
		}
	}
	return found, ok
}

// against is how far a reading moved against direction from a to b, 0 or
// less when it did not: flat counts a move either way.
func against(direction string, a, b float64) float64 {
	switch direction {
	case "up":
		return a - b
	case dirDown:
		return b - a
	}
	return math.Abs(b - a)
}

// swing is name's largest week-to-week move against direction over earlier,
// one reading a run date; unknown with fewer than four.
func swing(earlier []ledgerReading, name, direction string) string {
	byDay := map[time.Time]float64{}
	for _, r := range earlier {
		if v, ok := figure(r.value); ok && r.name == name {
			byDay[r.run] = v
		}
	}
	if len(byDay) < 4 {
		return "unknown"
	}
	days := slices.SortedFunc(maps.Keys(byDay), time.Time.Compare)
	most := 0.0
	for i := 1; i < len(days); i++ {
		most = max(most, against(direction, byDay[days[i-1]], byDay[days[i]]))
	}
	return strconv.FormatFloat(most, 'f', -1, 64)
}

// number is the first figure in a reading's value: "$3.20" is 3.2, "40%" 40.
var number = regexp.MustCompile(`-?[0-9][0-9,]*(\.[0-9]+)?`)

// figure is the number a reading's value holds, false when it holds none
// or was not read: "not read: no session time in the last 30 days" is no 30.
func figure(value string) (float64, bool) {
	if strings.HasPrefix(value, "not read") {
		return 0, false
	}
	m := number.FindString(value)
	if m == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(strings.ReplaceAll(m, ",", ""), 64)
	return v, err == nil
}

// readLedger is each repo's ledger readings, by repo, and the first line it
// cannot read for a repo, by repo; by "" when the line names no repo, which
// stops every repo. The file is never rewritten, so dk can mend a bad line.
func readLedger() (map[string][]ledgerReading, map[string]int) {
	ledger, bad := map[string][]ledgerReading{}, map[string]int{}
	data, _ := os.ReadFile(readingsLedger())
	for i, line := range strings.Split(string(data), "\n") {
		if line == "" {
			continue
		}
		f := strings.Split(line, "\t")
		run, err := time.Parse(time.DateOnly, f[0])
		if len(f) != ledgerFields || err != nil {
			repo := ""
			if len(f) >= 2 && filepath.IsAbs(f[1]) {
				repo = f[1]
			}
			if _, ok := bad[repo]; !ok {
				bad[repo] = i + 1
			}
			continue
		}
		ledger[f[1]] = append(ledger[f[1]], ledgerReading{run, f[2], f[3], f[4], f[5], f[6]})
	}
	return ledger, bad
}

// appendLedger appends rows to the ledger in one write.
func appendLedger(rows [][]string) error {
	if err := os.MkdirAll(filepath.Dir(readingsLedger()), 0o755); err != nil {
		return err
	}
	var b strings.Builder
	for _, r := range rows {
		b.WriteString(strings.Join(r, "\t") + "\n")
	}
	f, err := os.OpenFile(readingsLedger(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(b.String())
	return errors.Join(err, f.Close())
}
