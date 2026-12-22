package main

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"
)

// heavy runs scripts/heavy-locked on a step against the lock in dir, its
// waiting lines on stderr.
func heavy(dir string, report string, step ...string) *exec.Cmd {
	cmd := exec.Command("bash", append([]string{"../../scripts/heavy-locked"}, step...)...)
	cmd.Env = append(os.Environ(), "HEAVY_LOCK_DIR="+filepath.Join(dir, "lock"), "HEAVY_LOCK_STDERR=1", "HEAVY_LOCK_REPORT="+report, "HEAVY_LOCK_HELD=")
	return cmd
}

// A waiter says what holds the lock and for how long, and says it again
// every HEAVY_LOCK_REPORT seconds it waits (default 300), so a queue shows
// what it waits on (sdlc-87t5).
func TestHeavyLockedWaiterSaysWhoHoldsIt(t *testing.T) {
	dir := t.TempDir()
	release := filepath.Join(dir, "release")
	// the holder keeps the lock until release is there, 30 s at most
	holder := heavy(dir, "300", "bash", "-c", `for i in {1..300}; do [ -e "$0" ] && exit; sleep 0.1; done`, release)
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = holder.Wait() })
	for stop := time.Now().Add(10 * time.Second); !exists(filepath.Join(dir, "lock", "what")) && time.Now().Before(stop); {
		time.Sleep(10 * time.Millisecond) // until the holder has the lock
	}
	waiter := heavy(dir, "1", "true")
	out, err := waiter.StderrPipe()
	must(t, err)
	must(t, waiter.Start())
	line := regexp.MustCompile(`^heavy-locked: waiting for pid \d+ \(.+: bash -c .+\), held \d+ min$`)
	var got []string
	n := 0
	for s := bufio.NewScanner(out); s.Scan(); {
		got = append(got, s.Text())
		if line.MatchString(s.Text()) {
			if n++; n == 2 {
				must(t, os.WriteFile(release, nil, 0o644))
			}
		}
	}
	if err := waiter.Wait(); err != nil {
		t.Fatalf("%v\n%s", err, strings.Join(got, "\n"))
	}
	if n < 2 {
		t.Errorf("%d waiting lines, want at least 2:\n%s", n, strings.Join(got, "\n"))
	}
}

// A second step waits while the first holds the lock: once it says it waits,
// it has not started, and it starts only after the first ends. Nothing here
// rests on how long a step runs.
func TestHeavyLockedRunsOneStepAtATime(t *testing.T) {
	dir := t.TempDir()
	log, release := filepath.Join(dir, "log"), filepath.Join(dir, "release")
	read := func(path string) string { b, _ := os.ReadFile(path); return string(b) }
	until := func(what string, ok func() bool) {
		t.Helper()
		for range 600 {
			if ok() {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("gave up waiting for %s", what)
	}
	first := heavy(dir, "300", "bash", "-c", "echo start-a >> "+log+"; until [ -e "+release+" ]; do sleep 0.05; done; echo end-a >> "+log)
	must(t, first.Start())
	var second *exec.Cmd
	t.Cleanup(func() { // a test that stops early ends the first step, then the second, before the dir goes
		_ = first.Process.Signal(syscall.SIGTERM)
		_ = first.Wait()
		if second != nil {
			_ = second.Wait()
		}
	})
	until("the first step", func() bool { return strings.Contains(read(log), "start-a") })
	said, err := os.Create(filepath.Join(dir, "said"))
	must(t, err)
	defer func() { _ = said.Close() }()
	second = heavy(dir, "300", "bash", "-c", "echo start-b >> "+log)
	second.Stderr = said
	must(t, second.Start())
	until("the second step to say it waits", func() bool { return strings.Contains(read(said.Name()), "heavy-locked: waiting") })
	if got := read(log); got != "start-a\n" {
		t.Errorf("the second step ran while the first held the lock:\n%s", got)
	}
	must(t, os.WriteFile(release, nil, 0o644))
	must(t, first.Wait())
	must(t, second.Wait())
	if got := read(log); got != "start-a\nend-a\nstart-b\n" {
		t.Errorf("the steps overlapped:\n%s", got)
	}
}
