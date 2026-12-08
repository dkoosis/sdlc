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
	"strconv"
	"syscall"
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

// rerunsFile holds the Actions runs sdlc has cancelled because they
// stalled, one a line, the newest rerunsKept: the run, when it was
// recorded (unix seconds) and, for a run whose rerun GitHub refused,
// "cancelled". A run rerun once whose stall comes back goes to dk; a run
// left cancelled is rerun on the next pass (rerunCancelled).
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

// rerun is a line of rerunsFile.
type rerun struct {
	run       string
	at        time.Time
	cancelled bool
}

func readReruns() []rerun {
	ls := readLines(rerunsFile())
	out := make([]rerun, 0, len(ls))
	for _, l := range ls {
		r := rerun{run: l[0]}
		if len(l) > 1 {
			if sec, err := strconv.ParseInt(l[1], 10, 64); err == nil {
				r.at = time.Unix(sec, 0)
			}
		}
		r.cancelled = len(l) > 2 && l[2] == "cancelled"
		out = append(out, r)
	}
	return out
}

// writeReruns records run, replacing its earlier line, and keeps the
// newest rerunsKept.
func writeReruns(rs []rerun, run string, cancelled bool) error {
	rs = slices.DeleteFunc(slices.Clone(rs), func(r rerun) bool { return r.run == run })
	rs = append(rs, rerun{run: run, at: time.Now(), cancelled: cancelled})
	kept := rs[max(0, len(rs)-rerunsKept):]
	ls := make([][]string, 0, len(kept))
	for _, r := range kept {
		l := []string{r.run, strconv.FormatInt(r.at.Unix(), 10)}
		if r.cancelled {
			l = append(l, "cancelled")
		}
		ls = append(ls, l)
	}
	return writeLines(rerunsFile(), ls)
}

// rerunCancelled is the check of p whose run sdlc cancelled and GitHub
// would not rerun, which now reads CANCELLED, and false when none does.
func rerunCancelled(p pr, rs []rerun) (stall, bool) {
	for _, c := range p.Checks {
		m := actionsRun.FindStringSubmatch(c.DetailsURL)
		if m == nil || c.Conclusion != "CANCELLED" ||
			!slices.ContainsFunc(rs, func(r rerun) bool { return r.run == m[1] && r.cancelled }) ||
			c.Name != "" && slices.ContainsFunc(p.Checks, func(o check) bool { return o.Name == c.Name && o.StartedAt > c.StartedAt }) {
			continue
		}
		return stall{name: cmp.Or(c.Name, c.Context), run: m[1]}, true
	}
	return stall{}, false
}

// unstick cancels and reruns, once, the Actions run of a required check of p
// that has sat queued or pending past hangsAfter (sdlc-atx4): a run GitHub
// lost sits so for hours, and a rerun clears it. A run it cancelled but
// GitHub would not rerun is rerun on a later call, though its check now
// reads CANCELLED. It says what it did, or with blocked, that the run
// stalled again after its rerun, so the PR waits on dk; "" when no run has
// stalled. Callers ask while CI runs, hangs or fails (mayUnstick). One
// caller at a time reads and writes rerunsFile, so two that see the same
// stall cancel and rerun it once.
func unstick(ctx context.Context, p pr) (said string, blocked bool, err error) {
	now := time.Now() // p was read before now
	f, err := lock("ci-reruns", syscall.LOCK_EX)
	if err != nil {
		return "", false, fmt.Errorf("the CI rerun record is not locked: %w", err)
	}
	defer func() { _ = f.Close() }()
	rs := readReruns()
	s, ok := stalledRun(ctx, p, now)
	cancel := ok
	if !ok {
		if s, ok = rerunCancelled(p, rs); !ok {
			return "", false, nil
		}
	}
	if i := slices.IndexFunc(rs, func(r rerun) bool { return r.run == s.run }); i >= 0 && !rs[i].cancelled {
		if rs[i].at.After(now) { // another caller reran it after p was read
			return fmt.Sprintf("CI check %s: its run %s runs again since %s", s.name, s.run, rs[i].at.Format("15:04")), false, nil
		}
		return fmt.Sprintf("blocked by CI check %s: its run %s stalled again after sdlc ran it again, and has sat %dh: gh run view %s", s.name, s.run, int(s.sat.Hours()), s.run), true, nil
	}
	var cerr error
	if cancel {
		_, cerr = command(ctx, "gh", "run", "cancel", s.run) // a run that ended meanwhile is rerun all the same
	}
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
		if cerr == nil { // left cancelled, so the next call reruns it
			if werr := writeReruns(rs, s.run, true); werr != nil {
				err = errors.Join(err, werr)
			}
		}
		return "", false, fmt.Errorf("CI check %s stalled, and its run %s was not run again: gh run rerun %s: %w", s.name, s.run, s.run, errors.Join(err, cerr))
	}
	if err := writeReruns(rs, s.run, false); err != nil {
		return "", false, fmt.Errorf("CI check %s stalled and its run %s runs again, but the rerun is not recorded: %w", s.name, s.run, err)
	}
	if !cancel {
		return fmt.Sprintf("CI check %s was left cancelled when GitHub would not run it again: ran run %s again", s.name, s.run), false, nil
	}
	return fmt.Sprintf("CI check %s sat queued or pending for %dh: cancelled run %s and ran it again", s.name, int(s.sat.Hours()), s.run), false, nil
}

// ciWaits says whether w waits on CI that runs, so a stalled run may hold it
// (unstick).
func ciWaits(w wait) bool { return w == onHung || w == onRunning || w == onUnknown }

// mayUnstick says whether unstick may act on a PR that waits on w: CI that
// runs, or that fails because a run sdlc cancelled was not rerun.
func mayUnstick(w wait) bool { return ciWaits(w) || w == onFailing }

// staleAttempt says whether p still lists the old attempt of a run sdlc
// reran since the reruns record read before (one not in it as now), one
// that started before the rerun, less rerunSkew, or has no start: GitHub
// shows the cancelled or stalled attempt for a while after gh run rerun, and
// merge, which reran it, waits on it in place of calling it failing or
// stalled again (sdlc-53y1). A PR whose other checks fail is not waited
// on: its failure is reported at once.
func staleAttempt(p pr, before []rerun) bool {
	rs := slices.DeleteFunc(readReruns(), func(r rerun) bool { return r.cancelled || slices.Contains(before, r) })
	stale := func(c check) bool {
		m := actionsRun.FindStringSubmatch(c.DetailsURL)
		if m == nil || c.Name != "" && slices.ContainsFunc(p.Checks, func(o check) bool { return o.Name == c.Name && o.StartedAt > c.StartedAt }) {
			return false
		}
		i := slices.IndexFunc(rs, func(r rerun) bool { return r.run == m[1] })
		if i < 0 {
			return false
		}
		at, err := time.Parse(time.RFC3339, c.StartedAt)
		return err != nil || at.Before(rs[i].at.Add(-rerunSkew))
	}
	rest := p
	rest.Checks = slices.DeleteFunc(slices.Clone(p.Checks), stale)
	return len(rest.Checks) < len(p.Checks) && rest.ci() != "failing"
}

// rerunSkew is how far the local clock, which dates a rerun (writeReruns),
// may run ahead of GitHub's, which dates its new attempt: an attempt that
// started within it of the rerun is the new one, not the old (staleAttempt).
// The old attempt of a stalled run sat for hours.
const rerunSkew = time.Minute
