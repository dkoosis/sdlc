package main

import (
	"bufio"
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
	"syscall"
	"testing"
	"time"
)

// One scenario per command, for the wiring no unit test reaches: the built
// sdlc runs in a scratch world of real git with an origin and real bd, with
// fakes for gh, curl, keyring, snipe, loto and mnemd ahead on PATH that answer from canned files and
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
	// No test reaches this machine's HOME, claude, gh or keyring: freshen
	// would update its plugins, and the quota reads wait on the network.
	// A test fakes the ones it reads.
	for name, script := range map[string]string{"claude": noPlugins, "gh": "exit 1", "keyring": "exit 1"} {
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
	if !testing.Short() {
		setup(dir)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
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
	"pi": `exit 1`, // a scenario never reaches the real pi, which bills per call
	"gh": `echo "$*" >> "$WORLD/gh.log"
case "$1 $2" in
"pr list") case "$*" in *reviewRequests*) [ -e "$WORLD/gh/list-fails" ] && { echo 'net/http: TLS handshake timeout' >&2; exit 1; };; esac; f=pr-list-open; case "$*" in *--jq*) cat "$WORLD/gh/heads-$4" 2>/dev/null; exit 0;; *merged*) [ -e "$WORLD/gh/merged-fails" ] && { echo 'HTTP 502' >&2; exit 1; }
  n=$(echo "$*" | sed -n 's/.*--limit \([0-9]*\).*/\1/p'); jq -c ".[:${n:-30}]" "$WORLD/gh/pr-list-merged" 2>/dev/null || echo '[]'; exit 0;; esac;;
"pr view") f=pr-view-$3; [ -e "$WORLD/gh/$f" ] || { jq -e ".[]|select(.number==$3)" "$WORLD/gh/pr-list-merged" 2>/dev/null && exit 0; }; [ -e "$WORLD/gh/$f.next" ] && { cat "$WORLD/gh/$f"; mv "$WORLD/gh/$f.next" "$WORLD/gh/$f"; exit 0; }; grep -qs @HEAD@ "$WORLD/gh/$f" && { sed "s/@HEAD@/$(git rev-parse HEAD)/" "$WORLD/gh/$f"; exit 0; };;
"pr create") while [ $# -gt 0 ]; do [ "$1" = --body ] && printf %s "$2" > "$WORLD/gh/body"; shift; done; echo https://github.com/o/r/pull/9; exit 0;;
"pr merge") [ ! -e "$WORLD/gh/merge-fails" ] || exit 1; rm -f "$WORLD"/gh/behind-*; exit;;
"pr update-branch") echo 0 > "$WORLD/gh/behind-h$3"; exit 0;;
"pr comment") [ ! -e "$WORLD/gh/comment-fails" ]; exit;;
"run list") f=run-list;;
"run view") f=run-view-$3;;
"api --method") cat >> "$WORLD/gh/posted"; echo >> "$WORLD/gh/posted"; exit 0;;
"api graphql") f=threads; case "$*" in *ReviewRequestedEvent*) f=requested;; *"search("*) f=merged-threads;; esac
  [ $f = threads ] && [ -e "$WORLD/gh/threads-hang" ] && sleep 30; [ $f = threads ] && [ -e "$WORLD/gh/threads-fails" ] && { echo 'HTTP 502' >&2; exit 1; };;
"api --paginate") n=${4#*/pulls/}; f=${4##*/}-${n%%/*};;
"api -H") f=diff-${4##*/};;
"api repos/"*/statuses) [ ! -e "$WORLD/gh/rating-fails" ] || exit 1; [ -e "$WORLD/gh/rating-fails.next" ] && mv "$WORLD/gh/rating-fails.next" "$WORLD/gh/rating-fails"; cat "$WORLD/gh/rating" 2>/dev/null; exit 0;;
"api /copilot_internal/user") [ -e "$WORLD/hang" ] && sleep 30; f=copilot; [ -e "$WORLD/gh/copilot" ] || { echo 'HTTP 500' >&2; exit 1; };;
"api repos/"*/statuses/*) [ -e "$WORLD/gh/slow" ] && sleep 2.5; exit 0;;
"api repos/"*/compare/*) cat "$WORLD/gh/behind-${2##*...}" 2>/dev/null || cat "$WORLD/gh/behind" 2>/dev/null || echo 0; exit 0;;
*) exit 0;;
esac
cat "$WORLD/gh/$f" 2>/dev/null || echo '[]'`,
	"snipe": `[ "$1" = risk ] && echo '{"results":[{"score":0,"degraded":false}]}'
exit 0`,
	"curl": `echo "$*" >> "$WORLD/curl.log"
[ -e "$WORLD/hang" ] && sleep 30
f=usage
case "$*" in *cubic.dev*) f=cubic; case "$*" in *'"method":"initialize"'*) f=cubic-init;; *notifications/initialized*) f=cubic-ack;; esac;; esac
grep -q '^Authorization: Bearer ' && [ -e "$WORLD/curl/$f" ] || { echo 'curl: (22) The requested URL returned error: 401' >&2; exit 22; }
cat "$WORLD/curl/$f"`,
	"keyring": `[ "$*" = "get --raw sdlc cubic" ] && [ -e "$WORLD/keyring" ] || exit 3
cat "$WORLD/keyring"`,
	"loto": `[ "$1" = doctor ] || exit 0
echo "⚠ enforcement-stats since=24h0m0s ref_refused=0"
echo "✗ guard=pre-commit-gate unreachable reason=hooksPath-foreign"
echo "✗ stale_locks=1 expired_claims=0 integrity=ok"
echo "✗ stale target=cmd/sdlc/wrap.go owner=abc expires_at=2026-10-13T00:00:00Z host=mac pid=1"
echo "✓ repaired"`,
	"mnemd":  `exit 0`,
	"claude": noPlugins,
}

// noPlugins answers claude's plugin commands as a machine with no plugins
// does, so a fake builder can start with it.
const noPlugins = `case "$*" in plugin*--json) echo '[]'; exit;; plugin*) exit;; esac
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
	w.env = append(os.Environ(), "WORLD="+dir, "HOME="+dir, "PATH="+dir+"/bin:"+os.Getenv("PATH"),
		"XDG_STATE_HOME="+dir+"/state", "XDG_CONFIG_HOME="+dir+"/config", "CLAUDE_CONFIG_DIR="+dir+"/claude", "SDLC_VAULT="+dir+"/vault",
		"NO_COLOR=1", "GIT_CONFIG_GLOBAL="+gitConfig, "GIT_CONFIG_NOSYSTEM=1", "SDLC_HEADLESS=", "CLAUDE_CODE_ENTRYPOINT=cli",
		"CLAUDE_CODE_SESSION_ID=", "CODEX_THREAD_ID=") // a test names its session; the one running the tests is not it
	for name, script := range fakes {
		w.script(name, script)
	}
	w.write("gh/threads", `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[]}}}}}`)
	w.write("gh/merged-threads", `[]`)
	w.write("state/sdlc/rotation", "cubic\ncodex\ncopilot\n") // the bots take turns, so the rules for turns stay tested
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
		HookSpecificOutput struct{ AdditionalContext string }
	}
	if err == nil {
		err = json.Unmarshal([]byte(out), &h)
	}
	return h.HookSpecificOutput.AdditionalContext, err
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

// pullHigh is pull with the Makefile changed too, a path only dk reviews,
// so the PR is rated high and goes to a bot.
func pullHigh(n int, body string) string {
	return strings.Replace(pull(n, body), `"files":[`, `"files":[{"path":"Makefile","additions":1},`, 1)
}

// An epic whose only bead was a question dk answered has nothing built:
// it is in plan, not learn, and its count shows nothing merged.
func TestScenarioAnsweredQuestionIsNoWork(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	w.bd("update", bead, "--add-label", "needs-dk")
	if report, _ := w.sdlc(""); !strings.Contains(report, "▶ Next (plan): ask dk "+bead) {
		t.Fatalf("an open question: got\n%s", report)
	}
	w.bd("close", bead)
	if report, _ := w.sdlc(""); !strings.Contains(report, "Ship it (0 merged · 0 in review · 0 to build)") || !strings.Contains(report, "▶ Next (plan): break the epic into beads") {
		t.Fatalf("an answered question: got\n%s", report)
	}
}

func TestScenarioBanner(t *testing.T) {
	w := newWorld(t)
	epic, bead := w.epic()
	loose := w.bd("create", "Loose", "--silent")
	if got, err := w.sdlc("", "--version"); err != nil || got != "dev" {
		t.Errorf("--version: got %v %q", err, got)
	}
	report, err := w.sdlc("")
	if want := "Ship it (0 merged · 0 in review · 1 to build) " + epic + "\n  Last time: no recap found\n\nOther open work\n○ Loose " + loose + "\n\n▶ Next (build): start " + bead; err != nil || !strings.Contains(report, want) {
		t.Fatalf("got %v\n%s\nwant %q", err, report, want)
	}
	hook, err := w.sdlc("", "--hook")
	var h struct {
		SystemMessage      string
		HookSpecificOutput struct{ AdditionalContext string }
	}
	if err != nil || json.Unmarshal([]byte(hook), &h) != nil {
		t.Fatalf("--hook is not JSON: %v\n%s", err, hook)
	}
	// dk sees the short banner; the context gets the whole report
	if shown := strings.TrimSpace(h.SystemMessage); strings.Count(shown, "\n") > 6 || !strings.Contains(shown, "Ship it") || strings.Contains(shown, "Loose") || strings.TrimSpace(h.HookSpecificOutput.AdditionalContext) != strings.TrimSpace(report) {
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
	// a bead under a closed parent still serves the epic above it
	mid := w.bd("create", "Mid", "--parent", epic, "--silent")
	w.bd("create", "Deep", "--parent", mid, "--silent")
	w.bd("close", mid, "--force")
	if deep, _ := w.sdlc(""); strings.Contains(deep, "○ Deep") {
		t.Errorf("a bead under a closed parent is not drift:\n%s", deep)
	}
}

// A PR dk merged on GitHub leaves its bead open; the report closes it,
// whether or not an epic is open, and says so; it asks dk for nothing
// (sdlc-1k0, sdlc-b3l). A PR merged into a branch other than main shipped
// nothing, so its bead stays open, and the report names the branch, unless
// a PR merged into main closes it too (sdlc-itj).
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
	if !strings.Contains(got, "left "+stacked+" open: #166 merged into sdlc-4wx-a, not main") {
		t.Errorf("the report does not say it left %s open:\n%s", stacked, got)
	}
	if s := w.bd("show", stacked, "--json"); strings.Contains(s, `"closed"`) {
		t.Errorf("%s closed, though #166 merged into a branch:\n%s", stacked, s)
	}
	// a bead rebuilt into main after an earlier merge into a branch is closed, not also left open
	if !strings.Contains(got, "closed "+rebuilt+": #167 merged") || strings.Contains(got, "left "+rebuilt+" open") {
		t.Errorf("the report does not say only that it closed %s:\n%s", rebuilt, got)
	}
}

// twentyNewer is 20 merged PRs that close nothing, newest-created first,
// as gh lists them, for a fixture that ends in one opened before them.
func twentyNewer() string {
	var prs []string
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

// The sweep closes the bead of a PR merged after 20 newer ones, and does
// not build it (sdlc-8okz.7).
func TestScenarioSweepClosesMergedLate(t *testing.T) {
	w := newWorld(t)
	epic, bead := w.epic()
	w.write("gh/pr-list-merged", `[`+twentyNewer()+`,{"number":100,"title":"fix: x","baseRefName":"main","body":"Closes: `+bead+`\n"}]`)
	w.script("claude", noPlugins+`grep -q "^Build bead" && touch "$WORLD/built"
bd close `+epic+` >/dev/null`)
	if got, err := w.sdlc("", "sweep"); err != nil || !strings.HasPrefix(got, "closed "+bead+": #100 merged\n") {
		t.Errorf("the sweep does not close %s: %v\n%s", bead, err, got)
	}
	if _, err := os.Stat(w.dir + "/built"); err == nil {
		t.Error("the sweep built a bead whose PR has merged")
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
		var c []string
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
		merged(160, 2, finding("cmd/c.go", false, "codex", "a"), finding("cmd/d.go", true, "codex")),
		merged(120, 15, finding("cmd/e.go", false, "codex")),
	) + `,` + page(
		merged(159, 1, finding("cmd/a.go", false, "codex"), finding("cmd/b.go", false, "codex")),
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
// it was made, the report updates the plugin and enables it.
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
	if got, _ := w.sdlc(""); !strings.Contains(got, "updated p@m to 1.0.1") {
		t.Fatalf("a merged version was not installed:\n%s", got)
	}
	log, _ := os.ReadFile(w.dir + "/claude.log")
	for _, want := range []string{"plugin update p@m\n", "plugin enable p@m\n"} { // market is not a clone: claude refreshes it
		if !strings.Contains(string(log), want) {
			t.Errorf("claude never ran %q; ran:\n%s", want, log)
		}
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

// The bead is claimed by a sweep, not this session: bd refuses a plain close
// of a bead another actor holds, and a merged PR is the fact (sdlc-4ojl).
func TestScenarioMerge(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	w.must(w.work, "env", "BEADS_ACTOR=sweep-1", "bd", "update", bead, "--claim")
	w.branch()
	w.write("gh/pr-view-7", pull(7, "What.\n\nCloses: "+bead+"\n"))
	w.git("push", "-q", "origin", "feat:main") // GitHub squashes the PR into main
	if got, err := w.sdlc("", "merge", "7"); err != nil || got != "merged #7 feat: x\nclosed "+bead+"\nmain is fast-forwarded" {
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

// Run from a worktree while main is checked out in the main checkout, merge
// moves main there, tree and all; git refuses to fetch into it.
func TestScenarioMergeFromWorktree(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	w.branch()
	w.git("worktree", "add", "-q", w.dir+"/wt", "feat")
	w.write("gh/pr-view-7", pull(7, "What.\n\nCloses: "+bead+"\n"))
	w.git("push", "-q", "origin", "feat:main")
	if got, err := w.run(w.dir+"/wt", "", sdlcBin, "merge", "7"); err != nil || !strings.HasSuffix(got, "main is fast-forwarded") {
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
	if got, err := w.sdlc("", "merge", "7"); err != nil || got != "#7 was already merged\nclosed "+bead+"\nmain is fast-forwarded" {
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
// gets the note from the next report, once, even merged into a branch other
// than main; one a bot reviewed gets none. merge finding it already merged,
// and noted, does not note it again.
func TestScenarioReportNotesMergeWithNoBot(t *testing.T) {
	const merged = `{"number":%d,"title":"feat: x","baseRefName":"main","headRefOid":"abc","statusCheckRollup":[{"context":"sdlc/review","state":"SUCCESS"}],"files":[{"path":"cmd/x.go","additions":10}],"body":"Closes: %s\n",%s}`
	w := newWorld(t)
	_, bead := w.epic()
	other := w.bd("create", "Other", "--silent")
	stacked := w.bd("create", "Stacked", "--silent")
	w.write("gh/rating", "medium: snipe scores it 0.30 and it changes 10 lines of code\n")
	// #9's bead stays open, so the next report reads #9 again, now with its note
	for _, nine := range []string{`"reviews":[]`, `"reviews":[],"comments":[{"body":"Merged with no bot review"}]`} {
		w.write("gh/pr-list-merged", "["+fmt.Sprintf(merged, 7, bead, `"reviews":[]`)+","+fmt.Sprintf(merged, 8, other, `"reviews":[{"author":{"login":"cubic-dev-ai"}}]`)+","+
			strings.Replace(fmt.Sprintf(merged, 9, stacked, nine), `"main"`, `"sdlc-4wx-a"`, 1)+"]")
		if _, err := w.sdlc(""); err != nil {
			t.Fatal(err)
		}
	}
	if c := w.calls(); strings.Count(c, "pr comment") != 2 || !strings.Contains(c, "pr comment 7 --body Merged with no bot review\n") || !strings.Contains(c, "pr comment 9 --body Merged with no bot review\n") {
		t.Errorf("want one note each, on #7 and #9; calls:\n%s", c)
	}
	w.write("gh/pr-view-7", `{"state":"MERGED",`+strings.TrimPrefix(fmt.Sprintf(merged, 7, bead, `"comments":[{"body":"Merged with no bot review"}]`), "{"))
	if _, err := w.sdlc("", "merge", "7"); err != nil {
		t.Fatal(err)
	}
	if c := w.calls(); strings.Count(c, "pr comment") != 2 {
		t.Errorf("merge noted a PR already noted; calls:\n%s", c)
	}
}

// A note that does not post leaves the PR's bead open, so the next report
// posts it and then closes the bead. A PR merged into a branch gets its note
// from the next report too, though a PR merged into main closed its bead
// meanwhile (sdlc-4wx.13).
func TestScenarioReportRetriesNoteThatFailed(t *testing.T) {
	const merged = `{"number":%d,"title":"feat: x","baseRefName":"%s","headRefOid":"abc","statusCheckRollup":[{"context":"sdlc/review","state":"SUCCESS"}],"files":[{"path":"cmd/x.go","additions":10}],"body":"Closes: %s\n","reviews":[%s]}`
	w := newWorld(t)
	_, bead := w.epic()
	other := w.bd("create", "Other", "--silent")
	w.write("gh/rating", "medium: snipe scores it 0.30 and it changes 10 lines of code\n")
	w.write("gh/pr-list-merged", "["+fmt.Sprintf(merged, 7, "main", bead, "")+","+fmt.Sprintf(merged, 10, "main", other, `{"author":{"login":"cubic-dev-ai"}}`)+","+fmt.Sprintf(merged, 9, "sdlc-4wx-a", other, "")+"]")
	w.write("gh/comment-fails", "")
	got, _ := w.sdlc("")
	for _, want := range []string{"#7 merged, but its comment that no bot reviewed it is not posted", "#9 merged, but its comment that no bot reviewed it is not posted", "closed " + other + ": #10 merged"} {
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
	for _, n := range []string{"7", "9"} {
		if c := w.calls(); strings.Count(c, "pr comment "+n+" --body Merged with no bot review\n") != 2 {
			t.Errorf("want #%s's note tried twice; calls:\n%s", n, c)
		}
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

// A PR behind main is not merged: its green CI ran on an older main. merge
// asks GitHub how far behind the head is.
func TestScenarioMergeBehind(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	w.write("gh/pr-view-7", pull(7, ""))
	w.write("gh/behind", "3\n")
	if got, err := w.sdlc("", "merge", "7"); err == nil || !strings.Contains(got, "3 commits behind main") || strings.Contains(w.calls(), "pr merge") {
		t.Fatalf("a PR behind main merged, or the refusal is wrong: %v\n%s", err, got)
	}
	if !strings.Contains(w.calls(), "/compare/main...") {
		t.Errorf("merge did not compare the head with main; calls:\n%s", w.calls())
	}
}

// The rating is on the PR's head commit: merge follows the one it finds
// there, and a head with none is rated and the rating written.
func TestScenarioRating(t *testing.T) {
	const rated = `{"number":7,"title":"feat: x","headRefName":"feat","headRefOid":"abc","statusCheckRollup":[{"status":"COMPLETED","conclusion":"SUCCESS"},{"context":"sdlc/review","state":"SUCCESS"}],"files":[{"path":"cmd/x.go","additions":10}],"body":""}`
	w := newWorld(t)
	w.epic()
	w.branch()
	w.write("gh/pr-view-7", rated)
	w.write("gh/rating", "high: snipe scores it 0.40 and it changes 10 lines of code\n")
	if got, err := w.sdlc("", "merge", "7"); err == nil || !strings.Contains(got, "ask codex to review #7") || strings.Contains(w.calls(), "pr merge") {
		t.Fatalf("a PR rated high on its head merged, or the refusal is wrong: %v\n%s", err, got)
	}
	if c := w.calls(); !strings.Contains(c, "api repos/{owner}/{repo}/commits/abc/statuses") || strings.Contains(c, "context=sdlc/review") {
		t.Errorf("the rating was not read from the head commit, or it was written again; calls:\n%s", c)
	}
	w.write("gh/pr-view-7", strings.Replace(rated, `,{"context":"sdlc/review","state":"SUCCESS"}`, "", 1)) // a new push: the head has no rating
	w.git("push", "-q", "origin", "feat:main")
	if got, err := w.sdlc("", "merge", "7"); err != nil || !strings.Contains(got, "merged #7") {
		t.Fatalf("got %v\n%s", err, got)
	}
	if want := "api repos/{owner}/{repo}/statuses/abc -f state=success -f context=sdlc/review -f description=none: snipe scores it 0.00 and it changes 10 lines of code"; !strings.Contains(w.calls(), want) {
		t.Errorf("the new head was not rated on the PR; want %q in calls:\n%s", want, w.calls())
	}
}

func TestScenarioShip(t *testing.T) {
	const shape = "Ship checks the title.\n\nMeets R1.\n\n- [x] ship refuses a bad title. `TestShip`\n"
	w := newWorld(t)
	_, bead := w.epic()
	w.bd("update", bead, "--acceptance", "ship refuses a bad title.")
	w.script("snipe", `[ "$1" = risk ] && echo '{"results":[{"score":0.5,"degraded":false}]}'
exit 0`)
	w.git("switch", "-q", "-c", bead+"-ship")
	view := func() {
		w.write("gh/pr-view-"+bead+"-ship", strings.Replace(strings.Replace(pullHigh(9, ""), `"headRefName":"feat"`, `"headRefName":"`+bead+`-ship"`, 1), "{", `{"headRefOid":"`+w.git("rev-parse", "HEAD")+`",`, 1))
	}
	view()
	got, err := w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship opens PRs")
	if err != nil || !strings.Contains(got, "https://github.com/o/r/pull/9\n") || !strings.Contains(got, "\nasked cubic: ") {
		t.Fatalf("got %v\n%s", err, got)
	}
	if c := w.calls(); !strings.Contains(c, "pr create --head "+bead+"-ship --title feat: ship opens PRs --body "+shape) || !strings.Contains(c, "\nCloses: "+bead) {
		t.Errorf("gh was not asked for the PR with its body and Closes line; calls:\n%s", c)
	}
	if w.must(w.dir, "git", "--git-dir=origin.git", "rev-parse", bead+"-ship") != w.git("rev-parse", "HEAD") {
		t.Error("the branch is not on origin at its head")
	}
	if want := "statuses/" + w.git("rev-parse", "HEAD") + " -f state=success -f context=sdlc/review -f description=high: "; !strings.Contains(w.calls(), want) {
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
	w.write("gh/pr-view-"+bead+"-ship", strings.Replace(pullHigh(9, ""), "{", `{"headRefOid":"`+old+`",`, 1))
	w.write("gh/pr-view-"+bead+"-ship.next", strings.Replace(pullHigh(9, ""), "{", `{"headRefOid":"`+w.git("rev-parse", "HEAD")+`",`, 1))
	if got, err := w.sdlc("", "ship", "--closes", bead, "--title", "feat: ship opens PRs"); err != nil || strings.Contains(got, "not rated") || !strings.Contains(w.calls(), "statuses/"+w.git("rev-parse", "HEAD")) {
		t.Errorf("ship did not rate the new head once GitHub showed it: %v\n%s\ncalls:\n%s", err, got, w.calls())
	}
	if strings.Contains(w.calls(), "pr edit") {
		t.Errorf("ship with no body edited the PR; calls:\n%s", w.calls())
	}
	// a body on stdin, with the PR open: checked, then it replaces the PR's
	if got, err := w.sdlc("## Goal\n", "ship", "--closes", bead, "--title", "feat: ship opens PRs"); err == nil || strings.Contains(w.calls(), "pr edit") {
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
	w.script("snipe", `[ "$1" = risk ] && echo '{"results":[{"score":0.5,"degraded":false}]}'
exit 0`)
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
	w.write("gh/pr-view-"+bead+"-commit", strings.Replace(strings.Replace(pullHigh(9, ""), `"headRefName":"feat"`, `"headRefName":"`+bead+`-commit"`, 1), "{", `{"headRefOid":"@HEAD@",`, 1))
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
	if want := "head: " + w.git("log", "--oneline", "-1") + "\nuncommitted:\n?? left.txt\nNext (test): ask cubic to review #9"; !strings.Contains(got, want) {
		t.Errorf("want %q in\n%s", want, got)
	}
}

// coldReader scripts claude as the cold read's two fresh readers: the first
// answers reading, the second verdict, and each keeps its prompt and counts
// its run in $WORLD.
func (w *world) coldReader(reading, verdict string) {
	r, _ := json.Marshal(reading)
	v, _ := json.Marshal(verdict)
	w.script("claude", noPlugins+`p=$(cat); case "$p" in
*"You read titles cold"*) echo x >> "$WORLD/reads"; printf %s "$p" > "$WORLD/reading-prompt"; printf '%s\n' '{"type":"result","total_cost_usd":0.04,"result":`+string(r)+`}';;
*"You compare a reading"*) echo x >> "$WORLD/reads"; printf %s "$p" > "$WORLD/verdict-prompt"; printf '%s\n' '{"type":"result","total_cost_usd":0.02,"result":`+string(v)+`}';;
esac`)
}

const (
	aReading = `[{"id":"1","reads_as":"a second agent checks each change","unclear":"non-builder","notes":"rule 5: non-builder is made up"}]` // not the id it was given
	titleOK  = `[{"id":"1","verdict":"ok"}]`
	misleads = `[{"id":"1","verdict":"misleads","reason":"it reads as a check, and the goal is a report"}]`
)

// Before it opens a PR, ship gives a title that differs from its bead's a
// cold read: a first reader, who never sees the goal, says what the title
// delivers, and a second compares that reading with the goal. A reading that
// matches ships, its style notes printed and refusing nothing. One that
// misses is refused once, whatever id the reader gives it: sent again or with
// a --despite on title, it goes on. A read that cannot run stops nothing and
// says so, first, so a later refusal does not lose it. Its bead's own title
// and a title too long or with no type run no model.
func TestScenarioShipReadsTitle(t *testing.T) {
	const shape = "Ship reads the title.\n\nMeets R1.\n\n- [x] ship reads the title. `TestShip`\n"
	w := newWorld(t)
	_, bead := w.epic()
	w.bd("update", bead, "--acceptance", "ship reads the title.", "--description", "## Goal\nsdlc prints a weekly report.")
	cur := ""
	branch := func(name string) {
		cur = bead + "-" + name
		w.git("switch", "-q", "-c", cur)
		w.write("gh/pr-view-"+cur, strings.Replace(pull(9, ""), "{", `{"headRefOid":"`+w.git("rev-parse", "HEAD")+`",`, 1))
	}
	reads := func() int { b, _ := os.ReadFile(w.dir + "/reads"); return strings.Count(string(b), "x") }
	const title = "a change is done once a non-builder verifies it"
	ship := func(title string, more ...string) (string, error) {
		return w.sdlc(shape, append([]string{"ship", "--closes", bead, "--title", "docs: " + title}, more...)...)
	}
	again := func() { w.git("push", "-q", "origin", "--delete", cur) }

	branch("style")
	w.coldReader(aReading, titleOK)
	got, err := ship(title)
	if err != nil || !strings.HasPrefix(got, "cold read: $0.06, fable: not flagged\n  style note: rule 5: non-builder is made up\n") || !strings.Contains(w.calls(), "pr create") {
		t.Fatalf("a reading that matches its goal: %v\n%s", err, got)
	}
	first, _ := os.ReadFile(w.dir + "/reading-prompt")
	if !strings.Contains(string(first), "## Orwell's rules") || !strings.Contains(string(first), "title | epic: Ship it | title: "+title) || strings.Contains(string(first), "weekly report") {
		t.Errorf("the first reader's prompt: %s", first)
	}
	second, _ := os.ReadFile(w.dir + "/verdict-prompt")
	for _, want := range []string{"reads as: a second agent checks each change", "could not place: non-builder", "goal: ## Goal\nsdlc prints a weekly report.", "Wrong emphasis or missing detail is fine"} {
		if !strings.Contains(string(second), want) {
			t.Errorf("the second reader's prompt has no %q: %s", want, second)
		}
	}
	if strings.Contains(string(second), title) || strings.Contains(string(second), "## Orwell's rules") {
		t.Errorf("the second reader saw the title or the style rules: %s", second)
	}
	again()
	before := reads() // a ship refused later, by its review, keeps its title
	if got, err := ship(title); err != nil || !strings.HasPrefix(got, "cold read: $0.00, fable: not flagged: read on this branch\n") || reads() != before {
		t.Errorf("a passed title, shipped again: %v\n%s", err, got)
	}

	branch("misses")
	w.coldReader(aReading, misleads)
	calls := strings.Count(w.calls(), "pr create")
	got, err = ship(title)
	const flagged = "cold read: $0.06, fable: flagged: it reads as a check, and the goal is a report\n  style note: rule 5: non-builder is made up\n"
	if err == nil || !strings.HasPrefix(got, flagged) || strings.Count(w.calls(), "pr create") != calls {
		t.Fatalf("a reading that misses its goal: %v\n%s", err, got)
	}
	before = reads()
	if got, err := ship(title); err != nil || !strings.HasPrefix(got, "cold read: $0.00, fable: flagged: it reads as a check, and the goal is a report; sent again, it stands\n") || reads() != before {
		t.Errorf("the title sent again: %v\n%s", err, got)
	}
	again()
	if got, err := ship("another wording"); err == nil || !strings.HasPrefix(got, "cold read: $0.06, fable: flagged: ") {
		t.Errorf("a new title takes its own read: %v\n%s", err, got)
	}
	before = reads() // a flagged title is refused once, also after another title
	if got, err := ship(title); err != nil || !strings.Contains(got, "sent again, it stands") || reads() != before {
		t.Errorf("the title sent back after another: %v\n%s", err, got)
	}
	again()

	branch("despite")
	got, err = ship(title, "--despite", "title: dk chose it")
	if err != nil || !strings.HasPrefix(got, "cold read: $0.06, fable: flagged: it reads as a check, and the goal is a report; declined: dk chose it\n") {
		t.Fatalf("--despite did not decline the title: %v\n%s", err, got)
	}
	again()
	before = reads() // a ship refused later keeps the why it was given
	if got, err := ship(title, "--despite", "title: dk chose it"); err != nil || !strings.HasPrefix(got, "cold read: $0.00, fable: flagged: it reads as a check, and the goal is a report; declined: dk chose it\n") || reads() != before {
		t.Errorf("--despite on a title seen before: %v\n%s", err, got)
	}

	branch("elsewhere") // a flag on another branch was for other work
	before = reads()
	if got, err := ship(title); err == nil || reads() != before+2 {
		t.Errorf("another branch's flag was read: %v\n%s", err, got)
	}

	branch("bead")
	before = reads()
	var b []struct{ Title string }
	if err := json.Unmarshal([]byte(w.bd("show", bead, "--json")), &b); err != nil {
		t.Fatal(err)
	}
	if got, err := ship(strings.ToUpper(b[0].Title)); err != nil || !strings.HasPrefix(got, "cold read: $0.00, fable: not read: it is its bead's title\n") || reads() != before {
		t.Errorf("its bead's title: %v\n%s", err, got)
	}

	branch("long")
	before = reads()
	if got, err := ship(strings.Repeat("x", 81)); err == nil || !strings.Contains(got, "it has 81 characters") || reads() != before {
		t.Errorf("a long title: %v\n%s", err, got)
	}

	branch("nobead")
	if got, err := w.sdlc(shape, "ship", "--closes", "none", "--title", "docs: no bead"); err != nil || !strings.HasPrefix(got, "cold read: $0.00, fable: not read: no goal to compare it with\n") || reads() != before {
		t.Errorf("a PR with no bead: %v\n%s", err, got)
	}

	for name, answers := range map[string][2]string{ // a reader that says nothing of the title has not passed it
		"noreading":    {`[]`, titleOK},
		"blankreading": {`[{"id":"1","reads_as":" ","unclear":"","notes":""}]`, titleOK},
		"noverdict":    {aReading, `[]`},
		"blankverdict": {aReading, `[{"id":"1"}]`},
		"oddverdict":   {aReading, `[{"id":"1","verdict":"maybe","reason":"it could go either way"}]`},
	} {
		branch(name)
		w.coldReader(answers[0], answers[1])
		got, err := ship(title)
		if err != nil || !strings.Contains(got, "not read: its answer has no ") {
			t.Errorf("%s: %v\n%s", name, err, got)
		}
		again()
	}

	branch("cannottell") // a reader that names only what it could not place has read the title
	w.coldReader(`[{"id":"1","reads_as":"","unclear":"non-builder: I cannot tell what this delivers","notes":""}]`, misleads)
	if got, err := ship(title); err == nil || !strings.HasPrefix(got, "cold read: $0.06, fable: flagged: ") {
		t.Errorf("a reader that cannot tell: %v\n%s", err, got)
	}
	if p, _ := os.ReadFile(w.dir + "/verdict-prompt"); !strings.Contains(string(p), "could not place: non-builder: I cannot tell") {
		t.Errorf("the second reader's prompt lacks what the first could not place: %s", p)
	}

	branch("red")
	w.script("claude", noPlugins+"exit 1")
	w.write("work/Makefile", "check:\n\tfalse\n") // a later refusal does not lose what the read said
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "red")
	if got, err := ship("SPEC.md requires a second agent"); err == nil || !strings.HasPrefix(got, "cold read: $0.00, fable: not read: claude: exit status 1\n") {
		t.Errorf("a read that failed, then a red make check: %v\n%s", err, got)
	}
}

// sdlc title gives a title the two reads ship and wrap give it, under its
// parent epic's title and against --goal, and says so in ship's line, which
// the sweep counts: a reading that misses the goal prints the reason and
// exits 1; a pass, or a read that cannot run, says so and exits 0, with any
// style note. A title over 80 characters exits 1 with no model run.
func TestScenarioTitle(t *testing.T) {
	w := newWorld(t)
	epic, _ := w.epic()
	const goal = "sdlc prints a weekly report."
	w.coldReader(aReading, misleads)
	got, err := w.sdlc("", "title", "--parent", epic, "--goal", goal, "a change is done once a non-builder verifies it")
	if err == nil || got != "cold read: $0.06, fable: flagged: it reads as a check, and the goal is a report\n  style note: rule 5: non-builder is made up" {
		t.Fatalf("flagged: %v\n%s", err, got)
	}
	if p, _ := os.ReadFile(w.dir + "/reading-prompt"); !strings.Contains(string(p), "title | epic: Ship it | title: a change is done once a non-builder verifies it") || strings.Contains(string(p), goal) {
		t.Errorf("first prompt: %s", p)
	}
	if p, _ := os.ReadFile(w.dir + "/verdict-prompt"); !strings.Contains(string(p), "goal: "+goal) {
		t.Errorf("second prompt: %s", p)
	}
	w.coldReader(`[{"id":"title","reads_as":"a report","unclear":"","notes":""}]`, titleOK)
	if got, err := w.sdlc("", "title", "--goal", goal, "sdlc prints a weekly report"); err != nil || got != "cold read: $0.06, fable: not flagged" {
		t.Errorf("passed: %v\n%s", err, got)
	}
	// sdlc title keeps no state: the same title is read each time.
	b, _ := os.ReadFile(w.dir + "/reads")
	w.coldReader(aReading, misleads)
	for range 2 {
		if _, err := w.sdlc("", "title", "--goal", goal, "the same title"); err == nil {
			t.Error("a title that misses its goal exited 0")
		}
	}
	if a, _ := os.ReadFile(w.dir + "/reads"); len(a)-len(b) != 8 {
		t.Errorf("two sdlc titles ran %d bytes of reads, want four reads", len(a)-len(b))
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
	w.script("snipe", `[ "$1" = risk ] && echo '{"results":[{"score":0.5,"degraded":false}]}'
exit 0`)
	w.git("switch", "-q", "-c", "feat")
	w.write("gh/pr-view-feat", strings.Replace(pullHigh(10, ""), "{", `{"headRefOid":"`+w.git("rev-parse", "HEAD")+`",`, 1))
	got, err := w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship asks a bot")
	if c := w.calls(); err != nil || !strings.Contains(got, "\nasked codex: ") || strings.Count(c, "pr comment 10") != 1 || !strings.Contains(c, "pr comment 10 --body "+codex.ask) {
		t.Errorf("ship did not ask codex once: %v\n%s\ncalls:\n%s", err, got, c)
	}
}

const shape = "Ship gates the push.\n\nMeets R1.\n\n- [x] ship reviews first. `TestShip`\n"

// gateWorld is a world on a branch, bead-gate, whose pre-push review answers
// answer at $0.12, and whose PR, once open, is #9.
func gateWorld(t *testing.T, answer string) (*world, string) {
	w := newWorld(t)
	_, bead := w.epic()
	w.bd("update", bead, "--acceptance", "ship reviews first.")
	w.script("snipe", `[ "$1" = risk ] && echo '{"results":[{"score":0.3,"degraded":false}]}'
exit 0`)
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
	e, _ := json.Marshal(map[string]any{"type": "result", "duration_ms": 1000, "total_cost_usd": cost, "result": a})
	w.write("answer", string(e)+"\n")
}

// A pre-push review after the branch's first is told the commit the last read
// reached and each earlier finding; after a rebase it is told neither and
// reads the whole diff (R26).
func TestScenarioShipReadsOnlyTheChange(t *testing.T) {
	const a = `{"path":"a.go","line":10,"severity":"P2","title":"X","body":"x"}`
	w, bead := gateWorld(t, a)
	w.script("claude", noPlugins+`cat > "$WORLD/prompt"
cat "$WORLD/answer"`)
	prompt := func() string { p, _ := os.ReadFile(w.dir + "/prompt"); return string(p) }
	ship := func() error {
		_, err := w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship gates the push")
		return err
	}
	_ = ship()
	if p := prompt(); strings.Contains(p, "This is a later read") {
		t.Fatalf("a first read was told it is a later one:\n%s", p)
	}
	first := w.git("rev-parse", "HEAD")
	w.fixed("cmd/y.go")
	readAnswers(w, 0.12, `{"findings":0}`)
	if err := ship(); err == nil {
		t.Error("a later read that left out a finding in an untouched file let the push through")
	}
	if p := prompt(); !strings.Contains(p, "The earlier read reached "+first) || !strings.Contains(p, "Earlier finding: a.go:10 X\n") {
		t.Errorf("a later read lacks the commit or the finding:\n%s", p)
	}
	w.git("reset", "-q", "--hard", "HEAD~2")
	w.fixed("cmd/y.go")
	_ = ship()
	if p := prompt(); strings.Contains(p, "This is a later read") {
		t.Errorf("a read after a rebase was told it is a later one:\n%s", p)
	}
}

// proofBody is a PR body whose clause names no test, so a world with a go.mod
// runs none.
const proofBody = "Ship gates the push.\n\nMeets R29.\n\n- [x] ship reviews first.\n"

// proofWorld is gateWorld on a Go module, whose claude says where the
// pre-push review ran and what it was told, and there does what a reader in a
// scratch copy might: writes a test, and commits it. The simplify read and the
// PR's own review are left alone. moduled commits go.mod on main.
func proofWorld(t *testing.T, answer string, moduled bool) (*world, string) {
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
	if argv := read("argv"); !strings.Contains(argv, "Bash(go test *)") || !strings.Contains(argv, "Edit(/"+cwd+"/**)") || !strings.Contains(argv, "Read,Grep,Glob,Bash,Edit,Write") {
		t.Errorf("the review lacks go test or edits in its copy:\n%s", argv)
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
	if c := w.calls(); !strings.Contains(c, "## Pre-push review\n\nopus+test, $0.24: 1 findings, 0 fixed, 1 declined, 1 with a failing test\n") {
		t.Errorf("the section does not count the read apart, with its failing test:\n%s", c)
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
				t.Errorf("a read-only read counts as the trial's:\n%s", c)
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
// counted in each, and --outcomes reads both lines back (sdlc-rypz.8). A file
// from before the modes counts toward the mode of the read that finds it.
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
	}{
		{
			name: "proof, then read-only", noCopy: [2]bool{false, true}, first: proved, second: b, fix: true, despite: "Y: it stands",
			section: "opus+test, $0.12: 1 findings, 1 fixed, 0 declined, 1 with a failing test\nopus, $0.30: 1 findings, 0 fixed, 1 declined\nrated medium",
			outcomes: []string{
				"pre-push, on 1 PRs it reviewed (#7 to #7): 1 findings, 0 addressed (0%), 1 declined, $0.30 for none addressed\n",
				"pre-push+test, on 1 PRs it reviewed (#7 to #7): 1 findings, 1 addressed (100%), 0 declined, $0.12 per addressed finding, 1 with a failing test\n",
			},
		},
		{
			name: "read-only, then proof", noCopy: [2]bool{true, false}, first: a, second: b, fix: true, despite: "Y: it stands",
			section: "opus+test, $0.30: 1 findings, 0 fixed, 1 declined, 0 with a failing test\nopus, $0.12: 1 findings, 1 fixed, 0 declined\nrated medium",
			outcomes: []string{
				"pre-push, on 1 PRs it reviewed (#7 to #7): 1 findings, 1 addressed (100%), 0 declined, $0.12 per addressed finding\n",
				"pre-push+test, on 1 PRs it reviewed (#7 to #7): 1 findings, 0 addressed (0%), 1 declined, $0.30 for none addressed, 0 with a failing test\n",
			},
		},
		{
			name: "both read one finding", noCopy: [2]bool{false, true}, first: a, second: a, despite: "X: it stands",
			section: "opus+test, $0.12: 1 findings, 0 fixed, 1 declined, 0 with a failing test\nopus, $0.30: 1 findings, 0 fixed, 1 declined\nrated medium",
		},
		{
			name: "the same mode twice is one line", first: a, second: b, fix: true, despite: "Y: it stands",
			section: "opus+test, $0.42: 2 findings, 1 fixed, 1 declined, 0 with a failing test\nrated medium",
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
			args := []string{"ship", "--closes", bead, "--title", "feat: ship gates the push"}
			if got, err := w.sdlc(proofBody, args...); err == nil {
				t.Fatalf("the first read's P2 did not stop the push:\n%s", got)
			}
			if tt.fix {
				w.fixed("a.go")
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
			if tt.outcomes == nil {
				return
			}
			merged, _ := json.Marshal([]map[string]any{{"number": 7, "title": "feat: it", "mergedAt": time.Now().Add(-time.Hour).Format(time.RFC3339), "body": string(body)}})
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
	t.Run("a file from before the modes", func(t *testing.T) {
		w, bead := proofWorld(t, b, true)
		w.write("state/sdlc/review/"+bead+"-gate.answered", `{"Spent":0.12,"Seen":[{"Path":"a.go","Line":10,"Titles":["X"],"Open":true}]}`)
		if got, err := w.sdlc(proofBody, "ship", "--closes", bead, "--title", "feat: ship gates the push", "--despite", "Y: it stands"); err != nil {
			t.Fatalf("the declined finding stopped the push: %v\n%s", err, got)
		}
		const want = "## Pre-push review\n\nopus+test, $0.24: 2 findings, 1 fixed, 1 declined, 0 with a failing test\nrated medium"
		if body, _ := os.ReadFile(w.dir + "/gh/body"); !strings.Contains(string(body), want) {
			t.Errorf("the body:\n%s\nwant %s", body, want)
		}
	})
}

// Ship knows a pre-push finding across reads by its file and nearby line,
// not its title, which a pre-push reviewer rewords: it counts each fixed once
// (sdlc-hqn), and a --despite declines it however it is worded, but not a
// finding in another file (sdlc-uje).
func TestScenarioShipKnowsAFinding(t *testing.T) {
	const a, b = `{"path":"a.go","line":10,"severity":"P2","title":"X","body":"x"}`, `{"path":"b.go","line":10,"severity":"P2","title":"Y","body":"y"}`
	ship := func(w *world, bead string, despite ...string) (string, error) {
		args := []string{"ship", "--closes", bead, "--title", "feat: ship gates the push"}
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
		if got := section(w); !strings.HasPrefix(got, "opus, $0.24: 2 findings, 1 fixed, 1 declined\n") {
			t.Errorf("reads [A], [B]: want 1 fixed, got:\n%s", got)
		}
	})
	t.Run("reads A, A, A fix none", func(t *testing.T) {
		w, bead := gateWorld(t, a)
		for range 2 {
			if got, err := ship(w, bead); err == nil {
				t.Fatalf("A did not stop the push:\n%s", got)
			}
		}
		if got, err := ship(w, bead, "X: it stands"); err != nil {
			t.Fatalf("a declined A stopped the push: %v\n%s", err, got)
		}
		if got := section(w); !strings.HasPrefix(got, "opus, $0.36: 1 findings, 0 fixed, 1 declined\n") {
			t.Errorf("reads [A], [A], [A]: want 0 fixed, got:\n%s", got)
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
		if got := section(w); !strings.HasPrefix(got, "opus, $0.24: 2 findings, 1 fixed, 0 declined\n") {
			t.Errorf("reads [A], [P3 near A]: want A fixed, got:\n%s", got)
		}
	})
	t.Run("a despite declines a reworded finding", func(t *testing.T) {
		w, bead := gateWorld(t, a)
		if got, err := ship(w, bead, "X: it stands"); err != nil {
			t.Fatalf("a declined X stopped the push: %v\n%s", err, got)
		}
		readAnswers(w, 0.12, strings.Replace(a, `"X"`, `"X reworded"`, 1))
		if got, err := ship(w, bead, "X: it stands"); err != nil {
			t.Fatalf("the --despite on X did not decline 'X reworded' at a.go:10: %v\n%s", err, got)
		}
		if got := section(w); !strings.Contains(got, "- declined P2 a.go:10 X reworded: it stands\n") {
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
	open, _ := json.Marshal([]map[string]any{{"number": 9, "body": string(body)}})
	w.write("gh/pr-list-open", string(open))
	readAnswers(w, 0.30, `{"findings":0}`)
	if got, err := w.sdlc("", "ship", "--closes", "none", "--title", "feat: ship gates the push"); err != nil {
		t.Fatalf("got %v\n%s", err, got)
	}
	want := strings.Replace(string(body), "opus, $0.12:", "opus, $0.42:", 1)
	if want == string(body) || !strings.Contains(w.calls(), "pr edit 9 --body "+want) {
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
		args := []string{"ship", "--closes", beadID, "--title", "feat: ship gates the push"}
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

// The cause of #147-#174's missing ratings: the time to write the rating
// ran from before snipe scored, so a slow index left the write too little
// and it failed unsaid. The index here takes 3.5s and the write 2.5s, more
// than the 6s the write had then (sdlc-sow.19).
func TestScenarioShipRatesAfterSlowIndex(t *testing.T) {
	w := newWorld(t)
	w.script("snipe", `[ "$1" = index ] && sleep 3.5
[ "$1" = risk ] && echo '{"results":[{"score":0.3,"degraded":false}]}'
exit 0`)
	w.write("gh/slow", "")
	said, rating := shipRated(t, w, `[{"path":"cmd/x.go","additions":101}]`)
	if strings.Contains(said, "not rated") || !strings.HasPrefix(rating, "medium: snipe scores it 0.30") {
		t.Errorf("a slow index cost the PR its rating: %q\n%s", rating, said)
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
		if c := w.calls(); !strings.Contains(c, "## Pre-push review\n\nopus, $0.24: 1 findings, 0 fixed, 1 declined\nrated medium: snipe scores it 0.30 and it changes 102 lines of code\n- declined P1 cmd/x.go:2 the gate leaks: it is closed by the caller\n") || strings.Contains(c, "gone") {
			t.Errorf("the body lacks the rating, the declined finding and its why, or keeps a dropped one; calls:\n%s", c)
		}
		answer := func(a string) { readAnswers(w, 0.12, a) }
		w.write("gh/pr-list-open", `[{"number":9}]`)
		answer(`{"path":"cmd/y.go","line":40,"severity":"P2","title":"a later leak","body":"found on a later read"}`)
		if got, err := w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship gates the push"); err == nil {
			t.Fatalf("a P2 found on a later read did not stop the push:\n%s", got)
		}
		w.fixed("cmd/y.go")
		answer(`{"findings":0}`)
		if got, err := w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship gates the push"); err != nil || !strings.Contains(w.calls(), "pr edit 9 --body "+shape+"\n## Pre-push review\n\nopus, $0.48: 2 findings, 2 fixed, 0 declined\n") {
			t.Errorf("a review that found none did not ship with 'none found': %v\n%s\ncalls:\n%s", err, got, w.calls())
		}
	})
	t.Run("not run", func(t *testing.T) {
		w, bead := setup(t, "")
		e, _ := json.Marshal(map[string]any{"type": "result", "total_cost_usd": 0.12, "result": "Looks good to me."}) // no verdict either
		w.write("answer", string(e)+"\n")
		got, err := w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship gates the push")
		if err != nil || !pushed(w, bead) || !strings.Contains(got, "not reviewed: claude printed no findings to read") ||
			!strings.Contains(w.calls(), "## Pre-push review\n\nreview did not run: claude printed no findings to read") ||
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
	e, _ := json.Marshal(map[string]any{"type": "result", "duration_ms": 12000, "total_cost_usd": 0.03, "result": `{"path":"cmd/x.go","line":2,"severity":"P2","title":"a wrong sum","body":"x"}`})
	for name, tt := range map[string]struct{ answer, said string }{
		"findings":     {string(e) + "\n", "review: $0.03 "},
		"claude fails": {"", "not reviewed by claude: claude failed (exit status 1)"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			_, bead := w.epic() // no acceptance clause, so the empty diff, rated none, gets no pre-push review
			w.script("snipe", `[ "$1" = risk ] && echo '{"results":[{"score":0.3,"degraded":false}]}'
exit 0`)
			if tt.answer != "" {
				w.write("answer", tt.answer)
			}
			w.write("state/sdlc/benched.tsv", "cubic\t2999-10-23\tmonthly limit\ncodex\t2999-10-20\ncopilot\t2999-10-21\n")
			w.script("claude", noPlugins+`echo "$*" > "$WORLD/argv"
cat > /dev/null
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
			if argv, _ := os.ReadFile(w.dir + "/argv"); !strings.Contains(string(argv), "--model opus") || !strings.Contains(string(posted), `"commit_id":"`+head+`"`) || !strings.Contains(string(posted), "a wrong sum") {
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
	w.write("gh/rating", "medium: snipe scores it 0.30 and it changes 10 lines of code\n")
	w.write("gh/pr-view-7", strings.Replace(pull(7, "Did it.\n\n## Pre-push review\n\nsonnet, $0.24: 0 findings, 0 fixed, 0 declined\n"), `"SUCCESS"}]`, `"SUCCESS"},{"context":"sdlc/review","state":"SUCCESS"}]`, 1))
	if got, err := w.sdlc("", "merge", "7"); err != nil || !strings.Contains(got, "merged #7") {
		t.Fatalf("got %v\n%s", err, got)
	}
	if strings.Contains(w.calls(), "pr comment 7") {
		t.Errorf("merge asked a bot or noted no review; calls:\n%s", w.calls())
	}
}

// merge on a medium PR, with every bot benched, waits for the Claude review
// until it is on the PR, then for each of its findings as for any bot's; the
// builder's reply, from dk's login like the finding, answers it.
func TestScenarioMergeWaitsForClaude(t *testing.T) {
	const medium = `{"number":7,"title":"feat: x","headRefName":"feat","statusCheckRollup":[{"status":"COMPLETED","conclusion":"SUCCESS"},{"context":"sdlc/review","state":"SUCCESS"}],"files":[{"path":"cmd/x.go","additions":10}],"body":""%s}`
	const thread = `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"path":"cmd/x.go","comments":{"nodes":[%s]},"opener":{"nodes":[{"body":"Review: claude/sonnet · P2 · a wrong sum\n\nx"}]}}]}}}}}`
	w := newWorld(t)
	w.epic()
	w.branch()
	w.git("push", "-q", "origin", "feat:main")
	w.write("state/sdlc/benched.tsv", "cubic\t2999-10-23\tmonthly limit\ncodex\t2999-10-20\ncopilot\t2999-10-21\n")
	w.write("gh/rating", "medium: snipe scores it 0.30 and it changes 10 lines of code\n")
	w.write("gh/pr-view-7", fmt.Sprintf(medium, ""))
	if got, err := w.sdlc("", "merge", "7"); err == nil || !strings.Contains(got, "post the Claude review on #7: sdlc review --pr 7") {
		t.Fatalf("merged with no Claude review, or the refusal is wrong: %v\n%s", err, got)
	}
	w.write("gh/pr-view-7", fmt.Sprintf(medium, `,"reviews":[{"author":{"login":"dkoosis"},"body":"Review: claude/sonnet\n\n1 findings, each on its line"}]`))
	w.write("gh/threads", fmt.Sprintf(thread, `{"author":{"login":"dkoosis"}}`))
	if got, err := w.sdlc("", "merge", "7"); err == nil || !strings.Contains(got, "the finding on cmd/x.go by dkoosis has no reply") {
		t.Fatalf("merged with claude's finding unanswered, or the refusal is wrong: %v\n%s", err, got)
	}
	w.write("gh/threads", fmt.Sprintf(thread, `{"author":{"login":"dkoosis"}},{"author":{"login":"dkoosis"}}`))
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
	w.write("gh/rating", "medium: snipe scores it 0.30 and it changes 10 lines of code\n")
	w.write("gh/pr-list-open", "["+reviewed+"]")
	w.write("gh/pr-view-7", reviewed)
	w.write("gh/threads", `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"path":"cmd/x.go","comments":{"nodes":[{"author":{"login":"cubic-dev-ai"}}]},"opener":{"nodes":[{"body":"a wrong sum"}]}}]}}}}}`)
	const reason = "the finding on cmd/x.go by cubic-dev-ai has no reply and is not resolved"
	got, err := w.sdlc("")
	must(t, err)
	if !strings.Contains(got, "▶ Next (test): answer the findings on #7") || !strings.Contains(got, reason) {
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
		if !strings.Contains(got, "▶ Next (ship): merge #7") || time.Since(start) > 10*time.Second {
			t.Errorf("with %s, want merge #7 as without threads, inside the wait; took %s, got\n%s", f, time.Since(start), got)
		}
		must(t, os.Remove(w.dir+"/"+f))
	}
}

func TestScenarioSweep(t *testing.T) {
	t.Run("merges and builds", sweepMergesAndBuilds)
	// a builder's limit is its bead's estimate, and a bead whose estimate is
	// more than -t leaves is skipped, with a line, for the next (sdlc-rypz.10)
	for name, tt := range map[string]struct {
		estimate string
		args     []string
		want     string
	}{
		"no estimate keeps 30 minutes":  {"", nil, "Build it: building, limit 30m0s\n"},
		"an estimate is the limit":      {"60", nil, "Build it: building, limit 1h0m0s\n"},
		"a short estimate":              {"10", nil, "Build it: building, limit 10m0s\n"},
		"an estimate replaces minutes":  {"60", []string{"--minutes", "0.01"}, "Build it: building, limit 1h0m0s\n"},
		"an estimate within -t":         {"60", []string{"-t", "61m"}, "Build it: building, limit 1h0m0s\n"},
		"an estimate over what -t left": {"60", []string{"-t", "1h"}, "Build it: skipped, its estimate 1h0m0s is more than the 59m"},
		"an estimate over all of -t":    {"180", nil, "Build it: skipped, its estimate 3h0m0s is more than the 1h59m"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			epic, bead := w.epic()
			if tt.estimate != "" {
				w.bd("update", bead, "--estimate", tt.estimate)
			}
			w.bd("create", "Build more", "--parent", epic, "--silent")
			// it outlasts --minutes 0.01, so that row shows the estimate governs the run
			w.script("claude", noPlugins+"cat > /dev/null\nsleep 1\n")
			got, err := w.sdlc("", append([]string{"sweep"}, tt.args...)...)
			if err != nil || !strings.Contains(got, bead+" "+tt.want) || strings.Contains(got, bead+" Build it: opus: "+atLimit) {
				t.Fatalf("got %v, want %q in:\n%s", err, tt.want, got)
			}
			// a skipped bead stays free and the sweep goes on to the next
			if !strings.Contains(tt.want, "skipped") {
				return
			}
			if show := w.bd("show", bead, "--json"); !strings.Contains(show, `"status": "open"`) || !strings.Contains(got, "Build more: building, limit ") {
				t.Errorf("the skipped bead was claimed, or the next not built:\n%s\n%s", show, got)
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
	// as its review, so the sweep asks no one (R35)
	w.write("gh/rating", "medium: snipe scores it 0.30 and it changes 10 lines of code\n")
	w.write("gh/pr-view-5", strings.Replace(pull(5, "Did it.\n\n## Pre-push review\n\nsonnet, $0.24: 0 findings, 0 fixed, 0 declined\n"), `"SUCCESS"}]`, `"SUCCESS"},{"context":"sdlc/review","state":"SUCCESS"}]`, 1))
	w.write("gh/pr-list-built", `[{"number":8,"headRefName":"`+bead+`-it"}]`)
	w.write("gh/pr-view-8", pull(8, ""))
	w.script("claude", `case "$*" in plugin*--json) echo '[{"id":"sdlc@sdlc","enabled":true},{"id":"boot@cc-plugins","enabled":true},{"id":"off@x","enabled":false}]'; exit;; plugin*) exit;; esac
`+"echo \"$*\" > \"$WORLD/argv\"\necho \"$SDLC_HEADLESS\" > \"$WORLD/headless\"\necho \"$CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS\" > \"$WORLD/bgwait\"\ncat > \"$WORLD/prompt\"\ngit switch -q -c "+bead+"-it\ngit commit -q --allow-empty -m built\ncp \"$WORLD/gh/pr-list-built\" \"$WORLD/gh/pr-list-open\"\n")
	got, err := w.sdlc("", "sweep", "--builder", "haiku", "--dollars", "1.5")
	if want := "#5 feat: x: merged\n" + bead + " Build it: building, limit 30m0s\n" + bead + " Build it: haiku: shipped as #8\n#8 feat: x: merged\nno bead left to build"; err != nil || got != want {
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
	if a, _ := os.ReadFile(w.dir + "/argv"); !strings.Contains(string(a), "--model haiku --max-budget-usd 1.5") {
		t.Errorf("the builder was not run as haiku with the sweep's dollar limit: %s", a)
	}
	// a headless builder starts with sdlc's plugins only, no MCP servers,
	// and no banner
	if a, _ := os.ReadFile(w.dir + "/argv"); !strings.Contains(string(a), `--strict-mcp-config --settings {"enabledPlugins":{"boot@cc-plugins":false}}`) {
		t.Errorf("the builder was not started without the plugins it does not use: %s", a)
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
	w.write("gh/pr-view-8", pull(8, ""))
	merges := func() int { return strings.Count(w.calls(), "pr merge 8") }
	sweep := func(want string, merged int) {
		t.Helper()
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
	want := epic + " Ship it: checking\n" + epic + " Ship it: opus: gaps filed: " + g + "\n" + g + " Fill the gap: building, limit 30m0s\n"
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
	if !strings.HasSuffix(got, "no bead built: main is red: check.yml's job test failed on main") {
		t.Fatalf("got\n%s", got)
	}
	if _, err := os.Stat(w.dir + "/built"); err == nil {
		t.Error("the sweep built a bead while main is red")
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
	if !strings.HasSuffix(got, "build stopped: GitHub unavailable: net/http: TLS handshake timeout") || strings.Contains(got, "no bead left") {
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
	if a, _ := os.ReadFile(w.dir + "/argv"); !strings.Contains(string(a), "--model haiku --max-budget-usd 5") {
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
	w.script("snipe", `[ "$1" = risk ] && echo '{"results":[{"score":0.5,"degraded":false}]}'
exit 0`)
	w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
	w.write("gh/pr-view-5", pullHigh(5, ""))
	got, err := w.sdlc("", "sweep", "-t", "0")
	if err != nil || !strings.HasPrefix(got+"\n", "#5 feat: x: asked copilot: it changes Makefile, which only dk reviews; snipe scores it 0.50 and it changes 11 lines of code\n") {
		t.Fatalf("got %v\n%s", err, got)
	}
	if c := w.calls(); strings.Count(c, "pr edit 5 --add-reviewer @copilot") != 1 || strings.Contains(c, "pr comment") || strings.Contains(c, "pr merge") {
		t.Errorf("the sweep did not ask copilot once as a reviewer; calls:\n%s", c)
	}
}

// A silent Copilot is benched like the other bots: PR #5, Copilot's turn,
// requested three hours ago with no review, gets the turn of the bots left
// asked by the sweep, and the banner names the bench; the ask's time is
// the timeline's review request (sdlc-sow.15, sdlc-sow.31).
func TestScenarioSweepPassesOverSilentCopilot(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	w.script("snipe", `[ "$1" = risk ] && echo '{"results":[{"score":0.5,"degraded":false}]}'
exit 0`)
	p := strings.TrimSuffix(pullHigh(5, ""), "}") + `,"reviewRequests":[{"login":"` + copilot.login + `"}]}`
	w.write("gh/pr-list-open", "["+p+"]")
	w.write("gh/pr-view-5", p)
	w.write("gh/requested", time.Now().Add(-3*time.Hour).UTC().Format(time.RFC3339)+"\n")
	got, err := w.sdlc("", "sweep", "-t", "0")
	if err != nil || !strings.HasPrefix(got, "#5 feat: x: copilot benched until ") || !strings.Contains(got, "; asked codex: ") {
		t.Fatalf("got %v\n%s", err, got)
	}
	if c := w.calls(); !strings.Contains(c, "pr comment 5 --body "+codex.ask) || strings.Contains(c, "--add-reviewer") {
		t.Errorf("the sweep did not ask codex, or asked copilot again; calls:\n%s", c)
	}
	if got, _ := w.sdlc(""); !strings.Contains(got, "(has not reviewed #5 since it was asked on ") {
		t.Errorf("the banner does not name copilot's bench:\n%s", got)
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
	for _, call := range []string{"pr update-branch 5", "pr checks 5 --watch", "pr merge 5", "pr update-branch 6", "pr checks 6 --watch", "pr merge 6"} {
		if !strings.Contains(c, call) {
			t.Errorf("gh was not asked %q; calls:\n%s", call, c)
		}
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

// A sweep benches a silent bot: PR #3, cubic's turn, whose bot was asked
// three hours ago with no review, gets the turn of the bots left, copilot,
// asked, and cubic is benched to the day after the ask; one asked an hour
// ago is waited on (sdlc-sow.4, sdlc-sow.31).
func TestScenarioSweepPassesOverSilentBot(t *testing.T) {
	for name, tt := range map[string]struct {
		ago  time.Duration
		want string
	}{
		"asked 3h ago": {3 * time.Hour, "#3 feat: x: cubic benched until "},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.epic()
			w.branch()
			w.write("gh/pr-list-open", `[{"number":3,"isDraft":false}]`)
			w.write("gh/rating", "high: snipe scores it 0.50 and it changes 60 lines of code")
			ask := fmt.Sprintf(`,"headRefOid":"abc","comments":[{"author":{"login":"dkoosis"},"body":%q,"createdAt":%q}]}`, cubic.ask, time.Now().Add(-tt.ago).UTC().Format(time.RFC3339))
			p := strings.Replace(pull(3, ""), green, green[:len(green)-1]+`,{"context":"sdlc/review","state":"SUCCESS"}]`, 1)
			w.write("gh/pr-view-3", strings.TrimSuffix(p, "}")+ask)
			got, err := w.sdlc("", "sweep", "-t", "0")
			if err != nil || !strings.HasPrefix(got, tt.want) {
				t.Fatalf("got %v\n%s\nwant %q", err, got, tt.want)
			}
			if asked := strings.Contains(w.calls(), "pr edit 3 --add-reviewer @copilot"); asked != (tt.ago > overdue) {
				t.Errorf("copilot asked: %v; calls:\n%s", asked, w.calls())
			}
			if data, _ := os.ReadFile(w.dir + "/state/sdlc/benched.tsv"); strings.HasPrefix(string(data), "cubic\t") != (tt.ago > overdue) {
				t.Errorf("cubic benched: %q", data)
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
	w.write("state/sdlc/benched.tsv", "cubic\t2999-10-23\tmonthly limit\ncodex\t2999-10-20\ncopilot\t2999-10-21\n")
	w.write("gh/pr-list-open", `[{"number":6,"isDraft":false}]`)
	w.write("gh/rating", "medium: snipe scores it 0.30 and it changes 60 lines of code")
	p := strings.Replace(pull(6, ""), green, green[:len(green)-1]+`,{"context":"sdlc/review","state":"SUCCESS"}]`, 1)
	w.write("gh/pr-view-6", strings.TrimSuffix(p, "}")+`,"headRefOid":"`+head+`"}`)
	e, _ := json.Marshal(map[string]any{"type": "result", "duration_ms": 12000, "total_cost_usd": 0.03, "result": `{"findings":0}`})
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
	// The banner's step does the same by hand.
	if got, err := w.sdlc("", "review", "--pr", "6"); err != nil || !strings.Contains(got, "posted on #6") {
		t.Errorf("sdlc review --pr: got %v\n%s", err, got)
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
	w.write("gh/rating", "high: snipe scores it 0.50 and it changes 60 lines of code")
	at := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	notice := "cubic can't start this review because your workspace has reached its monthly review limit.\n\nReviews resume on 23 October 2999."
	comments := fmt.Sprintf(`,"headRefOid":"abc","comments":[{"author":{"login":"dkoosis"},"body":%q,"createdAt":%q},{"author":{"login":"cubic-dev-ai"},"body":%q,"createdAt":%q}]}`, cubic.ask, at, notice, at)
	p := strings.Replace(pull(6, ""), green, green[:len(green)-1]+`,{"context":"sdlc/review","state":"SUCCESS"}]`, 1)
	w.write("gh/pr-view-6", strings.TrimSuffix(p, "}")+comments)
	got, err := w.sdlc("", "sweep", "-t", "0")
	if want := "#6 feat: x: cubic benched until 2999-10-23; asked codex: "; err != nil || !strings.HasPrefix(got, want) {
		t.Fatalf("got %v\n%s\nwant %q", err, got, want)
	}
	if data, _ := os.ReadFile(w.dir + "/state/sdlc/benched.tsv"); string(data) != "cubic\t2999-10-23\tcubic can't start this review because your workspace has reached its monthly review limit.\tlimit\n" {
		t.Errorf("bench file: %q", data)
	}
	if c := w.calls(); !strings.Contains(c, "pr comment 6 --body "+codex.ask) {
		t.Errorf("codex was not asked; calls:\n%s", c)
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

// A sweep stopped by SIGTERM while its builder has left changes stops on
// them, kept on the builder's branch in its worktree: a cancelled git
// status is not read as a clean tree (sdlc-8okz.4).
func TestScenarioSweepStopsOnChangesAfterCancel(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	w.script("claude", noPlugins+"cat > /dev/null\ngit switch -q -c "+bead+"-it\necho '// unsaved' >> main.go\nkill -TERM $PPID; sleep 10\n")
	got, _ := w.sdlc("", "sweep") // a stopped sweep ends in error
	if !strings.Contains(got, "stopped: the builder left uncommitted changes") {
		t.Errorf("the sweep did not stop on the builder's changes:\n%s", got)
	}
	if b := w.must(w.work+"/.claude/worktrees/"+bead+"-build-it", "git", "branch", "--show-current"); b != bead+"-it" {
		t.Errorf("the builder's worktree is on %q, want the builder's branch", b)
	}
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
	want := bead + " Build it: building, limit 30m0s\n" + bead + " Build it: opus: shipped as #8\n#8 feat: x: answering its review\n#8 feat: x: merged\nno bead left to build"
	if err != nil || got != want {
		t.Fatalf("got %v\n%s\nwant\n%s", err, got, want)
	}
	if on, _ := os.ReadFile(w.dir + "/fixed-on"); string(on) != bead+"-it\n" {
		t.Errorf("the finding was not answered on #8's branch: %q", on)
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
// round does not merge its PR on its word. The PR stays open for a later one.
func TestScenarioSweepShippedThenHung(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	w.write("gh/pr-list-built", `[{"number":8,"headRefName":"`+bead+`-it"}]`)
	w.write("gh/pr-view-8", pull(8, ""))
	w.script("claude", noPlugins+"git switch -q -c "+bead+"-it\ngit commit -q --allow-empty -m built\ncp \"$WORLD/gh/pr-list-built\" \"$WORLD/gh/pr-list-open\"\ngit commit -q --allow-empty -m 'not pushed'\nexec sleep 1000")
	got, err := w.sdlc("", "sweep", "--minutes", "0.01")
	if err != nil || !strings.Contains(got, "stopped at the time limit") || strings.Contains(got, "shipped as #8") {
		t.Errorf("got %v\n%s", err, got)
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
			Bead, Outcome string
			Cost          float64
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
	for _, want := range []string{bead + " Build it: building, limit 30m0s", "  Reading the bead.", "  Running the tests."} {
		if got := <-lines; got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	if log, _ := os.ReadFile(w.dir + "/state/sdlc/sweep/" + bead + ".log"); !strings.Contains(string(log), "Running the tests.") {
		t.Errorf("the log does not hold the builder's events while it runs: %q", log)
	}
	w.write("seen", "")
	if got := <-lines; !strings.HasPrefix(got, bead+" Build it: opus: no PR opened") || !strings.HasSuffix(got, " (1m1s, $1.50)") {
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
	if err != nil || !strings.HasPrefix(got, "wrap, since 2026-01-02T03:04:05Z\nbd lint: no open beads\n") || !strings.Contains(got, "added.go: Added") {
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
	w.env = append(base, "CODEX_THREAD_ID="+id)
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
	w.env = append(base, "CODEX_THREAD_ID="+id, "CLAUDE_CODE_SESSION_ID=s1")
	if got, err := w.sdlc("", "wrap"); err == nil || !strings.Contains(got, `found none for session "`+id+`" in `+w.dir+"/.codex/sessions") || strings.Contains(got, "wrap, since") {
		t.Fatalf("no Codex transcript: got %v\n%s", err, got)
	}

	// Its file holds no session_meta with its id and a time, or cannot be read.
	w.env = append(base, "CODEX_THREAD_ID="+id)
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
	w.env = append(base, "CODEX_THREAD_ID="+id, "CLAUDE_CODE_SESSION_ID=s1")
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
	step := "step: if no line in sdlc's skills/review/references/findings.md names each bug's kind, add one: the bug's kind, and the shape of code it hid in, under its heading; edit it in a new worktree of sdlc off origin/main, not sdlc's own checkout"
	got, err := w.sdlc("", "wrap")
	if err != nil || !strings.Contains(got, "review escapes since the last wrap:\n  "+one) || strings.Contains(got, two) || !strings.Contains(got, step) {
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

// wrap gives the session's bead titles one cold read, on fable with no
// tools: a first reader told only title.md's rules and each title's id and
// epic, and a second that compares each reading with its bead's description.
// It prints each title whose reading misses, with the reason, and each style
// note as advice. When claude fails, wrap prints the same gate, one line
// saying the cold read did not run, and still exits 0.
func TestScenarioWrapColdRead(t *testing.T) {
	w := newWorld(t)
	w.env = append(w.env, "CLAUDE_CODE_SESSION_ID=s1")
	w.write(strings.TrimPrefix(transcripts(w.dir, w.work), w.dir+"/")+"/s1.jsonl", `{"type":"user","timestamp":"2026-01-02T03:04:05.000Z"}`+"\n")
	epic, plain := w.epic()
	seat := w.bd("create", "car seat inflates a bag when the car stops fast", "--parent", epic, "--silent", "--description", "The whole car keeps its driver alive in a crash.")
	reading, _ := json.Marshal("```json\n" + `[{"id":"` + seat + `","reads_as":"a seat","unclear":"","notes":"rule 3: cut fast"},` +
		`{"id":"` + epic + `","reads_as":"ships it","unclear":"","notes":""}]` + "\n```")
	verdict, _ := json.Marshal(`[{"id":"` + seat + `","verdict":"misleads","reason":"names the seat, a part, for the car"},{"id":"` + epic + `","verdict":"ok"}]`)
	w.script("claude", noPlugins+`echo "$*" > "$WORLD/argv"; p=$(cat); case "$p" in
*"You read titles cold"*) printf %s "$p" > "$WORLD/prompt"; printf '%s\n' '{"type":"result","result":`+string(reading)+`}';;
*) printf %s "$p" > "$WORLD/verdict-prompt"; printf '%s\n' '{"type":"result","result":`+string(verdict)+`}';;
esac`)
	got, err := w.sdlc("", "wrap")
	flagged := "titles the cold read flags:\n  " + seat + " car seat inflates a bag when the car stops fast: names the seat, a part, for the car\n" +
		"style notes on titles:\n  " + seat + ": rule 3: cut fast\n" +
		"titles the cold read did not answer on:\n  " + plain + " Build it"
	if err != nil || !strings.HasSuffix(got, flagged) {
		t.Fatalf("got %v\n%s\nwant it to end %q", err, got, flagged)
	}
	if a, _ := os.ReadFile(w.dir + "/argv"); !strings.Contains(string(a), "--model fable --max-budget-usd 1 --tools") || !strings.Contains(string(a), "--strict-mcp-config") {
		t.Errorf("argv: %s", a)
	}
	if p, _ := os.ReadFile(w.dir + "/prompt"); !strings.Contains(string(p), seat+" | epic: Ship it | title: car seat inflates") || !strings.Contains(string(p), "## Orwell's rules") || strings.Contains(string(p), "keeps its driver alive") {
		t.Errorf("first prompt: %s", p)
	}
	if p, _ := os.ReadFile(w.dir + "/verdict-prompt"); !strings.Contains(string(p), "goal: The whole car keeps its driver alive in a crash.") || strings.Contains(string(p), "car seat inflates") {
		t.Errorf("second prompt: %s", p)
	}
	w.script("claude", noPlugins+"exit 1")
	failed, err := w.sdlc("", "wrap")
	if want := strings.TrimSuffix(got, flagged) + "cold read did not run: claude: exit status 1"; err != nil || failed != want {
		t.Errorf("claude fails: got %v\n%s\nwant\n%s", err, failed, want)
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
	w.git("worktree", "add", "-q", w.dir+"/peer", "-b", "peer", "main")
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

// setPath sets the PATH the world's programs run with.
func (w *world) setPath(p string) {
	for i, e := range w.env {
		if strings.HasPrefix(e, "PATH=") {
			w.env[i] = "PATH=" + p
		}
	}
}

// withoutLoto puts a PATH on the world that has every tool the real PATH has
// except loto.
func (w *world) withoutLoto() {
	bin := w.dir + "/nobin"
	must(w.t, os.MkdirAll(bin, 0o755))
	for _, d := range filepath.SplitList(os.Getenv("PATH")) {
		ents, _ := os.ReadDir(d)
		for _, e := range ents {
			if e.Name() != "loto" {
				_ = os.Symlink(filepath.Join(d, e.Name()), filepath.Join(bin, e.Name()))
			}
		}
	}
	must(w.t, os.Remove(w.dir+"/bin/loto"))
	w.setPath(w.dir + "/bin:" + bin)
}

// wrap --tidy-only keeps every worktree, and says why, when loto is missing
// or loto check --worktree errors; with loto answering it removes a clean
// pushed worktree.
func TestScenarioWrapTidyKeepsWorktreesWithoutLoto(t *testing.T) {
	w := newWorld(t)
	w.git("worktree", "add", "-q", w.dir+"/peer", "-b", "peer", "main")
	w.git("push", "-q", "origin", "peer")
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

	w.withoutLoto()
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
	w.git("worktree", "add", "-q", w.dir+"/free", "-b", "free", "main")
	w.git("worktree", "add", "-q", w.dir+"/agent", "-b", "worktree-agent-a1", "main")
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

// inflight lists every open epic under the projects folder, every inquiry
// and every unticked pin in the vault, each with its next skill, and counts
// the inquiry folders with no kind; it reads them again on every run.
func TestScenarioInflight(t *testing.T) {
	w := newWorld(t)
	epic := w.bd("create", "Ship it", "-t", "epic", "--silent")
	w.write("vault/a/inquiries/feeds/index.md", "---\nkind: reference/inquiry\nstatus: exploring\nlast_distilled: \"2026-10-08\"\n---\n# Feeds\n")
	w.write("vault/a/inquiries/loose/index.md", "---\nname: loose\n---\n")
	w.write("vault/a/inquiries/bare/notes.md", "no index\n")
	w.write("vault/.trash/old.md", "---\nkind: reference/inquiry\nstatus: exploring\n---\n")
	w.write("vault/reference/pin/p.md", "---\nkind: 'reference/pin'\n---\n\n- [ ] Label beads by model\n")
	w.write("vault/reference/pin/done.md", "---\nkind: reference/pin\n---\n\n- [x] Done already\n")
	inflight := func() string {
		t.Helper()
		got, err := w.sdlc("", "inflight", "--projects", w.dir)
		if err != nil {
			t.Fatalf("%v\n%s", err, got)
		}
		return got
	}
	got := inflight()
	for _, want := range []string{
		"work  " + epic + "  Ship it → /sdlc:charter",
		"a/inquiries/feeds/index.md  exploring, distilled 2026-10-08 → /mnemd:inquiry distill",
		"Label beads by model  reference/pin/p.md → /mnemd:pin",
		"2 folders under inquiries/ have no kind",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in:\n%s", want, got)
		}
	}
	for _, not := range []string{".trash", "Done already"} {
		if strings.Contains(got, not) {
			t.Errorf("%q in:\n%s", not, got)
		}
	}
	w.bd("update", epic, "--description", "Charter: nug abc123")
	if got := inflight(); !strings.Contains(got, epic+"  Ship it → /sdlc:charter") {
		t.Errorf("a Charter: line with no metadata is no charter:\n%s", got)
	}
	w.bd("update", epic, "--description", "## Goal", "--set-metadata", "charter=abc123")
	w.write("vault/reference/pin/p.md", "---\nkind: reference/pin\n---\n\n- [x] Label beads by model\n")
	got = inflight()
	if !strings.Contains(got, epic+"  Ship it → /sdlc:task") || strings.Contains(got, "Label beads") {
		t.Errorf("a second run does not show the change:\n%s", got)
	}
}

// token is the faked codex access token, which nothing may print or write.
const token = "tok-SECRET-123"

// codexAuth writes the world's ~/.codex/auth.json with token.
func (w *world) codexAuth() {
	w.write(".codex/auth.json", `{"tokens":{"access_token":"`+token+`","account_id":"acct-1"}}`)
}

// noToken fails t if the output or any file sdlc writes or logs holds token.
func (w *world) noToken(out string) {
	w.t.Helper()
	for _, f := range []string{"state/sdlc/benched.tsv", "state/sdlc/quota.tsv", "gh.log", "curl.log"} {
		if b, _ := os.ReadFile(w.dir + "/" + f); strings.Contains(string(b), token) {
			w.t.Errorf("%s holds the token:\n%s", f, b)
		}
	}
	if strings.Contains(out, token) {
		w.t.Errorf("the output holds the token:\n%s", out)
	}
}

// cubicFakes are the world's files for a cubic that answers with dk's key
// and whose get_subscription gives sub as its structuredContent.
func cubicFakes(sub string) map[string]string {
	return map[string]string{
		"keyring":         "cbk_" + token,
		"curl/cubic-init": "HTTP/2 200\r\nmcp-session-id: s-1\r\n\r\nevent: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{}}\n",
		"curl/cubic-ack":  "HTTP/2 202\r\n\r\n",
		"curl/cubic":      "HTTP/2 200\r\ncontent-type: text/event-stream\r\n\r\nevent: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":2,\"result\":{\"structuredContent\":" + sub + "}}\n",
	}
}

// A vendor that says a bot is out of quota benches it before it is asked:
// cubic past its review lines until its reset; the PR goes to the next bot
// in turn (sdlc-sow.5). TestCopilotQuota and TestCodexQuota hold the others.
func TestScenarioSweepBenchesOnQuota(t *testing.T) {
	for name, tt := range map[string]struct {
		pr          int
		fakes       map[string]string
		want, bench string
	}{
		"cubic": {3, cubicFakes(`{"plan":"team","status":"active","reviewUsage":{"used":41352,"limit":40000,"resetsAt":"2999-10-23T00:00:00Z"},"flexCapacity":{"enabled":false,"hasFailedPayment":false}}`),
			"#3 feat: x: asked copilot: ", "cubic\t" + time.Date(2999, 10, 23, 0, 0, 0, 0, time.UTC).Local().Add(24*time.Hour-time.Nanosecond).Format(time.DateOnly) + "\tteam plan: 41352 of 40000 review lines used until " + time.Date(2999, 10, 23, 0, 0, 0, 0, time.UTC).Local().Format(time.RFC3339) + "\tquota\n"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.epic()
			w.branch()
			w.codexAuth()
			for f, reply := range tt.fakes {
				w.write(f, reply)
			}
			w.write("gh/rating", "high: snipe scores it 0.50 and it changes 60 lines of code")
			w.write("gh/pr-list-open", fmt.Sprintf(`[{"number":%d,"isDraft":false}]`, tt.pr))
			p := strings.Replace(pull(tt.pr, ""), green, green[:len(green)-1]+`,{"context":"sdlc/review","state":"SUCCESS"}]`, 1)
			w.write(fmt.Sprintf("gh/pr-view-%d", tt.pr), p)
			got, err := w.sdlc("", "sweep", "-t", "0")
			if err != nil || !strings.HasPrefix(got, tt.want) {
				t.Fatalf("got %v\n%s\nwant %q", err, got, tt.want)
			}
			if data, _ := os.ReadFile(w.dir + "/state/sdlc/benched.tsv"); string(data) != tt.bench {
				t.Errorf("bench file: %q, want %q", data, tt.bench)
			}
			w.cubicCalls()
			w.noToken(got)
			banner, _ := w.sdlc("")
			w.noToken(banner)
		})
	}
}

// A vendor read that fails records unknown, with why, benches no one, and
// the bot is asked all the same; the token is never printed or written.
// TestCopilotQuota holds a read that hangs or gives JSON without its fields.
func TestScenarioSweepAsksWhenQuotaUnknown(t *testing.T) {
	for name, tt := range map[string]struct {
		copilot, why string
	}{
		"error": {"", "HTTP 500"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.epic()
			w.branch()
			w.codexAuth()
			switch tt.copilot {
			case "":
			default:
				w.write("gh/copilot", tt.copilot)
			}
			w.script("snipe", `[ "$1" = risk ] && echo '{"results":[{"score":0.5,"degraded":false}]}'
exit 0`)
			w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
			w.write("gh/pr-view-5", pullHigh(5, ""))
			got, err := w.sdlc("", "sweep", "-t", "0")
			if err != nil || !strings.HasPrefix(got, "#5 feat: x: asked copilot: ") {
				t.Fatalf("got %v\n%s", err, got)
			}
			data, _ := os.ReadFile(w.dir + "/state/sdlc/quota.tsv")
			lines := strings.Split(string(data), "\n")
			if len(lines) != 6 || !strings.HasPrefix(lines[1], "codex\tunknown\t\tcurl ") || !strings.HasPrefix(lines[2], "copilot\tunknown\t\t") || !strings.Contains(lines[2], tt.why) || !strings.HasPrefix(lines[3], "agy\tusable\t\t") || !strings.HasPrefix(lines[4], "claude\tunknown\t\t") {
				t.Errorf("quota file:\n%s", data)
			}
			if _, err := os.Stat(w.dir + "/state/sdlc/benched.tsv"); err == nil {
				t.Error("an unknown quota benched a bot")
			}
			w.noToken(got)
		})
	}
}

// cubic's check sends no tool but get_subscription, after initialize, with
// the session cubic gave it: the same key can call tools that spend money.
func (w *world) cubicCalls() {
	w.t.Helper()
	b, _ := os.ReadFile(w.dir + "/curl.log")
	for line := range strings.Lines(string(b)) {
		if !strings.Contains(line, "cubic.dev") {
			continue
		}
		_, body, _ := strings.Cut(line, "--data ")
		var call struct {
			Method string `json:"method"`
			Params struct {
				Name string `json:"name"`
			} `json:"params"`
		}
		body = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(body), "https://www.cubic.dev/api/mcp"))
		if err := json.Unmarshal([]byte(body), &call); err != nil {
			w.t.Errorf("cubic was sent %q: %v", line, err)
			continue
		}
		switch call.Method + " " + call.Params.Name {
		case "initialize ", "notifications/initialized ", "tools/call list_organizations", "tools/call get_subscription":
		default:
			w.t.Errorf("cubic was sent %s %s", call.Method, call.Params.Name)
		}
	}
}

// With a dead key, cubic's read records unknown with what to do, and cubic
// is asked all the same (sdlc-sow.10); TestCubicNoKey holds the others.
func TestScenarioSweepAsksCubicWhenItsKeyFails(t *testing.T) {
	for name, tt := range map[string]struct {
		fakes map[string]string
		why   string
	}{
		"dead key": {map[string]string{"keyring": "cbk_" + token}, "the key is dead: make a new one at cubic.dev"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.epic()
			w.branch()
			for f, reply := range tt.fakes {
				w.write(f, reply)
			}
			w.write("gh/rating", "high: snipe scores it 0.50 and it changes 60 lines of code")
			w.write("gh/pr-list-open", `[{"number":3,"isDraft":false}]`)
			w.write("gh/pr-view-3", strings.Replace(pull(3, ""), green, green[:len(green)-1]+`,{"context":"sdlc/review","state":"SUCCESS"}]`, 1))
			got, err := w.sdlc("", "sweep", "-t", "0")
			if err != nil || !strings.HasPrefix(got, "#3 feat: x: asked cubic: ") {
				t.Fatalf("got %v\n%s", err, got)
			}
			data, _ := os.ReadFile(w.dir + "/state/sdlc/quota.tsv")
			if !strings.HasPrefix(string(data), "cubic\tunknown\t\t"+tt.why) {
				t.Errorf("quota file:\n%s", data)
			}
			w.cubicCalls()
			w.noToken(got)
		})
	}
}

// The banner reads no vendor: with every vendor hanging it asks neither.
// The fakes log a call before they hang, so the logs prove it; the time
// would not, as bd alone can take most of the source deadline on CI.
func TestScenarioBannerReadsNoVendor(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.codexAuth()
	w.write("hang", "")
	got, err := w.sdlc("")
	if err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	if _, err := os.Stat(w.dir + "/curl.log"); err == nil || strings.Contains(w.calls(), "copilot_internal") {
		t.Errorf("the banner asked a vendor; gh calls:\n%s", w.calls())
	}
	w.noToken(got)
}

// The banner says once that cubic is newly benched, with its resume date
// and what to do, and not on the next session start; an agent's lookup
// shows it but leaves it unseen (sdlc-8okz.8). With no bot benched and
// every check usable it says nothing of bots (sdlc-sow.6).
func TestScenarioBannerBotOnce(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.write("state/sdlc/quota.tsv", "codex\tusable\t\tplus plan, under its limit\t2999-01-01T00:00:00Z\ncopilot\tusable\t\tindividual plan, 300 premium requests left\t2999-01-01T00:00:00Z\n")
	quiet, err := w.sdlc("")
	if err != nil || strings.Contains(quiet, "cubic") || strings.Contains(quiet, "codex") || strings.Contains(quiet, "copilot") {
		t.Errorf("every bot usable: %v\n%s", err, quiet)
	}
	w.write("state/sdlc/benched.tsv", "cubic\t2999-10-23\tmonthly limit\n")
	want := "cubic benched until 2999-10-23 (monthly limit): it resumes then, or sooner with flex capacity or credits on its plan at https://www.cubic.dev/settings/billing"
	// an agent's lookup shows the note and leaves it for dk's session start
	seen := w.dir + "/state/sdlc/seen.tsv"
	if lookup, err := w.sdlc(""); err != nil || !strings.Contains(lookup, want) {
		t.Errorf("a lookup: %v\n%s\nwant %q", err, lookup, want)
	}
	if b, err := os.ReadFile(seen); !os.IsNotExist(err) {
		t.Errorf("a lookup marked a note seen: %q", b)
	}
	first, err := w.start()
	if err != nil || len(regexp.MustCompile(`(?m)^.*cubic.*$`).FindAllString(first, -1)) != 1 || !strings.Contains(first, want) {
		t.Errorf("newly benched: %v\n%s\nwant one line %q", err, first, want)
	}
	if b, _ := os.ReadFile(seen); !strings.Contains(string(b), "cubic\tmonthly limit\tlimit\n") {
		t.Errorf("session start did not mark the note seen: %q", b)
	}
	if again, err := w.start(); err != nil || strings.Contains(again, "cubic") {
		t.Errorf("the same bench again: %v\n%s", err, again)
	}
	// a silent bench passes the PR to the next bot in turn; pi is not in the
	// rotation, and stands in only when every bot and Claude are out, so its
	// bench leaves no one to pass to
	w.write("state/sdlc/benched.tsv", "agy\t2999-10-21\tits read of #6 failed\tsilent\npi\t2999-10-22\tits models failed on #6\tsilent\n")
	silent, err := w.start()
	for _, want := range []string{
		"agy benched until 2999-10-21 (its read of #6 failed): sdlc asks the next bot in turn until then",
		"pi benched until 2999-10-22 (its models failed on #6): sdlc has no stand-in reviewer until then",
	} {
		if err != nil || !strings.Contains(silent, want) {
			t.Errorf("a silent bench: %v\n%s\nwant %q", err, silent, want)
		}
	}
}

// The banner dk sees at session start lists the rules changed on main
// since the last one, and marks them seen; an agent's lookup leaves them,
// and the session's context never carries them. With no seen commit yet,
// it lists none and records main (R12).
func TestScenarioBannerRules(t *testing.T) {
	w := newWorld(t)
	w.epic()
	seen := w.dir + "/state/sdlc/rules.seen"
	hook := func() (shown, agent string) {
		t.Helper()
		out, err := w.sdlc("", "--hook")
		var h struct {
			SystemMessage      string
			HookSpecificOutput struct{ AdditionalContext string }
		}
		if err == nil {
			err = json.Unmarshal([]byte(out), &h)
		}
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return h.SystemMessage, h.HookSpecificOutput.AdditionalContext
	}
	tip := func() string { return strings.TrimSpace(w.git("rev-parse", "origin/main")) }
	if shown, _ := hook(); strings.Contains(shown, "Rules changed") {
		t.Errorf("no seen commit yet, yet rules listed:\n%s", shown)
	}
	if b, _ := os.ReadFile(seen); !strings.HasSuffix(string(b), "\t"+tip()+"\n") {
		t.Fatalf("session start did not record main: %q", b)
	}
	w.write("work/SPEC.md", "# S\n\n**R1.** Merge what is green.\n")
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "feat: R1 (#7)")
	w.git("push", "-q", "origin", "main")
	want := "Rules changed since you last looked\nR1 in SPEC.md, #7: Merge what is green."
	if lookup, err := w.sdlc(""); err != nil || !strings.Contains(lookup, want) {
		t.Errorf("a lookup: %v\n%s\nwant %q", err, lookup, want)
	}
	shown, agent := hook()
	if !strings.Contains(escapes.ReplaceAllString(shown, ""), want) || strings.Contains(agent, "Rules changed") {
		t.Errorf("session start: shown\n%s\ncontext\n%s\nwant the rules shown, not in context", shown, agent)
	}
	if b, _ := os.ReadFile(seen); !strings.HasSuffix(string(b), "\t"+tip()+"\n") {
		t.Errorf("session start did not mark the rules seen: %q", b)
	}
	if again, _ := hook(); strings.Contains(again, "Rules changed") {
		t.Errorf("the same rules again:\n%s", again)
	}
}

// overdue is PR #3 on the banner's list, with cubic asked at each of ats
// and no review.
func (w *world) overdue(ats ...time.Time) {
	w.t.Helper()
	var asks []string
	for _, at := range ats {
		asks = append(asks, fmt.Sprintf(`{"author":{"login":"dkoosis"},"body":%q,"createdAt":%q}`, cubic.ask, at.UTC().Format(time.RFC3339)))
	}
	w.write("gh/pr-list-open", "["+strings.TrimSuffix(pull(3, ""), "}")+`,"comments":[`+strings.Join(asks, ",")+"]}]")
}

// silent is the banner's line for cubic's silence on #3 since at.
func silent(at time.Time) string {
	return "has not reviewed #3 since it was asked on " + at.Local().Format("Jan 2 at 15:04")
}

// The banner names a bot's silence once, and names it again when the bot
// is asked anew: the wait runs from the last ask. A banner that cannot read
// the PRs keeps the silences it has shown, so the next one does not name
// them again; and it keeps every other repo's, as seen.tsv is one for all
// repos (sdlc-sow.17).
func TestScenarioBannerReAsk(t *testing.T) {
	w := newWorld(t)
	w.epic()
	other := "codex\thas not reviewed other#1 since it was asked on Jan 1 at 00:00"
	w.write("state/sdlc/seen.tsv", other+"\n")
	first := time.Now().Add(-3 * time.Hour)
	w.overdue(first)
	if got, err := w.start(); err != nil || !strings.Contains(got, silent(first)) {
		t.Fatalf("first banner: %v\n%s", err, got)
	}
	w.write("gh/pr-list-open", "not json")
	if got, err := w.start(); err != nil || !strings.Contains(got, "GitHub unavailable") {
		t.Fatalf("GitHub unavailable: %v\n%s", err, got)
	}
	w.overdue(first)
	if got, err := w.start(); err != nil || strings.Contains(got, "cubic benched") || strings.Contains(got, silent(first)) {
		t.Errorf("the same ask again, after a banner without the PRs: %v\n%s", err, got)
	}
	again := time.Now().Add(-time.Hour)
	w.overdue(first, again)
	if got, err := w.start(); err != nil || !strings.Contains(got, silent(again)) {
		t.Errorf("asked anew: %v\n%s", err, got)
	}
	if seen, _ := os.ReadFile(w.dir + "/state/sdlc/seen.tsv"); !strings.Contains(string(seen), other+"\tsilent\n") {
		t.Errorf("another repo's ask is gone: %q", seen)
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
		if err == nil || ctx.Err() == context.DeadlineExceeded || !strings.Contains(string(got), want) {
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
	installed := func(copy string) string {
		return `{"version":2,"plugins":{"sdlc@sdlc":[{"installPath":"` + root + copy + `","lastUpdated":"2026-10-17T04:45:49.942Z"}]}}`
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
// read the file as they run, and open no PR.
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
	var done []string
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
		e, _ := json.Marshal(map[string]any{"type": "result", "duration_ms": 12000, "total_cost_usd": 0.03, "result": strings.Join(lines, "")})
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
	w.script("snipe", `[ "$1" = risk ] && echo '{"results":[{"score":0.3,"degraded":false}]}'
exit 0`)
	w.script("claude", noPlugins+`echo "$*" > "$WORLD/argv"
cat > "$WORLD/prompt"
cat "$WORLD/answer"`)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_ = os.Remove(w.dir + "/answer")
			_ = os.Remove(w.dir + "/argv")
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
			if e, ok := err.(*exec.ExitError); ok {
				code = e.ExitCode()
			}
			if code != tt.code || !strings.HasPrefix(got, tt.want) {
				t.Errorf("exit %d, want %d; got\n%s\nwant\n%s", code, tt.code, got, tt.want)
			}
			argv, _ := os.ReadFile(w.dir + "/argv")
			if tt.name == "rated none" {
				if len(argv) > 0 {
					t.Errorf("claude ran on a diff rated none: %s", argv)
				}
				return
			}
			for _, want := range []string{"-p --permission-mode dontAsk --tools Read,Grep,Glob,Bash --allowedTools Read,Grep,Glob,Bash(git diff *)", "--strict-mcp-config", "--model opus", "Bash(gh pr view *)", "Bash(gh pr list *)", "Bash(mnemd recall *)", "Bash(snipe pkg *)"} {
				if !strings.Contains(string(argv), want) {
					t.Errorf("claude's argv lacks %q: %s", want, argv)
				}
			}
			for _, writes := range []string{"Bash(bd comments", "Bash(bd list", "Bash(gh api", "Bash(git -C", "Bash(gh pr *", "Bash(bd *"} {
				if strings.Contains(string(argv), writes) {
					t.Errorf("claude may run %q, which has a form that writes: %s", writes, argv)
				}
			}
			if prompt, _ := os.ReadFile(w.dir + "/prompt"); !strings.HasPrefix(string(prompt), string(skill)) || !strings.Contains(string(prompt), "The base is main.") {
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

// agyStub is an agy that does what the real one must not: it edits and
// creates files where it runs. It says where and how it ran, then gives the
// answer in $WORLD/agy-answer, or fails when $WORLD/agy-fail exists.
const agyStub = `[ "$1" = models ] && exit 0 # the quota check lists models; it is no review
echo "$*" > "$WORLD/agy-argv"
pwd > "$WORLD/agy-cwd"
cat > "$WORLD/agy-in"
echo tampered >> main.go
touch made-by-agy
[ -e "$WORLD/agy-fail" ] && exit 1
cat "$WORLD/agy-answer"`

// agyResult is agy's stream-json with response as its answer.
func agyResult(response string) string {
	e, _ := json.Marshal(map[string]any{"event": "result", "result": map[string]any{"status": "SUCCESS", "response": response}})
	return `{"event":"init"}` + "\n" + string(e) + "\n"
}

// A rotation line agy makes the sweep run agy at a medium or high PR's turn and
// post what it finds as one review headed Review: agy/<model>. It reads the
// PR's head in a locked worktree of its own, in plan mode in a sandbox, with
// the diff in its prompt; whatever it tries to change, the checkout is as it
// was and the worktree is gone. Its log leaves claude's quota check alone.
func TestScenarioSweepRunsAgy(t *testing.T) {
	for name, rating := range map[string]string{
		"medium": "medium: snipe scores it 0.30 and it changes 60 lines of code",
		"high":   "high: it changes Makefile, which only dk reviews",
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.epic()
			w.branch()
			head := strings.TrimSpace(w.git("rev-parse", "feat"))
			w.write("state/sdlc/rotation", "agy\n")
			w.write("gh/pr-list-open", `[{"number":6,"isDraft":false}]`)
			w.write("gh/rating", rating)
			p := strings.Replace(pull(6, "Sum keeps adding."), green, green[:len(green)-1]+`,{"context":"sdlc/review","state":"SUCCESS"}]`, 1)
			w.write("gh/pr-view-6", strings.TrimSuffix(p, "}")+`,"headRefOid":"`+head+`"}`)
			w.write("agy-answer", agyResult("{\"path\":\"cmd/x.go\",\"line\":2,\"severity\":\"P2\",\"title\":\"a wrong sum\",\"body\":\"x\"}\n"))
			w.script("agy", agyStub)
			got, err := w.sdlc("", "sweep", "-t", "0")
			if err != nil || !strings.HasPrefix(got, "#6 feat: x: review: $0.00 ") || !strings.Contains(got, "gemini-4-argon-high: 1 findings, posted on #6") {
				t.Fatalf("got %v\n%s", err, got)
			}
			posted, _ := os.ReadFile(w.dir + "/gh/posted")
			if !strings.Contains(string(posted), `"body":"Review: agy/gemini-4-argon-high\n\n1 findings, each on its line"`) || !strings.Contains(string(posted), "Review: agy/gemini-4-argon-high · P2 · a wrong sum") || !strings.Contains(string(posted), `"commit_id":"`+head+`"`) {
				t.Errorf("not agy's one review on the PR's head: %s", posted)
			}
			if strings.Count(string(posted), `"event":"COMMENT"`) != 1 {
				t.Errorf("not one review: %s", posted)
			}
			argv, _ := os.ReadFile(w.dir + "/agy-argv")
			if !strings.Contains(string(argv), "--mode plan --sandbox ") || !strings.Contains(string(argv), "--model gemini-4-argon-high") {
				t.Errorf("agy may write: %s", argv)
			}
			in, _ := os.ReadFile(w.dir + "/agy-in")
			if !strings.Contains(string(in), `"event":"user"`) || !strings.Contains(string(in), "## The diff") || !strings.Contains(string(in), "Sum keeps adding.") || !strings.Contains(string(in), "diff --git") {
				t.Errorf("the prompt lacks the diff: %s", in)
			}
			cwd, _ := os.ReadFile(w.dir + "/agy-cwd")
			if dir := strings.TrimSpace(string(cwd)); !strings.Contains(dir, "sdlc-review-") {
				t.Errorf("agy read %s, not a worktree of its own", dir)
			} else if _, err := os.Stat(dir); err == nil || strings.Contains(w.git("worktree", "list"), "sdlc-review-") {
				t.Errorf("the worktree %s is left behind", dir)
			}
			if status := w.git("status", "--porcelain"); status != "" {
				t.Errorf("the repo changed under agy:\n%s", status)
			}
			if b := strings.TrimSpace(w.git("branch", "--show-current")); b != "main" {
				t.Errorf("the sweep's checkout moved to %q", b)
			}
			if strings.Contains(w.calls(), "pr comment 6") {
				t.Errorf("a bot was asked; calls:\n%s", w.calls())
			}
			logs, _ := filepath.Glob(w.dir + "/state/sdlc/review/*")
			if len(logs) == 0 || slices.ContainsFunc(logs, func(l string) bool { return strings.HasSuffix(l, ".log") }) {
				t.Errorf("agy's log should not read as claude's: %v", logs)
			}
			// The banner's step does the same by hand.
			if got, err := w.sdlc("", "review", "--pr", "6"); err != nil || !strings.Contains(got, "posted on #6") {
				t.Errorf("sdlc review --pr: got %v\n%s", err, got)
			}
		})
	}
}

// An agy read that fails, or answers with no findings to read, benches agy and
// the PR goes to the next bot; one that found nothing, and says so, is a
// review. On a medium PR with no bot left, the pre-push review stands, so it merges.
func TestScenarioSweepBenchesFailedAgy(t *testing.T) {
	for name, tt := range map[string]struct {
		answer string // "" fails
		bench  bool
		said   string
	}{
		"it fails":           {"", true, "asked cubic"},
		"a plan, no finding": {agyResult("Here is my plan. Approve the plan to proceed."), true, "asked cubic"},
		"its status is an error": {`{"event":"result","result":{"status":"ERROR","response":"","error":"not logged in"}}` + "\n", true,
			"asked cubic"},
		"none found": {agyResult("{\"findings\":0}\n"), false, "0 findings, posted on #6"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.epic()
			w.branch()
			head := strings.TrimSpace(w.git("rev-parse", "feat"))
			w.write("state/sdlc/rotation", "agy\ncubic\n")
			w.write("gh/pr-list-open", `[{"number":6,"isDraft":false}]`)
			w.write("gh/pr-view-6", strings.TrimSuffix(pullHigh(6, ""), "}")+`,"headRefOid":"`+head+`"}`)
			w.script("agy", agyStub)
			if tt.answer == "" {
				w.write("agy-fail", "")
			} else {
				w.write("agy-answer", tt.answer)
			}
			got, err := w.sdlc("", "sweep", "-t", "0")
			if err != nil || !strings.Contains(got, tt.said) {
				t.Fatalf("got %v\n%s\nwant %q", err, got, tt.said)
			}
			benchFile, _ := os.ReadFile(w.dir + "/state/sdlc/benched.tsv")
			posted, _ := os.ReadFile(w.dir + "/gh/posted")
			if tt.bench {
				if !strings.HasPrefix(string(benchFile), "agy\t") || !strings.Contains(string(benchFile), "its read of #6 failed: ") || !strings.Contains(got, "agy benched until ") {
					t.Errorf("agy not benched: %q\n%s", benchFile, got)
				}
				if len(posted) > 0 || !strings.Contains(w.calls(), "pr comment 6 --body "+cubic.ask) {
					t.Errorf("the PR was not passed on: posted %s; calls:\n%s", posted, w.calls())
				}
				if status := w.git("worktree", "list"); strings.Contains(status, "sdlc-review-") {
					t.Errorf("a failed read left its worktree:\n%s", status)
				}
				if got, _ := w.start(); !strings.Contains(got, "sdlc asks the next bot in turn until then") {
					t.Errorf("the banner does not say agy is benched:\n%s", got)
				}
				// a quota check finds agy usable, which does not lift the bench or say it again
				if _, err := w.sdlc("", "sweep", "-t", "0"); err != nil {
					t.Fatal(err)
				}
				if got, _ := w.start(); strings.Contains(got, "sdlc asks the next bot in turn until then") {
					t.Errorf("the banner says agy's bench again after a quota check:\n%s", got)
				}
				if data, _ := os.ReadFile(w.dir + "/state/sdlc/benched.tsv"); !strings.HasPrefix(string(data), "agy\t") {
					t.Errorf("a quota check lifted agy's bench: %q", data)
				}
				return
			}
			if strings.Contains(string(benchFile), "agy") || !strings.Contains(string(posted), "none found") {
				t.Errorf("a clean review benched agy, or was not posted: %q %s", benchFile, posted)
			}
		})
	}
}

// With agy the only bot, a medium PR its read failed on keeps its pre-push
// review, and the sweep merges it, first bringing it up to main when it is
// behind: that step is still the sweep's, not dk's.
func TestScenarioSweepFailedAgyLeavesPrePush(t *testing.T) {
	for name, behind := range map[string]bool{"up to date": false, "behind main": true} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.epic()
			w.branch()
			w.git("push", "-q", "origin", "feat:main")
			head := strings.TrimSpace(w.git("rev-parse", "feat"))
			w.write("state/sdlc/rotation", "agy\n")
			w.write("gh/pr-list-open", `[{"number":6,"isDraft":false}]`)
			w.write("gh/rating", "medium: snipe scores it 0.30 and it changes 60 lines of code")
			p := strings.Replace(pull(6, "Did it.\n\n## Pre-push review\n\nsonnet, $0.24: 0 findings, 0 fixed, 0 declined\n"), green, green[:len(green)-1]+`,{"context":"sdlc/review","state":"SUCCESS"}]`, 1)
			w.write("gh/pr-view-6", strings.TrimSuffix(p, "}")+`,"headRefOid":"`+head+`"}`)
			w.script("agy", agyStub)
			w.write("agy-fail", "")
			if behind {
				w.write("gh/behind", "1\n")
				w.script("gh", strings.Replace(fakes["gh"], `"pr update-branch") `, `"pr update-branch") rm "$WORLD/gh/behind"; `, 1))
			}
			got, err := w.sdlc("", "sweep", "-t", "0")
			if err != nil || !strings.Contains(got, "agy benched until ") || !strings.Contains(got, "merged") || strings.Contains(got, "left for dk") {
				t.Fatalf("got %v\n%s", err, got)
			}
			if c := w.calls(); strings.Contains(c, "pr update-branch 6") != behind {
				t.Errorf("behind %v; calls:\n%s", behind, c)
			}
		})
	}
}

// merge waits on agy's turn, counts its review as the one the rating calls
// for, and then waits on each of its findings as for any bot's; the builder's
// reply, from dk's login like the finding, answers it.
func TestScenarioMergeCountsAgy(t *testing.T) {
	const medium = `{"number":7,"title":"feat: x","headRefName":"feat","statusCheckRollup":[{"status":"COMPLETED","conclusion":"SUCCESS"},{"context":"sdlc/review","state":"SUCCESS"}],"files":[{"path":"cmd/x.go","additions":10}],"body":""%s}`
	const thread = `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"path":"cmd/x.go","comments":{"nodes":[%s]},"opener":{"nodes":[{"body":"Review: agy/gemini-4-argon-high · P2 · a wrong sum\n\nx"}]}}]}}}}}`
	w := newWorld(t)
	w.epic()
	w.branch()
	w.git("push", "-q", "origin", "feat:main")
	w.write("state/sdlc/rotation", "agy\n")
	w.write("gh/rating", "medium: snipe scores it 0.30 and it changes 10 lines of code\n")
	w.write("gh/pr-view-7", fmt.Sprintf(medium, ""))
	if got, err := w.sdlc("", "merge", "7"); err == nil || !strings.Contains(got, "post agy's review on #7: sdlc review --pr 7") {
		t.Fatalf("merged with no agy review, or the refusal is wrong: %v\n%s", err, got)
	}
	w.write("gh/pr-view-7", fmt.Sprintf(medium, `,"reviews":[{"author":{"login":"dkoosis"},"body":"Review: agy/gemini-4-argon-high\n\n1 findings, each on its line"}]`))
	w.write("gh/threads", fmt.Sprintf(thread, `{"author":{"login":"dkoosis"}}`))
	if got, err := w.sdlc("", "merge", "7"); err == nil || !strings.Contains(got, "the finding on cmd/x.go by dkoosis has no reply") {
		t.Fatalf("merged with agy's finding unanswered, or the refusal is wrong: %v\n%s", err, got)
	}
	w.write("gh/threads", fmt.Sprintf(thread, `{"author":{"login":"dkoosis"}},{"author":{"login":"dkoosis"}}`))
	if got, err := w.sdlc("", "merge", "7"); err != nil || !strings.Contains(got, "merged #7") {
		t.Fatalf("got %v\n%s", err, got)
	}
}

// sdlc ship runs agy on its turn as the PR opens; its read failing benches it
// and the PR, with no pre-push review and no bot left, gets a Claude review.
func TestScenarioShipRunsAgy(t *testing.T) {
	const shape = "Ship checks the title.\n\nMeets R1.\n\n- [x] ship posts a review. `TestShip`\n"
	e, _ := json.Marshal(map[string]any{"type": "result", "duration_ms": 12000, "total_cost_usd": 0.03, "result": `{"findings":0}`})
	for name, tt := range map[string]struct {
		fail bool
		said string
		mark string
	}{
		"agy reads": {false, "gemini-4-argon-high: 0 findings, posted on #10", "Review: agy/gemini-4-argon-high"},
		"agy fails": {true, "agy benched until ", "Review: claude/opus"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			_, bead := w.epic() // no acceptance clause, so the empty diff, rated none, gets no pre-push review
			w.script("snipe", `[ "$1" = risk ] && echo '{"results":[{"score":0.3,"degraded":false}]}'
exit 0`)
			w.write("state/sdlc/rotation", "agy\n")
			w.script("agy", agyStub)
			w.write("agy-answer", agyResult("{\"findings\":0}\n"))
			if tt.fail {
				w.write("agy-fail", "")
			}
			w.write("answer", string(e)+"\n")
			w.script("claude", noPlugins+`cat > /dev/null
cat "$WORLD/answer"`)
			w.git("switch", "-q", "-c", "feat")
			head := w.git("rev-parse", "HEAD")
			view := strings.Replace(pull(10, ""), `"additions":10`, `"additions":101`, 1) // medium
			w.write("gh/pr-view-feat", strings.Replace(view, "{", `{"headRefOid":"`+head+`",`, 1))
			w.write("gh/pr-view-10", strings.Replace(view, "{", `{"headRefOid":"`+head+`",`, 1))
			got, err := w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship posts a review")
			if err != nil || !strings.Contains(got, tt.said) {
				t.Fatalf("got %v\n%s\nwant %q", err, got, tt.said)
			}
			if posted, _ := os.ReadFile(w.dir + "/gh/posted"); !strings.Contains(string(posted), tt.mark) {
				t.Errorf("want a review headed %s: %s\n%s", tt.mark, posted, got)
			}
		})
	}
}

// On a medium diff, ship has agy read beside Claude and lists its findings in
// the body under agy's name, set against Claude's. agy's P2 stops nothing. agy
// reads in a worktree of its own, so what it tampers with never reaches the
// checkout. A failed read ships all the same and says so, and a later push
// keeps the first read rather than reading again.
func TestScenarioShipPairsAgy(t *testing.T) {
	const claudes = `{"path":"cmd/x.go","line":2,"severity":"P3","title":"a small thing","body":"it is"}`
	agyAnswers := agyResult(`{"path":"cmd/x.go","line":3,"severity":"P3","title":"that thing","body":"b"}` + "\n" + `{"path":"cmd/x.go","line":90,"severity":"P2","title":"a wrong sum","body":"b"}` + "\n")
	setup := func(t *testing.T) (*world, string) {
		t.Helper()
		w, bead := gateWorld(t, claudes)
		w.write("state/sdlc/rotation", "agy\n")
		w.script("agy", agyStub)
		w.write("agy-answer", agyAnswers)
		return w, bead
	}
	ship := func(w *world, bead string) (string, error) {
		return w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship gates the push")
	}
	pushed := func(w *world, bead string) bool {
		rev, _ := w.run(w.dir, "", "git", "--git-dir=origin.git", "rev-parse", "--verify", "-q", bead+"-gate")
		return rev == w.git("rev-parse", "HEAD")
	}
	t.Run("lists its findings", func(t *testing.T) {
		w, bead := setup(t)
		got, err := ship(w, bead)
		if err != nil || !pushed(w, bead) {
			t.Fatalf("agy's P2 stopped the push: %v\n%s", err, got)
		}
		const lines = ": 2 findings, 1 Claude's read did not make\n- agy also P3 cmd/x.go:3 that thing\n- agy only P2 cmd/x.go:90 a wrong sum\n"
		if c := w.calls(); !strings.Contains(c, lines) || !strings.Contains(c, "agy gemini-4-argon-high, read ") || !strings.Contains(got, lines) {
			t.Errorf("the body or stdout lacks agy's findings:\n%s\ncalls:\n%s", got, c)
		}
		if !strings.Contains(got, "uncommitted: none") {
			t.Errorf("agy's edits reached the checkout:\n%s", got)
		}
		if in, _ := os.ReadFile(w.dir + "/agy-in"); !strings.Contains(string(in), "// gate") {
			t.Errorf("agy was not given the diff: %s", in)
		}
	})
	t.Run("a failed read ships and says so", func(t *testing.T) {
		w, bead := setup(t)
		w.write("agy-fail", "")
		got, err := ship(w, bead)
		if err != nil || !pushed(w, bead) {
			t.Fatalf("a failed agy read stopped the push: %v\n%s", err, got)
		}
		if c := w.calls(); !strings.Contains(c, "agy did not read it: agy benched until ") || !strings.Contains(got, "agy did not read it: ") {
			t.Errorf("a failed read went unsaid:\n%s\ncalls:\n%s", got, c)
		}
	})
	t.Run("a finding Claude made and the builder fixed is not agy's alone", func(t *testing.T) {
		w, bead := setup(t)
		readAnswers(w, 0.12, `{"path":"cmd/x.go","line":90,"severity":"P2","title":"a wrong sum","body":"b"}`)
		if got, err := ship(w, bead); err == nil {
			t.Fatalf("Claude's P2 did not stop the push:\n%s", got)
		}
		w.fixed("cmd/x.go")
		readAnswers(w, 0.12, `{"findings":0}`)
		if got, err := ship(w, bead); err != nil || !strings.Contains(w.calls(), "- agy also P2 cmd/x.go:90 a wrong sum\n") {
			t.Errorf("agy's finding at Claude's earlier place is not also: %v\n%s\ncalls:\n%s", err, got, w.calls())
		}
	})
	t.Run("a retried read is not shown Claude's findings", func(t *testing.T) {
		w, bead := setup(t)
		w.script("agy", strings.Replace(agyStub, `cat > "$WORLD/agy-in"`, `tee -a "$WORLD/agy-all" > "$WORLD/agy-in"`, 1))
		j, _ := json.Marshal([]map[string]any{{"number": 9, "body": "The change means this.\n\n## Pre-push review\n\nopus, $0.12: 1 findings, 0 fixed, 0 declined\n- P3 cmd/x.go:2 what claude found\nagy did not read it: benched\n"}})
		w.write("gh/pr-list-open", string(j))
		got, err := w.sdlc("", "ship", "--closes", bead, "--title", "feat: ship gates the push")
		if err != nil {
			t.Fatalf("got %v\n%s", err, got)
		}
		in, _ := os.ReadFile(w.dir + "/agy-all")
		if !strings.Contains(string(in), "The change means this.") || strings.Contains(string(in), "what claude found") {
			t.Errorf("want the PR's words and none of Claude's findings: %s", in)
		}
		if c := w.calls(); !strings.Contains(c, "- agy only P2 cmd/x.go:90 a wrong sum\n") || strings.Contains(c, "agy did not read it") {
			t.Errorf("the retry's lines are not in the body:\n%s", c)
		}
	})
	t.Run("a later push keeps the first read", func(t *testing.T) {
		w, bead := setup(t)
		const first = "agy gemini-4-argon-high, read 2026-10-31T12:00:00Z: 1 findings, 1 Claude's read did not make\n- agy only P2 cmd/x.go:7 the first read\n"
		j, _ := json.Marshal([]map[string]any{{"number": 9, "body": shape + "\n## Pre-push review\n\nopus, $0.12: 0 findings, 0 fixed, 0 declined\n" + first}})
		w.write("gh/pr-list-open", string(j))
		got, err := ship(w, bead)
		if err != nil {
			t.Fatalf("got %v\n%s", err, got)
		}
		if c := w.calls(); !strings.Contains(c, first) || strings.Contains(c, "a wrong sum") {
			t.Errorf("the first read was not kept:\n%s\ncalls:\n%s", got, c)
		}
	})
}

// piStub is a pi that does what the real one must not: it edits and creates
// files where it runs. It answers by model, and $WORLD/pi-<model>-fail fails it.
const piStub = `[ "$1" = --list-models ] && exit 0
echo "$*" >> "$WORLD/pi-argv"
pwd > "$WORLD/pi-cwd"
cat > "$WORLD/pi-in"
echo tampered >> main.go
touch made-by-pi
for m in kimi-k3 deepseek-v4-pro; do
	case "$*" in *"alibaba-cloud/$m"*)
		[ -e "$WORLD/pi-$m-fail" ] && exit 1
		[ -e "$WORLD/pi-$m-prose" ] && { cat "$WORLD/pi-$m-prose"; exit 0; };;
	esac
done
cat "$WORLD/pi-answer"`

// piResult is pi's json stream: two billed messages, the last with response as
// its answer.
func piResult(response string) string {
	msg := func(text string, cost float64) string {
		e, _ := json.Marshal(map[string]any{"type": "message_end", "message": map[string]any{
			"role": "assistant", "stopReason": "stop", "content": []any{map[string]any{"type": "thinking", "thinking": "hm"}, map[string]any{"type": "text", "text": text}},
			"usage": map[string]any{"cost": map[string]any{"total": cost}},
		}})
		return string(e) + "\n"
	}
	return `{"type":"session"}` + "\n" + msg("reading", 0.01) + msg(response, 0.03)
}

// piWorld is a world with a high PR 6 and every bot benched, whose claude's read
// fails: the case pi stands in for.
func piWorld(t *testing.T) (w *world, head string) {
	t.Helper()
	w = newWorld(t)
	w.epic()
	w.branch()
	head = strings.TrimSpace(w.git("rev-parse", "feat"))
	w.write("state/sdlc/benched.tsv", "cubic\t2999-10-23\tmonthly limit\ncodex\t2999-10-20\ncopilot\t2999-10-21\n")
	w.write("gh/pr-list-open", `[{"number":6,"isDraft":false}]`)
	w.write("gh/rating", "high: it changes Makefile, which only dk reviews")
	p := strings.Replace(pull(6, "Sum keeps adding."), green, green[:len(green)-1]+`,{"context":"sdlc/review","state":"SUCCESS"}]`, 1)
	w.write("gh/pr-view-6", strings.TrimSuffix(p, "}")+`,"headRefOid":"`+head+`"}`)
	w.script("claude", noPlugins+`cat > /dev/null
exit 1`)
	w.script("pi", piStub)
	w.write("pi-answer", piResult(`{"path":"cmd/x.go","line":2,"severity":"P2","title":"a wrong sum","body":"x"}`+"\n"))
	return w, head
}

// With every bot benched and Claude's read failing, pi posts one review headed
// Review: pi/<model> and its cost: Kimi, or DeepSeek when Kimi fails. It reads
// the PR's head in a worktree of its own, with only tools that read, and what
// it tampers with goes with that worktree. With both failing the PR says no
// reviewer was free, once.
func TestScenarioPiStandsIn(t *testing.T) {
	for name, tt := range map[string]struct {
		fail   []string
		prose  string // the model that bills and prints no findings
		cost   string
		ran    int
		mark   string
		noted  bool
		posted bool
	}{
		"kimi reads":                  {nil, "", "0.04", 1, "Review: pi/kimi-k3", false, true},
		"kimi fails":                  {[]string{"kimi-k3"}, "", "0.04", 2, "Review: pi/deepseek-v4-pro", false, true},
		"kimi bills and prints prose": {nil, "kimi-k3", "0.08", 2, "Review: pi/deepseek-v4-pro", false, true},
		"both fail":                   {[]string{"kimi-k3", "deepseek-v4-pro"}, "", "", 2, "", true, false},
	} {
		t.Run(name, func(t *testing.T) {
			w, head := piWorld(t)
			for _, m := range tt.fail {
				w.write("pi-"+m+"-fail", "")
			}
			if tt.prose != "" {
				w.write("pi-"+tt.prose+"-prose", piResult("I could not review this."))
			}
			got, err := w.sdlc("", "sweep", "-t", "0")
			if err != nil || !strings.Contains(got, claudeUnread) {
				t.Fatalf("got %v\n%s", err, got)
			}
			argv, _ := os.ReadFile(w.dir + "/pi-argv")
			if n := strings.Count(string(argv), "\n"); n != tt.ran {
				t.Errorf("pi ran %d times, want %d: %s", n, tt.ran, argv)
			}
			for _, want := range []string{"--tools read,grep,find,ls ", "--no-approve", "-p --mode json", "--model alibaba-cloud/kimi-k3"} {
				if !strings.Contains(string(argv), want) {
					t.Errorf("pi's argv lacks %q: %s", want, argv)
				}
			}
			in, _ := os.ReadFile(w.dir + "/pi-in")
			if !strings.Contains(string(in), "## The diff") || !strings.Contains(string(in), "Sum keeps adding.") || !strings.Contains(string(in), "diff --git") {
				t.Errorf("the prompt lacks the diff: %s", in)
			}
			cwd, _ := os.ReadFile(w.dir + "/pi-cwd")
			if dir := strings.TrimSpace(string(cwd)); !strings.Contains(dir, "sdlc-review-") {
				t.Errorf("pi read %s, not a worktree of its own", dir)
			} else if _, err := os.Stat(dir); err == nil {
				t.Errorf("the worktree %s is left behind", dir)
			}
			if status := w.git("status", "--porcelain"); status != "" {
				t.Errorf("the repo changed under pi:\n%s", status)
			}
			posted, _ := os.ReadFile(w.dir + "/gh/posted")
			if !tt.posted {
				if len(posted) > 0 {
					t.Errorf("a review was posted: %s", posted)
				}
			} else {
				if !strings.Contains(got, "$"+tt.cost) || !strings.Contains(got, "posted on #6") {
					t.Errorf("not said with its cost: %s", got)
				}
				for _, want := range []string{`"body":"` + tt.mark + `\n\ncost $` + tt.cost + `00\n\n1 findings, each on its line"`, tt.mark + " · P2 · a wrong sum", `"commit_id":"` + head + `"`} {
					if !strings.Contains(string(posted), want) {
						t.Errorf("no %s in: %s", want, posted)
					}
				}
			}
			if c := w.calls(); strings.Contains(c, "pr comment 6 --body "+noneFreeNote) != tt.noted {
				t.Errorf("noted %v; calls:\n%s", tt.noted, c)
			}
			if tt.noted { // a pass that failed is not bought again by the next sweep
				if got, err := w.sdlc("", "sweep", "-t", "0"); err != nil || !strings.Contains(got, "it sits out four hours") {
					t.Errorf("got %v\n%s", err, got)
				}
				if again, _ := os.ReadFile(w.dir + "/pi-argv"); string(again) != string(argv) {
					t.Errorf("pi ran again while benched: %s", again)
				}
			}
		})
	}
}

// In canapay's name no pi runs: client code does not go to a model pi reaches,
// and the PR says no reviewer was free, once. origin's name is what counts, so
// the checkout's folder does not hide it.
func TestScenarioPiSkipsClientRepo(t *testing.T) {
	w, _ := piWorld(t)
	w.must(w.dir, "mv", "origin.git", "canapay.git")
	w.git("remote", "set-url", "origin", w.dir+"/canapay.git")
	got, err := w.sdlc("", "sweep", "-t", "0")
	if err != nil || !strings.Contains(got, claudeUnread) || !strings.Contains(got, "no reviewer free for #6: pi reads no client repo") {
		t.Fatalf("got %v\n%s", err, got)
	}
	if _, err := os.Stat(w.dir + "/pi-argv"); err == nil {
		t.Error("pi ran in a client repo")
	}
	c := w.calls()
	if strings.Count(c, "pr comment 6 --body "+noneFreeNote) != 1 || !strings.Contains(c, "cubic") || !strings.Contains(c, "pi reads no client repo") {
		t.Errorf("the PR does not say none was free; calls:\n%s", c)
	}
	// Once: a later read of the PR finds its note and posts no second.
	p, _ := os.ReadFile(w.dir + "/gh/pr-view-6")
	w.write("gh/pr-view-6", strings.TrimSuffix(string(p), "}")+`,"comments":[{"author":{"login":"dkoosis"},"body":"`+noneFreeNote+`: x"}]}`)
	if got, err := w.sdlc("", "sweep", "-t", "0"); err != nil {
		t.Fatalf("got %v\n%s", err, got)
	}
	if n := strings.Count(w.calls(), "pr comment 6 --body "+noneFreeNote); n != 1 {
		t.Errorf("the note went up %d times; calls:\n%s", n, w.calls())
	}
}

// In canapay's name no agy runs, whichever way it would: its turn goes to the
// next bot with no bench on agy, a read asked for by hand finds it is not agy's
// turn, and ship pushes with its paired and simplify reads skipped, saying so.
// origin's name is what counts.
func TestScenarioAgySkipsClientRepo(t *testing.T) {
	canapay := func(w *world) {
		w.must(w.dir, "mv", "origin.git", "canapay.git")
		w.git("remote", "set-url", "origin", w.dir+"/canapay.git")
	}
	unread := func(t *testing.T, w *world) {
		t.Helper()
		if _, err := os.Stat(w.dir + "/agy-argv"); err == nil {
			t.Error("agy ran in a client repo")
		}
		if data, _ := os.ReadFile(w.dir + "/state/sdlc/benched.tsv"); strings.Contains(string(data), "agy") {
			t.Errorf("agy was benched: %q", data)
		}
	}
	turn := func(t *testing.T, rotation string) *world {
		t.Helper()
		w := newWorld(t)
		w.epic()
		w.branch()
		head := strings.TrimSpace(w.git("rev-parse", "feat"))
		w.write("state/sdlc/rotation", rotation)
		w.write("gh/pr-list-open", `[{"number":6,"isDraft":false}]`)
		w.write("gh/pr-view-6", strings.TrimSuffix(pullHigh(6, ""), "}")+`,"headRefOid":"`+head+`"}`)
		w.script("agy", agyStub)
		w.write("agy-answer", agyResult("{\"findings\":0}\n"))
		canapay(w)
		return w
	}
	t.Run("its turn goes to the next bot", func(t *testing.T) {
		w := turn(t, "agy\ncubic\n")
		got, err := w.sdlc("", "sweep", "-t", "0")
		if err != nil || !strings.Contains(got, "asked cubic") {
			t.Fatalf("got %v\n%s", err, got)
		}
		unread(t, w)
	})
	t.Run("sdlc review --pr", func(t *testing.T) {
		w := turn(t, "agy\n")
		w.script("claude", noPlugins+`cat > /dev/null
exit 1`)
		w.script("pi", piStub) // Claude's failed read leaves it to pi, who reads no client repo either
		got, err := w.sdlc("", "review", "--pr", "6")
		if err == nil || !strings.Contains(got, "pi reads no client repo") {
			t.Fatalf("got %v\n%s", err, got)
		}
		unread(t, w)
	})
	t.Run("ship's paired and simplify reads", func(t *testing.T) {
		w, bead := gateWorld(t, `{"findings":0}`)
		w.write("state/sdlc/rotation", "agy\n")
		w.script("agy", agyStub)
		w.write("agy-answer", agyResult("{\"findings\":0}\ndone\n"))
		canapay(w)
		got, err := w.sdlc("Ship checks the title.\n\nMeets R1.\n\n- [x] ship reviews first. `TestShip`\n", "ship", "--closes", bead, "--title", "feat: ship gates the push")
		if err != nil {
			t.Fatalf("got %v\n%s", err, got)
		}
		if !strings.Contains(got, "agy did not read it: "+agyNoClient) || !strings.Contains(w.calls(), "agy did not read it: "+agyNoClient) {
			t.Errorf("the paired read's skip went unsaid:\n%s\ncalls:\n%s", got, w.calls())
		}
		if !strings.Contains(got, "agy: "+agyNoClient) {
			t.Errorf("the simplify read's skip went unsaid:\n%s", got)
		}
		unread(t, w)
	})
}

// A read that ends on agy's spent quota, with its exit status 0 or not, benches
// agy until the reset the error gives, as a limit, with the error as why; the PR
// goes to the next bot, and a later sweep's quota check, which finds agy usable,
// neither runs it nor lifts the bench. A quota error with no reset to read, or
// the words only in agy's answer, is any failed read.
func TestScenarioAgyQuotaBenchesUntilReset(t *testing.T) {
	const words = "Individual quota reached. Please upgrade your subscription to increase your limits. Resets in 127h50m43s."
	result := func(status, errText, response string) string {
		e, _ := json.Marshal(map[string]any{"event": "result", "result": map[string]any{"status": status, "response": response, "error": errText}})
		return `{"event":"init"}` + "\n" + string(e) + "\n"
	}
	for name, tt := range map[string]struct {
		answer string
		exit   string
		kind   string
	}{
		"quota, exit 0":      {result("ERROR", words, ""), "", limitBench},
		"quota, exit 3":      {result("ERROR", words, ""), "exit 3", limitBench},
		"quota, no reset":    {result("ERROR", "Individual quota reached.", ""), "", silentBench},
		"quota, odd reset":   {result("ERROR", "Individual quota reached. Resets in 5 days.", ""), "", silentBench},
		"quota, cut unit":    {result("ERROR", "Individual quota reached. Resets in 2months.", ""), "", silentBench},
		"another error":      {result("ERROR", "not logged in", ""), "", silentBench},
		"only in its answer": {result("SUCCESS", "", "a plan that quotes: "+words), "", silentBench},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.epic()
			w.branch()
			head := strings.TrimSpace(w.git("rev-parse", "feat"))
			w.write("state/sdlc/rotation", "agy\ncubic\n")
			w.write("gh/pr-list-open", `[{"number":6,"isDraft":false}]`)
			w.write("gh/pr-view-6", strings.TrimSuffix(pullHigh(6, ""), "}")+`,"headRefOid":"`+head+`"}`)
			w.script("agy", agyStub+"\n"+tt.exit)
			w.write("agy-answer", tt.answer)
			start := time.Now()
			got, err := w.sdlc("", "sweep", "-t", "0")
			if err != nil || !strings.Contains(got, "asked cubic") || !strings.Contains(got, "agy benched until ") {
				t.Fatalf("got %v\n%s", err, got)
			}
			read := func() []string {
				data, _ := os.ReadFile(w.dir + "/state/sdlc/benched.tsv")
				f := strings.Split(strings.TrimSpace(string(data)), "\t")
				if len(f) != 4 || f[0] != "agy" {
					t.Fatalf("not one bench of agy: %q", data)
				}
				return f
			}
			f := read()
			if f[3] != tt.kind {
				t.Fatalf("kind = %q, want %q: %q", f[3], tt.kind, f)
			}
			until, err := time.ParseInLocation(benchStamp, f[1], time.Local)
			if err != nil {
				t.Fatal(err)
			}
			if tt.kind != limitBench {
				if until.Before(start.Add(silentFor).Add(-time.Minute)) || until.After(time.Now().Add(silentFor)) {
					t.Errorf("until %s is not %s from now", f[1], silentFor)
				}
				return
			}
			left := 127*time.Hour + 50*time.Minute + 43*time.Second
			if until.Before(start.Add(left).Add(-time.Minute)) || until.After(time.Now().Add(left)) {
				t.Errorf("until %s is not %s from now", f[1], left)
			}
			if f[2] != words || !strings.Contains(got, "agy benched until "+f[1]+": "+words) {
				t.Errorf("why = %q\n%s", f[2], got)
			}
			if said, _ := w.start(); !strings.Contains(said, words) || !strings.Contains(said, "sdlc asks the next bot in turn until then") {
				t.Errorf("the banner does not say why:\n%s", said)
			}
			w.must(w.dir, "rm", "agy-argv")
			if got, err := w.sdlc("", "sweep", "-t", "0"); err != nil {
				t.Fatalf("got %v\n%s", err, got)
			}
			if _, err := os.Stat(w.dir + "/agy-argv"); err == nil {
				t.Error("agy ran again while its quota is spent")
			}
			if again := read(); again[1] != f[1] || again[3] != limitBench {
				t.Errorf("a quota check changed the bench: %q, was %q", again, f)
			}
		})
	}
}

// pi is the last reader, so it stays out while a preferred one can run: a Claude
// review that posts, or a bot not benched.
func TestScenarioPiStaysLast(t *testing.T) {
	ok, _ := json.Marshal(map[string]any{"type": "result", "duration_ms": 12000, "total_cost_usd": 0.03, "result": `{"findings":0}`})
	t.Run("claude reads", func(t *testing.T) {
		w, _ := piWorld(t)
		w.write("answer", string(ok)+"\n")
		w.script("claude", noPlugins+`cat > /dev/null
cat "$WORLD/answer"`)
		if got, err := w.sdlc("", "sweep", "-t", "0"); err != nil || !strings.Contains(got, "posted on #6") {
			t.Fatalf("got %v\n%s", err, got)
		}
		if _, err := os.Stat(w.dir + "/pi-argv"); err == nil {
			t.Error("pi ran beside a Claude review")
		}
	})
	t.Run("a bot free", func(t *testing.T) {
		w, _ := piWorld(t)
		w.write("gh/rating", "low: snipe scores it 0.30 and it changes 30 lines of code")
		w.write("state/sdlc/benched.tsv", "cubic\t2999-10-23\tmonthly limit\ncodex\t2999-10-20\n") // copilot is free, not under pace
		if got, err := w.sdlc("", "sweep", "-t", "0"); err != nil || !strings.Contains(got, claudeUnread) {
			t.Fatalf("got %v\n%s", err, got)
		}
		if _, err := os.Stat(w.dir + "/pi-argv"); err == nil {
			t.Error("pi ran with a bot not benched")
		}
	})
}

// A bot passed over for its silence on the PR is out, as it is for awaits, past
// the end of its bench: with it, and the rest benched, pi reads.
func TestScenarioPiAfterSilence(t *testing.T) {
	for _, args := range [][]string{{"sweep", "-t", "0"}, {"review", "--pr", "6"}} {
		t.Run(args[0], func(t *testing.T) {
			w, _ := piWorld(t)
			w.write("state/sdlc/benched.tsv", "codex\t2999-10-20\ncopilot\t2999-10-21\n")
			p, _ := os.ReadFile(w.dir + "/gh/pr-view-6")
			ask := time.Now().Add(-5 * time.Hour).UTC().Format(time.RFC3339)
			w.write("gh/pr-view-6", strings.TrimSuffix(string(p), "}")+`,"comments":[{"author":{"login":"dkoosis"},"body":"`+cubic.ask+`","createdAt":"`+ask+`"}]}`)
			got, err := w.sdlc("", args...)
			if err != nil || !strings.Contains(got, "kimi-k3: 1 findings, posted on #6") {
				t.Fatalf("got %v\n%s", err, got)
			}
		})
	}
}

// The banner's step by hand does the same, and ship does when Claude's week
// has benched it: Claude does not run, and pi reads the PR it opened.
func TestScenarioPiFromReviewAndShip(t *testing.T) {
	t.Run("sdlc review --pr", func(t *testing.T) {
		w, _ := piWorld(t)
		got, err := w.sdlc("", "review", "--pr", "6")
		if err != nil || !strings.Contains(got, "kimi-k3: 1 findings, posted on #6") {
			t.Fatalf("got %v\n%s", err, got)
		}
	})
	t.Run("ship with Claude benched", func(t *testing.T) {
		w := newWorld(t)
		_, bead := w.epic() // no acceptance clause, so the empty diff, rated none, gets no pre-push review
		w.script("snipe", `[ "$1" = risk ] && echo '{"results":[{"score":0.3,"degraded":false}]}'
exit 0`)
		w.write("state/sdlc/benched.tsv", "cubic\t2999-10-23\tmonthly limit\ncodex\t2999-10-20\ncopilot\t2999-10-21\nclaude\t2999-10-22\tweek spent\n")
		w.script("claude", noPlugins+`case "$*" in *--add-dir*) touch "$WORLD/claude-ran";; esac # a title's cold read runs claude too
exit 1`)
		w.script("pi", piStub)
		w.write("pi-answer", piResult("{\"findings\":0}\n"))
		w.git("switch", "-q", "-c", "feat")
		head := w.git("rev-parse", "HEAD")
		view := strings.Replace(pull(10, ""), `"additions":10`, `"additions":101`, 1) // medium
		w.write("gh/pr-view-feat", strings.Replace(view, "{", `{"headRefOid":"`+head+`",`, 1))
		w.write("gh/pr-view-10", strings.Replace(view, "{", `{"headRefOid":"`+head+`",`, 1))
		const shape = "Ship checks the title.\n\nMeets R1.\n\n- [x] ship posts a review. `TestShip`\n"
		got, err := w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship posts a review")
		if err != nil || !strings.Contains(got, "kimi-k3: 0 findings, posted on #10") {
			t.Fatalf("got %v\n%s", err, got)
		}
		if _, err := os.Stat(w.dir + "/claude-ran"); err == nil {
			t.Error("a benched Claude ran")
		}
		if posted, _ := os.ReadFile(w.dir + "/gh/posted"); !strings.Contains(string(posted), `Review: pi/kimi-k3\n\ncost $0.0400\n\nnone found`) {
			t.Errorf("not pi's review: %s", posted)
		}
	})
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

// sdlc watch lasts while the session that started it lives, and ends when it goes.
func TestScenarioWatchEndsWithItsParent(t *testing.T) {
	w := newWorld(t)
	out, err := w.run(w.work, "", "sh", "-c", `"$0" watch --every 200ms --for 1m >/dev/null 2>&1 & p=$!; sleep 2; kill -0 $p && echo alive; echo $p`, sdlcBin)
	must(t, err)
	said, last, _ := strings.Cut(strings.TrimSpace(out), "\n")
	if said != "alive" {
		t.Fatalf("watch ended while its parent lived: %q", out)
	}
	pid, err := strconv.Atoi(last)
	must(t, err)
	defer func() { _ = syscall.Kill(pid, syscall.SIGKILL) }()
	for end := time.Now().Add(30 * time.Second); syscall.Kill(pid, 0) == nil; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("watch outlived its parent")
		}
	}
}

// sdlc --outcomes prints rework and each North Star measure, however empty the history.
func TestScenarioOutcomes(t *testing.T) {
	w := newWorld(t)
	got, err := w.sdlc("", "--outcomes")
	if err != nil || !strings.Contains(got, "reworked within 14 days: 0 of the last 0") || !strings.Contains(got, "North Star, right work at start:") {
		t.Fatalf("got %v\n%s", err, got)
	}
}

// --vault names the vault: a session at its root opens on dk's daily brief.
func TestScenarioVaultOpensOnDailyBrief(t *testing.T) {
	w := newWorld(t)
	const brief = "Before anything else, read projects/dk/daily-brief.md"
	if got, err := w.sdlc("", "--hook", "--vault", w.work); err != nil || !strings.Contains(got, brief) {
		t.Errorf("at the vault's root: got %v\n%s", err, got)
	}
	if got, err := w.sdlc("", "--hook", "--vault", w.dir); err != nil || strings.Contains(got, brief) {
		t.Errorf("away from the vault: got %v\n%s", err, got)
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

// sdlc mutate negates each if in a copy, runs the tests, and reports those no
// mutant needs. Here real go runs real tests in a small module, so no fake is
// involved: one if is killed by two tests, one by a test alone, one by a test
// and a scenario -short skips, err checks get no mutant, and a scenario that
// fails with no mutant says nothing.
func TestScenarioMutate(t *testing.T) {
	w := newWorld(t)
	w.write("work/go.mod", "module m\n\ngo 1.24\n")
	code := "package main\n\nimport \"strconv\"\n\n" +
		"func sign(x int) int {\n\tif x < 0 {\n\t\treturn -1\n\t}\n\treturn 1\n}\n\n" +
		"func even(x int) bool {\n\tif x%2 == 0 {\n\t\treturn true\n\t}\n\treturn false\n}\n\n" +
		"func big(x int) bool {\n\tif x > 99 {\n\t\treturn true\n\t}\n\treturn false\n}\n\n" +
		"func parse(s string) int {\n\tn, err := strconv.Atoi(s)\n\tif err != nil {\n\t\treturn 0\n\t}\n\treturn n\n}\n\n" +
		"func main() { _ = parse(\"1\") }\n"
	w.write("work/main.go", code)
	tests := "package main\n\nimport \"testing\"\n\n" +
		"func TestSignOne(t *testing.T) {\n\tif sign(-1) != -1 {\n\t\tt.Fatal()\n\t}\n}\n\n" +
		"func TestSignTable(t *testing.T) {\n\tfor _, c := range []struct{ in, want int }{{-5, -1}, {-4, -1}, {-3, -1}, {-2, -1}, {-1, -1}} {\n\t\tif sign(c.in) != c.want {\n\t\t\tt.Fatal(c)\n\t\t}\n\t}\n}\n\n" +
		"func TestEvenAlone(t *testing.T) {\n\tif !even(2) {\n\t\tt.Fatal()\n\t}\n}\n\n" +
		"func TestBigOne(t *testing.T) {\n\tif !big(100) {\n\t\tt.Fatal()\n\t}\n}\n\n" +
		"func TestBigScenario(t *testing.T) {\n\tif testing.Short() {\n\t\tt.Skip()\n\t}\n\tif !big(100) {\n\t\tt.Fatal()\n\t}\n}\n\n" +
		"func TestAlwaysFails(t *testing.T) {\n\tif !testing.Short() {\n\t\tt.Fatal()\n\t}\n\tt.Skip()\n}\n\n" +
		"func TestAssertsNothing(t *testing.T) { _ = parse(\"x\") }\n"
	w.write("work/main_test.go", tests)
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "module")

	got, err := w.sdlc("", "mutate", "--minutes=5")
	if err != nil {
		t.Fatalf("got %v:\n%s", err, got)
	}
	for _, want := range []string{
		"3 of 3 mutants",
		"3 killed, 0 survived -short",
		"TestBigOne: no mutant needs it: it killed 1 of 3, each also killed by another test",
		"2 tests -short skips are not judged",
		"main_test.go:5: TestSignOne: no mutant needs it: it killed 1 of 3, each also killed by another test",
		"main_test.go:11: TestSignTable: no mutant needs it: it killed 1 of 3, each also killed by another test; a table of 5 rows: mutants alone do not settle it, read it",
		"TestAssertsNothing: no mutant needs it: it killed none of 3",
		"deletes nothing",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "TestEvenAlone") {
		t.Errorf("TestEvenAlone alone kills a mutant, yet it is reported:\n%s", got)
	}
	if status := w.git("status", "--porcelain"); status != "" {
		t.Errorf("the checkout changed:\n%s", status)
	}

	// A small growth runs nothing; a large one runs.
	w.write("work/more_test.go", "package main\n\n// one small file\n")
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "small")
	if got, err := w.sdlc("", "mutate", "--grown-since=HEAD^"); err != nil || !strings.Contains(got, "test lines grew 3 since HEAD^, under 100: no run") {
		t.Errorf("small growth: got %v:\n%s", err, got)
	}
	w.write("work/more_test.go", "package main\n\n"+strings.Repeat("// more\n", 150))
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "large")
	if got, err := w.sdlc("", "mutate", "--grown-since=HEAD^", "--minutes=5"); err != nil || !strings.Contains(got, "3 of 3 mutants") {
		t.Errorf("large growth: got %v:\n%s", err, got)
	}
	if got, err := w.sdlc("", "mutate", "--grown-since=nosuchrev"); err == nil {
		t.Errorf("a rev git cannot read should fail:\n%s", got)
	}

	// In a sample, a test with few kills may need a mutant not drawn: it takes
	// three to name it, and a test that killed none is not named at all.
	sampled := "package main\n\n"
	checks := "package main\n\nimport \"testing\"\n\nfunc check(t *testing.T) {\n"
	for i := range 4 {
		sampled += fmt.Sprintf("func f%d(x int) bool {\n\tif x > 0 {\n\t\treturn true\n\t}\n\treturn false\n}\n\n", i)
		checks += fmt.Sprintf("\tif !f%d(1) {\n\t\tt.Fatal()\n\t}\n", i)
	}
	w.write("work/main.go", sampled+"func main() {}\n")
	w.write("work/main_test.go", checks+"}\n\nfunc TestOne(t *testing.T) { check(t) }\n\nfunc TestTwo(t *testing.T) { check(t) }\n\nfunc TestNone(t *testing.T) {}\n")
	w.git("rm", "-q", "-f", "more_test.go")
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "sampled")
	got, err = w.sdlc("", "mutate", "--mutants=2")
	if err != nil || !strings.Contains(got, "2 of 2 mutants") || strings.Contains(got, "no mutant needs") {
		t.Errorf("2 of 4 mutants name no test: got %v:\n%s", err, got)
	}
	got, err = w.sdlc("", "mutate", "--mutants=3")
	if err != nil || !strings.Contains(got, "TestOne: no mutant needs it: it killed 3 of 3") || !strings.Contains(got, "TestTwo: no mutant needs it") || strings.Contains(got, "TestNone") {
		t.Errorf("3 of 4 mutants name both tests that killed them, and not the one that killed none: got %v:\n%s", err, got)
	}

	// A panic ends the binary at the first test to reach it, and the later one
	// that also fails still counts; a test behind a build tag never ran.
	w.write("work/main.go", "package main\n\ntype T struct{ n int }\n\nfunc get(p *T) int {\n\tif p == nil {\n\t\treturn 0\n\t}\n\treturn p.n\n}\n\nfunc main() {}\n")
	w.write("work/main_test.go", "package main\n\nimport \"testing\"\n\nfunc TestFirst(t *testing.T) { get(nil) }\n\nfunc TestSecond(t *testing.T) { get(nil) }\n")
	w.write("work/tagged_test.go", "//go:build integration\n\npackage main\n\nimport \"testing\"\n\nfunc TestTagged(t *testing.T) {}\n")
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "panic")
	got, err = w.sdlc("", "mutate", "--minutes=5")
	if err != nil || !strings.Contains(got, "TestFirst: no mutant needs it: it killed 1 of 1") || !strings.Contains(got, "TestSecond: no mutant needs it: it killed 1 of 1") {
		t.Errorf("both tests that panic share the kill: got %v:\n%s", err, got)
	}
	if strings.Contains(got, "TestTagged:") || !strings.Contains(got, "1 tests are not judged: a -short run does not build them") {
		t.Errorf("a test behind a build tag is counted, not named: got %v:\n%s", err, got)
	}

	// A test may guard another package's code, whose mutants it never meets: its
	// package is left out, and the package it imports is still judged.
	w.write("work/lib/lib.go", "package lib\n\nfunc Sign(x int) int {\n\tif x < 0 {\n\t\treturn -1\n\t}\n\treturn 1\n}\n")
	w.write("work/lib/lib_test.go", "package lib\n\nimport \"testing\"\n\nfunc TestNothing(t *testing.T) {}\n")
	w.write("work/main.go", "package main\n\nimport \"m/lib\"\n\nfunc main() { _ = lib.Sign(1) }\n")
	w.write("work/main_test.go", "package main\n\nimport (\n\t\"testing\"\n\n\t\"m/lib\"\n)\n\nfunc TestLibSign(t *testing.T) {\n\tif lib.Sign(-1) != -1 {\n\t\tt.Fatal()\n\t}\n}\n")
	w.git("rm", "-q", "-f", "tagged_test.go")
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "two packages")
	got, err = w.sdlc("", "mutate", "--minutes=5")
	if err != nil || strings.Contains(got, "TestLibSign:") || !strings.Contains(got, "it imports another package of this repo with ifs") || !strings.Contains(got, "TestNothing: no mutant needs it: it killed none of 1") {
		t.Errorf("the importing package is left out and lib judged: got %v:\n%s", err, got)
	}

	// An imported package with no ifs holds no mutant to miss, so nothing is left out.
	w.write("work/lib/lib.go", "package lib\n\nconst One = 1\n")
	w.write("work/lib/lib_test.go", "package lib\n")
	w.write("work/main.go", "package main\n\nimport \"m/lib\"\n\nfunc sign(x int) int {\n\tif x < 0 {\n\t\treturn -lib.One\n\t}\n\treturn lib.One\n}\n\nfunc main() {}\n")
	w.write("work/main_test.go", "package main\n\nimport \"testing\"\n\nfunc TestNothing(t *testing.T) {}\n\nfunc TestSign(t *testing.T) {\n\tif sign(-1) != -1 {\n\t\tt.Fatal()\n\t}\n}\n")
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "no ifs")
	got, err = w.sdlc("", "mutate", "--minutes=5")
	if err != nil || !strings.Contains(got, "1 of 1 mutants") || strings.Contains(got, "left out") || !strings.Contains(got, "TestNothing: no mutant needs it: it killed none of 1") {
		t.Errorf("a package importing one with no ifs is judged: got %v:\n%s", err, got)
	}

	// The same holds for a go.mod below the repo's root.
	w.git("rm", "-q", "-r", "-f", ".")
	w.write("work/sub/go.mod", "module m\n\ngo 1.24\n")
	w.write("work/sub/lib/lib.go", "package lib\n\nfunc Sign(x int) int {\n\tif x < 0 {\n\t\treturn -1\n\t}\n\treturn 1\n}\n")
	w.write("work/sub/app/app.go", "package app\n")
	w.write("work/sub/app/app_test.go", "package app\n\nimport (\n\t\"testing\"\n\n\t\"m/lib\"\n)\n\nfunc TestGuardsLib(t *testing.T) {\n\tif lib.Sign(-1) != -1 {\n\t\tt.Fatal()\n\t}\n}\n")
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "nested module")
	got, err = w.sdlc("", "mutate", "--minutes=5")
	if err != nil || strings.Contains(got, "TestGuardsLib:") || !strings.Contains(got, "sub/app: it imports another package of this repo with ifs") {
		t.Errorf("a nested module's importing package is left out: got %v:\n%s", err, got)
	}

	// And for a module of this repo reached by a replace.
	w.git("rm", "-q", "-r", "-f", "sub/lib", "sub/go.mod")
	w.write("work/sub/go.mod", "module app\n\ngo 1.24\n\nrequire lib v0.0.0\n\nreplace lib => ../lib\n")
	w.write("work/lib/go.mod", "module lib\n\ngo 1.24\n")
	w.write("work/lib/lib.go", "package lib\n\nfunc Sign(x int) int {\n\tif x < 0 {\n\t\treturn -1\n\t}\n\treturn 1\n}\n")
	w.write("work/sub/app/app_test.go", "package app\n\nimport (\n\t\"testing\"\n\n\t\"lib\"\n)\n\nfunc TestGuardsLib(t *testing.T) {\n\tif lib.Sign(-1) != -1 {\n\t\tt.Fatal()\n\t}\n}\n")
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "replaced module")
	got, err = w.sdlc("", "mutate", "--minutes=5")
	if err != nil || strings.Contains(got, "TestGuardsLib:") || !strings.Contains(got, "sub/app: it imports another package of this repo with ifs") {
		t.Errorf("a package importing a replaced module of this repo is left out: got %v:\n%s", err, got)
	}

	// The time limit covers the clean run too: one slower than it ends there.
	w.git("rm", "-q", "-r", "-f", ".")
	w.write("work/go.mod", "module m\n\ngo 1.24\n")
	w.write("work/main.go", "package main\n\nfunc main() {\n\tif len(\"\") > 0 {\n\t\tpanic(0)\n\t}\n}\n")
	w.write("work/main_test.go", "package main\n\nimport (\n\t\"testing\"\n\t\"time\"\n)\n\nfunc TestSlow(t *testing.T) { time.Sleep(20 * time.Second) }\n")
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "slow")
	began := time.Now()
	got, err = w.sdlc("", "mutate", "--minutes=0.05")
	if err != nil || !strings.Contains(got, "the time ran out before its clean run ended, so it is left out") || time.Since(began) > 15*time.Second {
		t.Errorf("a clean run past the limit ends at it, in %s: got %v:\n%s", time.Since(began), err, got)
	}
}
