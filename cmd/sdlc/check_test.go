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
