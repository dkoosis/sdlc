package sdlc

import (
	"fmt"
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
	if !strings.Contains(body, "Do not use a\nMonitor") {
		t.Error("skills/sweep/SKILL.md: a background sdlc watch wakes the session on news; a Monitor also wakes it each time it expires")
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

// CI runs the scenarios (no race) on each PR that changes code, beside make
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
	// A PR that changes code runs the scenarios, split across a matrix of jobs,
	// so a PR that changes their output fails its own CI, not main's next daily
	// run (sdlc-nvr4). main requires the check job alone, so it waits for as many
	// shards as the matrix has.
	check, scenarios, ok := strings.Cut(wf, "\n  scenarios:\n")
	if !ok || !strings.HasPrefix(scenarios, "    if: github.event_name == 'pull_request'\n") {
		t.Fatalf("check.yml has no scenarios job that runs on each PR:\n%.200s", scenarios)
	}
	if got, want := step("make scenarios SHARD=${{ matrix.shard }}/${{ strategy.job-total }}"), "if: steps.detect.outputs.run_check != 'false'"; got != want {
		t.Errorf("make scenarios runs on:\n%s\nwant:\n%s", got, want)
	}
	_, shards, _ := strings.Cut(scenarios, "shard: [")
	shards, _, _ = strings.Cut(shards, "]")
	wait := fmt.Sprintf("- name: the scenarios passed\n        if: steps.detect.outputs.run_check != 'false' && github.event_name == 'pull_request'\n        env:\n          GH_TOKEN: ${{ github.token }}\n        run: bash scripts/await-shards %d ", strings.Count(shards, ",")+1)
	if !strings.Contains(check, wait) {
		t.Errorf("the check job does not wait for each of the shards [%s]; want:\n%s", shards, wait)
	}
	// The scenarios run the real bd: the audit's in the check job, a PR's in their own.
	for name, job := range map[string]string{"check": check, "scenarios": scenarios} {
		if _, bd, _ := strings.Cut(job, "- name: bd "); !strings.Contains(bd, "if: steps.detect.outputs.run_check != 'false'\n") {
			t.Errorf("the %s job does not install bd for each run that runs the scenarios:\n%.200s", name, bd)
		}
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
	_, audit, ok := strings.Cut(wf, "- name: make audit but its race tests # daily and on demand; the race job runs those\n")
	if !ok {
		t.Fatal("check.yml has no make audit step")
	}
	audit, _, _ = strings.Cut(audit, "\n      - ")
	if got, _, _ := strings.Cut(audit, "\n"); strings.TrimSpace(got) != "if: github.event_name == 'workflow_dispatch' || github.event_name == 'schedule'" {
		t.Errorf("check.yml runs make audit on more than the schedule and by hand:\n%s", got)
	}
	// The race tests are make audit's one part the step leaves out: the race job
	// runs them in shares, when the gate asks for the full audit.
	if !strings.Contains(string(mk), "\naudit: check race fuzz vuln ##") {
		t.Error("make audit's parts are not the ones check.yml runs: make check fuzz vuln, and the race job")
	}
	_, race, _ := strings.Cut(check, "\n  race:\n")
	if !strings.HasPrefix(race, "    needs: check\n    if: ${{ !cancelled() && needs.check.outputs.full == 'true' }}\n") ||
		!strings.Contains(race, "- run: make race SHARD=${{ matrix.shard }}/${{ strategy.job-total }}\n") ||
		!strings.Contains(check, "full: ${{ github.event_name == 'workflow_dispatch' || steps.gate.outputs.full == 'true' }}") {
		t.Errorf("check.yml has no race job that runs make race in shares on a full audit:\n%s", race)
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
skip) echo "--- SKIP: TestBeadPRContract (0.00s)"; echo "--- SKIP: TestMergedForContract (0.00s)"; echo "--- SKIP: TestOwnerTypeContract (0.00s)";;
*) echo "--- PASS: TestBeadPRContract (1.00s)"; echo "--- PASS: TestMergedForContract (1.00s)"; echo "--- PASS: TestOwnerTypeContract (1.00s)";;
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
		{"no token", "", "", "true", []string{"set the repo secret GH_CONTRACT_TOKEN", "make check fuzz vuln SDLC_GH=\n"}, nil, false},
		{"a contract test fails", "t", "fail", "true", []string{"make check fuzz vuln SDLC_GH=\n"}, nil, false},
		{"both skip", "t", "skip", "true", []string{"TestBeadPRContract did not pass", "TestMergedForContract did not pass", "TestOwnerTypeContract did not pass", "make check fuzz vuln SDLC_GH=\n"}, nil, false},
		{"both pass", "t", "", "true", []string{"--- PASS: TestMergedForContract", "go SDLC_GH=" + filepath.Join(bin, "gh") + " test -count=1 -v -run ^(TestBeadPRContract|TestMergedForContract|TestOwnerTypeContract)$ ./cmd/sdlc\n", "make check fuzz vuln SDLC_GH=\n"}, []string{"make vuln"}, true},
		// main unchanged: the contract tests still run, then make vuln alone.
		{"unchanged main", "t", "", "false", []string{"go SDLC_GH=" + filepath.Join(bin, "gh") + " test ", "make vuln SDLC_GH=\n"}, []string{"make check"}, true},
		{"unchanged main, a contract test fails", "t", "fail", "false", []string{"make vuln SDLC_GH=\n"}, []string{"make check"}, false},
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

// script runs scripts/<name> with each fake first on PATH, and returns what it
// printed and whether it passed.
func script(t *testing.T, name string, fakes map[string]string, args ...string) (string, bool) {
	t.Helper()
	bin := t.TempDir()
	for fake, body := range fakes {
		if err := os.WriteFile(filepath.Join(bin, fake), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("bash", append([]string{"scripts/" + name}, args...)...)
	cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "GITHUB_RUN_ID=7", "GITHUB_REPOSITORY=o/r", "AWAIT_POLL=0", "STATE="+bin)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err == nil
}

// The shards hold each test once between them, so splitting the scenarios
// drops none from a PR's CI; no share named is every test.
func TestShardsHoldEachTestOnce(t *testing.T) {
	names := []string{"TestB", "TestA", "ExampleC", "FuzzD", "TestAB", "TestE"}
	list := map[string]string{"go": "printf '%s\\n' " + strings.Join(names, " ") + " BenchmarkF 'ok  	pkg	0.1s'"}
	held := map[string]int{}
	for _, share := range []string{"1/4", "2/4", "3/4", "4/4"} {
		out, ok := script(t, "shard", list, share)
		if !ok {
			t.Fatalf("shard %s failed:\n%s", share, out)
		}
		run := regexp.MustCompile(out)
		for _, name := range names {
			if run.MatchString(name) {
				held[name]++
			}
		}
	}
	for _, name := range names {
		if held[name] != 1 {
			t.Errorf("%s is in %d of the four shards, want one", name, held[name])
		}
	}
	if out, ok := script(t, "shard", list, ""); !ok || out != "." {
		t.Errorf("no share named gives the pattern %q, want every test", out)
	}
	for _, bad := range []string{"0/4", "5/4", "x", "7/7"} { // 7/7 of six tests holds none
		if out, ok := script(t, "shard", list, bad); ok {
			t.Errorf("shard %s passed with %q", bad, out)
		}
	}
	if out, ok := script(t, "shard", map[string]string{"go": "echo TestA; exit 1"}, "1/1"); ok {
		t.Errorf("shard passed with %q though go could not list the tests", out)
	}
}

// The check job, the one main requires, passes only once every scenarios job
// has, and fails when one does not succeed or GitHub cannot say.
func TestCheckWaitsForEachShard(t *testing.T) {
	jobs := func(lines ...string) string { return "printf '%s\\n' '" + strings.Join(lines, "' '") + "'" }
	// then answers the first read with one list and each later one with another
	then := func(first, later string) string {
		return `if [ -e "$STATE/again" ]; then ` + later + `; else : > "$STATE/again"; ` + first + `; fi`
	}
	one, two := "completed success scenarios (1)", "completed success scenarios (2)"
	for _, c := range []struct {
		name, gh, says string
		ok             bool
	}{
		{"both pass", jobs(one, two), "2 of 2", true},
		{"one runs, then passes", then(jobs(one, "in_progress  scenarios (2)"), jobs(one, two)), "1 of 2", true},
		{"one is not listed yet, then fails", then(jobs(one), jobs(one, "completed failure scenarios (2)")), "completed failure scenarios (2)", false},
		{"one fails while one runs", jobs("in_progress  scenarios (1)", "completed failure scenarios (2)"), "completed failure scenarios (2)", false},
		{"one is cancelled", jobs(one, "completed cancelled scenarios (2)"), "completed cancelled scenarios (2)", false},
		{"one read fails", then("exit 1", jobs(one, two)), "2 of 2", true},
		{"GitHub never answers", "exit 1", "cannot read", false},
	} {
		if out, ok := script(t, "await-shards", map[string]string{"gh": c.gh}, "2"); ok != c.ok || !strings.Contains(out, c.says) {
			t.Errorf("%s: passed %v, want %v and %q in:\n%s", c.name, ok, c.ok, c.says, out)
		}
	}
}
