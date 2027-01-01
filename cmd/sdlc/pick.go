package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"
)

// ghRetries is how long the sweep waits before each new try of a GitHub read
// that got no answer: an unattended sweep that ends on one slow answer leaves
// its ready beads until someone starts it again (sdlc-uzf6).
var ghRetries = []time.Duration{2 * time.Second, 6 * time.Second}

// retrySlow is note, a source's note from its first read ("" when it
// answered), or, while the note says GitHub was slow, the note of read run
// again after each of ghRetries.
func retrySlow(ctx context.Context, note string, read func() string) string {
	for _, wait := range ghRetries {
		if !slow(note) {
			break
		}
		select {
		case <-ctx.Done():
			return note
		case <-time.After(wait):
		}
		note = read()
	}
	return note
}

// slow is whether a source's note says a read gave no answer in time:
// sdlc's own wait for GitHub or bd ran out (why), or gh's or git's own network read timed
// out, which git and ssh word "timed out".
func slow(note string) bool {
	return strings.Contains(note, "no answer in ") || strings.Contains(note, "timeout") || strings.Contains(note, "timed out")
}

// closeMergedBeads closes each bead a merged PR closes, as the report does,
// so a PR dk merged on GitHub since the last banner is not built again
// (sdlc-sow.21). unclosed is those bd did not close, as over an open child
// or blocker, or as its PR left a clause unticked (waitsFor): the sweep
// must not build them again, and builds the others (sdlc-651u). When gh or bd cannot say which beads merged, it says why and
// nothing is built: one of them would be built again. Given an id, it
// reads only the merged PRs of inScope's beads, and closes only those.
func closeMergedBeads(ctx context.Context, id string) (said []string, unclosed map[string]bool, err error) {
	merged, note := mergedPRs(ctx, mergedWait)
	if note = retrySlow(ctx, note, func() (n string) { merged, n = mergedPRs(ctx, mergedWait); return n }); note != "" {
		return nil, nil, errors.New(note)
	}
	var open []bead
	if err := bdJSON(ctx, &open, "list", "--limit", "0"); err != nil {
		return nil, nil, err
	}
	if id != "" { // another epic's PRs and beads are its own sweep's
		// scope walks closed beads too: an open bead under a closed one, as
		// triage's split leaves, is still the epic's
		_, in, err := scope(ctx, id)
		if err != nil {
			return nil, nil, err
		}
		open = slices.DeleteFunc(open, func(b bead) bool { return !in[b.ID] })
		merged = slices.DeleteFunc(merged, func(p pr) bool {
			return !slices.ContainsFunc(closes(p.Body), func(c string) bool { return in[c] })
		})
	}
	freeReopened(ctx, open)
	said, kept, ok := closeMerged(ctx, merged, open, mergedWait) // a history took 7.3s on a loaded Mac
	unclosed = map[string]bool{}
	maps.Copy(unclosed, kept)
	for i := range open { // one whose PR merged before those mergedPRs reads
		if w := waitsFor(open[i]); w != "" && !unclosed[open[i].ID] && !slices.ContainsFunc(said, func(l string) bool { return strings.HasPrefix(l, "closed "+open[i].ID+":") }) {
			said = append(said, staysUntil("", open[i].ID, w))
			unclosed[open[i].ID] = true
		}
	}
	if !ok {
		return said, unclosed, errors.New("a merged PR's bead is still open")
	}
	return said, unclosed, nil
}

