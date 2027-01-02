package main

import (
	"cmp"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// One scenario per command, for the wiring no unit test reaches: the built
// sdlc runs in a scratch world of real git with an origin and real bd, with
// fakes for gh, loto and mnemd ahead on PATH that answer from canned files and
// log what they were asked. The sweep's builder is a stub claude. Each
// world runs the real bd about 30 times, so a scenario takes about 10s:
// make check runs go test -short, which skips them, and make audit runs them.

var sdlcBin, bdTemplate, epicBeads, gitConfig string

// The epic and bead in epicBeads, which world.epic copies in.
var epicID, beadID string

// TestMain builds sdlc once, at .bin/sdlc beside the repo's skills as in
// the plugin, and a checkout with bd set up (about 4s) that each world
// copies, and the beads of one with an epic (world.epic).
// With -short there is no world, so it writes only the git config.
func TestMain(m *testing.M) {
	flag.Parse()
	// A hook or git alias that runs the tests hands them GIT_DIR and its kin, which would
	// point every scratch repo's git at the checkout running them (sdlc-cfc2).
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "GIT_") {
			_ = os.Unsetenv(k)
		}
	}
	rotation = nil // read as the binary starts, from this machine's state; a test sets its own
	dir, err := os.MkdirTemp("", "sdlc-scenarios")
	if err != nil {
		panic(err)
	}
	stopDog := runDog(dir)
	sdlcBin, bdTemplate, epicBeads, gitConfig = filepath.Join(dir, ".bin", "sdlc"), filepath.Join(dir, "template"), filepath.Join(dir, "epic", ".beads"), filepath.Join(dir, "gitconfig")
	skills, _ := filepath.Abs("../../skills")
	if err == nil {
		err = os.Symlink(skills, filepath.Join(dir, "skills"))
	}
	if err == nil {
		err = os.WriteFile(gitConfig, []byte("[user]\nname=a\nemail=a@b\n[init]\ndefaultBranch=main\n[commit]\ngpgsign=false\n[core]\nhooksPath=/dev/null\n[gc]\nauto=0\n[maintenance]\nauto=false\n"), 0o644)
	}
	// No test reaches this machine's HOME, claude or gh: freshen would
	// update its plugins. A test fakes the ones it reads.
	for name, script := range map[string]string{"claude": noPlugins, "gh": "exit 1"} {
		if err == nil {
			err = linkFake(dir, name, script)
		}
	}
	// go keeps its caches, which it finds through HOME, so setup's build is warm and offline.
	caches, _ := exec.Command("go", "env", "GOCACHE", "GOMODCACHE").Output()
	gocache, modcache, _ := strings.Cut(strings.TrimSpace(string(caches)), "\n")
	for k, v := range map[string]string{"PATH": dir + ":" + os.Getenv("PATH"), "HOME": dir, "XDG_STATE_HOME": "", "GIT_CONFIG_GLOBAL": gitConfig, "GOCACHE": gocache, "GOMODCACHE": modcache} {
		if err == nil {
			err = os.Setenv(k, v)
		}
	}
	if err != nil {
		panic(err)
	}
	stop := guardBare()
	if !testing.Short() {
		setup(dir)
	}
	code := m.Run()
	if flips := stop(); flips > 0 {
		fmt.Fprintf(os.Stderr, "FAIL: a test set core.bare = true in this checkout's git config; put back to false, flips: %d (sdlc-cfc2)\n", flips)
		code = 1
	}
	stopDog()
	if left := endRun(dir); left != "" {
		fmt.Fprintf(os.Stderr, "FAIL: these processes of the run still ran after its tests, and were killed (sdlc-phtt):\n%s\n", left)
		code = 1
	}
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// runPids lists each process whose arguments or environment hold the run's
// folder $D: sdlc runs from $D/.bin/sdlc, and each program the tests start
// inherits a PATH that starts with $D, though ps hides the environment of
// Apple's own binaries (worldPids). The test process itself is spared ($P):
// its PATH was set after it started.
const runPids = `{ ps -axEww -o pid= -o command= 2>/dev/null || ps axeww -o pid= -o command=; } | awk '$1 != ENVIRON["P"] && (index($0, ENVIRON["D"] "/") || index($0, ENVIRON["D"] ":")) {print $1}'`

// killRun kills each process runPids lists, with its process group, but
// never the test's own group $G.
const killRun = `case "$D" in /?*/?*) ;; *) exit 0 ;; esac # no folder, or / alone, would match nearly every process
for p in $(` + runPids + `); do
  g=$(ps -o pgid= -p "$p" | tr -d ' ')
  [ -n "$g" ] && [ "$g" -gt 1 ] && [ "$g" != "$G" ] && kill -KILL -"$g" 2>/dev/null
  kill -KILL "$p" 2>/dev/null
done
exit 0`

// runEnv is the environment runPids and killRun read for the run in dir.
func runEnv(dir string) []string {
	return []string{"D=" + dir, "P=" + strconv.Itoa(os.Getpid()), "G=" + strconv.Itoa(syscall.Getpgrp()), "PATH=/usr/bin:/bin"}
}

// endGrace is how long endRun gives the run's processes to end by themselves.
var endGrace = 3 * time.Second

// endRun waits up to 3s for the run's processes to end, then kills those
// left and lists them, one a line, or is "" when none were left.
func endRun(dir string) string {
	if dir == "" {
		return ""
	}
	list := func() string {
		cmd := exec.Command("/bin/sh", "-c", `for p in $(`+runPids+`); do ps -o pid= -o command= -p "$p"; done`)
		cmd.Env = runEnv(dir)
		out, _ := cmd.Output()
		return strings.TrimSpace(string(out))
	}
	left := list()
	for deadline := time.Now().Add(endGrace); left != "" && time.Now().Before(deadline); left = list() {
		time.Sleep(100 * time.Millisecond)
	}
	if left != "" {
		kill := exec.Command("/bin/sh", "-c", killRun)
		kill.Env = runEnv(dir)
		_ = kill.Run()
	}
	return left
}

