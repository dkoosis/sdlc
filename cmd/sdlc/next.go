package main

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// state is what the engine knows about the current epic: how many
// beads it has, which are still open, which bd says can start, and the
// open PRs, which bots are benched, and the job that failed on main.
type state struct {
	epic        bead
	total       int
	open, ready []bead
	prs         []pr
	elsewhere   []pr // the open PRs in other repos that close a bead (elsewherePRs)
	benched     map[string]bool
	red         string
	me          string          // the bd actor this session claims as (actor)
	noStar      bool            // the repo has no North Star nug (northStar found none, or only its page's ★)
	draft       *bead           // the open bead asking dk to weigh in on a drafted North Star (draftBead), or nil
	star        lastReadings    // the last health run's readings of the repo, read only with no epic open (repoStar)
	building    map[string]bool // the beads this sweep's builders are on, each holding its epic (pickBead)
	unclosed    map[string]bool // the beads whose PR merged and bd did not close (closeMergedBeads)
	due         []owed          // the repo's bets due and stalled beads, in an epic or not, oldest first (dueStep)
	all         []bead          // every bead of the repo, for what a due bead waits on (dueStep)
	leftDK      map[int]bool    // this repo's PRs this sweep left for dk, which hold no epic (busyEpics)
}

// counts is the epic's beads by where they stand: merged (closed), in
// review (open, with an open PR) and to build (open, with none).
func (s state) counts() (merged, review, build int) {
	for i := range s.open {
		b := &s.open[i]
		if s.inPR(b.ID) {
			review++
		}
	}
	return s.total - len(s.open), review, len(s.open) - review
}

// prFor is the first open PR whose title or branch names the bead id
// exactly, sdlc-a.32-x names sdlc-a.32, not sdlc-a.3, or whose body closes
// it, as a PR in another repo may name it nowhere else. A PR under another
// owner is the bead's only when its body closes it (sdlc-aeyw).
func prFor(prs []pr, id string) *pr {
	re, err := regexp.Compile(regexp.QuoteMeta(id) + `([^0-9.]|\.[^0-9]|$)`)
	named := func(s string) bool { return err == nil && re.MatchString(s) }
	for i := range prs {
		p := &prs[i]
		if !p.Foreign && (named(p.Title) || named(p.Branch)) || slices.Contains(closes(p.Body), id) {
			return &prs[i]
		}
	}
	return nil
}

// inPR says whether bead id has an open PR, in this repo or another.
func (s state) inPR(id string) bool {
	return prFor(s.prs, id) != nil || prFor(s.elsewhere, id) != nil
}

// step is a next step: what to do, the stage it serves and why (SPEC.md,
// R8), the why worded as the state the rule matched, in a few words that
// name only the bead or PR and what is so of it ("#7 is green"), and the skill that writes the artifact it produces, if
// any, as "plugin:name"; an sdlc skill is a folder under skills/, and a
// mnemd one lives in cc-plugins/plugins/mnemd.
type step struct {
	stage, do, why string
	skill          string
}

// nextStep is the report's step (R8): the first that applies, in this
// order. Fixing main, while its CI is red; the checkout's own (workNext);
// the first open PR's that the agent can act on (prNext), passing over one
// that waits on dk or on CI (waits); the North Star draft's (draftStep); a
// bet past its date or a stalled bead (dueStep); a bead to build; the first PR's wait;
// the epic's (next); with no epic, naming one.
func nextStep(s state, found bool, w work) step {
	if s.red != "" {
		return step{stage: stageBuild, do: "fix main: " + redMain(s.red), why: "main is red"}
	}
	prOpen := slices.ContainsFunc(s.prs, func(p pr) bool { return p.Branch == w.branch })
	if n, ok := workNext(w, prOpen); ok {
		return n
	}
	acts := slices.DeleteFunc(slices.Clone(s.prs), func(p pr) bool { return waits(p, s.benched) })
	if n, ok := prNext(acts, s.benched); ok {
		return n
	}
	if n, ok := draftStep(s); ok {
		return n
	}
	if n, ok := s.dueStep(); ok {
		return n
	}
	if _, ok := s.toBuild(nil); found && ok {
		return s.next()
	}
	if n, ok := prNext(s.prs, s.benched); ok {
		return n
	}
	if !found {
		return starStep(s.star)
	}
	return s.next()
}

