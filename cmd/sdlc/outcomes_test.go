package main

import (
	"context"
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
		"new-reviewer gate: open (3 of 5 reworked, limit 4)\n" +
		"rated high: 1 of 2 reworked\n" +
		"rated low: 0 of 1 reworked\n" +
		"rated medium: 1 of 1 reworked\n"
	if got := prLines(prs, reworked(prs, undone, es)); got != want {
		t.Errorf("prLines =\n%s\nwant\n%s", got, want)
	}
	// R33's gate is open at 4 reworked PRs and closed at 5
	five, redone := []pr{}, map[int]string{}
	for n := 1; n <= 5; n++ {
		if got := prLines(five, redone); n == 5 && !strings.Contains(got, "new-reviewer gate: open (4 of 4 reworked, limit 4)\n") {
			t.Errorf("4 reworked does not leave the gate open:\n%s", got)
		}
		five, redone[n] = append(five, pr{Number: n}), "fixed by #9"
	}
	if got := prLines(five, redone); !strings.Contains(got, "new-reviewer gate: closed (5 of 5 reworked, limit 4)\n") {
		t.Errorf("5 reworked does not close the gate:\n%s", got)
	}
}

// The report ends with a line for each North Star measure, in its order.
// Lands as meant counts the PRs merged in each 30-day window and those
// neither reworked nor corrected by dk (#4 is corrected, #2 both) (#3, 70 days back, is in neither); a measure with no input,
// no session time or Next or transcripts not read, says
// so, never 0. dk's minutes and replies are read from transcripts for the last
// 30 days only, and print beside them the newest reading sdlc health kept
// 27 to 34 days before (30 days, not 33, 20 or 40), or "no earlier reading".
func TestOutcomesNorthStar(t *testing.T) {
	now := time.Date(2026, 10, 24, 0, 0, 0, 0, time.UTC)
	ago := func(d int) time.Time { return now.AddDate(0, 0, -d) }
	prs := []pr{{Number: 1, MergedAt: ago(2)}, {Number: 2, MergedAt: ago(40)}, {Number: 3, MergedAt: ago(70)}, {Number: 4, MergedAt: ago(45)}}
	got := starLines(deliveryMeasure(nil, nil, now), valueMeasure(sessions{}, nil, nil, now), landsMeasure(prs, map[int]string{1: "fixed by #9", 2: "fixed by #9", 3: "fixed by #9"}, map[int]string{4: "corrected in b-1"}, now), asksMeasure(sessions{}, nil, now))
	want := "North Star, lead time for changes: no data, no PR merged to main in the last 30 days; no earlier reading\n" +
		"North Star, dk's attention and cost: no data, no session time in the last 30 days; no earlier reading\n" +
		"North Star, lands as meant: 0 of 1 PRs landed as meant in the last 30 days (1 reworked, 0 corrected by dk); 0 of 2 in the 30 before\n" +
		"North Star, dk's attention: replies that only confirmed: no data, no reply of dk's in the last 30 days; no earlier reading\n"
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
	const lead = "limit: lead time for changes (hours)"
	ledger := []ledgerReading{
		kept(40, lead, "9.9"), kept(33, lead, "8.8"), kept(30, lead, "0.2"), kept(20, lead, "7.7"),
		kept(30, "limit: cost", "2.00"), kept(30, asks, "14"), kept(20, asks, "77"),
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
	want = "North Star, lead time for changes: 3 PRs merged to main in the last 30 days, 2.0 hours from first commit to merge, the median of 3; about 30 days before, 0.2 hours lead time (sdlc health, 2026-09-24)\n" +
		"North Star, dk's attention and cost: 2 beads closed in 1.0 session hours, 2.00 an hour, 8.5 of dk's minutes a closed bead (p90 0.0) in the last 30 days; about 30 days before, $2.00 a closed bead at list price (sdlc health, 2026-09-24)\n" +
		"North Star, dk's attention: replies that only confirmed: 1 of 3 replies only confirmed a recommendation (33%) in the last 30 days; about 30 days before, 14% (sdlc health, 2026-09-24)\n"
	if got != want {
		t.Errorf("starLines with kept readings =\n%s\nwant\n%s", got, want)
	}
	got = starLines(deliveryMeasure(ms, ledger[3:4], now), valueMeasure(ss, closed, ledger[3:4], now), asksMeasure(ss, ledger[6:], now))
	for line := range strings.Lines(got) {
		if !strings.HasSuffix(line, "; no earlier reading\n") {
			t.Errorf("with no reading 27 to 34 days old, line = %q, want it to end \"no earlier reading\"", line)
		}
	}
	if got := landsMeasure(prs[2:3], nil, nil, now); got.none != "no PR merged in the last 60 days" {
		t.Errorf("lands as meant with no PR in 60 days = %+v, want no data", got)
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
	if _, err := outcomes(context.Background(), false, false); err == nil || !strings.Contains(err.Error(), "HTTP 502") {
		t.Errorf("outcomes with an unread rating: err %v, want gh's HTTP 502", err)
	}
}

// TestRatingReadAgainPastItsDeadline: under --readings, a rating read that
// fails late in its 3s is read once more, though the 2s wait runs past
// that deadline (sdlc-v2y3.15).
func TestRatingReadAgainPastItsDeadline(t *testing.T) {
	dir := t.TempDir()
	fakeBins(t, dir, map[string]string{"gh": `[ -e "` + dir + `/failed" ] && { echo low; exit 0; }; : > "` + dir + `/failed"; sleep 0.2; echo 'HTTP 502' >&2; exit 1`})
	// the first read and the wait together pass the first read's deadline
	shorten(t, &sourceWait, time.Second)
	shorten(t, &ghRetryWait, time.Second)
	p := pr{Head: "abc", Checks: []check{{Context: ratingStatus}}}
	got, err := rating(withGHRetries(context.Background(), 1), p)
	if err != nil || got.Rating != "low" {
		t.Errorf("rating = %q, %v; want low, read the second time", got.Rating, err)
	}
}

// TestRatingReadAgainHasItsOwnDeadline: the second read of a rating that ran
// past its 3s has 3s too, not the reading's whole time (sdlc-v2y3.15).
func TestRatingReadAgainHasItsOwnDeadline(t *testing.T) {
	dir := t.TempDir()
	fakeBins(t, dir, map[string]string{"gh": "exec sleep 30"}) // exec: the kill at the deadline ends it
	shorten(t, &sourceWait, 200*time.Millisecond)
	shorten(t, &ghRetryWait, 10*time.Millisecond)
	began := time.Now()
	_, err := rating(withGHRetries(context.Background(), 1), pr{Head: "abc", Checks: []check{{Context: ratingStatus}}})
	if took := time.Since(began); err == nil || took > 8*time.Second {
		t.Errorf("rating with gh stalled: %v after %s, want an error within twice sourceWait and ghRetryWait", err, took)
	}
}

// --outcomes names the release of sdlc that shipped each PR, so a change to
// sdlc can be set beside how the PRs after it held; a PR from before the
// stamp, or shipped by a build that is no release, has none.
func TestPRLinesNameTheRelease(t *testing.T) {
	got := prLines([]pr{
		{Number: 3, Title: "feat: c", Rating: "low: x", Body: "Why.\n\n## Pre-push review\n\nshipped by dk-sdlc r1140-abc123\n\nCloses: b-1\n"},
		{Number: 2, Title: "feat: b", Rating: "low: x", Body: "## Pre-push review\n\nshipped by dk-sdlc abc123\n"},
		{Number: 1, Title: "feat: a", Rating: "low: x"},
	}, map[int]string{3: "fixed by #4"})
	if want := "#3 feat: c: low, fixed by #4, dk-sdlc r1140\n#2 feat: b: low, clean\n#1 feat: a: low, clean\n"; !strings.HasPrefix(got, want) {
		t.Errorf("got\n%s\nwant it to start\n%s", got, want)
	}
}
