package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Neither a loop through sdlc nor a scenario's leftovers can fill the Mac's
// process table, as 3,673 sdlc status, each run by a fake bd the one before
// ran, did on 2026-12-06 (sdlc-lwux).

// A fake bd that runs sdlc status from bd ready, before the guard file that
// would end it, as that day's did: the chain ends 8 sdlc deep, the ninth
// saying why it refused.
func TestScenarioSdlcRefusesPastEightDeep(t *testing.T) {
	w := newWorld(t)
	bd, err := exec.LookPath("bd") // the real one: the world's bin is not on the test's PATH
	must(t, err)
	// it stops itself at 20 deep, so an sdlc that does not refuse fails the test, not the Mac
	w.script("bd", `[ "$1" = ready ] && [ "${FAKE_DEPTH:-0}" -lt 20 ] && { echo "${SDLC_DEPTH:-0}" >> "$WORLD/depths"; FAKE_DEPTH=$((${FAKE_DEPTH:-0}+1)) "`+sdlcBin+`" status > /dev/null 2>> "$WORLD/refused"; }
exec "`+bd+`" "$@"`)
	_, _ = w.sdlc("", "status")
	depths, _ := os.ReadFile(w.dir + "/depths")
	refused, _ := os.ReadFile(w.dir + "/refused")
	if got := strings.Fields(string(depths)); strings.Join(got, " ") != "1 2 3 4 5 6 7 8" {
		t.Errorf("bd ready ran from sdlc at depths %v, want 1 to 8 once each", got)
	}
	if !strings.Contains(string(refused), "sdlc: refused to start: 8 sdlc already run one inside another") {
		t.Errorf("the ninth sdlc did not say why it refused:\n%s", refused)
	}
}

// A run of the tests that leaves a process running fails, and the process
// is killed and the run's folder removed, whether the run ends or is
// killed, as on 2026-12-08 a run's sdlc outlived it and filled the Mac's
// process table (sdlc-phtt). Each child run leaves a program run from its
// folder, as sdlc is, in a session of its own, out of reach of any test's
// process group.
func TestRunEndsItsProcesses(t *testing.T) {
	if mode := os.Getenv("SDLC_PHTT"); mode != "" {
		dir := filepath.Dir(filepath.Dir(sdlcBin))
		endGrace = 200 * time.Millisecond // this child leaks on purpose: do not wait it out
		must(t, os.WriteFile(dir+"/leak", []byte("sleep 60\n"), 0o755))
		left := exec.Command("/bin/sh", dir+"/leak") // run from the run's folder, as sdlc is
		left.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		must(t, left.Start())
		at := os.Getenv("SDLC_PHTT_AT")
		must(t, os.WriteFile(at+".new", []byte(dir+"\n"+strconv.Itoa(left.Process.Pid)), 0o644))
		must(t, os.Rename(at+".new", at)) // whole, as the parent may read it the moment it is there
		_ = left.Process.Release()
		if mode == "killed" {
			time.Sleep(5 * time.Minute)
		}
		return
	}
	for _, mode := range []string{"ends", "killed"} {
		at := t.TempDir() + "/run"
		child := exec.Command(os.Args[0], "-test.run", "^TestRunEndsItsProcesses$", "-test.short", "-test.count=1")
		child.Env = append(os.Environ(), "SDLC_PHTT="+mode, "SDLC_PHTT_AT="+at)
		var out []byte
		if mode == "ends" {
			out, _ = child.CombinedOutput()
		} else {
			must(t, child.Start())
			for deadline := time.Now().Add(time.Minute); ; time.Sleep(100 * time.Millisecond) {
				if _, err := os.Stat(at); err == nil {
					break
				}
				if time.Now().After(deadline) {
					_ = child.Process.Kill()
					t.Fatal("the child run never started its process")
				}
			}
			must(t, child.Process.Kill())
			_ = child.Wait()
		}
		b, err := os.ReadFile(at)
		must(t, err)
		dir, p, _ := strings.Cut(string(b), "\n")
		pid, err := strconv.Atoi(p)
		must(t, err)
		t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL); _ = os.RemoveAll(dir) })
		if mode == "ends" && (child.ProcessState.Success() || !strings.Contains(string(out), "still ran after its tests")) {
			t.Errorf("a run that left a process running passed or did not say so: %v\n%s", child.ProcessState, out)
		}
		gone := func() bool {
			_, err := os.Stat(dir)
			return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) && errors.Is(err, os.ErrNotExist)
		}
		for deadline := time.Now().Add(10 * time.Second); !gone(); time.Sleep(100 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Errorf("10s after a run that %s, its process %d or its folder %s is still there", mode, pid, dir)
				break
			}
		}
	}
}

