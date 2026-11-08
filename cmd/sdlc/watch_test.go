package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

// fakeWatch is a watcher over two open PRs whose steps the test sets, the
// sweep the test writes, and a parent that stays; time is synctest's.
type fakeWatch struct {
	mu     sync.Mutex
	steps  map[int]prStep
	fail   bool
	sweep  *progress
	parent int
}

// set changes what the watch reads, after a while.
func (f *fakeWatch) set(after time.Duration, change func(*fakeWatch)) {
	time.Sleep(after)
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f)
}

func (f *fakeWatch) watcher() watcher {
	return watcher{
		every:  90 * time.Second,
		status: statusEvery,
		until:  time.Now().Add(7*time.Hour + 59*time.Minute),
		open:   func(context.Context) ([]int, error) { return []int{6, 5}, nil },
		step: func(_ context.Context, n int) (prStep, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			if f.fail {
				return prStep{}, errors.New("gh: TLS handshake timeout")
			}
			return f.steps[n], nil
		},
		sweep:  func() *progress { f.mu.Lock(); defer f.mu.Unlock(); return f.sweep },
		parent: func() int { f.mu.Lock(); defer f.mu.Unlock(); return f.parent },
	}
}

// Each change comes a second past a whole minute, between the polls; gh is
// read every 90s, and the status file and the parent every 5s.
func TestWatch(t *testing.T) {
	const deadline = 7*time.Hour + 59*time.Minute
	waiting := prStep{title: "feat: x", do: "wait", why: "CI is running: gh pr checks 5"}
	other := prStep{title: "feat: y", do: "ask", why: "low: ask cubic"}
	why := "no bead left to build"
	ended := &progress{PID: 7, Ended: &why, Done: []item{
		{Kind: "pr", ID: "5", Title: "feat: x", Outcome: "merged", Why: "merged"},
		{Kind: "pr", ID: "6", Title: "feat: y", Outcome: "left", Why: "left for dk: CI is failing"},
		{Kind: "bead", ID: "sdlc-1", Title: "Build it", Outcome: "shipped", PR: 8},
		{Kind: "bead", ID: "sdlc-2", Title: "Fix it", Outcome: "failed", Why: "spent its $5"},
	}}
	running := &progress{PID: os.Getpid()} // this session's sweep, at work
	for _, c := range []struct {
		name   string
		before *progress     // the sweep as the watch begins
		at     time.Duration // when change comes; 0 is before the watch begins
		change func(*fakeWatch)
		want   []string
		took   time.Duration // when the watch ends
	}{
		{"nothing changes until the deadline", nil, 0, nil, nil, deadline},
		{"CI finishes red on one PR", nil, 2*time.Hour + time.Second, func(f *fakeWatch) {
			f.steps[5] = prStep{title: "feat: x", do: "dk", why: "CI is failing: gh pr checks 5"}
		}, []string{"#5 feat: x: dk: CI is failing: gh pr checks 5"}, 2*time.Hour + 90*time.Second},
		{"a PR merges", nil, time.Minute + time.Second, func(f *fakeWatch) { f.steps[6] = prStep{title: "feat: y", do: "merged"} },
			[]string{"#6 feat: y: merged"}, 90 * time.Second},
		{"a bot's comment leaves the step as it was", nil, time.Minute + time.Second, func(f *fakeWatch) {
			f.steps[5] = prStep{title: "feat: x", do: "wait", why: waiting.why}
		}, nil, deadline},
		{"a check hung for three hours counts its hours", nil, 0, func(f *fakeWatch) {
			f.steps[5] = prStep{title: "feat: x", do: "dk", why: "CI check test has run for 1h without finishing"}
			go func() {
				for h := 2; h <= 4; h++ {
					f.set(time.Hour, func(f *fakeWatch) {
						f.steps[5] = prStep{title: "feat: x", do: "dk", why: "CI check test has run for " + strconv.Itoa(h) + "h without finishing"}
					})
				}
			}()
		}, nil, deadline},
		{"the sweep ends", nil, 10*time.Minute + time.Second, func(f *fakeWatch) { f.sweep = ended }, nil, deadline},
		{"the sweep had ended before the watch began", ended, 0, nil, nil, deadline},
		{"this session's sweep merges #5 and ends before the first status read", running, 2 * time.Second, func(f *fakeWatch) {
			f.steps[5] = prStep{title: "feat: x", do: "merged"}
			f.sweep = ended
		}, nil, deadline},
		{"a PR changes after the sweep ends, before the next gh read", running, time.Minute + time.Second, func(f *fakeWatch) {
			f.sweep = ended
			go f.set(10*time.Second, func(f *fakeWatch) { f.steps[6] = prStep{title: "feat: y", do: "dk", why: "CI is failing"} })
		}, []string{"#6 feat: y: dk: CI is failing"}, 90 * time.Second},
		{"another session's sweep ends", nil, 10*time.Minute + time.Second, func(f *fakeWatch) {
			theirs := *ended
			theirs.Session = "s2"
			f.sweep = &theirs
		}, nil, deadline},
		{"a gh read fails", nil, time.Hour + time.Second, func(f *fakeWatch) { f.fail = true }, nil, time.Hour + 90*time.Second},
		{"Claude Code exits", nil, time.Hour + time.Second, func(f *fakeWatch) { f.parent = 1 }, nil, time.Hour + 5*time.Second},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := &fakeWatch{steps: map[int]prStep{5: waiting, 6: other}, sweep: c.before, parent: 4242}
				switch {
				case c.change != nil && c.at == 0: // as the watch begins
					c.change(f)
				case c.change != nil:
					go f.set(c.at, c.change)
				}
				start := time.Now()
				got := watch(t.Context(), f.watcher())
				if !slices.Equal(got, c.want) {
					t.Errorf("got %q, want %q", got, c.want)
				}
				if took := time.Since(start); took != c.took {
					t.Errorf("the watch ended after %s, want %s", took, c.took)
				}
			})
		})
	}
}

