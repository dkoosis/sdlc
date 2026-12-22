package main

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// style is how much terminal styling the banner may use.
type style int

const (
	plain style = iota // no escape codes
	bold               // NO_COLOR: bold only
	color              // house palette (css:cli): gold 179, grey 245
)

// sgr wraps each line of s in an SGR sequence when the style allows it, so
// a wrapped line keeps its style where the terminal resets at a newline.
func (st style) sgr(code, s string) string {
	if st == plain || (st == bold && code != "1") {
		return s
	}
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = "\033[" + code + "m" + l + "\033[0m"
	}
	return strings.Join(lines, "\n")
}

func (st style) gold(s string) string { return st.sgr("38;5;179", s) }
func (st style) dim(s string) string  { return st.sgr("38;5;245", s) }

// link wraps text in an OSC 8 hyperlink to url, written the way the status
// line writes its strand links; none when the style is plain or there is no url.
func (st style) link(url, text string) string {
	if st == plain || url == "" {
		return text
	}
	return "\x1b]8;;" + url + "\a" + text + "\x1b]8;;\a"
}

// strandBase is strand's address: $STRAND_URL, else its default port.
func strandBase() string {
	if base := os.Getenv("STRAND_URL"); base != "" {
		return strings.TrimRight(base, "/")
	}
	return "http://127.0.0.1:7777"
}

// strand is the URL that opens bead id of the repo at root in strand.
func strand(root, id string) string {
	return strandBase() + "/?repo=" + strings.ReplaceAll(url.QueryEscape(root), "+", "%20") + "&bead=" + url.QueryEscape(id)
}

// bannerStyle is color, or bold only under NO_COLOR. The banner is for dk,
// so it is styled even when captured by a hook or a ! command.
func bannerStyle() style {
	if os.Getenv("NO_COLOR") != "" {
		return bold
	}
	return color
}

// banner is the report laid out to scan: ⚠ first, that this sdlc is an
// old copy, when it is; ▌ the North Star, the bar on
// every wrapped line and each line a link to its note; ◼ the epic and how
// many of its beads are merged, in review and to build; its goal's line; the last
// session's recap, dimmed, under the epic or alone; ◼ each other open epic and its
// goal's line; under "Other open work", ○ each open bead with no open epic,
// with its open PR when it has one; ⎇ the branch, when it is not a clean
// main, and its counts that are not zero; ◇ each other open PR, with how
// long it has been open; ! each
// source that could not answer,
// dimmed; ▶ the next step and ▶ the second, when there is one (stepLines);
// and the Todo line (todoLine). Each bead ID links to it in strand and each
// PR number to it on GitHub. The glyphs carry the layout when color does not.
func banner(v view, st style, width int) string {
	var b strings.Builder
	if v.stale != "" {
		fmt.Fprintf(&b, "%s %s\n\n", st.gold("⚠"), st.sgr("1", wrap(v.stale, width-2, "  ")))
	}
	b.WriteString(starBar(v.star, st, width))
	if e := v.epic; e != nil {
		fmt.Fprintf(&b, "\n◼ %s (%d merged · %d in review · %d to build) %s\n", e.title, e.merged, e.review, e.build, st.dim(st.link(strand(v.repo, e.id), e.id)))
		b.WriteString(goalLines(e.goal, width))
	} else if v.recap != "" {
		b.WriteString("\n")
	}
	if v.recap != "" {
		b.WriteString(st.dim(indented(v.recap, width)) + "\n")
	}
	if len(v.epics)+len(v.drift) > 0 {
		b.WriteString("\n")
	}
	for _, e := range v.epics {
		fmt.Fprintf(&b, "◼ %s %s\n", e.title, st.dim(st.link(strand(v.repo, e.id), e.id)))
		b.WriteString(goalLines(e.goal, width))
	}
	if len(v.drift) > 0 {
		b.WriteString("Other open work\n")
	}
	prs := slices.Clone(v.prs) // the open PRs no loose bead carries
	for id := range v.drift {
		d := &v.drift[id]
		line := "○ " + d.Title + " " + st.dim(st.link(strand(v.repo, d.ID), d.ID))
		if p := prFor(v.prs, d.ID); p != nil {
			line += " · " + st.link(p.URL, "#"+strconv.Itoa(p.Number)) + " CI " + p.ci() + review(*p)
			prs = slices.DeleteFunc(prs, func(q pr) bool { return q.Number == p.Number })
		}
		b.WriteString(line + "\n")
	}
	w := v.work
	dirty := w.branch != branchMain || w.changed+w.pending > 0
	if dirty || len(prs)+len(v.notes)+len(v.health)+len(v.aside) > 0 {
		b.WriteString("\n")
	}
	if dirty {
		line := "⎇ " + w.branch
		if w.changed > 0 {
			line += " · changed files: " + strconv.Itoa(w.changed)
		}
		if w.pending > 0 {
			line += " · commits not pushed: " + strconv.Itoa(w.pending)
		}
		b.WriteString(line + "\n")
	}
	for ip := range prs {
		p := &prs[ip]
		fmt.Fprintf(&b, "◇ %s %s\n", st.link(p.URL, "#"+strconv.Itoa(p.Number)), wrap(p.Title+" · CI "+p.ci()+review(*p)+age(*p, time.Now()), width-4-len(strconv.Itoa(p.Number)), "  "))
	}
	for _, n := range v.notes {
		fmt.Fprintf(&b, "%s\n", st.dim("! "+n))
	}
	for _, n := range v.health {
		if n[1] == healthMore { // clipped here too, so the agent's context does not carry it all
			n[0] = clip(n[0], healthRunMax)
		}
		fmt.Fprintf(&b, "%s\n", st.dim("! "+n[0]+n[1]))
	}
	for _, n := range v.aside {
		fmt.Fprintf(&b, "%s\n", st.dim("! "+n))
	}
	if v.next.do != "" {
		b.WriteString("\n")
	}
	b.WriteString(stepLines(v, st, width) + todoLine(v.todo, v.meeting, st, width))
	return b.String()
}

