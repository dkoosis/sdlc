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

// skillRow is a row of the skills table in docs/layout.md: its first cell is
// the skill's name in backticks.
var skillRow = regexp.MustCompile("(?m)^\\| `([a-z0-9-]+)` \\|")

var skillName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// Claude Code loads plugin skills only at skills/<name>/SKILL.md, and the
// skill's name must equal its folder.
func TestSkillsTree(t *testing.T) {
	layout, err := os.ReadFile("docs/layout.md")
	if err != nil {
		t.Fatal(err)
	}
	var skills []string
	for _, m := range skillRow.FindAllStringSubmatch(string(layout), -1) {
		skills = append(skills, m[1])
	}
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
			t.Errorf("skills/%s: no row in the skills table of docs/layout.md", e.Name())
		}
	}
	for _, s := range skills {
		if !slices.Contains(found, s) {
			t.Errorf("skills/%s: a row in docs/layout.md, but no folder", s)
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
			t.Errorf("skills/%s: no references/exemplar.md; every skill has one", dir)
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
// docs/layout.md, in its order.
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
		_, what, _ := strings.Cut(string(data), "\n## What\n")
		what, _, _ = strings.Cut(what, "\n## Acceptance Criteria\n")
		if strings.HasPrefix(path, "skills/epic/") && !strings.Contains(what, "\nSpec: ") {
			t.Errorf("%s: its What has no line Spec: … (what SPEC.md gains or changes, or none)", path)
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
