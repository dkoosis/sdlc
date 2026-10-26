package main

import (
	"regexp"
	"slices"
	"strings"
)

// state is what the engine knows about the current epic: how many
// beads it has, which are still open, which bd says can start, and the
// open PRs, unless GitHub could not say, and the job that failed on main.
type state struct {
	epic        bead
	total       int
	open, ready []bead
	prs         []pr
	prUnknown   bool
	benched     map[string]bool
	red         string
}

// due is the stage the facts support and the fact that supports it: a goal
// written is plan's door, beads is build's; every open bead in an open PR is
// test's, and ship's once each of those PRs is green, has no changes
// requested and waits on no review; every bead closed is learn's, whether
// or not it had a PR. The stage is the epic's, not one PR's: while an open
// bead has no PR the epic is in build, whatever its PRs say. The stage
// follows the facts both ways, and is stored nowhere: the banner shows it.
// While GitHub cannot answer, an open bead counts as build.
func (s state) due() (want, why string) {
	inPR, ready := s.inPR()
	switch {
	case s.prUnknown && len(s.open) > 0:
		want, why = "build", "GitHub can't say where the PRs stand"
	case inPR && ready:
		want, why = "ship", "every open bead is in a PR that is green and waiting to merge"
	case inPR:
		want, why = "test", "every open bead is in a PR, and not all of them are ready to merge"
	case s.total > 0 && len(s.open) == 0:
		want, why = "learn", "every bead is closed"
	case s.total > 0:
		want, why = "build", "an open bead has no PR yet"
	case strings.TrimSpace(s.epic.Description) != "":
		want, why = "plan", "the epic's goal is written"
	default:
		want, why = "discover", "the epic has no goal yet"
	}
	return want, why
}

// inPR is whether every open bead has an open PR, and whether all of those
// PRs are green, have no changes requested and wait on no review.
func (s state) inPR() (all, ready bool) {
	if len(s.open) == 0 {
		return false, false
	}
	ready = true
	for _, b := range s.open {
		p := prFor(s.prs, b.ID)
		if p == nil {
			return false, false
		}
		what, _, _ := waitsOn(*p, nil, s.benched)
		ready = ready && what == ""
	}
	return true, ready
}

// counts is the epic's beads by where they stand: merged (closed), in
// review (open, with an open PR) and to build (open, with none).
func (s state) counts() (merged, review, build int) {
	for _, b := range s.open {
		if prFor(s.prs, b.ID) != nil {
			review++
		}
	}
	return s.total - len(s.open), review, len(s.open) - review
}

// prFor is the first open PR whose title or branch names the bead id
// exactly: sdlc-a.32-x names sdlc-a.32, not sdlc-a.3.
func prFor(prs []pr, id string) *pr {
	named := regexp.MustCompile(regexp.QuoteMeta(id) + `([^0-9.]|\.[^0-9]|$)`)
	for i, p := range prs {
		if named.MatchString(p.Title) || named.MatchString(p.Branch) {
			return &prs[i]
		}
	}
	return nil
}

// step is a next step: what to do, the stage it serves and why
// (SPEC.md, R8), and the skill that writes the artifact it produces, if
// any, as "plugin:name"; an sdlc skill is a folder under skills/, and a
// mnemd one lives in cc-plugins/plugins/mnemd.
type step struct {
	stage, do, why string
	skill          string
}

// nextStep is the report's steps (R8): the first that applies, in this
// order. Fixing main, while its CI is red; the checkout's own (workNext);
// the first open PR's that the agent can act on (prNext), passing over one
// that waits on dk or on CI (waits); a bead to build; the first PR's wait;
// the epic's (next); with no epic, naming one. The second is dk's review
// of the first PR that waits on dk, when the first step is not it.
func nextStep(s state, found bool, w work) (first, then step) {
	first = firstStep(s, found, w)
	for _, p := range s.prs {
		if what, _, _ := waitsOn(p, nil, s.benched); what == "dk" && titleFault(p.Title) == "" {
			if dk, _ := prNext([]pr{p}, s.benched); dk != first {
				then = dk
			}
			break
		}
	}
	return first, then
}

