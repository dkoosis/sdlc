package main

import (
	"bytes"
	"encoding/json"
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
	w.script("claude", noPlugins+`id=$(sed -n 's/^Build bead \([^ ]*\).*/\1/p')
echo "$id" >> "$WORLD/built"
(cd "$WORLD/work" && bd show "$id" --json) > "$WORLD/claimed-$id"
git switch -q -c built
git -C "$WORLD/work" branch --show-current > "$WORLD/head"`)
	if got, err := w.sdlc("", "sweep"); err != nil {
		t.Fatalf("the sweep failed: %v\n%s", err, got)
	}
	if b, _ := os.ReadFile(w.dir + "/built"); string(b) != left+"\n"+other+"\n" {
		t.Errorf("the sweep built %q, want %s and %s", b, left, other)
	}
	if got, _ := os.ReadFile(w.dir + "/claimed-" + other); !strings.Contains(string(got), `"assignee": "sweep-`) {
		t.Errorf("the sweep did not claim %s before it built it:\n%s", other, got)
	}
	if h, _ := os.ReadFile(w.dir + "/head"); string(h) != "main\n" {
		t.Errorf("the main checkout was on %q while the builder ran, want main", h)
	}
	if h := w.git("branch", "--show-current"); h != "main" {
		t.Errorf("the main checkout is on %q, want main", h)
	}
}

// A fetch that times out as the builder's worktree is made is run once
// more. A bead given up after both is built later in the same sweep, once;
// one whose fetches go on timing out is left for the next sweep
// (sdlc-8uy8).
func TestScenarioSweepRetriesATimedOutFetch(t *testing.T) {
	realGit, err := exec.LookPath("git")
	must(t, err)
	for name, tt := range map[string]struct {
		fails, gaveUp int
		built         bool
	}{
		"the first fetch times out":          {1, 0, true},
		"the retry times out too":            {2, 1, true},
		"every fetch times out: not endless": {99, 2, false},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			_, bead := w.epic()
			w.script("git", `if [ "$*" = "fetch -q origin +main:refs/remotes/origin/main" ]; then
  echo x >> "$WORLD/fetches"
  [ "$(wc -l < "$WORLD/fetches")" -le `+strconv.Itoa(tt.fails+1)+` ] && # the first is the sweep's own worktree's
    { echo "ssh: connect to host github.com port 22: Connection timed out" >&2; exit 128; }
fi
exec `+realGit+` "$@"`)
			w.script("claude", noPlugins+`touch "$WORLD/ran"`)
			got, err := w.sdlc("", "sweep")
			if err != nil {
				t.Fatalf("the sweep failed: %v\n%s", err, got)
			}
			if _, err := os.Stat(w.dir + "/ran"); (err == nil) != tt.built {
				t.Errorf("%s built = %v, want %v:\n%s", bead, err == nil, tt.built, got)
			}
			if n := strings.Count(got, "not built: "); n != tt.gaveUp {
				t.Errorf("the sweep gave the bead up %d times, want %d:\n%s", n, tt.gaveUp, got)
			}
		})
	}
}

