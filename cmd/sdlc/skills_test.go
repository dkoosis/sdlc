package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Who writes a test and who judges it each get the boundary rule from sdlc,
// since a builder loads no other plugin (SPEC R38, R39, R26).
func TestSkillsCarryTheBoundaryRule(t *testing.T) {
	for path, wants := range map[string][]string{
		"skills/task/SKILL.md": {"highest boundary", "only for a parser, an injected fault or a race", "Add a case to a boundary test before adding a test", "contract test"},
		"skills/review/SKILL.md": {"highest boundary", "only for a parser, an injected fault or a race", "contract test", "`low:`",
			"Write a test for a suspected P1 or P2", "scratch copy of the branch", "A passing test drops the finding", "`failing`"},
	} {
		text := strings.Join(strings.Fields(readRepoFile(t, path)), " ")
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Errorf("%s lacks %q", path, want)
			}
		}
	}
}

// The task recipe's exemplar is a bead body written for Claude (R23): no
// heading says What, and no paragraph (a run of non-blank lines that is not a heading or a
// list item) in the body before its acceptance criteria runs past two
// sentences. The epic template holds the requirements SPEC.md gains, and
// neither README nor a skill names the old shape's lines. A bead that writes
// a file carries a Fails safe: clause (sdlc-5xm), and the exemplar shows one.
func TestSkillsWriteTerseBeads(t *testing.T) {
	exemplar := readRepoFile(t, "skills/task/references/exemplar.md")
	for _, c := range []struct {
		bead string
		ok   bool
	}{
		{"## Goal\n\nThe run writes the index file.\n\n## Acceptance Criteria\n\nA test shows the index.", false},
		{"## Goal\n\nThe run writes the index file.\n\n## Acceptance Criteria\n\nFails safe: a failed run leaves the last index.", true},
		{"## Goal\n\nThe run writes `index.md`.\n\n## Acceptance Criteria\n\nA test shows the index.", false},
		{"## Goal\n\nThe run creates index.json.\n\n## Acceptance Criteria\n\nA test shows the index.", false},
		{"## Goal\n\nThe banner names the epic.\n\n## Acceptance Criteria\n\nA test shows the banner.", true},
	} {
		if got := !writesFile(c.bead) || failsSafe(c.bead); got != c.ok {
			t.Errorf("bead %q: passes = %v, want %v", c.bead, got, c.ok)
		}
	}
	if !failsSafe(exemplar) {
		t.Error("the task exemplar has no Fails safe: clause")
	}
	// a change to the lines a person reads quotes them, names its golden
	// file and waits for dk's words; the review compares them (R44)
	for path, wants := range map[string][]string{
		"skills/task/SKILL.md":   {"quote each line exactly", "`Golden: <path>`", "`needs-dk-words`"},
		"skills/review/SKILL.md": {"`Golden: <path>`", "compare each line the diff adds or alters"},
		"SPEC.md":                {"**R44.**", `So that: "rework": dk reads the words`},
	} {
		text := strings.Join(strings.Fields(readRepoFile(t, path)), " ")
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Errorf("%s lacks %q", path, want)
			}
		}
	}
	// a requirement names its source; a contract change cites a decision (R45)
	for _, path := range []string{"skills/epic/SKILL.md", "skills/task/SKILL.md"} {
		text := strings.Join(strings.Fields(readRepoFile(t, path)), " ")
		for _, want := range []string{"(source: mine)", "`Follows: <id>` or `Reopens: <id>`", "Only a `dk:` source makes a MUST"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s lacks %q", path, want)
			}
		}
	}
	body := exemplar[strings.LastIndex(exemplar, "\n---\n"):]
	body, _, _ = strings.Cut(body, "## Acceptance Criteria")
	for _, p := range paragraphs(body) {
		if n := strings.Count(p, ". ") + strings.Count(p, "? ") + strings.Count(p, "! ") + 1; n > 2 {
			t.Errorf("the task exemplar has a paragraph of %d sentences: %q", n, p)
		}
	}
	if !strings.Contains(readRepoFile(t, "skills/epic/assets/template.md"), "\n## Requirements\n") {
		t.Error("the epic template has no ## Requirements section")
	}
	if !strings.Contains(readRepoFile(t, "skills/charter/SKILL.md"), "project/charter") {
		t.Error("skills/charter/SKILL.md does not name kind project/charter")
	}
	old := regexp.MustCompile(`Brief: nug|Charter: nug|Spec: |## What`)
	files := []string{"README.md"}
	must(t, filepath.WalkDir(filepath.Join("..", "..", "skills"), func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ".md") {
			files = append(files, strings.TrimPrefix(path, filepath.Join("..", "..")+string(filepath.Separator)))
		}
		return err
	}))
	for _, f := range files {
		for i, line := range strings.Split(readRepoFile(t, f), "\n") {
			if old.MatchString(line) {
				t.Errorf("%s:%d names the old shape: %s", f, i+1, line)
			}
		}
	}
}

// writesFile reports whether a line of a bead says the work writes a file,
// by the word or by a name with an extension.
func writesFile(bead string) bool {
	return regexp.MustCompile(`(?i)\b(writes?|creates?|saves?|replaces?|overwrites?)\b[^\n]*(\bfiles?\b|\w\.[a-z]{1,5}\b)`).MatchString(bead)
}

// failsSafe reports whether a bead's acceptance criteria hold a Fails safe: clause.
func failsSafe(bead string) bool {
	_, ac, _ := strings.Cut(bead, "## Acceptance Criteria")
	return regexp.MustCompile(`(?m)^Fails safe: \S`).MatchString(ac)
}

// paragraphs splits a markdown body into its paragraphs, each with its lines
// joined by a space; headings and list items are not paragraphs.
func paragraphs(body string) []string {
	var out, cur []string
	flush := func() {
		if len(cur) > 0 {
			out = append(out, strings.Join(cur, " "))
			cur = nil
		}
	}
	numbered := regexp.MustCompile(`^\d+\. `)
	for line := range strings.Lines(body) {
		line = strings.TrimSpace(line)
		switch {
		case line == "", strings.HasPrefix(line, "#"), strings.HasPrefix(line, "- "), numbered.MatchString(line):
			flush()
		default:
			cur = append(cur, line)
		}
	}
	flush()
	return out
}

func readRepoFile(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", name))
	must(t, err)
	return string(b)
}
