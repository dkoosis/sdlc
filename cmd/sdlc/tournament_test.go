package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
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
	"unicode/utf8"
)

// tournamentClaude stands in for claude: a first bead's run files
// $WORLD/variants variant beads (3 unless set) under its epic, each with a
// hypothesis that the measure its prompt names goes up but the first $WORLD/unstated,
// and closes its bead, keeping its prompt; it fails with $WORLD/first.fails, and with
// $WORLD/doubt it labels its bead measure-in-doubt and closes it with that reason; variant N's
// title is "variant N, " and $WORLD/title-N when that is set. A builder logs
// the folder it ran in, its settings and its prompt, and for "variant N" runs
// $WORLD/variant-N.sh there and commits what it changed. Each costs $1.
const tournamentClaude = noPlugins + `p=$(cat); epic=$(printf %s "$p" | sed -n 's/^Epic: //p'); first=$(printf %s "$p" | sed -n 's/^First bead: //p')
if [ -n "$first" ]; then
  printf %s "$p" > "$WORLD/first.prompt"
  [ -e "$WORLD/first.fails" ] && exit 1
  [ -e "$WORLD/doubt" ] && { bd update "$first" --add-label measure-in-doubt >/dev/null; bd close "$first" --reason "$(cat "$WORLD/doubt")" >/dev/null; jq -cn '{type:"result",result:"Done.",total_cost_usd:1}'; exit 0; }
  n=$(cat "$WORLD/variants" 2>/dev/null || echo 3); i=0; m=$(printf %s "$p" | sed -n 's/.*Hypothesis: \(.*\) <up or down>.*/\1/p' | head -1)
  while [ "$i" -lt "$n" ]; do i=$((i+1)); d="Hypothesis: $m up, because it is variant $i."; [ "$i" -le "$(cat "$WORLD/unstated" 2>/dev/null || echo 0)" ] && d="what it changes"
    t="variant $i"; [ -e "$WORLD/title-$i" ] && t="variant $i, $(cat "$WORLD/title-$i")"
    bd create "$t" -t task --parent "$epic" --labels variant --description "$d" --silent >/dev/null; done
  bd close "$first" >/dev/null
else
  echo "$PWD" >> "$WORLD/builds"; printf %s "$p" > "$WORLD/variant.prompt"
  while [ $# -gt 0 ]; do [ "$1" = --settings ] && printf '%s\n' "$2" >> "$WORLD/settings"; shift; done
  n=$(printf %s "$p" | sed -n 's/^Build bead [^ ]* (variant \([0-9]*\)[),].*/\1/p')
  [ -e "$WORLD/variant-$n.sh" ] && { sh "$WORLD/variant-$n.sh" && git add -A && git commit -qm "variant $n"; }
fi
jq -cn '{type:"result",result:"Done.",total_cost_usd:1}'`

// tournamentWorld is a world whose repo projects/dk/app reads its measure
// offer precision at 40, against 60 on the ledger 30 days ago, with the
// evidence command cat evidence and the test bench sh bench.sh, which
// prints its paths, its held-back cases' path cases/held, and the score in
// offer.plain or, with HELD=1, offer.held (none committed, so the control
// cannot be scored until a test commits them); it holds an
// earlier tournament on that measure, closed with a measurement comment,
// and a row of another repo's. It returns the world, the root, the repo
// and a run of sdlc health.
func tournamentWorld(t *testing.T) (w *world, app, earlier string, health func(args ...string) string) {
	t.Helper()
	w = newWorld(t)
	w.script("claude", tournamentClaude)
	w.write("north-star.md", "---\nkind: project/north-star\nproject: app\n---\n★ **offers land**\n")
	root := w.dir + "/projects"
	app = root + "/dk/app"
	w.must(w.dir, "mkdir", "-p", root+"/dk")
	w.must(w.dir, "cp", "-R", w.work, app)
	w.write("projects/dk/app/Makefile", "northstar-readings:\n\t@cat readings\n")
	w.write("projects/dk/app/readings", "offer precision\t40\tup\t"+days(0)+"\tgit\tcat evidence\tsh bench.sh\n")
	w.write("projects/dk/app/evidence", "case 17: offered a plan dk had closed\n")
	w.write("projects/dk/app/bench.sh", benchScript)
	w.must(app, "git", "add", "-A")
	w.must(app, "git", "commit", "-q", "-m", "readings")
	w.must(app, "git", "push", "-q", "origin", "main") // a tournament starts from origin/main
	w.write("state/sdlc/health/readings.tsv", days(8)+"\t"+app+"\toffer precision\t60\tup\t"+days(8)+"\tgit\tcat evidence\tsh bench.sh\n")
	old := w.must(app, "bd", "create", "Tournament: offer precision, before", "-t", "epic", "--silent")
	w.must(app, "bd", "comments", "add", old, "measurement: offer precision 38 to 35 on the bench; the variant that cached offers lost")
	w.must(app, "bd", "close", old)
	earlier = app + "\t" + old + "\toffer precision\tabc123\tclosed\n" + w.dir + "/projects/dk/other\tot-1\tcost\tdef456\tclosed\n"
	w.write("state/sdlc/health/tournaments.tsv", earlier)
	releases := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(releases.Close)
	health = func(args ...string) string {
		t.Helper()
		out, err := w.run(w.work, "", sdlcBin, append([]string{"health", "--root", root, "--go-releases", releases.URL}, args...)...)
		if err != nil {
			t.Fatalf("sdlc health: %v\n%s", err, out)
		}
		return out
	}
	return w, app, earlier, health
}

// benchScript is tournamentWorld's test bench: sh bench.sh [measure].
const benchScript = `[ -n "$BENCH_PATHS" ] && { echo bench.sh; echo cases/; exit 0; }
[ -n "$HELD_PATH" ] && { echo cases/held; exit 0; }
[ -e hook ] && . ./hook
m=${1:-offer}
if [ -n "$HELD" ]; then cat "$m.held"; else cat "$m.plain"; fi
`

// tournamentEpics is the open epics labelled tournament in the repo at dir.
func tournamentEpics(t *testing.T, w *world, dir string) []bead {
	t.Helper()
	var epics []bead
	must(t, json.Unmarshal([]byte(w.must(dir, "bd", "list", "--type", "epic", "--label", "tournament", "--all", "--json", "--limit", "0")), &epics))
	return epics
}

// TestScenarioHealthNeedsHypotheses: a variant bead whose description names
// no hypothesis gets no builder; with too few left, the tournament closes
// and says so (R63).
func TestScenarioHealthNeedsHypotheses(t *testing.T) {
	w, app, _, health := tournamentWorld(t)
	w.write("unstated", "1")
	out := health()
	if !strings.Contains(out, "its first bead named 2 variants with a hypothesis, and 3 are needed; 1 named none") || exists(w.dir+"/builds") {
		t.Errorf("a variant with no hypothesis was let through, or a builder ran:\n%s", out)
	}
	for _, e := range tournamentEpics(t, w, app) {
		for title, b := range variantsOf(t, w, app, e.ID) { // the two with one close with the tournament
			if b.Status != statusClosed {
				t.Errorf("%s stays open: %+v", title, b)
			}
		}
	}
	if p, _ := os.ReadFile(w.dir + "/first.prompt"); !strings.Contains(string(p), "Hypothesis: offer precision <up or down>, because <why") {
		t.Errorf("the first bead is not told to name each variant's hypothesis:\n%s", p)
	}
}

// TestScenarioHealthStartsTournament: a repo whose worst measure names a test
// bench gets a tournament (R63): an epic charted to the North Star nug, a
// first bead run by claude that reads the evidence and the earlier
// tournament's measurement, three variant beads, and one builder for each
// in its own worktree on its own branch. --dry-run starts nothing, a second
// run starts no second tournament, and the earlier rows are kept.
func TestScenarioHealthStartsTournament(t *testing.T) {
	w, app, earlier, health := tournamentWorld(t)
	if out := health("--dry-run"); !strings.Contains(out, "dk/app: North Star: would start a tournament on offer precision.\n") {
		t.Errorf("--dry-run does not say what it would start:\n%s", out)
	}
	if len(tournamentEpics(t, w, app)) != 0 || exists(w.dir+"/first.prompt") || exists(w.dir+"/builds") {
		t.Fatal("--dry-run made an epic or ran claude")
	}
	out := health()
	epics := tournamentEpics(t, w, app)
	if len(epics) != 1 {
		t.Fatalf("want one tournament epic, got %v:\n%s", epics, out)
	}
	epic := epics[0].ID
	if want := "dk/app: North Star: tournament on offer precision started, " + epic + ": 4 variants.\n"; !strings.Contains(out, want) {
		t.Errorf("no line %q:\n%s", want, out)
	}
	var shown []struct {
		Metadata map[string]string `json:"metadata"`
	}
	must(t, json.Unmarshal([]byte(w.must(app, "bd", "show", epic, "--json")), &shown))
	if len(shown) != 1 || shown[0].Metadata["charter"] != "ns0001" {
		t.Errorf("the epic's charter metadata is not the North Star nug's id: %+v", shown)
	}
	prompt, _ := os.ReadFile(w.dir + "/first.prompt")
	for _, want := range []string{"case 17: offered a plan dk had closed", "measurement: offer precision 38 to 35", "It read 60 7 days ago and reads 40 now"} {
		if !strings.Contains(string(prompt), want) {
			t.Errorf("the first bead's prompt lacks %q:\n%s", want, prompt)
		}
	}
	var children []bead
	must(t, json.Unmarshal([]byte(w.must(app, "bd", "list", "--parent", epic, "--label", "variant", "--json", "--limit", "0")), &children))
	if len(children) != 3 {
		t.Errorf("want 3 variant beads, got %d", len(children))
	}
	builds := readLines(w.dir + "/builds")
	trees, branches := map[string]bool{}, map[string]bool{}
	for _, b := range builds {
		if !strings.HasPrefix(b[0], app+"/.claude/worktrees/") {
			t.Errorf("a builder ran outside the repo's worktrees: %s", b[0])
		}
		trees[b[0]] = true
		branches[w.must(b[0], "git", "branch", "--show-current")] = true
	}
	if len(builds) != 3 || len(trees) != 3 || len(branches) != 3 {
		t.Errorf("want 3 builders, each in its own worktree on its own branch: %v %v", builds, branches)
	}
	rows, _ := os.ReadFile(w.dir + "/state/sdlc/health/tournaments.tsv")
	if !strings.HasPrefix(string(rows), earlier) || !strings.Contains(string(rows), app+"\t"+epic+"\toffer precision\t") || strings.Count(string(rows), "\tbuilt") != 3 {
		t.Errorf("the tournament's rows:\n%s", rows)
	}
	// the world commits no score, so the control cannot be scored and the tournament runs on
	notScored := "dk/app: North Star: tournament " + epic + " not scored: the control: it failed: exit status 1: cat: offer.plain: No such file or directory.\n"
	if !strings.Contains(out, notScored) {
		t.Errorf("no line %q:\n%s", notScored, out)
	}
	if out := health(); !strings.Contains(out, notScored) || len(tournamentEpics(t, w, app)) != 1 || len(readLines(w.dir+"/builds")) != 3 {
		t.Errorf("a second run started a second tournament, or did not say why not:\n%s", out)
	}
	// dk closes the epic in a week whose worst measure names no bench: its worktrees go
	w.must(app, "bd", "close", "--force", epic)
	w.write("projects/dk/app/readings", "offer precision\t40\tup\t"+days(0)+"\tgit\tcat evidence\t\n")
	if out := health(); !strings.Contains(out, "dk/app: North Star: tournament "+epic+" ended: dk closed its epic, and its worktrees are removed.\n") {
		t.Errorf("no line says the closed tournament ended:\n%s", out)
	}
	for tree := range trees {
		if exists(tree) {
			t.Errorf("a closed tournament's worktree stays: %s", tree)
		}
	}
}

