package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A diff that only adds module-map entries with mayImport [] adds leaves;
// one that removes a line or lets an entry import a package moves a wall
// (sdlc-ro8: #563 reached dk for a leaf alone).
func TestLeavesOnly(t *testing.T) {
	const head = "+++ b/docs/module-map.yaml\n@@ -40,0 +41,5 @@\n"
	leaf := "+\n+  - path: internal/x\n+    owns: \"x\"\n+    doesNotKnow: \"y\"\n+    mayImport: []\n"
	for diff, want := range map[string]bool{
		"":          false,
		head + leaf: true,
		"+++ b/SPEC.md\n@@ -1 +1 @@\n+**R9.** New.\n" + head + leaf:                     true,
		head + "+  - path: internal/x\n+    mayImport: [internal/nug]\n":                false,
		head + leaf + "@@ -9 +9 @@\n-    mayImport: []\n+    mayImport: [internal/x]\n": false,
		head + "+  - path: internal/x\n+    owns: \"x\"\n":                              false,
		head + "+patterns:\n" + leaf:                                                    false,
		"--- a/docs/module-map.yaml\n+++ /dev/null\n@@ -1 +0,0 @@\n-x\n":                false,
	} {
		if got := leavesOnly(diff); got != want {
			t.Errorf("%q: got %v, want %v", diff, got, want)
		}
	}
}

