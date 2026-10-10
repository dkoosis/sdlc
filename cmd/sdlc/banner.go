package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// style is how much terminal styling the banner may use.
type style int

const (
	plain style = iota // no escape codes
	bold               // NO_COLOR: bold only
	color              // house palette (css:cli): gold 179, grey 245
)

// sgr wraps s in an SGR sequence when the style allows it.
func (st style) sgr(code, s string) string {
	if st == plain || (st == bold && code != "1") {
		return s
	}
	return "\033[" + code + "m" + s + "\033[0m"
}

// bannerStyle is color, or bold only under NO_COLOR. The banner is for dk,
// so it is styled even when captured by a hook or a ! command.
func bannerStyle() style {
	if os.Getenv("NO_COLOR") != "" {
		return bold
	}
	return color
}

// strip renders the stage strip: ▪ for done and current, ▫ for not started.
// Color (sage done, gold current) and a bold name mark where the epic is;
// the glyphs alone show how far it has come.
func strip(stage string, st style) string {
	cur := slices.Index(stages, stage)
	parts := make([]string, len(stages))
	for i, s := range stages {
		switch {
		case i < cur:
			parts[i] = st.sgr("38;5;108", "▪ "+s)
		case i == cur:
			parts[i] = st.sgr("38;5;179", "▪ "+st.sgr("1", s))
		default:
			parts[i] = st.sgr("38;5;245", "▫ "+s)
		}
	}
	return strings.Join(parts, "  ")
}

// banner is the report laid out to scan: ▌ the North Star, the bar on every wrapped line; ◼ the
// epic and how many of its beads are closed; its brief's line; its stage strip; the last
// handoff, dimmed, or with no epic open, ◻ the closed bead with the last
// handoff and that handoff whole; ◼ each other open epic, its stage and its
// brief's line; ○ each open bead with no open epic; ⎇ the branch, when it is not a clean main;
// ◇ each open PR; ! each source that could not answer,
// dimmed; ▶ the next step and its stage, with why, dimmed. A step that
// writes an artifact names its skill after it. The glyphs carry the layout when color does not.
func banner(v view, st style, width int) string {
	var b strings.Builder
	for i, line := range strings.Split(wrap(v.star, width-4, ""), "\n") {
		if i == 0 {
			line = "★ " + line
		} else {
			line = "  " + line
		}
		fmt.Fprintf(&b, "%s %s\n", st.sgr("38;5;179", "▌"), st.sgr("1", line))
	}
	if e := v.epic; e != nil {
		fmt.Fprintf(&b, "\n◼ %s (%d/%d) %s\n", e.title, e.closed, e.total, st.sgr("38;5;245", e.id))
		b.WriteString(briefLines(e.brief, width))
		fmt.Fprintf(&b, "  %s\n", strip(e.stage, st))
		if e.handoff != "" {
			b.WriteString(handoffLines(e.handoff, st, width))
		}
	}
	if e := v.last; v.epic == nil && e != nil {
		fmt.Fprintf(&b, "\n◻ %s (closed) %s\n", e.title, st.sgr("38;5;245", e.id))
		b.WriteString(handoffLines(e.handoff, st, width))
	}
	if len(v.epics)+len(v.drift) > 0 {
		b.WriteString("\n")
	}
	for _, e := range v.epics {
		fmt.Fprintf(&b, "◼ %s (%s) %s\n", e.title, e.stage, st.sgr("38;5;245", e.id))
		b.WriteString(briefLines(e.brief, width))
	}
	for _, d := range v.drift {
		fmt.Fprintf(&b, "○ %s (no open epic) %s\n", d.Title, st.sgr("38;5;245", d.ID))
	}
	w := v.work
	dirty := w.branch != "main" || w.changed+w.pending > 0
	if dirty || len(v.prs)+len(v.notes) > 0 {
		b.WriteString("\n")
	}
	if dirty {
		fmt.Fprintf(&b, "⎇ %s · changed files: %d · commits not pushed: %d\n", w.branch, w.changed, w.pending)
	}
	for _, p := range v.prs {
		fmt.Fprintf(&b, "◇ #%d %s\n", p.Number, wrap(p.Title+" · CI "+p.ci()+review(p), width-4-len(strconv.Itoa(p.Number)), "  "))
	}
	for _, n := range v.notes {
		fmt.Fprintf(&b, "%s\n", st.sgr("38;5;245", "! "+n))
	}
	do := v.next.do
	if v.next.skill != "" {
		do += " · /sdlc:" + v.next.skill
	}
	fmt.Fprintf(&b, "\n%s %s %s\n", st.sgr("38;5;179", "▶"), st.sgr("1", "Next ("+v.next.stage+"):"), do)
	fmt.Fprintf(&b, "  %s\n", st.sgr("38;5;245", wrap("why: "+v.next.why, width-2, "  ")))
	return b.String()
}

