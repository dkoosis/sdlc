package main

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// sideBySide stands in for claude: a builder marks itself running, waits up
// to 60s for $WORLD/want builders to run, then logs how many run, and ends.
// One whose title says Dirty changes main.go, one that says
// Clean ends 2s later; with
// $WORLD/ask-status it saves what sdlc status says while it runs, and waits
// up to 60s more for the others to save theirs: a slow status read must not
// find a builder already ended.
func sideBySide() string {
	return noPlugins + `p=$(cat); id=$(printf %s "$p" | sed -n '1s/^Build bead \([^ ]*\) .*/\1/p')
mkdir -p "$WORLD/running" "$WORLD/asked"; touch "$WORLD/running/$id"
i=0; while [ "$(ls "$WORLD/running" | wc -l)" -lt "$(cat "$WORLD/want")" ] && [ $i -lt 600 ]; do sleep 0.1; i=$((i+1)); done
if [ -e "$WORLD/ask-status" ]; then "` + sdlcBin + `" status > "$WORLD/status-$id" 2>&1; touch "$WORLD/asked/$id"
  i=0; while [ "$(ls "$WORLD/asked" | wc -l)" -lt "$(cat "$WORLD/want")" ] && [ $i -lt 600 ]; do sleep 0.1; i=$((i+1)); done; fi
sleep 0.3
ls "$WORLD/running" | wc -l | tr -d ' ' >> "$WORLD/seen"
case "$p" in *Dirty*) echo x >> main.go;; *Clean*) sleep 2;; esac
rm "$WORLD/running/$id"
`
}

// epics makes an epic for each count in n, each with that many ready beads,
// titled by titles in turn, and returns the beads' ids.
func (w *world) epics(titles []string, n ...int) []string {
	w.t.Helper()
	ids := []string{}
	for k, c := range n {
		e := w.bd("create", "Epic "+strconv.Itoa(k), "-t", "epic", "--silent")
		for range c {
			title := "Build " + strconv.Itoa(len(ids))
			if len(ids) < len(titles) {
				title = titles[len(ids)]
			}
			ids = append(ids, w.bd("create", title, "--parent", e, "--silent"))
		}
	}
	return ids
}

// outstanding is the most builders the sweep's lines show started and not
// yet ended.
func outstanding(out string) int {
	n, m := 0, 0
	for l := range strings.Lines(out) {
		switch {
		case strings.Contains(l, ": building, limit "):
			n++
		case strings.Contains(l, ": opus: "):
			n--
		}
		m = max(m, n)
	}
	return m
}

// most is the most builders seen running at once.
func (w *world) most() int {
	data, _ := os.ReadFile(w.dir + "/seen")
	m := 0
	for f := range strings.FieldsSeq(string(data)) {
		n, _ := strconv.Atoi(f)
		m = max(m, n)
	}
	return m
}

// A sweep runs up to --builders at once, 3 by default, each on a bead of
// another epic; one of one id runs one; --total-dollars counts each running
// builder's --dollars (sdlc-6z12.2). Its --help says so, not "one at a time"
// (sdlc-pgcz).
func TestScenarioSweepBuilders(t *testing.T) {
	for name, c := range map[string]struct {
		epics []int
		args  []string
		most  int
	}{
		"three epics, three builders":   {[]int{1, 1, 1}, nil, 3},
		"one epic's two beads, not two": {[]int{2, 1}, nil, 2},
		"--builders 1, one at a time":   {[]int{1, 1, 1}, []string{"--builders", "1"}, 1},
		"--total-dollars 10, two":       {[]int{1, 1, 1}, []string{"--total-dollars", "10", "--dollars", "5"}, 2},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			ids := w.epics(nil, c.epics...)
			w.write("want", strconv.Itoa(c.most))
			w.script("claude", sideBySide())
			got, err := w.sdlc("", append([]string{"sweep"}, c.args...)...)
			if err != nil || w.most() != c.most || outstanding(got) != c.most {
				t.Fatalf("%d builders ran at once, %d by the lines, want %d: %v\n%s", w.most(), outstanding(got), c.most, err, got)
			}
			// each bead's own end line, its id and its result on one line; on
			// a loaded machine the sweep's 3s wait for other repos' PRs can
			// end first, and the line says it does not know
			for _, id := range ids {
				if !regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(id) + ` Build \d+: opus: (no|not known if a) PR opened`).MatchString(got) {
					t.Errorf("%s has no end line of its own:\n%s", id, got)
				}
			}
		})
	}
	t.Run("--help says how many at once, in what order", func(t *testing.T) {
		got, err := newWorld(t).sdlc("", "sweep", "--help")
		help := strings.Join(strings.Fields(got), " ")
		for _, want := range []string{"up to --builders at once", "each on a bead of another epic", "an epic's beads build one after another"} {
			if err != nil || !strings.Contains(help, want) {
				t.Errorf("sweep --help, want %q: %v\n%s", want, err, got)
			}
		}
		if strings.Contains(help, "one at a time") {
			t.Errorf("sweep --help still says one at a time:\n%s", got)
		}
	})
	t.Run("sdlc sweep <epic> runs one", func(t *testing.T) {
		w := newWorld(t)
		e := w.bd("create", "Epic", "-t", "epic", "--silent")
		a := w.bd("create", "A", "--silent")
		b := w.bd("create", "B", "--silent")
		w.bd("update", a, "--parent", e)
		w.bd("update", b, "--parent", e)
		w.write("want", "2")
		w.script("claude", sideBySide())
		got, err := w.sdlc("", "sweep", e)
		if err != nil || w.most() != 1 || !strings.Contains(got, a+" A: opus: ") || !strings.Contains(got, b+" B: opus: ") {
			t.Fatalf("%d builders ran at once, want 1, each bead built: %v\n%s", w.most(), err, got)
		}
	})
}

