package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A PR is reworked when it is reverted, by a GitHub revert PR ("Reverts
// o/r#N") or a git revert commit on main ("This reverts commit <hash>"),
// or a bug fix blames it, within 30 days of its merge (#2's revert comes
// 40 days on, so not); one both reverted and blamed (#1) is reworked once,
// and a blamed PR outside the list (#99) is not counted.
// prLines shows each PR's rating level, a dash where it
// has none, and what reworked it; then, for each level, how many of its
// PRs were reworked.
func TestRework(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 10, d, 0, 0, 0, 0, time.UTC) }
	prs := []pr{
		{Number: 1, Title: "feat: a", MergedAt: day(1), Rating: "high: it changes 50 lines of code"},
		{Number: 2, Title: "feat: b", MergedAt: day(1), Rating: "low: it changes 40 lines of code"},
		{Number: 3, Title: "feat: c", MergedAt: day(1), Rating: "medium: it changes 9 lines of code, and it deletes test lines"},
		{Number: 4, Title: "docs: d", MergedAt: day(1)},
		{Number: 5, Title: "feat: e", MergedAt: day(1), Rating: "high: it changes 20 lines of code"},
	}
	all := append([]pr{
		{Number: 9, Title: `Revert "feat: a"`, MergedAt: day(3), Body: "Reverts dkoosis/sdlc#1"},
		{Number: 8, Title: "feat: f", MergedAt: day(2), Body: "Reverts dkoosis/sdlc#3, no revert by its title"},
	}, prs...)
	log := "aaa\x1f" + day(4).Format(time.RFC3339) + "\x1fRevert \"feat: c\"\x1fThis reverts commit ccc.\n\x1e\n" +
		"bbb\x1f" + day(1).AddDate(0, 0, 40).Format(time.RFC3339) + "\x1fRevert \"feat: b\"\x1fThis reverts commit ddd.\n\x1e\n" +
		"ccc\x1f" + day(1).Format(time.RFC3339) + "\x1ffeat: c (#3)\x1f\x1e\n" +
		"ddd\x1f" + day(1).Format(time.RFC3339) + "\x1ffeat: b (#2)\x1f\x1e\n"
	undone := reverts(log, all)
	es := []escape{{fix: 7, pr: 1}, {fix: 7, pr: 4}, {fix: 7, pr: 99}}
	want := "#1 feat: a: high, reverted by #9\n" +
		"#2 feat: b: low, clean\n" +
		"#3 feat: c: medium, reverted by aaa\n" +
		"#4 docs: d: -, fixed by #7\n" +
		"#5 feat: e: high, clean\n" +
		"reworked within 30 days: 3 of the last 5 (60%)\n" +
		"rated high: 1 of 2 reworked\n" +
		"rated low: 0 of 1 reworked\n" +
		"rated medium: 1 of 1 reworked\n"
	if got := prLines(prs, reworked(prs, undone, es)); got != want {
		t.Errorf("prLines =\n%s\nwant\n%s", got, want)
	}
}

// commitOn commits files in the working directory's repo, dated at.
func commitOn(t *testing.T, at time.Time, files map[string]string) {
	t.Helper()
	for path, s := range files {
		must(t, os.MkdirAll(filepath.Dir(path), 0o755))
		must(t, os.WriteFile(path, []byte(s), 0o644))
	}
	t.Setenv("GIT_COMMITTER_DATE", at.Format(time.RFC3339))
	t.Setenv("GIT_AUTHOR_DATE", at.Format(time.RFC3339))
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-q", "-m", "x"}} {
		_, err := command(t.Context(), "git", args...)
		must(t, err)
	}
}