// runDog ends a run that dies before TestMain's end, killed or out of time,
// as then neither t.Cleanup nor endRun runs: a second after the test
// process dies, it kills the run's processes and removes dir (sdlc-phtt).
// Its environment names dir only as D, so runPids spares it. stop ends it.
func runDog(dir string) (stop func()) {
	dog := exec.Command("/bin/sh", "-c", `while kill -0 "$P" 2>/dev/null; do sleep 1; done
`+strings.TrimSuffix(killRun, "exit 0")+`rm -rf "$D"`)
	dog.Env, dog.SysProcAttr = runEnv(dir), &syscall.SysProcAttr{Setpgid: true}
	if dog.Start() != nil {
		return func() {}
	}
	return func() { _ = syscall.Kill(-dog.Process.Pid, syscall.SIGKILL); _ = dog.Wait() }
}

// reaped has cmd start in a process group of its own, which t's cleanup
// kills while cmd has not been waited for, so a sweep a failed test left
// running ends with it (sdlc-phtt). Once waited for, its pid may be another
// program's, so what it left goes to endWorld and endRun, which find a
// process by its world or run; a run killed or out of time has runDog.
func reaped(tb testing.TB, cmd *exec.Cmd) *exec.Cmd {
	tb.Helper()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	tb.Cleanup(func() {
		// Signal reports a process Go has waited for as done without signalling its pid,
		// and a child not yet waited for keeps its pid, even dead, so no reused pid passes
		if cmd.Process != nil && cmd.Process.Signal(syscall.Signal(0)) == nil { //nolint:gocritic // not a pid alone: see above
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
	})
	return cmd
}

// guardBare watches core.bare in the git config of the checkout running the
// tests, puts it back to false each time a test sets it true, so the
// checkout's build never breaks mid-run, and is a stop that returns how many
// times it did. A run outside a git checkout has nothing to guard.
// It starts before setup, whose bd init runs git too.
func guardBare() (stop func() int) {
	out, err := exec.Command("git", "rev-parse", "--path-format=absolute", "--git-common-dir").Output()
	if err != nil {
		return func() int { return 0 }
	}
	config := filepath.Join(strings.TrimSpace(string(out)), "config")
	bare := func() bool {
		v, _ := exec.Command("git", "config", "-f", config, "--get", "core.bare").Output()
		return strings.TrimSpace(string(v)) == "true"
	}
	if bare() { // a checkout the tests run in has a work tree, so true is a flip from before
		fmt.Fprintln(os.Stderr, "core.bare was true in this checkout's git config as the tests started; put back to false (sdlc-cfc2)")
		_ = exec.Command("git", "config", "-f", config, "core.bare", "false").Run()
	}
	var flips int
	check := func() {
		if bare() {
			flips++
			_ = exec.Command("git", "config", "-f", config, "core.bare", "false").Run()
		}
	}
	done, finished := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(finished)
		tick := time.NewTicker(200 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-done:
				check()
				return
			case <-tick.C:
				check()
			}
		}
	}()
	return func() int { close(done); <-finished; return flips }
}

// The tests leave the git config of the checkout running them alone: run from
// a hook or a git alias in a linked worktree, they inherit GIT_DIR, and each
// `git init` in a scratch folder would then write core.bare = true into the
// main checkout's .git/config (sdlc-cfc2). TestSize runs such a git init.
func TestTestsLeaveTheCheckoutsGitConfigAlone(t *testing.T) {
	if os.Getenv("SDLC_CFC2_CHILD") != "" {
		t.Skip("the child run")
	}
	d := t.TempDir()
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "core.hooksPath=/dev/null"}, args...)...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git(d, "init", "-q", "main")
	git(d+"/main", "commit", "-q", "--allow-empty", "-m", "base")
	git(d+"/main", "worktree", "add", "-q", "--detach", d+"/wt")
	gitDir := git(d+"/wt", "rev-parse", "--absolute-git-dir")
	cmd := exec.Command(os.Args[0], "-test.run", "^TestSize$", "-test.short", "-test.count=1")
	cmd.Env = append(os.Environ(), "GIT_DIR="+gitDir, "SDLC_CFC2_CHILD=1")
	out, err := cmd.CombinedOutput()
	if bare := git(d+"/main", "config", "--get", "core.bare"); bare != "false" || err != nil {
		t.Errorf("a test run with GIT_DIR set failed or made the checkout's core.bare %s: %v\n%s", bare, err, out)
	}
}

// setup builds sdlc, the bd template and the epic's beads in dir, or exits.
func setup(dir string) {
	if _, err := exec.LookPath("bd"); err != nil {
		fmt.Fprintln(os.Stderr, "the scenarios need the real bd on PATH (CI installs it):", err)
		os.Exit(1)
	}
	run := func(in string, c ...string) string {
		cmd := exec.Command(c[0], c[1:]...)
		cmd.Dir = in
		cmd.Env = append(os.Environ(), "XDG_CONFIG_HOME="+dir+"/config")
		out, err := cmd.Output()
		if err != nil {
			fmt.Fprintf(os.Stderr, "%v %v\n", c, err)
			os.Exit(1)
		}
		return strings.TrimSpace(string(out))
	}
	run(".", "go", "build", "-o", sdlcBin, ".")
	run(dir, "git", "init", "-q", bdTemplate)
	run(bdTemplate, "bd", "init", "--quiet", "--setup-exclude", "--non-interactive")
	run(bdTemplate, "git", "config", "--unset", "core.hooksPath") // bd's hooks cost each commit, push and switch a bd run
	epic := filepath.Dir(epicBeads)
	run(dir, "cp", "-R", bdTemplate, epic)
	epicID = run(epic, "bd", "create", "Ship it", "-t", "epic", "--description", "Goal: x.\nNorth Star measure: m", "--silent")
	run(epic, "bd", "update", epicID, "--status", "in_progress")
	beadID = run(epic, "bd", "create", "Build it", "--parent", epicID, "--silent")
}

