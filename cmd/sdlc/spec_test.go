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
// the repo root's tests (R34), so the spec cites no test that is not there.
func TestSpecChecksExist(t *testing.T) {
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

// SPEC.md's decision rule 4 answers a miss by sharpening the goal or adding a
// hard stop, not a rule, and the old wording that listed a new instruction as
// a fix is gone (dk, decision 2751ca393b37).
func TestSpecRule4SharpensTheGoal(t *testing.T) {
	spec := readRepoFile(t, "SPEC.md")
	want := "4. **Something went wrong. What do I change?** Sharpen the goal; don't add a rule. " +
		"Change the program or the data, or say what good looks like: a North Star line, " +
		"or an exemplar of the thing done right. If one mistake keeps recurring and must be stopped, " +
		"stop it with a hook or a hard stop, not with words. Then delete whatever the fix makes unnecessary.\n"
	if !strings.Contains(spec, "\n"+want) {
		t.Errorf("SPEC.md's decision rule 4 is not dk's sharpen-the-goal statement")
	}
	if strings.Contains(spec, "the instruction or the exemplar") {
		t.Errorf("SPEC.md still holds rule 4's old wording")
	}
}
