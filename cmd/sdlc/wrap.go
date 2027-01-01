package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Wrap is the end-of-session review (skills/wrap/SKILL.md): it prints what
// the session changed and how it went, for the session to judge. --tidy-only
// only tidies the checkout; no hook runs it.
type Wrap struct {
	TidyOnly bool `help:"Only tidy the checkout and say what changed, and whether each worktree and branch it removes landed on main. Tidy keeps worktrees locked by a running process, the one it runs in, each whose branch has an open PR, and every worktree while loto shows another session holding the repo."`
	NoFetch  bool `help:"Tidy against origin as last fetched."`
}

// emptyTree is git's empty tree, the base when no commit predates the session.
const emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

// tidied lists what tidy removed and what it kept, each kept line with its reason.
func tidied(removed, unsaved []string) string {
	var b strings.Builder
	for _, r := range removed {
		fmt.Fprintf(&b, "removed: %s\n", r)
	}
	for _, u := range unsaved {
		fmt.Fprintf(&b, "kept: %s\n", u)
	}
	return b.String()
}

var addedFunc = regexp.MustCompile(`^\+func (?:\([^)]*\) )?(\w+)`)

// changes lists what was added since base, from git, one a line under its
// group: Go functions, tests, lines of always-on context, and the hook and
// settings files touched. A group with nothing is not shown. The session
// judges each line (skills/wrap/SKILL.md); nothing here refuses one.
func changes(ctx context.Context, base string) string {
	diff, _ := command(ctx, "git", "diff", "-U0", base, "--", "*.go", "AGENTS.md", "CLAUDE.md", ".claude/rules")
	var code, tests, steer []string
	file := ""
	for line := range strings.SplitSeq(diff, "\n") {
		m, test := addedFunc.FindStringSubmatch(line), strings.HasSuffix(file, "_test.go")
		switch {
		case strings.HasPrefix(line, "+++ "):
			file = strings.TrimPrefix(line, "+++ b/")
		case m != nil && test && strings.HasPrefix(m[1], "Test"):
			tests = append(tests, file+":"+m[1])
		case m != nil && !test:
			code = append(code, file+": "+m[1])
		case !strings.HasSuffix(file, ".go") && strings.HasPrefix(line, "+") && strings.TrimSpace(line[1:]) != "":
			steer = append(steer, file+": "+strings.TrimSpace(line[1:]))
		}
	}
	hooks, _ := command(ctx, "git", "diff", "--name-only", base, "--", "hooks", ".claude/settings.json", ".claude/settings.local.json", ".claude-plugin")
	return group("code", code) + group("tests", tests) + group("always-on context", steer) + group("hooks and settings", strings.Fields(hooks))
}

// group is a heading and its items, or nothing when there are none.
func group(name string, items []string) string {
	if len(items) == 0 {
		return ""
	}
	return name + ":\n  " + strings.Join(items, "\n  ") + "\n"
}

// tracked lists the beads this session opened and the PRs opened or merged
// since it started, from bd and GitHub. transcript is the Claude session's:
// only a bead a bd create call in it made is this session's. With none,
// as in a Codex session, nothing tells sessions apart, so it lists every
// bead and its heading says so.
func tracked(ctx context.Context, since, transcript string) string {
	var opened []bead
	_ = bdJSON(ctx, &opened, "list", "--all", "--created-after", since) // a source that cannot answer adds no group
	heading, mine := "beads opened since the session started, by any session", map[string][]callTime(nil)
	if transcript != "" {
		heading, mine = "beads opened", createdBeads(transcript)
	}
	var beads, prs []string
	for k := range opened {
		b := &opened[k]
		if b.Type != "event" && (mine == nil || during(mine[b.ID], b.CreatedAt)) {
			beads = append(beads, b.ID+" "+b.Title)
		}
	}
	var all []struct {
		Number                            int
		Title, State, CreatedAt, MergedAt string
	}
	_ = ghJSON(ctx, &all, "pr", "list", "--state", "all", "--limit", "50", "--json", "number,title,state,createdAt,mergedAt")
	for _, p := range all {
		if p.CreatedAt > since || p.MergedAt > since {
			prs = append(prs, fmt.Sprintf("#%d %s (%s)", p.Number, p.Title, strings.ToLower(p.State)))
		}
	}
	return group(heading, beads) + group("PRs opened or merged", prs)
}

// bdCreate finds a command that creates beads: bd create, create-form
// or q, after any of bd's own flags.
var bdCreate = regexp.MustCompile(`\bbd(?:\s+-\S+(?:\s+[^-\s]\S*)?)*?\s+(?:create|q)\b`)

// idWord finds each word of a create call's result that may be a bead's id.
// A call can print it any way, as "echo id=$id" does, so its form says
// nothing.
var idWord = regexp.MustCompile(`[A-Za-z][\w-]*-[a-z0-9]+(?:\.\d+)*`)

// callTime is when a tool call ran: from the call to its result.
type callTime struct{ from, to time.Time }

