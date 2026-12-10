package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// betsFile holds one row a tournament winner's bet (R65), written by rename;
// the row is the bet, and the epic's bet metadata only a copy of it. A row
// whose state is "not held" marks its measure's test bench broken.
func betsFile() string { return filepath.Join(stateDir(), "health", "bets.tsv") }

// betGrace is how long past a bet's day its measure may go unread before
// the bet is settled as not read; the day is betDays after the merge.
const betGrace = 14

// The states of a bet. needs-dk and not held carry their bead's id.
const (
	betOpen    = "open"
	betHeld    = "held"
	betNotHeld = "not held"
	betNotRead = "not read"
	betNeedsDK = "needs-dk"
	betAside   = "set aside" // dk answered its needs-dk bead
	betVoid    = "void"      // its PR closed unmerged
)

// bet is one winner's bet: its repo, tournament epic and PR, the day it
// merged, its measure's name, direction and source as read then, the live
// reading then and the one expected, the day it is read, the winner's branch
// commit, its held-back score on the test bench, its state, and each other
// measure's reading then, as "name=value".
type bet struct {
	repo, epic, pr, merged, measure, direction, source, live, expected, check, commit, score, state string
	others                                                                                          []string
}

// betFields is how many fields a bet's row holds before its other readings.
const betFields = 13

func (b bet) fields() []string {
	return append([]string{b.repo, b.epic, b.pr, b.merged, b.measure, b.direction, b.source, b.live, b.expected, b.check, b.commit, b.score, b.state}, b.others...)
}

// settled reports whether the bet is held, not held or not read.
func (b bet) settled() bool {
	return b.state == betHeld || b.state == betNotRead || b.state == betAside || b.state == betVoid || strings.HasPrefix(b.state, betNotHeld) || strings.HasPrefix(b.state, betRepaired)
}

