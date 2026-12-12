package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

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
		{"git's own header lines count nowhere", "diff --git a/SPEC.md b/SPEC.md\nindex 1..2 100644\n--- a/SPEC.md\n+++ b/SPEC.md\n@@ -2,0 +3,2 @@\n+- a\n+- b\n", []ruleEdit{{"SPEC.md", "+- a", 3}, {"SPEC.md", "+- b", 4}}},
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

// The scenarios' fake mnemd-refine files a question as the real one does:
// the same four headings and words from "## What changes" on, and a second
// question with the same title refused as already in the queue; and answers
// them: a ticked and a declined question printed, an untouched one left
// out, and the two deleted with --clear. CI
// installs no mnemd, so there it is skipped.
func TestReviewQueueContract(t *testing.T) {
	refine, err := exec.LookPath("mnemd-refine")
	if err != nil {
		t.Skip("no mnemd-refine on PATH: CI does not install it")
	}
	dir := t.TempDir()
	fake := filepath.Join(dir, "bin", "mnemd-refine")
	must(t, linkFake(filepath.Dir(fake), "mnemd-refine", fakes["mnemd-refine"]))
	q, err := json.Marshal(digestItem(time.Date(2026, 11, 17, 9, 0, 0, 0, time.UTC), []string{"- Claude now merges a change only once its checks pass, so a broken change stays open. ([work PR 7](https://github.com/o/work/pull/7))"}))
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
	answer := func(bin, nugbase string) string {
		queue := filepath.Join(nugbase, "logs", "review")
		asked, err := filepath.Glob(filepath.Join(queue, "*.md"))
		must(t, err)
		if len(asked) != 1 {
			t.Fatalf("want the one question asked: %v", asked)
		}
		b, err := os.ReadFile(asked[0])
		must(t, err)
		// dk's answer, in the properties mnemd writes; the fake writes neither until answered
		head := func(id, accept, reason string) []byte {
			s := strings.NewReplacer("accept: false\n", "", "reason: ' '\n", "").Replace(string(b))
			s = regexp.MustCompile(`(?m)^id: .*$`).ReplaceAllString(s, "id: '"+id+"'") // mnemd deletes a nug by its id
			return []byte(strings.Replace(s, "---\n", "---\naccept: "+accept+"\nreason: '"+reason+"'\n", 1))
		}
		for name, body := range map[string][]byte{"ticked": head("aaaaaaaaaaaa", "true", " "), "declined": head("bbbbbbbbbbbb", "false", "undo it"), "untouched": head("cccccccccccc", "false", " ")} {
			must(t, os.WriteFile(filepath.Join(queue, name+".md"), body, 0o600))
		}
		must(t, os.Remove(asked[0]))
		var said strings.Builder
		for _, flags := range [][]string{nil, {"--clear"}, nil} {
			cmd := exec.Command(bin, append([]string{"answers", "--nugbase", nugbase, "--filer", "sdlc", "--json"}, flags...)...)
			cmd.Env = append(os.Environ(), "WORLD="+dir)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%s answers: %v: %s", bin, err, out)
			}
			said.WriteString("answers " + strings.Join(flags, " ") + ":\n" + string(out))
		}
		left, err := filepath.Glob(filepath.Join(queue, "*.md"))
		must(t, err)
		for _, f := range left {
			said.WriteString("left " + filepath.Base(f) + "\n")
		}
		return said.String()
	}
	if got, want := answer(refine, filepath.Join(dir, "real")), answer(fake, filepath.Join(dir, "fake")); got != want {
		t.Errorf("mnemd-refine answers\n%s\nthe fake answers\n%s", got, want)
	}
}

// The rule digest reads a rule changed in a requirements file under spec/,
// as it reads one in SPEC.md.
func TestRulesSinceReadsSpecFiles(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("GIT_CONFIG_GLOBAL", gitConfig)
	_, err := command(t.Context(), "git", "init", "-q", "-b", "main")
	must(t, err)
	must(t, os.WriteFile("SPEC.md", []byte("# spec\n"), 0o644))
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-q", "-m", "start"}} {
		_, err := command(t.Context(), "git", args...)
		must(t, err)
	}
	seen, err := command(t.Context(), "git", "rev-parse", "HEAD")
	must(t, err)
	must(t, os.MkdirAll("spec", 0o755))
	must(t, os.WriteFile("spec/sweep.md", []byte("# sweep\n\n**R18.** It MUST sweep.\n"), 0o644))
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-q", "-m", "feat: sweep (#7)"}} {
		_, err := command(t.Context(), "git", args...)
		must(t, err)
	}
	got, err := rulesSince(t.Context(), dir, seen, "main")
	must(t, err)
	if len(got) != 1 || got[0].pr != "7" || !slices.Equal(got[0].lines, []string{"+**R18.** It MUST sweep."}) {
		t.Errorf("rulesSince = %+v, want #7 adding R18", got)
	}
}
