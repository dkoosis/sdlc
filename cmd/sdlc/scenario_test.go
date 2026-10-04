package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The scenarios run the built sdlc in a scratch world: real git with an
// origin, real bd, and fakes for gh, snipe and loto ahead on PATH that answer
// from canned files and log what they were asked. The sweep's builder is a
// fake claude.

var sdlcBin, bdTemplate, gitConfig string

// TestMain builds sdlc once, and a checkout with bd set up (about 4s) that
// each world copies.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "sdlc-scenarios")
	if err != nil {
		panic(err)
	}
	sdlcBin, bdTemplate, gitConfig = filepath.Join(dir, "sdlc"), filepath.Join(dir, "template"), filepath.Join(dir, "gitconfig")
	if err := os.WriteFile(gitConfig, []byte("[user]\nname=a\nemail=a@b\n[init]\ndefaultBranch=main\n[commit]\ngpgsign=false\n[core]\nhooksPath=/dev/null\n"), 0o644); err != nil {
		panic(err)
	}
	for _, c := range [][]string{{"go", "build", "-o", sdlcBin, "."}, {"git", "init", "-q", bdTemplate}, {"bd", "init", "--quiet", "--setup-exclude", "--non-interactive"}} {
		cmd := exec.Command(c[0], c[1:]...)
		if c[0] == "bd" {
			cmd.Dir = bdTemplate
		}
		cmd.Env = append(os.Environ(), "HOME="+dir, "GIT_CONFIG_GLOBAL="+gitConfig)
		if out, err := cmd.CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "%s%v\n", out, err)
			os.Exit(1)
		}
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

var fakes = map[string]string{
	"gh": `echo "$*" >> "$WORLD/gh.log"
[ -e "$WORLD/gh/down" ] && { echo "gh: no network" >&2; exit 1; }
case "$1 $2" in
"pr list") f=pr-list-open; case "$*" in *--jq*) f=heads-$4;; *merged*) f=pr-list-merged;; esac;;
"pr view") f=pr-view-$3;;
"pr create") echo https://github.com/o/r/pull/9; exit 0;;
"api graphql") f=threads;;
*) exit 0;;
esac
cat "$WORLD/gh/$f" 2>/dev/null || echo '[]'`,
	"snipe": `f="$WORLD/snipe-risk-${3##*/}"; [ -e "$f" ] || f="$WORLD/snipe-risk"
[ "$1" = risk ] && exec cat "$f"
exit 0`,
	"loto": `exit 0`,
}

// world is a scratch checkout of origin with its own HOME, git config and PATH.
type world struct {
	t         *testing.T
	dir, work string
	env       []string
}

