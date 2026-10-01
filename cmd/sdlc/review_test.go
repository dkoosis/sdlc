package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A PR that changes code is asked of the best reviewer with budget left,
// once; a reviewer that is benched, refuses or goes silent is passed over;
// with none left, or no code changed, no one is asked or waited for.
func TestRoute(t *testing.T) {
	var (
		now  = time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
		code = []file{{Path: "cmd/sdlc/next.go"}, {Path: "README.md"}}
		said = func(login, body string, ago time.Duration) say {
			s := say{Body: body, At: now.Add(-ago)}
			s.Author.Login = login
			return s
		}
		askCubic = said("dkoosis", "@cubic-dev-ai review this PR", time.Minute)
		askCodex = said("dkoosis", "@codex review", time.Minute)
		limit    = said("cubic-dev-ai", "@dkoosis cubic can't start this review because your workspace has reached its monthly review limit. Reviews resume on 23 October 2026 (in 22 days).", 0)
	)
	tests := []struct {
		name    string
		pr      pr
		benched []string
		ask     string
		wait    string
		refused int
	}{
		{"code, no one asked: ask the best", pr{Files: code}, nil, "cubic", "", 0},
		{"only markdown and config: no one", pr{Files: []file{{Path: "README.md"}, {Path: ".claude-plugin/plugin.json"}}}, nil, "", "", 0},
		{"asked, no answer yet: wait", pr{Files: code, Comments: []say{askCubic}}, nil, "", "cubic", 0},
		{"asked, only its placeholder: wait", pr{Files: code, Comments: []say{askCubic, said("cubic-dev-ai", "I have started the AI code review. It will take a few minutes.", 0)}}, nil, "", "cubic", 0},
		{"its review arrived: done", pr{Files: code, Comments: []say{askCubic}, Reviews: []say{said("cubic-dev-ai", "", 0)}}, nil, "", "", 0},
		{"a clean pass leaves only its check: done", pr{Files: code, Comments: []say{askCubic}, Checks: []check{{Name: "cubic · AI code reviewer", Status: "COMPLETED"}}}, nil, "", "", 0},
		{"its check with no ask is not a review", pr{Files: code, Checks: []check{{Name: "cubic · AI code reviewer", Status: "COMPLETED"}}}, nil, "cubic", "", 0},
		{"the best is benched: ask the next", pr{Files: code}, []string{"cubic"}, "codex", "", 0},
		{"it answers out of budget: bench it, ask the next", pr{Files: code, Comments: []say{askCubic, limit}}, nil, "codex", "", 1},
		{"silent for half an hour: ask the next", pr{Files: code, Comments: []say{said("dkoosis", "@cubic-dev-ai review this PR", 31*time.Minute)}}, nil, "codex", "", 0},
		{"every reviewer benched: no one, no wait", pr{Files: code}, []string{"cubic", "codex"}, "", "", 0},
		{"one reviewer a PR: reviewed by the second, the first is not asked", pr{Files: code, Comments: []say{askCodex, said("chatgpt-codex-connector[bot]", "Codex Review: Didn't find any major issues.", 0)}}, nil, "", "", 0},
	}
	for _, tt := range tests {
		off := map[string]bool{}
		for _, b := range tt.benched {
			off[b] = true
		}
		ask, wait, refused := route(tt.pr, off, now)
		got := ""
		if ask != nil {
			got = ask.name
		}
		if got != tt.ask || wait != tt.wait || len(refused) != tt.refused {
			t.Errorf("%s: ask %q, wait %q, refused %v; want ask %q, wait %q, %d refused", tt.name, got, wait, refused, tt.ask, tt.wait, tt.refused)
		}
	}
}

// A bench lasts until the day the refusal names, or 7 days when it names none.
func TestBenchUntil(t *testing.T) {
	now := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	dated := say{Body: "reached its monthly review limit. Reviews resume on 23 October 2026 (in 22 days)."}
	dated.Author.Login = "cubic-dev-ai"
	if got := bots[0].benchUntil(pr{Comments: []say{dated}}, now); got != "2026-10-23" {
		t.Errorf("benchUntil(a dated refusal) = %s, want 2026-10-23", got)
	}
	if got := bots[1].benchUntil(pr{Comments: []say{dated}}, now); got != "2026-10-08" {
		t.Errorf("benchUntil(no date of its own) = %s, want 2026-10-08", got)
	}
}

// A reviewer is benched until its date, and no longer.
func TestBenched(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	if err := os.MkdirAll(filepath.Dir(benchFile()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(benchFile(), []byte("cubic\t2026-10-08\ncodex\t2026-10-01\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	off := benched(time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC))
	if !off["cubic"] || off["codex"] {
		t.Errorf("benched on 2026-10-01 = %v, want cubic only", off)
	}
}
