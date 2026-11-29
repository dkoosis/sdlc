package main

import (
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Each Test… name on a SPEC.md Check: line has its function in cmd/sdlc/ or
// the repo root's tests (R34), so the spec cites no test that is not there,
// and each Check: line names something besides tests, which an agent finds by
// searching them.
func TestSpecChecksExist(t *testing.T) {
	if got := listOnlyChecks("Check: `TestA` and `TestB`.\nCheck: `TestA` (a gloss), `TestB` for the rest.\nCheck: `TestA`; `bd ready` lists it.\nCheck: dk reads it.\nCheck: TestA holds every stage.\n"); !slices.Equal(got, []string{"Check: `TestA` and `TestB`.", "Check: `TestA` (a gloss), `TestB` for the rest.", "Check: TestA holds every stage."}) {
		t.Errorf("a Check that only lists tests: got %q", got)
	}
	for _, line := range listOnlyChecks(readSpec(t)) {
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
	for _, name := range missingTests(readSpec(t), src.String()) {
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

// listOnlyChecks lists each Check: line of spec that names a test, bare or
// in backticks, and nothing else in backticks: whatever else it says only
// restates them.
func listOnlyChecks(spec string) []string {
	span := regexp.MustCompile("`([^`]+)`")
	test := regexp.MustCompile(`^Test[A-Z]\w*$`)
	cited := regexp.MustCompile(`\bTest[A-Z]\w*`)
	var only []string
	for line := range strings.SplitSeq(spec, "\n") {
		if !strings.HasPrefix(line, "Check:") {
			continue
		}
		spans := span.FindAllStringSubmatch(line, -1)
		if cited.MatchString(line) && !slices.ContainsFunc(spans, func(m []string) bool { return !test.MatchString(m[1]) }) {
			only = append(only, line)
		}
	}
	return only
}

// readSpec is SPEC.md and each requirements file under spec/ it links,
// joined: the whole spec.
func readSpec(t *testing.T) string {
	t.Helper()
	var text strings.Builder
	text.WriteString(readRepoFile(t, "SPEC.md"))
	paths, err := filepath.Glob(filepath.Join("..", "..", "spec", "*.md"))
	must(t, err)
	for _, p := range paths {
		b, err := os.ReadFile(p)
		must(t, err)
		text.WriteString("\n" + string(b))
	}
	return text.String()
}

// No two files of the spec hold the same requirement number, so two PRs
// that each add the next number in different files fail make check, which
// names both files; and SPEC.md holds no numbered requirement.
func TestSpecNumbersAreUnique(t *testing.T) {
	if got := duplicateNumbers(map[string]string{"spec/a.md": "**R1.** a\n\n**R75.** x\n", "spec/b.md": "**R75.** y\nNot **R1.** mid-line.\n"}); !slices.Equal(got, []string{"R75 is in spec/a.md and spec/b.md"}) {
		t.Errorf("two files holding R75: got %q", got)
	}
	files := map[string]string{}
	paths, err := filepath.Glob(filepath.Join("..", "..", "spec", "*.md"))
	must(t, err)
	if len(paths) == 0 {
		t.Fatal("no requirements file under spec/")
	}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		must(t, err)
		files["spec/"+filepath.Base(p)] = string(b)
	}
	for _, d := range duplicateNumbers(files) {
		t.Error(d)
	}
	if n := requirementNumber.FindString(readRepoFile(t, "SPEC.md")); n != "" {
		t.Errorf("SPEC.md holds %s; it belongs in a file under spec/", n)
	}
}

// requirementNumber is a numbered requirement at the start of a line:
// "**R12.**" or "**R59a.**".
var requirementNumber = regexp.MustCompile(`(?m)^\*\*(R\d+[a-z]?)\.\*\*`)

// duplicateNumbers names each requirement number more than one of files
// (path to text) holds, with the files that hold it, in path order.
func duplicateNumbers(files map[string]string) []string {
	where := map[string][]string{}
	var numbers []string
	paths := slices.Sorted(maps.Keys(files))
	for _, p := range paths {
		for _, m := range requirementNumber.FindAllStringSubmatch(files[p], -1) {
			if !slices.Contains(where[m[1]], p) {
				if where[m[1]] == nil {
					numbers = append(numbers, m[1])
				}
				where[m[1]] = append(where[m[1]], p)
			}
		}
	}
	var dups []string
	for _, n := range numbers {
		if len(where[n]) > 1 {
			dups = append(dups, n+" is in "+strings.Join(where[n], " and "))
		}
	}
	return dups
}
