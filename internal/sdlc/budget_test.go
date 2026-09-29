package sdlc

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Budgets from assignment.md §13. Only dk changes them.
const (
	maxLines           = 200 // production code, nonblank and noncomment
	maxWorkRules       = 10
	maxEscalationRules = 2
	maxFacts           = 5 // absolute ceiling 8 (§3)
)

// productionFiles are the controller's Go files. The Stop hook joins them
// when it lands.
var productionFiles = []string{"../../cmd/sdlc/*.go", "*.go"}

func TestBudgets(t *testing.T) {
	lines := 0
	for _, pattern := range productionFiles {
		files, _ := filepath.Glob(pattern)
		for _, f := range files {
			if !strings.HasSuffix(f, "_test.go") {
				lines += codeLines(t, f)
			}
		}
	}
	t.Logf("production lines: %d of %d", lines, maxLines)

	over := func(what string, got, limit int) {
		t.Helper()
		if got > limit {
			t.Errorf("%s: %d, budget %d. Remove or combine something first (§13).", what, got, limit)
		}
	}
	over("production lines", lines, maxLines)
	over("work rules", len(workRules), maxWorkRules)
	over("escalation rules", len(escalationRules), maxEscalationRules)
	over("facts", reflect.TypeFor[Snapshot]().NumField(), maxFacts)
}

// codeLines counts lines that are neither blank nor // comments.
func codeLines(t *testing.T, path string) int {
	t.Helper()
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for line := range strings.Lines(string(src)) {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "//") {
			n++
		}
	}
	return n
}
