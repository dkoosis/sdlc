package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// CostBench is the cost measure's test bench (R73): closed
// beads of sdlc's own repo rebuilt, each in a scratch copy at its PR's
// parent, by a builder started with the skills and hooks of the setup in the
// folder STATE names, else this one. Its score is the dollars spent over the
// beads whose merged PR's tests pass on the rebuild, lower being better.
type CostBench struct {
	Add bool `help:"Rebuild the set from the newest closed beads of the repo it runs in, sdlc's own, so no case holds a client's name, whose merged PR added a test and changed under 300 lines: four open and four held back, by a hash of the bead's id; score nothing."`
}

// costCases is how many cases each half of the set holds: a score is four
// builds, each up to builderDollars.
const costCases = 4

// caseLines is the most lines a case's PR may change.
const caseLines = 300

// costWait is the longest one rebuild may take, its builder and the tests.
var costWait = 45 * time.Minute

// costCase is one closed bead: the repo at its PR's parent, the bead as
// written, and its merged PR's test files and the tests in them, the check.
type costCase struct {
	Repo   string            `json:"repo"` // the repo's main checkout, which the rebuild clones
	Bead   string            `json:"bead"`
	Title  string            `json:"title"`
	Body   string            `json:"body"` // the bead's description and acceptance criteria
	PR     int               `json:"pr"`
	At     time.Time         `json:"at"`   // when the PR merged; --add keeps the newest
	Base   string            `json:"base"` // the PR's parent commit
	Tests  map[string]string `json:"tests"`
	Checks []string          `json:"checks"` // the Test functions in Tests
}

// rebuildBench is a test bench that scores a builder setup by rebuilding
// closed beads (rebuild): the cost bench, by the dollars each rebuild
// spent, and the lead time bench, by the time each took. Each keeps its own
// cases under the state folder, in a folder by its name.
type rebuildBench struct {
	name   string                // its folder under bench/, and how its lines name it
	source string                // the file of its own command, which BENCH_PATHS names
	value  func(rebuilt) float64 // what a rebuild adds to the score, passed or not
	say    func(float64) string  // a value as its lines print it
	digits int                   // the score's decimals
}

var costBench = rebuildBench{name: "cost", source: "cmd/sdlc/costbench.go", digits: 2,
	value: func(r rebuilt) float64 { return r.dollars },
	say:   func(v float64) string { return fmt.Sprintf("$%.2f", v) }}

func (k rebuildBench) dir(sub string) string { return filepath.Join(stateDir(), "bench", k.name, sub) }

// heldBead says whether bead id's case is held back from builders: by a hash
// of its id, so a bead's half never changes.
func heldBead(id string) bool {
	h := fnv.New32a()
	_, _ = h.Write([]byte(id))
	return h.Sum32()%2 == 0
}

// run is a rebuild bench's command: the paths it is asked for, --add with
// add, else the score of the setup STATE names.
func (k rebuildBench) run(ctx context.Context, out io.Writer, add bool) int {
	switch {
	case os.Getenv("CASES_PATH") != "":
		return exitOf(write(out, k.dir("cases")+"\n"))
	case os.Getenv("HELD_PATH") != "":
		return exitOf(write(out, k.dir("held")+"\n"))
	case os.Getenv("BENCH_PATHS") != "":
		// the rebuild and its scorer live in costbench.go, whichever bench this is
		paths := slices.Compact([]string{k.dir("cases"), k.dir("held"), k.source, costBench.source})
		return exitOf(write(out, strings.Join(paths, "\n")+"\n"))
	case add:
		// the main checkout, which outlives the worktree --add may run in
		common, err := commonDir(ctx)
		if err != nil {
			_ = write(out, k.name+" bench: "+err.Error()+"\n")
			return 1
		}
		said, err := k.addCases(ctx, realDir(filepath.Dir(common)))
		if err != nil {
			_ = write(out, k.name+" bench: "+err.Error()+"\n")
			return 1
		}
		return exitOf(write(out, said))
	}
	setup, dir, limit := benchInputs(k.dir("cases"), k.dir("held"))
	// every rebuild ends before its caller's BENCH_LIMIT kills the bench unscored
	end, cancel := context.WithTimeout(ctx, limit-min(time.Minute, limit/10))
	defer cancel()
	spent := &spentFile{path: os.Getenv("BENCH_SPENT")}
	for _, v := range []string{"HELD", "STATE", "BENCH_LIMIT", "BENCH_SPENT"} {
		_ = os.Unsetenv(v) // the bench's own, not the builder's or the case's tests'
	}
	said, ok := k.score(end, dir, setup, spent)
	if write(out, said) != nil || !ok {
		return 1
	}
	return 0
}

