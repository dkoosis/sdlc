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

// CLI is the command tree. Bare `sdlc` prints where the epic stands.
type CLI struct{}

func main() {
	var cli CLI
	kong.Parse(&cli, kong.Description("Where does the work stand, and what is the next step toward done?"))
	if err := report(context.Background(), os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "sdlc:", err)
		os.Exit(1)
	}
}

// report prints the current epic, its stage, its pieces and the next step,
// as plain text for the agent.
func report(ctx context.Context, out io.Writer) error {
	epic, found, err := currentEpic(ctx)
	if err != nil {
		return err
	}
	if !found {
		return write(out, "no epic in progress or ready\nnext: open an epic and start it with bd update <epic> --status in_progress\n")
	}
	stage, err := bd(ctx, "state", epic.ID, "stage")
	if err != nil {
		stage = "" // no stage set yet; next says so
	}
	var children, ready []bead
	var comments []comment
	if err := bdJSON(ctx, &children, "list", "--parent", epic.ID, "--status", "open,in_progress"); err != nil {
		return err
	}
	if err := bdJSON(ctx, &ready, "ready", "--parent", epic.ID); err != nil {
		return err
	}
	if err := bdJSON(ctx, &comments, "comments", epic.ID); err != nil {
		return err
	}

	a := assess(stage, children, ready)
	var b strings.Builder
	fmt.Fprintf(&b, "epic %s: %s\nstage: %s\npieces: %d settled, %d open\n", epic.ID, epic.Title, a.Stage, len(a.Settled), len(a.Open))
	for _, q := range a.Open {
		fmt.Fprintf(&b, "open: %s: %s (needs dk)\n", q.ID, q.Title)
	}
	if h, ok := lastHandoff(comments); ok {
		fmt.Fprintf(&b, "last %s (%s)\n", h.Text, h.CreatedAt[:min(10, len(h.CreatedAt))])
	}
	fmt.Fprintf(&b, "next: %s\n", a.Next)
	return write(out, b.String())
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
	out, err := bd(ctx, append(args, "--json")...)
	if err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(out), v); err != nil {
		return fmt.Errorf("bd %s: %w", strings.Join(args, " "), err)
	}
	return nil
}

// bd runs a bd command and returns its trimmed output.
func bd(ctx context.Context, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "bd", args...).Output()
	if err != nil {
		return "", fmt.Errorf("bd %s: %w", strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(out)), nil
}
