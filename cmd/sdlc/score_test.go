package main

import (
	"context"
	"os/exec"
	"path/filepath"
	"testing"
)

// A variant's worktree tidy removed is added back from its branch, so the
// scoring can run its bench; with no branch it stays gone.
func TestRestoreTree(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "x"}, {"branch", "v"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	tree := filepath.Join(dir, ".claude", "worktrees", "v")
	if !restoreTree(context.Background(), dir, tree, "v") {
		t.Fatal("the worktree was not added back from its branch")
	}
	if restoreTree(context.Background(), dir, filepath.Join(dir, "gone"), "") {
		t.Error("a worktree with no branch was reported there")
	}
}
