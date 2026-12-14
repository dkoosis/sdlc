package main

import (
	"os"
	"strconv"
	"strings"
	"testing"
)

// TestLeadBench scores builder setups on fake cases of the work repo (R80),
// the hours the rebuilds took over beads passed, lower being better: a
// setup whose builds take three seconds longer scores worse than one that
// passes at once, so the bench tells a slow state from a fast one. A
// rebuild whose merged tests fail still counts its time, and with passes
// under half it prints not read. Its cases are its own, under the state
// folder, and BENCH_PATHS names them and both files of its scorer.
func TestLeadBench(t *testing.T) {
	w := costWorld(t)
	base := w.git("rev-parse", "HEAD")
	writeBenchCases(w, "lead", false, base, "work-1", "work-2", "work-3", "work-4")
	writeBenchCases(w, "lead", true, base, "held-1", "held-2", "held-3", "held-4")
	charge := `echo '{"type":"result","result":"done","total_cost_usd":0.50}'`
	score := func(setup string, env ...string) float64 {
		t.Helper()
		out, code := benchCmd(w, "lead-bench", append([]string{"STATE=" + setup, "BENCH_SPENT=" + w.dir + "/spent"}, env...)...)
		v, err := strconv.ParseFloat(finalLine(out), 64)
		if code != 0 || err != nil || !strings.Contains(out, "lead bench: 4 cases, 4 passed, 0 skipped;") {
			t.Fatalf("setup %s: exit %d\n%s", setup, code, out)
		}
		return v
	}
	fast := score(costSetup(w, "fast", fixA+"\n"+charge))
	slow := score(costSetup(w, "slow", "sleep 3\n"+fixA+"\n"+charge))
	if slow-fast < 2.5/3600 { // each score is rounded to 0.0001 hours, 0.36s, so 3s a bead can read as 2.64s
		t.Errorf("a setup three seconds slower a bead scores %v hours, the fast one %v", slow, fast)
	}
	if held := score(costSetup(w, "heldfast", fixA+"\n"+charge), "HELD=1"); held >= slow {
		t.Errorf("HELD=1 on the fast setup scored %v, no better than the slow one's %v", held, slow)
	}
	if got := readSpent(w.dir + "/spent"); got != 6 { // three runs of four builds at $0.50 (R61)
		t.Errorf("BENCH_SPENT holds %v; want 6", got)
	}
	one := costSetup(w, "one", `case "$p" in *work-1*) `+fixA+`;; esac
`+charge)
	if out, code := benchCmd(w, "lead-bench", "STATE="+one); code != 1 || finalLine(out) != "not read: passes 1 of 4" || !strings.Contains(out, "case work-2: not passed: its merged PR's tests fail, 0.0") {
		t.Errorf("one of four passed: exit %d\n%s", code, out)
	}
	out, code := benchCmd(w, "lead-bench", "BENCH_PATHS=1")
	want := strings.Join([]string{w.dir + "/state/sdlc/bench/lead/cases", w.dir + "/state/sdlc/bench/lead/held", "cmd/sdlc/leadbench.go", "cmd/sdlc/costbench.go"}, "\n")
	if code != 0 || strings.TrimSpace(out) != want {
		t.Errorf("BENCH_PATHS=1 printed, exit %d:\n%s\nwant:\n%s", code, out, want)
	}
	if out, _ := benchCmd(w, "lead-bench", "HELD_PATH=1"); strings.TrimSpace(out) != w.dir+"/state/sdlc/bench/lead/held" {
		t.Errorf("HELD_PATH=1 printed %q", out)
	}
	if _, err := os.Stat(w.dir + "/state/sdlc/bench/lead/runs/work-2.log"); err != nil {
		t.Errorf("work-2's rebuild log is not under the lead bench's folder: %v", err)
	}
}
