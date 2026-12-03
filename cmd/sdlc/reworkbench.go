package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ReworkBench is the rework measure's test bench (R72): past PRs with a
// known escape, replayed through the review setup in the folder STATE names,
// else the one it runs in. Its score is the share of escapes its findings
// miss, plus 0.02 a finding beyond three a case: 1 less dk's score, so it
// falls as rework does, the direction health reads it in.
type ReworkBench struct {
	Add  bool   `help:"Add a case for each escape --outcomes finds in each repo under --root that runs sdlc, and that the set lacks; score nothing."`
	Root string `default:"~/Projects/dk" type:"path" help:"Where --add looks for repos: each folder under it with .beads and .git."`
}

// excessFinding is what each finding beyond three on a case adds to the
// score, so a review that flags everything does not win (dk's formula).
const excessFinding = 0.02

// benchCap is the most cases one score replays: each costs a review.
const benchCap = 30

// replayWait is the longest one replay's review may take.
var replayWait = reviewWait + time.Minute

// benchFloor is the fewest cases that must run for a score to be read.
const benchFloor = 10

// reworkCase is one escape: the blamed PR's diff at its merge, on its base,
// and the lines of the PR's merge state the fix changed, by path.
type reworkCase struct {
	Repo  string           `json:"repo"` // the repo's main checkout, which the replay clones
	PR    int              `json:"pr"`
	Fix   int              `json:"fix"`
	At    time.Time        `json:"at"`   // when the fix merged: PR numbers are per repo, so the newest are picked by this
	Base  string           `json:"base"` // the commit the PR's diff applies to
	Diff  string           `json:"diff"`
	Lines map[string][]int `json:"lines"`
}

// name is the case's file name and how its lines name it.
func (c reworkCase) name() string {
	return fmt.Sprintf("%s-%d-%d", filepath.Base(c.Repo), c.PR, c.Fix)
}

// reworkCasesDir and reworkHeldDir hold the cases, outside every repo: some
// come from client repos, and sdlc's is public. A PR whose number is a
// multiple of three is held back from builders.
func reworkCasesDir() string { return filepath.Join(stateDir(), "bench", "rework", "cases") }
func reworkHeldDir() string  { return filepath.Join(stateDir(), "bench", "rework", "held") }

// benchInputs is what a bench run reads from the environment health sets:
// the builder setup to score (STATE, else here), the cases folder (held when
// HELD is set) and the time it has (BENCH_LIMIT, else health's default).
func benchInputs(cases, held string) (setup, dir string, limit time.Duration) {
	setup = os.Getenv("STATE")
	if setup == "" {
		setup, _ = os.Getwd()
	}
	dir = cases
	if os.Getenv("HELD") != "" {
		dir = held
	}
	limit, err := time.ParseDuration(os.Getenv("BENCH_LIMIT"))
	if err != nil {
		limit = 30 * time.Minute // health's default --bench-limit
	}
	return setup, dir, limit
}

func (b ReworkBench) run(ctx context.Context, out io.Writer) int {
	switch {
	case os.Getenv("CASES_PATH") != "":
		return exitOf(write(out, reworkCasesDir()+"\n"))
	case os.Getenv("HELD_PATH") != "":
		return exitOf(write(out, reworkHeldDir()+"\n"))
	case os.Getenv("BENCH_PATHS") != "":
		return exitOf(write(out, strings.Join([]string{reworkCasesDir(), reworkHeldDir(), "cmd/sdlc/reworkbench.go"}, "\n")+"\n"))
	case b.Add:
		said, err := addCases(ctx, b.Root)
		if err != nil {
			_ = write(out, "rework bench: "+err.Error()+"\n")
			return 1
		}
		return exitOf(write(out, said))
	}
	setup, dir, limit := benchInputs(reworkCasesDir(), reworkHeldDir())
	said, ok := scoreCases(ctx, dir, setup, limit, &spentFile{path: os.Getenv("BENCH_SPENT")})
	if write(out, said) != nil || !ok {
		return 1
	}
	return 0
}

// exitOf is the exit code of a write.
func exitOf(err error) int {
	if err != nil {
		return 1
	}
	return 0
}