// sdlc status names each running builder's bead and how long it has run.
func TestScenarioSweepStatusBuilders(t *testing.T) {
	w := newWorld(t)
	ids := w.epics(nil, 1, 1)
	w.write("want", "2")
	w.write("ask-status", "")
	w.script("claude", sideBySide())
	got, err := w.sdlc("", "sweep")
	if err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	st, _ := os.ReadFile(w.dir + "/status-" + ids[0])
	for _, id := range ids {
		if !strings.Contains(string(st), "building "+id+" Build ") {
			t.Errorf("sdlc status did not name %s:\n%s\nthe sweep said:\n%s", id, st, got)
		}
	}
	if n := strings.Count(string(st), " min so far"); n != 2 {
		t.Errorf("sdlc status gave %d builders' times, want 2:\n%s", n, st)
	}
}

// A builder's bead keeps a live lease while it builds: the sweep, which
// claimed it, heartbeats it until the builder ends, so no peer reads a long
// build as abandoned (sdlc-dlq6). The builder reads the lease as it starts
// and again until it moves, for up to 60s. The lease is kept to the second,
// and on a loaded runner no heartbeat landed in a fixed 2.5s, so the two
// reads matched (sdlc-c5i6).
func TestScenarioSweepKeepsLeaseLive(t *testing.T) {
	w := newWorld(t)
	id := w.epics([]string{"Slow"}, 1)[0]
	w.script("claude", noPlugins+`cat > /dev/null
lease() { bd show `+id+` --json | jq -r '.[0].lease_expires_at'; }
start=$(lease); echo "$start" > "$WORLD/lease-start"
end=$(($(date +%s) + 60))
while later=$(lease); [ "$later" = "$start" ] && [ "$(date +%s)" -lt "$end" ]; do sleep 0.5; done
echo "$later" > "$WORLD/lease-later"
`)
	got, _ := w.sdlc("", "sweep", "--heartbeat", "500ms")
	read := func(name string) string { b, _ := os.ReadFile(w.dir + "/" + name); return strings.TrimSpace(string(b)) }
	start, later := read("lease-start"), read("lease-later")
	if start == "" || start == "null" || later <= start {
		t.Errorf("the lease went from %q to %q while the builder ran, want it moved on:\n%s", start, later, got)
	}
}