var fakes = map[string]string{
	"gh": `echo "$*" >> "$WORLD/gh.log"
case "$1 $2" in
"pr list") case "$*" in *reviewRequests*) [ -e "$WORLD/gh/list-fails" ] && { echo 'HTTP 502: Bad Gateway' >&2; exit 1; };; esac; f=pr-list-open; case "$*" in *"--state all --head"*) f=pr-list-all; [ -e "$WORLD/gh/head-$6" ] && f=head-$6;; *"--state all --search"*) f=pr-list-all;; *"--state open --json headRefOid"*) exit 0;; *"--state open --json number --jq"*) [ -e "$WORLD/gh/open-fails" ] && { echo 'HTTP 502' >&2; exit 1; }; cat "$WORLD/gh/open-$4" 2>/dev/null; exit 0;; *"--base main --state merged"*) [ -e "$WORLD/gh/intomain-fails-$4" ] && { echo 'HTTP 502' >&2; exit 1; }; [ -e "$WORLD/gh/offmain-$4" ] || cat "$WORLD/gh/heads-$4" 2>/dev/null; exit 0;; *--jq*) cat "$WORLD/gh/heads-$4" 2>/dev/null; exit 0;; *merged*) [ -e "$WORLD/gh/merged-fails" ] && { echo 'HTTP 502' >&2; exit 1; }; [ -e "$WORLD/gh/merged-slow" ] && { rm "$WORLD/gh/merged-slow"; echo 'net/http: TLS handshake timeout' >&2; exit 1; }
  [ -e "$WORLD/gh/merged-fails-$(basename "$(pwd)")" ] && { printf 'To get started with GitHub CLI, please run:  gh auth login\nAlternatively, populate the GH_TOKEN\n' >&2; exit 4; }; m="$WORLD/gh/pr-list-merged"; [ -e "$m-$(basename "$(pwd)")" ] && m="$m-$(basename "$(pwd)")"; n=$(echo "$*" | sed -n 's/.*--limit \([0-9]*\).*/\1/p'); jq -c ".[:${n:-30}]" "$m" 2>/dev/null || echo '[]'; exit 0;; esac;;
"pr view") f=pr-view-$3; [ -e "$WORLD/gh/$f" ] || { jq -e ".[]|select(.number==$3)" "$WORLD/gh/pr-list-merged" 2>/dev/null && exit 0; }; [ -e "$WORLD/gh/$f.next" ] && { cat "$WORLD/gh/$f"; mv "$WORLD/gh/$f.next" "$WORLD/gh/$f"; [ -e "$WORLD/gh/$f.then" ] && mv "$WORLD/gh/$f.then" "$WORLD/gh/$f.next"; exit 0; }; grep -qs @HEAD@ "$WORLD/gh/$f" && { sed "s/@HEAD@/$(git rev-parse HEAD)/" "$WORLD/gh/$f"; exit 0; };;
"pr create") while [ $# -gt 0 ]; do [ "$1" = --body ] && printf %s "$2" > "$WORLD/gh/body"; shift; done; echo https://github.com/o/r/pull/9; exit 0;;
"pr merge") [ ! -e "$WORLD/gh/merge-fails" ] || exit 1; [ -e "$WORLD/gh/merge-hangs" ] && { rm "$WORLD/gh/merge-hangs"; exec sleep 30; }; if [ -s "$WORLD/gh/merge-502" ]; then sed -i.bak 1d "$WORLD/gh/merge-502"; echo 'HTTP 502: Bad Gateway (https://api.github.com/graphql)' >&2; exit 1; fi; if [ -s "$WORLD/gh/merge-refused" ]; then sed -i.bak 1d "$WORLD/gh/merge-refused"; echo 'To use administrator privileges to immediately merge the pull request, add the ` + "`--admin`" + ` flag.' >&2; exit 1; fi; rm -f "$WORLD"/gh/behind-*; f="$WORLD/gh/pr-view-$3"; [ -e "$f" ] && jq -c '.state="MERGED"' "$f" > "$f.m" 2>/dev/null && mv "$f.m" "$f"; rm -f "$f.m"; [ -e "$WORLD/gh/merge-resets" ] && { echo 'read tcp: connection reset by peer' >&2; exit 1; }; exit 0;;
"pr update-branch") [ -e "$WORLD/gh/update-fails" ] && { echo 'merge conflict between base and head (HTTP 422)' >&2; exit 1; }; f="$WORLD/gh/pr-view-$3"; if [ -e "$f.updated" ]; then mv "$f.updated" "$f.next"; echo 0 > "$WORLD/gh/behind-h$3"; else sed "s/\"headRefOid\":\"h$3\"/\"headRefOid\":\"h$3u\"/" "$f" > "$f.u" && mv "$f.u" "$f"; echo 0 > "$WORLD/gh/behind-h$3u"; fi; exit 0;;
# GitHub shows a review request on the PR it was made on, but with drops-requests, which it accepts and does not
# record. No contract test holds either: a real request spends Copilot's quota, and GitHub drops one when it likes (sdlc-sf2z)
"pr edit") f="$WORLD/gh/pr-view-$3"; case "$*" in *"--add-reviewer @copilot") [ -e "$WORLD/gh/drops-requests" ] || [ ! -e "$f" ] || { jq -c '.reviewRequests=[{login:"copilot-pull-request-reviewer"}]' "$f" > "$f.r" && mv "$f.r" "$f"; };; esac; exit 0;;
"pr comment") [ ! -e "$WORLD/gh/comment-fails" ]; exit;;
"pr checks") [ -e "$WORLD/gh/pr-view-$3.reopened" ] && { echo "no checks reported on the 'feat' branch" >&2; exit 1; }; exit 0;;
"pr reopen") [ -e "$WORLD/gh/reopen-fails" ] && { echo 'HTTP 502' >&2; exit 1; }; f="$WORLD/gh/pr-view-$3"; [ -e "$f.reopened" ] && mv "$f.reopened" "$f"; exit 0;;
"run list") f=run-list; q=.; case "$*" in *"--status completed"*) q='map(select((.status // "completed") == "completed"))';; esac
  jq -c "$q" "$WORLD/gh/$f" 2>/dev/null || echo '[]'; [ -e "$WORLD/gh/$f.next" ] && mv "$WORLD/gh/$f.next" "$WORLD/gh/$f"; exit 0;;
"run view") f=run-view-$3;;
"run rerun") [ ! -e "$WORLD/gh/rerun-fails" ]; exit;;
"api --method") cat >> "$WORLD/gh/posted"; echo >> "$WORLD/gh/posted"; n=${4#*/pulls/}; n=${n%%/*}; [ -e "$WORLD/gh/pr-view-$n.posted" ] && mv "$WORLD/gh/pr-view-$n.posted" "$WORLD/gh/pr-view-$n"; exit 0;;
"api graphql") f=threads; case "$*" in *authoredDate*) n="[:1]"; case "$*" in *"commits(last: 1)"*) n="[-1:]";; esac; jq -c '[{data:{search:{nodes:[.[]|select(.mergedAt)|{mergedAt,commits:{nodes:[(.commits // [.mergedAt])'"$n"'[]|{commit:{authoredDate:.}}]}}]}}}]' "$WORLD/gh/pr-list-merged" 2>/dev/null || echo '[]'; exit 0;; *ReviewRequestedEvent*) f=requested;; *is:merged*"author:@me -user:{owner}"*) f=foreign-merged;; *"author:@me -user:{owner}"*) f=foreign;; *is:merged*-repo:*) f=elsewhere-merged;; *-repo:*) f=elsewhere;; *user:*is:merged*) f=merged-named;; *"search("*) f=merged-threads;; esac
  [ $f = elsewhere ] && [ -e "$WORLD/gh/elsewhere-2s" ] && sleep 2
  [ $f = elsewhere ] && [ -e "$WORLD/gh/elsewhere-slow" ] && { echo 'net/http: TLS handshake timeout' >&2; exit 1; }
  [ $f = threads ] && [ -e "$WORLD/gh/threads-hang" ] && sleep 30; [ $f = threads ] && [ -e "$WORLD/gh/threads-fails" ] && { echo 'HTTP 502' >&2; exit 1; };;
# the open issues, in the shape GitHub's REST API gives them
"api --paginate") case "$4" in *"/issues?state=open"*) [ -e "$WORLD/gh/issues-fails" ] && { echo 'HTTP 502' >&2; exit 1; }; cat "$WORLD/gh/issues" 2>/dev/null || echo '[]'; exit 0;; esac; n=${4#*/pulls/}; f=${4##*/}-${n%%/*};;
"api -H") f=diff-${4##*/};;
"api repos/"*/statuses) case "$*" in *created_at*) s=${2%/statuses}; cat "$WORLD/gh/first-status-${s##*/}" 2>/dev/null; exit 0;; *sdlc/gate*) cat "$WORLD/gh/gate" 2>/dev/null; exit 0;; esac; [ ! -e "$WORLD/gh/rating-fails" ] || exit 1; [ -e "$WORLD/gh/rating-fails.next" ] && mv "$WORLD/gh/rating-fails.next" "$WORLD/gh/rating-fails"; cat "$WORLD/gh/rating" 2>/dev/null; exit 0;;
"api repos/"*/statuses/*) [ -e "$WORLD/gh/slow" ] && sleep 2.5; [ -e "$WORLD/gh/status-fails" ] && exit 1; exit 0;;
# the owner's type, an organization's with no file. TestOwnerTypeContract holds it to GitHub
"api users/{owner}") cat "$WORLD/gh/owner-type" 2>/dev/null || echo Organization; exit 0;;
# an organization's budgets and this month's usage; with no file, gh's 404 for an owner that is a person or a token
# that may not read them. TestActionsBudgetContract holds both to GitHub
"api orgs/{owner}/settings/billing/budgets?per_page=100") cat "$WORLD/gh/budgets" 2>/dev/null || { echo 'gh: Not Found (HTTP 404)' >&2; exit 1; }; exit 0;;
"api orgs/{owner}/settings/billing/usage?year=$(date -u +%Y)&month=$(date -u +%-m)") cat "$WORLD/gh/usage" 2>/dev/null || { echo 'gh: Not Found (HTTP 404)' >&2; exit 1; }; exit 0;;
# a job's annotations; with no file, gh's 404. TestJobsRefusedContract holds a refused job's to GitHub
"api repos/{owner}/{repo}/check-runs/"*/annotations) n=${2%/annotations}; cat "$WORLD/gh/annotations-${n##*/}" 2>/dev/null || { echo 'gh: Not Found (HTTP 404)' >&2; exit 1; }; exit 0;;
"api repos/{owner}/{repo}") cat "$WORLD/gh/visibility" 2>/dev/null; exit 0;;
"api repos/"*/compare/*) cat "$WORLD/gh/behind-${2##*...}" 2>/dev/null || cat "$WORLD/gh/behind" 2>/dev/null || echo 0; exit 0;;
*) exit 0;;
esac
cat "$WORLD/gh/$f" 2>/dev/null || echo '[]'`,
	"loto": `[ "$1" = doctor ] || exit 0
echo "⚠ enforcement-stats since=24h0m0s ref_refused=0"
echo "✗ guard=pre-commit-gate unreachable reason=hooksPath-foreign"
echo "✗ stale_locks=1 expired_claims=0 integrity=ok"
echo "✗ stale target=cmd/sdlc/wrap.go owner=abc expires_at=2026-10-13T00:00:00Z host=mac pid=1"
echo "✓ repaired"`,
	// mnemd names the world's North Star, so a banner's Next is the step under test, not drafting one (sdlc-lakc)
	// and answers page-lines for a folder from $WORLD/pages<folder>.json, as TestPageLinesContract holds it to the real one
	"mnemd": `[ "$*" = "--json recall --kind project/north-star --limit 0" ] && echo "{\"id\":\"ns0001\",\"path\":\"$WORLD/north-star.md\"}"
# a .hang or .fail file beside a folder's answer is an injected fault, which the real mnemd has no way to raise
[ "$1 $2" = "page-lines --" ] && [ -e "$WORLD/pages$3.hang" ] && sleep 6
[ "$1 $2" = "page-lines --" ] && [ -e "$WORLD/pages$3.fail" ] && { echo "mnemd: page-lines: broken" >&2; exit 1; }
[ "$1 $2" = "page-lines --" ] && { cat "$WORLD/pages$3.json" 2>/dev/null || echo '{}'; }
# and the nugs tagged to/bruce from $WORLD/to-bruce.jsonl, as TestRecallTagContract holds it to the real one
# (a to-bruce.fail beside it is an injected fault)
[ "$*" = "--json recall --tag to/bruce --limit 0" ] && [ -e "$WORLD/to-bruce.fail" ] && { echo "mnemd: recall: broken" >&2; exit 1; }
[ "$*" = "--json recall --tag to/bruce --limit 0" ] && cat "$WORLD/to-bruce.jsonl" 2>/dev/null
# and lint's findings from $WORLD/vault-lint, one a line, exiting 1 with any, as mnemd lint --help documents;
# sdlc reads only its exit code and its lines, so no contract test pins more
[ "$1" = lint ] && [ -s "$WORLD/vault-lint" ] && { cat "$WORLD/vault-lint"; exit 1; }
exit 0`,
	"claude": noPlugins,
	// mnemd-refine ask files a question in $3's review queue under mnemd's four headings, as
	// TestReviewQueueContract holds it to the real one: it refuses a title already there, and
	// all with $WORLD/refine-refuses. answers prints the ticked and declined questions, and
	// with --clear deletes them
	"mnemd-refine": `echo "$*" >> "$WORLD/refine.log"
if [ "$1 $2 $4 $5 $6" = "answers --nugbase --filer sdlc --json" ]; then
for f in "$3"/logs/review/*.md; do
[ -e "$f" ] && grep -q "^filer: .*sdlc" "$f" || continue
a=false; grep -q "^accept: true" "$f" && a=true
r=$(sed -n "s/^reason: *'\(.*\)'$/\1/p" "$f" | sed 's/^ *//; s/ *$//')
[ $a = true ] || [ -n "$r" ] || continue
t=$(basename "$f" .md)
jq -cn --arg t "$t" --arg r "$r" --argjson a $a '{filer:"sdlc",title:$t,path:"logs/review/\($t).md",accepted:$a,reason:$r}'
[ "$7" = --clear ] && rm "$f"
done
exit 0
fi
[ "$1 $2" = "ask --nugbase" ] || exit 2
[ -e "$WORLD/refine-refuses" ] && { echo "mnemd-refine: ask: question: refused" >&2; exit 1; }
q=$(cat); t=$(printf %s "$q" | jq -r .title); f="$3/logs/review/$t.md"
[ -e "$f" ] && { echo "mnemd-refine: ask: question: a question with this title is already in the queue: logs/review/$t.md" >&2; exit 1; }
mkdir -p "$3/logs/review"
printf %s "$q" | jq -r '"---\nfiler: \(.filer)\n---\n\n## What changes\n\n\(.what)\n\n## Why\n\n\(.why)\n\n## If you say no\n\n\(.if_no)\n\n## Your answer\n\nTick Accept for yes. For no, write why in the reason property."' > "$f"
echo "logs/review/$t.md"`,
}

