package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// costClaude stands in for claude -p as a builder: it lists no plugins, and
// as a builder sources build in the folder --plugin-dir names, the setup,
// with the prompt in $p. Each build prints the result event narrate reads
// (its fields read from a real run, builder.go). A real builder cannot run
// here: each costs dollars, so the PR's real run is the check against it.
const costClaude = `case "$*" in plugin*--json) echo '[]'; exit;; plugin*) exit;; esac
p=$(cat)
while [ $# -gt 0 ]; do [ "$1" = --plugin-dir ] && d=$2; shift; done
. "$d/build"`

// fixA is a build that makes lib/a.go pass the case's test, and writes a
// TestA of its own in another file, which the merged test file would clash with.
const fixA = `printf 'package lib\n\nfunc A() int { return 1 }\n' > lib/a.go
printf 'package lib\n\nimport "testing"\n\nfunc TestA(t *testing.T) {}\n' > lib/mine_test.go
git add -A && git -c user.name=b -c user.email=b@b commit -qm fix
git checkout -qb mine; git push -q origin mine 2>/dev/null`

// costSetup is a builder setup in the world whose build is build: a folder
// --plugin-dir is given, as the real one is the setup's plugin.
func costSetup(w *world, name, build string) string {
	w.write("setups/"+name+"/build", build)
	return w.dir + "/setups/" + name
}

// costWorld is a world whose work repo holds lib/a.go, whose A returns 0, at
// the commit the cases name, and whose claude is costClaude.
func costWorld(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.script("claude", costClaude)
	w.write("work/go.mod", "module work\n\ngo 1.22\n")
	w.write("work/lib/a.go", "package lib\n\nfunc A() int { return 0 }\n")
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "lib")
	must(t, os.MkdirAll(w.dir+"/tmp", 0o755))
	return w
}

// writeCostCases writes a case for each bead id into the world's cases
// folder, or held with held, on base, checked by TestA in lib/a_test.go.
func writeCostCases(w *world, held bool, base string, ids ...string) {
	writeBenchCases(w, "cost", held, base, ids...)
}

// writeBenchCases is writeCostCases for the rebuild bench named bench.
func writeBenchCases(w *world, bench string, held bool, base string, ids ...string) {
	dir := "state/sdlc/bench/" + bench + "/cases"
	if held {
		dir = "state/sdlc/bench/" + bench + "/held"
	}
	for i, id := range ids {
		data, err := json.Marshal(costCase{Repo: w.work, Bead: id, Title: "A returns 1", Body: "## Goal\n\nA returns 1.", PR: i + 1, At: time.Now().Add(-time.Duration(i) * time.Hour), Base: base,
			Tests:  map[string]string{"lib/a_test.go": "package lib\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestA(t *testing.T) {\n\tif A() != 1 || os.Getenv(\"HELD\") != \"\" {\n\t\tt.Fatal(A())\n\t}\n}\n"},
			Checks: []string{"TestA"}})
		must(w.t, err)
		w.write(dir+"/"+id+".json", string(data))
	}
}

// costRun runs sdlc cost-bench in the work repo with env, a "--" entry
// being a flag, and is what it printed and its exit code.
func costRun(w *world, env ...string) (string, int) {
	return benchCmd(w, "cost-bench", env...)
}

// benchCmd is costRun for the bench command name.
func benchCmd(w *world, name string, env ...string) (string, int) {
	args := []string{name}
	env = slices.DeleteFunc(slices.Clone(env), func(e string) bool {
		if strings.HasPrefix(e, "--") {
			args = append(args, e)
			return true
		}
		return false
	})
	cmd := reaped(w.t, exec.Command(sdlcBin, args...))
	cmd.Dir, cmd.Env = w.work, append(slices.Clone(w.env), append([]string{"TMPDIR=" + w.dir + "/tmp"}, env...)...)
	out, _ := cmd.CombinedOutput()
	return string(out), cmd.ProcessState.ExitCode()
}