// dueStep is the step for the repo's oldest bet past its date, else its
// oldest stalled bead, in an epic or not (R102, sdlc-jg91.5; dueBead).
func (s state) dueStep() (step, bool) {
	o, ok := s.dueBead(func(bead) bool { return false })
	switch {
	case !ok:
		return step{}, false
	case slices.Contains(o.b.Labels, "bet"):
		return step{stage: "learn", do: "read its bet and do what the verdict says", why: o.b.ID + "'s bet was due " + o.at.Local().Format("01-02")}, true
	case o.merged != nil:
		return step{stage: stageBuild, do: "close it, or say what is left", why: o.b.ID + "'s work merged in " + o.merged.name() + " on " + o.at.Local().Format("01-02") + ", bead still open"}, true
	}
	return step{stage: stageBuild, do: "resume it, or defer it with a date and a one-line reason", why: o.b.ID + " stalled since " + o.at.Local().Format("01-02") + ", no PR"}, true
}

// dueBead is the repo's oldest bet past its date, else its oldest stalled
// bead, of those pass does not pass over; never one that waits on dk (a
// needs-dk bead, one parked (parkedBy), one blocked by an open one or with an open one under it),
// is in an open PR, or another actor's live claim holds, or, for a bet, any
// claim of another actor's but an ended sweep's. The banner and
// the sweep both take it first (dueStep, pickBead).
func (s state) dueBead(pass func(bead) bool) (owed, bool) {
	byID, now := indexBeads(s.all), time.Now()
	waitsOnDK := func(b bead) bool {
		_, parked := s.parkedBy(b)
		return parked || asksDK(s.all, byID, b)
	}
	var stalled *owed
	for i := range s.due {
		o := &s.due[i]
		switch {
		case !o.past || waitsOnDK(o.b) || s.inPR(o.b.ID) || pass(o.b) || o.b.Assignee != s.me && claimLive(o.b, now):
		case slices.Contains(o.b.Labels, "bet"):
			// a stalled bead's claim has lapsed 48 hours, so it is taken up; a
			// bet's may have lapsed minutes ago, while its session waits on dk
			if s.heldElsewhere(o.b) {
				continue
			}
			return *o, true
		case stalled == nil:
			stalled = o
		}
	}
	if stalled == nil {
		return owed{}, false
	}
	return *stalled, true
}

// draftTitle is the title of the bead that asks dk to weigh in on a drafted
// North Star (skills/north-star, "Draft from the repo").
const draftTitle = "dk weighs in on the drafted North Star"

// draftBead is the open bead that asks dk about a drafted North Star.
func draftBead(open []bead) *bead {
	for i := range open {
		if open[i].Title == draftTitle {
			return &open[i]
		}
	}
	return nil
}

// draftStep is the step while the North Star is a draft, or missing: ask dk
// until the draft bead closes; with no North Star, draft one.
func draftStep(s state) (step, bool) {
	switch {
	case s.draft != nil:
		return step{stage: stagePlan, do: "North Star is a DRAFT awaiting dk: ask dk " + s.draft.ID + ": " + s.draft.Title, why: "the North Star is a draft"}, true
	case s.noStar:
		return step{stage: stagePlan, do: "North Star is missing: draft one with /sdlc:north-star (draft mode: from the README, code, commits and beads), then file the needs-dk bead " + `"` + draftTitle + `"`, why: "the repo has no North Star", skill: "sdlc:north-star"}, true
	}
	return step{}, false
}

// starStep is the step with no epic open, from the last health run's
// readings of the repo (R8): write the epic against its worst measure;
// with no readings, give the repo make northstar-readings; else pick the
// next goal.
func starStep(r lastReadings) step {
	s := step{stage: stagePlan, do: "pick the next goal", why: "no epic is open", skill: "sdlc:epic"}
	switch {
	case r.none:
		s.why, s.do, s.skill = s.why+"; no North Star readings", "give the repo make northstar-readings", ""
	case r.worst != "":
		s.why, s.do = s.why+"; worst measure: "+r.worst+", "+r.then+" to "+r.now, "write the epic against it (/sdlc:epic)"
	case r.held:
		s.why += "; every reading holds"
	}
	return s
}

