package main

import (
	"cmp"
	"context"
	"encoding/json"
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

	"github.com/dkoosis/sdlc"
)

// Wrap is the end-of-session review (skills/wrap/SKILL.md): it prints what
// the session changed, for the session to judge. --tidy-only is the plugin's
// tidy, run after every session.
type Wrap struct {
	TidyOnly   bool `help:"Only tidy the checkout and say what changed. Tidy keeps locked worktrees and the one it runs in, and every worktree while loto shows another session holding the repo."`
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
	for _, b := range opened {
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
	return write(out, "wrap, since "+since+"\n"+g.render()+newEscapes(ctx, root, since)+coldRead(ctx, northStar(ctx, root).text, since))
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
	last := filepath.Join(stateDir(), "wrap", strings.ReplaceAll(root, "/", "-"))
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
	byID := map[string]bead{}
	for _, b := range beads {
		byID[b.ID] = b
	}
	read, err := readFixes(ctx, bugFixes(all, all[:min(50, len(all))], byID))
	if err != nil {
		return "escapes not read: " + err.Error() + "\n"
	}
	byNum := map[int]pr{}
	for _, p := range all {
		byNum[p.Number] = p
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
	for _, p := range missed {
		byNum[p.Number] = p
	}
	_ = os.MkdirAll(filepath.Dir(last), 0o755) // a failed write lists these again next wrap
	_ = os.WriteFile(last, []byte(now.Format(time.RFC3339)+"\n"), 0o644)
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
		"step: if no line in sdlc's skills/review/references/findings.md names each bug's kind, add one: the bug's kind, and the shape of code it hid in, under its heading; edit it in a new worktree of sdlc off origin/main, not sdlc's own checkout, and open the PR with sdlc ship.\n"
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
	src, err := os.ReadFile(found[0])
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
	src, err := os.ReadFile(f)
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
// in the last day: no record names a subagent's path, so loto cannot see it
// (dk, 2026-10-25). With loto missing, or a check that errors, it keeps the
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
	return err == nil && time.Since(fi.ModTime()) > 24*time.Hour
}

// doctorRemoved names each lock and worktree stamp loto doctor -repair
// reclaimed, read from the report it prints: a stale lock row is reclaimed
// when the report says repaired, a stale stamp only when it says the stamps
// were repaired too.
func doctorRemoved(report string) []string {
	var locks, stamps []string
	var repaired, stampsRepaired bool
	for _, line := range strings.Split(report, "\n") {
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
	for i, b := range s.open {
		ids[i] = b.ID
	}
	g.lint = "no open beads"
	if len(ids) > 0 {
		out, _ := exec.CommandContext(ctx, "bd", append([]string{"lint"}, ids...)...).CombinedOutput()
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
		return "", nil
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

// coldReadModel is the model that reads the session's bead titles cold: the
// most capable one sweep's --builder knows (dk chose, 2026-10-13).
const coldReadModel = "fable"

// coldReadLimit is how long the cold read may take.
const coldReadLimit = 3 * time.Minute

// coldRead gives each bead title written or changed since the session
// started one cold read (readTitles) against its description, and lists each
// title flagged, with its reason, each style note and each title it left out. When the reader cannot
// answer, it says so in one line; it never fails wrap.
func coldRead(ctx context.Context, star, since string) string {
	var beads, epics []bead
	if err := bdJSON(ctx, &beads, "list", "--all", "--updated-after", since, "--exclude-type", "event", "--limit", "0"); err != nil {
		return "cold read did not run: " + err.Error() + "\n"
	}
	if len(beads) == 0 {
		return ""
	}
	_ = bdJSON(ctx, &epics, "list", "--all", "-t", "epic", "--limit", "0") // a title with no epic is read without one
	epic := map[string]string{}
	for _, e := range epics {
		epic[e.ID] = e.Title
	}
	ts := make([]titled, 0, len(beads))
	for _, b := range beads {
		ts = append(ts, titled{b.ID, cmp.Or(epic[b.Parent], "none"), b.Description, b.Title})
	}
	reads, _, err := readTitles(ctx, star, ts)
	if err != nil {
		return "cold read did not run: " + err.Error() + "\n"
	}
	var flagged, notes, unread []string
	for _, b := range beads {
		r, ok := reads[b.ID]
		if !ok {
			unread = append(unread, b.ID+" "+b.Title)
		}
		if r.Reason != "" {
			flagged = append(flagged, b.ID+" "+b.Title+": "+r.Reason)
		}
		if r.Notes != "" {
			notes = append(notes, b.ID+": "+r.Notes)
		}
	}
	return group("titles the cold read flags", flagged) + group("style notes on titles", notes) + group("titles the cold read did not answer on", unread)
}

// titled is a title to read cold: what it names, its epic's title, or
// "none", what the work delivers, and the title.
type titled struct{ id, epic, goal, title string }

// titleRead is what one cold read says of a title: the second reader's
// reason when it flags the title, else "", and the first's style notes, which
// refuse nothing.
type titleRead struct{ Reason, Notes string }

// readTitles gives each title one cold read (nug d25515b985f5), two fresh
// claudes, started as a sweep's builder is but with no tools. The first sees
// only the North Star headline, title.md's rules and each title's id and
// epic, and says what the work delivers, any word it could not place and any
// rule the title breaks. The second sees only each reading, those words and
// the title's goal, and flags one that would mislead dk or leave him unable
// to tell. A title with no goal is not flagged. It returns each title's read,
// by id, with none for a title an answer left out, gave no reading or gave no
// ok or misleads, which has not passed, and what the reads cost.
func readTitles(ctx context.Context, star string, ts []titled) (map[string]titleRead, float64, error) {
	var p strings.Builder
	p.WriteString("You read titles cold. dk sees each title alone in a list. You know only the project's North Star and each title's epic.\n" +
		"North Star: " + star + "\n" +
		"For each title, say what you think the work delivers, name any word you could not place, and note any rule of the guide below the title breaks. A note names the rule or shape broken and may give a better title.\n" +
		`Answer with JSON only, one object per title: [{"id": "...", "reads_as": "...", "unclear": "...", "notes": "..."}]; unclear and notes are one line each, or "".` + "\n\n" +
		sdlc.TitleRules + "\nThe titles:\n")
	for _, t := range ts {
		fmt.Fprintf(&p, "%s | epic: %s | title: %s\n", t.id, t.epic, t.title)
	}
	var readings []struct {
		ID, Notes, Unclear string
		ReadsAs            string `json:"reads_as"`
	}
	cost, err := askColdJSON(ctx, p.String(), &readings)
	if err != nil {
		return nil, cost, err
	}
	byID := func(id string) string {
		if len(ts) == 1 { // one title, so an answer under any id is its
			return ts[0].id
		}
		return id
	}
	reads := map[string]titleRead{}
	said := map[string]string{}
	for _, r := range readings {
		if strings.TrimSpace(r.ReadsAs+r.Unclear) == "" {
			continue // said nothing to compare, so the title is left out; words it could not place are a reading
		}
		id := byID(r.ID)
		reads[id] = titleRead{Notes: r.Notes}
		said[id] = fmt.Sprintf("reads as: %s\ncould not place: %s\n", r.ReadsAs, cmp.Or(r.Unclear, "nothing"))
	}
	p.Reset()
	compared := 0
	for _, t := range ts {
		if _, ok := said[t.id]; ok && strings.TrimSpace(t.goal) != "" {
			fmt.Fprintf(&p, "id: %s\n%sgoal: %s\n\n", t.id, said[t.id], t.goal)
			compared++
		}
	}
	if compared == 0 {
		return reads, cost, nil
	}
	var verdicts []struct{ ID, Verdict, Reason string }
	spent, err := askColdJSON(ctx, "You compare a reading with a goal. A reader saw only a title dk will see in a list, and wrote what it thinks the work delivers. For each below, would dk, trusting that reading, be misled about what the work delivers, or left unable to tell? "+
		"Wrong emphasis or missing detail is fine; a wrong subject, a wrong outcome, or a reading too vague to tell what changed is not.\n"+
		`Answer with JSON only, one object per reading: [{"id": "...", "verdict": "ok", "reason": ""}]; verdict is ok or misleads, and a reason says in one line what dk would get wrong.`+"\n\n"+p.String(), &verdicts)
	cost += spent
	if err != nil {
		return nil, cost, err
	}
	judged := map[string]bool{}
	for _, v := range verdicts {
		if v.Verdict != "ok" && v.Verdict != "misleads" {
			continue // not a verdict, so the title is left out, as one with no answer
		}
		id := byID(v.ID)
		judged[id] = true
		if v.Verdict == "misleads" {
			r := reads[id]
			r.Reason = cmp.Or(v.Reason, "the reader's verdict: "+v.Verdict)
			reads[id] = r
		}
	}
	for _, t := range ts {
		if strings.TrimSpace(t.goal) != "" && !judged[t.id] {
			delete(reads, t.id)
		}
	}
	return reads, cost, nil
}

// askColdJSON runs the cold reader on prompt and decodes the JSON array in its
// answer into v, returning what it cost.
func askColdJSON(ctx context.Context, prompt string, v any) (float64, error) {
	answer, cost, err := askCold(ctx, prompt)
	if err != nil {
		return cost, err
	}
	if i, j := strings.Index(answer, "["), strings.LastIndex(answer, "]"); i < 0 || j < i || json.Unmarshal([]byte(answer[i:j+1]), v) != nil {
		return cost, fmt.Errorf("its answer is not the JSON asked for: %q", answer)
	}
	return cost, nil
}

// askCold runs the cold reader on prompt and returns its answer and cost.
func askCold(ctx context.Context, prompt string) (string, float64, error) {
	ctx, cancel := context.WithTimeout(ctx, coldReadLimit)
	defer cancel()
	argv, err := Sweep{Builder: coldReadModel, Dollars: 1}.builder(ctx)
	if err != nil {
		return "", 0, err
	}
	_, answer, cost, err := headless(ctx, "", append(argv, "--tools", ""), prompt, io.Discard, io.Discard)
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "", 0, fmt.Errorf("claude took longer than %s", coldReadLimit)
	case err != nil:
		return "", 0, fmt.Errorf("claude: %w", err)
	}
	return answer, cost, nil
}
