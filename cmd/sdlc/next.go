package main

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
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
	me          string // the bd actor this session claims as (actor)
	goLines     int    // lines of Go code in cmd/sdlc/, read only when no epic is open (starStep)
	noStar      bool   // the repo has no North Star (northStar found none)
	draft       *bead  // the open bead asking dk to weigh in on a drafted North Star (draftBead), or nil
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
// it, as a PR in another repo may name it nowhere else.
func prFor(prs []pr, id string) *pr {
	named := regexp.MustCompile(regexp.QuoteMeta(id) + `([^0-9.]|\.[^0-9]|$)`)
	for i := range prs {
		p := &prs[i]
		if named.MatchString(p.Title) || named.MatchString(p.Branch) || slices.Contains(closes(p.Body), id) {
			return &prs[i]
		}
	}
	return nil
}

// inPR says whether bead id has an open PR, in this repo or another.
func (s state) inPR(id string) bool {
	return prFor(s.prs, id) != nil || prFor(s.elsewhere, id) != nil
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
	for i := range s.prs {
		p := s.prs[i]
		if w, _, _ := bannerWait(p, s.benched); w == onDK {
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
		return step{stage: stageBuild, do: "fix main: " + redMain(s.red), why: "every branch starts from main, so nothing else is built until it is green"}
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
	if _, ok := s.toBuild(nil); found && ok {
		return s.next()
	}
	if n, ok := prNext(s.prs, s.benched); ok {
		return n
	}
	if !found {
		return starStep(s.goLines)
	}
	return s.next()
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
		return step{stage: stagePlan, do: "North Star is a DRAFT awaiting dk: ask dk " + s.draft.ID + ": " + s.draft.Title, why: "a drafted North Star steers nothing until dk approves it", skill: "mnemd:decision"}, true
	case s.noStar:
		return step{stage: stagePlan, do: "North Star is missing: draft one with /sdlc:north-star (draft mode: from the README, code, commits and beads), then file the needs-dk bead " + `"` + draftTitle + `"`, why: "every session needs a goal to steer by, and dk should weigh in on one ready draft, not a blank", skill: "sdlc:north-star"}, true
	}
	return step{}, false
}

// goTarget is the North Star's size measure: lines of Go code under it (AGENTS.md).
const goTarget = 9000

// starStep is the step with no epic open: an epic that fixes the failing
// North Star measure, or the skill that picks a goal when none fails. Only
// size is read; the rework measure needs GitHub and the banner stays cheap.
func starStep(goLines int) step {
	if goLines > goTarget {
		return step{stage: stagePlan, do: fmt.Sprintf("size is failing (%d against %d): open an epic that cuts it, then start it with bd update <epic> --status in_progress", goLines, goTarget), why: "no epic is open, and the North Star's size measure fails", skill: "sdlc:epic"}
	}
	do := "pick the next goal with /sdlc:epic"
	if goLines > 0 { // 0 means the read failed
		do = fmt.Sprintf("size passes (%d against %d): %s", goLines, goTarget, do)
	}
	return step{stage: stagePlan, do: do, why: "no epic is open", skill: "sdlc:epic"}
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
		return step{stage: stagePlan, do: "break the epic into beads, each titled with what will be true when it's done", why: "the goal is written but nothing is broken out to build", skill: "sdlc:task"}
	}
	if b, ok := s.toBuild(nil); ok && b.Status == statusInProgress {
		return step{stage: stageBuild, do: "continue " + b.ID + ": " + b.Title, why: "it is already started: finish it before starting more"}
	} else if ok {
		return step{stage: stageBuild, do: "start " + b.ID + ": " + b.Title, why: "nothing is in progress and bd says this one is ready"}
	}
	for i := range s.open {
		b := s.open[i]
		if needsWords(b) {
			return step{stage: stagePlan, do: "approve the words on " + b.ID, why: "its build waits on dk's yes to the lines its acceptance criteria quote"}
		}
		if needsDK(b) {
			return step{stage: stagePlan, do: "ask dk " + b.ID + ": " + b.Title, why: "it is an open question, and no settled bead can start", skill: "mnemd:decision"}
		}
	}
	if b, ok := s.wakesFirst(); ok {
		why := "a deferred bead with no owner is a state no stage reads and no one chases (decision 5351a9fab8af)"
		if b.DeferUntil != "" {
			why += "; " + b.ID + " is deferred until " + b.DeferUntil[:min(len(b.DeferUntil), 10)]
		}
		return step{stage: "learn", do: "its open beads are all deferred: check " + s.epic.ID + " against its acceptance criteria; close a deferred bead that is a measurement or has no owner and date, reopen one the acceptance needs, then close the epic when it is met", why: why}
	}
	for i := range s.open {
		b := s.open[i]
		if s.heldElsewhere(b) {
			return step{stage: stageBuild, do: "wait for " + b.ID + ": " + b.Title, why: b.Assignee + " has claimed it and is building it"}
		}
	}
	for i := range s.open {
		b := s.open[i]
		if p := prFor(s.elsewhere, b.ID); p != nil {
			return step{stage: stageShip, do: "wait for " + p.ref() + ": " + p.Title, why: "it ships " + b.ID + " from another repo, so it is reviewed and merged there"}
		}
	}
	if len(s.open) > 0 {
		return step{stage: stageBuild, do: "every open bead is blocked: see bd blocked", why: "no open bead can start until what blocks it is done"}
	}
	return step{stage: "learn", do: "every bead is closed: have someone who didn't build it check the epic against its goal, open its requirements as a PR to SPEC.md for dk when SPEC.md does not hold them yet, then close it", why: "closed beads don't prove the epic met its goal"}
}

// toBuild is the bead to build next: one already started, then one bd says
// is ready; never one that waits on dk or his words, one with an open PR, which is
// shipped, one another actor holds, or one in skip. The banner and the
// sweep both build from it.
func (s state) toBuild(skip map[string]bool) (bead, bool) {
	can := func(b bead) bool {
		return !needsDK(b) && !needsWords(b) && !skip[b.ID] && !s.inPR(b.ID) && !s.heldElsewhere(b)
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
	return strings.HasPrefix(actor, "sweep-") && err == nil && pid > 0 && errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}

// wakesFirst is the deferred bead that wakes first, an undated one last,
// when every open bead is deferred: then the epic is checked, and nothing blocks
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

// needsWords is whether b's quoted user-facing lines still wait on dk's yes
// (R44): he gives it by removing the label. Unlike needs-dk, the bead is the
// work itself.
func needsWords(b bead) bool {
	return slices.Contains(b.Labels, "needs-dk-words")
}