// scoreCases replays the cases in dir, the benchCap whose fixes merged last, through the
// review of the setup in the folder setup, and is a line for each case,
// a summary and the score, the last line, alone; with fewer than
// benchFloor cases run it is the reason in place of a score, and false.
// It finds its score inside limit, the time health gives a bench (its
// BENCH_LIMIT): a case whose review could run past it is skipped unstarted.
// What each review says it cost is added to spent, for health's count (R61).
func scoreCases(ctx context.Context, dir, setup string, limit time.Duration, spent *spentFile) (string, bool) {
	last := time.Now().Add(limit - replayWait - time.Minute) // the last start whose review ends with a minute to spare
	cases, unread := readCases(dir)
	slices.SortFunc(cases, func(a, b reworkCase) int {
		return cmp.Or(b.At.Compare(a.At), strings.Compare(a.Repo, b.Repo), cmp.Compare(b.Fix, a.Fix), cmp.Compare(b.PR, a.PR))
	})
	past := len(cases) - min(len(cases), benchCap)
	cases = cases[:min(len(cases), benchCap)]
	type replay struct {
		found    bool
		findings int
		skipped  string
	}
	rs := make([]replay, len(cases))
	_ = inParallel(len(cases), func(i int) error {
		if time.Now().After(last) {
			rs[i].skipped = "no time was left for its review, in the bench's " + limit.String()
			return nil
		}
		found, n, err := replayCase(ctx, cases[i], setup, spent)
		rs[i] = replay{found, n, ""}
		if err != nil {
			rs[i].skipped = err.Error()
		}
		return nil
	})
	var b strings.Builder
	for _, u := range unread {
		fmt.Fprintf(&b, "case %s: skipped: it cannot be read\n", u)
	}
	ran, found, findings, sum := 0, 0, 0, 0.0
	for i, r := range rs {
		c := cases[i]
		if r.skipped != "" {
			fmt.Fprintf(&b, "case %s: skipped: %s\n", c.name(), r.skipped)
			continue
		}
		ran++
		findings += r.findings
		v := 1 + excessFinding*float64(max(0, r.findings-3))
		said := "missed"
		if r.found {
			found++
			v--
			said = "found"
		}
		sum += v
		fmt.Fprintf(&b, "case %s: %s, %d findings\n", c.name(), said, r.findings)
	}
	skipped := len(unread) + len(cases) - ran
	fmt.Fprintf(&b, "rework bench: %d cases ran, %d skipped; %d escapes found, %d findings\n", ran, skipped, found, findings)
	if past > 0 {
		fmt.Fprintf(&b, "rework bench: %d older cases not replayed, past the %d a run replays\n", past, benchCap)
	}
	if ran < benchFloor {
		b.WriteString("not read: fewer than ten cases ran\n")
		return b.String(), false
	}
	b.WriteString(strconv.FormatFloat(sum/float64(ran), 'f', 3, 64) + "\n")
	return b.String(), true
}

// readCases is the cases in dir, and the name of each file there that is
// not one.
func readCases(dir string) ([]reworkCase, []string) {
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	var cases []reworkCase
	var unread []string
	for _, f := range files {
		var c reworkCase
		if readJSON(f, &c) != nil || c.Repo == "" || c.Base == "" {
			unread = append(unread, strings.TrimSuffix(filepath.Base(f), ".json"))
			continue
		}
		cases = append(cases, c)
	}
	return cases, unread
}

// printedFinding finds a finding in what sdlc review prints: its severity, its
// path and its line.
var printedFinding = regexp.MustCompile(`(?m)^\S+ (\S+):(\d+) `)

