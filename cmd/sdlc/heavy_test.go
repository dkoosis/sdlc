package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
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

// Two steps started together run one at a time.
func TestHeavyLockedRunsOneStepAtATime(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "log")
	step := `echo start >> ` + log + `; sleep 1; echo end >> ` + log
	cmds := make([]*exec.Cmd, 0, 2)
	for range 2 {
		c := heavy(dir, "300", "bash", "-c", step)
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		cmds = append(cmds, c)
	}
	for _, c := range cmds {
		if err := c.Wait(); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := os.ReadFile(log)
	if string(got) != strings.Repeat("start\nend\n", 2) {
		t.Errorf("the steps overlapped:\n%s", got)
	}
}
