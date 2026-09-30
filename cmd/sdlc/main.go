// Command sdlc is the sdloop engine: it reads the current epic and names
// the next step toward closing it (assignment.md).
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/alecthomas/kong"
)

// CLI is the command tree. Bare `sdlc` prints the report; --hook wraps it
// as SessionStart hook JSON, for dk and the agent alike.
type CLI struct {
	Version  kong.VersionFlag `help:"Print the version and exit."`
	Hook     bool             `help:"Print the report as SessionStart hook JSON."`
	Outcomes bool             `help:"Print, for the last 50 merged PRs, whether a fix touched their files within 14 days."`
	Vault    string           `help:"The vault holding the North Star." env:"SDLOOP_VAULT" default:"~/nugbases/dk" type:"path"`
}

// version is stamped by the Makefile (-X main.version).
var version = "dev"

func main() {
	var cli CLI
	kong.Parse(&cli, kong.Description("What are we doing, and what is the next step?"), kong.Vars{"version": version})
	if err := run(context.Background(), cli, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "sdlc:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, cli CLI, out io.Writer) error {
	if cli.Outcomes {
		s, err := outcomes(ctx)
		if err != nil {
			return err
		}
		return write(out, s)
	}
	root, err := command(ctx, "git", "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	star := northStar(cli.Vault, root)
	width := termWidth(ctx)
	s, err := report(ctx, star, bannerStyle(), width)
	if err != nil {
		return err
	}
	if !cli.Hook {
		return write(out, s)
	}
	agent, err := report(ctx, star, plain, 80)
	if err != nil {
		return err
	}
	var h struct {
		SystemMessage string `json:"systemMessage"`
		Specific      struct {
			Event   string `json:"hookEventName"`
			Context string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	h.SystemMessage = "\n" + s
	h.Specific.Event = "SessionStart"
	h.Specific.Context = agent
	b, err := json.Marshal(h)
	if err != nil {
		return fmt.Errorf("hook json: %w", err)
	}
	return write(out, string(b)+"\n")
}

// epicView is what the banner shows of the current epic.
type epicView struct {
	id, title     string
	stage         string
	closed, total int
	handoff       string
}

// report reads the current epic from bd and lays out what it is for, how far
// it has come, what the last session left, and the next step.
func report(ctx context.Context, star string, st style, width int) (string, error) {
	epic, found, err := currentEpic(ctx)
	if err != nil {
		return "", err
	}
	if !found {
		return banner(star, nil, "open an epic and start it with bd update <epic> --status in_progress", st, width), nil
	}
	s, err := epicState(ctx, epic)
	if err != nil {
		return "", err
	}
	e := &epicView{id: epic.ID, title: epic.Title, stage: s.stage, closed: s.total - len(s.open), total: s.total}
	if h, ok := lastHandoff(s.comments); ok {
		e.handoff = withoutNext(h.Text)
	}
	return banner(star, e, s.next(), st, width), nil
}

// northStar is the ★ headline of the repo's North Star in the vault, at
// <vault>/projects/<owner>/<repo>/NORTH_STAR.md (assignment.md, Settled).
func northStar(vault, root string) string {
	path := filepath.Join(vault, "projects", filepath.Base(filepath.Dir(root)), filepath.Base(root), "NORTH_STAR.md")
	src, err := os.ReadFile(path)
	if err != nil {
		return filepath.Base(root) + ": no North Star in the vault"
	}
	for line := range strings.Lines(string(src)) {
		if rest, ok := strings.CutPrefix(line, "★"); ok {
			return strings.Trim(strings.TrimSpace(rest), "*")
		}
	}
	return filepath.Base(root) + ": the North Star has no ★ headline"
}

func decode(raw string, v any) error {
	if err := json.Unmarshal([]byte(raw), v); err != nil {
		return fmt.Errorf("json: %w", err)
	}
	return nil
}

// command runs a program and returns its trimmed output.
func command(ctx context.Context, name string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		return "", fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(out)), nil
}

func write(out io.Writer, s string) error {
	if _, err := io.WriteString(out, s); err != nil {
		return fmt.Errorf("write: %w", err)
	}
	return nil
}