// briefLines is an epic's brief line, wrapped under itself; nothing when it
// has none.
func briefLines(brief string, width int) string {
	if brief == "" {
		return ""
	}
	return "  " + wrap(brief, width-2, "  ") + "\n"
}

// handoffLines is a handoff, dimmed: each answer on its own line, its label
// first, wrapped under itself. One in the old one-paragraph form, which
// does not open "handoff:" on a line of its own, is one block.
func handoffLines(h string, st style, width int) string {
	indent, lines := "  ", []string{h}
	if strings.HasPrefix(h, "handoff:\n") {
		indent, lines = "    ", strings.Split(h, "\n")
	}
	var b strings.Builder
	for _, line := range lines {
		fmt.Fprintf(&b, "  %s\n", st.sgr("38;5;245", wrap(line, width-len(indent), indent)))
	}
	return b.String()
}

// review is the PR's review state, when it has one.
func review(p pr) string {
	switch p.ReviewDecision {
	case "CHANGES_REQUESTED":
		return " · changes requested"
	case "APPROVED":
		return " · approved"
	}
	return ""
}

// wrap breaks s into lines of at most width runes, starting each line
// after the first with indent.
func wrap(s string, width int, indent string) string {
	var b strings.Builder
	n := 0
	for i, w := range strings.Fields(s) {
		switch {
		case i > 0 && n+1+visible(w) > width:
			b.WriteString("\n" + indent)
			n = 0
		case i > 0:
			b.WriteString(" ")
			n++
		}
		b.WriteString(w)
		n += visible(w)
	}
	return b.String()
}

// termEscapes is every terminal escape a word may carry: a CSI colour or an
// OSC 8 hyperlink; they take no columns.
var termEscapes = regexp.MustCompile("\x1b\\[[0-9;]*m|\x1b]8;;[^\x1b]*\x1b\\\\")

// visible is the columns a word fills on screen.
func visible(w string) int {
	return len([]rune(termEscapes.ReplaceAllString(w, "")))
}

// termWidth is the width the banner may fill: dk's terminal less Claude
// Code's indent, or 80 when there is no terminal to ask. A hook has no
// terminal of its own, so it asks the nearest ancestor's (Claude Code's).
func termWidth(ctx context.Context) int {
	tty := "/dev/tty"
	for pid := os.Getppid(); pid > 1; {
		if n, ok := ttyCols(ctx, tty); ok {
			return n - 6
		}
		out, err := command(ctx, "ps", "-o", "tty=,ppid=", "-p", strconv.Itoa(pid))
		name, parent, _ := strings.Cut(out, " ")
		if err != nil {
			break
		}
		tty = "/dev/" + name
		pid, _ = strconv.Atoi(strings.TrimSpace(parent))
	}
	return 80
}

// ttyCols asks the terminal at path how many columns it has.
func ttyCols(ctx context.Context, path string) (int, bool) {
	tty, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer func() { _ = tty.Close() }()
	cmd := exec.CommandContext(ctx, "stty", "size")
	cmd.Stdin = tty
	out, err := cmd.Output()
	if err != nil {
		return 0, false
	}
	_, cols, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
	n, err := strconv.Atoi(cols)
	return n, err == nil && n >= 40
}
