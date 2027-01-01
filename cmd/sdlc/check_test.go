package main

import (
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
)

// TestQueueOrdersShipsThatEnterAtOnce: ships that enter the test lock's
// queue together take distinct tickets, so exactly one finds nobody ahead
// and runs make check (a race).
func TestQueueOrdersShipsThatEnterAtOnce(t *testing.T) {
	t.Setenv("HEAVY_LOCK_DIR", filepath.Join(t.TempDir(), "lock"))
	const ships = 8
	aheads := make(chan int, ships)
	leaves := make(chan func(), ships)
	var start sync.WaitGroup
	start.Add(1)
	var entered sync.WaitGroup
	for range ships {
		entered.Go(func() {
			start.Wait()
			ahead, leave := queue()
			aheads <- ahead
			leaves <- leave
		})
	}
	start.Done()
	entered.Wait()
	close(aheads)
	close(leaves)
	var seen []int
	for a := range aheads {
		seen = append(seen, a)
	}
	for leave := range leaves {
		leave()
	}
	slices.Sort(seen)
	if want := []int{0, 1, 2, 3, 4, 5, 6, 7}; !slices.Equal(seen, want) {
		t.Errorf("ships entering at once found %v ahead, want %v", seen, want)
	}
}

// TestCIChecksReadsOnlyARealStep: ciChecks parses a workflow; a step that
// runs make check counts, a comment or another command does not.
func TestCIChecksReadsOnlyARealStep(t *testing.T) {
	for workflow, want := range map[string]bool{
		"jobs:\n  check:\n    steps:\n      - run: make check\n":  true,
		"steps:\n  - name: gate\n    run: make check\n":           true,
		"steps:\n  - run: go test ./...\n  # - run: make check\n": false,
		"steps:\n  - run: make check-docs\n":                      false,
		"steps:\n  - run: echo 'run: make check'\n":               false,
	} {
		root := t.TempDir()
		must(t, os.MkdirAll(filepath.Join(root, ".github", "workflows"), 0o755))
		must(t, os.WriteFile(filepath.Join(root, ".github", "workflows", "ci.yml"), []byte(workflow), 0o644))
		if got := ciChecks(root); got != want {
			t.Errorf("ciChecks = %v, want %v, for\n%s", got, want, workflow)
		}
	}
}

