package main

import (
	"strings"
	"testing"
)

func TestParseStatus(t *testing.T) {
	out := "# branch.oid abc\n# branch.head x\n# branch.upstream origin/x\n# branch.ab +2 -0\n1 .M N... 100644 100644 100644 a b cmd/sdloop/git.go\n? new.go\n"
	w, upstream := parseStatus(out)
	if w != (work{branch: "x", changed: 2, pending: 2}) || !upstream {
		t.Errorf("got %+v, upstream %v", w, upstream)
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