// replayCase applies c's diff to its base in a scratch clone and runs the
// setup's pre-push review on it: whether a finding names a line the fix
// changed (within 3 lines, as near reads it), and how many findings it
// made; an error is why the case was skipped. The dollars in the review's
// closing line are added to spent, whether or not the review found anything.
func replayCase(ctx context.Context, c reworkCase, setup string, spent *spentFile) (bool, int, error) {
	tmp, err := os.MkdirTemp("", "rework-case-")
	if err != nil {
		return false, 0, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	tree := filepath.Join(tmp, "tree")
	if _, err := command(ctx, "git", "clone", "-q", "--shared", "--no-checkout", c.Repo, tree); err != nil {
		return false, 0, errors.New("its repo cannot be cloned")
	}
	if _, err := commandIn(ctx, tree, "git", "checkout", "-q", "--detach", c.Base); err != nil {
		return false, 0, errors.New("its base cannot be checked out")
	}
	patch := filepath.Join(tmp, "case.diff")
	if err := os.WriteFile(patch, []byte(c.Diff), 0o600); err != nil {
		return false, 0, err
	}
	if _, err := commandIn(ctx, tree, "git", "apply", "--index", patch); err != nil {
		return false, 0, errors.New("its diff no longer applies")
	}
	if _, err := commandIn(ctx, tree, "git", "-c", "user.name=sdlc", "-c", "user.email=sdlc@localhost", "commit", "-q", "--no-verify", "-m", fmt.Sprintf("case #%d", c.PR)); err != nil {
		return false, 0, errors.New("its diff cannot be committed")
	}
	run, cancel := context.WithTimeout(ctx, replayWait)
	defer cancel()
	cmd := exec.CommandContext(run, filepath.Join(setup, "bin", "sdlc"), "review", "--base", c.Base) //nolint:gosec // the setup scored is the one health names, as its readings name the command
	cmd.Dir, cmd.WaitDelay = tree, time.Second
	raw, err := cmd.Output()
	for _, m := range reviewLine.FindAllStringSubmatch(string(raw), -1) {
		paid, _ := strconv.ParseFloat(m[1]+m[2], 64) // one of the two is empty
		spent.add(paid)
	}
	if exit := (*exec.ExitError)(nil); err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) { // 1 is a P1 or P2 found
		return false, 0, fmt.Errorf("the review failed: %s", oneLine(err.Error()))
	}
	ms := printedFinding.FindAllStringSubmatch(string(raw), -1)
	found := false
	for _, m := range ms {
		line, _ := strconv.Atoi(m[2])
		for _, l := range c.Lines[m[1]] {
			if near([]hunk{{l, 1}}, line) {
				found = true
			}
		}
	}
	return found, len(ms), nil
}

// addCases adds a case for each escape --outcomes finds in each repo under
// root with .beads and .git that the set lacks, and says how many it added.
func addCases(ctx context.Context, root string) (string, error) {
	dirs, _ := filepath.Glob(filepath.Join(root, "*"))
	home, err := os.Getwd()
	if err != nil {
		return "", err
	}
	defer func() { _ = os.Chdir(home) }()
	var b strings.Builder
	added, held := 0, 0
	for _, dir := range dirs {
		if fi, err := os.Stat(filepath.Join(dir, ".git")); err != nil || !fi.IsDir() {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, ".beads")); err != nil {
			continue
		}
		if strings.Contains(filepath.Base(dir), "-wt") {
			continue // a worktree copy, as health skips it
		}
		if err := os.Chdir(dir); err != nil { // mergedEscapes reads the repo it runs in
			return "", err
		}
		cs, err := repoCases(ctx, realDir(dir))
		if err != nil {
			fmt.Fprintf(&b, "%s: no cases added: %s\n", filepath.Base(dir), oneLine(err.Error()))
			continue
		}
		for _, c := range cs {
			to := reworkCasesDir()
			if c.PR%3 == 0 {
				to = reworkHeldDir()
			}
			path := filepath.Join(to, c.name()+".json")
			if _, err := os.Stat(path); err == nil {
				continue // a case is never rewritten
			}
			if err := os.MkdirAll(to, 0o700); err != nil {
				return "", err
			}
			data, err := json.Marshal(c)
			if err != nil {
				return "", err
			}
			if err := os.WriteFile(path, data, 0o600); err != nil {
				return "", err
			}
			added++
			if to == reworkHeldDir() {
				held++
			}
		}
	}
	fmt.Fprintf(&b, "rework bench: added %d cases, %d of them held back\n", added, held)
	return b.String(), nil
}