// sweepBead is the bead to build next: the one the banner would name on
// the epic, else any ready bead in the repo (sdlc-ta5: a bead with no epic
// is work too), else an epic whose beads have all closed, to check against
// its goal (sdlc-2o8). Left out: other epics, needs-dk beads, those tried
// this sweep, those unclosed though their PR merged, which hold no epic,
// those already in an open PR and those whose epic has
// another bead in progress or in an open PR. When nothing is left,
// skipped says why each open bead not built this sweep was passed over,
// one each. Given an id, it picks only from inScope's beads, and an epic's
// id is the epic it builds; every bead still counts toward a busy epic. A
// read of GitHub that gets no answer is tried again (retrySlow); when the
// PRs in other repos still get no answer, it says so on out and picks
// from the PRs it could read, since few beads ship from another repo; any
// other failure of that read stops it.
func sweepBead(ctx context.Context, out io.Writer, tried, unclosed, building map[string]bool, leftDK map[int]bool, id string) (b bead, ok bool, skipped []item, err error) {
	var bs beads
	var rerr error
	read := make(chan struct{})
	go func() { // side by side, as readBeads reads them
		rerr = bdJSON(ctx, &bs.ready, "ready", "--limit", "0")
		close(read)
	}()
	all, in, err := scope(ctx, id)
	<-read
	if err := errors.Join(err, rerr); err != nil {
		return bead{}, false, nil, err
	}
	bs.all = all
	if id != "" {
		bs.ready = slices.DeleteFunc(bs.ready, func(b bead) bool { return !in[b.ID] })
	}
	prs, note := openPRs(ctx)
	if note = retrySlow(ctx, note, func() (n string) { prs, n = openPRs(ctx); return n }); note != "" {
		return bead{}, false, nil, fmt.Errorf("%s", note)
	}
	// a bead shipped from another repo is in review there, not to build again
	readElsewhere := func() (elsewhere []pr, note string) {
		elsewhere, err := elsewherePRs(ctx, mergedWait)
		if err != nil {
			return elsewhere, err.Error()
		}
		return elsewhere, ""
	}
	elsewhere, note := readElsewhere()
	switch note = retrySlow(ctx, note, func() (n string) {
		again, n := readElsewhere()
		elsewhere = append(elsewhere, again...) // a try that finds less hides no PR an earlier one found
		return n
	}); {
	case note != "" && !slow(note): // a refusal would come again, and the bead may be in review there
		return bead{}, false, nil, errors.New(note)
	case note != "":
		if err := write(out, note+"; building from the PRs it could read\n"); err != nil {
			return bead{}, false, nil, err
		}
	}
	prs = append(prs, elsewhere...)
	st := state{me: actor(ctx)}
	epic, found := bs.epic()
	if id != "" {
		epic = indexBeads(bs.all)[id]
		found = epic.Type == typeEpic
		if epic.Status != statusClosed && in[id] {
			st.open = []bead{epic} // a bead's own sweep takes it up in progress too
		}
	}
	if found {
		st = epicState(st.me, epic, bs)
	}
	// a merged bead bd will not close is passed over as a tried one is
	tried = maps.Clone(tried)
	if tried == nil {
		tried = map[string]bool{}
	}
	maps.Copy(tried, unclosed)
	// an epic its checker kept open until a date is checked again on it;
	// a sweep of one id keeps only its own
	cands := bs.all
	if id != "" {
		cands = slices.DeleteFunc(slices.Clone(bs.all), func(b bead) bool { return !in[b.ID] })
	}
	tried, kept := keptEpics(ctx, bs.all, cands, prs, tried, time.Now().Format(time.DateOnly))
	st.building, st.unclosed, st.all, st.leftDK = building, unclosed, bs.all, leftDK
	// a due bet or stalled bead goes first, as the banner's step names it
	// (R102, sdlc-jg91.5); a stalled bead is one with no PR, so only once every PR was read
	st.due = slices.DeleteFunc(dueOf(ctx, bs.all, note == ""), func(o owed) bool { return id != "" && !in[o.b.ID] })
	b, ok, skipped = pickBead(st, bs.ready, prs, tried, bs.all)
	if !ok {
		skipped = append(skipped, kept...)
		skipped = append(skipped, waitOnPRs(bs.all, cands, prs, tried, skipped, st.me)...)
		skipped = append(skipped, claimedPRs(cands, prs, tried, skipped, st)...)
	}
	return b, ok, skipped, nil
}

