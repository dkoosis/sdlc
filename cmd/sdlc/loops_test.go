package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// wrapped is a command as Claude Code runs it: a bash with the shell
// snapshot, the command inside the eval quotes.
func wrapped(cmd string) string {
	return "/bin/bash -c source /Users/dk/.claude/shell-snapshots/snapshot-bash-1.sh 2>/dev/null || true && shopt -u extglob && eval '" + cmd + "' < /dev/null && pwd -P >| /tmp/claude-cwd"
}

// loopTable is a fixture process table: pid, ppid, lstart, command.
func loopTable() string {
	rows := []struct {
		pid, ppid int
		at, cmd   string
	}{
		{100, 1, "Sun Nov 15 08:00:00 2026", "claude"},
		{200, 100, "Sun Nov 15 09:00:00 2026", wrapped("while kill -0 55584 2>/dev/null; do sleep 5; done; echo done")}, // its job is gone
		{201, 100, "Sun Nov 15 09:00:00 2026", wrapped("until [ -s /tmp/cache-ship.out ]; do sleep 5; done")},           // waits on a file: stays
		{202, 100, "Sun Nov 15 09:00:00 2026", wrapped("while kill -0 4242 2>/dev/null; do sleep 5; done")},             // its job lives: stays
		{203, 77, "Sun Nov 15 09:00:00 2026", wrapped("tail -f /tmp/cache-ship.out")},                                   // its session is gone
		{210, 100, "Sun Nov 15 10:00:00 2026", wrapped("for i in $(seq 1 3); do gh pr checks 612 | grep -q pending || break; sleep 30; done")},
		{211, 100, "Sun Nov 15 10:30:00 2026", wrapped("for i in $(seq 1 5); do gh pr checks 612 | grep -q pending || break; sleep 30; done")}, // newer: stays
		{220, 100, "Sun Nov 15 09:00:00 2026", wrapped("sleep 295")},
		{300, 100, "Sun Nov  5 09:00:00 2026", wrapped("sdlc ship")},
		{301, 100, "Sun Nov 15 09:00:00 2026", wrapped("make check")},
		{302, 100, "Sun Nov 15 09:00:00 2026", "claude -p /sdlc:build sdlc-6oce.8 --max-budget-usd 5"},
		{303, 1, "Sun Nov 15 09:00:00 2026", wrapped("sdlc ship")}, // no loop, though its session is gone
		{304, 1, "Sun Nov 15 09:00:00 2026", "make check"},
		{305, 1, "Sun Nov 15 09:00:00 2026", "sleep 295"},                                 // the sleep itself is no shell
		{306, 1, "Sun Nov 15 09:00:00 2026", "/bin/bash -c while true; do sleep 1; done"}, // dk's own, no snapshot
		{307, 100, "Sun Nov 15 09:00:00 2026", wrapped("sleep 5; make check")},
	}
	var b strings.Builder
	b.WriteString("  PID  PPID STARTED                      COMMAND\n")
	for _, r := range rows {
		fmt.Fprintf(&b, "%5d %5d %s %s\n", r.pid, r.ppid, r.at, r.cmd)
	}
	return b.String()
}

// fakeHost reads table, finds alive the pids in live, and records the stops.
func fakeHost(table string, live ...int) (loopHost, *[]int) {
	var stopped []int
	byPID := map[int]string{}
	procs, _ := parseProcs(table)
	for _, p := range procs {
		byPID[p.pid] = p.start
	}
	return loopHost{
		ps:      func(context.Context) (string, error) { return table, nil },
		started: func(_ context.Context, pid int) (string, error) { return byPID[pid], nil },
		alive:   func(pid int) bool { return slices.Contains(live, pid) },
		term:    func(pid int) error { stopped = append(stopped, pid); return nil },
	}, &stopped
}

// golden is the lines of a testdata file.
func golden(t *testing.T, name string) []string {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(raw)), "\n")
}