// A repo with more open PRs than gh lists by default has them all watched.
func TestWatchedPRsListsAll(t *testing.T) {
	dir := t.TempDir()
	fakeBins(t, dir, map[string]string{"gh": `case "$*" in *"--limit 1000"*) echo '[{"number":31}]' ;; *) echo '[]' ;; esac`})
	if got, err := watchedPRs(t.Context()); err != nil || !slices.Equal(got, []int{31}) {
		t.Errorf("watchedPRs = %v, %v; want [31], with a limit past gh's 30", got, err)
	}
}

// The status file is read the way /glance reads it: this repo's sweep, and
// a missing or half-written file is no sweep.
func TestReadSweep(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	path := sweepStatus("/r")
	if readSweep("/r") != nil {
		t.Error("no file read as a sweep")
	}
	must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	why := "time's up"
	data := marshalOrPanic(progress{PID: 9, Common: "/r", Ended: &why, Done: []item{{Kind: "pr", ID: "5", Outcome: "merged"}}})
	for _, c := range []struct {
		data, repo string
		ok         bool
	}{{string(data), "/r", true}, {string(data[:20]), "/r", false}} {
		must(t, os.WriteFile(path, []byte(c.data), 0o644))
		if got := readSweep(c.repo); (got != nil) != c.ok || c.ok && got != nil && (*got.Ended != why || len(got.Done) != 1) {
			t.Errorf("readSweep(%s) of %.20q = %+v", c.repo, c.data, got)
		}
	}
}

// Two bare repos in one folder each have their own sweep: b's watch does not
// take a's.
func TestReadSweepTwoBareReposOneFolder(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	x, _ := filepath.EvalSymlinks(t.TempDir())
	for _, r := range []string{"a.git", "b.git"} {
		must(t, exec.Command("git", "init", "-q", "--bare", filepath.Join(x, r)).Run())
	}
	t.Chdir(filepath.Join(x, "a.git"))
	newProgress(t.Context())
	if readSweep(filepath.Join(x, "a.git")) == nil {
		t.Error("a's watch did not read a's sweep")
	}
	if readSweep(filepath.Join(x, "b.git")) != nil {
		t.Error("b's watch took a's sweep")
	}
}

