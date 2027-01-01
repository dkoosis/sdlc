package main

import (
	"bufio"
	"cmp"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// sdlc status <epic> says where each of its beads stands, its work not on
// GitHub and its runs' cost, as status.golden holds; a claim held by a sweep
// that has ended reads as ready, and a bead deferred to a date as deferred
// until that date. A bead closed with no PR but a posted result, its close
// reason, counts as landed; one closed with bd's bare "Closed", or as won't
// do, does not. It names no requirement and asks bd, git
// and gh for nothing that writes (R47).
func TestScenarioStatus(t *testing.T) {
	w := newWorld(t)
	bead := func(id, title, status, extra string) string {
		return fmt.Sprintf(`{"id":%q,"title":%q,"status":%q,"parent":"ex-e","issue_type":"task","created_at":"2026-11-01T00:00:0%sZ"%s}`, id, title, status, id[len(id)-1:], extra)
	}
	w.write("bd/all", "["+strings.Join([]string{
		`{"id":"ex-e","title":"notes app saves and lists notes","status":"open","issue_type":"epic","created_at":"2026-11-01T00:00:00Z"}`,
		bead("ex-e.1", "note saves to disk", "closed", ""),
		bead("ex-e.2", "notes list shows newest first", "open", ""),
		bead("ex-e.3", "note title is trimmed", "in_progress", fmt.Sprintf(`,"assignee":"sweep-%d"`, os.Getpid())),
		bead("ex-e.4", "note body keeps line breaks", "open", ""),
		bead("ex-e.5", "notes sync to the server", "open", `,"labels":["needs-dk"]`),
		bead("ex-e.6", "note search finds a word", "in_progress", `,"assignee":"sweep-999999"`),
		bead("ex-e.7", "notes export to CSV", "open", ""),
		bead("ex-e.8", "note tags show in the list", "in_progress", ""),
		bead("ex-e.9", "review the words ex-e shows the client's user (7 lines)", "open", `,"labels":["needs-dk"]`),
		`{"id":"ex-e.10","title":"notes print","status":"deferred","parent":"ex-e","issue_type":"task","created_at":"2026-11-01T00:00:10Z","defer_until":"2026-11-30T12:00:00Z"}`,
		`{"id":"ex-e.11","title":"notes share","status":"deferred","parent":"ex-e","issue_type":"task","created_at":"2026-11-01T00:00:11Z"}`,
		`{"id":"ex-e.12","title":"notes reading is posted","status":"closed","parent":"ex-e","issue_type":"task","created_at":"2026-11-01T00:00:12Z","close_reason":"posted the week's reading: 40 notes saved"}`,
		`{"id":"ex-e.13","title":"notes cache is cleared","status":"closed","parent":"ex-e","issue_type":"task","created_at":"2026-11-01T00:00:13Z","close_reason":"Closed"}`,
		`{"id":"ex-e.14","title":"notes export to PDF","status":"closed","parent":"ex-e","issue_type":"task","created_at":"2026-11-01T00:00:14Z","close_reason":"won't do: duplicate of ex-e.7"}`,
		`{"id":"ex-e.15","title":"notes import","status":"closed","parent":"ex-e","issue_type":"task","created_at":"2026-11-01T00:00:15Z","close_reason":"split into ex-e.16 and ex-e.17"}`,
		`{"id":"ex-e.16","title":"notes variant B","status":"closed","parent":"ex-e","issue_type":"task","created_at":"2026-11-01T00:00:16Z","close_reason":"sdlc health closed ex-e.16: no variant moved the measure"}`,
		`{"id":"ex-e.17","title":"which notes store?","status":"closed","parent":"ex-e","issue_type":"task","created_at":"2026-11-01T00:00:17Z","close_reason":"hold ended: PR #9 merged"}`,
		`{"id":"ox-1","title":"another epic's bead","status":"open","issue_type":"task"}`,
		`{"id":"ox-2","title":"a bead whose question waits","status":"open","issue_type":"feature"}`,
		`{"id":"ox-2.1","title":"which store?","status":"open","parent":"ox-2","issue_type":"task","labels":["needs-dk"]}`,
		`{"id":"ox-2.1.1","title":"the stores are compared","status":"closed","parent":"ox-2.1","issue_type":"task","close_reason":"posted the comparison"}`,
		`{"id":"ox-2.2","title":"which format?","status":"closed","parent":"ox-2","issue_type":"task","labels":["needs-dk"],"close_reason":"dk: JSON"}`,
	}, ",")+"]")
	w.write("bd/ready", `[{"id":"ex-e.2"},{"id":"ex-e.4"},{"id":"ox-1"},{"id":"ox-2"}]`)
	w.write("bd/blocked", `[{"id":"ex-e.7","blocked_by":["ex-e.6"]}]`)
	w.write("bd/comments-ex-e.4", `[{"text":"stopped at the time limit, 1 of 2: it changed note.go, kept on ex-e.4-note-body-keeps-line."}]`)
	w.write("state/sdlc/sweep/runs.jsonl", strings.Join([]string{
		`{"bead":"ex-e.1","outcome":"done","cost":1.00}`, `{"bead":"ex-e.2","outcome":"done","cost":0.90}`,
		`{"bead":"ex-e.4","outcome":"limit","cost":0.60}`, `{"bead":"ex-e-check","outcome":"done","cost":0.50}`,
		`{"bead":"triage-ex-e.4","outcome":"settled","cost":0.40}`, `{"bead":"ox-1","outcome":"done","cost":2.00}`, `not json`,
	}, "\n")+"\n")
	w.write("gh/pr-list-open", `[{"number":12,"title":"feat: notes list shows newest first","headRefName":"ex-e.2-notes-list-shows-newest"}]`)
	w.write("gh/pr-list-merged", `[{"number":11,"title":"feat: note saves to disk","baseRefName":"main","body":"Closes: ex-e.1\n"}]`)
	// ex-e.3's builder has two commits not pushed and a file not committed
	const branch = "ex-e.3-note-title-is-trimmed"
	tree := w.work + "/.claude/worktrees/" + branch
	w.git("worktree", "add", "-q", "-b", branch, tree)
	for _, f := range []string{"a.go", "b.go"} {
		w.write("work/.claude/worktrees/"+branch+"/"+f, "package main\n")
		w.must(tree, "git", "add", f)
		w.must(tree, "git", "commit", "-q", "-m", f)
	}
	w.write("work/.claude/worktrees/"+branch+"/main.go", "package main // trimmed\n")
	realGit, err := exec.LookPath("git")
	must(t, err)
	w.script("git", `echo "$*" >> "$WORLD/git.log"
exec `+realGit+` "$@"`)
	w.script("bd", `echo "$*" >> "$WORLD/bd.log"
case "$1" in list) cat "$WORLD/bd/all";; ready) cat "$WORLD/bd/ready";; blocked) cat "$WORLD/bd/blocked";;
comments) cat "$WORLD/bd/comments-$2" 2>/dev/null || echo '[]';; *) exit 1;; esac`)
	got, err := w.sdlc("", "status", "ex-e")
	want, _ := os.ReadFile("testdata/status.golden")
	if err != nil || got+"\n" != string(want) {
		t.Fatalf("got %v\n%s\nwant\n%s", err, got, want)
	}
	if r := regexp.MustCompile(`\bR[0-9]+\b`).FindString(got); r != "" {
		t.Errorf("the status names %s", r)
	}
	logs, _ := os.ReadFile(w.dir + "/bd.log")
	gits, _ := os.ReadFile(w.dir + "/git.log")
	for name, c := range map[string]struct {
		log    string
		writes string
	}{
		"bd":  {string(logs), `(?m)^(create|update|close|reopen|delete|label|dep|comments add)\b`},
		"git": {string(gits), `(?m)(^| )(commit|push|fetch|pull|switch|checkout|reset|merge|rebase|tag|update-ref|worktree (add|remove|prune|move)|branch (-[dDmMcf]|[^-]))( |$)`},
		"gh":  {w.calls(), `pr (merge|comment|create|edit|close|update-branch)|api --method|-f state=`},
	} {
		if m := regexp.MustCompile(c.writes).FindString(c.log); m != "" {
			t.Errorf("sdlc status asked %s to write (%q):\n%s", name, m, c.log)
		}
	}
	// a task's or feature's id prints its own line in an epic's words, then
	// each bead beneath it, its work not on GitHub and its runs (sdlc-rn7a)
	for id, want := range map[string]string{
		"ex-e.1": "ex-e.1 note saves to disk: landed as #11\n1 run, $1.00 so far",
		"ex-e.3": "ex-e.3 note title is trimmed: building\nnot on GitHub: " + branch + ": 2 commits, 1 uncommitted file\n0 runs, $0.00 so far",
		"ex-e.4": "ex-e.4 note body keeps line breaks: stopped at the time limit, 1 of 2\n2 runs, $1.00 so far",
		"ox-2":   "ox-2 a bead whose question waits: waiting on dk\nox-2.1 which store?: waiting on dk\nox-2.1.1 the stores are compared: landed with no PR: posted the comparison\nox-2.2 which format?: landed with no PR: dk: JSON\n0 runs, $0.00 so far",
	} {
		if got, err := w.sdlc("", "status", id); err != nil || got != want {
			t.Errorf("sdlc status %s: %v\n%s\nwant\n%s", id, err, got, want)
		}
	}
	if got, err := w.sdlc("", "status", "--help"); err != nil || !strings.Contains(strings.Join(strings.Fields(got), " "), "Any bead's id") {
		t.Errorf("the help does not say the id may be any bead's: %v\n%s", err, got)
	}
	// a bead's branch in the main checkout counts
	w.git("switch", "-q", "-c", "ex-e.8-note-tags-show")
	w.git("commit", "-q", "--allow-empty", "-m", "tags")
	if got, err := w.sdlc("", "status", "ex-e"); err != nil || !strings.Contains(got, "\nnot on GitHub: ex-e.8-note-tags-show: 1 commit") {
		t.Errorf("the main checkout's bead branch is not named:\n%v\n%s", err, got)
	}
	// once a merged PR's head is its tip, it has shipped, though its squash
	// merge left the commit on no remote (sdlc-h079)
	before, err := os.ReadFile(w.dir + "/gh/pr-list-merged")
	must(t, err)
	w.write("gh/pr-list-merged", `[{"number":11,"title":"feat: note saves to disk","baseRefName":"main","body":"Closes: ex-e.1\n"},{"number":694,"title":"feat: tags","baseRefName":"main","headRefName":"ex-e.8-note-tags-show","headRefOid":"`+strings.TrimSpace(w.git("rev-parse", "HEAD"))+`","body":""}]`)
	if got, err := w.sdlc("", "status", "ex-e"); err != nil || strings.Contains(got, "not on GitHub: ex-e.8-note-tags-show: 1 commit") {
		t.Errorf("a bead branch whose merged PR holds its tip is named as not on GitHub:\n%v\n%s", err, got)
	}
	w.write("gh/pr-list-merged", string(before))
	// with no id, the repo: the sweep's bead, step and time in one line, the
	// ready beads the next sweep builds, those it skips with why, and the
	// open PRs
	if got, err := w.sdlc("", "status"); err != nil || got != "sweep: none running\nto build: ox-1 another epic's bead\nskipped: ex-e.2 notes list shows newest first: in PR #12\nskipped: ex-e.4 note body keeps line breaks: its epic has ex-e.2 in PR #12\nskipped: ox-2 a bead whose question waits: waits on dk\nex-e waits on dk: review the words it shows the client's user (7 lines)\nopen PR: #12 feat: notes list shows newest first" {
		t.Errorf("sdlc status with no sweep: %v\n%s", err, got)
	}
	// the band above the prompt runs this (hooks/register.tsx), and draws nothing for it
	if got, err := w.sdlc("", "status", "--sweep"); err != nil || got != "sweep: none running" {
		t.Errorf("sdlc status --sweep with no sweep: %v\n%s", err, got)
	}
	// a PR whose merge gate fails shows the gate's own words beside it, in
	// the repo's status and the epic's (sdlc-wzig)
	open, err := os.ReadFile(w.dir + "/gh/pr-list-open")
	must(t, err)
	w.write("gh/pr-list-open", `[{"number":12,"title":"feat: notes list shows newest first","headRefName":"ex-e.2-notes-list-shows-newest","headRefOid":"h12","statusCheckRollup":[{"context":"sdlc/gate","state":"FAILURE"}]}]`)
	const reason = "ask dk in one line, then sdlc merge 12 --dk '<his words>': Makefile it costs more"
	w.write("gh/gate", reason)
	for _, args := range [][]string{{"status"}, {"status", "ex-e"}} {
		if got, err := w.sdlc("", args...); err != nil || !strings.Contains(got, "#12") || !strings.Contains(got, "; sdlc/gate fails: "+reason) {
			t.Errorf("sdlc %v with a failing gate: %v\n%s", args, err, got)
		}
	}
	w.write("gh/pr-list-open", string(open))
	// a nug tagged to/bruce that no bead cites is a proposal for Bruce; one a
	// bead cites is handled, and so is one Bruce re-tagged seen/bruce, which
	// mnemd no longer finds under to/bruce
	w.write("to-bruce.jsonl", `{"id":"aaa111aaa111","path":"/v/inbox/sdlc-ship-names-the-pr.md","kind":"log","tags":["to/bruce","from/trixi"]}
{"id":"bbb222bbb222","path":"/v/inbox/cited-already.md","kind":"log","tags":["to/bruce"]}
`)
	all, _ := os.ReadFile(w.dir + "/bd/all")
	w.write("bd/all", strings.Replace(string(all), `"title":"another epic's bead"`, `"title":"another epic's bead","description":"from nug bbb222bbb222"`, 1))
	if got, err := w.sdlc("", "status"); err != nil || !strings.HasSuffix(got, "\nopen PR: #12 feat: notes list shows newest first\nproposal for Bruce: nug aaa111aaa111 sdlc ship names the pr") {
		t.Errorf("sdlc status with a proposal for Bruce: %v\n%s", err, got)
	}
	// a failed read is not taken for no proposals
	w.write("to-bruce.fail", "")
	if got, err := w.sdlc("", "status"); err != nil || !strings.Contains(got, "\nproposals for Bruce: not read: ") || strings.Contains(got, "aaa111aaa111") {
		t.Errorf("sdlc status with mnemd failing: %v\n%s", err, got)
	}
	must(t, os.Remove(w.dir+"/to-bruce.fail"))
	must(t, os.Remove(w.dir+"/to-bruce.jsonl"))
	// a needs-dk bead that recommends a cut is flagged until a skeptic has
	// read its evidence: a Skeptic line in its description
	all, _ = os.ReadFile(w.dir + "/bd/all")
	cut := `,{"id":"ox-2.3","title":"keep the garden phases?","status":"open","parent":"ox-2","issue_type":"task","labels":["needs-dk"],"description":"keep or stop; I recommend we disable them: they fail most nights"}]`
	w.write("bd/all", strings.TrimSuffix(string(all), "]")+cut)
	if got, err := w.sdlc("", "status"); err != nil || !strings.Contains(got, "\nunchecked cut: ox-2.3 keep the garden phases?: no Skeptic line, so no skeptic has read its evidence at the source") || strings.Contains(got, "unchecked cut: ox-2.1") {
		t.Errorf("sdlc status with a cut no skeptic read: %v\n%s", err, got)
	}
	w.write("bd/all", strings.TrimSuffix(string(all), "]")+strings.Replace(cut, `most nights"`, `most nights\nSkeptic: stood, read garden.jsonl, confidence 80%"`, 1))
	if got, err := w.sdlc("", "status"); err != nil || strings.Contains(got, "unchecked cut") {
		t.Errorf("sdlc status flags a cut whose skeptic let it stand: %v\n%s", err, got)
	}
	w.write("bd/all", strings.TrimSuffix(string(all), "]")+strings.Replace(cut, `most nights"`, `most nights\nSkeptic: stood, read the bead, confidence 60%\nSkeptic: Fell, read garden.jsonl: every failure is one expired login, confidence 90%"`, 1))
	if got, err := w.sdlc("", "status"); err != nil || !strings.Contains(got, "\nunchecked cut: ox-2.3 keep the garden phases?: its skeptic says it fell, so it is not sent") {
		t.Errorf("sdlc status with a cut whose skeptic says it fell: %v\n%s", err, got)
	}
	w.write("bd/all", string(all))
	common, err := exec.Command("git", "-C", w.work, "rev-parse", "--path-format=absolute", "--git-common-dir").Output()
	must(t, err)
	since := time.Now().Add(-12*time.Minute - 30*time.Second).Format(time.RFC3339)
	// the sweep is a live process writing to a file, so a session can
	// re-attach to it by its pid and that file (sdlc-wqjq)
	logPath := filepath.Join(t.TempDir(), "sweep.log")
	logFile, err := os.Create(logPath)
	must(t, err)
	sweep := exec.Command("sleep", "60")
	sweep.Stdout = logFile
	must(t, sweep.Start())
	t.Cleanup(func() { _ = sweep.Process.Kill(); _ = sweep.Wait(); _ = logFile.Close() })
	logPath, err = filepath.EvalSymlinks(logPath)
	must(t, err)
	statusFile := "state/sdlc/sweep/" + strings.ReplaceAll(strings.TrimSpace(string(common)), "/", "%") + ".json"
	w.write(statusFile, fmt.Sprintf(`{"pid":%d,"builders":[{"kind":"bead","id":"ex-e.3","title":"note title is trimmed","since":%q}],"done":[]}`, sweep.Process.Pid, since))
	wantLine := fmt.Sprintf("sweep: building ex-e.3 note title is trimmed, 12 min so far (pid %d, output %s)\nto build: ", sweep.Process.Pid, logPath)
	if got, err := w.sdlc("", "status"); err != nil || !strings.HasPrefix(got, wantLine) {
		t.Errorf("sdlc status with a sweep running: %v\n%s\nwant prefix %s", err, got, wantLine)
	}
	// a sweep writing to a pipe has no file to name; a failed lsof is not
	// taken for a pipe
	piped := exec.Command("sleep", "60")
	_, err = piped.StdoutPipe()
	must(t, err)
	must(t, piped.Start())
	t.Cleanup(func() { _ = piped.Process.Kill(); _ = piped.Wait() })
	w.write(statusFile, fmt.Sprintf(`{"pid":%d,"done":[]}`, piped.Process.Pid))
	if got, err := w.sdlc("", "status"); err != nil || !strings.HasPrefix(got, fmt.Sprintf("sweep: running, between beads (pid %d, output to a pipe or terminal)\n", piped.Process.Pid)) {
		t.Errorf("sdlc status with a sweep writing to a pipe: %v\n%s", err, got)
	}
	w.write(statusFile, fmt.Sprintf(`{"pid":%d,"done":[]}`, sweep.Process.Pid))
	w.script("lsof", "exit 1")
	if got, err := w.sdlc("", "status"); err != nil || !strings.HasPrefix(got, fmt.Sprintf("sweep: running, between beads (pid %d, output file unknown)\n", sweep.Process.Pid)) {
		t.Errorf("sdlc status with lsof failing: %v\n%s", err, got)
	}
	must(t, os.Remove(w.dir+"/bin/lsof"))
	// a second sweep, refused while the first holds the lock, names the
	// holder's pid and where it writes too
	lock, err := os.OpenFile(w.dir+"/"+statusFile+".lock", os.O_CREATE|os.O_RDWR, 0o644)
	must(t, err)
	defer func() { _ = lock.Close() }()
	must(t, syscall.FcntlFlock(lock.Fd(), syscall.F_SETLK, &syscall.Flock_t{Type: syscall.F_WRLCK, Whence: io.SeekStart}))
	if got, err := w.sdlc("", "sweep", "-t", "0"); err == nil || !strings.Contains(got, fmt.Sprintf("sweep %d is already running in ", os.Getpid())) || !strings.Contains(got, fmt.Sprintf("(pid %d, output ", os.Getpid())) {
		t.Errorf("sdlc sweep with one running: %v\n%s", err, got)
	}
}

// sdlc status says what the sweep is on within 5s though bd or gh never
// answers, as bd does not while a sweep's own bd holds its store's lock, and
// names the call it gave up on as not read (sdlc-hs9g).
func TestScenarioStatusAnswersWhileACallHangs(t *testing.T) {
	w := newWorld(t)
	var many strings.Builder // an epic of 80 closed beads, each PR read alone
	for i := range 80 {
		fmt.Fprintf(&many, `{"id":"ex-m.%d","title":"old note","status":"closed","issue_type":"task","parent":"ex-m","close_reason":"Closed"},`, i)
	}
	claim := exec.Command("sleep", "1200") // the sweep whose claim ends while status reads; its bead is labelled so no other case lists it to build
	must(t, claim.Start())
	go func() { _ = claim.Wait() }()
	t.Cleanup(func() { _ = claim.Process.Kill() })
	fmt.Fprintf(&many, `{"id":"ex-c","title":"claims","status":"open","issue_type":"epic"},{"id":"ex-c.1","title":"note moves","status":"in_progress","issue_type":"task","parent":"ex-c","labels":["stopped-twice"],"assignee":"sweep-%d"},{"id":"ex-c.2","title":"note shuts","status":"closed","issue_type":"task","parent":"ex-c","close_reason":"Closed"},`, claim.Process.Pid)
	w.write("bd/all", `[{"id":"ex-m","title":"old notes","status":"open","issue_type":"epic"},`+many.String()+`{"id":"ex-e","title":"notes app","status":"open","issue_type":"epic"},
{"id":"ex-e.0","title":"note opens","status":"in_progress","issue_type":"task","parent":"ex-e","assignee":"another"},
{"id":"ex-e.1","title":"note saves","status":"open","issue_type":"task","parent":"ex-e"},
{"id":"ex-e.2","title":"note loads","status":"open","issue_type":"task","parent":"ex-e"},
{"id":"ex-e.3","title":"note prints","status":"closed","issue_type":"task","parent":"ex-e","close_reason":"Closed"},
{"id":"ex-e.4","title":"note tags","status":"in_progress","issue_type":"task","parent":"ex-e"},
{"id":"ex-e.5","title":"note sorts","status":"closed","issue_type":"task","parent":"ex-e","close_reason":"Closed"},
{"id":"ex-e.6","title":"note links","status":"closed","issue_type":"task","parent":"ex-e","close_reason":"Closed"}]`)
	w.write("gh/pr-list-open", `[{"number":12,"title":"feat: notes sync","headRefName":"other"},{"number":13,"title":"feat: notes sort","headRefName":"other-2","headRefOid":"h13","statusCheckRollup":[{"context":"sdlc/gate","state":"FAILURE"}]}]`)
	w.write("gh/gate", "waits for dk")
	w.write("to-bruce.jsonl", `{"id":"aaa111aaa111","path":"/v/inbox/a-proposal.md","kind":"log","tags":["to/bruce"]}`+"\n")
	hang := `case "$*" in $HANG*) exec sleep 60;; esac` + "\n"
	for _, name := range []string{"git", "lsof"} {
		path, err := exec.LookPath(name)
		must(t, err)
		w.script(name, hang+"exec "+path+` "$@"`)
	}
	w.script("bd", hang+`case "$1" in list) [ "$HANG" = many ] && sleep 4; cat "$WORLD/bd/all";; ready) echo '[{"id":"ex-e.1"}]';; comments) [ "$HANG" = slow ] && sleep 12; echo '[]';; *) echo '[]';; esac`)
	w.script("gh", fmt.Sprintf(`case "$HANG $*" in claim-ends*"--state all"*) sleep 2; kill %d 2>/dev/null; sleep 1;; esac`+"\n", claim.Process.Pid)+`[ -z "$GH_FAILS" ] || { echo 'not signed in' >&2; exit 1; }
case "$*" in *"$HANG"*) exec sleep 60;; *"--state all"*) [ "$HANG" = slow-prs ] && sleep 3; [ "$HANG" = many ] && sleep 0.9;; esac`+"\n"+fakes["gh"])
	common := strings.TrimSpace(w.git("rev-parse", "--path-format=absolute", "--git-common-dir"))
	w.write("state/sdlc/sweep/"+strings.ReplaceAll(common, "/", "%")+".json",
		fmt.Sprintf(`{"pid":%d,"builders":[{"kind":"bead","id":"ex-e.1","title":"note saves"}],"done":[]}`, os.Getpid()))
	for name, tt := range map[string]struct {
		hang      string
		args      []string
		want, not string
		first     string // the first line's start, when not the sweep's bead
		fails     string // what gh fails with at once, "" when it answers
	}{
		"bd list":                       {"list --all", []string{"status"}, "\nbeads: not read: bd list: no answer in 8s\nopen PR: #12 feat: notes sync", "proposal for Bruce", "", ""},
		"bd ready":                      {"ready --limit", []string{"status"}, "\nto build: not read: bd ready: no answer in 8s\nopen PR: #12 feat: notes sync\nopen PR: #13 feat: notes sort; sdlc/gate fails: waits for dk\nproposal for Bruce: nug aaa111aaa111", ": ex-e.1 note saves", "", ""},
		"a PR's gate":                   {"/statuses", []string{"status"}, "\nskipped: ex-e.1 note saves: its epic has ex-e.0 in progress, claimed by another\nopen PR: #12 feat: notes sync\nopen PR: #13 feat: notes sort; sdlc/gate fails, its reason not read: gh api: no answer in 8s\nproposal for Bruce: nug aaa111aaa111", "sdlc/gate fails: ", "", ""},
		"gh pr list":                    {"--state open", []string{"status"}, "\nskipped: ex-e.1 note saves: its epic has ex-e.0 in progress, claimed by another\nopen PRs: not read: gh pr list: no answer in 8s, so a bead to build may have one", "open PR: ", "", ""},
		"an epic's beads":               {"list --all", []string{"status", "ex-e"}, "\nex-e: not read: bd list: no answer in 20s", "landed", "", ""},
		"an epic's blockers":            {"blocked --json", []string{"status", "ex-e"}, "\nex-e: not read: bd blocked: no answer in 20s", "landed", "", ""},
		"an epic's notes":               {"comments ex-e", []string{"status", "ex-e"}, "ex-e.2 note loads: not read: bd comments: no answer in 20s", "ex-e.1 note saves: ready", "", ""},
		"a closed bead's PR":            {"--state all", []string{"status", "ex-e"}, "ex-e.3 note prints: closed, its PR on GitHub not read: no answer in 12s", "no merged PR names it", "", ""},
		"bd list and bd ready":          {"*--limit 0", []string{"status"}, "\nbeads: not read: bd list: no answer in 8s\nto build: not read: bd ready: no answer in 8s", ": ex-e.1 note saves", "", ""},
		"an epic's slow PRs":            {"slow-prs", []string{"status", "ex-e"}, "ex-e.6 note links: unknown: closed, but no merged PR names it", "not read", "", ""},
		"an epic's many closed beads":   {"many", []string{"status", "ex-m"}, "\nex-m.79 old note: unknown: closed, but no merged PR names it", "not read", "", ""},
		"a claimed bead's notes":        {"comments ex-e.0", []string{"status", "ex-e"}, "\nex-e.0 note opens: building\nex-e.1 note saves: ready", "not read", "", ""},
		"a claim that ends":             {"claim-ends", []string{"status", "ex-c"}, "\nex-c.1 note moves: building\n", "not read", "", ""},
		"an unknown id":                 {"show ex-x", []string{"status", "ex-x"}, "\nex-x: not read: bd show: no answer in 20s", "landed", "", ""},
		"an epic's slow notes":          {"slow", []string{"status", "ex-e"}, "ex-e.1 note saves: ready\nex-e.2 note loads: not read: bd comments: no answer in 20s", "ex-e.2 note loads: unknown", "", ""},
		"an epic's merged PRs":          {"--state merged", []string{"status", "ex-e"}, "\nnot read: merged PRs unavailable", "no merged PR names it", "", ""},
		"an epic's branches":            {"for-each-ref", []string{"status", "ex-e"}, "\nex-e.1 note saves: ready\nex-e.2 note loads: unknown: open, but neither ready nor blocked\nex-e.3 note prints: unknown: closed, but no merged PR names it\nex-e.4 note tags: in progress, its branch not read: git for-each-ref: no answer in 20s", "no claim, branch or worktree", "", ""},
		"an epic's worktrees":           {"worktree list", []string{"status", "ex-e"}, "\nwork not on GitHub: not read: git: no answer in 20s", "none running", "", ""},
		"the sweep's folder":            {"rev-parse --path-format", []string{"status"}, "\nskipped: ex-e.1 note saves: its epic has ex-e.0 in progress, claimed by another", "none running", "sweep: not read: git: no answer in 2s\n", ""},
		"the sweep's output":            {"-p ", []string{"status"}, ", output file not read: lsof: no answer in 2s)\nskipped: ex-e.1", "none running", "", ""},
		"bd list, and gh fails":         {"list --all", []string{"status"}, "\nstatus: not read: bd list: no answer in 8s", "open PR", "", "not signed in"},
		"an epic's beads, and gh fails": {"list --all", []string{"status", "ex-e"}, "\nex-e: not read: bd list: no answer in 20s", "landed", "", "not signed in"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
			defer cancel()
			cmd := reaped(t, exec.CommandContext(ctx, sdlcBin, tt.args...))
			cmd.Dir = w.work
			cmd.Env = append(slices.Clip(w.env), "SDLC_SOURCE_WAIT=2s", "HANG="+tt.hang, "GH_FAILS="+tt.fails)
			pipe, err := cmd.StdoutPipe()
			must(t, err)
			var stderr strings.Builder
			cmd.Stderr = &stderr
			began := time.Now()
			must(t, cmd.Start())
			out := bufio.NewReader(pipe)
			first, _ := out.ReadString('\n')
			wantFirst := cmp.Or(tt.first, "sweep: building ex-e.1 note saves (pid ")
			if took := time.Since(began); took > 5*time.Second || !strings.HasPrefix(first, wantFirst) {
				t.Errorf("the first line came after %s: %q", took, first)
			}
			rest, _ := io.ReadAll(out)
			if err := cmd.Wait(); (err != nil) != (tt.fails != "") || !strings.Contains(stderr.String(), tt.fails) {
				t.Errorf("sdlc %v: %v\n%s", tt.args, err, &stderr)
			}
			if got := first + string(rest); !strings.Contains(got, tt.want) || strings.Contains(got, tt.not) {
				t.Errorf("got\n%s\nwant %q and no %q", got, tt.want, tt.not)
			}
		})
	}
}

