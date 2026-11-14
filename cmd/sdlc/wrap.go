package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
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
// the session changed, for the session to judge. --tidy-only only tidies the
// checkout; no hook runs it.
type Wrap struct {
	TidyOnly   bool `help:"Only tidy the checkout and say what changed. Tidy keeps worktrees locked by a running process and the one it runs in, and every worktree while loto shows another session holding the repo."`
	Unattended bool `help:"No one is watching: never switch the checked-out branch."`
	NoFetch    bool `help:"Tidy against origin as last fetched."`
}

// emptyTree is git's empty tree, the base when no commit predates the session.
const emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

// gate is what wrap shows of a session.
type gate struct {
	lint    string
	changes string // each change, by group, for the session to judge
}

// render lays the gate out one fact per line.
func (g gate) render() string {
	return "bd lint: " + g.lint + "\n" + g.changes
}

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

// tracked lists the beads opened and the PRs opened or merged since the
// session started, from bd and GitHub.
func tracked(ctx context.Context, since string) string {
	var opened []bead
	_ = bdJSON(ctx, &opened, "list", "--all", "--created-after", since) // a source that cannot answer adds no group
	var beads, prs []string
	for k := range opened {
		b := &opened[k]
		if b.Type != "event" {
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
	return group("beads opened", beads) + group("PRs opened or merged", prs)
}

// wrap prints the gate since the session started: bd lint on the epic's open
// beads, then each change the session made. --tidy-only only tidies;
// unattended, as the plugin's mod runs it in every session, it does nothing
// outside an sdlc session (sdlcSession).
func (w Wrap) run(ctx context.Context, out io.Writer) error {
	if w.TidyOnly {
		if w.Unattended && !sdlcSession(ctx) {
			return nil
		}
		removed, unsaved, err := cleanUp(ctx, w.Unattended, !w.NoFetch)
		if werr := write(out, tidied(removed, unsaved)); werr != nil {
			return werr
		}
		return err
	}
	since, err := sessionSince()
	if err != nil {
		return err
	}
	bs, err := readBeads(ctx)
	if err != nil {
		return err
	}
	var s state
	if epic, _ := bs.epic(); epic.Status == "in_progress" {
		s = epicState(actor(ctx), epic, bs)
	}
	g, err := readGate(ctx, s, since)
	if err != nil {
		return err
	}
	root, _ := repoRoot(ctx)
	return write(out, "wrap, since "+since+"\n"+g.render()+stillRunning(ctx, root)+newEscapes(ctx, root, since))
}

// stillRunning names what a wrap would leave running: the repo's sweep, if
// its pid is alive and its status file not ended, and each worktree but root
// locked by a live "(pid N". It names; the session decides.
func stillRunning(ctx context.Context, root string) string {
	var out strings.Builder
	who := func(pid int) string { return fmt.Sprintf("(pid %d, %s)", pid, hm(elapsed(ctx, pid))) }
	var p progress
	if common, _ := commonDir(ctx); readJSON(sweepStatus(common), &p) == nil && p.Ended == nil && p.PID > 0 && alive(p.PID) {
		on := ""
		if d := p.Doing; d != nil {
			t, _ := time.Parse(time.RFC3339, d.Since)
			on = fmt.Sprintf(", on %s %s for %s", d.Kind, d.ID, hm(time.Since(t)))
		}
		fmt.Fprintf(&out, "still running: sdlc sweep %s%s: stop it or say why it runs on\n", who(p.PID), on)
	}
	list, _ := command(ctx, "git", "worktree", "list", "--porcelain")
	for _, wt := range worktrees(list) {
		if pid, ok := lockPid(wt.reason); ok && wt.path != root && alive(pid) {
			fmt.Fprintf(&out, "still running: %s %s: stop it or say why it runs on\n", wt.path, who(pid))
		}
	}
	return out.String()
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

// newEscapes lists each review escape over the last 50 merged PRs, as
// --outcomes counts them, whose fix merged since root's last wrap, or since
// the session started when root has none, with who reviewed the escaped
// PR, then the step. A PR no one reviewed escaped no review. Once every
// read succeeds, it records this wrap's time for the next. When GitHub, bd or git cannot answer, it
// says so in one line; it never fails wrap. Outside a git repo, as in a
// nugbase with no .git, there are no PRs and it lists nothing.
func newEscapes(ctx context.Context, root, since string) string {
	if root == "" {
		return ""
	}
	last := wrapPath(root)
	if b, err := os.ReadFile(last); err == nil {
		since = strings.TrimSpace(string(b))
	}
	after, _ := time.Parse(time.RFC3339, since)
	now := time.Now().UTC() // before the reads, so a fix merged during them is listed next time
	var all []pr            // gh lists by when each opened, so the first 50 are --outcomes' prs
	// without reviews and comments, which only the escaped PRs need and which make the list slow
	if err := ghJSON(ctx, &all, "pr", "list", "--state", "merged", "--limit", "500", "--json", "number,title,mergedAt,body"); err != nil {
		return "escapes not read: " + err.Error() + "\n"
	}
	var beads []bead
	if err := bdJSON(ctx, &beads, "list", "--all", "--limit", "0"); err != nil {
		return "escapes not read: " + err.Error() + "\n"
	}
	byID := indexBeads(beads)
	read, err := readFixes(ctx, bugFixes(all, all[:min(50, len(all))], byID))
	if err != nil {
		return "escapes not read: " + err.Error() + "\n"
	}
	byNum := map[int]pr{}
	for k := range all {
		p := &all[k]
		byNum[p.Number] = *p
	}
	var es []escape
	for _, e := range blamed(all, read) {
		if byNum[e.fix].MergedAt.After(after) {
			es = append(es, e)
		}
	}
	var missed []pr
	for _, e := range es {
		if !slices.ContainsFunc(missed, func(p pr) bool { return p.Number == e.pr }) {
			missed = append(missed, byNum[e.pr])
		}
	}
	remarks, _, err := readFindings(ctx, missed)
	if err == nil {
		err = inParallel(len(missed), func(i int) error {
			return ghJSON(ctx, &missed[i], "pr", "view", strconv.Itoa(missed[i].Number), "--json", "reviews,comments")
		})
	}
	if err != nil {
		return "escapes not read: " + err.Error() + "\n"
	}
	for k := range missed {
		p := &missed[k]
		byNum[p.Number] = *p
	}
	_ = os.MkdirAll(filepath.Dir(last), 0o755) // a failed write lists these again next wrap
	_ = os.WriteFile(last, []byte(now.Format(time.RFC3339)+"\n"), 0o600)
	var lines []string
	for _, e := range es {
		if by := reviewers(byNum[e.pr], remarks[e.pr]); len(by) > 0 {
			lines = append(lines, fmt.Sprintf("fix #%d blames #%d, reviewed by %s", e.fix, e.pr, strings.Join(by, ", ")))
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return group("review escapes since the last wrap", lines) +
		"step: for each bug, if a line in sdlc's skills/review/references/findings.md already names its kind, do not widen that line: add a hard stop that catches it (a test, a lint rule, a ship refusal) or sharpen that line's example; only a kind no line names gets a line, under its heading, merging or cutting lines to keep the file within 1,000 words; edit it in a new worktree of sdlc off origin/main, not sdlc's own checkout, and open the PR with sdlc ship.\n"
}

// sessionSince is when the session wrap runs in started, from its own
// transcript: a Claude Code session's shell has its id in
// CLAUDE_CODE_SESSION_ID, a Codex session's in CODEX_THREAD_ID. A session
// started from the other kind's shell inherits that one's id too, so with both
// set the later start is this session's. A Codex transcript that cannot be
// read is an error; wrap never falls back to the Claude session.
func sessionSince() (string, error) {
	home := os.Getenv("HOME")
	claude, codex := os.Getenv("CLAUDE_CODE_SESSION_ID"), os.Getenv("CODEX_THREAD_ID")
	if codex == "" {
		return claudeStart(home, claude)
	}
	since, err := codexStart(home, codex)
	if err != nil {
		return "", err
	}
	if outer, err := claudeStart(home, claude); err == nil && outer > since {
		return outer, nil
	}
	return since, nil
}

// claudeStart is when the Claude Code session id started. The session's
// folder is where it opened, not where wrap runs, so wrap finds the transcript
// by its id in any project's folder.
func claudeStart(home, id string) (string, error) {
	found, _ := filepath.Glob(filepath.Join(home, ".claude", "projects", "*", id+".jsonl"))
	since, ok := "", false
	if len(found) > 0 {
		since, ok = sessionStart(found[0])
	}
	if id == "" || !ok {
		return "", fmt.Errorf("wrap reads when the session started from its transcript, and found none for session %q", id)
	}
	return since, nil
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

// cleanUp runs, where loto is installed, loto doctor -repair, then tidy on
// the checkout, and returns what they removed and the work kept that is not
// on GitHub. The repair goes first, so a dead session's stale lock does not
// read as a peer. While loto shows another session holding the repo, tidy
// keeps every worktree and the checked-out branch: the peer may be in one.
// Otherwise it keeps each worktree loto check --worktree says a live session
// is in, or cannot place, and a subagent's (branch worktree-agent-*) touched
// in the last day: no record names a subagent's path, so loto cannot see it.
// With loto missing, or a check that errors, it keeps the
// worktree and says why.
func cleanUp(ctx context.Context, unattended, fetch bool) (removed, unsaved []string, err error) {
	common, err := commonDir(ctx)
	if err != nil {
		return nil, nil, err
	}
	_, lerr := exec.LookPath("loto")
	var peer string
	var held []string // worktrees kept because loto cannot say they are free
	var rerr error
	if lerr == nil {
		repair, err := exec.CommandContext(ctx, "loto", "doctor", "-repair").CombinedOutput()
		if err != nil {
			msg := oneLine(string(repair))
			rerr = fmt.Errorf("loto doctor -repair: %w %s", err, msg)
		} else {
			removed = doctorRemoved(string(repair))
		}
		status, serr := command(ctx, "loto", "status")
		if serr != nil {
			return removed, nil, errors.Join(rerr, fmt.Errorf("tidy refused: loto status: %w", serr))
		}
		if h := otherHolder(status); h != "" {
			peer = "no worktree: loto shows another session holding the repo: " + h
		}
	}
	tidied, unsaved, err := tidy(ctx, filepath.Dir(common), func(b, state string) ([]string, error) {
		heads, err := command(ctx, "gh", "pr", "list", "--head", b, "--state", state, "--json", "headRefOid", "--jq", ".[].headRefOid")
		return strings.Fields(heads), err
	}, unattended || peer != "", func(wt, branch string) bool {
		if lerr != nil {
			if len(held) == 0 {
				held = append(held, "every worktree: loto is missing")
			}
			return true
		}
		if peer != "" {
			return true
		}
		name := cmp.Or(branch, wt)
		if strings.HasPrefix(branch, "worktree-agent-") && !idle(ctx, wt) {
			held = append(held, fmt.Sprintf("worktree %s: a subagent's, touched in the last day", name))
			return true
		}
		if _, err := command(ctx, "loto", "check", "--worktree", wt); err != nil {
			held = append(held, fmt.Sprintf("worktree %s: %v", name, err))
			return true
		}
		return false
	}, fetch)
	removed = append(removed, tidied...)
	unsaved = append(unsaved, held...)
	if peer != "" {
		removed = append(removed, peer)
	}
	return removed, unsaved, errors.Join(err, rerr)
}

// idle reports whether no git command has touched worktree wt's index in
// the last day.
func idle(ctx context.Context, wt string) bool {
	index, err := command(ctx, "git", "-C", wt, "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err != nil {
		return false
	}
	fi, err := os.Stat(index)
	return err == nil && fi != nil && time.Since(fi.ModTime()) > 24*time.Hour
}

// doctorRemoved names each lock and worktree stamp loto doctor -repair
// reclaimed, read from the report it prints: a stale lock row is reclaimed
// when the report says repaired, a stale stamp only when it says the stamps
// were repaired too.
func doctorRemoved(report string) []string {
	var locks, stamps []string
	var repaired, stampsRepaired bool
	for line := range strings.SplitSeq(report, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		switch f[1] {
		case "stale":
			if p, ok := between(line, " target=", " owner="); ok {
				locks = append(locks, "lock "+p)
			}
		case "stale_worktree_stamp":
			if p, ok := between(line, " old=", " locks="); ok {
				stamps = append(stamps, "stamp "+p)
			}
		case "repaired":
			repaired = true
		case "repaired-worktree-stamps":
			stampsRepaired = true
		}
	}
	if !repaired {
		return nil
	}
	if !stampsRepaired {
		stamps = nil
	}
	return append(locks, stamps...)
}

// between is the part of line after from and before the last to: loto
// prints paths unquoted, so a path may hold spaces.
func between(line, from, to string) (string, bool) {
	_, rest, ok := strings.Cut(line, from)
	if i := strings.LastIndex(rest, to); ok && i > 0 {
		return rest[:i], true
	}
	return "", false
}

// otherHolder is the first lock or claim in loto status held by another
// session, or "" when there is none.
func otherHolder(status string) string {
	for line := range strings.Lines(status) {
		f := strings.Fields(line)
		if slices.ContainsFunc(f, func(s string) bool { return strings.HasPrefix(s, "owner=") }) && !slices.Contains(f, "self=true") {
			return strings.Join(f[1:min(3, len(f))], " ")
		}
	}
	return ""
}

// readGate gathers the gate from bd, git and GitHub.
func readGate(ctx context.Context, s state, since string) (gate, error) {
	var g gate
	ids := make([]string, len(s.open))
	for i := range s.open {
		b := &s.open[i]
		ids[i] = b.ID
	}
	g.lint = "no open beads"
	if s.epic.ID == "" {
		g.lint = "no epic is in progress" // wrap lints only the beads of the epic being built
	}
	if len(ids) > 0 {
		out, _ := exec.CommandContext(ctx, "bd", append([]string{"lint"}, ids...)...).CombinedOutput() //nolint:gosec // ids come from bd's own list
		g.lint = strings.TrimSpace(string(out))
	}
	code, err := sessionChanges(ctx, since)
	if err != nil {
		return g, err
	}
	g.changes = code + tracked(ctx, since)
	return g, nil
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
