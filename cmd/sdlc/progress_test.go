package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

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
	first.Rounds[6], first.Tried["b-1"], first.Budget = 2, true, "nearly spent"
	first.done(item{Kind: "pr", ID: "5", Outcome: "merged"})
	if p := newProgress(t.Context()); len(p.Done) != 1 || p.Done[0].ID != "5" || p.Spent != 0.5 || p.Rounds[6] != 2 || !p.Tried["b-1"] || p.Budget != "nearly spent" || !p.handed {
		t.Errorf("a handed-on sweep lost its work: %+v", p)
	}
	ended := newProgress(t.Context())
	ended.end("time's up")
	if p := newProgress(t.Context()); len(p.Done) != 0 || p.Spent != 0 || len(p.Rounds) != 0 || len(p.Tried) != 0 || p.Budget != "" || p.handed {
		t.Errorf("a sweep after an ended one kept its work: %+v", p)
	}
	(&progress{PID: os.Getpid() + 1, Common: first.Common, Done: []item{{ID: "9"}}}).save()
	if p := newProgress(t.Context()); len(p.Done) != 0 {
		t.Errorf("another process's sweep was kept: %+v", p)
	}
}

// Two repos' sweeps write at once: each has its own status file.
func TestSweepStatusPerRepo(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	for _, c := range []string{"/a/.git", "/b/.git"} {
		(&progress{PID: 1, Common: c}).save()
	}
	if sweepStatus("/a/.git") == sweepStatus("/b/.git") {
		t.Fatal("two repos share a status file")
	}
	for _, c := range []string{"/a/.git", "/b/.git"} {
		var p progress
		if err := readJSON(sweepStatus(c), &p); err != nil || p.Common != c {
			t.Errorf("status of %s = %+v, %v", c, p, err)
		}
	}
	var p progress
	if readJSON(sweepStatus("/c/.git"), &p) == nil {
		t.Error("a repo that never swept read another's")
	}
}

