package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Wrap is the end-of-session gate (SPEC.md, R2): it prints what
// the session changed since the epic's last handoff, then writes the
// handoff once the session has answered for it.
type Wrap struct {
	Where   string `help:"What landed and where things stand, with the command for anything that can change."`
	Added   string `help:"What was added, and what was removed or refused."`
	Aligned string `help:"Does the epic still serve the North Star, and why."`
	Next    string `help:"The likely next step."`
}

// emptyTree is git's empty tree, the base when no commit predates the session.
const emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

// gate is what wrap shows of a session.
type gate struct {
	lint                  string
	long                  []string // open beads whose titles a list cuts
	testsWas, testsNow    int
	filesWas, filesNow    int
	failed                map[string]int // nil when no transcript was found
	steerAdded, steerGone int
	steerFiles            int
	removed               []string // leftover ship worktrees wrap removed
}

// render lays the gate out one fact per line.
func (g gate) render() string {
	var b strings.Builder
	fmt.Fprintf(&b, "bd lint: %s\n", g.lint)
	if len(g.long) > 0 {
		fmt.Fprintf(&b, "titles over %d characters: %s\n", titleMax, strings.Join(g.long, ", "))
	}
	fmt.Fprintf(&b, "tests: %d → %d (%+d) · files: %d → %d (%+d)\n", g.testsWas, g.testsNow, g.testsNow-g.testsWas, g.filesWas, g.filesNow, g.filesNow-g.filesWas)
	switch {
	case g.failed == nil:
		b.WriteString("failed tools: no transcript found\n")
	case len(g.failed) == 0:
		b.WriteString("failed tools: none\n")
	default:
		var parts []string
		for _, name := range slices.Sorted(maps.Keys(g.failed)) {
			parts = append(parts, fmt.Sprintf("%s ×%d", name, g.failed[name]))
		}
		fmt.Fprintf(&b, "failed tools: %s\n", strings.Join(parts, ", "))
	}
	fmt.Fprintf(&b, "skills and rules: +%d −%d lines in %d files\n", g.steerAdded, g.steerGone, g.steerFiles)
	if len(g.removed) == 0 {
		b.WriteString("leftover worktrees: none\n")
	}
	for _, w := range g.removed {
		fmt.Fprintf(&b, "leftover worktree removed: %s\n", w)
	}
	return b.String()
}

// handoff is the comment wrap leaves on the epic, or which answers are
// blank. It starts "handoff:" so the next banner shows it.
func (w Wrap) handoff() (string, error) {
	var blank []string
	for _, a := range []struct{ flag, v string }{{"--where", w.Where}, {"--added", w.Added}, {"--aligned", w.Aligned}} {
		if strings.TrimSpace(a.v) == "" {
			blank = append(blank, a.flag)
		}
	}
	if len(blank) > 0 {
		return "", fmt.Errorf("no handoff written: answer %s", strings.Join(blank, ", "))
	}
	s := "handoff: " + strings.TrimSpace(w.Where) + " Added, removed or refused: " + strings.TrimSpace(w.Added) + " Still serves the North Star: " + strings.TrimSpace(w.Aligned)
	if n := strings.TrimSpace(w.Next); n != "" {
		s += " Next: " + n
	}
	return s, nil
}

// questions is what the session must answer before wrap writes the handoff.
const questions = `
Answer, then run wrap again with the answers:
  --where    what landed and where things stand
  --added    what was added, and what was removed or refused
  --aligned  does the epic still serve the North Star?
  --next     the likely next step (optional)
`

// wrap prints the gate for the current epic and, when the session has
// answered, writes the handoff. Answering some but not all refuses.
func (w Wrap) run(ctx context.Context, out io.Writer) error {
	epic, found, err := currentEpic(ctx)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("no epic is open to wrap")
	}
	s, err := epicState(ctx, epic)
	if err != nil {
		return err
	}
	since := epic.CreatedAt
	if h, ok := lastHandoff(s.comments); ok {
		since = h.CreatedAt
	}
	g, err := readGate(ctx, s, since)
	if err != nil {
		return err
	}
	if err := write(out, "wrap "+epic.ID+", since "+since+"\n"+g.render()); err != nil {
		return err
	}
	if w == (Wrap{}) {
		return write(out, questions)
	}
	text, err := w.handoff()
	if err != nil {
		return err
	}
	if _, err := command(ctx, "bd", "comments", "add", epic.ID, text); err != nil {
		return err
	}
	return write(out, "handoff written on "+epic.ID+"\n")
}

