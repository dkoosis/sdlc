package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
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
		"com.mnemd.nightly":      "\tpath = " + jobPlist(t, dir, "com.mnemd.nightly", daily, old) + "\n\tstderr path = " + nightlyErr + "\n\truns = 2\n\tlast exit code = 1\n",
		"com.dk.journal-nightly": "\tpath = " + jobPlist(t, dir, "com.dk.journal-nightly", daily, old) + "\n\truns = 0\n\tlast exit code = (never exited)\n",
		"com.pick.update-prices": "\tpath = " + jobPlist(t, dir, "com.pick.update-prices", daily, now.Add(-time.Hour)) + "\n\truns = 0\n\tlast exit code = (never exited)\n", // loaded an hour ago: not due yet
		"com.apple.thing":        "\tpath = /nowhere\n\truns = 1\n\tlast exit code = 3\n",
	}
	jobs["com.dk.sdlc-health"] = "\tpath = " + jobPlist(t, dir, "com.dk.sdlc-health", `<key>StartInterval</key><integer>900</integer>`, old) +
		"\n\truns = 40\n\tlast exit code = 0\n\tendpoints = {\n\t\tpath = /nested/not/the/job\n\t\tlast exit code = 9\n\t}\n"
	var lb strings.Builder
	lb.WriteString("PID\tStatus\tLabel\n")
	for label := range jobs {
		lb.WriteString("-\t0\t" + label + "\n")
	}
	list := lb.String()
	appendHealthLog(now, "/Users/dk/Projects/dk/sdlc", nightlyLine+"North Star: no reading on cost: mnemd did not answer: exit status 2")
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
		"com.dk.sdlc-health failing since 2026-11-22: mnemd: North Star: mnemd did not answer: exit status 2; nightly: sdlc: North Star: no reading on cost: mnemd did not answer: exit status 2",
		"com.mnemd.nightly failing since 2026-11-23: exit 1: nightly: gog: token expired",
	}
	slices.Sort(sent)
	if !slices.Equal(sent, want) {
		t.Errorf("told dk:\n%s\nwant:\n%s", strings.Join(sent, "\n"), strings.Join(want, "\n"))
	}

	// a job fired six nights a week is due daily, two days over its night off
	var sixNights strings.Builder
	for _, d := range []string{"0", "2", "3", "4", "5", "6"} {
		sixNights.WriteString("<dict><key>Weekday</key><integer>" + d + "</integer><key>Hour</key><integer>2</integer></dict>")
	}
	if p := jobPeriod(context.Background(), jobPlist(t, dir, "com.dk.six-nights", "<key>StartCalendarInterval</key><array>"+sixNights.String()+"</array>", old)); p != 48*time.Hour {
		t.Errorf("a six-night job's period is %v, want 48h", p)
	}

	// a monthly job on a day some months lack is due at most every 62 days
	if p := jobPeriod(context.Background(), jobPlist(t, dir, "com.dk.monthly", `<key>StartCalendarInterval</key><dict><key>Day</key><integer>31</integer></dict>`, old)); p != 62*24*time.Hour {
		t.Errorf("a Day 31 job's period is %v, want 62 days", p)
	}

	// the same day, a second check tells him nothing again
	sent = nil
	if out := check(); len(sent) != 0 || strings.Count(out, "failing since") != 3 {
		t.Errorf("a second check sent %q, said:\n%s", sent, out)
	}

	// the banner shows them first
	notes := healthNotes(t.TempDir(), nil, now)
	said := make([]string, 0, 3)
	for _, n := range notes[:min(3, len(notes))] {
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
	// the nightly run logs nothing when it succeeds: yesterday's failure is not today's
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

	// sdlc's one job, as deploy/ installs it, logs to its own file; the
	// 15-minute run's own lines after the failure are not its error
	raw, err := command(context.Background(), "plutil", "-extract", "StandardErrorPath", "raw", "-o", "-", "../../deploy/com.dk.sdlc-health.plist")
	must(t, err)
	path := strings.ReplaceAll(strings.TrimSpace(raw), "@HOME@", dir)
	must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	must(t, os.WriteFile(path, []byte("com.dk.sdlc-health wrote this\nStarted the weekly run; log /x/weekly.log\nNo loops stopped: none waiting\n"), 0o644))
	jobs["com.dk.sdlc-health"] = strings.Replace(jobs["com.dk.sdlc-health"], "last exit code = 0", "stderr path = "+path+"\n\tlast exit code = 1", 1)
	if out := check(); !strings.Contains(out, "com.dk.sdlc-health failing since 2026-12-07: exit 1: com.dk.sdlc-health wrote this\n") {
		t.Errorf("the failed job did not quote its own line:\n%s", out)
	}
	jobs["com.dk.sdlc-health"] = strings.Replace(jobs["com.dk.sdlc-health"], "last exit code = 1", "last exit code = 0", 1)

	// a weekly run the job started, which failed, is the job's failure
	appendHealthLog(now, dir, weeklyFailed+"lintbrush is not installed")
	if out := check(); !strings.Contains(out, "com.dk.sdlc-health failing since 2026-12-07: "+filepath.Base(dir)+": "+weeklyFailed+"lintbrush is not installed\n") {
		t.Errorf("a failed weekly run was not the job's failure:\n%s", out)
	}

	// a boot time it cannot read is said, not taken silently as now
	host.booted = func(context.Context) (time.Time, error) { return time.Time{}, os.ErrNotExist }
	if out := check(); !strings.Contains(out, "could not read the boot time") {
		t.Errorf("an unread boot time was not said:\n%s", out)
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
	// as the job runs it: with deploy/'s PATH, which leaves out /usr/sbin
	path, err := command(ctx, "plutil", "-extract", "EnvironmentVariables.PATH", "raw", "-o", "-", "../../deploy/com.dk.sdlc-health.plist")
	must(t, err)
	t.Setenv("PATH", strings.ReplaceAll(strings.TrimSpace(path), "@HOME@", os.Getenv("HOME")))
	host := realJobHost()
	booted, err := host.booted(ctx)
	if err != nil || time.Since(booted) <= 0 || time.Since(booted) > 3*365*24*time.Hour {
		t.Errorf("boot time %v, %v", booted, err)
	}
	list, err := host.list(ctx)
	if err != nil {
		t.Fatal(err)
	}
	label := "com.dk.sdlc-health"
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
	if p := jobPeriod(ctx, j.plist); p != 15*time.Minute && p != 168*time.Hour { // 15m once install.sh has loaded the one job, 168h before
		t.Errorf("period %v from %s, want 15m or 168h", p, j.plist)
	}
}

// jobArgs is the command launchd runs, as deploy/'s one plist has it: its
// ProgramArguments, @HOME@ unfilled.
func jobArgs(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile("../../deploy/com.dk.sdlc-health.plist")
	must(t, err)
	_, list, _ := strings.Cut(string(raw), "<key>ProgramArguments</key>")
	list, _, _ = strings.Cut(list, "</array>")
	found := regexp.MustCompile(`<string>([^<]*)</string>`).FindAllStringSubmatch(list, -1)
	args := make([]string, 0, len(found))
	for _, m := range found {
		args = append(args, m[1])
	}
	return args
}

// TestNightlyRepos: the one job deploy/ installs runs the nightly checks in
// each repo whose health epic they file under, lifund/data-warehouse (dw-ywqf.8)
// and lifund/data-artifacts (da-6lo.3) among them. It reads the XML itself, so
// CI off macOS checks it too.
func TestNightlyRepos(t *testing.T) {
	args := jobArgs(t)
	repos := []string{"dk/mnemd", "dk/sdlc", "dk/cc-plugins", "lifund/data-warehouse", "lifund/data-artifacts"}
	want := make([]string, 0, 1+2*len(repos))
	want = append(want, "@HOME@/.claude/plugins/marketplaces/sdlc/bin/sdlc-health")
	for _, r := range repos {
		want = append(want, "--tournaments", "@HOME@/Projects/"+r)
	}
	if !slices.Equal(args, want) {
		t.Errorf("ProgramArguments\n%q\nwant\n%q", args, want)
	}
}