// TestChecksEveryPR: a workflow counts when it runs on every pull request
// and runs make check, or has a job named check that waits on other jobs
// (a parser).
func TestChecksEveryPR(t *testing.T) {
	const pr, step = "on:\n  pull_request:\n", "jobs:\n  gate:\n    steps:\n      - run: make check\n"
	for _, c := range []struct {
		name, workflow string
		want           bool
	}{
		{"a make check step", pr + step, true},
		{"a check job that waits on others", pr + "  push:\n    branches: [main]\njobs:\n  # every job reads only\n  changes:\n    runs-on: x\n  code:\n    needs: changes\n    steps:\n      - run: make loaders\n\n  check: # the required one\n    # waits\n    needs: [changes, code]\n    if: always()\n  deploy:\n    needs: check\n", true},
		{"a check job whose needs is a list below it", pr + "jobs:\n  check:\n    if: always()\n    needs:\n      - code\n", true},
		{"a check job that waits on none", pr + "jobs:\n  check:\n    steps:\n      - run: gitleaks\n  deploy:\n    needs: check\n", false},
		{"needs is a step's word, not the job's key", pr + "jobs:\n  check:\n    steps:\n      - with:\n          needs: x\n", false},
		{"a secrets scan", pr + "jobs:\n  gitleaks:\n    steps:\n      - run: gitleaks\n", false},
		{"filtered by paths", "on:\n  pull_request:\n    paths: ['src/**']\n" + step, false},
		{"filtered by paths after a comment", "on:\n  pull_request:\n# docs\n    paths: ['src/**']\n" + step, false},
		{"filtered by paths inline", "on: {pull_request: {paths: ['src/**']}}\n" + step, false},
		{"filtered by paths inline under on", "on:\n  pull_request: {paths: ['src/**']}\n" + step, false},
		{"on another branch's PRs", "on:\n  pull_request:\n    branches: [release]\n" + step, false},
		{"on branches under a wildcard", "on:\n  pull_request:\n    branches: ['release/**']\n" + step, false},
		{"on a branch named like main", "on:\n  pull_request:\n    branches: [main-legacy]\n" + step, false},
		{"on any branch but main", "on:\n  pull_request:\n    branches: ['**', '!main']\n" + step, false},
		{"main is only in the comment", "on:\n  pull_request:\n    branches: [release] # not main\n" + step, false},
		{"on any branch", "on:\n  pull_request:\n    branches: ['**']\n" + step, true},
		{"on main among others", "on:\n  pull_request:\n    branches: [release, \"main\"]\n" + step, true},
		{"on main's PRs", "on:\n  pull_request:\n    branches:\n      - main\n" + step, true},
		{"on a label", "on:\n  pull_request:\n    types: [labeled]\n" + step, false},
		{"on each push and a label", "on:\n  pull_request:\n    types: [opened, synchronize, labeled]\n" + step, true},
		{"on a push to the PR but not its opening", "on:\n  pull_request:\n    types: [synchronize]\n" + step, false},
		{"a branch named like a type", "on:\n  pull_request:\n    branches: [main, synchronize]\n    types: [opened]\n" + step, false},
		{"named in on's list", "on: [push, pull_request]\n" + step, true},
		{"an item of a list under on", "on:\n- push\n- pull_request\n" + step, true},
		{"on main's code, not the PR's", "on:\n  pull_request_target:\n" + step, false},
		{"named in on's comment", "on: [push] # pull_request is disabled\n" + step, false},
		{"an input's name", "on:\n  workflow_dispatch:\n    inputs:\n      pull_request:\n" + step, false},
		{"a quoted trigger filtered inline", "on: {'pull_request': {paths: ['src/**']}}\n" + step, false},
		{"a double-quoted trigger filtered inline", "on: {\"pull_request\": {paths: ['src/**']}}\n" + step, false},
		{"a quoted trigger and filter", "on:\n  'pull_request':\n    \"paths\": ['src/**']\n" + step, false},
		{"quoted keys with no filter", "\"on\":\n  'pull_request':\n" + step, true},
		{"a step for pushes", pr + step + "        if: github.event_name == 'push'\n", false},
		{"a step for all but PRs", pr + step + "        if: ${{ github.event_name != 'pull_request' }}\n", false},
		{"a step for anything but a PR, in a group", pr + step + "        if: ${{ !(github.event_name == 'pull_request') }}\n", false},
		{"a step for main", pr + step + "        if: github.ref == 'refs/heads/main'\n", false},
		{"a step turned off", pr + step + "        if: false\n", false},
		{"a step for pushes and PRs that are not docs", pr + step + "        if: steps.detect.outputs.run_check != 'false' && (github.event_name == 'push' || github.event_name == 'pull_request')\n", true},
		{"a job for pushes", pr + "jobs:\n  gate:\n    if: github.event_name == 'push'\n    steps:\n      - run: make check\n", false},
		{"a check job for pushes", pr + "jobs:\n  check:\n    needs: code\n    if: >-\n      github.event_name == 'push'\n", false},
		{"a later step, at the indent of steps", pr + "jobs:\n  gate:\n    steps:\n    - uses: x\n      if: github.event_name == 'push'\n    - name: gate\n      run: make check\n", true},
		{"on push alone", "on:\n  push:\n" + step, false},
		{"no jobs", pr, false},
	} {
		if got := checksEveryPR([]byte(c.workflow)); got != c.want {
			t.Errorf("%s: checksEveryPR = %v, want %v", c.name, got, c.want)
		}
	}
}

// A diff of docs only runs no make check; a skill's text, the spec or an
// always-on file is an input of the gate, so it does (ci-docs-skip, narrowed).
func TestDocsOnly(t *testing.T) {
	for _, c := range []struct {
		name  string
		paths []string
		want  bool
	}{
		{"no paths", nil, false},
		{"a doc", []string{"docs/loop.d2", "evals/README.md"}, true},
		{"beads and gitignore", []string{".beads/issues.jsonl", ".gitignore", "LICENSE"}, true},
		{"code", []string{"docs/a.md", "cmd/sdlc/ship.go"}, false},
		{"a skill's text", []string{"skills/review/references/findings.md"}, false},
		{"the spec", []string{"SPEC.md"}, false},
		{"a requirements file", []string{"spec/sweep.md"}, false},
		{"always-on", []string{"AGENTS.md"}, false},
		{"a workflow", []string{".github/workflows/check.yml"}, false},
	} {
		if got := docsOnly(c.paths); got != c.want {
			t.Errorf("%s: docsOnly(%v) = %v, want %v", c.name, c.paths, got, c.want)
		}
	}
}