// ruleEdits reads a -U0 diff of SPEC.md and AGENTS.md: an added, a changed
// and a removed rule or bullet, each with its file, sign and line number
// (the new file's for an addition, the old one's for a removal).
func TestRuleEdits(t *testing.T) {
	for _, c := range []struct {
		name, diff string
		want       []ruleEdit
	}{
		{"none", "", nil},
		{"an added rule", "--- a/SPEC.md\n+++ b/SPEC.md\n@@ -4,0 +5 @@\n+**R2.** It MUST b.\n", []ruleEdit{{"SPEC.md", "+**R2.** It MUST b.", 5}}},
		{"a changed rule", "--- a/SPEC.md\n+++ b/SPEC.md\n@@ -3 +3 @@\n-**R1.** old.\n+**R1.** new.\n", []ruleEdit{{"SPEC.md", "-**R1.** old.", 3}, {"SPEC.md", "+**R1.** new.", 3}}},
		{"a removed question", "--- a/SPEC.md\n+++ b/SPEC.md\n@@ -7 +6,0 @@\n-**Q4.** Why?\n", []ruleEdit{{"SPEC.md", "-**Q4.** Why?", 7}}},
		{"bullets in both files", "--- a/SPEC.md\n+++ b/SPEC.md\n@@ -9,0 +10,2 @@\n+- one\n+- two\n--- a/AGENTS.md\n+++ b/AGENTS.md\n@@ -2 +2 @@\n-- old\n+- new\n",
			[]ruleEdit{{"SPEC.md", "+- one", 10}, {"SPEC.md", "+- two", 11}, {"AGENTS.md", "-- old", 2}, {"AGENTS.md", "+- new", 2}}},
		{"a removed and a changed SPEC.md bullet", "--- a/SPEC.md\n+++ b/SPEC.md\n@@ -12 +11,0 @@\n-- Unless red.\n@@ -20 +19 @@\n-- old bullet\n+- new bullet\n", []ruleEdit{{"SPEC.md", "-- Unless red.", 12}, {"SPEC.md", "-- old bullet", 20}, {"SPEC.md", "+- new bullet", 19}}},
		{"a deleted file counts under its old path", "--- a/AGENTS.md\n+++ /dev/null\n@@ -1 +0,0 @@\n-- gone\n", []ruleEdit{{"AGENTS.md", "-- gone", 1}}},
		{"git's own header lines count nowhere", "diff --git a/SPEC.md b/SPEC.md\nindex 1..2 100644\n--- a/SPEC.md\n+++ b/SPEC.md\n@@ -2,0 +3 @@\n+- a\n+- b\n", []ruleEdit{{"SPEC.md", "+- a", 3}, {"SPEC.md", "+- b", 4}}},
		{"another file, prose and a rule outside SPEC.md", "--- a/README.md\n+++ b/README.md\n@@ -1 +1 @@\n-- a\n+- b\n--- a/AGENTS.md\n+++ b/AGENTS.md\n@@ -5 +5 @@\n-**R1.** x\n+plain\n", nil},
	} {
		if got := ruleEdits(c.diff); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

// list reads names as prose.
func TestRuleProse(t *testing.T) {
	for in, want := range map[string]string{"": "", "R9": "R9", "R9 R11": "R9 and R11", "R9 R11 R14": "R9, R11 and R14"} {
		if got := list(strings.Fields(in)); got != want {
			t.Errorf("list(%q) = %q, want %q", in, got, want)
		}
	}
}

// A repo's module map names more paths only dk reviews, under a top-level
// dkReviews list; a map without the key adds none (mn-0f94).
func TestDKReviewsIn(t *testing.T) {
	for name, tc := range map[string]struct {
		text string
		want []string
	}{
		"block":   {"# c\ndkReviews:\n  # why\n  - a/b.yaml\n  - \"c/\" # dir\n\nmodules:\n  - path: x\n", []string{"a/b.yaml", "c/"}},
		"flow":    {"dkReviews: [a.yaml, 'd/']\nmodules:\n", []string{"a.yaml", "d/"}},
		"no key":  {"modules:\n  - path: x\n", nil},
		"nested":  {"modules:\n  dkReviews:\n    - x\n", nil},
		"stopped": {"dkReviews:\n  - a\nmodules:\n  - b\n", []string{"a"}},
	} {
		if got := dkReviewsIn(tc.text); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}

func TestRateRepoDKReviews(t *testing.T) {
	paths := []string{"internal/nug/relations.yaml", "internal/schema/kinds/"}
	for name, tc := range map[string]struct {
		paths []string
		file  string
		high  bool
	}{
		"file listed":     {paths, "internal/nug/relations.yaml", true},
		"under a dir":     {paths, "internal/schema/kinds/person.yaml", true},
		"other file":      {paths, "internal/nug/other.go", false},
		"key absent":      {nil, "internal/nug/relations.yaml", false},
		"dir prefix only": {paths, "internal/schema/kindsx.go", false},
	} {
		level, why := rate(pr{Paths: tc.paths, Files: []file{{Path: tc.file, Additions: 5}}})
		if tc.high != (level == levelHigh) || tc.high && !strings.Contains(why, "which only dk reviews") {
			t.Errorf("%s: got %s: %s", name, level, why)
		}
	}
}

// The scenarios' fake mnemd-refine files a question as the real one does:
// the same four headings and words from "## What changes" on, and a second
// question with the same title refused as already in the queue. CI
// installs no mnemd, so there it is skipped.
func TestReviewQueueContract(t *testing.T) {
	refine, err := exec.LookPath("mnemd-refine")
	if err != nil {
		t.Skip("no mnemd-refine on PATH: CI does not install it")
	}
	dir := t.TempDir()
	fake := filepath.Join(dir, "bin", "mnemd-refine")
	must(t, linkFake(filepath.Dir(fake), "mnemd-refine", fakes["mnemd-refine"]))
	q, err := json.Marshal(reviewItem(ruleCommit{subject: "feat: R12 says the banner holds no rule line (#7)", pr: "7"}, "https://github.com/o/work/pull/7", "The banner stops listing rules.\n\nMeets: R12."))
	must(t, err)
	file := func(bin, nugbase string) (item, again string) {
		ask := func() string {
			cmd := exec.Command(bin, "ask", "--nugbase", nugbase)
			cmd.Stdin, cmd.Env = bytes.NewReader(q), append(os.Environ(), "WORLD="+dir)
			out, err := cmd.CombinedOutput()
			if err != nil {
				return "refused: " + string(out)
			}
			b, err := os.ReadFile(filepath.Join(nugbase, strings.TrimSpace(string(out))))
			must(t, err)
			_, item, _ := strings.Cut(string(b), "## What changes")
			return item
		}
		return ask(), ask()
	}
	gotItem, gotAgain := file(refine, filepath.Join(dir, "real"))
	wantItem, wantAgain := file(fake, filepath.Join(dir, "fake"))
	if gotItem != wantItem {
		t.Errorf("mnemd-refine ask files\n%s\nthe fake files\n%s", gotItem, wantItem)
	}
	for _, again := range []string{gotAgain, wantAgain} {
		if !strings.Contains(again, "already in the queue") {
			t.Errorf("a second ask of the same title: %s", again)
		}
	}
}
