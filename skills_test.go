package sdlc

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var skillName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// Claude Code loads plugin skills only at skills/<name>/SKILL.md, and the
// skill's name must equal its folder.
func TestSkillsTree(t *testing.T) {
	entries, err := os.ReadDir("skills")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !e.IsDir() {
			t.Errorf("skills/%s: only folders belong in skills/", e.Name())
			continue
		}
		path := filepath.Join("skills", e.Name(), "SKILL.md")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		name, desc := frontmatter(string(data))
		if name != e.Name() {
			t.Errorf("%s: name %q, want %q (its folder)", path, name, e.Name())
		}
		if !skillName.MatchString(name) {
			t.Errorf("%s: name %q must be lowercase letters, digits and hyphens", path, name)
		}
		if desc == "" {
			t.Errorf("%s: no description", path)
		}
	}
}

// /sdlc:help is the router over the skills, so it must name every one.
func TestHelpNamesEverySkill(t *testing.T) {
	help, err := os.ReadFile(filepath.Join("skills", "help", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir("skills")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() && e.Name() != "help" && !strings.Contains(string(help), "`/sdlc:"+e.Name()+"`") {
			t.Errorf("skills/help/SKILL.md: no row names /sdlc:%s", e.Name())
		}
	}
}

// A bare /sdlc:sweep builds ready beads, as its description says, so the
// skill runs sdlc sweep with the CLI's default time, not -t 0.
func TestSweepBuildsByDefault(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("skills", "sweep", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	body := string(data)
	if !strings.Contains(body, "With no argument, run `sdlc sweep`.") {
		t.Error("skills/sweep/SKILL.md: a bare /sdlc:sweep must run `sdlc sweep` with no -t")
	}
	if !strings.Contains(body, "Monitor") {
		t.Error("skills/sweep/SKILL.md: the sweep runs in the background and a Monitor relays its lines to dk as they come")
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

// CI runs the scenarios daily and on demand, not on a PR or a push, and a
// newer run of the same event and ref cancels the older (R40).
func TestScenariosRunDailyNotOnPRs(t *testing.T) {
	b, err := os.ReadFile(".github/workflows/check.yml")
	if err != nil {
		t.Fatal(err)
	}
	_, after, ok := strings.Cut(string(b), "- run: make audit")
	cond, _, _ := strings.Cut(after, "\n      - ")
	if !ok || !strings.HasSuffix(strings.TrimSpace(cond), "if: github.event_name == 'schedule' || github.event_name == 'workflow_dispatch'") {
		t.Errorf("check.yml runs make audit on more than the schedule and by hand:\n%s", cond)
	}
	if !strings.Contains(string(b), "group: check-${{ github.event_name }}-${{ github.ref }}\n  cancel-in-progress: true") {
		t.Error("check.yml does not cancel a run a newer one of the same event and ref replaces")
	}
}

// The mutation run is wired to the daily audit's schedule and to a push that
// changes test lines, and make check stays without it (R41).
func TestMutationRunsOnTheAuditsSchedule(t *testing.T) {
	read := func(path string) string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	const daily = "'17 9 * * *'"
	audit, mutate := read(".github/workflows/check.yml"), read(".github/workflows/mutate.yml")
	if !strings.Contains(audit, daily) || !strings.Contains(mutate, daily) {
		t.Errorf("mutate.yml and check.yml do not share the cron %s", daily)
	}
	for _, want := range []string{"'**_test.go'", "--grown-since=HEAD^", "fetch-depth: 2", "go run ./cmd/sdlc mutate"} {
		if !strings.Contains(mutate, want) {
			t.Errorf("mutate.yml has no %s", want)
		}
	}
	if strings.Contains(read("Makefile"), "mutate") {
		t.Error("the Makefile names mutate: make check stays without it")
	}
}
