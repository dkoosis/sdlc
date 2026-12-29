package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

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

// A failed run on main with a newer run still going, as the fix's push run
// after a red schedule run, holds the sweep until that run ends: green, the
// sweep builds the bead; it does not stop on the older failure (sdlc-ulq0).
func TestScenarioSweepWaitsForRunningMainRun(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.env = append(w.env, "SDLC_RED_POLL=10ms")
	w.write("gh/run-list", `[{"databaseId":42,"status":"in_progress","conclusion":""},{"databaseId":41,"status":"completed","conclusion":"failure"}]`)
	w.write("gh/run-list.next", `[{"databaseId":42,"status":"completed","conclusion":"success"},{"databaseId":41,"status":"completed","conclusion":"failure"}]`)
	w.write("gh/run-view-41", `{"jobs":[{"name":"test","conclusion":"failure"}]}`)
	w.script("claude", noPlugins+`touch "$WORLD/built"`)
	got, _ := w.sdlc("", "sweep")
	if !strings.Contains(got, "main is red: test fails; waiting for its newer run 42 to finish\n") {
		t.Errorf("the sweep did not say it waits for the running run:\n%s", got)
	}
	if !exists(w.dir + "/built") {
		t.Errorf("the sweep stopped on the older failure instead of building once main went green:\n%s", got)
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
	if !strings.Contains(got, "PRs in other repos unavailable: net/http: TLS handshake timeout; building from the PRs it could read") {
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

// A search of the PRs in other repos that GitHub answers in 2s, past the
// banner's sourceWait, still reaches the sweep: it waits mergedWait, sees the
// bead's PR there and does not build the bead, where it once timed out every
// try and built from this repo's PRs alone (sdlc-khxw).
func TestScenarioSweepWaitsForSlowElsewhereSearch(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	w.env = append(w.env, "SDLC_SOURCE_WAIT=1s")
	w.write("gh/pr-list-open", `[]`)
	w.write("gh/elsewhere", `[{"data":{"search":{"nodes":[{"number":12,"title":"fix: x","url":"https://github.com/o/plugins/pull/12","headRefName":"fix","baseRefName":"main","body":"Closes: `+bead+`\n"}]}}}]`)
	w.write("gh/elsewhere-2s", "")
	w.script("claude", noPlugins+`touch "$WORLD/built"`)
	got, _ := w.sdlc("", "sweep")
	if exists(w.dir + "/built") {
		t.Errorf("the sweep built %s, whose PR is open in another repo:\n%s", bead, got)
	}
	if strings.Contains(got, "PRs in other repos unavailable") {
		t.Errorf("the sweep gave up on a search that answers in 2s:\n%s", got)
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
	if want := []string{bead + " limit 0.50", bead + " done 1.00", bead + " silent 0.50", bead + " rescued 0.00", epic + "-check done 0.00", "pr-5 done 0.50", "pr-5 done 0.50"}; !slices.Equal(got, want) {
		t.Errorf("runs file:\n%s\nwant %v", runs, want)
	}
	out, err := w.sdlc("", "--outcomes")
	if want := "builder runs stopped at the limit: 2 of 6, $1.00, 33% of $3.00 builder cost\n"; err != nil || !strings.Contains(out, want) {
		t.Errorf("--outcomes: %v\n%s\nwant the line %q", err, out, want)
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
		say("Stopped: the bead needs a decision from dk.")+
		`printf '%s\n' '{"type":"result","duration_ms":61000,"total_cost_usd":1.5}'`)
	cmd := reaped(t, exec.Command(sdlcBin, "sweep"))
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
	if got := <-lines; got != "  Stopped: the bead needs a decision from dk." {
		t.Fatalf("got %q, want the builder's last words narrated", got)
	}
	// the closing line says why it opened no PR, so no one reads the raw log for it (sdlc-mr9u)
	if got := <-lines; !strings.HasPrefix(got, bead+" Build it: opus: no PR opened, see ") || !strings.Contains(got, ".log; it last said: Stopped: the bead needs a decision from dk. (") || !strings.HasSuffix(got, ", $1.50)") {
		t.Errorf("the builder's words came only after it stopped, or the closing line lacks its last words, time or cost: %q", got)
	}
	for range lines {
	}
	must(t, cmd.Wait())
}

// A builder that fails opens no PR, and the sweep's line for it says what
// it last said, so no one reads its raw log to learn why (sdlc-mr9u).
func TestScenarioSweepFailedBuilderSaysWhy(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	w.script("claude", noPlugins+"cat > /dev/null\n"+
		`printf '%s\n' '{"type":"assistant","message":{"content":[{"type":"text","text":"Stopped: the bead needs a decision from dk."}]}}'`+"\nexit 1")
	got, _ := w.sdlc("", "sweep")
	if !strings.Contains(got, bead+" Build it: opus: the builder failed (exit status 1), see ") || !strings.Contains(got, ".log; it last said: Stopped: the bead needs a decision from dk.") {
		t.Errorf("the failed builder's line lacks its last words:\n%s", got)
	}
}

// One repo, including its worktrees, runs one sweep at a time; another repo
// sharing its state directory remains free to sweep (sdlc-xqt6). A second
// sweep waits for the first up to its own -t, then says so and exits; one the
// first makes way for in time runs (sdlc-hb87).
func TestScenarioSweepLock(t *testing.T) {
	w := newWorld(t)
	w.script("gh", `if [ "$1 $2" = "pr list" ] && [ "$(git rev-parse --path-format=absolute --git-common-dir)" = "$WORLD/work/.git" ] && [ ! -e "$WORLD/release" ]; then
  touch "$WORLD/running"
  while [ ! -e "$WORLD/release" ]; do sleep 0.05; done
fi
`+fakes["gh"])
	first := reaped(t, exec.Command(sdlcBin, "sweep", "-t", "0"))
	first.Dir, first.Env = w.work, w.env
	must(t, first.Start())
	release := sync.OnceFunc(func() {
		w.write("release", "")
		if err := first.Wait(); err != nil {
			t.Errorf("first sweep: %v", err)
		}
	})
	t.Cleanup(release)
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
		cmd := reaped(t, exec.CommandContext(ctx, sdlcBin, "sweep", "-t", "0"))
		cmd.Dir, cmd.Env = dir, w.env
		got, err := cmd.CombinedOutput()
		cancel()
		want := fmt.Sprintf("sweep %d", first.Process.Pid)
		if err == nil || errors.Is(ctx.Err(), context.DeadlineExceeded) || !strings.Contains(string(got), want) {
			t.Errorf("second sweep in %s: %v, %s; want prompt refusal naming %s", dir, err, got, want)
		}
	}
	waits := fmt.Sprintf("sweep %d is running in ", first.Process.Pid)
	got, err := w.run(w.dir+"/second", "", sdlcBin, "sweep", "-t", "2s")
	if err == nil || strings.Count(got, waits) != 1 || !strings.Contains(got, "waits up to 2s") || !strings.Contains(got, "; this one waited 2s for it to exit") {
		t.Errorf("second sweep past its -t: %v, %s; want one line that it waits, then one that its time is up", err, got)
	}
	// The same state directory must allow a different repository to run.
	w.must(w.dir, "git", "clone", "-q", w.dir+"/origin.git", "other")
	if got, err := w.run(w.dir+"/other", "", sdlcBin, "sweep", "-t", "0"); err != nil {
		t.Errorf("different repo: %v, %s", err, got)
	}
	// the waiting sweep runs once the first exits
	w.write("waiter.out", "")
	log, err := os.OpenFile(w.dir+"/waiter.out", os.O_WRONLY, 0)
	must(t, err)
	defer func() { _ = log.Close() }()
	said := func() string {
		out, err := os.ReadFile(w.dir + "/waiter.out")
		must(t, err)
		return string(out)
	}
	waiter := reaped(t, exec.Command(sdlcBin, "sweep", "-t", "1m"))
	waiter.Dir, waiter.Env, waiter.Stdout, waiter.Stderr = w.dir+"/second", w.env, log, log
	must(t, waiter.Start())
	for deadline := time.Now().Add(20 * time.Second); !strings.Contains(said(), "\n"); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the waiting sweep never said that it waits")
		}
	}
	if got := said(); !strings.HasPrefix(got, waits) || strings.Count(got, "\n") != 1 {
		t.Errorf("the waiting sweep said %q; want one line that starts %q", got, waits)
	}
	release()
	if err := waiter.Wait(); err != nil || strings.Count(said(), waits) != 1 || strings.Count(said(), "\n") < 2 {
		t.Errorf("the waiting sweep, once the first exited: %v, %s; want it to run", err, said())
	}
}

// While a sweep runs, a caffeinate it started keeps the Mac from idle sleep,
// which stopped builders' clocks on battery; once it exits, none remains
// (sdlc-ofv7). Only macOS has pmset to read the assertion from.
func TestScenarioSweepKeepsMacAwake(t *testing.T) {
	if _, err := exec.LookPath("pmset"); err != nil {
		t.Skip("no pmset: not macOS")
	}
	w := newWorld(t)
	w.script("gh", `if [ "$1 $2" = "pr list" ] && [ ! -e "$WORLD/release" ]; then
  touch "$WORLD/running"
  while [ ! -e "$WORLD/release" ]; do sleep 0.05; done
fi
`+fakes["gh"])
	sweep := reaped(t, exec.Command(sdlcBin, "sweep", "-t", "0"))
	sweep.Dir, sweep.Env = w.work, w.env
	must(t, sweep.Start())
	defer time.AfterFunc(time.Minute, func() { _ = sweep.Process.Kill() }).Stop()
	held := func() bool {
		out, err := exec.Command("pmset", "-g", "assertions").Output()
		must(t, err)
		for a := range strings.SplitSeq(string(out), "\n   pid ") {
			if strings.Contains(a, "PreventUserIdleSystemSleep") && strings.Contains(a, fmt.Sprintf("Process ID %d\n", sweep.Process.Pid)) {
				return true
			}
		}
		return false
	}
	deadline := time.Now().Add(10 * time.Second)
	for !exists(w.dir+"/running") || !held() {
		if time.Now().After(deadline) {
			w.write("release", "")
			_ = sweep.Wait()
			t.Fatal("no PreventUserIdleSystemSleep assertion on the running sweep's behalf")
		}
		time.Sleep(50 * time.Millisecond)
	}
	w.write("release", "")
	must(t, sweep.Wait())
	if held() {
		t.Error("the sweep exited and its PreventUserIdleSystemSleep assertion remains")
	}
}

// A sweep run from the plugin cache hands on to the newer sdlc at the first
// merge that installs one, with the time it has left: the old copy touches
// no PR after it (sdlc-sow.30, sdlc-we5r). With no bin/sdlc in the newer
// copy to run, it stops and says so. The newer copy still holds the sweep's
// lock, so no waiting sweep starts in between (sdlc-hb87).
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
	w.write(".claude/plugins/cache/sdlc/sdlc/new/bin/sdlc", "#!/bin/sh\nexec 3>&2 # as the real bin/sdlc does\necho \"new copy: $*\"\n'"+sdlcBin+"' sweep -t 0 2>&1 | grep -o \"sweep $$ is already running\"\n")
	w.must(w.dir, "chmod", "+x", root+"new/bin/sdlc")
	got, err = w.run(w.work, "", exe, "sweep", "-t", "0")
	if want := "#5 feat: x: merged\nnew copy: sweep -t 0 -t 0s\nsweep "; err != nil || !strings.HasPrefix(got, want) || !strings.HasSuffix(got, " is already running") {
		t.Errorf("hand on: got %v\n%q\nwant %q", err, got, want)
	}
}