// readBets is every bet's row, or why a line cannot be read; then the file
// is left as it is, for dk to mend.
func readBets() ([]bet, error) {
	// a file it cannot open is an error, not no bets, so it is never written over
	if _, err := os.ReadFile(betsFile()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var bets []bet
	for i, f := range readLines(betsFile()) {
		ok := len(f) >= betFields
		if ok {
			_, e1 := time.Parse(time.DateOnly, f[3])
			_, e2 := time.Parse(time.DateOnly, f[9])
			ok = e1 == nil && e2 == nil
		}
		if !ok {
			return nil, fmt.Errorf("line %d of %s cannot be read", i+1, betsFile())
		}
		bets = append(bets, bet{f[0], f[1], f[2], f[3], f[4], f[5], f[6], f[7], f[8], f[9], f[10], f[11], f[12], f[betFields:]})
	}
	return bets, nil
}

func writeBets(bets []bet) error {
	lines := make([][]string, len(bets))
	for i := range bets {
		lines[i] = bets[i].fields()
	}
	return writeLines(betsFile(), lines)
}

// betBlocks is why no tournament may start on measure in repo, at dir, ""
// when one may: a bet on the measure still unsettled, its test bench marked
// broken by a bet not held, or a bets file it cannot read (R63, R65). A
// winner sdlc ship refused whose PR is open, or merged with no bet yet,
// counts as an unsettled bet, as does one whose PR cannot be read. A bet on
// another measure of the repo stops nothing here.
func betBlocks(ctx context.Context, dir, repo, measure string) string {
	bets, err := readBets()
	if err != nil {
		return "the bets cannot be read: " + err.Error()
	}
	// a winner shipped carries its bet before its PR merges
	rows, _ := readTournaments()
	for _, r := range rows {
		if r.measure != measure || !unbet(r, repo, bets) {
			continue
		}
		for _, v := range r.variants {
			if pr, _, ok := wonState(v.state); ok {
				return fmt.Sprintf("the bet on %s is unsettled: its PR has not merged", pr)
			}
			if !strings.HasPrefix(v.state, vUnshipped) {
				continue
			}
			switch p, unread := handPR(ctx, dir, v); {
			case p != nil && p.State == prOpen:
				return fmt.Sprintf("the bet on #%d is unsettled: its PR has not merged", p.Number)
			case p != nil:
				return fmt.Sprintf("the bet on #%d is unsettled: it is not yet placed", p.Number)
			case unread != "":
				return fmt.Sprintf("the bet on %s's winner %s may be unsettled: %s", r.epic, v.bead, unread)
			}
		}
	}
	for i := range bets {
		b := &bets[i]
		switch {
		case b.repo != repo || b.measure != measure:
		case !b.settled():
			return fmt.Sprintf("the bet on %s is unsettled until %s", b.pr, b.check)
		case strings.HasPrefix(b.state, betNotHeld):
			return fmt.Sprintf("its test bench is marked broken: the bet on %s did not hold", b.pr)
		}
	}
	return ""
}

// unbet is whether r is a tournament of repo with no bet yet on its epic.
func unbet(r tRow, repo string, bets []bet) bool {
	return r.repo == repo && !slices.ContainsFunc(bets, func(b bet) bool { return b.repo == repo && b.epic == r.epic })
}

// wonState is the PR and held-back score a winner's row state names: "won
// #n <day> [score]".
func wonState(state string) (pr, score string, ok bool) {
	f := strings.Fields(state)
	if len(f) < 3 || f[0] != vWon || !strings.HasPrefix(f[1], "#") {
		return "", "", false
	}
	if len(f) > 3 {
		score = f[3]
	}
	return f[1], score, true
}

// bets places a bet for each tournament winner of the repo at dir whose PR
// has merged, a winner sdlc ship refused counting once its PR merges by
// hand, and settles each of its bets whose day has come, from the readings
// now and the ledger's earlier ones; it is a line for each.
func (h Health) bets(ctx context.Context, dir string, now, earlier []ledgerReading, start time.Time) []string {
	repo := realDir(dir)
	bets, err := readBets()
	if err != nil {
		return []string{"North Star: no bet placed or settled: " + err.Error() + "."}
	}
	var lines []string
	rows, _ := readTournaments() // a line it cannot read is tournament's to say
	for _, r := range rows {
		if !unbet(r, repo, bets) {
			continue
		}
		for _, v := range r.variants {
			pr, score, ok := wonState(v.state)
			if !ok && strings.HasPrefix(v.state, vUnshipped) {
				// a refused winner's PR merged by hand; its row keeps no held-back score
				p, _ := handPR(ctx, dir, v) // one unread is read again next run
				if ok = p != nil && p.State == prMerged; ok {
					pr = fmt.Sprintf("#%d", p.Number)
				}
			}
			if ok {
				line, b := h.placeBet(ctx, dir, r, pr, score, now, earlier)
				if b != nil {
					bets = append(bets, *b)
					if err := writeBets(bets); err != nil {
						line = fmt.Sprintf("North Star: bet on %s not placed: its row was not written: %v.", pr, err)
						bets = bets[:len(bets)-1]
					} else if b.state == betOpen {
						line += copyBet(ctx, dir, *b)
					}
				}
				if line != "" {
					lines = append(lines, line)
				}
			}
		}
	}
	today := runDay(start)
	for i := range bets {
		b := bets[i]
		check, _ := time.Parse(time.DateOnly, b.check)
		if b.repo != repo || b.settled() || today.Before(check) {
			continue
		}
		lines = append(lines, h.settle(ctx, dir, bets, i, now, earlier, start))
	}
	return lines
}

// vUnshipped begins the row state of a winner sdlc ship refused.
const vUnshipped = "unshipped: "

// handPR is the PR of the winner v that sdlc ship refused, opened by hand on
// its branch or closing its bead: one merged before an open one, nil for
// none; unread says why GitHub could not be read. A PR that only names the
// bead, as the one its ship bead's title does, is another's and is passed
// over before one is chosen.
func handPR(ctx context.Context, dir string, v tVariant) (p *pr, unread string) {
	gh, cancel := context.WithTimeout(ctx, mergedWait)
	defer cancel()
	var whys []string
	for _, by := range [][]string{{"--head", v.branch}, {"--search", `"` + v.bead + `"`}} {
		var prs []pr
		raw, err := commandIn(gh, dir, "gh", append(append([]string{"pr", "list", "--state", "all"}, by...), "--json", "number,state,mergedAt,headRefName,baseRefName,body")...)
		if err == nil {
			err = decode(raw, &prs)
		}
		if err != nil {
			whys = append(whys, why(gh, err))
			continue
		}
		for i := range prs {
			switch q := &prs[i]; {
			case q.Branch != v.branch && !slices.Contains(closes(q.Body), v.bead):
			case q.State == prMerged:
				return q, ""
			case q.State == prOpen && p == nil:
				p = q
			}
		}
	}
	if p == nil && len(whys) > 0 {
		unread = "its PR on GitHub not read: " + strings.Join(whys, "; ")
	}
	return p, unread
}

// placeBet is the bet a winner carries once its PR merged: the live reading
// of its measure now, the reading expected and the day 7 days after the
// merge; nil with the line saying why when it cannot be placed yet.
func (h Health) placeBet(ctx context.Context, dir string, r tRow, pr, score string, now, earlier []ledgerReading) (string, *bet) {
	notPlaced := func(why string) (string, *bet) {
		return fmt.Sprintf("North Star: bet on %s not placed: %s.", pr, why), nil
	}
	raw, err := commandIn(ctx, dir, "gh", "pr", "view", strings.TrimPrefix(pr, "#"), "--json", "state,mergedAt,headRefOid,baseRefName")
	if err != nil {
		return notPlaced(err.Error())
	}
	var p struct {
		State    string    `json:"state"`
		MergedAt time.Time `json:"mergedAt"`
		Head     string    `json:"headRefOid"`
		Base     string    `json:"baseRefName"`
	}
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return notPlaced("gh printed what it cannot read: " + err.Error())
	}
	today := runDay(time.Now())
	if p.State == prClosed {
		if h.DryRun {
			return fmt.Sprintf("North Star: would void the bet on %s: its PR closed unmerged.", pr), nil
		}
		return fmt.Sprintf("North Star: bet on %s void: its PR closed unmerged.", pr), &bet{
			repo: realDir(dir), epic: r.epic, pr: pr, merged: today.Format(time.DateOnly), measure: r.measure,
			check: today.Format(time.DateOnly), commit: p.Head, score: score, state: betVoid,
		}
	}
	if p.State != prMerged {
		return "", nil // placed when it merges
	}
	if p.Base != "" && p.Base != branchMain {
		return notPlaced("its PR merged into " + p.Base + ", not " + branchMain)
	}
	merged := runDay(p.MergedAt.Local())
	check := merged.AddDate(0, 0, betDays)
	// the readings at the merge: the last run on or before it that read the
	// measure, else the first after, which must come before the check date
	at, run := baseline(append(slices.Clone(earlier), now...), merged, r.measure)
	if run.IsZero() || !run.Before(check) {
		why := fmt.Sprintf("%s was not read between its merge on %s and %s", r.measure, merged.Format(time.DateOnly), check.Format(time.DateOnly))
		if !today.After(check.AddDate(0, 0, betGrace)) {
			return notPlaced(why)
		}
		if h.DryRun {
			return fmt.Sprintf("North Star: would settle the bet on %s as not read: %s.", pr, why), nil
		}
		return fmt.Sprintf("North Star: bet on %s not read: %s, so nothing is reverted.", pr, why), &bet{
			repo: realDir(dir), epic: r.epic, pr: pr, merged: merged.Format(time.DateOnly), measure: r.measure,
			check: check.Format(time.DateOnly), commit: p.Head, score: score, state: betNotRead,
		}
	}
	m, _ := readingOf(at, r.measure)
	live, _ := figure(m.value)
	sw, known := swingOf(earlier, r.measure, m.direction)
	b := bet{
		repo: realDir(dir), epic: r.epic, pr: pr, merged: merged.Format(time.DateOnly),
		measure: r.measure, direction: m.direction, source: m.source, live: m.value,
		expected: expected(m.direction, live, sw, known),
		check:    check.Format(time.DateOnly), commit: p.Head, score: score, state: betOpen,
	}
	for _, o := range at {
		if o.name == r.measure {
			continue
		}
		// a measure not read at the merge is kept with no figure, so its
		// settling names it as not checked
		v := ""
		if _, ok := figure(o.value); ok {
			v = o.value
		}
		b.others = append(b.others, o.name+"="+v)
	}
	if h.DryRun {
		return fmt.Sprintf("North Star: would place the bet on %s: %s expected %s.", pr, b.measure, b.expected), nil
	}
	return fmt.Sprintf("North Star: bet on %s placed: %s, live %s, expected %s, read on %s.", pr, b.measure, b.live, b.expected, b.check), &b
}

