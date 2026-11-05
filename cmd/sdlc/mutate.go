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
	Minutes    float64 `default:"30" help:"Stop after this long; a run draws different ifs each day. After the clean runs, the -short runs get half of what is left, and the tests -short skips the rest."`
	Mutants    int     `help:"Stop after this many mutants; 0 draws until the time is up."`
	GrownSince string  `name:"grown-since" placeholder:"REV" help:"Run only if the *_test.go files grew by 100 lines or more since REV; else say so and exit 0."`
}

const (
	grownLines  = 100 // a push that adds this many test lines earns a run before the daily one
	tableRows   = 5   // a literal this long is a table: mutants alone did not settle them in rypz.3
	maxWorkers  = 4   // each mutant runs a whole package's tests
	sampleKills = 3   // in a sample, fewer kills than this say nothing of a test: a mutant in shared code fails dozens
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
	open        []mutant // it alone failed these under -short; the tests -short skips have yet to say
}

// mutatePkg is one directory's judged tests, and the tests -short skips, which
// run only when they could change a mutant's answer. Those are the slow part:
// a pass through them takes minutes where a -short run takes seconds, so they
// run after the -short runs, one at a time, and at most until a test is settled.
type mutatePkg struct {
	dir     string
	tests   map[string]*mutateTest
	mutants int
	drawn   int
	skipped []string
	ran     int             // top-level tests a clean -short run finishes; a mutated run with fewer stopped early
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
	workers := max(1, min(maxWorkers, runtime.NumCPU()/2))
	copies := make([]string, workers)
	for i := range copies {
		copies[i] = filepath.Join(tmp, strconv.Itoa(i))
		if err := archiveHead(ctx, root, copies[i]); err != nil {
			return err
		}
	}
	pkgs, mutants, ifs, err := scanMutants(copies[0])
	if err != nil {
		return err
	}
	say := func(format string, args ...any) { _, _ = fmt.Fprintf(out, format+"\n", args...) }
	began := time.Now()
	budget := time.Duration(m.Minutes * float64(time.Minute))
	ctx, cancel := context.WithTimeout(ctx, budget) // the clean runs count: a slow one must not outlast the workflow's own limit
	defer cancel()
	unjudged, unbuilt := 0, 0
	for _, p := range pkgs {
		leaveOut := func(format string, args ...any) {
			say("%s: "+format, slices.Concat([]any{p.dir}, args)...)
			mutants = slices.DeleteFunc(mutants, func(mu mutant) bool { return mu.pkg == p })
		}
		others, err := importsMutants(ctx, copies[0], p.dir, ifs)
		if err != nil {
			leaveOut("%s, so it is left out: %v", notRun(ctx), err)
			continue
		}
		if others {
			leaveOut("it imports another package of this repo with ifs of its own, whose mutants its tests never meet, so it is left out")
			continue
		}
		took := time.Now()
		res, err := packageTests(ctx, filepath.Join(copies[0], p.dir), "-short")
		if err != nil {
			leaveOut("%s, so it is left out: %v", notRun(ctx), err)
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
		p.ran = len(res.ran)
		for name := range p.tests { // behind a build tag, so this run says nothing of it
			if !slices.Contains(res.ran, name) {
				delete(p.tests, name)
				unbuilt++
			}
		}
	}

	short, cancelShort := context.WithTimeout(ctx, time.Until(began.Add(budget))/2)
	defer cancelShort()
	day := uint64(time.Now().Unix() / 86400)                                                                                //nolint:gosec // Unix time is positive
	rand.New(rand.NewPCG(day, 0)).Shuffle(len(mutants), func(i, j int) { mutants[i], mutants[j] = mutants[j], mutants[i] }) //nolint:gosec // a daily sample of mutants, not a secret
	if m.Mutants > 0 && m.Mutants < len(mutants) {
		mutants = mutants[:m.Mutants]
	}
	var (
		mu                     sync.Mutex
		next, killed, survived int
		alone                  []*mutateTest // in the order the day's draw reached them
		wg                     sync.WaitGroup
	)
	for _, dir := range copies {
		wg.Go(func() {
			for short.Err() == nil {
				mu.Lock()
				if next == len(mutants) {
					mu.Unlock()
					return
				}
				mt := mutants[next]
				next++
				mu.Unlock()
				failed, err := mt.runShort(short, dir)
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
					t := mt.pkg.tests[name]
					if t == nil {
						continue
					}
					t.kills++
					switch {
					case len(failed) > 1:
					case len(mt.pkg.skipped) == 0:
						t.sole++
					default:
						if len(t.open) == 0 {
							alone = append(alone, t)
						}
						t.open = append(t.open, mt)
					}
				}
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	for _, t := range alone {
		if t.sole == 0 {
			t.settle(ctx, copies[0])
		}
	}

	say("%d of %d mutants in %s: %d killed, %d survived -short", killed+survived, len(mutants), time.Since(began).Round(time.Second), killed, survived)
	for _, line := range mutateFindings(pkgs) {
		say("%s", line)
	}
	unsettled := 0
	for _, t := range alone {
		if len(t.open) > 0 {
			unsettled++
		}
	}
	if unsettled > 0 {
		say("%d tests are not judged: each alone among the -short tests killed a mutant, and time ran out before the tests -short skips ran on it.", unsettled)
	}
	if unjudged > 0 {
		say("%d tests -short skips are not judged: they are the boundary the others are read against.", unjudged)
	}
	if unbuilt > 0 {
		say("%d tests are not judged: a -short run does not build them, as with a build tag.", unbuilt)
	}
	say("Each finding is for a reader to judge, and sdlc mutate deletes nothing. An err check gets no mutant, so a test of an injected fault, a parser or a race is read, not cut.")
	return nil
}

// notRun says why a package's clean run gave no answer.
func notRun(ctx context.Context) string {
	if ctx.Err() != nil {
		return "the time ran out before its clean run ended"
	}
	return "its tests do not run"
}

// mutateFindings names each test no mutant needs. When only some of a package's
// mutants were drawn, a test needs sampleKills kills to be named: the sample may
// simply not have reached the mutant it alone kills. One that killed none is a
// finding only when all were drawn.
func mutateFindings(pkgs []*mutatePkg) []string {
	var lines []string
	for _, p := range pkgs {
		for name, t := range p.tests {
			all := p.drawn == p.mutants
			if t.sole > 0 || len(t.open) > 0 || p.broken[name] || p.drawn == 0 || (!all && t.kills < sampleKills) {
				continue
			}
			how := fmt.Sprintf("it killed none of %d", p.drawn)
			if t.kills > 0 {
				how = fmt.Sprintf("it killed %d of %d, each also killed by another test", t.kills, p.drawn)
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

// scanMutants finds each directory with tests and the ifs in its code, and
// which directories hold ifs at all, tests or none.
func scanMutants(root string) ([]*mutatePkg, []mutant, map[string]bool, error) {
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
			return nil //nolint:nilerr // a file go test would refuse too; skipped on purpose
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
		return nil, nil, nil, err
	}
	ifs := map[string]bool{}
	for _, path := range codeFiles {
		rel, _ := filepath.Rel(root, path)
		dir := filepath.Dir(rel)
		p := byDir[dir]
		fset := gotoken.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
		if err != nil || ast.IsGenerated(f) {
			continue
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if s, ok := n.(*ast.IfStmt); ok && !isErrCheck(s.Cond) {
				ifs[dir] = true
				if p != nil { // else no test here to judge
					mutants = append(mutants, mutant{pkg: p, file: rel, start: fset.Position(s.Cond.Pos()).Offset, end: fset.Position(s.Cond.End()).Offset})
					p.mutants++
				}
			}
			return true
		})
	}
	slices.SortFunc(pkgs, func(a, b *mutatePkg) int { return cmp.Compare(a.dir, b.dir) })
	return pkgs, mutants, ifs, nil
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

// apply writes the mutant into copy dir; the func it returns puts the file back.
func (m mutant) apply(dir string) (func(), error) {
	path := filepath.Join(dir, m.file)
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	restore := func() { _ = os.WriteFile(path, src, 0o600) } //nolint:gosec // path is a Go file found by scanning the repo
	changed := slices.Concat(src[:m.start], []byte("!("), src[m.start:m.end], []byte(")"), src[m.end:])
	if err := os.WriteFile(path, changed, 0o600); err != nil { //nolint:gosec // same path
		restore()
		return nil, err
	}
	return restore, nil
}

// runShort is the tests that fail under -short with the mutant in copy dir. A
// panic or a timeout ends the binary at the first test to reach it, so the rest
// run again without the tests already failed: else that test looks like the
// only one to fail, by run order alone.
func (m mutant) runShort(ctx context.Context, dir string) ([]string, error) {
	restore, err := m.apply(dir)
	if err != nil {
		return nil, err
	}
	defer restore()
	var failed []string
	for {
		args := []string{"-short", m.pkg.limit}
		if len(failed) > 0 {
			args = append(args, "-skip", anyOf(failed))
		}
		res, err := packageTests(ctx, filepath.Join(dir, m.pkg.dir), args...)
		if err != nil {
			return nil, err
		}
		finished := len(failed) + len(res.ran)
		failed = append(failed, res.failed...)
		if finished >= m.pkg.ran || len(res.failed) == 0 {
			return slices.DeleteFunc(failed, func(name string) bool { return m.pkg.broken[name] }), nil
		}
	}
}

// anyOf is a -run or -skip pattern for exactly these tests.
func anyOf(names []string) string { return "^(" + strings.Join(names, "|") + ")$" }

// importsMutants says whether the package at rel under root, or its tests,
// import another package in this repo that holds ifs, in any module. Mutants run only on
// their own directory's tests, so such a test may guard code whose mutants it
// never meets. An imported package with no ifs has none to miss.
func importsMutants(ctx context.Context, root, rel string, ifs map[string]bool) (bool, error) {
	cmd := exec.CommandContext(ctx, "go", "list", "-deps", "-test", "-f", "{{.Dir}}", ".")
	cmd.Dir = filepath.Join(root, rel)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return false, fmt.Errorf("go list: %w: %s", err, bytes.TrimSpace(out))
	}
	root, err = filepath.EvalSymlinks(root) // a temp dir on macOS is a symlink, and go list may print either path
	if err != nil {
		return false, err
	}
	for line := range strings.Lines(string(out)) {
		dir, err := filepath.EvalSymlinks(strings.TrimSpace(line))
		if err != nil {
			continue // a blank line, for a package with no directory
		}
		dep, err := filepath.Rel(root, dir)
		if err == nil && dep != rel && ifs[dep] {
			return true, nil
		}
	}
	return false, nil
}

// settle asks the tests -short skips about each mutant this test alone killed.
// One they miss proves it needed. A mutant with no answer stays open, so the
// test goes unjudged.
func (t *mutateTest) settle(ctx context.Context, dir string) {
	for len(t.open) > 0 {
		missed, err := t.open[0].missedBySkipped(ctx, dir)
		if err != nil {
			return
		}
		if missed {
			t.sole++
			t.open = nil
			return
		}
		t.open = t.open[1:]
	}
}

// missedBySkipped runs the tests -short skips with the mutant in copy dir;
// -failfast ends them at the first failure, which is all the question asks. A
// test that fails without the mutant too says nothing, so it is left out from
// then on, in this run.
func (m mutant) missedBySkipped(ctx context.Context, dir string) (bool, error) {
	pkg := filepath.Join(dir, m.pkg.dir)
	for {
		restore, err := m.apply(dir)
		if err != nil {
			return false, err
		}
		res, err := packageTests(ctx, pkg, "-failfast", "-run", anyOf(m.pkg.skipped))
		restore()
		if err != nil {
			return false, err
		}
		if len(res.failed) == 0 {
			return true, nil
		}
		clean, err := packageTests(ctx, pkg, "-run", anyOf(res.failed))
		if err != nil {
			return false, err
		}
		if len(clean.failed) < len(res.failed) {
			return false, nil
		}
		m.pkg.skipped = slices.DeleteFunc(m.pkg.skipped, func(name string) bool { return slices.Contains(clean.failed, name) })
	}
}

// testRun is who failed and who was skipped, and ran is every top-level test
// that finished, those two included.
type testRun struct{ failed, skipped, ran []string }

// packageTests runs one directory's tests and reads who failed from go test -json.
// A run that fails with no test to blame did not build; its error says so.
func packageTests(ctx context.Context, dir string, args ...string) (testRun, error) {
	cmd := exec.CommandContext(ctx, "go", slices.Concat([]string{stageTest, "-json", "-count=1", "-vet=off", "-timeout=15m"}, args, []string{"."})...) //nolint:gosec // args are built by sdlc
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
		var e struct {
			Action string `json:"Action"`
			Test   string `json:"Test"`
		}
		if json.Unmarshal(lines.Bytes(), &e) != nil || e.Test == "" || strings.Contains(e.Test, "/") {
			continue
		}
		switch e.Action {
		case "pass":
			res.ran = append(res.ran, e.Test)
		case "fail":
			res.failed = append(res.failed, e.Test)
			res.ran = append(res.ran, e.Test)
		case "skip":
			res.skipped = append(res.skipped, e.Test)
			res.ran = append(res.ran, e.Test)
		}
	}
	if runErr != nil && len(res.failed) == 0 {
		return testRun{}, fmt.Errorf("go test: %w: %s", runErr, strings.TrimSpace(stderr.String()))
	}
	return res, nil
}
