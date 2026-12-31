package main

import (
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// wrap lists what the session changed since its transcript's first entry,
// with or without an epic in progress, and from a folder below where the
// session opened, and writes nothing to bd. It ends with how the session
// went, which --tidy-only leaves out. Without a transcript it refuses, and it
// takes no handoff answers.
func TestScenarioWrap(t *testing.T) {
	w := newWorld(t)
	w.env = append(w.env, "CLAUDE_CODE_SESSION_ID=s1")
	if got, err := w.sdlc("", "wrap"); err == nil || !strings.Contains(got, `found none for session "s1"`) {
		t.Fatalf("no transcript: got %v\n%s", err, got)
	}
	w.write(strings.TrimPrefix(transcripts(w.dir, w.work), w.dir+"/")+"/s1.jsonl", `{"type":"summary"}`+"\n"+`{"type":"user","timestamp":"2026-01-02T03:04:05.000Z"}`+"\n"+
		`{"type":"assistant","timestamp":"2026-01-02T03:04:06.000Z","message":{"id":"r1","model":"m","usage":{"input_tokens":1,"cache_read_input_tokens":40000,"cache_creation_input_tokens":1000}}}`+"\n")
	w.write("work/added.go", "package main\n\nfunc Added() {}\n")
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "added")
	got, err := w.sdlc("", "wrap")
	if err != nil || !strings.HasPrefix(got, "wrap, since 2026-01-02T03:04:05Z\n") || !strings.Contains(got, "added.go: Added") ||
		!strings.HasSuffix(got, "how the session went:\n  context: 41k tokens at the first reply, 41k at most") {
		t.Fatalf("no epic: got %v\n%s", err, got)
	}
	if got, err := w.sdlc("", "wrap", "--tidy-only"); err != nil || strings.Contains(got, "how the session went") {
		t.Errorf("--tidy-only: got %v\n%s", err, got)
	}
	w.write("work/sub/.keep", "")
	if got, err := w.run(w.work+"/sub", "", sdlcBin, "wrap"); err != nil || !strings.HasPrefix(got, "wrap, since 2026-01-02T03:04:05Z") {
		t.Fatalf("run from a subdirectory: got %v\n%s", err, got)
	}
	// wrap lists only the beads a bd create call of this session, or of its
	// subagents, made: not one another session opened meanwhile, though this
	// session has read it, even in a call that also creates (sdlc-6prl). A
	// create call's result may print its id any way.
	epic, bead := w.epic()
	made := time.Now().UTC().Format(time.RFC3339)
	time.Sleep(2500 * time.Millisecond) // past the second wrap allows each side of a call
	other := strings.TrimSpace(w.bd("q", "another session's"))
	later := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	session := strings.TrimPrefix(transcripts(w.dir, w.work), w.dir+"/") + "/s1"
	ran := func(id, from, to, command, result string) string {
		return `{"type":"assistant","timestamp":"` + from + `","message":{"id":"` + id + `","model":"m","content":[{"type":"tool_use","id":"` + id + `","name":"Bash","input":{"command":` + string(marshalOrPanic(command)) + `}}]}}` + "\n" +
			`{"type":"user","timestamp":"` + to + `","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"` + id + `","content":` + string(marshalOrPanic(result)) + `}]}}` + "\n"
	}
	start := "2026-01-02T03:04:07Z"
	w.write(session+".jsonl", `{"type":"user","timestamp":"2026-01-02T03:04:05.000Z"}`+"\n"+
		ran("t1", start, made, `cd x && id=$(bd -C . create "a task" --silent); echo "id=$id"; bd show `+other+` --json`, "id="+bead+"\n"+`[{"id": "`+other+`"}]`)+
		ran("t2", start, later, "bd show "+other, "○ "+other+" · another session's\n"+other))
	w.write(session+"/subagents/a.jsonl", ran("t3", start, made, `bd create --type epic "an epic"`, "✓ Created issue: "+epic+" — an epic\n"))
	got, err = w.sdlc("", "wrap")
	if err != nil || !strings.Contains(got, "beads opened:\n") || !strings.Contains(got, "  "+bead+" ") || !strings.Contains(got, "  "+epic+" ") || strings.Contains(got, other) || !strings.Contains(got, "added.go: Added") {
		t.Fatalf("epic in progress: got %v\n%s", err, got)
	}

	// Escapes, bd lint and the epic check are the nightly health run's (sdlc-tj6p).
	w.write("gh/pr-list-merged", "not json")
	if got, err := w.sdlc("", "wrap"); err != nil || strings.Contains(got, "bd lint") || strings.Contains(got, "escapes") {
		t.Errorf("wrap failed or ran a nightly check: %v\n%s", err, got)
	}
	if got := w.bd("comments", epic); strings.Contains(got, "handoff") {
		t.Errorf("wrap wrote a handoff: %s", got)
	}
	for _, flag := range []string{"--where", "--added", "--aligned", "--next", "--drop"} {
		if _, err := w.sdlc("", "wrap", flag, "x"); err == nil {
			t.Errorf("wrap accepted %s", flag)
		}
	}
}

