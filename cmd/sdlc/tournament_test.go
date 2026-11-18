package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tournamentClaude stands in for claude: a first bead's run files
// $WORLD/variants variant beads (3 unless set) under its epic and closes its
// bead, keeping its prompt; it fails with $WORLD/first.fails. A builder logs
// the folder it ran in. Each costs $1.
const tournamentClaude = noPlugins + `p=$(cat); epic=$(printf %s "$p" | sed -n 's/^Epic: //p'); first=$(printf %s "$p" | sed -n 's/^First bead: //p')
if [ -n "$first" ]; then
  printf %s "$p" > "$WORLD/first.prompt"
  [ -e "$WORLD/first.fails" ] && exit 1
  n=$(cat "$WORLD/variants" 2>/dev/null || echo 3); i=0
  while [ "$i" -lt "$n" ]; do i=$((i+1)); bd create "variant $i" -t task --parent "$epic" --labels variant --silent >/dev/null; done
  bd close "$first" >/dev/null
else
  echo "$PWD" >> "$WORLD/builds"
fi
jq -cn '{type:"result",result:"Done.",total_cost_usd:1}'`

// tournamentWorld is a world whose repo projects/dk/app reads its measure
// offer precision at 40, against 60 on the ledger 30 days ago, with the
// evidence command cat evidence and the test bench make bench; it holds an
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
	w.write("projects/dk/app/readings", "offer precision\t40\tup\t"+days(0)+"\tgit\tcat evidence\tmake bench\n")
	w.write("projects/dk/app/evidence", "case 17: offered a plan dk had closed\n")
	w.must(app, "git", "add", "-A")
	w.must(app, "git", "commit", "-q", "-m", "readings")
	w.write("state/sdlc/health/readings.tsv", days(30)+"\t"+app+"\toffer precision\t60\tup\t"+days(30)+"\tgit\tcat evidence\tmake bench\n")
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

// tournamentEpics is the open epics labelled tournament in the repo at dir.
func tournamentEpics(t *testing.T, w *world, dir string) []bead {
	t.Helper()
	var epics []bead
	must(t, json.Unmarshal([]byte(w.must(dir, "bd", "list", "--type", "epic", "--label", "tournament", "--all", "--json", "--limit", "0")), &epics))
	return epics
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
	for _, want := range []string{"case 17: offered a plan dk had closed", "measurement: offer precision 38 to 35", "It read 60 28 days ago and reads 40 now"} {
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
	if out := health(); !strings.Contains(out, "dk/app: North Star: no tournament: "+epic+" on offer precision is still running.\n") || len(tournamentEpics(t, w, app)) != 1 || len(readLines(w.dir+"/builds")) != 3 {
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
		}, nil, " held: 0 variants built, and 2 are needed; the rest are tried again next week."},
		{"two variants", func(w *world, _ string) { w.write("variants", "2") }, nil, " closed: its first bead named 2 variants, and 3 are needed."},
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

// TestScenarioSweepSkipsVariant: the sweep builds no bead labelled variant,
// which health builds as one of a tournament's (R63).
func TestScenarioSweepSkipsVariant(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	w.bd("label", "add", bead, "variant")
	w.script("claude", noPlugins+"touch \"$WORLD/built\"\n")
	if got, _ := w.sdlc("", "sweep"); !strings.HasSuffix(got, "no bead left to build") || exists(w.dir+"/built") {
		t.Errorf("the sweep built a variant bead:\n%s", got)
	}
}