// A builder that leaves changes stops new starts; the sweep waits for the
// one still running and then stops, naming it. The bead whose builder ended
// clean with no PR is given back, open and unassigned, so bd lets another
// actor take it without --force (sdlc-tup9); the one that left changes stays
// held, so the next sweep keeps its work (takeUp).
func TestScenarioSweepBuilderLeavesChanges(t *testing.T) {
	w := newWorld(t)
	ids := w.epics([]string{"Dirty", "Clean", "Later"}, 1, 1, 1)
	// bd ready lists by priority alone, and beads made in one second tie in
	// any order, so Later could start in Clean's place
	for k, id := range ids {
		w.bd("update", id, "--priority", strconv.Itoa(k+1))
	}
	w.write("want", "2")
	w.script("claude", sideBySide())
	got, err := w.sdlc("", "sweep", "--builders", "2")
	// its PR is "not known" when the sweep's 3s wait for other repos' PRs
	// ends first on a loaded machine
	last := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(ids[0]) + ` Dirty: opus: (no PR opened,|not known if a PR opened: .*;) see ` + regexp.QuoteMeta(w.dir+"/state/sdlc/sweep/"+ids[0]+".log") + `; stopped: the builder left uncommitted changes\z`)
	if err != nil || !last.MatchString(got) {
		t.Fatalf("the sweep did not stop on the builder's changes: %v\n%s", err, got)
	}
	// its own line says it stopped while the clean one still builds, so the
	// sweep's watch stops naming it (sdlc-oe6u)
	stopped := ids[0] + " Dirty: opus: stopped, the builder left uncommitted changes; the sweep starts no more builders\n"
	if i, j := strings.Index(got, stopped), strings.Index(got, ids[1]+" Clean: opus: "); i < 0 || j < i {
		t.Errorf("the dirty builder's stop is not its own line before the clean builder ends:\n%s", got)
	}
	if !strings.Contains(got, ids[1]+" Clean: opus: ") {
		t.Errorf("the sweep did not wait for the clean builder:\n%s", got)
	}
	if strings.Contains(got, ids[2]) {
		t.Errorf("a builder started after one left changes:\n%s", got)
	}
	var dirty, clean []bead
	must(t, json.Unmarshal([]byte(w.bd("show", ids[0], "--json")), &dirty))
	must(t, json.Unmarshal([]byte(w.bd("show", ids[1], "--json")), &clean))
	if len(dirty) != 1 || len(clean) != 1 {
		t.Fatalf("bd show gave %d and %d beads, want 1 each", len(dirty), len(clean))
	}
	if dirty[0].Status != statusInProgress || !strings.HasPrefix(dirty[0].Assignee, "sweep-") {
		t.Errorf("the bead left dirty is %s, held by %q; want in_progress, held by the sweep", dirty[0].Status, dirty[0].Assignee)
	}
	if clean[0].Status != "open" || clean[0].Assignee != "" {
		t.Errorf("the bead built clean with no PR is %s, held by %q; want open, held by no one", clean[0].Status, clean[0].Assignee)
	}
}

// holdSlots holds the machine's builder slots in w until the test ends.
func holdSlots(t *testing.T, w *world, n int) {
	t.Helper()
	dir := filepath.Join(w.dir, "state", "sdlc", "builders")
	must(t, os.MkdirAll(dir, 0o755))
	for k := 1; k <= n; k++ {
		f, err := os.OpenFile(filepath.Join(dir, "slot-"+strconv.Itoa(k)+".lock"), os.O_CREATE|os.O_RDWR, 0o644)
		must(t, err)
		must(t, syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB))
		t.Cleanup(func() { _ = f.Close() })
	}
}

// slotsFree fails unless every builder slot can be taken.
func slotsFree(t *testing.T, w *world) {
	t.Helper()
	dir := filepath.Join(w.dir, "state", "sdlc", "builders")
	must(t, os.MkdirAll(dir, 0o755)) // a sweep that took no slot made none
	for k := 1; k <= machineBuilders; k++ {
		path := filepath.Join(dir, "slot-"+strconv.Itoa(k)+".lock")
		f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
		must(t, err)
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			t.Errorf("slot %d is held: %v", k, err)
		}
		_ = f.Close()
	}
}

// With every slot on the machine held until its time is up, a sweep starts
// no builder and says why.
func TestScenarioSweepNoSlot(t *testing.T) {
	w := newWorld(t)
	w.epics(nil, 1)
	w.script("claude", noPlugins+`touch "$WORLD/built"`)
	holdSlots(t, w, machineBuilders)
	sweepUntilWaiting(t, w, "sweep")
	if _, err := os.Stat(w.dir + "/built"); err == nil {
		t.Error("a builder ran with no slot free")
	}
}