// wrap in a Codex session, with no CLAUDE_CODE_SESSION_ID, counts from the
// start its real-shaped transcript records, which is before that line's own
// timestamp: a commit between the two is listed, one before the start is not.
// A missing or unreadable transcript is said to be that, and a Claude session
// in the same shell is not borrowed for it. With both sessions set, the later
// start is this session's.
func TestScenarioWrapCodex(t *testing.T) {
	w := newWorld(t)
	id := "01a19268-c1b3-76f1-95e8-22a940fce4df"
	rollout := ".codex/sessions/2026/01/01/rollout-2026-01-01T22-04-05-" + id + ".jsonl"
	meta := `{"timestamp":"2026-01-02T03:05:39.500Z","ordinal":0,"type":"session_meta","payload":{"session_id":"` + id + `","id":"` + id + `","timestamp":"2026-01-02T03:04:05.397Z","cwd":"` + w.work + `","originator":"codex-tui","cli_version":"0.166.0","source":"vscode","thread_source":"user","model_provider":"openai","base_instructions":{"text":"You are Codex."}}}` + "\n"
	turn := `{"timestamp":"2026-01-02T03:05:39.500Z","type":"event_msg","payload":{"type":"task_started","turn_id":"t1","started_at":1767323045}}` + "\n" +
		`{"timestamp":"2026-01-02T03:05:40.000Z","type":"response_item","payload":{"type":"message","id":"m1","role":"user","content":[{"type":"input_text","text":"wrap"}]}}` + "\n"
	base := w.env
	w.env = append(slices.Clone(base), "CODEX_THREAD_ID="+id)
	commit := func(name, at string) {
		t.Helper()
		w.write("work/"+name+".go", "package main\n\nfunc "+strings.ToUpper(name[:1])+name[1:]+"() {}\n")
		saved := w.env
		w.env = append(w.env, "GIT_COMMITTER_DATE="+at)
		w.git("add", "-A")
		w.git("commit", "-q", "-m", name)
		w.env = saved
	}
	commit("before", "2026-01-02T03:00:00Z")
	commit("during", "2026-01-02T03:04:30Z")

	// The Codex transcript is missing, with a Claude session in the shell too.
	claude := strings.TrimPrefix(transcripts(w.dir, w.work), w.dir+"/") + "/s1.jsonl"
	w.write(claude, `{"type":"user","timestamp":"2026-01-01T00:00:00.000Z"}`+"\n")
	w.env = append(slices.Clone(base), "CODEX_THREAD_ID="+id, "CLAUDE_CODE_SESSION_ID=s1")
	if got, err := w.sdlc("", "wrap"); err == nil || !strings.Contains(got, `found none for session "`+id+`" in `+w.dir+"/.codex/sessions") || strings.Contains(got, "wrap, since") {
		t.Fatalf("no Codex transcript: got %v\n%s", err, got)
	}

	// Its file holds no session_meta with its id and a time, or cannot be read.
	w.env = append(slices.Clone(base), "CODEX_THREAD_ID="+id)
	for name, content := range map[string]string{
		"no meta":  turn,
		"not json": "not json\n",
		"other id": strings.ReplaceAll(meta, id, "other") + turn,
		"no start": strings.Replace(meta, `"timestamp":"2026-01-02T03:04:05.397Z",`, "", 1) + turn,
	} {
		w.write(rollout, content)
		if got, err := w.sdlc("", "wrap"); err == nil || !strings.Contains(got, `wrap cannot read when session "`+id+`" started`) || strings.Contains(got, "wrap, since") {
			t.Errorf("%s: got %v\n%s", name, err, got)
		}
	}
	w.write(rollout, meta+turn)
	must(t, os.Chmod(w.dir+"/"+rollout, 0))
	if got, err := w.sdlc("", "wrap"); err == nil || !strings.Contains(got, `wrap cannot read session "`+id+`"`) {
		t.Errorf("unreadable: got %v\n%s", err, got)
	}
	must(t, os.Chmod(w.dir+"/"+rollout, 0o644))

	// With no Claude transcript to tell them apart, it lists every bead and
	// says so.
	_, bead := w.epic()
	got, err := w.sdlc("", "wrap")
	if err != nil || !strings.Contains(got, "beads opened since the session started, by any session:\n") || !strings.Contains(got, "  "+bead+" ") ||
		!strings.HasPrefix(got, "wrap, since 2026-01-02T03:04:05Z") || !strings.Contains(got, "during.go: During") || strings.Contains(got, "before.go: Before") || strings.Contains(got, "how the session went") {
		t.Fatalf("Codex session: got %v\n%s", err, got)
	}

	// Codex started from a Claude session's shell, then Claude from Codex's.
	w.env = append(slices.Clone(base), "CODEX_THREAD_ID="+id, "CLAUDE_CODE_SESSION_ID=s1")
	if got, err := w.sdlc("", "wrap"); err != nil || !strings.HasPrefix(got, "wrap, since 2026-01-02T03:04:05Z") {
		t.Errorf("Codex inside Claude: got %v\n%s", err, got)
	}
	w.write(claude, `{"type":"user","timestamp":"2026-01-03T00:00:00.000Z"}`+"\n")
	if got, err := w.sdlc("", "wrap"); err != nil || !strings.HasPrefix(got, "wrap, since 2026-01-03T00:00:00Z") {
		t.Errorf("Claude inside Codex: got %v\n%s", err, got)
	}
}