// The board is the sweep's lines for a person, most urgent first: what
// is held or failed, what runs, what waits, the last three done. A PR's
// later outcome replaces its earlier one, a bead that shipped is its PR,
// and what runs shows once (sdlc-6ajz). Each row is short: no commit
// type before a title, no command, run time or cost after a reason, and
// the home directory written ~ (sdlc-uvp9).
func TestSweepBoard(t *testing.T) {
	t.Setenv("HOME", "/Users/someone")
	now := time.Date(2026, 12, 6, 11, 58, 0, 0, time.UTC)
	since := func(m int) string { return now.Add(-time.Duration(m) * time.Minute).Format(time.RFC3339) }
	p := progress{
		Doing:    &item{Kind: "pr", ID: "900", Title: "fix: a fix that only names a call's arguments blames no PR for them", Since: since(3)},
		Builders: []item{{Kind: kindBead, ID: "mn-tpf1.6", Title: "the signal file lists RTM tasks due today or overdue, by client", Since: since(65)}},
		Done: []item{
			{Kind: "pr", ID: "800", Title: "fix: an old one", Outcome: "merged"},
			{Kind: "pr", ID: "801", Title: "fix: another", Outcome: "merged"},
			{Kind: kindBead, ID: "mn-tpf1.5", Title: "mnemd page-lines shows a face page's RTM count again", Outcome: "shipped", PR: 1278},
			{Kind: "pr", ID: "1278", Title: "fix: mnemd page-lines shows a face page's RTM count again", Outcome: "waiting", Why: "waiting: CI is running: gh pr checks 1278", PR: 1278},
			{Kind: "pr", ID: "900", Title: "fix: a fix that only names a call's arguments blames no PR for them", Outcome: "waiting", Why: "waiting: CI is running", PR: 900},
			{Kind: "pr", ID: "1280", Title: "feat: page-lines counts RTM tasks per client", Outcome: "left", Why: "left for dk: it waits for dk: the bead asks for a count the RTM list does not hold", PR: 1280},
			{Kind: "pr", ID: "1278", Title: "fix: mnemd page-lines shows a face page's RTM count again", Outcome: "merged", Why: "merged", PR: 1278},
			{Kind: "pr", ID: "909", Title: "feat: sdlc watch prints only lines that need dk, not building, shipped or merged", Outcome: "waiting", Why: "waiting: CI is running: gh pr checks 909", PR: 909},
			{Kind: kindBead, ID: "mn-tpf1.7", Title: "the signal file names each client's overdue RTM tasks", Outcome: "failed", Why: "no PR opened, see /Users/someone/.local/state/sdlc/sweep/mn-tpf1.7.log (6m20s, $0.58: build $0.46, reviews $0.12)"},
			{Kind: kindBead, ID: "sdlc-v2y3.43", Title: "Review escape: fix #860 blames #514, reviewed by pre-push+test", Outcome: "failed", Why: "no PR opened, see /Users/someone/.local/state/sdlc/sweep/sdlc-v2y3.43.log (43s, $0.24)"},
		},
	}
	want := []string{
		"✗ sdlc-v2y3.43 Review escape: fix #860 blames #514, reviewed by pre-push+test: no PR opened, see ~/.local/state/sdlc/sweep/sdlc-v2y3.43.log",
		"✗ mn-tpf1.7 the signal file names each client's overdue RTM tasks: no PR opened, see ~/.local/state/sdlc/sweep/mn-tpf1.7.log",
		"▲ #1280 page-lines counts RTM tasks per client: left for dk: it waits for dk: the bead asks for a count the RTM list does not hold",
		"▣ mn-tpf1.6 the signal file lists RTM tasks due today or overdue, by client · 1h05m",
		"▣ #900 a fix that only names a call's arguments blames no PR for them · 3m",
		"☐ #909 sdlc watch prints only lines that need dk, not building, shipped or merged · CI running",
		"✓ #1278 mnemd page-lines shows a face page's RTM count again · merged",
		"✓ #801 another · merged",
		"✓ #800 an old one · merged",
	}
	if got := boardRows(p, now); !slices.Equal(got, want) {
		t.Errorf("board rows:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	p.Done = append(p.Done, item{Kind: "pr", ID: "802", Title: "fix: a third", Outcome: "merged"})
	if got := boardRows(p, now); slices.Contains(got, "✓ #800 an old one · merged") {
		t.Errorf("the board shows a fourth done item: %q", got)
	}
	// A PR skipped or put off is not done, and a reason with a command's stderr stays on its row.
	p = progress{Done: []item{
		{Kind: "pr", ID: "12", Title: "fix: a", Outcome: ciPutOff, Why: "CI put off: it runs after the batch"},
		{Kind: "pr", ID: "13", Title: "test(sweep)!: b", Outcome: "skipped", Why: "skipped: it is a draft: gh pr ready 13 once its lead has read it"},
		{Kind: "pr", ID: "15", Title: "fix: d", Outcome: "waiting", Why: "GitHub has not yet said whether it conflicts with main: run sdlc again"},
		{Kind: kindBead, ID: "x-2", Title: "sweep: a bead whose title has a colon", Outcome: "failed", Why: "not built: exit 1 (6m20s, $0.46); #16 is open on GitHub"},
		{Kind: "pr", ID: "16", Title: "fix: e", Outcome: "waiting", Why: "replayed pre-push; waiting: CI is running: gh pr checks 16"},
		{Kind: "pr", ID: "17", Title: "fix: f", Outcome: "failed", Why: "not merged: git exited (128)"},
		{Kind: "pr", ID: "14", Title: "fix: c", Outcome: "failed", Why: "not merged: exit 1\nthe base branch policy prohibits the merge (it waits for dk: gh pr checks 14)"},
		{Kind: kindBead, ID: "x-1", Title: "a bead whose PR merged while it built", Outcome: "shipped"},
	}}
	want = []string{
		"✗ #14 c: not merged: exit 1 the base branch policy prohibits the merge (it waits for dk: gh pr checks 14)",
		"✗ #17 f: not merged: git exited (128)",
		"✗ x-2 sweep: a bead whose title has a colon: not built: exit 1; #16 is open on GitHub",
		"☐ #16 e · replayed pre-push; CI running",
		"☐ #15 d · GitHub has not yet said whether it conflicts with main",
		"☐ #13 b · skipped: it is a draft",
		"☐ #12 a · CI put off",
		"✓ x-1 a bead whose PR merged while it built · shipped",
	}
	if got := boardRows(p, now); !slices.Equal(got, want) {
		t.Errorf("board rows:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// A builder's stop goes once its PR merges; one after the merge stays.
	stop := item{Kind: kindBead, ID: "x-1", Title: "a bead", Outcome: "failed", Why: "stopped at its cost cap", PR: 20}
	merged := item{Kind: "pr", ID: "20", Title: "fix: a bead", Outcome: outcomeMerged, PR: 20}
	byID := merged
	byID.PR = 0
	for _, c := range []struct {
		done []item
		want []string
	}{
		{[]item{stop, merged}, []string{"✓ #20 a bead · merged"}},
		{[]item{stop, byID}, []string{"✓ #20 a bead · merged"}},
		{[]item{merged, stop}, []string{"✗ x-1 a bead: stopped at its cost cap", "✓ #20 a bead · merged"}},
	} {
		if got := boardRows(progress{Done: c.done}, now); !slices.Equal(got, c.want) {
			t.Errorf("board rows of %+v: %q, want %q", c.done, got, c.want)
		}
	}

	t.Setenv("XDG_STATE_HOME", t.TempDir())
	x, _ := filepath.EvalSymlinks(t.TempDir())
	must(t, exec.Command("git", "init", "-q", x).Run())
	t.Chdir(x)
	var out strings.Builder
	must(t, Status{Sweep: true}.run(t.Context(), &out))
	if out.String() != "sweep: none running\n" {
		t.Errorf("with no sweep: %q", out.String())
	}
	running := newProgress(t.Context())
	out.Reset()
	must(t, Status{Sweep: true}.run(t.Context(), &out))
	// ps says the test has run 0s in its first second, and the header then leaves its time out.
	if head := "▌ sweep · " + filepath.Base(x); !strings.HasPrefix(out.String(), head) || !strings.Contains(out.String(), " · last output 0m ago\n") {
		t.Errorf("a running sweep's board starts %q, want %q and its last output", out.String(), head)
	}
	// The pulse is read from what the process wrote, not from what it says:
	// a status file untouched for 40 minutes (go test's stdout is a pipe) warns.
	old := time.Now().Add(-40 * time.Minute)
	must(t, os.Chtimes(sweepStatus(running.Common), old, old))
	out.Reset()
	must(t, Status{Sweep: true}.run(t.Context(), &out))
	if head := "▲ sweep · " + filepath.Base(x); !strings.HasPrefix(out.String(), head) || !strings.Contains(out.String(), " · last output 40m ago\n") {
		t.Errorf("a quiet sweep's board starts %q, want %q and its last output 40m ago", out.String(), head)
	}
	for _, c := range []struct {
		ran, quiet time.Duration
		want       string
	}{
		{64 * time.Minute, 3 * time.Minute, "▌ sweep · mnemd · 1h04m · last output 3m ago"},
		{64 * time.Minute, quietAfter - time.Second, "▌ sweep · mnemd · 1h04m · last output 29m ago"},
		{64 * time.Minute, 42 * time.Minute, "▲ sweep · mnemd · 1h04m · last output 42m ago"},
		{0, -1, "▌ sweep · mnemd"},
	} {
		if got := boardHead("mnemd", c.ran, c.quiet); got != c.want {
			t.Errorf("boardHead(%v, %v) = %q, want %q", c.ran, c.quiet, got, c.want)
		}
	}
	running.end("time's up")
	out.Reset()
	must(t, Status{Sweep: true}.run(t.Context(), &out))
	if out.String() != "sweep: none running\n" {
		t.Errorf("after the sweep ended: %q", out.String())
	}
}

// A builder spends in its own goroutine while the sweep's loop writes the
// beads it tried: spend must not read Tried, or Go aborts the sweep.
func TestSpendBesideTried(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	x, _ := filepath.EvalSymlinks(t.TempDir())
	must(t, exec.Command("git", "init", "-q", x).Run())
	t.Chdir(x)
	p := newProgress(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 300 {
			p.spend(0.01)
		}
	}()
	for i := range 300 {
		p.Tried[strconv.Itoa(i)] = true
		delete(p.Tried, strconv.Itoa(i-1))
	}
	<-done
}

// Sweeps in different processes share one --total-spent file, and each
// has its own mutex: no builder's cost may be lost (sdlc-ism0.4).
func TestSpendSharedLedger(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	ledger := filepath.Join(t.TempDir(), "spent")
	var wg sync.WaitGroup
	for range 2 {
		p := &progress{ledger: ledger, mu: &sync.Mutex{}}
		for range 200 {
			wg.Go(func() { p.spend(0.01) })
		}
	}
	wg.Wait()
	if got := strconv.FormatFloat(readSpent(ledger), 'f', 2, 64); got != "4.00" {
		t.Errorf("the shared file reads %s, want 4.00", got)
	}
}

// A merge starts the sweep's limit again, whole even where a wait for
// another sweep or a hand-on left less of it; one after the end does not
// revive it, and none moves it past --within (sdlc-l9ng). The clock is a
// fake one: the loop that reads it is
// TestScenarioSweepTimeLimitIsTimeWithoutAMerge's.
func TestProgressClock(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	const h, m = time.Hour, time.Minute
	for name, tt := range map[string]struct {
		first, within time.Duration   // what is left of the 2h -t, and --within
		merges        []time.Duration // when a PR merged
		end           time.Duration
		said          string
	}{
		"nothing merged":              {2 * h, 0, nil, 2 * h, ", nothing merged in 2h0m0s"},
		"a merge starts it again":     {2 * h, 0, []time.Duration{h, 170 * m}, 290 * m, ", nothing merged in 2h0m0s"},
		"whole after a wait":          {h, 0, []time.Duration{30 * m}, 150 * m, ", nothing merged in 2h0m0s"},
		"a merge too late":            {2 * h, 0, []time.Duration{121 * m}, 2 * h, ", nothing merged in 2h0m0s"},
		"--within caps every merge":   {2 * h, 3 * h, []time.Duration{h, 170 * m}, 3 * h, ", its --within limit reached"},
		"--within shorter than -t":    {2 * h, 25 * m, []time.Duration{20 * m}, 25 * m, ", its --within limit reached"},
		"-t ends before its --within": {2 * h, 3 * h, nil, 2 * h, ", nothing merged in 2h0m0s"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p, began, most := &progress{Common: "clock"}, time.Now(), time.Time{}
				if tt.within > 0 {
					most = began.Add(tt.within)
				}
				p.timed(began.Add(tt.first), 2*h, most)
				var handedOn progress // reads it before any PR or bead is done
				if err := readJSON(sweepStatus(p.Common), &handedOn); err != nil || handedOn.Limit != 2*h {
					t.Errorf("a hand-on reads a limit of %s, %v; want 2h", handedOn.Limit, err)
				}
				for _, at := range tt.merges {
					time.Sleep(time.Until(began.Add(at)))
					p.done(item{Kind: "pr", ID: "1", Outcome: outcomeMerged})
				}
				if got := p.endsAt(time.Time{}).Sub(began); got != tt.end || p.passed() != tt.said {
					t.Errorf("it ends after %s%s; want %s%s", got, p.passed(), tt.end, tt.said)
				}
			})
		})
	}
}