// While a sweep runs, its status file says what it is doing and what it has
// done, one entry for each PR and bead it printed a line for, and keeps
// how it ended and what its builders spent (sdlc-v0s.1). The stub builders
// read the file as they run, and open no PR. A bead that needs dk
// is passed over, and a ready sibling built. A bead labelled hold, and each
// bead under an epic labelled hold, are left as held and not listed to
// build, with no needs-dk question under each (sdlc-89da). Status lists each
// bead or epic labelled hold with the question that holds it, or how to
// lift the hold when no question is open, and nothing under a held epic
// (sdlc-gx5b). A needs-dk question that took hold from its parent is the
// question, not a hold (sdlc-6ioa), and any other bead that took it is
// under its parent's line (sdlc-yq5p). That last case is the one #996 and
// #1038 missed (R33's answer to both escapes).
func TestScenarioSweepStatus(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.bd("create", "Alone", "--silent")
	w.bd("create", "Ask dk", "--labels", "needs-dk", "--silent")
	held := strings.TrimSpace(w.bd("create", "Org settings", "--labels", "hold", "--silent"))
	other := strings.TrimSpace(w.bd("create", "Their repos", "-t", "epic", "--silent"))
	under := strings.TrimSpace(w.bd("create", "Change their CI", "--parent", other, "--silent"))
	ask := strings.TrimSpace(w.bd("create", "Which account owns their CI?", "--parent", other, "--labels", "needs-dk", "--silent"))
	w.bd("label", "add", other, "hold") // after its bead, which bd gave no label
	vendor := strings.TrimSpace(w.bd("create", "Vendor access", "-t", "epic", "--labels", "hold", "--silent"))
	which := strings.TrimSpace(w.bd("create", "Which vendor seat?", "--parent", vendor, "--labels", "needs-dk", "--silent"))
	w.bd("label", "add", which, "hold")                                                                           // as bd create --parent copies it from a held parent
	seat := strings.TrimSpace(w.bd("create", "Buy the seat", "--parent", vendor, "--labels", "hold", "--silent")) // as bd copies it, no question
	w.branch()
	w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
	w.write("gh/pr-view-5", pull(5, ""))
	w.script("claude", noPlugins+`n=$(($(cat "$WORLD/n" 2>/dev/null || echo 0) + 1)); echo $n > "$WORLD/n"
cp "$WORLD"/state/sdlc/sweep/*.json "$WORLD/doing-$n"
c=0.25; [ $n = 2 ] && c=0.5
echo '{"type":"result","duration_ms":1000,"total_cost_usd":'$c'}'`)
	// one builder, as doing is the last started: with more, the second bead
	// may start before the first's stub has read the file
	got, err := w.sdlc("", "sweep", "--builders", "1")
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
	for _, l := range []string{held + " Org settings: skipped, held: labelled hold", under + " Change their CI: skipped, held: " + other + " is labelled hold"} {
		if !slices.Contains(lines, l) {
			t.Errorf("want %q in\n%s", l, got)
		}
	}
	st, err := w.sdlc("", "status")
	if err != nil || strings.Contains(st, "to build: "+held) || strings.Contains(st, under) {
		t.Errorf("status lists a bead labelled hold, or one under a held epic: %v\n%s", err, st)
	}
	for _, l := range []string{
		"held: " + held + " Org settings: labelled hold, with no open question for dk under it; remove the label: bd label remove " + held + " hold",
		"held: " + other + " Their repos: labelled hold until dk closes " + ask + " Which account owns their CI?",
		"held: " + vendor + " Vendor access: labelled hold until dk closes " + which + " Which vendor seat?",
	} {
		if !slices.Contains(strings.Split(st, "\n"), l) {
			t.Errorf("want %q in status:\n%s", l, st)
		}
	}
	if strings.Contains(st, "held: "+seat) {
		t.Errorf("status reports a bead under a held parent as held, though its parent's line stands for it:\n%s", st)
	}
	if strings.Contains(st, "held: "+which) {
		t.Errorf("status reports a needs-dk question as held, though it is the question that holds its parent (sdlc-6ioa):\n%s", st)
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

// A ready bead whose parent, or a higher ancestor, is deferred is not
// built, and the sweep's line for it names that ancestor and its date,
// not a bare "blocked" (sdlc-algy).
func TestScenarioSweepSaysDeferredParent(t *testing.T) {
	w := newWorld(t)
	epic, first := w.epic()
	parent := w.bd("create", "Parent", "--parent", epic, "--silent")
	child := w.bd("create", "Child", "--parent", parent, "--silent")
	grandchild := w.bd("create", "Grandchild", "--parent", child, "--silent")
	leaf := w.bd("create", "Leaf", "--parent", parent, "--silent")
	w.bd("defer", parent, "--until", "2099-12-15")
	w.script("claude", noPlugins+`sed -n 's/^Build bead \([^ ]*\).*/\1/p' >> "$WORLD/built"`)
	got, err := w.sdlc("", "sweep")
	if err != nil {
		t.Fatalf("the sweep failed: %v\n%s", err, got)
	}
	if b, _ := os.ReadFile(w.dir + "/built"); string(b) != first+"\n" {
		t.Errorf("the sweep built %q, want %s alone, not %s or %s", b, first, leaf, grandchild)
	}
	// bd ready leaves out the leaf, so only its epic's line names it
	// (TestPickBeadEpicHeldBy); bd ready offers the grandchild.
	for _, want := range []string{
		parent + " Parent: skipped, deferred to 2099-12-15\n",
		grandchild + " Grandchild: skipped, its ancestor " + parent + " is deferred to 2099-12-15\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the sweep did not say %q:\n%s", want, got)
		}
	}
	// status offers neither the grandchild nor the leaf to build
	st, err := w.sdlc("", "status")
	if err != nil {
		t.Fatalf("status failed: %v\n%s", err, st)
	}
	if strings.Contains(st, "to build: "+grandchild) || strings.Contains(st, "to build: "+leaf) {
		t.Errorf("status offers a bead under deferred %s to build:\n%s", parent, st)
	}
}