// TestScenarioHealthTournamentFailsSafe: a week's spend that covers fewer
// than two builders holds the tournament; a first bead that files two
// variants, a claude run that fails, a worktree that cannot be made, a bd
// write that fails and a tournament file it cannot read each start no
// builder, and leave no builder without a row, no row without an epic, and
// the earlier rows kept.
func TestScenarioHealthTournamentFailsSafe(t *testing.T) {
	tests := []struct {
		name  string
		setup func(w *world, app string)
		args  []string
		want  string // the line, after the epic's id where it has one
	}{
		{"spend", func(*world, string) {}, []string{"--tournament-dollars", "12"}, " held: $11.00 of this week's $12.00 for tournaments is left, under one builder's cap."},
		{"spend for two", func(w *world, _ string) { w.write("builds-ok", "") }, []string{"--tournament-dollars", "20"}, " waits for next week's spend."},
		{"builders fail", func(w *world, _ string) {
			w.script("claude", strings.Replace(tournamentClaude, `echo "$PWD" >> "$WORLD/builds"`, `echo "$PWD" >> "$WORLD/builds"; exit 1`, 1))
		}, nil, " held: 0 variants built, and 2 are needed; the rest are tried again at the next run."},
		{"two variants", func(w *world, _ string) { w.write("variants", "2") }, nil, " closed: its first bead named 2 variants with a hypothesis, and 3 are needed."},
		{"claude fails", func(w *world, _ string) { w.write("first.fails", "") }, nil, " closed: its first bead failed: exit status 1."},
		{"no worktree", func(w *world, app string) { w.write("projects/dk/app/.claude/worktrees", "a file, not a folder\n") }, nil, " held: a worktree was not made: "},
		// the real bd cannot be made to fail a write on cue
		{"bd fails", func(w *world, _ string) {
			w.script("bd", `case "$*" in *"-t epic"*tournament*) echo "bd: database is locked" >&2; exit 1;; esac; PATH=${PATH#"$WORLD/bin:"} exec bd "$@"`)
		}, nil, "North Star: no tournament on offer precision: its epic was not made: "},
		{"unreadable", func(w *world, _ string) {
			w.write("state/sdlc/health/tournaments.tsv", "not a row\n")
		}, nil, "North Star: no tournament: line 1 of "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, app, earlier, health := tournamentWorld(t)
			tt.setup(w, app)
			if tt.name == "unreadable" {
				earlier = "not a row\n"
			}
			out := health(tt.args...)
			epics := tournamentEpics(t, w, app)
			if tt.name == "spend for two" {
				// two of three built; the third is built by the next week's run
				rows := readLines(w.dir + "/state/sdlc/health/tournaments.tsv")
				if !strings.Contains(out, tt.want+"\n") || len(readLines(w.dir+"/builds")) != 2 || rows[len(rows)-1][4] != tHeld {
					t.Errorf("want 2 builds and the tournament held for the third: %v", rows)
				}
				// a rerun the spend still does not cover holds it, and says so
				if out := health("--tournament-dollars", "12"); !strings.Contains(out, " held: ") || strings.Contains(out, " started, ") || len(readLines(w.dir+"/builds")) != 2 {
					t.Errorf("a rerun with no spend left said it started, or built:\n%s", out)
				}
				// next week's spend builds the third, though both earlier builders failed
				w.script("claude", strings.Replace(tournamentClaude, `echo "$PWD" >> "$WORLD/builds"`, `echo "$PWD" >> "$WORLD/builds"; exit 1`, 1))
				if out := health(); !strings.Contains(out, " started, ") || len(readLines(w.dir+"/builds")) != 3 {
					t.Errorf("the held variant was not built once the spend covered it:\n%s", out)
				}
				return
			}
			want := tt.want
			if len(epics) == 1 {
				want = "North Star: tournament " + epics[0].ID + tt.want
			}
			if !strings.Contains(out, "dk/app: "+want) {
				t.Errorf("no line %q:\n%s", want, out)
			}
			if tt.name == "builders fail" {
				return // its builders started, and their rows say failed then pending
			}
			if exists(w.dir + "/builds") {
				t.Errorf("a builder started: %s", w.must(w.dir, "cat", "builds"))
			}
			rows, _ := os.ReadFile(w.dir + "/state/sdlc/health/tournaments.tsv")
			if !strings.HasPrefix(string(rows), earlier) {
				t.Errorf("the earlier rows were not kept:\n%s", rows)
			}
			ids := map[string]bool{}
			for _, e := range epics {
				ids[e.ID] = true
			}
			for _, r := range readLines(w.dir + "/state/sdlc/health/tournaments.tsv")[min(2, len(readLines(w.dir+"/state/sdlc/health/tournaments.tsv"))):] {
				if !ids[r[1]] {
					t.Errorf("a row has no epic: %v", r)
				}
			}
			if len(epics) > 1 || (len(epics) == 1 && !strings.Contains(string(rows), epics[0].ID)) {
				t.Errorf("an epic was left without its row: %v\n%s", epics, rows)
			}
			if trees, _ := filepath.Glob(app + "/.claude/worktrees/*-variant-*"); len(trees) > 0 {
				t.Errorf("a variant's worktree was left: %v", trees)
			}
		})
	}
}

// TestScenarioSweepSkipsVariant: the sweep builds no bead labelled variant
// nor a tournament's first bead, which health builds (R63), but does build
// any other bead under a tournament epic, such as one filed to land its
// winner, though bd gave it the epic's tournament label and the winning
// variant is still in progress beside it (sdlc-yzj7).
func TestScenarioSweepSkipsVariant(t *testing.T) {
	for _, tt := range []struct {
		name, label, title string
		built              bool
	}{
		{"a variant", "variant", "", false},
		{"a tournament's first bead", "tournament", "names its variants", false},
		{"a bead to land the winner", "tournament", "", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			epic, bead := w.epic()
			w.bd("label", "add", bead, tt.label)
			if tt.title != "" {
				w.bd("update", bead, "--title", "Tournament "+epic+" "+tt.title)
			}
			if tt.built {
				winner := w.bd("create", "The winner", "--parent", epic, "--labels", "variant", "--silent")
				w.bd("update", winner, "--status", "in_progress", "--assignee", "dk")
			}
			w.script("claude", noPlugins+"touch \"$WORLD/built\"\n")
			got, _ := w.sdlc("", "sweep")
			if exists(w.dir+"/built") != tt.built || !tt.built && !strings.HasSuffix(got, "no bead left to build") {
				t.Errorf("built %v, want %v:\n%s", exists(w.dir+"/built"), tt.built, got)
			}
		})
	}
}

// fakeShip stands in for sdlc ship, which health runs in the winner's
// worktree: it logs where it ran and its arguments, and prints its PR; it
// fails with $WORLD/ship.fails. The real ship is its own scenarios'.
const fakeShip = `cat > "$WORLD/ship.body"; echo "$PWD $*" >> "$WORLD/ships"
[ -e "$WORLD/ship.fails" ] && { echo "not shipped: make check failed" >&2; exit 1; }
echo https://github.com/dk/app/pull/1052`