// sweepUntilWaiting runs a sweep of args with an hour's limit until it says
// it waits for a builder slot, then stops it: the line comes once the sweep
// reaches its slot check, however long a loaded machine takes to get there,
// where a short limit would end first and say only "time's up".
func sweepUntilWaiting(t *testing.T, w *world, args ...string) {
	t.Helper()
	cmd := reaped(t, exec.Command(sdlcBin, append(args, "-t", "1h")...))
	cmd.Dir, cmd.Env = w.work, w.env
	out, err := cmd.StdoutPipe()
	must(t, err)
	must(t, cmd.Start())
	// no limit of its own: a sweep that ends without the line fails the
	// test, and one that hangs is go test's -timeout to end
	var got []string
	for sc := bufio.NewScanner(out); sc.Scan(); {
		got = append(got, sc.Text())
		if strings.HasPrefix(sc.Text(), "next bead: waiting: no builder slot free on this machine until ") {
			must(t, cmd.Process.Signal(os.Interrupt))
			_, _ = io.Copy(io.Discard, out)
			_ = cmd.Wait()
			return
		}
	}
	_ = cmd.Wait()
	t.Fatalf("the sweep did not say it waits for a slot:\n%s", strings.Join(got, "\n"))
}

// A sweep with no builder of its own waits for a slot another sweep holds,
// and builds once it frees: else a sweep already running would take back
// each slot it frees.
func TestScenarioSweepWaitsForSlot(t *testing.T) {
	w := newWorld(t)
	id := w.epics(nil, 1)[0]
	w.script("claude", noPlugins+`touch "$WORLD/built"`)
	dir := filepath.Join(w.dir, "state", "sdlc", "builders")
	must(t, os.MkdirAll(dir, 0o755))
	var held []*os.File
	for k := 1; k <= machineBuilders; k++ {
		f, err := os.OpenFile(filepath.Join(dir, "slot-"+strconv.Itoa(k)+".lock"), os.O_CREATE|os.O_RDWR, 0o644)
		must(t, err)
		must(t, syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB))
		held = append(held, f)
	}
	go func() {
		time.Sleep(6 * time.Second)
		_ = held[0].Close()
	}()
	t.Cleanup(func() {
		for _, f := range held[1:] {
			_ = f.Close()
		}
	})
	got, err := w.sdlc("", "sweep", "-t", "30s", "--least", "0")
	if err != nil || strings.Contains(got, "builder slots on this machine are held") || !strings.Contains(got, id+" ") {
		t.Fatalf("got %v\n%s", err, got)
	}
	if _, err := os.Stat(w.dir + "/built"); err != nil {
		t.Error("no builder ran once a slot freed")
	}
	// freed 6s after the test starts, the builder gets about 24s of the
	// sweep's 30 plus the sweep's startup; one that did not count the wait
	// gets about 29s
	m := regexp.MustCompile(`building, limit (\S+)`).FindStringSubmatch(got)
	if m == nil {
		t.Fatalf("no limit printed:\n%s", got)
	}
	if d, err := time.ParseDuration(m[1]); err != nil || d > 28*time.Second {
		t.Errorf("the builder's limit %s did not count the wait:\n%s", m[1], got)
	}
}

// A sweep whose own builder runs still takes a slot another sweep frees: it
// says once that it waits, and its second builder starts beside the first,
// which runs until it sees two, or for 60s (sdlc-nvp0).
func TestScenarioSweepTakesFreedSlotBesideItsBuilder(t *testing.T) {
	w := newWorld(t)
	ids := w.epics(nil, 1, 1)
	w.write("want", "2")
	w.script("claude", sideBySide())
	dir := filepath.Join(w.dir, "state", "sdlc", "builders")
	must(t, os.MkdirAll(dir, 0o755))
	other, err := os.OpenFile(filepath.Join(dir, "slot-"+strconv.Itoa(machineBuilders)+".lock"), os.O_CREATE|os.O_RDWR, 0o644)
	must(t, err)
	must(t, syscall.Flock(int(other.Fd()), syscall.LOCK_EX|syscall.LOCK_NB))
	t.Cleanup(func() { _ = other.Close() })
	holdSlots(t, w, machineBuilders-2) // one is left for the first builder

	cmd := reaped(t, exec.Command(sdlcBin, "sweep"))
	cmd.Dir, cmd.Env = w.work, w.env
	out, err := cmd.StdoutPipe()
	must(t, err)
	must(t, cmd.Start())
	var got strings.Builder
	waits := 0
	for sc := bufio.NewScanner(out); sc.Scan(); {
		got.WriteString(sc.Text() + "\n")
		if strings.HasPrefix(sc.Text(), "next bead: waiting: no builder slot free on this machine until ") {
			waits++
			time.AfterFunc(3*time.Second, func() { _ = other.Close() })
		}
	}
	err = cmd.Wait()
	if err != nil || w.most() != 2 || outstanding(got.String()) != 2 {
		t.Errorf("%d builders ran at once, want the second beside the first: %v\n%s", w.most(), err, got.String())
	}
	if waits != 1 {
		t.Errorf("the sweep said %d times that it waits for a slot, want once:\n%s", waits, got.String())
	}
	for _, id := range ids {
		if !strings.Contains(got.String(), id+" Build ") {
			t.Errorf("%s was not built:\n%s", id, got.String())
		}
	}
	if n := heldSlots(t, w); n != machineBuilders-2 {
		t.Errorf("%d slots are held once the sweep ended, want the other sweeps' %d", n, machineBuilders-2)
	}
}

