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

// A fix is a later merged PR titled fix: …, whether or not it closes a bug
// bead (#9, #10), or one that closes a bug bead under another type (#11);
// a feat: PR closing a task is not (#8). A fix blames only a PR merged
// within 14 days before it: #12 blames #3, merged 10 days before, and #13,
// 20 days after #3, blames none.
func TestBugFixesByTitle(t *testing.T) {
	merged := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	byID := map[string]bead{"sdlc-a": {ID: "sdlc-a", Type: "task"}, "sdlc-b": {ID: "sdlc-b", Type: "bug"}}
	prs := []pr{
		{Number: 11, Title: "refactor: the bug", MergedAt: merged.Add(3 * time.Hour), Body: "Closes: sdlc-b"},
		{Number: 10, Title: "fix: follow-on", MergedAt: merged.Add(2 * time.Hour), Body: "Closes: sdlc-a"},
		{Number: 9, Title: "fix: no bead", MergedAt: merged.Add(time.Hour)},
		{Number: 8, Title: "feat: more", MergedAt: merged.Add(time.Hour), Body: "Closes: sdlc-a"},
		{Number: 3, Title: "feat: a", MergedAt: merged},
	}
	var got []int
	for _, p := range bugFixes(prs, prs, byID) {
		got = append(got, p.Number)
	}
	if !slices.Equal(got, []int{11, 10, 9}) {
		t.Errorf("bugFixes = %v, want [11 10 9]", got)
	}
	fixes := []fix{
		{number: 12, at: merged.AddDate(0, 0, 10), wrote: []string{"(#3)"}},
		{number: 13, at: merged.AddDate(0, 0, 20), wrote: []string{"(#3)"}},
	}
	if got := blamed(prs, fixes); !slices.Equal(got, []escape{{12, 3}}) {
		t.Errorf("blamed = %v, want [{12 3}]", got)
	}
}

func TestMergedAs(t *testing.T) {
	if m := mergedAs.FindStringSubmatch("fix: wrap leaves alone a worktree (#193)"); m == nil || m[1] != "(#193)" {
		t.Errorf("got %v, want (#193)", m)
	}
}