// noPlugins answers claude's plugin commands as a machine with no plugins
// does, so a fake builder can start with it.
const noPlugins = `case "$*" in plugin*--json) echo '[]'; exit;; plugin*) exit;; esac
`

// fakeConsult is where the world's dispatch consult.sh is: consultShim.
const fakeConsult = "claude/plugins/marketplaces/cc-plugins/plugins/dispatch/scripts/consult.sh"

// consultShim stands in for dispatch's consult.sh as TestConsultContract holds
// it to the real one. A Claude read keeps its argv in $WORLD/consulted-claude,
// hands its task, the last argument, to the world's claude, prints the result
// and names a run directory whose meta.json holds its cost. Any other agent
// runs the script beside it, consult.sh.gemini, and fails as an absent consult
// does when there is none. It hands claude the task alone, not the envelope the
// real consult wraps it in: rendering that is dispatch's, and
// TestConsultContract holds the real envelope to Review.read's whole prompt.
const consultShim = `#!/bin/sh
case " $* " in *" --agent claude "*) ;; *) [ -x "$0.gemini" ] || exit 127; exec "$0.gemini" "$@";; esac
echo "$*" >> "$WORLD/consulted-claude"
for a; do task=$a; done
run=$(mktemp -d "$WORLD/run.XXXXXX")
printf '%s' "$task" | claude > "$run/out" || exit 1
jq -r 'select(.type=="result") | .result' "$run/out"
jq -c 'select(.type=="result") | {cost_usd: .total_cost_usd}' "$run/out" > "$run/meta.json"
echo "  → $run"
`