// repoCases is a case for each escape --outcomes blames in the repo this
// runs in, at dir: one whose lines blame can place in the PR's merge.
func repoCases(ctx context.Context, dir string) ([]reworkCase, error) {
	all, es, _, err := mergedEscapes(ctx, func(all []pr) []pr { return all })
	if err != nil {
		return nil, err
	}
	log, err := command(ctx, "git", "log", branchMain, "--first-parent", "--format=%H %s")
	if err != nil {
		return nil, err
	}
	merges, mergedAt := map[int]string{}, map[int]time.Time{}
	for i := range all {
		mergedAt[all[i].Number] = all[i].MergedAt
	}
	for line := range strings.Lines(log) {
		hash, subject, _ := strings.Cut(strings.TrimSpace(line), " ")
		if m := mergedAs.FindStringSubmatch(subject); m != nil {
			n, _ := strconv.Atoi(m[1])
			merges[n] = hash
		}
	}
	var cs []reworkCase
	for _, e := range es {
		fixAt, prAt := merges[e.fix], merges[e.pr]
		if fixAt == "" || prAt == "" {
			continue
		}
		lines, err := escapedLines(ctx, fixAt, prAt)
		if err != nil {
			return nil, err
		}
		if len(lines) == 0 {
			continue
		}
		diff, err := mergeDiff(ctx, prAt)
		if err != nil {
			return nil, err
		}
		cs = append(cs, reworkCase{Repo: dir, PR: e.pr, Fix: e.fix, At: mergedAt[e.fix], Base: prAt + "^", Diff: diff, Lines: lines})
	}
	return cs, nil
}

// mergeDiff is the patch the merge commit at made on its first parent, as
// git apply reads it: binary files whole, and neither a user's external
// diff nor color in it. Untrimmed: a patch's last context line may be a
// blank one.
func mergeDiff(ctx context.Context, at string) (string, error) {
	raw, err := exec.CommandContext(ctx, "git", "diff", "--binary", "--no-ext-diff", "--no-color", at+"^", at).Output() //nolint:gosec // git and its flags are fixed; the commit is a hash from git log
	if err != nil {
		return "", fmt.Errorf("git diff %s: %w", at, err)
	}
	return string(raw), nil
}

// blameHeader finds each line's header in git blame --porcelain: the
// commit and the line's number in it.
var blameHeader = regexp.MustCompile(`^([0-9a-f]{40}) (\d+) \d+( \d+)?$`)

// escapedLines is the lines of the merge commit prAt's files that the fix
// merged as fixAt deleted or changed (unextended), by path: blame at the
// fix's parent, SZZ style, as readFixes reads it, keeping each line prAt
// wrote at its number there.
func escapedLines(ctx context.Context, fixAt, prAt string) (map[string][]int, error) {
	diff, err := command(ctx, "git", "diff", "-U0", "-w", "--no-renames", fixAt+"^", fixAt)
	if err != nil {
		return nil, err
	}
	out := map[string][]int{}
	for path, hunks := range changed(diff, unextended(diff)) {
		args := []string{"blame", "--line-porcelain", "-w", "-C20"}
		for _, h := range hunks {
			args = append(args, "-L", fmt.Sprintf("%d,%d", h.start, h.start+h.n-1))
		}
		blame, err := command(ctx, "git", append(args, fixAt+"^", "--", path)...)
		if err != nil {
			return nil, err
		}
		// --line-porcelain gives each line its header and its filename;
		// --porcelain names a commit's file only once
		n, by := 0, ""
		for line := range strings.Lines(blame) {
			line = strings.TrimSuffix(line, "\n")
			if m := blameHeader.FindStringSubmatch(line); m != nil {
				n, _ = strconv.Atoi(m[2])
				by = m[1]
				continue
			}
			if f, ok := strings.CutPrefix(line, "filename "); ok && by == prAt {
				out[f] = append(out[f], n)
			}
		}
	}
	for path := range out {
		slices.Sort(out[path])
		out[path] = slices.Compact(out[path])
	}
	return out, nil
}

// sdlc rework-bench is one of the commands; its place orders --help.
var _ = addCommand(120, "rework-bench", "Score the review setup in the folder STATE names, else this one, on the rework test bench: replay past PRs with a known escape through its pre-push review and print the share of escapes its findings miss, plus 0.02 a finding beyond three a case, lower being better; HELD=1 scores the held-back cases, CASES_PATH=1 and HELD_PATH=1 print where they live, --add adds new ones.", func() cmd { return &ReworkBench{} })

func (b ReworkBench) do(ctx context.Context, e env) int {
	return b.run(ctx, e.out)
}
