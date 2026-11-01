package main

import (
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
