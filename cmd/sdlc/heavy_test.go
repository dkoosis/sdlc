package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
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
	holder := heavy(dir, "300", "sleep", "4")
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = holder.Wait() })
	time.Sleep(time.Second)
	got, err := heavy(dir, "1", "true").CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	line := regexp.MustCompile(`(?m)^heavy-locked: waiting for pid \d+ \(.+: sleep 4\), held \d+ min$`)
	if n := len(line.FindAll(got, -1)); n < 2 {
		t.Errorf("%d waiting lines, want at least 2:\n%s", n, got)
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
	var said syncBuffer
	second = heavy(dir, "300", "bash", "-c", "echo start-b >> "+log)
	second.Stderr = &said
	must(t, second.Start())
	until("the second step to say it waits", func() bool { return strings.Contains(said.String(), "heavy-locked: waiting") })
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

// syncBuffer is a buffer a test reads while a command writes it.
type syncBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}