// changed reads the old lines a diff changes or removes, from git's -U0 and
// from GitHub's, with 3 lines of context: a run of added lines is a hunk of
// 0 lines after the line it follows, and a new file changes no old line.
func TestChanged(t *testing.T) {
	diff := "--- a/README.md\n+++ b/README.md\n@@ -14 +14 @@ x\n-a\n+b\n@@ -20,3 +20,0 @@\n-c\n-d\n-e\n@@ -30,0 +31,2 @@\n+f\n+g\n" +
		"--- a/ctx.go\n+++ b/ctx.go\n@@ -10,7 +10,8 @@\n a\n b\n c\n-d\n+D\n+E\n e\n f\n g\n" +
		"--- /dev/null\n+++ b/new.go\n@@ -0,0 +1 @@\n+n\n"
	got := changed(diff, nil)
	want := map[string][]hunk{"README.md": {{14, 1}, {20, 3}, {30, 0}}, "ctx.go": {{13, 1}}}
	if len(got) != 2 || !slices.Equal(got["README.md"], want["README.md"]) || !slices.Equal(got["ctx.go"], want["ctx.go"]) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// addressed is a line for each reviewer with a finding: a finding is
// addressed when a commit authored after it changed its file within 3
// lines (cubic's at line 10, with line 12 changed an hour later), declined
// when it has a reply and no such change (line 22, 10 lines off; the
// commit that changed line 22 came before the finding), and neither
// otherwise (#2, with no later commit). A paid bot's review costs its
// monthly fee over its reviews that month: cubic's two in October are $20
// each, $40 for its one addressed finding. The pre-push review is read back
// from the PR body, its cost over what it fixed; a Claude review with
// no cost on the PR, and dk, are not priced.
func TestAddressed(t *testing.T) {
	oct := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	review := func(login, body string, at time.Time) []say {
		s := say{Body: body, At: at}
		s.Author.Login = login
		return []say{s}
	}
	left := func(id int, login, path string, line int) remark {
		r := remark{ID: id, Path: path, Line: line, Body: "a finding", At: oct.Add(time.Hour)}
		r.User.Login = login
		return r
	}
	prs := []pr{
		{Number: 1, Head: "h1", MergedAt: oct, Reviews: review("cubic-dev-ai", "", oct)},
		{Number: 2, Head: "h2", MergedAt: oct, Reviews: review("cubic-dev-ai", "", oct.AddDate(0, 0, 3))},
		{Number: 3, Head: "h3", MergedAt: oct, Reviews: review("dkoosis", "Review: claude/sonnet\n\n1 findings, each on its line", oct)},
		{Number: 4, Head: "h4", MergedAt: oct, Body: "Did it.\n\n## Pre-push review\n\nsonnet, $0.24: 3 findings, 2 fixed, 1 declined\n- declined P1 cmd/x.go:2 leaks: no\n"},
		{Number: 5, Head: "h5", MergedAt: oct, Reviews: review("copilot-pull-request-reviewer", "", oct)},
		{Number: 6, Head: "h6", MergedAt: oct, Reviews: review("dkoosis", "Review: agy/gemini-4-argon-high\n\n1 findings, each on its line", oct)},
		{Number: 8, Head: "h8", MergedAt: oct, Reviews: review("dkoosis", "Review: pi/kimi-k3\n\ncost $0.0300\n\n1 findings, each on its line", oct)},
		{Number: 9, Head: "h9", MergedAt: oct, Reviews: review("dkoosis", "Review: pi/deepseek-v4-pro\n\ncost $0.0100\n\nnone found", oct)},
		{Number: 10, Head: "h10", MergedAt: oct, Body: "Did it.\n\n## Pre-push review\n\nopus+test, $1.00: 3 findings, 2 fixed, 0 declined, 2 with a failing test\n"},
		{Number: 11, Head: "h11", MergedAt: oct, Body: "Did it.\n\n## Pre-push review\n\nopus+test, $0.40: 0 findings, 0 fixed, 0 declined, 0 with a failing test\n"},
	}
	reply := left(13, "dkoosis", "cmd/a.go", 22)
	reply.ReplyTo = 12
	claude := left(31, "dkoosis", "cmd/c.go", 7)
	claude.Body = "Review: claude/sonnet · P2 · a wrong sum\n\nx"
	gemini := left(61, "dkoosis", "cmd/f.go", 3)
	gemini.Body = "Review: agy/gemini-4-argon-high · P2 · a lost error\n\nx"
	kimi := left(81, "dkoosis", "cmd/g.go", 9)
	kimi.Body = "Review: pi/kimi-k3 · P2 · a lost error\n\nx"
	remarks := map[int][]remark{
		6: {gemini},
		8: {kimi},
		1: {left(11, "cubic-dev-ai[bot]", "cmd/a.go", 10), left(12, "cubic-dev-ai[bot]", "cmd/a.go", 22), reply},
		2: {left(21, "cubic-dev-ai[bot]", "cmd/b.go", 5)},
		3: {claude},
		4: {left(41, "dkoosis", "cmd/d.go", 1)},
		5: {left(51, "Copilot", "cmd/e.go", 1)}, // copilot's inline login
	}
	commits := map[int][]change{
		1: {
			{oct.Add(2 * time.Hour), "--- a/cmd/a.go\n+++ b/cmd/a.go\n@@ -12 +12 @@\n-x\n+y\n"},
			{oct, "--- a/cmd/a.go\n+++ b/cmd/a.go\n@@ -22 +22 @@\n-x\n+y\n"},
		},
		3: {{oct.Add(2 * time.Hour), "--- a/cmd/c.go\n+++ b/cmd/c.go\n@@ -4,7 +4,7 @@\n a\n b\n c\n-d\n+D\n e\n f\n g\n"}},
	}
	want := "agy, on 1 PRs it reviewed (#6 to #6): 1 findings, 0 addressed (0%), 0 declined, not priced\n" +
		"claude, on 1 PRs it reviewed (#3 to #3): 1 findings, 1 addressed (100%), 0 declined, not priced\n" +
		"copilot, on 1 PRs it reviewed (#5 to #5): 1 findings, 0 addressed (0%), 0 declined, $10.00 for none addressed\n" +
		"cubic, on 2 PRs it reviewed (#2 to #1): 3 findings, 1 addressed (33%), 1 declined, $40.00 per addressed finding\n" +
		"dkoosis, on 1 PRs it reviewed (#4 to #4): 1 findings, 0 addressed (0%), 0 declined, not priced\n" +
		"pi, on 2 PRs it reviewed (#9 to #8): 1 findings, 0 addressed (0%), 0 declined, $0.04 for none addressed\n" +
		"pre-push, on 1 PRs it reviewed (#4 to #4): 3 findings, 2 addressed (67%), 1 declined, $0.12 per addressed finding\n" +
		"pre-push+test, on 2 PRs it reviewed (#11 to #10): 3 findings, 2 addressed (67%), 0 declined, $0.70 per addressed finding, 2 with a failing test\n"
	if got := addressed(lastReviewed(prs, remarks), prs, remarks, commits); got != want {
		t.Errorf("addressed =\n%s\nwant\n%s", got, want)
	}
	// A bot is measured on its own last ownWindow PRs, however few of the
	// repo's recent PRs it reviewed.
	var many []pr
	for n := ownWindow + 5; n > 0; n-- {
		many = append(many, pr{Number: n, Reviews: review("cubic-dev-ai", "", oct)})
	}
	if own := lastReviewed(many, nil)["cubic"]; len(own) != ownWindow || own[0].Number != ownWindow+5 {
		t.Errorf("lastReviewed kept %d PRs from #%d, want the newest %d", len(own), own[0].Number, ownWindow)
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

// A PR is reworked when it is reverted, by a GitHub revert PR ("Reverts
// o/r#N") or a git revert commit on main ("This reverts commit <hash>"),
// or a bug fix blames it, within 14 days of its merge (#2's revert comes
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
		"reworked within 14 days: 3 of the last 5\n" +
		"rated high: 1 of 2 reworked\n" +
		"rated low: 0 of 1 reworked\n" +
		"rated medium: 1 of 1 reworked\n"
	if got := prLines(prs, reworked(prs, undone, es)); got != want {
		t.Errorf("prLines =\n%s\nwant\n%s", got, want)
	}
}

// A PR is new-shape when a bead it closes has metadata shape 2 (a string or
// a number); every other PR, one that closes no bead too, is older. Each
// line counts the reworked PRs of its group.
func TestReworkByShape(t *testing.T) {
	byID := map[string]bead{
		"s-1": {ID: "s-1", Metadata: map[string]any{"shape": "2"}},
		"s-2": {ID: "s-2", Metadata: map[string]any{"shape": float64(2)}},
		"s-3": {ID: "s-3"},
	}
	prs := []pr{
		{Number: 1, Body: "Closes: s-1"},
		{Number: 2, Body: "Closes: s-3"},
		{Number: 3, Body: "no bead"},
		{Number: 4, Body: "Closes: s-2"},
	}
	got := shapeLines(prs, map[int]string{1: "fixed by #9", 3: "fixed by #9"}, byID)
	want := "rework rate, new-shape beads: 1 of 2\nrework rate, older beads: 1 of 2\n"
	if got != want {
		t.Errorf("shapeLines =\n%s\nwant\n%s", got, want)
	}
	got = shapeLines(prs[:2], map[int]string{1: "fixed by #9"}, byID)
	want = "rework rate, new-shape beads: 1 of 1\nrework rate, older beads: 0 of 1\n"
	if got != want {
		t.Errorf("shapeLines =\n%s\nwant\n%s", got, want)
	}
}

// A rated PR whose rating gh cannot read fails the report, so it is not
// counted as unrated.
// Codex's trial counts only the PRs from its return to the rotation: the
// PRs it reviewed before it left would swamp the five it is judged on.
func TestCodexTrial(t *testing.T) {
	oct := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	byCodex := func(n int) pr {
		s := say{Body: "Codex Review: nothing", At: oct}
		s.Author.Login = codex.login
		return pr{Number: n, MergedAt: oct, Comments: []say{s}}
	}
	left := func(id int, path string) remark {
		r := remark{ID: id, Path: path, Line: 5, Body: "a finding", At: oct.Add(time.Hour)}
		r.User.Login = codex.login
		return r
	}
	if got, want := codexTrial(nil, nil, nil, nil), fmt.Sprintf("codex trial from #%d, on 0 of 5 PRs: 0 findings, 0 addressed, 0 declined\n", codexTrialFrom); got != want {
		t.Errorf("before any review, codexTrial = %q, want %q", got, want)
	}
	before, first, second := codexTrialFrom-1, codexTrialFrom, codexTrialFrom+1
	all := []pr{byCodex(second), byCodex(first), byCodex(before)}
	remarks := map[int][]remark{
		before: {left(1, "cmd/old.go"), left(2, "cmd/old.go"), left(3, "cmd/old.go")},
		first:  {left(4, "cmd/a.go"), left(5, "cmd/b.go")},
	}
	commits := map[int][]change{
		first: {{oct.Add(2 * time.Hour), "--- a/cmd/a.go\n+++ b/cmd/a.go\n@@ -5 +5 @@\n-x\n+y\n"}},
	}
	want := fmt.Sprintf("codex trial from #%d, on 2 of 5 PRs: 2 findings, 1 addressed (50%%), 0 declined\n", codexTrialFrom)
	if got := codexTrial(lastReviewed(all, remarks), all, remarks, commits); got != want {
		t.Errorf("codexTrial = %q, want %q", got, want)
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
	got := starLines(valueMeasure(sessions{}, nil, now), rightWork(sessions{}, nil, nil, now), reworkMeasure(prs, map[int]string{1: "fixed by #9", 2: "fixed by #9", 3: "fixed by #9"}, now), asksMeasure(sessions{}, now), sizeMeasure(t.Context(), now))
	want := "North Star, value per minute and dollar: no data, no session time in the last 60 days\n" +
		"North Star, right work at start: no data, no session with a Next in the last 60 days\n" +
		"North Star, changes need no follow-up fix: 1 of 1 PRs reworked in the last 30 days; 1 of 2 in the 30 before\n" +
		"North Star, dk asked only when needed: no data, no reply of dk's in the last 60 days\n" +
		"North Star, dk can hold the whole system in mind: 1 lines of Go (none 30 days ago), 0 lines of test Go (none 30 days ago), 1 requirements (none 30 days ago), 5 words of SPEC.md (none 30 days ago), 1 skills (none 30 days ago)\n"
	if got != want {
		t.Errorf("starLines =\n%s\nwant\n%s", got, want)
	}
	if got := reworkMeasure(prs[2:3], nil, now); got.none != "no PR merged in the last 60 days" {
		t.Errorf("rework with no PR in 60 days = %+v, want no data", got)
	}
}

// Size counts, at HEAD and at the last commit on main 30 days old, the
// non-test and test Go lines in cmd/sdlc/, SPEC.md's numbered requirements
// and words, and the skills, each count beside its old value.
func TestSize(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", gitConfig)
	_, err := command(t.Context(), "git", "init", "-q", "-b", "main")
	must(t, err)
	now := time.Date(2026, 10, 24, 0, 0, 0, 0, time.UTC)
	commitOn(t, now.AddDate(0, 0, -40), map[string]string{
		"SPEC.md":            "# Spec\n\n**R1.** It MUST do a.\n",
		"cmd/sdlc/a.go":      "package a\n\nfunc A() {}\n",
		"cmd/sdlc/a_test.go": "package a\n",
		"skills/x/SKILL.md":  "# x\n",
	})
	commitOn(t, now.AddDate(0, 0, -2), map[string]string{
		"SPEC.md":            "# Spec\n\n**R1.** It MUST do a.\n\n**R2.** It MUST do b.\n\nNot **R3.** mid-line.\n",
		"cmd/sdlc/b.go":      "package a\n\n\nfunc B() {}\n",
		"skills/y/SKILL.md":  "# y\n",
		"cmd/sdlc/b_test.go": "package a\n\n",
		"README.md":          "# a\n",
	})
	m := sizeMeasure(t.Context(), now)
	want := measure{
		name: "dk can hold the whole system in mind",
		now:  "7 lines of Go (3 30 days ago), 3 lines of test Go (1 30 days ago), 2 requirements (1 30 days ago), 15 words of SPEC.md (7 30 days ago), 2 skills (1 30 days ago)",
	}
	if m != want {
		t.Errorf("sizeMeasure =\n%+v\nwant\n%+v", m, want)
	}
}

// Beads closed per session hour and per notional dollar, in each 30-day
// window. A gap over 30 minutes adds no time; a reply written over two lines
// counts once; a headless session's time and tokens count in the window, as
// nothing names its parent; an unreadable transcript is skipped and counted.
// A model with no price, or a reply with no usage, leaves the dollars with no
// data and says why.
func TestValuePerHour(t *testing.T) {
	now := time.Date(2026, 10, 24, 0, 0, 0, 0, time.UTC)
	folder := t.TempDir()
	at := func(d int, min int) string {
		return now.AddDate(0, 0, -d).Add(time.Duration(min) * time.Minute).Format(time.RFC3339)
	}
	line := func(when string) string { return `{"type":"user","timestamp":"` + when + `"}` + "\n" }
	said := func(when, id, model, usage string) string {
		return `{"type":"assistant","timestamp":"` + when + `","message":{"id":"` + id + `","model":"` + model + `"` + usage + `}}` + "\n"
	}
	write := func(name, s string) {
		must(t, os.MkdirAll(filepath.Dir(filepath.Join(folder, name)), 0o755))
		must(t, os.WriteFile(filepath.Join(folder, name), []byte(s), 0o644))
	}
	// 20 minutes and $4: the 40-minute gap adds nothing, m1 is one reply.
	opus := `,"usage":{"input_tokens":1000000,"output_tokens":0}`
	write("a.jsonl", line(at(1, 0))+said(at(1, 10), "m1", "claude-opus-5-5", opus)+said(at(1, 10), "m1", "claude-opus-5-5", opus)+line(at(1, 50))+line(at(1, 60)))
	// A headless builder's 20 minutes and $1.
	write("h.jsonl", `{"type":"user","entrypoint":"sdk-cli","timestamp":"`+at(1, 120)+`"}`+"\n"+said(at(1, 140), "m2", "claude-sonnet-5-5", `,"usage":{"output_tokens":100000}`))
	// 30 minutes, a gap of exactly the limit, and $2 of input and cache read, 40 days back.
	write("b.jsonl", line(at(40, 0))+said(at(40, 30), "m3", "claude-fable-5-1", `,"usage":{"input_tokens":100000,"cache_read_input_tokens":1000000}`))
	// A subagent's cache writes, $0.33 (half cached for an hour), with its session.
	write("a/subagents/s.jsonl", said(at(1, 0), "m4", "claude-haiku-5-5", `,"usage":{"cache_creation_input_tokens":2000000,"cache_creation":{"ephemeral_1h_input_tokens":1000000}}`)+line(at(1, 0)))
	must(t, os.Mkdir(filepath.Join(folder, "unreadable.jsonl"), 0o755))
	closed := []bead{{ClosedAt: at(2, 0)}, {ClosedAt: at(3, 0)}, {ClosedAt: at(35, 0)}, {ClosedAt: at(70, 0)}, {}}
	want := measure{
		name:   "value per minute and dollar",
		now:    "2 beads closed in 0.7 session hours, 3.00 an hour, and 0.376 a notional dollar ($5.33 notional) in the last 30 days",
		before: "1 beads closed in 0.5 session hours, 2.00 an hour, and 0.500 a notional dollar ($2.00 notional) in the 30 before",
		note:   "1 unreadable transcripts skipped; 1 headless sessions counted in their window, as no transcript names the session that started one",
	}
	if got := valueMeasure(readSessions(folder, now), closed, now); got != want {
		t.Errorf("valueMeasure =\n%+v\nwant\n%+v", got, want)
	}
	write("c.jsonl", line(at(3, 0))+said(at(3, 6), "n1", "claude-opus-5-5", "")+said(at(3, 12), "n2", "claude-x-9", opus))
	got := valueMeasure(readSessions(folder, now), closed, now)
	if got.now != "2 beads closed in 0.9 session hours, 2.31 an hour in the last 30 days" {
		t.Errorf("with no price, now = %q", got.now)
	}
	if !strings.HasPrefix(got.note, "no data for dollars: a reply in c.jsonl has no usage, model claude-x-9 is not in the price table; ") {
		t.Errorf("with no price, note = %q", got.note)
	}
}

// The share of sessions whose first sdlc start, ship or merge acts on the
// bead or PR the banner's Next named, in each 30-day window (nug
// d2cbc2487203). Only the first counts; ship acts on its branch's bead, and
// a merge on the Next's bead's PR; sdlc named in a string, or run with
// --help, is no work; another tool's input in the reply hides nothing; a
// word such as non-nil in the Next is no bead. A session with no first work is counted
// apart, not as a miss; one with no Next naming a bead or PR gives no data
// and is counted in the note; headless sessions and subagents are left out.
func TestFirstWork(t *testing.T) {
	now := time.Date(2026, 10, 24, 0, 0, 0, 0, time.UTC)
	folder := t.TempDir()
	at := func(d int) string { return now.AddDate(0, 0, -d).Format(time.RFC3339) }
	banner := func(d int, next string) string {
		return `{"type":"attachment","timestamp":"` + at(d) + `","attachment":{"hookEvent":"SessionStart","stdout":"{\"hookSpecificOutput\":{\"additionalContext\":\"▌ ★ goal\\n\\n▶ Next ` + next + `\\n  why: it is next\"}}"}}` + "\n"
	}
	call := func(d int, branch, name, input string) string {
		return `{"type":"assistant","timestamp":"` + at(d) + `","gitBranch":"` + branch + `","message":{"model":"claude-opus-5-5","content":[{"type":"text","text":"so"},{"type":"tool_use","name":"` + name + `","input":` + input + `}]}}` + "\n"
	}
	bash := func(d int, command string) string { return call(d, "main", "Bash", `{"command":"`+command+`"}`) }
	write := func(name string, lines ...string) {
		must(t, os.MkdirAll(filepath.Dir(filepath.Join(folder, name)), 0o755))
		must(t, os.WriteFile(filepath.Join(folder, name), []byte(strings.Join(lines, "")), 0o644))
	}
	// The last 30 days: 4 of 5 act on the Next, 1 has no first work.
	write("a.jsonl", banner(1, "(build): fix the non-nil bug; start sdlc-abc.1: a"), strings.Replace(bash(1, "cd /x && bin/sdlc start sdlc-abc.1"), `[{"type":"text"`, `[{"type":"tool_use","name":"mcp__x","input":{"args":["a"],"command":{}}},{"type":"text"`, 1))
	write("b.jsonl", banner(1, "(build): start sdlc-abc.1: a"), bash(1, "sdlc start sdlc-xyz.2 && sdlc start sdlc-abc.1"), bash(1, "sdlc start sdlc-abc.1"))
	write("c.jsonl", banner(2, "(ship): merge #7: sdlc merge 7"), call(2, "main", "Skill", `{"skill":"sdlc:merge","args":"7"}`))
	write("d.jsonl", banner(3, "(build): continue sdlc-abc.2: b"), call(3, "sdlc-abc.2-b", "Bash", `{"command":"sdlc ship --commit /tmp/msg"}`))
	write("e.jsonl", banner(4, "(test): dk merges sdlc-abc.3's PR"), bash(4, "bin/sdlc merge 12"))
	write("f.jsonl", banner(5, "(build): start sdlc-abc.1: a"), bash(5, "bin/sdlc --outcomes; bin/sdlc start --help 2>&1"), bash(5, `bd create \"t\" -d \"a\nsdlc start sdlc-abc.1\"`), call(5, "main", "Skill", `{"skill":"sdlc:pr"}`))
	// The 30 before: 1 of 2; the ship closes another bead.
	write("g.jsonl", banner(40, "(build): start sdlc-abc.4: c"), bash(40, "sdlc ship --commit /tmp/m --closes sdlc-abc.5"))
	write("h.jsonl", banner(41, "(build): start sdlc-abc.4: c"), bash(41, "sdlc start sdlc-abc.4"))
	// Counted apart: a Next that names neither, and no banner; 70 days back is in no window.
	write("i.jsonl", banner(1, "(discover): dk names the next epic's goal"), bash(1, "sdlc start sdlc-abc.1"))
	write("j.jsonl", bash(1, "sdlc start sdlc-abc.1"))
	write("k.jsonl", bash(70, "sdlc start sdlc-abc.1"))
	// Left out: a headless session and a subagent.
	write("l.jsonl", strings.Replace(banner(1, "(build): start sdlc-abc.1: a"), `"type":"attachment"`, `"type":"attachment","entrypoint":"sdk-cli"`, 1), bash(1, "sdlc start sdlc-xyz.2"))
	write("a/subagents/s.jsonl", bash(1, "sdlc start sdlc-xyz.2"))
	known := []bead{{ID: "sdlc-zzz.1"}}
	prs := []pr{{Number: 12, Branch: "sdlc-abc.3-d"}, {Number: 7, Branch: "sdlc-abc.9-e"}}
	want := measure{
		name:   "right work at start",
		now:    "4 of 5 sessions' first work acted on the Next, 1 with no first work, in the last 30 days",
		before: "1 of 2 sessions' first work acted on the Next, 0 with no first work, in the 30 before",
		note:   "2 sessions with no Next naming a bead or PR not counted",
	}
	if got := rightWork(readSessions(folder, now), prs, known, now); got != want {
		t.Errorf("rightWork =\n%+v\nwant\n%+v", got, want)
	}
	if got := rightWork(readSessions(folder, now.AddDate(0, 0, -30)), prs, known, now.AddDate(0, 0, -30)); got.before != "no session with a Next in the 30 before" {
		t.Errorf("with no session 30 to 60 days back, before = %q", got.before)
	}
	got := starLines(want)
	if !strings.Contains(got, "North Star, right work at start: 4 of 5 sessions' first work acted on the Next, 1 with no first work, in the last 30 days; 1 of 2 sessions' first work acted on the Next, 0 with no first work, in the 30 before; 2 sessions with no Next naming a bead or PR not counted\n") {
		t.Errorf("starLines =\n%s", got)
	}
}

// dk's replies in each 30-day window, and the share that only confirmed a
// recommendation: a turn he typed and an AskUserQuestion answer are
// replies; "yes" after text ending in ? or saying it recommends, or the
// (Recommended) option, only confirms; a longer reply, another option, or a
// "yes" after a statement does not; in a session where sdlc:charter or
// sdlc:triage ran, none does; a headless session and a subagent's have no
// dk; a transcript it cannot read is skipped and counted. No text is in the
// line.
func TestUnneededAsks(t *testing.T) {
	now := time.Date(2026, 10, 24, 0, 0, 0, 0, time.UTC)
	folder := t.TempDir()
	at := func(d int) string { return now.AddDate(0, 0, -d).Format(time.RFC3339) }
	said := func(d int, text string) string {
		return `{"type":"assistant","timestamp":"` + at(d) + `","message":{"id":"m","model":"claude-opus-5-5","content":[{"type":"text","text":"` + text + `"}]}}` + "\n"
	}
	dk := func(d int, text string) string {
		return `{"type":"user","timestamp":"` + at(d) + `","message":{"role":"user","content":"` + text + `"}}` + "\n"
	}
	askQ := func(d int, id string) string {
		return `{"type":"assistant","timestamp":"` + at(d) + `","message":{"id":"` + id + `","model":"claude-opus-5-5","content":[{"type":"tool_use","id":"` + id + `","name":"AskUserQuestion","input":{"questions":[{"question":"Which?","options":[{"label":"A (Recommended)"},{"label":"B"}]}]}}]}}` + "\n"
	}
	answer := func(d int, id, pick string) string {
		return `{"type":"user","timestamp":"` + at(d) + `","message":{"role":"user","content":[{"tool_use_id":"` + id + `","type":"tool_result","content":"User has answered your questions: \"Which?\"=\"` + pick + `\". You can now continue."}]},"toolUseResult":{"questions":[{"options":[{"label":"A (Recommended)"}]}]}}` + "\n"
	}
	write := func(name, s string) {
		must(t, os.MkdirAll(filepath.Dir(filepath.Join(folder, name)), 0o755))
		must(t, os.WriteFile(filepath.Join(folder, name), []byte(s), 0o644))
	}
	// Last 30 days: 13 replies, 6 only confirming ("Yes.", "go", the Recommended
	// option and five "yes" to a recommendation, one said before later text
	// and one sent with an image; Claude Code's own block, a compaction summary
	// and a task notification are no reply; a turn dk queued while Claude
	// worked is, with an image or not, and a "yes" after it answers nothing);
	// "ok" after a statement is a reply that confirms nothing, a command is no
	// reply, and an interrupted AskUserQuestion call is none, the turn after it
	// is; text ending in ? before an AskUserQuestion call is one recommendation
	// with it.
	write("a.jsonl", said(1, "Ship it?")+dk(1, "Yes.")+
		said(1, "Rename it?")+dk(1, "yes, and also rename the test")+
		said(2, "Done.")+dk(2, "ok")+
		said(2, "Next?")+dk(2, "<command-name>/clear</command-name>")+dk(2, "go")+
		askQ(3, "t1")+answer(3, "t1", "A (Recommended)")+
		askQ(3, "t2")+answer(3, "t2", "B")+
		said(3, "Which one?")+askQ(3, "t4")+answer(3, "t4", "B")+dk(3, "ok")+
		said(4, "I recommend the first. It is smaller.")+dk(4, "yes")+
		said(4, "I recommend the second.")+dk(4, "yes, and rename the test")+
		said(5, "I recommend merging #12.")+said(5, "Waiting on CI.")+dk(5, "yes")+
		said(6, "I recommend the smaller one.")+`{"type":"user","timestamp":"`+at(6)+`","message":{"role":"user","content":[{"type":"text","text":"yes"},{"type":"image","source":{}}]}}`+"\n"+
		`{"type":"user","isMeta":true,"timestamp":"`+at(6)+`","message":{"role":"user","content":[{"type":"text","text":"Base directory for this skill"}]}}`+"\n"+
		said(7, "I recommend the first.")+dk(7, "yes")+
		`{"type":"user","isCompactSummary":true,"timestamp":"`+at(7)+`","message":{"role":"user","content":"This session is being continued"}}`+"\n"+
		said(7, "I recommend the second.")+`{"type":"attachment","timestamp":"`+at(7)+`","attachment":{"type":"queued_command","prompt":"use the third instead","origin":{"kind":"human"}}}`+"\n"+dk(7, "yes")+
		said(8, "I recommend the first.")+`{"type":"attachment","timestamp":"`+at(8)+`","attachment":{"type":"queued_command","prompt":[{"type":"text","text":"yes"},{"type":"image","source":{}}],"origin":{"kind":"human"}}}`+"\n"+
		`{"type":"attachment","timestamp":"`+at(7)+`","attachment":{"type":"queued_command","prompt":"<task-notification>done</task-notification>","origin":{"kind":"task-notification"}}}`+"\n"+
		askQ(5, "t5")+`{"type":"user","timestamp":"`+at(5)+`","message":{"role":"user","content":[{"tool_use_id":"t5","type":"tool_result","content":"[Request interrupted by user for tool use]"}]}}`+"\n"+dk(5, "use B instead, and rename it"))
	must(t, os.Mkdir(filepath.Join(folder, "z.jsonl"), 0o755))
	// 40 days back, a charter: 2 replies, none counted.
	write("b.jsonl", `{"type":"assistant","timestamp":"`+at(40)+`","message":{"id":"s","model":"claude-opus-5-5","content":[{"type":"tool_use","id":"s","name":"Skill","input":{"skill":"sdlc:charter"}}]}}`+"\n"+
		said(40, "Is that the goal?")+dk(40, "yes")+askQ(41, "t3")+answer(41, "t3", "A (Recommended)"))
	// A triage typed as a command, 45 days back: 1 reply, not counted.
	write("c.jsonl", dk(45, "<command-name>/sdlc:triage</command-name>")+said(45, "Merge it?")+dk(45, "approve"))
	// The retired name, typed as a command in an old session, 46 days back: 1 reply, not counted.
	write("d.jsonl", dk(46, "<command-name>/sdlc:brief</command-name>")+said(46, "Is that the goal?")+dk(46, "yes"))
	// No dk: a headless session and a subagent's.
	write("h.jsonl", `{"type":"user","entrypoint":"sdk-cli","timestamp":"`+at(1)+`"}`+"\n"+said(1, "Ok?")+dk(1, "yes"))
	write("a/subagents/s.jsonl", said(1, "Ok?")+dk(1, "yes"))
	want := measure{
		name:   "dk asked only when needed",
		now:    "8 of 17 replies only confirmed a recommendation (47%) in the last 30 days",
		before: "0 of 4 replies only confirmed a recommendation (0%) in the 30 before",
		note:   "1 unreadable transcripts skipped",
	}
	if got := asksMeasure(readSessions(folder, now), now); got != want {
		t.Errorf("asksMeasure =\n%+v\nwant\n%+v", got, want)
	}
	empty := t.TempDir()
	must(t, os.Mkdir(filepath.Join(empty, "z.jsonl"), 0o755))
	if got := asksMeasure(readSessions(empty, now), now).none; got != "no reply of dk's in the last 60 days; 1 unreadable transcripts skipped" {
		t.Errorf("with only an unreadable transcript, none = %q", got)
	}
	line := starLines(asksMeasure(readSessions(folder, now), now))
	if !strings.Contains(line, "North Star, dk asked only when needed: 8 of 17 replies only confirmed a recommendation (47%) in the last 30 days; 0 of 4 replies only confirmed a recommendation (0%) in the 30 before; 1 unreadable transcripts skipped\n") || strings.Contains(line, "Ship it") || strings.Contains(line, "Which") || strings.Contains(line, "recommend the") {
		t.Errorf("starLines asks line:\n%s", line)
	}
}

// The simplify lines sum, for each model, the newest 20 PRs whose body has
// its line; the line with no model, from before the trial, is haiku's.
func TestSimplified(t *testing.T) {
	var prs []pr
	for range 21 {
		prs = append(prs, pr{Body: "## Simplify\n\n- agy a.go:1 cut it\nsimplify haiku, $0.02: 0 suggestions\nsimplify agy, not priced: 1 suggestions\n"}, pr{Body: "no section"})
	}
	tests := []struct {
		name string
		prs  []pr
		want string
	}{
		{"none", nil, "simplify haiku, on 0 PRs: 0 suggestions, $0.00\nsimplify agy, on 0 PRs: 0 suggestions, not priced\n"},
		{"newest 20", prs, "simplify haiku, on 20 PRs: 0 suggestions, $0.40\nsimplify agy, on 20 PRs: 20 suggestions, not priced\n"},
		{"old line", []pr{{Body: "## Simplify\n\nsimplify haiku, $0.01: 1 suggestions\n"}, {Body: "## Simplify\r\n\r\nsimplify, $0.02: 3 suggestions\r\n"}},
			"simplify haiku, on 2 PRs: 4 suggestions, $0.03\nsimplify agy, on 0 PRs: 0 suggestions, not priced\n"},
	}
	for _, tt := range tests {
		if got := simplified(tt.prs); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// A PR with agy's paired read and no inline comment still has its later
// commits read, so --outcomes can count what they addressed. A commit before
// the read is not read.
func TestReadPRFindingsReadsCommitsAfterPairedRead(t *testing.T) {
	bin := t.TempDir()
	fakeBins(t, bin, map[string]string{"gh": `case "$*" in
*pulls/7/comments) echo '[[]]' ;;
*pulls/7/commits) echo '[[{"sha":"old","commit":{"author":{"date":"2026-10-31T11:00:00Z"}}},{"sha":"new","commit":{"author":{"date":"2026-10-31T13:00:00Z"}}}]]' ;;
*commits/new) echo 'the diff' ;;
*) echo "unexpected: $*" >&2; exit 1 ;;
esac`})
	body := "## Pre-push review\n\nagy gemini-4-argon-high, read 2026-10-31T12:00:00Z: 0 findings, 0 Claude's read did not make\n"
	_, commits, err := readPRFindings(t.Context(), pr{Number: 7, Body: body})
	if err != nil || len(commits) != 1 || !strings.Contains(commits[0].diff, "the diff") {
		t.Errorf("got %v, %+v; want the one commit after the read", err, commits)
	}
}

// A bug fix blames, SZZ style, the PR that wrote a code line it deleted
// or changed: #3 deletes a line #1 wrote; in the same fix it reindents a
// line, rewords a comment and changes a test, all #2's, changes a line of
// README.md and SPEC.md and a skill's heading #6 wrote, all docs, as any
// markdown is (dk, 2026-10-27), and bumps plugin.json's version, which
// blame no one. Each blamed pair is listed, and counts against each reviewer of the
// blamed PR, merged within 14 days before the fix (#5 blames #1 40 days
// late, so not), beside the findings it got addressed.
func TestEscapes(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", gitConfig)
	commit := func(subject string, files map[string]string) {
		for path, s := range files {
			must(t, os.WriteFile(path, []byte(s), 0o644))
		}
		for _, args := range [][]string{{"add", "-A"}, {"commit", "-q", "-m", subject}} {
			_, err := command(t.Context(), "git", args...)
			must(t, err)
		}
	}
	_, err := command(t.Context(), "git", "init", "-q", "-b", "main")
	must(t, err)
	must(t, os.MkdirAll("skills/x", 0o755))
	commit("docs: start (#0)", map[string]string{"README.md": "# a\n\nIt does a.\n", "SPEC.md": "R1 a.\n"})
	commit("feat: a (#1)", map[string]string{"a.go": "package a\n\nfunc A() int {\n\tx := 1\n\treturn x\n}\n"})
	commit("feat: b (#2)", map[string]string{
		"b.go":        "package a\n\n// B is two.\nfunc B() int {\n\treturn 2\n}\n",
		"b_test.go":   "package a\n\nvar y = 1\n",
		"b.test.ts":   "const y = 1;\n",
		"plugin.json": "{\n  \"name\": \"b\",\n  \"version\": \"0.1.0\"\n}\n",
	})
	commit("feat: skill (#6)", map[string]string{"skills/x/SKILL.md": "# x\n\n## Steps\n\n1. Do x.\n"})
	commit("fix: a (#3)", map[string]string{
		"a.go":              "package a\n\nfunc A() int {\n\treturn 3\n}\n",
		"b.go":              "package a\n\n// B is 2.\nfunc B() int {\n    return 2\n}\n",
		"b_test.go":         "package a\n\nvar y = 2\n",
		"b.test.ts":         "const y = 2;\n",
		"skills/x/SKILL.md": "# x\n\n## Then\n\n1. Do x.\n",
		"README.md":         "# a\n\nIt does b.\n",
		"SPEC.md":           "R1 b.\n",
		"plugin.json":       "{\n  \"name\": \"b\",\n  \"version\": \"0.1.1\"\n}\n",
	})
	day := func(d int) time.Time { return time.Date(2026, 9, d, 0, 0, 0, 0, time.UTC) }
	fixes, err := readFixes(t.Context(), []pr{{Number: 3, Title: "fix: a", MergedAt: day(10)}})
	must(t, err)
	if len(fixes) != 1 || !slices.Equal(fixes[0].wrote, []string{"(#1)"}) {
		t.Fatalf("readFixes = %+v, want #3 to blame #1 alone", fixes)
	}
	fixes = append(fixes, fix{number: 5, at: day(1).AddDate(0, 0, 40), wrote: []string{"(#1)"}})
	by := func(login string) []say {
		s := say{}
		s.Author.Login = login
		return []say{s}
	}
	prs := []pr{
		{Number: 1, MergedAt: day(1), Reviews: by("cubic-dev-ai"), Body: "## Pre-push review\n\nsonnet, $0.10: 1 findings, 1 fixed, 0 declined\n"},
		{Number: 2, MergedAt: day(2), Reviews: by("cubic-dev-ai")},
		{Number: 4, MergedAt: day(3)},
	}
	want := "fix #3 blames #1\n" +
		"cubic escape ratio: 2 addressed of 3, 1 escaped, on 2 reviewed PRs\n" +
		"pre-push escape ratio: 1 addressed of 2, 1 escaped, on 1 reviewed PRs\n" +
		"no reviewer: 0 escaped, on 1 PRs\n"
	if got := escaped(prs, nil, map[string]int{"cubic": 2, "pre-push": 1}, blamed(prs, fixes)); got != want {
		t.Errorf("escaped =\n%s\nwant\n%s", got, want)
	}
}

// --outcomes reads agy's paired read back from the PR body: how many of its
// findings Claude's read did not make, and which a commit authored after the
// read addressed. A commit before the read, or far from the line, addresses
// nothing; a CRLF body reads the same; a PR with no paired read is not counted.
func TestPairedOutcomes(t *testing.T) {
	at := time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)
	got := reading{model: agyModel, findings: []finding{
		{Path: "a.go", Line: 10, Severity: "P2", Title: "a lost error"},
		{Path: "b.go", Line: 50, Severity: "P3", Title: "a wrong\nsum"},
		{Path: "c.go", Line: 7, Severity: "P2", Title: "a leak"},
	}}
	by := reading{model: "opus", findings: []finding{{Path: "c.go", Line: 9, Severity: "P1", Title: "the same leak"}}}
	body := "Did it.\n\n## Pre-push review\n\nopus, $0.24: 1 findings, 0 fixed, 0 declined\n" + pairedSection(got, by, at)
	const lines = "agy gemini-4-argon-high, read 2026-10-31T12:00:00Z: 3 findings, 2 Claude's read did not make\n" +
		"- agy only P2 a.go:10 a lost error\n- agy only P3 b.go:50 a wrong sum\n- agy also P2 c.go:7 a leak\n"
	if !strings.HasSuffix(body, lines) {
		t.Fatalf("the section:\n%s\nwant it to end:\n%s", body, lines)
	}
	if kept := pairedLines(body + "\nCloses: x\n"); kept != lines {
		t.Errorf("a later push keeps %q, want %q", kept, lines)
	}
	if prePush.FindStringSubmatch(body)[2] != "0.24" {
		t.Error("the pre-push review's cost no longer reads first")
	}
	hunk := func(path string, line int) string {
		return fmt.Sprintf("diff --git a/%s b/%s\n--- a/%s\n+++ b/%s\n@@ -%d,1 +%d,1 @@\n-old\n+new\n", path, path, path, path, line, line)
	}
	prs := []pr{{Number: 8, Body: "no paired read"}, {Number: 7, Body: body}, {Number: 6, Body: strings.ReplaceAll(body, "\n", "\r\n")}}
	commits := map[int][]change{
		7: {{at.Add(time.Hour), hunk("a.go", 10)}, {at.Add(-time.Hour), hunk("b.go", 50)}, {at.Add(time.Hour), hunk("c.go", 90)}},
		6: {{at.Add(time.Hour), hunk("c.go", 7)}},
	}
	want := "agy's paired read, on 2 PRs: 6 findings, 4 Claude's read did not make, 2 addressed, not priced\n" +
		"  addressed, #7, only: P2 a.go:10 a lost error\n" +
		"  addressed, #6, also: P2 c.go:7 a leak\n"
	if got := paired(prs, commits); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	if got := paired(prs[:1], commits); got != "" {
		t.Errorf("no paired read: got %q", got)
	}
	unread := pairedSection(got, reading{}, at)
	if strings.Contains(unread, "did not make") || !strings.Contains(unread, "- agy unpaired P2 a.go:10") {
		t.Errorf("Claude did not read, yet: %s", unread)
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
