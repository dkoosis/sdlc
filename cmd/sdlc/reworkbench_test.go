package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// newFile is a diff that adds a.go, three lines long, to the world's work repo.
const newFile = "diff --git a/a.go b/a.go\nnew file mode 100644\n--- /dev/null\n+++ b/a.go\n@@ -0,0 +1,3 @@\n+package main\n+\n+func A() {}\n"

// staleDiff changes a line main.go does not hold, so it no longer applies.
const staleDiff = "diff --git a/main.go b/main.go\n--- a/main.go\n+++ b/main.go\n@@ -1 +1 @@\n-package gone\n+package main\n"

// boomFile is a diff whose case the fake review fails on.
const boomFile = "diff --git a/boom b/boom\nnew file mode 100644\n--- /dev/null\n+++ b/boom\n@@ -0,0 +1 @@\n+boom\n"

// fakeSetup is a review setup in the world, a folder whose bin/sdlc stands
// in for sdlc review: it prints findings as Review.run prints them,
// "<severity> <path>:<line> <title>", one a line (TestReview's real run
// checks that form; the real one calls claude, which a world cannot), and
// fails with exit 2, no review, on a tree holding boom.
func fakeSetup(w *world, name string, findings ...string) string {
	var b strings.Builder
	b.WriteString("#!/bin/sh\n[ -e boom ] && { echo 'not reviewed: claude failed'; exit 2; }\n")
	for _, f := range findings {
		fmt.Fprintf(&b, "echo 'P2 %s bug'\n", f)
	}
	b.WriteString("echo 'review: $0.10 1m, sonnet: 1 findings'\nexit 1\n")
	w.write("setups/"+name+"/bin/sdlc", b.String())
	must(w.t, os.Chmod(w.dir+"/setups/"+name+"/bin/sdlc", 0o755))
	return w.dir + "/setups/" + name
}

// writeCases writes n cases into the world's cases folder, or held with
// held, each on the work repo's HEAD with diff and the fix's changed line at.
func writeCases(w *world, held bool, n int, diff string, at map[string][]int) {
	dir := "state/sdlc/bench/rework/cases"
	if held {
		dir = "state/sdlc/bench/rework/held"
	}
	base := w.git("rev-parse", "HEAD")
	for i := range n {
		pr := 3*i + 1
		if held {
			pr = 3 * (i + 1)
		}
		data, err := json.Marshal(reworkCase{Repo: w.work, PR: pr, Fix: 100 + pr, At: time.Now().Add(-time.Duration(pr) * time.Hour), Base: base, Diff: diff, Lines: at})
		must(w.t, err)
		w.write(fmt.Sprintf("%s/work-%d-%d-%s.json", dir, pr, 100+pr, strings.ReplaceAll(fmt.Sprint(slices.Sorted(maps.Keys(at))), "/", "")), string(data))
	}
}

// reworkRun runs sdlc rework-bench in the work repo with env, and is what it printed and its exit code.
func reworkRun(w *world, env ...string) (string, int) {
	cmd := reaped(w.t, exec.Command(sdlcBin, "rework-bench"))
	cmd.Dir, cmd.Env = w.work, append(slices.Clone(w.env), env...)
	out, _ := cmd.CombinedOutput()
	return string(out), cmd.ProcessState.ExitCode()
}

// finalLine is out's last line.
func finalLine(out string) string {
	ls := strings.Split(strings.TrimSpace(out), "\n")
	return ls[len(ls)-1]
}