// copyBet copies the bet to its epic's bet metadata, and is what the line
// adds when it could not.
func copyBet(ctx context.Context, dir string, b bet) string {
	meta, err := json.Marshal(map[string]string{
		"measure": b.measure, "direction": b.direction, "source": b.source, "pr": b.pr, "merged": b.merged,
		"live": b.live, "expected": b.expected, "check": b.check,
	})
	if err == nil {
		_, err = commandIn(ctx, dir, "bd", "update", b.epic, "--set-metadata", "bet="+string(meta))
	}
	if err != nil {
		return " Not copied to " + b.epic + ": " + err.Error() + "."
	}
	return ""
}

// swingOf is name's weekly swing as a number, false when it is unknown.
func swingOf(earlier []ledgerReading, name, direction string) (float64, bool) {
	v, err := strconv.ParseFloat(swing(earlier, name, direction), 64)
	return round(v), err == nil
}

// round is v to six places, so 0.66 plus 0.03 prints 0.69.
func round(v float64) float64 { return math.Round(v*1e6) / 1e6 }

// expected is the reading a bet expects: a move its direction of more than
// the swing from live, any move its direction when the swing is unknown.
func expected(direction string, live float64, swing float64, known bool) string {
	if !known {
		swing = 0
	}
	switch direction {
	case "up":
		return "over " + figureText(round(live+swing))
	case dirDown:
		return "under " + figureText(round(live-swing))
	}
	return "within " + figureText(swing) + " of " + figureText(live)
}