func newWorld(t *testing.T, withBD bool) *world {
	t.Helper()
	t.Parallel()
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	w := &world{t: t, dir: dir, work: dir + "/work"}
	w.env = append(os.Environ(), "WORLD="+dir, "HOME="+dir+"/home", "PATH="+dir+"/bin:"+os.Getenv("PATH"),
		"XDG_STATE_HOME="+dir+"/state", "CLAUDE_CONFIG_DIR="+dir+"/claude", "SDLC_VAULT="+dir+"/vault",
		"NO_COLOR=1", "GIT_CONFIG_GLOBAL="+gitConfig, "GIT_CONFIG_NOSYSTEM=1")
	must(t, os.MkdirAll(dir+"/home", 0o755))
	for name, script := range fakes {
		w.write("bin/"+name, "#!/bin/sh\n"+script+"\n")
		must(t, os.Chmod(dir+"/bin/"+name, 0o755))
	}
	w.write("gh/threads", `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[]}}}}}`)
	w.must(dir, "git", "init", "-q", "--bare", "origin.git")
	if withBD {
		w.must(dir, "cp", "-R", bdTemplate, "work")
		w.must(dir, "bd", "metrics", "off") // else bd's first run prints a notice
	} else {
		w.must(dir, "git", "init", "-q", "work")
	}
	w.git("remote", "add", "origin", dir+"/origin.git")
	w.write("work/main.go", "package main\n")
	w.must(w.work, "git", "add", "-A")
	w.must(w.work, "git", "commit", "-q", "-m", "one")
	w.must(w.work, "git", "push", "-q", "-u", "origin", "main")
	return w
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

var escapes = regexp.MustCompile("\x1b\\[[0-9;]*m")

// sdlc runs the binary in the checkout; the banner's bold is dropped.
func (w *world) sdlc(stdin string, args ...string) (string, error) {
	out, err := w.run(w.work, stdin, sdlcBin, args...)
	return escapes.ReplaceAllString(out, ""), err
}

// branch pushes a branch that changes cmd/x.go, and goes back to main.
func (w *world) branch(name string) {
	w.t.Helper()
	w.git("switch", "-q", "-c", name)
	w.write("work/cmd/x.go", "package main\n// "+name+"\n")
	w.git("add", "-A")
	w.git("commit", "-q", "-m", name)
	w.git("push", "-q", "-u", "origin", name)
	w.git("switch", "-q", "main")
}

// calls is what the fake gh was asked, one line a call.
func (w *world) calls() string {
	b, _ := os.ReadFile(w.dir + "/gh.log")
	return string(b)
}

// epic opens an epic at stage with one bead to build, and returns both ids.
func (w *world) epic(stage string) (epic, bead string) {
	epic = w.bd("create", "Ship it", "-t", "epic", "--description", "Goal: x.\nNorth Star measure: m", "--silent")
	w.bd("update", epic, "--status", "in_progress")
	w.bd("set-state", epic, "stage="+stage, "--reason", "test")
	return epic, w.bd("create", "Build it", "--parent", epic, "--silent")
}

const green = `[{"status":"COMPLETED","conclusion":"SUCCESS"}]`

// pull is PR n as gh prints it: green, on branch feat, changing cmd/x.go;
// extra, a string of `,"field":value`, overrides.
func pull(n int, extra string) string {
	return fmt.Sprintf(`{"number":%d,"title":"feat: x","headRefName":"feat","statusCheckRollup":%s,"files":[{"path":"cmd/x.go","additions":60}]%s}`, n, green, extra)
}

func riskJSON(s string) string { return `{"results":[{"score":` + s + `,"degraded":false}]}` }

func TestBannerScenarios(t *testing.T) {
	w := newWorld(t, true)
	epic, bead := w.epic("build")
	w.write("vault/projects/"+filepath.Base(w.dir)+"/work/NORTH_STAR.md", "★ keep sessions pointed at dk's goal\n")
	for _, tt := range []struct{ name, stage, open, want string }{
		{"a bead is ready: start it", "build", "[]", "Ship it (0/1) " + epic + "\n  ▪ discover  ▪ plan  ▪ build  ▫ test  ▫ ship  ▫ learn\n\n▶ Next (build): start " + bead},
		{"a green PR is open: merge it first", "", "[" + pull(7, "") + "]", "◇ #7 feat: x · CI green\n\n▶ Next (ship): merge #7: bin/sdlc merge 7"},
		{"CI is failing: fix it", "", "[" + pull(7, `,"statusCheckRollup":[{"conclusion":"FAILURE"}]`) + "]", "▶ Next (build): fix CI on #7"},
		{"every bead is in a PR: the epic moves to test", "", "[" + pull(7, `,"headRefName":"`+bead+`-x","statusCheckRollup":[]`) + "]", "▶ Next (test): move the epic to test"},
		{"beads are made: ask whether the epic still aligns", "plan", "[]", "  ask: does this epic still move the North Star measure: m?"},
	} {
		if tt.stage != "" {
			w.bd("set-state", epic, "stage="+tt.stage, "--reason", "test")
		}
		w.write("gh/pr-list-open", tt.open)
		if got, err := w.sdlc(""); err != nil || !strings.Contains(got, tt.want) || !strings.Contains(got, "▌ ★ keep sessions pointed at dk's goal") {
			t.Errorf("%s: got %v\n%s\nwant %q", tt.name, err, got, tt.want)
		}
	}
	w.bd("set-state", epic, "stage=build", "--reason", "test")
	w.write("gh/pr-list-open", "[]")
	w.write("gh/pr-list-merged", `[{"number":3,"title":"feat: built","body":"Closes: `+bead+`\n"}]`)
	if got, _ := w.sdlc(""); !strings.Contains(got, "▶ Next (ship): close "+bead+": bd close "+bead+" --reason 'Merged as PR 3: feat: built'") {
		t.Errorf("a merged PR closes an open bead: got\n%s", got)
	}
	w.write("gh/down", "")
	if got, err := w.sdlc(""); err != nil || !strings.Contains(got, "! GitHub unavailable: gh: no network") || !strings.Contains(got, "start "+bead) {
		t.Errorf("gh is down: got %v\n%s", err, got)
	}
	got, err := w.sdlc("", "--hook")
	if err != nil || !strings.Contains(got, `"systemMessage"`) || !strings.Contains(got, "run the command that shows it") {
		t.Errorf("--hook in a bd repo: got %v\n%s", err, got)
	}
	if got, err := w.run(w.dir, "", sdlcBin, "--hook"); err != nil || strings.Contains(got, "systemMessage") || !strings.Contains(got, "give its title") {
		t.Errorf("--hook outside a repo: got %v\n%s", err, got)
	}
}

func TestMergeScenarios(t *testing.T) {
	for _, tt := range []struct{ name, pr, threads, risk, refused string }{
		{"green and quiet: merged", pull(7, ""), "", "", ""},
		{"CI failing: refused", pull(7, `,"statusCheckRollup":[{"status":"COMPLETED","conclusion":"FAILURE"}]`), "", "", "CI is failing: gh pr checks 7"},
		{"changes requested: refused", pull(7, `,"reviewDecision":"CHANGES_REQUESTED"`), "", "", "a reviewer asked for changes"},
		{"it changes the spec: dk reviews it", pull(7, `,"files":[{"path":"SPEC.md"}]`), "", "", "dk reviews and merges"},
		{"snipe scores it high: dk reviews it", pull(7, ""), "", riskJSON("0.4"), "dk reviews and merges"},
		{"snipe scores it medium, no review: ask cubic", pull(7, ""), "", riskJSON("0.30"), "snipe scores it 0.30 and it changes 60 lines of code: ask cubic to review #7"},
		{"snipe scores it medium, cubic reviewed: merged", pull(7, `,"reviews":[{"author":{"login":"cubic-dev-ai"}}]`), "", riskJSON("0.30"), ""},
		{"snipe could not score it: merged on green CI", pull(7, ""), "", `{"results":[{"score":null,"degraded":true,"note":"index is stale"}]}`, ""},
		{"a finding with no reply: refused", pull(7, ""), finding(false, "cubic-dev-ai"), "", "the finding on cmd/x.go by cubic-dev-ai has no reply"},
		{"a finding replied to: merged", pull(7, ""), finding(false, "cubic-dev-ai", "dkoosis"), "", ""},
		{"a finding resolved: merged", pull(7, ""), finding(true, "cubic-dev-ai"), "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t, false)
			w.branch("feat")
			w.write("gh/pr-view-7", tt.pr)
			if tt.threads != "" {
				w.write("gh/threads", tt.threads)
			}
			w.write("snipe-risk", tt.risk)
			got, err := w.sdlc("", "merge", "7")
			merged := strings.Contains(w.calls(), "pr merge 7 --squash --delete-branch")
			if tt.refused == "" && (err != nil || !merged) || tt.refused != "" && (err == nil || merged || !strings.Contains(got, tt.refused)) {
				t.Errorf("got %v, merged %v\n%s\nwant it refused with %q", err, merged, got, tt.refused)
			}
		})
	}
}