// wrap --tidy-only: while loto
// shows another session holding the repo, it removes no unfinished worktree and says so,
// and still deletes merged branches. It keeps a clean worktree loto check
// --worktree refuses (a session with no lock is in it). A finished worktree
// goes while the peer holds the repo, its untracked file saved to
// refs/wip/<branch>. With no peer, it
// tidies, a worktree on no branch too, names each lock loto doctor reclaimed,
// and writes no handoff. Each worktree and branch it removes says whether its
// work landed on main: a squash-merged branch, whose commits git cherry finds
// missing, has, through its merged PR; a branch whose PR merged into another
// base, as a stacked PR into its parent, has not; nor has a pushed worktree
// with no PR. When gh cannot say, it says that (sdlc-kog3). A finished
// worktree and branch whose tip is a merged PR's head plus an empty wip
// commit, as a stopped builder leaves, go too; a wip commit that changes a
// file, or an empty commit that is no wip, keeps the branch (sdlc-j7tv). Its help offers no --unattended: no caller is left.
func TestScenarioWrapTidyOnlyPeer(t *testing.T) {
	w := newWorld(t)
	w.leaveBranches()
	w.git("switch", "-q", "-c", "stacked", "main")
	w.write("work/s", "s")
	w.git("add", "s")
	w.git("commit", "-q", "-m", "stacked")
	w.write("gh/heads-stacked", w.git("rev-parse", "stacked"))
	w.write("gh/offmain-stacked", "")
	w.git("push", "-q", "-u", "origin", "stacked")
	w.git("push", "-q", "origin", "--delete", "stacked")
	w.git("switch", "-q", "main")
	w.shippedWorktree("peer", "peer")
	w.write("peer/f", "x")
	w.must(w.dir+"/peer", "git", "add", "f")
	w.must(w.dir+"/peer", "git", "commit", "-q", "-m", "f")
	w.must(w.dir+"/peer", "git", "push", "-q", "origin", "peer")
	w.git("worktree", "add", "-q", "--detach", w.dir+"/detached", "main")
	if got, err := w.sdlc("", "wrap", "--help"); err != nil || !strings.Contains(got, "--tidy-only") || strings.Contains(got, "unattended") {
		t.Fatalf("wrap --help, want --tidy-only and no --unattended: %v\n%s", err, got)
	}
	w.script("loto", `[ "$1" = status ] && echo '✓ target=a.go owner=12df epoch=1 mode=exclusive'
exit 0`)
	peer := "removed: no unfinished worktree: loto shows another session holding the repo: target=a.go owner=12df"
	done := w.finishedWorktree("done")
	unread := w.finishedWorktree("unread")
	w.must(unread, "git", "commit", "-q", "--allow-empty", "-m", "more")
	w.must(unread, "git", "push", "-q", "origin", "unread")
	w.write("gh/heads-unread", w.git("rev-parse", "unread"))
	w.write("gh/intomain-fails-unread", "")
	// each branch's PR merged at its first commit, and the branch gained one more
	after := func(branch, subject, file string) string {
		wt := w.finishedWorktree(branch)
		must(t, os.Remove(wt+"/wip.txt"))
		w.must(wt, "git", "commit", "-q", "--allow-empty", "-m", "built")
		w.write("gh/heads-"+branch, w.must(wt, "git", "rev-parse", "HEAD"))
		if file != "" {
			w.write("work/.claude/worktrees/"+branch+"/"+file, file)
			w.must(wt, "git", "add", file)
		}
		w.must(wt, "git", "commit", "-q", "--allow-empty", "-m", subject)
		w.git("push", "-q", "origin", "--delete", branch) // squash merged
		return wt
	}
	wipped := after("wipped", "wip: PR #954 stopped", "")
	edited := after("edited", "wip: PR #955 stopped", "left")
	noted := after("noted", "a note", "")
	landed := "landed on main: a merged PR holds its tip\n"
	if got, err := w.sdlc("", "wrap", "--tidy-only"); err != nil || !strings.Contains(got, peer) || !strings.Contains(got, "removed: branch merged: "+landed) ||
		!strings.Contains(got, "removed: worktree "+done+": "+landed) ||
		!strings.Contains(got, "removed: branch stacked: not on main: a PR not merged into main keeps its 1 commit on GitHub\n") ||
		!strings.Contains(got, "removed: worktree "+unread+": not known to be on main: ") || !strings.Contains(got, "HTTP 502\n") {
		t.Fatalf("got %v\n%s", err, got)
	}
	if exists(wipped) || w.git("branch", "--list", "wipped") != "" {
		t.Errorf("an empty wip commit on a merged PR's head keeps its worktree or branch")
	}
	if !exists(edited) || !exists(noted) {
		t.Errorf("wrap removed a commit that is no empty wip: edited kept=%v, noted kept=%v", exists(edited), exists(noted))
	}
	if exists(done) || w.git("show", "refs/wip/done:wip.txt") != "done" {
		t.Errorf("a finished worktree is kept while a peer holds the repo, or its file is not in refs/wip/done")
	}
	if _, err := os.Stat(w.dir + "/peer"); err != nil {
		t.Errorf("wrap removed a worktree while a peer held the repo: %v", err)
	}
	w.assertTidied(t)
	w.script("loto", `[ "$1 $2" = "check --worktree" ] && [ "$3" = "$WORLD/peer" ] && exit 1
`+fakes["loto"])
	if got, err := w.sdlc("", "wrap", "--tidy-only"); err != nil || strings.Contains(got, "removed: worktree "+w.dir+"/peer") {
		t.Fatalf("loto check refuses peer: got %v\n%s", err, got)
	} else if !strings.Contains(got, "removed: worktree "+w.dir+"/detached: landed on main\n") {
		t.Errorf("a worktree on no branch at main does not say it landed: got\n%s", got)
	}
	if _, err := os.Stat(w.dir + "/peer"); err != nil {
		t.Errorf("wrap removed a worktree loto check refused: %v", err)
	}
	w.script("loto", fakes["loto"])
	got, err := w.sdlc("", "wrap", "--tidy-only")
	if err != nil || !strings.Contains(got, "removed: worktree "+w.dir+"/peer: not on main: its 2 commits stay on GitHub\n") || strings.Contains(got, "handoff") {
		t.Fatalf("got %v\n%s", err, got)
	}
	if _, err := os.Stat(w.dir + "/detached"); err == nil {
		t.Errorf("wrap kept a free worktree on no branch")
	}
	if !strings.Contains(got, "removed: lock cmd/sdlc/wrap.go\n") || strings.Contains(got, "stale_locks") || strings.Contains(got, "guard=") {
		t.Errorf("wrap names each lock doctor reclaimed and nothing else from its report: got\n%s", got)
	}
}

