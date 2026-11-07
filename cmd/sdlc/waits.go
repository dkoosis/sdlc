package main

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// prNext is the step the first open PR needs, ahead of any bead: finish
// what is shipping before starting more. benched is the reviewers out of
// budget.
func prNext(prs []pr, benched map[string]bool) (step, bool) {
	if len(prs) == 0 {
		return step{}, false
	}
	p := prs[0]
	w, b, why := bannerWait(p, benched)
	return waitRules[w].step(p, strconv.Itoa(p.Number), b, why), true
}

// waits says p waits on dk or on CI, so the agent can do nothing on it
// now (waitRule.idle). A title to fix is the agent's. The sweep (sweepStep)
// also passes over a draft and a hung check, which a session can act on.
func waits(p pr, benched map[string]bool) bool {
	w, _, _ := bannerWait(p, benched)
	return waitRules[w].idle
}

// wait is what an open PR waits on before it may merge (waitsOn);
// onNothing is nothing, and onTitle is the banner's alone (bannerWait).
type wait int

const (
	onNothing   wait = iota
	onDraft          // it is a draft
	onConflicts      // it conflicts with main
	onFailing        // CI is failing
	onChanges        // a reviewer asked for changes
	onTitle          // its title needs fixing, before it becomes the commit subject
	onHung           // a check has run over hangsAfter
	onUnknown        // GitHub has not yet ruled out a conflict, and CI runs
	onRunning        // CI is running
	onAsk            // the bot its rating calls for is to be asked
	onBot            // that bot was asked and has not reviewed
	onFinding        // a finding has no reply or resolution
	onDK             // dk reviews it
	onBehind         // its head is behind main
	onReplay         // a bead it closes names a replay with no reading at its head
	onMissed         // that replay's reading at its head missed its criteria
)

// waitRule is what sdlc does with a PR that waits on one thing: the
// banner's step (prNext), the sweep's action (sweepStep: merge, ask, wait,
// update, fix, skip or dk), whether the agent can do nothing on it now
// (waits), and whether a title to fix comes ahead of it (bannerWait).
type waitRule struct {
	step  func(p pr, n string, b bot, why string) step
	sweep string
	idle  bool
	title bool
}

// sweepMerge is the sweep's action on a PR it may merge (sweepPR).
const sweepMerge = "merge"

// waitRules is the one table the banner, waits and the sweep read.
var waitRules = [...]waitRule{
	onNothing: {sweep: sweepMerge, title: true, step: func(p pr, n string, _ bot, _ string) step {
		why := "CI is green and no review is pending: an agent merges it, unasked, and that makes it live"
		if strings.HasPrefix(p.weight(), "snipe could not") && p.linesIn(code) > 0 {
			why += "; " + p.weight()
		}
		return step{stage: stageShip, do: "merge #" + n + ": sdlc merge " + n, why: why}
	}},
	// the sweep's merge runs the replay first, and merges on a met reading (replayGate)
	onReplay: {sweep: sweepMerge, step: func(p pr, n string, _ bot, _ string) step {
		return step{stage: stageShip, do: "replay #" + n + ": sdlc sweep -t 0", why: "its bead " + p.Unreplayed + " names a replay with no reading at its head: the sweep runs it, posts the reading and merges only when it meets the criteria"}
	}},
	// the sweep does not run a missed replay again at the same head
	onMissed: {sweep: "dk", step: func(p pr, n string, _ bot, why string) step {
		return step{stage: stageBuild, do: "fix #" + n + " so the replay of " + p.Unreplayed + " meets its criteria, and push", why: why + "; its reading is on the PR"}
	}},
	onDraft: {sweep: "skip", step: func(_ pr, n string, _ bot, _ string) step {
		return step{stage: stageBuild, do: "finish #" + n + " and mark it ready: gh pr ready " + n, why: "#" + n + " is a draft, and GitHub merges no draft"}
	}},
	onConflicts: {sweep: "fix", step: func(p pr, n string, _ bot, _ string) step {
		return step{stage: stageBuild, do: "rebase " + p.Branch + " onto main and push #" + n, why: "#" + n + " conflicts with main, so GitHub runs no CI on it"}
	}},
	onFailing: {sweep: "fix", step: func(_ pr, n string, _ bot, _ string) step {
		return step{stage: stageBuild, do: "fix CI on #" + n + ": gh pr checks " + n, why: "a failing check means it doesn't work yet, and main takes only green PRs"}
	}},
	onChanges: {sweep: "fix", step: func(_ pr, n string, _ bot, _ string) step {
		return step{stage: stageTest, do: "answer the review on #" + n, why: "a reviewer asked for changes", skill: "sdlc:findings"}
	}},
	onTitle: {step: func(_ pr, n string, _ bot, why string) step {
		return step{stage: stageTest, do: "retitle #" + n + ": gh pr edit " + n + " --title …", why: why + ", and the title becomes the commit subject", skill: "sdlc:ship"}
	}},
	onHung: {sweep: "dk", title: true, step: func(_ pr, n string, _ bot, why string) step {
		return step{stage: stageBuild, do: "see why CI hangs on #" + n + ": gh pr checks " + n, why: why}
	}},
	onUnknown: {sweep: "wait", idle: true, title: true, step: func(_ pr, n string, _ bot, _ string) step {
		return step{stage: stageBuild, do: "run sdlc again for #" + n, why: "GitHub has not yet said whether #" + n + " conflicts with main, and runs no CI until it has"}
	}},
	onRunning: {sweep: "wait", idle: true, title: true, step: func(_ pr, n string, _ bot, _ string) step {
		return step{stage: stageBuild, do: "wait for CI on #" + n + "; sdlc watch wakes the session when it ends", why: "CI has not yet shown that it works"}
	}},
	onAsk: {sweep: "ask", title: true, step: func(p pr, _ string, b bot, _ string) step {
		return reviewStep(p, b, false)
	}},
	onBot: {sweep: "wait", idle: true, title: true, step: func(p pr, _ string, b bot, _ string) step {
		return reviewStep(p, b, true)
	}},
	onFinding: {sweep: "fix", title: true, step: func(_ pr, n string, _ bot, why string) step {
		return step{stage: stageTest, do: "answer the findings on #" + n, why: why, skill: "sdlc:findings"}
	}},
	onDK: {sweep: "dk", idle: true, title: true, step: func(p pr, n string, _ bot, _ string) step {
		return step{stage: stageTest, do: "dk reviews and merges #" + n + ", on GitHub", why: dkWhy(p)}
	}},
	onBehind: {sweep: pluginUpdate, title: true, step: func(_ pr, n string, _ bot, why string) step {
		return step{stage: stageBuild, do: "bring #" + n + " up to main: gh pr update-branch " + n, why: why}
	}},
}