// short is the banner dk sees at session start, four parts: ★ the North
// Star, wrapped under the bar; the last recap, dimmed and wrapped, else the
// page's standing line (reports); ! the first note (an old copy, a source
// that could not answer) and how many more, dimmed, but not the bot notes
// and leftovers (aside), then the health lines (healthNotes), each wrapped whole unless it has a tail to keep (a count, or the pointer to sdlc status on a long run note), when it is clipped to one line with the tail kept; and the ▶ lines (stepLines). The epic, branch and
// PR lines stay in the whole report, which the session's context gets and
// bare sdlc prints, so dk's attention goes to the goal and the step. A part
// with nothing to say is left out. Under the ▶ lines, the Todo line
// (todoLine).
func short(v view, st style, width int) string {
	var b strings.Builder
	b.WriteString(starBar(v.star, st, width))
	if v.recap != "" {
		b.WriteString(st.dim(indented(v.recap, width)) + "\n")
	}
	notes := v.notes
	if v.stale != "" {
		notes = append([]string{v.stale}, notes...)
	}
	if len(notes) > 0 {
		count := ""
		if len(notes) > 1 {
			count = fmt.Sprintf(" (+%d more)", len(notes)-1)
		}
		b.WriteString(st.dim(clip("! "+notes[0], width-len(count))+count) + "\n")
	}
	for _, n := range v.health {
		if n[1] == "" { // nothing to keep at its end: dk reads it whole
			b.WriteString(st.dim("! "+wrap(n[0], width-2, "  ")) + "\n")
			continue
		}
		b.WriteString(st.dim(clip("! "+n[0], width-len(n[1]))+n[1]) + "\n")
	}
	return b.String() + stepLines(v, st, width) + todoLine(v.todo, v.meeting, st, width)
}

// todoLine is the line under the ▶ lines, "  Todo: 2 · 14:00 Check-in
// with Acme", so dk sees what waits on him: the subject's open tasks,
// linked to them in RTM (todo), and today's meeting for its client
// (meeting), joined by " · ", or "" when it has neither.
func todoLine(todo link, meeting string, st style, width int) string {
	var parts []string
	if todo.text != "" {
		parts = append(parts, st.link(todo.url, todo.text))
	}
	if meeting != "" {
		parts = append(parts, meeting)
	}
	if len(parts) == 0 {
		return ""
	}
	return indented(strings.Join(parts, " · "), width) + "\n"
}

// stepLines is the ▶ line for the next step, when there is one (stepLine).
func stepLines(v view, st style, width int) string {
	if v.next.do == "" {
		return ""
	}
	return stepLine(v.next.stage, v.next.why, v.next.do, st, width)
}