// finding is a canned review thread on cmd/x.go, by logins in order.
func finding(resolved bool, logins ...string) string {
	var nodes []string
	for _, l := range logins {
		nodes = append(nodes, `{"author":{"login":"`+l+`"}}`)
	}
	return fmt.Sprintf(`{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":%v,"path":"cmd/x.go","comments":{"nodes":[%s]}}]}}}}}`, resolved, strings.Join(nodes, ","))
}

func TestMergeClosesItsBead(t *testing.T) {
	w := newWorld(t, true)
	_, bead := w.epic("ship")
	w.branch("feat")
	w.write("gh/pr-view-7", pull(7, `,"body":"What.\n\nCloses: `+bead+`\n"`))
	w.git("push", "-q", "origin", "feat:main") // GitHub squashes the PR into main
	if got, err := w.sdlc("", "merge", "7"); err != nil || got != "merged #7 feat: x; main is fast-forwarded\nclosed "+bead {
		t.Fatalf("got %v\n%s", err, got)
	}
	if _, err := os.Stat(w.work + "/cmd/x.go"); err != nil {
		t.Error("main was not fast-forwarded to origin/main")
	}
	if got := w.bd("show", bead, "--json"); !strings.Contains(got, `"status": "closed"`) {
		t.Errorf("the bead it closes is still open: %s", got)
	}
}

