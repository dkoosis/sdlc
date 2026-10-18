package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestFixedBy(t *testing.T) {
	merged := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	a, b := pr{Number: 3, MergedAt: merged}, pr{Number: 4, MergedAt: merged}
	// a fix to README lines #3 wrote, where #4 touched README elsewhere;
	// a fix to #4's lines, but past the window
	fixes := []fix{
		{line: "def fix: late", at: merged.Add(20 * 24 * time.Hour), wrote: []string{"(#4)"}},
		{line: "abc fix: readme", at: merged.Add(time.Hour), wrote: []string{"(#3)"}},
	}
	if got := fixedBy(a, fixes); got != "fixed by abc fix: readme" {
		t.Errorf("the PR that wrote the lines: got %q", got)
	}
	if got := fixedBy(b, fixes); got != clean {
		t.Errorf("a PR that only shared the file: got %q, want %q", got, clean)
	}
}

// A fix is a later merged PR that closed a bug bead. Of two later PRs that
// changed #3's lines, the one closing a task is follow-on work; only the
// one closing a bug counts.
func TestBugFixes(t *testing.T) {
	merged := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	byID := map[string]bead{"sdlc-a": {ID: "sdlc-a", Type: "task"}, "sdlc-b": {ID: "sdlc-b", Type: "bug"}}
	a := pr{Number: 3, MergedAt: merged}
	prs := []pr{
		{Number: 11, Title: "fix: the bug", MergedAt: merged.Add(2 * time.Hour), Body: "Closes: sdlc-b"},
		{Number: 10, Title: "feat: more", MergedAt: merged.Add(time.Hour), Body: "Closes: sdlc-a"},
		a,
	}
	var fixes []fix
	for _, p := range bugFixes(prs, prs, byID) {
		fixes = append(fixes, fix{line: fmt.Sprintf("#%d %s", p.Number, p.Title), at: p.MergedAt, wrote: []string{"(#3)"}})
	}
	if got := fixedBy(a, fixes); got != "fixed by #11 fix: the bug" {
		t.Errorf("got %q, want fixed by #11", got)
	}
}

// A fix opened before the last 50 PRs but merged after one of them still
// counts; a bug fix merged before the oldest of them is not a candidate.
func TestBugFixesOutsidePage(t *testing.T) {
	merged := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	byID := map[string]bead{"sdlc-b": {ID: "sdlc-b", Type: "bug"}}
	prs := []pr{{Number: 30, MergedAt: merged}}
	all := []pr{
		{Number: 31, MergedAt: merged.Add(time.Hour)},
		{Number: 5, Title: "fix: old branch", MergedAt: merged.Add(2 * time.Hour), Body: "Closes: sdlc-b"},
		{Number: 4, Title: "fix: before", MergedAt: merged.Add(-time.Hour), Body: "Closes: sdlc-b"},
	}
	var got []int
	for _, p := range bugFixes(all, prs, byID) {
		got = append(got, p.Number)
	}
	if !slices.Equal(got, []int{5}) {
		t.Errorf("got %v, want [5]", got)
	}
}

// A later fix: commit on main whose PR closes no bug bead leaves the PR
// clean.
func TestFixCommitNoBug(t *testing.T) {
	merged := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	byID := map[string]bead{"sdlc-a": {ID: "sdlc-a", Type: "task"}}
	prs := []pr{
		{Number: 10, Title: "fix: follow-on", MergedAt: merged.Add(time.Hour), Body: "Closes: sdlc-a"},
		{Number: 9, Title: "fix: no bead", MergedAt: merged.Add(time.Hour)},
	}
	var fixes []fix
	for _, p := range bugFixes(prs, prs, byID) {
		fixes = append(fixes, fix{line: p.Title, at: p.MergedAt, wrote: []string{"(#3)"}})
	}
	if got := fixedBy(pr{Number: 3, MergedAt: merged}, fixes); got != clean {
		t.Errorf("got %q, want %q", got, clean)
	}
}

func TestMergedAs(t *testing.T) {
	if m := mergedAs.FindStringSubmatch("fix: wrap leaves alone a worktree (#193)"); m == nil || m[1] != "(#193)" {
		t.Errorf("got %v, want (#193)", m)
	}
}

// botRates says, for each bot, how many of the PRs it reviewed were fixed
// later, and the same for the PRs no bot reviewed. A PR no bot reviewed
// counts only in the no-bot line.
func TestBotRates(t *testing.T) {
	merged := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	by := func(login, body string) []say {
		s := say{Body: body}
		s.Author.Login = login
		return []say{s}
	}
	prs := []pr{
		{Number: 1, MergedAt: merged, Reviews: by("cubic-dev-ai", "")},
		{Number: 2, MergedAt: merged, Reviews: by("cubic-dev-ai", "")},
		{Number: 3, MergedAt: merged, Comments: by("chatgpt-codex-connector", "Codex Review: no issues")},
		{Number: 4, MergedAt: merged},
		{Number: 5, MergedAt: merged, Comments: by("dkoosis", "looks fine")},
		{Number: 6, MergedAt: merged, Reviews: by("dkoosis", "Review: claude/sonnet\n\nnone found")},
	}
	fixes := []fix{{line: "abc fix: x", at: merged.Add(time.Hour), wrote: []string{"(#1)", "(#4)"}}}
	want := "claude: 0 of 1 reviewed PRs fixed later\n" +
		"codex: 0 of 1 reviewed PRs fixed later\n" +
		"cubic: 1 of 2 reviewed PRs fixed later\n" +
		"no bot: 1 of 2 unreviewed PRs fixed later\n"
	if got := botRates(prs, fixes); got != want {
		t.Errorf("botRates =\n%s\nwant\n%s", got, want)
	}
}