// TestCostBench scores builder setups on fake cases of the work repo (R73),
// dollars over beads passed, lower being better: four open cases and four
// held back, whose builds the fake charges $1.00, so the worktree and
// HELD=1 print different numbers. A rebuild whose merged tests fail is not
// passed and its dollars count; a setup passing under half prints not read
// with the count. Each scratch copy is removed, and the work repo gains no
// branch, the gh fake no PR. The cases live under the state folder.
func TestCostBench(t *testing.T) {
	w := costWorld(t)
	base := w.git("rev-parse", "HEAD")
	writeCostCases(w, false, base, "work-1", "work-2", "work-3", "work-4")
	writeCostCases(w, true, base, "held-1", "held-2", "held-3", "held-4")
	charge := `case "$p" in *held-*) c=1.00;; *) c=0.50;; esac
echo "{\"type\":\"result\",\"result\":\"done\",\"total_cost_usd\":$c}"`
	good := costSetup(w, "good", fixA+"\n"+charge)
	branches := w.git("branch", "-a")
	if out, code := costRun(w, "STATE="+good, "BENCH_SPENT="+w.dir+"/spent"); code != 0 || finalLine(out) != "0.50" || !strings.Contains(out, "cost bench: 4 cases, 4 passed, 0 skipped; $2.00 spent") {
		t.Errorf("a setup passing each case at $0.50: exit %d\n%s", code, out)
	}
	if got := readSpent(w.dir + "/spent"); got != 2 { // the bench tells health what its builders cost (R61)
		t.Errorf("BENCH_SPENT holds %v after four builds at $0.50; want 2", got)
	}
	if out, code := costRun(w, "STATE="+good, "HELD=1"); code != 0 || finalLine(out) != "1.00" {
		t.Errorf("HELD=1, $1.00 a case: exit %d\n%s", code, out)
	}
	// the builder is told the time the bench stops it at, BENCH_LIMIT less a
	// minute, not the 45 minutes a rebuild has unbounded (sdlc-sxwz.5)
	told := costSetup(w, "told", "echo \"$p\"\n"+fixA+"\n"+charge)
	if out, code := costRun(w, "STATE="+told, "BENCH_LIMIT=10m"); code != 0 {
		t.Errorf("BENCH_LIMIT=10m: exit %d\n%s", code, out)
	}
	if log, _ := os.ReadFile(w.dir + "/state/sdlc/bench/cost/runs/work-1.log"); !strings.Contains(string(log), "stops at 9 minutes") {
		t.Errorf("BENCH_LIMIT=10m, yet work-1's builder was not told it stops at 9 minutes:\n%s", log)
	}
	// it passes beads 1 and 2 only; the two that fail still cost
	half := costSetup(w, "half", `case "$p" in *work-[12]*) `+fixA+`;; esac
`+charge)
	if out, code := costRun(w, "STATE="+half); code != 0 || finalLine(out) != "1.00" || !strings.Contains(out, "case work-3: not passed: its merged PR's tests fail, $0.50") {
		t.Errorf("two of four passed, $2.00 spent: exit %d\n%s", code, out)
	}
	// a failed case's log ends with its go test output, to read why
	if log, _ := os.ReadFile(w.dir + "/state/sdlc/bench/cost/runs/work-3.log"); !strings.HasSuffix(strings.TrimSpace(string(log)), "FAIL") || !strings.Contains(string(log), "--- FAIL: TestA") {
		t.Errorf("work-3's log does not end with its go test output:\n%s", log)
	}
	one := costSetup(w, "one", `case "$p" in *work-1*) `+fixA+`;; esac
`+charge)
	if out, code := costRun(w, "STATE="+one); code != 1 || finalLine(out) != "not read: passes 1 of 4" || !strings.Contains(out, "$2.00 spent") {
		t.Errorf("one of four passed: exit %d\n%s", code, out)
	}
	if left, _ := os.ReadDir(w.dir + "/tmp"); len(left) != 0 {
		t.Errorf("scratch copies left: %v", left)
	}
	if after := w.git("branch", "-a"); after != branches {
		t.Errorf("the work repo's branches were %q, and are %q", branches, after)
	}
	if log, _ := os.ReadFile(w.dir + "/gh.log"); strings.Contains(string(log), "pr create") {
		t.Errorf("a PR was opened:\n%s", log)
	}
	// --add that finds too few beads to qualify keeps the set it would replace
	w.script("gh", `echo '[]'`)
	if out, code := costRun(w, "--add"); code != 1 || !strings.Contains(out, "so the set is kept") {
		t.Errorf("--add with nothing qualifying: exit %d\n%s", code, out)
	}
	if kept, _ := os.ReadDir(w.dir + "/state/sdlc/bench/cost/held"); len(kept) != 4 {
		t.Errorf("--add with nothing qualifying left %d held cases, want the 4", len(kept))
	}
	for _, v := range []string{"CASES_PATH=1", "HELD_PATH=1"} {
		out, code := costRun(w, v)
		p := strings.TrimSpace(out)
		if code != 0 || !filepath.IsAbs(p) || !strings.HasPrefix(p, w.dir+"/state/sdlc/bench/cost/") {
			t.Errorf("%s printed %q, exit %d; want a path under the state folder, outside the repo", v, p, code)
		}
	}
}

