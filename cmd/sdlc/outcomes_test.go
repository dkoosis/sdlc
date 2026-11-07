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
// prLines shows each PR's snipe score, its rating level, a dash where it
// has none, and what reworked it; then, for each level, how many of its
// PRs were reworked.
func TestRework(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 10, d, 0, 0, 0, 0, time.UTC) }
	prs := []pr{
		{Number: 1, Title: "feat: a", MergedAt: day(1), Rating: "high: snipe scores it 0.61 and it changes 50 lines of code"},
		{Number: 2, Title: "feat: b", MergedAt: day(1), Rating: "low: snipe scores it 0.18 and it changes 40 lines of code"},
		{Number: 3, Title: "feat: c", MergedAt: day(1), Rating: "medium: snipe could not score it (snipe risk: x) and it changes 9 lines of code"},
		{Number: 4, Title: "docs: d", MergedAt: day(1)},
		{Number: 5, Title: "feat: e", MergedAt: day(1), Rating: "high: snipe scores it 0.50 and it changes 20 lines of code"},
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
	want := "#1 feat: a: 0.61 high, reverted by #9\n" +
		"#2 feat: b: 0.18 low, clean\n" +
		"#3 feat: c: - medium, reverted by aaa\n" +
		"#4 docs: d: - -, fixed by #7\n" +
		"#5 feat: e: 0.50 high, clean\n" +
		"reworked within 30 days: 3 of the last 5\n" +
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
// so, never 0.
func TestOutcomesNorthStar(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", gitConfig)
	_, err := command(t.Context(), "git", "init", "-q", "-b", "main")
	must(t, err)
	now := time.Date(2026, 10, 24, 0, 0, 0, 0, time.UTC)
	commitOn(t, now.AddDate(0, 0, -1), map[string]string{"SPEC.md": "**R1.** It MUST do a.\n", "cmd/sdlc/a.go": "package a\n", "skills/x/SKILL.md": "# x\n"})
	ago := func(d int) time.Time { return now.AddDate(0, 0, -d) }
	prs := []pr{{Number: 1, MergedAt: ago(2)}, {Number: 2, MergedAt: ago(40)}, {Number: 3, MergedAt: ago(70)}, {Number: 4, MergedAt: ago(45)}}
	got := starLines(valueMeasure(sessions{}, nil, now), reworkMeasure(prs, map[int]string{1: "fixed by #9", 2: "fixed by #9", 3: "fixed by #9"}, now), asksMeasure(sessions{}, now), sizeMeasure(t.Context(), now))
	want := "North Star, throughput, dk's attention and cost: no data, no session time in the last 60 days\n" +
		"North Star, rework: 1 of 1 PRs reworked in the last 30 days; 1 of 2 in the 30 before\n" +
		"North Star, dk's attention: replies that only confirmed: no data, no reply of dk's in the last 60 days\n" +
		"North Star, size: 1 lines of Go code (none 30 days ago), 0 lines of test Go code (none 30 days ago), 1 requirements (none 30 days ago), 5 words of SPEC.md (none 30 days ago), 1 skills (none 30 days ago)\n"
	if got != want {
		t.Errorf("starLines =\n%s\nwant\n%s", got, want)
	}
	if got := reworkMeasure(prs[2:3], nil, now); got.none != "no PR merged in the last 60 days" {
		t.Errorf("rework with no PR in 60 days = %+v, want no data", got)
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
	if _, err := outcomes(context.Background()); err == nil || !strings.Contains(err.Error(), "HTTP 502") {
		t.Errorf("outcomes with an unread rating: err %v, want gh's HTTP 502", err)
	}
}
