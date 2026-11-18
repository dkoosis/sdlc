package main

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestHealthDayLine runs sdlc health --day-line over a ledger and a
// tournaments file: on a Monday one line a repo the last run read, each in
// its form for dk's day page; on a Tuesday nothing; with no run in the 8 days
// before the date, a line on stderr and exit 1 (R68).
func TestHealthDayLine(t *testing.T) {
	w := newWorld(t)
	monday := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	last, before := monday.AddDate(0, 0, -2), monday.AddDate(0, 0, -30)
	on := func(d time.Time) string { return d.Format(time.DateOnly) }
	var ledger strings.Builder
	row := func(run time.Time, repo, name, value, direction string) {
		ledger.WriteString(strings.Join([]string{on(run), repo, name, value, direction, on(run), "git", "bin/sdlc --outcomes", ""}, "\t") + "\n")
	}
	for _, r := range []struct{ repo, name, then, now, direction string }{
		{"/p/dk/sdlc", "throughput", "10", "12", "up"},
		{"/p/dk/sdlc", "replies that only confirmed", "3", "3", "down"},
		{"/p/dk/sdlc", "cost", "$2", "$3", "down"},
		{"/p/dk/sdlc", "rework", "5%", "4%", "down"},
		{"/p/dk/sdlc", "size: engine lines", "5491", "12244", "flat"},
		{"/p/dk/mnemd", "capture", "1", "2", "up"},
		{"/p/dk/mnemd", "hit@5", "0.5", "0.5", "up"},
		{"/p/dk/mnemd", "offer precision", "0.71", "0.667", "up"},
		{"/p/dk/mnemd", "said twice", "", "4", "down"},
		{"/p/dk/notes", "capture", "1", "2", "up"},
		{"/p/dk/notes", "said twice", "4", "not read: no reader", "down"},
		{"/p/dk/ferret", "throughput", "10", "12", "up"},
		{"/p/dk/ferret", "cost", "$3", "$2", "down"},
	} {
		if r.then != "" {
			row(before, r.repo, r.name, r.then, r.direction)
		}
		row(last, r.repo, r.name, r.now, r.direction)
	}
	row(before, "/p/dk/gone", "throughput", "1", "up") // not read by the last run: no line
	w.write("state/sdlc/health/readings.tsv", ledger.String())
	w.write("state/sdlc/health/tournaments.tsv", strings.Join([]string{
		"/p/dk/sdlc\tsdlc-ab12\tsize: engine lines\tabc\trunning\tsdlc-ab12.2\tb2\tpending\tsdlc-ab12.3\tb3\tbuilding\tsdlc-ab12.4\tb4\tpending\tsdlc-ab12.5\tb5\tpending",
		"/p/dk/mnemd\tmn-ab12\toffer precision\tabc\tclosed\tmn-ab12.2\tb2\tlost\tmn-ab12.3\tb3\twon #12 " + on(last) + "\tmn-ab12.4\tb4\tlost",
		"/p/dk/ferret\tfe-ab12\tcost\tabc\tclosed\tfe-ab12.2\tb2\tlost",
	}, "\n")+"\n")
	dayLine := func(date string) (string, string, int) {
		t.Helper()
		cmd := exec.Command(sdlcBin, "health", "--day-line", date)
		var out, errOut bytes.Buffer
		cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = w.work, w.env, &out, &errOut
		_ = cmd.Run()
		return out.String(), errOut.String(), cmd.ProcessState.ExitCode()
	}
	out, errOut, code := dayLine(on(monday))
	want := "ferret North Star: every reading holds. Nothing running.\n" +
		"mnemd North Star: capture better, hit@5 same, offer precision worse, said twice new. Worst: offer precision, 0.71 to 0.667. Bet: mn-ab12's winner shipped 11-28, live reading checked 12-26.\n" +
		"notes North Star: capture better, said twice not read. Worst: said twice. Nothing running.\n" +
		"sdlc North Star: throughput better, replies that only confirmed same, cost worse, rework better, size: engine lines worse. Worst: size: engine lines, 5491 to 12244. Tournament: sdlc-ab12, 4 variants being built.\n"
	if out != want || errOut != "" || code != 0 {
		t.Errorf("on a Monday: exit %d, stderr %q, stdout:\n%s\nwant:\n%s", code, errOut, out, want)
	}
	// a Monday before the winner shipped: its bet has not started
	if out, _, _ := dayLine(on(before.AddDate(0, 0, 2))); !strings.Contains(out, "mnemd North Star: capture new, hit@5 new, offer precision new. Nothing running.\n") {
		t.Errorf("before the winner shipped:\n%s", out)
	}
	if out, errOut, code := dayLine(on(monday.AddDate(0, 0, 1))); out != "" || errOut != "" || code != 0 {
		t.Errorf("on a Tuesday: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	if out, errOut, code := dayLine(on(monday.AddDate(0, 0, 7))); out != "" || errOut != "North Star not read: health last ran on 11-28.\n" || code != 1 {
		t.Errorf("9 days after the last run: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
}