// A sweep handed on to a newer sdlc is the same process, and keeps what
// it has done and spent, each PR's fix rounds and the beads it tried; a new sweep, or one after an ended sweep, starts
// empty (sdlc-we5r).
func TestNewProgressKeepsAHandedOnSweep(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	x, _ := filepath.EvalSymlinks(t.TempDir())
	must(t, exec.Command("git", "init", "-q", x).Run())
	t.Chdir(x)
	first := newProgress(t.Context())
	first.spend(0.5)
	first.Rounds[6], first.Tried["b-1"] = 2, true
	first.done(item{Kind: "pr", ID: "5", Outcome: "merged"})
	if p := newProgress(t.Context()); len(p.Done) != 1 || p.Done[0].ID != "5" || p.Spent != 0.5 || p.Rounds[6] != 2 || !p.Tried["b-1"] {
		t.Errorf("a handed-on sweep lost its work: %+v", p)
	}
	ended := newProgress(t.Context())
	ended.end("time's up")
	if p := newProgress(t.Context()); len(p.Done) != 0 || p.Spent != 0 || len(p.Rounds) != 0 || len(p.Tried) != 0 {
		t.Errorf("a sweep after an ended one kept its work: %+v", p)
	}
	(&progress{PID: os.Getpid() + 1, Common: first.Common, Done: []item{{ID: "9"}}}).save()
	if p := newProgress(t.Context()); len(p.Done) != 0 {
		t.Errorf("another process's sweep was kept: %+v", p)
	}
}

// Two repos' sweeps write at once: each reader sees only its own.
func TestSweepStatusPerRepo(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	for _, c := range []string{"/a/.git", "/b/.git"} {
		(&progress{PID: 1, Common: c}).save()
	}
	if sweepStatus("/a/.git") == sweepStatus("/b/.git") {
		t.Fatal("two repos share a status file")
	}
	for _, c := range []string{"/a/.git", "/b/.git"} {
		if p := readSweep(c); p == nil || p.Common != c {
			t.Errorf("readSweep(%s) = %+v", c, p)
		}
	}
	if readSweep("/c/.git") != nil {
		t.Error("a repo that never swept read another's")
	}
}

// One watcher per key, a repo and a session: one that runs holds the lock,
// and a second that cannot make it let go exits; a file left by a watcher
// that died is taken over, with the new pid in it.
func TestWatchLock(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	setLockWait(t, 100*time.Millisecond)
	held, ok := watchLock("/Users/dk/r")
	if !ok {
		t.Fatal("the first watcher did not take the lock")
	}
	path := held.Name()
	if b, _ := os.ReadFile(path); string(b) != strconv.Itoa(os.Getpid())+"\n" {
		t.Errorf("the lock holds %q, not the watcher's pid", b)
	}
	if f, ok := watchLock("/Users/dk/r"); ok {
		_ = f.Close()
		t.Fatal("a second watcher took the lock a live one holds")
	}
	if f, ok := watchLock("/Users/dk/other"); !ok {
		t.Error("another repo's watcher did not take its own lock")
	} else {
		_ = f.Close()
	}
	_ = held.Close()

	dead := exec.Command("true")
	must(t, dead.Run())
	must(t, os.WriteFile(path, []byte(strconv.Itoa(dead.Process.Pid)+"\n"), 0o644))
	if syscall.Kill(dead.Process.Pid, 0) == nil {
		t.Skip("the dead watcher's pid was reused")
	}
	f, ok := watchLock("/Users/dk/r")
	if !ok {
		t.Fatal("a stale lock, its watcher dead, was not taken over")
	}
	defer func() { _ = f.Close() }()
	if b, _ := os.ReadFile(path); string(b) != strconv.Itoa(os.Getpid())+"\n" {
		t.Errorf("the lock taken over holds %q, not the new watcher's pid", b)
	}
}

