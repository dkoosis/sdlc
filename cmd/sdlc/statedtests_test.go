package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// statedRepo is a git repo in a temp dir holding files, each committed.
func statedRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for f, body := range files {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, f)), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, f), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "-m", "x"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

// A stated command runs as written, through a shell, so a quoted argument
// and an env prefix reach the runner as the builder's own run gives them.
func TestRunStatedRunsTheCommandAsWritten(t *testing.T) {
	dir := statedRepo(t, map[string]string{"t_a.sh": `test "$FOO" = bar` + "\n"})
	for _, stated := range []string{`FOO=bar sh`, `sh -c 'test "$1" = "not slow"' x "not slow"`} {
		pass, late, err := runStated(context.Background(), dir, "t_a.sh", []statedTest{{"t_*.sh", stated}})
		if !pass || late || err != nil {
			t.Errorf("%s: pass %v, late %v, err %v; want a pass", stated, pass, late, err)
		}
	}
	_, _, err := runStated(context.Background(), dir, "t_a.sh", []statedTest{{"t_*.sh", "FOO=bar sdlc-no-such-runner -q"}})
	if err == nil || err.Error() != "sdlc-no-such-runner: command not found" {
		t.Errorf("a runner not installed: err %v", err)
	}
}

// A ticked path is checked as written: a glob in backticks is not a file
// the repo has, though files it matches are.
func TestStatedClauseTestsReadsAPathLiterally(t *testing.T) {
	dir := statedRepo(t, map[string]string{"tests/test_a.py": "exit 0\n"})
	_, err := statedClauseTests(context.Background(), dir, []string{"tests/test_*.py"}, []statedTest{{"tests/test_*.py", "sh"}})
	if err == nil || !strings.Contains(err.Error(), "does not have: tests/test_*.py") {
		t.Fatalf("a glob counted as a tracked file: %v", err)
	}
}

// clauseWait bounds all of a ship's runs together, not each file's, and a
// child the file's shell forked is stopped with it.
func TestStatedClauseTestsWaitsOnceForAll(t *testing.T) {
	was := clauseWait
	clauseWait = 300 * time.Millisecond
	t.Cleanup(func() { clauseWait = was })
	files := map[string]string{}
	names := make([]string, 0, 8)
	for _, n := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
		files["t_"+n+".sh"] = "sleep 3; :\n"
		names = append(names, "t_"+n+".sh")
	}
	dir := statedRepo(t, files)
	began := time.Now()
	said, err := statedClauseTests(context.Background(), dir, names, []statedTest{{"t_*.sh", "sh"}})
	if took := time.Since(began); took > 4*clauseWait || err != nil || !strings.Contains(said, "did not finish") {
		t.Fatalf("eight hung files took %v (want one clauseWait): %q, %v", took, said, err)
	}
}