// usageLimited is a fake claude that ends as one at its usage limit does. Its
// line is the one a session printed on 2026-12-19 (claude 2.1.353); no
// contract test holds it, as only a spent account prints it.
const (
	usageSays    = "You've hit your weekly limit · resets 9pm (America/New_York) · out of usage credits"
	usageLimited = `printf '%s\n' '{"type":"assistant","message":{"content":[{"type":"text","text":"You'"'"'ve hit your weekly limit · resets 9pm (America/New_York) · out of usage credits"}]}}'
exit 1
`
)

// A builder that hits claude's usage limit ends the sweep, with one line that
// names the limit and its reset: no second bead is started, and neither bead
// is marked stopped or failed, so the next sweep builds both (sdlc-e5pl). What
// the builder had changed is kept for the next one.
func TestScenarioSweepStopsAtUsageLimit(t *testing.T) {
	for name, work := range map[string]string{"at once": "", "mid work": "echo x >> main.go\n"} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			epic, first := w.epic()
			second := w.bd("create", "Two", "--silent")
			w.script("claude", noPlugins+"cat > /dev/null\necho x >> \"$WORLD/built\"\n"+work+usageLimited)
			got, err := w.sdlc("", "sweep", "--builders", "1")
			built, _ := os.ReadFile(w.dir + "/built")
			if err != nil || string(built) != "x\n" || !strings.HasSuffix(strings.TrimSpace(got), "\n"+usageLimit+": "+usageSays) {
				t.Fatalf("want one builder, then an end that names the limit; got %v, builders %q:\n%s", err, built, got)
			}
			var p progress
			data, err := os.ReadFile(w.dir + "/" + w.status())
			must(t, err)
			must(t, json.Unmarshal(data, &p))
			for _, d := range p.Done {
				if d.Outcome != "waiting" {
					t.Errorf("%s is recorded %s, want waiting", d.ID, d.Outcome)
				}
			}
			for _, id := range []string{first, second} {
				b := w.bd("show", id, "--json")
				if !strings.Contains(b, `"status": "open"`) || strings.Contains(b, stoppedTwice) || strings.Contains(b, `"assignee"`) {
					t.Errorf("%s is not left open and free:\n%s", id, b)
				}
			}
			status, err := w.sdlc("", "status", epic)
			if err != nil || strings.Contains(status, "stopped") {
				t.Errorf("sdlc status calls %s stopped: %v\n%s", first, err, status)
			}
			notes := w.bd("comments", first, "--json") + w.bd("comments", second, "--json")
			if kept := strings.Contains(notes, "so not counted: it changed main.go, kept on "); kept != (work != "") || strings.Contains(notes, " of 2") {
				t.Errorf("the notes on the beads:\n%s", notes)
			}
			w.script("claude", noPlugins+"cat >> \"$WORLD/prompts\"\n")
			if got, err = w.sdlc("", "sweep", "--builders", "1"); err != nil {
				t.Fatalf("%v\n%s", err, got)
			}
			prompts, _ := os.ReadFile(w.dir + "/prompts")
			for _, id := range []string{first, second} {
				if !strings.Contains(string(prompts), "Build bead "+id+" ") {
					t.Errorf("the next sweep did not build %s:\n%s", id, got)
				}
			}
			if told := strings.Contains(string(prompts), "Its note: "+usageLimit); told != (work != "") {
				t.Errorf("the next builder told of kept work: %v\n%s", told, prompts)
			}
		})
	}
}

