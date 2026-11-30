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
// session opened, and writes nothing to bd. Without a transcript it refuses,
// and it takes no handoff answers.
func TestScenarioWrap(t *testing.T) {
	w := newWorld(t)
	w.env = append(w.env, "CLAUDE_CODE_SESSION_ID=s1")
	if got, err := w.sdlc("", "wrap"); err == nil || !strings.Contains(got, `found none for session "s1"`) {
		t.Fatalf("no transcript: got %v\n%s", err, got)
	}
	w.write(strings.TrimPrefix(transcripts(w.dir, w.work), w.dir+"/")+"/s1.jsonl", `{"type":"summary"}`+"\n"+`{"type":"user","timestamp":"2026-01-02T03:04:05.000Z"}`+"\n")
	w.write("work/added.go", "package main\n\nfunc Added() {}\n")
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "added")
	got, err := w.sdlc("", "wrap")
	if err != nil || !strings.HasPrefix(got, "wrap, since 2026-01-02T03:04:05Z\nbd lint: no epic is in progress\n") || !strings.Contains(got, "added.go: Added") {
		t.Fatalf("no epic: got %v\n%s", err, got)
	}
	w.write("work/sub/.keep", "")
	if got, err := w.run(w.work+"/sub", "", sdlcBin, "wrap"); err != nil || !strings.HasPrefix(got, "wrap, since 2026-01-02T03:04:05Z\n") {
		t.Fatalf("run from a subdirectory: got %v\n%s", err, got)
	}
	epic, _ := w.epic()
	if got, err := w.sdlc("", "wrap"); err != nil || strings.Contains(got, "no open beads") || !strings.Contains(got, "beads opened:") || !strings.Contains(got, "added.go: Added") {
		t.Fatalf("epic in progress: got %v\n%s", err, got)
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

	got, err := w.sdlc("", "wrap")
	if err != nil || !strings.HasPrefix(got, "wrap, since 2026-01-02T03:04:05Z\n") || !strings.Contains(got, "during.go: During") || strings.Contains(got, "before.go: Before") {
		t.Fatalf("Codex session: got %v\n%s", err, got)
	}

	// Codex started from a Claude session's shell, then Claude from Codex's.
	w.env = append(slices.Clone(base), "CODEX_THREAD_ID="+id, "CLAUDE_CODE_SESSION_ID=s1")
	if got, err := w.sdlc("", "wrap"); err != nil || !strings.HasPrefix(got, "wrap, since 2026-01-02T03:04:05Z\n") {
		t.Errorf("Codex inside Claude: got %v\n%s", err, got)
	}
	w.write(claude, `{"type":"user","timestamp":"2026-01-03T00:00:00.000Z"}`+"\n")
	if got, err := w.sdlc("", "wrap"); err != nil || !strings.HasPrefix(got, "wrap, since 2026-01-03T00:00:00Z\n") {
		t.Errorf("Claude inside Codex: got %v\n%s", err, got)
	}
}

// wrap lists each review escape whose fix merged since the repo's last
// wrap, or with none since the session started, with who reviewed the
// escaped PR, and the step naming sdlc's findings.md, which this repo lacks:
// fix #3 changes a line #1 wrote and one #2 wrote, and cubic reviewed #1, so
// #2, which no one reviewed, escaped no review. A wrap whose read fails
// records no time; a second wrap lists none (R33).
func TestScenarioWrapListsEscapes(t *testing.T) {
	w := newWorld(t)
	w.env = append(w.env, "CLAUDE_CODE_SESSION_ID=s1")
	w.write(strings.TrimPrefix(transcripts(w.dir, w.work), w.dir+"/")+"/s1.jsonl", `{"type":"user","timestamp":"2026-01-02T03:04:05.000Z"}`+"\n")
	for _, c := range []struct{ subject, a, b string }{{"feat: a (#1)", "1", ""}, {"feat: b (#2)", "1", "1"}, {"fix: a (#3)", "2", "2"}} {
		w.write("work/a.go", "package main\n\nfunc A() int {\n\treturn "+c.a+"\n}\n")
		if c.b != "" {
			w.write("work/b.go", "package main\n\nfunc B() int {\n\treturn "+c.b+"\n}\n")
		}
		w.git("add", "-A")
		w.git("commit", "-q", "-m", c.subject)
	}
	w.write("gh/merged-fails", "")
	if got, err := w.sdlc("", "wrap"); err != nil || !strings.Contains(got, "escapes not read") {
		t.Fatalf("a failed read: got %v\n%s", err, got)
	}
	must(t, os.Remove(w.dir+"/gh/merged-fails"))
	w.write("gh/pr-list-merged", `[{"number":3,"title":"fix: a","mergedAt":"2026-01-03T00:00:00Z"},
{"number":2,"title":"feat: b","mergedAt":"2026-01-02T00:00:00Z"},
{"number":1,"title":"feat: a","mergedAt":"2026-01-01T00:00:00Z","reviews":[{"author":{"login":"cubic-dev-ai"},"body":"ok"}]}]`)
	one, two := "fix #3 blames #1, reviewed by cubic\n", "blames #2"
	// A kind findings.md already names gets a hard stop or a sharper example, not a wider line;
	// only a new kind gets a line.
	step := "step: for each bug, if a line in sdlc's skills/review/references/findings.md already names its kind, do not widen that line: add a hard stop that catches it (a test, a lint rule, a ship refusal) or sharpen that line's example; only a kind no line names gets a line, under its heading, merging or cutting lines to keep the file within 1,000 words; a lint rule, a ship refusal or a new line comes only while sdlc --outcomes shows rework at 4 of the last 50 PRs or less; above that, a hard stop is a test that fails on that escape, and a new kind gets one; edit it in a new worktree of sdlc off origin/main, not sdlc's own checkout"
	got, err := w.sdlc("", "wrap")
	if err != nil || !strings.Contains(got, "review escapes since the last wrap:\n  "+one) || strings.Contains(got, two) || !strings.Contains(got, step) || strings.Contains(got, "widen the line") {
		t.Fatalf("got %v\n%s\nwant the reviewed escape, not the unreviewed one, and\n%s", err, got, step)
	}
	if got, err := w.sdlc("", "wrap"); err != nil || strings.Contains(got, "blames") || strings.Contains(got, step) {
		t.Errorf("a second wrap lists the first's escapes: got %v\n%s", err, got)
	}
}

