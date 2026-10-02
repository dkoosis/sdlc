package sdlc

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The twelve artifacts sdlc writes, as docs/layout.md names them.
var skills = []string{
	"north-star", "pin", "inquiry", "decision",
	"spec", "epic", "task", "bug",
	"commit", "pr", "findings", "wrap",
}

var skillName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// Claude Code loads plugin skills only at skills/<name>/SKILL.md, and the
// skill's name must equal its folder.
func TestSkillsTree(t *testing.T) {
	entries, err := os.ReadDir("skills")
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, e := range entries {
		if !e.IsDir() {
			t.Errorf("skills/%s: only folders belong in skills/", e.Name())
			continue
		}
		found = append(found, e.Name())
		if !slices.Contains(skills, e.Name()) {
			t.Errorf("skills/%s: not one of the twelve in docs/layout.md", e.Name())
		}
	}
	for _, s := range skills {
		if !slices.Contains(found, s) {
			t.Errorf("skills/%s: missing", s)
		}
	}

	for _, dir := range found {
		path := filepath.Join("skills", dir, "SKILL.md")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		name, desc := frontmatter(string(data))
		if name != dir {
			t.Errorf("%s: name %q, want %q (its folder)", path, name, dir)
		}
		if !skillName.MatchString(name) {
			t.Errorf("%s: name %q must be lowercase letters, digits and hyphens", path, name)
		}
		if desc == "" {
			t.Errorf("%s: no description", path)
		}
		if _, err := os.Stat(filepath.Join("skills", dir, "references", "exemplar.md")); err != nil {
			t.Errorf("skills/%s: no references/exemplar.md; every artifact has one", dir)
		}
	}

	err = filepath.WalkDir("skills", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Name() == "SKILL.md" && strings.Count(filepath.ToSlash(path), "/") != 2 {
			t.Errorf("%s: SKILL.md nested deeper than skills/<name>/ does not load", path)
		}
		if !d.IsDir() && filepath.Base(filepath.Dir(path)) == "assets" {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if !strings.HasPrefix(string(data), "*Source: ") {
				t.Errorf("%s: a forked template or checklist starts with a line citing its source: *Source: …*", path)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// An epic, a task and a PR are one shape: the three headings of
// docs/layout.md, in its order. GitHub's own PR template is the recipe's.
func TestOneShape(t *testing.T) {
	shape := []string{"## Goal", "## What", "## Acceptance Criteria"}
	for _, path := range []string{
		"skills/epic/assets/template.md", "skills/epic/references/exemplar.md",
		"skills/task/references/exemplar.md",
		"skills/pr/assets/template.md", "skills/pr/references/exemplar.md",
	} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		goal, _, _ := strings.Cut(string(data), "\n## What\n")
		if !strings.Contains(goal, "\nNorth Star measure: ") {
			t.Errorf("%s: its Goal ends without a line North Star measure: … (docs/layout.md, One shape)", path)
		}
		rest := string(data)
		for _, h := range shape {
			_, after, ok := strings.Cut(rest, "\n"+h+"\n")
			if !ok {
				t.Errorf("%s: no %q heading, or it is out of order (docs/layout.md, One shape)", path, h)
				break
			}
			rest = after
		}
	}

	ours, err := os.ReadFile("skills/pr/assets/template.md")
	if err != nil {
		t.Fatal(err)
	}
	github, err := os.ReadFile(".github/pull_request_template.md")
	if err != nil {
		t.Fatal(err)
	}
	_, body, _ := strings.Cut(string(ours), "\n") // the first line cites the source
	if strings.TrimSpace(body) != strings.TrimSpace(string(github)) {
		t.Error(".github/pull_request_template.md: not skills/pr/assets/template.md from its first heading down")
	}
}

// frontmatter returns the name and description between the opening --- lines.
func frontmatter(s string) (name, desc string) {
	rest, ok := strings.CutPrefix(s, "---\n")
	if !ok {
		return "", ""
	}
	block, _, ok := strings.Cut(rest, "\n---")
	if !ok {
		return "", ""
	}
	for line := range strings.SplitSeq(block, "\n") {
		k, v, _ := strings.Cut(line, ":")
		switch k {
		case "name":
			name = strings.TrimSpace(v)
		case "description":
			desc = strings.TrimSpace(v)
		}
	}
	return name, desc
}
