package main

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// measure is a North Star line: the measure's name and its value over the
// last 30 days, or, in none, why it has no data, and its value about 30
// days before; note is what the reader should know of how it was counted.
type measure struct {
	name        string
	now, before string
	none        string
	note        string
	readings    [3]starReading
}

// starReading is one figure of a measure over the last 30 days, as
// make northstar-readings prints it: its short name, its value as
// --outcomes prints it, or, with none, why it was not read, the direction
// sdlc's North Star wants it to go, and what it is read from.
type starReading struct {
	name, value, why, direction, source string
	bench                               string // the test bench's command; "" for none
}

// readingLines is a line for each reading in rs, read on day: the form every
// repo gives sdlc health, seven tab-separated fields (short name, value or
// "not read: <why>", direction, date read, source, evidence, test bench).
// The evidence is --outcomes, which prints the failures behind each value;
// the test bench is empty for a measure with none.
func readingLines(day string, rs ...starReading) string {
	var b strings.Builder
	for _, r := range rs {
		value := r.value
		if value == "" {
			value = "not read: " + r.why
		}
		fmt.Fprintf(&b, "%s\t%s\t%s\t%s\t%s\tbin/sdlc --outcomes\t%s\n", r.name, value, r.direction, day, r.source, r.bench)
	}
	return b.String()
}

// unread is m's readings with why set from m.none where m has no data.
func (m *measure) unread() []starReading {
	rs := []starReading{}
	for _, r := range m.readings {
		if r.name == "" {
			continue
		}
		if m.none != "" {
			r.value, r.why = "", m.none
		}
		rs = append(rs, r)
	}
	return rs
}

// monthAgo sets before to the values sdlc health kept for m's readings
// about 30 days before now: for each, the newest ledger reading of its
// name 28 to 35 days old in earlier, put in its form (a format taking the
// value), or "no earlier reading" when there is none for any (R71).
// Transcripts are kept 30 days, so they cannot give the month before.
func (m *measure) monthAgo(earlier []ledgerReading, now time.Time, forms ...string) {
	var parts []string
	var read time.Time
	for i, form := range forms {
		r, ok := readingBefore(earlier, m.readings[i].name, runDay(now), 28)
		if !ok {
			continue
		}
		if r.run.After(read) {
			read = r.run
		}
		if why, unread := strings.CutPrefix(r.value, "not read: "); unread {
			parts = append(parts, m.readings[i].name+" not read ("+why+")")
			continue
		}
		parts = append(parts, fmt.Sprintf(form, r.value))
	}
	m.before = "no earlier reading"
	if len(parts) > 0 {
		m.before = "about 30 days before, " + strings.Join(parts, ", ") + " (sdlc health, " + read.Format(time.DateOnly) + ")"
	}
}