// A watch under a headless claude (a sweep's builder, claude -p), or in a
// repo bd does not track, exits 0 at once and never takes the lock.
func TestWatchRunExitsWhenHeadless(t *testing.T) {
	untracked := t.TempDir()
	must(t, exec.Command("git", "init", "-q", untracked).Run())
	for _, c := range []struct{ name, headless, entry, dir string }{
		{"a sweep's builder", "1", "cli", ""},
		{"claude -p", "", "sdk-cli", ""},
		{"a repo bd does not track", "", "cli", untracked},
	} {
		t.Run(c.name, func(t *testing.T) {
			state := t.TempDir()
			t.Setenv("XDG_STATE_HOME", state)
			t.Setenv("SDLC_HEADLESS", c.headless)
			t.Setenv("CLAUDE_CODE_ENTRYPOINT", c.entry)
			if c.dir != "" {
				t.Chdir(c.dir)
				fakeBins(t, t.TempDir(), map[string]string{"gh": "echo '[]'"})
			}
			start := time.Now()
			if code := (Watch{Every: time.Hour, For: 10 * time.Second}).run(t.Context(), strings.NewReader(""), io.Discard); code != 0 || time.Since(start) > 5*time.Second {
				t.Errorf("exited %d after %s; want 0 at once", code, time.Since(start))
			}
			if exists(filepath.Join(state, "sdlc", "watch")) {
				t.Error("it took a watch lock")
			}
		})
	}
}

// The plugin's Stop hook runs sdlc watch in the background, waking the
// session on exit 2, with a timeout the watch's deadline comes in under: a
// hook killed at its timeout wakes no one.
func TestStopHook(t *testing.T) {
	data, err := os.ReadFile("../../hooks/hooks.json")
	must(t, err)
	var file struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command     string `json:"command"`
				AsyncRewake bool   `json:"asyncRewake"`
				Timeout     int    `json:"timeout"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	must(t, json.Unmarshal(data, &file))
	if len(file.Hooks["Stop"]) != 1 || len(file.Hooks["Stop"][0].Hooks) != 1 {
		t.Fatalf("want one Stop hook, got %+v", file.Hooks["Stop"])
	}
	h := file.Hooks["Stop"][0].Hooks[0]
	if !strings.HasSuffix(h.Command, `/bin/sdlc" watch`) || !h.AsyncRewake || h.Timeout != 28800 {
		t.Errorf("the Stop hook is %+v; want sdlc watch, asyncRewake, timeout 28800", h)
	}
	field, _ := reflect.TypeFor[Watch]().FieldByName("For")
	deadline, err := time.ParseDuration(field.Tag.Get("default"))
	must(t, err)
	if time.Duration(h.Timeout)*time.Second <= deadline {
		t.Errorf("the hook's timeout %ds does not outlast the watch's deadline %s", h.Timeout, deadline)
	}
}

// A watch started while another holds its session's lock and will not let go
// exits 0 at once, with nothing to say.
func TestWatchRunExitsWhenLocked(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	setLockWait(t, 100*time.Millisecond)
	t.Setenv("SDLC_HEADLESS", "")
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "cli")
	common, err := commonDir(t.Context())
	must(t, err)
	held, ok := watchLock(filepath.Join(common, "s1"))
	if !ok {
		t.Fatal("no lock")
	}
	defer func() { _ = held.Close() }()
	var out strings.Builder
	start := time.Now()
	if code := (Watch{Every: time.Hour, For: time.Hour}).run(t.Context(), strings.NewReader(`{"session_id":"s1"}`), &out); code != 0 || out.Len() > 0 || time.Since(start) > 5*time.Second {
		t.Errorf("a second watch exited %d after %s, saying %q", code, time.Since(start), out.String())
	}
}

// setLockWait shortens how long watchLock waits for a holder to let go.
func setLockWait(t *testing.T, d time.Duration) {
	t.Helper()
	old := lockWait
	lockWait = d
	t.Cleanup(func() { lockWait = old })
}