// wrap --tidy-only keeps every unfinished worktree, and says why, when loto
// is missing or loto check --worktree errors; with loto answering it removes
// a clean pushed worktree. A finished worktree goes in each case, and loto
// check --worktree is not run for it.
func TestScenarioWrapTidyKeepsWorktreesWithoutLoto(t *testing.T) {
	w := newWorld(t)
	w.shippedWorktree("peer", "peer")
	tidy := func() string {
		t.Helper()
		got, err := w.sdlc("", "wrap", "--tidy-only")
		if err != nil {
			t.Fatalf("%v\n%s", err, got)
		}
		return got
	}
	kept := func() bool { _, err := os.Stat(w.dir + "/peer"); return err == nil }

	done := w.finishedWorktree("done")
	w.script("loto", `[ "$1 $2" = "check --worktree" ] && { echo "$3" >> "$WORLD/loto-checks"; echo boom >&2; exit 2; }
`+fakes["loto"])
	if got := tidy(); !kept() || !strings.Contains(got, "kept: worktree peer: loto check --worktree "+w.dir+"/peer") || exists(done) {
		t.Errorf("loto check errors: kept=%v, finished kept=%v\n%s", kept(), exists(done), got)
	}
	if checks, _ := os.ReadFile(w.dir + "/loto-checks"); strings.Contains(string(checks), done) {
		t.Errorf("loto check --worktree ran for the finished worktree: %s", checks)
	}

	done = w.finishedWorktree("done2")
	w.without("loto")
	if got := tidy(); !kept() || !strings.Contains(got, "kept: every unfinished worktree: loto is missing") || exists(done) {
		t.Errorf("loto missing: kept=%v, finished kept=%v\n%s", kept(), exists(done), got)
	}

	w.script("loto", fakes["loto"])
	w.setPath(w.dir + "/bin:" + os.Getenv("PATH"))
	if got := tidy(); kept() || !strings.Contains(got, "removed: worktree "+w.dir+"/peer") {
		t.Errorf("loto answers: kept=%v\n%s", kept(), got)
	}
}