// sdlc status names to build the beads the next sweep builds, and no other,
// and says of each other ready bead why it is skipped, in the sweep's own
// words: a sibling's claim, once its lease has run out, comes with the
// command that releases it, which neither runs (sdlc-x2oz). A hold's
// recorded reason stands in for the advice to lift it, and a hold with only
// other comments sends the reader to them (sdlc-lqpy).
func TestScenarioStatusNamesWhatTheSweepBuilds(t *testing.T) {
	w := newWorld(t)
	w.epic()
	add := func(title string, args ...string) string {
		return strings.TrimSpace(w.bd(append([]string{"create", title, "--silent"}, args...)...))
	}
	claim := func(id, by string) { w.must(w.work, "env", "BEADS_ACTOR="+by, "bd", "update", id, "--claim") }
	why, bare := add("Vendor access", "--labels", "hold"), add("Org settings", "--labels", "hold")
	said := add("Old data", "--labels", "hold")
	w.bd("comments", "add", said, "Waiting for the vendor to send the file")
	w.bd("comments", "add", why, "Held: an older reason") // first, as bd dates comments to the second
	left := add("Left by an ended sweep")
	claim(left, "sweep-999999")
	add("Alone")
	merged, away, twice := add("Merged"), add("In review elsewhere"), add("Stopped", "--labels", "stopped-twice")
	w.write("gh/pr-list-merged", `[{"number":7,"title":"feat: c","baseRefName":"main","body":"Closes: `+merged+`\n"}]`)
	w.write("gh/elsewhere", `[{"data":{"search":{"nodes":[{"number":3,"title":"feat: x","headRefName":"x","body":"Closes: `+away+`"}]}}}]`)
	stale, live := add("Stale", "-t", "epic"), add("Live", "-t", "epic")
	gone, waits := add("Its session left", "--parent", stale), add("Waits on it", "--parent", stale)
	busy, behind := add("Its session works", "--parent", live), add("Waits behind it", "--parent", live)
	claim(gone, "Other One")
	claim(busy, "someone")
	shut := add("Shut", "-t", "epic")
	orphan := add("Under a closed hold", "--parent", shut)
	w.bd("label", "add", shut, "hold")
	w.bd("close", shut, "--force") // no held line names a closed epic
	w.bd("comments", "add", why, "Held: the vendor signs in January\nmore of it")
	// bd gives a lease no test can shorten, so its answer is dated back here
	realBd, err := exec.LookPath("bd")
	must(t, err)
	past := time.Now().Add(-15*time.Hour - time.Minute).UTC().Format(time.RFC3339)
	w.script("bd", `[ "$1" = list ] || exec `+realBd+` "$@"
`+realBd+` "$@" | jq 'map(if .id == "`+gone+`" and .lease_expires_at then .lease_expires_at = "`+past+`" else . end)'`)
	w.script("claude", noPlugins+`sed -n 's/^Build bead \([^ ]*\).*/\1/p' >> "$WORLD/built"`)

	st, err := w.sdlc("", "status")
	must(t, err)
	var toBuild []string
	for l := range strings.Lines(st) {
		if rest, ok := strings.CutPrefix(l, "to build: "); ok {
			id, _, _ := strings.Cut(rest, " ")
			toBuild = append(toBuild, id)
		}
	}
	lapsed := waits + " Waits on it: %sits epic has " + gone + ` in progress, claimed by Other One (lease expired 15h ago; release it: bd unclaim ` + gone + ` --if-assignee "Other One")` + "\n"
	held := behind + " Waits behind it: %sits epic has " + busy + " in progress, claimed by someone (lease expires in "
	for _, want := range []string{
		"skipped: " + fmt.Sprintf(lapsed, ""), "skipped: " + fmt.Sprintf(held, ""),
		"skipped: " + merged + " Merged: merged, not closed\n",
		"skipped: " + away + " In review elsewhere: in PR ",
		"skipped: " + twice + " Stopped: stopped twice; build it in a session\n",
		"skipped: " + orphan + " Under a closed hold: held: " + shut + " is labelled hold\n",
		"held: " + why + " Vendor access: the vendor signs in January\n",
		"held: " + bare + " Org settings: labelled hold, with no open question for dk under it; remove the label: bd label remove " + bare + " hold",
		"held: " + said + " Old data: labelled hold, and no comment on it gives a Held: reason; read why before removing the label: bd comments " + said + "\n",
	} {
		if !strings.Contains(st+"\n", want) {
			t.Errorf("status does not say %q:\n%s", want, st)
		}
	}
	got, err := w.sdlc("", "sweep")
	must(t, err)
	for _, want := range []string{fmt.Sprintf(lapsed, "skipped, "), fmt.Sprintf(held, "skipped, ")} {
		if !strings.Contains(got, want) {
			t.Errorf("the sweep does not say %q:\n%s", want, got)
		}
	}
	b, _ := os.ReadFile(w.dir + "/built")
	built := strings.Fields(string(b))
	slices.Sort(built)
	slices.Sort(toBuild)
	if len(built) != 3 || !slices.Equal(built, toBuild) {
		t.Errorf("status names %q to build, the sweep built %q:\n%s\n%s", toBuild, built, st, got)
	}
	for id, by := range map[string]string{gone: "Other One", busy: "someone"} {
		if shown := w.bd("show", id, "--json"); !strings.Contains(shown, `"assignee": "`+by+`"`) {
			t.Errorf("%s's claim on %s was released:\n%s", by, id, shown)
		}
	}
	// the command it gives releases the claim, and then the sibling is to build
	w.must(w.work, "bd", "unclaim", gone, "--if-assignee", "Other One")
	if st, err := w.sdlc("", "status"); err != nil || !strings.Contains(st, "to build: "+waits+" ") {
		t.Errorf("after the release status does not name %s to build: %v\n%s", waits, err, st)
	}
}