func TestShipScenarios(t *testing.T) {
	const shape = "## Goal\n\nNorth Star measure: m\n\n## What\n\nNot: n\n\n## Acceptance Criteria\n\n- [x] ship refuses a bad title. `TestShip`\n"
	t.Run("ship pushes the branch and opens its PR with the bead on a Closes line", func(t *testing.T) {
		w := newWorld(t, true)
		_, bead := w.epic("build")
		w.bd("update", bead, "--acceptance", "ship refuses a bad title.")
		w.git("switch", "-q", "-c", bead+"-ship")
		got, err := w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship opens PRs")
		if err != nil || got != "https://github.com/o/r/pull/9" || !strings.Contains(w.calls(), "pr create --head "+bead+"-ship --title feat: ship opens PRs --body "+shape) || !strings.Contains(w.calls(), "\nCloses: "+bead) {
			t.Errorf("got %v\n%s\ncalls:\n%s", err, got, w.calls())
		}
		if heads := w.git("ls-remote", "--heads", "origin", bead+"-ship"); heads == "" {
			t.Error("the branch was not pushed")
		}
		w.write("gh/pr-list-open", `[{"number":9}]`)
		if got, err := w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship opens PRs"); err != nil || got != "pushed "+bead+"-ship to #9" || strings.Count(w.calls(), "pr create") != 1 {
			t.Errorf("run again with the PR open: got %v\n%s", err, got)
		}
	})
	t.Run("ship refuses what it must not open", func(t *testing.T) {
		w := newWorld(t, true)
		_, bead := w.epic("build")
		w.bd("update", bead, "--acceptance", "ship pushes the branch.")
		for _, tt := range []struct{ name, branch, title, body, closes, want string }{
			{"a title with a scope", "x", "feat(ship): x", shape, "none", "not in the house style"},
			{"main", "main", "feat: x", shape, "none", "not main"},
			{"a body out of shape", "x", "feat: x", "## Goal\n", "none", `lacks the line "North Star measure:"`},
			{"a body that drops an acceptance clause", "x", "feat: x", shape, bead, "ship pushes the branch."},
		} {
			w.git("switch", "-q", "-C", tt.branch)
			if got, err := w.sdlc(tt.body, "ship", "--closes", tt.closes, "--title", tt.title); err == nil || !strings.Contains(got, tt.want) || strings.Contains(w.calls(), "pr create") {
				t.Errorf("%s: got %v\n%s\nwant a refusal with %q", tt.name, err, got, tt.want)
			}
		}
	})
}

