// Command sdlc is the sdloop engine: it reads where the current epic stands
// and proposes the next step toward done (assignment.md).
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/alecthomas/kong"
)

// CLI is the command tree. Bare `sdlc` prints where the epic stands, as
// plain text for the agent; --banner renders it for dk.
type CLI struct {
	Banner bool   `help:"Render the banner for dk."`
	Vault  string `help:"The vault holding the North Star." env:"SDLOOP_VAULT" default:"~/nugbases/dk" type:"path"`
}

func main() {
	var cli CLI
	kong.Parse(&cli, kong.Description("Where does the work stand, and what is the next step toward done?"))
	if err := run(context.Background(), cli, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "sdlc:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, cli CLI, out io.Writer) error {
	v, found, err := gather(ctx)
	if err != nil {
		return err
	}
	if !found {
		return write(out, "no epic in progress or ready\nnext: open an epic and start it with bd update <epic> --status in_progress\n")
	}
	if !cli.Banner {
		return write(out, text(v))
	}
	root, err := command(ctx, "git", "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	return write(out, banner(v, northStar(cli.Vault, root), terminalStyle()))
}

// view is everything the engine read about the current epic.
type view struct {
	Epic       bead
	A          assessment
	Handoff    comment
	HasHandoff bool
}

// gather reads the current epic from bd: its stage, its open and ready
// pieces, and its newest handoff.
func gather(ctx context.Context) (view, bool, error) {
	var v view
	epic, found, err := currentEpic(ctx)
	if err != nil || !found {
		return v, found, err
	}
	stage, err := command(ctx, "bd", "state", epic.ID, "stage")
	if err != nil {
		stage = "" // no stage set yet; next says so
	}
	var children, ready []bead
	var comments []comment
	if err := bdJSON(ctx, &children, "list", "--parent", epic.ID, "--status", "open,in_progress"); err != nil {
		return v, false, err
	}
	if err := bdJSON(ctx, &ready, "ready", "--parent", epic.ID); err != nil {
		return v, false, err
	}
	if err := bdJSON(ctx, &comments, "comments", epic.ID); err != nil {
		return v, false, err
	}
	v.Epic = epic
	v.A = assess(stage, children, ready)
	v.Handoff, v.HasHandoff = lastHandoff(comments)
	return v, true, nil
}

// text is the plain report for the agent.
func text(v view) string {
	var b strings.Builder
	fmt.Fprintf(&b, "epic %s: %s\nstage: %s\npieces: %d settled, %d open\n", v.Epic.ID, v.Epic.Title, v.A.Stage, len(v.A.Settled), len(v.A.Open))
	for _, q := range v.A.Open {
		fmt.Fprintf(&b, "open: %s: %s (needs dk)\n", q.ID, q.Title)
	}
	if v.HasHandoff {
		fmt.Fprintf(&b, "last %s (%s)\n", v.Handoff.Text, v.Handoff.CreatedAt[:min(10, len(v.Handoff.CreatedAt))])
	}
	fmt.Fprintf(&b, "next: %s\n", v.A.Next)
	return b.String()
}

// terminalStyle follows NO_COLOR and FORCE_COLOR (css:cli): color on a
// terminal or when forced, bold only under NO_COLOR, plain when piped.
func terminalStyle() style {
	fi, err := os.Stdout.Stat()
	tty := err == nil && fi.Mode()&os.ModeCharDevice != 0
	force := os.Getenv("FORCE_COLOR") != "" && os.Getenv("FORCE_COLOR") != "0"
	switch {
	case os.Getenv("NO_COLOR") != "" && tty:
		return bold
	case os.Getenv("NO_COLOR") != "":
		return plain
	case tty || force:
		return color
	}
	return plain
}

func write(out io.Writer, s string) error {
	if _, err := io.WriteString(out, s); err != nil {
		return fmt.Errorf("write: %w", err)
	}
	return nil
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

// bdJSON runs a bd command with --json and decodes its output into v.
func bdJSON(ctx context.Context, v any, args ...string) error {
	out, err := command(ctx, "bd", append(args, "--json")...)
	if err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(out), v); err != nil {
		return fmt.Errorf("bd %s: %w", strings.Join(args, " "), err)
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
