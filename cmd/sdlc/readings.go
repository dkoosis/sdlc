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
	"syscall"
	"time"
)

// readingsLedger holds every repo's North Star readings, one a line, as each
// health run read them: "<run date><TAB><repo><TAB>" and the seven fields
// make northstar-readings prints (R62).
func readingsLedger() string { return filepath.Join(stateDir(), "health", "readings.tsv") }

// ledgerHeader is the ledger's first line, so whoever opens the file does
// not take a week-old figure for the live one (sdlc-bb8q).
const ledgerHeader = "# A weekly snapshot, each row dated by its run: not live. Read the live rework gate with bin/sdlc --outcomes.\n"

// readingFields is how many fields make northstar-readings prints a line.
const readingFields = 7

// dirDown is the direction of a measure that should fall.
const (
	dirDown = "down"
	dirUp   = "up"
)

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
// readings in the ledger unless dry, and says the repo's worst measure.
func (h Health) northStar(ctx context.Context, out io.Writer, start time.Time) {
	repos, _ := h.repos()
	if !h.DryRun {
		_ = appendLedger(nil) // the header first, so a bad line is named by the number it then has
	}
	ledger, bad := readLedger()
	bloat := bloatsIn(ctx, repos, start)
	for i, dir := range repos {
		kept := []ledgerReading{h.keepDocuments(dir, start)}
		if r, ok := h.keepBloat(dir, start, bloat[i]); ok {
			kept = append(kept, r)
		}
		line, now := h.repoNorthStar(ctx, dir, start, ledger, bad, kept)
		h.say(out, start, dir, line)
		for _, said := range limitLines(now, ledger[realDir(dir)], start) {
			h.say(out, start, dir, said)
		}
		if len(now) > 0 {
			for _, said := range progressLines(ctx, dir, now, ledger[realDir(dir)], start) {
				h.say(out, start, dir, said)
			}
		}
		for _, said := range h.cutStalledLoops(ctx, dir, now, ledger[realDir(dir)], start) {
			h.say(out, start, dir, said)
		}
		if now := measuresOf(now); len(now) > 0 {
			if asked := h.askSharp(ctx, dir, start, now, ledger[realDir(dir)]); asked != "" {
				h.say(out, start, dir, asked)
			}
		}
	}
	if !h.DryRun {
		h.keepDue(ctx, repos, start)
	}
}

// bloatReading is the North Star reading of bloat: of the lines a week's
// merged PRs added, the share their simplify step cut (sdlc-4uqt.3). A
// measure, ranked with the repo's others (sdlc-4o2t.6, R91).
const bloatReading = "bloat (% of added lines cut)"

// simplifyCut finds the simplify line in a PR body's Pre-push review
// section: "simplify opus, $0.41: cut 12 of 184 added lines", or, when a
// later run did not cut, "simplify opus: not run: <why>; cut 12 of 184
// added lines on earlier runs".
var simplifyCut = regexp.MustCompile(`(?m)^simplify [^\n]*[:;] cut (\d+) of (\d+) added lines`)

// bloatsIn is each repo's bloat value for the week before start, as
// bloatIn's, read with one gh call a repo, the repos in parallel.
func bloatsIn(ctx context.Context, repos []string, start time.Time) []string {
	values := make([]string, len(repos))
	_ = inParallel(len(repos), func(i int) error {
		values[i] = bloatIn(ctx, repos[i], start)
		return nil
	})
	return values
}

// keepBloat is the repo at dir's bloat reading from value, bloatIn's, and
// unless dry appends its row to the ledger. A value of "" (no PR merged in
// the week) is no reading.
func (h Health) keepBloat(dir string, start time.Time, value string) (ledgerReading, bool) {
	if value == "" {
		return ledgerReading{}, false
	}
	day := start.Format(time.DateOnly)
	if !h.DryRun {
		_ = appendLedger([][]string{{day, realDir(dir), bloatReading, value, dirDown, day, "gh merged PRs' simplify lines", "gh pr view <n> --json body", ""}}) // unsaid: a row not written shows as a week missing
	}
	return ledgerReading{runDay(start), bloatReading, value, dirDown, day, "gh merged PRs' simplify lines"}, true
}