// starLines is a line for each North Star measure in ms, in its order: its
// value over the last 30 days, or why it has no data, its note, and its
// value about 30 days before.
func starLines(ms ...measure) string {
	var b strings.Builder
	for i := range ms {
		m := &ms[i]
		if m.none != "" {
			fmt.Fprintf(&b, "North Star, %s: no data, %s", m.name, m.none)
		} else {
			fmt.Fprintf(&b, "North Star, %s: %s", m.name, m.now)
			if m.note != "" {
				fmt.Fprintf(&b, "; %s", m.note)
			}
		}
		if m.before != "" {
			fmt.Fprintf(&b, "; %s", m.before)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// prices is each model's API list price, in dollars a million tokens of
// input and of output. A cache write costs 1.25 times input, 2 times when
// cached for an hour, and a cache read 0.1 times. The rates are those
// Claude Code's own cost-state lines give (2026-10-24). Fable 5.2 has no
// such line or published rate here, so it is priced as Fable 5.1.
var prices = map[string][2]float64{
	"claude-fable-5-2":          {10, 50},
	"claude-fable-5-1":          {10, 50},
	"claude-opus-5-5":           {4, 20},
	"claude-sonnet-5-5":         {2, 10},
	"claude-sonnet-5":           {2, 10},
	"claude-haiku-5-5":          {0.1, 0.5},
	"claude-haiku-4-5-20251001": {1, 5},
}

// price is what the usage u of a reply by model costs at the list prices
// above; 0 for a model not in the table.
func (u *tokens) price(model string) float64 {
	p := prices[model]
	return (float64(u.Input)*p[0] + float64(u.Output)*p[1] + float64(u.Write-u.Cache.Hour)*1.25*p[0] + float64(u.Cache.Hour)*2*p[0] + float64(u.Read)*0.1*p[0]) / 1e6
}

// gapLimit is the longest gap between a transcript's lines that counts as
// session time.
const gapLimit = 30 * time.Minute

// sessions is what readSessions read of a transcript folder: each
// transcript, by file, those subagents wrote with them, and how many it
// could not read.
type sessions struct {
	files      []string
	ts         []transcript
	unreadable int
}

// withDK reports whether session i is one dk was in: not a subagent's or a
// headless claude's.
func (s sessions) withDK(i int) bool {
	return !s.ts[i].headless && filepath.Base(filepath.Dir(s.files[i])) != "subagents"
}

// readSessions reads each transcript in folders, its sessions' subagents
// with them, last written in the 30 days before now; one it cannot read is
// skipped and counted.
func readSessions(now time.Time, folders ...string) sessions {
	var s sessions
	var all, files []string
	for _, folder := range folders {
		top, _ := filepath.Glob(filepath.Join(folder, "*.jsonl"))
		subs, _ := filepath.Glob(filepath.Join(folder, "*", "subagents", "*.jsonl"))
		all = append(append(all, top...), subs...)
	}
	for _, f := range all {
		fi, err := os.Stat(f) //nolint:gosec // a transcript under the user's own ~/.claude/projects
		switch {
		case err != nil || !fi.Mode().IsRegular():
			s.unreadable++
		case now.Sub(fi.ModTime()) < 30*24*time.Hour: // older holds no line in the window
			files = append(files, f)
		}
	}
	ts := make([]transcript, len(files))
	errs := make([]error, len(files))
	_ = inParallel(len(files), func(i int) error {
		ts[i], errs[i] = readTranscript(files[i])
		return nil
	})
	for i, f := range files {
		if errs[i] != nil {
			s.unreadable++
			continue
		}
		s.files = append(s.files, f)
		s.ts = append(s.ts, ts[i])
	}
	return s
}

// window is which 30-day window before now at falls in: 0 the last, 1 the
// one before, -1 neither.
func window(at, now time.Time) int {
	age := now.Sub(at)
	if age < 0 || age >= 60*24*time.Hour {
		return -1
	}
	return int(age / (30 * 24 * time.Hour))
}

// lastMonth reports whether at falls in the 30 days before now.
func lastMonth(at, now time.Time) bool { return window(at, now) == 0 }

// valueMeasure is beads closed per session hour, dk's minutes (dkMinutes)
// and list-price dollars per closed bead in the 30 days before now, over the
// sessions in s, subagents with them, and the beads in closed, beside the
// readings sdlc health kept in earlier about 30 days before (monthAgo). A
// gap counts if the line that ends it is in the window, a reply's tokens if the reply is, a bead if its
// closed_at is. A reply with no usage leaves the dollars with no data,
// saying why; a model not in prices leaves out only its own replies, and
// says so.
func valueMeasure(s sessions, closed []bead, earlier []ledgerReading, now time.Time) measure {
	m := measure{name: "dk's attention and cost", readings: [3]starReading{
		{name: "dk's attention: minutes per closed bead", why: "no closed bead in the last 30 days", direction: dirDown, source: "Claude Code transcripts and bd closed beads"},
		{name: "cost", why: "no list-price dollar or closed bead in the last 30 days", direction: dirDown, source: "Claude Code transcripts priced at API list rates, not dk's bill, and bd closed beads", bench: "bin/sdlc cost-bench"},
	}}
	m.monthAgo(earlier, now, "%s of dk's minutes a closed bead", "$%s a closed bead at list price")
	var hours, dollars float64
	var beads int
	var noDollars, unpriced []string
	headless := 0
	for i := range s.ts {
		t := &s.ts[i]
		if t.headless {
			headless++
		}
		slices.SortFunc(t.times, time.Time.Compare)
		for j := 1; j < len(t.times); j++ {
			if gap := t.times[j].Sub(t.times[j-1]); gap <= gapLimit && lastMonth(t.times[j], now) {
				hours += gap.Hours()
			}
		}
		for _, r := range t.replies {
			if !lastMonth(r.at, now) {
				continue
			}
			_, ok := prices[r.model]
			switch {
			case r.used == nil:
				noDollars = append(noDollars, "a reply in "+filepath.Base(s.files[i])+" has no usage")
			case !ok:
				unpriced = append(unpriced, r.model)
			default:
				dollars += r.used.price(r.model)
			}
		}
	}
	for ib := range closed {
		b := &closed[ib]
		if at, err := time.Parse(time.RFC3339, b.ClosedAt); err == nil && lastMonth(at, now) {
			beads++
		}
	}
	noDollars = slices.Compact(slices.Sorted(slices.Values(noDollars)))
	unpriced = slices.Compact(slices.Sorted(slices.Values(unpriced)))
	if hours == 0 {
		m.none = "no session time in the last 30 days"
	} else {
		m.now = fmt.Sprintf("%d beads closed in %.1f session hours, %.2f an hour", beads, hours, float64(beads)/hours)
		if beads > 0 {
			m.readings[0].value = fmt.Sprintf("%.1f", dkMinutes(s, now)/float64(beads))
			m.now += ", " + m.readings[0].value + " of dk's minutes a closed bead"
			m.now += fmt.Sprintf(" (p90 %.1f)", p90(slices.Collect(maps.Values(beadMinutes(s, closed, now)))))
		}
		if len(noDollars) == 0 && dollars > 0 {
			m.now += fmt.Sprintf(", and %.3f a list-price dollar ($%.2f at API list price, not dk's bill", float64(beads)/dollars, dollars)
			if beads > 0 {
				each := fmt.Sprintf("%.2f", dollars/float64(beads))
				m.now += ", $" + each + " a closed bead"
				m.readings[1].value = each
			}
			m.now += ")"
		}
		m.now += " in the last 30 days"
	}
	var notes []string
	if len(noDollars) > 0 {
		notes = append(notes, "no data for dollars: "+strings.Join(noDollars, ", "))
		m.readings[1].why = "no data for dollars: " + strings.Join(noDollars, ", ")
	}
	if len(unpriced) > 0 {
		notes = append(notes, "dollars leave out the replies of "+strings.Join(unpriced, ", ")+", not in the price table")
	}
	if s.unreadable > 0 {
		notes = append(notes, fmt.Sprintf("%d unreadable transcripts skipped", s.unreadable))
	}
	if headless > 0 {
		notes = append(notes, fmt.Sprintf("%d headless sessions counted, as no transcript names the session that started one", headless))
	}
	m.note = strings.Join(notes, "; ")
	return m
}

// replyCap is the most of one gap, from Claude's reply to dk's next, that
// counts as dk's time: a reply read on return from a break still costs a
// read, and the rest of a longer gap is time away.
const replyCap = 10 * time.Minute

// dkMinutes is dk's minutes in the 30 days before now over the sessions in
// s he was in (sessionMinutes).
func dkMinutes(s sessions, now time.Time) float64 {
	var spent time.Duration
	for i := range s.ts {
		if s.withDK(i) {
			spent += sessionMinutes(&s.ts[i], now)
		}
	}
	return spent.Minutes()
}

// sessionMinutes is dk's time in the 30 days before now in session t: for
// each reply of his, the time since Claude's last reply before it or his
// own reply after that, at most replyCap. A reply with none before it, a
// session's first prompt, counts nothing; agent time is cost, not this.
func sessionMinutes(t *transcript, now time.Time) time.Duration {
	var spent time.Duration
	said := make([]time.Time, 0, len(t.replies))
	for _, r := range t.replies {
		said = append(said, r.at)
	}
	slices.SortFunc(said, time.Time.Compare)
	his := make([]time.Time, 0, len(t.answers))
	for _, a := range t.answers {
		his = append(his, a.at)
	}
	slices.SortFunc(his, time.Time.Compare)
	var prev time.Time // dk's reply before this one: a wait is counted once
	for _, at := range his {
		j, _ := slices.BinarySearchFunc(said, at, time.Time.Compare)
		if j > 0 && lastMonth(at, now) {
			spent += min(at.Sub(later(said[j-1], prev)), replyCap)
		}
		prev = at
	}
	return spent
}

// beadMinutes is dk's minutes for each bead in closed that closed in the 30 days
// before now, by id: each session of his split evenly among the beads
// closed while it ran, between two of its lines at most gapLimit apart; 0
// for a bead closed in none.
func beadMinutes(s sessions, closed []bead, now time.Time) map[string]float64 {
	out := map[string]float64{}
	at := map[string]time.Time{}
	for i := range closed {
		if c, err := time.Parse(time.RFC3339, closed[i].ClosedAt); err == nil && lastMonth(c, now) {
			out[closed[i].ID], at[closed[i].ID] = 0, c
		}
	}
	for i := range s.ts {
		t := &s.ts[i]
		if !s.withDK(i) {
			continue
		}
		times := slices.SortedFunc(slices.Values(t.times), time.Time.Compare)
		var in []string
		for id, c := range at {
			if j, found := slices.BinarySearchFunc(times, c, time.Time.Compare); found || j > 0 && j < len(times) && times[j].Sub(times[j-1]) <= gapLimit {
				in = append(in, id)
			}
		}
		if len(in) == 0 {
			continue
		}
		share := sessionMinutes(t, now).Minutes() / float64(len(in))
		for _, id := range in {
			out[id] += share
		}
	}
	return out
}

// p90 is the 90th percentile of vs by nearest rank; 0 for none.
func p90(vs []float64) float64 {
	if len(vs) == 0 {
		return 0
	}
	vs = slices.Sorted(slices.Values(vs))
	return vs[(len(vs)*9+9)/10-1]
}

// costliest is the line naming the three beads in closed that closed in the 7
// days before now that took the most of dk's minutes (beadMinutes), each
// with its minutes; "" when none took any.
func costliest(s sessions, closed []bead, now time.Time) string {
	per := beadMinutes(s, closed, now)
	var ids []string
	for i := range closed {
		b := &closed[i]
		if c, err := time.Parse(time.RFC3339, b.ClosedAt); err == nil && now.Sub(c) < 7*24*time.Hour && per[b.ID] > 0 {
			ids = append(ids, b.ID)
		}
	}
	slices.SortFunc(ids, func(a, b string) int { return cmp.Or(cmp.Compare(per[b], per[a]), strings.Compare(a, b)) })
	if len(ids) == 0 {
		return ""
	}
	parts := make([]string, 0, 3)
	for i, id := range ids[:min(3, len(ids))] {
		unit := ""
		if i == 0 {
			unit = " minutes"
		}
		parts = append(parts, fmt.Sprintf("%s %.1f%s", id, per[id], unit))
	}
	return "North Star, dk's costliest beads in the last 7 days: " + strings.Join(parts, ", ") + "\n"
}

// later is the later of a and b.
func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// asksMeasure is dk's replies, and the share of them that only confirmed
// the recommendation before them, in the 30 days before now, over the
// sessions in s dk was in: not a subagent's or a headless claude's, beside
// the reading sdlc health kept in earlier about 30 days before (monthAgo).
// A reply in a session where sdlc:charter or sdlc:triage ran never counts
// as only confirming. It gives counts, never a question's or a reply's
// text (NFR-11).
func asksMeasure(s sessions, earlier []ledgerReading, now time.Time) measure {
	m := measure{name: "dk's attention: replies that only confirmed", readings: [3]starReading{
		{name: "dk's attention: replies that only confirmed (%)", why: "no reply of dk's in the last 30 days", direction: dirDown, source: "Claude Code transcripts"},
	}}
	m.monthAgo(earlier, now, "%s%%")
	var replies, unneeded int
	for i := range s.ts {
		t := &s.ts[i]
		if !s.withDK(i) {
			continue
		}
		for _, a := range t.answers {
			if lastMonth(a.at, now) {
				replies++
				if a.confirm && !t.grilled {
					unneeded++
				}
			}
		}
	}
	if s.unreadable > 0 {
		m.note = fmt.Sprintf("%d unreadable transcripts skipped", s.unreadable)
	}
	if replies == 0 {
		m.none = "no reply of dk's in the last 30 days"
		if m.note != "" {
			m.none += "; " + m.note
		}
		return m
	}
	share := strconv.Itoa(unneeded * 100 / replies)
	m.readings[0].value = share
	m.now = fmt.Sprintf("%d of %d replies only confirmed a recommendation (%s%%) in the last 30 days", unneeded, replies, share)
	return m
}

// reworkMeasure is the share of prs reworked (rework), by when each merged:
// in the 30 days before now, and in the 30 before those.
func reworkMeasure(prs []pr, rework map[int]string, now time.Time) measure {
	m := measure{name: "rework, DORA's deployment rework rate"}
	var redone, total [2]int
	for ip := range prs {
		p := &prs[ip]
		w := window(p.MergedAt, now)
		if w < 0 {
			continue
		}
		total[w]++
		if _, ok := rework[p.Number]; ok {
			redone[w]++
		}
	}
	if total[0]+total[1] == 0 {
		m.none = "no PR merged in the last 60 days"
		return m
	}
	m.now, m.before = "no PR merged in the last 30 days", "none in the 30 before"
	if total[0] > 0 {
		m.now = fmt.Sprintf("%d of %d PRs reworked in the last 30 days", redone[0], total[0])
	}
	if total[1] > 0 {
		m.before = fmt.Sprintf("%d of %d in the 30 before", redone[1], total[1])
	}
	return m
}

// merge is a PR merged to main: when, its first commit's author date and
// the files it changed.
type merge struct {
	MergedAt time.Time `json:"mergedAt"`
	Commits  struct {
		Nodes []struct {
			Commit struct {
				Authored time.Time `json:"authoredDate"`
			} `json:"commit"`
		} `json:"nodes"`
	} `json:"commits"`
	Files struct {
		Nodes []struct {
			Path string `json:"path"`
		} `json:"nodes"`
	} `json:"files"`
}

// merges is each PR merged to main in the 30 days before now, with its
// first commit and its files: one GraphQL search, as gh pr list --json
// commits asks GitHub for more nodes than it allows.
func merges(ctx context.Context, now time.Time) ([]merge, error) {
	q := "repo:{owner}/{repo} is:pr is:merged base:" + branchMain + " merged:>=" + now.AddDate(0, 0, -30).UTC().Format(time.DateOnly)
	return searchPRs[merge](ctx, q, "mergedAt commits(first: 1) { nodes { commit { authoredDate } } } files(first: 100) { nodes { path } }")
}

// deliveryMeasure is DORA's deployment frequency, PRs merged to main a
// week, and lead time for changes, the median hours from a PR's first
// commit to its merge, over ms merged in the 30 days before now, beside the
// readings sdlc health kept in earlier about 30 days before (monthAgo). A
// merge is our deploy: the next session installs it. Deployment frequency
// is a guardrail, held flat: its reading's value starts with the count of
// its flags (guardrail), so health ranks it only when one is raised or
// cleared, and it has no test bench.
func deliveryMeasure(ms []merge, earlier []ledgerReading, now time.Time) measure {
	m := measure{name: "deployment frequency and lead time for changes", readings: [3]starReading{
		{name: "deployment frequency", direction: dirFlat, source: "gh merged PRs and their files"},
		{name: "lead time for changes (hours)", direction: dirDown, source: "gh merged PRs and their first commits"},
	}}
	m.monthAgo(earlier, now, "deployment frequency %s", "%s hours lead time")
	var leads []float64
	var recent []merge
	for i := range ms {
		g := &ms[i]
		if !lastMonth(g.MergedAt, now) {
			continue
		}
		recent = append(recent, *g)
		if c := g.Commits.Nodes; len(c) > 0 {
			leads = append(leads, g.MergedAt.Sub(c[0].Commit.Authored).Hours())
		}
	}
	n := len(recent)
	if n == 0 {
		m.none = "no PR merged to main in the last 30 days"
		return m
	}
	rate := fmt.Sprintf("%.1f", float64(n)*7/30)
	flags := guardrail(recent, now)
	m.readings[0].value = fmt.Sprintf("%d flags, %s PRs merged a week", len(flags), rate)
	m.now = fmt.Sprintf("%d PRs merged to main (%s a week) in the last 30 days", n, rate)
	if len(leads) == 0 {
		m.readings[1].why = "no merged PR has a commit"
	} else {
		slices.Sort(leads)
		median := (leads[(len(leads)-1)/2] + leads[len(leads)/2]) / 2
		m.readings[1].value = fmt.Sprintf("%.1f", median)
		m.now += fmt.Sprintf(", %s hours from first commit to merge, the median of %d", m.readings[1].value, len(leads))
	}
	if len(flags) == 0 {
		flags = []string{"no sharp change, no file in more than a quarter of merged PRs"}
	}
	m.now += "; guardrail: " + strings.Join(flags, "; ")
	return m
}

// guardrail is deployment frequency's flags over ms, the PRs merged in the
// 30 days before now: a sharp change, when the last 7 days' merges are
// under half or over twice the weekly mean of the 21 days before them; and
// a hotspot, when the file the most of ms changed, test files and the spec (SPEC.md,
// spec/) aside, as every bead touches them, was changed by more than a quarter of
// them and at least hotspotPRs.
func guardrail(ms []merge, now time.Time) []string {
	var flags []string
	week, before := 0, 0
	byPath := map[string]int{}
	for i := range ms {
		switch age := now.Sub(ms[i].MergedAt); {
		case age < 7*24*time.Hour:
			week++
		case age < 28*24*time.Hour:
			before++
		}
		for _, f := range ms[i].Files.Nodes {
			if !strings.HasSuffix(f.Path, "_test.go") && f.Path != "SPEC.md" && !strings.HasPrefix(f.Path, "spec/") {
				byPath[f.Path]++
			}
		}
	}
	mean := float64(before) / 3
	switch w := float64(week); {
	case w < mean/2:
		flags = append(flags, fmt.Sprintf("%d PRs merged in the last 7 days, under half the %.1f a week of the 21 days before", week, mean))
	case w > 2*mean:
		flags = append(flags, fmt.Sprintf("%d PRs merged in the last 7 days, over twice the %.1f a week of the 21 days before", week, mean))
	}
	top, most := "", 0
	for path, c := range byPath {
		if c > most || c == most && path < top {
			top, most = path, c
		}
	}
	if most >= hotspotPRs && 4*most > len(ms) {
		flags = append(flags, fmt.Sprintf("%s changed by %d of %d merged PRs (%d%%), more than a quarter", top, most, len(ms), most*100/len(ms)))
	}
	return flags
}

// hotspotPRs is the fewest merged PRs one file must be in to be a hotspot:
// in a quiet month, 2 of 5 is no pile-up.
const hotspotPRs = 8

// sizeMeasure is the system's size at HEAD, each count beside its value at
// the last commit on main 30 days before now or older (size), from git alone.
func sizeMeasure(ctx context.Context, now time.Time) measure {
	m := measure{name: "size", readings: [3]starReading{
		{name: "size: engine lines", direction: dirFlat, source: "git"},
		{name: "size: SPEC words", direction: dirFlat, source: "git"},
		{name: "size: skills", direction: dirFlat, source: "git"},
	}}
	at, err := size(ctx, "HEAD")
	if err != nil {
		m.none = err.Error()
		return m
	}
	rev, err := command(ctx, "git", "rev-list", "-1", "--first-parent", "--before="+now.AddDate(0, 0, -30).Format(time.RFC3339), branchMain)
	if err != nil {
		m.none = err.Error()
		return m
	}
	var then [5]int
	if rev != "" {
		if then, err = size(ctx, rev); err != nil {
			m.none = err.Error()
			return m
		}
	}
	names := []string{"lines of Go code", "lines of test Go code", "requirements", "words of SPEC.md", "skills"}
	parts := make([]string, len(names))
	for i, name := range names {
		old := "none 30 days ago"
		if rev != "" {
			old = fmt.Sprintf("%d 30 days ago", then[i])
		}
		parts[i] = fmt.Sprintf("%d %s (%s)", at[i], name, old)
	}
	m.now = strings.Join(parts, ", ")
	for i, n := range []int{at[0], at[3], at[4]} {
		m.readings[i].value = strconv.Itoa(n)
	}
	return m
}

// size is the system's size at rev: the lines of non-test and of test Go code
// in cmd/sdlc/, neither blank nor starting with //, the spec's numbered requirements and words (SPEC.md and the
// requirements files under spec/), and the skills,
// each a directory under skills/.
func size(ctx context.Context, rev string) ([5]int, error) {
	var n [5]int
	for i, paths := range [][]string{{"cmd/sdlc/*.go", ":!cmd/sdlc/*_test.go"}, {"cmd/sdlc/*_test.go"}} {
		counts, err := command(ctx, "git", append([]string{"grep", "-c", "-v", "-E", `^[[:space:]]*(//|$)`, rev, "--"}, paths...)...)
		if err != nil && !strings.Contains(err.Error(), "exit status 1") { //nolint:gocritic // git grep exits 1 for no line of Go code; the error has no type to test
			return n, err
		}
		for line := range strings.Lines(counts) {
			c, _ := strconv.Atoi(strings.TrimSpace(line[strings.LastIndex(line, ":")+1:]))
			n[i] += c
		}
	}
	files, err := command(ctx, "git", "ls-tree", "--name-only", rev, "spec/")
	if err != nil {
		return n, err
	}
	blobs := []string{"show", rev + ":SPEC.md"}
	for f := range strings.FieldsSeq(files) {
		if strings.HasSuffix(f, ".md") {
			blobs = append(blobs, rev+":"+f)
		}
	}
	spec, err := command(ctx, "git", blobs...)
	if err != nil {
		return n, err
	}
	skills, err := command(ctx, "git", "ls-tree", "-d", "--name-only", rev, "skills/")
	if err != nil {
		return n, err
	}
	n[2], n[3], n[4] = len(requirement.FindAllString(spec, -1)), len(strings.Fields(spec)), len(strings.Fields(skills))
	return n, nil
}

// requirement finds a numbered requirement in the spec: "**R12.**" at the
// start of a line.
var requirement = regexp.MustCompile(`(?m)^\*\*R\d+\.\*\*`)