// Each hook sdlc runs for Claude Code exits 0 and prints nothing when it
// cannot start a program, as when the Mac's process table is full: a hook
// that failed then would fail every tool call (sdlc-phtt).
func TestScenarioHooksPassWhenForkFails(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Linux counts threads under ulimit -u, so the Go runtime itself cannot start there; macOS counts processes")
	}
	w := newWorld(t)
	// Claude Code runs each hook through the plugin's bin/sdlc, which runs .bin/sdlc beside it
	wrapper, err := os.ReadFile("../../bin/sdlc")
	must(t, err)
	viaBin := filepath.Join(filepath.Dir(filepath.Dir(sdlcBin)), "bin", "sdlc")
	must(t, os.MkdirAll(filepath.Dir(viaBin), 0o755))
	must(t, os.WriteFile(viaBin, wrapper, 0o755))
	// sh execs sdlc, which forks nothing more under a limit of one process
	limited := func(exe string, args ...string) *exec.Cmd {
		return reaped(t, exec.Command("/bin/sh", append([]string{"-c", `ulimit -u 1 && exec "$0" "$@"`, exe}, args...)...))
	}
	status := limited(sdlcBin, "status")
	status.Dir, status.Env = w.work, w.env
	if out, err := status.CombinedOutput(); err == nil || !strings.Contains(string(out), "resource temporarily unavailable") {
		t.Fatalf("sdlc status ran with no fork allowed, so the limit proves nothing: %v\n%s", err, out)
	}
	w.write("vault/projects/acme/_index.md", "---\nid: abc123abc123\n---\n") // a session in the home dir reads each subject's page
	home := limited(sdlcBin, "--hook")
	home.Dir, home.Env = w.dir, w.env
	if out, err := home.CombinedOutput(); err != nil || len(out) > 0 {
		t.Errorf("--hook in the home dir with no fork allowed: %v, want exit 0 and nothing printed\n%s", err, out)
	}
	for _, exe := range []string{sdlcBin, viaBin} {
		for _, hook := range [][]string{{"--hook"}, {"--hook", "delegate"}, {"--hook", "lease"}, {"--hook", "wip"}} {
			cmd := limited(exe, hook...)
			cmd.Dir, cmd.Env, cmd.Stdin = w.work, w.env, strings.NewReader(`{"session_id":"s1","cwd":"`+w.work+`"}`)
			var out, errOut strings.Builder
			cmd.Stdout, cmd.Stderr = &out, &errOut
			if err := cmd.Run(); err != nil || out.Len() > 0 || errOut.Len() > 0 {
				t.Errorf("%s %v with no fork allowed: %v, want exit 0 and nothing printed\nstdout: %s\nstderr: %s", exe, hook, err, out.String(), errOut.String())
			}
		}
	}
}

// pids is the processes that name dir in their arguments, one a line.
func pids(dir string) string {
	out, _ := exec.Command("pgrep", "-lf", dir+"/").Output()
	return strings.TrimSpace(string(out))
}

// inWorld is the processes with WORLD=dir in their environment.
func inWorld(dir string) string {
	cmd := exec.Command("/bin/sh", "-c", worldPids)
	cmd.Env = []string{"D=" + dir, "PATH=/usr/bin:/bin"}
	out, _ := cmd.Output()
	return strings.TrimSpace(string(out))
}

