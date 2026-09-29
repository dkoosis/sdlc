package sdlc

import (
	"bufio"
	"go/scanner"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Size budgets (assignment.md §13). Only dk changes these numbers; record the
// change in docs/decisions.md.
const (
	maxProductionLines = 200
	maxWorkRules       = 10
	maxEscalationRules = 2
	maxFactsStart      = 5 // raising toward maxFactsAbsolute needs repeated cases (§3)
	maxFactsAbsolute   = 8
)

// productionDirs hold the production code (controller + Stop hook). Every
// non-test file in them counts toward maxProductionLines, whatever its
// language. A missing directory counts as zero lines.
var productionDirs = []string{"cmd/sdlc", "internal/sdlc", "hook"}

// nonProductionGoRoots may hold Go code that does not count (§13): harness
// code, and the build-tagged lint tooling.
var nonProductionGoRoots = []string{"harness/", ".golangci-rules/", "tools.go"}

const repoRoot = "../.."

func TestProductionLineBudget(t *testing.T) {
	total := 0
	for _, dir := range productionDirs {
		err := filepath.WalkDir(filepath.Join(repoRoot, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			n := countLines(t, path)
			t.Logf("%4d  %s", n, path)
			total += n
			return nil
		})
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	t.Logf("%4d  production total (budget %d)", total, maxProductionLines)
	if total > maxProductionLines {
		t.Fatalf("production code is %d nonblank, noncomment lines; budget is %d. Remove or combine something first (§13).", total, maxProductionLines)
	}
}

// TestNoUncountedProductionCode fails if Go code appears outside both the
// counted production dirs and the declared non-production roots, so the
// budget cannot be dodged by moving code sideways.
func TestNoUncountedProductionCode(t *testing.T) {
	err := filepath.WalkDir(repoRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(repoRoot, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel != "." && strings.HasPrefix(d.Name(), ".") && rel != ".golangci-rules" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
			return nil
		}
		for _, dir := range productionDirs {
			if strings.HasPrefix(rel, dir+"/") {
				return nil
			}
		}
		for _, root := range nonProductionGoRoots {
			if strings.HasPrefix(rel, root) {
				return nil
			}
		}
		t.Errorf("%s is neither counted production code nor under a declared non-production root", rel)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestRuleBudgets(t *testing.T) {
	if n := len(workRules); n > maxWorkRules {
		t.Errorf("%d work rules; budget is %d", n, maxWorkRules)
	}
	if n := len(escalationRules); n > maxEscalationRules {
		t.Errorf("%d escalation rules; budget is %d", n, maxEscalationRules)
	}
}

func TestFactBudget(t *testing.T) {
	n := reflect.TypeFor[Snapshot]().NumField()
	if n > maxFactsAbsolute {
		t.Fatalf("%d facts; absolute ceiling is %d", n, maxFactsAbsolute)
	}
	if n > maxFactsStart {
		t.Fatalf("%d facts; starting budget is %d (raising it is a dk decision)", n, maxFactsStart)
	}
}

// countLines counts nonblank, noncomment lines. Go files are tokenized, so a
// line holding only a comment (line or block) does not count; other files
// drop blank lines and shell-style # comments.
func countLines(t *testing.T, path string) int {
	t.Helper()
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasSuffix(path, ".go") {
		return countGoLines(t, path, src)
	}
	n := 0
	sc := bufio.NewScanner(strings.NewReader(string(src)))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line != "" && !strings.HasPrefix(line, "#") {
			n++
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return n
}

func countGoLines(t *testing.T, path string, src []byte) int {
	t.Helper()
	fset := token.NewFileSet()
	file := fset.AddFile(path, fset.Base(), len(src))
	var s scanner.Scanner
	s.Init(file, src, func(pos token.Position, msg string) { t.Fatalf("%s: %s", pos, msg) }, scanner.ScanComments)
	lines := map[int]bool{}
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}
		// An automatic semicolon (lit "\n") sits on the line it ends; a
		// comment never makes a line count.
		if tok == token.COMMENT || (tok == token.SEMICOLON && lit == "\n") {
			continue
		}
		lines[file.Line(pos)] = true
	}
	return len(lines)
}