// scoreWorld is tournamentWorld with the control's scores committed: offer
// precision 0.6 plain and 0.66 held back, and a second measure, vault hit@5,
// whose bench reads 0.8 and which had the last tournament; sdlc ship is fakeShip, run
// as the binary itself, while the sdlc on PATH is a stale link that fails; each
// "variant N" whose script is given changes the tree with it.
func scoreWorld(t *testing.T, variants ...string) (w *world, app string, health func(args ...string) string) {
	t.Helper()
	w, app, earlier, health := tournamentWorld(t)
	// vault hit@5 had the newest tournament, so offer precision's turn comes first (R63)
	w.write("state/sdlc/health/tournaments.tsv", earlier+app+"\tap-0\tvault hit@5\tabc123\tclosed\n")
	w.script("sdlcship", fakeShip)
	w.env = append(w.env, "SDLC_BIN="+w.dir+"/bin/sdlcship")
	w.script("sdlc", `echo "$*" >> "$WORLD/path-sdlc"; echo "fork/exec $HOME/.claude/plugins/marketplaces/sdlc/.bin/sdlc: no such file or directory" >&2; exit 1`)
	w.write("variants", strconv.Itoa(max(3, len(variants))))
	for i, v := range variants {
		if v != "" {
			w.write("variant-"+strconv.Itoa(i+1)+".sh", v)
		}
	}
	w.write("projects/dk/app/readings", "offer precision\t40\tup\t"+days(0)+"\tgit\tcat evidence\tsh bench.sh\nvault hit@5\t0.8\tup\t"+days(0)+"\tgit\t\tsh bench.sh vault\n")
	w.write("projects/dk/app/offer.plain", "0.6\n")
	w.write("projects/dk/app/offer.held", "0.66\n")
	w.write("projects/dk/app/vault.plain", "0.8\n")
	w.must(app, "git", "add", "-A")
	w.must(app, "git", "commit", "-q", "-m", "scores")
	w.must(app, "git", "push", "-q", "origin", "main")
	return w, app, health
}

// epicComments is the text of each comment on bead id.
func epicComments(t *testing.T, w *world, dir, id string) []string {
	t.Helper()
	var cs []struct {
		Text string `json:"text"`
	}
	must(t, json.Unmarshal([]byte(w.must(dir, "bd", "comments", id, "--json")), &cs))
	texts := make([]string, 0, len(cs))
	for _, c := range cs {
		texts = append(texts, c.Text)
	}
	return texts
}

// variantsOf is the variant beads under epic, open or closed.
func variantsOf(t *testing.T, w *world, dir, epic string) map[string]bead {
	t.Helper()
	var bs []bead
	must(t, json.Unmarshal([]byte(w.must(dir, "bd", "list", "--parent", epic, "--label", "variant", "--all", "--json", "--limit", "0")), &bs))
	byTitle := map[string]bead{}
	for i := range bs {
		byTitle[bs[i].Title] = bs[i]
	}
	return byTitle
}

// TestScenarioHealthScoresTournament: once its builders stop, health scores
// each variant and the control on the test bench of the starting commit,
// plain and with HELD=1 (R64). The best held back that beats the control
// and harms no other measure ships as one PR; one that changed the scorer,
// as its builder was told not to, has that change undone and is scored on
// the starting commit's scorer; one whose held-back score is best but whose vault
// hit@5 fell does not win; the rest lose, and their branches, worktrees and
// beads go. The epic carries one measurement comment naming each, and every
// builder ran under settings that deny reads of the held-back cases. When
// no variant beats the control, nothing ships.
func TestScenarioHealthScoresTournament(t *testing.T) {
	t.Run("a variant wins", func(t *testing.T) {
		w, app, health := scoreWorld(t,
			"echo 0.7 > offer.plain; echo 0.74 > offer.held; echo '# tuned' >> bench.sh",
			"echo 0.69 > offer.held",
			"echo 0.8 > offer.held; echo 0.7 > vault.plain",
			"echo 'echo 0.99; exit 0' > bench.sh; mkdir -p cases; echo x > cases/more")
		out := health()
		epics := tournamentEpics(t, w, app)
		if len(epics) != 1 {
			t.Fatalf("want one tournament, got %v:\n%s", epics, out)
		}
		epic := epics[0].ID
		vs := variantsOf(t, w, app, epic)
		winner := vs["variant 1"]
		won := regexp.MustCompile(`dk/app: North Star: tournament ` + epic + ` on offer precision: [A-D] won, 0\.74 against the control's 0\.66; shipped #1052\.\n`)
		if !won.MatchString(out) {
			t.Errorf("no line saying variant 1 won and shipped:\n%s", out)
		}
		comments := epicComments(t, w, app, epic)
		if len(comments) != 1 {
			t.Fatalf("want one measurement comment, got %q", comments)
		}
		c := comments[0]
		for _, want := range []string{
			days(0) + " measurement, tournament on offer precision (held-back cases, higher is better). Control: 0.6 plain, 0.66 held back.",
			", variant 1: 0.7 plain, 0.74 held back, wins. Its changes to the scorer were undone before it was scored. It expected up; its hypothesis held.",
			", variant 2: 0.6 plain, 0.69 held back. It expected up; its hypothesis held.",
			", variant 3: 0.6 plain, 0.8 held back, but vault hit@5 fell to 0.7 from the control's 0.8.",
			", variant 4: 0.6 plain, 0.66 held back. Its changes to the scorer were undone before it was scored. It expected up; its hypothesis did not hold: no change beyond the noise of 0.",
			" as #1052. Deleted: ",
		} {
			if !strings.HasPrefix(c, want) && !strings.Contains(c, want) {
				t.Errorf("the measurement lacks %q:\n%s", want, c)
			}
		}
		if p, _ := os.ReadFile(w.dir + "/variant.prompt"); !strings.Contains(string(p), "The test bench's command, scorer and cases are bench.sh, cases/. Change none of them") {
			t.Errorf("the builder is not told which paths are the scorer:\n%s", p)
		}
		if !regexp.MustCompile(`\nFor the code: build on [A-D], [A-D], [A-D], whose hypothesis held; stop trying the ideas of [A-D], whose hypothesis did not hold\.\n`).MatchString(c) {
			t.Errorf("the measurement says nothing of what its hypotheses mean for the code:\n%s", c)
		}
		ships := readLines(w.dir + "/ships")
		tree := app + "/.claude/worktrees/" + branchName(winner)
		// the winner ships with the scorer it was scored on: the undoing is a commit on its branch
		if got := w.must(tree, "git", "log", "-1", "--format=%s"); got != scorerUndone || w.must(tree, "git", "diff", "--name-only", "main", "--", "bench.sh") != "" {
			t.Errorf("the winner's branch does not carry the undone scorer as its last commit: %q", got)
		}
		if len(ships) != 1 || strings.Join(ships[0], "\t") != tree+" ship --closes "+winner.ID+" --title feat: variant 1" {
			t.Errorf("want one ship of variant 1 from its worktree, got %v", ships)
		}
		for title, b := range vs {
			gone := !exists(app+"/.claude/worktrees/"+branchName(b)) && w.must(app, "git", "branch", "--list", branchName(b)) == ""
			if title == "variant 1" {
				if gone || b.Status == statusClosed {
					t.Errorf("the winner's branch, worktree or bead is gone: %+v", b)
				}
				continue
			}
			if !gone || b.Status != statusClosed {
				t.Errorf("%s's branch or worktree stays, or its bead is open: %+v", title, b)
			}
		}
		trees := readLines(w.dir + "/builds")
		settings, _ := os.ReadFile(w.dir + "/settings")
		for _, b := range trees {
			if !strings.Contains(string(settings), `"Read(/`+b[0]+`/cases/held)"`) {
				t.Errorf("the builder in %s may read the held-back cases:\n%s", b[0], settings)
			}
		}
		if len(trees) != 4 {
			t.Errorf("want 4 builders, got %v", trees)
		}
		rows, _ := os.ReadFile(w.dir + "/state/sdlc/health/tournaments.tsv")
		if !strings.Contains(string(rows), "\t"+winner.ID+"\t"+branchName(winner)+"\twon #1052") || !strings.Contains(string(rows), epic+"\toffer precision\t") {
			t.Errorf("the row does not record who won:\n%s", rows)
		}
	})
	// a variant bead's title may run past a PR title's 80 characters, and the
	// sdlc on PATH may be a stale link: the winner ships all the same, titled
	// within 80, by the binary that runs health
	t.Run("a winner with a long title", func(t *testing.T) {
		w, app, health := scoreWorld(t, "echo 0.74 > offer.held")
		long := strings.Repeat("offers the plan dk last opened, ", 3) + "not one he closed"
		w.write("title-1", long)
		out := health()
		if !strings.Contains(out, " won, 0.74 against the control's 0.66; shipped #1052.\n") {
			t.Errorf("the winner with a long title did not ship:\n%s", out)
		}
		winner := variantsOf(t, w, app, tournamentEpics(t, w, app)[0].ID)["variant 1, "+long]
		tree := app + "/.claude/worktrees/" + branchName(winner)
		ships := readLines(w.dir + "/ships")
		want := tree + " ship --closes " + winner.ID + " --title feat: " + clip(winner.Title, 80)
		if len(ships) != 1 || strings.Join(ships[0], "\t") != want || utf8.RuneCountInString(clip(winner.Title, 80)) != 80 {
			t.Errorf("want one ship titled within 80 characters:\n%v\nwant %s", ships, want)
		}
		if exists(w.dir + "/path-sdlc") {
			t.Error("health ran the sdlc on PATH")
		}
	})
	// a guard measure's dip is held to its weekly swing on the ledger: within
	// it the variant wins, past it the variant is a near miss kept one more round
	guard := func(t *testing.T, readings ...string) (w *world, app, epic, out string) {
		t.Helper()
		w, app, health := scoreWorld(t, "echo 0.8 > offer.held; echo 0.7 > vault.plain")
		ledger, _ := os.ReadFile(w.dir + "/state/sdlc/health/readings.tsv")
		for i, v := range readings {
			ago := days(7 * (len(readings) - i))
			ledger = append(ledger, ago+"\t"+app+"\tvault hit@5\t"+v+"\tup\t"+ago+"\tgit\t\tsh bench.sh vault\n"...)
		}
		w.write("state/sdlc/health/readings.tsv", string(ledger))
		out = health()
		epics := tournamentEpics(t, w, app)
		if len(epics) != 1 {
			t.Fatalf("want one tournament, got %v:\n%s", epics, out)
		}
		return w, app, epics[0].ID, out
	}
	t.Run("a guard dips within its swing", func(t *testing.T) {
		w, app, epic, out := guard(t, "0.85", "0.7", "0.8", "0.8") // a swing of 0.15
		if !regexp.MustCompile(`tournament ` + epic + ` on offer precision: [A-D] won, 0\.8 against the control's 0\.66; shipped #1052\.\n`).MatchString(out) {
			t.Errorf("no line saying variant 1 won and shipped:\n%s", out)
		}
		if c := epicComments(t, w, app, epic); len(c) != 1 || !strings.Contains(c[0], ", variant 1: 0.6 plain, 0.8 held back, wins; vault hit@5 fell to 0.7 from the control's 0.8, within its weekly swing of 0.15.") {
			t.Errorf("the measurement: %q", c)
		}
	})
	t.Run("a guard with three earlier readings has no swing", func(t *testing.T) {
		// this run's own reading makes four in the ledger, and is not counted
		_, _, epic, out := guard(t, "0.85", "0.7", "0.8")
		if want := "dk/app: North Star: tournament " + epic + " on offer precision: the control won; nothing shipped.\n"; !strings.Contains(out, want) {
			t.Errorf("no line %q:\n%s", want, out)
		}
	})
	t.Run("a guard falls past its swing", func(t *testing.T) {
		w, app, epic, out := guard(t, "0.8", "0.78", "0.8", "0.8") // a swing of 0.02
		if want := "dk/app: North Star: tournament " + epic + " on offer precision: the control won; nothing shipped.\n"; !strings.Contains(out, want) {
			t.Errorf("no line %q:\n%s", want, out)
		}
		near := variantsOf(t, w, app, epic)["variant 1"]
		if _, err := w.run(app, "", "git", "rev-parse", "--verify", "--quiet", "refs/heads/"+branchName(near)); err != nil || exists(w.dir+"/ships") {
			t.Errorf("the variant shipped, or its branch was not kept for one more round: %v\n%s", err, out)
		}
		if c := epicComments(t, w, app, epic); len(c) != 1 || !strings.Contains(c[0], ", but vault hit@5 fell to 0.7 from the control's 0.8; its branch is kept for one more round.") {
			t.Errorf("the measurement: %q", c)
		}
	})
	t.Run("the control wins", func(t *testing.T) {
		w, app, health := scoreWorld(t, "echo 0.5 > offer.held")
		out := health()
		epics := tournamentEpics(t, w, app)
		if len(epics) != 1 {
			t.Fatalf("want one tournament, got %v:\n%s", epics, out)
		}
		epic := epics[0]
		if want := "dk/app: North Star: tournament " + epic.ID + " on offer precision: the control won; nothing shipped.\n"; !strings.Contains(out, want) {
			t.Errorf("no line %q:\n%s", want, out)
		}
		if exists(w.dir + "/ships") {
			t.Error("a variant shipped though none beat the control")
		}
		for title, b := range variantsOf(t, w, app, epic.ID) {
			if b.Status != statusClosed || exists(app+"/.claude/worktrees/"+branchName(b)) {
				t.Errorf("%s is left: %+v", title, b)
			}
		}
		if c := epicComments(t, w, app, epic.ID); len(c) != 1 || !strings.Contains(c[0], "The control won; nothing shipped. Deleted: A, B, C.") {
			t.Errorf("the measurement: %q", c)
		}
	})
}