// A world's processes end with its test, even one a program left running
// in the background.
func TestScenarioWorldEndsItsProcesses(t *testing.T) {
	if testing.Short() {
		t.Skip("a scenario: make audit runs it")
	}
	var dir string
	t.Cleanup(func() { // after the world's test, which waits for this one as it runs in parallel
		if dir == "" { // the world never started, and its subtest says why
			return
		}
		if left := pids(dir); left != "" {
			t.Errorf("processes outlived the world %q:\n%s", dir, left)
		}
	})
	t.Run("world", func(t *testing.T) {
		w := newWorld(t)
		dir = w.dir
		w.script("linger", `[ "$1" = child ] && { while :; do sleep 1; done; }
"$0" child > /dev/null 2>&1 &`)
		w.must(w.work, w.dir+"/bin/linger")
		if pids(dir) == "" {
			t.Fatal("nothing lingered, so the test proves nothing")
		}
	})
}

// A scenario's sdlc sweep and its builder end within seconds of its test
// process being killed, when no cleanup runs, though the test started the
// sweep itself, in the test's process group, and neither names the world
// in its arguments.
func TestScenarioSweepEndsWhenItsTestIsKilled(t *testing.T) {
	if os.Getenv("SDLC_LWUX_BUILDER") != "" { // the builder: it waits, naming no world in its arguments
		time.Sleep(5 * time.Minute)
		return
	}
	if at := os.Getenv("SDLC_LWUX_WORLD"); at != "" { // the test killed: a sweep whose builder never ends
		w := newWorld(t)
		w.epics(nil, 1)
		w.script("claude", noPlugins+`touch "$WORLD/building"; SDLC_LWUX_BUILDER=1 exec "`+os.Args[0]+`" -test.short -test.run '^TestScenarioSweepEndsWhenItsTestIsKilled$'`)
		must(t, os.WriteFile(at, []byte(w.dir+"\n"+strings.TrimSuffix(sdlcBin, "/.bin/sdlc")), 0o644))
		sweep := exec.Command(sdlcBin, "sweep") // not world.run, as some scenarios start theirs
		sweep.Dir, sweep.Env = w.work, w.env
		_ = sweep.Run()
		return
	}
	if testing.Short() {
		t.Skip("a scenario: make audit runs it")
	}
	at := t.TempDir() + "/world"
	child := exec.Command(os.Args[0], "-test.run", "^TestScenarioSweepEndsWhenItsTestIsKilled$", "-test.count=1", "-test.timeout=5m")
	child.Env = append(os.Environ(), "SDLC_LWUX_WORLD="+at)
	must(t, child.Start())
	t.Cleanup(func() { _ = child.Process.Kill(); _ = child.Wait() })
	var dir, scenarios string
	for deadline := time.Now().Add(2 * time.Minute); ; time.Sleep(200 * time.Millisecond) {
		b, _ := os.ReadFile(at)
		dir, scenarios, _ = strings.Cut(string(b), "\n")
		if _, err := os.Stat(dir + "/building"); dir != "" && err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the killed test's sweep never started its builder")
		}
	}
	t.Cleanup(func() { _ = os.RemoveAll(scenarios); _ = os.RemoveAll(dir[:strings.LastIndex(dir, "/")]) }) // the killed test's, which it cannot remove
	if inWorld(dir) == "" || pids(scenarios) == "" {
		t.Fatalf("no builder or sweep running, so the test proves nothing:\n%s\n%s", pids(dir), pids(scenarios))
	}
	must(t, child.Process.Kill())
	_ = child.Wait()
	left := func() string { return pids(dir) + pids(scenarios) + inWorld(dir) }
	for deadline := time.Now().Add(10 * time.Second); left() != ""; time.Sleep(200 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("10s after its test was killed, these still run:\n%s", left())
		}
	}
}

// A program that exits and leaves a child holding its output open returns
// from world.run in a second, not at the test's deadline.
func TestWorldRunReturnsPastALingeringChild(t *testing.T) {
	w := &world{t: t, env: os.Environ()}
	dir := t.TempDir()
	t.Cleanup(func() { _ = exec.Command("/bin/sh", "-c", `kill "$(cat "$0/child")"`, dir).Run() })
	start := time.Now()
	out, _ := w.run(dir, "", "/bin/sh", "-c", "echo hi; sleep 30 & echo $! > child; exit 0")
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("run took %v past the program's exit, want about a second", took)
	}
	if out != "hi" {
		t.Errorf("run printed %q, want hi", out)
	}
}