// TestReworkBench scores review setups on fake cases of the work repo
// (R72), lower being better, as rework is: ten cases whose fix changed
// a.go:3 and ten held back whose fix changed a.go:30. A review naming
// a.go:3 finds every case and no held one, so the worktree and HELD=1
// print different numbers; one naming a.go:20 finds none. Ten findings a
// case score worse than three that find the same escapes. The cases live under the state folder, outside the repo,
// and no case file is in the work repo, tracked or not.
func TestReworkBench(t *testing.T) {
	w := newWorld(t)
	writeCases(w, false, 10, newFile, map[string][]int{"a.go": {3}})
	writeCases(w, true, 10, newFile, map[string][]int{"a.go": {30}})
	names := fakeSetup(w, "names", "a.go:3")
	if out, code := reworkRun(w, "STATE="+names, "BENCH_SPENT="+w.dir+"/spent"); code != 0 || finalLine(out) != "0.000" || !strings.Contains(out, "rework bench: 10 cases ran, 0 skipped; 10 escapes found, 10 findings") {
		t.Errorf("a review naming the fix's line: exit %d\n%s", code, out)
	}
	// each review's closing line says $0.10, and the bench tells health the sum (R61)
	if got := readSpent(w.dir + "/spent"); got < 0.99 || got > 1.01 {
		t.Errorf("BENCH_SPENT holds %v after ten reviews at $0.10; want 1", got)
	}
	if out, code := reworkRun(w, "STATE="+names, "HELD=1"); code != 0 || finalLine(out) != "1.000" {
		t.Errorf("HELD=1, the fix's line not named: exit %d\n%s", code, out)
	}
	if out, code := reworkRun(w, "STATE="+fakeSetup(w, "elsewhere", "a.go:20", "main.go:3")); code != 0 || finalLine(out) != "1.000" {
		t.Errorf("a review naming other lines: exit %d\n%s", code, out)
	}
	three := fakeSetup(w, "three", "a.go:3", "a.go:1", "main.go:1")
	ten := fakeSetup(w, "ten", "a.go:3", "a.go:1", "main.go:1", "a.go:2", "a.go:4", "a.go:5", "a.go:6", "a.go:7", "a.go:8", "a.go:9")
	o3, _ := reworkRun(w, "STATE="+three)
	o10, _ := reworkRun(w, "STATE="+ten)
	if finalLine(o3) != "0.000" || finalLine(o10) != "0.140" { // the score falls as rework does: ten findings score worse
		t.Errorf("three findings a case score %s, ten %s; want 0.000 and 0.140", finalLine(o3), finalLine(o10))
	}
	// with no STATE it scores the setup it runs in: the work repo has no bin/sdlc, so every review fails
	if out, code := reworkRun(w); code != 1 || !strings.Contains(out, "skipped: the review failed") {
		t.Errorf("with no STATE: exit %d\n%s", code, out)
	}
	for _, v := range []string{"CASES_PATH=1", "HELD_PATH=1"} {
		out, code := reworkRun(w, v)
		p := strings.TrimSpace(out)
		if code != 0 || !filepath.IsAbs(p) || !strings.HasPrefix(p, w.dir+"/state/sdlc/bench/rework/") || strings.HasPrefix(p, w.work) {
			t.Errorf("%s printed %q, exit %d; want a path under the state folder, outside the repo", v, p, code)
		}
	}
	// the newest 30 are by when the fix merged, not its number, which is per
	// repo: a client repo's fix #5 of today is replayed before work's older ones
	writeCases(w, false, 25, newFile, map[string][]int{"b.go": {3}})
	w.must(w.dir, "git", "clone", "-q", w.work, "client")
	data, err := json.Marshal(reworkCase{Repo: w.dir + "/client", PR: 4, Fix: 5, At: time.Now(), Base: w.git("rev-parse", "HEAD"), Diff: newFile, Lines: map[string][]int{"a.go": {3}}})
	must(t, err)
	w.write("state/sdlc/bench/rework/cases/client-4-5.json", string(data))
	if out, _ := reworkRun(w, "STATE="+names); !strings.Contains(out, "case client-4-5: found") || !strings.Contains(out, "rework bench: 6 older cases not replayed, past the 30 a run replays") {
		t.Errorf("a newer fix with a lower number from another repo:\n%s", out)
	}
	// tracked or not, no case file is in the work repo the bench scores,
	// whatever its name
	ls := exec.Command("git", "ls-files", "--cached", "--others")
	ls.Dir = w.work
	files, err := ls.Output()
	must(t, err)
	for f := range strings.Lines(string(files)) {
		f = strings.TrimSpace(f)
		var c reworkCase
		if data, err := os.ReadFile(filepath.Join(w.work, f)); err == nil && json.Unmarshal(data, &c) == nil && c.Diff != "" {
			t.Errorf("a case file is in the repo: %s", f)
		}
	}
}

// TestReworkBenchFailsSafe: a case whose diff no longer applies, one whose
// review fails and one that cannot be read are each skipped and counted;
// with fewer than ten cases run, or none, the reason stands in place of a
// score and it exits 1.
func TestReworkBenchFailsSafe(t *testing.T) {
	for _, tc := range []struct {
		name  string
		set   func(w *world)
		lines []string
	}{
		{"stale diff", func(w *world) {
			writeCases(w, false, 9, newFile, map[string][]int{"a.go": {3}})
			writeCases(w, true, 1, staleDiff, map[string][]int{"main.go": {1}})
			w.must(w.dir, "sh", "-c", "mv state/sdlc/bench/rework/held/*.json state/sdlc/bench/rework/cases/")
		}, []string{"skipped: its diff no longer applies", "rework bench: 9 cases ran, 1 skipped"}},
		{"review fails", func(w *world) {
			writeCases(w, false, 9, newFile, map[string][]int{"a.go": {3}})
			writeCases(w, true, 1, boomFile, map[string][]int{"boom": {1}})
			w.must(w.dir, "sh", "-c", "mv state/sdlc/bench/rework/held/*.json state/sdlc/bench/rework/cases/")
		}, []string{"skipped: the review failed: exit status 2", "rework bench: 9 cases ran, 1 skipped"}},
		{"unreadable", func(w *world) {
			writeCases(w, false, 9, newFile, map[string][]int{"a.go": {3}})
			w.write("state/sdlc/bench/rework/cases/torn.json", "{")
		}, []string{"case torn: skipped: it cannot be read", "rework bench: 9 cases ran, 1 skipped"}},
		{"empty set", func(*world) {}, []string{"rework bench: 0 cases ran, 0 skipped"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			tc.set(w)
			out, code := reworkRun(w, "STATE="+fakeSetup(w, "names", "a.go:3"))
			if code != 1 || finalLine(out) != "not read: fewer than ten cases ran" {
				t.Errorf("exit %d, want 1 and the reason last:\n%s", code, out)
			}
			for _, l := range tc.lines {
				if !strings.Contains(out, l) {
					t.Errorf("missing %q:\n%s", l, out)
				}
			}
		})
	}
}

