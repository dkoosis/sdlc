package main

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	gotoken "go/token"
	"io"
	"io/fs"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Mutate reports the tests no mutant needs: it negates one if at a time in a
// copy of HEAD and sees which tests fail. A test that was never the only one
// to fail is a finding for a reader; nothing here deletes a test (SPEC R41).
// The tests -short skips are the boundary the rest are read against, and are
// not judged themselves.
type Mutate struct {
	Minutes    int    `default:"30" help:"Stop starting mutants after this long; a run draws different ifs each day."`
	GrownSince string `name:"grown-since" placeholder:"REV" help:"Run only if the *_test.go files grew by 100 lines or more since REV; else say so and exit 0."`
}

const (
	grownLines = 100 // a push that adds this many test lines earns a run before the daily one
	tableRows  = 5   // a literal this long is a table: mutants alone did not settle them in rypz.3
	maxWorkers = 4   // past this the scenarios only wait for their slots (slot)
)

// mutant is one if's condition, as a byte span of a file under a copy's root.
type mutant struct {
	pkg        *mutatePkg
	file       string
	start, end int
}

// mutateTest is one top-level test and what the run saw of it.
type mutateTest struct {
	file        string
	line, rows  int
	kills, sole int
}

// mutatePkg is one directory's judged tests, and the tests -short skips, which
// run only when they could change a mutant's answer.
type mutatePkg struct {
	dir     string
	tests   map[string]*mutateTest
	mutants int
	drawn   int
	skipped []string
	limit   string          // -timeout for a -short run: a negated if can hang, and a hang should cost little
	broken  map[string]bool // failing before any mutant, so a failure says nothing
}

