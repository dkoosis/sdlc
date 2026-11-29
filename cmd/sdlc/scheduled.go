package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"
	"time"
)

// One launchd job, com.dk.sdlc-health, wakes every 15 minutes and runs
// whichever of the loop check, the nightly tournament step and the weekly
// run is due (sdlc-o0sx), so Login Items lists one sdlc-health and not
// three entries named sdlc. dk, 2026-11-28: "it seems wrong to me that
// we'd have a job for every single teeny little itty-bitty task."

// runClock is when a run is due: at hour:00 on each of days.
type runClock struct {
	days []time.Weekday
	hour int
}

var (
	weeklyAt  = runClock{[]time.Weekday{time.Sunday}, 22}
	nightlyAt = runClock{[]time.Weekday{time.Sunday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday, time.Saturday}, 2} // not Monday's: Sunday's weekly run has just run every tournament step
)

// last is the latest time at or before now that the runClock fires.
func (s runClock) last(now time.Time) time.Time {
	for d := range 8 {
		day := now.AddDate(0, 0, -d)
		at := time.Date(day.Year(), day.Month(), day.Day(), s.hour, 0, 0, 0, now.Location())
		if !at.After(now) && slices.Contains(s.days, at.Weekday()) {
			return at
		}
	}
	return time.Time{}
}

// spawner starts sdlc health with args, apart from this run, its output appended to log.
type spawner func(args []string, log string) error

// spawnHealth starts sdlc health in a session of its own, so it outlives
// the 15-minute job, which launchd does not fire again while it runs.
func spawnHealth(args []string, log string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(log), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	cmd := exec.CommandContext(context.Background(), exe, append([]string{"health"}, args...)...) // no context ends it: it outlives this run
	cmd.Stdout, cmd.Stderr = f, f
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// scheduledLog is where a run the 15-minute job started writes.
func scheduledLog(key string) string { return filepath.Join(stateDir(), "health", key+".log") }

// scheduled starts the weekly run and the nightly tournament step, in the
// repos h.Tournaments names, each when its time has come since it last
// started. A run is marked started before it starts, so the next wake does
// not start it twice. The first wake marks each and starts none: installing
// the job starts no $30 run.
func (h Health) scheduled(out io.Writer, now time.Time, spawn spawner) error {
	state := readLines(healthState())
	var errs []error
	for _, r := range []struct {
		key  string
		at   runClock
		args []string
	}{{"weekly", weeklyAt, nil}, {"nightly", nightlyAt, tournamentArgs(h.Tournaments)}} {
		if len(r.args) == 0 && r.key == "nightly" {
			continue // no repo named
		}
		started, _ := stateAt(state, "scheduled", r.key)
		if !started.IsZero() && !started.Before(r.at.last(now)) {
			continue
		}
		if h.DryRun {
			if !started.IsZero() {
				_ = write(out, fmt.Sprintf("would start the %s run\n", r.key))
			}
			continue
		}
		if err := setStateAt("scheduled", r.key, now, ""); err != nil {
			errs = append(errs, err)
			continue
		}
		if started.IsZero() {
			continue
		}
		if err := spawn(r.args, scheduledLog(r.key)); err != nil {
			errs = append(errs, fmt.Errorf("the %s run did not start: %w", r.key, err))
			continue
		}
		_ = write(out, fmt.Sprintf("Started the %s run; log %s\n", r.key, scheduledLog(r.key)))
	}
	return errors.Join(errs...)
}

func tournamentArgs(repos []string) []string {
	args := make([]string, 0, 2*len(repos))
	for _, r := range repos {
		args = append(args, "--tournaments", r)
	}
	return args
}
