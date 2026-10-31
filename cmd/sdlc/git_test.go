package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseStatus(t *testing.T) {
	out := "# branch.oid abc\n# branch.head x\n# branch.upstream origin/x\n# branch.ab +2 -0\n1 .M N... 100644 100644 100644 a b cmd/sdlc/git.go\n? new.go\n"
	w, upstream := parseStatus(out)
	if w != (work{branch: "x", changed: 1, pending: 2}) || !upstream {
		t.Errorf("got %+v, upstream %v", w, upstream)
	}
	// Untracked files are in no commit: often tool state, never work to commit.
	w, _ = parseStatus("# branch.head feat\n# branch.upstream origin/feat\n# branch.ab +0 -0\n? .beads/\n? snapshots/\n")
	if w.changed != 0 {
		t.Errorf("only untracked files: changed = %d, want 0", w.changed)
	}
	if s, ok := workNext(w, true); ok {
		t.Errorf("only untracked files: step %q, want none", s.do)
	}
}

// Commits not pushed go up before anything else; changes not committed
// matter once the branch has a PR.
func TestWorkNext(t *testing.T) {
	tests := []struct {
		name   string
		w      work
		prOpen bool
		want   string
		serves string
	}{
		{"clean main", work{branch: "main"}, false, "", ""},
		{"main ahead", work{branch: "main", pending: 1}, false, "move main's commits not pushed (1)", "ship"},
		{"branch ahead", work{branch: "x", pending: 2}, true, "push x (commits not pushed: 2)", "build"},
		{"changes, no PR: still building", work{branch: "x", changed: 3}, false, "", ""},
		{"changes under a PR", work{branch: "x", changed: 3}, true, "commit and push the changes on x", "build"},
	}
	for _, tt := range tests {
		got, ok := workNext(tt.w, tt.prOpen)
		if ok != (tt.want != "") || !strings.HasPrefix(got.do, tt.want) || got.stage != tt.serves || ok && got.why == "" {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// The report names branches besides main and the one checked out, and
// counts other worktrees; with neither it says nothing.
func TestLeftovers(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	git := func(args ...string) {
		t.Helper()
		if _, err := command(ctx, "git", append([]string{"-C", root, "-c", "user.email=a@b", "-c", "user.name=a", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)...); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q", "-b", "main")
	git("commit", "-q", "--allow-empty", "-m", "one")
	git("tag", "main") // makes refname:short say heads/main
	if n := leftovers(ctx, root, "main"); n != "" {
		t.Errorf("only main: note %q, want none", n)
	}
	git("branch", "here", "HEAD")
	if n := leftovers(ctx, root, "here"); n != "" {
		t.Errorf("only main and the current branch: note %q, want none", n)
	}
	git("branch", "old", "HEAD")
	git("worktree", "add", "-q", root+"/wt", "-b", "wt", "HEAD")
	if n, want := leftovers(ctx, root, "here"), "besides main: branches old, wt; 1 other worktrees."; !strings.HasPrefix(n, want) {
		t.Errorf("note %q, want it to start %q", n, want)
	}
	if n := leftovers(ctx, root, "here"); strings.Contains(n, "Not shipped") {
		t.Errorf("a worktree with nothing to ship is named: %q", n)
	}
	if err := os.WriteFile(root+"/wt/a.txt", []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if n, want := leftovers(ctx, root, "here"), root+"/wt on wt: commits not on GitHub: 0, files changed: 1, last commit "; !strings.Contains(n, want) {
		t.Errorf("note %q, want it to hold %q", n, want)
	}
	git("-C", root+"/wt", "add", "a.txt")
	git("-C", root+"/wt", "commit", "-q", "-m", "two")
	if n, want := leftovers(ctx, root, "here"), root+"/wt on wt: commits not on GitHub: 1, files changed: 0, last commit "; !strings.Contains(n, want) {
		t.Errorf("note %q, want it to hold %q", n, want)
	}
}