// TestCostBenchFailsSafe: a case whose parent commit is gone, a builder that
// hits its cap and a set of under four cases each show the case skipped and
// counted, and not read with the reason.
func TestCostBenchFailsSafe(t *testing.T) {
	charge := `echo '{"type":"result","result":"done","total_cost_usd":0.50}'`
	for _, tc := range []struct {
		name, build, want, line string
		cases                   func(w *world, base string)
		env                     []string
	}{
		{"parent gone", fixA + "\n" + charge, "not read: passes 1 of 4", "case work-2: skipped: its parent commit is gone",
			func(w *world, base string) {
				writeCostCases(w, false, base, "work-1")
				writeCostCases(w, false, strings.Repeat("0", 40), "work-2", "work-3", "work-4")
			}, nil},
		{"cap", `echo '{"type":"result","subtype":"error_max_budget_usd","is_error":true,"total_cost_usd":5.02}'; exit 1`, "not read: passes 0 of 4", "case work-1: skipped: its builder stopped before it finished, at its cap or its time",
			func(w *world, base string) { writeCostCases(w, false, base, "work-1", "work-2", "work-3", "work-4") }, nil},
		{"under four", fixA + "\n" + charge, "not read: 3 cases, and a score needs 4", "cost bench: 3 cases, 2 passed, 1 skipped",
			func(w *world, base string) {
				writeCostCases(w, false, base, "work-1", "work-2")
				w.write("state/sdlc/bench/cost/cases/torn.json", "{")
			}, nil},
		{"limit", "sleep 20", "not read: passes 0 of 4", "case work-1: skipped: its builder stopped before it finished, at its cap or its time",
			func(w *world, base string) { writeCostCases(w, false, base, "work-1", "work-2", "work-3", "work-4") }, []string{"BENCH_LIMIT=3s"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := costWorld(t)
			tc.cases(w, w.git("rev-parse", "HEAD"))
			start := time.Now()
			out, code := costRun(w, append([]string{"STATE=" + costSetup(w, "s", tc.build)}, tc.env...)...)
			if tc.name == "limit" && time.Since(start) > 10*time.Second {
				t.Errorf("BENCH_LIMIT=3s, yet it ran %v", time.Since(start).Round(time.Second))
			}
			if code != 1 || finalLine(out) != tc.want || !strings.Contains(out, tc.line) {
				t.Errorf("exit %d; want %q and %q:\n%s", code, tc.want, tc.line, out)
			}
			if tc.name == "cap" && !strings.Contains(out, fmt.Sprintf("$%.2f spent", 4*5.02)) {
				t.Errorf("a capped builder's dollars do not count:\n%s", out)
			}
		})
	}
}

