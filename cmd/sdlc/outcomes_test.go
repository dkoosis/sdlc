package main

import (
	"slices"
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