func (m Mutate) run(ctx context.Context, out io.Writer) error {
	if m.GrownSince != "" {
		grown, err := testLinesGrown(ctx, m.GrownSince)
		if err != nil {
			return err
		}
		if grown < grownLines {
			_, err := fmt.Fprintf(out, "test lines grew %d since %s, under %d: no run\n", grown, m.GrownSince, grownLines)
			return err
		}
	}
	root, err := command(ctx, "git", "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "sdlc-mutate")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	workers := max(1, min(maxWorkers, runtime.NumCPU()/2)) // each mutant runs a whole package's tests
	copies := make([]string, workers)
	for i := range copies {
		copies[i] = filepath.Join(tmp, strconv.Itoa(i))
		if err := archiveHead(ctx, root, copies[i]); err != nil {
			return err
		}
	}
	pkgs, mutants, err := scanMutants(copies[0])
	if err != nil {
		return err
	}
	say := func(format string, args ...any) { _, _ = fmt.Fprintf(out, format+"\n", args...) }
	unjudged := 0
	for _, p := range pkgs {
		took := time.Now()
		res, err := packageTests(ctx, filepath.Join(copies[0], p.dir), "-short")
		if err != nil {
			say("%s: its tests do not run, so it is left out: %v", p.dir, err)
			mutants = slices.DeleteFunc(mutants, func(mu mutant) bool { return mu.pkg == p })
			p.tests = nil
			continue
		}
		p.limit = "-timeout=" + max(time.Minute, 3*time.Since(took)).Round(time.Second).String()
		p.skipped = res.skipped
		for _, name := range res.skipped {
			delete(p.tests, name)
			unjudged++
		}
		for _, name := range res.failed {
			p.broken[name] = true
		}
	}

	began := time.Now()
	ctx, cancel := context.WithTimeout(ctx, time.Duration(m.Minutes)*time.Minute)
	defer cancel()
	day := uint64(time.Now().Unix() / 86400)
	rand.New(rand.NewPCG(day, 0)).Shuffle(len(mutants), func(i, j int) { mutants[i], mutants[j] = mutants[j], mutants[i] })
	var (
		mu                     sync.Mutex
		next, killed, survived int
		wg                     sync.WaitGroup
	)
	for _, dir := range copies {
		wg.Go(func() {
			for ctx.Err() == nil {
				mu.Lock()
				if next == len(mutants) {
					mu.Unlock()
					return
				}
				mt := mutants[next]
				next++
				mu.Unlock()
				failed, err := mt.run(ctx, dir, func(name string) bool {
					mu.Lock()
					defer mu.Unlock()
					t := mt.pkg.tests[name]
					return t != nil && t.sole > 0
				})
				if err != nil {
					continue // no build, or out of time: it says nothing
				}
				mu.Lock()
				mt.pkg.drawn++
				if len(failed) == 0 {
					survived++
				} else {
					killed++
				}
				for _, name := range failed {
					if t := mt.pkg.tests[name]; t != nil {
						t.kills++
						if len(failed) == 1 {
							t.sole++
						}
					}
				}
				mu.Unlock()
			}
		})
	}
	wg.Wait()

	say("%d of %d mutants in %s: %d killed, %d survived -short", killed+survived, len(mutants), time.Since(began).Round(time.Second), killed, survived)
	for _, line := range mutateFindings(pkgs) {
		say("%s", line)
	}
	if unjudged > 0 {
		say("%d tests -short skips are not judged: they are the boundary the others are read against.", unjudged)
	}
	say("Each finding is for a reader to judge, and sdlc mutate deletes nothing. An err check gets no mutant, so a test of an injected fault, a parser or a race is read, not cut.")
	return nil
}

// mutateFindings names each test no mutant needs. One that killed none is a
// finding only when every mutant of its package was drawn: otherwise the
// sample may simply not have reached it.
func mutateFindings(pkgs []*mutatePkg) []string {
	var lines []string
	for _, p := range pkgs {
		for name, t := range p.tests {
			if t.sole > 0 || p.broken[name] || p.drawn == 0 {
				continue
			}
			var how string
			switch {
			case t.kills > 0:
				how = fmt.Sprintf("it killed %d of %d, each also killed by another test", t.kills, p.drawn)
			case p.drawn == p.mutants:
				how = fmt.Sprintf("it killed none of %d", p.drawn)
			default:
				continue
			}
			line := fmt.Sprintf("%s:%d: %s: no mutant needs it: %s", t.file, t.line, name, how)
			if t.rows >= tableRows {
				line += fmt.Sprintf("; a table of %d rows: mutants alone do not settle it, read it", t.rows)
			}
			lines = append(lines, line)
		}
	}
	slices.Sort(lines)
	return lines
}

// testLinesGrown is the net lines the *_test.go files gained since rev.
func testLinesGrown(ctx context.Context, rev string) (int, error) {
	out, err := command(ctx, "git", "diff", "--numstat", rev, "HEAD", "--", "*_test.go")
	if err != nil {
		return 0, err
	}
	grown := 0
	for line := range strings.Lines(out) {
		if f := strings.Fields(line); len(f) >= 2 {
			added, _ := strconv.Atoi(f[0])
			deleted, _ := strconv.Atoi(f[1])
			grown += added - deleted
		}
	}
	return grown, nil
}

// archiveHead extracts HEAD's tree into dir, so uncommitted work and the
// checkout are never touched.
func archiveHead(ctx context.Context, root, dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	archive := exec.CommandContext(ctx, "git", "-C", root, "archive", "HEAD")
	extract := exec.CommandContext(ctx, "tar", "-x", "-C", dir)
	pipe, err := archive.StdoutPipe()
	if err != nil {
		return err
	}
	extract.Stdin = pipe
	if err := archive.Start(); err != nil {
		return err
	}
	if err := extract.Run(); err != nil {
		_ = archive.Wait()
		return fmt.Errorf("extract HEAD: %w", err)
	}
	return archive.Wait()
}

// scanMutants finds each directory with tests, and the ifs in its code.
func scanMutants(root string) ([]*mutatePkg, []mutant, error) {
	byDir := map[string]*mutatePkg{}
	var pkgs []*mutatePkg
	var mutants []mutant
	var codeFiles []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if path != root && (name == "testdata" || name == "vendor" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") {
			codeFiles = append(codeFiles, path)
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		dir := filepath.Dir(rel)
		fset := gotoken.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return nil // a file go test would refuse too
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || !strings.HasPrefix(fn.Name.Name, "Test") || fn.Name.Name == "TestMain" {
				continue
			}
			p := byDir[dir]
			if p == nil {
				p = &mutatePkg{dir: dir, tests: map[string]*mutateTest{}, broken: map[string]bool{}}
				byDir[dir] = p
				pkgs = append(pkgs, p)
			}
			p.tests[fn.Name.Name] = &mutateTest{file: rel, line: fset.Position(fn.Pos()).Line, rows: longestTable(fn)}
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	for _, path := range codeFiles {
		rel, _ := filepath.Rel(root, path)
		p := byDir[filepath.Dir(rel)]
		if p == nil {
			continue // no test here to judge
		}
		fset := gotoken.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
		if err != nil || ast.IsGenerated(f) {
			continue
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if s, ok := n.(*ast.IfStmt); ok && !isErrCheck(s.Cond) {
				mutants = append(mutants, mutant{pkg: p, file: rel, start: fset.Position(s.Cond.Pos()).Offset, end: fset.Position(s.Cond.End()).Offset})
				p.mutants++
			}
			return true
		})
	}
	slices.SortFunc(pkgs, func(a, b *mutatePkg) int { return cmp.Compare(a.dir, b.dir) })
	return pkgs, mutants, nil
}

// isErrCheck is err != nil or err == nil: negating one breaks every path
// through it, which says nothing of any one test (rypz.3 skipped them too).
func isErrCheck(cond ast.Expr) bool {
	b, ok := cond.(*ast.BinaryExpr)
	if !ok || (b.Op != gotoken.NEQ && b.Op != gotoken.EQL) {
		return false
	}
	x, isIdent := b.X.(*ast.Ident)
	y, isNil := b.Y.(*ast.Ident)
	return isIdent && isNil && x.Name == "err" && y.Name == "nil"
}

// longestTable is the most rows of any slice or map literal of composite
// values in a test.
func longestTable(fn *ast.FuncDecl) int {
	rows := 0
	ast.Inspect(fn, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		switch lit.Type.(type) {
		case *ast.ArrayType, *ast.MapType:
			count := 0
			for _, e := range lit.Elts {
				if kv, ok := e.(*ast.KeyValueExpr); ok {
					e = kv.Value
				}
				if _, ok := e.(*ast.CompositeLit); ok {
					count++
				}
			}
			rows = max(rows, count)
		}
		return true
	})
	return rows
}