// waitOnPRs is each open bead of cands, not tried nor in skipped, that a
// bead in an open PR blocks: it is in no bd ready, so without it the sweep
// named no PR to wait on and ended while that PR's CI ran (sdlc-4ma3).
func waitOnPRs(all, cands []bead, prs []pr, tried map[string]bool, skipped []item, me string) []item {
	named, byID := idsOf(skipped), indexBeads(all)
	var left []item
	for k := range cands {
		b := &cands[k]
		// a bead this sweep would not build however its blocker lands is
		// not waited for: deferred, waiting on dk or held, stopped twice,
		// in its own PR or claimed by another, or under a deferred bead
		if b.Type == typeEpic || b.Status == statusClosed || b.Status == statusDeferred || parkedWhy(byID, *b) != "" || asksDK(all, byID, *b) || tried[b.ID] || named[b.ID] ||
			slices.Contains(b.Labels, stoppedTwice) ||
			prFor(prs, b.ID) != nil || (state{me: me}).heldElsewhere(*b) {
			continue
		}
		if why, n := blockedByPR(*b, prs, byID); why != "" {
			left = append(left, item{Kind: kindBead, ID: b.ID, Title: b.Title, Outcome: outcomeLeft, Why: why, PR: n})
		}
	}
	return left
}

// blockedByPR is why b waits on a bead that blocks it and is in an open PR,
// and that PR's number when it is in this repo; none when no such bead
// blocks it. A blocker bd lists closed holds nothing; one bd lists open
// and in no PR holds b past any PR, so none is named.
func blockedByPR(b bead, prs []pr, byID map[string]bead) (string, int) {
	why, n := "", 0
	for _, d := range b.Deps {
		if d.Type != "blocks" {
			continue
		}
		on, known := byID[d.On]
		if known && on.Status == statusClosed {
			continue
		}
		p := prFor(prs, d.On)
		switch {
		case p == nil && known:
			return "", 0
		case p != nil && why == "":
			why, n = "waits on "+d.On+" in PR "+p.ref(), localPR(p)
		}
	}
	return why, n
}

// idsOf is the set of ids of items.
func idsOf(items []item) map[string]bool {
	ids := map[string]bool{}
	for _, d := range items {
		ids[d.ID] = true
	}
	return ids
}

// claimedPRs is each bead of cands in progress in an open PR of this repo,
// not tried, not in skipped and not held by a live session: it is in no bd
// ready, so without it a sweep whose only work is that PR named no PR to
// wait on and ended while its CI ran (sdlc-sse3).
func claimedPRs(cands []bead, prs []pr, tried map[string]bool, skipped []item, st state) []item {
	named := idsOf(skipped)
	var left []item
	for k := range cands {
		b := &cands[k]
		if b.Type == typeEpic || b.Status != statusInProgress || tried[b.ID] || named[b.ID] || st.heldElsewhere(*b) {
			continue
		}
		if p := prFor(prs, b.ID); p != nil && localPR(p) != 0 {
			left = append(left, item{Kind: kindBead, ID: b.ID, Title: b.Title, Outcome: outcomeLeft, Why: "in PR " + p.ref(), PR: p.Number})
		}
	}
	return left
}