// TestScenarioHealthLoops: over a fixture process table, the check stops
// each stray loop for its reason, in the lines dk approved, and leaves the
// loops that wait for real and every process that is no loop.
func TestScenarioHealthLoops(t *testing.T) {
	lines := golden(t, "health-loop-stops.golden")
	finished, closed, dup := lines[0], lines[1], lines[2]
	host, stopped := fakeHost(loopTable(), 100, 4242)
	var out bytes.Buffer
	res, err := Health{}.loops(context.Background(), &out, host)
	if err != nil {
		t.Fatal(err)
	}
	if want := finished + "\n" + closed + "\n" + dup + "\n"; out.String() != want {
		t.Errorf("stops:\n%s\nwant:\n%s", out.String(), want)
	}
	if want := []int{200, 203, 210}; !slices.Equal(*stopped, want) {
		t.Errorf("SIGTERM sent to %v, want %v", *stopped, want)
	}
	// 201, 202, 211 and 220 keep waiting
	if res.stopped != 3 || res.running != 4 {
		t.Errorf("found %+v, want 4 running and 3 stopped", res)
	}

	// a dry run says what it would stop and stops none
	host, stopped = fakeHost(loopTable(), 100, 4242)
	out.Reset()
	if _, err := (Health{DryRun: true}).loops(context.Background(), &out, host); err != nil || len(*stopped) != 0 {
		t.Errorf("dry run: err %v, stopped %v", err, *stopped)
	}
	if want := "would: " + finished + "\nwould: " + closed + "\nwould: " + dup + "\n"; out.String() != want {
		t.Errorf("dry run said:\n%s", out.String())
	}

	// the session being closed beats nothing: a loop whose job lives, under a live session, is kept
	for _, text := range []string{"for i in $(seq 1 3); do sleep 1; done", "sleep 300", "tail -F /tmp/x.log", "until true; do sleep 1; done"} {
		if !isLoop(text) {
			t.Errorf("%q is a loop", text)
		}
	}
	for _, text := range []string{"echo while waiting for the build, sleep 5 min is rude", "for x; sleep 5", "sdlc ship", "make check", "sleep 5; make check", "sleep 60", "claude -p x", "tail -n 5 /tmp/x.log"} {
		if isLoop(text) {
			t.Errorf("%q is no loop", text)
		}
	}
}

// TestScenarioHealthLoopsFailSafe: a ps that fails, rows it cannot parse and
// a pid reused between the read and the stop leave that loop alone, and say why.
func TestScenarioHealthLoopsFailSafe(t *testing.T) {
	good := loopTable()
	for _, c := range []struct {
		name, table string
		psErr       error
		reused      bool
		want        string
		stops       []int
	}{
		{"ps fails", "", errors.New("exit status 1"), false, "No loops stopped: ps failed: exit status 1.", nil},
		{"a row that is not a row", good + "ps: something odd\n", nil, false, "No loops stopped: ps gave a row it could not read: \"ps: something odd\".", nil},
		{"a pid that is no number", good + "  x1   100 Sun Nov 15 09:00:00 2026 claude\n", nil, false, "No loops stopped: ps gave a row it could not read", nil},
		{"a start time that is no time", good + "  500   100 Sun Nov 15 25:00:00 2026 claude\n", nil, false, "No loops stopped: ps gave a row it could not read", nil},
		{"a row cut short", good + "  500   100\n", nil, false, "No loops stopped: ps gave a row it could not read", nil},
		{"a pid reused", good, nil, true, "Left pid 200 running: its start time is not the one ps read.", []int{203, 210}},
	} {
		t.Run(c.name, func(t *testing.T) {
			host, stopped := fakeHost(c.table, 100, 4242)
			if c.psErr != nil {
				host.ps = func(context.Context) (string, error) { return "", c.psErr }
			}
			if c.reused {
				host.started = func(_ context.Context, pid int) (string, error) {
					if pid == 200 {
						return "Sun Nov 15 10:59:00 2026", nil // another process holds the pid now
					}
					procs, _ := parseProcs(good)
					for _, p := range procs {
						if p.pid == pid {
							return p.start, nil
						}
					}
					return "", errors.New("gone")
				}
			}
			var out bytes.Buffer
			if _, err := (Health{}).loops(context.Background(), &out, host); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.String(), c.want) {
				t.Errorf("said:\n%s\nwant it to hold %q", out.String(), c.want)
			}
			if !slices.Equal(*stopped, c.stops) {
				t.Errorf("SIGTERM sent to %v, want %v", *stopped, c.stops)
			}
		})
	}
}