// world is a scratch checkout of origin with its own HOME, git config and PATH.
type world struct {
	t         *testing.T
	dir, work string
	env       []string
}

func newWorld(t *testing.T) *world {
	t.Helper()
	if testing.Short() {
		t.Skip("a scenario: make audit runs it")
	}
	if !underWorld(t) {
		t.Parallel()
		slot(t)
	}
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	w := &world{t: t, dir: dir, work: dir + "/work"}
	w.watch()
	w.env = append(slices.DeleteFunc(os.Environ(), func(e string) bool {
		return strings.HasPrefix(e, "MNEMD_SHOW=") || strings.HasPrefix(e, "SDLC_DEPTH=") || strings.HasPrefix(e, "SDLC_SWEEP_")
	}), "WORLD="+dir, "HOME="+dir, "HEAVY_LOCK_DIR="+dir+"/heavy.lock", "PATH="+dir+"/bin:"+os.Getenv("PATH"),
		"XDG_STATE_HOME="+dir+"/state", "XDG_CONFIG_HOME="+dir+"/config", "CLAUDE_CONFIG_DIR="+dir+"/claude", "SDLC_VAULT="+dir+"/vault",
		"NO_COLOR=1", "GIT_CONFIG_GLOBAL="+gitConfig, "GIT_CONFIG_NOSYSTEM=1", "SDLC_HEADLESS=", "CLAUDE_CODE_ENTRYPOINT=cli",
		"CLAUDE_CODE_SESSION_ID=", "CODEX_THREAD_ID=", // a test names its session; the one running the tests is not it
		"COLUMNS=200", // the banner is as wide on CI, which has no terminal, as here; a test may set its own
		// a fake gh on a loaded runner took over the 3s a real one gets, and
		// the banner named a read that ran out (sdlc-c5i6); a test of one
		// that runs out sets its own
		"SDLC_SOURCE_WAIT=10s",
		"SDLC_SIMPLIFY=off") // ship's simplify step runs in its own scenario alone
	for name, script := range fakes {
		w.script(name, script)
	}
	w.write(fakeConsult, consultShim)
	must(t, os.Chmod(dir+"/"+fakeConsult, 0o755))
	w.write("gh/threads", `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[]}}}}}`)
	w.write("gh/merged-threads", `[]`)
	w.write("gh/budgets", `{"budgets":[]}`) // no budget, so a sweep starts without a word of one
	w.write("gh/elsewhere", `[]`)
	w.write("gh/elsewhere-merged", `[]`)
	w.write("gh/foreign", `[]`)
	w.write("gh/foreign-merged", `[]`)
	w.write("north-star.md", "---\nkind: project/north-star\nproject: work\n---\n★ **the work ships**\n")
	w.write("state/sdlc/rotation", "cubic\ncopilot\n") // the bots take turns, so the rules for turns stay tested
	w.must(dir, "git", "init", "-q", "--bare", "origin.git")
	w.must(dir, "cp", "-R", bdTemplate, "work")
	w.must(dir, "bd", "metrics", "off") // else bd's first run prints a notice
	w.git("remote", "add", "origin", dir+"/origin.git")
	w.write("work/main.go", "package main\n")
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "one")
	w.git("push", "-q", "-u", "origin", "main")
	return w
}

