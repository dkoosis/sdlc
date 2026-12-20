package main

import (
	"os"
	"path/filepath"
	"strings"
)

// statedTest is one bullet of the Tests section of a repo's AGENTS.md: the
// repo's test files that Glob matches, from the repo root, run by Command
// with their paths appended (R81's stated tests).
type statedTest struct{ Glob, Command string }

// statedTests reads the stated tests of the repo at root: each bullet
// - `<glob>`: `<command>` under its AGENTS.md's ## Tests heading. A missing
// AGENTS.md or section reads as none, and a malformed bullet is skipped:
// none means the Go default, never an error.
func statedTests(root string) []statedTest {
	data, err := os.ReadFile(filepath.Join(root, "AGENTS.md"))
	if err != nil {
		return nil
	}
	return parseStatedTests(string(data))
}

// parseStatedTests reads the stated tests from an AGENTS.md's text, as
// statedTests does.
func parseStatedTests(data string) []statedTest {
	var tests []statedTest
	in := false
	for line := range strings.SplitSeq(data, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") {
			in = line == "## Tests"
			continue
		}
		if !in || !strings.HasPrefix(line, "- `") {
			continue
		}
		glob, rest, ok := strings.Cut(strings.TrimPrefix(line, "- `"), "`: `")
		command, tail, closed := strings.Cut(rest, "`")
		if !ok || !closed || strings.TrimSpace(tail) != "" || strings.TrimSpace(glob) == "" || strings.TrimSpace(command) == "" {
			continue
		}
		tests = append(tests, statedTest{strings.TrimSpace(glob), strings.TrimSpace(command)})
	}
	return tests
}

// testRun is how a builder runs one test while it works: with the command
// tests state for its file, else Go's -run of the test alone.
func testRun(tests []statedTest) string {
	if len(tests) == 0 {
		return "go test -run '^TestName$' ./<package>"
	}
	var each []string
	for _, t := range tests {
		each = append(each, "`"+t.Command+"` for "+t.Glob)
	}
	return "the command this repo's AGENTS.md lists for the test's file, with the file's path after it: " + strings.Join(each, "; ")
}
