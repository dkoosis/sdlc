package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// jobPlist writes a launchd plist for label in dir, its schedule the XML in sched.
func jobPlist(t *testing.T, dir, label, sched string, at time.Time) string {
	t.Helper()
	path := filepath.Join(dir, label+".plist")
	body := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict><key>Label</key><string>` + label + `</string>` + sched + `</dict></plist>
`
	must(t, os.WriteFile(path, []byte(body), 0o644))
	must(t, os.Chtimes(path, at, at))
	return path
}

// TestHealthJobs: over a faked launchctl and health log, the job check
// tells dk of a job whose last exit is not 0, with its error line; of one
// that has not run past its first due time; and of one whose run logged
// "did not answer" though it exited 0; not of a healthy job or of another
// vendor's. A second check the same day tells him nothing again; a job that
// recovers sends nothing and leaves the banner, which shows the rest first.
// Each is failing since the date of the run that failed, where the health
// log's line or the job's stderr log gives one. The weekly run's logged
// failure stands, whatever the date, until a later weekly run logs.
func TestHealthJobs(t *testing.T) {
	if _, err := os.Stat("/usr/bin/plutil"); err != nil {
		t.Skip("plutil reads the plists: macOS only")
	}
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	now := time.Date(2026, 11, 24, 9, 0, 0, 0, time.Local)
	old := now.Add(-10 * 24 * time.Hour)
	daily := `<key>StartCalendarInterval</key><dict><key>Hour</key><integer>2</integer><key>Minute</key><integer>0</integer></dict>`
	nightlyErr := filepath.Join(dir, "nightly.log")
	must(t, os.WriteFile(nightlyErr, []byte("starting\nnightly: gog: token expired\n\ncom.mnemd.nightly failing since 2026-11-23: exit 1: an earlier check in the shared log\nStopped a loop waiting on pid 4: that job finished.\n"), 0o644))
	failedAt := time.Date(2026, 11, 23, 20, 0, 0, 0, time.Local) // the nightly run failed the day before the check first saw it
	must(t, os.Chtimes(nightlyErr, failedAt, failedAt))
	jobs := map[string]string{ // label → launchctl print
		"com.mnemd.nightly":       "\tpath = " + jobPlist(t, dir, "com.mnemd.nightly", daily, old) + "\n\tstderr path = " + nightlyErr + "\n\truns = 2\n\tlast exit code = 1\n",
		"com.dk.journal-nightly":  "\tpath = " + jobPlist(t, dir, "com.dk.journal-nightly", daily, old) + "\n\truns = 0\n\tlast exit code = (never exited)\n",
		"com.dk.sdlc-tournaments": "\tpath = " + jobPlist(t, dir, "com.dk.sdlc-tournaments", daily, old) + "\n\truns = 1\n\tlast exit code = 0\n",
		"com.dk.sdlc-health-loops": "\tpath = " + jobPlist(t, dir, "com.dk.sdlc-health-loops", `<key>StartInterval</key><integer>900</integer>`, old) +
			"\n\truns = 40\n\tlast exit code = 0\n\tendpoints = {\n\t\tpath = /nested/not/the/job\n\t\tlast exit code = 9\n\t}\n",
		"com.pick.update-prices": "\tpath = " + jobPlist(t, dir, "com.pick.update-prices", daily, now.Add(-time.Hour)) + "\n\truns = 0\n\tlast exit code = (never exited)\n", // loaded an hour ago: not due yet
		"com.apple.thing":        "\tpath = /nowhere\n\truns = 1\n\tlast exit code = 3\n",
	}
	jobs["com.dk.sdlc-health"] = "\tpath = " + jobPlist(t, dir, "com.dk.sdlc-health", `<key>StartCalendarInterval</key><dict><key>Weekday</key><integer>0</integer><key>Hour</key><integer>22</integer></dict>`, old) + "\n\truns = 3\n\tlast exit code = 0\n"
	var lb strings.Builder
	lb.WriteString("PID\tStatus\tLabel\n")
	for label := range jobs {
		lb.WriteString("-\t0\t" + label + "\n")
	}
	list := lb.String()
	appendHealthLog(now, "/Users/dk/Projects/dk/sdlc", nightlyLine+"North Star: no tournament on cost: mnemd did not answer: exit status 2")
	// the weekly run starts Sunday 22:00 and logs past midnight under its start's date
	appendHealthLog(now.AddDate(0, 0, -2), "/Users/dk/Projects/dk/mnemd", "North Star: mnemd did not answer: exit status 2")
	var sent []string
	host := jobHost{
		list:   func(context.Context) (string, error) { return list, nil },
		print:  func(_ context.Context, label string) (string, error) { return jobs[label], nil },
		booted: func(context.Context) (time.Time, error) { return old, nil },
		notify: func(_ context.Context, line string) error { sent = append(sent, line); return nil },
		now:    func() time.Time { return now },
	}
	check := func() string {
		t.Helper()
		var out bytes.Buffer
		must(t, Health{}.jobs(context.Background(), &out, host))
		return out.String()
	}
	check()
	want := []string{
		"com.dk.journal-nightly failing since 2026-11-24: has not fired since " + old.Format("01-02 15:04") + ", though due every 24h0m0s",
		"com.dk.sdlc-health failing since 2026-11-22: mnemd: North Star: mnemd did not answer: exit status 2",
		"com.dk.sdlc-tournaments failing since 2026-11-24: sdlc: North Star: no tournament on cost: mnemd did not answer: exit status 2",
		"com.mnemd.nightly failing since 2026-11-23: exit 1: nightly: gog: token expired",
	}
	slices.Sort(sent)
	if !slices.Equal(sent, want) {
		t.Errorf("told dk:\n%s\nwant:\n%s", strings.Join(sent, "\n"), strings.Join(want, "\n"))
	}

	// the nightly tournaments job fires six nights a week: due daily, two days over its night off
	if p := jobPeriod(context.Background(), "../../deploy/com.dk.sdlc-tournaments.plist"); p != 48*time.Hour {
		t.Errorf("the tournaments job's period is %v, want 48h", p)
	}

	// a monthly job on a day some months lack is due at most every 62 days
	if p := jobPeriod(context.Background(), jobPlist(t, dir, "com.dk.monthly", `<key>StartCalendarInterval</key><dict><key>Day</key><integer>31</integer></dict>`, old)); p != 62*24*time.Hour {
		t.Errorf("a Day 31 job's period is %v, want 62 days", p)
	}

	// the same day, a second check tells him nothing again
	sent = nil
	if out := check(); len(sent) != 0 || strings.Count(out, "failing since") != 4 {
		t.Errorf("a second check sent %q, said:\n%s", sent, out)
	}

	// the banner shows them first
	notes := healthNotes(t.TempDir(), nil, now)
	said := make([]string, 0, 4)
	for _, n := range notes[:min(4, len(notes))] {
		said = append(said, n[0])
	}
	slices.Sort(said)
	if !slices.Equal(said, want) {
		t.Errorf("banner's first notes %q, want %q", said, want)
	}

	// a recovered job sends nothing and leaves the banner; one still failing is told again next day
	jobs["com.mnemd.nightly"] = strings.Replace(jobs["com.mnemd.nightly"], "last exit code = 1", "last exit code = 0", 1)
	now, sent = now.Add(24*time.Hour), nil
	check()
	for _, s := range sent {
		if strings.HasPrefix(s, "com.mnemd.nightly") {
			t.Errorf("a recovered job sent %q", s)
		}
	}
	for _, s := range sent { // the nightly run logs nothing when it succeeds; yesterday's failure is not today's
		if strings.HasPrefix(s, "com.dk.sdlc-tournaments") {
			t.Errorf("a nightly run that failed yesterday was told again: %q", s)
		}
	}
	if !slices.Contains(sent, "com.dk.sdlc-health failing since 2026-11-22: mnemd: North Star: mnemd did not answer: exit status 2") {
		t.Errorf("the next day, the weekly run's failure was not told again: %q", sent)
	}
	if !slices.Contains(sent, "com.dk.journal-nightly failing since 2026-11-24: has not fired since "+old.Format("01-02 15:04")+", though due every 24h0m0s") {
		t.Errorf("the next day, a job still failing was not told again: %q", sent)
	}
	for _, n := range healthNotes(t.TempDir(), nil, now) {
		if strings.HasPrefix(n[0], "com.mnemd.nightly") {
			t.Errorf("a recovered job stays in the banner: %q", n[0])
		}
	}

	// the next Sunday morning, before the weekly run starts at 22:00, its last failure still stands
	now, sent = time.Date(2026, 11, 29, 9, 0, 0, 0, time.Local), nil
	if out := check(); !strings.Contains(out, "com.dk.sdlc-health failing since") {
		t.Errorf("the weekly run's failure cleared before its next run:\n%s", out)
	}

	// that Sunday the Mac is off and the run does not fire: on Monday its last failure still stands
	now = time.Date(2026, 11, 30, 9, 0, 0, 0, time.Local)
	if out := check(); !strings.Contains(out, "com.dk.sdlc-health failing since 2026-11-22: mnemd: North Star: mnemd did not answer") {
		t.Errorf("a Sunday's logged failure was dropped on Monday after a missed run:\n%s", out)
	}

	// the next weekly run logs no failure, and it clears
	appendHealthLog(time.Date(2026, 12, 6, 22, 0, 0, 0, time.Local), "/Users/dk/Projects/dk/mnemd", "health: ok")
	now = time.Date(2026, 12, 7, 9, 0, 0, 0, time.Local)
	if out := check(); strings.Contains(out, "com.dk.sdlc-health failing") {
		t.Errorf("the weekly run's failure stands after a run that logged none:\n%s", out)
	}

	// a run that fails and writes nothing to stderr is not dated from the run before's write
	jobs["com.mnemd.nightly"] = strings.Replace(jobs["com.mnemd.nightly"], "last exit code = 0", "last exit code = 1", 1)
	before := now.Add(-24*time.Hour + 5*time.Minute) // yesterday's run wrote a warning, a day less 5 minutes ago
	must(t, os.Chtimes(nightlyErr, before, before))
	if out := check(); !strings.Contains(out, "com.mnemd.nightly failing since 2026-12-07: exit 1") {
		t.Errorf("a failure was dated from the run before's stderr write:\n%s", out)
	}

	// sdlc's three jobs, as deploy/ installs them, each log to their own file:
	// the weekly run fails, then the nightly and 15-minute runs write after it,
	// and the weekly job quotes its own line
	sdlcJobs := []string{"com.dk.sdlc-health", "com.dk.sdlc-tournaments", "com.dk.sdlc-health-loops"}
	for _, label := range sdlcJobs {
		raw, err := command(context.Background(), "plutil", "-extract", "StandardErrorPath", "raw", "-o", "-", "../../deploy/"+label+".plist")
		must(t, err)
		path := strings.ReplaceAll(strings.TrimSpace(raw), "@HOME@", dir)
		must(t, os.MkdirAll(filepath.Dir(path), 0o755))
		f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		must(t, err)
		_, err = f.WriteString(label + " wrote this\n")
		must(t, err)
		must(t, f.Close())
		if label == "com.dk.sdlc-health" {
			jobs[label] = strings.Replace(jobs[label], "last exit code = 0", "stderr path = "+path+"\n\tlast exit code = 1", 1)
		}
	}
	if out := check(); !strings.Contains(out, "com.dk.sdlc-health failing since 2026-12-07: exit 1: com.dk.sdlc-health wrote this\n") {
		t.Errorf("the failed weekly job did not quote its own line:\n%s", out)
	}
}

// TestHealthLoopsJobCheckFails: when the job check cannot read launchd,
// the 15-minute run exits with its error, so launchd records the failure.
func TestHealthLoopsJobCheckFails(t *testing.T) {
	bin := t.TempDir()
	for _, name := range []string{"ps", "launchctl"} {
		must(t, os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nexit 1\n"), 0o755))
	}
	t.Setenv("PATH", bin)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	err := Health{Loops: true, DryRun: true}.run(context.Background(), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "launchctl") {
		t.Errorf("a failed launchctl list returned %v", err)
	}
}

// TestJobHostContract: the parsers read what the real launchctl and sysctl
// print, so the fixtures above are what this Mac says. Skipped where
// launchd or sdlc's loop job is not.
func TestJobHostContract(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("launchd is macOS")
	}
	ctx := context.Background()
	host := realJobHost()
	booted, err := host.booted(ctx)
	if err != nil || time.Since(booted) <= 0 || time.Since(booted) > 3*365*24*time.Hour {
		t.Errorf("boot time %v, %v", booted, err)
	}
	list, err := host.list(ctx)
	if err != nil {
		t.Fatal(err)
	}
	label := "com.dk.sdlc-health-loops"
	if !strings.Contains(list, "\t"+label+"\n") {
		t.Skipf("%s is not loaded here", label)
	}
	raw, err := host.print(ctx, label)
	if err != nil {
		t.Fatal(err)
	}
	j := parseLaunchdJob(raw)
	if !strings.HasSuffix(j.plist, label+".plist") || j.exit == "" || j.stderr == "" {
		t.Errorf("read %+v from:\n%s", j, raw)
	}
	if p := jobPeriod(ctx, j.plist); p != 15*time.Minute {
		t.Errorf("period %v, want 15m", p)
	}
}