// met reports whether read is the reading expected.
func met(expected string, read float64) bool {
	f := strings.Fields(expected)
	switch {
	case len(f) == 2 && f[0] == "over":
		v, _ := strconv.ParseFloat(f[1], 64)
		return read > v
	case len(f) == 2 && f[0] == "under":
		v, _ := strconv.ParseFloat(f[1], 64)
		return read < v
	case len(f) == 4 && f[0] == "within":
		s, _ := strconv.ParseFloat(f[1], 64)
		l, _ := strconv.ParseFloat(f[3], 64)
		return math.Abs(read-l) <= s+1e-9
	}
	return false
}

// settle settles bets[i] on the readings now: held, not held, or not read
// 14 days past its day; a measure whose direction or source changed settles
// nothing and asks dk once. It writes the measurement on the epic before the
// row, so a comment that fails leaves the bet unsettled, nothing reverted
// and the test bench not marked.
func (h Health) settle(ctx context.Context, dir string, bets []bet, i int, now, earlier []ledgerReading, start time.Time) string {
	b := &bets[i]
	notSettled := func(why string) string {
		return fmt.Sprintf("North Star: bet on %s not settled: %s.", b.pr, why)
	}
	if epicStatus(ctx, dir, b.epic) == "" {
		return notSettled("its epic " + b.epic + " is not found")
	}
	today := runDay(start)
	merged, _ := time.Parse(time.DateOnly, b.merged)
	check, _ := time.Parse(time.DateOnly, b.check)
	head := fmt.Sprintf("%s measurement: bet %%s. %s shipped %s. ", today.Format(time.DateOnly), b.pr, merged.Format("01-02"))
	m, found := readingOf(now, b.measure)
	var read float64
	ok := found
	if ok {
		readOn, _ := time.Parse(time.DateOnly, m.read)
		read, ok = figure(m.value)
		ok = ok && today.Sub(readOn) <= staleReading
	}
	why, unread := b.measure+" is not read", "was not read"
	if ok && !sameSet(b.live, m.value) { // a move across question sets is the bench's
		ok, unread = false, "was read only on other questions than at the merge"
		why = b.measure + " " + unread
	}
	if !ok {
		if found {
			if v, cut := strings.CutPrefix(m.value, "not read: "); cut {
				why += ": " + strings.TrimSuffix(v, ".")
			}
		}
		if !today.After(check.AddDate(0, 0, betGrace)) {
			return notSettled(why)
		}
		if h.DryRun {
			return fmt.Sprintf("North Star: would settle the bet on %s as not read.", b.pr)
		}
		text := fmt.Sprintf(head, betNotRead) + fmt.Sprintf("%s %s in the %d days past %s, so nothing is reverted.", b.measure, unread, betGrace, b.check)
		return h.settled(ctx, dir, bets, i, betNotRead, text, "", fmt.Sprintf("not read: %s %s in the %d days past %s", b.measure, unread, betGrace, b.check))
	}
	if r := m; r.direction != b.direction || r.source != b.source {
		if id, asked := strings.CutPrefix(b.state, betNeedsDK); asked {
			id = strings.TrimSpace(id)
			if epicStatus(ctx, dir, id) != statusClosed {
				return notSettled("dk has yet to say whether to keep the change, " + id)
			}
			if h.DryRun {
				return fmt.Sprintf("North Star: would set aside the bet on %s: dk answered %s.", b.pr, id)
			}
			text := fmt.Sprintf(head, betAside) + fmt.Sprintf("dk answered %s on %s's changed measure, so the bet is not read and nothing is reverted.", id, b.measure)
			return h.settled(ctx, dir, bets, i, betAside, text, "", "set aside: dk answered "+id)
		}
		what := "direction"
		if r.direction == b.direction {
			what = "source"
		}
		if h.DryRun {
			return fmt.Sprintf("North Star: would ask dk about the bet on %s: %s changed its %s.", b.pr, b.measure, what)
		}
		epic, _, _, err := healthEpicIn(ctx, dir)
		title := fmt.Sprintf("%s changed its %s under %s's bet: keep the change?", b.measure, what, b.epic)
		var id string
		var all []bead
		if err == nil {
			// a run whose row write failed already asked: ask once
			all, err = repoBeads(ctx, dir, true)
		}
		for j := range all {
			if all[j].Title == title && all[j].Status != statusClosed {
				id = all[j].ID
			}
		}
		if err == nil && id == "" {
			id, err = commandIn(ctx, dir, "bd", "create", title,
				"--parent", epic, "-t", "task", "-p", "2", "--labels", "needs-dk", "--silent", "--description",
				fmt.Sprintf("## Goal\n\nThe bet %s carries on %s (%s) was placed when it read %s, from %s; it now reads %s, from %s. Only dk changes a measure or its direction, so sdlc health settles nothing until he says whether to keep the change.",
					b.pr, b.measure, b.epic, b.direction, b.source, r.direction, r.source),
				"--acceptance", "dk answers: keep the measure's new "+what+", or put it back")
		}
		if err != nil {
			return notSettled(b.measure + " changed its " + what + ", and dk was not asked: " + err.Error())
		}
		b.state = betNeedsDK + " " + id
		line := notSettled(fmt.Sprintf("%s changed its %s; dk is asked, %s", b.measure, what, id))
		if err := writeBets(bets); err != nil {
			line += " Its row was not written: " + err.Error() + "."
		}
		return line
	}
	body := fmt.Sprintf("%s, live: expected %s, read %s.", b.measure, b.expected, figureText(read))
	// each other measure, held to its reading at the merge, past its swing
	var past, unchecked []string
	for _, pair := range b.others {
		name, then, _ := cutLast(pair, "=")
		o, found := readingOf(now, name)
		a, okA := figure(then)
		v, okV := figure(o.value)
		switch {
		case !okA:
			unchecked = append(unchecked, name+" was not checked: it was not read at the merge.")
			continue
		case !found || !okV:
			unchecked = append(unchecked, name+" was not checked: it is not read.")
			continue
		case !sameSet(then, o.value):
			unchecked = append(unchecked, name+" was not checked: its questions changed since the merge.")
			continue
		}
		sw, known := swingOf(earlier, name, o.direction)
		if !known {
			unchecked = append(unchecked, name+" was not checked: its swing is unknown.")
			continue
		}
		if round(against(o.direction, a, v)) > sw {
			moved := "fell"
			if v > a {
				moved = "rose"
			}
			past = append(past, fmt.Sprintf("%s %s to %s from %s, past its swing of %s", name, moved, o.value, then, figureText(sw)))
		}
	}
	if met(b.expected, read) && len(past) == 0 {
		if h.DryRun {
			return fmt.Sprintf("North Star: would settle the bet on %s as held.", b.pr)
		}
		var said strings.Builder
		said.WriteString(body + " No other measure moved against its direction past its swing.")
		for _, u := range unchecked { // a measure not checked cannot break a bet, and is named
			said.WriteString(" " + u)
		}
		body = said.String()
		return h.settled(ctx, dir, bets, i, betHeld, fmt.Sprintf(head, betHeld)+body, "",
			fmt.Sprintf("held: %s read %s, expected %s", b.measure, figureText(read), b.expected))
	}
	if h.DryRun {
		return fmt.Sprintf("North Star: would settle the bet on %s as not held, and file its revert.", b.pr)
	}
	if len(past) > 0 {
		body += " " + strings.Join(past, "; ") + "."
	}
	// not held: one revert bead under the health epic, for the sweep
	epic, _, _, err := healthEpicIn(ctx, dir)
	if err != nil {
		return notSettled("its revert was not filed: " + err.Error())
	}
	title := fmt.Sprintf("Revert %s: the live %s reading contradicts its tournament win", b.pr, b.measure)
	revert, made := "", false
	all, err := repoBeads(ctx, dir, true)
	if err != nil {
		return notSettled("its revert was not filed: " + err.Error())
	}
	for j := range all {
		if all[j].Title == title && all[j].Status != statusClosed {
			revert = all[j].ID
		}
	}
	if revert == "" {
		revert, err = commandIn(ctx, dir, "bd", "create", title, "--parent", epic, "-t", "task", "-p", "1", "--silent", "--description",
			fmt.Sprintf("## Goal\n\nRevert %s with git revert, as one PR: it won sdlc health's tournament %s on %s, and the live reading %s.\n\nThe winner's branch commit, %s, is kept in sdlc health's bets file, so a repaired test bench can be shown it.",
				b.pr, b.epic, b.measure, body, b.commit),
			"--acceptance", "main no longer holds "+b.pr+"'s change, reverted with git revert")
		if err != nil {
			return notSettled("its revert was not filed: " + err.Error())
		}
		made = true
	}
	scored := "picked it"
	if b.score != "" {
		scored = "scored it " + b.score
	}
	text := fmt.Sprintf(head, betNotHeld) + body + fmt.Sprintf(" The test bench %s, so the test bench is marked broken. Revert: %s.", scored, revert)
	undo := ""
	if made {
		undo = revert
	}
	return h.settled(ctx, dir, bets, i, betNotHeld+" "+revert, text, undo,
		fmt.Sprintf("not held: %s read %s, expected %s; %s reverts it, and the test bench of %s is marked broken", b.measure, figureText(read), b.expected, revert, b.measure))
}

