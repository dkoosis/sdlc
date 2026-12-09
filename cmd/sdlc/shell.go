package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"
)

func decode(raw string, v any) error {
	if err := json.Unmarshal([]byte(raw), v); err != nil {
		return fmt.Errorf("json: %w", err)
	}
	return nil
}

// readJSON decodes the JSON file at path into v.
func readJSON(path string, v any) error {
	data, err := os.ReadFile(path) //nolint:gosec // path is the caller's own file, named on dk's command line or built by sdlc
	if err != nil {
		return err
	}
	return decode(string(data), v)
}

// ghJSON runs a gh command and decodes its output into v.
func ghJSON(ctx context.Context, v any, args ...string) error {
	raw, err := command(ctx, "gh", args...)
	if err != nil {
		return err
	}
	return decode(raw, v)
}

// command runs a program and returns its trimmed output. Once ctx ends, it
// waits at most a second for the program's children to let go of its output.
func command(ctx context.Context, name string, args ...string) (string, error) {
	return commandIn(ctx, "", name, args...)
}

// ghOnceMore is the context key that has commandIn run a failed gh call
// again, ghRetryWait apart: --outcomes --readings makes many gh calls, and
// one 502 or TLS timeout among them cost sdlc its weekly North Star reading
// (sdlc-v2y3.15). Its value is the context the reading began with, which
// each later call runs under: a source's own short deadline, as rating's 3s,
// would end before the wait does.
type ghOnceMore struct{}

// ghMore is the context key for how many times more a failed gh call runs.
type ghMore struct{}

// ghRetryWait is how long a failed gh call waits before it runs again.
const ghRetryWait = 2 * time.Second

// withGHRetry is ctx, under which each gh call that fails runs once more.
func withGHRetry(ctx context.Context) context.Context {
	return withGHRetries(ctx, 1)
}

// withGHRetries is ctx, under which each gh call that fails runs up to more
// times again.
func withGHRetries(ctx context.Context, more int) context.Context {
	return context.WithValue(context.WithValue(ctx, ghOnceMore{}, ctx), ghMore{}, more)
}

// commandIn is command run in dir; "" is this directory.
func commandIn(ctx context.Context, dir, name string, args ...string) (string, error) {
	began := time.Now()
	out, err := runIn(ctx, dir, name, args...)
	outer, ok := ctx.Value(ghOnceMore{}).(context.Context)
	more, _ := ctx.Value(ghMore{}).(int)
	if err == nil || name != "gh" || !ok || errors.Is(ctx.Err(), context.Canceled) {
		return out, err // a call cancelled on purpose is not run again
	}
	deadline, bounded := ctx.Deadline()
	for range more {
		select {
		case <-outer.Done():
			return out, err
		case <-time.After(ghRetryWait):
		}
		out, err = runAgain(outer, bounded, deadline.Sub(began), dir, name, args...)
		if err == nil {
			break
		}
	}
	return out, err
}

// runAgain is runIn under outer, given the time the first try had when that
// try was bounded.
func runAgain(outer context.Context, bounded bool, span time.Duration, dir, name string, args ...string) (string, error) {
	if bounded {
		var cancel context.CancelFunc
		outer, cancel = context.WithTimeout(outer, span)
		defer cancel()
	}
	return runIn(outer, dir, name, args...)
}

// runIn runs a program in dir once and returns its trimmed output.
func runIn(ctx context.Context, dir, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...) // #nosec G702 -- callers name fixed programs (git, bd, gh); args go as argv, never to a shell
	cmd.Dir, cmd.WaitDelay = dir, time.Second
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && len(exit.Stderr) > 0 {
			return "", fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(exit.Stderr)))
		}
		return "", fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(out)), nil
}

// makeLine is make's own error line, "make: ***" or a sub-make's "make[1]: ***".
var makeLine = regexp.MustCompile(`^\w*make(\[\d+\])?: `)

// exitWhy is err's text, with the last line of the stderr of the command that
// failed, make's own "make: ***" line aside: a log that says only "exit
// status 2" cannot be diagnosed.
func exitWhy(err error) string {
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		for _, l := range slices.Backward(strings.Split(string(exit.Stderr), "\n")) {
			if l = strings.TrimSpace(l); l != "" && !makeLine.MatchString(l) {
				return err.Error() + ": " + l
			}
		}
	}
	return err.Error()
}

// repoRoot is the top of the checkout the command runs in.
func repoRoot(ctx context.Context) (string, error) {
	return command(ctx, "git", "rev-parse", "--show-toplevel")
}

// commonDir is the checkout's shared .git directory, the same from every
// worktree.
func commonDir(ctx context.Context) (string, error) {
	return command(ctx, "git", "rev-parse", "--path-format=absolute", "--git-common-dir")
}

// oneLine is s with each run of whitespace, newlines too, as one space.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func write(out io.Writer, s string) error {
	if _, err := io.WriteString(out, s); err != nil {
		return fmt.Errorf("write: %w", err)
	}
	return nil
}

// frontmatter is the key: value lines between a note's opening --- lines,
// quotes trimmed; empty when the note is missing or has none.
func frontmatter(path string) map[string]string {
	fm := map[string]string{}
	src, err := os.ReadFile(path)
	if err != nil {
		return fm
	}
	rest, ok := strings.CutPrefix(string(src), "---\n")
	if !ok {
		return fm
	}
	for line := range strings.Lines(rest) {
		line = strings.TrimSpace(line)
		if line == "---" {
			break
		}
		if k, v, ok := strings.Cut(line, ":"); ok {
			fm[k] = strings.Trim(strings.TrimSpace(v), `'"`)
		}
	}
	return fm
}
