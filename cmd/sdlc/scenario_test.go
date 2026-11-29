package main

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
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
	"unicode/utf8"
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
	_ = os.RemoveAll(dir)
	os.Exit(code)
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
"pr list") case "$*" in *reviewRequests*) [ -e "$WORLD/gh/list-fails" ] && { echo 'HTTP 502: Bad Gateway' >&2; exit 1; };; esac; f=pr-list-open; case "$*" in *"--state all --head"*) f=pr-list-all; [ -e "$WORLD/gh/head-$6" ] && f=head-$6;; *"--state all --search"*) f=pr-list-all;; *--jq*) cat "$WORLD/gh/heads-$4" 2>/dev/null; exit 0;; *merged*) [ -e "$WORLD/gh/merged-fails" ] && { echo 'HTTP 502' >&2; exit 1; }; [ -e "$WORLD/gh/merged-slow" ] && { rm "$WORLD/gh/merged-slow"; echo 'net/http: TLS handshake timeout' >&2; exit 1; }
  n=$(echo "$*" | sed -n 's/.*--limit \([0-9]*\).*/\1/p'); jq -c ".[:${n:-30}]" "$WORLD/gh/pr-list-merged" 2>/dev/null || echo '[]'; exit 0;; esac;;
"pr view") f=pr-view-$3; [ -e "$WORLD/gh/$f" ] || { jq -e ".[]|select(.number==$3)" "$WORLD/gh/pr-list-merged" 2>/dev/null && exit 0; }; [ -e "$WORLD/gh/$f.next" ] && { cat "$WORLD/gh/$f"; mv "$WORLD/gh/$f.next" "$WORLD/gh/$f"; exit 0; }; grep -qs @HEAD@ "$WORLD/gh/$f" && { sed "s/@HEAD@/$(git rev-parse HEAD)/" "$WORLD/gh/$f"; exit 0; };;
"pr create") while [ $# -gt 0 ]; do [ "$1" = --body ] && printf %s "$2" > "$WORLD/gh/body"; shift; done; echo https://github.com/o/r/pull/9; exit 0;;
"pr merge") [ ! -e "$WORLD/gh/merge-fails" ] || exit 1; if [ -s "$WORLD/gh/merge-refused" ]; then sed -i.bak 1d "$WORLD/gh/merge-refused"; echo 'To use administrator privileges to immediately merge the pull request, add the ` + "`--admin`" + ` flag.' >&2; exit 1; fi; rm -f "$WORLD"/gh/behind-*; f="$WORLD/gh/pr-view-$3"; [ -e "$f" ] && jq -c '.state="MERGED"' "$f" > "$f.m" 2>/dev/null && mv "$f.m" "$f"; rm -f "$f.m"; exit 0;;
"pr update-branch") [ -e "$WORLD/gh/update-fails" ] && { echo 'merge conflict between base and head (HTTP 422)' >&2; exit 1; }; f="$WORLD/gh/pr-view-$3"; if [ -e "$f.updated" ]; then mv "$f.updated" "$f.next"; echo 0 > "$WORLD/gh/behind-h$3"; else sed "s/\"headRefOid\":\"h$3\"/\"headRefOid\":\"h$3u\"/" "$f" > "$f.u" && mv "$f.u" "$f"; echo 0 > "$WORLD/gh/behind-h$3u"; fi; exit 0;;
"pr comment") [ ! -e "$WORLD/gh/comment-fails" ]; exit;;
"pr checks") [ -e "$WORLD/gh/pr-view-$3.reopened" ] && { echo "no checks reported on the 'feat' branch" >&2; exit 1; }; exit 0;;
"pr reopen") [ -e "$WORLD/gh/reopen-fails" ] && { echo 'HTTP 502' >&2; exit 1; }; f="$WORLD/gh/pr-view-$3"; [ -e "$f.reopened" ] && mv "$f.reopened" "$f"; exit 0;;
"run list") f=run-list;;
"run view") f=run-view-$3;;
"api --method") cat >> "$WORLD/gh/posted"; echo >> "$WORLD/gh/posted"; exit 0;;
"api graphql") f=threads; case "$*" in *authoredDate*) jq -c '[{data:{search:{nodes:[.[]|select(.mergedAt)|{mergedAt,commits:{nodes:[{commit:{authoredDate:(.firstCommit // .mergedAt)}}]},files:{nodes:[(.files // [])[]|{path}]}}]}}}]' "$WORLD/gh/pr-list-merged" 2>/dev/null || echo '[]'; exit 0;; *ReviewRequestedEvent*) f=requested;; *is:merged*-repo:*) f=elsewhere-merged;; *-repo:*) f=elsewhere;; *"search("*) f=merged-threads;; esac
  [ $f = elsewhere ] && [ -e "$WORLD/gh/elsewhere-slow" ] && { echo 'net/http: TLS handshake timeout' >&2; exit 1; }
  [ $f = threads ] && [ -e "$WORLD/gh/threads-hang" ] && sleep 30; [ $f = threads ] && [ -e "$WORLD/gh/threads-fails" ] && { echo 'HTTP 502' >&2; exit 1; };;
"api --paginate") n=${4#*/pulls/}; f=${4##*/}-${n%%/*};;
"api -H") f=diff-${4##*/};;
"api repos/"*/statuses) case "$*" in *created_at*) s=${2%/statuses}; cat "$WORLD/gh/first-status-${s##*/}" 2>/dev/null; exit 0;; *sdlc/gate*) cat "$WORLD/gh/gate" 2>/dev/null; exit 0;; esac; [ ! -e "$WORLD/gh/rating-fails" ] || exit 1; [ -e "$WORLD/gh/rating-fails.next" ] && mv "$WORLD/gh/rating-fails.next" "$WORLD/gh/rating-fails"; cat "$WORLD/gh/rating" 2>/dev/null; exit 0;;
"api repos/"*/statuses/*) [ -e "$WORLD/gh/slow" ] && sleep 2.5; [ -e "$WORLD/gh/status-fails" ] && exit 1; exit 0;;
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
exit 0`,
	"claude": noPlugins,
	// mnemd-refine ask files a question in $3's review queue under mnemd's four headings, as
	// TestReviewQueueContract holds it to the real one: it refuses a title already there, and
	// all with $WORLD/refine-refuses
	"mnemd-refine": `echo "$*" >> "$WORLD/refine.log"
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
	t.Parallel()
	slot(t)
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	w := &world{t: t, dir: dir, work: dir + "/work"}
	w.env = append(slices.DeleteFunc(os.Environ(), func(e string) bool { return strings.HasPrefix(e, "MNEMD_SHOW=") }), "WORLD="+dir, "HOME="+dir, "HEAVY_LOCK_DIR="+dir+"/heavy.lock", "PATH="+dir+"/bin:"+os.Getenv("PATH"),
		"XDG_STATE_HOME="+dir+"/state", "XDG_CONFIG_HOME="+dir+"/config", "CLAUDE_CONFIG_DIR="+dir+"/claude", "SDLC_VAULT="+dir+"/vault",
		"NO_COLOR=1", "GIT_CONFIG_GLOBAL="+gitConfig, "GIT_CONFIG_NOSYSTEM=1", "SDLC_HEADLESS=", "CLAUDE_CODE_ENTRYPOINT=cli",
		"CLAUDE_CODE_SESSION_ID=", "CODEX_THREAD_ID=", // a test names its session; the one running the tests is not it
		"COLUMNS=200") // the banner is as wide on CI, which has no terminal, as here; a test may set its own
	for name, script := range fakes {
		w.script(name, script)
	}
	w.write(fakeConsult, consultShim)
	must(t, os.Chmod(dir+"/"+fakeConsult, 0o755))
	w.write("gh/threads", `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[]}}}}}`)
	w.write("gh/merged-threads", `[]`)
	w.write("gh/elsewhere", `[]`)
	w.write("gh/elsewhere-merged", `[]`)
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

// slot waits for a free slot and holds it until the world's TempDir is gone.
func slot(t *testing.T) {
	t.Helper()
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
// output, stderr included.
func (w *world) run(dir, stdin, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir, cmd.Env, cmd.Stdin = dir, w.env, strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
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

// pullMedium is pull with 310 lines of code changed, so the PR is rated
// medium and goes to a bot.
func pullMedium(n int, body string) string {
	return strings.Replace(pull(n, body), `"additions":10}`, `"additions":310}`, 1)
}

// An epic whose only bead was a question dk answered has nothing built:
// it is in plan, not learn, and its count shows nothing merged.
func TestScenarioAnsweredQuestionIsNoWork(t *testing.T) {
	w := newWorld(t)
	epic, bead := w.epic()
	w.bd("update", bead, "--add-label", "needs-dk")
	if report, _ := w.sdlc(""); !strings.Contains(report, "▶ plan · "+bead+" needs dk, no other bead can start  →  ask dk "+bead) {
		t.Fatalf("an open question: got\n%s", report)
	}
	w.bd("close", bead)
	if report, _ := w.sdlc(""); !strings.Contains(report, "Ship it (0 merged · 0 in review · 0 to build)") || !strings.Contains(report, "▶ plan · "+epic+" has a goal and no beads  →  break the epic into beads") {
		t.Fatalf("an answered question: got\n%s", report)
	}
}

func TestScenarioBanner(t *testing.T) {
	w := newWorld(t)
	epic, bead := w.epic()
	loose := w.bd("create", "Loose", "--silent")
	w.env = append(w.env, "COLUMNS=86") // the report wraps at the context's width, 80
	if got, err := w.sdlc("", "--version"); err != nil || got != "dev" {
		t.Errorf("--version: got %v %q", err, got)
	}
	report, err := w.sdlc("")
	if want := "Ship it (0 merged · 0 in review · 1 to build) " + epic + "\n  Last time: no recap found\n\nOther open work\n○ Loose " + loose + "\n\n▶ build · nothing in progress, " + bead + " is ready  →  start " + bead; err != nil || !strings.Contains(report, want) {
		t.Fatalf("got %v\n%s\nwant %q", err, report, want)
	}
	hook, err := w.sdlc("", "--hook")
	var h struct {
		SystemMessage      string `json:"systemMessage"`
		HookSpecificOutput struct {
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err != nil || json.Unmarshal([]byte(hook), &h) != nil {
		t.Fatalf("--hook is not JSON: %v\n%s", err, hook)
	}
	// dk sees the short banner; the context gets the whole report
	if shown := strings.TrimSpace(h.SystemMessage); strings.Count(shown, "\n") > 6 || !strings.Contains(shown, "nothing in progress, "+bead+" is ready") || strings.Contains(shown, "Ship it") || strings.Contains(shown, "Loose") || strings.TrimSpace(h.HookSpecificOutput.AdditionalContext) != strings.TrimSpace(report) {
		t.Errorf("--hook: systemMessage %q, context %q", h.SystemMessage, h.HookSpecificOutput.AdditionalContext)
	}
	// a headless session, a sweep's builder or claude -p, starts without it
	for _, env := range []string{"SDLC_HEADLESS=1", "CLAUDE_CODE_ENTRYPOINT=sdk-cli"} {
		w.env = append(w.env, env)
		if hook, err := w.sdlc("", "--hook"); err != nil || hook != "" {
			t.Errorf("--hook with %s: %v\n%s", env, err, hook)
		}
		w.env = w.env[:len(w.env)-1]
	}
	// the ★ is the North Star nug's headline; a repo with no nug gets the star
	// mnemd page-lines reads from its page, linked to the page in strand, and
	// still has its North Star drafted (b17cd7dba038); a page with no star
	// says the North Star is missing (sdlc-e940.2)
	if !strings.Contains(report, "▌ ★ the work ships\n") {
		t.Errorf("the North Star nug's headline:\n%s", report)
	}
	page := w.dir + "/vault/projects/work/_index.md"
	w.write("north-star.md", "---\nkind: project/north-star\nproject: other\n---\n★ **not this repo's**\n")
	w.write("pages"+w.work+".json", fmt.Sprintf(goalBulletLines, page))
	w.env = append(w.env, "NO_COLOR=", "STRAND_URL=")
	shown, _ := w.hook()
	w.env = w.env[:len(w.env)-2]
	if want := "\x1b]8;;" + nugLink(page) + "\athe page aims the work\x1b]8;;\a"; !strings.Contains(shown, want) {
		t.Errorf("no North Star nug: want the page's star linked to it, %q:\n%q", want, shown)
	}
	if report, _ := w.sdlc(""); !strings.Contains(report, "▌ ★ the page aims the work\n") || !strings.Contains(report, "▶ plan · the repo has no North Star  →  North Star is missing: draft one") {
		t.Errorf("a page's star with no nug: want it shown and the draft step:\n%s", report)
	}
	w.write("pages"+w.work+".json", fmt.Sprintf(bareLines, page))
	if report, _ := w.sdlc(""); !strings.Contains(report, "▌ ★ north star missing!\n") {
		t.Errorf("a page with no star:\n%s", report)
	}
	// a bead under a closed parent still serves the epic above it
	mid := w.bd("create", "Mid", "--parent", epic, "--silent")
	w.bd("create", "Deep", "--parent", mid, "--silent")
	w.bd("close", mid, "--force")
	if deep, _ := w.sdlc(""); strings.Contains(deep, "○ Deep") {
		t.Errorf("a bead under a closed parent is not drift:\n%s", deep)
	}
	// the last health run and its questions for dk, among the notices of
	// both banners; none with no run and no question (sdlc-6oce.3, R59)
	w.env = append(w.env, "COLUMNS=160") // each health line fits unclipped
	both := func() string {
		t.Helper()
		shown, _ := w.hook()
		report, _ := w.sdlc("")
		return escapes.ReplaceAllString(shown, "") + "\n---\n" + report
	}
	if got := both(); strings.Contains(got, "! health") {
		t.Errorf("no health run and no question: want no health line:\n%s", got)
	}
	now := time.Now()
	w.write("state/sdlc/health/log.tsv", now.AddDate(0, 0, -7).Format(time.DateOnly)+"\t"+w.work+"\tan older run\n"+
		now.Format(time.DateOnly)+"\t"+w.work+"\t2 findings filed\n"+
		now.Format(time.DateOnly)+"\t"+w.work+"\tcleared 3 worktrees, 2 branches, 1 stash and 1 folder\n"+
		now.Format(time.DateOnly)+"\t/elsewhere\tnot this repo\n")
	ran := "! health (" + now.Format("01-02") + "): 2 findings filed; cleared 3 worktrees, 2 branches, 1 stash and 1 folder\n"
	if got := both(); strings.Count(got, ran) != 2 || strings.Contains(got, "older run") || strings.Contains(got, "not this repo") {
		t.Errorf("a health run: want %q in both banners:\n%s", ran, got)
	}
	health := w.bd("create", healthEpic, "-t", "epic", "--silent")
	asks := make([]string, 0, 3)
	for _, name := range []string{"old-spike", "b", "c"} {
		asks = append(asks, w.bd("create", name+": keep or delete? It holds 2 files that are not on GitHub", "--parent", health, "--labels", "needs-dk", "--silent"))
	}
	w.bd("create", "not a question", "--parent", health, "--silent")
	wait := "! health waits on you: " + asks[0] + " old-spike: keep or delete? It holds 2 files that are not on GitHub"
	if got := both(); strings.Count(got, wait+" (and 2 more: sdlc status)\n") != 2 || strings.Count(got, ran) != 2 {
		t.Errorf("three questions: want %q and its count in both banners:\n%s", wait, got)
	}
	w.bd("close", asks[1], asks[2])
	if got := both(); strings.Count(got, wait+"\n") != 2 {
		t.Errorf("one question: want %q with no count in both banners:\n%s", wait, got)
	}
	w.bd("close", asks[0])
	w.write("state/sdlc/health/log.tsv", now.AddDate(0, 0, -15).Format(time.DateOnly)+"\t"+w.work+"\ta stale run\n")
	if got := both(); strings.Contains(got, "! health") {
		t.Errorf("a run 15 days old and no open question: want no health line:\n%s", got)
	}
	// each line of a repo's nightly notes file, after the failing jobs; an
	// empty file says nothing; one unwritten 36 hours says its check stopped
	// instead; one that cannot be read says nothing (sdlc-jiyn, R59c)
	job := "! com.mnemd.nightly failing since 2026-11-26: exit 1\n"
	w.write("state/sdlc/health/jobs.tsv", "com.mnemd.nightly\t2026-11-26\t2026-11-26\texit 1\n")
	// a line far wider than the banner, with no count: the session banner wraps it whole
	line := "mnemd loops: the sample-nightly job ran last night and wrote nothing. Its log says the input folder it reads from is missing (is the sync that fills it still running? That one is yours to check.) It writes nothing until that folder fills."
	note := "! " + line + "\n"
	w.write("state/sdlc/health/notes/mnemd.txt", line+"\n")
	w.write("state/sdlc/health/notes/pick.txt", "")
	if got := both(); strings.Count(strings.ReplaceAll(got, "\n  ", " "), job+note) != 2 || strings.Count(got, "! ") != 4 {
		t.Errorf("a notes line: want %q whole after %q in both banners, and nothing for an empty file:\n%s", note, job, got)
	}
	notes := filepath.Join(w.dir, "state", "sdlc", "health", "notes")
	old := now.Add(-49 * time.Hour)
	must(t, os.Chtimes(filepath.Join(notes, "mnemd.txt"), old, old))
	stale := "! mnemd's nightly check last ran on " + old.Format(time.DateOnly) + ", two days ago, so these notes may be out of date. Ask Claude to look into it.\n"
	if got := both(); strings.Count(got, job+stale) != 2 || strings.Contains(got, "sample-nightly") {
		t.Errorf("a notes file 2 days old: want %q in place of its lines:\n%s", stale, got)
	}
	must(t, os.Chmod(filepath.Join(notes, "mnemd.txt"), 0))
	if got := both(); strings.Contains(got, "mnemd's nightly") || strings.Count(got, job) != 2 || !strings.Contains(got, "▶ ") {
		t.Errorf("an unreadable notes file: want no note and the other lines:\n%s", got)
	}
	must(t, os.Chmod(filepath.Join(notes, "mnemd.txt"), 0o644))
	must(t, os.Chmod(notes, 0))
	t.Cleanup(func() { _ = os.Chmod(notes, 0o755) })
	if got := both(); strings.Contains(got, "mnemd's nightly") || strings.Count(got, job) != 2 || !strings.Contains(got, "▶ ") {
		t.Errorf("an unreadable notes directory: want no note and the other lines:\n%s", got)
	}
	must(t, os.Chmod(notes, 0o755))
	must(t, os.Remove(filepath.Join(w.dir, "state", "sdlc", "health", "jobs.tsv")))
	// with no epic open, the step names the worst measure the last health
	// run read for the repo, and its two readings (sdlc-h97f.9)
	w.write("north-star.md", "---\nkind: project/north-star\nproject: work\n---\n★ **the work ships**\n")
	w.bd("close", epic, bead, health, "--force")
	// a repo with the target that health has yet to read is not told to add it
	w.write("work/Makefile", "northstar-readings:\n\t@true\n")
	if want := "▶ plan · no epic is open  →  pick the next goal"; strings.Count(both(), want) != 2 {
		t.Errorf("the target and no readings yet: want %q in both banners:\n%s", want, both())
	}
	w.write("state/sdlc/health/readings.tsv", days(7)+"\t"+w.work+"\t"+starLine("size: engine lines", "5491", dirDown, days(7))+
		days(0)+"\t"+w.work+"\t"+starLine("size: engine lines", "12244", dirDown, ""))
	if want := "▶ plan · no epic is open; worst measure: size: engine lines, 5491 to 12244  →  write the epic against it (/sdlc:epic)"; strings.Count(both(), want) != 2 {
		t.Errorf("no epic and a worst measure: want %q in both banners:\n%s", want, both())
	}
}

// At session start dk sees the ★, the recap and one ▶ line that reads as a
// calculation: the stage and the state sdlc saw, an arrow and the step. The
// epic, branch and PR lines stay in the whole report, whose ▶ lines are the
// same, and no output holds a why line. With no recap the page's Standing
// line stands in, and with neither the line is left out (sdlc-e940.3); with
// a recap it does not show (sdlc-e940.13). Under the ▶ lines, what waits on dk: "Todo: 2", linked to the RTM address
// on the page's Tasks line (sdlc-e940.6), and today's meeting that names
// the page's RTM tag, not its Prep line or an italic one (sdlc-e940.7).
func TestScenarioBannerStart(t *testing.T) {
	w := newWorld(t)
	golden, err := os.ReadFile("testdata/banner-start.golden")
	must(t, err)
	w.env = append(w.env, "COLUMNS=126") // the ▶ lines fit on one line
	w.write("north-star.md", "---\nkind: project/north-star\nproject: work\n---\n★ **Acme pays every vendor once, on time.**\n")
	w.bd("create", "Pay each vendor once", "-t", "epic", "--id", "acme-1", "--force", "--description", "Goal: x.\nNorth Star measure: m", "--silent")
	w.bd("update", "acme-1", "--status", "in_progress")
	w.bd("create", "ledger check runs nightly", "--id", "acme-12", "--force", "--silent")
	w.bd("dep", "add", "acme-12", "acme-1", "--type", "parent-child") // bd takes no --parent beside --id
	prior := strings.TrimPrefix(transcripts(w.dir, w.work), w.dir+"/") + "/prior.jsonl"
	w.write(prior, `{"type":"system","subtype":"away_summary","content":"moved the ledger check to the nightly run.","timestamp":"2026-11-10T12:00:00Z"}`+"\n")
	pr7 := func(files, ci string) {
		view := fmt.Sprintf(`{"number":7,"title":"feat: x","headRefName":"feat","baseRefName":"main","statusCheckRollup":%s,"files":%s,"body":""}`, ci, files)
		w.write("gh/pr-view-7", view)
		w.write("gh/pr-list-open", "["+view+"]")
	}
	pr7(`[{"path":"cmd/x.go","additions":10}]`, `[{"status":"IN_PROGRESS","conclusion":""}]`)
	w.git("switch", "-q", "-c", "wip")
	w.write("work/main.go", "package main\n// wip\n")
	rtm := "https://www.rememberthemilk.com/app/#search/tag%3A%2Bacme"
	// with a recap, the page's Standing line does not show (sdlc-e940.13)
	w.write("pages"+w.work+".json", `{"path":"`+w.dir+`/vault/projects/work/_index.md","standing":{"date":"2026-11-12","text":"the ledger runs nightly."},"tasks":{"text":"in [RTM](`+rtm+`)","links":[{"text":"RTM","target":"`+rtm+`"}]},`+
		`"owedCount":{"count":2,"tag":"+acme","asOf":"`+time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)+`"}}`)
	// today's Schedule names the client by the page's RTM tag, +acme, beside lines that are not its meetings
	w.write(strings.TrimPrefix(journalPage(w.dir+"/vault", time.Now()), w.dir+"/"), schedule("- **06:56** *Sunrise over Acme*\n- **09:00** Prep: Check-in with Acme\n- **11:00** Call with Globex\n- **14:00** Check-in with Acme\n"))
	steps := func(s string) []string {
		var out []string
		for l := range strings.Lines(s) {
			if strings.HasPrefix(l, "▶") {
				out = append(out, strings.TrimSpace(l))
			}
		}
		return out
	}
	// start sees the hook's shown banner and the whole report, and holds the
	// first ▶ line to want, the shown ▶ lines to the report's, and each
	// output to no why line
	start := func(state, want string) string {
		t.Helper()
		shown, agent := w.hook()
		shown = strings.TrimPrefix(escapes.ReplaceAllString(shown, ""), "\n")
		report, _ := w.sdlc("")
		if got := steps(shown); len(got) == 0 || got[0] != want || !slices.Equal(got, steps(report)) {
			t.Errorf("%s: want the first ▶ line %q, and the report's ▶ lines; shown:\n%s\nreport:\n%s", state, want, shown, report)
		}
		for _, out := range []string{shown, agent, report} {
			if strings.Contains(out, "why:") {
				t.Errorf("%s: a why line:\n%s", state, out)
			}
		}
		return shown
	}
	if shown := start("an open epic, PR and dirty branch", "▶ build · nothing in progress, acme-12 is ready  →  start acme-12: ledger check runs nightly"); shown != string(golden) {
		t.Errorf("want the golden banner:\n%s\ngot:\n%s", golden, shown)
	}
	if shown, agent := w.hook(); !strings.Contains(shown, "\n  \x1b]8;;"+rtm+"\aTodo: 2\x1b]8;;\a · 14:00 Check-in with Acme\n") || !strings.Contains(agent, "nightly\n  Todo: 2 · 14:00 Check-in with Acme\n") {
		t.Errorf("two open tasks and a meeting: want Todo: 2 linked to RTM under the ▶ line, the meeting beside it, and in the context:\n%q\ncontext:\n%s", shown, agent)
	}
	if report, _ := w.sdlc(""); !strings.Contains(report, "◼ Pay each vendor once") || !strings.Contains(report, "⎇ wip") || !strings.Contains(report, "◇ #7") {
		t.Errorf("the whole report lost its epic, branch or PR line:\n%s", report)
	}
	pr7(`[{"path":"CLAUDE.md","additions":1}]`, green) // CLAUDE.md, green: merged like any PR
	start("a green PR that changes CLAUDE.md", "▶ ship · #7 is green, no review pending  →  merge #7: sdlc merge 7")
	w.write("gh/pr-list-open", `[]`)
	w.bd("update", "acme-12", "--status", "in_progress", "--assignee", "other")
	start("a claimed bead", "▶ build · acme-12 is claimed by an agent  →  wait for acme-12: ledger check runs nightly")
	w.write("gh/run-list", `[{"databaseId":41,"conclusion":"failure"}]`)
	w.write("gh/run-view-41", `{"jobs":[{"name":"TestLedger","conclusion":"failure"}]}`)
	start("a red main", "▶ build · main is red  →  fix main: TestLedger fails")
	w.write("gh/run-list", `[]`)
	w.bd("close", "acme-12", "acme-1", "--force")
	// one health run, nothing a month old to compare: the step names no measure
	w.write("state/sdlc/health/readings.tsv", days(0)+"\t"+w.work+"\t"+starLine("size: engine lines", "5491", dirDown, ""))
	if _, agent := w.hook(); !strings.Contains(agent, "The next step's skill: /sdlc:epic\n") {
		t.Errorf("no epic: the context lost the step's skill:\n%s", agent)
	}
	start("no epic", "▶ plan · no epic is open  →  pick the next goal")
	// with no recap, the page's Standing line; with neither, no line
	must(t, os.Remove(filepath.Join(w.dir, prior)))
	w.write("pages"+w.work+".json", `{"path":"`+w.dir+`/vault/projects/work/_index.md","standing":{"date":"2026-11-12","text":"the ledger runs nightly. Two epics are open."}}`)
	if shown := start("no recap", "▶ plan · no epic is open  →  pick the next goal"); !strings.Contains(shown, "★ Acme pays every vendor once, on time.\n  Standing (11-12): the ledger runs nightly.\n▶") {
		t.Errorf("no recap: want the Standing line second:\n%s", shown)
	}
	// a link in it shows its text, linked to the nug in strand (sdlc-e940.12)
	w.write("pages"+w.work+".json", `{"path":"`+w.dir+`/vault/projects/work/_index.md","standing":{"date":"2026-11-12","text":"the ledger runs [nightly](projects/work/ledger.md). Two epics are open.","links":[{"text":"nightly","target":"projects/work/ledger.md"}]}}`)
	w.env = append(w.env, "STRAND_URL=")
	if shown, _ := w.hook(); !strings.Contains(shown, "Standing (11-12): the ledger runs \x1b]8;;"+nugLink(w.dir+"/vault/projects/work/ledger.md")+"\anightly\x1b]8;;\a.\n") {
		t.Errorf("a link in the Standing line: want its text linked to the nug:\n%q", shown)
	}
	w.env = w.env[:len(w.env)-1]
	w.write("pages"+w.work+".json", `{"path":"`+w.dir+`/vault/projects/work/_index.md"}`)
	if shown := start("no recap or standing", "▶ plan · no epic is open  →  pick the next goal"); strings.Count(shown, "\n") != 2 {
		t.Errorf("no recap or Standing line: want the ★ and ▶ lines alone:\n%s", shown)
	}
}

// A session in a folder bd does not track gets its page's banner (R52,
// R54): the ★ and the Next line, its date where a repo's stage goes, from
// what mnemd page-lines answers there. A nugbase folder answers from the
// page two folders up and a repo from its twin's; a folder with no page,
// or a headless session, prints nothing (sdlc-e940.1). Under the ▶ line,
// "Todo: N" when the page's RTM count is fresh and not zero; a count over
// 36 h old, or none for a Tasks line, leaves it out and the context says
// why (sdlc-e940.6). Beside it, today's meeting for the page's client
// (sdlc-e940.7). Between the ★ and the ▶ line, the folder's last recap,
// else the page's Standing line, else nothing (sdlc-e940.13).
func TestScenarioBannerFromPage(t *testing.T) {
	w := newWorld(t)
	folder, repo, bare := w.dir+"/vault/projects/acme/notes/deep", w.dir+"/code/acme/app", w.dir+"/vault/elsewhere"
	for _, d := range []string{folder, repo, bare} {
		must(t, os.MkdirAll(d, 0o755))
	}
	w.must(repo, "git", "init", "-q")
	w.write("pages"+folder+".json", fmt.Sprintf(acmeLines, w.dir+"/vault/projects/acme/_index.md"))
	w.write("pages"+repo+".json", fmt.Sprintf(twinLines, w.dir+"/vault/projects/acme/app/_index.md"))
	hook := func(dir string) (shown, agent string, printed bool) {
		t.Helper()
		out, err := w.run(dir, "", sdlcBin, "--hook")
		if err != nil || out == "" {
			if err != nil {
				t.Fatalf("--hook in %s: %v\n%s", dir, err, out)
			}
			return "", "", false
		}
		var h struct {
			SystemMessage      string `json:"systemMessage"`
			HookSpecificOutput struct {
				AdditionalContext string `json:"additionalContext"`
			} `json:"hookSpecificOutput"`
		}
		must(t, json.Unmarshal([]byte(out), &h))
		return escapes.ReplaceAllString(h.SystemMessage, ""), h.HookSpecificOutput.AdditionalContext, true
	}
	shown, agent, _ := hook(folder)
	for _, want := range []string{"★ Acme ships its draft", "▶ page · Next line of 11-10  →  send Acme the draft"} {
		if !strings.Contains(shown, want+"\n") || !strings.Contains(agent, want+"\n") {
			t.Errorf("a nugbase folder: want %q shown and in context:\n%s\ncontext:\n%s", want, shown, agent)
		}
	}
	if strings.Contains(shown, "Next (") {
		t.Errorf("a page has no stage:\n%s", shown)
	}
	// the context, not dk's banner, gets the page's read-first links, each a
	// file under the vault, and what dk owes (R55)
	if !strings.HasSuffix(agent, acmeNotes(w.dir+"/vault")) || strings.Contains(shown, "Read first") || strings.Contains(shown, "logo") {
		t.Errorf("a page with a Before you act section: want its links and Owed line in context only:\n%s\ncontext:\n%s", shown, agent)
	}
	if strings.Contains(shown+agent, "  Todo:") {
		t.Errorf("a count over 36 h old: want no Todo line:\n%s\ncontext:\n%s", shown, agent)
	}
	acme := fmt.Sprintf(acmeLines, w.dir+"/vault/projects/acme/_index.md")
	// between the ★ and the ▶ line, where the work stands: the folder's last
	// recap, else the first sentence of the page's Standing line; with
	// neither, no line (sdlc-e940.13)
	w.write("pages"+folder+".json", strings.Replace(acme, `"next":`, `"standing":{"date":"2026-11-10","text":"the draft is with Acme. They answer Friday."},"next":`, 1))
	if shown, agent, _ := hook(folder); !strings.Contains(shown, "★ Acme ships its draft\n  Standing (11-10): the draft is with Acme.\n▶ page · ") || !strings.Contains(agent, "\n  Standing (11-10): the draft is with Acme.\n▶") {
		t.Errorf("no recap and a Standing line: want its first sentence between the ★ and the ▶ line:\n%s\ncontext:\n%s", shown, agent)
	}
	away := strings.TrimPrefix(transcripts(w.dir, folder), w.dir+"/") + "/prior.jsonl"
	w.write(away, `{"type":"system","subtype":"away_summary","content":"sent Acme the draft.","timestamp":"2026-11-11T12:00:00Z"}`+"\n")
	if shown, _, _ := hook(folder); !strings.Contains(shown, "★ Acme ships its draft\n  Last time (11-11): sent Acme the draft.\n▶ page · ") || strings.Contains(shown, "Standing") {
		t.Errorf("a recap and a Standing line: want the recap alone:\n%s", shown)
	}
	must(t, os.Remove(filepath.Join(w.dir, away)))
	w.write("pages"+folder+".json", acme)
	if shown, _, _ := hook(folder); !strings.Contains(shown, "★ Acme ships its draft\n▶ page · ") {
		t.Errorf("neither a recap nor a Standing line: want no line between the ★ and the ▶ line:\n%s", shown)
	}
	// under it, today's meeting that names the client, by the page's folder
	// or its RTM tag, its end time dropped; a Prep line, an italic line, a
	// done one (✓), another client's meeting or no journal page leaves it
	// out (sdlc-e940.7)
	day := strings.TrimPrefix(journalPage(w.dir+"/vault", time.Now()), w.dir+"/")
	fresh := func(n string) string {
		return `"count":` + n + `,"tag":"+acme","asOf":"` + time.Now().UTC().Format(time.RFC3339) + `"`
	}
	meeting := "- **10:19** Sent Acme the notes ✓ #client/acme\n- **15:00** Gym\n- **14:00–14:45** Check-in with [[entities/organization/acme|Acme]] #client/acme\n"
	for _, c := range []struct{ name, owed, day, line, note string }{
		{"two open tasks and a meeting", `"count":2,"tag":"+acme","asOf":"` + time.Now().Add(-35*time.Hour).UTC().Format(time.RFC3339) + `"`, meeting, "send Acme the draft\n  Todo: 2 · 14:00 Check-in with Acme\n", ""},
		{"a meeting and no open task", fresh("0"), meeting, "send Acme the draft\n  14:00 Check-in with Acme\n", ""},
		{"no open task or meeting", fresh("0"), "- **15:00** Gym\n", "", ""},
		{"another client's meeting", fresh("0"), "- **14:00** Check-in with Globex\n", "", ""},
		// a person on the page's People line, by the name their nug gives or the short name the page gives, names the client; another subject's person or part of a name does not (sdlc-9jgy)
		{"a meeting with a person on the People line", fresh("0"), "- **13:00** Call with Doe\n- **14:00** Call with Jane Doe\n", "send Acme the draft\n  14:00 Call with Jane Doe\n", ""},
		{"a meeting by the page's short name", fresh("0"), "- **14:00** Lunch with [[entities/person/jane-doe|Jane]]\n", "send Acme the draft\n  14:00 Lunch with Jane\n", ""},
		{"a meeting with Bo Ray", fresh("0"), "- **14:00** Bo Ray: sign-off\n", "send Acme the draft\n  14:00 Bo Ray: sign-off\n", ""},
		{"another subject's person", fresh("0"), "- **14:00** Call with [[entities/person/pat-lee|Pat]]\n- **15:00** Bo's party\n- **16:00** Call with Jane Smith\n- **17:00** Call with Mary Jane\n- **18:00** Order a plain jane salad\n", "", ""},
		{"a Prep line and an italic line", fresh("0"), "- **06:56** *Sunrise over Acme*\n- **09:00** Prep: Check-in with Acme\n", "", ""},
		{"no journal page", fresh("0"), "", "", ""},
		{"no count", "", "", "", "Todo line left out: mnemd page-lines read no RTM count; RTM's feed nug"},
		{"no tag, a meeting named by the folder", "", meeting, "send Acme the draft\n  14:00 Check-in with Acme\n", "Todo line left out: the page's Tasks line has no RTM link that names a tag"},
	} {
		page := strings.Replace(acme, `"count":2,"tag":"+acme","asOf":"2026-11-01T12:00:00Z"`, c.owed, 1)
		if c.owed == "" {
			page = strings.Replace(acme, `,"owedCount":{"count":2,"tag":"+acme","asOf":"2026-11-01T12:00:00Z"}`, "", 1)
		}
		if strings.HasPrefix(c.name, "no tag") {
			page = strings.ReplaceAll(page, "#search/tag%3A%2Bacme", "#list/1")
		}
		w.write("pages"+folder+".json", page)
		_ = os.Remove(w.dir + "/" + day)
		if c.day != "" {
			w.write(day, schedule(c.day))
		}
		shown, agent, _ := hook(folder)
		under := !strings.HasSuffix(shown, "draft\n") || strings.Contains(agent, "draft\n  ") // a line under the ▶ line
		if c.line != "" && (!strings.Contains(shown, c.line) || !strings.Contains(agent, c.line)) || c.line == "" && under || c.note != "" && !strings.Contains(agent, c.note) || c.note == "" && strings.Contains(agent, "Todo line left out") {
			t.Errorf("%s: want the line %q and the note %q:\n%s\ncontext:\n%s", c.name, c.line, c.note, shown, agent)
		}
	}
	_ = os.Remove(w.dir + "/" + day)
	// a link in the Next line shows its text as a link, a file under the
	// vault opening in strand as the ★ does, each whole on one wrapped line
	// that counts no escape; the context keeps the markdown (sdlc-e940.12)
	next := "dk sends [one note](https://example.com/x), then reads [the brief](projects/acme/brief.md) and [[projects/acme/people#Roles|who is who]]"
	w.write("pages"+folder+".json", strings.Replace(acme, `"text":"send Acme the draft"}`, `"text":"`+next+`","links":[{"text":"one note","target":"https://example.com/x"},{"text":"the brief","target":"projects/acme/brief.md"},{"text":"who is who","target":"projects/acme/people#Roles"}]}`, 1))
	w.env = append(w.env, "STRAND_URL=", "COLUMNS=46")
	out, err := w.run(folder, "", sdlcBin, "--hook")
	w.env = w.env[:len(w.env)-2]
	var h struct {
		SystemMessage      string `json:"systemMessage"`
		HookSpecificOutput struct {
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err == nil {
		err = json.Unmarshal([]byte(out), &h)
	}
	must(t, err)
	brief := nugLink(w.dir + "/vault/projects/acme/brief.md")
	people := nugLink(w.dir + "/vault/projects/acme/people.md")
	for _, want := range []string{"\x1b]8;;https://example.com/x\aone note\x1b]8;;\a", "\x1b]8;;" + brief + "\athe brief\x1b]8;;\a", "\x1b]8;;" + people + "\awho is who\x1b]8;;\a"} {
		if !strings.Contains(h.SystemMessage, want) || strings.Contains(h.SystemMessage, "](") || strings.Contains(h.SystemMessage, "[[") {
			t.Errorf("a link in the Next line: want %q whole and no markdown:\n%q", want, h.SystemMessage)
		}
	}
	for l := range strings.Lines(escapes.ReplaceAllString(h.SystemMessage, "")) {
		if n := utf8.RuneCountInString(strings.TrimSuffix(l, "\n")); n > 40 {
			t.Errorf("a line with a link is %d runes, wider than 40: %q", n, l)
		}
	}
	if !strings.Contains(h.HookSpecificOutput.AdditionalContext, "[one note](https://example.com/x)") {
		t.Errorf("the context keeps the Next line's markdown:\n%s", h.HookSpecificOutput.AdditionalContext)
	}
	// a page with neither adds nothing
	if shown, agent, _ := hook(repo); !strings.Contains(shown, "★ the app twin star\n") || strings.Contains(shown, "▶") || strings.Contains(agent, "Read first") || strings.Contains(agent, "Owed") {
		t.Errorf("a repo with a twin and no Next line: want its ★ and no ▶ line:\n%s\ncontext:\n%s", shown, agent)
	}
	w.write("pages"+repo+".json", fmt.Sprintf(bareLines, w.dir+"/vault/projects/acme/app/_index.md"))
	if shown, _, _ := hook(repo); !strings.Contains(shown, "★ north star missing!\n") || !strings.Contains(shown, "ship the app") {
		t.Errorf("a page with a Next line and no star: want north star missing!:\n%s", shown)
	}
	w.write("pages"+repo+".json", fmt.Sprintf(emptyLines, w.dir+"/vault/projects/acme/app/_index.md"))
	if shown, _, _ := hook(repo); !strings.Contains(shown, "★ north star missing!\n") {
		t.Errorf("a page with neither a star nor a Next line: want north star missing!:\n%s", shown)
	}
	if shown, _, printed := hook(bare); printed {
		t.Errorf("a folder with no page printed:\n%s", shown)
	}
	for _, env := range []string{"SDLC_HEADLESS=1", "CLAUDE_CODE_ENTRYPOINT=sdk-cli"} {
		w.env = append(w.env, env)
		if shown, _, printed := hook(folder); printed {
			t.Errorf("a headless session with %s printed:\n%s", env, shown)
		}
		w.env = w.env[:len(w.env)-1]
	}
}

// acmeNotes is what the context gets from acmeLines' page beside the
// report: its read-first links, under the vault or on the page itself,
// what dk owes, and why its stale RTM count shows no Todo line.
func acmeNotes(vault string) string {
	return "\nRead first, as the subject's page says:\n" +
		"- the brief: " + vault + "/projects/acme/brief.md\n" +
		"- who is who: " + vault + "/projects/acme/people.md\n" +
		"- the board: https://example.com/b\n" +
		"- the scope: " + vault + "/projects/acme/_index.md\n" +
		"Owed by dk (2026-11-09): the logo files\n" +
		"Todo line left out: RTM's count is as of 2026-11-01T12:00:00Z, over 36 h old.\n"
}

// A PR dk merged on GitHub leaves its bead open; the report closes it,
// whether or not an epic is open, and says so; it asks dk for nothing
// (sdlc-1k0, sdlc-b3l). A PR merged into a branch other than main shipped
// nothing, so its bead stays open and the report says nothing of it, unless
// a PR merged into main closes it too (sdlc-itj, sdlc-b9um.3).
func TestScenarioMergedLeftOpen(t *testing.T) {
	w := newWorld(t)
	loose := w.bd("create", "Loose", "--silent")
	stacked := w.bd("create", "Stacked", "--silent")
	rebuilt := w.bd("create", "Rebuilt", "--silent")
	w.write("gh/pr-list-merged", `[{"number":134,"title":"fix: x","baseRefName":"main","body":"Closes: `+loose+`\n"},`+
		`{"number":166,"title":"feat: y","baseRefName":"sdlc-4wx-a","body":"Closes: `+stacked+`\n"},`+
		`{"number":167,"title":"feat: z","baseRefName":"main","body":"Closes: `+rebuilt+`\n"},`+
		`{"number":165,"title":"feat: z","baseRefName":"sdlc-4wx-a","body":"Closes: `+rebuilt+`\n"}]`)
	got, _ := w.sdlc("")
	if !strings.Contains(got, "closed "+loose+": #134 merged") || strings.Contains(got, "bd close") {
		t.Errorf("the report does not say it closed %s, or asks dk to:\n%s", loose, got)
	}
	if s := w.bd("show", loose, "--json"); !strings.Contains(s, `"closed"`) {
		t.Errorf("%s is still open:\n%s", loose, s)
	}
	if strings.Contains(got, "#166") || strings.Contains(got, "#165") {
		t.Errorf("the report names a PR merged into a branch other than main:\n%s", got)
	}
	if s := w.bd("show", stacked, "--json"); strings.Contains(s, `"closed"`) {
		t.Errorf("%s closed, though #166 merged into a branch:\n%s", stacked, s)
	}
	// a bead rebuilt into main after an earlier merge into a branch is closed, not also left open
	if !strings.Contains(got, "closed "+rebuilt+": #167 merged") || strings.Contains(got, "left "+rebuilt+" open") {
		t.Errorf("the report does not say only that it closed %s:\n%s", rebuilt, got)
	}
}

// A bead reopened after its PR merged stays open, at the banner and at a
// sweep's step: the merge was an earlier round's. One open since before the
// merge is closed as before (sdlc-vo6n).
func TestScenarioMergedReopenedStaysOpen(t *testing.T) {
	for name, args := range map[string][]string{"the banner": nil, "a sweep": {"sweep"}} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			epic, _ := w.epic()
			stale := w.bd("create", "Stale", "--parent", epic, "--silent")
			back := w.bd("create", "Back", "--parent", epic, "--silent")
			merged := time.Now().UTC().Format(time.RFC3339) // bd and GitHub give whole seconds: a close that second is after it
			w.bd("update", stale, "--priority", "1")        // an edit is no reopening
			w.bd("close", back)
			w.bd("reopen", back)
			w.write("gh/pr-list-merged", `[{"number":190,"title":"fix: x","baseRefName":"main","mergedAt":"`+merged+`","body":"Closes: `+stale+`\nCloses: `+back+`\n"}]`)
			got, _ := w.sdlc("", args...)
			if !strings.Contains(got, "closed "+stale+": #190 merged") || strings.Contains(got, "closed "+back) {
				t.Errorf("want %s closed and %s left open:\n%s", stale, back, got)
			}
			if s := w.bd("show", stale, "--json"); !strings.Contains(s, `"status": "closed"`) {
				t.Errorf("%s, open from before #190 merged, is still open:\n%s", stale, s)
			}
			if s := w.bd("show", back, "--json"); strings.Contains(s, `"status": "closed"`) {
				t.Errorf("%s, reopened after #190 merged, was closed again:\n%s", back, s)
			}
		})
	}
}

// twentyNewer is 20 merged PRs that close nothing, newest-created first,
// as gh lists them, for a fixture that ends in one opened before them.
func twentyNewer() string {
	prs := make([]string, 0, 20)
	for i := range 20 {
		prs = append(prs, fmt.Sprintf(`{"number":%d,"title":"fix: n","baseRefName":"main","body":""}`, 220-i))
	}
	return strings.Join(prs, ",")
}

// A PR opened first and merged after 20 newer ones still closes its bead
// in the report: gh lists merged PRs newest-created first, and the fake
// keeps the first --limit of them (sdlc-8okz.7).
func TestScenarioMergedLateClosesBead(t *testing.T) {
	w := newWorld(t)
	late := w.bd("create", "Late", "--silent")
	w.write("gh/pr-list-merged", `[`+twentyNewer()+`,{"number":100,"title":"fix: x","baseRefName":"main","body":"Closes: `+late+`\n"}]`)
	if got, _ := w.sdlc(""); !strings.Contains(got, "closed "+late+": #100 merged") {
		t.Errorf("the report does not close %s:\n%s", late, got)
	}
	if calls := w.calls(); !strings.Contains(calls, "merged:>="+time.Now().Add(-14*24*time.Hour).UTC().Format(time.DateOnly)) || strings.Contains(calls, "--limit 20") {
		t.Errorf("the merged PRs are not chosen by merge date:\n%s", calls)
	}
}

// --outcomes reads the PRs merged in its two 30-day windows by merge date: a
// PR merged 40 days ago, opened before 500 newer ones, counts in the 30
// before, though gh lists by creation and the fake keeps the first --limit
// of them (sdlc-ty5p).
func TestScenarioOutcomesReadsWindowsByMergeDate(t *testing.T) {
	w := newWorld(t)
	at := func(days int) string { return time.Now().AddDate(0, 0, -days).UTC().Format(time.RFC3339) }
	prs := make([]string, 0, 501)
	for i := range 500 {
		prs = append(prs, fmt.Sprintf(`{"number":%d,"title":"feat: n","baseRefName":"main","body":"","mergedAt":%q}`, 1000-i, at(1)))
	}
	prs = append(prs, `{"number":100,"title":"feat: old","baseRefName":"main","body":"","mergedAt":"`+at(40)+`"}`)
	w.write("gh/pr-list-merged", "["+strings.Join(prs, ",")+"]")
	out, err := w.sdlc("", "--outcomes")
	if err != nil || !strings.Contains(out, "0 of 500 PRs reworked in the last 30 days; 0 of 1 in the 30 before") {
		t.Errorf("want 500 PRs in the last 30 days and #100 in the 30 before: %v\n%s", err, out)
	}
	day := func(d int) string { return time.Now().AddDate(0, 0, -d).UTC().Format(time.DateOnly) }
	for _, q := range []string{"--search merged:>=" + day(30) + " ", "--search merged:" + day(60) + ".." + day(30) + " "} {
		if !strings.Contains(w.calls(), q) {
			t.Errorf("no search %q:\n%s", q, w.calls())
		}
	}
	// a window that fills GitHub's 1000 a search says it may be cut
	for i := range 500 {
		prs = append(prs, fmt.Sprintf(`{"number":%d,"title":"feat: n","baseRefName":"main","body":"","mergedAt":%q}`, 2000-i, at(1)))
	}
	w.write("gh/pr-list-merged", "["+strings.Join(prs, ",")+"]")
	if out, err := w.sdlc("", "--outcomes"); err != nil || !strings.Contains(out, "stop at GitHub's 1000 a search") {
		t.Errorf("a full window is not named: %v\n%s", err, out)
	}
}

// A sweep builds in a worktree of its own and leaves the main checkout on
// main, and it passes over a bead another sweep has claimed, whose second
// claim bd refuses, but takes up one a sweep that has ended still claims
// (sdlc-i5kk.1). The held bead is outside the epic, as it would keep the
// epic's other beads waiting (sdlc-i5kk.2).
func TestScenarioSweepBuildsInWorktree(t *testing.T) {
	w := newWorld(t)
	epic, other := w.epic()
	held := w.bd("create", "Held", "--silent")
	left := w.bd("create", "Left", "--parent", epic, "--silent")
	w.must(w.work, "env", "BEADS_ACTOR=sweep-1", "bd", "update", held, "--claim")
	w.must(w.work, "env", "BEADS_ACTOR=sweep-999999", "bd", "update", left, "--claim") // a sweep that has ended
	if out, err := w.run(w.work, "", "env", "BEADS_ACTOR=sweep-2", "bd", "update", held, "--claim"); err == nil {
		t.Fatalf("a second actor claimed %s: %s", held, out)
	}
	w.script("claude", noPlugins+`sed -n 's/^Build bead \([^ ]*\).*/\1/p' >> "$WORLD/built"
git switch -q -c built
git -C "$WORLD/work" branch --show-current > "$WORLD/head"`)
	if got, err := w.sdlc("", "sweep"); err != nil {
		t.Fatalf("the sweep failed: %v\n%s", err, got)
	}
	if b, _ := os.ReadFile(w.dir + "/built"); string(b) != left+"\n"+other+"\n" {
		t.Errorf("the sweep built %q, want %s and %s", b, left, other)
	}
	if got := w.bd("show", other, "--json"); !strings.Contains(got, `"assignee": "sweep-`) {
		t.Errorf("the sweep did not claim %s before it built it:\n%s", other, got)
	}
	if h, _ := os.ReadFile(w.dir + "/head"); string(h) != "main\n" {
		t.Errorf("the main checkout was on %q while the builder ran, want main", h)
	}
	if h := w.git("branch", "--show-current"); h != "main" {
		t.Errorf("the main checkout is on %q, want main", h)
	}
}

// sdlc start takes up a bead a sweep that has ended still claims
// (sdlc-i5kk.1).
func TestScenarioStartTakesEndedSweepsBead(t *testing.T) {
	w := newWorld(t)
	id := w.bd("create", "Left", "--silent")
	w.must(w.work, "env", "BEADS_ACTOR=sweep-999999", "bd", "update", id, "--claim")
	if got, err := w.sdlc("", "start", id); err != nil {
		t.Fatalf("start refused an ended sweep's bead: %v\n%s", err, got)
	}
}

// When gh cannot list the merged PRs, the report says so and closes no
// bead (sdlc-8okz.7).
func TestScenarioMergedUnavailable(t *testing.T) {
	w := newWorld(t)
	loose := w.bd("create", "Loose", "--silent")
	w.write("gh/pr-list-merged", `[{"number":134,"title":"fix: x","baseRefName":"main","body":"Closes: `+loose+`\n"}]`)
	w.write("gh/merged-fails", "")
	if got, _ := w.sdlc(""); !strings.Contains(got, "merged PRs unavailable, so a bead they closed may still show open: HTTP 502") || strings.Contains(got, "closed "+loose) {
		t.Errorf("the report does not give the note, or closes %s:\n%s", loose, got)
	}
	if s := w.bd("show", loose, "--json"); strings.Contains(s, `"closed"`) {
		t.Errorf("%s closed, though gh could not list the merged PRs:\n%s", loose, s)
	}
}

// A finding on a merged PR that no one answered, because it came after the
// merge or dk merged first, shows in the banner while the PR is under 14
// days merged, on any page of the search; one with a reply or a resolution
// does not (sdlc-51z). It shows even when the open PRs cannot be read.
func TestScenarioMergedFindingUnanswered(t *testing.T) {
	at := func(days int) time.Time { return time.Now().Add(-time.Duration(days) * 24 * time.Hour).UTC() }
	finding := func(path string, resolved bool, by ...string) string {
		c := make([]string, 0, len(by))
		for _, b := range by {
			c = append(c, `{"author":{"login":"`+b+`"}}`)
		}
		return fmt.Sprintf(`{"isResolved":%t,"path":%q,"comments":{"nodes":[%s]}}`, resolved, path, strings.Join(c, ","))
	}
	merged := func(n, days int, threads ...string) string {
		return fmt.Sprintf(`{"number":%d,"mergedAt":%q,"reviewThreads":{"nodes":[%s]}}`, n, at(days).Format(time.RFC3339), strings.Join(threads, ","))
	}
	page := func(prs ...string) string {
		return `{"data":{"search":{"nodes":[` + strings.Join(prs, ",") + `]}}}`
	}
	pages := `[` + page(
		merged(160, 2, finding("cmd/c.go", false, "cubic", "a"), finding("cmd/d.go", true, "cubic")),
		merged(120, 15, finding("cmd/e.go", false, "cubic")),
	) + `,` + page(
		merged(159, 1, finding("cmd/a.go", false, "cubic"), finding("cmd/b.go", false, "cubic")),
	) + `]`
	w := newWorld(t)
	w.write("gh/merged-threads", pages)
	w.write("gh/pr-list-open", `not json`)
	got, _ := w.sdlc("")
	if !strings.Contains(got, "GitHub unavailable") {
		t.Errorf("the open PRs fail, but the banner does not say so:\n%s", got)
	}
	if want := "! #159 merged with a finding unanswered on cmd/a.go: /sdlc:findings 159"; strings.Count(got, want) != 1 {
		t.Errorf("the banner does not name #159's finding once, as %q:\n%s", want, got)
	}
	for _, n := range []string{"#160", "#120"} {
		if strings.Contains(got, n) {
			t.Errorf("%s has no finding to answer within 14 days, but the banner names it:\n%s", n, got)
		}
	}
	if want := "--paginate --slurp -F q=repo:{owner}/{repo} is:pr is:merged merged:>=" + at(14).Format(time.DateOnly); !strings.Contains(w.calls(), want) {
		t.Errorf("the search does not page through the PRs merged within 14 days, with %q:\n%s", want, w.calls())
	}
}

// Only merged work is installed (sdlc-b3l): ship deploys nothing, and bumps
// the version of a plugin its branch changes, once; after a merge, however
// it was made, the report updates the plugin; one dk disabled stays disabled.
func TestScenarioPluginsGoLiveOnMerge(t *testing.T) {
	w := newWorld(t)
	w.write("market/.claude-plugin/marketplace.json", `{"plugins":[{"name":"p","source":"./p"}]}`)
	w.write("market/p/.claude-plugin/plugin.json", `{"name":"p","version":"1.0.1"}`)
	w.write("installed", "1.0.0")
	w.script("claude", `echo "$*" >> "$WORLD/claude.log"
case "$*" in
  "plugin marketplace list --json") echo '[{"name":"m","installLocation":"'"$WORLD"'/market"}]';;
  "plugin list --json") echo '[{"id":"p@m","version":"'"$(cat "$WORLD/installed")"'","installPath":"'"$WORLD"'","enabled":false}]';;
  "plugin update p@m") cp "$WORLD/market/p/.claude-plugin/plugin.json" "$WORLD/x" && echo 1.0.1 > "$WORLD/installed";;
esac`)
	if got, _ := w.sdlc(""); !strings.Contains(got, "updated p@m to 1.0.1: it stays disabled in settings") {
		t.Fatalf("a merged version was not installed, or the report does not say it stays disabled:\n%s", got)
	}
	log, _ := os.ReadFile(w.dir + "/claude.log")
	if !strings.Contains(string(log), "plugin update p@m\n") { // market is not a clone: claude refreshes it
		t.Errorf("claude never ran %q; ran:\n%s", "plugin update p@m", log)
	}
	if strings.Contains(string(log), "plugin enable") {
		t.Errorf("p@m is disabled in settings, but the report enabled it:\n%s", log)
	}
	if got, _ := w.sdlc(""); strings.Contains(got, "updated") {
		t.Errorf("the install is current, but the report updated it again:\n%s", got)
	}

	w.write("work/.claude-plugin/plugin.json", `{"name":"q","version":"0.2.9"}`)
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "plugin")
	w.git("push", "-q", "origin", "main")
	w.git("switch", "-q", "-c", "try")
	w.write("work/skills/s.md", "two\n")
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "two")
	const shape = "Ship checks the title.\n\nMeets R1.\n\n- [x] x\n"
	w.write("gh/pr-view-try", strings.Replace(pull(9, ""), "{", `{"headRefOid":"@HEAD@",`, 1)) // GitHub shows each head ship pushes
	for range 2 {
		if _, err := w.sdlc(shape, "ship", "--closes", "none", "--title", "feat: two"); err != nil {
			t.Fatal(err)
		}
	}
	if got := w.git("show", "origin/try:.claude-plugin/plugin.json"); !strings.Contains(got, `"0.2.10"`) {
		t.Errorf("ship did not bump the version once:\n%s", got)
	}
	// cc-plugins' commit check takes these types, and no others.
	if got := w.git("log", "-1", "--format=%s", "origin/try"); !regexp.MustCompile(`^(feat|fix|docs|chore|refactor|test|perf|ci)!?: .`).MatchString(got) {
		t.Errorf("the bump commit's subject fails cc-plugins' commit check: %s", got)
	}
}

// GitHub refuses a merge asked for just after its gate was written, with
// its --admin words: sdlc merge asks again, and merges when GitHub allows
// it; a third refusal stops it, and it never passes --admin.
func TestScenarioMergeAsksAgain(t *testing.T) {
	wait := mergeWait
	mergeWait = 0
	t.Cleanup(func() { mergeWait = wait })
	w := newWorld(t)
	w.epic()
	w.branch()
	w.write("gh/pr-view-7", pull(7, ""))
	w.git("push", "-q", "origin", "feat:main")
	w.write("gh/merge-refused", "1\n2\n3\n")
	if got, err := w.sdlc("", "merge", "7"); err == nil || !strings.Contains(got, "--admin") {
		t.Errorf("three refusals did not stop the merge: %v\n%s", err, got)
	}
	if n := strings.Count(w.calls(), "pr merge 7"); n != 3 {
		t.Errorf("gh was asked to merge %d times, want 3", n)
	}
	w.write("gh/merge-refused", "1\n2\n")
	if got, err := w.sdlc("", "merge", "7"); err != nil || !strings.HasPrefix(got, "merged #7 feat: x\n") {
		t.Errorf("a merge refused twice was not asked for a third time: %v\n%s", err, got)
	}
	if strings.Contains(w.calls(), "pr merge 7 --admin") || strings.Contains(w.calls(), " --admin") {
		t.Errorf("gh was passed --admin:\n%s", w.calls())
	}
}

// The bead is claimed by a sweep, not this session: bd refuses a plain close
// of a bead another actor holds, and a merged PR is the fact (sdlc-4ojl).
func TestScenarioMerge(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	w.must(w.work, "env", "BEADS_ACTOR=sweep-1", "bd", "update", bead, "--claim")
	w.branch()
	w.write("gh/pr-view-7", pull(7, "What.\n\nCloses: "+bead+"\n"))
	w.git("push", "-q", "origin", "feat:main") // GitHub squashes the PR into main
	if got, err := w.sdlc("", "merge", "7"); err != nil || got != "merged #7 feat: x\nclosed "+bead+"\nmain is fast-forwarded\nthe PR is merged: stop each monitor and background task you started for it, then report once" {
		t.Fatalf("got %v\n%s", err, got)
	}
	if !strings.Contains(w.calls(), "pr merge 7 --squash") {
		t.Errorf("gh was not asked to squash-merge; calls:\n%s", w.calls())
	}
	if w.git("rev-parse", "main") != w.git("rev-parse", "origin/main") {
		t.Error("local main did not move to origin/main")
	}
	if got := w.bd("show", bead, "--json"); !strings.Contains(got, `"status": "closed"`) {
		t.Errorf("the bead is still open: %s", got)
	}
}

// sdlc merge runs no replay, so it lands a PR whose bead names one only
// once a reading at its head met the criteria. Until then the banner names
// the sweep's replay, not the merge, or after a missed reading a fix to
// push, as the sweep does not replay the same head again (sdlc-e5w7).
func TestScenarioMergeWaitsForReplay(t *testing.T) {
	for name, tt := range map[string]struct {
		comment, next, refusal string
		replay                 string // the Replay line, else "Replay: `exit 0`"
	}{
		"no reading is refused":       {"", "ship · #7's replay of @B@ has no reading  →  replay #7: sdlc sweep -t 0", "the replay of @B@ has not met its criteria at its head: sdlc sweep runs it", ""},
		"a missed reading is refused": {"Replay of @B@ at @SHA@: missed its criteria", "build · #7's replay of @B@ missed its criteria  →  fix #7 so the replay of @B@ meets its criteria, and push", "the replay of @B@ missed its criteria at its head: the sweep replays it after a push", ""},
		"a met reading merges":        {"Replay of @B@ at @SHA@: met its criteria", "ship · #7 is green, no review pending  →  merge #7: sdlc merge 7", "", ""},
		// no sweep runs prose, so the banner names the bead's fix, not a sweep (sdlc-nk2y)
		"a Replay in prose names its fix": {"", "build · #7's bead @B@ names its replay in prose  →  put the command on @B@'s Replay line in backticks with bd update @B@", "the Replay line of @B@ names no command in backticks, so no sweep can run it", "Replay: the command exits 0 when the cut holds"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			_, bead := w.epic()
			if tt.replay == "" {
				tt.replay = "Replay: `exit 0`"
			}
			w.bd("update", bead, "--acceptance", tt.replay)
			w.branch()
			sha := w.git("rev-parse", "feat")
			sub := strings.NewReplacer("@B@", bead, "@SHA@", sha[:7])
			view := strings.Replace(pull(7, "What.\n\nCloses: "+bead+"\n"), `"number":7,`, fmt.Sprintf(`"number":7,"headRefOid":%q,"comments":[{"body":%q}],`, sha, sub.Replace(tt.comment)), 1)
			w.write("gh/pr-view-7", view)
			w.write("gh/pr-list-open", "["+view+"]")
			banner, _ := w.sdlc("")
			if want := sub.Replace(tt.next); !strings.Contains(banner, "▶ "+want) {
				t.Errorf("want the banner's Next %q; got\n%s", want, banner)
			}
			got, err := w.sdlc("", "merge", "7")
			want := tt.refusal == ""
			if merged := strings.Contains(w.calls(), "pr merge 7"); merged != want || (err == nil) != want {
				t.Fatalf("want merged %v; got %v\n%s", want, err, got)
			}
			if !want && !strings.Contains(got, sub.Replace(tt.refusal)) {
				t.Errorf("the refusal does not name the replay:\n%s", got)
			}
		})
	}
}

// A PR here can close a bead held in the repo beside this one (sdlc-qzd0).
// When that bead names a replay, the banner reads it as merge does, and
// names the replay, not a merge that merge refuses; such a bead with no
// replay does not stop the merge (sdlc-e5w7).
func TestScenarioReplayOfAnotherRepoBead(t *testing.T) {
	w := newWorld(t)
	other := w.dir + "/other"
	w.must(w.dir, "git", "init", "-q", other)
	w.must(other, "bd", "init", "--quiet", "--setup-exclude", "--non-interactive")
	bead := strings.TrimSpace(w.must(other, "bd", "create", "x", "--acceptance", "Replay: `exit 0`", "--silent"))
	w.branch()
	view := strings.Replace(pull(7, "What.\n\nCloses: "+bead+"\n"), `"number":7,`, fmt.Sprintf(`"number":7,"headRefOid":%q,`, w.git("rev-parse", "feat")), 1)
	w.write("gh/pr-view-7", view)
	w.write("gh/pr-list-open", "["+view+"]")
	if banner, _ := w.sdlc(""); !strings.Contains(banner, "  →  replay #7: sdlc sweep -t 0") {
		t.Errorf("want the banner to name the replay of %s; got\n%s", bead, banner)
	}
	if got, err := w.sdlc("", "merge", "7"); err == nil || !strings.Contains(got, "the replay of "+bead+" has not met its criteria at its head") {
		t.Errorf("merge did not refuse the replay of %s: %v\n%s", bead, err, got)
	}
	// such a bead with no replay is read there too, and its PR merges
	plain := strings.TrimSpace(w.must(other, "bd", "create", "y", "--silent"))
	w.write("gh/pr-view-7", strings.Replace(view, bead, plain, 1))
	if got, err := w.sdlc("", "merge", "7"); err != nil || !strings.Contains(w.calls(), "pr merge 7") {
		t.Errorf("merge refused a PR whose bead %s, held beside this repo, names no replay: %v\n%s", plain, err, got)
	}
}

// A bead's PR can live in another of dk's repos: a sweep's builder ships a
// bead of this repo as a PR in plugins. The sweep's line names that PR, and
// neither the next sweep nor the banner builds the bead again. Merged from
// the plugins checkout, the PR closes the bead in the repo beside it that
// holds it; merged on GitHub, this repo's report closes it. Either way the
// close reason names the merge (sdlc-qzd0). The fake's search answers
// as GitHub's does; no test reaches GitHub, which needs dk's token, so the
// query was checked by hand against it.
func TestScenarioBeadPRInAnotherRepo(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	foreign := `[{"data":{"search":{"nodes":[{"number":12,"title":"fix: x","url":"https://github.com/o/plugins/pull/12","headRefName":"fix","baseRefName":"main","body":"Did it.\n\nCloses: ` + bead + `\n"}]}}}]`
	w.write("foreign", foreign)
	w.script("claude", noPlugins+"cat > /dev/null\ncp \"$WORLD/foreign\" \"$WORLD/gh/elsewhere\"\n")
	got, err := w.sdlc("", "sweep")
	if err != nil || !strings.Contains(got, bead+" Build it: opus: shipped as plugins#12") {
		t.Fatalf("the sweep does not name the PR in the other repo: %v\n%s", err, got)
	}
	w.script("claude", noPlugins+"touch \"$WORLD/built\"\n")
	if got, _ := w.sdlc("", "sweep"); !strings.HasSuffix(got, "no bead left to build") || exists(w.dir+"/built") {
		t.Errorf("the next sweep built a bead whose PR is open in another repo:\n%s", got)
	}
	if got, err := w.start(); err != nil || !strings.Contains(got, "1 in review · 0 to build") || !strings.Contains(strings.Join(strings.Fields(got), " "), "wait for plugins#12: fix: x") { // the ▶ line wraps under its facts
		t.Errorf("the banner would build a bead whose PR is open in another repo: %v\n%s", err, got)
	}

	// merged from a checkout of plugins, the PR closes the bead in this repo
	plugins := w.dir + "/plugins"
	w.must(w.dir, "git", "init", "-q", "--bare", "plugins.git")
	w.must(w.dir, "git", "clone", "-q", w.dir+"/plugins.git", plugins)
	w.must(plugins, "git", "commit", "-q", "--allow-empty", "-m", "one")
	w.must(plugins, "git", "push", "-q", "origin", "main")
	w.write("gh/pr-view-12", strings.Replace(pull(12, "Did it.\n\nCloses: "+bead+"\n"), `"number":12,`, `"number":12,"url":"https://github.com/o/plugins/pull/12",`, 1))
	if got, err := w.run(plugins, "", sdlcBin, "merge", "12"); err != nil || !strings.Contains(got, "closed "+bead+"\n") {
		t.Fatalf("merge did not close the bead in its own repo: %v\n%s", err, got)
	}
	if got := w.bd("show", bead, "--json"); !strings.Contains(got, `"status": "closed"`) || !strings.Contains(got, "Merged as plugins#12: feat: x") {
		t.Errorf("the bead is open, or its close reason does not name the merge: %s", got)
	}

	// merged on GitHub, the PR leaves the open search and this repo's report closes the bead
	// the reopen only resets the fixture: this merge comes after it, so the
	// bead is not one reopened for another round
	w.bd("reopen", bead)
	w.write("gh/elsewhere", `[]`)
	w.write("gh/elsewhere-merged", strings.Replace(foreign, `"number":12,`, `"number":12,"mergedAt":"`+time.Now().Add(time.Second).UTC().Format(time.RFC3339)+`",`, 1))
	if got, _ := w.sdlc(""); !strings.Contains(got, "closed "+bead+": plugins#12 merged") {
		t.Errorf("the report did not close the bead of a PR merged in another repo:\n%s", got)
	}
	// a search that fails is named, as the banner may then offer a bead in review elsewhere
	w.write("gh/elsewhere", "HTTP 502")
	if got, err := w.start(); err != nil || !strings.Contains(got, "PRs in other repos unavailable") {
		t.Errorf("the banner does not say the other repos' PRs went unread: %v\n%s", err, got)
	}
	if got := w.bd("show", bead, "--json"); !strings.Contains(got, `"status": "closed"`) || !strings.Contains(got, "Merged as plugins#12: fix: x") {
		t.Errorf("the bead is open, or its close reason does not name the merge: %s", got)
	}
}

// Run from a worktree while main is checked out in the main checkout, merge
// moves main there, tree and all; git refuses to fetch into it.
func TestScenarioMergeFromWorktree(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	w.branch()
	w.git("worktree", "add", "-q", w.dir+"/wt", "feat")
	w.write("gh/pr-view-7", pull(7, "What.\n\nCloses: "+bead+"\n"))
	w.git("push", "-q", "origin", "feat:main")
	if got, err := w.run(w.dir+"/wt", "", sdlcBin, "merge", "7"); err != nil || !strings.Contains(got, "main is fast-forwarded\n") {
		t.Fatalf("got %v\n%s", err, got)
	}
	if w.git("rev-parse", "main") != w.git("rev-parse", "origin/main") || w.git("status", "--porcelain") != "" {
		t.Error("main and its tree did not move to origin/main")
	}
}

// A PR merged outside sdlc is not merged again: merge says so, closes its
// beads and fast-forwards main. A closed PR that never merged is refused.
func TestScenarioMergeAlreadyMerged(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	w.branch()
	w.git("push", "-q", "origin", "feat:main") // someone else squashed it into main
	w.write("gh/pr-view-7", strings.Replace(pull(7, "What.\n\nCloses: "+bead+"\n"), "{", `{"state":"MERGED",`, 1))
	if got, err := w.sdlc("", "merge", "7"); err != nil || got != "#7 was already merged\nclosed "+bead+"\nmain is fast-forwarded\nthe PR is merged: stop each monitor and background task you started for it, then report once" {
		t.Fatalf("got %v\n%s", err, got)
	}
	if strings.Contains(w.calls(), "pr merge") {
		t.Errorf("gh was asked to merge a merged PR; calls:\n%s", w.calls())
	}
	if w.git("rev-parse", "main") != w.git("rev-parse", "origin/main") {
		t.Error("local main did not move to origin/main")
	}
	if got := w.bd("show", bead, "--json"); !strings.Contains(got, `"status": "closed"`) {
		t.Errorf("the bead is still open: %s", got)
	}
	w.write("gh/pr-view-8", strings.Replace(pull(8, ""), "{", `{"state":"CLOSED",`, 1))
	if got, err := w.sdlc("", "merge", "8"); err == nil || !strings.Contains(got, "#8 not merged: it is closed") {
		t.Fatalf("a closed PR was not refused: %v\n%s", err, got)
	}
}

// A PR merged on GitHub whose rating called for a bot, with no bot review,
// gets the note from the next report, once; one a bot reviewed gets none,
// nor does one merged into a branch other than main (sdlc-b9um.3). merge
// finding it already merged, and noted, does not note it again.
func TestScenarioReportNotesMergeWithNoBot(t *testing.T) {
	const merged = `{"number":%d,"title":"feat: x","baseRefName":"main","headRefOid":"abc","statusCheckRollup":[{"context":"sdlc/review","state":"SUCCESS"}],"files":[{"path":"cmd/x.go","additions":10}],"body":"Closes: %s\n",%s}`
	w := newWorld(t)
	_, bead := w.epic()
	other := w.bd("create", "Other", "--silent")
	stacked := w.bd("create", "Stacked", "--silent")
	w.write("gh/rating", "medium: it changes 10 lines of code\n")
	w.write("gh/pr-list-merged", "["+fmt.Sprintf(merged, 7, bead, `"reviews":[]`)+","+fmt.Sprintf(merged, 8, other, `"reviews":[{"author":{"login":"cubic-dev-ai"}}]`)+","+
		strings.Replace(fmt.Sprintf(merged, 9, stacked, `"reviews":[]`), `"main"`, `"sdlc-4wx-a"`, 1)+"]")
	for range 2 {
		if _, err := w.sdlc(""); err != nil {
			t.Fatal(err)
		}
	}
	if c := w.calls(); strings.Count(c, "pr comment") != 1 || !strings.Contains(c, "pr comment 7 --body Merged with no bot review\n") {
		t.Errorf("want one note, on #7; calls:\n%s", c)
	}
	w.write("gh/pr-view-7", `{"state":"MERGED",`+strings.TrimPrefix(fmt.Sprintf(merged, 7, bead, `"comments":[{"body":"Merged with no bot review"}]`), "{"))
	if _, err := w.sdlc("", "merge", "7"); err != nil {
		t.Fatal(err)
	}
	if c := w.calls(); strings.Count(c, "pr comment") != 1 {
		t.Errorf("merge noted a PR already noted; calls:\n%s", c)
	}
}

// A note that does not post leaves the PR's bead open, so the next report
// posts it and then closes the bead (sdlc-4wx.13). A PR merged into a branch
// other than main is tried for no note (sdlc-b9um.3).
func TestScenarioReportRetriesNoteThatFailed(t *testing.T) {
	const merged = `{"number":%d,"title":"feat: x","baseRefName":"%s","headRefOid":"abc","statusCheckRollup":[{"context":"sdlc/review","state":"SUCCESS"}],"files":[{"path":"cmd/x.go","additions":10}],"body":"Closes: %s\n","reviews":[%s]}`
	w := newWorld(t)
	_, bead := w.epic()
	other := w.bd("create", "Other", "--silent")
	w.write("gh/rating", "medium: it changes 10 lines of code\n")
	w.write("gh/pr-list-merged", "["+fmt.Sprintf(merged, 7, "main", bead, "")+","+fmt.Sprintf(merged, 10, "main", other, `{"author":{"login":"cubic-dev-ai"}}`)+","+fmt.Sprintf(merged, 9, "sdlc-4wx-a", other, "")+"]")
	w.write("gh/comment-fails", "")
	got, _ := w.sdlc("")
	if strings.Contains(got, "#9") {
		t.Errorf("the report names #9, merged into a branch:\n%s", got)
	}
	for _, want := range []string{"#7 merged, but its comment that no bot reviewed it is not posted", "closed " + other + ": #10 merged"} {
		if !strings.Contains(got, want) {
			t.Fatalf("want %q in\n%s", want, got)
		}
	}
	if s := w.bd("show", bead, "--json"); strings.Contains(s, `"closed"`) {
		t.Fatalf("%s closed with its note unposted", bead)
	}
	must(t, os.Remove(w.dir+"/gh/comment-fails"))
	if got, _ := w.sdlc(""); !strings.Contains(got, "closed "+bead+": #7 merged") {
		t.Fatalf("got\n%s", got)
	}
	if c := w.calls(); strings.Count(c, "pr comment 7 --body Merged with no bot review\n") != 2 || strings.Contains(c, "pr comment 9") {
		t.Errorf("want #7's note tried twice and #9's never; calls:\n%s", c)
	}
}

// A merged PR whose rating cannot be read gets no note, which would read
// the missing rating as a call for a bot; the next report tries again.
func TestScenarioReportSkipsNoteWhenRatingFails(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	w.write("gh/pr-list-merged", `[{"number":9,"title":"feat: x","baseRefName":"main","headRefOid":"abc","statusCheckRollup":[{"context":"sdlc/review","state":"SUCCESS"}],"files":[{"path":"cmd/x.go","additions":10}],"body":"Closes: `+bead+`\n","reviews":[]}]`)
	w.write("gh/rating-fails", "")
	got, _ := w.sdlc("")
	if !strings.Contains(got, "#9 merged, but its rating is not read") || strings.Contains(w.calls(), "pr comment 9") || strings.Contains(got, "closed "+bead) {
		t.Fatalf("got\n%s\ncalls:\n%s", got, w.calls())
	}
}

// A PR that falls behind main after its CI ran green is brought up to main,
// and merged once the CI on its new head passes; a failing CI or an update
// that conflicts stops it, named (sdlc-0kq1). GitHub moves the head only
// after gh pr update-branch returns: the first read after it still shows
// the old head, abc, and merge waits for the new one, h7, before it watches
// the checks.
func TestScenarioMergeBehind(t *testing.T) {
	updated := strings.Replace(pull(7, ""), `"number":7`, `"number":7,"headRefOid":"h7"`, 1)
	noCI := strings.Replace(updated, green, `[{"context":"sdlc/review","state":"SUCCESS"}]`, 1)
	for name, tt := range map[string]struct {
		updated, reopened, fails string
		want                     string
	}{
		"passes": {updated: updated, want: "#7 is 3 commits behind main: bringing it up to main and waiting for its CI\nmerged #7 feat: x"},
		// GitHub started no CI on the new head until the PR was reopened (sdlc-x8n7)
		"no CI starts": {updated: noCI, reopened: updated, want: "#7: no CI started on its new head: closed and reopened it to start it\nmerged #7 feat: x"},
		"reopen fails": {updated: noCI, reopened: updated, fails: "reopen-fails", want: "#7 not merged: brought up to main, but no CI started on its new head: closed, but not reopened, so dk must reopen it: gh pr reopen 7"},
		"CI fails":     {updated: strings.Replace(updated, "SUCCESS", "FAILURE", 1), want: "#7 not merged: CI is failing: gh pr checks 7"},
		"conflicts":    {fails: "update-fails", want: "#7 not merged: not brought up to main: gh pr update-branch 7: exit status 1: merge conflict between base and head"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.epic()
			w.branch()
			w.write("gh/pr-view-7", strings.Replace(pull(7, ""), `"number":7`, `"number":7,"headRefOid":"abc"`, 1))
			w.write("gh/behind", "3\n")
			if tt.updated != "" {
				w.write("gh/pr-view-7.updated", tt.updated)
			}
			if tt.reopened != "" {
				w.write("gh/pr-view-7.reopened", tt.reopened)
			}
			if tt.fails != "" {
				w.write("gh/"+tt.fails, "")
			}
			w.env = append(w.env, "SDLC_CHECKS_WAIT=1s")
			got, err := w.sdlc("", "merge", "7")
			passes := name == "passes" || name == "no CI starts"
			if !strings.Contains(got, tt.want) || (err == nil) != passes {
				t.Fatalf("got %v\n%s\nwant %q", err, got, tt.want)
			}
			c := w.calls()
			if !strings.Contains(c, "/compare/main...abc") || !strings.Contains(c, "pr update-branch 7") {
				t.Errorf("merge did not compare the head with main and bring it up; calls:\n%s", c)
			}
			if merged := strings.Contains(c, "pr merge 7"); merged != passes {
				t.Errorf("merged %v; calls:\n%s", merged, c)
			}
			if _, after, _ := strings.Cut(c, "pr update-branch 7"); passes && !strings.Contains(after, "pr checks 7 --json") {
				t.Errorf("merge did not watch the new head's checks; calls:\n%s", c)
			}
			if reopened := strings.Contains(c, "pr close 7\npr reopen 7"); reopened != (tt.reopened != "") {
				t.Errorf("closed and reopened %v; calls:\n%s", reopened, c)
			}
			if tries := strings.Count(c, "pr reopen 7"); tt.fails == "reopen-fails" && tries != reopenTries {
				t.Errorf("asked to reopen %d times, want %d; calls:\n%s", tries, reopenTries, c)
			}
		})
	}
}

// The rating is on the PR's head commit: merge follows the one it finds
// there, and a head with none is rated and the rating written.
func TestScenarioRating(t *testing.T) {
	for _, snipe := range []bool{true, false} {
		t.Run(fmt.Sprintf("snipe on PATH %v", snipe), func(t *testing.T) { scenarioRating(t, snipe) })
	}
}

// scenarioRating is TestScenarioRating with snipe on PATH or not: rating
// never runs it, so a PR is rated and merged the same either way.
func scenarioRating(t *testing.T, snipe bool) {
	t.Helper()
	const rated = `{"number":7,"title":"feat: x","headRefName":"feat","headRefOid":"abc","statusCheckRollup":[{"status":"COMPLETED","conclusion":"SUCCESS"},{"context":"sdlc/review","state":"SUCCESS"}],"files":[{"path":"cmd/x.go","additions":10}],"body":""}`
	w := newWorld(t)
	if snipe {
		w.script("snipe", `echo "$*" >> "$WORLD/snipe-calls"; [ "$1" = risk ] && echo '{"results":[{"score":0.9,"degraded":false}]}'
exit 0`)
	} else {
		w.without("snipe")
	}
	w.epic()
	w.branch()
	w.write("gh/pr-view-7", rated)
	w.write("gh/rating", "medium: it changes 10 lines of code\n")
	if got, err := w.sdlc("", "merge", "7"); err == nil || !strings.Contains(got, "ask copilot to review #7") || strings.Contains(w.calls(), "pr merge") {
		t.Fatalf("a PR rated medium on its head merged, or the refusal is wrong: %v\n%s", err, got)
	}
	if c := w.calls(); !strings.Contains(c, "api repos/{owner}/{repo}/commits/abc/statuses") || strings.Contains(c, "context=sdlc/review") {
		t.Errorf("the rating was not read from the head commit, or it was written again; calls:\n%s", c)
	}
	w.write("gh/pr-view-7", strings.Replace(rated, `,{"context":"sdlc/review","state":"SUCCESS"}`, "", 1)) // a new push: the head has no rating
	w.git("push", "-q", "origin", "feat:main")
	if got, err := w.sdlc("", "merge", "7"); err != nil || !strings.Contains(got, "merged #7") {
		t.Fatalf("got %v\n%s", err, got)
	}
	if want := "api repos/{owner}/{repo}/statuses/abc -f state=success -f context=sdlc/review -f description=none: it changes 10 lines of code"; !strings.Contains(w.calls(), want) {
		t.Errorf("the new head was not rated on the PR; want %q in calls:\n%s", want, w.calls())
	}
	if _, err := os.Stat(w.dir + "/snipe-calls"); err == nil {
		t.Error("rating ran snipe")
	}
}

func TestScenarioShip(t *testing.T) {
	const shape = "Ship checks the title.\n\nMeets R1.\n\n- [x] ship refuses a bad title. `TestShip`\n"
	w := newWorld(t)
	_, bead := w.epic()
	w.bd("update", bead, "--acceptance", "ship refuses a bad title.")
	w.git("switch", "-q", "-c", bead+"-ship")
	view := func() {
		w.write("gh/pr-view-"+bead+"-ship", strings.Replace(strings.Replace(pullMedium(9, ""), `"headRefName":"feat"`, `"headRefName":"`+bead+`-ship"`, 1), "{", `{"headRefOid":"`+w.git("rev-parse", "HEAD")+`",`, 1))
	}
	view()
	got, err := w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship opens PRs")
	if err != nil || !strings.Contains(got, "https://github.com/o/r/pull/9\n") || !strings.Contains(got, "\nasked copilot: ") {
		t.Fatalf("got %v\n%s", err, got)
	}
	if c := w.calls(); !strings.Contains(c, "pr create --head "+bead+"-ship --title feat: ship opens PRs --body "+shape) || !strings.Contains(c, "\nCloses: "+bead) {
		t.Errorf("gh was not asked for the PR with its body and Closes line; calls:\n%s", c)
	}
	if w.must(w.dir, "git", "--git-dir=origin.git", "rev-parse", bead+"-ship") != w.git("rev-parse", "HEAD") {
		t.Error("the branch is not on origin at its head")
	}
	if want := "statuses/" + w.git("rev-parse", "HEAD") + " -f state=success -f context=sdlc/review -f description=medium: "; !strings.Contains(w.calls(), want) {
		t.Errorf("ship did not rate the PR it opened; want %q in calls:\n%s", want, w.calls())
	}
	// a second push, while GitHub goes on showing the old head and its files:
	// not rated, and ship says so
	w.write("gh/pr-list-open", `[{"number":9}]`)
	w.write("work/cmd/y.go", "package main\n")
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "more")
	if got, err := w.sdlc("", "ship", "--closes", bead, "--title", "feat: ship opens PRs"); err != nil || !strings.Contains(got, "to #9\n") || !strings.Contains(got, "\nnot rated: GitHub did not show its new head within 10s") || !strings.Contains(got, "\nnext: GitHub does not show the pushed head yet; run sdlc") {
		t.Fatalf("got %v\n%s", err, got)
	}
	if strings.Contains(w.calls(), "statuses/"+w.git("rev-parse", "HEAD")) {
		t.Errorf("ship rated the new head from the old head's files; calls:\n%s", w.calls())
	}
	// a third push, GitHub showing the old head at first: the new head is
	// rated before ship returns
	old := w.git("rev-parse", "HEAD")
	w.write("work/cmd/z.go", "package main\n")
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "more")
	w.write("gh/pr-view-"+bead+"-ship", strings.Replace(pullMedium(9, ""), "{", `{"headRefOid":"`+old+`",`, 1))
	w.write("gh/pr-view-"+bead+"-ship.next", strings.Replace(pullMedium(9, ""), "{", `{"headRefOid":"`+w.git("rev-parse", "HEAD")+`",`, 1))
	if got, err := w.sdlc("", "ship", "--closes", bead, "--title", "feat: ship opens PRs"); err != nil || strings.Contains(got, "not rated") || !strings.Contains(w.calls(), "statuses/"+w.git("rev-parse", "HEAD")) {
		t.Errorf("ship did not rate the new head once GitHub showed it: %v\n%s\ncalls:\n%s", err, got, w.calls())
	}
	if strings.Contains(w.calls(), "pr edit 9 --body") {
		t.Errorf("ship with no body edited the PR; calls:\n%s", w.calls())
	}
	// a body on stdin, with the PR open: checked, then it replaces the PR's
	if got, err := w.sdlc("## Goal\n", "ship", "--closes", bead, "--title", "feat: ship opens PRs"); err == nil || strings.Contains(w.calls(), "pr edit 9 --body") {
		t.Errorf("ship took a bad body for the open PR: %v\n%s", err, got)
	}
	second := strings.Replace(shape, "R1", "R2", 1)
	if got, err := w.sdlc(second, "ship", "--closes", bead, "--title", "feat: ship opens PRs"); err != nil || !strings.Contains(got, "replaced its body") || !strings.Contains(w.calls(), "pr edit 9 --body "+second) {
		t.Errorf("ship did not replace the open PR's body: %v\n%s\ncalls:\n%s", err, got, w.calls())
	}
}

// ship --commit commits what is staged with the file's message before it
// checks and pushes, and refuses, committing and pushing nothing, when
// nothing is staged or a tracked file has unstaged changes; without
// --commit, it refuses a staged change, which the push would not carry. After the push it gives the head's line, the files
// left uncommitted and the PR's next step as the report words it.
func TestScenarioShipCommits(t *testing.T) {
	const shape = "Ship commits.\n\nMeets R15.\n\n- [x] ship commits. `TestScenarioShipCommits`\n"
	w := newWorld(t)
	_, bead := w.epic()
	w.bd("update", bead, "--acceptance", "ship commits.")
	w.git("switch", "-q", "-c", bead+"-commit")
	msg := w.dir + "/msg"
	w.write("msg", "feat: ship commits\n\nThe body.\n")
	before := w.git("rev-parse", "HEAD")
	w.write("work/cmd/x.go", "package main\n")
	got, err := w.sdlc(shape, "ship", "--commit", msg, "--closes", bead, "--title", "feat: ship commits")
	if err == nil || !strings.Contains(got, "nothing is staged") || w.git("rev-parse", "HEAD") != before || strings.Contains(w.calls(), "pr create") {
		t.Fatalf("ship with nothing staged did not refuse cleanly: %v\n%s", err, got)
	}
	if rev, _ := w.run(w.dir, "", "git", "--git-dir=origin.git", "rev-parse", bead+"-commit"); !strings.Contains(rev, "fatal") {
		t.Error("ship with nothing staged pushed the branch")
	}
	w.git("add", "cmd/x.go")
	w.write("work/cmd/x.go", "package main // unstaged\n")
	got, err = w.sdlc(shape, "ship", "--commit", msg, "--closes", bead, "--title", "feat: ship commits")
	if err == nil || !strings.Contains(got, "unstaged changes") || w.git("rev-parse", "HEAD") != before {
		t.Fatalf("ship with a staged file changed again did not refuse cleanly: %v\n%s", err, got)
	}
	w.write("work/cmd/x.go", "package main\n")
	if got, err := w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship commits"); err == nil || !strings.Contains(got, "staged changes are not committed") {
		t.Fatalf("ship without --commit and a staged change did not refuse: %v\n%s", err, got)
	}
	w.write("work/left.txt", "x\n")
	w.write("gh/pr-view-"+bead+"-commit", strings.Replace(strings.Replace(pullMedium(9, ""), `"headRefName":"feat"`, `"headRefName":"`+bead+`-commit"`, 1), "{", `{"headRefOid":"@HEAD@",`, 1))
	got, err = w.sdlc(shape, "ship", "--commit", msg, "--closes", bead, "--title", "feat: ship commits")
	if err != nil || !strings.Contains(w.calls(), "pr create --head "+bead+"-commit") {
		t.Fatalf("got %v\n%s", err, got)
	}
	if n := w.git("rev-list", "--count", before+"..HEAD"); n != "1" || w.git("log", "-1", "--format=%B") != "feat: ship commits\n\nThe body." {
		t.Errorf("want one new commit with the file's message; %s commits, message %q", n, w.git("log", "-1", "--format=%B"))
	}
	if w.must(w.dir, "git", "--git-dir=origin.git", "rev-parse", bead+"-commit") != w.git("rev-parse", "HEAD") {
		t.Error("the commit is not on origin")
	}
	if want := "head: " + w.git("log", "--oneline", "-1") + "\nuncommitted:\n?? left.txt\n▶ test · #9 has no review  →  ask copilot to review #9"; !strings.Contains(got, want) {
		t.Errorf("want %q in\n%s", want, got)
	}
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

const (
	aReading = `[{"reads_as":"a second agent checks each change","unclear":"non-builder","notes":"rule 5: non-builder is made up"}]`
	titleOK  = `[{"verdict":"ok"}]`
	misleads = `[{"verdict":"misleads","reason":"it reads as a check, and the goal is a report"}]`
)

// sdlc title gives a title one cold read, under its parent epic's title and
// against --goal, and says so in the line the sweep counts: the first reader
// never sees the goal, the second never sees the title. A flag is advice, so
// a flagged title, a pass and a read that cannot run each say so and exit 0,
// with any style note. A title over 80 characters exits 1 with no model run.
func TestScenarioTitle(t *testing.T) {
	w := newWorld(t)
	epic, _ := w.epic()
	const goal = "sdlc prints a weekly report."
	const title = "a change is done once a non-builder verifies it"
	w.coldReader(aReading, misleads)
	got, err := w.sdlc("", "title", "--parent", epic, "--goal", goal, title)
	if err != nil || got != "cold read: $0.06, fable: flagged: it reads as a check, and the goal is a report\n  style note: rule 5: non-builder is made up" {
		t.Fatalf("flagged: %v\n%s", err, got)
	}
	if m, _ := os.ReadFile(w.dir + "/mnemd-show"); string(m) != "off\n" {
		t.Errorf("the cold reader ran with MNEMD_SHOW=%q, want off: mnemd shows it no nugs", m)
	}
	if p, _ := os.ReadFile(w.dir + "/reading-prompt"); !strings.Contains(string(p), "epic: Ship it | title: "+title) || !strings.Contains(string(p), "## Orwell's rules") || strings.Contains(string(p), goal) {
		t.Errorf("first prompt: %s", p)
	}
	second, _ := os.ReadFile(w.dir + "/verdict-prompt")
	for _, want := range []string{"reads as: a second agent checks each change", "could not place: non-builder", "goal: " + goal, "Wrong emphasis or missing detail is fine"} {
		if !strings.Contains(string(second), want) {
			t.Errorf("the second reader's prompt has no %q: %s", want, second)
		}
	}
	if strings.Contains(string(second), title) || strings.Contains(string(second), "## Orwell's rules") {
		t.Errorf("the second reader saw the title or the style rules: %s", second)
	}
	w.coldReader(`[{"reads_as":"a report","unclear":"","notes":""}]`, titleOK)
	if got, err := w.sdlc("", "title", "--goal", goal, "sdlc prints a weekly report"); err != nil || got != "cold read: $0.06, fable: not flagged" {
		t.Errorf("passed: %v\n%s", err, got)
	}
	// sdlc title keeps no state: the same title is read each time.
	b, _ := os.ReadFile(w.dir + "/reads")
	for range 2 {
		_, _ = w.sdlc("", "title", "--goal", goal, "the same title")
	}
	if a, _ := os.ReadFile(w.dir + "/reads"); len(a)-len(b) != 8 {
		t.Errorf("two sdlc titles ran %d bytes of reads, want four reads", len(a)-len(b))
	}
	for name, answers := range map[string][3]string{ // a reader that says nothing of the title has not passed it
		"noreading":    {`[]`, titleOK, "reading"},
		"blankreading": {`[{"reads_as":" ","unclear":"","notes":""}]`, titleOK, "reading"},
		"noverdict":    {aReading, `[]`, "verdict"},
		"oddverdict":   {aReading, `[{"verdict":"maybe","reason":"it could go either way"}]`, "verdict"},
	} {
		w.coldReader(answers[0], answers[1])
		if got, err := w.sdlc("", "title", "--goal", goal, title); err != nil || !strings.HasSuffix(got, "not read: its answer has no "+answers[2]) {
			t.Errorf("%s: %v\n%s", name, err, got)
		}
	}
	w.coldReader(`[{"reads_as":"","unclear":"non-builder: I cannot tell what this delivers","notes":""}]`, misleads)
	if got, err := w.sdlc("", "title", "--goal", goal, title); err != nil || !strings.Contains(got, "fable: flagged: ") {
		t.Errorf("a reader that names only what it could not place has read the title: %v\n%s", err, got)
	}
	if got, err := w.sdlc("", "title", "--goal", goal, strings.Repeat("x", 81)); err == nil || got != "not read: it has 81 characters; a title has 80 or fewer" {
		t.Errorf("a long title: %v\n%s", err, got)
	}
	if got, err := w.sdlc("", "title", "--goal", "", "no goal to compare"); err != nil || got != "cold read: $0.00, fable: not read: no goal to compare it with" {
		t.Errorf("no goal: %v\n%s", err, got)
	}
	w.script("claude", noPlugins+"exit 1")
	if got, err := w.sdlc("", "title", "--goal", goal, "SPEC.md requires a second agent"); err != nil || got != "cold read: $0.00, fable: not read: claude: exit status 1" {
		t.Errorf("not read: %v\n%s", err, got)
	}
	w.coldReader(aReading, titleOK)
	if got, err := w.sdlc("", "title", "--parent", "nope-1", "--goal", goal, "SPEC.md requires a second agent"); err != nil || !strings.HasPrefix(got, "cold read: $0.00, fable: not read: parent nope-1: ") {
		t.Errorf("no parent: %v\n%s", err, got)
	}
}

// ship asks the bot whose turn the PR is as soon as it opens it, so a PR
// dk merges on GitHub has had its bot asked before any sweep or merge runs
// (sdlc-sow.12); TestReviewer and TestBenchNotices hold which bot, if any.
func TestScenarioShipAsksBot(t *testing.T) {
	const shape = "Ship checks the title.\n\nMeets R1.\n\n- [x] ship asks a bot. `TestShip`\n"
	w := newWorld(t)
	_, bead := w.epic()
	w.bd("update", bead, "--acceptance", "ship asks a bot.")
	w.git("switch", "-q", "-c", "feat")
	w.write("gh/pr-view-feat", strings.Replace(pullMedium(10, ""), "{", `{"headRefOid":"`+w.git("rev-parse", "HEAD")+`",`, 1))
	got, err := w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship asks a bot")
	if c := w.calls(); err != nil || !strings.Contains(got, "\nasked cubic: ") || strings.Count(c, "pr comment 10") != 1 || !strings.Contains(c, "pr comment 10 --body "+cubic.ask) {
		t.Errorf("ship did not ask cubic once: %v\n%s\ncalls:\n%s", err, got, c)
	}
}

const shape = "Ship gates the push.\n\nMeets R1.\n\n- [x] ship reviews first. `TestShip`\n"

// gateWorld is a world on a branch, bead-gate, whose pre-push review answers
// answer at $0.12, and whose PR, once open, is #9.
func gateWorld(t *testing.T, answer string) (*world, string) {
	t.Helper()
	w := newWorld(t)
	_, bead := w.epic()
	w.bd("update", bead, "--acceptance", "ship reviews first.")
	w.script("claude", noPlugins+`cat > /dev/null
cat "$WORLD/answer"`)
	readAnswers(w, 0.12, answer)
	w.git("switch", "-q", "-c", bead+"-gate")
	w.write("work/cmd/x.go", "package main\n// gate\n"+strings.Repeat("//\n", large)) // over large lines: medium
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "gate")
	view := strings.Replace(pull(9, ""), `"additions":10`, `"additions":102`, 1) // medium, as the diff is
	w.write("gh/pr-view-"+bead+"-gate", strings.Replace(view, "{", `{"headRefOid":"`+w.git("rev-parse", "HEAD")+`",`, 1))
	return w, bead
}

// fixed commits a change to path, as a builder's fix of a finding there does.
func (w *world) fixed(path string) {
	was, _ := os.ReadFile(w.work + "/" + path)
	w.write("work/"+path, cmp.Or(string(was), "package main\n")+"// fixed "+w.git("rev-parse", "HEAD")+"\n")
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "fix")
}

// readAnswers sets the next pre-push review to answer a at cost, with the
// gate's clause judged met.
func readAnswers(w *world, cost float64, a string) {
	a += "\n" + `{"clause":"ship reviews first.","met":true,"proof":"TestShip","tests":"fit"}`
	e := marshalOrPanic(map[string]any{"type": "result", "duration_ms": 1000, "total_cost_usd": cost, "result": a})
	w.write("answer", string(e)+"\n")
}

// A pre-push review after the branch's first is told the commit the last read
// reached and each earlier finding; after a rebase it is told neither and
// reads the whole diff (R26).
func TestScenarioShipReadsOnlyTheChange(t *testing.T) {
	const a = `{"path":"a.go","line":10,"severity":"P2","title":"X","body":"x"}`
	const consult = "claude/plugins/marketplaces/cc-plugins/plugins/dispatch/scripts/consult.sh.gemini" // Gemini reads a whole diff, so again after a rebase (sdlc-hfol)
	consulted := func(w *world) int { c, _ := os.ReadFile(w.dir + "/consulted"); return strings.Count(string(c), "\n") }
	// read is a world whose first read, Gemini's among them, has run, its ship, and the last prompt.
	read := func(t *testing.T) (w *world, ship func() error, prompt func() string) {
		t.Helper()
		w, bead := gateWorld(t, a)
		w.script("claude", noPlugins+`cat > "$WORLD/prompt"
cat "$WORLD/answer"`)
		prompt = func() string { p, _ := os.ReadFile(w.dir + "/prompt"); return string(p) }
		ship = func() error {
			_, err := w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship gates the push")
			return err
		}
		w.write(consult, "#!/bin/sh\necho >> \"$WORLD/consulted\"\necho '"+`{"path":"cmd/z.go","line":5,"severity":"P2","title":"W","body":"w"}`+"'\n")
		must(t, os.Chmod(w.dir+"/"+consult, 0o755))
		_ = ship()
		if p := prompt(); strings.Contains(p, "This is a later read") {
			t.Fatalf("a first read was told it is a later one:\n%s", p)
		}
		return w, ship, prompt
	}
	t.Run("later", func(t *testing.T) {
		w, ship, prompt := read(t)
		first := w.git("rev-parse", "HEAD")
		w.fixed("cmd/y.go")
		readAnswers(w, 0.12, `{"findings":0}`)
		if err := ship(); err == nil {
			t.Error("a later read that left out a finding in an untouched file let the push through")
		}
		if p := prompt(); !strings.Contains(p, "The earlier read reached "+first) || !strings.Contains(p, "Earlier finding: a.go:10 X\n") {
			t.Errorf("a later read lacks the commit or the finding:\n%s", p)
		}
		if n := consulted(w); n != 1 {
			t.Errorf("Gemini read a later read's diff: %d reads", n)
		}
	})
	t.Run("gemini again", func(t *testing.T) {
		w, ship, _ := read(t)
		readAnswers(w, 0.12, `{"findings":0}`)
		w.git("commit", "-q", "--amend", "-m", "gate, rewritten")
		if err := ship(); err == nil {
			t.Error("after a rebase, Gemini's open P2 in an untouched file let the push through")
		}
		if n := consulted(w); n != 2 {
			t.Errorf("Gemini did not read again after a rebase: %d reads", n)
		}
	})
	t.Run("another model's clean re-read", func(t *testing.T) {
		w, ship, _ := read(t)
		readAnswers(w, 0.12, `{"findings":0}`)
		w.write(consult, "#!/bin/sh\nmkdir -p \"$WORLD/run\"\necho '{\"model\":\"model-b\"}' > \"$WORLD/run/meta.json\"\necho '{\"findings\":0}'\necho \"→ $WORLD/run\"\n")
		w.git("commit", "-q", "--amend", "-m", "gate, rewritten")
		if err := ship(); err == nil {
			t.Error("after a rebase, a clean re-read by another model closed the first model's open P2")
		}
	})
	t.Run("gemini failed", func(t *testing.T) {
		w, ship, _ := read(t)
		readAnswers(w, 0.12, `{"findings":0}`)
		w.write(consult, "#!/bin/sh\nexit 1\n")
		w.git("commit", "-q", "--amend", "-m", "gate, rewritten")
		if err := ship(); err == nil {
			t.Error("after a rebase whose Gemini read failed, Gemini's open P2 let the push through")
		}
	})
	t.Run("rebased", func(t *testing.T) {
		w, ship, prompt := read(t)
		w.git("reset", "-q", "--hard", "HEAD~1")
		w.fixed("cmd/y.go")
		readAnswers(w, 0.12, `{"findings":0}`)
		if err := ship(); err == nil {
			t.Error("a rebase that rates low, so Gemini does not read, let Gemini's open P2 through")
		}
		if p := prompt(); strings.Contains(p, "This is a later read") {
			t.Errorf("a read after a rebase was told it is a later one:\n%s", p)
		}
		must(t, os.Remove(w.dir+"/prompt"))
		if err := ship(); err != nil || prompt() != "" { // a rebase does not reset the count
			t.Errorf("a third ship after a rebase read again or refused: %v", err)
		}
	})
}

// proofBody is a PR body whose clause names no test, so a world with a go.mod
// runs none.
const proofBody = "Ship gates the push.\n\nMeets R29.\n\n- [x] ship reviews first.\n"

// proofWorld is gateWorld on a Go module, whose claude says where the
// pre-push review ran and what it was told, and there does what a reader in a
// scratch copy might: writes a test, and commits it. The PR's own review is
// left alone. Each claude's argv goes in claude-argvs. moduled commits go.mod on main.
func proofWorld(t *testing.T, answer string, moduled bool) (*world, string) {
	t.Helper()
	w, bead := gateWorld(t, answer)
	if moduled {
		w.git("switch", "-q", "main")
		w.write("work/go.mod", "module w\n\ngo 1.21\n")
		w.git("add", "-A")
		w.git("commit", "-q", "-m", "module")
		w.git("push", "-q", "origin", "main")
		w.git("switch", "-q", bead+"-gate")
		w.git("rebase", "-q", "main")
		view := strings.Replace(pull(9, ""), `"additions":10`, `"additions":102`, 1)
		w.write("gh/pr-view-"+bead+"-gate", strings.Replace(view, "{", `{"headRefOid":"`+w.git("rev-parse", "HEAD")+`",`, 1))
	}
	w.script("claude", noPlugins+`in=$(cat)
printf '%s\n' "$*" >> "$WORLD/claude-argvs"
case "$in" in
*"The branch is feat."*) ;; # the PR's review, after the push
*"The base is origin/main. The branch is "*)
	printf '%s\n' "$in" > "$WORLD/prompt"
	printf '%s\n' "$*" > "$WORLD/argv"
	pwd -P > "$WORLD/cwd"
	if [ -n "$PROVE" ] && grep -q 'This read has a scratch copy' "$WORLD/prompt"; then
		echo 'package w' > proof_test.go
		git add -A
		git commit -q -m proof
		git worktree list --porcelain > "$WORLD/worktrees"
	fi
	;;
esac
cat "$WORLD/answer"`)
	return w, bead
}

// A medium diff's pre-push review runs in a scratch copy, with go test and
// edits there alone. What it writes and commits there leaves the PR's branch and
// worktree as they were, the copy is gone after, and a finding with a failing
// test is counted under the read's own name (sdlc-rypz.4).
func TestScenarioShipProvesInAScratchCopy(t *testing.T) {
	const a = `{"path":"cmd/x.go","line":2,"severity":"P2","title":"a leak","body":"it leaks","failing":"TestProof: nil input: x.go:2 got 1 want 0"}`
	w, bead := proofWorld(t, a, true)
	w.env = append(w.env, "PROVE=1")
	w.testLines("cmd/x_test.go", proofTestLines) // as many as a read with proof tests keeps
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "tests")
	head := w.git("rev-parse", "HEAD")
	got, err := w.sdlc(proofBody, "ship", "--closes", bead, "--title", "feat: ship gates the push")
	if err == nil || !strings.Contains(got, "failing test: TestProof: nil input: x.go:2 got 1 want 0\n") {
		t.Fatalf("a proven P2 did not stop the push with its test: %v\n%s", err, got)
	}
	got, err = w.sdlc(proofBody, "ship", "--closes", bead, "--title", "feat: ship gates the push", "--despite", "a leak: it stands")
	if err != nil {
		t.Fatalf("a declined P2 stopped the push: %v\n%s", err, got)
	}
	read := func(name string) string { b, _ := os.ReadFile(w.dir + "/" + name); return string(b) }
	cwd := strings.TrimSpace(read("cwd"))
	if cwd == w.work || !strings.Contains(cwd, "sdlc-proof-") {
		t.Errorf("the review ran in %s, not a scratch copy", cwd)
	}
	if !strings.Contains(read("prompt"), "This read has a scratch copy of the branch: your working directory, "+cwd+".\n") {
		t.Errorf("the review was not told its scratch copy:\n%s", read("prompt"))
	}
	if argv := read("argv"); !strings.Contains(argv, "Bash(go test *)") || !strings.Contains(argv, "Edit(/"+cwd+"/**)") || !strings.Contains(argv, "Read,Grep,Glob,Bash,Edit,Write") || !strings.Contains(argv, "--disallowedTools "+reviewDeny) {
		t.Errorf("the review lacks go test or edits in its copy, or may write through git --output:\n%s", argv)
	}
	if c := read("consulted-claude"); c != "" {
		t.Errorf("the read in a scratch copy went through dispatch, which reads read-only: %s", c)
	}
	if list := read("worktrees"); !strings.Contains(list, cwd) || !strings.Contains(list, "locked") {
		t.Errorf("the scratch copy is not a locked worktree:\n%s", list)
	}
	if now := w.git("rev-parse", "HEAD"); now != head {
		t.Errorf("the review moved the branch: %s, was %s", now, head)
	}
	if st := w.git("status", "--porcelain"); st != "" {
		t.Errorf("the review left the worktree changed:\n%s", st)
	}
	if list := w.git("worktree", "list"); strings.Count(list, "\n") > 0 {
		t.Errorf("the scratch copy is left:\n%s", list)
	}
	if rev, _ := w.run(w.dir, "", "git", "--git-dir=origin.git", "rev-parse", bead+"-gate"); strings.TrimSpace(rev) != head {
		t.Errorf("the push holds %s, want the branch's %s", rev, head)
	}
	if c := w.calls(); !strings.Contains(c, "## Pre-push review\n\nopus+test, $0.24: 1 findings, 0 fixed, 1 declined, 1 with a failing test, via cli\n") {
		t.Errorf("the section does not count the read apart, with its failing test:\n%s", c)
	}
	// the second read had an earlier finding's failing test to run, so it
	// proved; a later read of a small fix, with none open, reads read-only (R40)
	t.Run("a later read of a small fix", func(t *testing.T) {
		w, bead := proofWorld(t, `{"findings":0}`, true)
		read := func(name string) string { b, _ := os.ReadFile(w.dir + "/" + name); return string(b) }
		if got, err := w.sdlc(proofBody, "ship", "--closes", bead, "--title", "feat: ship gates the push"); err != nil || !strings.Contains(read("cwd"), "sdlc-proof-") {
			t.Fatalf("a first read of a medium diff did not ship from a scratch copy: %v\n%s", err, got)
		}
		w.fixed("cmd/x.go")
		got, err := w.sdlc(proofBody, "ship", "--closes", bead, "--title", "feat: ship gates the push")
		if err != nil || strings.Contains(read("cwd"), "sdlc-proof-") {
			t.Errorf("a later read of a one-line fix made a scratch copy: %v\n%s", err, got)
		}
		if c := w.calls(); !strings.Contains(c, "read-only, no scratch copy: a later read of 1 code lines since the last, which rate none") {
			t.Errorf("the section does not say why the later read had no scratch copy:\n%s", c)
		}
	})
}

// A pre-push review in a scratch copy whose claude ignores SIGTERM and runs
// past reviewWait ends within reviewWait and WaitDelay, and says it stopped at
// the time limit. Each read keeps its own log, so a later read of the branch
// leaves a hung read's log (sdlc-7b1c).
func TestScenarioShipStopsAHungRead(t *testing.T) {
	w, bead := proofWorld(t, `{"findings":0}`, true)
	w.script("claude", noPlugins+`in=$(cat)
case "$in" in
*"This read has a scratch copy"*) trap '' TERM; echo hung; sleep 300 ;;
esac
cat "$WORLD/answer"`)
	w.env = append(w.env, "SDLC_REVIEW_WAIT=1s")
	old := time.Now().Add(-31 * 24 * time.Hour) // a read's log past logsKept is removed, its state kept
	for _, f := range []string{"old.log", "old.second", "old.answered"} {
		w.write("state/sdlc/review/"+f, "old")
		must(t, os.Chtimes(w.dir+"/state/sdlc/review/"+f, old, old))
	}
	for i := range 2 {
		start := time.Now()
		got, _ := w.sdlc(proofBody, "ship", "--closes", bead, "--title", "feat: ship gates the push")
		if took := time.Since(start); !strings.Contains(got, "stopped at the time limit (1s)") || took > time.Second+10*time.Second+5*time.Second { // reviewWait, WaitDelay, and ship's own steps
			t.Fatalf("read %d of a claude that ignores SIGTERM did not stop at the limit, after %s:\n%s", i+1, took, got)
		}
	}
	logs, _ := filepath.Glob(w.dir + "/state/sdlc/review/*.log") // a scratch copy is detached: named for the head's commit
	if len(logs) != 2 {
		t.Fatalf("two reads of the branch and a stale log left %d logs, want the reads' 2: %v", len(logs), logs)
	}
	if _, err := os.Stat(w.dir + "/state/sdlc/review/old.second"); err == nil {
		t.Error("a second read's log past logsKept was kept")
	}
	if _, err := os.Stat(w.dir + "/state/sdlc/review/old.answered"); err != nil {
		t.Errorf("pruning removed ship's state: %v", err)
	}
	for _, l := range logs {
		if b, _ := os.ReadFile(l); !strings.Contains(string(b), "hung") {
			t.Errorf("%s lost its read's output: %q", l, b)
		}
	}
}

// testLines writes a Go test file of n lines under the checkout, with no test
// in it for ship's red-before-green check to run.
func (w *world) testLines(path string, n int) {
	w.write("work/"+path, "package main\n"+strings.Repeat("//\n", n-1))
}

// Whatever keeps a read from its scratch copy, it reads read-only in the
// checkout and the push goes on; a fault says why, as does a diff with more test
// lines than a read with proof tests finishes in its limit, added or deleted. A
// diff rated below medium never asks for a copy (sdlc-rypz.4, sdlc-rypz.11).
func TestScenarioShipReadsWithoutAScratchCopy(t *testing.T) {
	realGit, err := exec.LookPath("git")
	must(t, err)
	tests := []struct {
		name    string
		moduled bool
		set     func(w *world, bead string)
		says    string // the section's line, "" for none
	}{
		{name: "no go.mod"},
		{name: "go.mod not committed", set: func(w *world, _ string) { w.write("work/go.mod", "module w\n") }},
		{name: "go does not run", moduled: true, set: func(w *world, _ string) { w.script("go", "exit 1") }, says: "read-only, no scratch copy: go does not run"},
		{name: "git refuses the worktree", moduled: true, set: func(w *world, _ string) {
			w.script("git", `case "$*" in *sdlc-proof-*) [ "$1 $2" = "worktree add" ] && { echo refused >&2; exit 1; };; esac
exec `+realGit+` "$@"`)
		}, says: "read-only, no scratch copy: "},
		{name: "over the limit in added test lines", moduled: true, set: func(w *world, _ string) {
			w.testLines("cmd/x_test.go", proofTestLines+1)
			w.git("add", "-A")
			w.git("commit", "-q", "-m", "tests")
		}, says: "read-only, no scratch copy: the diff changes 501 test lines, over the 500 a read with proof tests finishes in its limit"},
		{name: "over the limit in deleted test lines", moduled: true, set: func(w *world, bead string) {
			w.git("switch", "-q", "main")
			w.testLines("cmd/x_test.go", proofTestLines+1)
			w.git("add", "-A")
			w.git("commit", "-q", "-m", "tests")
			w.git("push", "-q", "origin", "main")
			w.git("switch", "-q", bead+"-gate")
			w.git("rebase", "-q", "main")
			w.git("rm", "-q", "cmd/x_test.go")
			w.git("commit", "-q", "-m", "cut")
		}, says: "read-only, no scratch copy: the diff changes 501 test lines"},
		{name: "over the limit with no go.mod", set: func(w *world, _ string) {
			w.testLines("cmd/x_test.go", proofTestLines+1)
			w.git("add", "-A")
			w.git("commit", "-q", "-m", "tests")
		}},
		{name: "rated low", moduled: true, set: func(w *world, bead string) {
			w.git("reset", "-q", "--hard", "origin/main")
			w.write("work/cmd/x.go", "package main\n// small\n")
			w.git("add", "-A")
			w.git("commit", "-q", "-m", "small")
			w.write("gh/pr-view-"+bead+"-gate", strings.Replace(pull(9, ""), "{", `{"headRefOid":"`+w.git("rev-parse", "HEAD")+`",`, 1))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, bead := proofWorld(t, `{"findings":0}`, tt.moduled)
			if tt.set != nil {
				tt.set(w, bead)
			}
			got, err := w.sdlc(proofBody, "ship", "--closes", bead, "--title", "feat: ship gates the push")
			if err != nil {
				t.Fatalf("the push did not go on: %v\n%s", err, got)
			}
			read := func(name string) string { b, _ := os.ReadFile(w.dir + "/" + name); return string(b) }
			if cwd := strings.TrimSpace(read("cwd")); cwd != w.work {
				t.Errorf("the review ran in %s, not the checkout", cwd)
			}
			if p := read("prompt"); p == "" || strings.Contains(p, "This read has a scratch copy") {
				t.Errorf("the review was told of a scratch copy, or did not run:\n%s", p)
			}
			if argv := read("argv"); strings.Contains(argv, "go test") || strings.Contains(argv, "Edit") {
				t.Errorf("a read-only read may write:\n%s", argv)
			}
			c := w.calls()
			if strings.Contains(c, "+test") {
				t.Errorf("a read-only read counts as the scratch-copy read's:\n%s", c)
			}
			if tt.says == "" && strings.Contains(c, "no scratch copy") || !strings.Contains(c, tt.says) {
				t.Errorf("the section should say %q:\n%s", tt.says, c)
			}
			if list := w.git("worktree", "list"); strings.Count(list, "\n") > 0 {
				t.Errorf("a worktree is left:\n%s", list)
			}
		})
	}
}

// A branch's reads can switch between proof and read-only, as a scratch copy
// fails or the rating moves. The section then has a line per mode, whose cost and
// findings come from that mode's reads alone, with a finding two modes both read
// counted in each, and --outcomes reads both lines back (sdlc-rypz.8).
func TestScenarioShipCountsEachModeApart(t *testing.T) {
	realGit, err := exec.LookPath("git")
	must(t, err)
	const (
		proved = `{"path":"a.go","line":10,"severity":"P2","title":"X","body":"x","failing":"TestX: a.go:10 got 1 want 0"}`
		a      = `{"path":"a.go","line":10,"severity":"P2","title":"X","body":"x"}`
		b      = `{"path":"b.go","line":10,"severity":"P2","title":"Y","body":"y"}`
	)
	tests := []struct {
		name          string
		noCopy        [2]bool // whether each read has no scratch copy
		first, second string
		fix           bool
		despite       string
		section       string
		outcomes      []string
		consult       string // what dispatch's consult prints, "" when it is absent, or "fail"
		says          string // a line the body holds
	}{
		{
			name: "proof, then read-only", noCopy: [2]bool{false, true}, first: proved, second: b, fix: true, despite: "Y: it stands",
			section: "opus+test, $0.12: 1 findings, 1 fixed, 0 declined, 1 with a failing test, via cli\nopus, $0.30: 1 findings, 0 fixed, 1 declined, via cli\nrated medium",
			outcomes: []string{
				"pre-push via cli, on 10 PRs (#7 to #16): 10 findings, 0 addressed (0%), 10 declined, $3.00 for none addressed; escape ratio 0 addressed of 0, 0 escaped\n",
				"pre-push+test via cli, on 10 PRs (#7 to #16): 10 findings, 10 addressed (100%), 0 declined, $0.12 per addressed finding, 10 with a failing test; escape ratio 10 addressed of 10, 0 escaped\n",
			},
		},
		{
			name: "read-only, then proof", noCopy: [2]bool{true, false}, first: a, second: b, fix: true, despite: "Y: it stands",
			section: "opus+test, $0.30: 1 findings, 0 fixed, 1 declined, 0 with a failing test, via cli\nopus, $0.12: 1 findings, 1 fixed, 0 declined, via cli\nrated medium",
			outcomes: []string{
				"pre-push via cli, on 10 PRs (#7 to #16): 10 findings, 10 addressed (100%), 0 declined, $0.12 per addressed finding; escape ratio 10 addressed of 10, 0 escaped\n",
				"pre-push+test via cli, on 10 PRs (#7 to #16): 10 findings, 0 addressed (0%), 10 declined, $3.00 for none addressed, 0 with a failing test; escape ratio 0 addressed of 0, 0 escaped\n",
			},
		},
		{
			name: "both read one finding", noCopy: [2]bool{false, true}, first: a, second: a, despite: "X: it stands",
			section: "opus+test, $0.12: 1 findings, 0 fixed, 1 declined, 0 with a failing test, via cli\nopus, $0.30: 1 findings, 0 fixed, 1 declined, via cli\nrated medium",
		},
		{
			name: "the same mode twice is one line", first: a, second: b, fix: true, despite: "Y: it stands",
			section: "opus+test, $0.42: 2 findings, 1 fixed, 1 declined, 0 with a failing test, via cli\nrated medium",
			says:    "\nsecond-reader did not read: second-reader failed (exit status 127)", // no dispatch plugin
		},
		{
			name: "the roster's reader reads once, beside, named by its model", first: a, second: b, fix: true, despite: "Y: it stands",
			consult: "▌ pre-push · default (gpt-6.1-sol)\n" + `{"path":"a.go","line":40,"severity":"P2","title":"W","body":"w"}` + "\n" + `{"path":"d.go","line":1,"severity":"P3","title":"V","body":"v"}` + "\n▌ ✓ pre-push · default — answered",
			section: "opus+test, $0.42: 2 findings, 1 fixed, 1 declined, 0 with a failing test, via cli\ngpt-6.1-sol, $0.50: 2 findings, 1 fixed, 0 declined, via cli\nrated medium",
			says:    "\n- gpt-6.1-sol P3 d.go:1 V\n",
			outcomes: []string{
				"gpt-6.1-sol via cli, on 10 PRs (#7 to #16): 20 findings, 10 addressed (50%), 0 declined, $0.50 per addressed finding; escape ratio 10 addressed of 10, 0 escaped\n",
				"pre-push+test via cli, on 10 PRs (#7 to #16): 20 findings, 10 addressed (50%), 10 declined, $0.42 per addressed finding, 0 with a failing test; escape ratio 10 addressed of 10, 0 escaped\n",
			},
		},
		{
			name: "a failed second read is one line", first: a, second: b, fix: true, despite: "Y: it stands", consult: "fail",
			section: "opus+test, $0.42: 2 findings, 1 fixed, 1 declined, 0 with a failing test, via cli\nrated medium",
			says:    "\nsecond-reader did not read: second-reader failed (exit status 1), see ",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, bead := proofWorld(t, tt.first, true)
			w.script("git", `if [ -e "$WORLD/no-copy" ]; then case "$*" in *sdlc-proof-*) [ "$1 $2" = "worktree add" ] && { echo refused >&2; exit 1; };; esac; fi
exec `+realGit+` "$@"`)
			copies := func(read int) {
				_ = os.Remove(w.dir + "/no-copy")
				if tt.noCopy[read] {
					w.write("no-copy", "")
				}
			}
			copies(0)
			if tt.consult != "" {
				answer := "mkdir -p \"$WORLD/run\" && echo '{\"model\":\"gpt-6.1-sol\"}' > \"$WORLD/run/meta.json\"\nprintf '%s\\n' '" + tt.consult + "'\necho \"→ $WORLD/run\""
				if tt.consult == "fail" {
					answer = "exit 1"
				}
				w.write("claude/plugins/marketplaces/cc-plugins/plugins/dispatch/scripts/consult.sh.gemini", "#!/bin/sh\necho \"$*\" >> \"$WORLD/consulted\"\n"+answer+"\n")
				must(t, os.Chmod(w.dir+"/claude/plugins/marketplaces/cc-plugins/plugins/dispatch/scripts/consult.sh.gemini", 0o755))
			}
			args := []string{"ship", "--closes", bead, "--title", "feat: ship gates the push"}
			if got, err := w.sdlc(proofBody, args...); err == nil {
				t.Fatalf("the first read's P2 did not stop the push:\n%s", got)
			}
			if tt.fix {
				w.fixed("a.go")
			}
			if !tt.noCopy[1] { // a later read proves only a change that rates medium itself (R40)
				w.write("work/big.go", "package main\n"+strings.Repeat("var _ = 0\n", 110))
				w.git("add", "-A")
				w.git("commit", "-q", "-m", "more")
			}
			copies(1)
			readAnswers(w, 0.30, tt.second)
			if got, err := w.sdlc(proofBody, append(args, "--despite", tt.despite)...); err != nil {
				t.Fatalf("the declined finding stopped the push: %v\n%s", err, got)
			}
			body, err := os.ReadFile(w.dir + "/gh/body")
			must(t, err)
			if _, s, _ := strings.Cut(string(body), "## Pre-push review\n\n"); !strings.HasPrefix(s, tt.section) {
				t.Errorf("the section:\n%s\nwant it to start:\n%s", s, tt.section)
			}
			if !strings.Contains(string(body), tt.says) {
				t.Errorf("the body lacks %q:\n%s", tt.says, body)
			}
			if consulted, _ := os.ReadFile(w.dir + "/consulted"); tt.consult != "" && tt.consult != "fail" && string(consulted) != "--job pre-push --base origin/main\n" {
				t.Errorf("consult ran other than once, on the pre-push job: %q", consulted)
			}
			if tt.outcomes == nil {
				return
			}
			var list []map[string]any // ten PRs with this body, so each line is judged
			for n := 16; n >= 7; n-- {
				list = append(list, map[string]any{"number": n, "title": "feat: it", "mergedAt": time.Now().Add(-time.Hour).Format(time.RFC3339), "body": string(body)})
			}
			merged := marshalOrPanic(list)
			w.write("gh/pr-list-merged", string(merged))
			w.script("git", "exec "+realGit+` "$@"`)
			out, err := w.sdlc("", "--outcomes")
			if err != nil {
				t.Fatalf("--outcomes: %v\n%s", err, out)
			}
			for _, want := range tt.outcomes {
				if !strings.Contains(out, want) {
					t.Errorf("--outcomes lacks %q:\n%s", want, out)
				}
			}
		})
	}
	for _, title := range []string{"X", "Z"} { // Z is Gemini's title for Claude's X, which a --despite may name
		t.Run("both readers report one finding, declined as "+title, func(t *testing.T) {
			w, bead := proofWorld(t, a, true)
			const consult = "claude/plugins/marketplaces/cc-plugins/plugins/dispatch/scripts/consult.sh.gemini"
			w.write(consult, "#!/bin/sh\necho '"+`{"path":"a.go","line":12,"severity":"P2","title":"`+title+`","body":"x"}`+"'\n")
			must(t, os.Chmod(w.dir+"/"+consult, 0o755))
			if got, err := w.sdlc(proofBody, "ship", "--closes", bead, "--title", "feat: ship gates the push", "--despite", title+": it stands"); err != nil {
				t.Fatalf("the declined finding stopped the push: %v\n%s", err, got)
			}
			const want = "## Pre-push review\n\nopus+test, $0.12: 1 findings, 0 fixed, 1 declined, 0 with a failing test, via cli\nsecond-reader, $0.50: 1 findings, 0 fixed, 1 declined, via cli\n"
			if body, _ := os.ReadFile(w.dir + "/gh/body"); !strings.Contains(string(body), want) {
				t.Errorf("a finding both readers report counts other than once for each:\n%s\nwant %s", body, want)
			}
		})
	}
	t.Run("a second read that cost nothing keeps its line", func(t *testing.T) {
		w, bead := proofWorld(t, a, true)
		w.write("work/big.go", "package main\n"+strings.Repeat("var _ = 0\n", 30)) // a diff ship's old simplify read would have read
		w.git("add", "-A")
		w.git("commit", "-q", "-m", "more")
		const consult = "claude/plugins/marketplaces/cc-plugins/plugins/dispatch/scripts/consult.sh.gemini"
		w.write(consult, "#!/bin/sh\nmkdir -p \"$WORLD/run\"\necho '{\"model\":\"free-model\",\"cost_usd\":0}' > \"$WORLD/run/meta.json\"\necho '{\"findings\":0}'\necho \"→ $WORLD/run\"\n")
		must(t, os.Chmod(w.dir+"/"+consult, 0o755))
		if got, err := w.sdlc(proofBody, "ship", "--closes", bead, "--title", "feat: ship gates the push", "--despite", "X: it stands"); err != nil {
			t.Fatalf("the declined finding stopped the push: %v\n%s", err, got)
		}
		if body, _ := os.ReadFile(w.dir + "/gh/body"); !strings.Contains(string(body), "\nfree-model, $0.00: 0 findings, 0 fixed, 0 declined, via cli\n") {
			t.Errorf("a second read whose run cost nothing has no line:\n%s", body)
		}
		if body, _ := os.ReadFile(w.dir + "/gh/body"); !strings.Contains(string(body), "## Pre-push review\n\n") || strings.Contains(string(body), "## Simplify") {
			t.Errorf("the body lacks a Pre-push review section or has a Simplify one:\n%s", body)
		}
		if argvs, _ := os.ReadFile(w.dir + "/claude-argvs"); strings.Contains(string(argvs), "--model haiku") {
			t.Errorf("ship started a haiku claude:\n%s", argvs)
		}
	})
	t.Run("a second read that stops after it printed is priced, and tried again on its own line", func(t *testing.T) {
		w, bead := proofWorld(t, a, true)
		const consult = "claude/plugins/marketplaces/cc-plugins/plugins/dispatch/scripts/consult.sh.gemini"
		w.write(consult, "#!/bin/sh\nmkdir -p \"$WORLD/run\"\nif [ -e \"$WORLD/consulted\" ]; then echo '{\"model\":\"model-b\"}' > \"$WORLD/run/meta.json\"; echo '{\"findings\":0}'; echo \"→ $WORLD/run\"; exit 0; fi\ntouch \"$WORLD/consulted\"\necho '{\"model\":\"model-a\"}' > \"$WORLD/run/meta.json\"\necho '▌ pre-push · a'\necho \"→ $WORLD/run\"\nexit 1\n")
		must(t, os.Chmod(w.dir+"/"+consult, 0o755))
		args := []string{"ship", "--closes", bead, "--title", "feat: ship gates the push", "--despite", "X: it stands"}
		if got, err := w.sdlc(proofBody, args...); err != nil {
			t.Fatalf("the declined finding stopped the push: %v\n%s", err, got)
		}
		if body, _ := os.ReadFile(w.dir + "/gh/body"); !strings.Contains(string(body), "\nmodel-a, $0.50: 0 findings, 0 fixed, 0 declined, via cli\n") || !strings.Contains(string(body), "\nmodel-a did not read: ") {
			t.Errorf("the failed second read that ran is not priced or named by its model:\n%s", body)
		}
		readAnswers(w, 0.12, `{"findings":0}`)
		if got, err := w.sdlc(proofBody, args...); err != nil {
			t.Fatalf("the second ship: %v\n%s", err, got)
		}
		if body, _ := os.ReadFile(w.dir + "/gh/body"); !strings.Contains(string(body), "\nmodel-a, $0.50: 0 findings, 0 fixed, 0 declined, via cli\nmodel-b, $0.50: 0 findings, 0 fixed, 0 declined, via cli\n") {
			t.Errorf("the second read did not read again after its failed read, or the two models' reads do not each have their line:\n%s", body)
		}
	})
	const near = `{"path":"a.go","line":18,"severity":"P2","title":"N","body":"n"}`
	for name, answer := range map[string]string{"declined first": a + "\n" + near, "declined second": near + "\n" + a} {
		t.Run("a reader's finding near a declined one stands, "+name, func(t *testing.T) {
			w, bead := proofWorld(t, answer, true)
			got, err := w.sdlc(proofBody, "ship", "--closes", bead, "--title", "feat: ship gates the push", "--despite", "X: it stands")
			if err == nil || !strings.Contains(got, "a.go:18 N") || strings.Contains(got, "declined P2 a.go:18") {
				t.Fatalf("declining X declined N, 8 lines from it (err %v):\n%s", err, got)
			}
		})
	}
}

// Ship knows a pre-push finding across reads by its file and nearby line,
// not its title, which a pre-push reviewer rewords: it counts each fixed once
// (sdlc-hqn), and a --despite declines it however it is worded, but not a
// finding in another file (sdlc-uje).
func TestScenarioShipKnowsAFinding(t *testing.T) {
	const a, b = `{"path":"a.go","line":10,"severity":"P2","title":"X","body":"x"}`, `{"path":"b.go","line":10,"severity":"P2","title":"Y","body":"y"}`
	ship := func(w *world, bead string, despite ...string) (string, error) {
		args := append(make([]string, 0, 5+2*len(despite)), "ship", "--closes", bead, "--title", "feat: ship gates the push")
		for _, d := range despite {
			args = append(args, "--despite", d)
		}
		return w.sdlc(shape, args...)
	}
	section := func(w *world) string {
		body, _ := os.ReadFile(w.dir + "/gh/body")
		_, s, _ := strings.Cut(string(body), "## Pre-push review\n\n")
		return s
	}
	t.Run("reads A then B fix one", func(t *testing.T) {
		w, bead := gateWorld(t, a)
		if got, err := ship(w, bead); err == nil {
			t.Fatalf("A did not stop the push:\n%s", got)
		}
		w.fixed("a.go")
		readAnswers(w, 0.12, b)
		if got, err := ship(w, bead, "Y: it stands"); err != nil {
			t.Fatalf("a declined B stopped the push: %v\n%s", err, got)
		}
		if got := section(w); !strings.HasPrefix(got, "opus, $0.24: 2 findings, 1 fixed, 1 declined, via cli\n") {
			t.Errorf("reads [A], [B]: want 1 fixed, got:\n%s", got)
		}
	})
	t.Run("reads A twice, fixes none", func(t *testing.T) {
		w, bead := gateWorld(t, a)
		if got, err := ship(w, bead); err == nil {
			t.Fatalf("A did not stop the push:\n%s", got)
		}
		if got, err := ship(w, bead, "X: it stands"); err != nil {
			t.Fatalf("a declined A stopped the push: %v\n%s", err, got)
		}
		if got := section(w); !strings.HasPrefix(got, "opus, $0.24: 1 findings, 0 fixed, 1 declined, via cli\n") {
			t.Errorf("reads [A], [A]: want 0 fixed, got:\n%s", got)
		}
	})
	t.Run("a P3 near a fixed A does not hide the fix", func(t *testing.T) {
		w, bead := gateWorld(t, a)
		if got, err := ship(w, bead); err == nil {
			t.Fatalf("A did not stop the push:\n%s", got)
		}
		w.fixed("a.go")
		readAnswers(w, 0.12, `{"path":"a.go","line":12,"severity":"P3","title":"Z","body":"z"}`)
		if got, err := ship(w, bead); err != nil {
			t.Fatalf("a P3 stopped the push: %v\n%s", err, got)
		}
		if got := section(w); !strings.HasPrefix(got, "opus, $0.24: 2 findings, 1 fixed, 0 declined, via cli\n") {
			t.Errorf("reads [A], [P3 near A]: want A fixed, got:\n%s", got)
		}
	})
	t.Run("a later read printing a near finding first does not decline it", func(t *testing.T) {
		const n = `{"path":"a.go","line":18,"severity":"P2","title":"N","body":"n"}`
		w, bead := gateWorld(t, a+"\n"+n)
		if got, err := ship(w, bead, "X: it stands"); err == nil {
			t.Fatalf("N did not stop the push:\n%s", got)
		}
		w.fixed("a.go")
		readAnswers(w, 0.12, n+"\n"+a)
		if got, err := ship(w, bead, "X: it stands"); err == nil || strings.Contains(got, "declined P2 a.go:18") {
			t.Fatalf("the second read declined N, 8 lines from X (err %v):\n%s", err, got)
		}
	})
	t.Run("a despite declines a reworded finding", func(t *testing.T) {
		w, bead := gateWorld(t, a)
		if got, err := ship(w, bead, "X: it stands"); err != nil {
			t.Fatalf("a declined X stopped the push: %v\n%s", err, got)
		}
		readAnswers(w, 0.12, strings.Replace(a, `"X"`, `"X reworded"`, 1))
		// The why holds a comma: kong must not split it into two despites.
		if got, err := ship(w, bead, "X: it stands, by design"); err != nil {
			t.Fatalf("the --despite on X did not decline 'X reworded' at a.go:10: %v\n%s", err, got)
		}
		if got := section(w); !strings.Contains(got, "- declined P2 a.go:10 X reworded: it stands, by design\n") {
			t.Errorf("the body lacks the reworded finding declined:\n%s", got)
		}
	})
	t.Run("a despite stays in its file", func(t *testing.T) {
		w, bead := gateWorld(t, a)
		if got, err := ship(w, bead, "X: it stands"); err != nil {
			t.Fatalf("a declined X stopped the push: %v\n%s", err, got)
		}
		readAnswers(w, 0.12, strings.Replace(b, `"Y"`, `"X reworded"`, 1))
		if got, err := ship(w, bead, "X: it stands"); err == nil || !strings.Contains(got, "P2 b.go:10 X reworded\n") {
			t.Fatalf("the --despite on X at a.go declined a finding in b.go: %v\n%s", err, got)
		}
	})
	// A golden file's added line the bead does not quote stops the push
	// before any read; the line it quotes passes (R44).
	// a golden line that is not, whole, a quoted line, or a golden file
	// missing at HEAD, stops the push (R44)
	for _, c := range []struct{ name, said, golden, file, want, not string }{
		{"a golden line not quoted on the bead", "Saved.", "words.txt", "Saved.\nSaved it all.\n", "words.txt: Saved it all.\n", "words.txt: Saved.\n"},
		{"a golden line that begins ++", "Saved.", "words.txt", "++ more\n", "words.txt: ++ more\n", "\x00"},
		{"a golden line, shipped from a subdirectory", "Saved.", "words.txt", "Saved it all.\n", "words.txt: Saved it all.\n", "\x00"},
		{"a golden line cut short of the quoted line", "Saved it all.", "words.txt", "Saved it\n", "words.txt: Saved it\n", "\x00"},
		{"a golden file missing at HEAD", "Saved.", "word.txt", "Unapproved.\n", "word.txt: no such file at HEAD\n", "\x00"},
		{"a golden line quoted with its indent", "  Saved it all.", "words.txt", "  Saved it all.\n", "", "words.txt: "},
		{"a quoted golden line that holds quotes", `Type "yes" to go on.`, "words.txt", "Type \"yes\" to go on.\n", "", "words.txt: "},
		{"a golden line its body's Lines dk reads quotes", "Saved.", "words.txt", "Saved.\n", "", "words.txt: "},
		{"a golden line its body's Lines dk reads does not quote", "Saved.", "words.txt", "Saved.\nSaved it all.\n", "words.txt: Saved it all.\n", "words.txt: Saved.\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, bead := gateWorld(t, "")
			says, golden := "It says \""+c.said+"\"", "Golden: `"+c.golden+"`"
			if strings.Contains(c.name, "Lines dk reads") { // the bead's shape since its lines left the acceptance criteria
				w.bd("update", bead, "--description", "## Goal\n\nIt saves.\n\n## Lines dk reads\n\n- \""+c.said+"\"\n\n"+golden+"\n\n## Givens\n\n- none\n", "--acceptance", "ship reviews first.\n"+says)
				w.script("claude", noPlugins+`cat > "$WORLD/prompt"
cat "$WORLD/answer"`)
			} else {
				w.bd("update", bead, "--acceptance", "ship reviews first.\n"+says+"\n"+golden)
			}
			w.write("work/words.txt", c.file)
			w.write("work/sub/x", "")
			w.git("add", "-A")
			w.git("commit", "-q", "-m", "words")
			at := w.work
			if strings.Contains(c.name, "subdirectory") {
				at += "/sub"
			}
			got, err := w.run(at, shape+"- [ ] "+says+"\n- [ ] "+golden+"\n", sdlcBin, "ship", "--closes", bead, "--title", "feat: ship gates the push")
			if prompt, _ := os.ReadFile(w.dir + "/prompt"); c.want == "" && strings.Contains(c.name, "Lines dk reads") &&
				(!strings.Contains(string(prompt), bead+":\n- \""+c.said+"\"\n\n"+golden+"\n") || strings.Contains(string(prompt), "- none")) {
				t.Errorf("the reviewer is not given the bead's Lines dk reads, and only those:\n%s", prompt)
			}
			if c.want == "" && strings.Contains(got, c.not) {
				t.Errorf("want no golden line listed:\n%s", got)
			} else if c.want != "" && (err == nil || !strings.Contains(got, c.want) || strings.Contains(got, c.not) || strings.Contains(w.calls(), "pr create")) {
				t.Errorf("want the push stopped on %q alone: %v\n%s", c.want, err, got)
			}
		})
	}
}

// A push with no body to an open PR replaces the PR body's Pre-push review
// section with the new read's, its clauses those of the beads the PR
// closes, so --outcomes reads every read's cost
// (sdlc-9yf).
func TestScenarioShipUpdatesPrePushOnEmptyStdin(t *testing.T) {
	w, bead := gateWorld(t, `{"findings":0}`)
	if got, err := w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship gates the push"); err != nil {
		t.Fatalf("got %v\n%s", err, got)
	}
	body, _ := os.ReadFile(w.dir + "/gh/body")
	open := marshalOrPanic([]map[string]any{{"number": 9, "body": string(body)}})
	w.write("gh/pr-list-open", string(open))
	readAnswers(w, 0.30, `{"findings":0}`)
	if got, err := w.sdlc("", "ship", "--closes", "none", "--title", "feat: ship gates the push"); err != nil {
		t.Fatalf("got %v\n%s", err, got)
	}
	// each read's log is named for when it started (sdlc-7b1c), so the failed second read's path differs
	stamp := regexp.MustCompile(`-\d{8}-\d{6}\.\d{3}\.second`)
	want := strings.Replace(stamp.ReplaceAllString(string(body), ".second"), "opus, $0.12:", "opus, $0.42:", 1)
	if want == string(body) || !strings.Contains(stamp.ReplaceAllString(w.calls(), ".second"), "pr edit 9 --body "+want) {
		t.Errorf("the PR's section does not show the second read's total; want the body\n%s\ncalls:\n%s", want, w.calls())
	}
}

// Before the push, ship runs each test a ticked clause names, without
// -short, and refuses, naming it, when one fails or matches no test; a run that cannot start
// pushes anyway and says the tests did not run (sdlc-gtj.3, R29).
func TestScenarioShipRunsClauseTests(t *testing.T) {
	const body = "Ship runs the clause tests.\n\nMeets R29.\n\n- [x] ship reviews first. `TestRed` `TestLong` `TestNone`\n- [ ] not ticked. `TestUnticked`\n"
	w, bead := gateWorld(t, `{"findings":0}`)
	w.write("work/go.mod", "module w\n\ngo 1.21\n")
	w.write("work/cmd/sdlc/x_test.go", `package main

import "testing"

func TestRed(t *testing.T) { t.Fatal("red") }

func TestLong(t *testing.T) {
	if testing.Short() {
		t.Skip("a scenario")
	}
	t.Fatal("ran without -short")
}

func TestUnticked(t *testing.T) { t.Fatal("unticked ran") }
`)
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "tests")
	ship := func() (string, error) {
		return w.sdlc(body, "ship", "--closes", bead, "--title", "feat: ship gates the push")
	}
	got, err := ship()
	if err == nil || !strings.Contains(got, "a ticked clause's test fails: TestLong, TestRed; a ticked clause names no test in this repo: TestNone") || strings.Contains(got, "TestUnticked") {
		t.Fatalf("ship did not refuse naming each failing ticked test: %v\n%s", err, got)
	}
	if strings.Contains(w.calls(), "pr create") {
		t.Error("a refused ship opened the PR")
	}
	if rev, _ := w.run(w.dir, "", "git", "--git-dir=origin.git", "rev-parse", bead+"-gate"); !strings.Contains(rev, "fatal") {
		t.Error("a refused ship pushed the branch")
	}
	w.git("rm", "-q", "go.mod")
	w.git("commit", "-q", "-m", "no module")
	got, err = ship()
	if err != nil || !strings.Contains(got, "clause tests did not run: ") || !strings.Contains(w.calls(), "pr create") {
		t.Fatalf("a test run that cannot start stopped the ship, or went unsaid: %v\n%s", err, got)
	}
}

// Ship runs each ticked clause's test the branch adds on origin/main, with
// the branch's test files, and refuses one that passes there as
// under-specified, unless --despite 'tests: <why>' declines it; one that
// does not build there fails there; a run that cannot start ships and says
// so. No worktree of origin/main is left (sdlc-gtj.4, R29).
func TestScenarioShipRedBeforeGreen(t *testing.T) {
	const body = "Ship sees each test red first.\n\nMeets R29.\n\n- [x] ship reviews first. `TestGreen`\n"
	setup := func(t *testing.T, mainHasModule bool, test string) *world {
		t.Helper()
		w, bead := gateWorld(t, `{"findings":0}`)
		if mainHasModule {
			w.git("switch", "-q", "main")
			w.write("work/go.mod", "module w\n\ngo 1.21\n")
			w.write("work/cmd/sdlc/main.go", "package main\n\nfunc main() {}\n")
			w.git("add", "-A")
			w.git("commit", "-q", "-m", "module")
			w.git("push", "-q", "origin", "main")
			w.git("switch", "-q", bead+"-gate")
			w.git("rebase", "-q", "main")
		}
		w.write("work/go.mod", "module w\n\ngo 1.21\n")
		w.write("work/cmd/sdlc/main.go", "package main\n\nfunc main() {}\n\nfunc built() bool { return true }\n")
		w.write("work/cmd/sdlc/x_test.go", "package main\n\nimport (\n\t\"os\"\n\t\"os/exec\"\n\t\"strings\"\n\t\"testing\"\n)\n\nvar _, _, _ = os.Getenv, exec.Command, strings.Contains\n\nfunc TestGreen(t *testing.T) {\n"+test+"\n}\n")
		w.git("add", "-A")
		w.git("commit", "-q", "-m", "tests")
		w.write("gh/pr-view-"+bead+"-gate", strings.Replace(pull(9, ""), "{", `{"headRefOid":"`+w.git("rev-parse", "HEAD")+`",`, 1))
		t.Cleanup(func() {
			if list := w.git("worktree", "list"); strings.Count(list, "\n") > 0 {
				t.Errorf("a worktree of origin/main is left:\n%s", list)
			}
		})
		return w
	}
	ship := func(w *world, despite ...string) (string, error) {
		args := append(make([]string, 0, 5+2*len(despite)), "ship", "--closes", beadID, "--title", "feat: ship gates the push")
		for _, d := range despite {
			args = append(args, "--despite", d)
		}
		return w.sdlc(body, args...)
	}
	t.Run("passes on main", func(t *testing.T) {
		w := setup(t, true, "")
		got, err := ship(w)
		if err == nil || !strings.Contains(got, "red before green") || !strings.Contains(got, "under-specified: TestGreen") || strings.Contains(w.calls(), "pr create") {
			t.Fatalf("ship did not refuse a test that passes on origin/main: %v\n%s", err, got)
		}
		got, err = ship(w, "tests: a refactor keeps behaviour")
		if err != nil || !strings.Contains(got, "TestGreen pass on origin/main; declined: a refactor keeps behaviour") || !strings.Contains(w.calls(), "pr create") {
			t.Fatalf("--despite 'tests: …' did not ship it: %v\n%s", err, got)
		}
		// a later push that changes no clause test runs none on main (R40)
		w.write("gh/pr-list-open", `[{"number":9}]`)
		w.fixed("cmd/sdlc/main.go")
		got, err = ship(w)
		if err != nil || strings.Contains(got, "red before green") {
			t.Fatalf("a later push that changes no test ran red before green, or was refused: %v\n%s", err, got)
		}
	})
	t.Run("ticked on a later push", func(t *testing.T) {
		w := setup(t, true, "")
		got, err := w.sdlc(strings.Replace(body, "- [x]", "- [ ]", 1), "ship", "--closes", beadID, "--title", "feat: ship gates the push")
		if err != nil || strings.Contains(got, "red before green") {
			t.Fatalf("an unticked clause's test was run on main, or the ship refused: %v\n%s", err, got)
		}
		w.write("gh/pr-list-open", `[{"number":9}]`)
		w.fixed("cmd/sdlc/main.go")
		if got, err := ship(w); err == nil || !strings.Contains(got, "under-specified: TestGreen") {
			t.Fatalf("a test first ticked on a later push was never seen red: %v\n%s", err, got)
		}
	})
	t.Run("does not build on main", func(t *testing.T) {
		w := setup(t, true, "\tif !built() {\n\t\tt.Fatal(\"not built\")\n\t}")
		got, err := ship(w)
		if err != nil || !strings.Contains(got, "red before green: TestGreen fail on origin/main") || !strings.Contains(w.calls(), "pr create") {
			t.Fatalf("a test that does not build on origin/main did not ship: %v\n%s", err, got)
		}
	})
	t.Run("cannot start on main", func(t *testing.T) {
		w := setup(t, false, "")
		got, err := ship(w)
		if err != nil || !strings.Contains(got, "red before green not checked: ") || !strings.Contains(w.calls(), "pr create") {
			t.Fatalf("a run on origin/main that cannot start stopped the ship, or went unsaid: %v\n%s", err, got)
		}
	})
	// tidy keeps only a locked worktree, so the run's must be locked while
	// it runs, and removed after, whether the test passed or failed there;
	// the failing one passes on the branch, so ship gets as far as main.
	for name, fail := range map[string]string{"locked while it passes": "", "locked while it fails": "\tif wd, _ := os.Getwd(); strings.Contains(wd, \"sdlc-main-\") {\n\t\tt.Fatal(\"red\")\n\t}"} {
		t.Run(name, func(t *testing.T) {
			w := setup(t, true, "\tout, _ := exec.Command(\"git\", \"worktree\", \"list\", \"--porcelain\").Output()\n\tf, _ := os.OpenFile(os.Getenv(\"WORLD\")+\"/wt\", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)\n\t_, _ = f.Write(out)\n"+fail)
			got, _ := ship(w, "tests: it checks the lock")
			list, _ := os.ReadFile(w.dir + "/wt")
			if !lockedTemp(string(list), "sdlc-main-") {
				t.Errorf("the run's worktree was not locked:\n%s\n%s", list, got)
			}
		})
	}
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

// shipRated ships branch feat as PR 10 changing files, and is what ship said
// and the rating it wrote on the head, or "".
func shipRated(t *testing.T, w *world, files string) (said, rating string) {
	t.Helper()
	const shape = "Ship checks the title.\n\nMeets R1.\n\n- [x] ship rates it. `TestShip`\n"
	_, bead := w.epic()
	w.bd("update", bead, "--acceptance", "ship rates it.")
	w.git("switch", "-q", "-C", "feat")
	view := strings.Replace(pull(10, ""), `"files":[{"path":"cmd/x.go","additions":10}]`, `"files":`+files, 1)
	w.write("gh/pr-view-feat", strings.Replace(view, "{", `{"headRefOid":"`+w.git("rev-parse", "HEAD")+`",`, 1))
	said, err := w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship rates it")
	if err != nil {
		t.Fatalf("got %v\n%s", err, said)
	}
	_, rating, _ = strings.Cut(w.calls(), "context=sdlc/review -f description=")
	rating, _, _ = strings.Cut(rating, "\n")
	return said, rating
}

// Ship rates a PR by its lines of code alone, with no snipe on PATH, and a
// slow write of the rating (2.5s) still lands (sdlc-sow.19, sdlc-b9um.2).
func TestScenarioShipRatesByLines(t *testing.T) {
	for _, tt := range []struct{ files, want string }{
		{`[{"path":"cmd/x.go","additions":40}]`, "low: it changes 40 lines of code"},
		{`[{"path":"cmd/x.go","additions":30},{"path":"cmd/x_test.go","deletions":4}]`, "medium: it changes 30 lines of code, and it deletes test lines"},
	} {
		t.Run(tt.want, func(t *testing.T) {
			w := newWorld(t)
			w.without("snipe")
			w.write("gh/slow", "")
			said, rating := shipRated(t, w, tt.files)
			if strings.Contains(said, "not rated") || rating != tt.want {
				t.Errorf("rating = %q, want %q\n%s", rating, tt.want, said)
			}
		})
	}
}

// Ship pushes nothing while the pre-push review has a P1 that is neither
// fixed nor declined; declined with --despite, it pushes and the body
// carries the why; a review that finds none, or cannot run, pushes too
// (sdlc-c6t.3).
func TestScenarioShipRefusesUnreviewed(t *testing.T) {
	setup := gateWorld
	pushed := func(w *world, bead string) bool {
		rev, _ := w.run(w.dir, "", "git", "--git-dir=origin.git", "rev-parse", "--verify", "-q", bead+"-gate")
		return rev == w.git("rev-parse", "HEAD")
	}

	t.Run("declined", func(t *testing.T) {
		w, bead := setup(t, `{"path":"cmd/x.go","line":2,"severity":"P1","title":"the gate leaks","body":"it does"}`)
		got, err := w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship gates the push")
		if err == nil || pushed(w, bead) || !strings.Contains(got, "P1 cmd/x.go:2 the gate leaks\n  it does\nreview: $0.12 ") ||
			!strings.Contains(got, "fix each in a commit, or ship again with --despite '<finding title or clause>: <why it stands>' for each you decline") {
			t.Fatalf("an unanswered P1 did not stop the push: %v\n%s", err, got)
		}
		got, err = w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship gates the push", "--despite", "the gate leaks: it is closed by the caller", "--despite", "gone: no longer printed")
		if err != nil || !pushed(w, bead) {
			t.Fatalf("a declined P1 still stopped the push: %v\n%s", err, got)
		}
		if c := w.calls(); !strings.Contains(c, "## Pre-push review\n\nopus, $0.24: 1 findings, 0 fixed, 1 declined, via cli\nrated medium: it changes 102 lines of code\nsecond-reader did not read: ") || // no dispatch plugin
			!strings.Contains(c, "\n- declined P1 cmd/x.go:2 the gate leaks: it is closed by the caller\n") || strings.Contains(c, "gone") {
			t.Errorf("the body lacks the rating, the declined finding and its why, or keeps a dropped one; calls:\n%s", c)
		}
	})
	t.Run("a later read", func(t *testing.T) {
		w, bead := setup(t, `{"findings":0}`)
		if got, err := w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship gates the push"); err != nil || !pushed(w, bead) {
			t.Fatalf("a read that found none stopped the push: %v\n%s", err, got)
		}
		w.write("gh/pr-list-open", `[{"number":9}]`)
		w.fixed("cmd/y.go")
		readAnswers(w, 0.12, `{"path":"cmd/y.go","line":40,"severity":"P2","title":"a later leak","body":"found on a later read"}`)
		if got, err := w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship gates the push"); err == nil || pushed(w, bead) {
			t.Fatalf("a P2 found on a later read did not stop the push:\n%s", got)
		}
	})
	t.Run("not run", func(t *testing.T) {
		w, bead := setup(t, "")
		e := marshalOrPanic(map[string]any{"type": "result", "total_cost_usd": 0.12, "result": "Looks good to me."}) // no verdict either
		w.write("answer", string(e)+"\n")
		got, err := w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship gates the push")
		if err != nil || !pushed(w, bead) || !strings.Contains(got, "not reviewed: claude printed no findings to read") ||
			!strings.Contains(w.calls(), "## Pre-push review\n\nreview did not run: claude printed no findings to read") || //nolint:dupword // pinned output text
			!strings.Contains(w.calls(), "\n- not judged: ship reviews first.\n") {
			t.Errorf("a review that could not run stopped the push or went unsaid: %v\n%s\ncalls:\n%s", err, got, w.calls())
		}
	})
}

// Ship pushes nothing while make check fails, and prints the failing
// target's last lines (sdlc-c6t.3); after --commit made its commit, it says
// to ship again without it.
func TestScenarioShipRefusesRedCheck(t *testing.T) {
	w := newWorld(t)
	w.write("work/Makefile", "check:\n\t@seq 1 30; echo boom; exit 1\n")
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "make")
	w.git("switch", "-q", "-c", "red")
	got, err := w.sdlc("", "ship", "--closes", "none", "--title", "feat: red check")
	if err == nil || !strings.Contains(got, "not shipped: make check failed:\n") || !strings.Contains(got, "\n30\nboom\n") || strings.Contains(got, "\n11\n") {
		t.Errorf("a red make check did not stop ship with its last 20 lines: %v\n%s", err, got)
	}
	if rev, _ := w.run(w.dir, "", "git", "--git-dir=origin.git", "rev-parse", "--verify", "-q", "red"); rev != "" {
		t.Error("the branch is on origin after a red make check")
	}
	w.write("msg", "feat: red check\n")
	w.write("work/x.txt", "x\n")
	w.git("add", "x.txt")
	if got, err := w.sdlc("", "ship", "--commit", w.dir+"/msg", "--closes", "none", "--title", "feat: red check"); err == nil || !strings.Contains(got, "the commit is made, so ship again with --commit and a new message for a fix") {
		t.Errorf("a red make check after --commit did not say to leave it out: %v\n%s", err, got)
	}
}

func TestScenarioShipRefusesBadBodyBeforePushing(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	w.bd("update", bead, "--acceptance", "the body is not checked when a PR is open.")
	w.git("switch", "-q", "-c", bead+"-bad")
	badBody := "Ship checks the body.\n\nMeets R1.\n\n- [x] test\n"
	got, err := w.sdlc(badBody, "ship", "--closes", bead, "--title", "feat(x): bad body")
	if err == nil {
		t.Fatalf("ship should refuse a body lacking a clause, but got %q", got)
	}
	// one run names every fault: the title's and the body's
	if !strings.Contains(got, "not shipped: the body lacks an acceptance clause of") || !strings.Contains(got, "scope in brackets") {
		t.Errorf("the refusal should name the missing clause and the title's scope, got: %s", got)
	}
	rev, _ := w.run(w.dir, "", "git", "--git-dir=origin.git", "rev-parse", bead+"-bad")
	if rev != "" && !strings.Contains(rev, "fatal") {
		t.Error("the branch should not be on origin after a refused body")
	}
	w.write("gh/pr-list-open", `[{"number":99,"isDraft":false}]`)
	w.write("gh/pr-view-"+bead+"-bad", strings.Replace(pull(99, ""), "{", `{"headRefOid":"`+w.git("rev-parse", "HEAD")+`",`, 1))
	goodGot, goodErr := w.sdlc("", "ship", "--closes", "none", "--title", "feat: already open")
	if goodErr != nil || !strings.HasPrefix(goodGot, "pushed "+bead+"-bad to #99\n") || strings.Contains(w.calls(), "pr edit") {
		t.Fatalf("ship with no body should only push to an already-open PR; got %v\n%s", goodErr, goodGot)
	}
}

// ship, after the push, with every bot benched, has a fresh claude read the
// PR on the model its rating names and posts what it finds on the head it
// pushed (TestPostReview holds how); a review that cannot run posts nothing
// and says why.
func TestScenarioShipPostsClaudeReview(t *testing.T) {
	const shape = "Ship checks the title.\n\nMeets R1.\n\n- [x] ship posts a review. `TestShip`\n"
	e := marshalOrPanic(map[string]any{"type": "result", "duration_ms": 12000, "total_cost_usd": 0.03, "result": `{"path":"cmd/x.go","line":2,"severity":"P2","title":"a wrong sum","body":"x"}`})
	for name, tt := range map[string]struct{ answer, said string }{
		"findings":     {string(e) + "\n", "review: $0.03 "},
		"claude fails": {"", "not reviewed by claude: claude failed (exit status 1)"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			_, bead := w.epic() // no acceptance clause, so the empty diff, rated none, gets no pre-push review
			if tt.answer != "" {
				w.write("answer", tt.answer)
			}
			w.write("state/sdlc/benched.tsv", "cubic\t2999-10-23\tmonthly limit\ncopilot\t2999-10-21\n")
			w.script("claude", noPlugins+`cat > /dev/null
cat "$WORLD/answer"`)
			w.git("switch", "-q", "-c", "feat")
			head := w.git("rev-parse", "HEAD")
			view := strings.Replace(pull(10, ""), `"additions":10`, `"additions":101`, 1) // medium
			w.write("gh/pr-view-feat", strings.Replace(view, "{", `{"headRefOid":"`+head+`",`, 1))
			got, err := w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship posts a review")
			if err != nil || !strings.Contains(got, tt.said) {
				t.Fatalf("got %v\n%s\nwant %q", err, got, tt.said)
			}
			posted, _ := os.ReadFile(w.dir + "/gh/posted")
			if tt.answer == "" {
				if len(posted) > 0 {
					t.Errorf("ship posted a review: %s", posted)
				}
				return
			}
			if argv, _ := os.ReadFile(w.dir + "/consulted-claude"); !strings.Contains(string(argv), "--agent claude --model opus") || !strings.Contains(string(posted), `"commit_id":"`+head+`"`) || !strings.Contains(string(posted), "a wrong sum") {
				t.Errorf("not the model the rating names, or not on the head pushed: %s\n%s", argv, posted)
			}
		})
	}
}

// merge on a green medium PR that sdlc ship opened merges it with no other
// review: its pre-push review stands as the review (R35).
func TestScenarioMergeTakesPrePush(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	w.git("push", "-q", "origin", "feat:main")
	w.write("state/sdlc/benched.tsv", "cubic\t2999-10-23\tmonthly limit\ncopilot\t2999-10-21\n")
	w.write("gh/rating", "medium: it changes 10 lines of code\n")
	w.write("gh/pr-view-7", strings.Replace(pull(7, "Did it.\n\n## Pre-push review\n\nsonnet, $0.24: 0 findings, 0 fixed, 0 declined\n"), `"SUCCESS"}]`, `"SUCCESS"},{"context":"sdlc/review","state":"SUCCESS"}]`, 1))
	if got, err := w.sdlc("", "merge", "7"); err != nil || !strings.Contains(got, "merged #7") {
		t.Fatalf("got %v\n%s", err, got)
	}
	if strings.Contains(w.calls(), "pr comment 7") {
		t.Errorf("merge asked a bot or noted no review; calls:\n%s", w.calls())
	}
}

// A green PR with a bot's finding unreplied is not the banner's merge: its
// Next is to answer the finding, and merge refuses it for the same reason
// (sdlc-8okz.2, R39). When the threads read fails or hangs, the banner
// names merge as it would without threads, within its wait.
func TestScenarioBannerNamesUnansweredFinding(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	reviewed := strings.Replace(pull(7, "Did it.\n\n## Pre-push review\n\nsonnet, $0.24: 0 findings, 0 fixed, 0 declined\n"), `"SUCCESS"}]`, `"SUCCESS"},{"context":"sdlc/review","state":"SUCCESS"}]`, 1)
	w.write("state/sdlc/benched.tsv", "cubic\t2999-10-23\tmonthly limit\ncopilot\t2999-10-21\n")
	w.write("gh/rating", "medium: it changes 10 lines of code\n")
	w.write("gh/pr-list-open", "["+reviewed+"]")
	w.write("gh/pr-view-7", reviewed)
	w.write("gh/threads", `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"path":"cmd/x.go","comments":{"nodes":[{"author":{"login":"cubic-dev-ai"}}]},"opener":{"nodes":[{"body":"a wrong sum"}]}}]}}}}}`)
	const reason = "the finding on cmd/x.go by cubic-dev-ai has no reply and is not resolved"
	got, err := w.sdlc("")
	must(t, err)
	if !strings.Contains(got, "  →  answer the findings on #7") || !strings.Contains(got, reason) {
		t.Errorf("want the banner to answer the finding on #7, %s; got\n%s", reason, got)
	}
	if got, err := w.sdlc("", "merge", "7"); err == nil || !strings.Contains(got, reason) {
		t.Errorf("want merge refused because %s; got %v\n%s", reason, err, got)
	}
	for _, f := range []string{"gh/threads-fails", "gh/threads-hang"} {
		w.write(f, "")
		start := time.Now()
		got, err := w.sdlc("")
		must(t, err)
		if !strings.Contains(got, "  →  merge #7") || time.Since(start) > 10*time.Second {
			t.Errorf("with %s, want merge #7 as without threads, inside the wait; took %s, got\n%s", f, time.Since(start), got)
		}
		must(t, os.Remove(w.dir+"/"+f))
	}
}

func TestScenarioSweep(t *testing.T) {
	t.Run("merges and builds", sweepMergesAndBuilds)
	t.Run("a replay gates the merge", sweepReplayGatesMerge)
	// a builder's limit is --minutes, 90 by default, or what -t has left if
	// shorter; a bead's estimate neither sets it nor skips the bead (sdlc-kmjg.8)
	for name, tt := range map[string]struct {
		estimate string
		args     []string
		want     string
	}{
		"no estimate gets 90 minutes": {"", nil, "Build it: building, limit 1h30m0s\n"},
		"an estimate sets no limit":   {"180", []string{"-t", "2h"}, "Build it: building, limit 1h30m0s\n"},
		"-t shortens the limit":       {"", []string{"-t", "1h"}, "Build it: building, limit 1h0m0s\n"},
		"--minutes sets the limit":    {"60", []string{"--minutes", "10"}, "Build it: building, limit 10m0s\n"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			_, bead := w.epic()
			if tt.estimate != "" {
				w.bd("update", bead, "--estimate", tt.estimate)
			}
			w.script("claude", noPlugins+"cat > /dev/null\n")
			got, err := w.sdlc("", append([]string{"sweep"}, tt.args...)...)
			if err != nil || !strings.Contains(got, bead+" "+tt.want) {
				t.Fatalf("got %v, want %q in:\n%s", err, tt.want, got)
			}
		})
	}
}

// A bead whose replay is too long for its builder names it, and the sweep
// runs it on the PR before the merge, with a limit of its own: it posts the
// reading on the PR, merges when it met the criteria, and leaves the PR for
// dk when it missed or ran past its limit. A reading already posted at the
// PR's head stands, so a missed one is not run again until a push. After a
// replay the merge reads the PR again, as the replay may run an hour
// (sdlc-e5w7; mnemd #747 merged before its replay showed precision fall).
func sweepReplayGatesMerge(t *testing.T) {
	for name, tt := range map[string]struct {
		before, exit, comments string
		replay                 string // the Replay line, else one that runs before and exit
		args                   []string
		ran, met, merged       bool
		want                   string
	}{
		// the merge reads the PR again after an hour's replay: main moved
		"behind after its replay waits": {exit: "$(echo 3 > \"$WORLD/gh/behind\"; echo 0)", ran: true, met: true, want: "replay of @B@ met; waiting: it is 3 commits behind main"},
		// a child left running neither holds the replay open nor outlives it
		"a child left running is stopped":     {before: `(sleep 6; touch "$WORLD/outlived") & `, exit: "0", ran: true, merged: true, want: "replay of @B@ met; merged"},
		"met merges":                          {exit: "0", ran: true, merged: true, want: "replay of @B@ met; merged"},
		"missed is left for dk":               {exit: "1", ran: true, want: "left for dk: the replay of @B@ missed its criteria: precision 0.670"},
		"past its limit is left":              {exit: "$(sleep 30; echo 0)", args: []string{"--replay", "1s"}, ran: true, want: "left for dk: the replay of @B@ missed its criteria: stopped at its limit, 1s"},
		"a reading at its head stands":        {exit: "0", comments: "Replay of @B@ at @SHA@: missed its criteria", want: "left for dk: the replay of @B@ missed its criteria at its head"},
		"a reading at an older head does not": {exit: "0", comments: "Replay of @B@ at 0123456: missed its criteria", ran: true, merged: true, want: "replay of @B@ met; merged"},
		// cc-plugins #620 and #622: prose on the Replay line is not run as shell
		"prose names no command and is held": {replay: "Replay: the comment's command exits 0 when the cut holds", want: "left for dk: the Replay line of @B@ names no command in backticks, so none ran: the comment's command exits 0 when the cut holds"},
		"prose after the command is not run": {replay: "Replay: `pwd > \"$WORLD/replayed\"; echo precision 0.670; exit 0` exits 0 when precision holds", ran: true, merged: true, want: "replay of @B@ met; merged"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			_, bead := w.epic()
			if tt.replay == "" {
				tt.replay = "Replay: `" + tt.before + "pwd > \"$WORLD/replayed\"; echo precision 0.670; exit " + tt.exit + "`"
			}
			w.bd("update", bead, "--acceptance", "- [ ] precision holds at 0.76.\n"+tt.replay)
			w.branch()
			sha := w.git("rev-parse", "feat")
			sub := strings.NewReplacer("@B@", bead, "@SHA@", sha[:7])
			w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
			w.write("state/sdlc/benched.tsv", "cubic\t2999-10-23\tmonthly limit\ncopilot\t2999-10-21\n")
			w.write("gh/rating", "medium: it changes 10 lines of code\n")
			view := strings.Replace(pullMedium(5, "Did it.\n\n## Pre-push review\n\nsonnet, $0.24: 0 findings, 0 fixed, 0 declined\n\nCloses: "+bead+"\n"), `"SUCCESS"}]`, `"SUCCESS"},{"context":"sdlc/review","state":"SUCCESS"}]`, 1)
			view = strings.Replace(view, `"number":5,`, fmt.Sprintf(`"number":5,"headRefOid":%q,"comments":[{"body":%q}],`, sha, sub.Replace(tt.comments)), 1)
			w.write("gh/pr-view-5", view)
			got, err := w.sdlc("", append([]string{"sweep", "-t", "0"}, tt.args...)...)
			if want := sub.Replace(tt.want); err != nil || !strings.Contains(got, "#5 feat: x: "+want) {
				t.Fatalf("got %v\n%s\nwant the line #5 feat: x: %s", err, got, want)
			}
			if tt.before != "" {
				time.Sleep(7 * time.Second) // past exec's WaitDelay, 5s
				if exists(w.dir + "/outlived") {
					t.Error("a child the replay left running outlived it")
				}
			}
			ran, _ := os.ReadFile(w.dir + "/replayed")
			if tt.ran != strings.Contains(string(ran), "/.claude/worktrees/replay-feat") {
				t.Errorf("want the replay run (%v) in a worktree at the PR's branch; ran in %q", tt.ran, ran)
			}
			calls := w.calls()
			if tt.merged != strings.Contains(calls, "pr merge 5") {
				t.Errorf("want #5 merged: %v; calls:\n%s", tt.merged, calls)
			}
			verdict := map[bool]string{true: "met", false: "missed"}[tt.merged || tt.met]
			if posted := strings.Contains(calls, "pr comment 5 --body Replay of "+bead+" at "+sha[:7]+": "+verdict+" its criteria"); posted != tt.ran || tt.ran && !strings.Contains(calls, "precision 0.670") {
				t.Errorf("want the reading posted on #5 (%v) as %s, with what the replay printed; calls:\n%s", tt.ran, verdict, calls)
			}
		})
	}
}

func sweepMergesAndBuilds(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	w.branch()
	w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
	// #5 is rated medium and sdlc ship opened it: its pre-push review stands
	// as its review while every bot is benched, so the sweep asks no one (R35)
	w.write("state/sdlc/benched.tsv", "cubic\t2999-10-23\tmonthly limit\ncopilot\t2999-10-21\n")
	w.write("gh/rating", "medium: it changes 10 lines of code\n")
	w.write("gh/pr-view-5", strings.Replace(pull(5, "Did it.\n\n## Pre-push review\n\nsonnet, $0.24: 0 findings, 0 fixed, 0 declined\n"), `"SUCCESS"}]`, `"SUCCESS"},{"context":"sdlc/review","state":"SUCCESS"}]`, 1))
	w.write("gh/pr-list-built", `[{"number":8,"headRefName":"`+bead+`-it"}]`)
	w.write("gh/pr-view-8", pull(8, ""))
	w.script("claude", `case "$*" in plugin*--json) echo '[{"id":"sdlc@sdlc","enabled":true},{"id":"boot@cc-plugins","enabled":true},{"id":"off@x","enabled":false}]'; exit;; plugin*) exit;; esac
`+"echo \"$*\" > \"$WORLD/argv\"\necho \"$SDLC_HEADLESS\" > \"$WORLD/headless\"\necho \"${MNEMD_SHOW-unset}\" > \"$WORLD/mnemd-show\"\necho \"$CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS\" > \"$WORLD/bgwait\"\ncat > \"$WORLD/prompt\"\ngit switch -q -c "+bead+"-it\ngit commit -q --allow-empty -m built\ncp \"$WORLD/gh/pr-list-built\" \"$WORLD/gh/pr-list-open\"\n")
	got, err := w.sdlc("", "sweep", "--builder", "haiku", "--dollars", "1.5")
	if want := "#5 feat: x: merged\n" + bead + " Build it: building, limit 1h30m0s\n" + bead + " Build it: haiku: shipped as #8\n#8 feat: x: merged\nno bead left to build"; err != nil || got != want {
		t.Fatalf("got %v\n%s\nwant\n%s", err, got, want)
	}
	if !strings.Contains(w.calls(), "pr merge 5 --squash") {
		t.Errorf("gh was not asked to merge #5; calls:\n%s", w.calls())
	}
	if c := w.calls(); strings.Contains(c, "pr comment 5") || strings.Contains(c, "review --pr 5") {
		t.Errorf("the sweep asked a reviewer for #5; calls:\n%s", c)
	}
	if p, _ := os.ReadFile(w.dir + "/prompt"); !strings.Contains(string(p), "sdlc ship --commit <file> --closes "+bead) {
		t.Errorf("the builder was not told to ship the bead: %s", p)
	}
	if a, _ := os.ReadFile(w.dir + "/argv"); !strings.Contains(string(a), "--model haiku --max-budget-usd 1.50") {
		t.Errorf("the builder was not run as haiku with the sweep's dollar limit: %s", a)
	}
	// a headless builder starts with sdlc's plugins only, no MCP servers,
	// and no banner
	if a, _ := os.ReadFile(w.dir + "/argv"); !strings.Contains(string(a), `--strict-mcp-config --settings {"enabledPlugins":{"boot@cc-plugins":false}}`) {
		t.Errorf("the builder was not started without the plugins it does not use: %s", a)
	}
	if m, _ := os.ReadFile(w.dir + "/mnemd-show"); string(m) != "unset\n" {
		t.Errorf("a builder uses its nugs, so it runs without MNEMD_SHOW, got %q", m)
	}
	if h, _ := os.ReadFile(w.dir + "/bgwait"); string(h) != "0\n" {
		t.Errorf("a builder's background ship must outlive claude -p's wait, so the ceiling is 0, got %q", h)
	}
	if h, _ := os.ReadFile(w.dir + "/headless"); string(h) != "1\n" {
		t.Errorf("the builder was not told it is headless: %q", h)
	}
	if w.git("branch", "--show-current") != "main" {
		t.Error("the sweep left the checkout off main")
	}
}

// A PR that is otherwise ready stays open while its local branch holds commits
// its head lacks, as a builder stopped after it shipped leaves them, and the
// sweep says so; it merges once they are dropped or pushed. A branch it cannot
// compare stays open too (sdlc-9n2v).
func TestScenarioSweepHoldsUnpushedCommits(t *testing.T) {
	w := newWorld(t)
	w.branch()
	w.write("gh/pr-list-open", `[{"number":8,"isDraft":false}]`)
	merges := func() int { return strings.Count(w.calls(), "pr merge 8") }
	sweep := func(want string, merged int) {
		t.Helper()
		w.write("gh/pr-view-8", pull(8, "")) // open again for each sweep
		got, err := w.sdlc("", "sweep", "-t", "0")
		if err != nil || !strings.Contains(got, want) || merges() != merged {
			t.Fatalf("got %v, %d merges, want %d and %q in:\n%s", err, merges(), merged, want, got)
		}
	}
	unpushed := func() {
		t.Helper()
		w.git("switch", "-q", "feat")
		w.git("commit", "-q", "--allow-empty", "-m", "not pushed")
		w.git("switch", "-q", "main")
	}
	const held = "#8 feat: x: left for dk: its local branch feat holds 1 commit its head lacks: push or drop it"

	unpushed()
	sweep(held, 0)
	w.git("branch", "-f", "feat", "origin/feat") // dropped
	sweep("#8 feat: x: merged", 1)

	unpushed()
	sweep(held, 1)
	w.must(w.work, "git", "push", "-q", "origin", "feat") // pushed
	sweep("#8 feat: x: merged", 2)

	unpushed()
	w.must(w.work, "git", "remote", "set-url", "origin", w.dir+"/gone.git")
	sweep("#8 feat: x: left for dk: its local branch feat not compared with its head: ", 2)
}

// An epic whose beads have all closed is checked by a session given only
// the epic, once; the gap bead it files is built in the same sweep
// (sdlc-2o8).
func TestScenarioSweepChecksEpic(t *testing.T) {
	w := newWorld(t)
	epic, bead := w.epic()
	w.bd("close", bead)
	w.write("gh/pr-list-open", `[]`)
	w.script("claude", noPlugins+`p=$(cat)
case "$p" in "Check epic"*) echo "$p" > "$WORLD/check-prompt"; echo >> "$WORLD/checks"; bd create "Fill the gap" --parent `+epic+` --silent > "$WORLD/gap";;
*) echo "$p" | head -1 >> "$WORLD/built";; esac
`)
	got, err := w.sdlc("", "sweep")
	gap, _ := os.ReadFile(w.dir + "/gap")
	g := strings.TrimSpace(string(gap))
	want := epic + " Ship it: checking\n" + epic + " Ship it: opus: gaps filed: " + g + "\n" + g + " Fill the gap: building, limit 1h30m0s\n"
	if err != nil || g == "" || !strings.HasPrefix(got, want) {
		t.Fatalf("got %v\n%s\nwant it to start\n%s", err, got, want)
	}
	if p, _ := os.ReadFile(w.dir + "/check-prompt"); !strings.Contains(string(p), "bd show "+epic) || strings.Contains(string(p), bead) {
		t.Errorf("the checker was not given the epic alone:\n%s", p)
	}
	if c, _ := os.ReadFile(w.dir + "/checks"); len(c) != 1 {
		t.Errorf("the epic was checked %d times, want once:\n%s", len(c), got)
	}
	if b, _ := os.ReadFile(w.dir + "/built"); !strings.Contains(string(b), g) {
		t.Errorf("the gap bead was not built: %q", b)
	}
}

// An epic whose checker finds its work has not yet run is kept open with a
// dated comment, which the sweep prints as still open, and it gets no check
// before that date; a comment whose date does not parse is a check that did
// nothing, and the next sweep checks the epic again (sdlc-qbyb).
func TestScenarioSweepKeepsEpicOpen(t *testing.T) {
	w := newWorld(t)
	epic, bead := w.epic()
	w.bd("close", bead)
	w.write("gh/pr-list-open", `[]`)
	w.write("kept", "kept open until "+time.Now().AddDate(0, 0, 2).Format(time.DateOnly)+": the learn pass has not run since the epic merged.")
	w.script("claude", noPlugins+`p=$(cat)
case "$p" in "Check epic"*) echo >> "$WORLD/checks"; bd comments add `+epic+` "$(cat "$WORLD/kept")" >/dev/null;; esac
`)
	checks := func() int {
		c, _ := os.ReadFile(w.dir + "/checks")
		return len(c)
	}
	got, err := w.sdlc("", "sweep")
	if want := epic + " Ship it: opus: still open: the learn pass has not run since the epic merged.\n"; err != nil || !strings.Contains(got, want) || checks() != 1 {
		t.Fatalf("got %v, %d checks\n%s\nwant one check and\n%s", err, checks(), got, want)
	}
	got, err = w.sdlc("", "sweep")
	if err != nil || checks() != 1 || !strings.Contains(got, epic+" Ship it: skipped, kept open until ") {
		t.Fatalf("an epic kept open until a later day was checked again before it: %v, %d checks\n%s", err, checks(), got)
	}
	// a bd that cannot read the comments holds the check: it may be before the day
	w.script("bd", `case "$*" in "comments `+epic+` --json") echo "bd: database is locked" >&2; exit 1;; esac; PATH=${PATH#"$WORLD/bin:"} exec bd "$@"`)
	got, err = w.sdlc("", "sweep")
	if err != nil || checks() != 1 || !strings.Contains(got, epic+" Ship it: skipped, its comments not read: ") {
		t.Fatalf("an epic whose comments were not read was checked: %v, %d checks\n%s", err, checks(), got)
	}
	must(t, os.Remove(w.dir+"/bin/bd"))

	w.write("kept", "kept open until the pass runs: the learn pass has not run.")
	w.bd("comments", "add", epic, "kept open until soon: the learn pass has not run.")
	got, _ = w.sdlc("", "sweep")
	if want := epic + " Ship it: opus: checked, but neither closed nor filed a bead"; !strings.Contains(got, want) || checks() != 2 {
		t.Fatalf("got %d checks\n%s\nwant a second check and\n%s", checks(), got, want)
	}
	if _, err = w.sdlc("", "sweep"); checks() != 3 {
		t.Errorf("an epic whose comment names no date was not checked again: %v, %d checks", err, checks())
	}
}

// wordsWorld is a world whose epic's one bead names card.txt as its golden
// file and has merged as #11, which added card.txt's three lines; voice, when
// not "", is docs/voice.md on main. claude, as the cold reader, answers
// $WORLD/flags; as the checker it counts its run and closes the epic; as a
// builder it keeps the bead it was given.
func wordsWorld(t *testing.T, voice string, golden bool) (w *world, epic, id string) {
	t.Helper()
	w = newWorld(t)
	epic, id = w.epic()
	if golden {
		w.bd("update", id, "--acceptance", "It says \"Welcome back\".\nGolden: `card.txt`")
	}
	w.bd("close", id)
	if voice != "" {
		w.write("work/docs/voice.md", voice)
	}
	w.write("work/card.txt", "Welcome back\nYour notes are saved\nSee you soon\n")
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "feat: the card greets the user (#11)")
	// another epic's PR adds lines to the same file, one with a line's text
	// this epic wrote, which are not this epic's to review
	w.write("work/card.txt", "Welcome back\nYour notes are saved\nSee you soon\nAnother epic's line\nWelcome back\n")
	w.git("commit", "-q", "-am", "feat: another epic's card line (#12)")
	w.git("push", "-q", "origin", "main")
	w.write("gh/pr-list-open", `[]`)
	w.write("gh/pr-list-merged", `[{"number":11,"title":"feat: the card greets the user","baseRefName":"main","body":"Closes: `+id+`\n"}]`)
	w.write("flags", `[{"line":"card.txt:2: Your notes are saved","why":"the guide never says notes","instead":"Your words are kept"}]`)
	w.script("claude", noPlugins+`p=$(cat)
case "$p" in "You read lines a client's user"*) echo x >> "$WORLD/word-reads"; printf %s "$p" > "$WORLD/words-prompt"; [ -e "$WORLD/read-fails" ] && exit 1
  printf '%s\n' "{\"type\":\"result\",\"total_cost_usd\":0.05,\"result\":$(jq -Rs . < "$WORLD/flags")}";;
"Check epic"*) echo x >> "$WORLD/checks"; bd close `+epic+` >/dev/null;;
*) echo "$p" | head -1 >> "$WORLD/built";; esac
`)
	return w, epic, id
}

// children is the beads under id, any status.
func (w *world) children(id string) []bead {
	w.t.Helper()
	var bs []bead
	must(w.t, json.Unmarshal([]byte(w.bd("list", "--parent", id, "--all", "--json")), &bs))
	return bs
}

// After an epic's last bead merges, in a repo with docs/voice.md, the
// sweep's epic check files one needs-dk bead under it listing each line its
// merged PRs added to the golden files its beads name, read cold against the
// voice file first; the epic waits on it, other beads still build, and once
// dk closes it the epic is checked and closes, with no second review.
func TestScenarioSweepReviewsWords(t *testing.T) {
	w, epic, _ := wordsWorld(t, "Hi, good to see you.\n", true)
	got, err := w.sdlc("", "sweep")
	var words *bead
	for _, b := range w.children(epic) {
		if isWords(b, epic) {
			words = &b
		}
	}
	title := "review the words " + epic + " shows the client's user (3 lines)"
	if err != nil || words == nil || words.Title != title || !strings.Contains(got, epic+" Ship it: opus: held for dk: "+words.ID+" "+title) {
		t.Fatalf("got %v\n%s\nwant the words review filed: %+v", err, got, words)
	}
	if !slices.Contains(words.Labels, "needs-dk") {
		t.Errorf("the review is not dk's: %v", words.Labels)
	}
	for _, want := range []string{"- card.txt:1: Welcome back\n", "- card.txt:2: Your notes are saved\n  flagged: the guide never says notes; it would read: Your words are kept\n", "- card.txt:3: See you soon\n", "cold read: $0.05, fable: flagged 1 of 3 lines"} {
		if !strings.Contains(words.Description, want) {
			t.Errorf("the review's body lacks %q:\n%s", want, words.Description)
		}
	}
	if strings.Contains(words.Description, "Another epic's line") || strings.Contains(words.Description, "card.txt:5") {
		t.Errorf("the review lists a line another epic wrote:\n%s", words.Description)
	}
	if p, _ := os.ReadFile(w.dir + "/words-prompt"); !strings.Contains(string(p), "Hi, good to see you.") || !strings.Contains(string(p), "card.txt:2: Your notes are saved") {
		t.Errorf("the cold read was not given the voice guide and the lines:\n%s", p)
	}
	if _, err := os.Stat(w.dir + "/checks"); err == nil {
		t.Errorf("the epic was checked while its words wait on dk:\n%s", got)
	}
	if s := w.bd("show", epic, "--json"); strings.Contains(s, `"status": "closed"`) || strings.Contains(s, `"status":"closed"`) {
		t.Errorf("the epic closed while its words wait on dk")
	}
	if st, err := w.sdlc("", "status"); err != nil || !strings.Contains(st, "\n"+epic+" waits on dk: review the words it shows the client's user (3 lines)") {
		t.Errorf("sdlc status: %v\n%s", err, st)
	}
	// no build waits on the words: a bead started by hand starts, and the sweep builds another
	started := w.bd("create", "Started by hand", "--parent", epic, "--silent")
	if out, err := w.sdlc("", "start", started); err != nil || !strings.Contains(out, "on branch "+started+"-") {
		t.Errorf("sdlc start with the words open: %v\n%s", err, out)
	}
	other := w.bd("create", "Other epic", "-t", "epic", "--description", "Goal: y.", "--silent")
	swept := w.bd("create", "Swept next", "--parent", other, "--silent")
	got, err = w.sdlc("", "sweep")
	if b, _ := os.ReadFile(w.dir + "/built"); err != nil || !strings.Contains(string(b), swept) {
		t.Errorf("the sweep did not build %s with the words open: %v\n%s\nbuilt: %s", swept, err, got, b)
	}
	// dk closes the review; the epic is checked and closes, with no second review
	w.bd("close", words.ID, started, swept, other)
	if got, err = w.sdlc("", "sweep"); err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	if c, _ := os.ReadFile(w.dir + "/checks"); len(c) != 2 {
		t.Errorf("the epic was checked %d times once its words closed, want once:\n%s", len(c)/2, got)
	}
	n := 0
	for _, b := range w.children(epic) {
		if isWords(b, epic) {
			n++
		}
	}
	if r, _ := os.ReadFile(w.dir + "/word-reads"); n != 1 || len(r) != 2 {
		t.Errorf("%d reviews and %d reads, want one of each:\n%s", n, len(r)/2, got)
	}
}

// Once dk closes an epic's words review, a gap bead its checker files that
// adds a line to a golden file gets a second review listing that line
// alone, before the epic closes; when dk closes that one too, the epic is
// checked and closes with no third (sdlc-qxy1).
func TestScenarioSweepReviewsWordsAGapAdds(t *testing.T) {
	w, epic, id := wordsWorld(t, "Hi.\n", true)
	first := func() *bead {
		for _, b := range w.children(epic) {
			if isWords(b, epic) && b.Status != statusClosed {
				return &b
			}
		}
		return nil
	}
	got, err := w.sdlc("", "sweep")
	r := first()
	if err != nil || r == nil {
		t.Fatalf("want the first review filed: %v\n%s\n%+v", err, got, r)
	}
	w.bd("close", r.ID)
	// the checker files a gap bead the first time, and closes the epic after
	w.script("claude", noPlugins+`p=$(cat)
case "$p" in "You read lines a client's user"*) echo x >> "$WORLD/word-reads"; printf '%s\n' '{"type":"result","total_cost_usd":0.05,"result":"[]"}';;
"Check epic"*) echo x >> "$WORLD/checks"; if [ -e "$WORLD/gap" ]; then bd close `+epic+` >/dev/null; else bd create "Say goodbye" --parent `+epic+` --acceptance 'Golden: `+"`card.txt`"+`' --silent > "$WORLD/gap"; fi;;
*) echo "$p" | head -1 >> "$WORLD/built";; esac
`)
	if got, err = w.sdlc("", "sweep"); err != nil {
		t.Logf("sweep after the first review: %v\n%s", err, got)
	}
	gapID, _ := os.ReadFile(w.dir + "/gap")
	gap := strings.TrimSpace(string(gapID))
	if gap == "" {
		t.Fatalf("the checker filed no gap:\n%s", got)
	}
	// the gap merges as #13, adding one line to card.txt
	w.write("work/card.txt", "Welcome back\nYour notes are saved\nSee you soon\nAnother epic's line\nWelcome back\nGoodbye for now\n")
	w.git("commit", "-q", "-am", "feat: the card says goodbye (#13)")
	w.git("push", "-q", "origin", "main")
	w.write("gh/pr-list-merged", `[{"number":11,"title":"feat: the card greets the user","baseRefName":"main","body":"Closes: `+id+`\n"},{"number":13,"title":"feat: the card says goodbye","baseRefName":"main","body":"Closes: `+gap+`\n"}]`)
	w.bd("close", gap, "--force") // the sweep claimed it to build
	got, err = w.sdlc("", "sweep")
	second := first()
	title := "review the words " + epic + " shows the client's user (1 line)"
	if err != nil || second == nil || second.Title != title || !strings.Contains(got, "held for dk: "+second.ID+" "+title) {
		t.Fatalf("want a second review of the gap's line: %v\n%s\n%+v", err, got, second)
	}
	if !strings.Contains(second.Description, "- card.txt:6: Goodbye for now\n") || strings.Contains(second.Description, "card.txt:1:") {
		t.Errorf("the second review lists more than the gap's line:\n%s", second.Description)
	}
	if c, _ := os.ReadFile(w.dir + "/checks"); len(c) != 2 {
		t.Errorf("the epic was checked while the gap's words wait on dk:\n%s", got)
	}
	// dk closes it; no line is left unlisted, so the epic is checked and closes
	w.bd("close", second.ID)
	if got, err = w.sdlc("", "sweep"); err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	n := 0
	for _, b := range w.children(epic) {
		if isWords(b, epic) {
			n++
		}
	}
	if s := w.bd("show", epic, "--json"); n != 2 || !strings.Contains(s, `"closed"`) {
		t.Errorf("want two reviews and the epic closed, got %d:\n%s\n%s", n, got, s)
	}
}

// An epic that changed no line in a golden file, or a repo with no
// docs/voice.md, gets no words review and is checked as before; a cold read
// that fails still files the review, saying so, and the engine never
// writes docs/voice.md.
func TestScenarioSweepReviewsWordsOnlyWhereAClientReads(t *testing.T) {
	for name, c := range map[string]struct {
		voice  string
		golden bool
		merged string // the PR that merged the epic's bead, "" for #11, which wrote card.txt
	}{"no voice file": {"", true, ""}, "no golden file": {"Hi.\n", false, ""}, "golden file the epic left alone": {"Hi.\n", true, "13"}} {
		t.Run(name, func(t *testing.T) {
			w, epic, id := wordsWorld(t, c.voice, c.golden)
			if c.merged != "" {
				w.write("gh/pr-list-merged", `[{"number":`+c.merged+`,"title":"feat: x","baseRefName":"main","body":"Closes: `+id+`\n"}]`)
			}
			got, err := w.sdlc("", "sweep")
			if c, _ := os.ReadFile(w.dir + "/checks"); err != nil || len(c) != 2 || strings.Contains(got, "review the words") {
				t.Errorf("want the epic checked as before: %v\n%s", err, got)
			}
			if len(w.children(epic)) != 1 {
				t.Errorf("a bead was filed: %+v", w.children(epic))
			}
		})
	}
	t.Run("cold read fails", func(t *testing.T) {
		w, epic, _ := wordsWorld(t, "Hi.\n", true)
		w.write("read-fails", "")
		got, err := w.sdlc("", "sweep")
		var body string
		for _, b := range w.children(epic) {
			if isWords(b, epic) {
				body = b.Description
			}
		}
		if err != nil || !strings.Contains(body, "cold read failed") || !strings.Contains(body, "- card.txt:2: Your notes are saved\n") {
			t.Errorf("want the review filed with its lines and the failure: %v\n%s\nbody: %s", err, got, body)
		}
		if v := w.git("show", "origin/main:docs/voice.md"); v != "Hi." {
			t.Errorf("docs/voice.md changed: %q", v)
		}
	})
}

// The words review reads the lines of each of this repo's merged PRs that
// closed a bead, and only this repo's: a PR merged in another repo has that
// repo's number. A bd that cannot list the beads before the check holds the
// check, which would otherwise close the epic with no review.
func TestScenarioSweepReviewsWordsOfEachLocalPR(t *testing.T) {
	review := func(w *world, epic string) string {
		for _, b := range w.children(epic) {
			if isWords(b, epic) {
				return b.Description
			}
		}
		return ""
	}
	t.Run("a PR of the same number in another repo", func(t *testing.T) {
		w, epic, id := wordsWorld(t, "Hi.\n", true)
		// this repo's #11 is found only by the bead's own read; the merged list has another repo's #12
		w.write("gh/pr-list-merged", `[]`)
		w.write("gh/pr-list-all", `[{"number":11,"state":"MERGED","mergedAt":"2026-11-01T00:00:00Z","title":"feat: the card greets the user","headRefName":"x","body":"Closes: `+id+`\n"}]`)
		w.write("gh/elsewhere-merged", `[{"data":{"search":{"nodes":[{"number":12,"title":"feat: x","url":"https://github.com/o/plugins/pull/12","baseRefName":"main","body":"Closes: `+id+`\n"}]}}}]`)
		got, err := w.sdlc("", "sweep")
		if body := review(w, epic); err != nil || !strings.Contains(body, "- card.txt:3: See you soon\n") || strings.Contains(body, "Another epic's line") {
			t.Errorf("want only #11's lines: %v\n%s\nbody: %s", err, got, body)
		}
	})
	t.Run("two merged PRs close one bead", func(t *testing.T) {
		w, epic, id := wordsWorld(t, "Hi.\n", true)
		w.write("gh/pr-list-merged", `[{"number":11,"title":"feat: a","baseRefName":"main","body":"Closes: `+id+`\n"},{"number":12,"title":"feat: b","baseRefName":"main","body":"Closes: `+id+`\n"}]`)
		got, err := w.sdlc("", "sweep")
		if body := review(w, epic); err != nil || !strings.Contains(body, "- card.txt:1: Welcome back\n") || !strings.Contains(body, "- card.txt:4: Another epic's line\n") {
			t.Errorf("want both PRs' lines: %v\n%s\nbody: %s", err, got, body)
		}
	})
	t.Run("bd cannot list the beads", func(t *testing.T) {
		w, _, _ := wordsWorld(t, "Hi.\n", true)
		bd, err := exec.LookPath("bd")
		must(t, err)
		// the sweep's second full list is the one before the check
		w.script("bd", `case "$*" in "list --all --exclude-type event"*) echo x >> "$WORLD/lists"; [ "$(wc -l < "$WORLD/lists")" -eq 2 ] && { echo 'database is locked' >&2; exit 1; };; esac; exec `+bd+` "$@"`)
		got, _ := w.sdlc("", "sweep")
		if _, err := os.Stat(w.dir + "/checks"); err == nil || !strings.Contains(got, "words review not read: ") {
			t.Errorf("want the check held: %s", got)
		}
	})
}

// sdlc status <epic> says where each of its beads stands, its work not on
// GitHub and its runs' cost, as status.golden holds; a claim held by a sweep
// that has ended reads as ready, and a bead deferred to a date as deferred
// until that date. It names no requirement and asks bd, git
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
		`{"id":"ox-1","title":"another epic's bead","status":"open","issue_type":"task"}`,
		`{"id":"ox-2","title":"a bead whose question waits","status":"open","issue_type":"task"}`,
		`{"id":"ox-2.1","title":"which store?","status":"open","parent":"ox-2","issue_type":"task","labels":["needs-dk"]}`,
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
	// a bead's id is refused; a bead's branch in the main checkout counts
	if got, err := w.sdlc("", "status", "ex-e.6"); err == nil || !strings.Contains(got, "not an epic") {
		t.Errorf("sdlc status ex-e.6: %v\n%s", err, got)
	}
	w.git("switch", "-q", "-c", "ex-e.8-note-tags-show")
	w.git("commit", "-q", "--allow-empty", "-m", "tags")
	if got, err := w.sdlc("", "status", "ex-e"); err != nil || !strings.Contains(got, "\nnot on GitHub: ex-e.8-note-tags-show: 1 commit") {
		t.Errorf("the main checkout's bead branch is not named:\n%v\n%s", err, got)
	}
	// with no id, the repo: the sweep's bead, step and time in one line, the
	// ready beads with no PR and not waiting on dk, nor on a question under
	// them, and the open PRs
	if got, err := w.sdlc("", "status"); err != nil || got != "sweep: none running\nto build: ex-e.4 note body keeps line breaks\nto build: ox-1 another epic's bead\nex-e waits on dk: review the words it shows the client's user (7 lines)\nopen PR: #12 feat: notes list shows newest first" {
		t.Errorf("sdlc status with no sweep: %v\n%s", err, got)
	}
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
	if got, err := w.sdlc("", "status"); err != nil || !strings.Contains(got, "\nproposals for Bruce: unknown, mnemd did not answer: ") || strings.Contains(got, "aaa111aaa111") {
		t.Errorf("sdlc status with mnemd failing: %v\n%s", err, got)
	}
	must(t, os.Remove(w.dir+"/to-bruce.fail"))
	must(t, os.Remove(w.dir+"/to-bruce.jsonl"))
	// a needs-dk bead that recommends a cut is flagged until a skeptic has
	// read its evidence: a Skeptic line in its description
	all, _ = os.ReadFile(w.dir + "/bd/all")
	cut := `,{"id":"ox-2.2","title":"keep the garden phases?","status":"open","parent":"ox-2","issue_type":"task","labels":["needs-dk"],"description":"keep or stop; I recommend we disable them: they fail most nights"}]`
	w.write("bd/all", strings.TrimSuffix(string(all), "]")+cut)
	if got, err := w.sdlc("", "status"); err != nil || !strings.Contains(got, "\nunchecked cut: ox-2.2 keep the garden phases?: no Skeptic line, so no skeptic has read its evidence at the source") || strings.Contains(got, "unchecked cut: ox-2.1") {
		t.Errorf("sdlc status with a cut no skeptic read: %v\n%s", err, got)
	}
	w.write("bd/all", strings.TrimSuffix(string(all), "]")+strings.Replace(cut, `most nights"`, `most nights\nSkeptic: stood, read garden.jsonl, confidence 80%"`, 1))
	if got, err := w.sdlc("", "status"); err != nil || strings.Contains(got, "unchecked cut") {
		t.Errorf("sdlc status flags a cut whose skeptic let it stand: %v\n%s", err, got)
	}
	w.write("bd/all", strings.TrimSuffix(string(all), "]")+strings.Replace(cut, `most nights"`, `most nights\nSkeptic: stood, read the bead, confidence 60%\nSkeptic: Fell, read garden.jsonl: every failure is one expired login, confidence 90%"`, 1))
	if got, err := w.sdlc("", "status"); err != nil || !strings.Contains(got, "\nunchecked cut: ox-2.2 keep the garden phases?: its skeptic says it fell, so it is not sent") {
		t.Errorf("sdlc status with a cut whose skeptic says it fell: %v\n%s", err, got)
	}
	w.write("bd/all", string(all))
	common, err := exec.Command("git", "-C", w.work, "rev-parse", "--path-format=absolute", "--git-common-dir").Output()
	must(t, err)
	since := time.Now().Add(-12*time.Minute - 30*time.Second).Format(time.RFC3339)
	w.write("state/sdlc/sweep/"+strings.ReplaceAll(strings.TrimSpace(string(common)), "/", "%")+".json",
		fmt.Sprintf(`{"pid":%d,"doing":{"kind":"bead","id":"ex-e.3","title":"note title is trimmed","since":%q},"done":[]}`, os.Getpid(), since))
	if got, err := w.sdlc("", "status"); err != nil || !strings.HasPrefix(got, "sweep: building ex-e.3 note title is trimmed, 12 min so far\nto build: ") {
		t.Errorf("sdlc status with a sweep running: %v\n%s", err, got)
	}
}

// In sdlc sweep <epic>, a bead stopped twice, or a PR whose findings are
// open after two rounds, goes to one triage run before dk. The run may
// change only beads, and the sweep reads what came of it from their labels
// and the beads under it, not its words: settled is built again, escalated
// waits on its question, and a bead triaged once that stops twice again is
// dk's. A sweep with no id leaves the PR for dk as before (R48).
func TestScenarioSweepTriage(t *testing.T) {
	// claude logs its argv; a triage run does what $WORLD/triage-<id> says and
	// costs $WORLD/cost-<id>; a build records its prompt and closes the bead
	claude := noPlugins + `p=$(cat); id=$(printf %s "$p" | sed -n '1s/^[A-Za-z]* bead \([^ ]*\) .*/\1/p')
case "$p" in
"Triage bead "*) echo "$*" >> "$WORLD/triage-argv"; printf %s "$p" > "$WORLD/triage-prompt"
  [ -e "$WORLD/triage-$id" ] && . "$WORLD/triage-$id"
  echo '{"type":"result","result":"done","total_cost_usd":'"$(cat "$WORLD/cost-$id" 2>/dev/null || echo 0)"'}';;
"Build bead "*) printf %s "$p" > "$WORLD/prompt-$id"; echo "$id" >> "$WORLD/built"; bd close "$id" >/dev/null;;
esac`
	setUp := func(t *testing.T) *world {
		t.Helper()
		w := newWorld(t)
		w.bd("create", "notes app saves and lists notes", "-t", "epic", "--id", "ex-e", "--force", "--silent")
		w.script("claude", claude)
		return w
	}
	bead := func(w *world, id, title string, labels ...string) {
		args := []string{"create", title, "--id", id, "--force", "--silent"}
		if len(labels) > 0 {
			args = append(args, "--labels", strings.Join(labels, ","))
		}
		w.bd(args...)
		w.bd("update", id, "--parent", "ex-e") // bd takes no --parent with --id
		w.bd("comments", "add", id, "stopped at the time limit, 2 of 2: it changed nothing.")
	}
	lines := func(out string) []string {
		var got []string
		for l := range strings.Lines(out) {
			if strings.Contains(l, "triaged") || strings.HasPrefix(l, "triage runs: ") {
				got = append(got, strings.TrimSpace(l))
			}
		}
		return got
	}
	read := func(w *world, f string) string { b, _ := os.ReadFile(w.dir + "/" + f); return string(b) }
	var mu sync.Mutex
	var golden []string
	keep := func(out string) { mu.Lock(); golden = append(golden, lines(out)...); mu.Unlock() }
	t.Cleanup(func() { // the subtests run in parallel, after this function returns
		if t.Failed() || testing.Short() { // -short skips the scenarios
			return
		}
		slices.Sort(golden)
		want, _ := os.ReadFile("testdata/sweep-triage.golden")
		if got := strings.Join(golden, "\n") + "\n"; got != string(want) {
			t.Errorf("the triage lines:\n%s\nwant\n%s", got, want)
		}
	})

	t.Run("beads", func(t *testing.T) {
		w := setUp(t)
		bead(w, "ex-e.4", "note body keeps line breaks", stoppedTwice)
		w.write("triage-ex-e.4", "bd label remove ex-e.4 stopped-twice >/dev/null")
		w.write("cost-ex-e.4", "0.40")
		bead(w, "ex-e.5", "notes sync to the server", stoppedTwice)
		w.write("triage-ex-e.5", `bd create "notes sync to the server: on save or on a timer?" --id ex-e.11 --force --labels needs-dk --silent >/dev/null && bd update ex-e.11 --parent ex-e.5 >/dev/null`)
		w.write("cost-ex-e.5", "0.30")
		bead(w, "ex-e.6", "note search finds a word", stoppedTwice)
		w.write("triage-ex-e.6", `bd create "search finds a word in a title" --id ex-e.9 --force --silent >/dev/null && bd update ex-e.9 --parent ex-e.6 >/dev/null
bd create "search finds a word in a body" --id ex-e.10 --force --silent >/dev/null && bd update ex-e.10 --parent ex-e.6 >/dev/null
bd close ex-e.6 --force --reason "split into ex-e.9 and ex-e.10" >/dev/null`)
		w.write("cost-ex-e.6", "0.55")
		bead(w, "ex-e.8", "note tags show in the list", stoppedTwice, triaged)
		got, err := w.sdlc("", "sweep", "ex-e", "--minutes", "1")
		if err != nil || !strings.HasSuffix(strings.TrimSpace(got), "no bead left to build") {
			t.Fatalf("got %v\n%s", err, got)
		}
		if b := read(w, "built"); b != "ex-e.4\nex-e.9\nex-e.10\n" && b != "ex-e.4\nex-e.10\nex-e.9\n" {
			t.Errorf("built %q, want ex-e.4 and the two beads ex-e.6 split into, not ex-e.5 or ex-e.8", b)
		}
		if p := read(w, "prompt-ex-e.4"); !strings.Contains(p, "An earlier builder was stopped") {
			t.Errorf("ex-e.4's next builder was not told to go on from its branch:\n%s", p)
		}
		if a := read(w, "triage-argv"); strings.Count(a, "\n") != 3 {
			t.Errorf("triage runs %d, want 3: none for ex-e.8, triaged already:\n%s", strings.Count(a, "\n"), a)
		}
		runs := read(w, "state/sdlc/sweep/runs.jsonl")
		for _, want := range []string{`"bead":"triage-ex-e.4","outcome":"settled","cost":0.4`, `"bead":"triage-ex-e.6","outcome":"settled","cost":0.55`, `"bead":"triage-ex-e.5","outcome":"escalated","cost":0.3`} {
			if !strings.Contains(runs, want) {
				t.Errorf("runs.jsonl lacks %s:\n%s", want, runs)
			}
		}
		out, err := w.sdlc("", "--outcomes")
		must(t, err)
		keep(got)
		keep(out)
	})
	t.Run("words do not steer", func(t *testing.T) {
		w := setUp(t)
		bead(w, "ex-e.7", "notes export to CSV", stoppedTwice)
		w.write("triage-ex-e.7", `bd update ex-e.7 --description "queue it again" >/dev/null`)
		w.write("cost-ex-e.7", "0.20")
		got, err := w.sdlc("", "sweep", "ex-e", "--minutes", "1")
		if err != nil || read(w, "built") != "" {
			t.Fatalf("built %q, want nothing: its labels did not change; %v\n%s", read(w, "built"), err, got)
		}
		if runs := read(w, "state/sdlc/sweep/runs.jsonl"); !strings.Contains(runs, `"bead":"triage-ex-e.7","outcome":"escalated"`) {
			t.Errorf("runs.jsonl: %s", runs)
		}
		keep(got)
	})
	t.Run("a refused label", func(t *testing.T) {
		w := setUp(t)
		bead(w, "ex-e.4", "note body keeps line breaks", stoppedTwice)
		bd, err := exec.LookPath("bd")
		must(t, err)
		w.script("bd", `case "$*" in *"--add-label triaged"*) echo "database is locked" >&2; exit 1;; esac; exec `+bd+` "$@"`)
		got, _ := w.sdlc("", "sweep", "ex-e", "--minutes", "1", "-t", "20s")
		if !strings.Contains(got, "no bead built: ex-e.4 not triaged: ") || read(w, "triage-argv") != "" || strings.Contains(got, "time's up") {
			t.Errorf("a refused label did not stop the sweep at once:\n%s", got)
		}
	})
	for name, id := range map[string]string{"a PR": "ex-e", "a PR in a sweep with no id": "", "a PR whose triage failed": "ex-e"} {
		t.Run(name, func(t *testing.T) {
			w := setUp(t)
			w.bd("create", "notes list shows newest first", "--id", "ex-e.2", "--force", "--silent")
			w.bd("update", "ex-e.2", "--parent", "ex-e")
			w.branch()
			p := strings.Replace(pull(12, "Closes: ex-e.2\n"), `"title":"feat: x","headRefName":"feat"`, `"title":"feat: notes list shows newest first","headRefName":"feat"`, 1)
			w.write("gh/pr-list-open", `[{"number":12,"isDraft":false,"headRefName":"ex-e.2-notes","body":"Closes: ex-e.2\n"}]`)
			w.write("gh/pr-view-12", p)
			w.write("gh/threads", `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"path":"cmd/x.go","comments":{"nodes":[{"author":{"login":"cubic-dev-ai"}}]}}]}}}}}`)
			w.write("cost-ex-e.2", "0.35")
			failed := name == "a PR whose triage failed"
			if failed {
				w.write("triage-ex-e.2", "exit 1")
			}
			args := []string{"sweep", "-t", "0"}
			if id != "" {
				args = append(args, id)
			}
			got, err := w.sdlc("", args...)
			left := "left for dk after 2 rounds of fixes"
			if err != nil || !strings.Contains(got, left) {
				t.Fatalf("sweep %q: got %v\n%s", id, err, got)
			}
			triages := strings.Count(read(w, "triage-argv"), "\n")
			if id == "" {
				if triages != 0 || strings.Count(got, "answering its review") != 2 {
					t.Errorf("a sweep with no id triaged %d times, want 0 and two rounds:\n%s", triages, got)
				}
				return
			}
			if failed {
				runs := read(w, "state/sdlc/sweep/runs.jsonl")
				if triages != 1 || strings.Count(got, "answering its review") != 2 || !strings.Contains(got, "not settled; waits on dk") || !strings.Contains(runs, `"bead":"triage-ex-e.2","outcome":"escalated"`) {
					t.Errorf("a failed triage settled the PR:\n%s\n%s", got, runs)
				}
				return
			}
			if triages != 1 || strings.Count(got, "answering its review") != 3 {
				t.Errorf("sdlc sweep ex-e triaged %d times, want 1, then one more round:\n%s", triages, got)
			}
			a, prompt := read(w, "triage-argv"), read(w, "triage-prompt")
			allowed, _, _ := strings.Cut(a, "--disallowedTools")
			if strings.Contains(a, "bypassPermissions") || !strings.Contains(a, "--disallowedTools Edit Write NotebookEdit Bash(git push:*)") || strings.Contains(allowed, "push") {
				t.Errorf("the triage run may change code: %s", a)
			}
			if !strings.Contains(prompt, "skills/triage/SKILL.md") || !strings.Contains(prompt, "Ask each source, in this order") {
				t.Errorf("the triage run was not told to follow the triage skill:\n%s", prompt)
			}
			keep(got)
		})
	}
}

// sdlc sweep <id> builds only that epic's beads, then checks the epic, or
// only that bead, and gives a step only to their PRs. Started again after a
// sweep that held a bead has ended, it takes that bead up from its branch and
// builds none whose PR is open or merged (R50).
func TestScenarioSweepOneEpic(t *testing.T) {
	// the fake builder notes what it was given and closes it
	const builder = noPlugins + `p=$(cat)
id=$(echo "$p" | sed -n 's/^Build bead \([^ ]*\).*/\1/p; s/^Check epic \([^ ]*\).*/check \1/p' | head -1)
echo "$id" >> "$WORLD/built"; echo "$p" > "$WORLD/prompt-${id#check }"
bd close "${id#check }" >/dev/null
`
	setUp := func(t *testing.T) (w *world, other, epic, b string) {
		t.Helper()
		w = newWorld(t)
		_, other = w.epic() // a ready bead under the epic in progress
		epic = w.bd("create", "Notes", "-t", "epic", "--description", "Goal: y.\nNorth Star measure: m", "--silent")
		b = w.bd("create", "Note saves", "--parent", epic, "--silent")
		w.write("gh/pr-list-open", `[]`)
		w.script("claude", builder)
		return w, other, epic, b
	}
	built := func(w *world) string { got, _ := os.ReadFile(w.dir + "/built"); return string(got) }
	t.Run("an epic", func(t *testing.T) {
		w, _, epic, b := setUp(t)
		got, err := w.sdlc("", "sweep", epic)
		if err != nil || !strings.HasSuffix(got, "no bead left to build") {
			t.Fatalf("got %v\n%s", err, got)
		}
		if got := built(w); got != b+"\ncheck "+epic+"\n" {
			t.Errorf("built %q, want %s and then its epic %s checked, nothing else", got, b, epic)
		}
	})
	// a check that files a gap leaves the epic open; once the gap closes the
	// same sweep checks it again, and the second check closes it (sdlc-8cc3)
	t.Run("an epic whose check files a gap", func(t *testing.T) {
		w, _, epic, b := setUp(t)
		w.script("claude", noPlugins+`p=$(cat)
case "$p" in "Check epic"*) echo check >> "$WORLD/built"
  if [ -e "$WORLD/gap" ]; then bd close `+epic+` >/dev/null; else bd create "Fill the gap" --parent `+epic+` --silent > "$WORLD/gap"; fi;;
*) id=$(echo "$p" | sed -n 's/^Build bead \([^ ]*\).*/\1/p' | head -1); echo "$id" >> "$WORLD/built"; bd close "$id" >/dev/null;; esac
`)
		got, err := w.sdlc("", "sweep", epic)
		gap, _ := os.ReadFile(w.dir + "/gap")
		g := strings.TrimSpace(string(gap))
		if err != nil || !strings.Contains(got, epic+" Notes: opus: closed") || built(w) != b+"\ncheck\n"+g+"\ncheck\n" {
			t.Fatalf("built %q, want %s, the check, its gap %s, the check again; got %v\n%s", built(w), b, g, err, got)
		}
		if s := w.bd("show", epic, "--json"); !strings.Contains(s, `"status": "closed"`) {
			t.Errorf("the epic %s is still open after one sweep:\n%s", epic, got)
		}
	})
	// the only bead left waits on its sibling's PR: the sweep waits for its
	// CI while it runs (sdlc-8cc3), has the builder fix it once it has failed
	// (sdlc-1ilk), merges the PR and builds the bead. Left for dk after its
	// rounds of fixes, the PR is named as why the sweep stops.
	for name, tc := range map[string]struct {
		failed, unfixed, bead, late, bot bool
		want                             string
	}{
		"a bead waits on its sibling's review bot":      {bot: true, want: "#5 feat: x: waiting for cubic's review, limit 3"},
		"a bead waits on its sibling's CI":              {want: "#5 feat: x: waiting for its CI, limit 1h0m0s\n#5 feat: x: merged\n"},
		"a bead waits on its sibling's failed CI":       {failed: true, want: "#5 feat: x: fixing its CI\n#5 feat: x: merged\n"},
		"a bead waits on its sibling's CI, which fails": {failed: true, late: true, want: "#5 feat: x: waiting for its CI, limit 1h0m0s\n#5 feat: x: fixing its CI\n#5 feat: x: merged\n"},
		"a bead's sweep leaves its sibling's PR":        {failed: true, bead: true, want: "no bead left to build: #5 feat: x: not this sweep's to see to: CI is failing: gh pr checks 5"},
		"a bead waits on a PR left for dk":              {failed: true, unfixed: true, want: "no bead left to build: #5 feat: x: left for dk after 2 rounds of fixes: CI is failing: gh pr checks 5"},
	} {
		t.Run(name, func(t *testing.T) {
			w, _, epic, b := setUp(t)
			sib := w.bd("create", "Note lists", "--parent", epic, "--silent")
			w.git("switch", "-q", "-c", sib+"-note")
			w.write("work/cmd/x.go", "package main\n// feat\n")
			w.git("add", "-A")
			w.git("commit", "-q", "-m", "feat")
			w.git("push", "-q", "-u", "origin", sib+"-note")
			w.git("switch", "-q", "main")
			w.write("gh/pr-list-open", `[{"number":5,"isDraft":false,"title":"feat: x","headRefName":"`+sib+`-note"}]`)
			w.write("state/sdlc/benched.tsv", "cubic\t2999-10-23\tmonthly limit\ncopilot\t2999-10-21\n")
			w.write("gh/rating", "medium: it changes 10 lines of code\n")
			mk := pull
			if tc.bot { // cubic reviews only a PR over 300 lines of code
				mk = pullMedium
			}
			view := strings.Replace(mk(5, "Did it.\n\n## Pre-push review\n\nsonnet, $0.24: 0 findings, 0 fixed, 0 declined\n\nCloses: "+sib+"\n"), `"SUCCESS"}]`, `"SUCCESS"},{"context":"sdlc/review","state":"SUCCESS"}]`, 1)
			view = strings.Replace(view, `"feat"`, `"`+sib+`-note"`, 1)
			running := strings.Replace(view, `{"status":"COMPLETED","conclusion":"SUCCESS"}`, `{"name":"check","status":"IN_PROGRESS","startedAt":"`+time.Now().UTC().Format(time.RFC3339)+`"}`, 1)
			failing := strings.Replace(view, `"conclusion":"SUCCESS"`, `"conclusion":"FAILURE"`, 1)
			if tc.bot { // cubic was asked and has 40s left before it is overdue
				w.write("state/sdlc/benched.tsv", "copilot\t2999-10-21\n")
				asked := time.Now().Add(40*time.Second - overdue).UTC().Format(time.RFC3339)
				view = strings.Replace(view, `"number":5,`, `"number":5,"comments":[{"body":"`+cubic.ask+`","createdAt":"`+asked+`"}],`, 1)
				running = view
			}
			w.write("gh/pr-view-5", running)
			w.write("gh/pr-view-5-green", view)
			w.write("gh/pr-list-merged-5", `[{"number":5,"title":"feat: x","baseRefName":"main","body":"Closes: `+sib+`\n"}]`)
			watch := `cp "$WORLD/gh/pr-view-5-green" "$WORLD/gh/pr-view-5"`
			if tc.failed {
				watch = ""
				switch {
				case tc.late: // CI fails while the sweep waits on it
					w.write("gh/pr-view-5-failing", failing)
					watch = `[ -f "$WORLD/failed" ] || { touch "$WORLD/failed"; cp "$WORLD/gh/pr-view-5-failing" "$WORLD/gh/pr-view-5"; }`
				case tc.bead: // a bead's sweep reads no PR before the skip
					w.write("gh/pr-view-5", failing)
				default: // CI fails between the sweep's first read of #5 and the bead's skip
					w.write("gh/pr-view-5.next", failing)
				}
				fix := `cp "$WORLD/gh/pr-view-5-green" "$WORLD/gh/pr-view-5"`
				if tc.unfixed {
					fix = ":"
				}
				w.script("claude", noPlugins+`p=$(cat)
case "$p" in "Fix the failing CI"*) `+fix+`;; *) id=$(echo "$p" | sed -n 's/^Build bead \([^ ]*\).*/\1/p' | head -1); [ -z "$id" ] || { echo "$id" >> "$WORLD/built"; bd close "$id" >/dev/null; };; esac
`)
			}
			// the merge lists #5 merged
			w.script("gh", `case "$*" in "pr checks 5 --json name,bucket") echo watched >> "$WORLD/watched"; `+watch+`;;
"pr merge 5"*) cp "$WORLD/gh/pr-list-merged-5" "$WORLD/gh/pr-list-merged"; echo '[]' > "$WORLD/gh/pr-list-open";; esac
`+fakes["gh"])
			id := epic
			if tc.bead {
				id = b
			}
			got, err := w.sdlc("", "sweep", id)
			if tc.unfixed || tc.bead {
				if err != nil || !strings.HasSuffix(got, tc.want) || built(w) != "" || tc.bead && strings.Contains(got, "fixing its CI") {
					t.Fatalf("want the sweep to stop naming #5 and why, nothing built; built %q; got %v\n%s", built(w), err, got)
				}
				return
			}
			if err != nil || !strings.Contains(got, tc.want) || !strings.HasPrefix(built(w), b+"\n") {
				t.Fatalf("want #5's CI seen to, #5 merged and %s built; built %q; got %v\n%s", b, built(w), err, got)
			}
			if wd, _ := os.ReadFile(w.dir + "/watched"); !tc.failed && !tc.bot && string(wd) != "watched\n" {
				t.Errorf("#5's CI was watched %q, want once", wd)
			}
		})
	}
	t.Run("a bead", func(t *testing.T) {
		w, _, _, b := setUp(t)
		got, err := w.sdlc("", "sweep", b)
		if err != nil || !strings.HasSuffix(got, "no bead left to build") || built(w) != b+"\n" {
			t.Fatalf("built %q, want %s alone; got %v\n%s", built(w), b, err, got)
		}
	})
	t.Run("a bead beside a busy sibling", func(t *testing.T) {
		w, _, epic, b := setUp(t)
		busy := w.bd("create", "Note lists", "--parent", epic, "--silent")
		w.must(w.work, "env", "BEADS_ACTOR=other-session", "bd", "update", busy, "--claim")
		got, err := w.sdlc("", "sweep", b)
		if err != nil || !strings.Contains(got, b+" Note saves: skipped, its epic has "+busy+" in progress") || built(w) != "" {
			t.Fatalf("built %q, want nothing beside %s; got %v\n%s", built(w), busy, err, got)
		}
	})
	t.Run("only its PRs", func(t *testing.T) {
		w, other, epic, b := setUp(t)
		w.write("gh/pr-list-open", `[{"number":5,"isDraft":false,"title":"feat: a","headRefName":"`+b+`-note"},{"number":6,"isDraft":false,"title":"feat: b","headRefName":"`+other+`-it"}]`)
		w.write("gh/pr-view-5", strings.Replace(pull(5, ""), `"feat"`, `"`+b+`-note"`, 1))
		w.write("gh/pr-view-6", pull(6, ""))
		w.write("gh/pr-list-merged", `[{"number":7,"title":"feat: c","baseRefName":"main","body":"Closes: `+other+`\n"},{"number":4,"title":"feat: d","baseRefName":"other","body":"Closes: `+other+`\n"}]`)
		w.write("gh/rating-fails", "") // another epic's PR merged off main is not rated
		got, err := w.sdlc("", "sweep", epic)
		if err != nil || !strings.Contains(got, "#5 feat: x: ") || strings.Contains(got, "#6") || strings.Contains(got, "#7") || strings.Contains(got, "#4") || built(w) != "" {
			t.Fatalf("want a line for #5, none for #6 or the merged #7 and #4, and %s not built while #5 is open; built %q; got %v\n%s", b, built(w), err, got)
		}
		if s := w.bd("show", other, "--json"); strings.Contains(s, `"status": "closed"`) {
			t.Errorf("a sweep of %s closed %s, another epic's bead", epic, other)
		}
	})
	t.Run("started again", func(t *testing.T) {
		w, _, epic, b := setUp(t)
		merged := w.bd("create", "Note lists", "--parent", epic, "--silent")
		w.write("gh/pr-list-merged", `[{"number":7,"title":"feat: note lists","baseRefName":"main","body":"Closes: `+merged+`\n"}]`)
		w.must(w.work, "env", "BEADS_ACTOR=sweep-999999", "bd", "update", b, "--claim") // a sweep that has ended
		w.bd("comments", "add", b, "stopped at the time limit, 1 of 2: it changed x.go, kept on "+b+"-note-saves.")
		got, err := w.sdlc("", "sweep", epic)
		if err != nil || built(w) != b+"\ncheck "+epic+"\n" {
			t.Fatalf("built %q, want %s again and not %s, whose PR merged; got %v\n%s", built(w), b, merged, err, got)
		}
		if p, _ := os.ReadFile(w.dir + "/prompt-" + b); !strings.Contains(string(p), "An earlier builder was stopped") {
			t.Errorf("the builder of %s was not told to go on from its branch:\n%s", b, p)
		}
	})
}

// A PR dk merged on GitHub, with no banner since, leaves its bead open; the
// sweep closes it and does not build it (sdlc-sow.21), even while a session
// that has gone still holds it (sdlc-4ojl).
func TestScenarioSweepClosesMerged(t *testing.T) {
	w := newWorld(t)
	epic, bead := w.epic()
	w.must(w.work, "env", "BEADS_ACTOR=other-session", "bd", "update", bead, "--claim")
	w.write("gh/pr-list-merged", `[{"number":180,"title":"fix: assignee is \"nobody\"","baseRefName":"main","body":"Closes: `+bead+`\n"}]`)
	w.script("claude", noPlugins+`grep -q "^Build bead" && touch "$WORLD/built"
bd close `+epic+` >/dev/null`)
	got, err := w.sdlc("", "sweep")
	if want := "closed " + bead + ": #180 merged\n" + epic + " Ship it: checking\n" + epic + " Ship it: opus: closed\nno bead left to build"; err != nil || got != want {
		t.Fatalf("got %v\n%s\nwant\n%s", err, got, want)
	}
	if _, err := os.Stat(w.dir + "/built"); err == nil {
		t.Error("the sweep built a bead whose PR has merged")
	}
	if s := w.bd("show", bead, "--json"); !strings.Contains(s, `"closed"`) {
		t.Errorf("%s is still open:\n%s", bead, s)
	}
}

// An epic's sweep closes the merged bead under a closed bead under the epic,
// as triage's split leaves it, and does not build it again (sdlc-002o).
func TestScenarioSweepEpicClosesMergedUnderClosed(t *testing.T) {
	w := newWorld(t)
	epic, split := w.epic()
	half := w.bd("create", "Half of it", "--parent", split, "--silent")
	w.bd("close", split, "--force")
	w.write("gh/pr-list-merged", `[{"number":182,"title":"fix: half","baseRefName":"main","body":"Closes: `+half+`\n"}]`)
	w.script("claude", noPlugins+`grep -q "^Build bead" && touch "$WORLD/built"
bd close `+epic+` >/dev/null`)
	got, err := w.sdlc("", "sweep", epic)
	if err != nil || !strings.HasPrefix(got, "closed "+half+": #182 merged\n") {
		t.Fatalf("got %v\n%s\nwant %s closed first", err, got, half)
	}
	if exists(w.dir + "/built") {
		t.Error("the sweep built a bead whose PR has merged")
	}
	if s := w.bd("show", half, "--json"); !strings.Contains(s, `"status": "closed"`) {
		t.Errorf("%s is still open:\n%s", half, s)
	}
}

// A merged PR whose bead bd cannot close stops the sweep before it picks a
// bead: it would build that bead again.
func TestScenarioSweepStopsWhenMergedBeadStaysOpen(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	bd, err := exec.LookPath("bd")
	must(t, err)
	w.script("bd", `[ "$1" = close ] && { echo 'database is locked' >&2; exit 1; }
exec `+bd+` "$@"`)
	w.write("gh/pr-list-merged", `[{"number":180,"title":"fix: x","baseRefName":"main","body":"Closes: `+bead+`\n"}]`)
	w.script("claude", noPlugins+`touch "$WORLD/built"`)
	got, _ := w.sdlc("", "sweep")
	if !strings.HasSuffix(got, "no bead built: a merged PR's bead is still open") || !strings.Contains(got, "#180 merged, but "+bead+" is not closed") {
		t.Fatalf("got\n%s", got)
	}
	if _, err := os.Stat(w.dir + "/built"); err == nil {
		t.Error("the sweep built a bead whose PR has merged")
	}
}

// A merged PR does not close a parent over its open children, and the refusal
// leaves its holder's claim (sdlc-4ojl).
func TestScenarioMergedParentStaysOpen(t *testing.T) {
	w := newWorld(t)
	epic, _ := w.epic()
	w.bd("update", epic, "--assignee", "sweep-1")
	w.write("gh/pr-list-merged", `[{"number":181,"title":"fix: y","baseRefName":"main","body":"Closes: `+epic+`\n"}]`)
	if got, _ := w.sdlc("", "sweep"); !strings.Contains(got, "#181 merged, but "+epic+" is not closed") {
		t.Fatalf("got\n%s", got)
	}
	if s := w.bd("show", epic, "--json"); strings.Contains(s, `"status": "closed"`) || !strings.Contains(s, `"assignee": "sweep-1"`) {
		t.Errorf("%s closed over its open child, or lost its claim:\n%s", epic, s)
	}
}

// While the last check.yml run on main failed, the sweep still merges but
// builds no bead, and names the job that failed (epic sdlc-gtj, R31).
func TestScenarioSweepStopsOnRedMain(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.write("gh/run-list", `[{"databaseId":41,"conclusion":"failure"}]`)
	w.write("gh/run-view-41", `{"jobs":[{"name":"lint","conclusion":"success"},{"name":"test","conclusion":"failure"}]}`)
	w.script("claude", noPlugins+`touch "$WORLD/built"`)
	got, _ := w.sdlc("", "sweep")
	if !strings.HasSuffix(got, "no bead built: main is red: test fails") {
		t.Fatalf("got\n%s", got)
	}
	if _, err := os.Stat(w.dir + "/built"); err == nil {
		t.Error("the sweep built a bead while main is red")
	}
}

// A sweep whose first read of the merged PRs gets no answer in time tries
// again and builds the bead, and one that cannot read the PRs in other repos
// after its tries builds from this repo's PRs alone (sdlc-uzf6).
func TestScenarioSweepRetriesSlowGitHub(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	w.write("gh/pr-list-open", `[]`)
	w.write("gh/merged-slow", "")
	w.write("gh/elsewhere-slow", "")
	w.script("claude", noPlugins+`grep -q "^Build bead" && touch "$WORLD/built"
bd close `+bead+` >/dev/null`)
	got, _ := w.sdlc("", "sweep")
	if !exists(w.dir + "/built") {
		t.Fatalf("a slow GitHub answer ended the sweep before it built %s:\n%s", bead, got)
	}
	if exists(w.dir + "/gh/merged-slow") {
		t.Errorf("the merged PRs were never read:\n%s", got)
	}
	if !strings.Contains(got, "PRs in other repos unavailable: net/http: TLS handshake timeout; building from this repo's PRs alone") {
		t.Errorf("the sweep did not say it built without the PRs in other repos:\n%s", got)
	}
	// a refusal, not a slow answer, still stops the build: the bead may be in review there
	w.bd("reopen", bead)
	w.bd("update", bead, "--assignee", "")
	must(t, os.Remove(w.dir+"/built"))
	must(t, os.Remove(w.dir+"/gh/elsewhere-slow"))
	w.write("gh/elsewhere", "HTTP 502")
	got, _ = w.sdlc("", "sweep")
	if exists(w.dir+"/built") || !strings.Contains(got, "build stopped: PRs in other repos unavailable") {
		t.Errorf("a failed read of the PRs in other repos did not stop the build:\n%s", got)
	}
}

// When GitHub cannot list the open PRs, the sweep says the build stopped
// and why, not that the queue is empty; an empty queue still says so.
func TestScenarioSweepSaysWhyItBuiltNothing(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	w.write("gh/pr-list-open", `[{"number":8,"isDraft":false,"headRefName":"`+bead+`-it"}]`)
	w.write("gh/pr-view-8", pull(8, ""))
	w.write("gh/merge-fails", "")
	w.write("gh/list-fails", "")
	got, _ := w.sdlc("", "sweep")
	if !strings.HasSuffix(got, "build stopped: GitHub unavailable: HTTP 502: Bad Gateway") || strings.Contains(got, "no bead left") {
		t.Errorf("a GitHub failure was not named:\n%s", got)
	}
	must(t, os.Remove(w.dir+"/gh/list-fails"))
	got, _ = w.sdlc("", "sweep")
	if !strings.HasSuffix(got, "no bead left to build") || strings.Contains(got, "build stopped") {
		t.Errorf("an empty queue was not named:\n%s", got)
	}
}

// the builder runs on opus unless --builder names another model
func TestScenarioSweepBuilderModel(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.write("gh/pr-list-open", `[]`)
	w.script("claude", `case "$*" in plugin*--json) echo '[]'; exit;; plugin*) exit;; esac
echo "$*" > "$WORLD/argv"
`)
	_, _ = w.sdlc("", "sweep", "--builder", "haiku")
	if a, _ := os.ReadFile(w.dir + "/argv"); !strings.Contains(string(a), "--model haiku --max-budget-usd 5.00") {
		t.Errorf("the builder was not run on haiku: %s", a)
	}
}

// A sweep with no plugin list starts no builder; TestInstalledPlugins holds
// which lists are not one.
func TestScenarioSweepNoPluginList(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	w.write("gh/pr-list-open", `[]`)
	w.script("claude", `case "$*" in plugin*--json) exit 1;; plugin*) exit;; esac
touch "$WORLD/built"
`)
	got, _ := w.sdlc("", "sweep")
	if !strings.Contains(got, bead+" Build it: opus: not built: claude plugin list --json: ") {
		t.Errorf("the bead was not reported unbuilt for the plugin list:\n%s", got)
	}
	if _, err := os.Stat(w.dir + "/built"); err == nil {
		t.Error("a builder started without the plugin list")
	}
}

// On Copilot's turn the sweep asks it as a reviewer, once: a review request,
// not a comment.
func TestScenarioSweepAsksCopilot(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
	w.write("gh/pr-view-5", pullMedium(5, ""))
	got, err := w.sdlc("", "sweep", "-t", "0")
	if err != nil || !strings.HasPrefix(got+"\n", "#5 feat: x: asked copilot: it changes 310 lines of code\n") {
		t.Fatalf("got %v\n%s", err, got)
	}
	if c := w.calls(); strings.Count(c, "pr edit 5 --add-reviewer @copilot") != 1 || strings.Contains(c, "pr comment") || strings.Contains(c, "pr merge") {
		t.Errorf("the sweep did not ask copilot once as a reviewer; calls:\n%s", c)
	}
}

// A silent Copilot is passed over like the other bots: PR #5, Copilot's
// turn, requested three hours ago with no review, gets the turn of the bots
// left asked by the sweep, and nothing is benched; the ask's time is the
// timeline's review request (sdlc-sow.15, sdlc-sow.31).
func TestScenarioSweepPassesOverSilentCopilot(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	p := strings.TrimSuffix(pullMedium(5, ""), "}") + `,"reviewRequests":[{"login":"` + copilot.login + `"}]}`
	w.write("gh/pr-list-open", "["+p+"]")
	w.write("gh/pr-view-5", p)
	w.write("gh/requested", time.Now().Add(-3*time.Hour).UTC().Format(time.RFC3339)+"\n")
	got, err := w.sdlc("", "sweep", "-t", "0")
	if err != nil || !strings.HasPrefix(got, "#5 feat: x: asked cubic: ") {
		t.Fatalf("got %v\n%s", err, got)
	}
	if c := w.calls(); !strings.Contains(c, "pr comment 5 --body "+cubic.ask) || strings.Contains(c, "--add-reviewer") {
		t.Errorf("the sweep did not ask cubic, or asked copilot again; calls:\n%s", c)
	}
	if _, err := os.Stat(w.dir + "/state/sdlc/benched.tsv"); err == nil {
		t.Error("copilot's silence wrote a bench")
	}
}

// One sweep merges two green PRs behind main: it brings each up to main,
// waits for its CI and merges it, though the first merge puts the second
// behind again (sdlc-pko). Head hN is PR N's; a merge puts every head behind
// main, and gh pr update-branch brings one up to it.
func TestScenarioSweepUpdatesBehind(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	w.write("gh/pr-list-open", `[{"number":5,"isDraft":false},{"number":6,"isDraft":false}]`)
	for _, n := range []string{"5", "6"} {
		w.write("gh/pr-view-"+n, strings.Replace(pull(5, ""), `"number":5`, `"number":`+n+`,"headRefOid":"h`+n+`"`, 1))
	}
	w.write("gh/behind", "1\n")
	got, err := w.sdlc("", "sweep", "-t", "0")
	want := "#5 feat: x: bringing it up to main and waiting for its CI\n#5 feat: x: merged\n#6 feat: x: bringing it up to main and waiting for its CI\n#6 feat: x: merged\n"
	if err != nil || !strings.HasPrefix(got+"\n", want) {
		t.Fatalf("got %v\n%s\nwant\n%s", err, got, want)
	}
	c := w.calls()
	for _, call := range []string{"pr update-branch 5", "pr view 5 --json headRefOid", "pr checks 5 --json", "pr merge 5", "pr update-branch 6", "pr checks 6 --json", "pr merge 6"} {
		if !strings.Contains(c, call) {
			t.Errorf("gh was not asked %q; calls:\n%s", call, c)
		}
	}
}

// GitHub moves a PR's head a moment after gh pr update-branch returns. The
// sweep waits for the head to move before it watches checks, so the old
// head's green checks and its place behind main do not leave the PR waiting
// a sweep (sdlc-967p). Here the first read after the update still shows h5.
func TestScenarioSweepWaitsForNewHead(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
	w.write("gh/pr-view-5", strings.Replace(pull(5, ""), `"number":5`, `"number":5,"headRefOid":"h5"`, 1))
	w.write("gh/behind", "1\n")
	// the update puts the moved head in pr-view-5.next, which the second view shows
	w.script("gh", strings.Replace(fakes["gh"], `f="$WORLD/gh/pr-view-$3"; sed "s/\"headRefOid\":\"h$3\"/\"headRefOid\":\"h$3u\"/" "$f" > "$f.u" && mv "$f.u" "$f";`,
		`sed 's/"h5"/"h5u"/' "$WORLD/gh/pr-view-5" > "$WORLD/gh/pr-view-5.next";`, 1))
	got, err := w.sdlc("", "sweep", "-t", "0")
	want := "#5 feat: x: bringing it up to main and waiting for its CI\n#5 feat: x: merged\n"
	if err != nil || !strings.HasPrefix(got+"\n", want) {
		t.Fatalf("got %v\n%s\nwant\n%s", err, got, want)
	}
}

// GitHub at times starts no CI on the head gh pr update-branch makes, so the
// required checks never report and the merge is refused. The sweep closes
// and reopens such a PR, which starts its CI, and merges it once CI is green
// (sdlc-x8n7). Here the new head h5u shows only sdlc's rating until reopened.
func TestScenarioSweepRestartsCI(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
	green5 := strings.Replace(pull(5, ""), `"number":5`, `"number":5,"headRefOid":"h5u"`, 1)
	w.write("gh/pr-view-5", strings.Replace(green5, "h5u", "h5", 1))
	w.write("gh/pr-view-5.updated", strings.Replace(green5, green, `[{"context":"sdlc/review","state":"SUCCESS"}]`, 1))
	w.write("gh/pr-view-5.reopened", green5)
	w.write("gh/behind", "1\n")
	w.write("gh/behind-h5u", "0\n")
	w.env = append(w.env, "SDLC_CHECKS_WAIT=1s")
	got, err := w.sdlc("", "sweep", "-t", "0")
	want := "#5 feat: x: bringing it up to main and waiting for its CI\n#5 feat: x: no CI started on its new head: closed and reopened it to start it\n#5 feat: x: merged\n"
	if err != nil || !strings.HasPrefix(got+"\n", want) {
		t.Fatalf("got %v\n%s\nwant\n%s\ncalls:\n%s", err, got, want, w.calls())
	}
}

// A sweep that ran out of time after bringing a PR up to main restarted no
// CI, and the PR, no longer behind main, never took that path again: a head
// with no CI reads as running, so it waited forever (sdlc-o5na). A later
// sweep closes and reopens a PR level with main whose head is older than
// checksWait and shows no CI, when the repo's CI runs on every PR, and
// merges it once CI is green. A head first read less than that ago, or a
// repo whose CI does not run on PRs or runs only on some paths, is waited on
// as before.
func TestScenarioSweepRestartsStuckCI(t *testing.T) {
	old := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	onPRs := "on:\n  push:\n    branches: [main]\n  pull_request:\n"
	for name, c := range map[string]struct {
		at, workflow, wait string
		restarts, before   bool
	}{
		// a reopen that started no CI is not repeated: the PR goes to dk
		"a head restarted before": {at: old, workflow: onPRs, wait: "1s", before: true},
		"an old head":             {at: old, workflow: onPRs, wait: "1s", restarts: true},
		// a wait of a minute, so a slow machine does not age the head past it
		"a head first read a moment ago":              {at: time.Now().UTC().Format(time.RFC3339), workflow: onPRs, wait: "1m"},
		"a repo whose CI skips its PRs":               {at: old, workflow: "on:\n  push:\n    branches: [main]\n", wait: "1s"},
		"a repo whose CI runs on some paths":          {at: old, workflow: onPRs + "    paths: ['cmd/y/**']\n", wait: "1s"},
		"a repo that filters only its pushes by path": {at: old, workflow: "on:\n  push:\n    branches: [main]\n    paths: ['docs/**']\n  pull_request:\n", wait: "1s", restarts: true},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.epic()
			w.branch()
			w.write("work/.github/workflows/check.yml", c.workflow)
			w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
			green5 := strings.Replace(pull(5, ""), `"number":5`, `"number":5,"headRefOid":"h5","mergeable":"MERGEABLE"`, 1)
			w.write("gh/pr-view-5", strings.Replace(green5, green, `[{"context":"sdlc/review","state":"SUCCESS"}]`, 1))
			w.write("gh/pr-view-5.reopened", green5)
			w.write("gh/first-status-h5", c.at+"\n")
			if c.before {
				w.write("state/sdlc/ci-restarted", "h4\nh5\n")
			}
			w.env = append(w.env, "SDLC_CHECKS_WAIT="+c.wait)
			got, err := w.sdlc("", "sweep", "-t", "0")
			want := "#5 feat: x: waiting: CI is running: gh pr checks 5\n"
			switch {
			case c.restarts:
				want = "#5 feat: x: " + ciStuck + "\n#5 feat: x: merged\n"
			case c.before:
				want = "#5 feat: x: left for dk: no CI started on its head, though sdlc closed and reopened it: gh pr checks 5\n"
			}
			if err != nil || !strings.HasPrefix(got+"\n", want) {
				t.Fatalf("got %v\n%s\nwant\n%s\ncalls:\n%s", err, got, want, w.calls())
			}
			if closed := strings.Contains(w.calls(), "pr close 5"); closed != c.restarts {
				t.Errorf("closed #5: %v, want %v; calls:\n%s", closed, c.restarts, w.calls())
			}
		})
	}
}

// A PR whose CI fails once it is brought up to main goes to the builder to
// fix, and to dk, with why, only after fixRounds rounds of fixes fail.
func TestScenarioSweepUpdateFailsCI(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
	w.write("gh/pr-view-5", pull(5, ""))
	w.write("gh/pr-view-5.next", strings.Replace(pull(5, ""), "SUCCESS", "FAILURE", 1))
	w.write("gh/behind", "1\n")
	w.script("gh", strings.Replace(fakes["gh"], `"pr update-branch") `, `"pr update-branch") rm "$WORLD/gh/behind"; `, 1))
	got, err := w.sdlc("", "sweep", "-t", "0")
	want := "#5 feat: x: bringing it up to main and waiting for its CI\n#5 feat: x: fixing its CI\n#5 feat: x: fixing its CI\n#5 feat: x: left for dk after 2 rounds of fixes: CI is failing: gh pr checks 5\n"
	if err != nil || !strings.HasPrefix(got+"\n", want) {
		t.Fatalf("got %v\n%s\nwant\n%s", err, got, want)
	}
	if strings.Contains(w.calls(), "pr merge") {
		t.Errorf("the sweep merged #5; calls:\n%s", w.calls())
	}
}

// A PR brought up to main may show no check at first: gh pr checks says so
// and exits, and the sweep waits for the check to show and finish, then
// merges the PR, not leaves it waiting (sdlc-bxi).
func TestScenarioSweepWaitsForChecksToShow(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
	w.write("gh/pr-view-5", pull(5, ""))
	w.write("gh/pr-view-5.green", pull(5, ""))
	w.write("gh/behind", "1\n")
	// the update leaves the head with no check; the first ask finds none,
	// the second finishes and the head shows its green check
	g := strings.Replace(fakes["gh"], `"pr update-branch") `, `"pr update-branch") rm "$WORLD/gh/behind"; sed 's/"statusCheckRollup":[^]]*]/"statusCheckRollup":[]/' "$WORLD/gh/pr-view-5.green" > "$WORLD/gh/pr-view-5"; touch "$WORLD/gh/none"; `, 1)
	g = strings.Replace(g, `"pr comment")`, `"pr checks") [ -e "$WORLD/gh/none" ] && { rm "$WORLD/gh/none"; echo "no checks reported on the 'feat' branch" >&2; exit 1; }; cp "$WORLD/gh/pr-view-5.green" "$WORLD/gh/pr-view-5"; exit 0;;
"pr comment")`, 1)
	w.script("gh", g)
	got, err := w.sdlc("", "sweep", "-t", "0")
	want := "#5 feat: x: bringing it up to main and waiting for its CI\n#5 feat: x: merged\n"
	if err != nil || !strings.HasPrefix(got+"\n", want) {
		t.Fatalf("got %v\n%s\nwant\n%s", err, got, want)
	}
}

// A sweep passes over a silent bot: PR #3, cubic's turn, whose bot was
// asked three hours ago with no review, gets the turn of the bots left,
// copilot, asked, and benched.tsv gets no line; one asked ten minutes ago is
// waited on (sdlc-sow.4, sdlc-sow.31).
func TestScenarioSweepPassesOverSilentBot(t *testing.T) {
	for name, tt := range map[string]struct {
		ago  time.Duration
		want string
	}{
		"asked 3h ago":  {3 * time.Hour, "#3 feat: x: asked copilot: "},
		"asked 10m ago": {10 * time.Minute, "#3 feat: x: "},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.epic()
			w.branch()
			w.write("gh/pr-list-open", `[{"number":3,"isDraft":false}]`)
			w.write("gh/rating", "medium: it changes 60 lines of code")
			ask := fmt.Sprintf(`,"headRefOid":"abc","comments":[{"author":{"login":"dkoosis"},"body":%q,"createdAt":%q}]}`, cubic.ask, time.Now().Add(-tt.ago).UTC().Format(time.RFC3339))
			p := strings.Replace(pullMedium(3, ""), green, green[:len(green)-1]+`,{"context":"sdlc/review","state":"SUCCESS"}]`, 1)
			w.write("gh/pr-view-3", strings.TrimSuffix(p, "}")+ask)
			got, err := w.sdlc("", "sweep", "-t", "0")
			if err != nil || !strings.HasPrefix(got, tt.want) {
				t.Fatalf("got %v\n%s\nwant %q", err, got, tt.want)
			}
			if asked := strings.Contains(w.calls(), "pr edit 3 --add-reviewer @copilot"); asked != (tt.ago > overdue) {
				t.Errorf("copilot asked: %v; calls:\n%s", asked, w.calls())
			}
			if _, err := os.Stat(w.dir + "/state/sdlc/benched.tsv"); err == nil {
				t.Error("cubic's silence wrote a bench")
			}
		})
	}
}

// With every bot benched, the sweep posts the Claude review itself, read in
// a worktree of the PR's head that it removes after, and leaves the sweep's
// checkout where it was; the read's cost goes to the sweep's spend. sdlc
// review --pr, the banner's step, posts it the same way, and on a PR rated
// none says so and reads nothing.
func TestScenarioSweepPostsClaudeReview(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	head := strings.TrimSpace(w.git("rev-parse", "feat"))
	w.write("state/sdlc/benched.tsv", "cubic\t2999-10-23\tmonthly limit\ncopilot\t2999-10-21\n")
	w.write("gh/pr-list-open", `[{"number":6,"isDraft":false}]`)
	w.write("gh/rating", "medium: it changes 60 lines of code")
	p := strings.Replace(pullMedium(6, ""), green, green[:len(green)-1]+`,{"context":"sdlc/review","state":"SUCCESS"}]`, 1)
	w.write("gh/pr-view-6", strings.TrimSuffix(p, "}")+`,"headRefOid":"`+head+`"}`)
	e := marshalOrPanic(map[string]any{"type": "result", "duration_ms": 12000, "total_cost_usd": 0.03, "result": `{"findings":0}`})
	w.write("answer", string(e)+"\n")
	w.script("claude", noPlugins+`pwd > "$WORLD/cwd"
git worktree list --porcelain > "$WORLD/wt"
cat > /dev/null
[ -e "$WORLD/fail" ] && exit 1
cat "$WORLD/answer"`)
	got, err := w.sdlc("", "sweep", "-t", "0")
	if want := "#6 feat: x: review: $0.03 "; err != nil || !strings.HasPrefix(got, want) || !strings.Contains(got, "posted on #6") {
		t.Fatalf("got %v\n%s\nwant %q", err, got, want)
	}
	if posted, _ := os.ReadFile(w.dir + "/gh/posted"); !strings.Contains(string(posted), `"commit_id":"`+head+`"`) || !strings.Contains(string(posted), "Review: claude/opus") {
		t.Errorf("not claude's review on the PR's head: %s", posted)
	}
	cwd, _ := os.ReadFile(w.dir + "/cwd")
	if dir := strings.TrimSpace(string(cwd)); !strings.Contains(dir, "sdlc-review-") {
		t.Errorf("claude read %s, not a worktree of its own", dir)
	} else if _, err := os.Stat(dir); err == nil || strings.Contains(w.git("worktree", "list"), "sdlc-review-") {
		t.Errorf("the worktree %s is left behind", dir)
	}
	if list, _ := os.ReadFile(w.dir + "/wt"); !lockedTemp(string(list), "sdlc-review-") {
		t.Errorf("claude read a worktree tidy may remove, not a locked one:\n%s", list)
	}
	if b := strings.TrimSpace(w.git("branch", "--show-current")); b != "main" {
		t.Errorf("the sweep's checkout moved to %q", b)
	}
	if strings.Contains(w.calls(), "pr comment 6") {
		t.Errorf("a bot was asked; calls:\n%s", w.calls())
	}
	// each rewrites the gate after it posts: once as the PR is read, once after
	gates := func() int {
		return strings.Count(w.calls(), "statuses/"+head+" -f state=") - strings.Count(w.calls(), "context=sdlc/review")
	}
	if gates() < 2 {
		t.Errorf("the sweep did not rewrite the gate after it posted; calls:\n%s", w.calls())
	}
	was := gates()
	// The banner's step does the same by hand.
	if got, err := w.sdlc("", "review", "--pr", "6"); err != nil || !strings.Contains(got, "posted on #6") {
		t.Errorf("sdlc review --pr: got %v\n%s", err, got)
	}
	if gates() < was+2 {
		t.Errorf("sdlc review --pr did not rewrite the gate after it posted; calls:\n%s", w.calls())
	}
	// a review that fails removes its worktree too
	w.write("fail", "")
	if got, _ := w.sdlc("", "review", "--pr", "6"); strings.Contains(w.git("worktree", "list"), "sdlc-review-") {
		t.Errorf("a failed review left its worktree:\n%s\n%s", w.git("worktree", "list"), got)
	}
	must(t, os.Remove(w.dir+"/fail"))
	// on a PR rated none it says so, and claude does not run
	must(t, os.Remove(w.dir+"/cwd"))
	w.write("gh/rating", "none: it changes no code")
	if got, err := w.sdlc("", "review", "--pr", "6"); err != nil || strings.TrimSpace(got) != "#6 is rated none: no review" {
		t.Errorf("sdlc review --pr, rated none: got %v\n%s", err, got)
	}
	if exists(w.dir + "/cwd") {
		t.Error("claude ran on a PR rated none")
	}
}

// cubic's limit notice on its turn's PR benches it, with its day and the
// notice's first line, and the PR goes to the next bot in turn, which is
// asked.
func TestScenarioSweepBenchesOnLimitNotice(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	w.write("gh/pr-list-open", `[{"number":6,"isDraft":false}]`)
	w.write("gh/rating", "medium: it changes 60 lines of code")
	at := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	notice := "cubic can't start this review because your workspace has reached its monthly review limit.\n\nReviews resume on 23 October 2999."
	comments := fmt.Sprintf(`,"headRefOid":"abc","comments":[{"author":{"login":"dkoosis"},"body":%q,"createdAt":%q},{"author":{"login":"cubic-dev-ai"},"body":%q,"createdAt":%q}]}`, cubic.ask, at, notice, at)
	p := strings.Replace(pull(6, ""), green, green[:len(green)-1]+`,{"context":"sdlc/review","state":"SUCCESS"}]`, 1)
	w.write("gh/pr-view-6", strings.TrimSuffix(p, "}")+comments)
	got, err := w.sdlc("", "sweep", "-t", "0")
	if want := "#6 feat: x: cubic benched until 2999-10-23; asked copilot: "; err != nil || !strings.HasPrefix(got, want) {
		t.Fatalf("got %v\n%s\nwant %q", err, got, want)
	}
	if data, _ := os.ReadFile(w.dir + "/state/sdlc/benched.tsv"); string(data) != "cubic\t2999-10-23\tcubic can't start this review because your workspace has reached its monthly review limit.\n" {
		t.Errorf("bench file: %q", data)
	}
	if c := w.calls(); !strings.Contains(c, "pr edit 6 --add-reviewer @copilot") {
		t.Errorf("copilot was not asked; calls:\n%s", c)
	}
}

// A green PR refused for a finding with no reply is given to the builder to
// answer, then read again: merged once the finding is answered, and left for
// dk, with merge's reason, after two rounds that leave it refused.
func TestScenarioSweepAnswersFindings(t *testing.T) {
	open := `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"path":"cmd/x.go","comments":{"nodes":[{"author":{"login":"cubic-dev-ai"}}]}}]}}}}}`
	for name, tt := range map[string]struct{ answers, want string }{
		"answered":     {"echo '{}' > \"$WORLD/gh/threads\"\n", "#5 feat: x: answering its review\n#5 feat: x: merged\n"},
		"not answered": {"", "#5 feat: x: answering its review\n#5 feat: x: answering its review\n#5 feat: x: left for dk after 2 rounds of fixes: the finding on cmd/x.go by cubic-dev-ai has no reply and is not resolved\n"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.epic()
			w.branch()
			w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
			w.write("gh/pr-view-5", pull(5, ""))
			w.write("gh/threads", open)
			w.script("claude", noPlugins+"cat >> \"$WORLD/prompt\"\ngit branch --show-current >> \"$WORLD/prompt\"\n"+tt.answers)
			got, err := w.sdlc("", "sweep", "-t", "0")
			if err != nil || !strings.HasPrefix(got+"\n", tt.want) {
				t.Fatalf("got %v\n%s\nwant\n%s", err, got, tt.want)
			}
			p, _ := os.ReadFile(w.dir + "/prompt")
			if rounds := strings.Count(tt.want, "answering"); strings.Count(string(p), "/sdlc:findings") != rounds || strings.Count(string(p), "changes.feat\n") != rounds {
				t.Errorf("the builder was not run %d times on the PR's branch with the findings prompt: %s", rounds, p)
			}
		})
	}
}

// A fix round's wait for CI ends: sdlc/gate left pending is not CI, so a PR
// whose CI passed is read again at once; CI that runs on is waited on for
// --replay at most. The fake gh's --watch, as the real one does, waits on
// the gate too (sdlc-1w03).
func TestScenarioSweepFixRoundStopsWaitingOnCI(t *testing.T) {
	open := `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"path":"cmd/x.go","comments":{"nodes":[{"author":{"login":"cubic-dev-ai"}}]}}]}}}}}`
	for name, checks := range map[string]string{
		"the gate stays pending": `[{"name":"check","bucket":"pass"},{"name":"sdlc/gate","bucket":"pending"}]`,
		"CI runs past --replay":  `[{"name":"check","bucket":"pending"},{"name":"sdlc/gate","bucket":"pending"}]`,
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.epic()
			w.branch()
			w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
			w.write("gh/pr-view-5", pull(5, ""))
			w.write("gh/threads", open)
			w.write("gh/checks", checks)
			w.script("gh", strings.Replace(fakes["gh"], `"pr comment")`, `"pr checks") case "$*" in *--watch*) sleep 30;; *) cat "$WORLD/gh/checks";; esac; exit 0;;
"pr comment")`, 1))
			w.script("claude", noPlugins+"cat > /dev/null\necho '{}' > \"$WORLD/gh/threads\"\n")
			began := time.Now()
			got, err := w.sdlc("", "sweep", "-t", "0", "--replay", "2s")
			if want := "#5 feat: x: answering its review\n#5 feat: x: merged\n"; err != nil || !strings.HasPrefix(got+"\n", want) {
				t.Fatalf("got %v\n%s\nwant\n%s", err, got, want)
			}
			if took := time.Since(began); took > 20*time.Second {
				t.Errorf("the sweep waited %s on CI, want it to move on", took.Round(time.Second))
			}
		})
	}
}

// The builder works on the PR's branch as GitHub holds it: a commit pushed
// there since, as update-branch's merge, is on the checkout it is given.
func TestScenarioSweepFixesTheBranchAsPushed(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	w.git("switch", "-q", "feat")
	w.write("work/cmd/y.go", "package main\n")
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "pushed since")
	w.git("push", "-q", "origin", "feat")
	w.git("reset", "-q", "--hard", "HEAD~1")
	w.git("switch", "-q", "main")
	w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
	w.write("gh/pr-view-5", pull(5, ""))
	w.write("gh/threads", `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"path":"cmd/x.go","comments":{"nodes":[{"author":{"login":"cubic-dev-ai"}}]}}]}}}}}`)
	w.script("claude", noPlugins+"cat > /dev/null\ngit log -1 --format=%s >> \"$WORLD/seen\"\n")
	if _, err := w.sdlc("", "sweep", "-t", "0"); err != nil {
		t.Fatal(err)
	}
	if seen, _ := os.ReadFile(w.dir + "/seen"); !strings.HasPrefix(string(seen), "pushed since\n") {
		t.Errorf("the builder saw the branch at %q, want the commit pushed since", seen)
	}
}

// A builder stopped mid-rebase, on a conflict, leaves the sweep back on main
// with no rebase in progress, so the PRs and beads after it go on; so does a
// sweep stopped by SIGTERM while the builder is mid-rebase.
func TestScenarioSweepAbortsAStuckRebase(t *testing.T) {
	for name, stop := range map[string]string{"the builder fails": "exit 1", "the sweep is stopped": "kill -TERM $PPID; sleep 10"} {
		t.Run(name, func(t *testing.T) { sweepStuckRebase(t, stop) })
	}
}

func sweepStuckRebase(t *testing.T, stop string) {
	t.Helper()
	w := newWorld(t)
	w.epic()
	w.branch()
	w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
	w.write("gh/pr-view-5", pull(5, ""))
	w.write("gh/threads", `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"path":"cmd/x.go","comments":{"nodes":[{"author":{"login":"cubic-dev-ai"}}]}}]}}}}}`)
	w.script("claude", noPlugins+`cat > /dev/null
git switch -q -c side main && echo a > c.txt && git add c.txt && git commit -qm a
git switch -q feat && echo b > c.txt && git add c.txt && git commit -qm b
git rebase -q side 2> /dev/null
`+stop+"\n")
	_, _ = w.sdlc("", "sweep", "-t", "0") // a stopped sweep ends in error
	if b := w.git("branch", "--show-current"); b != "main" {
		t.Errorf("the sweep ended on %q, want main", b)
	}
	if _, err := os.Stat(w.work + "/.git/rebase-merge"); err == nil {
		t.Error("a rebase is still in progress")
	}
}

// A branch switch that git refuses halfway, as loto's reference-transaction
// hook does while a peer shares the checkout, leaves main as it was: the
// sweep switches in the PR's worktree, not the main checkout (sdlc-lfq,
// sdlc-i5kk.1).
func TestScenarioSweepRestoresMainWhenSwitchRefused(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
	w.write("gh/pr-view-5", pull(5, ""))
	w.write("gh/threads", `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"path":"cmd/x.go","comments":{"nodes":[{"author":{"login":"cubic-dev-ai"}}]}}]}}}}}`)
	// origin's feat is a commit ahead of the local branch, so the switch
	// writes the local branch's older tree before the hook refuses it
	w.git("switch", "-q", "feat")
	w.write("work/cmd/x.go", "package main\n// newer\n")
	w.git("commit", "-q", "-am", "newer")
	w.git("push", "-q", "origin", "feat")
	w.git("reset", "-q", "--hard", "HEAD~1")
	w.git("switch", "-q", "main")
	w.script("hooks/reference-transaction", `[ "$1" = prepared ] && grep -q 'ref:refs/heads/feat HEAD' && { echo '✗ ref-refused' >&2; exit 1; }
exit 0`)
	w.git("config", "core.hooksPath", w.dir+"/bin/hooks")
	head := w.git("rev-parse", "HEAD")
	got, err := w.sdlc("", "sweep", "-t", "0")
	if err != nil || !strings.Contains(got, "switch -q feat: exit status 128") {
		t.Fatalf("got %v\n%s", err, got)
	}
	if st, now, on := w.git("status", "--porcelain", "--untracked-files=no"), w.git("rev-parse", "HEAD"), w.git("branch", "--show-current"); st != "" || now != head || on != "main" {
		t.Errorf("main was not left as it was: on %s at %s, want %s; status:\n%s\nsweep:\n%s", on, now, head, st, got)
	}
	if st := w.must(w.work+"/.claude/worktrees/feat", "git", "status", "--porcelain", "--untracked-files=no"); st != "" {
		t.Errorf("the refused switch left the PR's worktree changed:\n%s", st)
	}
}

// A sweep leaves a PR whose branch another session has checked out in a
// worktree of its own, as git switch in the main checkout did, and runs no
// builder there (sdlc-i5kk.1).
func TestScenarioSweepLeavesBranchCheckedOutElsewhere(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
	w.write("gh/pr-view-5", pull(5, ""))
	w.write("gh/threads", `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"path":"cmd/x.go","comments":{"nodes":[{"author":{"login":"cubic-dev-ai"}}]}}]}}}}}`)
	w.git("worktree", "add", "-q", w.dir+"/session", "feat")
	w.script("claude", noPlugins+`pwd >> "$WORLD/ran"`)
	got, err := w.sdlc("", "sweep", "-t", "0")
	if err != nil || !strings.Contains(got, "its branch is checked out in "+w.dir+"/session") {
		t.Fatalf("got %v\n%s", err, got)
	}
	if b, _ := os.ReadFile(w.dir + "/ran"); len(b) > 0 {
		t.Errorf("a builder ran in %s", b)
	}
}

// A sweep stopped by SIGTERM, or by SIGHUP as its session quits, while its
// builder has left changes stops on them, kept on the builder's branch in
// its worktree: a cancelled git status is not read as a clean tree
// (sdlc-8okz.4). The next sweep commits them there, notes the bead and
// builds on from them (sdlc-5290).
func TestScenarioSweepStopsOnChangesAfterCancel(t *testing.T) {
	for _, sig := range []string{"TERM", "HUP"} {
		t.Run(sig, func(t *testing.T) {
			w := newWorld(t)
			_, bead := w.epic()
			w.script("claude", noPlugins+`[ -e "$WORLD/second" ] && { cat > "$WORLD/prompt"; exit 0; }
touch "$WORLD/second"; cat > /dev/null
git switch -q -c `+bead+`-it
echo '// unsaved' >> main.go
printf '%s\n' '{"type":"assistant","message":{"content":[{"type":"text","text":"Step 1 of 2: writing the test."}]}}'
kill -`+sig+` $PPID; sleep 10
`)
			got, _ := w.sdlc("", "sweep") // a stopped sweep ends in error
			if !strings.Contains(got, "stopped: the builder left uncommitted changes") {
				t.Fatalf("the sweep did not stop on the builder's changes:\n%s", got)
			}
			tree := w.work + "/.claude/worktrees/" + bead + "-build-it"
			if b := w.must(tree, "git", "branch", "--show-current"); b != bead+"-it" {
				t.Errorf("the builder's worktree is on %q, want the builder's branch", b)
			}
			got, err := w.sdlc("", "sweep", bead)
			if err != nil || strings.Contains(got, "has uncommitted changes") {
				t.Fatalf("the next sweep did not take the bead up: %v\n%s", err, got)
			}
			if msg := w.must(tree, "git", "log", "-1", "--format=%s", "--", "main.go"); msg != "wip: "+bead+" "+sweepEnded {
				t.Errorf("the builder's change is in %q, want the wip commit", msg)
			}
			// what the builder last said holds " of 2: ", which a note that
			// starts with the stop and a comma would count toward stopped twice
			if notes := w.bd("comments", bead, "--json"); !strings.Contains(notes, sweepEnded+" before its builder finished, so not counted: it changed main.go, kept on "+bead+"-it. It last said: Step 1 of 2: writing the test.") {
				t.Errorf("no note on %s says its work was kept, uncounted:\n%s", bead, notes)
			}
			if p, _ := os.ReadFile(w.dir + "/prompt"); !strings.Contains(string(p), "An earlier builder was stopped") {
				t.Errorf("the next builder was not told to go on from the kept work:\n%s", p)
			}
		})
	}
	// a worktree a session made is left to it, though an ended sweep holds the bead
	t.Run("not a sweep's worktree", func(t *testing.T) {
		w := newWorld(t)
		_, bead := w.epic()
		tree := w.work + "/.claude/worktrees/" + bead + "-build-it"
		w.git("worktree", "add", "-q", "-b", bead+"-it", tree)
		w.write("work/.claude/worktrees/"+bead+"-build-it/main.go", "// a session's\n")
		w.must(w.work, "env", "BEADS_ACTOR=sweep-999999", "bd", "update", bead, "--claim")
		got, _ := w.sdlc("", "sweep", bead)
		if !strings.Contains(got, "not built: "+tree+" has uncommitted changes") {
			t.Errorf("the sweep did not leave the session's worktree:\n%s", got)
		}
		if st := w.must(tree, "git", "status", "--porcelain", "--untracked-files=no"); st == "" {
			t.Error("the session's changes were committed")
		}
	})
}

// A fix whose builder leaves changes stops the sweep there, with the
// changes kept in the PR's worktree, before any PR or bead after it; one
// that leaves a clean tree goes on as before (sdlc-8okz.4). Either way the
// main checkout stays on main (sdlc-i5kk.1).
func TestScenarioSweepStopsOnChangesAfterFix(t *testing.T) {
	for name, tt := range map[string]struct{ builder, want, on string }{
		"changes left": {"echo '// unsaved' >> main.go\n", "#5 feat: x: stopped: the builder left uncommitted changes\n", "feat"},
		"clean":        {"echo '{}' > \"$WORLD/gh/threads\"\n", "#5 feat: x: answering its review\n#5 feat: x: merged\n", "main"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			_, bead := w.epic()
			w.branch()
			w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
			w.write("gh/pr-view-5", pull(5, ""))
			w.write("gh/threads", `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"path":"cmd/x.go","comments":{"nodes":[{"author":{"login":"cubic-dev-ai"}}]}}]}}}}}`)
			w.script("claude", noPlugins+"grep -q 'Build bead' && exit\n"+tt.builder)
			got, _ := w.sdlc("", "sweep")
			if !strings.Contains(got, tt.want) {
				t.Fatalf("got\n%s\nwant\n%s", got, tt.want)
			}
			if built := strings.Contains(got, bead+" Build it: building"); built != (tt.on == "main") {
				t.Errorf("a bead was built: %v, want %v\n%s", built, tt.on == "main", got)
			}
			if b := w.git("branch", "--show-current"); b != "main" {
				t.Errorf("the main checkout ended on %q, want main", b)
			}
			if b, _ := os.ReadFile(w.work + "/.claude/worktrees/feat/main.go"); strings.Contains(string(b), "// unsaved") != (tt.on == "feat") {
				t.Errorf("the builder's change was lost or made: %q", b)
			}
		})
	}
}

// A finding a bot leaves on a PR the sweep shipped is answered before the
// sweep ends: the builder ships #8, cubic leaves a finding on it, and the
// sweep has the builder answer it on #8's branch, then merges #8
// (sdlc-sow.22).
func TestScenarioSweepAnswersFindingsOnWhatItShips(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	w.write("gh/pr-list-open", `[]`)
	w.write("gh/pr-list-built", `[{"number":8,"headRefName":"`+bead+`-it"}]`)
	w.write("gh/pr-view-built", strings.Replace(pull(8, ""), `"feat"`, `"`+bead+`-it"`, 1))
	w.write("gh/threads-built", `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"path":"cmd/x.go","comments":{"nodes":[{"author":{"login":"cubic-dev-ai"}}]}}]}}}}}`)
	w.script("claude", noPlugins+`if grep -q /sdlc:findings; then git branch --show-current > "$WORLD/fixed-on"; echo '{}' > "$WORLD/gh/threads"; exit; fi
git switch -q -c `+bead+`-it
git commit -q --allow-empty -m built
git push -q -u origin `+bead+`-it
cd "$WORLD/gh" && cp pr-list-built pr-list-open && cp pr-view-built pr-view-8 && cp threads-built threads
`)
	got, err := w.sdlc("", "sweep")
	want := bead + " Build it: building, limit 1h30m0s\n" + bead + " Build it: opus: shipped as #8\n#8 feat: x: answering its review\n#8 feat: x: merged\nno bead left to build"
	if err != nil || got != want {
		t.Fatalf("got %v\n%s\nwant\n%s", err, got, want)
	}
	if on, _ := os.ReadFile(w.dir + "/fixed-on"); string(on) != bead+"-it\n" {
		t.Errorf("the finding was not answered on #8's branch: %q", on)
	}
}

// A backlog sweep waits on the CI of a PR it shipped, has the builder fix it
// when it fails, then merges it, before it ends, so no second sweep is run
// by hand to merge it (sdlc-jm9n).
func TestScenarioSweepMergesWhatItShipsOnceGreen(t *testing.T) {
	for name, tc := range map[string]struct {
		failed bool
		want   string
	}{
		"its CI passes": {want: "#8 feat: x: waiting for its CI, limit 1h0m0s\n#8 feat: x: merged\nno bead left to build"},
		"its CI fails":  {failed: true, want: "#8 feat: x: waiting for its CI, limit 1h0m0s\n#8 feat: x: fixing its CI\n#8 feat: x: merged\nno bead left to build"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			_, bead := w.epic()
			w.write("gh/pr-list-open", `[]`)
			w.write("gh/pr-list-built", `[{"number":8,"headRefName":"`+bead+`-it"}]`)
			green := strings.Replace(pull(8, ""), `"feat"`, `"`+bead+`-it"`, 1)
			w.write("gh/pr-view-green", green)
			w.write("gh/pr-view-failing", strings.Replace(green, `"conclusion":"SUCCESS"`, `"conclusion":"FAILURE"`, 1))
			w.write("gh/pr-view-built", strings.Replace(green, `{"status":"COMPLETED","conclusion":"SUCCESS"}`, `{"name":"check","status":"IN_PROGRESS","startedAt":"`+time.Now().UTC().Format(time.RFC3339)+`"}`, 1))
			w.script("claude", noPlugins+`case "$(cat)" in "Fix the failing CI"*) cp "$WORLD/gh/pr-view-green" "$WORLD/gh/pr-view-8"; exit;; esac
git switch -q -c `+bead+`-it
git commit -q --allow-empty -m built
git push -q -u origin `+bead+`-it
cd "$WORLD/gh" && cp pr-list-built pr-list-open && cp pr-view-built pr-view-8
`)
			// CI ends green, or failing the first time it is watched
			ends := `cp "$WORLD/gh/pr-view-green" "$WORLD/gh/pr-view-8"`
			if tc.failed {
				ends = `[ -f "$WORLD/failed" ] || { touch "$WORLD/failed"; cp "$WORLD/gh/pr-view-failing" "$WORLD/gh/pr-view-8"; }`
			}
			w.script("gh", `case "$*" in "pr checks 8 --json name,bucket") `+ends+`;;
"pr merge 8"*) echo '[]' > "$WORLD/gh/pr-list-open";; esac
`+fakes["gh"])
			got, err := w.sdlc("", "sweep")
			if err != nil || !strings.Contains(got, tc.want) {
				t.Fatalf("want #8's CI seen to and #8 merged before the sweep ends; got %v\n%s", err, got)
			}
		})
	}
}

// A finding on a PR the sweep shipped that two rounds leave unanswered is
// left for dk for the rest of the sweep: the next bead built does not give
// the builder two more rounds on it.
func TestScenarioSweepKeepsRoundsAcrossBeads(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	w.bd("create", "Build more", "--silent")
	w.write("gh/pr-list-open", `[]`)
	w.write("gh/pr-list-built", `[{"number":8,"headRefName":"`+bead+`-it"}]`)
	w.write("gh/pr-view-built", strings.Replace(pull(8, ""), `"feat"`, `"`+bead+`-it"`, 1))
	w.write("gh/threads-built", `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"path":"cmd/x.go","comments":{"nodes":[{"author":{"login":"cubic-dev-ai"}}]}}]}}}}}`)
	w.script("claude", noPlugins+`if grep -q /sdlc:findings; then echo >> "$WORLD/answered"; exit; fi
[ -e "$WORLD/shipped" ] && exit
touch "$WORLD/shipped"
git switch -q -c `+bead+`-it
git commit -q --allow-empty -m built
git push -q -u origin `+bead+`-it
cd "$WORLD/gh" && cp pr-list-built pr-list-open && cp pr-view-built pr-view-8 && cp threads-built threads
`)
	got, err := w.sdlc("", "sweep")
	if left := strings.Count(got, "#8 feat: x: left for dk after 2 rounds"); err != nil || left != 2 {
		t.Fatalf("got %v\n%s", err, got)
	}
	if a, _ := os.ReadFile(w.dir + "/answered"); len(a) != 2 {
		t.Errorf("the builder answered #8 %d times, want 2:\n%s", len(a), got)
	}
}

// A builder past its time limit is stopped, and what it left, new files or
// changed ones, is kept (sdlc-4w9t), so the sweep goes on to the next bead.
// The first builder here never exits; the second ends at once.
func TestScenarioSweepTimeLimit(t *testing.T) {
	for name, leaves := range map[string]string{"untracked": "touch stray\n", "dirty": "echo x >> main.go\n"} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			epic, _ := w.epic()
			w.bd("create", "Build more", "--parent", epic, "--silent")
			w.script("claude", noPlugins+"[ -e \"$WORLD/second\" ] && exit 0\ntouch \"$WORLD/second\"\n"+leaves+"exec sleep 1000")
			got, err := w.sdlc("", "sweep", "--minutes", "0.01")
			stopped, went := strings.Count(got, ": opus: stopped at the time limit (600ms)"), strings.Contains(got, ": no PR opened")
			if err != nil || stopped != 1 || !went || strings.Contains(got, "uncommitted") {
				t.Errorf("got %v\n%s", err, got)
			}
		})
	}
}

// A builder that opened its PR and then hangs behind a background task is
// stopped and kept like any other: it may hold a commit it never pushed, so this
// round does not merge its PR on its word. The PR stays open for a later one,
// and the line says GitHub has it open.
func TestScenarioSweepShippedThenHung(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	w.write("gh/pr-list-built", `[{"number":8,"state":"OPEN","headRefName":"`+bead+`-it"}]`)
	w.write("gh/pr-view-8", pull(8, ""))
	w.script("claude", noPlugins+"git switch -q -c "+bead+"-it\ngit commit -q --allow-empty -m built\ncp \"$WORLD/gh/pr-list-built\" \"$WORLD/gh/pr-list-open\"\ncp \"$WORLD/gh/pr-list-built\" \"$WORLD/gh/pr-list-all\"\ngit commit -q --allow-empty -m 'not pushed'\nexec sleep 1000")
	got, err := w.sdlc("", "sweep", "--minutes", "0.01")
	if err != nil || !strings.Contains(got, "stopped at the time limit") || strings.Contains(got, "shipped as #8") || !strings.Contains(got, "#8 is open on GitHub") {
		t.Errorf("got %v\n%s", err, got)
	}
}

// A bead whose PR merged on GitHub while its builder ran, as dk merging it
// by hand, is reported merged, whether the limit stopped its builder or it
// ended with no PR open: no wip commit, no note, and the bead not reopened,
// so no session pushes the branch again (sdlc-a4pe). A PR on its branch
// that merged before the build began is an earlier round's: the PR the
// builder opens is the one shipped.
func TestScenarioSweepSeesPRMergedOutside(t *testing.T) {
	merged := func(n int, at, bead string) string {
		return fmt.Sprintf(`{"number":%d,"state":"MERGED","mergedAt":"%s","headRefName":"%s-it","title":"feat: x","body":"Closes: %s\n"}`, n, at, bead, bead)
	}
	for name, tt := range map[string]struct{ earlier, ends, want string }{
		"stopped":          {"", "exec sleep 1000", "merged as #747; its builder stopped at the time limit"},
		"ended":            {"", "exit 0", "merged as #747"},
		"an earlier merge": {"2020-01-02T03:04:05Z", "exit 0", "shipped as #8"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			_, bead := w.epic()
			ship := `printf '[%s]' "$(sed "s/@AT@/$(date -u +%Y-%m-%dT%H:%M:%SZ)/" "$WORLD/gh/pr-built")" > "$WORLD/gh/pr-list-all"`
			w.write("gh/pr-built", merged(747, "@AT@", bead))
			if tt.earlier != "" {
				w.write("gh/pr-list-all", "["+merged(5, tt.earlier, bead)+"]")
				w.write("gh/pr-view-8", pull(8, ""))
				ship = `printf '[{"number":8,"state":"OPEN","headRefName":"%s-it"}]' ` + bead + ` > "$WORLD/gh/pr-list-open"`
			}
			w.script("claude", noPlugins+"git switch -q -c "+bead+"-it\ngit commit -q --allow-empty -m built\n"+ship+"\n"+tt.ends)
			got, err := w.sdlc("", "sweep", "--minutes", "0.01")
			if err != nil || !strings.Contains(got, bead+" Build it: opus: "+tt.want) || strings.Contains(got, "kept on") || strings.Contains(got, "no PR opened") {
				t.Errorf("got %v\n%s\nwant %q", err, got, tt.want)
			}
			if subject := w.git("log", "-1", "--format=%s", bead+"-it"); subject != "built" {
				t.Errorf("the branch's last commit is %q, want the builder's", subject)
			}
			if notes := w.bd("comments", bead, "--json"); strings.Contains(notes, "time limit") {
				t.Errorf("the bead's notes: %s", notes)
			}
		})
	}
}

// A builder stopped at the time limit leaves its work as a wip commit on the
// bead's branch and a note on the bead. The next sweep's builder starts on
// that branch and is told the note; once the limit has stopped it twice,
// the sweep after builds it no more and names it for a session (sdlc-4w9t).
func TestScenarioSweepKeepsStoppedWork(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	branch := bead + "-build-it"
	w.script("claude", noPlugins+`cat > "$WORLD/prompt-$(git branch --show-current)"
printf '%s\n' '{"type":"assistant","message":{"content":[{"type":"text","text":"Writing the test."}]}}'
echo x >> main.go; touch new_test.go
exec sleep 1000`)
	got, err := w.sdlc("", "sweep", "--minutes", "0.01")
	if err != nil || !strings.Contains(got, "stopped at the time limit (600ms)") || !strings.Contains(got, "kept on "+branch) {
		t.Fatalf("first sweep: %v\n%s", err, got)
	}
	if files := w.git("log", "-1", "--format=%s", "--name-only", branch); files != "wip: "+bead+" stopped at the time limit\n\nmain.go\nnew_test.go" {
		t.Errorf("the branch's last commit is %q", files)
	}
	if notes := w.bd("comments", bead, "--json"); !strings.Contains(notes, "1 of 2: it changed main.go, new_test.go, kept on "+branch+". It last said: Writing the test.") {
		t.Errorf("the bead's note: %s", notes)
	}
	got, err = w.sdlc("", "sweep", "--minutes", "0.01")
	prompt, _ := os.ReadFile(w.dir + "/prompt-" + branch)
	if err != nil || !strings.Contains(string(prompt), "Its note: stopped at the time limit, 1 of 2") || !strings.Contains(got, "stopped twice, so a session builds it") {
		t.Fatalf("second sweep: %v\n%s\nits builder, on %s, was told:\n%s", err, got, branch, prompt)
	}
	must(t, os.Remove(w.dir+"/prompt-"+branch))
	got, err = w.sdlc("", "sweep", "--minutes", "0.01")
	if _, ran := os.Stat(w.dir + "/prompt-" + branch); err != nil || ran == nil || !strings.Contains(got, bead+" Build it: skipped, stopped twice; build it in a session") {
		t.Errorf("third sweep: %v\n%s", err, got)
	}
}

// Each builder run leaves one line in the runs file, which a later run of its
// bead does not overwrite as it does the log: a run the limit stopped, priced
// from the usage its stream shows, the rebuild of its bead, a silence stop,
// the merge of that bead's PR and each of a PR's fix rounds count once each, and --outcomes
// prints what the stopped run cost as a share of all (sdlc-rypz.12).
func TestScenarioSweepRecordsEveryRun(t *testing.T) {
	w := newWorld(t)
	epic, bead := w.epic()
	// the stopped run used 100000 input and 5000 output tokens of opus: $0.50
	w.script("claude", noPlugins+`cat > /dev/null
n=$(cat "$WORLD/n" 2>/dev/null || echo 0)
echo $((n+1)) > "$WORLD/n"
case $n in
0) printf '%s\n' '{"type":"assistant","message":{"id":"m1","model":"claude-opus-5-5","usage":{"input_tokens":100000,"output_tokens":5000},"content":[{"type":"text","text":"Working."}]}}'
   exec sleep 1000;;
1) printf '%s\n' '{"type":"result","duration_ms":1000,"total_cost_usd":1.00,"result":"built"}';;
2) printf '%s\n' '{"type":"assistant","message":{"id":"m2","model":"claude-opus-5-5","usage":{"input_tokens":100000,"output_tokens":5000},"content":[{"type":"text","text":"Working."}]}}'
   exec sleep 1000;;
3) bd close `+epic+` >/dev/null;;
*) printf '%s\n' '{"type":"result","duration_ms":1000,"total_cost_usd":0.50,"result":"fixed"}';;
esac`)
	sweep := func(args ...string) {
		t.Helper()
		if got, err := w.sdlc("", append([]string{"sweep"}, args...)...); err != nil {
			t.Fatalf("sweep %v: %v\n%s", args, err, got)
		}
	}
	sweep("--minutes", "0.01")                 // the stop
	sweep("--minutes", "1")                    // the rebuild
	sweep("--silence", "1s", "--minutes", "1") // a silence stop counts like the limit's
	w.write("gh/pr-list-merged", `[{"number":180,"title":"feat: it","baseRefName":"main","body":"Closes: `+bead+`\n"}]`)
	sweep("--minutes", "1") // the merge: the sweep closes the bead and checks its epic
	w.branch()
	w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
	w.write("gh/pr-view-5", pull(5, ""))
	w.write("gh/threads", `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"path":"cmd/x.go","comments":{"nodes":[{"author":{"login":"cubic-dev-ai"}}]}}]}}}}}`)
	sweep("-t", "0") // two fix rounds
	runs, _ := os.ReadFile(w.dir + "/state/sdlc/sweep/runs.jsonl")
	var got []string
	for line := range strings.Lines(string(runs)) {
		var r struct {
			Bead    string  `json:"bead"`
			Outcome string  `json:"outcome"`
			Cost    float64 `json:"cost"`
		}
		must(t, json.Unmarshal([]byte(line), &r))
		got = append(got, fmt.Sprintf("%s %s %.2f", r.Bead, r.Outcome, r.Cost))
	}
	if want := []string{bead + " limit 0.50", bead + " done 1.00", bead + " silent 0.50", epic + "-check done 0.00", "pr-5 done 0.50", "pr-5 done 0.50"}; !slices.Equal(got, want) {
		t.Errorf("runs file:\n%s\nwant %v", runs, want)
	}
	out, err := w.sdlc("", "--outcomes")
	if want := "builder runs stopped at the limit: 2 of 6, $1.00, 33% of $3.00 builder cost\n"; err != nil || !strings.Contains(out, want) {
		t.Errorf("--outcomes: %v\n%s\nwant the line %q", err, out, want)
	}
}

// A builder fixing a PR, stopped at the time limit, leaves its work as a wip
// commit on the PR's branch, so the sweep goes on, and the next builder of
// that PR is told of it. After two, the sweep runs no builder on that PR and
// names it for a session (sdlc-4w9t).
func TestScenarioSweepKeepsStoppedFix(t *testing.T) {
	for name, leaves := range map[string]string{"changes": "echo '// unsaved' >> main.go\n", "a commit of its own": "git commit -q --allow-empty -m mine\n"} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.epic()
			w.branch()
			w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
			w.write("gh/pr-view-5", pull(5, ""))
			w.write("gh/threads", `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"path":"cmd/x.go","comments":{"nodes":[{"author":{"login":"cubic-dev-ai"}}]}}]}}}}}`)
			w.script("claude", noPlugins+`cat >> "$WORLD/prompts"
printf '%s\n' '{"type":"assistant","message":{"content":[{"type":"text","text":"Writing the fix."}]}}'
`+leaves+`exec sleep 1000`)
			got, err := w.sdlc("", "sweep", "-t", "0", "--minutes", "0.01")
			if err != nil || !strings.Contains(got, "stopped at the time limit") || !strings.Contains(got, "a wip commit on feat marks where it stopped") || strings.Contains(got, "uncommitted") {
				t.Fatalf("first sweep: %v\n%s", err, got)
			}
			if msg := w.git("log", "-1", "--format=%B", "feat"); !strings.Contains(msg, "wip: PR #5 stopped at the time limit\n\nIt last said: Writing the fix.") {
				t.Errorf("the branch's last commit is %q", msg)
			}
			if prompts, _ := os.ReadFile(w.dir + "/prompts"); strings.Contains(string(prompts), "wip commit") {
				t.Errorf("the first builder was told of a wip commit:\n%s", prompts)
			}
			if got, err = w.sdlc("", "sweep", "-t", "0", "--minutes", "0.01"); err != nil {
				t.Fatalf("second sweep: %v\n%s", err, got)
			}
			if prompts, _ := os.ReadFile(w.dir + "/prompts"); !strings.Contains(string(prompts), "up to the wip commit on top") {
				t.Errorf("the second builder was not told of the wip commit:\n%s", prompts)
			}
			must(t, os.Remove(w.dir+"/prompts"))
			got, err = w.sdlc("", "sweep", "-t", "0", "--minutes", "0.01")
			if _, ran := os.Stat(w.dir + "/prompts"); err != nil || ran == nil || !strings.Contains(got, "stopped twice; fix it in a session") {
				t.Errorf("third sweep: %v\n%s", err, got)
			}
		})
	}
}

// A builder that prints once and then hangs is stopped at the silence limit,
// well before --minutes. The report says it went silent, its work is kept as
// at the time limit, and the sweep goes on to the next bead. A builder that
// keeps printing past that limit runs on (sdlc-5cjn).
func TestScenarioSweepSilentBuilder(t *testing.T) {
	said := `printf '%s\n' '{"type":"assistant","message":{"content":[{"type":"text","text":"Writing the test."}]}}'` + "\n"
	t.Run("hangs", func(t *testing.T) {
		w := newWorld(t)
		epic, _ := w.epic()
		w.bd("create", "Build more", "--parent", epic, "--silent")
		w.script("claude", noPlugins+"[ -e \"$WORLD/second\" ] && exit 0\ntouch \"$WORLD/second\"\necho x >> main.go\n"+said+"exec sleep 1000")
		got, err := w.sdlc("", "sweep", "--silence", "2s", "--minutes", "1")
		if err != nil || strings.Count(got, ": opus: stopped when it went silent (2s), see ") != 1 || !strings.Contains(got, "kept on ") || !strings.Contains(got, ": no PR opened") || strings.Contains(got, atLimit) {
			t.Fatalf("got %v\n%s", err, got)
		}
		if log := w.git("log", "--all", "--format=%s"); !strings.Contains(log, " stopped when it went silent") {
			t.Errorf("no wip commit says so:\n%s", log)
		}
	})
	t.Run("keeps printing", func(t *testing.T) {
		w := newWorld(t)
		w.epic()
		w.script("claude", noPlugins+"for i in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15; do\n"+said+"sleep 0.2\ndone")
		got, err := w.sdlc("", "sweep", "--silence", "2s", "--minutes", "1")
		if err != nil || strings.Contains(got, "silent") || !strings.Contains(got, ": no PR opened") {
			t.Errorf("got %v\n%s", err, got)
		}
	})
	// the sweep's end cuts the time limit short, not the silence limit, so a
	// silent builder near its end has had the whole of what stopped it
	t.Run("counts near the sweep's end", func(t *testing.T) {
		w := newWorld(t)
		epic, first := w.epic()
		second := w.bd("create", "Build more", "--parent", epic, "--silent")
		w.script("claude", noPlugins+"[ -e \"$WORLD/second\" ] || { touch \"$WORLD/second\"; exit 0; }\n"+said+"exec sleep 1000")
		got, err := w.sdlc("", "sweep", "--silence", "2s", "-t", "1m", "--minutes", "5")
		notes := w.bd("comments", first, "--json") + w.bd("comments", second, "--json")
		if err != nil || !strings.Contains(notes, "stopped when it went silent, 1 of 2: ") {
			t.Errorf("got %v\n%s\nits notes: %s", err, got, notes)
		}
	})
	t.Run("fixing a PR", func(t *testing.T) {
		w := newWorld(t)
		w.epic()
		w.branch()
		w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
		w.write("gh/pr-view-5", pull(5, ""))
		w.write("gh/threads", `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"path":"cmd/x.go","comments":{"nodes":[{"author":{"login":"cubic-dev-ai"}}]}}]}}}}}`)
		w.script("claude", noPlugins+"echo '// unsaved' >> main.go\n"+said+"exec sleep 1000")
		got, err := w.sdlc("", "sweep", "-t", "0", "--silence", "2s", "--minutes", "1")
		if err != nil || !strings.Contains(got, "stopped when it went silent (2s)") || !strings.Contains(got, "a wip commit on feat marks where it stopped") {
			t.Fatalf("got %v\n%s", err, got)
		}
		if msg := w.git("log", "-1", "--format=%B", "feat"); !strings.Contains(msg, "wip: PR #5 stopped when it went silent\n\nIt last said: Writing the test.") {
			t.Errorf("the branch's last commit is %q", msg)
		}
	})
}

// A builder stopped in the middle of a rebase has it aborted, so its commits
// stay on its branch, with no conflict markers kept (sdlc-4w9t).
func TestScenarioSweepStoppedMidRebase(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	branch := bead + "-build-it"
	w.script("claude", noPlugins+`cat > /dev/null
git switch -q -c `+branch+`
echo mine > main.go; git commit -qam mine
git switch -q --detach HEAD~1
echo theirs > main.go; git commit -qam theirs
other=$(git rev-parse HEAD)
git switch -q `+branch+`
git rebase "$other" > /dev/null 2>&1
exec sleep 1000`)
	got, err := w.sdlc("", "sweep", "--minutes", "0.01")
	if err != nil || !strings.Contains(got, "it changed main.go, kept on "+branch) || strings.Contains(got, "not kept") || strings.Contains(got, "uncommitted") {
		t.Fatalf("got %v\n%s", err, got)
	}
	if subject := w.git("log", "-1", "--format=%s", branch); subject != "mine" {
		t.Errorf("the branch's last commit is %q", subject)
	}
}

// A sweep shorter than --minutes gives its first builder all it has, so that
// builder's stop counts toward stopped twice (sdlc-4w9t).
func TestScenarioSweepShorterThanLimit(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	w.script("claude", noPlugins+"cat > /dev/null\necho x >> main.go\nexec sleep 1000")
	got, err := w.sdlc("", "sweep", "-t", "600ms")
	if err != nil || !strings.Contains(got, "stopped at the time limit (600ms)") {
		t.Fatalf("got %v\n%s", err, got)
	}
	if notes := w.bd("comments", bead, "--json"); !strings.Contains(notes, "stopped at the time limit, 1 of 2: ") {
		t.Errorf("the bead's note: %s", notes)
	}
}

// A sweep prints what the builder says as it says it, and the bead's log
// fills as it goes: this builder says two things, then waits for the test to
// have seen both before it prints its result.
func TestScenarioSweepNarrates(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	say := func(text string) string {
		return `printf '%s\n' '{"type":"assistant","message":{"content":[{"type":"text","text":"` + text + `"}]}}'` + "\n"
	}
	// The builder speaks, then waits for the test to have read its words, so
	// words read while it waits were narrated as it ran; if no one reads them
	// it gives up and fails, and the closing line says so.
	w.script("claude", noPlugins+"cat > /dev/null\n"+say("Reading the bead.")+say(`Running the tests.\nThen more.`)+
		"i=0; until [ -e \"$WORLD/seen\" ]; do [ $i -ge 100 ] && exit 1; sleep 0.1; i=$((i+1)); done\n"+
		`printf '%s\n' '{"type":"result","duration_ms":61000,"total_cost_usd":1.5}'`)
	cmd := exec.Command(sdlcBin, "sweep")
	cmd.Dir, cmd.Env = w.work, w.env
	out, err := cmd.StdoutPipe()
	must(t, err)
	must(t, cmd.Start())
	// a hung sweep is killed, which closes its output and fails the test,
	// long after a loaded machine would have finished it
	defer time.AfterFunc(time.Minute, func() { _ = cmd.Process.Kill() }).Stop()
	lines := make(chan string)
	go func() {
		for sc := bufio.NewScanner(out); sc.Scan(); {
			lines <- sc.Text()
		}
		close(lines)
	}()
	for _, want := range []string{bead + " Build it: building, limit 1h30m0s", "  Reading the bead.", "  Running the tests."} {
		if got := <-lines; got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	if log, _ := os.ReadFile(w.dir + "/state/sdlc/sweep/" + bead + ".log"); !strings.Contains(string(log), "Running the tests.") {
		t.Errorf("the log does not hold the builder's events while it runs: %q", log)
	}
	w.write("seen", "")
	if got := <-lines; !strings.HasPrefix(got, bead+" Build it: opus: no PR opened") || !strings.HasSuffix(got, ", $1.50)") {
		t.Errorf("the builder's words came only after it stopped, or the closing line lacks its time or cost: %q", got)
	}
	for range lines {
	}
	must(t, cmd.Wait())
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
// shows another session holding the repo, it removes no worktree and says so,
// and still deletes merged branches. It keeps a clean worktree loto check
// --worktree refuses (a session with no lock is in it). With no peer, it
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
	peer := "removed: no worktree: loto shows another session holding the repo: target=a.go owner=12df"
	if got, err := w.sdlc("", "wrap", "--tidy-only", "--unattended"); err != nil || !strings.Contains(got, peer) || !strings.Contains(got, "removed: branch merged") {
		t.Fatalf("got %v\n%s", err, got)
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

// shippedWorktree adds a worktree on a branch with a commit of its own, pushed:
// tidy keeps a branch with no commit beyond origin/main, as its owner may have
// just begun.
func (w *world) shippedWorktree(name, branch string) {
	w.git("worktree", "add", "-q", w.dir+"/"+name, "-b", branch, "main")
	w.must(w.dir+"/"+name, "git", "commit", "-q", "--allow-empty", "-m", "built")
	w.git("push", "-q", "origin", branch)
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

// wrap --tidy-only keeps every worktree, and says why, when loto is missing
// or loto check --worktree errors; with loto answering it removes a clean
// pushed worktree.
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

	w.script("loto", `[ "$1 $2" = "check --worktree" ] && { echo boom >&2; exit 2; }
`+fakes["loto"])
	if got := tidy(); !kept() || !strings.Contains(got, "kept: worktree peer: loto check --worktree "+w.dir+"/peer") {
		t.Errorf("loto check errors: kept=%v\n%s", kept(), got)
	}

	w.without("loto")
	if got := tidy(); !kept() || !strings.Contains(got, "kept: every worktree: loto is missing") {
		t.Errorf("loto missing: kept=%v\n%s", kept(), got)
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

// With a bot benched and a worktree holding unpushed commits, the banner
// dk is shown names neither and the session's context names both, on every
// session start, and nothing records what was shown (sdlc-kmjg.5). With no
// bot benched it says nothing of bots (sdlc-sow.6).
func TestScenarioBannerAsideForAgent(t *testing.T) {
	w := newWorld(t)
	w.epic()
	if quiet, err := w.sdlc(""); err != nil || strings.Contains(quiet, "cubic") || strings.Contains(quiet, "copilot") {
		t.Errorf("no bot benched: %v\n%s", err, quiet)
	}
	w.write("state/sdlc/benched.tsv", "cubic\t2999-10-23\tmonthly limit\n")
	w.git("worktree", "add", "-q", w.dir+"/held", "-b", "held", "main")
	w.must(w.dir+"/held", "git", "commit", "-q", "--allow-empty", "-m", "built, not shipped")
	bot := "cubic benched until 2999-10-23 (monthly limit): it resumes then, or sooner with flex capacity or credits on its plan at https://www.cubic.dev/settings/billing"
	held := "Not shipped: " + w.dir + "/held on held"
	// the repo's page has read-first links: the context gets the whole report, then them (R55)
	w.write("pages"+w.work+".json", fmt.Sprintf(acmeLines, w.dir+"/vault/projects/acme/_index.md"))
	ago := regexp.MustCompile(`last commit [^.]* ago`) // the clock moves between the two runs
	for _, at := range []string{"first", "again"} {
		shown, agent := w.hook()
		if strings.Contains(shown, "cubic") || strings.Contains(shown, "besides main") || strings.Contains(shown, "Read first") {
			t.Errorf("%s: dk's banner names a bot, a leftover or the page's links:\n%s", at, shown)
		}
		if !strings.Contains(agent, bot) || !strings.Contains(agent, held) {
			t.Errorf("%s: the context lacks the bot or the worktree:\n%s\nwant %q and %q", at, agent, bot, held)
		}
		words := func(s string) string { return strings.Join(strings.Fields(ago.ReplaceAllString(s, "")), " ") } // the context wraps at 80, the report at the terminal's width
		if report, _ := w.sdlc(""); !strings.HasPrefix(words(agent), words(report)) || !strings.HasSuffix(agent, acmeNotes(w.dir+"/vault")) {
			t.Errorf("%s: want the whole report, then the page's links:\n%s\nreport:\n%s", at, agent, report)
		}
	}
	if _, err := os.Stat(w.dir + "/state/sdlc/seen.tsv"); !os.IsNotExist(err) {
		t.Errorf("seen.tsv written: %v", err)
	}
}

// A session start files no item a PR. Once a week it files one digest in
// dk's review queue, written by a model over the PRs merged since the last
// that change a rule, each sentence linked to its PR; none when the model
// keeps no change. No banner, nor the session's context, lists a rule line.
// A digest that fails files nothing and marks nothing seen, is named in
// the context and is filed at the next session start (R12).
func TestScenarioBannerRules(t *testing.T) {
	w := newWorld(t)
	w.epic()
	state, queue := w.dir+"/state/sdlc/", w.dir+"/vault/logs/review/"
	tip := func() string { return strings.TrimSpace(w.git("rev-parse", "origin/main")) }
	marked := func() string { b, _ := os.ReadFile(state + "rules.seen"); return string(b) }
	items := func() []string { e, _ := filepath.Glob(queue + "*.md"); return e }
	push := func(msg string, files map[string]string) {
		t.Helper()
		for path, body := range files {
			w.write("work/"+path, body)
		}
		w.git("add", "-A")
		w.git("commit", "-q", "-m", msg)
		w.git("push", "-q", "origin", "main")
	}
	pr := func(n int, body string) {
		w.write(fmt.Sprintf("gh/pr-view-%d", n), fmt.Sprintf(`{"url":"https://github.com/o/work/pull/%d","title":"feat: rule %d","body":%q}`, n, n, body))
	}
	// the model answers $WORLD/digest-reply, keeps its prompt, and fails with $WORLD/model-fails
	w.script("claude", noPlugins+`[ "$1" = "-p" ] || exit 0
cat > "$WORLD/digest-prompt"
[ -e "$WORLD/model-fails" ] && exit 1
cat "$WORLD/digest-reply"`)
	reply := func(sentences map[int]string) {
		c := make([]string, 0, len(sentences))
		for n, s := range sentences {
			c = append(c, fmt.Sprintf(`{"pr":"https://github.com/o/work/pull/%d","sentence":%q}`, n, s))
		}
		w.write("digest-reply", "Here it is:\n{\"changes\":["+strings.Join(c, ",")+"]}\n")
	}
	due := func() {
		w.write("state/sdlc/rules.digest", time.Now().Add(-8*24*time.Hour).UTC().Format(time.RFC3339)+"\n")
	}
	// digest is a session start a week after the last digest, and the
	// digest it starts, run to its end: the digest's time moved on, or why
	// it failed written down anew
	digest := func() (agent string) {
		t.Helper()
		due()
		start := time.Now()
		was, _ := os.ReadFile(state + "rules.digest")
		_, agent = w.hook()
		for end := time.Now().Add(40 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			now, _ := os.ReadFile(state + "rules.digest")
			if f, err := os.Stat(state + "rules.digest.failed"); err == nil && f.ModTime().After(start) || !bytes.Equal(now, was) {
				if l, err := os.Open(state + "locks/rules-digest.lock"); err == nil { // wait for the digest to let go
					_ = syscall.Flock(int(l.Fd()), syscall.LOCK_EX)
					_ = l.Close()
				}
				return agent
			}
		}
		t.Fatalf("the digest did not end")
		return ""
	}
	if shown, _ := w.hook(); len(items()) > 0 || strings.Contains(shown, "Merge what is green") {
		t.Errorf("no seen commit yet, yet an item filed: %v\n%s", items(), shown)
	}
	if !strings.HasSuffix(marked(), "\t"+tip()+"\n") || !exists(state+"rules.digest") {
		t.Fatalf("session start did not record main and the digest's start: %q", marked())
	}
	before := tip()
	push("feat: R1 says merge what is green (#7)", map[string]string{"SPEC.md": "# S\n\n**R1.** Merge what is green.\n"})
	push("docs: prose (#17)", map[string]string{"README.md": "prose\n"})
	pr(7, "Merging now waits for green CI, so a red PR stays open.\n\nMeets: R1.")
	// a week not yet out: nothing filed, nothing marked, no rule line shown
	shown, agent := w.hook()
	for _, s := range []string{shown, agent} {
		if strings.Contains(s, "Merge what is green") || strings.Contains(s, "R1") {
			t.Errorf("session start lists a rule line:\n%s", s)
		}
	}
	if len(items()) > 0 || !strings.HasSuffix(marked(), "\t"+before+"\n") {
		t.Errorf("a digest not due filed %v or marked %q", items(), marked())
	}
	reply(map[int]string{7: "Claude now merges a change only once its checks pass, so a broken change stays open."})
	digest()
	got := items()
	if len(got) != 1 || !strings.HasSuffix(marked(), "\t"+tip()+"\n") || exists(state+"rules.digest.failed") {
		t.Fatalf("the digest: %v, seen %q", got, marked())
	}
	item, _ := os.ReadFile(got[0])
	_, body, _ := strings.Cut(string(item), "\n## What changes")
	body = strings.ReplaceAll("## What changes"+body, time.Now().Format("Jan 2"), "<date>")
	golden, err := os.ReadFile("testdata/review-item.golden")
	must(t, err)
	if body != string(golden) {
		t.Errorf("the digest:\n%s\nwant testdata/review-item.golden:\n%s", body, golden)
	}
	prompt, _ := os.ReadFile(w.dir + "/digest-prompt")
	if !strings.Contains(string(prompt), "Merging now waits for green CI") || !strings.Contains(string(prompt), "+**R1.** Merge what is green.") || strings.Contains(string(prompt), "pull/17") {
		t.Errorf("the model was not given the rule PR alone:\n%s", prompt)
	}
	must(t, os.Remove(got[0]))
	// each failure files nothing, keeps seen, is named at the next session
	// start, and that start files the digest
	for i, c := range []struct {
		name string
		fail func(n int) (undo func())
	}{
		{"the model fails", func(int) func() {
			w.write("model-fails", "")
			return func() { must(t, os.Remove(w.dir+"/model-fails")) }
		}},
		{"the model's JSON holds no changes", func(int) func() {
			w.write("digest-reply", `{"error":"unable to summarize"}`)
			return func() {}
		}},
		{"GitHub hangs", func(n int) func() {
			w.script("gh", fmt.Sprintf(`[ "$1 $2 $3" = "pr view %d" ] && sleep 30`, n)+"\n"+fakes["gh"])
			return func() { w.script("gh", fakes["gh"]) }
		}},
		{"the write refused", func(int) func() {
			w.write("refine-refuses", "")
			return func() { must(t, os.Remove(w.dir+"/refine-refuses")) }
		}},
		{"the PR unread", func(n int) func() {
			must(t, os.Remove(fmt.Sprintf("%s/gh/pr-view-%d", w.dir, n)))
			return func() {}
		}},
	} {
		n := 8 + i
		push(fmt.Sprintf("feat: bullet %d is a rule (#%d)", n, n), map[string]string{"AGENTS.md": fmt.Sprintf("# A\n\n- Bullet %d.\n", n)})
		pr(n, fmt.Sprintf("Bullet %d is a rule now.", n))
		reply(map[int]string{n: fmt.Sprintf("Claude now does thing %d, so you see it.", n)})
		was := marked()
		undo := c.fail(n)
		digest()
		undo()
		if !digestDueIn(t, state) {
			t.Errorf("%s: a failed digest is not due at the next session start", c.name)
		}
		if len(items()) > 0 || marked() != was || !exists(state+"rules.digest.failed") {
			t.Errorf("%s: want no item, seen kept and the failure kept: %v, seen %q", c.name, items(), marked())
		}
		pr(n, fmt.Sprintf("Bullet %d is a rule now.", n))
		reply(map[int]string{n: fmt.Sprintf("Claude now does thing %d, so you see it.", n)})
		agent := digest()
		if !strings.Contains(agent, "The weekly digest of rule changes for dk failed") {
			t.Errorf("%s: the next session start does not say the digest failed:\n%s", c.name, agent)
		}
		got := items()
		if len(got) != 1 || !strings.HasSuffix(marked(), "\t"+tip()+"\n") || exists(state+"rules.digest.failed") {
			t.Fatalf("%s: the next digest: %v, seen %q", c.name, got, marked())
		}
		if b, _ := os.ReadFile(got[0]); !strings.Contains(string(b), fmt.Sprintf("thing %d, so you see it. ([work PR %d](https://github.com/o/work/pull/%d))", n, n, n)) {
			t.Errorf("%s: the item:\n%s", c.name, b)
		}
		must(t, os.Remove(got[0]))
	}
	// a sentence with jargon, or for a PR not given, is dropped; the rest are filed
	push("feat: bullet 30 is a rule (#30)", map[string]string{"AGENTS.md": "# A\n\n- Bullet 30.\n"})
	push("feat: bullet 31 is a rule (#31)", map[string]string{"AGENTS.md": "# A\n\n- Bullet 31.\n"})
	push("feat: bullet 32 is a rule (#32)", map[string]string{"AGENTS.md": "# A\n\n- Bullet 32.\n"})
	for _, n := range []int{30, 31, 32} {
		pr(n, fmt.Sprintf("Bullet %d is a rule now.", n))
	}
	w.write("digest-reply", `{"changes":[{"pr":"https://github.com/o/work/pull/30","sentence":"Answers now list the top-3 hits, in utf-8."},`+
		`{"pr":"https://github.com/o/work/pull/31","sentence":"R1 now says so."},{"pr":"https://github.com/o/work/pull/32","sentence":"Bead sdlc-o26h shipped."},`+
		`{"pr":"https://github.com/o/work/pull/99","sentence":"Something new."}]}`)
	digest()
	got = items()
	if len(got) != 1 || !strings.HasSuffix(marked(), "\t"+tip()+"\n") {
		t.Fatalf("a reply with bad sentences: %v, seen %q", got, marked())
	}
	if b, _ := os.ReadFile(got[0]); !strings.Contains(string(b), "top-3 hits, in utf-8.") || strings.Contains(string(b), "R1") || strings.Contains(string(b), "sdlc-o26h") || strings.Contains(string(b), "Something new") {
		t.Errorf("the bad sentences are not dropped, or the good one with them:\n%s", b)
	}
	must(t, os.Remove(got[0]))
	// a repo whose PR cannot be read is skipped and named; the others are filed
	other := w.dir + "/other"
	w.must(w.dir, "git", "init", "-q", "--bare", "-b", "main", other+".git")
	w.must(w.dir, "git", "clone", "-q", other+".git", other)
	w.write("other/SPEC.md", "# S\n\n**R1.** Old.\n")
	w.must(other, "git", "add", "-A")
	w.must(other, "git", "commit", "-q", "-m", "first")
	w.must(other, "git", "push", "-q", "origin", "main")
	otherSeen := strings.TrimSpace(w.must(other, "git", "rev-parse", "HEAD"))
	w.write("other/SPEC.md", "# S\n\n**R1.** New.\n")
	w.must(other, "git", "commit", "-q", "-am", "feat: R1 changes (#99)")
	w.must(other, "git", "push", "-q", "origin", "main")
	w.write("state/sdlc/rules.seen", marked()+other+"/.git\t"+otherSeen+"\n")
	push("feat: bullet 21 is a rule (#21)", map[string]string{"AGENTS.md": "# A\n\n- Bullet 21.\n"})
	pr(21, "Bullet 21 is a rule now.")
	reply(map[int]string{21: "Claude now does thing 21, so you see it."})
	digest()
	agent = digest() // a week on, the other repo is still unread
	if got := items(); len(got) != 1 || !strings.Contains(marked(), other+"/.git\t"+otherSeen+"\n") || !strings.Contains(marked(), w.work+"/.git\t"+tip()+"\n") {
		t.Errorf("one unreadable repo: %v, seen %q", got, marked())
	}
	if !strings.Contains(agent, "The weekly digest of rule changes for dk failed: other: PR #99") {
		t.Errorf("the unreadable repo is not named:\n%s", agent)
	}
	for _, f := range items() {
		must(t, os.Remove(f))
	}
	w.write("state/sdlc/rules.seen", w.work+"/.git\t"+tip()+"\n")
	// a week whose changes dk would not notice files nothing, and marks them read
	push("feat: bullet 20 is a rule (#20)", map[string]string{"AGENTS.md": "# A\n\n- Bullet 20.\n"})
	pr(20, "Bullet 20 is a rule now.")
	reply(nil)
	digest()
	if len(items()) > 0 || !strings.HasSuffix(marked(), "\t"+tip()+"\n") || exists(state+"rules.digest.failed") {
		t.Errorf("a digest the model keeps nothing of: %v, seen %q", items(), marked())
	}
}

// digestDueIn reports whether the digest recorded in state is a week old.
func digestDueIn(t *testing.T, state string) bool {
	t.Helper()
	b, _ := os.ReadFile(state + "rules.digest")
	last, err := time.Parse(time.RFC3339, strings.TrimSpace(string(b)))
	return err == nil && time.Since(last) >= digestEvery
}

// A worktree holding a commit not on GitHub is named in the banner as not
// shipped, with its branch; one with nothing to ship is not.
func TestScenarioBannerStranded(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.git("worktree", "add", "-q", w.dir+"/held", "-b", "held", "main")
	w.git("worktree", "add", "-q", w.dir+"/clean", "-b", "clean", "main")
	w.must(w.dir+"/held", "git", "commit", "-q", "--allow-empty", "-m", "built, not shipped")
	w.write("held/dirty.txt", "x\n")
	report, err := w.sdlc("")
	want := "Not shipped: " + w.dir + "/held on held: commits not on GitHub: 1, files changed: 1, last commit"
	if err != nil || !strings.Contains(report, want) || strings.Contains(report, w.dir+"/clean on") {
		t.Errorf("a stranded worktree: %v\n%s\nwant %q, and no word of the clean one", err, report, want)
	}
}

// One repo, including its worktrees, runs one sweep at a time; another repo
// sharing its state directory remains free to sweep (sdlc-xqt6).
func TestScenarioSweepLock(t *testing.T) {
	w := newWorld(t)
	w.script("gh", `if [ "$1 $2" = "pr list" ] && [ "$PWD" = "$WORLD/work" ] && [ ! -e "$WORLD/release" ]; then
  touch "$WORLD/running"
  while [ ! -e "$WORLD/release" ]; do sleep 0.05; done
fi
`+fakes["gh"])
	first := exec.Command(sdlcBin, "sweep", "-t", "0")
	first.Dir, first.Env = w.work, w.env
	must(t, first.Start())
	t.Cleanup(func() {
		w.write("release", "")
		if err := first.Wait(); err != nil {
			t.Errorf("first sweep: %v", err)
		}
	})
	deadline := time.Now().Add(5 * time.Second)
	for !exists(w.dir + "/running") {
		if time.Now().After(deadline) {
			t.Fatal("first sweep never reached GitHub")
		}
		time.Sleep(10 * time.Millisecond)
	}
	w.git("worktree", "add", "-q", "--detach", w.dir+"/second")
	// Reproduce contention before a holder has published its PID: the
	// refusal must identify the owner even when the lock file is empty.
	paths, err := filepath.Glob(w.dir + "/state/sdlc/sweep/*.lock")
	must(t, err)
	if len(paths) != 1 {
		t.Fatalf("want one sweep lock, got %v", paths)
	}
	must(t, os.Truncate(paths[0], 0))
	for _, dir := range []string{w.work, w.dir + "/second"} {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		cmd := exec.CommandContext(ctx, sdlcBin, "sweep", "-t", "0")
		cmd.Dir, cmd.Env = dir, w.env
		got, err := cmd.CombinedOutput()
		cancel()
		want := fmt.Sprintf("sweep %d", first.Process.Pid)
		if err == nil || errors.Is(ctx.Err(), context.DeadlineExceeded) || !strings.Contains(string(got), want) {
			t.Errorf("second sweep in %s: %v, %s; want prompt refusal naming %s", dir, err, got, want)
		}
	}
	// The same state directory must allow a different repository to run.
	w.must(w.dir, "git", "clone", "-q", w.dir+"/origin.git", "other")
	if got, err := w.run(w.dir+"/other", "", sdlcBin, "sweep", "-t", "0"); err != nil {
		t.Errorf("different repo: %v, %s", err, got)
	}
}

// A sweep run from the plugin cache hands on to the newer sdlc at the first
// merge that installs one, with the time it has left: the old copy touches
// no PR after it (sdlc-sow.30, sdlc-we5r). With no bin/sdlc in the newer
// copy to run, it stops and says so.
func TestScenarioSweepStopsOnceOutdated(t *testing.T) {
	w := newWorld(t)
	w.branch()
	w.write("gh/pr-list-open", `[{"number":5,"isDraft":false},{"number":6,"isDraft":false}]`)
	w.write("gh/pr-view-5", pull(5, ""))
	w.write("gh/pr-view-6", pull(6, ""))
	root := w.dir + "/.claude/plugins/cache/sdlc/sdlc/"
	installed := func(dir string) string {
		return `{"version":2,"plugins":{"sdlc@sdlc":[{"installPath":"` + root + dir + `","lastUpdated":"2026-10-17T04:45:49.942Z"}]}}`
	}
	w.write(".claude/plugins/installed_plugins.json", installed("old"))
	w.write("new-plugins.json", installed("new"))
	w.script("gh", `[ "$1 $2" = "pr merge" ] && cp "$WORLD/new-plugins.json" "$WORLD/.claude/plugins/installed_plugins.json"
`+fakes["gh"])
	exe := root + "old/.bin/sdlc"
	w.must(w.dir, "mkdir", "-p", filepath.Dir(exe))
	w.must(w.dir, "cp", sdlcBin, exe)
	got, err := w.run(w.work, "", exe, "sweep", "-t", "0")
	if err == nil || !strings.HasPrefix(got, "#5 feat: x: merged\n") || !strings.Contains(got, "restart Claude Code") {
		t.Errorf("got %v\n%s", err, got)
	}
	if strings.Contains(w.calls(), "pr view 6") {
		t.Errorf("the outdated sweep went on to #6; calls:\n%s", w.calls())
	}
	w.write(".claude/plugins/installed_plugins.json", installed("old"))
	w.write("gh/pr-view-5", pull(5, "")) // open again, for the second sweep
	w.write(".claude/plugins/cache/sdlc/sdlc/new/bin/sdlc", "#!/bin/sh\necho \"new copy: $*\"\n")
	w.must(w.dir, "chmod", "+x", root+"new/bin/sdlc")
	got, err = w.run(w.work, "", exe, "sweep", "-t", "0")
	if want := "#5 feat: x: merged\nnew copy: sweep -t 0 -t 0s"; err != nil || got != want {
		t.Errorf("hand on: got %v\n%q\nwant %q", err, got, want)
	}
}

// An old copy runs the newest installed one in its place, whatever the
// command, and a current copy runs itself (sdlc-we5r).
func TestScenarioOldCopyRunsTheNewest(t *testing.T) {
	w := newWorld(t)
	root := w.dir + "/.claude/plugins/cache/sdlc/sdlc/"
	exe := root + "old/.bin/sdlc"
	w.must(w.dir, "mkdir", "-p", filepath.Dir(exe))
	w.must(w.dir, "cp", sdlcBin, exe)
	w.write(".claude/plugins/cache/sdlc/sdlc/new/bin/sdlc", "#!/bin/sh\necho \"new copy: $*\"\n")
	w.must(w.dir, "chmod", "+x", root+"new/bin/sdlc")
	w.write(".claude/plugins/installed_plugins.json", `{"version":2,"plugins":{"sdlc@sdlc":[{"installPath":"`+root+`new","lastUpdated":"2026-10-17T04:45:49.942Z"}]}}`)
	if got, err := w.run(w.work, "", exe, "merge", "7"); err != nil || got != "new copy: merge 7" {
		t.Errorf("an old copy: got %v\n%q", err, got)
	}
	w.write(".claude/plugins/installed_plugins.json", `{"version":2,"plugins":{"sdlc@sdlc":[{"installPath":"`+root+`old","lastUpdated":"2026-10-17T04:45:49.942Z"}]}}`)
	if got, _ := w.run(w.work, "", exe, "title", "x"); strings.Contains(got, "new copy") {
		t.Errorf("the copy installed ran another: %q", got)
	}
}

// status is the sweep's one status file, relative to the world's dir.
func (w *world) status() string {
	m, _ := filepath.Glob(w.dir + "/state/sdlc/sweep/*.json")
	if len(m) != 1 {
		w.t.Fatalf("want one sweep status file, got %v", m)
	}
	return strings.TrimPrefix(m[0], w.dir+"/")
}

// While a sweep runs, its status file says what it is doing and what it has
// done, one entry for each PR and bead it printed a line for, and keeps
// how it ended and what its builders spent (sdlc-v0s.1). The stub builders
// read the file as they run, and open no PR. A bead that needs dk
// is passed over, and a ready sibling built.
func TestScenarioSweepStatus(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.bd("create", "Alone", "--silent")
	w.bd("create", "Ask dk", "--labels", "needs-dk", "--silent")
	w.branch()
	w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
	w.write("gh/pr-view-5", pull(5, ""))
	w.script("claude", noPlugins+`n=$(($(cat "$WORLD/n" 2>/dev/null || echo 0) + 1)); echo $n > "$WORLD/n"
cp "$WORLD"/state/sdlc/sweep/*.json "$WORLD/doing-$n"
c=0.25; [ $n = 2 ] && c=0.5
echo '{"type":"result","duration_ms":1000,"total_cost_usd":'$c'}'`)
	got, err := w.sdlc("", "sweep")
	if err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	read := func(name string) (p progress) {
		data, err := os.ReadFile(w.dir + "/" + name)
		must(t, err)
		must(t, json.Unmarshal(data, &p))
		return p
	}
	lines := strings.Split(got, "\n")
	var want, built []string
	for _, l := range lines[:len(lines)-1] {
		id, _, _ := strings.Cut(strings.TrimPrefix(l, "#"), " ")
		if strings.Contains(l, ": building, limit ") {
			built = append(built, id)
		} else {
			want = append(want, id)
		}
	}
	if len(built) != 2 {
		t.Fatalf("want two beads built:\n%s", got)
	}
	for i, id := range built {
		p := read(fmt.Sprintf("doing-%d", i+1))
		if p.Doing == nil || p.Doing.Kind != "bead" || p.Doing.ID != id || p.Doing.Since == "" {
			t.Errorf("while %s builds, doing is %+v", id, p.Doing)
		}
	}
	p := read(w.status())
	done := make([]string, 0, len(p.Done))
	for _, d := range p.Done {
		done = append(done, d.ID)
	}
	if _, err := time.Parse(time.RFC3339, p.Ends); err != nil || p.PID == 0 || p.Repo != w.work {
		t.Errorf("pid %d, repo %q, ends %q", p.PID, p.Repo, p.Ends)
	}
	if !slices.Equal(done, want) || p.Done[0].Outcome != "merged" || p.Done[1].Outcome != "failed" || p.Done[len(p.Done)-1].Outcome != "left" {
		t.Errorf("done %+v, want ids %q from\n%s", p.Done, want, got)
	}
	if p.Doing != nil || p.Spent != 0.75 || p.Ended == nil || *p.Ended != lines[len(lines)-1] {
		t.Errorf("doing %+v, spent %v, ended %v; the sweep printed\n%s", p.Doing, p.Spent, p.Ended, got)
	}
}

// A sweep given a whole-run cap starts no builder once less than one
// builder's cap is left under it, and says so (sdlc-6oce.9): at $4 a build,
// $8 starts one builder, not two. A second sweep sharing the first's spend
// file, as Bruce's restarts do, starts none, not even to fix a red PR.
func TestScenarioSweepTotalDollars(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.bd("create", "Two", "--silent")
	w.branch()
	w.env = append(w.env, "SDLC_SWEEP_TOTAL_SPENT="+w.dir+"/spent")
	w.script("claude", noPlugins+`echo x >> "$WORLD/built"
echo '{"type":"result","duration_ms":1000,"total_cost_usd":4}'`)
	got, err := w.sdlc("", "sweep", "--total-dollars", "8")
	if err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	built, _ := os.ReadFile(w.dir + "/built")
	if n := strings.Count(got, ": building, limit "); n != 1 || string(built) != "x\n" {
		t.Errorf("want one builder started, got %d:\n%s", n, got)
	}
	want := "$4.00 left under --total-dollars, less than one builder's $5.00 cap"
	if !strings.HasSuffix(strings.TrimSpace(got), "\nno bead built: "+want) {
		t.Errorf("the sweep ended:\n%s\nwant it to end %q", got, want)
	}
	w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
	w.write("gh/pr-view-5", strings.Replace(pull(5, ""), "SUCCESS", "FAILURE", 1))
	got, err = w.sdlc("", "sweep", "--total-dollars", "8")
	if err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	built, _ = os.ReadFile(w.dir + "/built")
	if string(built) != "x\n" || !strings.Contains(got, "#5 feat: x: left for dk: not started: "+want) || !strings.HasSuffix(strings.TrimSpace(got), "\nno bead built: "+want) {
		t.Errorf("the second sweep under the same $8 started a builder, or did not say why not:\n%s", got)
	}
}

// A sweep a builder stops by leaving uncommitted changes keeps, as how it
// ended, the closing line it printed, the bead's result included
// (sdlc-v0s.3).
func TestScenarioSweepEndedKeepsLine(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.script("claude", noPlugins+"echo x >> main.go\n")
	got, err := w.sdlc("", "sweep")
	lines := strings.Split(strings.TrimSpace(got), "\n")
	last := lines[len(lines)-1]
	if err != nil || !strings.HasSuffix(last, "; stopped: the builder left uncommitted changes") {
		t.Fatalf("got %v\n%s", err, got)
	}
	var p progress
	data, err := os.ReadFile(w.dir + "/" + w.status())
	must(t, err)
	must(t, json.Unmarshal(data, &p))
	if p.Ended == nil {
		t.Fatal("no ended")
	}
	if *p.Ended != last {
		t.Errorf("ended %q, the sweep printed %q", *p.Ended, last)
	}
}

// sdlc review runs a fresh claude on the branch, on the model its rating
// names, with the review skill as its prompt, and prints the findings it
// answers with and the review's time and cost; its exit status says
// whether one blocks a push. The stub answers with the skill's own example
// lines, so the skill and the parser cannot drift apart.
func TestScenarioReview(t *testing.T) {
	skill, err := os.ReadFile("../../skills/review/SKILL.md")
	must(t, err)
	var examples, none []string
	for line := range strings.Lines(string(skill)) {
		switch {
		case strings.HasPrefix(line, `{"path"`):
			examples = append(examples, line)
		case strings.HasPrefix(line, `{"findings":0}`):
			none = append(none, line)
		}
	}
	if len(examples) != 2 || len(none) != 1 {
		t.Fatalf("the skill gives %d example findings and %d none lines, want 2 and 1", len(examples), len(none))
	}
	answer := func(lines []string) string {
		e := marshalOrPanic(map[string]any{"type": "result", "duration_ms": 12000, "total_cost_usd": 0.03, "result": strings.Join(lines, "")})
		return string(e)
	}
	tests := []struct {
		name, file, answer, want string // claude fails when answer is ""
		code                     int
	}{
		{"findings", "cmd/x.go", answer(examples), "P1 cmd/sdlc/sweep.go:408 a refused switch wipes a builder's edits\n" +
			"P3 cmd/sdlc/pr.go:197 the hung check's error drops gh's output\nreview: $0.03 Ns, opus: 2 findings", 1},
		{"none found", "cmd/x.go", answer(none), "review: $0.03 Ns, opus: 0 findings", 0},
		{"prose", "cmd/x.go", answer([]string{"Looks good to me."}), "not reviewed: claude printed no findings to read, see ", 2},
		{"claude fails", "cmd/x.go", "", "not reviewed: claude failed (exit status 1), see ", 2},
		{"rated none", "notes.md", "", "rated none: no review", 0},
	}
	// one world: each row reads the branch its file is on
	w := newWorld(t)
	w.script("claude", noPlugins+`cat > "$WORLD/prompt"
cat "$WORLD/answer"`)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_ = os.Remove(w.dir + "/answer")
			_ = os.Remove(w.dir + "/consulted-claude")
			if tt.answer != "" {
				w.write("answer", tt.answer+"\n")
			}
			branch := "feat-" + strings.ReplaceAll(tt.file, "/", "-")
			if _, err := w.run(w.work, "", "git", "switch", "-q", branch); err != nil {
				w.git("switch", "-q", "-c", branch, "main")
				w.write("work/"+tt.file, "package main\n// feat\n"+strings.Repeat("//\n", large)) // medium when it is code
				w.git("add", "-A")
				w.git("commit", "-q", "-m", "feat")
			}
			got, err := w.sdlc("", "review")
			got = regexp.MustCompile(`(review: \S+) \S+,`).ReplaceAllString(got, "$1 Ns,") // its time is the clock's
			code := 0
			e := &exec.ExitError{}
			if errors.As(err, &e) {
				code = e.ExitCode()
			}
			if code != tt.code || !strings.HasPrefix(got, tt.want) {
				t.Errorf("exit %d, want %d; got\n%s\nwant\n%s", code, tt.code, got, tt.want)
			}
			argv, _ := os.ReadFile(w.dir + "/consulted-claude") // through dispatch (consultShim)
			if tt.name == "rated none" {
				if len(argv) > 0 {
					t.Errorf("claude ran on a diff rated none: %s", argv)
				}
				return
			}
			for _, want := range []string{"--job pre-push --agent claude --model opus --base main --allowed-tools Read,Grep,Glob,Bash(git diff *)", "Bash(gh pr view *)", "Bash(gh pr list *)", "Bash(mnemd recall *)", "Bash(snipe pkg *)"} {
				if !strings.Contains(string(argv), want) {
					t.Errorf("claude's argv lacks %q: %s", want, argv)
				}
			}
			for _, writes := range []string{"Bash(bd comments", "Bash(bd list", "Bash(gh api", "Bash(git -C", "Bash(gh pr *", "Bash(bd *"} {
				if strings.Contains(string(argv), writes) {
					t.Errorf("claude may run %q, which has a form that writes: %s", writes, argv)
				}
			}
			if prompt, _ := os.ReadFile(w.dir + "/prompt"); !bytes.HasPrefix(prompt, skill) || !strings.Contains(string(prompt), "The base is main.") {
				t.Errorf("the prompt is not the skill and its base:\n%s", prompt)
			}
		})
	}
	w.git("switch", "-q", "feat-cmd-x.go")
	w.write("answer", answer(none)+"\n")
	if got, err := w.sdlc("", "review", "--base", "HEAD~1"); err != nil {
		t.Errorf("--base: got %v\n%s", err, got)
	}
	if prompt, _ := os.ReadFile(w.dir + "/prompt"); !strings.Contains(string(prompt), "The base is HEAD~1.") {
		t.Errorf("--base did not reach the prompt:\n%s", prompt)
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

// sdlc --outcomes prints rework and each North Star measure, however empty the history.
func TestScenarioOutcomes(t *testing.T) {
	w := newWorld(t)
	got, err := w.sdlc("", "--outcomes")
	if err != nil || !strings.Contains(got, "reworked within 30 days: 0 of the last 0") || !strings.Contains(got, "North Star, rework, DORA's deployment rework rate:") || !strings.Contains(got, "North Star, deployment frequency and lead time for changes:") {
		t.Fatalf("got %v\n%s", err, got)
	}
	if strings.Contains(got, "proposed step taken") {
		t.Errorf("--outcomes still scores handoffs:\n%s", got)
	}
}

// --vault names the vault: a session at its root opens on dk's daily brief.
func TestScenarioVaultOpensOnDailyBrief(t *testing.T) {
	w := newWorld(t)
	const brief = "Before anything else, read projects/dk/daily-brief.md"
	// a vault bd tracks lists each subject's Next too (sdlc-fvs1)
	w.write("work/projects/acme/_index.md", "---\nid: abc123abc123\n---\n")
	w.write("pages"+w.work+"/projects/acme.json", `{"id":"abc123abc123","path":"`+w.work+`/projects/acme/_index.md","next":{"date":"2026-11-10","text":"send Acme the draft"}}`)
	if got, err := w.sdlc("", "--hook", "--vault", w.work); err != nil || !strings.Contains(got, brief) || !strings.Contains(got, "- acme (page abc123abc123), Next dated 11-10: send Acme the draft") {
		t.Errorf("at the vault's root: got %v\n%s", err, got)
	}
	if got, err := w.sdlc("", "--hook", "--vault", w.dir); err != nil || strings.Contains(got, brief) {
		t.Errorf("away from the vault: got %v\n%s", err, got)
	}
}

// A session at the vault root or in the home dir gets, in its context,
// each subject page's Next line, newest date first, at most 14 under one
// heading; the vault root also shows the daily brief's ★ and gives its
// instruction (R12). A face page, a page under archive/ or inquiries/, one
// with no Next and one whose page-lines fails or hangs is left out; a
// headless run gets nothing (sdlc-fvs1).
func TestScenarioStartListsNext(t *testing.T) {
	w := newWorld(t)
	vault := w.dir + "/vault"
	page := func(folder, id, date, next string) {
		t.Helper()
		must(t, os.MkdirAll(vault+"/"+folder, 0o755))
		w.write("vault/"+folder+"/_index.md", "---\nid: "+id+"\n---\n")
		lines := `{"id":"` + id + `","path":"` + vault + "/" + folder + `/_index.md"`
		if next != "" {
			lines += `,"next":{"date":"` + date + `","text":"` + next + `"}`
		}
		w.write("pages"+vault+"/"+folder+".json", lines+"}")
	}
	hook := func(dir string, env ...string) (shown, agent, raw string) {
		t.Helper()
		cmd := exec.Command(sdlcBin, "--hook")
		cmd.Dir, cmd.Env = dir, append(slices.Clone(w.env), env...)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("--hook in %s: %v\n%s", dir, err, out)
		}
		if len(out) == 0 {
			return "", "", ""
		}
		var h struct {
			SystemMessage      string `json:"systemMessage"`
			HookSpecificOutput struct {
				AdditionalContext string `json:"additionalContext"`
			} `json:"hookSpecificOutput"`
		}
		must(t, json.Unmarshal(out, &h))
		return escapes.ReplaceAllString(h.SystemMessage, ""), h.HookSpecificOutput.AdditionalContext, string(out)
	}
	const brief = "Before anything else, read projects/dk/daily-brief.md"
	// no subject page holds a Next: the vault root gets R12's star and
	// instruction alone, and the home dir nothing
	page("projects/quiet", "aaa000aaa000", "", "")
	shown, agent, _ := hook(vault)
	if shown != "\n▌ ★ dk: daily brief\n" || !strings.HasPrefix(agent, "▌ ★ dk: daily brief\n\n"+brief) || strings.Contains(agent, "Next steps") || strings.Contains(shown+agent, "▶") {
		t.Errorf("vault root, no Next: want the daily brief's ★ and instruction alone:\n%q\ncontext:\n%s", shown, agent)
	}
	if _, _, raw := hook(w.dir); raw != "" {
		t.Errorf("home dir, no Next: want nothing, got %s", raw)
	}
	page("projects/dk/sdlc", "ecc0b3aa662b", "2026-11-22", "dk decides whether to keep or cut the two review bots on GitHub, cubic and copilot. Then the sweep resumes.")
	page("projects/lifund", "dc1f03a6b1d6", "2026-11-17", "Start with the plankton plan: read the spec draft (written 11-17, not yet read by dk; vendor status is not in it yet), then run the sign-in and Neon test on Cloudflare Workers.")
	page("areas/mom", "9ddd0388bf12", "2026-11-13", "dk retries Vrbo support.")
	page("projects/acme/archive/old", "bbb000bbb000", "2026-11-30", "an archived Next")
	page("projects/acme/inquiries/q", "ccc000ccc000", "2026-11-30", "an inquiry's Next")
	page("projects/broken", "ddd000ddd000", "2026-11-30", "a page mnemd cannot read")
	w.write("pages"+vault+"/projects/broken.fail", "")
	page("projects/slow", "eee000eee000", "2026-11-30", "a page mnemd takes too long to read")
	w.write("pages"+vault+"/projects/slow.hang", "")
	w.write("pages"+vault+"/projects.json", `{"id":"fff000fff000","path":"`+vault+`/projects/_index.md","next":{"date":"2026-11-30","text":"the face page's Next"}}`)
	w.write("vault/projects/_index.md", "---\nid: fff000fff000\n---\n")
	w.write("pages"+vault+"/areas.json", `{"id":"fff111fff111","path":"`+vault+`/areas/_index.md","next":{"date":"2026-11-30","text":"the face page's Next"}}`)
	w.write("vault/areas/_index.md", "---\nid: fff111fff111\n---\n")
	const lines = "\nNext steps from dk's subject pages, newest date first (3 of 3 shown). Open a page with mnemd recall --id <id>.\n" +
		"- dk/sdlc (page ecc0b3aa662b), Next dated 11-22: dk decides whether to keep or cut the two review bots on GitHub, cubic and copilot.\n" +
		"- lifund (page dc1f03a6b1d6), Next dated 11-17: Start with the plankton plan: read the spec draft (written 11-17, not yet read by dk; vendor status is not in it yet), then run the sign-in and Neon test on Cloudflare Workers.\n" +
		"- mom (page 9ddd0388bf12), Next dated 11-13: dk retries Vrbo support.\n"
	shown, agent, _ = hook(vault)
	if !strings.HasSuffix(agent, lines) || !strings.Contains(agent, brief) || shown != "\n▌ ★ dk: daily brief\n" {
		t.Errorf("vault root: want the daily brief and the subjects' Next lines:\n%q\ncontext:\n%s\nwant suffix:\n%s", shown, agent, lines)
	}
	if shown, agent, _ := hook(w.dir); shown != "" || agent != lines {
		t.Errorf("home dir: want the same lines in context alone:\n%q\ncontext:\n%s", shown, agent)
	}
	if _, _, raw := hook(vault, "SDLC_HEADLESS=1"); raw != "" {
		t.Errorf("headless at the vault root: want nothing, got %s", raw)
	}
	must(t, os.Remove(w.dir+"/pages"+vault+"/projects/slow.hang")) // its wait is shown; the rest need not pay it
	// 20 subjects with a Next: the 14 newest, ties by folder name
	for i := range 16 {
		page(fmt.Sprintf("areas/s%02d", i), fmt.Sprintf("%012d", i), fmt.Sprintf("2026-10-%02d", 10+i/2), "step.")
	}
	_, agent, _ = hook(w.dir)
	var got []string
	for l := range strings.SplitSeq(strings.TrimSpace(agent), "\n") {
		got = append(got, strings.SplitN(l, " (", 2)[0])
	}
	want := []string{"Next steps from dk's subject pages, newest date first", "- slow", "- dk/sdlc", "- lifund", "- mom",
		"- s14", "- s15", "- s12", "- s13", "- s10", "- s11", "- s08", "- s09", "- s06", "- s07"}
	if !slices.Equal(got, want) || !strings.Contains(agent, "(14 of 20 shown)") {
		t.Errorf("20 subjects: want the heading, 14 of 20, and the 14 newest:\n%s", agent)
	}
}

// --outcomes counts the beads the last merged PRs closed and what each cost
// to build and review, summed from every run the sweep recorded for it (builds,
// rebuilds and fix rounds); a bead with no run is left out of the cost and the
// line says how many have one (sdlc-rypz.9).
func TestScenarioOutcomesCost(t *testing.T) {
	w := newWorld(t)
	a := w.bd("create", "A", "--silent")
	b := w.bd("create", "B", "--silent")
	c := w.bd("create", "C", "--silent")
	run := func(bead, outcome, cost string) string {
		return `{"bead":"` + bead + `","outcome":"` + outcome + `","cost":` + cost + `,"time":"2026-11-01T00:00:00Z"}` + "\n"
	}
	w.write("state/sdlc/sweep/runs.jsonl",
		run(a, "limit", "1.00")+run(a, "done", "2.00")+run("pr-1", "done", "0.50")+ // A: a build, a rebuild and a fix round
			run(b, "done", "1.50")+
			run("other-9", "done", "9.00")) // another repo's bead: not named by a PR here
	merged := time.Now().Add(-time.Hour).Format(time.RFC3339)
	w.write("gh/pr-list-merged", `[{"number":3,"title":"feat: c","mergedAt":"`+merged+`","body":"Closes: `+c+`\n"},`+
		`{"number":2,"title":"feat: b","mergedAt":"`+merged+`","body":"Closes: `+b+`\n"},`+
		`{"number":1,"title":"feat: a","mergedAt":"`+merged+`","body":"Closes: `+a+`\n"}]`)
	got, err := w.sdlc("", "--outcomes")
	if err != nil {
		t.Fatalf("got %v\n%s", err, got)
	}
	for _, want := range []string{
		"merged beads: 3, closed by the last 3 merged PRs\n",
		"build plus review cost per merged bead: $2.50, over the 2 of 3 with a sweep log\n", // (3.50 + 1.50) / 2
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
}

// marshalOrPanic is json.Marshal for a fixture: a value the test builds always marshals.
func marshalOrPanic(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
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
		w.write(strings.TrimPrefix(status, w.dir+"/"), fmt.Sprintf(`{"pid":%d,"doing":{"kind":"bead","id":"sdlc-x1","since":%q},"ended":%s}`, pid, time.Now().Add(-90*time.Minute).Format(time.RFC3339), ended))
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

// Bruce's demo: a three-bead epic lands through sdlc sweep <epic> with a stub
// builder. The sweep is killed while a builder runs and started again; one
// bead stops twice, one triage run settles it, and it merges. No bead is
// built twice or gets two PRs, and sdlc status then says every bead landed
// with no work left off GitHub (R47 to R50).
func TestScenarioBruceDemo(t *testing.T) {
	w := newWorld(t)
	w.bd("create", "notes app saves and lists notes", "-t", "epic", "--id", "ex-e", "--force", "--silent")
	for i, title := range []string{"note saves to disk", "notes list shows newest first", "note title is trimmed"} {
		id := fmt.Sprintf("ex-e.%d", i+1)
		w.bd("create", title, "--id", id, "--force", "-p", strconv.Itoa(i), "--silent")
		w.bd("update", id, "--parent", "ex-e")
	}
	// gh's PRs are files: prs/open/N.json until a merge moves it to prs/merged
	regen := `regen() { for s in open merged; do jq -s . "$WORLD"/prs/$s/*.json > "$WORLD/gh/pr-list-$s" 2>/dev/null || echo '[]' > "$WORLD/gh/pr-list-$s"; done
  jq -s . "$WORLD"/prs/*/*.json > "$WORLD/gh/pr-list-all" 2>/dev/null || echo '[]' > "$WORLD/gh/pr-list-all"; }
`
	w.script("gh", regen+`if [ "$1 $2" = "pr merge" ]; then mkdir -p "$WORLD/prs/merged"
  jq -c '.state="MERGED"|.mergedAt="2026-11-13T00:00:00Z"' "$WORLD/prs/open/$3.json" > "$WORLD/prs/merged/$3.json" && rm "$WORLD/prs/open/$3.json"; cp "$WORLD/prs/merged/$3.json" "$WORLD/gh/pr-view-$3"; regen; fi
`+fakes["gh"])
	// the stub builder ships a PR per bead; ex-e.2 runs past the limit twice,
	// and ex-e.3's first builder hangs until the test kills the sweep
	w.script("claude", noPlugins+regen+`p=$(cat); id=$(printf %s "$p" | sed -n '1s/^[A-Za-z]* [a-z]* \([^ ]*\) .*/\1/p')
result() { echo '{"type":"result","result":"done","total_cost_usd":'"$1"'}'; }
case "$p" in
"Triage bead "*) bd label remove "$id" stopped-twice >/dev/null; result 0.05; exit;;
"Check epic "*) bd close "$id" >/dev/null; result 0.02; exit;;
esac
grep -qs "Closes: $id\"" "$WORLD"/prs/*/*.json && echo "$id" >> "$WORLD/rebuilt"
echo "$id" >> "$WORLD/builds"
if [ "$id" = ex-e.2 ] && [ "$(grep -c ex-e.2 "$WORLD/builds")" -le 2 ]; then sleep 30; fi
if [ "$id" = ex-e.3 ] && [ ! -e "$WORLD/killed" ]; then echo $$ > "$WORLD/hung"; sleep 60; fi
n=$(( $(cat "$WORLD/next-pr" 2>/dev/null || echo 10) + 1 )); echo $n > "$WORLD/next-pr"; mkdir -p "$WORLD/prs/open"
title=$(bd show "$id" --json | jq -r '(if type=="array" then .[0] else . end).title')
jq -nc --argjson n $n --arg t "feat: $title" --arg b "Closes: $id" '{number:$n,title:$t,state:"OPEN",headRefName:("pr-\($n)"),baseRefName:"main",statusCheckRollup:[{status:"COMPLETED",conclusion:"SUCCESS"}],files:[{path:"cmd/x.go",additions:1}],body:$b}' > "$WORLD/prs/open/$n.json"
cp "$WORLD/prs/open/$n.json" "$WORLD/gh/pr-view-$n"; regen; result 0.10`)
	sweep := exec.Command(sdlcBin, "sweep", "ex-e", "--minutes", "0.05")
	var first bytes.Buffer
	sweep.Dir, sweep.Env, sweep.Stdout, sweep.Stderr = w.work, w.env, &first, &first
	must(t, sweep.Start())
	var hung []byte
	for end := time.Now().Add(2 * time.Minute); len(hung) == 0 && time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		hung, _ = os.ReadFile(w.dir + "/hung")
	}
	if len(hung) == 0 {
		_ = sweep.Process.Kill()
		t.Fatalf("ex-e.3's builder never started:\n%s", first.String())
	}
	// the sweep dies with its builder mid-build, as a closed laptop or a crash leaves it
	pid, err := strconv.Atoi(strings.TrimSpace(string(hung)))
	must(t, err)
	must(t, sweep.Process.Kill())
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	_ = sweep.Wait()
	w.write("killed", "")
	got, err := w.sdlc("", "sweep", "ex-e", "--minutes", "0.05")
	if err != nil || !strings.Contains(got, "ex-e.2 notes list shows newest first: triaged: settled, queued again ($0.05)") || !strings.Contains(got, "ex-e notes app saves and lists notes: opus: closed") {
		t.Fatalf("the sweep started again did not land the epic: %v\nfirst:\n%s\nagain:\n%s", err, first.String(), got)
	}
	// built once: one finished build and one PR per bead; the builds that did
	// not finish are ex-e.2's two stops and ex-e.3's killed one, and none ran
	// after its bead's PR opened
	builds, _ := os.ReadFile(w.dir + "/builds")
	b := strings.Fields(string(builds))
	if slices.Sort(b); !slices.Equal(b, []string{"ex-e.1", "ex-e.2", "ex-e.2", "ex-e.2", "ex-e.3", "ex-e.3"}) {
		t.Errorf("builds %v, want ex-e.1 once, ex-e.2 three times (two stops) and ex-e.3 twice (one killed)", b)
	}
	if rebuilt, _ := os.ReadFile(w.dir + "/rebuilt"); len(rebuilt) > 0 {
		t.Errorf("built again after its PR opened: %s", rebuilt)
	}
	runs, _ := os.ReadFile(w.dir + "/state/sdlc/sweep/runs.jsonl")
	var done []string
	for line := range strings.Lines(string(runs)) {
		var r runRecord
		must(t, json.Unmarshal([]byte(line), &r))
		done = append(done, r.Bead+" "+r.Outcome)
	}
	slices.Sort(done)
	if want := []string{"ex-e-check done", "ex-e.1 done", "ex-e.2 done", "ex-e.2 limit", "ex-e.2 limit", "ex-e.3 done", "triage-ex-e.2 settled"}; !slices.Equal(done, want) {
		t.Errorf("runs: %v, want %v", done, want)
	}
	merged, _ := filepath.Glob(w.dir + "/prs/merged/*.json")
	open, _ := filepath.Glob(w.dir + "/prs/open/*.json")
	if len(merged) != 3 || len(open) != 0 {
		t.Errorf("PRs merged %v, open %v; want one merged per bead", merged, open)
	}
	status, err := w.sdlc("", "status", "ex-e")
	if err != nil || !strings.HasPrefix(status, "ex-e notes app saves and lists notes: 3 of 3 landed") || strings.Count(status, ": landed as #") != 3 || strings.Contains(status, "not on GitHub") {
		t.Errorf("sdlc status after the run: %v\n%s", err, status)
	}
}

// --outcomes --readings, which make northstar-readings runs, prints nine
// lines of seven tab-separated fields, one a North Star reading, rework's
// and cost's naming their test bench in the seventh, deployment frequency's
// a flat guardrail with none:
// each value the figure --outcomes prints for its measure, each direction
// the North Star's; a measure whose reader has no data is not read, with
// why (sdlc-h97f.2, sdlc-iu1g).
func TestNorthstarReadings(t *testing.T) {
	readings := func(w *world) [][]string {
		cmd := exec.Command(sdlcBin, "--outcomes", "--readings") // untrimmed: the last field is empty
		cmd.Dir, cmd.Env = w.work, w.env
		raw, err := cmd.Output()
		out := string(raw)
		if err != nil {
			t.Fatalf("--outcomes --readings: %v\n%s", err, out)
		}
		var lines [][]string
		for l := range strings.Lines(out) {
			f := strings.Split(strings.TrimSuffix(l, "\n"), "\t")
			bench := "" // only rework and cost have a test bench (R72, R73)
			switch {
			case len(f) == 0:
			case f[0] == "rework (%)":
				bench = "bin/sdlc rework-bench"
			case strings.HasPrefix(f[0], "cost"):
				bench = "bin/sdlc cost-bench"
			}
			if len(f) != 7 || f[3] != time.Now().Format(time.DateOnly) || f[5] != "bin/sdlc --outcomes" || f[6] != bench {
				t.Errorf("not seven fields read today with --outcomes as evidence and the test bench %q: %q", bench, l)
			}
			lines = append(lines, f)
		}
		if len(lines) != 9 {
			t.Fatalf("want nine lines:\n%s", out)
		}
		return lines
	}
	directions := []string{"flat", "down", "down", "down", "down", "down", "flat", "flat", "flat"}

	t.Run("read", func(t *testing.T) { readAll(t, readings, directions, "") })
	t.Run("read in a worktree's sessions", func(t *testing.T) { readAll(t, readings, directions, "/.claude/worktrees/b") })
	t.Run("no data", func(t *testing.T) {
		for i, f := range readings(newWorld(t)) { // each reader has no data, and says why
			why := map[int]string{0: "no PR merged to main in the last 30 days", 1: "no PR merged to main in the last 30 days", 2: "no session time in the last 30 days", 3: "no reply of dk's in the last 30 days", 4: "no session time in the last 30 days", 5: "no merged PR"}[i]
			if f[2] != directions[i] || i < 6 && f[1] != "not read: "+why || i >= 6 && !strings.HasPrefix(f[1], "not read: ") {
				t.Errorf("with no data, %q: want not read: %s, direction %s", f, why, directions[i])
			}
		}
	})
}

// readAll is TestNorthstarReadings in a world where every reader has data,
// dk's session run in the folder worktree names under the checkout, or in
// the checkout itself when it is empty.
func readAll(t *testing.T, readings func(*world) [][]string, directions []string, worktree string) {
	t.Helper()
	w := newWorld(t)
	w.write("work/SPEC.md", "**R1.** It MUST do a.\n")
	w.write("work/cmd/sdlc/a.go", "package a\n\nfunc A() {}\n")
	w.write("work/skills/x/SKILL.md", "# x\n")
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "size")
	w.bd("close", w.bd("create", "A", "--silent"))
	time.Sleep(time.Second) // a read in the second of the close missed the bead: bd keeps closed_at to the second
	at := func(m int) string {
		return time.Now().Add(time.Duration(m-60) * time.Minute).UTC().Format(time.RFC3339)
	}
	w.write(strings.TrimPrefix(transcripts(w.dir, w.work+worktree), w.dir+"/")+"/s.jsonl",
		`{"type":"user","timestamp":"`+at(0)+`","message":{"role":"user","content":"go"}}`+"\n"+
			`{"type":"assistant","timestamp":"`+at(10)+`","message":{"id":"m1","model":"claude-opus-5-5","usage":{"input_tokens":1000000,"output_tokens":0},"content":[{"type":"text","text":"I recommend the first."}]}}`+"\n"+
			`{"type":"user","timestamp":"`+at(35)+`","message":{"role":"user","content":"yes"}}`+"\n") // 25 minutes after the reply: 10 count
	merged := time.Now().Add(-time.Hour).Format(time.RFC3339)
	first := time.Now().Add(-4 * time.Hour).Format(time.RFC3339) // the fake gh takes a PR's first commit as its merge when it names none
	w.write("gh/pr-list-merged", `[{"number":2,"title":"feat: b","mergedAt":"`+merged+`","firstCommit":"`+first+`","body":""},{"number":1,"title":"feat: a","mergedAt":"`+merged+`","body":""}]`)
	out, err := w.sdlc("", "--outcomes")
	if err != nil {
		t.Fatalf("--outcomes: %v\n%s", err, out)
	}
	figure := []string{"(%s a week) in the last 30 days", ", %s hours from first commit to merge, the median of 2", ", %s of dk's minutes a closed bead", "(%s%%) in the last 30 days", "$%s a closed bead", "of the last 2 (%s%%)", "size: %s lines of Go code (", ", %s words of SPEC.md", ", %s skills ("}
	read := readings(w)
	if read[1][1] != "1.5" || read[2][1] != "10.0" { // the median of 3 hours and none; one gap of 25 minutes, capped at 10
		t.Errorf("lead time %q and dk's minutes %q, want 1.5 and 10.0", read[1][1], read[2][1])
	}
	for i, f := range read {
		if f[2] != directions[i] {
			t.Errorf("%s: direction %q, want %q", f[0], f[2], directions[i])
		}
		v := f[1]
		if i == 0 { // deployment frequency: its flags, then the rate --outcomes prints
			_, v, _ = strings.Cut(strings.TrimSuffix(v, " PRs merged a week"), " flags, ")
		}
		if strings.HasPrefix(f[1], "not read") || !strings.Contains(out, fmt.Sprintf(figure[i], v)) {
			t.Errorf("%s: value %q is not the figure --outcomes prints:\n%s", f[0], f[1], out)
		}
	}
}