// bannerWait is what p waits on as the banner reads it, with the threads
// it has: waitsOn's wait, or onTitle, with the title's fault as why, ahead
// of a wait that leaves the agent free to fix the title.
func bannerWait(p pr, benched map[string]bool) (wait, bot, string) {
	w, b, why := waitsOn(p, p.Threads, benched)
	if fault := titleFault(p.Title); fault != "" && waitRules[w].title {
		return onTitle, bot{}, fault
	}
	return w, b, why
}

// waitsOn is what an open PR waits on before it may merge, the bot to ask
// or wait for, and why, in merge's words; it is onNothing when it may
// merge. It is the one order the banner (prNext), merge and the sweep
// (sweepStep) read: a draft, a conflict with main, failing CI, changes
// requested, a check running over hangsAfter (hung), a conflict GitHub has
// not yet ruled out (unknown), running CI, the bot its rating calls for
// (ask, or wait on it once asked), a finding with no reply or resolution,
// dk's review, then a head behind main, whose green CI ran on an older
// main. The banner has threads only for the PR it would merge
// (readThreads) and does not ask how far behind a head is.
func waitsOn(p pr, threads []thread, benched map[string]bool) (w wait, b bot, why string) {
	n := strconv.Itoa(p.Number)
	now := time.Now()
	b, asked, due := awaits(p, benched, now)
	ci, hung := p.ci(), p.hung(now)
	switch {
	case p.Draft:
		return onDraft, bot{}, "it is a draft: gh pr ready " + n + " once it is done"
	case p.Mergeable == "CONFLICTING":
		return onConflicts, bot{}, "conflicts with main: rebase " + p.Branch + " onto main and push"
	case ci == "failing":
		return onFailing, bot{}, "CI is failing: gh pr checks " + n
	case p.ReviewDecision == "CHANGES_REQUESTED":
		return onChanges, bot{}, "a reviewer asked for changes"
	case ci == "running" && hung != "":
		return onHung, bot{}, hung + ", so it may never finish: gh pr checks " + n
	case p.Mergeable == "UNKNOWN" && ci == "running":
		return onUnknown, bot{}, "GitHub has not yet said whether it conflicts with main: run sdlc again"
	case ci == "running":
		return onRunning, bot{}, "CI is running: gh pr checks " + n
	case due:
		w := onAsk
		if asked {
			w = onBot
		}
		return w, b, p.weight() + ": " + reviewStep(p, b, asked).do
	}
	// dk is last: a bot's findings are answered before the PR is his
	for _, t := range threads {
		if t.unanswered() {
			return onFinding, bot{}, "the finding on " + t.Path + " by " + t.Comments.Nodes[0].Author.Login + " has no reply and is not resolved"
		}
	}
	if p.level() == "high" {
		return onDK, bot{}, dkWhy(p) + ": dk reviews and merges it, on GitHub"
	}
	if p.Behind > 0 {
		return onBehind, bot{}, fmt.Sprintf("it is %d commits behind main, so its CI did not run on main as it is: gh pr update-branch %s", p.Behind, n)
	}
	if p.Unreplayed != "" && lastReading(p, p.Unreplayed) == "missed" {
		return onMissed, bot{}, "the replay of " + p.Unreplayed + " missed its criteria at its head: the sweep replays it after a push"
	}
	if p.Unreplayed != "" {
		return onReplay, bot{}, "the replay of " + p.Unreplayed + " has not met its criteria at its head: sdlc sweep runs it"
	}
	return onNothing, bot{}, ""
}

// hangsAfter is how long a CI check may run before sdlc stops waiting on it.
const hangsAfter = time.Hour

// hung says which of p's checks has run longest over hangsAfter without
// finishing, and for how long, or is "". A check with no start time, as a
// queued one, is waited on.
func (p pr) hung(now time.Time) string {
	var name string
	var longest time.Duration
	for _, c := range p.Checks {
		at, err := time.Parse(time.RFC3339, c.StartedAt)
		if err != nil || at.IsZero() || c.Status == "COMPLETED" || c.State != "" && c.State != "PENDING" {
			continue
		}
		if ran := now.Sub(at); ran > hangsAfter && ran > longest {
			name, longest = cmp.Or(c.Name, c.Context), ran
		}
	}
	if longest == 0 {
		return ""
	}
	return fmt.Sprintf("CI check %s has run for %dh without finishing", name, int(longest.Hours()))
}
