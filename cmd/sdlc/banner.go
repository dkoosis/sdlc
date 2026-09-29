package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// stages is the map, in order (assignment.md, The map).
var stages = []string{discover, plan, build, "test", "ship", "learn"}

// style is how much terminal styling the banner may use.
type style int

const (
	plain style = iota // piped: no escape codes
	bold               // NO_COLOR on a terminal: bold only
	color              // house palette (css:cli): sage 108, gold 179
)

// sgr wraps s in an SGR sequence when the style allows it.
func (st style) sgr(code, s string) string {
	if st == plain || (st == bold && code != "1") {
		return s
	}
	return "\033[" + code + "m" + s + "\033[0m"
}

// strip renders the stage strip: ◼ for done and current, ◻ for not
// started. Color (sage done, gold current) and a bold name mark where the
// epic is; the glyphs alone show how far it has come.
func strip(stage string, st style) string {
	cur := slices.Index(stages, stage)
	parts := make([]string, len(stages))
	for i, s := range stages {
		name := strings.ToUpper(s[:1]) + s[1:]
		switch {
		case i < cur:
			parts[i] = st.sgr("38;5;108", "◼ "+name)
		case i == cur:
			parts[i] = st.sgr("38;5;179", "◼ ") + st.sgr("1", name)
		default:
			parts[i] = st.sgr("38;5;245", "◻ "+name)
		}
	}
	return strings.Join(parts, "  ")
}

// banner is the engine's answer for dk.
func banner(v view, star string, st style) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s\n\n", st.sgr("38;5;179", "▌"), star)
	fmt.Fprintf(&b, "◼ Epic: %s\n", v.Epic.Title)
	fmt.Fprintf(&b, "  %s\n", strip(v.A.Stage, st))
	fmt.Fprintf(&b, "  %d settled · %d open\n", len(v.A.Settled), len(v.A.Open))
	for _, q := range v.A.Open {
		fmt.Fprintf(&b, "  %s %s\n", st.sgr("38;5;174", "?"), q.Title)
	}
	if v.HasHandoff {
		fmt.Fprintf(&b, "  %s\n", st.sgr("38;5;245", v.Handoff.Text))
	}
	fmt.Fprintf(&b, "%s Next: %s\n", st.sgr("38;5;179", "▶"), v.A.Next)
	return b.String()
}

// northStar is the ★ headline of the repo's North Star in the vault, at
// <vault>/projects/<owner>/<repo>/NORTH_STAR.md (assignment.md, Settled).
func northStar(vault, root string) string {
	path := filepath.Join(vault, "projects", filepath.Base(filepath.Dir(root)), filepath.Base(root), "NORTH_STAR.md")
	src, err := os.ReadFile(path)
	if err != nil {
		return filepath.Base(root) + ": no North Star in the vault"
	}
	for line := range strings.Lines(string(src)) {
		if rest, ok := strings.CutPrefix(line, "★"); ok {
			return strings.Trim(strings.TrimSpace(rest), "*")
		}
	}
	return filepath.Base(root) + ": the North Star has no ★ headline"
}
