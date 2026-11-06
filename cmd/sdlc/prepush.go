package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
)

// review has a fresh Claude read the branch against origin/main before
// the push, and returns the PR body's Pre-push review section, what to
// print, and whether the push is refused: while a P1 or P2 is not declined
// by a --despite naming one of its titles, or one of clauses is judged not
// met, or not judged, and not declined by a --despite naming it word for
// word (R26). The section lists each clause's verdict. What it prints ends in the
// review's closing line, which carries its cost for the sweep. A review that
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
// branch, a rebase or not, it reads nothing and refuses nothing (capped): the
// section is the last read's, then each P1 and P2 still open (sdlc-kmjg.9).
func (s Ship) review(ctx context.Context, branch string, clauses []string) (section, said string, refused, capped bool) {
	answered := reviewPath(branch, ".answered")
	var st struct {
		Spent   float64               `json:"Spent"` // what reads cost before Modes was kept, which the next read's mode takes
		Modes   map[string]*modeReads `json:"Modes"`
		Seen    []seen                `json:"Seen"`
		Read    string                `json:"Read"`    // the commit the last read reached
		Rounds  int                   `json:"Rounds"`  // the reads that ran
		Section string                `json:"Section"` // the last read's section
		P3s     []finding             `json:"P3s"`     // the Gemini read's P3s
		Gemini  bool                  `json:"Gemini"`  // Gemini's last read finished
	}
	if readJSON(answered, &st) != nil {
		n, _ := os.ReadFile(answered)
		_, _ = fmt.Sscan(string(n), new(int), &st.Spent) // an older file holds a count and the cost
	}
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
			section += capOpen + "\n" + open.String()
		}
		said = fmt.Sprintf("not reviewed: %d rounds ran on %s, so the PR lists what is open\n", st.Rounds, branch)
		return section, said + open.String(), false, true
	}
	r := Review{Base: "origin/main", branch: branch, clauses: clauses, vault: s.vault, proving: true}
	if st.Read != "" {
		if _, err := command(ctx, "git", "merge-base", "--is-ancestor", st.Read, "HEAD"); err == nil { // a rebase gets a whole read
			r.since, r.earlier = st.Read, st.Seen
		}
	}
	head, _ := command(ctx, "git", "rev-parse", "HEAD") // "" gets the next read a whole one
	rd, err := r.review(ctx)
	if err != nil { // an outage refuses nothing, but the section shows each clause unjudged
		judged, _ := s.judged(clauses, nil)
		return "review did not run: " + err.Error() + "\n" + rd.rated() + judged, "not reviewed: " + err.Error() + "\n", false, false
	}
	if rd.model == "" {
		return rd.rated(), "", false, false // nothing ran, so nothing to say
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
	st.Modes[mark].Spent += rd.cost + st.Spent
	st.Spent = 0
	for i := range st.Seen {
		if st.Seen[i].By == nil { // kept before By was
			st.Seen[i].By = []string{mark}
		}
	}
	count := func(by []string, found, fixed, declined int) {
		for _, m := range by {
			st.Modes[m].found += found
			st.Modes[m].fixed += fixed
			st.Modes[m].declined += declined
		}
	}
	st.Read = head
	var found, listed strings.Builder
	gem, unread := st.P3s, r.since == "" // Gemini reads a medium or high branch once, and again after a rebase or a failed read; its P3s are listed each read, and its open findings stand on a whole read it did not make
	if lvl, _, _ := strings.Cut(rd.rating, ":"); (lvl == levelMedium || lvl == levelHigh) && (!st.Gemini || unread) {
		gctx, cancel := context.WithTimeout(ctx, reviewWait)
		defer cancel()
		consult := cmp.Or(os.Getenv("CLAUDE_CONFIG_DIR"), os.Getenv("HOME")+"/.claude") + "/plugins/marketplaces/cc-plugins/plugins/dispatch/scripts/consult.sh"
		g, err := r.readBy(gctx, reader{name: geminiName, model: geminiName, ext: ".gemini", argv: []string{consult, "--job", "pre-push", "--agent", "gemini", "--base", r.Base}, answer: func(out io.Reader) (string, float64) {
			b, _ := io.ReadAll(out)
			if strings.TrimSpace(string(b)) == "" { // consult that never started, or stopped before it printed, reached no Gemini
				return "", 0
			}
			return string(b), 0.50 // an estimate: consult reports no cost
		}})
		st.Modes[geminiName] = &modeReads{Spent: g.cost + cmp.Or(st.Modes[geminiName], &modeReads{}).Spent} // a read that ran is priced, finished or not
		if st.Gemini = err == nil; err != nil {
			fmt.Fprintf(&listed, "gemini did not read: %s\n", oneLine(err.Error()))
		} else {
			unread, gem, st.P3s = false, g.findings, slices.DeleteFunc(slices.Clone(g.findings), finding.blocks)
		}
	}
	hits := map[int][][3]string{} // this read's reports of each seen finding (where, what, its failing test): one a reader, so both readers' reports of one finding count once for each
	for n, f := range append(slices.Clone(rd.findings), gem...) {
		mark, at := mark, fmt.Sprintf("%s %s:%d %s", f.Severity, f.Path, f.Line, f.Title)
		if n >= len(rd.findings) {
			mark, at = geminiName, geminiName+" "+at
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
		case e.Open && (r.since != "" && !touched[e.Path] || unread && slices.Equal(e.By, []string{geminiName})):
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
	judged, unmet := s.judged(clauses, rd.verdicts)
	found.WriteString(unmet)
	if rd.readOnly != "" {
		listed.WriteString("read-only, no scratch copy: " + rd.readOnly + "\n")
	}
	var modes strings.Builder
	for _, m := range []string{proofMark, "", geminiName} {
		c := st.Modes[m]
		if c == nil || c.Spent == 0 { // a read that cost nothing read nothing: consult absent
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
		modes.WriteString("\n")
	}
	section = modes.String() + rd.rated() + listed.String() + judged
	st.Section = section
	if j, err := json.Marshal(st); err == nil {
		_ = os.WriteFile(answered, j, 0o600) // unwritten, they go uncounted
	}
	said = found.String() + rd.String() + "\n"
	return section, said, refused || unmet != "", false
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
// several verdicts on a clause, one not met wins, whatever their order.
func (s Ship) judged(clauses []string, vs []verdict) (section, unmet string) {
	var b, u strings.Builder
	for _, c := range clauses {
		bare := trailingTests.ReplaceAllString(c, "")
		on := func(v verdict) bool { return v.Clause == c || v.Clause == bare }
		i := slices.IndexFunc(vs, func(v verdict) bool { return on(v) && !*v.Met })
		if i < 0 {
			i = slices.IndexFunc(vs, on)
		}
		line := "not judged: " + c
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
