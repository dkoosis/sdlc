package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestScenarioHealthAsksOnSharpMove: health asks dk about a repo's North
// Star readings only when one moved 30% or more against its direction since
// a week before (R69). With none moved so far, the month's first run files
// no question and says so in one line. With two moved, it files one needs-dk
// bead under the repo's health epic naming each, its before and after, and a
// recommendation with a confidence: rewrite the one that swung as much in
// most earlier weeks, keep the one that held steady. The banner shows it; a
// run while it is open files none and says so; --dry-run files nothing.
// A limit is never ranked or asked about: after the worst's line health
// says when it worsened 30% or more in a week (R92, R93). A percent or a
// count that moved under 3 is no sharp move, however large its share.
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
			starLine("lands as meant (%)", "5600", "flat", "")+starLine("vault hit rate", "0.80", "up", ""))
		w.write("state/sdlc/health/readings.tsv", ledgerFor(app, row(8, "lands as meant (%)", "5491", "flat"), row(8, "vault hit rate", "0.84", "up")))
		out := health()
		if n := len(asks()); n != 0 {
			t.Errorf("readings within 30%% of a week before: want no question, got %d:\n%s", n, out)
		}
		if want := "dk/app: North Star: no reading moved 30% or more (and by at least 3, for a percent or a count) against its direction in a week; dk not asked.\n"; strings.Count(out, want) != 1 {
			t.Errorf("want the line %q once:\n%s", want, out)
		}
	})

	t.Run("a limit worsened sharply", func(t *testing.T) {
		w, app, health, asks := setup(t,
			starLine("limit: cost", "4.50", "down", "")+starLine("vault hit rate", "0.80", "up", "")+
				starLine("limit: lead time for changes (hours)", "0.9", "down", days(15))) // read 15 days ago: not this week's move
		w.write("state/sdlc/health/readings.tsv", ledgerFor(app, row(8, "limit: cost", "3.23", "down"), row(8, "vault hit rate", "0.84", "up"), row(8, "limit: lead time for changes (hours)", "0.4", "down")))
		out := health()
		worst := "dk/app: North Star: 0 of 1 readings moving the right way; worst: vault hit rate, 0.84 to 0.80; weekly swing unknown.\n"
		limit := "dk/app: North Star limit: cost worsened from 3.23 to 4.50 in a week (39%).\n"
		if i, j := strings.Index(out, worst), strings.Index(out, limit); i < 0 || j < i {
			t.Errorf("want %q, then %q:\n%s", worst, limit, out)
		}
		if n := len(asks()); n != 0 {
			t.Errorf("a limit's sharp move asked dk %d times:\n%s", n, out)
		}
		if strings.Contains(out, "limit: lead time") {
			t.Errorf("a limit read 15 days ago is flagged as this week's move:\n%s", out)
		}
	})

	t.Run("only a limit moved", func(t *testing.T) {
		w, app, health, asks := setup(t,
			starLine("limit: lead time for changes (hours)", "0.9", "down", "")+starLine("vault hit rate", "0.86", "up", ""))
		w.write("state/sdlc/health/readings.tsv", ledgerFor(app, row(8, "limit: lead time for changes (hours)", "0.4", "down"), row(8, "vault hit rate", "0.84", "up")))
		out := health()
		for _, want := range []string{
			"dk/app: North Star: every reading holds.\n",
			"dk/app: North Star limit: lead time for changes (hours) worsened from 0.4 to 0.9 in a week (125%).\n",
			"dk/app: North Star: no reading moved 30% or more (and by at least 3, for a percent or a count) against its direction in a week; dk not asked.\n",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("want %q:\n%s", want, out)
			}
		}
		if n := len(asks()); n != 0 {
			t.Errorf("only a limit moved: want no question, got %d:\n%s", n, out)
		}
	})

	t.Run("a point or two off a figure near 0", func(t *testing.T) {
		w, app, health, asks := setup(t,
			starLine("replies that only confirmed (%)", "1", "down", "")+starLine("dead references", "2", "down", "")+
				starLine("repeats (%)", "2.5", "down", "")+starLine("limit: idle (%)", "1", "down", ""))
		w.write("state/sdlc/health/readings.tsv", ledgerFor(app, row(8, "replies that only confirmed (%)", "0", "down"),
			row(8, "dead references", "1", "down"), row(8, "repeats (%)", "0.5", "down"), row(8, "limit: idle (%)", "0", "down")))
		out := health()
		if n := len(asks()); n != 0 {
			t.Errorf("moves of one or two points: want no question, got %d:\n%s", n, out)
		}
		if strings.Contains(out, "North Star limit:") {
			t.Errorf("a limit's move of one point is flagged:\n%s", out)
		}
	})

	t.Run("a percent that doubled from 10", func(t *testing.T) {
		w, app, health, asks := setup(t, starLine("replies that only confirmed (%)", "20", "down", "")+starLine("dead references", "3", "down", ""))
		rows := make([]string, 0, 6)
		rows = append(rows, row(8, "dead references", "0", "down"))
		for i, v := range []string{"2", "1", "2", "1", "10"} { // one sharp move, 1 to 10
			rows = append(rows, row(36-7*i, "replies that only confirmed (%)", v, "down"))
		}
		w.write("state/sdlc/health/readings.tsv", ledgerFor(app, rows...))
		out := health()
		asked := asks()
		if len(asked) != 1 {
			t.Fatalf("10 to 20 against its direction: want one question, got %d:\n%s", len(asked), out)
		}
		for _, want := range []string{
			"replies that only confirmed (%): 10 on " + days(8) + " to 20 on " + days(0) + ", 100% against its direction.\n",
			"replies that only confirmed (%) stands: it moved 30% or more (and by at least 3, for a percent or a count) in only 1 of its 4 earlier weeks",
			"dead references: 0 on " + days(8) + " to 3 on " + days(0) + ", against its direction from 0.\n",
		} {
			if !strings.Contains(asked[0].Description, want) {
				t.Errorf("the question's body lacks %q:\n%s", want, asked[0].Description)
			}
		}
	})

	t.Run("sharp moves", func(t *testing.T) {
		w, app, health, asks := setup(t,
			starLine("offer coverage", "0.2", "up", "")+starLine("vault hit rate", "0.50", "up", "")+starLine("lands as meant (%)", "5500", "flat", ""))
		rows := make([]string, 0, 11)
		for i, v := range []string{"0.2", "0.4", "0.2", "0.4", "0.4"} { // swung 30% or more in 3 of 4 weeks
			rows = append(rows, row(36-7*i, "offer coverage", v, "up"))
		}
		for i, v := range []string{"0.80", "0.82", "0.81", "0.83", "0.84"} { // steady
			rows = append(rows, row(36-7*i, "vault hit rate", v, "up"))
		}
		rows = append(rows, row(8, "lands as meant (%)", "5491", "flat"))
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
			"vault hit rate: 0.84 on " + days(8) + " to 0.50 on " + days(0) + ", 40% against its direction.\nRecommendation: vault hit rate stands: it moved 30% or more (and by at least 3, for a percent or a count) in only 0 of its 4 earlier weeks, so this move reads as a real change. Confidence: medium; checked: its 4 earlier weekly moves in the readings ledger.\n",
			"offer coverage: 0.4 on " + days(8) + " to 0.2 on " + days(0) + ", 50% against its direction.\nRecommendation: rewrite offer coverage: it moved 30% or more (and by at least 3, for a percent or a count) in 3 of its 4 earlier weeks, so one week's move cannot show a change; read it over more cases or a longer window. Confidence: medium; checked: its 4 earlier weekly moves in the readings ledger.\n",
		} {
			if !strings.Contains(q.Description, want) {
				t.Errorf("the question's body lacks %q:\n%s", want, q.Description)
			}
		}
		if strings.Contains(q.Description, "lands as meant (%)") {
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
