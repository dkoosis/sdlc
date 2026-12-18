package sdlc

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var skillName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// skillPath is a file a skill names relative to its folder.
var skillPath = regexp.MustCompile("`((?:\\.\\./|assets/|references/)[^`\\s]+\\.md)`")

// Claude Code loads plugin skills only at skills/<name>/SKILL.md, and the
// skill's name must equal its folder.
func TestSkillsTree(t *testing.T) {
	entries, err := skillEntries("skills")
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
		// A file a skill sends the model to exists, so removing a skill
		// moves what other skills still read.
		for _, m := range skillPath.FindAllStringSubmatch(string(data), -1) {
			if _, err := os.Stat(filepath.Join("skills", e.Name(), m[1])); err != nil {
				t.Errorf("%s names %s, which does not exist", path, m[1])
			}
		}
	}
}

// listed is the skills the session lists: help, and those the engine's banner
// and sweep prompts send the model to, plus review, which dk's rules name, and bruce, whom dk addresses by name. The
// rest set disable-model-invocation, so their descriptions cost no context
// (cc-plugins epic ccp-78v8), and help reads and runs them; the Skill tool
// refuses them, so nothing but help may send the model to one.
var listed = map[string]bool{"help": true, "ship": true, "findings": true, "task": true, "epic": true, "north-star": true, "review": true, "bruce": true}