// wrap --tidy-only removes a clean, pushed worktree no live session is in,
// though loto never tracked it, once loto doctor has reclaimed a dead
// session's lock that would read as a peer; it keeps a subagent's worktree
// touched in the last day, and removes it once a day has passed. It keeps a
// locked worktree, as a review reads (sdlc-8okz.5), and one whose branch
// has an open PR, named with the PR's number, or whose open PRs gh cannot
// list (sdlc-3wz6), even when its lock names a session that has stopped, as
// Claude Code leaves it (sdlc-v2y3.39). It forgets
// a worktree whose folder is gone.
func TestScenarioWrapTidyRemovesFreeWorktrees(t *testing.T) {
	w := newWorld(t)
	w.shippedWorktree("free", "free")
	held := w.work + "/.claude/worktrees/held"
	stopped := exec.Command("true")
	must(t, stopped.Run())
	w.git("worktree", "add", "-q", "--lock", "--reason", fmt.Sprintf("claude agent x (pid %d start Tue Nov 10 11:53:41 2026)", stopped.Process.Pid), held, "-b", "held", "main")
	w.must(held, "git", "commit", "-q", "--allow-empty", "-m", "built")
	w.git("push", "-q", "origin", "held")
	w.write("gh/open-held", "1248")
	// #731 let tidy remove a worktree whose branch has no commit of its own
	// once its bead closed, and no check then asked about its open PR
	_, bead := w.epic()
	w.bd("close", bead)
	unstarted := w.work + "/.claude/worktrees/unstarted"
	w.git("worktree", "add", "-q", unstarted, "-b", bead+"-unstarted", "main")
	w.git("push", "-q", "origin", bead+"-unstarted")
	w.write("gh/open-"+bead+"-unstarted", "1249")
	w.shippedWorktree("agent", "worktree-agent-a1")
	w.git("worktree", "add", "-q", "--lock", "--detach", w.dir+"/sdlc-review-1", "main") // a review reads it
	w.script("loto", `[ "$1" = status ] && [ ! -e "$WORLD/repaired" ] && echo '✓ target=a.go owner=dead epoch=1 mode=exclusive'
[ "$1" = doctor ] && touch "$WORLD/repaired"
`+fakes["loto"])
	got, err := w.sdlc("", "wrap", "--tidy-only")
	if err != nil || !strings.Contains(got, "removed: worktree "+w.dir+"/free") || strings.Contains(got, "another session") {
		t.Fatalf("stale lock: got %v\n%s", err, got)
	}
	if strings.Contains(got, "sdlc-review-1") || !exists(w.dir+"/sdlc-review-1") {
		t.Errorf("wrap removed a locked worktree a review reads: got\n%s", got)
	}
	if !strings.Contains(got, "kept: worktree worktree-agent-a1: a subagent's, touched in the last day") {
		t.Errorf("wrap removed a subagent's fresh worktree: got\n%s", got)
	}
	if !exists(held) || !strings.Contains(got, "kept: worktree "+held+": branch held has open PR #1248") {
		t.Errorf("wrap removed the worktree of an open PR, or did not name it: got\n%s", got)
	}
	if !exists(unstarted) || !strings.Contains(got, "kept: worktree "+unstarted+": branch "+bead+"-unstarted has open PR #1249") {
		t.Errorf("wrap removed the worktree of a closed bead's open PR with no commit of its own, or did not name it: got\n%s", got)
	}
	w.git("worktree", "add", "-q", w.dir+"/gone", "-b", "gone", "main")
	must(t, os.RemoveAll(w.dir+"/gone"))
	w.write("gh/open-fails", "")
	if got, err := w.sdlc("", "wrap", "--tidy-only"); err != nil || strings.Contains(got, "gone") || strings.Contains(w.git("worktree", "list"), "/gone") {
		t.Errorf("worktree whose folder is gone: got %v\n%s", err, got)
	} else if !exists(held) || !strings.Contains(got, "kept: worktree "+held+": branch held may have an open PR: gh pr list") || !strings.Contains(got, "HTTP 502") {
		t.Errorf("wrap removed a worktree whose open PRs gh could not list, or did not say why: got\n%s", got)
	}
	must(t, os.Remove(w.dir+"/gh/open-fails"))
	index := w.git("-C", w.dir+"/agent", "rev-parse", "--path-format=absolute", "--git-path", "index")
	old := time.Now().Add(-25 * time.Hour)
	must(t, os.Chtimes(strings.TrimSpace(index), old, old))
	if got, err := w.sdlc("", "wrap", "--tidy-only"); err != nil || !strings.Contains(got, "removed: worktree "+w.dir+"/agent") {
		t.Errorf("day-old subagent worktree: got %v\n%s", err, got)
	}
}