// slots caps the worlds alive at once across every go test on the machine.
// Past four the scenarios take no less time in all (about 130s on 18 cores),
// but each world runs slower: under two parallel make checks the banner's
// report outran hookWait, and its orphaned children broke TempDir's cleanup
// (sdlc-53t). A slot is a lock file, which the kernel frees when its holder dies.
const slots = 4

// holders names each test that holds a slot.
var holders sync.Map

// underWorld reports whether a test above t holds a slot. Its subtest's world
// runs in that slot, serially: a parallel one would wait for a run token
// while its parent kept the slot, and tests holding those tokens wait for a
// slot, so make race hung until its timeout (sdlc-v2y3.62).
func underWorld(t *testing.T) bool {
	t.Helper()
	for name := t.Name(); ; {
		i := strings.LastIndex(name, "/")
		if i < 0 {
			return false
		}
		name = name[:i]
		if _, ok := holders.Load(name); ok {
			return true
		}
	}
}

// A world under a world ends before its parent's t.Run returns: run in
// parallel, it would wait for a slot while its parent kept one.
func TestScenarioWorldInWorld(t *testing.T) {
	newWorld(t)
	ran := false
	t.Run("nested", func(t *testing.T) {
		newWorld(t)
		ran = true
	})
	if !ran {
		t.Error("the nested world did not run inside its parent's slot")
	}
}