// A PR's fix that hits the usage limit does not count toward its two stops
// and leaves nothing for dk; a sweep that builds nothing ends on the limit
// too (sdlc-e5pl).
func TestScenarioSweepFixAtUsageLimit(t *testing.T) {
	for name, work := range map[string]string{
		"not committed": "",
		"not pushed":    "git commit -q --no-verify -am 'fix: x'\n", // its next builder is told to push it
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.branch()
			w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
			w.write("gh/pr-view-5", strings.Replace(pull(5, ""), "SUCCESS", "FAILURE", 1))
			w.script("claude", noPlugins+"cat > \"$WORLD/prompt\"\necho x >> main.go\n"+work+usageLimited)
			for i := range 3 { // a third fix runs only while none counts
				_ = os.Remove(w.dir + "/prompt")
				got, err := w.sdlc("", "sweep", "-t", "0")
				prompt, _ := os.ReadFile(w.dir + "/prompt")
				if err != nil || len(prompt) == 0 || strings.Contains(got, "left for dk") || !strings.HasSuffix(strings.TrimSpace(got), "\n"+usageLimit+": "+usageSays) {
					t.Fatalf("sweep %d: %v, prompt %q\n%s", i+1, err, prompt, got)
				}
				if told := strings.Contains(string(prompt), "An earlier builder was stopped"); told != (i > 0) {
					t.Errorf("sweep %d: told of the kept work: %v", i+1, told)
				}
			}
		})
	}
}