// A sweep with nothing to build waits for no slot.
func TestScenarioSweepNothingToBuildNoWait(t *testing.T) {
	w := newWorld(t)
	holdSlots(t, w, machineBuilders)
	start := time.Now()
	got, err := w.sdlc("", "sweep", "-t", "30s")
	if err != nil || !strings.Contains(got, "no bead left to build") || time.Since(start) > 20*time.Second {
		t.Fatalf("took %s: %v\n%s", time.Since(start), err, got)
	}
}

// A triage run is a builder too: with every slot held, none starts.
func TestScenarioSweepNoSlotTriage(t *testing.T) {
	w := newWorld(t)
	id := w.bd("create", "stuck", "--labels", stoppedTwice, "--silent")
	w.bd("comments", "add", id, "stopped at the time limit, 2 of 2: it changed nothing.")
	w.script("claude", noPlugins+`touch "$WORLD/built"`)
	holdSlots(t, w, machineBuilders)
	sweepUntilWaiting(t, w, "sweep", id)
	if _, err := os.Stat(w.dir + "/built"); err == nil {
		t.Error("a triage run started with no slot free")
	}
}

// heldSlots is how many of the machine's builder slots are held now.
func heldSlots(t *testing.T, w *world) int {
	t.Helper()
	dir := filepath.Join(w.dir, "state", "sdlc", "builders")
	must(t, os.MkdirAll(dir, 0o755)) // a sweep that took no slot made none
	n := 0
	for k := 1; k <= machineBuilders; k++ {
		f, err := os.OpenFile(filepath.Join(dir, "slot-"+strconv.Itoa(k)+".lock"), os.O_CREATE|os.O_RDWR, 0o644)
		must(t, err)
		if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
			n++
		}
		_ = f.Close()
	}
	return n
}