// slot waits for a free slot and holds it until the world's TempDir is gone.
func slot(t *testing.T) {
	t.Helper()
	holders.Store(t.Name(), true)
	t.Cleanup(func() { holders.Delete(t.Name()) })
	for {
		for i := range slots {
			f, err := os.OpenFile(filepath.Join(os.TempDir(), fmt.Sprintf("sdlc-scenario-%d.lock", i)), os.O_CREATE|os.O_RDWR, 0o644)
			must(t, err)
			if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil {
				t.Cleanup(func() { _ = f.Close() })
				return
			}
			_ = f.Close()
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// fakeBins puts each script in dir as an executable named for it, and puts
// dir first on PATH.
func fakeBins(t *testing.T, dir string, scripts map[string]string) {
	t.Helper()
	for name, script := range scripts {
		fakeBin(t, dir, name, script)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
}

// fakeBin puts a shell script in dir as an executable named name.
func fakeBin(t *testing.T, dir, name, script string) {
	t.Helper()
	must(t, linkFake(dir, name, script))
}

// linkFake puts script in dir as a hidden body, and links dir/name to one
// shell that sources the body named for how it was called. macOS scans an
// executable the first time it runs, up to half a second under load, so the
// fakes share one, scanned once per machine.
func linkFake(dir, name, script string) error {
	link := filepath.Join(dir, name)
	body := filepath.Join(filepath.Dir(link), "."+filepath.Base(link))
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(body, []byte(script+"\n"), 0o644); err != nil {
		return err
	}
	// one left by another run is reused only if it is this shell
	shell, src := filepath.Join(os.TempDir(), "sdlc-fake"), "#!/bin/sh\n. \"${0%/*}/.${0##*/}\"\n"
	if have, err := os.ReadFile(shell); err != nil || string(have) != src {
		tmp := fmt.Sprintf("%s.%d", shell, os.Getpid())
		if err := os.WriteFile(tmp, []byte(src), 0o755); err != nil {
			return err
		}
		if err := os.Rename(tmp, shell); err != nil {
			return err
		}
	}
	if err := os.Remove(link); err != nil && !os.IsNotExist(err) {
		return err
	}
	return os.Symlink(shell, link)
}

// write puts content at path in the world; a relative path is under dir.
func (w *world) write(path, content string) {
	w.t.Helper()
	path = filepath.Join(w.dir, path)
	must(w.t, os.MkdirAll(filepath.Dir(path), 0o755))
	must(w.t, os.WriteFile(path, []byte(content), 0o644))
}

// script puts an executable shell script on the world's PATH.
func (w *world) script(name, body string) {
	must(w.t, linkFake(w.dir+"/bin", name, body))
}

// run runs a program in dir with the world's environment and returns its
// output, stderr included. The program runs in a process group of its own,
// killed at the test's deadline. Wait waits a second at most, once the
// program exits or is killed, for a background child that holds its output
// open, and leaves that child to world.watch.
func (w *world) run(dir, stdin, name string, args ...string) (string, error) {
	ctx, cancel := context.WithCancel(context.Background())
	if d, ok := w.t.Deadline(); ok {
		ctx, cancel = context.WithDeadline(context.Background(), d)
	}
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir, cmd.Env, cmd.Stdin = dir, w.env, strings.NewReader(stdin)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second // its timer starts at exit too, where Cancel never runs
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// endWorld kills each process of the world in $D: each that has WORLD=$D
// in its environment (worldPids), as all the world starts do and their
// children inherit, or names $D in its arguments; each with its process group, but
// never the test's own group $G, which holds go test and whatever ran it.
// It matches through ENVIRON, so neither it nor awk names the world itself.
const endWorld = `for p in $(` + worldPids + `) $(pgrep -f "$D/"); do
  g=$(ps -o pgid= -p "$p" | tr -d ' ')
  [ -n "$g" ] && [ "$g" -gt 1 ] && [ "$g" != "$G" ] && kill -KILL -"$g" 2>/dev/null
  kill -KILL "$p" 2>/dev/null
done
exit 0`

// worldPids lists each process with WORLD=$D in its environment: ps
// prints environments with -E on macOS, which hides those of Apple's own
// binaries, and with e on Linux.
const worldPids = `{ ps -axEww -o pid= -o command= 2>/dev/null || ps axeww -o pid= -o command=; } | awk 'index($0 " ", "WORLD=" ENVIRON["D"] " ") {print $1}'`

// watch ends the world's processes with its test (sdlc-lwux): t.Cleanup
// runs endWorld, and a watchdog runs it a second after the test process
// dies without its cleanup, killed or out of time, as then neither
// t.Cleanup nor TestMain's RemoveAll runs. The watchdog has the folder in
// D, not WORLD, so endWorld spares it.
func (w *world) watch() {
	env := []string{"D=" + w.dir, "P=" + strconv.Itoa(os.Getpid()), "G=" + strconv.Itoa(syscall.Getpgrp()), "PATH=/usr/bin:/bin"}
	dog := exec.Command("/bin/sh", "-c", `while kill -0 "$P" 2>/dev/null; do sleep 1; done
`+endWorld)
	dog.Env, dog.SysProcAttr = env, &syscall.SysProcAttr{Setpgid: true}
	must(w.t, dog.Start())
	w.t.Cleanup(func() {
		_ = syscall.Kill(-dog.Process.Pid, syscall.SIGKILL)
		_ = dog.Wait()
		end := exec.Command("/bin/sh", "-c", endWorld)
		end.Env = env
		if out, err := end.CombinedOutput(); err != nil {
			w.t.Errorf("ending the world's processes: %v\n%s", err, out)
		}
	})
}

func (w *world) must(dir, name string, args ...string) string {
	w.t.Helper()
	out, err := w.run(dir, "", name, args...)
	if err != nil {
		w.t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
	return out
}

func (w *world) git(args ...string) string { w.t.Helper(); return w.must(w.work, "git", args...) }
func (w *world) bd(args ...string) string  { w.t.Helper(); return w.must(w.work, "bd", args...) }

var escapes = regexp.MustCompile("\x1b\\[[0-9;]*m|\x1b]8;;[^\a]*\a")

// sdlc runs the binary in the checkout; the banner's bold and links are dropped.
func (w *world) sdlc(stdin string, args ...string) (string, error) {
	out, err := w.run(w.work, stdin, sdlcBin, args...)
	return escapes.ReplaceAllString(out, ""), err
}

// start is the report a session start puts in context: sdlc --hook's
// whole banner.
func (w *world) start() (string, error) {
	w.t.Helper()
	out, err := w.sdlc("", "--hook")
	var h struct {
		HookSpecificOutput struct {
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err == nil {
		err = json.Unmarshal([]byte(out), &h)
	}
	return h.HookSpecificOutput.AdditionalContext, err
}

// hook runs the session-start hook: the banner dk is shown and the
// session's context.
func (w *world) hook() (shown, agent string) {
	w.t.Helper()
	out, err := w.sdlc("", "--hook")
	var h struct {
		SystemMessage      string `json:"systemMessage"`
		HookSpecificOutput struct {
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err == nil {
		err = json.Unmarshal([]byte(out), &h)
	}
	if err != nil {
		w.t.Fatalf("%v\n%s", err, out)
	}
	return h.SystemMessage, h.HookSpecificOutput.AdditionalContext
}

// branch pushes a branch that changes cmd/x.go, and goes back to main.
func (w *world) branch() {
	w.t.Helper()
	w.git("switch", "-q", "-c", "feat")
	w.write("work/cmd/x.go", "package main\n// feat\n")
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "feat")
	w.git("push", "-q", "-u", "origin", "feat")
	w.git("switch", "-q", "main")
}

// calls is what the fake gh was asked, one line a call.
func (w *world) calls() string {
	b, _ := os.ReadFile(w.dir + "/gh.log")
	return string(b)
}

// epic opens an epic in progress with one bead to build, and returns both
// ids: it copies in the beads setup made, as three bd writes take seconds.
func (w *world) epic() (epic, bead string) {
	w.t.Helper()
	w.must(w.work, "rm", "-rf", ".beads")
	w.must(w.work, "cp", "-R", epicBeads, ".beads")
	return epicID, beadID
}

const green = `[{"status":"COMPLETED","conclusion":"SUCCESS"}]`

// pull is green PR n on branch feat, changing cmd/x.go, as gh prints it.
func pull(n int, body string) string {
	return fmt.Sprintf(`{"number":%d,"title":"feat: x","headRefName":"feat","baseRefName":"main","statusCheckRollup":%s,"files":[{"path":"cmd/x.go","additions":10}],"body":%q}`, n, green, body)
}

// pullMedium is pull with 1,160 lines of code changed, so the PR is rated
// medium and goes to any bot, cubic too.
func pullMedium(n int, body string) string {
	return strings.Replace(pull(n, body), `"additions":10}`, `"additions":1160}`, 1)
}

// coldReader scripts claude as the cold read's two fresh readers: the first
// answers reading, the second verdict, and each keeps its prompt and counts
// its run in $WORLD.
func (w *world) coldReader(reading, verdict string) {
	r := marshalOrPanic(reading)
	v := marshalOrPanic(verdict)
	w.script("claude", noPlugins+`p=$(cat); case "$p" in
*"You read a title cold"*) echo x >> "$WORLD/reads"; echo "${MNEMD_SHOW-unset}" > "$WORLD/mnemd-show"; printf %s "$p" > "$WORLD/reading-prompt"; printf '%s\n' '{"type":"result","total_cost_usd":0.04,"result":`+string(r)+`}';;
*"You compare a reading"*) echo x >> "$WORLD/reads"; printf %s "$p" > "$WORLD/verdict-prompt"; printf '%s\n' '{"type":"result","total_cost_usd":0.02,"result":`+string(v)+`}';;
esac`)
}

const shape = "Ship gates the push.\n\nMeets R1.\n\n- [x] ship reviews first. `TestShip`\n"

// fixed commits a change to path, as a builder's fix of a finding there does.
func (w *world) fixed(path string) {
	was, _ := os.ReadFile(w.work + "/" + path)
	w.write("work/"+path, cmp.Or(string(was), "package main\n")+"// fixed "+w.git("rev-parse", "HEAD")+"\n")
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "fix")
}

// testLines writes a Go test file of n lines under the checkout, with no test
// in it for ship's red-before-green check to run.
func (w *world) testLines(path string, n int) {
	w.write("work/"+path, "package main\n"+strings.Repeat("//\n", n-1))
}

// lockedTemp is whether git worktree list --porcelain shows the worktree
// whose path holds prefix, and shows it locked.
func lockedTemp(porcelain, prefix string) bool {
	for block := range strings.SplitSeq(porcelain, "\n\n") {
		if strings.Contains(block, prefix) {
			return strings.Contains(block, "\nlocked")
		}
	}
	return false
}

// children is the beads under id, any status.
func (w *world) children(id string) []bead {
	w.t.Helper()
	var bs []bead
	must(w.t, json.Unmarshal([]byte(w.bd("list", "--parent", id, "--all", "--json")), &bs))
	return bs
}

// leaveBranches leaves a branch whose PR merged and one never pushed, for
// wrap to tidy.
func (w *world) leaveBranches() {
	w.git("switch", "-q", "-c", "merged", "main")
	w.git("commit", "-q", "--allow-empty", "-m", "merged")
	w.write("gh/heads-merged", w.git("rev-parse", "merged"))
	w.git("push", "-q", "-u", "origin", "merged")
	w.git("push", "-q", "origin", "--delete", "merged")
	w.git("switch", "-q", "-c", "unpushed", "main")
	w.git("commit", "-q", "--allow-empty", "-m", "not on GitHub")
	w.git("switch", "-q", "main")
}

// assertTidied fails unless wrap deleted the merged branch and kept the
// unpushed one.
func (w *world) assertTidied(t *testing.T) {
	t.Helper()
	branches := w.git("branch", "--format=%(refname:short)")
	if strings.Contains(branches, "merged") || !strings.Contains(branches, "unpushed") {
		t.Errorf("wrap should delete the merged branch and keep the unpushed one; branches:\n%s", branches)
	}
}

// shippedWorktree adds a worktree on a branch with a commit of its own, pushed:
// tidy keeps a branch with no commit beyond origin/main, as its owner may have
// just begun.
func (w *world) shippedWorktree(name, branch string) {
	w.git("worktree", "add", "-q", w.dir+"/"+name, "-b", branch, "main")
	w.must(w.dir+"/"+name, "git", "commit", "-q", "--allow-empty", "-m", "built")
	w.git("push", "-q", "origin", branch)
}

// finishedWorktree adds a worktree under .claude/worktrees on a new branch
// whose merged PR holds its tip, with an untracked wip.txt, and returns its
// path.
func (w *world) finishedWorktree(branch string) string {
	wt := w.work + "/.claude/worktrees/" + branch
	w.git("worktree", "add", "-q", wt, "-b", branch, "main")
	w.must(wt, "git", "commit", "-q", "--allow-empty", "-m", "built")
	w.git("push", "-q", "origin", branch)
	w.write("gh/heads-"+branch, w.git("rev-parse", branch))
	w.write(strings.TrimPrefix(wt, w.dir+"/")+"/wip.txt", branch)
	return wt
}

// setPath sets the PATH the world's programs run with.
func (w *world) setPath(p string) {
	for i, e := range w.env {
		if strings.HasPrefix(e, "PATH=") {
			w.env[i] = "PATH=" + p
		}
	}
}

// without puts a PATH on the world that has every tool the real PATH has
// except name, and drops the world's fake of it.
func (w *world) without(name string) {
	bin := w.dir + "/nobin"
	must(w.t, os.MkdirAll(bin, 0o755))
	for _, d := range filepath.SplitList(os.Getenv("PATH")) {
		ents, _ := os.ReadDir(d)
		for _, e := range ents {
			if e.Name() != name {
				_ = os.Symlink(filepath.Join(d, e.Name()), filepath.Join(bin, e.Name()))
			}
		}
	}
	if err := os.Remove(w.dir + "/bin/" + name); err != nil && !os.IsNotExist(err) {
		w.t.Fatal(err)
	}
	w.setPath(w.dir + "/bin:" + bin)
}

// status is the sweep's one status file, relative to the world's dir.
func (w *world) status() string {
	m, _ := filepath.Glob(w.dir + "/state/sdlc/sweep/*.json")
	if len(m) != 1 {
		w.t.Fatalf("want one sweep status file, got %v", m)
	}
	return strings.TrimPrefix(m[0], w.dir+"/")
}

// marshalOrPanic is json.Marshal for a fixture: a value the test builds always marshals.
func marshalOrPanic(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}