// keptEpics is tried with each epic of cands added that is open, has all
// its beads in all closed and whose newest kept-open comment names a day
// after today, and those epics as left, each with its open PR in prs; a
// comment whose date does not parse keeps none. An epic whose comments bd
// cannot read is left for this pass, so no check runs before its day.
func keptEpics(ctx context.Context, all, cands []bead, prs []pr, tried map[string]bool, today string) (map[string]bool, []item) {
	done := beadsClosed(all)
	var left []item
	for k := range cands {
		e := &cands[k]
		if e.Type != typeEpic || e.Status == statusClosed || !done[e.ID] || tried[e.ID] {
			continue
		}
		var cs []comment
		why := ""
		if err := bdJSON(ctx, &cs, "comments", e.ID); err != nil {
			why = "its comments not read: " + err.Error()
		} else if day, _, ok := keptUntil(keptOpen(cs, time.Time{})); ok && day > today {
			why = "kept open until " + day
		}
		if why == "" {
			continue
		}
		if len(left) == 0 {
			tried = maps.Clone(tried)
			if tried == nil {
				tried = map[string]bool{}
			}
		}
		tried[e.ID] = true
		d := item{Kind: kindBead, ID: e.ID, Title: e.Title, Outcome: outcomeLeft, Why: why}
		if p := prFor(prs, e.ID); p != nil {
			d.Why, d.PR = why+"; in PR "+p.ref(), localPR(p)
		}
		left = append(left, d)
	}
	return tried, left
}

// scope is every bead and those a sweep of id works on (inScope), or bd's
// error. It reads bd each time, since a pass closes and splits beads; every
// part of the sweep that asks which beads it covers asks here.
func scope(ctx context.Context, id string) ([]bead, map[string]bool, error) {
	all, err := allBeads(ctx)
	if err != nil {
		return nil, nil, err
	}
	return all, inScope(all, id), nil
}

// inScope is the beads a sweep of id works on: id itself and, for an
// epic, each bead whose nearest epic it is.
func inScope(all []bead, id string) map[string]bool {
	in := map[string]bool{}
	for b, e := range epicOf(all) {
		if e == id {
			in[b] = true
		}
	}
	if _, ok := indexBeads(all)[id]; ok {
		in[id] = true
	}
	return in
}

// beadsClosed is the epics that have beads, every one of them closed,
// counting beads beneath a bead as well as those directly under the epic.
func beadsClosed(all []bead) map[string]bool {
	parent := map[string]string{}
	for k := range all {
		b := &all[k]
		parent[b.ID] = b.Parent
	}
	done := map[string]bool{}
	for k := range all {
		b := &all[k]
		seen := map[string]bool{}
		for p := b.Parent; p != "" && !seen[p]; p = parent[p] {
			seen[p] = true
			v, ok := done[p]
			done[p] = (v || !ok) && b.Status == statusClosed
		}
	}
	return done
}

// epicOf is each bead's nearest epic above it, through beads beneath
// beads; a bead with none is left out.
func epicOf(all []bead) map[string]string {
	byID := indexBeads(all)
	of := map[string]string{}
	for k := range all {
		b := &all[k]
		seen := map[string]bool{}
		for p := b.Parent; p != "" && !seen[p]; p = byID[p].Parent {
			seen[p] = true
			if byID[p].Type == typeEpic {
				of[b.ID] = p
				break
			}
		}
	}
	return of
}

// busyEpics is, for each epic with a bead in progress or in an open PR,
// that bead and why: a second bead built beside it conflicts on main
// (sdlc-i5kk.2), and the PR's number when it is in this repo. A bead tried
// this sweep, or claimed by a sweep that has ended, holds nothing: its
// build failed and no one is on it. Nor does a bead in progress under a deferred bead, which
// the sweep has parked (sdlc-algy). Nor does a PR that waits on dk: one
// this sweep left for him (leftDK, a PR of this repo) or whose bead waits
// on an open needs-dk bead (asksDK), since his answer may take days and
// the epic's other beads need not wait for it (sdlc-3lyd); nor does a
// draft, which a lead holds for its own read (sdlc-xcro). Any other open
// PR holds its epic, since a bead built beside it conflicts on main
// (sdlc-i5kk.2). Nor does a bead in progress with no claimant that waits on
// dk, which the sweep will not take up (sdlc-ak56).
func busyEpics(all []bead, prs []pr, epic map[string]string, tried map[string]bool, leftDK map[int]bool) map[string]busyBy {
	busy := map[string]busyBy{}
	byID := indexBeads(all)
	for k := range all {
		b := &all[k]
		e := epic[b.ID]
		if e == "" || b.Type == typeEpic || b.Status == statusClosed {
			continue
		}
		if p := prFor(prs, b.ID); p != nil {
			if p.Draft || !p.Elsewhere && leftDK[p.Number] || asksDK(all, byID, *b) {
				continue
			}
			busy[e] = busyBy{b.ID, "in PR " + p.ref(), localPR(p)}
		} else if _, ok := busy[e]; !ok && b.Status == "in_progress" && !tried[b.ID] && !sweepGone(b.Assignee) && parkedWhy(byID, *b) == "" &&
			(b.Assignee != "" || !asksDK(all, byID, *b)) {
			busy[e] = busyBy{id: b.ID, why: "in progress"}
			if b.Assignee != "" {
				busy[e] = busyBy{id: b.ID, why: "in progress, " + claimedBy(*b, time.Now())}
			}
		}
	}
	return busy
}