// A builder that fails to run frees its slot and its bead: killed, its sweep
// killed, its worktree not made, or its claim refused. Where the sweep lives
// on, it builds Wait next, one builder at a time, and Wait's builder waits
// while the test counts the slots held: only its own, as the kernel frees
// a lock left open only once the sweep exits (sdlc-v2y3.59).
func TestScenarioSweepBuilderFailsSafe(t *testing.T) {
	for name, c := range map[string]struct {
		set    func(w *world, id string) (fail string, undo func()) // fail is the shell of the failing bead's builder
		sweep  func(w *world)                                       // runs a sweep that dies with the failure
		retake bool                                                 // a later sweep builds the bead
	}{
		"builder killed": {
			set: func(w *world, _ string) (string, func()) {
				return "kill -9 $$", func() {}
			},
			retake: true,
		},
		"sweep killed": {
			set: func(w *world, _ string) (string, func()) {
				return `echo $$ > "$WORLD/claude.pid"; exec sleep 60`, func() {
					pid, _ := os.ReadFile(w.dir + "/claude.pid")
					n, _ := strconv.Atoi(strings.TrimSpace(string(pid)))
					if n <= 1 { // kill(0) would signal the test's own process group
						w.t.Fatalf("the builder wrote no pid: %q", pid)
					}
					_ = syscall.Kill(n, syscall.SIGKILL)
				}
			},
			sweep: func(w *world) {
				cmd := reaped(w.t, exec.Command(sdlcBin, "sweep"))
				cmd.Dir, cmd.Env = w.work, w.env
				must(w.t, cmd.Start())
				for range 300 {
					if _, err := os.Stat(w.dir + "/claude.pid"); err == nil {
						break
					}
					time.Sleep(100 * time.Millisecond)
				}
				must(w.t, cmd.Process.Kill())
				_ = cmd.Wait()
			},
			retake: true,
		},
		"worktree not made": {
			set: func(w *world, id string) (string, func()) {
				// a file where its worktree goes fails this bead's alone
				path := filepath.Join(w.work, ".claude", "worktrees", branchName(bead{ID: id, Title: "Fail"}))
				must(w.t, os.MkdirAll(filepath.Dir(path), 0o755))
				must(w.t, os.WriteFile(path, nil, 0o644))
				return "", func() { must(w.t, os.Remove(path)) }
			},
			retake: true,
		},
		"claim refused": {
			set: func(w *world, id string) (string, func()) {
				// sweep-1 claims it after the sweep picked it, before its own
				// claim, which bd refuses
				bd, err := exec.LookPath("bd")
				must(w.t, err)
				w.script("bd", `if [ "$*" = "update `+id+` --claim" ]; then BEADS_ACTOR=sweep-1 `+bd+` "$@" > /dev/null; echo "bd: `+id+` is claimed by sweep-1" >&2; exit 1; fi
exec `+bd+` "$@"`)
				return "", func() {}
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			id := w.epics([]string{"Fail"}, 1)[0]
			fail, undo := c.set(w, id)
			if c.sweep != nil {
				w.script("claude", noPlugins+fail)
				c.sweep(w)
			} else {
				// Wait and its epic come after Fail, as the sweep picks an
				// epic before a bead
				wait := w.epics([]string{"Wait"}, 1)[0]
				epic, _, _ := strings.Cut(wait, ".")
				w.bd("update", wait, epic, "--priority", "3")
				w.script("claude", noPlugins+`p=$(cat)
case "$p" in
*Wait*) touch "$WORLD/waiting"
  i=0; while [ ! -e "$WORLD/counted" ] && [ $i -lt 600 ]; do sleep 0.1; i=$((i+1)); done;;
*) `+fail+`;;
esac
`)
				cmd := reaped(t, exec.Command(sdlcBin, "sweep", "--builders", "1"))
				cmd.Dir, cmd.Env = w.work, w.env
				var out strings.Builder
				cmd.Stdout, cmd.Stderr = &out, &out
				must(t, cmd.Start())
				done := make(chan error, 1)
				go func() { done <- cmd.Wait() }()
				counted := false
				for !counted {
					select {
					case err := <-done:
						t.Fatalf("the sweep ended before Wait's builder ran: %v\n%s", err, out.String())
					case <-time.After(100 * time.Millisecond):
					}
					if _, err := os.Stat(w.dir + "/waiting"); err == nil {
						if n := heldSlots(t, w); n != 1 {
							t.Errorf("%d builder slots held while Wait builds, want only its own", n)
						}
						w.write("counted", "")
						counted = true
					}
				}
				if err := <-done; err != nil {
					t.Logf("the sweep: %v\n%s", err, out.String())
				}
				w.bd("close", wait) // not the next sweep's to build
			}
			undo()
			slotsFree(t, w)
			if !c.retake {
				if got := w.bd("show", id, "--json"); !strings.Contains(got, `"assignee": "sweep-1"`) {
					t.Errorf("the sweep took the bead another holds:\n%s", got)
				}
				return
			}
			w.script("claude", noPlugins+`sed -n 's/^Build bead \([^ ]*\).*/\1/p' >> "$WORLD/built"`)
			if got, err := w.sdlc("", "sweep"); err != nil {
				t.Fatalf("the next sweep: %v\n%s", err, got)
			}
			if b, _ := os.ReadFile(w.dir + "/built"); string(b) != id+"\n" {
				t.Errorf("the next sweep built %q, want %s", b, id)
			}
		})
	}
}

// A sweep releases its claims as it exits, so a plain bd close needs no
// --force (sdlc-7z3s): so too on a bead whose builder opened its PR and then
// failed, which the sweep holds while it runs (sdlc-tup9).
func TestScenarioSweepBuilderFailsAfterItsPR(t *testing.T) {
	w := newWorld(t)
	_, id := w.epic()
	w.script("claude", noPlugins+`printf '[{"number":9,"state":"OPEN","title":"fix: it","headRefName":"x","body":"Closes: `+id+`\\n"}]' > "$WORLD/gh/pr-list-all"
exit 1`)
	got, err := w.sdlc("", "sweep")
	if !strings.Contains(got, "#9 is open on GitHub") {
		t.Fatalf("the sweep did not see the builder's PR: %v\n%s", err, got)
	}
	var b []bead
	must(t, json.Unmarshal([]byte(w.bd("show", id, "--json")), &b))
	if len(b) != 1 {
		t.Fatalf("bd show gave %d beads, want 1", len(b))
	}
	if b[0].Status != "open" || b[0].Assignee != "" {
		t.Errorf("after the sweep the bead whose PR is open is %s, held by %q; want open, held by no one", b[0].Status, b[0].Assignee)
	}
	w.bd("close", id) // fails the test if a claim refuses it

}