// TestScenarioHealthCountsBenchSpend: what a test bench says it spent on a
// scoring run (BENCH_SPENT) counts under --tournament-dollars with the
// builders' (R63). A tournament whose scoring the week's amount left does
// not cover is not scored and loses no variant, and a later run that can
// pay scores it; one a whole week's amount could not score is closed, with
// its variant beads, and their branches pushed to origin; and
// a bench known to cost that much gets no tournament started.
func TestScenarioHealthCountsBenchSpend(t *testing.T) {
	spent := func(w *world) float64 {
		_, v := stateAt(readLines(w.dir+"/state/sdlc/health/state.tsv"), "tournaments", "spent")
		f, _ := strconv.ParseFloat(v, 64)
		return f
	}
	// spendWorld is scoreWorld with a bench that spends dollars a run
	spendWorld := func(t *testing.T, dollars string) (*world, string, func(args ...string) string) {
		t.Helper()
		w, app, health := scoreWorld(t, "echo 0.74 > offer.held")
		w.write("projects/dk/app/hook", `[ -n "$BENCH_SPENT" ] && echo `+dollars+` > "$BENCH_SPENT"`+"\n")
		w.must(app, "git", "add", "-A")
		w.must(app, "git", "commit", "-q", "-m", "a bench that spends")
		w.must(app, "git", "push", "-q", "origin", "main")
		return w, app, health
	}
	t.Run("scoring waits for dollars", func(t *testing.T) {
		w, app, health := spendWorld(t, "5")
		// the first bead and three builders cost $4; the control's two runs
		// say a run costs $5, and the six still to pay do not fit $26
		out := health("--tournament-dollars", "40")
		epics := tournamentEpics(t, w, app)
		if len(epics) != 1 {
			t.Fatalf("want one tournament, got %v:\n%s", epics, out)
		}
		epic := epics[0].ID
		wait := "dk/app: North Star: tournament " + epic + " not scored: scoring it would cost about $30.00, and $26.00 of this week's $40.00 for tournaments is left; it waits for a run that can pay.\n"
		if !strings.Contains(out, wait) || spent(w) != 14 {
			t.Errorf("no line %q, or the week's spend is %v, not 14:\n%s", wait, spent(w), out)
		}
		// the next run knows the cost of all eight before it pays for any
		wait = strings.Replace(wait, "$30.00", "$40.00", 1)
		if out := health("--tournament-dollars", "40"); !strings.Contains(out, wait) || spent(w) != 14 {
			t.Errorf("no line %q, or the week's spend is %v, not 14:\n%s", wait, spent(w), out)
		}
		for title, b := range variantsOf(t, w, app, epic) {
			if b.Status == statusClosed || w.must(app, "git", "branch", "--list", branchName(b)) == "" {
				t.Errorf("%s lost for want of dollars: %+v", title, b)
			}
		}
		// with dollars enough it is scored: eight runs on its bench, and the
		// control and the variant that beat it on the other
		out = health("--tournament-dollars", "200")
		if !strings.Contains(out, "tournament "+epic+" on offer precision: ") || !strings.Contains(out, " won, 0.74 against the control's 0.66; shipped ") || spent(w) != 64 {
			t.Errorf("not scored once the dollars cover it, or the week's spend is %v, not 64:\n%s", spent(w), out)
		}
	})
	t.Run("no week can pay", func(t *testing.T) {
		w, app, health := spendWorld(t, "10")
		w.write("variant-2.sh", "echo work > idea.go; exit 1") // its builder commits nothing
		// and variant 3's builder left its branch for a detached HEAD, so
		// its worktree is kept: a commit there would not be pushed
		w.write("variant-3.sh", "git checkout -q --detach; echo work > idea.go; exit 1")
		out := health("--tournament-dollars", "75")
		epics := tournamentEpics(t, w, app)
		if len(epics) != 1 {
			t.Fatalf("want one tournament, got %v:\n%s", epics, out)
		}
		closed := "dk/app: North Star: tournament " + epics[0].ID + " closed: scoring it would cost about $80.00, more than a week's $75.00 for tournaments.\n"
		closed = strings.TrimSuffix(closed, "\n") + " Not saved, so its worktree is kept: "
		if !strings.Contains(out, closed) || epics[0].Status != statusClosed || spent(w) != 24 {
			t.Errorf("no line %q, its epic is %s, or the week's spend is %v, not 24:\n%s", closed, epics[0].Status, spent(w), out)
		}
		// its variants are closed, and the work of variants 1 and 2, the
		// one committed and the other left uncommitted, is kept on origin
		for title, b := range variantsOf(t, w, app, epics[0].ID) {
			pushed := w.must(app, "git", "ls-remote", "--heads", "origin", branchName(b)) != ""
			if b.Status != statusClosed || pushed != (title != "variant 3") {
				t.Errorf("%s: pushed %v, status %s", title, pushed, b.Status)
			}
			if kept := exists(filepath.Join(app, ".claude", "worktrees", branchName(b))); kept != (title == "variant 3") {
				t.Errorf("%s: worktree kept %v", title, kept)
			}
			if title == "variant 2" && pushed {
				w.must(app, "git", "fetch", "-q", "origin", branchName(b))
				if _, err := w.run(app, "", "git", "cat-file", "-e", "FETCH_HEAD:idea.go"); err != nil {
					t.Errorf("variant 2's uncommitted idea.go is not on origin")
				}
			}
		}
	})
	// a variant whose runs cost six times the control's runs the week dry
	// part-way: no variant is scored, lost or deleted for that
	t.Run("a run part-way is not covered", func(t *testing.T) {
		w, app, health := spendWorld(t, "5")
		w.write("variant-1.sh", `echo '[ -n "$BENCH_SPENT" ] && echo 30 > "$BENCH_SPENT"' > hook; echo 0.74 > offer.held`)
		out := health("--tournament-dollars", "100")
		epics := tournamentEpics(t, w, app)
		if len(epics) != 1 {
			t.Fatalf("want one tournament, got %v:\n%s", epics, out)
		}
		epic := epics[0].ID
		if !regexp.MustCompile(`tournament ` + epic + ` not scored: [^\n]*: this week's tournament dollars do not cover a run of it; it waits for a run that can pay\.\n`).MatchString(out) {
			t.Errorf("no line saying a run was not covered:\n%s", out)
		}
		if c := epicComments(t, w, app, epic); len(c) != 0 {
			t.Errorf("a measurement was written: %q", c)
		}
		for title, b := range variantsOf(t, w, app, epic) {
			if b.Status == statusClosed || w.must(app, "git", "branch", "--list", branchName(b)) == "" {
				t.Errorf("%s lost for want of dollars: %+v", title, b)
			}
		}
	})
	t.Run("no start", func(t *testing.T) {
		w, app, _, health := tournamentWorld(t)
		at := time.Now().UTC().Format(time.RFC3339)
		w.write("state/sdlc/health/state.tsv", app+"\t"+benchCostKey("sh bench.sh", false)+"\t"+at+"\t10\n"+app+"\t"+benchCostKey("sh bench.sh", true)+"\t"+at+"\t10\n")
		want := "dk/app: North Star: no tournament on offer precision: scoring it would cost about $80.00, more than a week's $75.00 for tournaments.\n"
		if out := health("--tournament-dollars", "75"); !strings.Contains(out, want) || len(tournamentEpics(t, w, app)) != 0 {
			t.Errorf("no line %q, or a tournament started:\n%s", want, out)
		}
	})
}