// The built sdlc: a watch started at a later turn's end replaces the one
// parked since an earlier turn of the same session, which exits 0 and wakes
// no one. Another session's watch in the same repo, or a watch in another
// bare repo in the same folder, leaves it be.
func TestScenarioWatchReplaces(t *testing.T) {
	w := newWorld(t)
	w.write("gh/pr-list-open", `[]`)
	if !replaced(w, w.work, "s1", w.work, "s1") {
		t.Error("the parked watch still runs after a newer one in its session started")
	}
	if replaced(w, w.work, "s1", w.work, "s2") {
		t.Error("another session's watch replaced the parked one")
	}
	for _, args := range [][]string{
		{"init", "-q", "--bare", w.dir + "/bare/a.git"}, {"-C", w.dir + "/bare/a.git", "worktree", "add", "-q", w.dir + "/a"},
		{"init", "-q", "--bare", w.dir + "/bare/b.git"}, {"-C", w.dir + "/bare/b.git", "worktree", "add", "-q", w.dir + "/b"},
	} {
		w.must(w.dir, "git", args...)
	}
	must(t, os.MkdirAll(w.dir+"/a/.beads", 0o755))
	must(t, os.MkdirAll(w.dir+"/b/.beads", 0o755))
	if replaced(w, w.dir+"/a", "s1", w.dir+"/b", "s1") {
		t.Error("a watch in another bare repo in the same folder replaced the parked one")
	}
}

// replaced parks a watch in dir a for session sa, runs one for a second in
// dir b for session sb, each session named in the Stop hook's input, and
// reports whether the parked one then exited 0.
func replaced(w *world, a, sa, b, sb string) bool {
	t := w.t
	t.Helper()
	parked := exec.Command(sdlcBin, "watch", "--every", "1h", "--for", "1m")
	parked.Dir, parked.Env, parked.Stdin = a, w.env, strings.NewReader(`{"session_id":"`+sa+`"}`)
	must(t, parked.Start())
	defer func() { _ = parked.Process.Kill() }()
	done := make(chan error, 1)
	go func() { done <- parked.Wait() }()
	pid := strconv.Itoa(parked.Process.Pid) + "\n"
	for until := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		files, _ := filepath.Glob(w.dir + "/state/sdlc/watch/*.pid")
		if slices.ContainsFunc(files, func(f string) bool { b, _ := os.ReadFile(f); return string(b) == pid }) {
			break
		}
		if time.Now().After(until) {
			t.Fatal("the parked watch never took its lock")
		}
	}
	if got, err := w.run(b, `{"session_id":"`+sb+`"}`, sdlcBin, "watch", "--every", "100ms", "--for", "1s"); err != nil || got != "" {
		t.Errorf("the new watch: %v %q; want exit 0, nothing said", err, got)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("the parked watch ended with %v; want exit 0", err)
		}
		return true
	case <-time.After(time.Second):
		return false
	}
}

// A rebuild that fails under watch exits 1, which shows dk a hook error,
// not 2, which would wake the session, end its turn and start the failing
// build again; under guard it exits 2, which refuses the call.
func TestRebuildFailureWakesNoOne(t *testing.T) {
	root := t.TempDir()
	must(t, os.MkdirAll(root+"/bin", 0o755))
	must(t, os.MkdirAll(root+"/cmd/sdlc", 0o755))
	script, err := os.ReadFile("../../bin/sdlc")
	must(t, err)
	must(t, os.WriteFile(root+"/bin/sdlc", script, 0o755))
	fakeBins(t, t.TempDir(), map[string]string{"make": "exit 2"})
	for command, want := range map[string]int{"watch": 1, "guard": 2} {
		err = exec.Command(root+"/bin/sdlc", command).Run()
		if exit, ok := errors.AsType[*exec.ExitError](err); !ok || exit.ExitCode() != want {
			t.Errorf("a failed rebuild under %s ended with %v; want exit %d", command, err, want)
		}
	}
}

