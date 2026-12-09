package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestScenarioHealthAsksOnSharpMove: health asks dk about a repo's North
// Star readings only when one moved 30% or more against its direction since
// a week before (R69). With none moved so far, the month's first run files
// no question and says so in one line. With two moved, it files one needs-dk
// bead under the repo's health epic naming each, its before and after, and a
// recommendation with a confidence: rewrite the one that swung as much in
// most earlier weeks, keep the one that held steady. The banner shows it; a
// run while it is open files none and says so; --dry-run files nothing.
func TestScenarioHealthAsksOnSharpMove(t *testing.T) {
	setup := func(t *testing.T, readings string) (*world, string, func(...string) string, func() []bead) {
		t.Helper()
		w := newWorld(t)
		root := w.dir + "/projects"
		app := root + "/dk/app"
		w.must(w.dir, "mkdir", "-p", root+"/dk")
		w.must(w.dir, "cp", "-R", w.work, app)
		w.write("projects/dk/app/Makefile", "northstar-readings:\n\t@cat readings\n")
		w.write("projects/dk/app/readings", readings)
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
		asks := func() []bead {
			t.Helper()
			var all []bead
			must(t, json.Unmarshal([]byte(w.must(app, "bd", "list", "--all", "--json", "--limit", "0", "--label", "needs-dk")), &all))
			var asked []bead
			for _, b := range all {
				if strings.HasPrefix(b.Title, "Take health's recommendation") {
					asked = append(asked, b)
				}
			}
			return asked
		}
		return w, app, health, asks
	}
	row := func(ago int, name, value, direction string) string {
		return days(ago) + "\t" + "APP\t" + starLine(name, value, direction, days(ago))
	}
	ledgerFor := func(app string, rows ...string) string {
		return strings.ReplaceAll(strings.Join(rows, ""), "APP", app)
	}

	t.Run("no sharp move", func(t *testing.T) {
		w, app, health, asks := setup(t,
			starLine("size: engine lines", "5600", "flat", "")+starLine("vault hit rate", "0.80", "up", ""))
		w.write("state/sdlc/health/readings.tsv", ledgerFor(app, row(8, "size: engine lines", "5491", "flat"), row(8, "vault hit rate", "0.84", "up")))
		// a doubt dk answered in a monthly question, before this rule, is not asked again
		epic := w.must(app, "bd", "create", "Tournament: offer precision moves up", "-t", "epic", "--labels", "tournament", "--silent")
		first := w.must(app, "bd", "create", "Tournament "+epic+" names its variants", "--parent", epic, "--labels", "tournament,measure-in-doubt", "--silent")
		w.must(app, "bd", "close", first, "--reason", "it rewards a nug shown, not a nug used")
		time.Sleep(time.Second) // bd dates a bead to the second
		monthly := w.must(app, "bd", "create", "Do app's North Star readings match what you feel, and what do they miss?", "--silent")
		w.must(app, "bd", "close", monthly, "--reason", "they match")
		out := health()
		if n := len(asks()); n != 0 {
			t.Errorf("readings within 30%% of a week before, and a doubt dk answered: want no question, got %d:\n%s", n, out)
		}
		if want := "dk/app: North Star: no reading moved 30% or more against its direction in a week; dk not asked.\n"; strings.Count(out, want) != 1 {
			t.Errorf("want the line %q once:\n%s", want, out)
		}
	})

	t.Run("sharp moves", func(t *testing.T) {
		w, app, health, asks := setup(t,
			starLine("offer coverage", "0.2", "up", "")+starLine("vault hit rate", "0.50", "up", "")+starLine("size: engine lines", "5500", "flat", ""))
		rows := make([]string, 0, 11)
		for i, v := range []string{"0.2", "0.4", "0.2", "0.4", "0.4"} { // swung 30% or more in 3 of 4 weeks
			rows = append(rows, row(36-7*i, "offer coverage", v, "up"))
		}
		for i, v := range []string{"0.80", "0.82", "0.81", "0.83", "0.84"} { // steady
			rows = append(rows, row(36-7*i, "vault hit rate", v, "up"))
		}
		rows = append(rows, row(8, "size: engine lines", "5491", "flat"))
		w.write("state/sdlc/health/readings.tsv", ledgerFor(app, rows...))
		title := "Take health's recommendation on app's North Star measures?"
		if out := health("--dry-run"); !strings.Contains(out, "dk/app: North Star: would ask dk about offer coverage, vault hit rate, with health's recommendation.\n") || len(asks()) != 0 {
			t.Fatalf("--dry-run: want it to say it would ask and file nothing:\n%s", out)
		}
		out := health()
		asked := asks()
		if len(asked) != 1 || asked[0].Title != title {
			t.Fatalf("two sharp moves: want one question titled %q, got %+v:\n%s", title, asked, out)
		}
		q := asked[0]
		if want := "dk/app: North Star: asked dk about offer coverage, vault hit rate, with health's recommendation: " + q.ID + ".\n"; !strings.Contains(out, want) {
			t.Errorf("no line %q:\n%s", want, out)
		}
		var parent []bead
		must(t, json.Unmarshal([]byte(w.must(app, "bd", "show", q.Parent, "--json")), &parent))
		if len(parent) != 1 || parent[0].Title != healthEpic {
			t.Errorf("the question is not under the health epic: %+v", parent)
		}
		for _, want := range []string{
			"vault hit rate: 0.84 on " + days(8) + " to 0.50 on " + days(0) + ", 40% against its direction.\nRecommendation: vault hit rate stands: it moved 30% or more in only 0 of its 4 earlier weeks, so this move reads as a real change for a tournament to work on. Confidence: medium; checked: its 4 earlier weekly moves in the readings ledger.\n",
			"offer coverage: 0.4 on " + days(8) + " to 0.2 on " + days(0) + ", 50% against its direction.\nRecommendation: rewrite offer coverage: it moved 30% or more in 3 of its 4 earlier weeks, so one week's move cannot show a change; read it over more cases or a longer window. Confidence: medium; checked: its 4 earlier weekly moves in the readings ledger.\n",
		} {
			if !strings.Contains(q.Description, want) {
				t.Errorf("the question's body lacks %q:\n%s", want, q.Description)
			}
		}
		if strings.Contains(q.Description, "size: engine lines") {
			t.Errorf("the question names a reading that held:\n%s", q.Description)
		}
		w.env = append(w.env, "COLUMNS=200")
		if banner, _ := w.run(app, "", sdlcBin); !strings.Contains(escapes.ReplaceAllString(banner, ""), "health waits on you: "+q.ID+" "+title) {
			t.Errorf("the banner does not show the question:\n%s", banner)
		}
		out = health()
		if n := len(asks()); n != 1 || !strings.Contains(out, "dk/app: North Star: dk not asked again about offer coverage, vault hit rate while "+q.ID+" is open.\n") {
			t.Errorf("a run while the question is open: want none filed and a line saying so, have %d:\n%s", n, out)
		}
	})
}