// A builder that ends while the sweep answers another builder's PR is no
// longer named as building: its line prints when it ends, and sdlc status
// drops it, though the sweep is still in that PR's fix (sdlc-ixe3). Ship
// ships #8 with a finding; Slow ends only once #8's fix has started, and
// the fix waits up to 10s for sdlc status to stop naming Slow. When Slow
// leaves changes, its stop line prints then, and Later, ready in a third
// epic at a lower priority, is not started once the fix ends.
func TestScenarioSweepBuilderEndsDuringAnotherPR(t *testing.T) {
	for name, dirty := range map[string]bool{"clean": false, "left changes": true} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			ids := w.epics([]string{"Ship", "Slow", "Later"}, 1, 1, 1)
			ship, slow, later := ids[0], ids[1], ids[2]
			// bd ready breaks a tie of equal creation times either way, and
			// Later picked before Slow left Slow to start after the fix
			// (sdlc-nfp7): Later and its epic, at a lower priority, are
			// picked last, since the sweep picks an epic before a bead.
			epic, _, _ := strings.Cut(later, ".")
			w.bd("update", later, epic, "--priority", "3")
			if dirty {
				w.write("dirty", "")
			}
			w.write("gh/pr-list-open", `[]`)
			w.write("gh/pr-list-built", `[{"number":8,"headRefName":"`+ship+`-ship"}]`)
			w.write("gh/pr-view-built", strings.Replace(pull(8, ""), `"feat"`, `"`+ship+`-ship"`, 1))
			w.write("gh/threads-built", `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"path":"cmd/x.go","comments":{"nodes":[{"author":{"login":"cubic-dev-ai"}}]}}]}}}}}`)
			w.script("claude", noPlugins+`p=$(cat)
case "$p" in
*/sdlc:findings*) touch "$WORLD/fixing"
  i=0; while [ $i -lt 100 ]; do "`+sdlcBin+`" status > "$WORLD/status-in-fix" 2>&1; grep -q "building `+slow+`" "$WORLD/status-in-fix" || break; sleep 0.1; i=$((i+1)); done
  echo '{}' > "$WORLD/gh/threads";;
*Ship*) git switch -q -c `+ship+`-ship
  git commit -q --allow-empty -m built
  git push -q -u origin `+ship+`-ship
  cd "$WORLD/gh" && cp pr-list-built pr-list-open && cp pr-view-built pr-view-8 && cp threads-built threads;;
*Slow*) i=0; while [ ! -e "$WORLD/fixing" ] && [ $i -lt 600 ]; do sleep 0.1; i=$((i+1)); done
  [ -e "$WORLD/dirty" ] && echo x >> main.go;;
esac
`)
			got, err := w.sdlc("", "sweep", "--builders", "2")
			if err != nil && !dirty {
				t.Fatalf("%v\n%s", err, got)
			}
			said := slow + " Slow: opus: "
			if dirty {
				said = slow + " Slow: opus: stopped, the builder left uncommitted changes"
			}
			ended, merged := strings.Index(got, said), strings.Index(got, "#8 feat: x: merged")
			if ended < 0 || merged < 0 || ended > merged {
				t.Errorf("Slow's end line did not print before #8's fix ended:\n%s", got)
			}
			st, _ := os.ReadFile(w.dir + "/status-in-fix")
			if strings.Contains(string(st), "building "+slow) {
				t.Errorf("sdlc status still names Slow as building during #8's fix:\n%s", st)
			}
			if dirty && strings.Contains(got, later+" Later: building") {
				t.Errorf("a builder started after Slow left changes:\n%s", got)
			}
		})
	}
}