// TestCostBenchAdd: --add run from a worktree of the repo records the main
// checkout as each case's repo, since a worktree is removed once its branch
// ships, and makes no case of a merged PR whose tests call a function it
// added, which no build can pass (R73).
func TestCostBenchAdd(t *testing.T) {
	w := costWorld(t)
	var prs []string
	add := func(n int, id string, files map[string]string) {
		for f, body := range files {
			w.write("work/"+f, body)
		}
		w.git("add", "-A")
		w.git("commit", "-q", "-m", id)
		prs = append(prs, fmt.Sprintf(`{"number":%d,"body":"Closes: %s\n","mergedAt":"2026-11-%02dT00:00:00Z","additions":9,"deletions":0,"mergeCommit":{"oid":"%s"},"files":[{"path":"lib/t%d_test.go","additions":9}]}`,
			n, id, n, w.git("rev-parse", "HEAD"), n))
	}
	test := func(n int, call string) string {
		return fmt.Sprintf("package lib\n\nimport \"testing\"\n\nfunc Test%d(t *testing.T) {\n\tif %s() != 1 {\n\t\tt.Fatal()\n\t}\n}\n", n, call)
	}
	halves := map[bool]int{}
	n := 0
	for halves[false] < costCases || halves[true] < costCases {
		id := w.bd("create", fmt.Sprintf("Bead %d", n), "--silent")
		w.bd("close", id)
		if halves[heldBead(id)] == costCases {
			continue
		}
		halves[heldBead(id)]++
		n++
		add(n, id, map[string]string{fmt.Sprintf("lib/t%d_test.go", n): test(n, "A")})
	}
	// the newest PR's test calls B, which the same PR added
	bad := w.bd("create", "B returns 1", "--silent")
	w.bd("close", bad)
	n++
	add(n, bad, map[string]string{"lib/b.go": "package lib\n\nfunc B() int { return 1 }\n", fmt.Sprintf("lib/t%d_test.go", n): test(n, "B")})
	w.write("gh/pr-list-merged", "["+strings.Join(prs, ",")+"]")
	w.git("worktree", "add", "-q", w.dir+"/wt")
	cmd := reaped(t, exec.Command(sdlcBin, "cost-bench", "--add"))
	cmd.Dir, cmd.Env = w.dir+"/wt", append(slices.Clone(w.env), "TMPDIR="+w.dir+"/tmp")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "cost bench: 8 cases, 4 of them held back") {
		t.Fatalf("--add from a worktree: %v\n%s", err, out)
	}
	files, _ := filepath.Glob(w.dir + "/state/sdlc/bench/cost/*/*.json")
	if len(files) != 2*costCases {
		t.Errorf("--add wrote %d case files, want %d", len(files), 2*costCases)
	}
	for _, f := range files {
		var c costCase
		must(t, readJSON(f, &c))
		if c.Repo != w.work {
			t.Errorf("case %s's repo is %q, want the main checkout %q", c.Bead, c.Repo, w.work)
		}
		if c.Bead == bad {
			t.Errorf("PR of %s, whose test calls a function absent at its parent, was made a case", bad)
		}
	}
}

// The cost bench's builder is told the sweep's prompt but for step 1 and
// the ship step: it works in a scratch copy, starts nothing and ships
// nothing; the limits it is told are its own (sdlc-ho10).
func TestCostPrompt(t *testing.T) {
	c := costCase{Bead: "e.7", Title: "t", Body: "the bead's body"}
	p := costPrompt(c, costWait)
	for _, gone := range []string{"sdlc start e.7", "sdlc ship --commit", shipStep("e.7"), faultStep("e.7")} {
		if strings.Contains(p, gone) {
			t.Errorf("the prompt still holds %q:\n%s", gone, p)
		}
	}
	for _, want := range []string{"\n1. ", "the bead's body", "\n2. ", "\n3. ", "\n4. ", limitsPrompt(costWait.Minutes(), builderDollars)} {
		if !strings.Contains(p, want) {
			t.Errorf("the prompt lacks %q:\n%s", want, p)
		}
	}
}
