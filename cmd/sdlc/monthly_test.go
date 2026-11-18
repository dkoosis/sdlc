package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestScenarioHealthAsksMonthly: the month's first health run files one
// needs-dk bead under the repo's health epic asking dk whether its North
// Star readings match what he feels (R69): a line for each reading beside
// its value a month before, each measure not read and each a tournament's
// first bead labelled measure-in-doubt names, then the two closing lines.
// The banner shows it; a second run that month files none, nor a run next
// month while it is open, nor a run in its month once closed; --dry-run
// files nothing.
func TestScenarioHealthAsksMonthly(t *testing.T) {
	w := newWorld(t)
	root := w.dir + "/projects"
	app := root + "/dk/app"
	w.must(w.dir, "mkdir", "-p", root+"/dk")
	w.must(w.dir, "cp", "-R", w.work, app)
	w.write("projects/dk/app/Makefile", "northstar-readings:\n\t@cat readings\n")
	w.write("projects/dk/app/readings", starLine("size: engine lines", "12244", "flat", "")+starLine("dk minutes per closed bead", "not read: no reader", "down", "")+starLine("cost", "$2", "down", days(15)))
	w.write("state/sdlc/health/readings.tsv", days(30)+"\t"+app+"\t"+starLine("size: engine lines", "5491", "flat", days(30)))
	epic := w.must(app, "bd", "create", "Tournament: offer precision moves up", "-t", "epic", "--labels", "tournament", "--silent")
	first := w.must(app, "bd", "create", "Tournament "+epic+" names its variants", "--parent", epic, "--labels", "tournament,measure-in-doubt", "--silent")
	w.must(app, "bd", "close", first, "--reason", "it rewards a nug shown, not a nug used")
	releases := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(releases.Close)
	health := func(args ...string) string {
		t.Helper()
		out, err := w.run(w.work, "", sdlcBin, append([]string{"health", "--root", root, "--go-releases", releases.URL}, args...)...)
		if err != nil {
			t.Fatalf("sdlc health: %v\n%s", err, out)
		}
		return out
	}
	title := "Do app's North Star readings match what you feel, and what do they miss?"
	asks := func() []bead {
		t.Helper()
		var all []bead
		must(t, json.Unmarshal([]byte(w.must(app, "bd", "list", "--all", "--json", "--limit", "0", "--label", "needs-dk")), &all))
		var asked []bead
		for _, b := range all {
			if b.Title == title {
				asked = append(asked, b)
			}
		}
		return asked
	}
	if out := health("--dry-run"); !strings.Contains(out, "dk/app: North Star: would ask dk whether its readings match what he feels.\n") || len(asks()) != 0 {
		t.Fatalf("--dry-run: want it to say it would ask and file nothing:\n%s", out)
	}
	out := health()
	asked := asks()
	if len(asked) != 1 {
		t.Fatalf("the month's first run: want one question, got %d:\n%s", len(asked), out)
	}
	q := asked[0]
	if want := "dk/app: North Star: asked dk whether its readings match what he feels: " + q.ID + ".\n"; !strings.Contains(out, want) {
		t.Errorf("no line %q:\n%s", want, out)
	}
	var parent []bead
	must(t, json.Unmarshal([]byte(w.must(app, "bd", "show", q.Parent, "--json")), &parent))
	if len(parent) != 1 || parent[0].Title != healthEpic {
		t.Errorf("the question is not under the health epic: %+v", parent)
	}
	for _, want := range []string{
		"size: engine lines: 12244, was 5491 a month ago (moving against its direction).\n",
		"dk minutes per closed bead: not read: no reader.\n",
		"cost: not read: last read " + days(15) + ".\n",
		"offer precision: " + epic + "'s first bead doubts this measure: it rewards a nug shown, not a nug used.\n",
		"Name a measure to rewrite or cut, or say they match.\nWhat would be worth doing that no measure sees?\n",
	} {
		if !strings.Contains(q.Description, want) {
			t.Errorf("the question's body lacks %q:\n%s", want, q.Description)
		}
	}
	w.env = append(w.env, "COLUMNS=200")
	if banner, _ := w.run(app, "", sdlcBin); !strings.Contains(escapes.ReplaceAllString(banner, ""), "health waits on you: "+q.ID+" "+title) {
		t.Errorf("the banner does not show the question:\n%s", banner)
	}
	now := time.Now()
	next := time.Date(now.Year(), now.Month()+1, 1, 12, 0, 0, 0, time.Local).Format(time.DateOnly)
	health()
	health("--today", next)
	if n := len(asks()); n != 1 {
		t.Errorf("a second run this month, or one next month while the first is open: want no new question, have %d", n)
	}
	w.must(app, "bd", "close", q.ID, "--reason", "they match")
	health()
	if n := len(asks()); n != 1 {
		t.Errorf("a run in a month whose question dk closed: want none filed, have %d", n)
	}
	if out := health("--today", next); len(asks()) != 2 {
		t.Errorf("next month's first run after dk answered: want a second question:\n%s", out)
	}
}
