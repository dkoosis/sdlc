package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
)

// review has a fresh Claude read the branch against origin/main before
// the push, and returns the PR body's Pre-push review section, what to
// print, and whether the push is refused: while a P1 or P2 is not declined
// by a --despite naming one of its titles, or one of clauses is judged not
// met, or not judged, and not declined by a --despite naming it word for
// word (R26). The section lists each clause's verdict. What it prints ends in the
// review's closing line, which carries its cost for the sweep; a refused push
// first prints the other findings, P3s and declined ones too. A review that
// cannot run refuses nothing; the section says why. Each read's cost, and
// each P1 and P2 found (seen), are kept by branch: one an earlier read found
// that this read does not was fixed. On a medium or high diff the read runs in a
// scratch copy, its model carries proofMark and its line ends in how many
// findings have a failing test (scratchCopy). One with no scratch copy is the read-only
// read, which says why. The section starts with a line for each mode the
// branch's reads ran in (modeReads): the model, what that mode's reads cost, the
// findings they made (this read's and those fixed), and how many were fixed and
// declined, in the form --outcomes reads back (prePush); the next is the
// branch's rating (reading.rated). Once reviewRounds reads have run on the
// branch, a rebase or not, it reads nothing and refuses nothing: the
// section is the last read's, then the commit that read reached and how
// many since were not read (readAt), then each P1 and P2 still open
// (sdlc-kmjg.9).
func (s Ship) review(ctx context.Context, branch string, clauses []string, words string) (section, said string, refused bool) {
	answered := reviewPath(branch, ".answered")
	var st struct {
		Modes    map[string]*modeReads `json:"Modes"`
		Seen     []seen                `json:"Seen"`
		Read     string                `json:"Read"`      // the commit the last read reached
		Rounds   int                   `json:"Rounds"`    // the reads that ran
		Section  string                `json:"Section"`   // the last read's section
		P3s      []finding             `json:"SecondP3s"` // the second read's P3s; a branch's state from before the roster has none
		Second   bool                  `json:"Second"`    // the second read's last read finished
		By       string                `json:"SecondBy"`  // the model its last finished read ran on, which its P3s are listed under
		DK       []finding             `json:"DK"`        // each finding that left the PR for dk, kept by every later read: a reason stands until dk says go (R35)
		Lint     bool                  `json:"Lint"`      // the specialists' last reads all finished
		LintP3s  map[string][]finding  `json:"LintP3s"`   // each specialist's P3s from its last read, by seat
		LintSaid string                `json:"LintSaid"`  // the lines for the specialists the last look did not run, kept for each later read's section
		LintDone []string              `json:"LintDone"`  // the specialists read since the last whole read
	}
	_ = readJSON(answered, &st)
	if st.Rounds >= reviewRounds {
		var open, declined strings.Builder
		for _, e := range st.Seen {
			at := fmt.Sprintf("%s:%d %s: %s", e.Path, e.Line, cmp.Or(e.Severity, "P2"), e.Titles[len(e.Titles)-1])
			if why, ok := s.declined(e.Titles...); ok && e.Open {
				fmt.Fprintf(&declined, "- declined %s: %s\n", at, why)
			} else if e.Open {
				fmt.Fprintf(&open, "- open %s\n", at)
			}
		}
		section = st.Section + declined.String()
		if open.Len() > 0 { // routed as if no pre-push review ran (prePushed)
			section += capOpen + "\n" + readAt(ctx, st.Read) + open.String()
		}
		said = fmt.Sprintf("not reviewed: %d rounds ran on %s, so the PR lists what is open\n", st.Rounds, branch)
		if open.Len() > 0 {
			said += readAt(ctx, st.Read)
		}
		return section, said + open.String(), false
	}
	r := Review{Base: "origin/main", branch: branch, clauses: clauses, words: words, vault: s.vault, proving: true}
	if st.Read != "" {
		if _, err := command(ctx, "git", "merge-base", "--is-ancestor", st.Read, "HEAD"); err == nil { // a rebase gets a whole read
			r.since, r.earlier = st.Read, st.Seen
		}
	}
	head, _ := command(ctx, "git", "rev-parse", "HEAD") // "" gets the next read a whole one
	rd, err := r.review(ctx)
	if err != nil { // an outage refuses nothing, but the section shows each clause unjudged
		why := "" // no answer to read, which the section says; one that printed only unreadable verdicts says so
		if rd.unread > 0 {
			why = unjudged(nil, rd.unread)
		}
		judged, _ := s.judged(clauses, nil, why)
		return "review did not run: " + err.Error() + "\n" + rd.rated() + dkLines(st.DK) + judged, "not reviewed: " + err.Error() + "\n", false
	}
	if rd.model == "" {
		return rd.rated() + dkLines(st.DK), "", false // nothing ran, so nothing to say but what still waits for dk
	}
	st.Rounds++
	mark := ""
	if rd.proved {
		mark = proofMark
	}
	if st.Modes == nil {
		st.Modes = map[string]*modeReads{}
	}
	if st.Modes[mark] == nil {
		st.Modes[mark] = &modeReads{}
	}
	st.Modes[mark].Model = rd.model
	st.Modes[mark].Spent += rd.cost
	count := func(by []string, found, fixed, declined int) {
		for _, m := range by {
			st.Modes[m].found += found
			st.Modes[m].fixed += fixed
			st.Modes[m].declined += declined
		}
	}
	st.Read = head
	var found, listed strings.Builder
	gem, whole, now := st.P3s, r.since == "", "" // the second read, by the next agent on dispatch's roster, reads a medium branch once, and again after a rebase or a failed read; its P3s are listed each read, and its open findings stand on a whole read by no model that found them
	if lvl, _, _ := strings.Cut(rd.rating, ":"); lvl == levelMedium && (!st.Second || whole) {
		gctx, cancel := context.WithTimeout(ctx, reviewWait)
		defer cancel()
		// 0.50 is an estimate where the agent reports no dollars; a read that ran is priced, finished or not
		g, err := r.readBy(gctx, reader{name: secondName, ext: ".second", argv: []string{consultScript(), "--job", "pre-push", "--base", r.Base}, answer: consulted(0.50)})
		seat := cmp.Or(g.model, secondName) // each model's reads are its own line
		if err == nil || g.cost > 0 {       // a failed read that cost nothing never ran: consult absent
			st.Modes[seat] = &modeReads{Spent: g.cost + cmp.Or(st.Modes[seat], &modeReads{}).Spent}
		}
		if st.Second = err == nil; err != nil {
			fmt.Fprintf(&listed, "%s did not read: %s\n", seat, oneLine(err.Error()))
		} else {
			now, gem, st.P3s, st.By = seat, g.findings, slices.DeleteFunc(slices.Clone(g.findings), finding.blocks), seat
		}
	}
	// each lintbrush specialist whose paths the branch changes reads it as
	// the second read does (R84, R85): its own seat, its P1 and P2 refusing
	// the push, all within specialistDollars a PR
	readNow, fresh := []string{now}, map[string][]finding{}
	if lvl, _, _ := strings.Cut(rd.rating, ":"); lvl == levelMedium && (!st.Lint || whole) {
		if whole { // a whole read reads every specialist again; a retry, only those not yet read
			st.LintDone, st.LintP3s = nil, nil
		}
		ss, notes := matchedSpecialists(ctx, r.Base)
		ss = slices.DeleteFunc(ss, func(s specialist) bool { return slices.Contains(st.LintDone, s.seat()) })
		spent := 0.0
		for m, c := range st.Modes {
			if strings.HasPrefix(m, specialistMark) {
				spent += c.Spent
			}
		}
		costs, found, more, failed := r.specialistReads(ctx, ss, spent)
		st.LintSaid = notes + more
		st.Lint = notes == "" && !failed // a missing lintbrush or a failed read is tried again
		if st.LintP3s == nil {
			st.LintP3s = map[string][]finding{}
		}
		for seat, c := range costs {
			st.Modes[seat] = &modeReads{Spent: c + cmp.Or(st.Modes[seat], &modeReads{}).Spent}
		}
		for seat, fs := range found {
			readNow, fresh[seat], st.LintDone = append(readNow, seat), fs, append(st.LintDone, seat)
			st.LintP3s[seat] = slices.DeleteFunc(slices.Clone(fs), finding.blocks)
		}
	}
	lint := map[string][]finding{} // each specialist's findings: this read's, else its last read's P3s
	maps.Copy(lint, st.LintP3s)
	maps.Copy(lint, fresh)
	listed.WriteString(st.LintSaid)
	type byReader struct {
		f    finding
		mark string
	}
	var all []byReader
	for _, f := range rd.findings {
		all = append(all, byReader{f, mark})
	}
	for _, f := range gem {
		all = append(all, byReader{f, st.By})
	}
	for _, seat := range slices.Sorted(maps.Keys(lint)) {
		for _, f := range lint[seat] {
			all = append(all, byReader{f, seat})
		}
	}
	hits := map[int][][3]string{} // this read's reports of each seen finding (where, what, its failing test): one a reader, so both readers' reports of one finding count once for each
	for _, b := range all {
		f, mark, at := b.f, b.mark, fmt.Sprintf("%s %s:%d %s", b.f.Severity, b.f.Path, b.f.Line, b.f.Title)
		if mark != "" && mark != proofMark {
			at = mark + " " + at
		}
		if f.Severity == sevDK {
			if !slices.ContainsFunc(st.DK, func(d finding) bool { return d.Path == f.Path && d.Title == f.Title }) {
				st.DK = append(st.DK, finding{Path: f.Path, Line: f.Line, Severity: sevDK, Title: f.Title})
			}
			continue
		}
		if !f.blocks() {
			count([]string{mark}, 1, 0, 0)
			fmt.Fprintf(&listed, "- %s\n", at)
			continue
		}
		free := func(e seen) bool { return e.is(f) && !slices.Contains(e.now, mark) }
		i := slices.IndexFunc(st.Seen, func(e seen) bool { return free(e) && slices.Contains(e.Titles, f.Title) }) // a later read may print the near finding first
		if i < 0 {
			i = slices.IndexFunc(st.Seen, free)
		}
		if i < 0 {
			i, st.Seen = len(st.Seen), append(st.Seen, seen{Path: f.Path})
		}
		e := &st.Seen[i]
		e.Line, e.Severity = f.Line, f.Severity // lines shift with each fix
		e.Failing = e.Failing || rd.proved && f.Failing != ""
		e.now = append(e.now, mark)
		if !slices.Contains(e.By, mark) {
			e.By = append(e.By, mark)
		}
		if !slices.Contains(e.Titles, f.Title) {
			e.Titles = append(e.Titles, f.Title)
		}
		hits[i] = append(hits[i], [3]string{at, f.Body, f.Failing})
	}
	// A later read does not see a file no commit touched, so a finding left
	// open there stands, printed or not (R26).
	touched := map[string]bool{}
	if r.since != "" {
		names, _ := command(ctx, "git", "diff", "--name-only", r.since+"..HEAD")
		for name := range strings.Lines(names) {
			touched[strings.TrimSpace(name)] = true
		}
	}
	for i := range st.Seen {
		e, hs := &st.Seen[i], hits[i]
		switch {
		case hs != nil:
		case e.Open && (r.since != "" && !touched[e.Path] || whole && !slices.ContainsFunc(e.By, func(m string) bool { return m == "" || m == proofMark || slices.Contains(readNow, m) })):
			hs = [][3]string{{fmt.Sprintf("%s:%d %s", e.Path, e.Line, e.Titles[len(e.Titles)-1]), "an earlier read found it, and no read since could find it gone"}}
		default:
			e.Open = false
			count(e.By, 1, 1, 0)
			continue
		}
		count(e.By, 1, 0, 0)
		why, declined := s.declined(e.Titles...)
		if e.Open = !declined; declined {
			count(e.By, 0, 0, 1)
		}
		for _, h := range hs {
			if declined {
				fmt.Fprintf(&listed, "- declined %s: %s\n", h[0], why)
				continue
			}
			refused = true
			fmt.Fprintf(&found, "%s\n  %s\n", h[0], h[1])
			if h[2] != "" {
				fmt.Fprintf(&found, "  failing test: %s\n", oneLine(h[2]))
			}
		}
	}
	listed.WriteString(dkLines(st.DK))
	judged, unmet := s.judged(clauses, rd.verdicts, unjudged(rd.verdicts, rd.unread))
	found.WriteString(unmet)
	if rd.readOnly != "" {
		listed.WriteString("read-only, no scratch copy: " + rd.readOnly + "\n")
	}
	var modes strings.Builder
	seconds := slices.DeleteFunc(slices.Sorted(maps.Keys(st.Modes)), func(m string) bool { return m == "" || m == proofMark })
	slices.SortStableFunc(seconds, func(a, b string) int { // the specialists' lines follow the second read's
		return cmp.Compare(strings.Count(a, specialistMark), strings.Count(b, specialistMark))
	})
	for _, m := range append([]string{proofMark, ""}, seconds...) {
		c := st.Modes[m]
		if c == nil || c.Spent == 0 && (m == "" || m == proofMark) { // a Claude read that cost nothing read nothing; a second read's line is kept only for a read that ran
			continue
		}
		fmt.Fprintf(&modes, "%s%s, $%.2f: %d findings, %d fixed, %d declined", c.Model, m, c.Spent, c.found, c.fixed, c.declined)
		if m == proofMark {
			failing := 0
			for _, e := range st.Seen {
				if e.Failing {
					failing++
				}
			}
			fmt.Fprintf(&modes, ", %d with a failing test", failing)
		}
		modes.WriteString(", via " + viaCLI + "\n")
	}
	section = modes.String() + rd.rated() + listed.String() + judged
	st.Section = section
	if j, err := json.Marshal(st); err == nil {
		_ = os.WriteFile(answered, j, 0o600) // unwritten, they go uncounted
	}
	said = found.String() + rd.String() + "\n"
	if refused || unmet != "" { // a refused push prints every finding its closing line counts, so none is hunted for in the logs (sdlc-2bnv)
		said = found.String() + listed.String() + rd.String() + "\n"
	}
	return section, said, refused || unmet != ""
}

