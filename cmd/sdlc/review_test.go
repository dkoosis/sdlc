package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// by is a comment or a review from login.
func by(login, body string) say {
	s := say{Body: body}
	s.Author.Login = login
	return s
}

// at is a score.
func at(s float64) *float64 { return &s }

// The routing table, one row per rule: who reviews a change follows its
// snipe score and its lines of code, not who has budget.
func TestReviewer(t *testing.T) {
	code := func(lines int) []file { return []file{{Path: "cmd/sdlc/next.go", Additions: lines}} }
	tests := []struct {
		name    string
		pr      pr
		benched map[string]bool
		want    string
	}{
		{"markdown only: no one", pr{Score: at(0.9), Files: []file{{Path: "README.md", Additions: 400}}}, nil, ""},
		{"tests only: no one", pr{Files: []file{{Path: "cmd/sdlc/next_test.go", Additions: 400}}}, nil, ""},
		{"low and small: no one", pr{Score: at(0.1), Files: code(24)}, nil, ""},
		{"low and not small: the cheaper bot", pr{Score: at(0.1), Files: code(25)}, nil, "codex"},
		{"low, codex benched: cubic", pr{Score: at(0.1), Files: code(25)}, map[string]bool{"codex": true}, "cubic"},
		{"medium, however small: the stronger bot", pr{Score: at(0.25), Files: code(3)}, nil, "cubic"},
		{"medium, cubic benched: codex", pr{Score: at(0.3), Files: code(3)}, map[string]bool{"cubic": true}, "codex"},
		{"medium, every bot benched: no one", pr{Score: at(0.3), Files: code(3)}, map[string]bool{"cubic": true, "codex": true}, ""},
		{"high: dk", pr{Score: at(0.35), Files: code(3)}, nil, "dk"},
		{"no score, however large: no one", pr{Files: code(400)}, nil, ""},
	}
	for _, tt := range tests {
		if got := reviewer(tt.pr, tt.benched); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
	// What dk reviews whatever the score; a directory counts only at the root.
	for path, want := range map[string]string{"SPEC.md": "dk", "AGENTS.md": "dk", "hooks/hooks.json": "dk", "bin/sdlc": "dk", ".github/workflows/check.yml": "dk",
		"Makefile": "dk", "cmd/cc/main.go": "", "docs/.claude/x": "", ".claude-plugin/plugin.json": ""} {
		if got := reviewer(pr{Files: []file{{Path: path, Additions: 1}}}, nil); got != want {
			t.Errorf("%s: got %q, want %q", path, got, want)
		}
	}
}

// A bot's review is a review object from its login. Its comment is not
// one: an out-of-budget notice arrives as a comment and must not pass.
func TestAwaits(t *testing.T) {
	medium := pr{Score: at(0.3), Files: []file{{Path: "cmd/sdlc/next.go", Additions: 60}}}
	with := func(comments, reviews []say) pr {
		p := medium
		p.Comments, p.Reviews = comments, reviews
		return p
	}
	ask := by("dkoosis", cubic.ask)
	tests := []struct {
		name      string
		pr        pr
		wantBot   string
		wantAsked bool
	}{
		{"not asked", medium, "cubic", false},
		{"asked", with([]say{ask}, nil), "cubic", true},
		{"the bot commented: still waiting", with([]say{ask, by(cubic.login, "cubic can't start this review")}, nil), "cubic", true},
		{"the bot reviewed: no one", with([]say{ask}, []say{by(cubic.login, "")}), "", false},
		{"another bot reviewed: no one", with(nil, []say{by(codex.login, "")}), "", false},
		{"dk reviewed: still the bot", with(nil, []say{by("dkoosis", "")}), "cubic", false},
	}
	for _, tt := range tests {
		b, asked, ok := awaits(tt.pr, nil)
		if b.name != tt.wantBot || asked != tt.wantAsked || ok != (tt.wantBot != "") {
			t.Errorf("%s: got %q asked=%v ok=%v", tt.name, b.name, asked, ok)
		}
	}
}

// A reviewer is benched until its day; a day that has come frees it.
func TestBenched(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	now := time.Date(2026, 10, 2, 12, 0, 0, 0, time.UTC)
	if got := benched(now); len(got) != 0 {
		t.Errorf("no file: got %v", got)
	}
	if err := os.MkdirAll(filepath.Join(dir, "sdlc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(benchFile(), []byte("cubic\t2026-10-23\ncodex\t2026-10-02\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := benched(now); !got["cubic"] || got["codex"] {
		t.Errorf("got %v, want cubic only", got)
	}
}