// The built sdlc, with the fake gh: a PR's CI goes red between two reads,
// and the watch says so on one line and exits 2. Parked while this
// session's sweep runs and ends, the step the sweep gave the PR wakes no
// one, nor does the end, whose closing lines the sweep's own background
// run brings: the watch exits 0 at its deadline, or, when the PR changes
// after the sweep, 2 with its line alone.
func TestScenarioWatch(t *testing.T) {
	red := strings.Replace(pull(5, ""), green, `[{"status":"COMPLETED","conclusion":"FAILURE"}]`, 1)
	open := func(t *testing.T) *world {
		t.Helper()
		w := newWorld(t)
		w.branch()
		w.own("", 5)
		w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
		w.write("gh/pr-view-5", pull(5, ""))
		w.write("gh/pr-view-5.next", red)
		return w
	}
	t.Run("CI goes red", func(t *testing.T) {
		w := open(t)
		got, err := w.sdlc("", "watch", "--every", "100ms", "--for", "30s")
		if exit, ok := errors.AsType[*exec.ExitError](err); !ok || exit.ExitCode() != 2 || got != "#5 feat: x: fix: CI is failing: gh pr checks 5" {
			t.Fatalf("got %v\n%s", err, got)
		}
		// #5 carries no rating: the watch judges it unrated and posts none
		for _, step := range []string{"pr merge", "pr comment", "pr update-branch", "api --method", "-f state="} {
			if strings.Contains(w.calls(), step) {
				t.Errorf("the watch took a step, gh %s; calls:\n%s", step, w.calls())
			}
		}
	})
	for _, after := range []bool{false, true} {
		t.Run("the sweep ends, then #5 merges: "+strconv.FormatBool(after), func(t *testing.T) {
			w := open(t)
			common := w.git("rev-parse", "--path-format=absolute", "--git-common-dir")
			status := "state/sdlc/sweep/" + filepath.Base(sweepStatus(common))
			swap := func(path string, b []byte) { // whole, as a reader never sees half a file
				w.write(path+".tmp", string(b))
				must(t, os.Rename(filepath.Join(w.dir, path+".tmp"), filepath.Join(w.dir, path)))
			}
			sweep := progress{PID: os.Getpid(), Common: common}
			b, _ := json.Marshal(sweep)
			swap(status, b)
			views := func() int { return strings.Count(w.calls(), "pr view 5") }
			until := func(ok func() bool) {
				for end := time.Now().Add(20 * time.Second); !ok() && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
				}
			}
			go func() {
				until(func() bool { return !exists(filepath.Join(w.dir, "gh", "pr-view-5.next")) }) // the watch has its start
				time.Sleep(500 * time.Millisecond)
				why := "time's up"
				sweep.Ended = &why
				sweep.Done = []item{{Kind: "pr", ID: "5", Title: "feat: x", Outcome: "left", Why: "left for dk: CI is failing"}}
				b, _ := json.Marshal(sweep)
				n := views()
				swap(status, b)
				if after {
					// gh logs a call before it reads the file, so the watch's
					// start since the sweep is read only once it asks again
					until(func() bool { return views() > n+1 })
					swap("gh/pr-view-5", []byte(strings.Replace(red, `{"number":5,`, `{"number":5,"state":"MERGED",`, 1)))
				}
			}()
			got, err := w.sdlc("", "watch", "--every", "100ms", "--for", "3s")
			exit, _ := errors.AsType[*exec.ExitError](err)
			switch {
			case !after && (err != nil || got != ""):
				t.Errorf("got %v\n%s; want exit 0, nothing said", err, got)
			case after && (exit == nil || exit.ExitCode() != 2 || got != "#5 feat: x: merged"):
				t.Errorf("got %v\n%s; want exit 2, #5's line", err, got)
			}
		})
	}
}