// wrap --tidy-only removes a branch merged at a head this checkout never saw
// and names a dirty checkout as kept. It prunes origin's deleted branches
// unless --no-fetch says to tidy against origin as last fetched.
func TestScenarioWrapTidyFetchesMergedHead(t *testing.T) {
	for _, c := range []struct {
		name   string
		flag   []string
		pruned bool
	}{{"fetch", nil, true}, {"no fetch", []string{"--no-fetch"}, false}} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			w.write("work/tracked", "x")
			w.git("add", "tracked")
			w.git("commit", "-q", "-m", "tracked")
			w.git("switch", "-q", "-c", "pr", "main")
			w.write("work/pr", "x")
			w.git("add", "pr")
			w.git("commit", "-q", "-m", "pr")
			w.git("push", "-q", "-u", "origin", "pr")
			w.git("push", "-q", "origin", "main:stale")
			w.must(w.dir, "git", "-C", "origin.git", "update-ref", "-d", "refs/heads/stale")
			w.git("switch", "-q", "main")
			w.must(w.dir, "git", "-C", "origin.git", "config", "uploadpack.allowAnySHA1InWant", "true") // as GitHub allows
			w.must(w.dir, "git", "clone", "-q", "-b", "pr", "origin.git", "github")
			w.must(w.dir, "git", "-C", "github", "commit", "-q", "--allow-empty", "-m", "update branch")
			w.must(w.dir, "git", "-C", "github", "push", "-q", "origin", "pr")
			w.write("gh/heads-pr", w.must(w.dir, "git", "-C", "github", "rev-parse", "HEAD"))
			w.must(w.dir, "git", "-C", "github", "push", "-q", "origin", "--delete", "pr")
			w.write("work/tracked", "y")
			got, err := w.sdlc("", append([]string{"wrap", "--tidy-only"}, c.flag...)...)
			if err != nil || !strings.Contains(got, "removed: branch pr") {
				t.Errorf("got %v, want branch pr removed:\n%s", err, got)
			}
			if _, err := w.run(w.work, "", "git", "rev-parse", "-q", "--verify", "refs/remotes/origin/stale"); (err != nil) != c.pruned {
				t.Errorf("origin/stale: got %v, want pruned=%v", err, c.pruned)
			}
			if !strings.Contains(got, "uncommitted changes in "+w.work) {
				t.Errorf("a dirty checkout is not named:\n%s", got)
			}
		})
	}
}

