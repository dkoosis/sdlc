package main

import (
	"strings"
	"testing"
)

// A change touching the sensitive list goes to dk, naming what it touched;
// anything else is light. File type decides nothing.
func TestReviewPath(t *testing.T) {
	tests := []struct {
		name  string
		files []string
		want  string
		names string
	}{
		{"code only", []string{"cmd/sdlc/next.go"}, light, ""},
		{"tracker only", []string{".beads/issues.jsonl"}, toMain, "no PR"},
		{"tracker and code", []string{".beads/issues.jsonl", "cmd/sdlc/main.go"}, light, ""},
		{"docs outside the list", []string{"README.md", "docs/notes.md"}, light, ""},
		{"steering text", []string{"cmd/sdlc/next.go", agents}, dkPath, "AGENTS.md (steers agents)"},
		{"a skill anywhere", []string{"skills/x/SKILL.md"}, dkPath, "skills/x/SKILL.md"},
		{"under a listed directory", []string{".github/workflows/check.yml"}, dkPath, ".github/workflows/check.yml"},
		{"a directory only at the root", []string{"docs/.claude/x"}, light, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, why := reviewPath(tt.files, measure{}, nil)
			if p != tt.want || !strings.Contains(why, tt.names) {
				t.Errorf("reviewPath = %s: %s; want %s naming %q", p, why, tt.want, tt.names)
			}
		})
	}
}

// A change bigger or farther-reaching than most recent changes on main goes
// deep, naming the measure; sensitive still wins; too little history calls
// nothing big.
func TestBigOrFar(t *testing.T) {
	code := []string{"a.go"}
	hist := []measure{{10, 1, 0}, {20, 2, 1}, {40, 2, 1}, {80, 3, 2}, {30, 1, 0}, {50, 2, 3}, {15, 1, 1}, {60, 4, 2}}
	tests := []struct {
		name  string
		files []string
		m     measure
		hist  []measure
		want  string
		names string
	}{
		{"usual", code, measure{30, 2, 1}, hist, light, ""},
		{"many lines", code, measure{200, 2, 1}, hist, deep, "200 lines changed"},
		{"many files", code, measure{30, 6, 1}, hist, deep, "6 files changed"},
		{"far-reaching", code, measure{30, 1, 9}, hist, deep, "9 files that depend on it"},
		{"sensitive wins", []string{agents}, measure{200, 6, 9}, hist, dkPath, agents},
		{"little history", code, measure{200, 6, 9}, hist[:3], light, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, why := reviewPath(tt.files, tt.m, tt.hist)
			if p != tt.want || !strings.Contains(why, tt.names) {
				t.Errorf("reviewPath = %s: %s; want %s naming %q", p, why, tt.want, tt.names)
			}
		})
	}
}

// reviewers.tsv gives every path a reviewer; a benched one is skipped until
// its date passes; the dk path says dk merges.
func TestReviewers(t *testing.T) {
	rs, err := loadReviewers("../..")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{light, deep, dkPath} {
		if len(available(rs, p, "2026-01-01")) == 0 {
			t.Errorf("path %s has no reviewer in reviewers.tsv", p)
		}
	}
	rs = []reviewer{{name: "a", paths: []string{deep}, benched: "2026-06-01"}, {name: "b", paths: []string{deep}, benched: "-"}}
	if got := available(rs, deep, "2026-05-01"); len(got) != 1 || got[0].name != "b" {
		t.Errorf("available while a is benched = %v; want b only", got)
	}
	if got := available(rs, deep, "2026-07-01"); len(got) != 2 {
		t.Errorf("available after the bench = %v; want a and b", got)
	}
	if got := reviewerLine(rs, dkPath); !strings.Contains(got, "dk merges") {
		t.Errorf("reviewerLine(dk) = %q; want dk merges", got)
	}
}

// Any file list gets a path, and dk exactly when a file is on the sensitive
// list; no name can crash or bypass it.
func FuzzReviewPath(f *testing.F) {
	f.Add("cmd/sdlc/next.go", "")
	f.Add("AGENTS.md", "docs/.claude/x")
	f.Add(".github/", "")
	f.Fuzz(func(t *testing.T, a, b string) {
		files := []string{a, b}
		p, why := reviewPath(files, measure{}, nil)
		_, sa := sensitiveWhy(a)
		_, sb := sensitiveWhy(b)
		if p != toMain && (p == dkPath) != (sa || sb) || why == "" {
			t.Errorf("reviewPath(%q) = %s: %s; sensitive=%v,%v", files, p, why, sa, sb)
		}
	})
}