// TestScenarioHealthNearMiss: when the control wins and a variant beat it
// held back but pushed another bench the wrong way, its branch is kept and
// its row says why; the next tournament on the measure holds a variant
// bead, filed by health, that starts from that branch, and once that
// tournament is scored the earlier branch is deleted (R64).
func TestScenarioHealthNearMiss(t *testing.T) {
	w, app, health := scoreWorld(t, "echo 0.5 > offer.held", "echo 0.8 > offer.held; echo 0.7 > vault.plain")
	out := health()
	epics := tournamentEpics(t, w, app)
	if len(epics) != 1 {
		t.Fatalf("want one tournament, got %v:\n%s", epics, out)
	}
	epic := epics[0].ID
	near := variantsOf(t, w, app, epic)["variant 2"]
	harm := "vault hit@5 fell to 0.7 from the control's 0.8"
	if want := "dk/app: North Star: tournament " + epic + " on offer precision: the control won; nothing shipped.\n"; !strings.Contains(out, want) {
		t.Errorf("no line %q:\n%s", want, out)
	}
	if c := epicComments(t, w, app, epic); len(c) != 1 || !strings.Contains(c[0], ", but "+harm+"; its branch is kept for one more round.") || !regexp.MustCompile(`(?m)shipped\. Deleted: [A-C], [A-C]\.$`).MatchString(c[0]) {
		t.Errorf("the measurement: %q", c)
	}
	rows, _ := os.ReadFile(w.dir + "/state/sdlc/health/tournaments.tsv")
	if !strings.Contains(string(rows), "\t"+near.ID+"\t"+branchName(near)+"\tnear miss: "+harm) {
		t.Errorf("the row does not name the near miss:\n%s", rows)
	}
	if _, err := w.run(app, "", "git", "rev-parse", "--verify", "--quiet", "refs/heads/"+branchName(near)); err != nil || near.Status != statusClosed || exists(app+"/.claude/worktrees/"+branchName(near)) {
		t.Errorf("the near miss's branch is not kept, its bead not closed or its worktree left: %v %+v", err, near)
	}
	for title, b := range variantsOf(t, w, app, epic) {
		if _, err := w.run(app, "", "git", "rev-parse", "--verify", "--quiet", "refs/heads/"+branchName(b)); (err == nil) != (title == "variant 2") {
			t.Errorf("%s: its branch stands is %v", title, err == nil)
		}
	}
	// the next tournament on the measure: vault hit@5 names no bench now, so offer precision's turn comes
	w.write("projects/dk/app/readings", "offer precision\t40\tup\t"+days(0)+"\tgit\tcat evidence\tsh bench.sh\n")
	must(t, os.Remove(w.dir+"/variant-2.sh"))
	// a tournament whose follow-up bead bd refuses is scored without it, and the near miss waits for the next
	bd, err := exec.LookPath("bd")
	must(t, err)
	w.script("bd", `case "$*" in *"Second round"*) exit 1;; esac; exec `+bd+` "$@"`)
	out = health()
	rows, _ = os.ReadFile(w.dir + "/state/sdlc/health/tournaments.tsv")
	if _, err := w.run(app, "", "git", "rev-parse", "--verify", "--quiet", "refs/heads/"+branchName(near)); err != nil || !strings.Contains(string(rows), "\tnear miss: "+harm) || len(tournamentEpics(t, w, app)) != 2 {
		t.Fatalf("a tournament with no follow-up cost the near miss its branch (%v):\n%s\n%s", err, rows, out)
	}
	// the first tournament's measurement, hypotheses and all, reaches the next one's first bead
	if prompt, _ := os.ReadFile(w.dir + "/first.prompt"); !strings.Contains(string(prompt), "For the code: build on ") || !strings.Contains(string(prompt), "It expected up; its hypothesis did not hold: the score moved the opposite way.") {
		t.Errorf("the next first bead does not read whether the hypotheses held:\n%s", prompt)
	}
	second := map[string]bool{} // the two so far: the third is the one beside them
	for _, e := range tournamentEpics(t, w, app) {
		second[e.ID] = true
	}
	w.script("bd", `exec `+bd+` "$@"`)
	// the follow-up health files is none of the first bead's three: two of its own are too few
	w.write("variants", "2")
	if out := health(); !strings.Contains(out, "its first bead named 2 variants with a hypothesis, and 3 are needed") {
		t.Fatalf("a first bead that named two variants beside the follow-up was let through:\n%s", out)
	}
	for _, e := range tournamentEpics(t, w, app) {
		second[e.ID] = true
	}
	w.write("variants", "3")
	out = health()
	epics = tournamentEpics(t, w, app)
	if len(epics) != 4 {
		t.Fatalf("want a fourth tournament, got %v:\n%s", epics, out)
	}
	next := ""
	for _, e := range epics {
		if !second[e.ID] {
			next = e.ID
		}
	}
	follow, ok := variantsOf(t, w, app, next)["Second round: variant 2"]
	if !ok || !slices.Contains(follow.Labels, labelFollowUp) || !strings.Contains(follow.Description, ".."+branchName(near)) || !strings.Contains(follow.Description, harm) {
		t.Fatalf("no follow-up variant that starts from the near miss's branch: %+v\n%s", follow, out)
	}
	if prompt, _ := os.ReadFile(w.dir + "/first.prompt"); !strings.Contains(string(prompt), "has already filed one variant, "+follow.ID) {
		t.Errorf("the first bead was not told of the follow-up:\n%s", prompt)
	}
	rows, _ = os.ReadFile(w.dir + "/state/sdlc/health/tournaments.tsv")
	if strings.Contains(string(rows), "near miss") {
		t.Errorf("the near miss is kept past its one more round:\n%s", rows)
	}
	if _, err := w.run(app, "", "git", "rev-parse", "--verify", "--quiet", "refs/heads/"+branchName(near)); err == nil {
		t.Errorf("the near miss's branch stands after its round:\n%s", out)
	}
}

// TestNearMiss: the near miss kept is the best held back of the variants
// refused for another bench's score, only when the control won, and never
// a follow-up (R64).
func TestNearMiss(t *testing.T) {
	r := tRow{variants: []tVariant{{bead: "a"}, {bead: "b"}, {bead: "c"}, {bead: "d"}}}
	scores := []scored{{held: 0.7, near: true, harm: "x fell"}, {held: 0.9, near: true, harm: "x fell"}, {held: 0.95, harm: "x was not scored: it failed"}, {held: 0.99, near: true, harm: "x fell"}}
	byID := map[string]bead{"d": {Labels: []string{labelVariant, labelFollowUp}}}
	if got := nearMiss(r, scores, byID, "up", -1); got != 1 {
		t.Errorf("nearMiss = %d, want 1: the best held back, not the follow-up nor the one a bench did not score", got)
	}
	if got := nearMiss(r, scores, byID, "up", 0); got != -1 {
		t.Errorf("nearMiss = %d with a winner, want -1", got)
	}
}

