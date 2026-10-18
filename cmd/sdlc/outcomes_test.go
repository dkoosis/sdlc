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

// changed reads the old lines a diff changes or removes, from git's -U0 and
// from GitHub's, with 3 lines of context: a run of added lines is a hunk of
// 0 lines after the line it follows, and a new file changes no old line.
func TestChanged(t *testing.T) {
	diff := "--- a/README.md\n+++ b/README.md\n@@ -14 +14 @@ x\n-a\n+b\n@@ -20,3 +20,0 @@\n-c\n-d\n-e\n@@ -30,0 +31,2 @@\n+f\n+g\n" +
		"--- a/ctx.go\n+++ b/ctx.go\n@@ -10,7 +10,8 @@\n a\n b\n c\n-d\n+D\n+E\n e\n f\n g\n" +
		"--- /dev/null\n+++ b/new.go\n@@ -0,0 +1 @@\n+n\n"
	got := changed(diff)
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
// each, $40 for its one addressed finding. The pre-push read is read back
// from the PR body, its cost over what it fixed; a Claude PR review with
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
	}
	reply := left(13, "dkoosis", "cmd/a.go", 22)
	reply.ReplyTo = 12
	claude := left(31, "dkoosis", "cmd/c.go", 7)
	claude.Body = "Review: claude/sonnet · P2 · a wrong sum\n\nx"
	remarks := map[int][]remark{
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
	want := "claude: 1 findings, 1 addressed, 0 declined, not priced\n" +
		"copilot: 1 findings, 0 addressed, 0 declined, $10.00 for none addressed\n" +
		"cubic: 3 findings, 1 addressed, 1 declined, $40.00 per addressed finding\n" +
		"dkoosis: 1 findings, 0 addressed, 0 declined, not priced\n" +
		"pre-push: 3 findings, 2 addressed, 1 declined, $0.12 per addressed finding\n"
	if got := addressed(count(prs, remarks, commits)); got != want {
		t.Errorf("addressed =\n%s\nwant\n%s", got, want)
	}
}

// A bug fix blames, SZZ style, the PR that wrote a code line it deleted
// or changed: #3 deletes a line #1 wrote and a skill's heading #6 wrote,
// as a skill's markdown is code; in the same fix it reindents a line,
// rewords a comment and changes a test, all #2's, and changes a line of
// README.md and SPEC.md, docs, which blames no one. Each blamed pair is listed, and counts against each reviewer of the
// blamed PR, merged within 30 days before the fix (#5 blames #1 40 days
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
		"b.go":      "package a\n\n// B is two.\nfunc B() int {\n\treturn 2\n}\n",
		"b_test.go": "package a\n\nvar y = 1\n",
		"b.test.ts": "const y = 1;\n",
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
	})
	day := func(d int) time.Time { return time.Date(2026, 9, d, 0, 0, 0, 0, time.UTC) }
	fixes, err := readFixes(t.Context(), []pr{{Number: 3, Title: "fix: a", MergedAt: day(10)}})
	must(t, err)
	if len(fixes) != 1 || !slices.Equal(slices.Sorted(slices.Values(fixes[0].wrote)), []string{"(#1)", "(#6)"}) {
		t.Fatalf("readFixes = %+v, want #3 to blame #1 and #6 alone", fixes)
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