// wrap names a live sweep and the bead it is on, and each worktree locked by
// a live pid, with how long each has run; it names nothing whose status file
// is ended, whose pid is dead, which is the worktree wrap runs in, or whose
// lock is held by the session wrap runs in, an ancestor of wrap. The
// lines are compared, with their numbers and names masked, to
// testdata/wrap-running.golden.
func TestScenarioWrapNamesWhatStillRuns(t *testing.T) {
	w := newWorld(t)
	w.env = append(w.env, "CLAUDE_CODE_SESSION_ID=s1")
	gone := exec.Command("true")
	must(t, gone.Run())
	other := exec.Command("sleep", "60") // another session: live, and no ancestor of wrap
	must(t, other.Start())
	t.Cleanup(func() { _ = other.Process.Kill(); _ = other.Wait() })
	reason := func(pid int) string {
		return fmt.Sprintf("claude agent x (pid %d start Wed Nov 11 00:48:58 2026)", pid)
	}
	w.git("worktree", "add", "-q", "--lock", "--reason", reason(other.Process.Pid), w.dir+"/agent", "-b", "agent", "main")
	w.git("worktree", "add", "-q", "--lock", "--reason", reason(gone.Process.Pid), w.dir+"/dead", "-b", "dead", "main")
	// the session wrap runs in made this one for its own agent: the test is wrap's parent
	w.git("worktree", "add", "-q", "--lock", "--reason", reason(os.Getpid()), w.dir+"/mine", "-b", "mine", "main")
	for _, dir := range []string{w.work, w.dir + "/agent"} {
		w.write(strings.TrimPrefix(transcripts(w.dir, dir), w.dir+"/")+"/s1.jsonl", `{"type":"user","timestamp":"2026-01-02T03:04:05.000Z"}`+"\n")
	}
	status := w.dir + "/state/sdlc/sweep/" + strings.ReplaceAll(w.git("rev-parse", "--path-format=absolute", "--git-common-dir"), "/", "%") + ".json"
	sweep := func(pid int, ended string) {
		w.write(strings.TrimPrefix(status, w.dir+"/"), fmt.Sprintf(`{"pid":%d,"builders":[{"kind":"bead","id":"sdlc-x1","since":%q}],"ended":%s}`, pid, time.Now().Add(-90*time.Minute).Format(time.RFC3339), ended))
	}
	running := func(dir string) string {
		t.Helper()
		out, err := w.run(dir, "", sdlcBin, "wrap")
		if err != nil {
			t.Fatalf("wrap in %s: %v\n%s", dir, err, out)
		}
		var lines []string
		for l := range strings.SplitSeq(out, "\n") {
			if strings.HasPrefix(l, "still running: ") {
				lines = append(lines, l)
			}
		}
		return strings.Join(lines, "\n")
	}
	mask := strings.NewReplacer(w.dir+"/agent", "<worktree>", "sdlc-x1", "<id>")
	numbers := regexp.MustCompile(`pid \d+|\d+h \d+m`)
	golden, err := os.ReadFile("testdata/wrap-running.golden")
	must(t, err)
	sweep(os.Getpid(), "null")
	got := numbers.ReplaceAllStringFunc(mask.Replace(running(w.work)), func(s string) string {
		if strings.HasPrefix(s, "pid") {
			return "pid <pid>"
		}
		return "<h>h <m>m"
	})
	if got+"\n" != string(golden) {
		t.Errorf("got\n%s\nwant\n%s", got, golden)
	}
	if got := running(w.work); !regexp.MustCompile(`on bead sdlc-x1 for 1h 3[01]m`).MatchString(got) {
		t.Errorf("a sweep on a bead for 90 minutes: got\n%s", got)
	}
	sweep(os.Getpid(), `"done"`)
	if got := running(w.work); strings.Contains(got, "sweep") {
		t.Errorf("an ended sweep: got\n%s", got)
	}
	sweep(gone.Process.Pid, "null")
	if got := running(w.work); strings.Contains(got, "sweep") || strings.Contains(got, "dead") {
		t.Errorf("a dead sweep or a lock on a dead pid: got\n%s", got)
	}
	if got := running(w.dir + "/agent"); strings.Contains(got, "agent") {
		t.Errorf("the worktree wrap runs in: got\n%s", got)
	}
	if got := running(w.work); strings.Contains(got, "mine") {
		t.Errorf("a worktree locked by the session wrap runs in: got\n%s", got)
	}
}