// readGate gathers the gate from bd, git and the session's transcript.
func readGate(ctx context.Context, s state, since string) (gate, error) {
	var g gate
	ids := make([]string, len(s.open))
	for i, b := range s.open {
		ids[i] = b.ID
		if tooLong(b.Title) {
			g.long = append(g.long, b.ID)
		}
	}
	g.lint = "no open beads"
	if len(ids) > 0 {
		out, _ := exec.CommandContext(ctx, "bd", append([]string{"lint"}, ids...)...).CombinedOutput()
		g.lint = strings.TrimSpace(string(out))
	}
	base, err := command(ctx, "git", "rev-list", "-1", "--before="+since, "HEAD")
	if err != nil {
		return g, err
	}
	if base == "" {
		base = emptyTree
	}
	was, _ := command(ctx, "git", "grep", "-c", "^func Test", base, "--", "*_test.go")
	now, _ := command(ctx, "git", "grep", "-c", "^func Test", "--", "*_test.go")
	g.testsWas, g.testsNow = sumCounts(was), sumCounts(now)
	files, err := command(ctx, "git", "ls-tree", "-r", "--name-only", base)
	if err != nil {
		return g, err
	}
	g.filesWas = lines(files)
	if files, err = command(ctx, "git", "ls-files"); err != nil {
		return g, err
	}
	g.filesNow = lines(files)
	numstat, err := command(ctx, "git", "diff", "--numstat", base, "--", "skills", "AGENTS.md", "CLAUDE.md", ".claude")
	if err != nil {
		return g, err
	}
	g.steerAdded, g.steerGone, g.steerFiles = sumNumstat(numstat)
	g.failed = transcriptFailures(ctx, since)
	porcelain, err := command(ctx, "git", "worktree", "list", "--porcelain")
	if err != nil {
		return g, err
	}
	for _, wt := range leftover(porcelain, tempDirs()) {
		if _, err := command(ctx, "git", "worktree", "remove", "--force", "--force", wt); err != nil {
			return g, err
		}
		g.removed = append(g.removed, wt)
	}
	return g, nil
}

// sumCounts adds the counts in git grep -c output, one "path:count" a line.
func sumCounts(out string) int {
	n := 0
	for line := range strings.Lines(out) {
		i := strings.LastIndex(line, ":")
		c, _ := strconv.Atoi(strings.TrimSpace(line[i+1:]))
		n += c
	}
	return n
}

func lines(s string) int {
	if s == "" {
		return 0
	}
	return strings.Count(s, "\n") + 1
}

// sumNumstat totals git diff --numstat: lines added, lines removed, files.
func sumNumstat(out string) (added, gone, files int) {
	for line := range strings.Lines(out) {
		f := strings.Fields(line)
		if len(f) < 3 {
			continue
		}
		a, _ := strconv.Atoi(f[0]) // "-" for a binary file counts 0
		d, _ := strconv.Atoi(f[1])
		added, gone, files = added+a, gone+d, files+1
	}
	return added, gone, files
}

// leftover is each worktree under a temp dir, where ship makes its own and
// should remove it in the same call (sd-u7vq: it stays behind, locked).
func leftover(porcelain string, temps []string) []string {
	var wts []string
	for line := range strings.Lines(porcelain) {
		p, ok := strings.CutPrefix(strings.TrimSpace(line), "worktree ")
		if !ok {
			continue
		}
		for _, t := range temps {
			if strings.HasPrefix(p, t+string(filepath.Separator)) {
				wts = append(wts, p)
				break
			}
		}
	}
	return wts
}

// tempDirs is the temp dir as given and as git reports it, links resolved.
func tempDirs() []string {
	t := filepath.Clean(os.TempDir())
	if r, err := filepath.EvalSymlinks(t); err == nil && r != t {
		return []string{t, r}
	}
	return []string{t}
}

// transcriptFailures counts, by tool, the tool calls that failed since the
// handoff in this checkout's newest Claude Code transcript; nil when there
// is none.
func transcriptFailures(ctx context.Context, since string) map[string]int {
	root, err := command(ctx, "git", "rev-parse", "--show-toplevel")
	if err != nil {
		return nil
	}
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".claude")
	}
	slug := regexp.MustCompile(`[^a-zA-Z0-9]`).ReplaceAllString(root, "-")
	paths, _ := filepath.Glob(filepath.Join(dir, "projects", slug, "*.jsonl"))
	var newest string
	var at time.Time
	for _, p := range paths {
		if fi, err := os.Stat(p); err == nil && fi.ModTime().After(at) {
			newest, at = p, fi.ModTime()
		}
	}
	if newest == "" {
		return nil
	}
	f, err := os.Open(newest)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	t, _ := time.Parse(time.RFC3339, since)
	return failures(f, t)
}

// failures counts failed tool results after since, by the name of the
// tool that was called.
func failures(r io.Reader, since time.Time) map[string]int {
	type part struct {
		Type    string `json:"type"`
		ID      string `json:"id"`
		Name    string `json:"name"`
		UseID   string `json:"tool_use_id"`
		IsError bool   `json:"is_error"`
	}
	var entry struct {
		Timestamp time.Time `json:"timestamp"`
		Message   struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	}
	names := map[string]string{}
	failed := map[string]int{}
	sc := bufio.NewScanner(r)
	sc.Buffer(nil, 64<<20)
	for sc.Scan() {
		entry.Message.Content = nil
		if json.Unmarshal(sc.Bytes(), &entry) != nil {
			continue
		}
		var parts []part
		if json.Unmarshal(entry.Message.Content, &parts) != nil {
			continue
		}
		for _, p := range parts {
			switch {
			case p.Type == "tool_use":
				names[p.ID] = p.Name
			case p.Type == "tool_result" && p.IsError && !entry.Timestamp.Before(since):
				failed[names[p.UseID]]++
			}
		}
	}
	return failed
}