// Two builders that both leave changes each say so once, and the sweep's
// stop names the first: the second gets no line of its own again (#863).
func TestScenarioSweepTwoBuildersLeaveChanges(t *testing.T) {
	w := newWorld(t)
	ids := w.epics([]string{"Dirty", "Dirty too"}, 1, 1)
	w.write("want", "2")
	w.script("claude", sideBySide())
	got, err := w.sdlc("", "sweep", "--builders", "2")
	if err != nil || !strings.HasSuffix(got, "; stopped: the builder left uncommitted changes") {
		t.Fatalf("the sweep did not stop on the builders' changes: %v\n%s", err, got)
	}
	for _, id := range ids {
		n := 0
		for l := range strings.SplitSeq(got, "\n") {
			if strings.HasPrefix(l, id+" ") && strings.Contains(l, "left uncommitted changes") {
				n++
			}
		}
		if n < 1 || n > 2 {
			t.Errorf("%s has %d stop lines, want its own and at most the sweep's stop:\n%s", id, n, got)
		}
	}
	if n := strings.Count(got, "left uncommitted changes"); n != 3 {
		t.Errorf("%d lines say a builder left changes, want each builder's and the sweep's stop:\n%s", n, got)
	}
}

// A builder that leaves changes while the loop picks the next bead stops
// that bead from starting: the loop checks again before it claims (#863).
// bd ready, the pick's read once Slow is claimed, waits for Slow's builder
// to start, end dirty and leave sdlc status before it answers. Later, at a
// lower priority, is picked after Slow: bd ready breaks a tie either way,
// and a wait that hung on Slow's start alone, or a sleep for its end, let a
// loaded runner start Later first (sdlc-f04z).
func TestScenarioSweepBuilderEndsDuringPick(t *testing.T) {
	w := newWorld(t)
	ids := w.epics([]string{"Slow", "Later"}, 1, 1)
	slow, later := ids[0], ids[1]
	epic, _, _ := strings.Cut(later, ".")
	w.bd("update", later, epic, "--priority", "3")
	realBd, err := exec.LookPath("bd")
	must(t, err)
	w.script("bd", `if [ "$1" = ready ] && [ ! -e "$WORLD/go" ] && `+realBd+` show `+slow+` --json | grep -q '"status": "in_progress"'; then touch "$WORLD/go"
  i=0; while [ ! -e "$WORLD/done" ] && [ $i -lt 600 ]; do sleep 0.1; i=$((i+1)); done
  i=0; while "`+sdlcBin+`" status 2>&1 | grep -q "building `+slow+`" && [ $i -lt 600 ]; do sleep 0.1; i=$((i+1)); done; fi
exec `+realBd+` "$@"`)
	w.script("claude", noPlugins+`p=$(cat)
case "$p" in *Slow*)
  i=0; while [ ! -e "$WORLD/go" ] && [ $i -lt 600 ]; do sleep 0.1; i=$((i+1)); done
  echo x >> main.go; touch "$WORLD/done";;
esac
`)
	got, _ := w.sdlc("", "sweep", "--builders", "2")
	if !strings.Contains(got, slow+" Slow: opus: stopped, the builder left uncommitted changes") {
		t.Fatalf("Slow did not stop on its changes:\n%s", got)
	}
	if strings.Contains(got, later+" Later: building") {
		t.Errorf("Later started after Slow left changes:\n%s", got)
	}
}

// A builder that leaves changes while the loop claims the next bead says
// so only once that bead has started, so no builder starts after its line
// says none will (#863). bd's claim waits for Slow to end dirty.
func TestScenarioSweepBuilderEndsDuringClaim(t *testing.T) {
	w := newWorld(t)
	ids := w.epics([]string{"Slow", "Later"}, 1, 1)
	realBd, err := exec.LookPath("bd")
	must(t, err)
	w.script("bd", `if [ "$1" = update ] && [ "$3" = --claim ] && [ -e "$WORLD/started" ] && [ ! -e "$WORLD/go" ]; then touch "$WORLD/go"
  i=0; while [ ! -e "$WORLD/done" ] && [ $i -lt 600 ]; do sleep 0.1; i=$((i+1)); done; sleep 1; fi
exec `+realBd+` "$@"`)
	w.script("claude", noPlugins+`p=$(cat)
case "$p" in *Slow*) touch "$WORLD/started"
  i=0; while [ ! -e "$WORLD/go" ] && [ $i -lt 600 ]; do sleep 0.1; i=$((i+1)); done
  echo x >> main.go; touch "$WORLD/done";;
esac
`)
	got, _ := w.sdlc("", "sweep", "--builders", "2")
	stop := strings.Index(got, ids[0]+" Slow: opus: stopped, the builder left uncommitted changes; the sweep starts no more builders")
	if stop < 0 {
		t.Fatalf("Slow did not stop on its changes:\n%s", got)
	}
	if later := strings.Index(got, ids[1]+" Later: building"); later > stop {
		t.Errorf("Later started after Slow's line said no more builders start:\n%s", got)
	}
}