// rebuilt is what one rebuild did: whether the merged PR's tests passed on
// it, what its builder cost, how long it took from its clone to its tests'
// end, and why it was skipped.
type rebuilt struct {
	passed  bool
	dollars float64
	took    time.Duration
	skipped string
}

// score rebuilds the cases in dir under the setup and is a line for each
// case, a summary and the score, the last line, alone: the bench's value
// summed over every rebuild, over beads passed. With fewer than four cases, or passes under half of them, it is
// "not read:" and the reason in place of a score, and false. Each rebuild's
// dollars are added to spent as it ends, for its caller's count (R61).
func (k rebuildBench) score(ctx context.Context, dir, setup string, spent *spentFile) (string, bool) {
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	var cases []costCase
	var unread []string
	for _, f := range files {
		var c costCase
		if readJSON(f, &c) != nil || c.Repo == "" || c.Base == "" || len(c.Checks) == 0 {
			unread = append(unread, strings.TrimSuffix(filepath.Base(f), ".json"))
			continue
		}
		cases = append(cases, c)
	}
	slices.SortFunc(cases, func(a, b costCase) int { return cmp.Or(b.At.Compare(a.At), strings.Compare(a.Bead, b.Bead)) })
	cases = cases[:min(len(cases), costCases)]
	rs := make([]rebuilt, len(cases))
	_ = inParallel(len(cases), func(i int) error {
		began := time.Now()
		rs[i] = rebuild(ctx, cases[i], setup, k.dir("runs"))
		rs[i].took = time.Since(began)
		spent.add(rs[i].dollars)
		return nil
	})
	var b strings.Builder
	for _, u := range unread {
		fmt.Fprintf(&b, "case %s: skipped: it cannot be read\n", u)
	}
	passed, skipped, sum := 0, len(unread), 0.0
	for i, r := range rs {
		v := k.value(r)
		sum += v // a failed or stopped rebuild was still paid for, and took its time
		switch {
		case r.skipped != "":
			skipped++
			fmt.Fprintf(&b, "case %s: skipped: %s, %s\n", cases[i].Bead, r.skipped, k.say(v))
		case r.passed:
			passed++
			fmt.Fprintf(&b, "case %s: passed, %s\n", cases[i].Bead, k.say(v))
		default:
			fmt.Fprintf(&b, "case %s: not passed: its merged PR's tests fail, %s\n", cases[i].Bead, k.say(v))
		}
	}
	n := len(cases) + len(unread)
	fmt.Fprintf(&b, "%s bench: %d cases, %d passed, %d skipped; %s spent\n", k.name, n, passed, skipped, k.say(sum))
	switch {
	case n < costCases:
		fmt.Fprintf(&b, "not read: %d cases, and a score needs %d\n", n, costCases)
		return b.String(), false
	case 2*passed < n:
		fmt.Fprintf(&b, "not read: passes %d of %d\n", passed, n)
		return b.String(), false
	}
	b.WriteString(strconv.FormatFloat(sum/float64(passed), 'f', k.digits, 64) + "\n")
	return b.String(), true
}