// busyBy is the bead that holds an epic, why, and its PR in this repo.
type busyBy struct {
	id, why string
	pr      int
}

// localPR is p's number when p is in this repo, the only PR awaitPRs waits
// on; none for another repo's.
func localPR(p *pr) int {
	if p.Elsewhere {
		return 0
	}
	return p.Number
}

// picks is what decides whether the sweep builds a bead now (builds) and, of
// one it does not, why: the sweep picks from it and sdlc status lists it, so
// the two cannot disagree (sdlc-x2oz).
type picks struct {
	st    state
	ready []bead
	all   []bead
	every []bead // all, and the ready beads filed after all was read
	prs   []pr
	tried map[string]bool
	skip  map[string]bool // the beads not to build now, for any reason
	known map[string]bead
	epic  map[string]string // each bead's nearest epic
	busy  map[string]busyBy // the bead that holds each epic
}

func newPicks(st state, ready []bead, prs []pr, tried map[string]bool, all []bead) picks {
	// a bead filed after bd list was read, as a checker files its gaps, is
	// in bd ready alone, which is read beside it; its epic holds it too
	known := indexBeads(all)
	every := slices.Concat(all, slices.DeleteFunc(slices.Clone(ready), func(b bead) bool {
		_, ok := known[b.ID]
		return ok
	}))
	epic := epicOf(every)
	// a bead this sweep is building holds its epic, though it is tried
	idle := maps.Clone(tried)
	for id := range st.building {
		delete(idle, id)
	}
	busy := busyEpics(all, prs, epic, idle, st.leftDK)
	for k := range all { // an epic being checked holds the gaps it files
		if e := &all[k]; e.Type == typeEpic && st.building[e.ID] {
			busy[e.ID] = busyBy{id: e.ID, why: "being checked"}
		}
	}
	// a bead this sweep builds holds its epic until the sweep has taken in
	// its end: its builder gives it back, open, before then (runOne), and a
	// sibling started in that gap would build beside it (sdlc-4nv3)
	for _, id := range slices.Sorted(maps.Keys(st.building)) {
		if e := epic[id]; e != "" {
			if _, ok := busy[e]; !ok {
				busy[e] = busyBy{id: id, why: "being built"}
			}
		}
	}
	// a bead whose work merged is owed a close, which is not a builder's to judge (sdlc-e2rp)
	st.due = slices.DeleteFunc(slices.Clone(st.due), func(o owed) bool { return o.merged != nil })
	p := picks{st: st, ready: ready, all: all, every: every, prs: prs, tried: tried, known: known, epic: epic, busy: busy}
	p.skip = maps.Clone(tried)
	if p.skip == nil {
		p.skip = map[string]bool{}
	}
	bs := slices.Concat(st.open, ready)
	for k := range bs {
		b := &bs[k]
		if why, _ := p.sibling(*b); why != "" || prFor(prs, b.ID) != nil || st.heldElsewhere(*b) || slices.Contains(b.Labels, stoppedTwice) || parkedWhy(known, *b) != "" || asksDK(every, known, *b) {
			p.skip[b.ID] = true
		}
	}
	for k := range all { // an ended sweep's bead, or a done epic, dk holds, is asked about or has parked
		if parkedWhy(known, all[k]) != "" || asksDK(every, known, all[k]) {
			p.skip[all[k].ID] = true
		}
	}
	return p
}