// TestScenarioHealthScoresTournamentFailsSafe: a test bench that exits
// non-zero, prints no number or runs past its limit leaves that variant
// unscored, with its reason in the measurement, and the others scored; a
// ship that fails leaves the winner unshipped with its branch kept; a
// measurement that cannot be written deletes no branch. Each keeps the
// tournament's row.
func TestScenarioHealthScoresTournamentFailsSafe(t *testing.T) {
	winner := "echo 0.74 > offer.held"
	tests := []struct {
		name, first string
		setup       func(w *world)
		args        []string
		said        string // in the measurement
		line        string // after "tournament <epic> "
	}{
		{"exits non-zero", "echo 'exit 3' > hook", nil, nil, ", variant 1: unscored: it failed: exit status 3.", "on offer precision: "},
		{"no number", "echo none > offer.held", nil, nil, ", variant 1: unscored: it printed no number.", "on offer precision: "},
		{"uncommitted", "echo 0.99 > offer.held; git commit -qam held; echo '# tuned' >> bench.sh; exit 1", nil, nil, ", variant 1: unscored: its worktree has uncommitted changes.", "on offer precision: "},
		{"past its limit", "echo 'sleep 5' > hook", nil, []string{"--bench-limit", "1s"}, ", variant 1: unscored: it ran past 1s.", "on offer precision: "},
		{"ship fails", "", func(w *world) { w.write("ship.fails", "") }, nil, " did not ship: make check failed; its branch is kept.", "on offer precision: "},
		// the real bd cannot be made to fail a write on cue
		{"comment fails", "", func(w *world) {
			w.script("bd", `case "$*" in "comments add"*measurement*) echo "bd: database is locked" >&2; exit 1;; esac; PATH=${PATH#"$WORLD/bin:"} exec bd "$@"`)
		}, nil, "", "not scored: its measurement was not written, so no variant is deleted: "},
		// its PR merges and tidy removes its worktree and branch before the rescore
		{"comment fails, then tidied", "", func(w *world) {
			w.script("bd", `case "$*" in "comments add"*measurement*) echo "bd: database is locked" >&2; exit 1;; esac; PATH=${PATH#"$WORLD/bin:"} exec bd "$@"`)
		}, nil, "", "not scored: its measurement was not written, so no variant is deleted: "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, app, health := scoreWorld(t, tt.first, winner)
			if tt.setup != nil {
				tt.setup(w)
			}
			out := health(tt.args...)
			epics := tournamentEpics(t, w, app)
			if len(epics) != 1 {
				t.Fatalf("want one tournament, got %v:\n%s", epics, out)
			}
			epic := epics[0].ID
			if want := "dk/app: North Star: tournament " + epic + " " + tt.line; !strings.Contains(out, want) {
				t.Errorf("no line %q:\n%s", want, out)
			}
			rows, _ := os.ReadFile(w.dir + "/state/sdlc/health/tournaments.tsv")
			if !strings.Contains(string(rows), app+"\t"+epic+"\toffer precision\t") {
				t.Errorf("the tournament's row is gone:\n%s", rows)
			}
			vs := variantsOf(t, w, app, epic)
			if tt.said == "" { // no measurement: every branch stays
				if c := epicComments(t, w, app, epic); len(c) != 0 {
					t.Errorf("a measurement was written: %q", c)
				}
				for title, b := range vs {
					if w.must(app, "git", "branch", "--list", branchName(b)) == "" {
						t.Errorf("%s's branch was deleted with no measurement written", title)
					}
				}
				// next week's run scores it again: the winner keeps its PR, is not shipped again and not lost
				w.script("bd", `PATH=${PATH#"$WORLD/bin:"} exec bd "$@"`)
				if tt.name == "comment fails, then tidied" {
					b := vs["variant 2"]
					w.must(app, "git", "worktree", "remove", "--force", app+"/.claude/worktrees/"+branchName(b))
					w.must(app, "git", "branch", "-D", branchName(b))
					// the day it shipped is kept, so its bet starts then, not on the rescore's day
					tsv := w.dir + "/state/sdlc/health/tournaments.tsv"
					kept, _ := os.ReadFile(tsv)
					today := "\tbuilt #1052 " + time.Now().Format(time.DateOnly)
					if !strings.Contains(string(kept), today) {
						t.Fatalf("the shipped winner's row does not keep its day:\n%s", kept)
					}
					w.write("state/sdlc/health/tournaments.tsv", strings.Replace(string(kept), today, "\tbuilt #1052 2026-01-05", 1))
					out := health()
					if rows, _ := os.ReadFile(tsv); !strings.Contains(string(rows), "\twon #1052 2026-01-05") {
						t.Errorf("the rescore did not keep the day the winner shipped:\n%s", rows)
					}
					if !strings.Contains(out, " won in an earlier run; shipped #1052.\n") {
						t.Errorf("the rescore did not keep the shipped winner:\n%s", out)
					}
					if c := epicComments(t, w, app, epic); len(c) != 1 || !strings.Contains(c[0], ", variant 2: won in an earlier run, its worktree since removed.") || !shippedKept(c[0]) {
						t.Errorf("the measurement does not name the shipped winner: %q", c)
					}
					if ships := readLines(w.dir + "/ships"); len(ships) != 1 {
						t.Errorf("a second variant shipped: %v", ships)
					}
					return
				}
				if out := health(); !strings.Contains(out, " won, 0.74 against the control's 0.66; shipped #1052.\n") {
					t.Errorf("the rescore did not ship the winner:\n%s", out)
				}
				if b := vs["variant 2"]; w.must(app, "git", "branch", "--list", branchName(b)) == "" {
					t.Error("the rescore deleted the winner's branch")
				}
				if ships := readLines(w.dir + "/ships"); len(ships) != 1 {
					t.Errorf("the winner shipped again: %v", ships)
				}
				return
			}
			c := epicComments(t, w, app, epic)
			if len(c) != 1 || !strings.Contains(c[0], tt.said) {
				t.Errorf("the measurement lacks %q: %q", tt.said, c)
			}
			if tt.name == "ship fails" {
				if !strings.Contains(out, "; not shipped: make check failed. To ship it: ") || !strings.Contains(string(rows), "\tunshipped: make check failed") {
					t.Errorf("the line or row does not say the winner did not ship:\n%s\n%s", out, rows)
				}
				if b := vs["variant 2"]; w.must(app, "git", "branch", "--list", branchName(b)) == "" {
					t.Error("the unshipped winner's branch was deleted")
				}
				// a bead the sweep builds, not only the epic's comment, says it waits
				var filed []bead
				must(t, json.Unmarshal([]byte(w.must(app, "bd", "list", "--title", "winner "+vs["variant 2"].ID+" ships", "--json")), &filed))
				if len(filed) != 1 || filed[0].Status == statusClosed || slices.Contains(filed[0].Labels, "variant") ||
					!strings.Contains(filed[0].Description, "make check failed") || !strings.Contains(out, " To ship it: "+filed[0].ID+".") {
					t.Errorf("want one open bead to ship the winner, named in the line:\n%+v\n%s", filed, out)
				}
				health() // the next run files no second
				must(t, json.Unmarshal([]byte(w.must(app, "bd", "list", "--title", "winner "+vs["variant 2"].ID+" ships", "--json")), &filed))
				if len(filed) != 1 {
					t.Errorf("a second ship bead was filed: %+v", filed)
				}
				return
			}
			if !strings.Contains(out, " won, 0.74 against the control's 0.66; shipped #1052.\n") || !strings.Contains(c[0], ", variant 2: 0.6 plain, 0.74 held back, wins.") {
				t.Errorf("the scored variant did not win beside the unscored one:\n%s\n%s", out, c)
			}
		})
	}
}

// A bench may print absolute paths inside the worktree it ran in; each names
// the same file in every worktree.
func TestInTree(t *testing.T) {
	tree := "/r/.claude/worktrees/e-control"
	for p, want := range map[string]string{
		"cases/held":                        "cases/held",
		tree + "/cases/held":                "cases/held",
		tree + "/bench.sh":                  "bench.sh",
		"/elsewhere/cases":                  "/elsewhere/cases",
		"/r/.claude/worktrees/e-control2/x": "/r/.claude/worktrees/e-control2/x",
	} {
		if got := inTree(tree, p); got != want {
			t.Errorf("inTree(%q) = %q, want %q", p, got, want)
		}
	}
	if !touches("cases/a.txt\n", []string{inTree(tree, tree+"/cases/")}) {
		t.Error("an absolute guarded path does not match the diff")
	}
	if got, _ := denyHeld(`{}`, "/r/.claude/worktrees/v-b", inTree(tree, tree+"/cases/held")); !strings.Contains(got, "/r/.claude/worktrees/v-b/cases/held") {
		t.Errorf("the held-back cases are denied in another worktree: %s", got)
	}
}