func TestScenarioSweep(t *testing.T) {
	t.Run("merges and builds", sweepMergesAndBuilds)
	t.Run("a replay gates the merge", sweepReplayGatesMerge)
	// a builder's limit is --minutes, 90 by default, whatever -t has left
	// (sdlc-ism0.15); a bead's estimate neither sets it nor skips the bead
	// (sdlc-kmjg.8). The builder is told the limit it runs under
	// and the dollars, so it is not stopped at a limit it could not see
	// (sdlc-ho10).
	for name, tt := range map[string]struct {
		estimate string
		args     []string
		want     string
		told     string
	}{
		"no estimate gets 90 minutes": {"", nil, "Build it: building, limit 1h30m0s\n", `stops at 90 minutes or \$5,`},
		"an estimate sets no limit":   {"180", []string{"-t", "2h"}, "Build it: building, limit 1h30m0s\n", `stops at 90 minutes or \$5,`},
		"--minutes sets the limit":    {"60", []string{"--minutes", "10", "--dollars", "2.5"}, "Build it: building, limit 10m0s\n", `stops at 10 minutes or \$2\.50,`},
		"-t does not cut the limit":   {"", []string{"-t", "10m"}, "Build it: building, limit 1h30m0s\n", `stops at 90 minutes or \$5,`},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			_, bead := w.epic()
			if tt.estimate != "" {
				w.bd("update", bead, "--estimate", tt.estimate)
			}
			w.script("claude", noPlugins+"cat > \"$WORLD/prompt\"\n")
			got, err := w.sdlc("", append([]string{"sweep"}, tt.args...)...)
			if err != nil || !regexp.MustCompile(bead+" "+tt.want).MatchString(got) {
				t.Fatalf("got %v, want %q in:\n%s", err, tt.want, got)
			}
			if p, _ := os.ReadFile(w.dir + "/prompt"); !regexp.MustCompile(tt.told).Match(p) {
				t.Errorf("the builder was not told %q:\n%s", tt.told, p)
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
	for name, tt := range map[string]*struct {
		before, exit, comments string
		replay                 string // the Replay line, else one that runs before and exit
		clauses                string // the PR body's boxes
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
		// mnemd #1310: its replay exited 0 but the run its clauses asked for
		// never happened, and "met" was relayed as the bead's acceptance
		"a clause unticked on the PR is named": {exit: "0", clauses: "- [x] TestA passes.\n- [ ] A dated comment gives each arm's reading.\n- [ ] The comment names the verdict.\n- [ ] Replay: `x` (the sweep runs it)\n", ran: true, merged: true, want: "replay of @B@ exited 0, but #5 leaves 2 of its clauses unticked, first: A dated comment gives each arm's reading.; merged"},
		"a clause dk has decided is ticked":    {exit: "0", clauses: "- [ ] dk decides the name first.\n", comments: dkSaid + "dk decides the name first.: call it x", ran: true, merged: true, want: "replay of @B@ met; merged"},
		"one read from the PR is named too":    {exit: "0", clauses: "- [ ] A dated comment gives each arm's reading.\n", comments: "Replay of @B@ at @SHA@: met its criteria", merged: true, want: "replay of @B@ exited 0, but #5 leaves 1 of its clauses unticked, first: A dated comment gives each arm's reading.; merged"},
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
			view := strings.Replace(pullMedium(5, "Did it.\n\n"+tt.clauses+"\n## Pre-push review\n\nsonnet, $0.24: 0 findings, 0 fixed, 0 declined\n\nCloses: "+bead+"\n"), `"SUCCESS"}]`, `"SUCCESS"},{"context":"sdlc/review","state":"SUCCESS"}]`, 1)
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

// A bead with an open question to dk under it is not built until he has
// answered, and the sweep says it waits on him (sdlc-ak56).
func TestScenarioSweepSkipsBeadWithOpenQuestion(t *testing.T) {
	w := newWorld(t)
	epic, asked := w.epic()
	q := w.bd("create", "Which mailbox?", "--parent", asked, "--labels", "needs-dk", "--silent")
	if banner, err := w.sdlc(""); err != nil || !strings.Contains(banner, "ask dk "+q) {
		t.Errorf("the banner does not ask dk %s, open under %s (%v):\n%s", q, asked, err, banner)
	}
	// nobody claims it, so it does not hold its epic's other beads
	w.bd("update", asked, "--status", "in_progress")
	free := w.bd("create", "Free", "--parent", epic, "--silent")
	w.script("claude", noPlugins+`sed -n 's/^Build bead \([^ ]*\).*/\1/p' >> "$WORLD/built"`)
	got, err := w.sdlc("", "sweep")
	if b, _ := os.ReadFile(w.dir + "/built"); err != nil || string(b) != free+"\n" {
		t.Fatalf("the sweep built %q with %s open, want %s (%v):\n%s", b, q, free, err, got)
	}
	if !regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(asked) + ` .*waits on dk$`).MatchString(got) {
		t.Errorf("the sweep did not say %s of %s waits on dk:\n%s", asked, epic, got)
	}
	w.bd("update", asked, "--status", "open")
	w.bd("close", q)
	got, err = w.sdlc("", "sweep")
	if b, _ := os.ReadFile(w.dir + "/built"); err != nil || !strings.Contains(string(b), asked+"\n") {
		t.Errorf("the sweep built %q after the answer, want %s (%v):\n%s", b, asked, err, got)
	}
}

// the builder runs on opus unless --builder names another model, and a
// bead's model label names its own, so one sweep mixes models (sdlc-nx11);
// a model label that names no model, as cc-plugins' model:3 does, is not one
func TestScenarioSweepBuilderModel(t *testing.T) {
	for _, tt := range []struct{ label, want string }{
		{"", "haiku"},
		{"model:sonnet", "sonnet"},
		{"model:3", "haiku"},
	} {
		t.Run(tt.label, func(t *testing.T) {
			w := newWorld(t)
			_, bead := w.epic()
			if tt.label != "" {
				w.bd("label", "add", bead, tt.label)
			}
			w.write("gh/pr-list-open", `[]`)
			w.script("claude", `case "$*" in plugin*--json) echo '[]'; exit;; plugin*) exit;; esac
echo "$*" > "$WORLD/argv"
`)
			got, _ := w.sdlc("", "sweep", "--builder", "haiku")
			if a, _ := os.ReadFile(w.dir + "/argv"); !strings.Contains(string(a), "--model "+tt.want+" --max-budget-usd 5.00") {
				t.Errorf("the builder was not run on %s: %s", tt.want, a)
			}
			if !strings.Contains(got, bead+" Build it: "+tt.want+": ") {
				t.Errorf("the bead's line does not name %s:\n%s", tt.want, got)
			}
		})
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
	// its closing line names the PR, open though no step said why (sdlc-cnj4)
	if last := got[strings.LastIndex(got, "\n")+1:]; !strings.HasPrefix(last, "no bead left to build: #8") || !strings.Contains(last, "stopped at the time limit") || strings.Count(last, "#8") != 1 {
		t.Errorf("the closing line does not name #8 once, and why it is open:\n%s", got)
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
	if err != nil || !strings.Contains(got, "stopped at the time limit (600ms), see ") || !strings.Contains(got, ".log; it last said: Writing the test.; ") || !strings.Contains(got, "kept on "+branch) {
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
	if runs, _ := os.ReadFile(w.dir + "/state/sdlc/sweep/runs.jsonl"); !strings.Contains(string(runs), `"bead":"`+bead+`","outcome":"rescued"`) {
		t.Errorf("a bead stopped twice has no rescue recorded (sdlc-4o2t.4):\n%s", runs)
	}
	must(t, os.Remove(w.dir+"/prompt-"+branch))
	got, err = w.sdlc("", "sweep", "--minutes", "0.01")
	if _, ran := os.Stat(w.dir + "/prompt-" + branch); err != nil || ran == nil || !strings.Contains(got, bead+" Build it: skipped, stopped twice; build it in a session") {
		t.Errorf("third sweep: %v\n%s", err, got)
	}
}

// capped is a fake claude's end at its --max-budget-usd, $4.80 of it spent:
// a turn's result, then the one that names the cap, as sdlc-nryk's builder
// printed them on 2026-12-22 (claude's log). No contract test holds it, as
// the real one prints it only once a run has spent its cap.
const capped = `printf '%s\n' '{"type":"assistant","message":{"content":[{"type":"text","text":"Tests pass."}]}}' '{"type":"result","subtype":"success","total_cost_usd":3}' '{"type":"result","subtype":"error_max_budget_usd","is_error":true,"total_cost_usd":4.8}'
exit 1
`

// reviewed is a fake claude's tool result that holds the closing line of a
// review sdlc ship ran for it.
const reviewed = `echo '{"type":"user","message":{"content":[{"type":"tool_result","content":"review: $3.00 2m0s, opus: 0 findings"}]}}'
`

// A bead's line gives one total of its builder and every model read run for
// it, then the two parts; another PR's body in the log adds nothing, and a
// bead with no paid read has the one cost (sdlc-z5y1).
func TestScenarioSweepTotalsABead(t *testing.T) {
	result := func(text string) string {
		return string(marshalOrPanic(map[string]any{"type": "user", "message": map[string]any{"content": []any{map[string]any{"type": "tool_result", "content": text}}}})) + "\n"
	}
	reads := result("cold read: $0.06, fable: not flagged") +
		result("simplify: $1.63 3m2s, opus: cut 12 lines\nreview: $0.50 2m0s, gemini: 1 findings\nreview: $0.81 1m4s, lintbrush:dbt: 0 findings\nreview: $4.92 5m0s, opus: 0 findings")
	otherPR := result("## Pre-push review\n\ngemini, $0.50: 1 findings, 0 fixed, 0 declined, via cli\nsimplify opus, $0.51: cut 3 of 40 added lines")
	for name, tt := range map[string]struct{ log, want string }{
		"every read":             {reads, `s, \$12\.97: build \$5\.05, reviews \$7\.92\)`},
		"and another PR's body":  {reads + otherPR, `s, \$12\.97: build \$5\.05, reviews \$7\.92\)`},
		"no paid read":           {"", `s, \$5\.05\)`},
		"only another PR's body": {otherPR, `s, \$5\.05\)`},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			_, bead := w.epic()
			w.write("gh/pr-list-built", `[{"number":8,"state":"OPEN","headRefName":"`+bead+`-it"}]`)
			w.write("gh/pr-view-8", pull(8, ""))
			w.write("log", tt.log+`{"type":"result","subtype":"success","total_cost_usd":5.05}`+"\n")
			w.script("claude", noPlugins+`cp "$WORLD/gh/pr-list-built" "$WORLD/gh/pr-list-open"; cp "$WORLD/gh/pr-list-built" "$WORLD/gh/pr-list-all"
cat "$WORLD/log"`)
			got, err := w.sdlc("", "sweep")
			if err != nil || !regexp.MustCompile(`(?m)`+bead+` Build it: opus: shipped as #8 \([0-9ms]+`+tt.want+`$`).MatchString(got) {
				t.Errorf("want the bead's line to end %s: %v\n%s", tt.want, err, got)
			}
		})
	}
}

// A builder that ends with committed work, no PR and most of its cap spent,
// stopped by the cap or not, gets one run told only to check and ship the
// branch, capped at $2 or --dollars and counted under --total-dollars. A
// builder its cap stopped has its changes committed and its bead noted
// first, and the sweep goes on (sdlc-ug22).
func TestScenarioSweepShipsWhatACappedBuilderLeft(t *testing.T) {
	const (
		commits = "echo x >> main.go; git commit -qam built\n"
		done    = `echo '{"type":"result","subtype":"success","total_cost_usd":4.74}'` + "\n"
		ships   = `cp "$WORLD/gh/pr-list-built" "$WORLD/gh/pr-list-open"; cp "$WORLD/gh/pr-list-built" "$WORLD/gh/pr-list-all"
echo '{"type":"result","subtype":"success","total_cost_usd":1.5}'
`
		noPR = `echo half >> main.go
printf '%s\n' '{"type":"assistant","message":{"content":[{"type":"text","text":"A clause is not met."}]}}' '{"type":"result","subtype":"success","total_cost_usd":1.5}'
`
		noted  = "stopped at its cost cap, 1 of 2: it changed main.go, kept on "
		failed = "its ship run failed: it changed main.go, kept on "
	)
	for name, tt := range map[string]struct {
		builder, ship string
		args          []string
		cap           string   // the ship run's --max-budget-usd, "" for no run
		says          []string // in the sweep's output
		notes         []string // on the bead
	}{
		"stopped by its cap": {"echo x >> main.go\n" + capped, ships, nil, "2.00",
			[]string{": opus: shipped as #8 (", "s, $6.30)\n"}, []string{noted}},
		"stopped by its cap after a review": {"echo x >> main.go\n" + reviewed + capped, reviewed + ships, nil, "2.00",
			[]string{": opus: shipped as #8 (", "s, $12.30: build $6.30, reviews $6.00)\n"}, []string{noted}},
		"stopped by its cap after a review, little committed": {reviewed + capped, ships, nil, "",
			[]string{": opus: stopped at its cost cap ($5.00, reviews not counted), see ", ".log (", "s, $7.80: build $4.80, reviews $3.00); it last said: Tests pass."}, nil},
		"reviews cost more than half its cap, its build less": {commits + reviewed + strings.Replace(done, "4.74", "2.5", 1), ships, nil, "",
			[]string{": opus: no PR opened, see ", "s, $5.50: build $2.50, reviews $3.00)\n"}, nil},
		"near its cap, --dollars under 2": {commits + strings.Replace(done, "4.74", "1.4", 1), ships, []string{"--dollars", "1.5"}, "1.50",
			[]string{": opus: shipped as #8 ("}, nil},
		"stopped by its cap, not shipped": {"echo x >> main.go\n" + capped, noPR, nil, "2.00",
			[]string{": opus: stopped at its cost cap ($5.00, reviews not counted), see ", "; its ship run failed: it opened no PR, see ", "A clause is not met. (", "s, $6.30)"}, []string{noted, failed}},
		"the ship run stopped by its cap": {commits + done, "echo half >> main.go\n" + capped, nil, "2.00",
			[]string{"; its ship run failed: stopped at its cost cap ($2.00, reviews not counted), see "}, []string{failed}},
		"the ship run stopped by its cap once its PR opened": {commits + done, strings.SplitAfter(ships, "pr-list-all\"\n")[0] + capped, nil, "2.00",
			[]string{": opus: shipped as #8; its ship run stopped at its cost cap ($2.00, reviews not counted), see "}, nil},
		"its cost counts under --total-dollars": {commits + done, ships, []string{"--total-dollars", "11"}, "2.00",
			[]string{"shipped as #8", "no bead built: $4.76 left under --total-dollars, less than one builder's $5.00 cap"}, nil},
		"too little left under --total-dollars": {commits + done, ships, []string{"--total-dollars", "6"}, "",
			[]string{"; no ship run: $1.26 left under --total-dollars, less than one builder's $2.00 cap"}, nil},
		"little of its cap spent": {commits + strings.Replace(done, "4.74", "2.5", 1), ships, nil, "",
			[]string{": opus: no PR opened, see "}, nil},
		"nothing committed": {done, ships, nil, "", []string{": opus: no PR opened, see "}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			_, bead := w.epic()
			branch := bead + "-build-it"
			w.write("gh/pr-list-built", `[{"number":8,"state":"OPEN","headRefName":"`+branch+`"}]`)
			w.write("gh/pr-view-8", pull(8, ""))
			w.script("claude", noPlugins+`cat > "$WORLD/said"
if grep -q "^Check and ship the branch of bead `+bead+`" "$WORLD/said" && grep -q "sdlc ship --closes `+bead+` " "$WORLD/said"; then
echo "$*" | sed 's/.*--max-budget-usd //' >> "$WORLD/ship-runs"
`+tt.ship+`exit; fi
echo x >> "$WORLD/builders"
git switch -q `+branch+` 2>/dev/null || git switch -q -c `+branch+"\n"+tt.builder)
			got, err := w.sdlc("", append([]string{"sweep"}, tt.args...)...)
			if err != nil || strings.Contains(got, errLeft.Error()) {
				t.Fatalf("the sweep did not go on: %v\n%s", err, got)
			}
			want := ""
			if tt.cap != "" {
				want = tt.cap + "\n"
			}
			if runs, _ := os.ReadFile(w.dir + "/ship-runs"); string(runs) != want {
				t.Errorf("ship runs were capped at %q, want %q\n%s", runs, want, got)
			}
			for _, s := range tt.says {
				if !strings.Contains(got, s) {
					t.Errorf("the sweep did not say %q:\n%s", s, got)
				}
			}
			notes := w.bd("comments", bead, "--json")
			for _, n := range tt.notes {
				if !strings.Contains(notes, n+branch) {
					t.Errorf("no note %q on the bead: %s", n, notes)
				}
			}
			if !slices.Contains(tt.notes, failed) {
				return
			}
			if files := w.git("log", "-1", "--format=%s", "--name-only", branch); files != "wip: "+bead+" its ship run failed\n\nmain.go" {
				t.Errorf("the ship run's changes are not on the branch, whose last commit is %q", files)
			}
			if out, err := w.sdlc("", "--outcomes"); tt.builder != commits+done && (err != nil || !strings.Contains(out, "builder runs stopped at the limit: 1 of 2, $4.80, ")) {
				t.Errorf("--outcomes does not count the cost-cap stop: %v\n%s", err, out)
			}
			if !slices.Contains(tt.notes, noted) {
				return // one case's second sweep is enough
			}
			// the next sweep builds the bead again, and gives it no second ship run
			if got, err = w.sdlc("", append([]string{"sweep"}, tt.args...)...); err != nil {
				t.Fatalf("second sweep: %v\n%s", err, got)
			}
			runs, _ := os.ReadFile(w.dir + "/ship-runs")
			if builders, _ := os.ReadFile(w.dir + "/builders"); string(runs) != want || strings.Count(string(builders), "x") != 2 {
				t.Errorf("after two sweeps, builders %q and ship runs %q:\n%s", builders, runs, got)
			}
		})
	}
	// a sweep stopped during the ship run commits what that run changed, as
	// the bead goes back open and no later sweep would take it up
	t.Run("the sweep stopped", func(t *testing.T) {
		w := newWorld(t)
		_, bead := w.epic()
		w.script("claude", noPlugins+`if grep -q "^Check and ship the branch"; then echo half >> main.go; kill -TERM $PPID; sleep 10; exit; fi
git switch -q -c `+bead+"-build-it\necho x >> main.go\n"+capped)
		got, _ := w.sdlc("", "sweep") // a stopped sweep ends in error
		if !strings.Contains(got, "its ship run ended with the sweep; it changed main.go, kept on ") || strings.Contains(got, errLeft.Error()) {
			t.Fatalf("the ship run's changes were not kept:\n%s", got)
		}
		if msg := w.git("log", "-1", "--format=%s", bead+"-build-it"); msg != "wip: "+bead+" "+sweepEnded {
			t.Errorf("the branch's last commit is %q", msg)
		}
		if notes := w.bd("comments", bead, "--json"); strings.Contains(notes, shipFailed) {
			t.Errorf("the bead was denied another ship run:\n%s", notes)
		}
	})
	// a read of GitHub that fails is named: before the ship run, none starts;
	// after it, the bead is not said to have no PR, and stays claimed
	for name, tt := range map[string]struct{ builder, ship, says, status string }{
		"other repos unread":        {`touch "$WORLD/gh/elsewhere-fails"; `, "", "; no ship run: PRs in other repos unavailable: HTTP 502", "open"},
		"GitHub unread once it ran": {"", `touch "$WORLD/gh/lookups-fail"`, shipUnread + "its PR on GitHub not read: HTTP 502", statusInProgress},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			_, bead := w.epic()
			w.script("gh", `[ -e "$WORLD/gh/lookups-fail" ] && case "$*" in "pr list --state all --"*) echo 'HTTP 502' >&2; exit 1;; esac
[ -e "$WORLD/gh/elsewhere-fails" ] && case "$*" in "api graphql"*is:open*-repo:*) echo 'HTTP 502' >&2; exit 1;; esac
`+fakes["gh"])
			w.script("claude", noPlugins+`if grep -q "^Check and ship the branch"; then `+tt.ship+`
exit; fi
git switch -q -c `+bead+"-build-it\necho x >> main.go\n"+tt.builder+capped)
			got, _ := w.sdlc("", "sweep")
			if !strings.Contains(got, tt.says) {
				t.Errorf("the sweep did not say %q:\n%s", tt.says, got)
			}
			if notes := w.bd("comments", bead, "--json"); strings.Contains(notes, shipFailed) {
				t.Errorf("the bead was denied another ship run:\n%s", notes)
			}
			if b := w.bd("show", bead, "--json"); !strings.Contains(b, `"status": "`+tt.status+`"`) {
				t.Errorf("the bead is not %s:\n%s", tt.status, b)
			}
		})
	}
	// no ship run starts after the sweep says it starts no more builders
	t.Run("another builder left changes", func(t *testing.T) {
		w := newWorld(t)
		ids := w.epics([]string{"Dirty", "Capped"}, 1, 1)
		w.script("claude", noPlugins+`case "$(cat)" in *"(Capped)"*)
  i=0; while [ ! -e "$WORLD/dirty" ] && [ $i -lt 600 ]; do sleep 0.1; i=$((i+1)); done
  i=0; while "`+sdlcBin+`" status 2>&1 | grep -q "building `+ids[0]+`" && [ $i -lt 600 ]; do sleep 0.1; i=$((i+1)); done
  `+commits+done+`;;
*) i=0; while ! "`+sdlcBin+`" status 2>&1 | grep -q "building `+ids[1]+`" && [ $i -lt 600 ]; do sleep 0.1; i=$((i+1)); done
  echo x >> main.go; touch "$WORLD/dirty";;
esac`)
		got, _ := w.sdlc("", "sweep", "--builders", "2")
		if !strings.Contains(got, "the sweep starts no more builders") || !strings.Contains(got, "; no ship run: another builder left uncommitted changes") || strings.Contains(got, "checking and shipping") {
			t.Fatalf("a ship run started, or was not named as left out:\n%s", got)
		}
	})
	t.Run("fixing a PR", func(t *testing.T) { // its PR is open, so it gets no ship run
		w := newWorld(t)
		w.epic()
		w.branch()
		w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
		w.write("gh/pr-view-5", strings.Replace(pull(5, ""), "SUCCESS", "FAILURE", 1))
		w.script("claude", noPlugins+"cat > /dev/null; echo '// unsaved' >> main.go\n"+capped)
		got, err := w.sdlc("", "sweep", "-t", "0")
		if err != nil || !strings.Contains(got, "a wip commit on feat marks where it stopped") || strings.Contains(got, "ship run") {
			t.Fatalf("got %v\n%s", err, got)
		}
		if msg := w.git("log", "-1", "--format=%s", "feat"); msg != "wip: PR #5 stopped at its cost cap" {
			t.Errorf("the branch's last commit is %q", msg)
		}
	})
}

// A bead with no code left that waits only on a vault action is deferred by
// its first builder, which the builder's prompt tells it to do: the sweep
// says so, not that no PR opened, and the next sweep launches no builder on
// it until the date (sdlc-epeg; mnemd's mn-p8za.13 had builders launched on
// it again and again to report no PR).
func TestScenarioSweepBuilderDefersBeadThatWaitsOffRepo(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	w.script("claude", noPlugins+`cat > "$WORLD/prompt"
echo run >> "$WORLD/runs"
bd -C "`+w.work+`" defer `+bead+` --until 2099-01-02 --reason "waits on the garden pass" > /dev/null`)
	got, err := w.sdlc("", "sweep")
	prompt, _ := os.ReadFile(w.dir + "/prompt")
	if !strings.Contains(string(prompt), "bd defer "+bead+" --until") {
		t.Errorf("the builder was not told to defer a bead that waits off the repo:\n%s", prompt)
	}
	if err != nil || !strings.Contains(got, bead+" Build it: opus: deferred until 2099-01-02") || strings.Contains(got, "no PR opened") {
		t.Fatalf("first sweep: %v\n%s", err, got)
	}
	got, err = w.sdlc("", "sweep")
	if runs, _ := os.ReadFile(w.dir + "/runs"); err != nil || string(runs) != "run\n" {
		t.Errorf("second sweep ran a builder again (%q): %v\n%s", runs, err, got)
	}
}

// A builder fixing a PR, stopped at the time limit, leaves its work as a wip
// commit on the PR's branch, so the sweep goes on, and the next builder of
// that PR is told of it. After two, the sweep runs no builder on that PR and
// names it for a session (sdlc-4w9t). The first stop's line says a builder
// will try once more; only the second leaves the PR for dk (sdlc-0wdm).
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
			if !strings.HasSuffix(strings.TrimSpace(got), "marks where it stopped; a builder will try once more") || strings.Contains(got, "left for dk") {
				t.Errorf("the first stop does not say a builder will try once more:\n%s", got)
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
			if !strings.Contains(got, "left for dk: stopped at the time limit") || strings.Contains(got, "try once more") {
				t.Errorf("the second stop does not leave the PR for dk:\n%s", got)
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

// A fix stopped once, in the opening pass or a later one, is tried again in
// the same sweep, and its second stop frees its epic, so the epic's other
// bead still builds (sdlc-0wdm).
func TestScenarioSweepTriesStoppedFixAgain(t *testing.T) {
	failing := `[{"status":"COMPLETED","conclusion":"FAILURE"}]`
	for name, first := range map[string]string{"opening pass": failing, "later pass": `[{"status":"IN_PROGRESS","conclusion":""}]`} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.branch()
			epic := w.bd("create", "Notes", "-t", "epic", "--description", "Goal: y.\nNorth Star measure: m", "--silent")
			a := w.bd("create", "Note lists", "--parent", epic, "--silent")
			b := w.bd("create", "Note saves", "--parent", epic, "--silent")
			w.git("branch", "-m", "feat", a+"-lists")
			w.git("push", "-q", "origin", a+"-lists")
			w.write("gh/pr-list-open", `[{"number":5,"isDraft":false,"title":"feat: x","headRefName":"`+a+`-lists"}]`)
			p := strings.Replace(pull(5, ""), `"feat"`, `"`+a+`-lists"`, 1)
			w.write("gh/pr-view-5", strings.Replace(p, green, first, 1))
			if first != failing {
				w.write("gh/pr-view-5.next", strings.Replace(p, green, failing, 1))
			}
			w.script("claude", noPlugins+`p=$(cat); id=$(echo "$p" | sed -n 's/^Build bead \([^ ]*\).*/\1/p' | head -1)
[ -n "$id" ] && { echo "$id" >> "$WORLD/built"; bd close "$id" >/dev/null; exit 0; }
echo x >> "$WORLD/fixes"
`+capped)
			got, _ := w.sdlc("", "sweep", epic, "-t", "60s", "--replay", "1s")
			fixes, _ := os.ReadFile(w.dir + "/fixes")
			again, left := strings.Index(got, "; a builder will try once more\n"), strings.Index(got, "#5 feat: x: left for dk: stopped at its cost cap")
			if strings.Count(string(fixes), "x") != 2 || again < 0 || left < again {
				t.Errorf("want two fixes, the first tried again and the second left for dk; got %q:\n%s", fixes, got)
			}
			if built, _ := os.ReadFile(w.dir + "/built"); !strings.Contains(string(built), b+"\n") {
				t.Errorf("built %q, want %s once #5 is left for dk:\n%s", built, b, got)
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
	// long enough for a loaded machine to reach the sleep: a git killed as it
	// writes leaves its index.lock
	got, err := w.sdlc("", "sweep", "--minutes", "0.08")
	if err != nil || !strings.Contains(got, "it changed main.go, kept on "+branch) || strings.Contains(got, "not kept") || strings.Contains(got, "uncommitted") {
		t.Fatalf("got %v\n%s", err, got)
	}
	if subject := w.git("log", "-1", "--format=%s", branch); subject != "mine" {
		t.Errorf("the branch's last commit is %q", subject)
	}
}

// -t bounds when beads start: a sweep whose checks outlast it starts no
// builder, as it read -t's end again before the start (PR #805 review).
func TestScenarioSweepStartsNoneAfterItsEnd(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.script("claude", noPlugins+"cat > /dev/null\n")
	// the bead checks' bd ready sleeps past -t, so the loop's first check
	// passes and only the re-read after the checks can stop the start
	w.script("bd", `[ "$1" = ready ] && { sleep 2; touch "$WORLD/checked"; }; PATH=${PATH#"$WORLD/bin:"} exec bd "$@"`)
	got, err := w.sdlc("", "sweep", "-t", "1s")
	if _, checked := os.Stat(filepath.Join(w.dir, "checked")); err != nil || checked != nil || strings.Contains(got, "building, limit") || strings.TrimSpace(got) != "time's up, nothing merged in 1s" {
		t.Fatalf("got %v, bd ready ran: %v\n%s", err, checked == nil, got)
	}
}

// filedPRs starts a fake gh, or a stub builder, whose PRs are files:
// prs/open/N.json until a merge moves it to prs/merged. filePR, after it in
// a builder, opens one that is green and closes bead $id.
const filedPRs = `regen() { for s in open merged; do jq -s . "$WORLD"/prs/$s/*.json > "$WORLD/gh/pr-list-$s" 2>/dev/null || echo '[]' > "$WORLD/gh/pr-list-$s"; done
  jq -s . "$WORLD"/prs/*/*.json > "$WORLD/gh/pr-list-all" 2>/dev/null || echo '[]' > "$WORLD/gh/pr-list-all"; }
if [ "$1 $2" = "pr merge" ]; then mkdir -p "$WORLD/prs/merged"
  jq -c '.state="MERGED"|.mergedAt="2026-11-13T00:00:00Z"' "$WORLD/prs/open/$3.json" > "$WORLD/prs/merged/$3.json" && rm "$WORLD/prs/open/$3.json"; cp "$WORLD/prs/merged/$3.json" "$WORLD/gh/pr-view-$3"; regen; fi
`

const filePR = `n=$(( $(cat "$WORLD/next-pr" 2>/dev/null || echo 10) + 1 )); echo $n > "$WORLD/next-pr"; mkdir -p "$WORLD/prs/open"
title=$(bd show "$id" --json | jq -r '(if type=="array" then .[0] else . end).title')
jq -nc --argjson n $n --arg t "feat: $title" --arg b "Closes: $id" '{number:$n,title:$t,state:"OPEN",headRefName:("pr-\($n)"),baseRefName:"main",statusCheckRollup:[{status:"COMPLETED",conclusion:"SUCCESS"}],files:[{path:"cmd/x.go",additions:1}],body:$b}' > "$WORLD/prs/open/$n.json"
cp "$WORLD/prs/open/$n.json" "$WORLD/gh/pr-view-$n"; regen`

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
	w.script("gh", filedPRs+fakes["gh"])
	// the stub builder ships a PR per bead; ex-e.2 runs past the limit twice,
	// and ex-e.3's first builder hangs until the test kills the sweep
	w.script("claude", noPlugins+filedPRs+`p=$(cat); id=$(printf %s "$p" | sed -n '1s/^[A-Za-z]* [a-z]* \([^ ]*\) .*/\1/p')
result() { echo '{"type":"result","result":"done","total_cost_usd":'"$1"'}'; }
case "$p" in
"Triage bead "*) bd label remove "$id" stopped-twice >/dev/null; result 0.05; exit;;
"Check epic "*) bd close "$id" >/dev/null; result 0.02; exit;;
esac
grep -qs "Closes: $id\"" "$WORLD"/prs/*/*.json && echo "$id" >> "$WORLD/rebuilt"
echo "$id" >> "$WORLD/builds"
if [ "$id" = ex-e.2 ] && [ "$(grep -c ex-e.2 "$WORLD/builds")" -le 2 ]; then sleep 30; fi
if [ "$id" = ex-e.3 ] && [ ! -e "$WORLD/killed" ]; then echo $$ > "$WORLD/hung"; sleep 60; fi
`+filePR+`
result 0.10`)
	sweep := reaped(t, exec.Command(sdlcBin, "sweep", "ex-e", "--minutes", "0.05"))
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
	// ex-e.2 stopped twice, so its ledger records a rescue (sdlc-4o2t.4)
	runs, _ := os.ReadFile(w.dir + "/state/sdlc/sweep/runs.jsonl")
	var done []string
	for line := range strings.Lines(string(runs)) {
		var r runRecord
		must(t, json.Unmarshal([]byte(line), &r))
		done = append(done, r.Bead+" "+r.Outcome)
	}
	slices.Sort(done)
	if want := []string{"ex-e-check done", "ex-e.1 done", "ex-e.2 done", "ex-e.2 limit", "ex-e.2 limit", "ex-e.2 rescued", "ex-e.3 done", "triage-ex-e.2 settled"}; !slices.Equal(done, want) {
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

// -t is time without a merge, there to stop a stuck sweep (sdlc-l9ng): a
// merge inside it starts it again, whole, so a sweep that lands work goes on
// past its first end with beads left. A full -t with nothing merged stops
// it, a bead still ready, and its last line says so. So does --within's end.
func TestScenarioSweepTimeLimitIsTimeWithoutAMerge(t *testing.T) {
	for name, tt := range map[string]struct {
		args   []string
		naps   string // how the nth builder waits, ships or not
		builds int
		merges int
		last   string // "" where it turns on the machine's speed
	}{
		// the first merges inside -t; the second ends past -t's first end
		"a merge starts it again": {[]string{"-t", "30s"}, `1) sleep 6;; 2) till 31; exit 0;; *) exit 0;;`, 3, 1, ""},
		"nothing merged stops it": {[]string{"-t", "10s"}, `*) till 11; exit 0;;`, 1, 0, "time's up, nothing merged in 10s"},
		"--within stops it":       {[]string{"--within", "1ms"}, `*) ;;`, 0, 0, "time's up, its --within limit reached"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.epics(nil, 3)
			w.script("gh", filedPRs+fakes["gh"])
			w.script("claude", noPlugins+filedPRs+`till() { while [ $(date +%s) -lt $(( $(cat "$WORLD/began") + $1 )) ]; do sleep 0.2; done; }
p=$(cat); id=$(printf %s "$p" | sed -n '1s/^Build bead \([^ ]*\) .*/\1/p')
[ -n "$id" ] || exit 0
echo "$id" >> "$WORLD/builds"
case $(wc -l < "$WORLD/builds" | tr -d ' ') in `+tt.naps+` esac
`+filePR)
			w.write("began", strconv.FormatInt(time.Now().Unix(), 10))
			got, err := w.sdlc("", append([]string{"sweep"}, tt.args...)...)
			builds, _ := os.ReadFile(w.dir + "/builds")
			lines := strings.Split(got, "\n")
			if n := strings.Count(string(builds), "\n"); err != nil || n != tt.builds || strings.Count(w.calls(), "pr merge ") != tt.merges || tt.last != "" && lines[len(lines)-1] != tt.last {
				t.Errorf("built %d, want %d built, %d merged and the last line %q: %v\n%s", n, tt.builds, tt.merges, tt.last, err, got)
			}
		})
	}
}

// A sweep started in a checkout with edits, staged and not, and an untracked
// file runs from a worktree of its own at origin/main, removed as it ends,
// and leaves those files as they are, also when main moves in the very file
// edited: git then refuses to move the checkout, and the PR's line says so
// (sdlc-l9ng).
func TestScenarioSweepFromDirtyCheckout(t *testing.T) {
	for name, moved := range map[string]string{"main moves in another file": "other.go", "main moves in the edited file": "main.go"} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			_, bead := w.epic()
			w.branch()
			w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
			w.write("gh/pr-view-5", pull(5, ""))
			w.must(w.dir, "git", "clone", "-q", "-b", "main", w.dir+"/origin.git", "peer")
			w.write("peer/"+moved, "package main\n// moved\n")
			w.must(w.dir+"/peer", "git", "add", "-A")
			w.must(w.dir+"/peer", "git", "commit", "-q", "-m", "moved")
			w.must(w.dir+"/peer", "git", "push", "-q", "origin", "main")
			tip := w.must(w.dir+"/peer", "git", "rev-parse", "HEAD")
			files := map[string]string{"main.go": "package main\n// another session's edit\n", "staged.go": "package main\n// staged\n", "HANDOFF.md": "untracked\n"}
			for f, body := range files {
				w.write("work/"+f, body)
			}
			w.git("add", "staged.go")
			before := w.git("status", "--porcelain", "--", ".", ":!.claude") // builders' worktrees
			w.script("gh", `echo "$PWD $(git rev-parse HEAD)" >> "$WORLD/from"
`+fakes["gh"])
			w.script("claude", noPlugins+`cat > /dev/null; touch "$WORLD/built"`)
			got, err := w.sdlc("", "sweep")
			if err != nil || !strings.Contains(got, "#5 feat: x: merged") || !strings.Contains(got, bead+" Build it: building") || !exists(w.dir+"/built") {
				t.Fatalf("the sweep did not merge #5 and build %s: %v\n%s", bead, err, got)
			}
			if refused := strings.Contains(got, "main is not fast-forwarded"); refused != (moved == "main.go") {
				t.Errorf("said main was not fast-forwarded: %v\n%s", refused, got)
			}
			for f, body := range files {
				if b, err := os.ReadFile(w.work + "/" + f); err != nil || string(b) != body {
					t.Errorf("%s is now %q, %v", f, b, err)
				}
			}
			if after := w.git("status", "--porcelain", "--", ".", ":!.claude"); after != before {
				t.Errorf("git status was\n%s\nand is\n%s", before, after)
			}
			from, _ := os.ReadFile(w.dir + "/from")
			for l := range strings.Lines(string(from)) {
				if dir, at, _ := strings.Cut(strings.TrimSpace(l), " "); dir == w.work || at != tip {
					t.Fatalf("the sweep ran gh from %s at %s, want its own worktree at %s", dir, at, tip)
				}
			}
			if list := w.git("worktree", "list"); len(from) == 0 || strings.Contains(list, "sdlc-sweep-") {
				t.Errorf("the sweep left its worktree:\n%s", list)
			}
		})
	}
}