// sibling is why another bead of b's epic holds b, "" when none does, and
// that bead's PR when it is in this repo.
func (p picks) sibling(b bead) (string, int) {
	by, ok := p.busy[p.epic[b.ID]]
	if !ok || by.id == b.ID || b.Type == typeEpic {
		return "", 0
	}
	return "its epic has " + by.id + " " + by.why, by.pr
}

// builds is each bead the sweep would build as things stand, the one it
// builds next first. Two ready beads of one epic are both in it, though the
// second waits until the first is done.
func (p picks) builds() []bead {
	var out []bead
	seen := map[string]bool{}
	add := func(b bead) {
		if !seen[b.ID] {
			seen[b.ID] = true
			out = append(out, b)
		}
	}
	for {
		o, ok := p.st.dueBead(func(b bead) bool {
			why, _ := p.sibling(b)
			return seen[b.ID] || p.tried[b.ID] || why != "" || parkedWhy(p.known, b) != "" || prFor(p.prs, b.ID) != nil || slices.Contains(b.Labels, stoppedTwice)
		})
		if !ok {
			break
		}
		add(o.b)
	}
	if b, ok := p.st.toBuild(p.skip); ok {
		add(b)
	}
	for k := range p.ready {
		b := &p.ready[k]
		if b.Type != typeEpic && !needsDK(*b) && !p.skip[b.ID] {
			add(*b)
		}
	}
	for k := range p.st.open { // the current epic's others in progress that no one claims
		b := &p.st.open[k]
		if b.Type != typeEpic && b.Status == statusInProgress && !p.skip[b.ID] {
			add(*b)
		}
	}
	// A bead an ended sweep left in progress is not in bd ready, nor in
	// st.open when it is under another epic; without this it waits forever
	// (sdlc-u2y1). claim frees the dead sweep's hold before it builds.
	for k := range p.all {
		b := &p.all[k]
		if why, _ := p.sibling(*b); b.Type != typeEpic && b.Status == statusInProgress && sweepGone(b.Assignee) &&
			!needsDK(*b) && !p.skip[b.ID] && why == "" && prFor(p.prs, b.ID) == nil && !slices.Contains(b.Labels, stoppedTwice) {
			add(*b)
		}
	}
	return out
}

// pickBead chooses the first bead to build (builds), else an epic whose
// beads have all closed. It passes over a bead whose epic already has
// another bead in progress or in an open PR.
func pickBead(st state, ready []bead, prs []pr, tried map[string]bool, all []bead) (bead, bool, []item) {
	p := newPicks(st, ready, prs, tried, all)
	if bs := p.builds(); len(bs) > 0 {
		return bs[0], true, nil
	}
	done := beadsClosed(all)
	bsE := append([]bead{st.epic}, ready...)
	for k := range bsE {
		b := &bsE[k]
		if b.Type == typeEpic && done[b.ID] && !p.skip[b.ID] {
			return *b, true, nil
		}
	}
	var skipped []item
	seen := map[string]bool{}
	bs := slices.Concat(st.open, ready)
	for k := range bs {
		b := &bs[k]
		if seen[b.ID] || tried[b.ID] {
			continue
		}
		seen[b.ID] = true
		w, num := p.why(*b, false)
		skipped = append(skipped, item{Kind: kindBead, ID: b.ID, Title: b.Title, Outcome: outcomeLeft, Why: w, PR: num})
	}
	return bead{}, false, skipped
}

