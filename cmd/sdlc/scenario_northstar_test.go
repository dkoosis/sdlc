package main

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// --outcomes --readings, which make northstar-readings runs, prints six
// lines of seven tab-separated fields, one a North Star reading, rework's,
// cost's and lead time's naming their test bench in the seventh, deployment frequency's
// a flat guardrail with none:
// each value the figure --outcomes prints for its measure, each direction
// the North Star's; a measure whose reader has no data is not read, with
// why (sdlc-h97f.2, sdlc-iu1g).
func TestNorthstarReadings(t *testing.T) {
	readings := func(w *world) [][]string {
		cmd := reaped(t, exec.Command(sdlcBin, "--outcomes", "--readings")) // untrimmed: the last field is empty
		cmd.Dir, cmd.Env = w.work, w.env
		raw, err := cmd.Output()
		out := string(raw)
		if err != nil {
			t.Fatalf("--outcomes --readings: %v\n%s", err, out)
		}
		var lines [][]string
		for l := range strings.Lines(out) {
			f := strings.Split(strings.TrimSuffix(l, "\n"), "\t")
			bench := "" // only rework, cost and lead time have a test bench (R72, R73, R80)
			switch {
			case len(f) == 0:
			case f[0] == "rework (%)":
				bench = "bin/sdlc rework-bench"
			case strings.HasPrefix(f[0], "cost"):
				bench = "bin/sdlc cost-bench"
			case f[0] == "lead time for changes (hours)":
				bench = "bin/sdlc lead-bench"
			}
			if len(f) != 7 || f[3] != time.Now().Format(time.DateOnly) || f[5] != "bin/sdlc --outcomes" || f[6] != bench {
				t.Errorf("not seven fields read today with --outcomes as evidence and the test bench %q: %q", bench, l)
			}
			lines = append(lines, f)
		}
		if len(lines) != 6 {
			t.Fatalf("want six lines, size not among them:\n%s", out)
		}
		return lines
	}
	directions := []string{"flat", "down", "down", "down", "down", "down"}

	t.Run("read", func(t *testing.T) { readAll(t, readings, directions, "") })
	t.Run("read in a worktree's sessions", func(t *testing.T) { readAll(t, readings, directions, "/.claude/worktrees/b") })
	t.Run("a GitHub call that fails once is read again", func(t *testing.T) { // sdlc-v2y3.15: one 502 or TLS timeout cost a week's reading
		w := newWorld(t)
		w.write("gh/merged-slow", "") // the first gh call, the merged PRs, fails once
		readings(w)
		if exists(w.dir + "/gh/merged-slow") {
			t.Error("the merged PRs were never read")
		}
	})
	t.Run("GitHub down still fails the reading", func(t *testing.T) {
		w := newWorld(t)
		w.script("gh", "echo 'HTTP 502: Bad Gateway' >&2; exit 1")
		cmd := reaped(t, exec.Command(sdlcBin, "--outcomes", "--readings"))
		cmd.Dir, cmd.Env = w.work, w.env
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "HTTP 502") {
			t.Errorf("--outcomes --readings with GitHub down: err %v, want gh's HTTP 502\n%s", err, out)
		}
	})
	t.Run("attention alone, with GitHub down", func(t *testing.T) { // sdlc-lwz0: mnemd's merged-PR read ran past health's 3 minutes
		w := newWorld(t)
		w.bd("close", w.bd("create", "A", "--silent"))
		time.Sleep(time.Second) // bd keeps closed_at to the second
		at := func(m int) string {
			return time.Now().Add(time.Duration(m-60) * time.Minute).UTC().Format(time.RFC3339)
		}
		w.write(strings.TrimPrefix(transcripts(w.dir, w.work), w.dir+"/")+"/s.jsonl",
			`{"type":"user","timestamp":"`+at(0)+`","message":{"role":"user","content":"go"}}`+"\n"+
				`{"type":"assistant","timestamp":"`+at(10)+`","message":{"id":"m1","model":"claude-opus-5-5","usage":{"input_tokens":1,"output_tokens":0},"content":[{"type":"text","text":"I recommend the first."}]}}`+"\n"+
				`{"type":"user","timestamp":"`+at(35)+`","message":{"role":"user","content":"yes"}}`+"\n")
		w.script("gh", "echo 'gh: GraphQL timed out' >&2; exit 1") // any read of GitHub fails the run
		cmd := reaped(t, exec.Command(sdlcBin, "--outcomes", "--readings", "--attention"))
		cmd.Dir, cmd.Env = w.work, w.env
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("--outcomes --readings --attention read GitHub: %v\n%s", err, out)
		}
		today := time.Now().Format(time.DateOnly)
		want := "dk's attention: minutes per closed bead\t10.0\tdown\t" + today + "\tClaude Code transcripts and bd closed beads\tbin/sdlc --outcomes\t\n" +
			"dk's attention: replies that only confirmed (%)\t50\tdown\t" + today + "\tClaude Code transcripts\tbin/sdlc --outcomes\t\n"
		if string(out) != want {
			t.Errorf("--outcomes --readings --attention:\n%q\nwant\n%q", out, want)
		}
	})
	t.Run("no data", func(t *testing.T) {
		for i, f := range readings(newWorld(t)) { // each reader has no data, and says why
			why := map[int]string{0: "no PR merged to main in the last 30 days", 1: "no PR merged to main in the last 30 days", 2: "no session time in the last 30 days", 3: "no reply of dk's in the last 30 days", 4: "no session time in the last 30 days", 5: "no merged PR"}[i]
			if f[2] != directions[i] || f[1] != "not read: "+why {
				t.Errorf("with no data, %q: want not read: %s, direction %s", f, why, directions[i])
			}
		}
	})
}

