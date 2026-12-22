package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestScenarioHealthAsks runs the weekly sdlc health over a repo where dk
// asked this week for something no bead carries (R79): the reader sees his
// typed turns of main sessions only, beside the open epic's goal, the one
// ask the confirmer stands by is filed once, naming his words and the date,
// a second run files no duplicate, a run where every ask is carried files
// nothing, and the Monday line names the count filed in every run that
// week and none of the week before.
func TestScenarioHealthAsks(t *testing.T) {
	w := newWorld(t)
	w.script("claude", healthClaude)
	w.script("gh", healthGh)
	root, app := w.dir+"/projects", w.dir+"/projects/dk/app"
	w.must(w.dir, "mkdir", "-p", root+"/dk")
	w.must(w.dir, "cp", "-R", w.work, app)
	w.must(app, "bd", "create", "-q", "The nightly reader keeps what it finds", "-t", "epic", "--description", "## Goal\n\nKeep reusable scripts and proven ways of working.")

	day := time.Now().Add(-24 * time.Hour).UTC()
	turn := func(at time.Time, extra, content string) string {
		c, err := json.Marshal(content)
		must(t, err)
		return fmt.Sprintf(`{"type":"user",%s"timestamp":%q,"message":{"role":"user","content":%s}}`+"\n", extra, at.Format(time.RFC3339), c)
	}
	sessions := "claude/projects/" + notAlnum.ReplaceAllString(app, "-")
	w.write(sessions+"/main.jsonl", turn(day, "", "keep the reusable scripts the reader finds")+
		turn(day, "", "<command-name>/clear</command-name>")+
		turn(day, `"isSidechain":true,`, "sidechain words")+
		turn(day, `"isCompactSummary":true,`, "a compaction summary")+
		turn(day.AddDate(0, 0, -10), "", "last month's ask")+
		`{"type":"assistant","timestamp":"`+day.Format(time.RFC3339)+`","message":{"content":[{"type":"text","text":"claude's words"}]}}`+"\n")
	w.write(sessions+"/builder.jsonl", `{"entrypoint":"sdk-cli","type":"user","timestamp":"`+day.Format(time.RFC3339)+`","message":{"content":"builder prompt words"}}`+"\n")

	date := day.Local().Format(time.DateOnly)
	w.write("answers/asks", fmt.Sprintf(`[{"title":"The nightly reader keeps reusable scripts","words":"keep the reusable scripts the reader finds","date":%q,"why":"mn-oyt0.9 kept faults only"},{"title":"An ask the confirmer drops","words":"x","date":%q,"why":"none"}]`, date, date))
	w.write("answers/confirm", "[0]")
	health := func() string {
		t.Helper()
		out, err := w.run(app, "", sdlcBin, "health", "--root", root, "--go-releases", "http://127.0.0.1:1/")
		if err != nil {
			t.Fatalf("sdlc health: %v\n%s", err, out)
		}
		var asks []string
		for l := range strings.SplitSeq(out, "\n") {
			if strings.Contains(l, ": asks: ") {
				asks = append(asks, l)
			}
		}
		return strings.Join(asks, "\n")
	}
	filed := func() []bead {
		t.Helper()
		var bs []bead
		must(t, json.Unmarshal([]byte(w.must(app, "bd", "list", "--label", askLabel, "--all", "--json")), &bs))
		return bs
	}

	got := health()
	bs := filed()
	if len(bs) != 1 {
		t.Fatalf("filed %d beads, want 1:\n%s", len(bs), got)
	}
	if want := "dk/app: asks: read 1 main session; 1 filed (" + bs[0].ID + "), 1 found carried ($2.00)"; got != want {
		t.Errorf("first run said:\n%s\nwant:\n%s", got, want)
	}
	if b := bs[0]; b.Title != "The nightly reader keeps reusable scripts" || !strings.Contains(b.Description, `dk asked, `+date+`: "keep the reusable scripts the reader finds"`) {
		t.Errorf("the bead does not name dk's words and the date: %s\n%s", b.Title, b.Description)
	}
	raw, err := os.ReadFile(w.dir + "/asks.prompt")
	must(t, err)
	prompt := string(raw)
	for _, in := range []string{date + " DK: keep the reusable scripts the reader finds", "Keep reusable scripts and proven ways of working."} {
		if !strings.Contains(prompt, in) {
			t.Errorf("the reader was not shown %q:\n%s", in, prompt)
		}
	}
	for _, out := range []string{"/clear", "sidechain words", "a compaction summary", "last month's ask", "builder prompt words", "claude's words"} {
		if strings.Contains(prompt, out) {
			t.Errorf("the reader was shown %q, not a turn dk typed this week in a main session", out)
		}
	}

	if got, want := health(), "dk/app: asks: read 1 main session; 0 filed, 2 found carried ($2.00)"; got != want {
		t.Errorf("second run said:\n%s\nwant:\n%s", got, want)
	}
	w.write("answers/asks", "[]")
	if got, want := health(), "dk/app: asks: read 1 main session; 0 filed: every ask is carried ($1.00)"; got != want {
		t.Errorf("a run with every ask carried said:\n%s\nwant:\n%s", got, want)
	}
	if n := len(filed()); n != 1 {
		t.Errorf("%d beads after three runs, want 1", n)
	}

	monday := time.Now()
	for monday.Weekday() != time.Monday {
		monday = monday.AddDate(0, 0, 1)
	}
	// a repo last week's run read, and this week's did not, is not on this Monday's line
	w.write("state/sdlc/health/log.tsv", readLog(t, w)+monday.AddDate(0, 0, -8).Format(time.DateOnly)+"\t"+root+"/dk/old\tasks: read 1 main session; 1 filed (old-1) ($2.00)\n")
	out, _ := w.run(app, "", sdlcBin, "health", "--day-line", monday.Format(time.DateOnly)) // no North Star read: exit 1
	if want := "app asks: 1 filed this week (" + bs[0].ID + ")\n"; !strings.HasPrefix(out, want) || strings.Contains(out, "old asks") {
		t.Errorf("Monday's line:\n%s\nwant it to start:\n%s", out, want)
	}
	// a run whose bd create fails, or whose confirmed ask has no title, says each was not filed,
	// and Monday's line then never says every ask is carried
	realBd, err := exec.LookPath("bd")
	must(t, err)
	w.script("bd", `[ "$1" = create ] && [ -e "$WORLD/bd-fails" ] && { echo 'bd: database locked' >&2; exit 1; }; exec `+realBd+` "$@"`)
	w.write("bd-fails", "")
	w.write("answers/asks", fmt.Sprintf(`[{"title":"A new ask bd cannot file","words":"file this one","date":%q,"why":"none"},{"title":"","words":"no title","date":%q,"why":"none"}]`, date, date))
	w.write("answers/confirm", "[0, 1]")
	if got, want := health(), "dk/app: asks: read 1 main session; 0 filed, not filed (exit status 1: bd: database locked): A new ask bd cannot file, not filed (no title or words): ask 1 ($2.00)"; got != want {
		t.Errorf("a run whose filings failed said:\n%s\nwant:\n%s", got, want)
	}
	if n := len(filed()); n != 1 {
		t.Errorf("%d beads after a failed filing, want 1", n)
	}
	out, _ = w.run(app, "", sdlcBin, "health", "--day-line", monday.Format(time.DateOnly))
	if want := "app asks: 1 filed this week (" + bs[0].ID + "); then read 1 main session; 0 filed, not filed (exit status 1: bd: database locked): A new ask bd cannot file, not filed (no title or words): ask 1 ($2.00)\n"; !strings.HasPrefix(out, want) || strings.Contains(out, "every ask is carried") {
		t.Errorf("Monday's line:\n%s\nwant it to start:\n%s", out, want)
	}
	// an ask whose title starts with -- is filed under that title, not read as a flag
	must(t, os.Remove(w.dir+"/bd-fails"))
	w.write("answers/asks", fmt.Sprintf(`[{"title":"--stream names the malformed line","words":"name the bad line","date":%q,"why":"none"}]`, date))
	w.write("answers/confirm", "[0]")
	got = health()
	bs = slices.DeleteFunc(filed(), func(b bead) bool { return b.Title != "--stream names the malformed line" })
	if len(bs) != 1 || got != "dk/app: asks: read 1 main session; 1 filed ("+bs[0].ID+") ($2.00)" {
		t.Errorf("an ask whose title starts with -- filed %d beads:\n%s", len(bs), got)
	}
}

// readLog is the world's health log.
func readLog(t *testing.T, w *world) string {
	t.Helper()
	raw, err := os.ReadFile(w.dir + "/state/sdlc/health/log.tsv")
	must(t, err)
	return string(raw)
}