// bloatIn is the repo at dir's bloat value for the week before start, "not
// read: <why>" when it cannot be read, or "" when no PR merged in the week.
func bloatIn(ctx context.Context, dir string, start time.Time) string {
	if remotes, err := commandIn(ctx, dir, "git", "remote"); err != nil || remotes == "" {
		return "" // a repo only on this Mac merges no PRs
	}
	since := start.AddDate(0, 0, -7)
	raw, err := commandIn(ctx, dir, "gh", "pr", "list", "--state", "merged", "--search", "merged:>="+since.Format(time.DateOnly), "--limit", "500", "--json", "number,body,mergedAt")
	var prs []struct {
		Body     string    `json:"body"`
		MergedAt time.Time `json:"mergedAt"`
	}
	if err == nil {
		err = decode(raw, &prs)
	}
	if err != nil {
		return "not read: " + strings.Join(strings.Fields(err.Error()), " ") // a tab or a newline would split the row
	}
	merged, carried, cut, added := 0, 0, 0, 0
	for _, p := range prs {
		if p.MergedAt.Before(since) {
			continue
		}
		merged++
		_, review, _ := strings.Cut(p.Body, "## Pre-push review") // ship writes the line there; an example quoted above it is not one
		if m := simplifyCut.FindStringSubmatch(review); m != nil {
			c, _ := strconv.Atoi(m[1])
			a, _ := strconv.Atoi(m[2])
			carried, cut, added = carried+1, cut+c, added+a
		}
	}
	switch {
	case merged == 0:
		return ""
	case carried == 0:
		return "not read: no PR merged this week carries a simplify line"
	case added == 0:
		return "0"
	}
	return strconv.Itoa(cut * 100 / added)
}

// dueReading is the leading reading of the bets and stalled beads past due
// in every repo (sdlc status --due --count), kept under sdlc's own repo (R101).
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

// repoNorthStar reads the repo at dir's North Star, appends its readings to
// the ledger unless dry, and is its line and the readings it took, kept
// among them. A reading it cannot take appends nothing.
func (h Health) repoNorthStar(ctx context.Context, dir string, start time.Time, ledger map[string][]ledgerReading, bad map[string]int, kept []ledgerReading) (string, []ledgerReading) {
	if !hasReadings(dir) {
		return "North Star not read: no make northstar-readings.", nil
	}
	repo := realDir(dir)
	if n, ok := bad[repo]; ok {
		return fmt.Sprintf("North Star not read: line %d of %s cannot be read.", n, readingsLedger()), nil
	}
	if n, ok := bad[""]; ok {
		return fmt.Sprintf("North Star not read: line %d of %s cannot be read.", n, readingsLedger()), nil
	}
	printed, why, late := h.readingsOf(ctx, dir)
	// a run past its time (sdlc-5pl4) or a source that did not answer (sdlc-0ldn) gets one more try
	if late || why == "" && failedReading(printed) {
		if again, whyAgain, _ := h.readingsOf(ctx, dir); late || whyAgain == "" {
			printed, why = again, whyAgain
		} // a second run that fails keeps the first's readings, its failure named
	}
	if why != "" {
		return why, nil
	}
	day := start.Format(time.DateOnly)
	var rows [][]string
	var now []ledgerReading
	for line := range strings.SplitSeq(printed, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != readingFields {
			return fmt.Sprintf("North Star not read: make northstar-readings printed a line of %d fields, not %d.", len(f), readingFields), nil
		}
		if _, err := time.Parse(time.DateOnly, f[3]); err != nil {
			return fmt.Sprintf("North Star not read: make northstar-readings printed a date it cannot read, %q.", f[3]), nil
		}
		rows = append(rows, append([]string{day, repo}, f...))
		now = append(now, ledgerReading{runDay(start), f[0], f[1], f[2], f[3], f[4]})
	}
	if len(now) == 0 {
		return "North Star not read: make northstar-readings printed no reading.", nil
	}
	if !h.DryRun {
		if err := appendLedger(rows); err != nil {
			return "North Star not read: the ledger was not written: " + err.Error() + ".", nil
		}
	}
	now = append(kept, now...) // kept by keepDocuments and keepBloat, ranked here with the target's in the ledger's order, so a tie names the one the banner names
	line, _ := rankLine(now, ledger[repo], start)
	return line, now
}