// why is what holds b, and the PR in this repo it waits on; an epic's is
// what holds each of its open beads (sdlc-hd0e), so dk sees what to free
// rather than that it has beads.
func (p picks) why(b bead, inEpic bool) (string, int) {
	sib, sibPR := p.sibling(b)
	blocked, blockedPR := blockedByPR(b, p.prs, p.known)
	parked := parkedWhy(p.known, b)
	switch bp := prFor(p.prs, b.ID); {
	case bp != nil:
		return "in PR " + bp.ref(), localPR(bp)
	case waitsFor(b) != "":
		return parked, 0
	case p.st.unclosed[b.ID]:
		return "merged, not closed", 0
	case needsDK(b):
		return "waits on dk", 0
	case strings.HasPrefix(parked, "held"):
		return parked, 0
	case b.Status == statusInProgress && b.Assignee != "" && (p.st.heldElsewhere(b) || inEpic && (!p.tried[b.ID] || b.Assignee != p.st.me)):
		return claimedBy(b, time.Now()), 0
	case p.tried[b.ID]:
		return "tried this sweep, not built", 0
	case slices.Contains(b.Labels, stoppedTwice) && slices.Contains(b.Labels, triaged):
		return "triaged; waits on dk", 0
	case slices.Contains(b.Labels, stoppedTwice):
		return "stopped twice; build it in a session", 0
	case b.Type != typeEpic && asksDK(p.every, p.known, b):
		return "waits on dk", 0
	case sib != "" && !inEpic:
		return sib, sibPR
	case sib != "":
		return "waits on " + p.busy[p.epic[b.ID]].id, 0
	case b.Status == statusDeferred && b.DeferUntil != "":
		return "deferred to " + deferDate(b.DeferUntil), 0
	case b.Status == statusDeferred:
		return "deferred", 0
	case parked != "":
		return parked, 0
	case blocked != "":
		return blocked, blockedPR
	case b.Status == statusInProgress && inEpic:
		return "in progress", 0
	case b.Type == typeEpic:
		var held []string
		for k := range p.all {
			c := &p.all[k]
			if p.epic[c.ID] == b.ID && c.Type != typeEpic && c.Status != statusClosed {
				w, _ := p.why(*c, true)
				held = append(held, c.ID+" "+w)
			}
		}
		if len(held) == 0 {
			return "nothing to build", 0
		}
		slices.Sort(held) // by id: bd breaks a tie of equal creation times either way
		return "nothing to build: " + strings.Join(held, "; "), 0
	}
	return "blocked", 0
}

// claimedBy is who claims b and how its lease stands; once the lease has
// run out and no live sweep holds b (claimLive), with the command that
// releases the claim, which sdlc leaves to the reader: the session may be
// back. The command releases it only while the same actor still holds it.
func claimedBy(b bead, now time.Time) string {
	l := lease(b.LeaseUntil, now)
	if l != "" && lapsedHold(b, now) {
		l = strings.TrimSuffix(l, ")") + "; release it: bd " + shellWords([]string{"unclaim", b.ID, "--if-assignee", b.Assignee}) + ")"
	}
	return "claimed by " + b.Assignee + l
}

// lease is when a claim's lease ran out or runs out, from bd's
// lease_expires_at; none when bd gave none.
func lease(until string, now time.Time) string {
	t, err := time.Parse(time.RFC3339, until)
	if err != nil {
		return ""
	}
	if d := t.Sub(now); d > 0 {
		return " (lease expires in " + roughly(d) + ")"
	}
	return " (lease expired " + roughly(now.Sub(t)) + " ago)"
}

// roughly is d in its largest whole unit: days, hours, else minutes.
func roughly(d time.Duration) string {
	switch {
	case d >= 48*time.Hour:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	case d >= time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dm", int(d.Minutes()))
}