// The report ends with a line for each North Star measure, in its order.
// Rework counts the PRs merged in each 30-day window and the reworked
// among them (#3, 70 days back, is in neither); a measure with no input,
// no session time or Next, transcripts not read or no commit 30 days old, says
// so, never 0. dk's minutes and replies are read from transcripts for the last
// 30 days only, and print beside them the newest reading sdlc health kept
// 28 to 35 days before (30 days, not 33, 20 or 40), or "no earlier reading".
func TestOutcomesNorthStar(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", gitConfig)
	_, err := command(t.Context(), "git", "init", "-q", "-b", "main")
	must(t, err)
	now := time.Date(2026, 10, 24, 0, 0, 0, 0, time.UTC)
	commitOn(t, now.AddDate(0, 0, -1), map[string]string{"SPEC.md": "**R1.** It MUST do a.\n", "cmd/sdlc/a.go": "package a\n", "skills/x/SKILL.md": "# x\n"})
	ago := func(d int) time.Time { return now.AddDate(0, 0, -d) }
	prs := []pr{{Number: 1, MergedAt: ago(2)}, {Number: 2, MergedAt: ago(40)}, {Number: 3, MergedAt: ago(70)}, {Number: 4, MergedAt: ago(45)}}
	got := starLines(deliveryMeasure(nil, nil, now), valueMeasure(sessions{}, nil, nil, now), reworkMeasure(prs, map[int]string{1: "fixed by #9", 2: "fixed by #9", 3: "fixed by #9"}, now), asksMeasure(sessions{}, nil, now), sizeMeasure(t.Context(), now))
	want := "North Star, deployment frequency and lead time for changes: no data, no PR merged to main in the last 30 days; no earlier reading\n" +
		"North Star, dk's attention and cost: no data, no session time in the last 30 days; no earlier reading\n" +
		"North Star, rework, DORA's deployment rework rate: 1 of 1 PRs reworked in the last 30 days; 1 of 2 in the 30 before\n" +
		"North Star, dk's attention: replies that only confirmed: no data, no reply of dk's in the last 30 days; no earlier reading\n" +
		"North Star, size: 1 lines of Go code (none 30 days ago), 0 lines of test Go code (none 30 days ago), 1 requirements (none 30 days ago), 5 words of SPEC.md (none 30 days ago), 1 skills (none 30 days ago)\n"
	if got != want {
		t.Errorf("starLines =\n%s\nwant\n%s", got, want)
	}
	// An hour's session 2 days back with 1 of 2 replies only confirming, 4
	// and 12 minutes after Claude's (12 counted as 10), a third 3 minutes
	// after the second with no reply between (3, not 15), and one 40 days back,
	// past the 30 transcripts are kept, that counts nowhere.
	ss := sessions{files: []string{"a.jsonl", "b.jsonl"}, ts: []transcript{
		{times: []time.Time{ago(2), ago(2).Add(30 * time.Minute), ago(2).Add(time.Hour)}, replies: []reply{{at: ago(2).Add(-4 * time.Minute), model: "claude-opus-5-5", used: &tokens{}}, {at: ago(2).Add(18 * time.Minute), model: "claude-opus-5-5", used: &tokens{}}}, answers: []answer{{at: ago(2), confirm: true}, {at: ago(2).Add(30 * time.Minute)}, {at: ago(2).Add(33 * time.Minute)}}},
		{times: []time.Time{ago(40), ago(40).Add(30 * time.Minute)}, answers: []answer{{at: ago(40), confirm: true}}},
	}}
	closed := []bead{{ClosedAt: ago(3).Format(time.RFC3339)}, {ClosedAt: ago(4).Format(time.RFC3339)}, {ClosedAt: ago(40).Format(time.RFC3339)}}
	kept := func(d int, name, value string) ledgerReading {
		return ledgerReading{run: ago(d), name: name, value: value}
	}
	const asks = "dk's attention: replies that only confirmed (%)"
	ledger := []ledgerReading{
		kept(40, "deployment frequency", "9.9"), kept(33, "deployment frequency", "8.8"), kept(30, "deployment frequency", "0.2"), kept(20, "deployment frequency", "7.7"),
		kept(30, "cost", "2.00"), kept(30, asks, "14"), kept(20, asks, "77"),
	}
	// Three PRs merged to main in the last 30 days, 2, 6 and 1 hours after
	// their first commits, and one 40 days back that counts nowhere.
	merged := func(d, hours int) merge {
		var g merge
		g.MergedAt = ago(d)
		g.Commits.Nodes = make([]struct {
			Commit struct {
				Authored time.Time `json:"authoredDate"`
			} `json:"commit"`
		}, 1)
		g.Commits.Nodes[0].Commit.Authored = ago(d).Add(-time.Duration(hours) * time.Hour)
		return g
	}
	ms := []merge{merged(1, 2), merged(5, 6), merged(9, 1), merged(40, 100)}
	got = starLines(deliveryMeasure(ms, ledger, now), valueMeasure(ss, closed, ledger, now), asksMeasure(ss, ledger, now))
	want = "North Star, deployment frequency and lead time for changes: 3 PRs merged to main (0.7 a week) in the last 30 days, 2.0 hours from first commit to merge, the median of 3; guardrail: 2 PRs merged in the last 7 days, over twice the 0.3 a week of the 21 days before; about 30 days before, deployment frequency 0.2 (sdlc health, 2026-09-24)\n" +
		"North Star, dk's attention and cost: 2 beads closed in 1.0 session hours, 2.00 an hour, 8.5 of dk's minutes a closed bead (p90 0.0) in the last 30 days; about 30 days before, $2.00 a closed bead at list price (sdlc health, 2026-09-24)\n" +
		"North Star, dk's attention: replies that only confirmed: 1 of 3 replies only confirmed a recommendation (33%) in the last 30 days; about 30 days before, 14% (sdlc health, 2026-09-24)\n"
	if got != want {
		t.Errorf("starLines with kept readings =\n%s\nwant\n%s", got, want)
	}
	got = starLines(deliveryMeasure(ms, ledger[3:4], now), valueMeasure(ss, closed, ledger[3:4], now), asksMeasure(ss, ledger[6:], now))
	for line := range strings.Lines(got) {
		if !strings.HasSuffix(line, "; no earlier reading\n") {
			t.Errorf("with no reading 28 to 35 days old, line = %q, want it to end \"no earlier reading\"", line)
		}
	}
	if got := reworkMeasure(prs[2:3], nil, now); got.none != "no PR merged in the last 60 days" {
		t.Errorf("rework with no PR in 60 days = %+v, want no data", got)
	}
	// Deployment frequency is a flat guardrail with no test bench. Twelve
	// PRs, three a week: no sharp change. sweep.go is in 8 of 12 PRs, a
	// hotspot; SPEC.md, a requirements file and a test file, in all 12, are not.
	steady := make([]merge, 0, 12)
	for i := range 12 {
		g := merged(1+i*2, 1)
		for _, p := range []string{"SPEC.md", "spec/review.md", "cmd/sdlc/a_test.go", "cmd/sdlc/sweep.go"}[:3+min(1, max(0, 8-i))] {
			g.Files.Nodes = append(g.Files.Nodes, struct {
				Path string `json:"path"`
			}{p})
		}
		steady = append(steady, g)
	}
	d := deliveryMeasure(steady, nil, now)
	if r := d.readings[0]; r.direction != "flat" || r.bench != "" || r.value != "1 flags, 2.8 PRs merged a week" {
		t.Errorf("deployment frequency reading = %+v, want flat, no bench, 1 flag", r)
	}
	if !strings.HasSuffix(d.now, "; guardrail: cmd/sdlc/sweep.go changed by 8 of 12 merged PRs (66%), more than a quarter") {
		t.Errorf("hotspot: %q", d.now)
	}
	if d := deliveryMeasure(steady[1:], nil, now); !strings.HasSuffix(d.now, "; guardrail: no sharp change, no file in more than a quarter of merged PRs") {
		t.Errorf("no flag: %q", d.now)
	}
	if d := deliveryMeasure(steady[3:], nil, now); !strings.Contains(d.now, "; guardrail: 0 PRs merged in the last 7 days, under half the 3.0 a week of the 21 days before") {
		t.Errorf("a quiet week: %q", d.now)
	}
	// dk's 17 minutes in the session 2 days back go to the two beads closed
	// while it ran, 8.5 each; the bead closed 3 days back, in no session of
	// his, has none. The p90 is of all three.
	inSession := []bead{{ID: "x-1", ClosedAt: ago(2).Add(10 * time.Minute).Format(time.RFC3339)}, {ID: "x-2", ClosedAt: ago(2).Add(50 * time.Minute).Format(time.RFC3339)}, {ID: "x-3", ClosedAt: ago(3).Format(time.RFC3339)}}
	if got := valueMeasure(ss, inSession, nil, now).now; !strings.Contains(got, "5.7 of dk's minutes a closed bead (p90 8.5)") {
		t.Errorf("p90: %q", got)
	}
	if got := costliest(ss, inSession, now); got != "North Star, dk's costliest beads in the last 7 days: x-1 8.5 minutes, x-2 8.5\n" {
		t.Errorf("costliest = %q", got)
	}
}

func TestOutcomesFailsOnUnreadRating(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	gh := `case "$*" in
"pr list"*) echo '[{"number":7,"title":"feat: a","mergedAt":"2026-10-01T00:00:00Z","headRefOid":"abc","statusCheckRollup":[{"context":"sdlc/review","state":"SUCCESS"}]}]';;
*statuses*) echo 'HTTP 502' >&2; exit 1;;
esac`
	fakeBin(t, dir, "gh", gh)
	if _, err := outcomes(context.Background(), false); err == nil || !strings.Contains(err.Error(), "HTTP 502") {
		t.Errorf("outcomes with an unread rating: err %v, want gh's HTTP 502", err)
	}
}