// readingsOf is what make northstar-readings prints in the repo at dir, or
// the North Star line saying why it printed nothing; late is whether it ran
// past its time.
func (h Health) readingsOf(ctx context.Context, dir string) (printed, why string, late bool) {
	run, cancel := context.WithTimeout(ctx, h.ReadingsTimeout)
	defer cancel()
	cmd := exec.CommandContext(run, "make", "-s", "northstar-readings")
	cmd.Dir, cmd.WaitDelay = dir, time.Second
	raw, err := cmd.Output() // not trimmed: a line's last field may be empty
	if errors.Is(run.Err(), context.DeadlineExceeded) {
		return "", fmt.Sprintf("North Star not read: make northstar-readings ran past %s.", h.ReadingsTimeout), true
	}
	if err != nil {
		return "", "North Star not read: make northstar-readings failed: " + exitWhy(err) + ".", false
	}
	return string(raw), "", false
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

// worstLine is the line naming the worst of the readings now, against the
// repo's earlier ones: the one that moved furthest against its direction since
// its reading 7 days before, as a share of that reading, with its weekly
// swing. A reading not read or read over 14 days ago is named first and
// ranked with none, so one measure with no reader stops no work on the
// others. Loop and leading lines (isMeasure) are no measures and limits
// (limitPrefix) are never ranked, so both are passed over. It is also the
// index in now of the one that moved, -1 when none did, and its value then.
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
		if !isMeasure(r.name) || strings.HasPrefix(r.name, limitPrefix) {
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

// limitPrefix starts a limit's readings line: a North Star line that can
// stop work and cannot justify it, so health ranks it with none and flags
// it only when it worsens sharply (limitLines).
const limitPrefix = "limit: "

// limitLines is a line for each limit in now that moved sharply (isSharp)
// against its direction since its reading 7 days before, in earlier. A
// reading read over 14 days ago is not this week's, so it says nothing.
func limitLines(now, earlier []ledgerReading, start time.Time) []string {
	today := runDay(start)
	var lines []string
	for _, r := range now {
		name, ok := strings.CutPrefix(r.name, limitPrefix)
		if read, err := time.Parse(time.DateOnly, r.read); !ok || err != nil || today.Sub(read) > staleReading {
			continue
		}
		before, found := readingBefore(earlier, r.name, today, compareDays)
		a, okA := figure(before.value)
		b, okB := figure(r.value)
		if !found || !okA || !okB || !sameSet(before.value, r.value) {
			continue
		}
		by := against(r.direction, a, b)
		if by <= 0 || !isSharp(name, before.value, r.value) {
			continue
		}
		line := fmt.Sprintf("North Star limit: %s worsened from %s to %s in a week", name, before.value, r.value)
		if a != 0 {
			line += fmt.Sprintf(" (%.0f%%)", by/math.Abs(a)*100)
		}
		lines = append(lines, line+".")
	}
	return lines
}

// withoutLeads is rs without its lead: readings.
func withoutLeads(rs []ledgerReading) []ledgerReading {
	return slices.DeleteFunc(slices.Clone(rs), func(r ledgerReading) bool { return strings.HasPrefix(r.name, leadPrefix) })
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
	ledger, _ := readLedger()                // a line it cannot read is health's to say
	rows := withTarget(ledger[realDir(dir)]) // health writes a lead: or documents row for a repo with no target, or whose target failed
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
// stops every repo; a line starting # is a comment. Its lines are never
// changed or dropped, so dk can mend a bad one.
func readLedger() (map[string][]ledgerReading, map[string]int) {
	ledger, bad := map[string][]ledgerReading{}, map[string]int{}
	data, _ := os.ReadFile(readingsLedger())
	for i, line := range strings.Split(string(data), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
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

// appendLedger appends rows to the ledger in one write. A ledger without
// ledgerHeader, new or older than it, is written whole once, under it, with
// every line it held. A lock keeps a second health run's rows out of that
// rewrite.
func appendLedger(rows [][]string) error {
	locked, err := lock("readings", syscall.LOCK_EX)
	if err != nil {
		return err
	}
	defer func() { _ = locked.Close() }()
	var b strings.Builder
	for _, r := range rows {
		b.WriteString(strings.Join(r, "\t") + "\n")
	}
	held, err := os.ReadFile(readingsLedger())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err // never write over a ledger that cannot be read
	}
	if !strings.HasPrefix(string(held), ledgerHeader) {
		return writeWhole(readingsLedger(), []byte(ledgerHeader+string(held)+b.String()))
	}
	f, err := os.OpenFile(readingsLedger(), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(b.String())
	return errors.Join(err, f.Close())
}
