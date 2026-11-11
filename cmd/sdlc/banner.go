package main

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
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
// dimmed; ▶ the next step and its stage, with why, dimmed, and ▶ the
// second step, when there is one; and the rules changed
// on main since dk last looked (rulesLines). Each bead ID links to
// it in strand and each PR number to it on GitHub. A step that
// writes an artifact names its skill after it. The glyphs carry the layout
// when color does not.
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
	if dirty || len(prs)+len(v.notes)+len(v.aside) > 0 {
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
	for _, n := range append(slices.Clip(v.notes), v.aside...) {
		fmt.Fprintf(&b, "%s\n", st.dim("! "+n))
	}
	for i, s := range []step{v.next, v.then} {
		if s.do == "" {
			continue
		}
		do, head := s.do, "Next"
		if s.skill != "" {
			do += " · /" + s.skill
		}
		if i == 0 {
			b.WriteString("\n")
		} else {
			head = "Then"
		}
		fmt.Fprintf(&b, "%s %s %s\n", st.gold("▶"), st.sgr("1", head+" ("+s.stage+"):"), do)
		fmt.Fprintf(&b, "  %s\n", st.dim(wrap("why: "+s.why, width-2, "  ")))
	}
	return b.String() + rulesLines(v.rules, st, width)
}

// rulesLines is the banner's last section, the rules changed on main
// since dk last looked, so he reads each after its merge and can veto it:
// a line each, "R16 in SPEC.md, #396:"
// and the rule's first line now, or "removed", cut to width; "" when none
// changed.
func rulesLines(rules []ruleChange, st style, width int) string {
	if len(rules) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n" + st.sgr("1", "Rules changed since you last looked") + "\n")
	for _, r := range rules {
		head := r.what
		if len(r.prs) > 0 {
			head += ", " + strings.Join(r.prs, ", ")
		}
		b.WriteString(clip(head+": "+r.text, width) + "\n")
	}
	return b.String()
}

// short is the banner dk sees at session start, seven parts: ★ the North Star,
// wrapped under the bar; ◼ the epic and its counts; the last recap, dimmed and
// wrapped; ⎇ the branch and each open PR's number and CI; ! the first note (an
// old copy, a source that could not answer) and how many more, dimmed, but not
// the bot notes and leftovers (aside); ▶ the next step, wrapped; its why,
// dimmed and wrapped. The epic, branch and note lines are clipped to width.
// A part with nothing to say is left out. Below them, the rules changed on
// main since dk last looked (rulesLines), a line each: dk reads each rule
// after its merge. The session's context gets the
// whole banner, so the agent can name what dk does not see, and bare sdlc
// prints it for dk.
func short(v view, st style, width int) string {
	var b strings.Builder
	b.WriteString(starBar(v.star, st, width))
	if e := v.epic; e != nil {
		counts := fmt.Sprintf(" (%d merged · %d in review · %d to build) ", e.merged, e.review, e.build)
		if width-2-utf8.RuneCountInString(counts+e.id) < 10 { // a narrow terminal keeps the title
			counts = " "
		}
		title := clip(e.title, width-2-utf8.RuneCountInString(counts+e.id))
		fmt.Fprintf(&b, "◼ %s%s%s\n", title, counts, st.dim(st.link(strand(v.repo, e.id), e.id)))
	}
	if v.recap != "" {
		b.WriteString(st.dim(indented(v.recap, width)) + "\n")
	}
	w := v.work
	if w.branch != branchMain || w.changed+w.pending > 0 || len(v.prs) > 0 {
		head := "⎇ " + w.branch
		if w.changed+w.pending > 0 {
			head += fmt.Sprintf(" · %d changed · %d not pushed", w.changed, w.pending)
		}
		head = clip(head, width-len(" · +99 PRs"))
		line, n := head, utf8.RuneCountInString(head)
		var lineSb225 strings.Builder
		for i := range v.prs {
			p := &v.prs[i]
			num, ci := "#"+strconv.Itoa(p.Number), " CI "+p.ci()
			if n+3+len(num+ci) > width-len(" · +99 PRs") {
				fmt.Fprintf(&lineSb225, " · +%d PRs", len(v.prs)-i)
				break
			}
			lineSb225.WriteString(" · " + st.link(p.URL, num) + ci)
			n += 3 + len(num+ci)
		}
		line += lineSb225.String()
		b.WriteString(line + "\n")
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
	if v.next.do != "" {
		do := v.next.do
		if v.next.skill != "" {
			do += " · /" + v.next.skill
		}
		head := "Next (" + v.next.stage + "):"
		fmt.Fprintf(&b, "%s %s %s\n", st.gold("▶"), st.sgr("1", head), wrap(do, width-3-len(head), "  "))
		b.WriteString(st.dim(indented("why: "+v.next.why, width)) + "\n")
	}
	return b.String() + rulesLines(v.rules, st, width)
}

// clip is s cut to width runes, ending in … when it was longer.
func clip(s string, width int) string {
	if utf8.RuneCountInString(s) <= width {
		return s
	}
	return string([]rune(s)[:max(width-1, 0)]) + "…"
}

// starBar is the North Star wrapped to width, the gold bar on each line
// and each line a link to its note.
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
	for i, w := range strings.Fields(s) {
		switch {
		case i > 0 && n+1+utf8.RuneCountInString(w) > width:
			b.WriteString("\n" + indent)
			n = 0
		case i > 0:
			b.WriteString(" ")
			n++
		}
		b.WriteString(w)
		n += utf8.RuneCountInString(w)
	}
	return b.String()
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