// readAt says which commit a capped ship's open findings were read at and
// how many commits since were not read, since one of them may have fixed a
// finding listed: no read means none is dropped by guesswork (sdlc-r50k).
func readAt(ctx context.Context, read string) string {
	read = strings.TrimSpace(read)
	if read == "" {
		return "last read at a commit not kept; commits since may have fixed a finding below\n"
	}
	short, _ := command(ctx, "git", "rev-parse", "--short=12", read)
	at := cmp.Or(strings.TrimSpace(short), read)
	n, err := command(ctx, "git", "rev-list", "--count", read+"..HEAD")
	if _, anc := command(ctx, "git", "merge-base", "--is-ancestor", read, "HEAD"); anc != nil {
		err = anc
	}
	switch k, _ := strconv.Atoi(strings.TrimSpace(n)); {
	case err != nil:
		return "last read at " + at + ", not an ancestor of this head; commits since may have fixed a finding below\n"
	case k == 0:
		return "last read at " + at + ", this head\n"
	default:
		return "last read at " + at + "; " + plural(k, "commit") + " since " + wasWere(k) + " not read, so a finding below may be fixed already\n"
	}
}

// unjudged is why a clause is not judged, after its words: no verdict was
// printed, or how many were, unread counting those that could not be read
// (findings), and that none is on its words.
func unjudged(vs []verdict, unread int) string {
	switch n := len(vs) + unread; {
	case n == 0:
		return " (no verdict was printed)"
	case unread > 0:
		return " (" + plural(n, "verdict") + " " + wasWere(n) + " printed, " + strconv.Itoa(unread) + " of them unreadable; no readable one is on these words)"
	default:
		return " (" + plural(n, "verdict") + " " + wasWere(n) + " printed, none on these words)"
	}
}