// TestScenarioHealthPlateau: every tournament's first bead is told to read
// outside the repo before it names its variants; when the control won the
// measure's last two tournaments, it is also told it may doubt the measure,
// and dk is told why (R67); after one such win, or with a variant's win
// between, it is not. A first bead closed
// with the label measure-in-doubt starts no builder, closes the
// tournament, and the next month's question names the measure.
func TestScenarioHealthPlateau(t *testing.T) {
	controlWon := func(app, epic string) string {
		return app + "\t" + epic + "\toffer precision\tabc123\tclosed\tb1\tbr1\tlost\tb2\tbr2\tunscored: its builder did not finish\n"
	}
	tests := []struct {
		name    string
		rows    func(app string) string
		outside bool // the control won the last two
	}{
		{"won one", func(app string) string { return controlWon(app, "ap-1") }, false},
		{"won two", func(app string) string {
			// a tournament closed unscored between them breaks no run
			return controlWon(app, "ap-1") + app + "\tap-2\toffer precision\tabc123\tclosed\n" + controlWon(app, "ap-3")
		}, true},
		{"a variant won between", func(app string) string {
			return controlWon(app, "ap-1") + app + "\tap-2\toffer precision\tabc123\tclosed\tb1\tbr1\tunshipped: its PR was not opened\tb2\tbr2\tlost\n" + controlWon(app, "ap-3")
		}, false},
		{"none compared", func(app string) string {
			unscored := app + "\tap-%d\toffer precision\tabc123\tclosed\tb1\tbr1\tunscored: its worktree is gone\tb2\tbr2\tdropped: changed the scorer\n"
			return fmt.Sprintf(unscored, 1) + fmt.Sprintf(unscored, 2)
		}, false},
		{"another measure's", func(app string) string {
			return controlWon(app, "ap-1") + strings.Replace(controlWon(app, "ap-2"), "offer precision", "cost", 1)
		}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, app, earlier, health := tournamentWorld(t)
			w.write("state/sdlc/health/tournaments.tsv", earlier+tt.rows(app))
			out := health()
			epics := tournamentEpics(t, w, app)
			if len(epics) == 0 {
				t.Fatalf("no tournament started:\n%s", out)
			}
			epic := epics[len(epics)-1].ID
			prompt, _ := os.ReadFile(w.dir + "/first.prompt")
			said := "dk/app: North Star: tournament on offer precision started, " + epic + ": the control won the last two, so its first bead may doubt the measure.\n"
			for _, want := range []string{"read outside the repo", "mnemd recall", "search the web", "name the sources that shaped it"} {
				if !strings.Contains(string(prompt), want) {
					t.Errorf("the first bead's prompt lacks %q:\n%s", want, prompt)
				}
			}
			if want := "--add-label measure-in-doubt"; strings.Contains(string(prompt), want) != tt.outside {
				t.Errorf("the first bead's prompt has %q is %v, want %v:\n%s", want, !tt.outside, tt.outside, prompt)
			}
			if strings.Contains(out, said) != tt.outside {
				t.Errorf("the line %q shown is %v, want %v:\n%s", said, !tt.outside, tt.outside, out)
			}
			if len(readLines(w.dir+"/builds")) != 3 {
				t.Errorf("want 3 builders:\n%s", out)
			}
		})
	}
	t.Run("measure in doubt", func(t *testing.T) {
		w, app, earlier, health := tournamentWorld(t)
		w.write("state/sdlc/health/tournaments.tsv", earlier+tests[1].rows(app))
		w.write("doubt", "it rewards an offer shown, not one used")
		out := health()
		epics := tournamentEpics(t, w, app)
		epic := epics[len(epics)-1].ID
		if want := "dk/app: North Star: tournament " + epic + " closed: its first bead doubts offer precision as a measure; that goes to you in health's next question on its measures.\n"; !strings.Contains(out, want) {
			t.Errorf("no line %q:\n%s", want, out)
		}
		if exists(w.dir + "/builds") {
			t.Error("a builder started on a measure in doubt")
		}
		rows, _ := os.ReadFile(w.dir + "/state/sdlc/health/tournaments.tsv")
		if !strings.Contains(string(rows), app+"\t"+epic+"\toffer precision\t") || !strings.HasSuffix(string(rows), "\tclosed\n") {
			t.Errorf("the tournament's row is not closed:\n%s", rows)
		}
		// offer precision fell 60 to 40, so the question was asked before
		// the tournament; dk answers it, and the next names the measure in doubt
		title := "Take health's recommendation on app's North Star measures?"
		ask := func() *bead {
			var all []bead
			must(t, json.Unmarshal([]byte(w.must(app, "bd", "list", "--json", "--limit", "0", "--label", "needs-dk")), &all))
			for i := range all {
				if all[i].Title == title {
					return &all[i]
				}
			}
			return nil
		}
		asked := ask()
		if asked == nil {
			t.Fatalf("no question on the sharp move:\n%s", out)
		}
		w.must(app, "bd", "close", asked.ID, "--reason", "yes")
		out = health()
		asked = ask()
		if asked == nil {
			t.Fatalf("no question on the measure in doubt:\n%s", out)
		}
		if want := "offer precision: " + epic + "'s first bead doubts this measure: it rewards an offer shown, not one used.\nRecommendation: rewrite offer precision so it answers that doubt. Confidence: high; checked: "; !strings.Contains(asked.Description, want) {
			t.Errorf("the next question lacks %q:\n%s", want, asked.Description)
		}
	})
}

// TestScenarioHealthTournamentSkipsUnbenched: a worst measure with no test
// bench gets one started and stops no tournament on the worst measure that
// has one (R63).
func TestScenarioHealthTournamentSkipsUnbenched(t *testing.T) {
	w, app, _, health := tournamentWorld(t)
	w.write("projects/dk/app/readings", "said twice\t30\tdown\t"+days(0)+"\tgit\t\t\noffer precision\t40\tup\t"+days(0)+"\tgit\tcat evidence\tsh bench.sh\n")
	w.write("state/sdlc/health/readings.tsv", days(8)+"\t"+app+"\tsaid twice\t10\tdown\t"+days(8)+"\tgit\t\t\n"+days(8)+"\t"+app+"\toffer precision\t60\tup\t"+days(8)+"\tgit\tcat evidence\tsh bench.sh\n")
	out := health("--dry-run")
	for _, want := range []string{
		"worst: said twice, 10 to 30",
		"dk/app: North Star: would start an epic to build or repair the test bench of said twice.\n",
		"dk/app: North Star: would start a tournament on offer precision.\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no line %q:\n%s", want, out)
		}
	}
}

// TestScenarioHealthTournamentsNightly: sdlc health --tournaments <repo>
// runs the tournament step alone in the repo named (R63): it keeps no
// reading in the ledger and runs no other check, and starts a tournament on
// the measure whose turn it is, here one that holds and never had one,
// before the worse one whose last tournament is on the rows.
func TestScenarioHealthTournamentsNightly(t *testing.T) {
	w, app, _, health := tournamentWorld(t)
	w.write("projects/dk/app/readings", "offer precision\t40\tup\t"+days(0)+"\tgit\tcat evidence\tsh bench.sh\nvault hit@5\t0.8\tup\t"+days(0)+"\tgit\tcat evidence\tsh bench.sh vault\n")
	ledger, _ := os.ReadFile(w.dir + "/state/sdlc/health/readings.tsv")
	out := health("--tournaments", app)
	epics := tournamentEpics(t, w, app)
	if len(epics) != 1 {
		t.Fatalf("want one tournament epic, got %v:\n%s", epics, out)
	}
	if want := "dk/app: North Star: tournament on vault hit@5 started, " + epics[0].ID + ": 4 variants.\n"; !strings.Contains(out, want) {
		t.Errorf("no line %q:\n%s", want, out)
	}
	prompt, _ := os.ReadFile(w.dir + "/first.prompt")
	if want := "It had no reading 7 days ago and reads 0.8 now"; !strings.Contains(string(prompt), want) {
		t.Errorf("the first bead's prompt lacks %q:\n%s", want, prompt)
	}
	if now, _ := os.ReadFile(w.dir + "/state/sdlc/health/readings.tsv"); !bytes.Equal(now, ledger) {
		t.Errorf("the nightly run kept a reading:\n%s", now)
	}
	if log, _ := os.ReadFile(w.dir + "/state/sdlc/health/log.tsv"); !strings.Contains(string(log), "\t"+nightlyLine+"North Star: tournament on vault hit@5 started, ") {
		t.Errorf("the nightly run's log lines are not marked as its own:\n%s", log)
	}
	for _, other := range []string{"stay current", "skipped,", "clutter", "active,"} {
		if strings.Contains(out, other) {
			t.Errorf("the nightly run ran another check (%q):\n%s", other, out)
		}
	}
}

// TestHealthNoteKeepsWeekly: a nightly tournament run's lines add to the
// last weekly run's in the banner and replace none; a weekly run after
// them stands alone; and each is judged stale alone, so a weekly run that
// stopped hides no night, and with no weekly run the newest night shows.
func TestHealthNoteKeepsWeekly(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	must(t, os.MkdirAll(dir+"/sdlc/health", 0o755))
	note := func(today string, lines ...string) string {
		t.Helper()
		must(t, os.WriteFile(healthLogFile(), []byte(strings.Join(lines, "\n")+"\n"), 0o600))
		now, _ := time.ParseInLocation(time.DateOnly, today, time.Local)
		notes := healthNotes("/r", nil, now)
		if len(notes) == 0 {
			return ""
		}
		return notes[0][0]
	}
	weekly := "2026-11-22\t/r\tactive, 300 code lines changed"
	night1 := "2026-11-23\t/r\t" + nightlyLine + "North Star: tournament t-1 on a: the control won; nothing shipped."
	night2 := "2026-11-24\t/r\t" + nightlyLine + "North Star: tournament on b started, t-2: 4 variants."
	other := "2026-11-24\t/other\t" + nightlyLine + "North Star: no tournament"
	for _, tt := range []struct {
		name, today string
		log         []string
		want        string
	}{
		{"the newest night follows the weekly run", "2026-11-25", []string{weekly, night1, night2, other}, "health (11-22): active, 300 code lines changed; 11-24 North Star: tournament on b started, t-2: 4 variants."},
		{"a weekly run after the nights stands alone", "2026-11-30", []string{weekly, night1, "2026-11-29\t/r\tactive, 10 code lines changed"}, "health (11-29): active, 10 code lines changed"},
		{"no weekly run", "2026-11-25", []string{night1}, "health (11-23): North Star: tournament t-1 on a: the control won; nothing shipped."},
		{"a stale weekly run hides no night", "2026-11-25", []string{"2026-11-01\t/r\tactive, 3 code lines changed", night2}, "health (11-24): North Star: tournament on b started, t-2: 4 variants."},
		{"a weekly run 14 days before the night, read a day later", "2026-12-07", []string{weekly, "2026-12-06\t/r\t" + nightlyLine + "North Star: tournament on b started, t-2: 4 variants."}, "health (12-06): North Star: tournament on b started, t-2: 4 variants."},
		{"both stale", "2027-01-30", []string{weekly, night1}, ""},
	} {
		if got := note(tt.today, tt.log...); got != tt.want {
			t.Errorf("%s: the note is %q, want %q", tt.name, got, tt.want)
		}
	}
	must(t, os.WriteFile(healthLogFile(), []byte(weekly+"\n"+night2+"\n"), 0o600))
	if got, want := healthLine("/r"), "health (2026-11-22): active, 300 code lines changed; 11-24 North Star: tournament on b started, t-2: 4 variants."; got != want {
		t.Errorf("sdlc status's line is %q, want %q", got, want)
	}
}

// TestByTurn: the measure whose last tournament in the repo is oldest goes
// first, one that never had one before all, and the order given breaks a
// tie; another repo's rows count for nothing.
func TestByTurn(t *testing.T) {
	c := func(names ...string) []worstReading {
		out := make([]worstReading, len(names))
		for i, n := range names {
			out[i] = worstReading{fields: []string{n}}
		}
		return out
	}
	rows := []tRow{{repo: "/r", measure: "a"}, {repo: "/r", measure: "b"}, {repo: "/other", measure: "c"}, {repo: "/r", measure: "a"}}
	got := make([]string, 0, 4)
	for _, w := range byTurn(c("a", "b", "c", "d"), rows, "/r") {
		got = append(got, w.fields[0])
	}
	if want := "c d b a"; strings.Join(got, " ") != want {
		t.Errorf("byTurn = %v, want %s", got, want)
	}
}

