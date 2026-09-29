package sdlc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Evidence must never make the tree dirty; a log inside the worktree would
// block ready_for_evaluation forever (§5). And it only grows (§10).
func TestEvidenceStaysOutOfTree(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	if _, err := git(ctx, dir, "init", "-q"); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		if err := appendEvidence(ctx, dir, "decisions.jsonl", map[string]int{"n": i}); err != nil {
			t.Fatal(err)
		}
	}

	if status, err := git(ctx, dir, "status", "--porcelain"); err != nil || status != "" {
		t.Fatalf("tree dirty after writing evidence: %q %v", status, err)
	}
	b, err := os.ReadFile(filepath.Join(dir, ".git", "sdlc", "decisions.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(b), "\n"); got != 2 {
		t.Fatalf("evidence has %d lines, want 2 appended", got)
	}
}