// settled writes the measurement text on bets[i]'s epic, then its state in
// its row, and is the line; a comment that fails closes undo, the revert
// bead just filed, and leaves the row as it was.
func (h Health) settled(ctx context.Context, dir string, bets []bet, i int, state, text, undo, said string) string {
	b := &bets[i]
	if _, err := commandIn(ctx, dir, "bd", "comments", "add", b.epic, text); err != nil {
		if undo != "" {
			_, _ = commandIn(ctx, dir, "bd", "close", undo, "--reason", "sdlc health: the bet's measurement was not written")
		}
		return fmt.Sprintf("North Star: bet on %s not settled: its measurement was not written, so nothing is reverted: %v.", b.pr, err)
	}
	b.state = state
	line := fmt.Sprintf("North Star: bet on %s %s.", b.pr, said)
	if err := writeBets(bets); err != nil {
		line += " Its row was not written: " + err.Error() + "."
	}
	return line
}

// baseline is the readings of the last run on or before day among all
// that read measure as a figure, else of the first such run after it, and
// that run's day, zero when none read it.
func baseline(all []ledgerReading, day time.Time, measure string) ([]ledgerReading, time.Time) {
	var run time.Time
	for _, r := range all {
		if _, ok := figure(r.value); !ok || r.name != measure {
			continue
		}
		switch {
		case !r.run.After(day) && (run.IsZero() || run.After(day) || r.run.After(run)):
			run = r.run
		case r.run.After(day) && (run.IsZero() || (run.After(day) && r.run.Before(run))):
			run = r.run
		}
	}
	if run.IsZero() {
		return nil, run
	}
	now, _ := splitRun(all, run)
	return now, run
}

// readingOf is the reading of name among now, false when none.
func readingOf(now []ledgerReading, name string) (ledgerReading, bool) {
	for i := range now {
		if now[i].name == name {
			return now[i], true
		}
	}
	return ledgerReading{}, false
}

// cutLast is s around its last sep.
func cutLast(s, sep string) (before, after string, found bool) {
	if i := strings.LastIndex(s, sep); i >= 0 {
		return s[:i], s[i+len(sep):], true
	}
	return s, "", false
}
