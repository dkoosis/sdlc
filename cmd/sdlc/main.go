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
	s, err := report(ctx, northStar(cli.Vault, root))
	if err != nil {
		return err
	}
	if !cli.Hook {
		return write(out, s)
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
	h.Specific.Context = s
	b, err := json.Marshal(h)
	if err != nil {
		return fmt.Errorf("hook json: %w", err)
	}
	return write(out, string(b)+"\n")
}

// report reads the current epic from bd and says what it is for, how far
// it has come, what the last session left, and the next step.
func report(ctx context.Context, star string) (string, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "north star: %s\n", star)
	epic, found, err := currentEpic(ctx)
	if err != nil {
		return "", err
	}
	if !found {
		b.WriteString("next: open an epic and start it with bd update <epic> --status in_progress\n")
		return b.String(), nil
	}
	s, err := epicState(ctx, epic)
	if err != nil {
		return "", err
	}
	fmt.Fprintf(&b, "epic %s: %s (%d of %d beads closed)\n", epic.ID, epic.Title, s.total-len(s.open), s.total)
	if h, ok := lastHandoff(s.comments); ok {
		fmt.Fprintf(&b, "last %s (%s)\n", withoutNext(h.Text), h.CreatedAt[:min(10, len(h.CreatedAt))])
	}
	fmt.Fprintf(&b, "next: %s\n", s.next())
	return b.String(), nil
}

// epicState reads the epic's beads and comments from bd. Old stage moves
// are recorded as event beads; they are not work.
func epicState(ctx context.Context, epic bead) (state, error) {
	s := state{epic: epic}
	var beads []bead
	if err := bdJSON(ctx, &beads, "list", "--parent", epic.ID, "--all"); err != nil {
		return s, err
	}
	if err := bdJSON(ctx, &s.ready, "ready", "--parent", epic.ID); err != nil {
		return s, err
	}
	if err := bdJSON(ctx, &s.comments, "comments", epic.ID); err != nil {
		return s, err
	}
	lastClosed := ""
	for _, b := range beads {
		if b.Type == "event" {
			continue
		}
		s.total++
		lastClosed = max(lastClosed, b.ClosedAt) // RFC 3339 sorts as text
		if b.Status != "closed" {
			s.open = append(s.open, b)
		}
	}
	h, ok := lastHandoff(s.comments)
	s.handoff = ok && h.CreatedAt > lastClosed
	return s, nil
}

// currentEpic is the epic in progress, else the first ready one.
func currentEpic(ctx context.Context) (bead, bool, error) {
	var epics []bead
	if err := bdJSON(ctx, &epics, "list", "-t", "epic", "--status", "in_progress"); err != nil {
		return bead{}, false, err
	}
	if len(epics) == 0 {
		if err := bdJSON(ctx, &epics, "ready", "-t", "epic"); err != nil {
			return bead{}, false, err
		}
	}
	if len(epics) == 0 {
		return bead{}, false, nil
	}
	return epics[0], true, nil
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

// bdJSON runs a bd command with --json and decodes its output into v.
func bdJSON(ctx context.Context, v any, args ...string) error {
	out, err := command(ctx, "bd", append(args, "--json")...)
	if err != nil {
		return err
	}
	if err := decode(out, v); err != nil {
		return fmt.Errorf("bd %s: %w", strings.Join(args, " "), err)
	}
	return nil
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