func firstStep(s state, found bool, w work) step {
	if s.red != "" {
		return step{stage: "build", do: "fix main: " + redMain(s.red), why: "every branch starts from main, so nothing else is built until it is green"}
	}
	prOpen := slices.ContainsFunc(s.prs, func(p pr) bool { return p.Branch == w.branch })
	if n, ok := workNext(w, prOpen); ok {
		return n
	}
	acts := slices.DeleteFunc(slices.Clone(s.prs), func(p pr) bool { return waits(p, s.benched) })
	if n, ok := prNext(acts, s.benched); ok {
		return n
	}
	if _, ok := s.toBuild(nil); found && ok {
		return s.next()
	}
	if n, ok := prNext(s.prs, s.benched); ok {
		return n
	}
	if !found {
		return step{stage: "discover", do: "dk names the next epic's goal; then open the epic, write the goal and start it with bd update <epic> --status in_progress", why: "no epic is open", skill: "sdlc:epic"}
	}
	return s.next()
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
		return step{stage: "discover", do: "write the epic's goal: what will be true, and a line North Star measure: … naming the measure it moves", why: "without a goal nothing says what done means", skill: "sdlc:epic"}
	case s.total == 0:
		return step{stage: "plan", do: "break the epic into beads, each titled with what will be true when it's done", why: "the goal is written but nothing is broken out to build", skill: "sdlc:task"}
	}
	if b, ok := s.toBuild(nil); ok && b.Status == "in_progress" {
		return step{stage: "build", do: "continue " + b.ID + ": " + b.Title, why: "it is already started: finish it before starting more"}
	} else if ok {
		return step{stage: "build", do: "start " + b.ID + ": " + b.Title, why: "nothing is in progress and bd says this one is ready"}
	}
	for _, b := range s.open {
		if needsDK(b) {
			return step{stage: "plan", do: "ask dk " + b.ID + ": " + b.Title, why: "it is an open question, and no settled bead can start", skill: "mnemd:decision"}
		}
	}
	if b, ok := s.wakesFirst(); ok {
		when := "it is deferred with no date: bd undefer " + b.ID + " to start it"
		if b.DeferUntil != "" {
			when = "it is deferred until " + b.DeferUntil[:min(len(b.DeferUntil), 10)]
		}
		return step{stage: "build", do: "wait for " + b.ID + ": " + b.Title, why: "every open bead is deferred, so nothing in this epic can start before the first wakes; " + when}
	}
	if len(s.open) > 0 {
		return step{stage: "build", do: "every open bead is blocked: see bd blocked", why: "no open bead can start until what blocks it is done"}
	}
	return step{stage: "learn", do: "every bead is closed: have someone who didn't build it check the epic against its goal, open its requirements as a PR to SPEC.md for dk when SPEC.md does not hold them yet, then close it", why: "closed beads don't prove the epic met its goal"}
}

// toBuild is the bead to build next: one already started, then one bd says
// is ready; never one that waits on dk, one with an open PR, which is
// shipped, or one in skip. The banner and the sweep both build from it.
func (s state) toBuild(skip map[string]bool) (bead, bool) {
	can := func(b bead) bool { return !needsDK(b) && !skip[b.ID] && prFor(s.prs, b.ID) == nil }
	for _, b := range s.open {
		if b.Status == "in_progress" && can(b) {
			return b, true
		}
	}
	for _, b := range s.ready {
		if can(b) {
			return b, true
		}
	}
	return bead{}, false
}

// wakesFirst is the deferred bead that wakes first, an undated one last,
// when every open bead is deferred: then the epic waits, and nothing blocks
// it (bd blocked lists none).
func (s state) wakesFirst() (bead, bool) {
	if len(s.open) == 0 || slices.ContainsFunc(s.open, func(b bead) bool { return b.Status != "deferred" }) {
		return bead{}, false
	}
	return slices.MinFunc(s.open, func(a, b bead) int {
		if (a.DeferUntil == "") != (b.DeferUntil == "") {
			return len(b.DeferUntil) - len(a.DeferUntil)
		}
		return strings.Compare(a.DeferUntil, b.DeferUntil)
	}), true
}

// redMain says main is red, naming the job that failed.
func redMain(job string) string {
	return "check.yml's job " + job + " failed on main"
}

func needsDK(b bead) bool {
	return slices.Contains(b.Labels, "needs-dk")
}

// cutNext splits a handoff at its own "next:", however spelled: the text
// before it, and the rest of that line, the step it names ("" when it
// names none).
func cutNext(text string) (before, next string) {
	i := strings.Index(strings.ToLower(text), "next:")
	if i < 0 {
		return strings.TrimRight(text, " ;.\n"), ""
	}
	line, _, _ := strings.Cut(text[i+len("next:"):], "\n")
	return strings.TrimRight(text[:i], " ;.\n"), strings.TrimSpace(line)
}