// TestScenarioHealthLoopsKeepsLiveWaits: a pipeline's forked subshell is no
// second loop, and two sessions running one command text repeat nobody.
func TestScenarioHealthLoopsKeepsLiveWaits(t *testing.T) {
	piped := "while kill -0 4242 2>/dev/null; do sleep 5; done | tee /tmp/w.log"
	rel := "until [ -s build.out ]; do sleep 5; done"
	table := "PID PPID STARTED COMMAND\n" +
		"100 1 Sun Nov 15 08:00:00 2026 claude\n101 1 Sun Nov 15 08:00:00 2026 claude\n" +
		"400 100 Sun Nov 15 09:00:00 2026 " + wrapped(piped) + "\n" +
		"401 400 Sun Nov 15 09:00:00 2026 " + wrapped(piped) + "\n" +
		"500 100 Sun Nov 15 09:00:00 2026 " + wrapped(rel) + "\n" +
		"501 101 Sun Nov 15 09:30:00 2026 " + wrapped(rel) + "\n"
	host, stopped := fakeHost(table, 100, 101, 4242)
	var out bytes.Buffer
	if _, err := (Health{}).loops(context.Background(), &out, host); err != nil || len(*stopped) != 0 {
		t.Errorf("stopped %v (%v):\n%s", *stopped, err, out.String())
	}
	// two waits of one session on a relative file, too
	same := strings.Replace(table, "501 101", "501 100", 1)
	host, stopped = fakeHost(same, 100, 101, 4242)
	if _, err := (Health{}).loops(context.Background(), &out, host); err != nil || len(*stopped) != 0 {
		t.Errorf("one session, stopped %v (%v)", *stopped, err)
	}
	// a piped loop whose job finished stops with its subshell
	host, stopped = fakeHost(table, 100, 101)
	if _, err := (Health{}).loops(context.Background(), &out, host); err != nil || !slices.Equal(*stopped, []int{400, 401}) {
		t.Errorf("a finished piped loop: stopped %v (%v), want [400 401]", *stopped, err)
	}
}