// next is the one step toward closing the epic, one exit rule per stage of
// SPEC.md's done-when table (R2): discover, the epic has a goal; plan, it
// has beads; build, test and ship, each bead is built, then its PR goes
// green and merges (prNext names those steps); learn, the epic is checked
// against its goal and closed. It names
// work, never a stage to set.
func (s state) next() step {
	switch {
	case strings.TrimSpace(s.epic.Description) == "":
		return step{stage: "discover", do: "write the epic's goal: what will be true, and a line North Star measure: … naming the measure it moves", why: s.epic.ID + " has no goal", skill: "sdlc:epic"}
	case s.total == 0:
		return step{stage: stagePlan, do: "break the epic into beads, each titled with what will be true when it's done", why: s.epic.ID + " has a goal and no beads", skill: "sdlc:task"}
	}
	if b, ok := s.toBuild(nil); ok && b.Status == statusInProgress {
		return step{stage: stageBuild, do: "continue " + b.ID + ": " + b.Title, why: b.ID + " is in progress"}
	} else if ok {
		return step{stage: stageBuild, do: "start " + b.ID + ": " + b.Title, why: "nothing in progress, " + b.ID + " is ready"}
	}
	// a question filed under a bead is not in s.open, the epic's own beads
	asked := slices.Concat(s.open, s.all)
	for i := range asked {
		b := asked[i]
		if needsDK(b) && b.Status != statusClosed && (slices.ContainsFunc(s.open, func(o bead) bool { return o.ID == b.ID || o.ID == b.Parent })) {
			return step{stage: stagePlan, do: "ask dk " + b.ID + ": " + b.Title, why: b.ID + " needs dk, no other bead can start"}
		}
	}
	if b, ok := s.wakesFirst(); ok {
		why := "every open bead is deferred"
		if b.DeferUntil != "" {
			why += ", " + b.ID + " until " + b.DeferUntil[:min(len(b.DeferUntil), 10)]
		}
		return step{stage: "learn", do: "its open beads are all deferred: check " + s.epic.ID + " against its acceptance criteria; close a deferred bead that is a measurement or has no owner and date, reopen one the acceptance needs, then close the epic when it is met", why: why}
	}
	for i := range s.open {
		b := s.open[i]
		if s.heldElsewhere(b) {
			return step{stage: stageBuild, do: "wait for " + b.ID + ": " + b.Title, why: b.ID + " is claimed by an agent"}
		}
	}
	for i := range s.open {
		b := s.open[i]
		if p := prFor(s.elsewhere, b.ID); p != nil {
			return step{stage: stageShip, do: "wait for " + p.ref() + ": " + p.Title, why: p.ref() + " ships " + b.ID + " from another repo"}
		}
	}
	for i := range s.open {
		if by, ok := s.parkedBy(s.open[i]); ok && slices.Contains(by.Labels, hold) {
			return step{stage: stagePlan, do: "once dk closes the needs-dk question under " + by.ID + ", remove its " + hold + " label: bd label remove " + by.ID + " " + hold, why: s.open[i].ID + " is " + holdWhy(s.open[i], by.ID) + ", no other bead can start"}
		}
	}
	for i := range s.open {
		if w := waitsFor(s.open[i]); w != "" {
			return step{stage: stageShip, do: "once this is true, close " + s.open[i].ID + ": " + w, why: s.open[i].ID + " merged with a clause unticked, no other bead can start"}
		}
	}
	for i := range s.open {
		if b := s.open[i]; s.unclosed[b.ID] {
			return step{stage: stageShip, do: "settle why " + b.ID + " is still open: " + b.Title, why: b.ID + "'s PR merged and it is not closed, no other bead can start"}
		}
	}
	if len(s.open) > 0 {
		return step{stage: stageBuild, do: "every open bead is blocked: see bd blocked", why: "every open bead is blocked"}
	}
	return step{stage: "learn", do: "every bead is closed: have someone who didn't build it check the epic against its goal, open its requirements as a PR to SPEC.md for dk when SPEC.md does not hold them yet, then close it", why: "every bead of " + s.epic.ID + " is closed"}
}

// toBuild is the bead to build next: one already started, then one bd says
// is ready; never one that waits on dk or his words, one labelled hold or
// under an epic so labelled, one with an open PR, which is
// shipped, one whose PR merged and which stays open (unclosed), one another actor holds, or one in skip. The banner and the
// sweep both build from it.
func (s state) toBuild(skip map[string]bool) (bead, bool) {
	all := slices.Concat(s.all, s.open, s.ready)
	byID := indexBeads(all)
	can := func(b bead) bool {
		_, parked := s.parkedBy(b)
		return !parked && !asksDK(all, byID, b) && !skip[b.ID] && !s.unclosed[b.ID] && !s.inPR(b.ID) && !s.heldElsewhere(b)
	}
	for i := range s.open {
		b := s.open[i]
		if b.Status == statusInProgress && can(b) {
			return b, true
		}
	}
	for i := range s.ready {
		b := s.ready[i]
		if can(b) {
			return b, true
		}
	}
	return bead{}, false
}

// heldElsewhere says whether b is started under another actor's claim:
// another session's, or a running sweep's (sdlc-i5kk.1).
func (s state) heldElsewhere(b bead) bool {
	return b.Status == statusInProgress && b.Assignee != "" && b.Assignee != s.me && !sweepGone(b.Assignee)
}