// wrap --tidy-only removes the scratch worktree of an sdlc run that died, its
// edit saved to refs/wip/<folder name> on top of a HEAD no branch holds, and
// does so with loto missing: the ended process is a fact. It keeps one whose
// run still goes, one a dead Claude Code agent left, one with no edit whose
// HEAD is on no branch, and one whose save fails, its files as they were.
func TestTidyRemovesDeadScratchWorktree(t *testing.T) {
	w := newWorld(t)
	w.without("loto")
	ended := exec.Command("true")
	must(t, ended.Run())
	dead := fmt.Sprintf("sdlc (pid %d)", ended.Process.Pid)
	path := func(name string) string { return w.dir + "/sdlc-simplify-" + name }
	heads := map[string]string{}
	for _, c := range []struct{ name, reason, edit string }{
		{"dead", dead, "cut"},
		{"live", fmt.Sprintf("sdlc (pid %d)", os.Getpid()), "cut"},
		{"agent", fmt.Sprintf("claude agent x (pid %d)", ended.Process.Pid), "cut"},
		{"clean", dead, ""},
		{"nested", dead, "cut"},
	} {
		wt := path(c.name)
		w.git("worktree", "add", "-q", "--lock", "--reason", c.reason, "--detach", wt, "main")
		w.must(wt, "git", "commit", "-q", "--allow-empty", "-m", c.name) // on no branch
		heads[c.name] = w.must(wt, "git", "rev-parse", "HEAD")
		if c.edit != "" {
			w.write("sdlc-simplify-"+c.name+"/edit.txt", c.edit)
		}
	}
	w.must(path("nested"), "git", "init", "-q", "sub")
	w.must(path("nested")+"/sub", "git", "commit", "-q", "--allow-empty", "-m", "sub")

	got, err := w.sdlc("", "wrap", "--tidy-only")
	if err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	if exists(path("dead")) || !strings.Contains(got, "removed: worktree "+path("dead")) || strings.Contains(w.git("worktree", "list"), path("dead")) {
		t.Errorf("the dead run's worktree stays:\n%s", got)
	}
	const ref = "refs/wip/sdlc-simplify-dead"
	if edit, err := w.run(w.work, "", "git", "show", ref+":edit.txt"); err != nil || edit != "cut" {
		t.Errorf("%s:edit.txt = %q, %v, want the edit", ref, edit, err)
	}
	if parent, err := w.run(w.work, "", "git", "rev-parse", ref+"^1"); err != nil || parent != heads["dead"] {
		t.Errorf("%s^1 = %q, %v, want the worktree's HEAD %s", ref, parent, err, heads["dead"])
	}
	for name, why := range map[string]string{
		"live":   "uncommitted changes in worktree " + path("live"),
		"agent":  "uncommitted changes in worktree " + path("agent"),
		"clean":  "worktree " + path("clean") + ": 1 commits on no branch",
		"nested": "worktree " + path("nested") + ": a nested repo a save would not hold",
	} {
		if !exists(path(name)) || !strings.Contains(got, "kept: "+why) {
			t.Errorf("%s: kept = %v, want it kept and named %q:\n%s", name, exists(path(name)), why, got)
			continue
		}
		if head := w.must(path(name), "git", "rev-parse", "HEAD"); head != heads[name] {
			t.Errorf("%s: HEAD = %s, want %s", name, head, heads[name])
		}
		if name == "clean" {
			continue
		}
		if edit, err := os.ReadFile(path(name) + "/edit.txt"); err != nil || string(edit) != "cut" {
			t.Errorf("%s: edit.txt = %q, %v, want it as it was", name, edit, err)
		}
	}
	if !exists(path("nested") + "/sub/.git") {
		t.Error("the nested repo is gone")
	}
}