// stepLine is a step as one line that reads as a calculation, "▶ build ·
// nothing in progress, acme-12 is ready  →  start acme-12: ledger check runs
// nightly": the stage and the state the rule matched, in bold, an arrow and
// the step. sdlc reads the state fresh each run and takes the first rule
// that matches, so a state that is not so is dk's to catch. Past width it
// wraps under its state.
func stepLine(stage, state, do string, st style, width int) string {
	head := strings.Fields(stage + " · " + state)
	words := append(append(slices.Clone(head), "→"), fields(do)...)
	type line struct{ head, rest string } // the bold part and the rest
	lines := []line{{}}
	n := 0
	for i, w := range words {
		gap := " "
		if i == len(head) || i == len(head)+1 { // around the arrow
			gap = "  "
		}
		switch {
		case i > 0 && n+len(gap)+visible(w) > width-2:
			lines = append(lines, line{})
			n = 0
		case i > 0:
			w = gap + w
			n += len(gap)
		}
		l := &lines[len(lines)-1]
		if i < len(head) {
			l.head += w
		} else {
			l.rest += w
		}
		n += visible(strings.TrimLeft(w, " "))
	}
	var b strings.Builder
	for i, l := range lines {
		lead := "  "
		if i == 0 {
			lead = st.gold("▶") + " "
		}
		if l.head != "" {
			l.head = st.sgr("1", l.head)
		}
		b.WriteString(lead + l.head + l.rest + "\n")
	}
	return b.String()
}

// skillNote names the skill that writes the artifact step s produces, for
// the session's context: the ▶ line leaves it out, as dk's attention does
// not need it.
func skillNote(s step) string {
	if s.skill == "" {
		return ""
	}
	return "The next step's skill: /" + s.skill + "\n"
}

// clip is s cut to width runes, ending in … when it was longer.
func clip(s string, width int) string {
	if utf8.RuneCountInString(s) <= width {
		return s
	}
	return string([]rune(s)[:max(width-1, 0)]) + "…"
}

// starBar is the North Star wrapped to width, the gold bar on each line
// and each line a link to its note, then its paragraph, when it has one,
// wrapped under it in plain weight inside the same bar (sdlc-2ers).
func starBar(star link, st style, width int) string {
	var b strings.Builder
	for i, line := range strings.Split(wrap(star.text, width-4, ""), "\n") {
		line = st.link(star.url, line)
		if i == 0 {
			line = "★ " + line
		} else {
			line = "  " + line
		}
		fmt.Fprintf(&b, "%s %s\n", st.gold("▌"), st.sgr("1", line))
	}
	if star.para != "" { // plain weight, so the headline stays the line seen first
		for line := range strings.SplitSeq(wrap(star.para, width-4, ""), "\n") {
			fmt.Fprintf(&b, "%s   %s\n", st.gold("▌"), line)
		}
	}
	return b.String()
}

// indented is s wrapped to width, every line indented two spaces.
func indented(s string, width int) string {
	return "  " + wrap(s, width-2, "  ")
}

// goalLines is an epic's goal line, wrapped under itself; nothing when it
// has none.
func goalLines(goal string, width int) string {
	if goal == "" {
		return ""
	}
	return indented(goal, width) + "\n"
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

// age is how long p has been open, " · open 5h" or " · open 2d", so a PR
// that has waited long is seen; "" when its opening was not read.
func age(p pr, now time.Time) string {
	switch open := now.Sub(p.CreatedAt); {
	case p.CreatedAt.IsZero():
		return ""
	case open < time.Hour:
		return " · open under 1h"
	case open < 24*time.Hour:
		return fmt.Sprintf(" · open %dh", int(open.Hours()))
	default:
		return fmt.Sprintf(" · open %dd", int(open.Hours()/24))
	}
}

// wrap breaks s into lines of at most width runes, starting each line
// after the first with indent.
func wrap(s string, width int, indent string) string {
	var b strings.Builder
	n := 0
	for i, w := range fields(s) {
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

// osc8 is an OSC 8 escape, which opens or closes a link and takes no room.
var osc8 = regexp.MustCompile("\x1b]8;;[^\a]*\a")

// fields is s's words, as strings.Fields has them, but an OSC 8 link stays
// one word, so wrapping never splits it.
func fields(s string) []string {
	var out []string
	open := false
	for f := range strings.FieldsSeq(s) {
		if open && len(out) > 0 { // open follows an append; nilaway cannot see that
			out[len(out)-1] += " " + f
		} else {
			out = append(out, f)
		}
		if len(osc8.FindAllString(f, -1))%2 == 1 {
			open = !open
		}
	}
	return out
}

// visible is how many runes of s take room on the line: its OSC 8 escapes
// take none.
func visible(s string) int {
	return utf8.RuneCountInString(osc8.ReplaceAllString(s, ""))
}

// termWidth is the width the banner may fill: dk's terminal, $COLUMNS when
// it is set, less Claude Code's indent, or 80 when there is no terminal to ask. A hook has no
// terminal of its own, so it asks the nearest ancestor's (Claude Code's).
func termWidth(ctx context.Context) int {
	if n, err := strconv.Atoi(os.Getenv("COLUMNS")); err == nil && n >= 40 {
		return n - 6
	}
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