// sweepGone says whether actor is a sweep's, sweep-<pid>, whose process
// has ended, so its claims are free to take up.
func sweepGone(actor string) bool {
	pid, err := strconv.Atoi(strings.TrimPrefix(actor, "sweep-"))
	return strings.HasPrefix(actor, "sweep-") && err == nil && pid > 0 && !alive(pid)
}

// wakesFirst is the deferred bead that wakes first, an undated one last,
// when every open bead is deferred: then the epic is checked, and nothing blocks
// it (bd blocked lists none).
func (s state) wakesFirst() (bead, bool) {
	if len(s.open) == 0 || slices.ContainsFunc(s.open, func(b bead) bool { return b.Status != statusDeferred }) {
		return bead{}, false
	}
	return slices.MinFunc(s.open, func(a, b bead) int {
		if (a.DeferUntil == "") != (b.DeferUntil == "") {
			return len(b.DeferUntil) - len(a.DeferUntil)
		}
		return strings.Compare(a.DeferUntil, b.DeferUntil)
	}), true
}

// redMain names the job of check.yml that failed on main.
func redMain(job string) string {
	return job + " fails"
}

func needsDK(b bead) bool {
	return slices.Contains(b.Labels, "needs-dk")
}

// hold is the label that keeps a bead, or an epic and every bead under it,
// out of the sweep and off what status lists to build until it is removed,
// so one hold stands in for a needs-dk question under each bead (sdlc-89da).
const hold = "hold"

// parkedBy is the bead that parks b, found in one walk from b up its
// parents in byID: b or the nearest bead above it labelled hold, else b
// itself when its merged PR left a clause unticked (waitsFor), else the
// nearest bead above it that is deferred, as deferring a bead parks the
// beads under it (sdlc-algy); ok is false when none does.
func parkedBy(byID map[string]bead, b bead) (by bead, ok bool) {
	seen := map[string]bool{}
	for p, up := b, true; up && !seen[p.ID]; p, up = byID[p.Parent] {
		seen[p.ID] = true
		switch {
		case slices.Contains(p.Labels, hold):
			return p, true
		case p.ID == b.ID && waitsFor(p) != "":
			by, ok = p, true
		case !ok && p.ID != b.ID && p.Status == statusDeferred:
			by, ok = p, true
		}
	}
	return by, ok
}

// holdOf is the id of b, or of the nearest bead above it, that is labelled
// hold (parkedBy); "" when none is.
func holdOf(byID map[string]bead, b bead) string {
	if by, ok := parkedBy(byID, b); ok && slices.Contains(by.Labels, hold) {
		return by.ID
	}
	return ""
}

// parkedWhy is why b is parked (parkedBy): held (holdWhy), merged with a
// clause that waits (waitsFor), or under a deferred bead
// (deferredWhy); "" when nothing parks it.
func parkedWhy(byID map[string]bead, b bead) string {
	by, ok := parkedBy(byID, b)
	switch {
	case !ok:
		return ""
	case slices.Contains(by.Labels, hold):
		return holdWhy(b, by.ID)
	case by.ID == b.ID:
		return "merged; waits for: " + waitsFor(b)
	}
	return deferredWhy(b, by)
}

// asksDK says whether b waits on a question to dk: it is a needs-dk bead,
// an open one blocks it, or an open one is under it.
func asksDK(all []bead, byID map[string]bead, b bead) bool {
	return needsDK(b) || slices.ContainsFunc(b.Deps, func(d dep) bool {
		on, ok := byID[d.On]
		return d.Type == "blocks" && ok && on.Status != statusClosed && needsDK(on)
	}) || slices.ContainsFunc(all, func(c bead) bool {
		return c.Parent == b.ID && c.Status != statusClosed && needsDK(c)
	})
}

// deferredWhy is why the sweep leaves a bead that p, deferred, is above.
func deferredWhy(b, p bead) string {
	who := "its parent "
	if b.Parent != p.ID {
		who = "its ancestor "
	}
	if p.DeferUntil == "" {
		return who + p.ID + " is deferred"
	}
	return who + p.ID + " is deferred to " + deferDate(p.DeferUntil)
}

// parkedBy is the bead that parks b (parkedBy), read from every bead of
// the repo, the epic and its open beads.
func (s state) parkedBy(b bead) (bead, bool) {
	return parkedBy(indexBeads(slices.Concat(s.all, []bead{s.epic}, s.open)), b)
}

// holdWhy is why the sweep leaves b, which by holds: its own label or its epic's.
func holdWhy(b bead, by string) string {
	if by == b.ID {
		return "held: labelled " + hold
	}
	return "held: " + by + " is labelled " + hold
}