// during reports whether createdAt falls in one of calls. It allows a second
// each side, as bd keeps whole seconds. A result that also shows a bead
// another session opened, as "bd create x; bd list --json" does, is told
// apart by this.
func during(calls []callTime, createdAt string) bool {
	at, err := time.Parse(time.RFC3339, createdAt)
	return err == nil && slices.ContainsFunc(calls, func(s callTime) bool {
		return !at.Before(s.from.Add(-time.Second)) && !at.After(s.to.Add(time.Second))
	})
}

// createdBeads is each id a bd create call's result names, with when the call
// ran, in the transcript f or in one of its subagents' transcripts, which
// Claude Code files under the session's own folder.
func createdBeads(f string) map[string][]callTime {
	files := []string{f}
	_ = filepath.WalkDir(filepath.Join(strings.TrimSuffix(f, ".jsonl"), "subagents"), func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ".jsonl") {
			files = append(files, path)
		}
		return nil // a session with no subagents has no folder
	})
	ids := map[string][]callTime{}
	for _, file := range files {
		src, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		creating := map[string]time.Time{} // when each create call ran, by its id
		for line := range strings.Lines(string(src)) {
			var e struct {
				Timestamp string
				Message   struct{ Content json.RawMessage }
			}
			var parts []part
			if decode(line, &e) != nil || json.Unmarshal(e.Message.Content, &parts) != nil {
				continue // a line with no call or result
			}
			at, _ := time.Parse(time.RFC3339, e.Timestamp)
			for k := range parts {
				p := &parts[k]
				var in struct {
					Command string `json:"command"`
				}
				from, ok := creating[p.ToolUseID]
				switch {
				case p.Type == "tool_use" && json.Unmarshal(p.Input, &in) == nil && bdCreate.MatchString(in.Command):
					creating[p.ID] = at
				case p.Type == "tool_result" && ok:
					for _, id := range idWord.FindAllString(toolText(p.Content), -1) {
						ids[id] = append(ids[id], callTime{from, at})
					}
				}
			}
		}
	}
	return ids
}

// wrap prints each change the session made since it started. Review
// escapes, bd lint and the epic check need no session, so the nightly health
// run does them (nightly.go). --tidy-only only tidies.
func (w Wrap) run(ctx context.Context, out io.Writer) error {
	if w.TidyOnly {
		removed, unsaved, err := cleanUp(ctx, !w.NoFetch)
		if werr := write(out, tidied(removed, unsaved)); werr != nil {
			return werr
		}
		return err
	}
	since, claude, err := sessionSince()
	if err != nil {
		return err
	}
	code, err := sessionChanges(ctx, since)
	if err != nil {
		return err
	}
	root, _ := repoRoot(ctx)
	return write(out, "wrap, since "+since+"\n"+code+tracked(ctx, since, claude)+stillRunning(ctx, root)+howItWent(claude))
}

// stillRunning names what a wrap would leave running: the repo's sweep, if
// its pid is alive and its status file not ended, and each worktree but root
// locked by a live "(pid N" that is not the session wrap runs in: Claude Code
// locks a worktree it makes for an agent with its own pid. It names; the
// session decides.
func stillRunning(ctx context.Context, root string) string {
	var out strings.Builder
	who := func(pid int) string { return fmt.Sprintf("(pid %d, %s)", pid, hm(elapsed(ctx, pid))) }
	common, _ := commonDir(ctx)
	if p, ok := sweepRunning(common); ok {
		var on strings.Builder
		for _, d := range append(slices.Clone(p.Builders), prStep(p.Doing)...) {
			t, _ := time.Parse(time.RFC3339, d.Since)
			fmt.Fprintf(&on, ", on %s %s for %s", d.Kind, d.ID, hm(time.Since(t)))
		}
		fmt.Fprintf(&out, "still running: sdlc sweep %s%s: stop it or say why it runs on\n", who(p.PID), on.String())
	}
	list, _ := command(ctx, "git", "worktree", "list", "--porcelain")
	mine := ancestors(ctx)
	for _, wt := range worktrees(list) {
		if pid, ok := lockPid(wt.reason); ok && wt.path != root && alive(pid) && !mine[pid] {
			fmt.Fprintf(&out, "still running: %s %s: stop it or say why it runs on\n", wt.path, who(pid))
		}
	}
	return out.String()
}

// ancestors is the set of wrap's parent, its parent and so on to init: the
// session wrap runs in is one of them.
func ancestors(ctx context.Context) map[int]bool {
	seen := map[int]bool{}
	for pid := os.Getppid(); pid > 1 && !seen[pid]; {
		seen[pid] = true
		out, err := command(ctx, "ps", "-o", "ppid=", "-p", strconv.Itoa(pid))
		if err != nil {
			break
		}
		pid, _ = strconv.Atoi(strings.TrimSpace(out))
	}
	return seen
}

// hm prints d as "<h>h <m>m".
func hm(d time.Duration) string {
	return fmt.Sprintf("%dh %dm", int(d.Hours()), int(d.Minutes())%60)
}