func TestSweepScenarios(t *testing.T) {
	t.Run("a sweep merges, asks the bot, skips a draft and builds the next bead", func(t *testing.T) {
		w := newWorld(t, true)
		_, bead := w.epic("build")
		w.branch("feat")
		w.branch("feat6")
		w.write("gh/pr-list-open", `[{"number":6,"isDraft":false},{"number":5,"isDraft":false},{"number":4,"isDraft":true}]`)
		w.write("gh/pr-view-5", pull(5, `,"title":"feat: five"`))
		w.write("gh/pr-view-6", pull(6, `,"title":"feat: six","headRefName":"feat6"`))
		w.write("snipe-risk-feat6", riskJSON("0.30"))
		w.write("gh/pr-list-built", `[{"number":8,"headRefName":"`+bead+`-it"}]`)
		w.write("bin/claude", "#!/bin/sh\ncat > \"$WORLD/prompt\"\ngit switch -q -c "+bead+"-it\ngit commit -q --allow-empty -m built\ncp \"$WORLD/gh/pr-list-built\" \"$WORLD/gh/pr-list-open\"\n")
		must(t, os.Chmod(w.dir+"/bin/claude", 0o755))
		got, err := w.sdlc("", "sweep")
		want := "#5 feat: five: merged\n#6 feat: six: asked cubic: snipe scores it 0.30 and it changes 60 lines of code\n" + bead + " Build it: shipped as #8\nno bead left to build"
		if err != nil || got != want {
			t.Errorf("got %v\n%s\nwant\n%s", err, got, want)
		}
		for _, call := range []string{"pr merge 5 --squash", `pr comment 6 --body @cubic-dev-ai review this PR`} {
			if !strings.Contains(w.calls(), call) {
				t.Errorf("gh was not asked %q; calls:\n%s", call, w.calls())
			}
		}
		if p, _ := os.ReadFile(w.dir + "/prompt"); !strings.Contains(string(p), "bin/sdlc ship --closes "+bead) {
			t.Errorf("the builder was not told to ship the bead: %s", p)
		}
		if br := w.git("branch", "--show-current"); br != "main" {
			t.Errorf("the sweep left the checkout on %s", br)
		}
	})
	t.Run("a sweep stops at a builder that leaves changes, and starts only on a clean checkout", func(t *testing.T) {
		w := newWorld(t, true)
		_, bead := w.epic("build")
		w.write("bin/claude", "#!/bin/sh\necho x > stray\n")
		must(t, os.Chmod(w.dir+"/bin/claude", 0o755))
		got, err := w.sdlc("", "sweep")
		if want := bead + " Build it: no PR opened, see " + w.dir + "/state/sdlc/sweep/" + bead + ".log; stopped: the builder left uncommitted changes"; err != nil || !strings.HasSuffix(got, want) {
			t.Errorf("got %v\n%s\nwant it to end %q", err, got, want)
		}
		if got, err := w.sdlc("", "sweep"); err == nil || !strings.Contains(got, "a sweep starts clean") {
			t.Errorf("a dirty checkout: got %v\n%s", err, got)
		}
	})
}