// A triage that hits the usage limit leaves its bead untriaged, so the next
// sweep triages it rather than leave it for dk (sdlc-e5pl).
func TestScenarioSweepTriageAtUsageLimit(t *testing.T) {
	w := newWorld(t)
	epic, bead := w.epic()
	w.bd("update", bead, "--add-label", stoppedTwice)
	w.bd("comments", "add", bead, "stopped at the time limit, 2 of 2: it changed nothing.")
	w.script("claude", noPlugins+"cat > /dev/null\necho x >> \"$WORLD/ran\"\necho '{\"type\":\"result\",\"total_cost_usd\":0.5}'\n"+usageLimited)
	for i := range 2 {
		got, err := w.sdlc("", "sweep", epic)
		ran, _ := os.ReadFile(w.dir + "/ran")
		if err != nil || strings.Count(string(ran), "x") != i+1 || !strings.HasSuffix(strings.TrimSpace(got), usageLimit+": "+usageSays) {
			t.Fatalf("sweep %d: %v, runs %q\n%s", i+1, err, ran, got)
		}
		if b := w.bd("show", bead, "--json"); strings.Contains(b, `"`+triaged+`"`) {
			t.Errorf("sweep %d left the bead labelled triaged:\n%s", i+1, b)
		}
	}
	if out, err := w.sdlc("", "--outcomes"); err != nil || !strings.Contains(out, "triage runs: 2, 0 settled, 0 escalated to dk, 2 ended by the usage limit, $1.00") {
		t.Errorf("want the triages the limit ended counted as that, with their cost: %v\n%s", err, out)
	}
}

