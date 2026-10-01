package main

import "testing"

func TestFixIn(t *testing.T) {
	p := pr{Number: 3, Files: []file{{Path: "cmd/sdloop/main.go"}, {Path: "AGENTS.md"}}}
	tests := []struct{ name, log, want string }{
		{"no fixes", "", clean},
		{"fix elsewhere", "\x00abc fix: typo\n\nMakefile\n", clean},
		{"a path with a space is not a commit", "\x00abc fix: a\n\ndocs/a b.md\n\ncmd/sdloop/main.go\n", "fixed by abc fix: a"},
		{"fix to its file", "\x00abc fix: report (sdloop-x)\n\ncmd/sdloop/main.go\n", "fixed by abc fix: report (sdloop-x)"},
		{"its own merge is not a fix", "\x00abc fix: thing (#3)\n\nAGENTS.md\n", clean},
		{"second commit hits", "\x00abc fix: a\n\nMakefile\n\n\x00def fix: b\n\nAGENTS.md\n", "fixed by def fix: b"},
	}
	for _, tt := range tests {
		if got := fixIn(tt.log, p); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}
