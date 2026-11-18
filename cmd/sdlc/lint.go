package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// lintWait bounds the pre-commit lint; past it the lint counts as a tool fault.
var lintWait = 3 * time.Minute

// golangciConfigs are the files golangci-lint reads its config from.
var golangciConfigs = []string{".golangci.yml", ".golangci.yaml", ".golangci.toml", ".golangci.json"}

// preLint runs golangci-lint on the Go packages the change touches, before
// ship commits or starts make check, so a lint miss costs seconds, not a make
// check (sdlc-xh8u). The change is what is staged when committing, else what
// the branch changes from origin/main. A repo with no golangci-lint config,
// or a change with no Go file, skips it. Findings refuse the ship; a missing
// or crashing golangci-lint prints one line and does not.
func preLint(ctx context.Context, out io.Writer, root string, staged bool) error {
	if !slices.ContainsFunc(golangciConfigs, func(name string) bool {
		_, err := os.Stat(filepath.Join(root, name))
		return err == nil
	}) {
		return nil
	}
	args := []string{"diff", "--name-only", "--diff-filter=d", "--no-ext-diff", "origin/main...HEAD"}
	if staged {
		args = []string{"diff", "--cached", "--name-only", "--diff-filter=d", "--no-ext-diff"}
	}
	files, err := commandIn(ctx, root, "git", args...)
	if err != nil {
		fmt.Fprintf(out, "pre-commit lint skipped: the changed files are not known: %v\n", err)
		return nil
	}
	pkgs := goPackages(strings.Split(files, "\n"))
	if len(pkgs) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, lintWait)
	defer cancel()
	var got bytes.Buffer
	cmd := exec.CommandContext(ctx, "golangci-lint", append([]string{"run"}, pkgs...)...) //nolint:gosec // golangci-lint is fixed; the args are ./dir patterns from git diff of this checkout
	cmd.Dir, cmd.Stdout, cmd.Stderr, cmd.WaitDelay = root, &got, &got, time.Second
	if os.Getenv("GOLANGCI_LINT_CACHE") == "" { // make check's cache, when it has made one, is warm
		if cache := filepath.Join(root, ".cache", "golangci-lint"); isDir(cache) {
			cmd.Env = append(os.Environ(), "GOLANGCI_LINT_CACHE="+cache)
		}
	}
	err = cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return nil
	case ctx.Err() != nil:
		fmt.Fprintf(out, "pre-commit lint skipped: golangci-lint ran past %s; make check lints\n", lintWait)
		return nil
	case errors.As(err, &exit) && exit.ExitCode() == 1: // 1 is findings; any other code is a fault
		return fmt.Errorf("not shipped: golangci-lint found problems in %s; fix them and ship again:\n%s", strings.Join(pkgs, " "), strings.TrimSpace(got.String()))
	}
	why := err.Error()
	if line, _, _ := strings.Cut(strings.TrimSpace(got.String()), "\n"); line != "" {
		why += ": " + line
	}
	fmt.Fprintf(out, "pre-commit lint skipped: golangci-lint failed (%s); make check lints\n", why)
	return nil
}

// goPackages gives the package directories of the Go files among paths, as
// ./dir patterns, once each and sorted; a directory Go skips (testdata,
// vendor, or one named with a leading . or _) gives none.
func goPackages(paths []string) []string {
	var pkgs []string
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if !strings.HasSuffix(p, ".go") {
			continue
		}
		dir := path.Dir(p)
		if slices.ContainsFunc(strings.Split(dir, "/"), func(part string) bool {
			return part == "testdata" || part == "vendor" || strings.HasPrefix(part, ".") && part != "." || strings.HasPrefix(part, "_")
		}) {
			continue
		}
		if dir == "." {
			pkgs = append(pkgs, ".")
			continue
		}
		pkgs = append(pkgs, "./"+dir)
	}
	slices.Sort(pkgs)
	return slices.Compact(pkgs)
}

func isDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info != nil && info.IsDir()
}