// /sdlc:help is the router over the skills, so it must name every one, and
// name each unlisted one in its description, where the model looks.
func TestHelpNamesEverySkill(t *testing.T) {
	help, err := os.ReadFile(filepath.Join("skills", "help", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, helpDesc := frontmatter(string(help))
	entries, err := skillEntries("skills")
	if err != nil {
		t.Fatal(err)
	}
	var hidden []string
	for _, e := range entries {
		s := e.Name()
		data, err := os.ReadFile(filepath.Join("skills", s, "SKILL.md"))
		if err != nil {
			continue // TestSkillsTree reports it
		}
		fm, _, _ := strings.Cut(strings.TrimPrefix(string(data), "---\n"), "\n---")
		unlisted := strings.Contains(fm, "\ndisable-model-invocation: true")
		if unlisted == listed[s] {
			t.Errorf("skills/%s: listed is %v, want %v (skills_test.go listed)", s, !unlisted, listed[s])
		}
		if !unlisted {
			continue
		}
		hidden = append(hidden, s)
		if !strings.Contains(string(help), "`/sdlc:"+s+"` (unlisted") || !strings.Contains(helpDesc, "("+s+")") {
			t.Errorf("skills/help/SKILL.md: /sdlc:%s is unlisted and needs a row marked (unlisted) and (%s) in the description", s, s)
		}
	}
	count := map[int]string{1: "one", 2: "two", 3: "three", 4: "four", 5: "five", 6: "six", 7: "seven", 8: "eight", 9: "nine", 10: "ten"}[len(hidden)]
	if !strings.HasPrefix(strings.Trim(helpDesc, "'\""), "Runs the "+count+" unlisted sdlc skills") {
		t.Errorf("skills/help/SKILL.md: its description must start \"Runs the %s unlisted sdlc skills\", one for each of %v", count, hidden)
	}
	if len(hidden) == 0 {
		return
	}
	// A pointer, not a typed-command check like recap's <command-name>/sdlc:x.
	pointer := regexp.MustCompile(`(?:^|[^>])/sdlc:(` + strings.Join(hidden, "|") + `)\b|skill: "sdlc:(` + strings.Join(hidden, "|") + `)"`)
	files, _ := filepath.Glob(filepath.Join("cmd", "sdlc", "*.go"))
	for s := range listed {
		if s != "help" {
			files = append(files, filepath.Join("skills", s, "SKILL.md"))
		}
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(data), "\n") {
			m := pointer.FindString(line)
			// a Go string that starts with the command is typed to a headless claude, as dk types it
			if typed := strings.HasSuffix(f, ".go") && strings.HasPrefix(m, `"`); m != "" && !typed && !strings.Contains(line, "sdlc:help") {
				t.Errorf("%s:%d sends the model to unlisted %s; route it through sdlc:help", f, i+1, strings.TrimLeft(m, " (`"))
			}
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

// A line added to always-on context is listed by wrap and reaches dk after
// merge through the review queue (R12); no step waits on dk's PR review.
func TestWrapSendsAlwaysOnLinesToReviewQueue(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("skills", "wrap", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	body := string(data)
	if strings.Contains(body, "reviews its PR") {
		t.Error("skills/wrap/SKILL.md: dk no longer reviews a PR before merge; an always-on line reaches him through the review queue")
	}
	if !strings.Contains(body, "review queue") {
		t.Error("skills/wrap/SKILL.md: say an always-on line reaches dk after merge through the review queue (R12)")
	}
}

// A wrap's vault-lint counts come from lint runs made at wrap time on the
// session's own nugs, never an earlier run (sdlc-kll7); the whole vault's
// lint is the nightly health run's (sdlc-tj6p).
func TestWrapLintsVaultFreshAndSession(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("skills", "wrap", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	body := string(data)
	for _, want := range []string{
		"`mnemd lint` on the whole vault",
		"nightly `sdlc health` run does them",
		"`mnemd lint --session \"$CLAUDE_CODE_SESSION_ID\"`",
		"at wrap time",
		"from those runs alone",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("skills/wrap/SKILL.md: missing %q; wrap must run both lints fresh and report only their counts", want)
		}
	}
}

// skillEntries lists dir's entries, less the .DS_Store Finder drops in any
// folder it opens: git ignores it, so it never ships, and a stray one must not
// fail make check (sdlc-xcfc).
func skillEntries(dir string) ([]os.DirEntry, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	kept := entries[:0]
	for _, e := range entries {
		if e.Name() != ".DS_Store" {
			kept = append(kept, e)
		}
	}
	return kept, nil
}

// A stray .DS_Store in skills/ is not a skill, so the tree checks pass with
// one there; any other stray file still fails them.
func TestSkillEntriesSkipsDSStore(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{".DS_Store", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(dir, f), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "ship"), 0o750); err != nil {
		t.Fatal(err)
	}
	entries, err := skillEntries(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(entries))
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if strings.Join(got, ",") != "notes.txt,ship" {
		t.Errorf("skillEntries = %v, want [notes.txt ship]", got)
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

// CI runs the scenarios (no race) on each PR that changes code, after make
// check, and the full audit daily and on demand; a newer run of the same event
// and ref cancels the older (R40).
func TestScenariosRunOnPRsAndDaily(t *testing.T) {
	b, err := os.ReadFile(".github/workflows/check.yml")
	if err != nil {
		t.Fatal(err)
	}
	wf := string(b)
	step := func(run string) string {
		_, after, ok := strings.Cut(wf, "- run: "+run+"\n")
		if !ok {
			t.Fatalf("check.yml has no step %q", run)
		}
		cond, _, _ := strings.Cut(after, "\n")
		return strings.TrimSpace(cond)
	}
	if got, want := step("make check"), "if: steps.detect.outputs.run_check != 'false' && (github.event_name == 'push' || github.event_name == 'pull_request')"; got != want {
		t.Errorf("make check runs on:\n%s\nwant:\n%s", got, want)
	}
	// A PR that changes code runs the scenarios, after make check, so a PR that
	// changes their output fails its own CI, not main's next daily run (sdlc-nvr4).
	if got, want := step("make scenarios"), "if: steps.detect.outputs.run_check != 'false' && github.event_name == 'pull_request'"; got != want {
		t.Errorf("make scenarios runs on:\n%s\nwant:\n%s", got, want)
	}
	if strings.Index(wf, "- run: make scenarios") < strings.Index(wf, "- run: make check") {
		t.Error("check.yml runs the scenarios before make check")
	}
	// The scenarios run the real bd, so a PR installs it too.
	_, bd, _ := strings.Cut(wf, "- name: bd ")
	if !strings.Contains(bd, "if: steps.detect.outputs.run_check != 'false'\n") {
		t.Errorf("check.yml does not install bd for each run that runs the scenarios:\n%.200s", bd)
	}
	mk, err := os.ReadFile("Makefile")
	if err != nil {
		t.Fatal(err)
	}
	_, rule, _ := strings.Cut(string(mk), "\nscenarios:")
	recipe, _, _ := strings.Cut(rule, "\n\n")
	if !strings.Contains(recipe, "go test ") || strings.Contains(recipe, "-race") || strings.Contains(recipe, "-short") {
		t.Errorf("make scenarios is not every test without -race and -short:\n%s", recipe)
	}
	// Only the schedule and a manual run reach the audit step; the contract
	// tests run there each day, and the skip-unchanged gate picks make vuln
	// alone over make audit.
	_, audit, ok := strings.Cut(wf, "- name: make audit # daily and on demand; a PR gets make check and the scenarios\n")
	if !ok {
		t.Fatal("check.yml has no make audit step")
	}
	audit, _, _ = strings.Cut(audit, "\n      - ")
	if got, _, _ := strings.Cut(audit, "\n"); strings.TrimSpace(got) != "if: github.event_name == 'workflow_dispatch' || github.event_name == 'schedule'" {
		t.Errorf("check.yml runs make audit on more than the schedule and by hand:\n%s", got)
	}
	// The audit runs the gh contract tests against the real GitHub, verbose, so
	// its log shows each PASS, and fails naming the secret when the token is
	// missing, not passes with them skipped (sdlc-jg91.11).
	_, script, _ := strings.Cut(audit, "run: |\n")
	script = strings.ReplaceAll(script, "\n          ", "\n")
	script = strings.TrimPrefix(script, "          ")
	if !strings.Contains(audit, "GH_TOKEN: ${{ secrets.GH_CONTRACT_TOKEN }}") {
		t.Errorf("check.yml's make audit step takes GH_TOKEN from no secret GH_CONTRACT_TOKEN:\n%s", audit)
	}
	// The script runs with go, gh and make faked: go logs each call, then
	// passes both tests, fails or skips them as GO_DOES says. A missing token,
	// or a contract test that fails or skips, still runs make audit, and fails
	// the step after it.
	bin := t.TempDir()
	for name, body := range map[string]string{
		"go": `echo "go SDLC_GH=${SDLC_GH:-} $*"
case "$GO_DOES" in
fail) exit 1;;
skip) echo "--- SKIP: TestBeadPRContract (0.00s)"; echo "--- SKIP: TestMergedForContract (0.00s)";;
*) echo "--- PASS: TestBeadPRContract (1.00s)"; echo "--- PASS: TestMergedForContract (1.00s)";;
esac`,
		"gh":   `exit 0`,
		"make": `echo "make $* SDLC_GH=${SDLC_GH:-}"`,
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if !strings.Contains(audit, "FULL: ${{ github.event_name == 'workflow_dispatch' || steps.gate.outputs.full == 'true' }}") {
		t.Errorf("check.yml's make audit step does not take FULL from the gate:\n%s", audit)
	}
	for _, tc := range []struct {
		name, token, goDoes, full string
		want, not                 []string
		ok                        bool
	}{
		{"no token", "", "", "true", []string{"set the repo secret GH_CONTRACT_TOKEN", "make audit SDLC_GH=\n"}, nil, false},
		{"a contract test fails", "t", "fail", "true", []string{"make audit SDLC_GH=\n"}, nil, false},
		{"both skip", "t", "skip", "true", []string{"TestBeadPRContract did not pass", "TestMergedForContract did not pass", "make audit SDLC_GH=\n"}, nil, false},
		{"both pass", "t", "", "true", []string{"--- PASS: TestMergedForContract", "go SDLC_GH=" + filepath.Join(bin, "gh") + " test -count=1 -v -run ^(TestBeadPRContract|TestMergedForContract)$ ./cmd/sdlc\n", "make audit SDLC_GH=\n"}, []string{"make vuln"}, true},
		// main unchanged: the contract tests still run, then make vuln alone.
		{"unchanged main", "t", "", "false", []string{"go SDLC_GH=" + filepath.Join(bin, "gh") + " test ", "make vuln SDLC_GH=\n"}, []string{"make audit"}, true},
		{"unchanged main, a contract test fails", "t", "fail", "false", []string{"make vuln SDLC_GH=\n"}, []string{"make audit"}, false},
	} {
		cmd := exec.Command("bash", "-c", script)
		cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "GH_TOKEN="+tc.token, "SDLC_GH=", "GO_DOES="+tc.goDoes, "FULL="+tc.full)
		out, err := cmd.CombinedOutput()
		if (err == nil) != tc.ok {
			t.Errorf("%s: the make audit step got %v, want ok %v:\n%s", tc.name, err, tc.ok, out)
		}
		for _, want := range tc.want {
			if !strings.Contains(string(out), want) {
				t.Errorf("%s: the make audit step's output lacks %q:\n%s", tc.name, want, out)
			}
		}
		for _, not := range tc.not {
			if strings.Contains(string(out), not) {
				t.Errorf("%s: the make audit step ran %q:\n%s", tc.name, not, out)
			}
		}
	}
	if !strings.Contains(wf, "group: check-${{ github.event_name }}-${{ github.ref }}\n  cancel-in-progress: true") {
		t.Error("check.yml does not cancel a run a newer one of the same event and ref replaces")
	}
}

// make check runs TestConsultContract on a machine with dispatch's consult.sh,
// and CI, which has none, still skips it (sdlc-sxwz.4): the Makefile exports
// SDLC_CONSULT as that file when it exists, and a value set by hand wins.
func TestMakeExportsConsult(t *testing.T) {
	consultOf := func(home string, env ...string) string {
		t.Helper()
		// macOS's make 3.81 has no --eval, so a wrapper includes the Makefile.
		wrap := filepath.Join(t.TempDir(), "wrap.mk")
		if err := os.WriteFile(wrap, []byte("include Makefile\nprint-consult: ; @printf '%s' \"$$SDLC_CONSULT\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("make", "-s", "--no-print-directory", "-f", wrap, "print-consult")
		// An outer make passes its command-line variables down through MAKEFLAGS, which would beat the Makefile's.
		for _, kv := range os.Environ() {
			if k, _, _ := strings.Cut(kv, "="); k != "MAKEFLAGS" && k != "MFLAGS" && k != "MAKEOVERRIDES" && k != "MAKELEVEL" {
				cmd.Env = append(cmd.Env, kv)
			}
		}
		cmd.Env = append(cmd.Env, "HOME="+home)
		cmd.Env = append(cmd.Env, env...)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("make: %v", err)
		}
		return string(out)
	}
	t.Setenv("SDLC_CONSULT", "")
	if err := os.Unsetenv("SDLC_CONSULT"); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	if got := consultOf(home); got != "" {
		t.Errorf("with no consult.sh, make sets SDLC_CONSULT=%q", got)
	}
	script := filepath.Join(home, ".claude", "plugins", "marketplaces", "cc-plugins", "plugins", "dispatch", "scripts", "consult.sh")
	if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := consultOf(home); got != script {
		t.Errorf("with dispatch installed, make sets SDLC_CONSULT=%q, want %q", got, script)
	}
	if got := consultOf(home, "SDLC_CONSULT=/x/consult.sh"); got != "/x/consult.sh" {
		t.Errorf("make overrides SDLC_CONSULT set by hand: got %q", got)
	}
}