// A bead reopened after its PR merged is still to build when another read
// uses up status's time, as its history is read beside the others; when its
// history is what does not answer, status says so and calls it not merged.
// So is a stalled bead's merged PR, whose search not answering is said.
func TestScenarioStatusReopenedBeadWhileACallHangs(t *testing.T) {
	for hang, want := range map[string]string{
		"gh":      "\nopen PRs: not read: ",
		"stalled": "\nstalled beads, which the sweep builds first: not read: ",
		"":        "to build: ex-s note stalls\n",
		"bd":      "\nwhether ex-r was reopened since #7 merged: not read: bd history: ",
	} {
		t.Run(hang, func(t *testing.T) {
			w := newWorld(t)
			now := time.Now().UTC()
			w.write("gh/pr-list-merged", `[{"number":7,"baseRefName":"main","body":"Closes: ex-r\n","mergedAt":"`+now.Add(-2*time.Hour).Format(time.RFC3339)+`"}]`)
			w.script("bd", `case "$1" in list|ready) echo '[{"id":"ex-r","title":"note again","status":"open","issue_type":"task"},{"id":"ex-s","title":"note stalls","status":"in_progress","assignee":"dk","issue_type":"task","updated_at":"2026-11-01T00:00:00Z"}]';;
history) [ "$HANG" = bd ] && exec sleep 60; echo '[{"Issue":{"id":"ex-r","closed_at":"`+now.Add(-time.Hour).Format(time.RFC3339)+`"}}]';; *) echo '[]';; esac`)
			w.script("gh", `case "$HANG $*" in "gh "*"--state open"*|"stalled "*"is:pr is:merged "*ex-s*) exec sleep 60;; esac`+"\n"+fakes["gh"])
			w.env = append(w.env, "SDLC_SOURCE_WAIT=2s", "HANG="+hang)
			if got, err := w.sdlc("", "status"); err != nil || !strings.Contains(got+"\n", "\nto build: ex-r note again\n") || !strings.Contains(got, want) {
				t.Errorf("want ex-r to build and %q: %v\n%s", want, err, got)
			}
		})
	}
}

