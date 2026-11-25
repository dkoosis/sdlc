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
		now:     func() time.Time { return time.Date(2026, 11, 15, 11, 0, 0, 0, time.UTC) },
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

// TestHealthPlistRunsLoopCheckEvery15Min: a launchd job of its own runs
// sdlc health --loops every 900 seconds, so loops stop within 15 minutes
// whether or not a repo changed.
func TestHealthPlistRunsLoopCheckEvery15Min(t *testing.T) {
	raw, err := os.ReadFile("../../deploy/com.dk.sdlc-health-loops.plist")
	if err != nil {
		t.Fatal(err)
	}
	plist := string(raw)
	for _, re := range []string{`<key>StartInterval</key>\s*<integer>900</integer>`, `<string>health</string>\s*<string>--loops</string>`, `<string>com\.dk\.sdlc-health-loops</string>`} {
		if !regexp.MustCompile(re).MatchString(plist) {
			t.Errorf("the plist lacks %s", re)
		}
	}
	if strings.Contains(plist, "StartCalendarInterval") {
		t.Error("the loop check runs on an interval, not weekly")
	}
	install, err := os.ReadFile("../../deploy/install.sh")
	if err != nil || !strings.Contains(string(install), "com.dk.sdlc-health-loops") {
		t.Errorf("install.sh does not load the loop check's plist (%v)", err)
	}
}

// TestHealthPlistsFindTheVault: each launchd job in deploy/ that runs sdlc
// health sets MNEMD_NUGBASE, since launchd passes no shell environment and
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
		if !strings.Contains(string(raw), "<string>health</string>") {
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
