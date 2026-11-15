package main

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

// healthClaude stands in for claude: lintbrush is installed in the world,
// and a review answers from $WORLD/answers/<review>, costing $1, and logs
// its argv, its review and the directory it ran in.
const healthClaude = `case "$*" in plugin*--json) printf '[{"id":"lintbrush@cc-plugins","version":"1","enabled":true,"installPath":"%s/lintbrush","scope":"user"}]' "$WORLD"; exit;; plugin*) exit;; esac
p=$(cat); echo "$*" >> "$WORLD/claude.argv"
case "$p" in *test-altitude.md*) r=altitude;; *test-effectiveness.md*) r=effectiveness;; *pass1-correctness.md*) r=pass1;; *arete*) r=arete;; esac
echo "$r $PWD" >> "$WORLD/claude.runs"
jq -cn --arg a "$(cat "$WORLD/answers/$r" 2>/dev/null || echo '{"findings":[]}')" '{type:"result",result:("Done.\n"+$a),total_cost_usd:1}'`

// TestScenarioHealth runs sdlc health over a tree of repos: only real code
// changes on main make a repo active, each review runs once under its
// budget in a scratch worktree, real findings land once under the health
// epic, arete waits 28 days, the cap stops the run, and sdlc status shows
// the repo's last line (R56).
func TestScenarioHealth(t *testing.T) {
	w := newWorld(t)
	w.script("claude", healthClaude)
	w.write("lintbrush/linters/test-altitude.md", "---\nname: test-altitude\nmodel: opus\n---\n")
	w.write("lintbrush/linters/test-effectiveness.md", "---\nname: test-effectiveness\nmodel: sonnet\n---\n")
	root, app := w.dir+"/projects", w.dir+"/projects/dk/app"
	lines := func(n int, prefix string) string { return prefix + strings.Repeat("// x\n", n) }
	repo := func(name, branch string, files map[string]string) {
		dir := root + "/dk/" + name
		w.must(w.dir, "mkdir", "-p", dir)
		w.must(dir, "git", "init", "-q", "-b", branch)
		for f, body := range files {
			w.write("projects/dk/"+name+"/"+f, body)
		}
		w.must(dir, "git", "add", "-A")
		w.must(dir, "git", "commit", "-q", "-m", "one")
	}
	w.must(w.dir, "mkdir", "-p", root+"/dk")
	w.must(w.dir, "cp", "-R", w.work, app) // its beads, and main.go's 1 line
	w.write("projects/dk/app/go.mod", "module app\n")
	w.write("projects/dk/app/go.sum", lines(200, ""))
	w.write("projects/dk/app/pkg/a/a.go", lines(100, ""))
	w.write("projects/dk/app/pkg/a/a_test.go", lines(30, ""))
	w.write("projects/dk/app/pkg/b/b.go", lines(5, ""))
	w.write("projects/dk/app/pkg/b/b_gen.go", lines(300, ""))
	w.write("projects/dk/app/.golangci-rules/r.go", lines(50, ""))
	w.write("projects/dk/app/docs/x.md", lines(500, ""))
	w.write("projects/dk/app/pkg/a/testdata/in.go", lines(500, ""))
	w.must(app, "git", "add", "-A")
	w.must(app, "git", "commit", "-q", "-m", "dk's week")
	w.write("projects/dk/app/pkg/c/c.go", lines(300, ""))
	w.must(app, "git", "add", "-A")
	w.must(app, "git", "-c", "user.name=dependabot[bot]", "-c", "user.email=49699333+dependabot[bot]@users.noreply.github.com", "commit", "-q", "-m", "bump")
	w.must(app, "git", "push", "-q", "origin", "main")
	repo("quiet", "main", map[string]string{"go.mod": "module q\n", "q.go": lines(10, "")})
	repo("web", "main", map[string]string{"app.ts": lines(150, "")})
	repo("nomain", "trunk", map[string]string{"go.mod": "module n\n", "n.go": lines(150, "")})
	repo("nobeads", "main", map[string]string{"go.mod": "module n\n", "n.go": lines(150, "")})
	repo("app-wt-1", "main", map[string]string{"x.go": lines(150, "")})
	w.must(w.dir, "mkdir", "-p", root+"/dk/notes")

	health := func(args ...string) string {
		t.Helper()
		out, err := w.run(app, "", sdlcBin, append([]string{"health", "--root", root}, args...)...)
		if err != nil {
			t.Fatalf("sdlc health %v: %v\n%s", args, err, out)
		}
		return out
	}
	skipped := `dk/app-wt-1: skipped, a worktree copy
dk/nobeads: skipped, no beads to file findings in (150 code lines changed)
dk/nomain: skipped, no main branch
dk/quiet: skipped, 10 code lines changed on main in 7 days, under 100
dk/web: skipped, not Go (150 code lines changed): lintbrush reviews Go only
`
	// pkg/c is the bot's and b_gen.go generated; docs, go.sum and testdata are not code; .golangci-rules is code but no package
	if got, want := health("--dry-run"), skipped+`dk/app: active, 186 code lines changed; would run test-altitude (./pkg/a), test-effectiveness (./pkg/a), bug-audit pass 1 (./pkg/a ./pkg/b ./.)
dk/app: arete due; would run arete (whole repo)
would spend at most $25.00; --dollars stops the run at $30.00`; got != want {
		t.Errorf("dry run:\n%s\nwant:\n%s", got, want)
	}
	if exists(w.dir + "/claude.runs") {
		t.Error("a dry run ran a review")
	}

	w.write("answers/altitude", `{"findings":[{"title":"pkg/a tests assert at run() and pin each internal step of the store, so they break on refactors","severity":"P2","where":"pkg/a/a_test.go:3","problem":"It pins an internal.","fix":"Move it up.","dk_question":""}]}`)
	w.write("answers/effectiveness", `{"findings":[{"title":"PKG/A TESTS ASSERT AT RUN() AND PIN EACH INTERNAL STEP OF THE STORE, SO THEY BREAK ON REFACTORS","severity":"P2","where":"pkg/a/a_test.go:3","problem":"p","fix":"f","dk_question":""},{"title":"a nit","severity":"P3"}]}`)
	w.write("answers/pass1", `{"findings":[{"title":"pkg/b cache drops a write","severity":"P1","where":"pkg/b/b.go:2","problem":"p","fix":"f","dk_question":"Keep the cache or drop it? I recommend drop."}]}`)
	w.write("answers/arete", "I ran out of budget before the report.")
	got := health()
	ids := regexp.MustCompile(`filed under (\S+) \((\S+), (\S+) needs dk\)`).FindStringSubmatch(got)
	if ids == nil {
		t.Fatalf("first run filed no beads:\n%s", got)
	}
	epic, plain, asked := ids[1], ids[2], ids[3]
	if want := skipped + fmt.Sprintf(`dk/app: active, 186 code lines changed; 3 reviews ran, 2 filed under %s (%s, %s needs dk), 1 already open, 1 P3 not filed ($3.00)
dk/app: arete; 1 review ran, no findings to file, arete gave no findings line, see %s ($1.00)`, epic, plain, asked, w.dir+"/state/sdlc/health/runs/app-arete.log"); got != want {
		t.Errorf("first run:\n%s\nwant:\n%s", got, want)
	}
	var made []bead
	must(t, json.Unmarshal([]byte(w.must(app, "bd", "list", "--all", "--json", "--limit", "0")), &made))
	beads := indexBeads(made)
	if e := beads[epic]; e.Title != healthEpic || e.Type != typeEpic {
		t.Errorf("the epic is %+v", e)
	}
	if b := beads[plain]; b.Parent != epic || needsDK(b) || !strings.Contains(b.Description, "Where: pkg/a/a_test.go:3") {
		t.Errorf("the finding's bead is %+v", b)
	}
	if b := beads[asked]; b.Parent != epic || !needsDK(b) || !strings.Contains(b.Acceptance, "I recommend drop") {
		t.Errorf("dk's finding's bead is %+v", b)
	}
	argv, _ := os.ReadFile(w.dir + "/claude.argv")
	for _, want := range []string{"--model opus --max-budget-usd 5.00", "--model sonnet --max-budget-usd 5.00", "--max-budget-usd 10.00", "--disallowedTools Edit Write"} {
		if !strings.Contains(string(argv), want) {
			t.Errorf("no review ran with %q:\n%s", want, argv)
		}
	}
	runs, _ := os.ReadFile(w.dir + "/claude.runs")
	if strings.Contains(string(runs), app+"\n") || strings.Count(w.must(app, "git", "worktree", "list"), "\n") != 0 {
		t.Errorf("a review ran in dk's checkout, or its worktree was left:\n%s", runs)
	}
	if got := w.must(app, sdlcBin, "status"); !strings.Contains(got, "health ("+time.Now().Format(time.DateOnly)+"): active, 186 code lines changed; 3 reviews ran, 2 filed") || !strings.Contains(got, "; arete; 1 review ran") {
		t.Errorf("status:\n%s", got)
	}

	// a second run files nothing again, the long title included, and arete,
	// though it failed, waits its 28 days
	if got, want := health(), skipped+"dk/app: active, 186 code lines changed; 3 reviews ran, nothing new filed, 3 already open, 1 P3 not filed ($3.00)"; got != want {
		t.Errorf("second run:\n%s\nwant:\n%s", got, want)
	}
	// the cap stops the run before a review it cannot pay for
	if got, want := health("--dollars", "1.5"), skipped+`dk/app: active, 186 code lines changed; 1 review ran, nothing new filed, 1 already open, not run: test-effectiveness, bug-audit pass 1 ($1.00)
stopped: $1.00 of the $1.50 cap spent; later repos not reviewed`; got != want {
		t.Errorf("capped run:\n%s\nwant:\n%s", got, want)
	}
	if argv, _ := os.ReadFile(w.dir + "/claude.argv"); !strings.HasSuffix(strings.TrimSpace(string(argv)), "--max-budget-usd 1.50") {
		t.Errorf("the capped review's budget was not what the cap had left:\n%s", argv)
	}
}