// wasWere is the past of to be for n things.
func wasWere(n int) string {
	if n == 1 {
		return "was"
	}
	return "were"
}

// reviewRounds is the pre-push reads a branch gets: a builder stops looping
// in review, and its PR's reviewer reads what is still open.
const reviewRounds = 2

// capOpen heads the findings a capped ship leaves open, which a PR's reviewer
// must read.
const capOpen = "still open after the cap of two pre-push reviews:"

// proofMark follows the model on the section's line for reads in a scratch
// copy, so --outcomes counts those reads apart (proofReader).
const proofMark = "+test"

// modeReads is a branch's reads in one mode, in a scratch copy or read-only: the
// last one's model and what they all cost. The counts are this read's tally for
// the section's line, from the seen findings those reads made; they are not kept.
type modeReads struct {
	Model                  string  `json:"Model"`
	Spent                  float64 `json:"Spent"`
	found, fixed, declined int
}

// judged is the section's line for each clause, its verdict from vs, and
// what to print for each clause not met, or not judged, that no --despite
// names word for word; "" when there is none, so the push goes ahead. A
// verdict counts for a clause in the clause's words, or without its trailing
// test names, and prints the clause's words, which a --despite must name. Of
// several verdicts on a clause, one not met wins, whatever their order. A
// clause not judged says why after its words (unjudged).
func (s Ship) judged(clauses []string, vs []verdict, why string) (section, unmet string) {
	var b, u strings.Builder
	for _, c := range clauses {
		bare := trailingTests.ReplaceAllString(c, "")
		on := func(v verdict) bool { return v.Clause == c || v.Clause == bare }
		i := slices.IndexFunc(vs, func(v verdict) bool { return on(v) && !*v.Met })
		if i < 0 {
			i = slices.IndexFunc(vs, on)
		}
		line := "not judged: " + c + why
		if i >= 0 && i < len(vs) {
			v := vs[i]
			v.Clause = c
			line = v.String()
		}
		switch why, ok := s.declined(c); {
		case i >= 0 && i < len(vs) && *vs[i].Met:
			fmt.Fprintf(&b, "- %s\n", line)
		case ok:
			fmt.Fprintf(&b, "- declined, %s: %s\n", line, why)
		default:
			fmt.Fprintf(&b, "- %s\n", line)
			fmt.Fprintf(&u, "%s\n", line)
		}
	}
	return b.String(), u.String()
}

