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
		{"docs outside the list", []string{"README.md", "docs/notes.md"}, light, ""},
		{"steering text", []string{"cmd/sdlc/next.go", "AGENTS.md"}, dkPath, "AGENTS.md (steers agents)"},
		{"a skill anywhere", []string{"skills/x/SKILL.md"}, dkPath, "skills/x/SKILL.md"},
		{"under a listed directory", []string{".github/workflows/check.yml"}, dkPath, ".github/workflows/check.yml"},
		{"a directory only at the root", []string{"docs/.claude/x"}, light, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, why := reviewPath(tt.files)
			if p != tt.want || !strings.Contains(why, tt.names) {
				t.Errorf("reviewPath = %s: %s; want %s naming %q", p, why, tt.want, tt.names)
			}
		})
	}
}
