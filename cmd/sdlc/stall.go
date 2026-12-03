package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"
)

// stall is a required check whose Actions run has sat queued or pending
// past hangsAfter: its name, its run and how long it has sat.
type stall struct {
	name, run string
	sat       time.Duration
}

// actionsRun is the run id in an Actions check's details URL,
// ".../actions/runs/<run>/job/<job>".
var actionsRun = regexp.MustCompile(`/actions/runs/(\d+)`)

// stalledRun is the check of p whose Actions run has sat queued or pending
// longest past hangsAfter, and false when none has. A started check is
// dated by its start, a queued one, which has none, by its run's start: a
// rerun keeps the run's creation, not its start. A check that is not an
// Actions run cannot be rerun, and one a later run of the same name
// replaced no longer counts (ci), so both are passed over.
func stalledRun(ctx context.Context, p pr, now time.Time) (stall, bool) {
	var worst stall
	for _, c := range p.Checks {
		m := actionsRun.FindStringSubmatch(c.DetailsURL)
		if m == nil || c.Status == "COMPLETED" || c.State != "" && c.State != "PENDING" ||
			c.Name != "" && slices.ContainsFunc(p.Checks, func(o check) bool { return o.Name == c.Name && o.StartedAt > c.StartedAt }) {
			continue
		}
		at, err := time.Parse(time.RFC3339, c.StartedAt)
		if err != nil || at.IsZero() || at.Year() < 2000 { // queued: GitHub gives no start, or year 1
			var run struct {
				StartedAt time.Time `json:"startedAt"`
			}
			if ghJSON(ctx, &run, "run", "view", m[1], "--json", "startedAt") != nil || run.StartedAt.IsZero() {
				continue
			}
			at = run.StartedAt
		}
		if sat := now.Sub(at); sat > hangsAfter && sat > worst.sat {
			worst = stall{name: cmp.Or(c.Name, c.Context), run: m[1], sat: sat}
		}
	}
	return worst, worst.run != ""
}

// rerunsFile holds the Actions runs sdlc has cancelled and run again
// because they stalled, one a line, the newest rerunsKept, so a run is
// rerun once and a second stall goes to dk.
func rerunsFile() string { return filepath.Join(stateDir(), "ci-reruns") }

// rerunsKept is how many reruns rerunsFile keeps.
const rerunsKept = 200

// rerunTries and rerunPause bound the wait for a cancelled run to finish
// cancelling: GitHub refuses to rerun a run still in progress.
// SDLC_RERUN_PAUSE, a test's, shortens the pause.
var (
	rerunTries = 10
	rerunPause = func() time.Duration {
		if d, err := time.ParseDuration(os.Getenv("SDLC_RERUN_PAUSE")); err == nil {
			return d
		}
		return 3 * time.Second
	}()
)

// unstick cancels and reruns, once, the Actions run of a required check of p
// that has sat queued or pending past hangsAfter (sdlc-atx4): a run GitHub
// lost sits so for hours, and a rerun clears it. It says what it did, or
// with blocked, that the run stalled again after its rerun, so the PR waits
// on dk; "" when no run has stalled. Callers ask only while CI runs or
// hangs (ciWaits).
func unstick(ctx context.Context, p pr) (said string, blocked bool, err error) {
	s, ok := stalledRun(ctx, p, time.Now())
	if !ok {
		return "", false, nil
	}
	var runs []string
	for _, l := range readLines(rerunsFile()) {
		runs = append(runs, l[0])
	}
	if slices.Contains(runs, s.run) {
		return fmt.Sprintf("blocked by CI check %s: its run %s stalled again after sdlc ran it again, and has sat %dh: gh run view %s", s.name, s.run, int(s.sat.Hours()), s.run), true, nil
	}
	_, cerr := command(ctx, "gh", "run", "cancel", s.run) // a run that ended meanwhile is rerun all the same
	for try := 0; ; try++ {
		_, err = command(ctx, "gh", "run", "rerun", s.run)
		if err == nil || try == rerunTries-1 {
			break
		}
		select {
		case <-ctx.Done():
			return "", false, ctx.Err()
		case <-time.After(rerunPause):
		}
	}
	if err != nil {
		return "", false, fmt.Errorf("CI check %s sat queued or pending for %dh, and its run %s was not run again: %w", s.name, int(s.sat.Hours()), s.run, errors.Join(err, cerr))
	}
	// recorded once it ran again, so a rerun GitHub refused is tried again
	runs = append(runs, s.run)
	if err := writeLines(rerunsFile(), lines(runs[max(0, len(runs)-rerunsKept):])); err != nil {
		return "", false, fmt.Errorf("CI check %s stalled and its run %s runs again, but the rerun is not recorded: %w", s.name, s.run, err)
	}
	return fmt.Sprintf("CI check %s sat queued or pending for %dh: cancelled run %s and ran it again", s.name, int(s.sat.Hours()), s.run), false, nil
}

// ciWaits says whether w waits on CI that runs, so a stalled run may hold it
// (unstick).
func ciWaits(w wait) bool { return w == onHung || w == onRunning || w == onUnknown }