// With no bead to build, sdlc status says how many beads are held or deferred
// and for how long the oldest has stood; with a bead to build, with none held
// or deferred, or with bd ready not read, it says no such line (sdlc-a3kk).
func TestScenarioStatusCountsWhatIsHeldWhenNoneIsToBuild(t *testing.T) {
	w := newWorld(t)
	add := func(title string, args ...string) string {
		return strings.TrimSpace(w.bd(append([]string{"create", title, "--silent"}, args...)...))
	}
	realBd, err := exec.LookPath("bd")
	must(t, err)
	status := func() string {
		got, err := w.sdlc("", "status")
		must(t, err)
		return "\n" + got + "\n"
	}
	const none = "\nto build: none; "
	not := func(when string) {
		if got := status(); strings.Contains(got, none) {
			t.Errorf("%s, status says none is to build:\n%s", when, got)
		}
	}
	only := add("Only")
	not("with a bead to build and none held")
	w.bd("close", only)
	not("with none held or deferred")

	held := add("Vendor access", "--labels", "hold")
	if got, want := status(), none+"1 bead held or deferred\n"; !strings.Contains(got, want) {
		t.Errorf("want %q:\n%s", want, got)
	}
	w.bd("comments", "add", held, "Held: the vendor signs in January")
	later := add("Later")
	w.bd("defer", later)
	// bd dates nothing in the past, so its answers are dated back here
	ago := func(days int) string {
		return time.Now().Add(-time.Duration(days)*24*time.Hour - time.Hour).UTC().Format(time.RFC3339)
	}
	w.script("bd", `case "$1" in
list) `+realBd+` "$@" | jq 'map(if .id == "`+later+`" then .updated_at = "`+ago(5)+`" else . end)';;
export) `+realBd+` "$@" | jq -c 'if .comments then .comments |= map(.created_at = "`+ago(21)+`") else . end';;
ready) [ -n "$HANG" ] && exec sleep 60; exec `+realBd+` "$@";;
*) exec `+realBd+` "$@";;
esac`)
	if got, want := status(), none+"2 beads held or deferred, the oldest for at least 21 days\n"; !strings.Contains(got, want) {
		t.Errorf("want %q:\n%s", want, got)
	}
	add("Alone")
	not("with a bead to build")
	w.env = append(w.env, "SDLC_SOURCE_WAIT=2s", "HANG=1")
	if got := status(); !strings.Contains(got, "\nto build: not read: bd ready: ") {
		t.Errorf("bd ready did not hang:\n%s", got)
	}
	not("with bd ready not read")
}