// wrap in a folder with no .git, as a nugbase, reads no PRs: a merged-PR
// list that cannot be read prints no "escapes not read" line.
func TestScenarioWrapNoGitReadsNoEscapes(t *testing.T) {
	w := newWorld(t)
	w.env = append(w.env, "CLAUDE_CODE_SESSION_ID=s1", "GIT_CEILING_DIRECTORIES="+w.dir)
	w.must(w.dir, "rm", "-rf", "work/.git")
	w.write(strings.TrimPrefix(transcripts(w.dir, w.work), w.dir+"/")+"/s1.jsonl", `{"type":"user","timestamp":"2026-01-02T03:04:05.000Z"}`+"\n")
	w.write("gh/pr-list-merged", "not json")
	if got, err := w.sdlc("", "wrap"); err != nil || strings.Contains(got, "escapes not read") {
		t.Fatalf("got %v\n%s\nwant no escapes line", err, got)
	}
}

// wrap --tidy-only --unattended, as the plugin's mod runs it: while loto
// shows another session holding the repo, it removes no unfinished worktree and says so,
// and still deletes merged branches. It keeps a clean worktree loto check
// --worktree refuses (a session with no lock is in it). A finished worktree
// goes while the peer holds the repo, its untracked file saved to
// refs/wip/<branch>. With no peer, it
// tidies, a worktree on no branch too, names each lock loto doctor reclaimed,
// and writes no handoff. Where bd does not track the work, it does nothing.
func TestScenarioWrapTidyOnlyUnattended(t *testing.T) {
	w := newWorld(t)
	w.leaveBranches()
	w.shippedWorktree("peer", "peer")
	w.git("worktree", "add", "-q", "--detach", w.dir+"/detached", "main")
	if err := os.Rename(w.work+"/.beads", w.dir+"/beads"); err != nil {
		t.Fatal(err)
	}
	if got, err := w.sdlc("", "wrap", "--tidy-only", "--unattended"); err != nil || got != "" || !strings.Contains(w.git("branch"), "merged") {
		t.Fatalf("untracked repo: got %v %q, want nothing done", err, got)
	}
	if err := os.Rename(w.dir+"/beads", w.work+"/.beads"); err != nil {
		t.Fatal(err)
	}
	w.script("loto", `[ "$1" = status ] && echo '✓ target=a.go owner=12df epoch=1 mode=exclusive'
exit 0`)
	peer := "removed: no unfinished worktree: loto shows another session holding the repo: target=a.go owner=12df"
	done := w.finishedWorktree("done")
	if got, err := w.sdlc("", "wrap", "--tidy-only", "--unattended"); err != nil || !strings.Contains(got, peer) || !strings.Contains(got, "removed: branch merged") {
		t.Fatalf("got %v\n%s", err, got)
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
	if got, err := w.sdlc("", "wrap", "--tidy-only", "--unattended"); err != nil || strings.Contains(got, "worktree "+w.dir+"/peer\n") {
		t.Fatalf("loto check refuses peer: got %v\n%s", err, got)
	}
	if _, err := os.Stat(w.dir + "/peer"); err != nil {
		t.Errorf("wrap removed a worktree loto check refused: %v", err)
	}
	w.script("loto", fakes["loto"])
	got, err := w.sdlc("", "wrap", "--tidy-only", "--unattended")
	if err != nil || !strings.Contains(got, "removed: worktree "+w.dir+"/peer") || strings.Contains(got, "handoff") {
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
// locked worktree, as a review reads (sdlc-8okz.5). It forgets
// a worktree whose folder is gone.
func TestScenarioWrapTidyRemovesFreeWorktrees(t *testing.T) {
	w := newWorld(t)
	w.shippedWorktree("free", "free")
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
	w.git("worktree", "add", "-q", w.dir+"/gone", "-b", "gone", "main")
	must(t, os.RemoveAll(w.dir+"/gone"))
	if got, err := w.sdlc("", "wrap", "--tidy-only"); err != nil || strings.Contains(got, "gone") || strings.Contains(w.git("worktree", "list"), "/gone") {
		t.Errorf("worktree whose folder is gone: got %v\n%s", err, got)
	}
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
// is ended, whose pid is dead, or which is the worktree wrap runs in. The
// lines are compared, with their numbers and names masked, to
// testdata/wrap-running.golden.
func TestScenarioWrapNamesWhatStillRuns(t *testing.T) {
	w := newWorld(t)
	w.env = append(w.env, "CLAUDE_CODE_SESSION_ID=s1")
	gone := exec.Command("true")
	must(t, gone.Run())
	live := fmt.Sprintf("claude agent x (pid %d start Wed Nov 11 00:48:58 2026)", os.Getpid())
	dead := fmt.Sprintf("claude agent x (pid %d start Wed Nov 11 00:48:58 2026)", gone.Process.Pid)
	w.git("worktree", "add", "-q", "--lock", "--reason", live, w.dir+"/agent", "-b", "agent", "main")
	w.git("worktree", "add", "-q", "--lock", "--reason", dead, w.dir+"/dead", "-b", "dead", "main")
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
}