func TestChanged(t *testing.T) {
	diff := "--- a/README.md\n+++ b/README.md\n@@ -14 +14 @@ x\n-a\n+b\n@@ -20,3 +20,0 @@\n@@ -30,0 +31,2 @@\n--- /dev/null\n+++ b/new.go\n@@ -0,0 +1 @@\n"
	got := changed(diff)
	if want := []string{"-L", "14,14", "-L", "20,22"}; len(got) != 1 || !slices.Equal(got["README.md"], want) {
		t.Errorf("got %v, want README.md %v", got, want)
	}
}

func TestWroteBy(t *testing.T) {
	blame := "592eb 1 1 2\nauthor dk\nsummary feat: a thing (#3)\nfilename x\n\tline\n592eb 2 2\n\tline\nabcde 5 5 1\nsummary fix: no PR\n\tline\n"
	m := wroteBy.FindAllStringSubmatch(blame, -1)
	if len(m) != 1 || m[0][1] != "(#3)" {
		t.Errorf("got %v, want one match, (#3)", m)
	}
}

// followed scores each handoff by what the next session did with the step
// its next: named: a named bead closed or a named PR merged inside the
// window is taken; nothing named is not scored. PRs read as "#N" or
// "PRs 54, 52 and 53"; a bead as its whole id or its short one.
func TestFollowed(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 10, d, 12, 0, 0, 0, time.UTC) }
	at := func(d int) string { return day(d).Format(time.RFC3339) }
	byID := map[string]bead{
		"sdlc-vsq.1": {ID: "sdlc-vsq.1", ClosedAt: at(2)},
		"sdlc-vsq.2": {ID: "sdlc-vsq.2", UpdatedAt: at(9)},
	}
	prs := []pr{{Number: 50, MergedAt: day(4)}, {Number: 54, MergedAt: day(6)}}
	hs := []handoff{
		{day(1), "start vsq.1; then sdlc-vsq.2"},
		{day(3), "dk merges PR 50"},
		{day(5), "dk merges PRs 54, 52 and 53; then #99"},
		{day(7), "dk merges #50"},
		{day(8), "dk picks the next epic"},
	}
	want := "10-01 next: start vsq.1; then sdlc-vsq.2: taken\n" +
		"10-03 next: dk merges PR 50: taken\n" +
		"10-05 next: dk merges PRs 54, 52 and 53; then #99: taken\n" +
		"10-07 next: dk merges #50: not taken\n" +
		"10-08 next: dk picks the next epic: no step named\n" +
		"proposed step taken: 3 of 4 scored, 1 named no step\n"
	if got := followed(hs, byID, prs, day(10)); got != want {
		t.Errorf("followed =\n%s\nwant\n%s", got, want)
	}
}

// prLines shows each PR's snipe score and level from its rating, a dash
// where it has none, and for each level how many of its PRs were fixed.
func TestPRLines(t *testing.T) {
	merged := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	prs := []pr{
		{Number: 1, Title: "feat: a", MergedAt: merged, Rating: "high: snipe scores it 0.41 and it changes 50 lines of code"},
		{Number: 2, Title: "feat: b", MergedAt: merged, Rating: "low: snipe scores it 0.18 and it changes 40 lines of code"},
		{Number: 3, Title: "feat: c", MergedAt: merged, Rating: "medium: snipe could not score it (snipe risk: x) and it changes 9 lines of code"},
		{Number: 4, Title: "docs: d", MergedAt: merged},
		{Number: 5, Title: "feat: e", MergedAt: merged, Rating: "high: snipe scores it 0.50 and it changes 20 lines of code"},
	}
	fixes := []fix{{line: "abc fix: x", at: merged.Add(time.Hour), wrote: []string{"(#1)", "(#4)"}}}
	want := "#1 feat: a: 0.41 high, fixed by abc fix: x\n" +
		"#2 feat: b: 0.18 low, clean\n" +
		"#3 feat: c: - medium, clean\n" +
		"#4 docs: d: - -, fixed by abc fix: x\n" +
		"#5 feat: e: 0.50 high, clean\n" +
		"fixed after merge: 2 of the last 5\n" +
		"rated high: 1 of 2 fixed later\n" +
		"rated low: 0 of 1 fixed later\n" +
		"rated medium: 0 of 1 fixed later\n"
	if got := prLines(prs, fixes); got != want {
		t.Errorf("prLines =\n%s\nwant\n%s", got, want)
	}
}

// A rated PR whose rating gh cannot read fails the report, so it is not
// counted as unrated.
func TestOutcomesFailsOnUnreadRating(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	gh := `case "$*" in
"pr list"*) echo '[{"number":7,"title":"feat: a","mergedAt":"2026-10-01T00:00:00Z","headRefOid":"abc","statusCheckRollup":[{"context":"sdlc/review","state":"SUCCESS"}]}]';;
*statuses*) echo 'HTTP 502' >&2; exit 1;;
esac`
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte("#!/bin/sh\n"+gh+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := outcomes(context.Background()); err == nil || !strings.Contains(err.Error(), "HTTP 502") {
		t.Errorf("outcomes with an unread rating: err %v, want gh's HTTP 502", err)
	}
}
