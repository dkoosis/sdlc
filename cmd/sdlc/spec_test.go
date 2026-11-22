package main

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Each Test… name on a SPEC.md Check: line has its function in cmd/sdlc/ or
// the repo root's tests (R34), so the spec cites no test that is not there,
// and no Check: line only lists tests, which an agent finds by searching them.
func TestSpecChecksExist(t *testing.T) {
	if got := listOnlyChecks("Check: `TestA` and `TestB`.\nCheck: `TestA`; `bd ready` lists it.\n"); !slices.Equal(got, []string{"Check: `TestA` and `TestB`."}) {
		t.Errorf("a Check that only lists tests: got %q", got)
	}
	for _, line := range listOnlyChecks(readRepoFile(t, "SPEC.md")) {
		t.Errorf("SPEC.md's %q only lists tests; cut it", line)
	}
	planted := missingTests("Check: `TestHere` and TestGone.\nTestNotACheck\n", "func TestHere(t *testing.T) {}\n")
	if !slices.Equal(planted, []string{"TestGone"}) {
		t.Errorf("a Check naming an absent test: missing %v, want [TestGone]", planted)
	}
	paths, err := filepath.Glob("*_test.go")
	must(t, err)
	root, err := filepath.Glob(filepath.Join("..", "..", "*_test.go"))
	must(t, err)
	paths = append(paths, root...)
	var src strings.Builder
	for _, p := range paths {
		b, err := os.ReadFile(p)
		must(t, err)
		src.Write(b)
	}
	for _, name := range missingTests(readRepoFile(t, "SPEC.md"), src.String()) {
		t.Errorf("SPEC.md's Check names %s, which no test file has", name)
	}
}

// missingTests lists each Test… name on a Check: line of spec that src
// declares no function for at the start of a line, so a fixture string does
// not count.
func missingTests(spec, src string) []string {
	name := regexp.MustCompile(`\bTest[A-Z]\w*`)
	var missing []string
	for line := range strings.SplitSeq(spec, "\n") {
		if !strings.HasPrefix(line, "Check:") {
			continue
		}
		for _, n := range name.FindAllString(line, -1) {
			if !strings.Contains("\n"+src, "\nfunc "+n+"(") && !slices.Contains(missing, n) {
				missing = append(missing, n)
			}
		}
	}
	return missing
}

// listOnlyChecks lists each Check: line of spec that holds nothing but test
// names joined by commas, semicolons and "and".
func listOnlyChecks(spec string) []string {
	rest := regexp.MustCompile("`?\\bTest[A-Z]\\w*`?|\\band\\b|[\\s.,;]")
	var only []string
	for line := range strings.SplitSeq(spec, "\n") {
		if body, ok := strings.CutPrefix(line, "Check:"); ok && rest.ReplaceAllString(body, "") == "" {
			only = append(only, line)
		}
	}
	return only
}