// A builder still being set up when another hits the usage limit is not
// started, and its bead too goes back open (sdlc-e5pl).
func TestScenarioSweepUsageLimitSideBySide(t *testing.T) {
	w := newWorld(t)
	ids := w.epics(nil, 1, 1)
	// the second builder reads its plugins until the first has hit the limit
	w.script("claude", `case "$*" in plugin*--json) if ! mkdir "$WORLD/first" 2>/dev/null; then
  touch "$WORLD/second"; i=0; while [ ! -e "$WORLD/hit" ] && [ $i -lt 300 ]; do sleep 0.1; i=$((i+1)); done; sleep 2; fi; echo '[]'; exit;; plugin*) exit;; esac
cat > /dev/null; echo x >> "$WORLD/built"
i=0; while [ ! -e "$WORLD/second" ] && [ $i -lt 300 ]; do sleep 0.1; i=$((i+1)); done; touch "$WORLD/hit"
`+usageLimited)
	got, err := w.sdlc("", "sweep", "--builders", "2")
	built, _ := os.ReadFile(w.dir + "/built")
	if err != nil || strings.Count(got, ": building, limit ") != 2 || string(built) != "x\n" || !strings.HasSuffix(strings.TrimSpace(got), "\n"+usageLimit+": "+usageSays) {
		t.Fatalf("want two beads picked and one claude run; got %v, %q\n%s", err, built, got)
	}
	for _, id := range ids {
		if b := w.bd("show", id, "--json"); !strings.Contains(b, `"status": "open"`) {
			t.Errorf("%s is not open:\n%s", id, b)
		}
	}
}