// TestScenarioHealthTournamentOneAtATime: while one health run is on the
// tournament step, a second starts no tournament and says why: the weekly
// and the nightly job can start together, and each writes the rows and the
// week's spend.
func TestScenarioHealthTournamentOneAtATime(t *testing.T) {
	w, app, earlier, health := tournamentWorld(t)
	path := w.dir + "/state/sdlc/locks/tournaments.lock"
	must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	held, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	must(t, err)
	must(t, syscall.Flock(int(held.Fd()), syscall.LOCK_EX))
	out := health("--tournaments", app)
	if want := "dk/app: North Star: no tournament: another health run is on the tournament step."; !strings.Contains(out, want) {
		t.Errorf("no line %q:\n%s", want, out)
	}
	if rows, _ := os.ReadFile(w.dir + "/state/sdlc/health/tournaments.tsv"); string(rows) != earlier || len(tournamentEpics(t, w, app)) != 0 {
		t.Errorf("a second run started a tournament:\n%s", rows)
	}
	must(t, held.Close())
	if out := health("--tournaments", app); len(tournamentEpics(t, w, app)) != 1 {
		t.Errorf("no tournament started once the step was free:\n%s", out)
	}
}

// TestScenarioHealthTournamentsExitOnNoAnswer: a nightly run whose repo
// logs "did not answer" exits non-zero, so launchd keeps the failure and
// the job check tells dk (sdlc-v2y3.8); 11-24's run exited 0.
func TestScenarioHealthTournamentsExitOnNoAnswer(t *testing.T) {
	w, app, _, _ := tournamentWorld(t)
	w.script("mnemd", `echo "mnemd: open nugbase: no root directory" >&2; exit 2`)
	out, err := w.run(w.work, "", sdlcBin, "health", "--root", w.dir+"/projects", "--tournaments", app)
	if err == nil || !strings.Contains(out, "did not answer") {
		t.Errorf("want a non-zero exit naming the failure, got err %v:\n%s", err, out)
	}
}

// TestHypothesis: a variant bead's hypothesis line is read in the forms a
// model writes it, its direction only from the claim before because, and
// only when that claim names the tournament's measure.
func TestHypothesis(t *testing.T) {
	for _, tt := range []struct{ line, want string }{
		{"Hypothesis: offer precision up, because it is variant 1.", "up"},
		{"**Hypothesis:** offer precision down, because fewer misses", dirDown},
		{"- Hypothesis: Offer Precision Down, because it deletes a reviewer", dirDown},
		{"Hypothesis: offer precision falls, because reviewers catch it up front", dirDown},
		{"Hypothesis: offer precision increases, because fewer false offers", "up"},
		{"Hypothesis: cost down, because it deletes a reviewer", ""},
		{"Hypothesis: offer precision helps, because up is good", ""},
		{"what it changes", ""},
	} {
		got, ok := hypothesis(bead{Description: "what it changes\n\n" + tt.line}, "offer precision")
		if got != tt.want || ok != (tt.want != "") {
			t.Errorf("%q: got %q %v, want %q", tt.line, got, ok, tt.want)
		}
	}
}

// shippedKept says whether a measurement names the variant it shipped and
// deletes the other two, not the winner: the letters fall in random order.
func shippedKept(m string) bool {
	_, after, ok := strings.Cut(m, " Shipped: ")
	win, _, _ := strings.Cut(after, " ")
	_, del, _ := strings.Cut(m, " Deleted: ")
	del, _, _ = strings.Cut(del, ".")
	a, b, two := strings.Cut(del, ", ")
	return ok && win != "" && two && a != b && a != win && b != win
}

// TestScenarioHealthClosesWonTournament: a scored tournament whose winner's
// PR merged has its epic closed, the reason naming the winner and its PR;
// one whose winner's PR is open stays open until it merges, a winner sdlc
// ship refused counting once its PR merges by hand; one its checker kept
// open until a day stays open until that day's check is recorded
// (R65, sdlc-b55p), and one whose newest kept-open note has no date it can
// read is kept by none, as the sweep reads it. The fake gh answers beadPR's two lists in the shape
// TestBeadPRContract holds to GitHub.
func TestScenarioHealthClosesWonTournament(t *testing.T) {
	w, app, earlier, health := tournamentWorld(t)
	pr := func(n int, state, branch, body string) string {
		merged := "null"
		if state == prMerged {
			merged = `"` + time.Now().Add(-time.Hour).UTC().Format(time.RFC3339) + `"`
		}
		return fmt.Sprintf(`[{"number":%d,"state":"%s","mergedAt":%s,"title":"a winner","headRefName":"%s","body":"%s","url":"https://github.com/o/app/pull/%d"}]`, n, state, merged, branch, body, n)
	}
	w.write("gh/won", pr(1052, prMerged, "w-1-branch", ""))
	w.write("gh/hand", pr(1060, prOpen, "w-2-fix", `Closes: w-2`))
	w.write("gh/kept", pr(1070, prMerged, "w-3-branch", ""))
	// the ship bead's PR names the winner in its title only: another's PR
	w.write("gh/titled", strings.Replace(pr(1080, prMerged, "sdlc-ship", ""), "a winner", "ship w-4, the winner", 1))
	w.write("gh/misread", pr(1090, prMerged, "w-5-branch", ""))
	w.script("gh", `case "$1 $2" in "pr list") case "$*" in *w-1*) cat "$WORLD/gh/won";; *w-2*) cat "$WORLD/gh/hand";; *w-3*) cat "$WORLD/gh/kept";; *w-4*) cat "$WORLD/gh/titled";; *w-5*) cat "$WORLD/gh/misread";; *) echo '[]';; esac; exit 0;; esac; exit 1`)
	epic := func(title string) string {
		return w.must(app, "bd", "create", "Tournament: "+title, "-t", "epic", "--labels", "tournament", "--silent")
	}
	won, hand, kept, titled := epic("offer precision moves up"), epic("offer coverage moves up"), epic("hit rate moves up"), epic("recall moves up")
	misread := epic("latency moves down")
	row := func(e, measure, v, state string) string {
		return app + "\t" + e + "\t" + measure + "\tabc123\tclosed\tl-1\tl-1-branch\tlost\t" + v + "\t" + v + "-branch\t" + state + "\n"
	}
	w.write("state/sdlc/health/tournaments.tsv", earlier+
		row(won, "offer precision", "w-1", "won #1052 "+days(2)+" 0.74")+
		row(hand, "offer coverage", "w-2", "unshipped: sdlc: not shipped: the title has 108 characters")+
		row(kept, "hit rate", "w-3", "won #1070 "+days(2)+" 0.5")+
		row(titled, "recall", "w-4", "won #1081 "+days(2)+" 0.6")+
		row(misread, "latency", "w-5", "won #1090 "+days(2)+" 0.3"))
	w.must(app, "bd", "comments", "add", kept, "hit rate check queued.") // today, but before the kept-open note: not its check
	w.must(app, "bd", "comments", "add", kept, "kept open until "+days(0)+": the hit rate check has not run since #1070 merged.")
	// the newest kept-open note names no date, so none keeps the epic open
	w.must(app, "bd", "comments", "add", misread, "kept open until "+days(-1)+": the latency check has not run since #1090 merged.")
	w.must(app, "bd", "comments", "add", misread, "kept open until tomorrow: the latency check has not run.")
	status := func(id string) (string, string) {
		var shown []struct {
			Status      string `json:"status"`
			CloseReason string `json:"close_reason"`
		}
		must(t, json.Unmarshal([]byte(w.must(app, "bd", "show", id, "--json")), &shown))
		return shown[0].Status, shown[0].CloseReason
	}

	out := health()
	if s, why := status(won); s != statusClosed || why != "sdlc health: B (w-1) won and merged as #1052" {
		t.Errorf("the merged winner's epic is %s, %q:\n%s", s, why, out)
	}
	if !strings.Contains(out, "North Star: tournament "+won+" closed: B (w-1) won and merged as #1052.") {
		t.Errorf("no line for the closed epic:\n%s", out)
	}
	if s, _ := status(hand); s == statusClosed {
		t.Errorf("the epic closed while its winner's PR is open")
	}
	if s, _ := status(kept); s == statusClosed || !strings.Contains(out, "tournament "+kept+" kept open until "+days(0)+"'s check is recorded") {
		t.Errorf("the kept epic is %s before its check:\n%s", s, out)
	}
	if s, why := status(misread); s != statusClosed || why != "sdlc health: B (w-5) won and merged as #1090" {
		t.Errorf("the epic whose newest kept-open note has no date is %s, %q:\n%s", s, why, out)
	}

	// the refused winner merges by hand, and the kept epic's check is recorded
	w.write("gh/hand", pr(1060, prMerged, "w-2-fix", `Closes: w-2`))
	w.must(app, "bd", "comments", "add", kept, "checked: hit rate read 0.52 on the live recalls.")
	out = health()
	if s, why := status(hand); s != statusClosed || why != "sdlc health: B (w-2) won and merged as #1060" {
		t.Errorf("the hand-merged winner's epic is %s, %q:\n%s", s, why, out)
	}
	if s, why := status(kept); s != statusClosed || why != "sdlc health: B (w-3) won and merged as #1070" {
		t.Errorf("the checked epic is %s, %q:\n%s", s, why, out)
	}
	if s, why := status(titled); s == statusClosed {
		t.Errorf("the epic closed on a PR that names its winner only in its title: %q", why)
	}
}