// rebuild builds c's bead in a scratch clone of its repo at its base, with
// no remote, so nothing it does can push or open a PR, by a builder started
// as the sweep starts one but with the setup's skills and hooks and its
// bin first on PATH, under one builder's cap. Then the merged PR's tests
// are put in and run. The clone is removed; the build's log is kept in runs,
// under the state folder, to read why a rebuild failed.
func rebuild(ctx context.Context, c costCase, setup, runs string) rebuilt {
	tmp, err := os.MkdirTemp("", "cost-case-")
	if err != nil {
		return rebuilt{skipped: err.Error()}
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	tree := filepath.Join(tmp, "tree")
	if _, err := command(ctx, "git", "clone", "-q", "--no-checkout", c.Repo, tree); err != nil {
		return rebuilt{skipped: "its repo cannot be cloned"}
	}
	if _, err := commandIn(ctx, tree, "git", "checkout", "-q", "--detach", c.Base); err != nil {
		return rebuilt{skipped: "its parent commit is gone"}
	}
	if _, err := commandIn(ctx, tree, "git", "remote", "remove", "origin"); err != nil {
		return rebuilt{skipped: "its clone's remote cannot be removed"}
	}
	settings, err := sdlcOnly(ctx)
	if err != nil {
		return rebuilt{skipped: "the plugin list cannot be read: " + oneLine(err.Error())}
	}
	// the builder is told the time it really has: costWait, or less when the
	// bench's own deadline comes first (sdlc-sxwz.5)
	wait := costWait
	if end, ok := ctx.Deadline(); ok {
		wait = min(wait, time.Until(end))
	}
	run, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	argv := claudeArgv(settings, reviewDefault, builderDollars, append(slices.Clone(bypass), "--plugin-dir", setup)...)
	// the setup's bin/sdlc is the one the builder runs
	argv = slices.Concat([]string{"env", "PATH=" + filepath.Join(setup, "bin") + ":" + os.Getenv("PATH")}, argv)
	r, err := runLogged(run, tree, filepath.Join(runs, c.Bead+".log"), argv, costPrompt(c, wait), io.Discard, nil)
	if err == nil {
		err = r.err
	}
	if err != nil {
		return rebuilt{dollars: r.cost, skipped: "its builder stopped before it finished, at its cap or its time: " + oneLine(err.Error())}
	}
	// the builder's own test files go, so the merged ones alone are the check
	if _, err := commandIn(run, tree, "git", "add", "-A"); err != nil {
		return rebuilt{dollars: r.cost, skipped: "its tree cannot be read: " + oneLine(err.Error())}
	}
	for filter, undo := range map[string][]string{"A": {"rm", "-q", "--cached", "-f"}, "MD": {"checkout", c.Base, "--"}} {
		mine, err := commandIn(run, tree, "git", "diff", "--cached", "--name-only", "--diff-filter="+filter, c.Base, "--", "*_test.go")
		if err != nil {
			return rebuilt{dollars: r.cost, skipped: "its tree cannot be read: " + oneLine(err.Error())}
		}
		for f := range strings.FieldsSeq(mine) {
			if _, err := commandIn(run, tree, "git", append(undo, f)...); err != nil {
				return rebuilt{dollars: r.cost, skipped: "its builder's test " + f + " cannot be undone"}
			}
			if filter == "A" {
				_ = os.Remove(filepath.Join(tree, f))
			}
		}
	}
	dirs, err := putTests(tree, c.Tests)
	if err != nil {
		return rebuilt{dollars: r.cost, skipped: err.Error()}
	}
	// the tests' output ends the log, so a case that fails says why
	cmd := exec.CommandContext(run, "go", slices.Concat([]string{"test", "-count=1", "-run", "^(" + strings.Join(c.Checks, "|") + ")$"}, dirs)...) // #nosec G204 -- go, with argv never given to a shell
	cmd.Dir, cmd.WaitDelay = tree, time.Second
	said, err := cmd.CombinedOutput()
	if f, ferr := os.OpenFile(filepath.Join(runs, c.Bead+".log"), os.O_APPEND|os.O_WRONLY, 0o600); ferr == nil {
		_, _ = f.Write(append([]byte("\n"), said...))
		_ = f.Close()
	}
	return rebuilt{passed: err == nil, dollars: r.cost}
}

// putTests writes tests, a merged PR's test files by path, into tree, and is
// the folders they are in, as go test names them.
func putTests(tree string, tests map[string]string) ([]string, error) {
	dirs := map[string]bool{}
	for path, body := range tests {
		if !filepath.IsLocal(path) {
			return nil, errors.New("a test file's path leaves the repo: " + path)
		}
		_ = os.MkdirAll(filepath.Join(tree, filepath.Dir(path)), 0o755)
		if err := os.WriteFile(filepath.Join(tree, path), []byte(body), 0o600); err != nil {
			return nil, err
		}
		dirs["./"+filepath.Dir(path)] = true
	}
	return slices.Sorted(maps.Keys(dirs)), nil
}

// compilesAtParent says whether c's merged tests compile in the repo at dir
// at c's parent. Tests that call what their PR added do not, and no build
// can pass them, so such a PR makes no case.
func compilesAtParent(ctx context.Context, dir string, c costCase) bool {
	tmp, err := os.MkdirTemp("", "cost-add-")
	if err != nil {
		return false
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	tree := filepath.Join(tmp, "tree")
	if _, err := commandIn(ctx, dir, "git", "archive", "-o", filepath.Join(tmp, "parent.tar"), c.Base); err != nil {
		return false
	}
	if err := os.Mkdir(tree, 0o755); err != nil {
		return false
	}
	if _, err := commandIn(ctx, tree, "tar", "-xf", filepath.Join(tmp, "parent.tar")); err != nil {
		return false
	}
	dirs, err := putTests(tree, c.Tests)
	if err != nil {
		return false
	}
	_, err = commandIn(ctx, tree, "go", append([]string{"test", "-count=1", "-run", "^$"}, dirs...)...)
	return err == nil
}

// costPrompt is the sweep's builder prompt for c's bead, rebuilt in a
// scratch copy that is thrown away: the bead is closed, so it is not
// started, and the work is committed here and shipped nowhere. wait is the
// time the bench stops the builder at, which its limits name.
func costPrompt(c costCase, wait time.Duration) string {
	b := bead{ID: c.Bead, Title: c.Title}
	p := buildPrompt(b, "", "", limitsPrompt(wait.Minutes(), builderDollars))
	p = strings.Replace(p, "1. Start it: sdlc start "+c.Bead+". It prints the bead, claims it and makes its branch from origin/main in the worktree whose path it prints; work there.\n",
		"1. This folder is a scratch copy of the repo where the bead was built, at the commit before its PR. Work here, on this detached checkout; do not run sdlc start, make no branch or worktree, and run no bd command: the bead is closed, and its record is not yours to change. The bead:\n"+c.Body+"\n", 1)
	p = strings.Replace(p, faultStep(c.Bead), "If a tool or the environment fails you (a missing file, a credential that fails, a tool that fails without saying so), do what you can without it, and say what failed and what you tried in your last message.\n", 1)
	return strings.Replace(p, shipStep(c.Bead),
		"3. Stop before sdlc ship: commit the work here, and push nothing and open no PR. This copy is a test bench case, scored on the bead's merged tests and then thrown away.\n", 1)
}

// mergedCase is what --add reads of a merged PR.
type mergedCase struct {
	Number      int       `json:"number"`
	Body        string    `json:"body"`
	MergedAt    time.Time `json:"mergedAt"`
	Additions   int       `json:"additions"`
	Deletions   int       `json:"deletions"`
	MergeCommit struct {
		Oid string `json:"oid"`
	} `json:"mergeCommit"`
	Files []struct {
		Path      string `json:"path"`
		Additions int    `json:"additions"`
	} `json:"files"`
}

// touchedTest finds a Go test a diff added or changed: a line adding its
// func, or a hunk inside it, which git's header names.
var touchedTest = regexp.MustCompile(`(?m)^(?:\+|@@ .* @@ )func (Test\w+)\(`)

// addCases rebuilds the bench's set from the newest closed beads of the repo
// this runs in, at dir, whose merged PR added a test and changed under caseLines lines:
// costCases in each half, by heldBead; it removes the cases they replace.
func (k rebuildBench) addCases(ctx context.Context, dir string) (string, error) {
	var prs []mergedCase
	gh, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	if err := ghJSON(gh, &prs, "pr", "list", "--state", "merged", "--limit", "100", "--json", "number,body,mergedAt,additions,deletions,mergeCommit,files"); err != nil {
		return "", err
	}
	slices.SortFunc(prs, func(a, b mergedCase) int { return b.MergedAt.Compare(a.MergedAt) })
	sets := map[bool][]costCase{}
	for i := range prs {
		p := &prs[i]
		ids := closes(p.Body)
		if len(ids) != 1 || p.Additions+p.Deletions >= caseLines || p.MergeCommit.Oid == "" || len(sets[heldBead(ids[0])]) == costCases {
			continue
		}
		c := costCase{Repo: dir, Bead: ids[0], PR: p.Number, At: p.MergedAt, Base: p.MergeCommit.Oid + "^", Tests: map[string]string{}}
		for _, f := range p.Files {
			if !strings.HasSuffix(f.Path, "_test.go") || f.Additions == 0 {
				continue
			}
			body, err := commandIn(ctx, dir, "git", "show", p.MergeCommit.Oid+":"+f.Path)
			if err != nil {
				continue
			}
			diff, err := commandIn(ctx, dir, "git", "diff", "-U0", p.MergeCommit.Oid+"^", p.MergeCommit.Oid, "--", f.Path)
			if err != nil {
				continue
			}
			c.Tests[f.Path] = body
			for _, m := range touchedTest.FindAllStringSubmatch(diff, -1) {
				if !slices.Contains(c.Checks, m[1]) {
					c.Checks = append(c.Checks, m[1])
				}
			}
		}
		if len(c.Checks) == 0 {
			continue // its PR added no test
		}
		var bs []bead
		// a bead bd cannot read is skipped; with bd down, too few qualify and the set is kept
		if err := bdJSON(ctx, &bs, "-C", dir, "show", c.Bead); err != nil || len(bs) == 0 || bs[0].Status != "closed" {
			continue
		}
		if !compilesAtParent(ctx, dir, c) {
			continue
		}
		c.Title, c.Body = bs[0].Title, bs[0].Description+"\n\nAcceptance criteria:\n"+bs[0].Acceptance
		sets[heldBead(c.Bead)] = append(sets[heldBead(c.Bead)], c)
	}
	if len(sets[false]) < costCases || len(sets[true]) < costCases {
		return "", fmt.Errorf("%d open and %d held cases qualify, and a set needs %d of each, so the set is kept", len(sets[false]), len(sets[true]), costCases)
	}
	for held, to := range map[bool]string{false: k.dir("cases"), true: k.dir("held")} {
		if err := os.RemoveAll(to); err != nil { // the newest replace the set
			return "", err
		}
		if err := os.MkdirAll(to, 0o700); err != nil {
			return "", err
		}
		for i := range sets[held] {
			c := &sets[held][i]
			data, err := json.Marshal(c)
			if err != nil {
				return "", err
			}
			if err := os.WriteFile(filepath.Join(to, c.Bead+".json"), data, 0o600); err != nil {
				return "", err
			}
		}
	}
	return fmt.Sprintf("%s bench: %d cases, %d of them held back\n", k.name, len(sets[false])+len(sets[true]), len(sets[true])), nil
}

// sdlc cost-bench is one of the commands; its place orders --help.
var _ = addCommand(110, "cost-bench", "Score the builder setup in the folder STATE names, else this one, on the cost test bench: rebuild four closed beads, each in a scratch copy at its PR's parent, with the setup's skills and hooks, and print the dollars spent over the beads whose merged PR's tests pass, lower being better; HELD=1 scores the held-back four, CASES_PATH=1 and HELD_PATH=1 print where they live, --add swaps in the newest beads that qualify.", func() cmd { return &CostBench{} })

func (c CostBench) do(ctx context.Context, e env) int {
	return costBench.run(ctx, e.out, c.Add)
}

// spentFile is the file a caller names in BENCH_SPENT for one scoring run of a
// test bench; a bench that spends model dollars adds each cost to it as it
// is paid, so a run stopped at its limit has still said what it spent (R61).
type spentFile struct {
	mu   sync.Mutex
	path string // "" when the caller named none: nothing is kept
}

func (f *spentFile) add(dollars float64) {
	if f.path == "" || dollars <= 0 {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	_ = os.WriteFile(f.path, []byte(strconv.FormatFloat(readSpent(f.path)+dollars, 'f', -1, 64)), 0o600)
}
