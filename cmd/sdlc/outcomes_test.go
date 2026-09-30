package main

import "testing"

func TestFixIn(t *testing.T) {
	p := pr{Number: 3, Files: []file{{Path: "cmd/sdlc/main.go"}, {Path: "AGENTS.md"}}}
	tests := []struct{ name, log, want string }{
		{"no fixes", "", clean},
		{"fix elsewhere", "abc fix: typo\n\nMakefile\n", clean},
		{"fix to its file", "abc fix: report (sdloop-x)\n\ncmd/sdlc/main.go\n", "fixed by abc fix: report (sdloop-x)"},
		{"its own merge is not a fix", "abc fix: thing (#3)\n\nAGENTS.md\n", clean},
		{"second commit hits", "abc fix: a\n\nMakefile\n\ndef fix: b\n\nAGENTS.md\n", "fixed by def fix: b"},
	}
	for _, tt := range tests {
		if got := fixIn(tt.log, p); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}