// Wrap leaves the checkout matching origin/main: it removes a branch whose
// PR merged or whose upstream is gone and a leftover worktree, and keeps and
// names a stash, an unpushed branch, a merged branch with new commits, a
// dirty worktree and a detached commit.
func TestWrapScenarios(t *testing.T) {
	w := newWorld(t, true)
	epic, _ := w.epic("build")
	heads := map[string]string{}
	for _, b := range []string{"gone", "held", "merged", "reused"} {
		w.git("switch", "-q", "-c", b, "main")
		if b == "merged" || b == "reused" {
			w.git("commit", "-q", "--allow-empty", "-m", b)
			heads[b] = w.git("rev-parse", b)
			w.write("gh/heads-"+b, heads[b])
		}
		w.git("push", "-q", "-u", "origin", b)
	}
	w.git("push", "-q", "origin", "--delete", "gone", "merged", "held")
	w.git("commit", "-q", "--allow-empty", "-m", "more")
	w.git("worktree", "add", "-q", w.dir+"/held", "held")
	w.git("worktree", "add", "-q", "--detach", w.dir+"/detached", "main")
	w.must(w.dir+"/detached", "git", "commit", "-q", "--allow-empty", "-m", "detached")
	w.git("worktree", "add", "-q", w.dir+"/leftover", "-b", "leftover", "main")
	w.git("switch", "-q", "-c", "unpushed", "main")
	w.git("commit", "-q", "--allow-empty", "-m", "not on GitHub")
	w.git("switch", "-q", "main")
	w.write("work/stashed", "x")
	w.git("add", "stashed")
	w.git("stash", "-q")
	w.git("switch", "-q", "-c", "tmp") // origin/main moves ahead of main
	w.git("commit", "-q", "--allow-empty", "-m", "two")
	w.git("push", "-q", "origin", "tmp:main")
	w.git("switch", "-q", "main")
	w.git("branch", "-q", "-D", "tmp")
	w.write("held/f", "x")
	got, err := w.sdlc("", "wrap")
	want := []string{"wrap " + epic, "bd lint: ", "removed: branch gone\n", "removed: branch merged\n", "removed: worktree " + w.dir + "/leftover\n", "removed: main moved to origin/main\n",
		"kept: stash ", "kept: branch unpushed: 1 commits", "kept: branch reused: 1 commits", "kept: uncommitted changes in worktree " + w.dir + "/held\n",
		w.dir + "/detached: 1 commits on no branch", "Answer, then run wrap again"}
	for _, x := range want {
		if err != nil || !strings.Contains(got, x) {
			t.Errorf("wrap with no answers: got %v\n%s\nwant %q", err, got, x)
		}
	}
	if n, k := strings.Count(got, "removed: "), strings.Count(got, "kept: "); n != 5 || k != 5 {
		t.Errorf("wrap printed %d removed and %d kept lines, want 5 and 5:\n%s", n, k, got)
	}
	branches := strings.Fields(w.git("branch", "--format=%(refname:short)"))
	for b, kept := range map[string]bool{"gone": false, "merged": false, "leftover": false, "unpushed": true, "reused": true, "held": true, "main": true} {
		if slices.Contains(branches, b) != kept {
			t.Errorf("branch %s kept = %v after wrap, want %v (branches %q)", b, !kept, kept, branches)
		}
	}
	if got, err := w.sdlc("", "wrap", "--next", "vsq.6", "--drop"); err == nil || !strings.Contains(got, "answer --where, --added, --aligned") {
		t.Errorf("blank answers: got %v\n%s", err, got)
	}
	answers := []string{"wrap", "--where", "PR 9 merged.", "--added", "a test.", "--aligned", "yes.", "--next", "vsq.6"}
	if got, err := w.sdlc("", answers...); err == nil || !strings.Contains(got, "save the work above to GitHub") {
		t.Errorf("work not on GitHub: got %v\n%s", err, got)
	}
	if got, err := w.sdlc("", append(answers, "--drop")...); err != nil || !strings.HasSuffix(got, "handoff written on "+epic) {
		t.Errorf("--drop: got %v\n%s", err, got)
	}
	got, _ = w.sdlc("")
	if !strings.Contains(strings.Join(strings.Fields(got), " "), "handoff: PR 9 merged. Added, removed or refused: a test. Still serves the North Star: yes") || // the banner wraps to the terminal's width
		strings.Contains(got, "vsq.6") {
		t.Errorf("the banner shows the handoff without its next: got\n%s", got)
	}
}