// escapedLines, the parser of git blame --porcelain behind --add, keeps
// each line the fix changed that the blamed PR wrote, at its number in the
// PR's merge: #2 wrote lines 4 and 6 of a.go, each below one of #1's; #3
// changes all four, so #2's escape is a.go 4 and 6, two groups of blame;
// of a line a fix changed in part, the PR that wrote that part.
func TestEscapedLines(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", gitConfig)
	git := func(args ...string) string {
		out, err := command(t.Context(), "git", args...)
		must(t, err)
		return out
	}
	commit := func(subject, body string) string {
		must(t, os.WriteFile("a.go", []byte(body), 0o644))
		git("add", "-A")
		git("commit", "-q", "-m", subject)
		return git("rev-parse", "HEAD")
	}
	git("init", "-q", "-b", "main")
	commit("feat: a (#1)", "package a\n\nvar x = 1\nvar q = 1\n")
	pr := commit("feat: b (#2)", "package a\n\nvar x = 1\nvar y = 2\nvar q = 1\nvar z = 3\n")
	fix := commit("fix: b (#3)", "package a\n\nvar x = 10\nvar y = 20\nvar q = 10\nvar z = 30\n")
	got, err := escapedLines(t.Context(), fix, pr)
	must(t, err)
	if !slices.Equal(got["a.go"], []int{4, 6}) || len(got) != 1 {
		t.Errorf("escapedLines = %v, want a.go [4 6]", got)
	}
	// The bench blames as --outcomes does (fixBlame), not by a copy of it:
	// #698's copy kept blaming a line's last writer after readFixes learned
	// better, and #845 had to fix both. #6 changes b < c, which #4 wrote
	// and #5 only extended with + seen, so the escape is #4's, not #5's.
	k := commit("feat: k (#4)", "package a\n\nvar k = keep(a, b < c)\n")
	seen := commit("feat: seen (#5)", "package a\n\nvar k = keep(a, b < c) + seen\n")
	cut := commit("fix: k (#6)", "package a\n\nvar k = keep(a, cut()) + seen\n")
	if got, err := escapedLines(t.Context(), cut, seen); err != nil || len(got) != 0 {
		t.Errorf("escapedLines(#6, #5) = %v, %v, want none: #5 only extended the line", got, err)
	}
	if got, err := escapedLines(t.Context(), cut, k); err != nil || !slices.Equal(got["a.go"], []int{3}) || len(got) != 1 {
		t.Errorf("escapedLines(#6, #4) = %v, %v, want a.go [3]", got, err)
	}
}

// A bench given less time than one review takes, by health's BENCH_LIMIT,
// starts no review: each case is skipped, so the run ends inside its limit.
func TestReworkBenchLimit(t *testing.T) {
	w := newWorld(t)
	writeCases(w, false, 10, newFile, map[string][]int{"a.go": {3}})
	out, code := reworkRun(w, "STATE="+fakeSetup(w, "names", "a.go:3"), "BENCH_LIMIT=5m")
	if code != 1 || !strings.Contains(out, "skipped: no time was left for its review, in the bench's 5m0s") || !strings.Contains(out, "rework bench: 0 cases ran, 10 skipped") {
		t.Errorf("BENCH_LIMIT=5m: exit %d\n%s", code, out)
	}
}

// mergeDiff's patch of a merge that adds a binary file applies to its parent.
func TestMergeDiffBinary(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", gitConfig)
	git := func(args ...string) string {
		out, err := command(t.Context(), "git", args...)
		must(t, err)
		return out
	}
	git("init", "-q", "-b", "main")
	git("commit", "-q", "--allow-empty", "-m", "base")
	must(t, os.WriteFile("a.png", []byte{0x89, 'P', 'N', 'G', 0, 1, 2, 0, 3}, 0o644))
	git("add", "-A")
	git("commit", "-q", "-m", "feat: a png (#1)")
	diff, err := mergeDiff(t.Context(), git("rev-parse", "HEAD"))
	must(t, err)
	git("checkout", "-q", "--detach", "HEAD^")
	must(t, os.WriteFile(".git/case.diff", []byte(diff), 0o600))
	if _, err := command(t.Context(), "git", "apply", "--index", ".git/case.diff"); err != nil {
		t.Errorf("the patch does not apply: %v\n%s", err, diff)
	}
}