// run writes the mutant into copy dir, sees which tests fail, and puts the
// file back. Only a test that alone failed, and is not yet proved needed, has
// an open question, so only then do the tests -short skips run; -failfast ends
// them at the first failure, which is all the question asks.
func (m mutant) run(ctx context.Context, dir string, needed func(string) bool) ([]string, error) {
	path := filepath.Join(dir, m.file)
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.WriteFile(path, src, 0o644) }()
	changed := slices.Concat(src[:m.start], []byte("!("), src[m.start:m.end], []byte(")"), src[m.end:])
	if err := os.WriteFile(path, changed, 0o644); err != nil {
		return nil, err
	}
	pkg := filepath.Join(dir, m.pkg.dir)
	res, err := packageTests(ctx, pkg, "-short", m.pkg.limit)
	if err != nil {
		return nil, err
	}
	failed := slices.DeleteFunc(res.failed, func(name string) bool { return m.pkg.broken[name] })
	if len(failed) == 1 && len(m.pkg.skipped) > 0 && !needed(failed[0]) {
		res, err := packageTests(ctx, pkg, "-failfast", "-run", "^("+strings.Join(m.pkg.skipped, "|")+")$")
		if err != nil {
			return nil, err
		}
		failed = append(failed, res.failed...)
	}
	return failed, nil
}

type testRun struct{ failed, skipped []string }

// packageTests runs one directory's tests and reads who failed from go test -json.
// A run that fails with no test to blame did not build; its error says so.
func packageTests(ctx context.Context, dir string, args ...string) (testRun, error) {
	cmd := exec.CommandContext(ctx, "go", slices.Concat([]string{"test", "-json", "-count=1", "-vet=off", "-timeout=15m"}, args, []string{"."})...)
	cmd.Dir = dir
	// The test binary and what it starts end with go when the budget runs out.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, runErr := cmd.Output()
	if err := ctx.Err(); err != nil {
		return testRun{}, err
	}
	var res testRun
	lines := bufio.NewScanner(bytes.NewReader(out))
	lines.Buffer(nil, 16<<20)
	for lines.Scan() {
		var e struct{ Action, Test string }
		if json.Unmarshal(lines.Bytes(), &e) != nil || e.Test == "" || strings.Contains(e.Test, "/") {
			continue
		}
		switch e.Action {
		case "fail":
			res.failed = append(res.failed, e.Test)
		case "skip":
			res.skipped = append(res.skipped, e.Test)
		}
	}
	if runErr != nil && len(res.failed) == 0 {
		return testRun{}, fmt.Errorf("go test: %w: %s", runErr, strings.TrimSpace(stderr.String()))
	}
	return res, nil
}