// elapsed is how long process pid has run, from ps's [[dd-]hh:]mm:ss.
func elapsed(ctx context.Context, pid int) time.Duration {
	out, _ := command(ctx, "ps", "-o", "etime=", "-p", strconv.Itoa(pid))
	days, clock, found := strings.Cut(strings.TrimSpace(out), "-")
	if !found {
		days, clock = "0", days
	}
	d, _ := strconv.Atoi(days)
	secs := 0
	for part := range strings.SplitSeq(clock, ":") {
		n, _ := strconv.Atoi(part)
		secs = secs*60 + n
	}
	return time.Duration(d*86400+secs) * time.Second
}

// sessionSince is when the session wrap runs in started, from its own
// transcript: a Claude Code session's shell has its id in
// CLAUDE_CODE_SESSION_ID, a Codex session's in CODEX_THREAD_ID. A session
// started from the other kind's shell inherits that one's id too, so with both
// set the later start is this session's. A Codex transcript that cannot be
// read is an error; wrap never falls back to the Claude session. The second
// result is the Claude session's transcript when wrap runs in that session,
// and empty in a Codex session.
func sessionSince() (since, transcript string, err error) {
	home := os.Getenv("HOME")
	claude, codex := os.Getenv("CLAUDE_CODE_SESSION_ID"), os.Getenv("CODEX_THREAD_ID")
	if codex == "" {
		return claudeStart(home, claude)
	}
	if since, err = codexStart(home, codex); err != nil {
		return "", "", err
	}
	if outer, f, err := claudeStart(home, claude); err == nil && outer > since {
		return outer, f, nil
	}
	return since, "", nil
}

// claudeStart is when the Claude Code session id started, and its
// transcript. The session's folder is where it opened, not where wrap runs,
// so wrap finds the transcript by its id in any project's folder.
func claudeStart(home, id string) (since, transcript string, err error) {
	found, _ := filepath.Glob(filepath.Join(home, ".claude", "projects", "*", id+".jsonl"))
	ok := false
	if len(found) > 0 {
		transcript = found[0]
		since, ok = sessionStart(transcript)
	}
	if id == "" || !ok {
		return "", "", fmt.Errorf("wrap reads when the session started from its transcript, and found none for session %q", id)
	}
	return since, transcript, nil
}

// codexStart is when the Codex session id started: the time its session_meta
// line holds, as RFC 3339. That line's own timestamp is when Codex wrote it,
// up to minutes later, so it is not the start. Codex files a transcript as
// sessions/YYYY/MM/DD/rollout-<time>-<id>.jsonl under ~/.codex. The format is
// undocumented.
func codexStart(home, id string) (string, error) {
	sessions := filepath.Join(home, ".codex", "sessions")
	found, _ := filepath.Glob(filepath.Join(sessions, "*", "*", "*", "rollout-*-"+id+".jsonl"))
	if len(found) == 0 {
		return "", fmt.Errorf("wrap reads when the session started from its transcript, and found none for session %q in %s", id, sessions)
	}
	src, err := os.ReadFile(found[0]) //nolint:gosec // found by globbing the transcripts folder
	if err != nil {
		return "", fmt.Errorf("wrap cannot read session %q: %w", id, err)
	}
	for line := range strings.Lines(string(src)) {
		var e struct {
			Type    string
			Payload struct{ ID, Timestamp string }
		}
		if decode(line, &e) != nil || e.Type != "session_meta" || e.Payload.ID != id {
			continue
		}
		if at, err := time.Parse(time.RFC3339, e.Payload.Timestamp); err == nil {
			return at.UTC().Format(time.RFC3339), nil
		}
	}
	return "", fmt.Errorf("wrap cannot read when session %q started: %s has no session_meta with its id and a time", id, found[0])
}

// sessionStart is the time of the first entry in the transcript f, as
// RFC 3339: when the session started.
func sessionStart(f string) (string, bool) {
	src, err := os.ReadFile(f) //nolint:gosec // f is a transcript sdlc found itself
	if err != nil {
		return "", false
	}
	for line := range strings.Lines(string(src)) {
		var e struct{ Timestamp string }
		if decode(line, &e) == nil {
			if at, err := time.Parse(time.RFC3339, e.Timestamp); err == nil {
				return at.UTC().Format(time.RFC3339), true
			}
		}
	}
	return "", false
}

// sessionChanges is changes since the last commit before since. Outside a
// git repo, as in a nugbase with no .git, there is nothing to diff and it
// lists nothing; with no git to run, it is an error.
func sessionChanges(ctx context.Context, since string) (string, error) {
	if _, err := exec.LookPath("git"); err != nil {
		return "", err
	}
	if _, err := command(ctx, "git", "rev-parse", "--git-dir"); err != nil {
		return "", nil //nolint:nilerr // no git repo here, so nothing to list; the caller says so
	}
	base, err := command(ctx, "git", "rev-list", "-1", "--before="+since, "HEAD")
	if err != nil {
		return "", err
	}
	if base == "" {
		base = emptyTree
	}
	return changes(ctx, base), nil
}

// sdlc wrap is one of the commands; its place orders --help.
var _ = addCommand(10, "wrap", "Show what this session changed and how it went, for its review; --tidy-only tidies the checkout.", func() cmd { return &Wrap{} })

func (w Wrap) do(ctx context.Context, e env) int {
	return fail(e, w.run(ctx, e.out))
}