// The built sdlc, two sessions in one repo, s1 having shipped #5 and s2
// #6: when CI goes red on both, each session's watch wakes it with its own
// PR alone, and a third session that shipped neither is not woken.
func TestWatchOwnsPRs(t *testing.T) {
	w := newWorld(t)
	w.branch()
	w.own("s1", 5)
	w.own("s2", 6)
	w.write("gh/pr-list-open", `[{"number":5,"isDraft":false},{"number":6,"isDraft":false}]`)
	red := `[{"status":"COMPLETED","conclusion":"FAILURE"}]`
	for _, n := range []int{5, 6} {
		view := strings.Replace(pull(n, ""), `"title":"feat: x"`, `"title":"feat: x`+strconv.Itoa(n)+`"`, 1)
		w.write("gh/pr-view-"+strconv.Itoa(n), view)
		w.write("gh/pr-view-"+strconv.Itoa(n)+".next", strings.Replace(view, green, red, 1))
	}
	got, err := w.sdlc(`{"session_id":"s3"}`, "watch", "--every", "100ms", "--for", "1s")
	if err != nil || got != "" {
		t.Errorf("a session that shipped neither PR: %v %q; want exit 0, nothing said", err, got)
	}
	for session, n := range map[string]string{"s1": "5", "s2": "6"} {
		got, err := w.sdlc(`{"session_id":"`+session+`"}`, "watch", "--every", "100ms", "--for", "30s")
		if exit, ok := errors.AsType[*exec.ExitError](err); !ok || exit.ExitCode() != 2 || got != "#"+n+" feat: x"+n+": fix: CI is failing: gh pr checks "+n {
			t.Errorf("session %s: %v\n%s", session, err, got)
		}
	}
}

// own records PRs nums as shipped by session in the world's repo, as sdlc
// ship does.
func (w *world) own(session string, nums ...int) {
	w.t.Helper()
	key := filepath.Join(w.git("rev-parse", "--path-format=absolute", "--git-common-dir"), session)
	var lines string
	var linesSb496 strings.Builder
	for _, n := range nums {
		linesSb496.WriteString(strconv.Itoa(n) + "\n")
	}
	lines += linesSb496.String()
	w.write("state/sdlc/watch/"+strings.ReplaceAll(strings.Trim(key, "/"), "/", "-")+".prs", lines)
}

// A PR dk reviews whose rating cannot be read on the next tick is not
// routed as unrated, which would wake the session to merge it: a failed
// gh read ends the watch with nothing to say.
func TestScenarioWatchEndsWhenRatingFails(t *testing.T) {
	w := newWorld(t)
	w.branch()
	w.own("", 5)
	w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
	reviewed := `[{"status":"COMPLETED","conclusion":"SUCCESS"},{"context":"sdlc/review","state":"SUCCESS"}],"reviews":[{"author":{"login":"dkoosis"},"body":"Review: claude/opus\n\nnone found","createdAt":"2026-10-22T20:07:01Z"}]`
	w.write("gh/pr-view-5", strings.Replace(pull(5, ""), green, reviewed, 1))
	w.write("gh/rating", "high: it changes Makefile, which only dk reviews")
	w.write("gh/rating-fails.next", "")
	got, err := w.sdlc("", "watch", "--every", "100ms", "--for", "5s")
	if err != nil || got != "" {
		t.Fatalf("got %v\n%s", err, got)
	}
}

// While this repo's sweep runs, its PRs are its own: a step it changes
// wakes no one, nor does its end, whose closing lines the sweep's own
// background run brings. A step that changes after it wakes the session.
func TestWatchLeavesPRsToARunningSweep(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeWatch{steps: map[int]prStep{5: {title: "feat: x", do: "merge"}, 6: {title: "feat: y", do: "merge"}}, parent: 4242}
		f.sweep = &progress{PID: os.Getpid()}
		go func() {
			f.set(time.Minute+time.Second, func(f *fakeWatch) { f.steps[5] = prStep{title: "feat: x", do: "merged"} })
			why := "time's up"
			f.set(time.Hour, func(f *fakeWatch) {
				f.sweep = &progress{PID: os.Getpid(), Ended: &why, Done: []item{{Kind: "pr", ID: "5", Title: "feat: x", Outcome: "merged", Why: "merged"}}}
			})
			f.set(time.Hour, func(f *fakeWatch) { f.steps[6] = prStep{title: "feat: y", do: "merged"} })
		}()
		start := time.Now()
		got := watch(t.Context(), f.watcher())
		if want := []string{"#6 feat: y: merged"}; !slices.Equal(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
		if took := time.Since(start); took <= 2*time.Hour+time.Minute {
			t.Errorf("the watch ended after %s, before #6 changed", took)
		}
	})
}