// readAll is TestNorthstarReadings in a world where every reader has data,
// dk's session run in the folder worktree names under the checkout, or in
// the checkout itself when it is empty.
func readAll(t *testing.T, readings func(*world) [][]string, directions []string, worktree string) {
	t.Helper()
	w := newWorld(t)
	w.bd("close", w.bd("create", "A", "--silent"))
	time.Sleep(time.Second) // a read in the second of the close missed the bead: bd keeps closed_at to the second
	at := func(m int) string {
		return time.Now().Add(time.Duration(m-60) * time.Minute).UTC().Format(time.RFC3339)
	}
	w.write(strings.TrimPrefix(transcripts(w.dir, w.work+worktree), w.dir+"/")+"/s.jsonl",
		`{"type":"user","timestamp":"`+at(0)+`","message":{"role":"user","content":"go"}}`+"\n"+
			`{"type":"assistant","timestamp":"`+at(10)+`","message":{"id":"m1","model":"claude-opus-5-5","usage":{"input_tokens":1000000,"output_tokens":0},"content":[{"type":"text","text":"I recommend the first."}]}}`+"\n"+
			`{"type":"user","timestamp":"`+at(35)+`","message":{"role":"user","content":"yes"}}`+"\n") // 25 minutes after the reply: 10 count
	merged := time.Now().Add(-time.Hour).Format(time.RFC3339)
	first := time.Now().Add(-4 * time.Hour).Format(time.RFC3339)        // the fake gh, like GitHub, lists a PR's commits oldest first; one with none listed has one at its merge
	broughtUp := time.Now().Add(-65 * time.Minute).Format(time.RFC3339) // brought up to main 5 minutes before its merge: lead time still counts from the first commit
	w.write("gh/pr-list-merged", `[{"number":2,"title":"feat: b","mergedAt":"`+merged+`","commits":["`+first+`","`+broughtUp+`"],"body":""},{"number":1,"title":"feat: a","mergedAt":"`+merged+`","body":""}]`)
	out, err := w.sdlc("", "--outcomes")
	if err != nil {
		t.Fatalf("--outcomes: %v\n%s", err, out)
	}
	figure := []string{"(%s a week) in the last 30 days", ", %s hours from first commit to merge, the median of 2", ", %s of dk's minutes a closed bead", "(%s%%) in the last 30 days", "$%s a closed bead", "of the last 2 (%s%%)"}
	read := readings(w)
	if read[1][1] != "1.5" || read[2][1] != "10.0" { // the median of 3 hours and none; one gap of 25 minutes, capped at 10
		t.Errorf("lead time %q and dk's minutes %q, want 1.5 and 10.0", read[1][1], read[2][1])
	}
	for i, f := range read {
		if f[2] != directions[i] {
			t.Errorf("%s: direction %q, want %q", f[0], f[2], directions[i])
		}
		v := f[1]
		if i == 0 { // deployment frequency: its flags, then the rate --outcomes prints
			_, v, _ = strings.Cut(strings.TrimSuffix(v, " PRs merged a week"), " flags, ")
		}
		if strings.HasPrefix(f[1], "not read") || !strings.Contains(out, fmt.Sprintf(figure[i], v)) {
			t.Errorf("%s: value %q is not the figure --outcomes prints:\n%s", f[0], f[1], out)
		}
	}
}