// seen is a P1 or P2 a read of the branch found: where it was last read,
// and each title it was read under, as the reviewer rewords it each read.
type seen struct {
	Path     string   `json:"Path"`
	Line     int      `json:"Line"`
	Severity string   `json:"Severity"`
	Titles   []string `json:"Titles"`
	Open     bool     `json:"Open"`    // the last read found it
	Failing  bool     `json:"Failing"` // a read proved it with a failing test
	By       []string `json:"By"`      // the modes whose reads found it (modeReads); it counts in each
	now      []string // the modes that report it in this read; a mode's second finding near it is another
}

// is reports whether f is the finding e: in its file, within 10 lines.
// Its limit: two readers' or two reads' findings within 10 lines in one file are one.
func (e seen) is(f finding) bool { return e.Path == f.Path && max(e.Line-f.Line, f.Line-e.Line) <= 10 }

// declined is the why of the --despite that names one of titles, if one does.
func (s Ship) declined(titles ...string) (string, bool) {
	for _, d := range s.Despite {
		for _, t := range titles {
			if why, ok := strings.CutPrefix(d, t+":"); ok && strings.TrimSpace(why) != "" {
				return strings.TrimSpace(why), true
			}
		}
	}
	return "", false
}

// dkLines is the section's line for each finding that left the PR for dk,
// as dkLine reads them back. Every section lists them, a read that failed
// too, since the body holds only the last section.
func dkLines(dk []finding) string {
	var b strings.Builder
	for _, d := range dk {
		fmt.Fprintf(&b, "- %s %s:%d %s\n", sevDK, d.Path, d.Line, d.Title)
	}
	return b.String()
}