// TestHealthLoopsBanner: the banner says how many loops wait and how many
// health stopped, only when either is not 0.
func TestHealthLoopsBanner(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	line := golden(t, "banner-loops.golden")[0]
	now := time.Date(2026, 11, 15, 11, 0, 0, 0, time.UTC)
	say := func(n, m int) string {
		return fmt.Sprintf("%d waiting loops running. Health stopped %d.", n, m)
	}
	if got := loopNote(now); got != "" {
		t.Errorf("no check yet, banner said %q", got)
	}
	for _, c := range []struct{ n, m int }{{3, 12}, {0, 4}, {5, 0}, {0, 0}} {
		if err := saveLoops(loopsRun{running: c.n, stopped: c.m}, now.Add(-10*time.Minute)); err != nil {
			t.Fatal(err)
		}
		want := say(c.n, c.m)
		if c.n == 3 && c.m == 12 {
			want = line // the golden line dk approved
		}
		if c.n+c.m == 0 {
			want = ""
		}
		if got := loopNote(now); got != want {
			t.Errorf("running %d stopped %d: banner %q, want %q", c.n, c.m, got, want)
		}
	}
	// a check from yesterday is not today's pile-up
	if err := saveLoops(loopsRun{running: 3, stopped: 12}, now.Add(-25*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := loopNote(now); got != "" {
		t.Errorf("an old check showed %q", got)
	}
	// the health notes carry it
	if err := saveLoops(loopsRun{running: 3, stopped: 12}, now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if notes := healthNotes(t.TempDir(), nil, now); len(notes) != 1 || notes[0][0] != say(3, 12) {
		t.Errorf("health notes %q", notes)
	}
}

// TestHealthPlist: deploy/ holds one launchd job, com.dk.sdlc-health, whose
// program is bin/sdlc-health, so Login Items lists one sdlc-health: it
// wakes every 900 seconds and runs sdlc health --due, naming the
// nightly checks' repos. install.sh loads it and boots out and removes
// the three jobs it replaced.
func TestHealthPlist(t *testing.T) {
	plists, _ := filepath.Glob("../../deploy/*.plist")
	if len(plists) != 1 || filepath.Base(plists[0]) != "com.dk.sdlc-health.plist" {
		t.Fatalf("deploy/ holds %v, want com.dk.sdlc-health.plist alone", plists)
	}
	raw, err := os.ReadFile(plists[0])
	if err != nil {
		t.Fatal(err)
	}
	plist := string(raw)
	for _, re := range []string{
		`<key>ProgramArguments</key>\s*<array>\s*<string>@HOME@/\.claude/plugins/marketplaces/sdlc/bin/sdlc-health</string>\s*<string>--tournaments</string>\s*<string>@HOME@/`,
		`<key>StartInterval</key>\s*<integer>900</integer>`,
		`<key>AbandonProcessGroup</key>\s*<true/>`,
	} {
		if !regexp.MustCompile(re).MatchString(plist) {
			t.Errorf("the plist lacks %s", re)
		}
	}
	if strings.Contains(plist, "StartCalendarInterval") {
		t.Error("the job wakes on an interval; sdlc health --due keeps the calendar")
	}
	exe, err := os.Stat("../../bin/sdlc-health")
	if err != nil || exe.Mode()&0o111 == 0 {
		t.Fatalf("bin/sdlc-health is not an executable (%v)", err)
	}
	if wrapper, _ := os.ReadFile("../../bin/sdlc-health"); !strings.Contains(string(wrapper), `/sdlc" health --due "$@"`) {
		t.Errorf("bin/sdlc-health does not run sdlc health --due:\n%s", wrapper)
	}
	install, err := os.ReadFile("../../deploy/install.sh")
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`for old in com\.dk\.sdlc-health-loops com\.dk\.sdlc-tournaments com\.dk\.sdlc-health; do\s*launchctl bootout "gui/\$\(id -u\)/\$old"[^\n]*\n\s*rm -f "\$HOME/Library/LaunchAgents/\$old\.plist"`).Match(install) {
		t.Error("install.sh does not boot out and remove the three old jobs")
	}
}

// TestHealthDue: sdlc health --due, every 15 minutes, runs the loop check
// and starts each run whose time has come since it last started, once: the
// weekly run after Sunday 22:00, the nightly checks in the repos named
// after 02:00 each night but Monday's. Its first run starts neither.
func TestHealthDue(t *testing.T) {
	bin := t.TempDir()
	for _, name := range []string{"ps", "launchctl", "sysctl"} {
		must(t, os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nexit 0\n"), 0o755))
	}
	t.Setenv("PATH", bin)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	var started []string
	fail := false
	at := func(day, hour, minute int) []string { // a wake at that time on 2026-11-<day>; 22 is a Sunday
		t.Helper()
		started = nil
		h := Health{Due: true, Tournaments: []string{"/r/mnemd", "/r/sdlc"},
			clock: func() time.Time { return time.Date(2026, 11, day, hour, minute, 0, 0, time.Local) },
			spawn: func(_ string, args []string, log string) error {
				if fail {
					return errors.New("fork failed")
				}
				started = append(started, strings.TrimSpace(strings.Join(args, " ")+" > "+filepath.Base(log)))
				return nil
			}}
		var out bytes.Buffer
		if err := h.run(context.Background(), &out); err != nil && !fail {
			t.Fatalf("%d %02d:%02d: %v\n%s", day, hour, minute, err, out.String())
		}
		return started
	}
	nightly := "--tournaments /r/mnemd --tournaments /r/sdlc > nightly.log"
	for _, c := range []struct {
		day, hour, minute int
		want              []string
	}{
		{21, 12, 0, nil},                      // Saturday noon, the first wake: both marked, neither started
		{21, 12, 15, nil},                     // nothing due
		{22, 2, 0, []string{nightly}},         // Sunday 02:00
		{22, 2, 15, nil},                      // once
		{22, 21, 45, nil},                     // not yet 22:00
		{22, 22, 0, []string{"> weekly.log"}}, // Sunday 22:00
		{22, 22, 15, nil},
		{23, 2, 0, nil},                               // Monday follows the weekly run
		{25, 9, 0, []string{nightly}},                 // the Mac slept Tuesday: Wednesday's 02:00 was missed, and runs on wake
		{30, 8, 0, []string{"> weekly.log", nightly}}, // off from Thursday to Monday: each missed run starts once
	} {
		if got := at(c.day, c.hour, c.minute); !slices.Equal(got, c.want) {
			t.Errorf("11-%d %02d:%02d started %q, want %q", c.day, c.hour, c.minute, got, c.want)
		}
	}
	fail = true
	at(31, 3, 0) // Tuesday 12-01: the nightly run fails to start
	fail = false
	if got := at(31, 3, 15); !slices.Equal(got, []string{nightly}) {
		t.Errorf("the wake after a run failed to start started %q, want %q", got, nightly)
	}
}

// The command launchd runs, the plist's own arguments to bin/sdlc-health,
// is one the built sdlc takes: with a night's run owed, a dry run exits 0
// and names it, and not the weekly run, which is not due (sdlc-ism0.20).
// sysctl is the real one: sdlc reads the boot time from it by path.
func TestScenarioHealthDue(t *testing.T) {
	w := newWorld(t)
	w.script("ps", "exit 0")
	w.script("launchctl", "exit 0")
	args := jobArgs(t)
	for i := range args {
		args[i] = strings.ReplaceAll(args[i], "@HOME@", w.dir)
	}
	wrapper, err := os.ReadFile("../../bin/sdlc-health")
	must(t, err)
	must(t, os.MkdirAll(filepath.Dir(args[0]), 0o755))
	must(t, os.WriteFile(args[0], wrapper, 0o755))
	must(t, os.Symlink(sdlcBin, filepath.Join(filepath.Dir(args[0]), "sdlc")))
	now := time.Date(2026, 11, 25, 9, 0, 0, 0, time.Local) // a Wednesday
	last := now.AddDate(0, 0, -1).UTC().Format(time.RFC3339)
	w.write("state/sdlc/health/state.tsv", "scheduled\tweekly\t"+last+"\t\nscheduled\tnightly\t"+last+"\t\n")
	w.env = append(w.env, "SDLC_NOW="+now.Format(time.RFC3339))
	out, err := w.run(w.dir, "", args[0], append(args[1:], "--dry-run")...)
	if err != nil || !strings.Contains(out, "would start the nightly run") || strings.Contains(out, "weekly") {
		t.Errorf("%q --dry-run: %v\n%s", args, err, out)
	}
}

// TestHealthPlistsFindTheVault: each launchd job in deploy/ that runs sdlc
// health, or bin/sdlc-health, sets MNEMD_NUGBASE, since launchd passes no shell environment and
// mnemd cannot find the vault without it; install.sh loads each job.
func TestHealthPlistsFindTheVault(t *testing.T) {
	plists, err := filepath.Glob("../../deploy/*.plist")
	if err != nil || len(plists) == 0 {
		t.Fatalf("no plists in deploy/ (%v)", err)
	}
	install, err := os.ReadFile("../../deploy/install.sh")
	if err != nil {
		t.Fatal(err)
	}
	env := regexp.MustCompile(`(?s)<key>EnvironmentVariables</key>\s*<dict>(.*?)</dict>`)
	vault := regexp.MustCompile(`<key>MNEMD_NUGBASE</key>\s*<string>@HOME@/nugbases/dk</string>`)
	for _, p := range plists {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if !regexp.MustCompile(`<string>(health|[^<]*/sdlc-health)</string>`).Match(raw) {
			continue
		}
		label := strings.TrimSuffix(filepath.Base(p), ".plist")
		if m := env.FindStringSubmatch(string(raw)); len(m) < 2 || !vault.MatchString(m[1]) {
			t.Errorf("%s runs sdlc health but sets no MNEMD_NUGBASE=@HOME@/nugbases/dk", label)
		}
		if !strings.Contains(string(install), label) {
			t.Errorf("install.sh does not load %s", label)
		}
	}
}

// TestScenarioHealthLoopsFollowUp: a finished wait's follow-up job is not
// stopped with it, and a loop that ended since ps was read is no left loop.
func TestScenarioHealthLoopsFollowUp(t *testing.T) {
	table := "PID PPID STARTED COMMAND\n100 1 Sun Nov 15 08:00:00 2026 claude\n" +
		"400 100 Sun Nov 15 09:00:00 2026 " + wrapped("while kill -0 55584 2>/dev/null; do sleep 5; done; sdlc ship") + "\n" +
		"401 400 Sun Nov 15 09:05:00 2026 sdlc ship\n"
	host, stopped := fakeHost(table, 100)
	var out bytes.Buffer
	if _, err := (Health{}).loops(context.Background(), &out, host); err != nil || !slices.Equal(*stopped, []int{400}) {
		t.Errorf("stopped %v (%v), want only the loop", *stopped, err)
	}
	host, stopped = fakeHost(table, 100)
	host.started = func(context.Context, int) (string, error) { return "", errors.New("no such process") }
	out.Reset()
	res, err := Health{}.loops(context.Background(), &out, host)
	if err != nil || len(*stopped) != 0 || out.Len() != 0 || res.running != 0 {
		t.Errorf("a loop that ended itself: stopped %v, said %q, %+v (%v)", *stopped, out.String(), res, err)
	}
}

// TestHealthDueRunCrashes: a run --due started that dies, by a kill here,
// is the job's failure the job check reads, though launchd saw only the
// 15-minute job exit 0, under the date it ended.
func TestHealthDueRunCrashes(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	exe := filepath.Join(t.TempDir(), "sdlc")
	must(t, os.WriteFile(exe, []byte("#!/bin/sh\necho \"ran $*\"\nkill -9 $$\n"), 0o755))
	bin := t.TempDir() // the run ends on a later day than it started: past midnight
	must(t, os.WriteFile(filepath.Join(bin, "date"), []byte("#!/bin/sh\necho 2099-01-02\n"), 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	must(t, spawnRun(exe, "nightly", []string{"--tournaments", "/r/sdlc"}, scheduledLog("nightly")))
	ended := time.Date(2099, 1, 2, 0, 30, 0, 0, time.Local)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if f := loggedFailures(ended); strings.Contains(f["com.dk.sdlc-health"].why, "nightly: ") {
			if want := "the nightly run failed: exit 137"; !strings.Contains(f["com.dk.sdlc-health"].why, want) {
				t.Errorf("logged %q, want %q", f["com.dk.sdlc-health"].why, want)
			}
			if out, _ := os.ReadFile(scheduledLog("nightly")); !strings.Contains(string(out), "ran health --tournaments /r/sdlc") {
				t.Errorf("the run's log holds %q", out)
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Error("a killed run logged no failure")
}
