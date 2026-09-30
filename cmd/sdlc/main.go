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
	"slices"
	"strconv"
	"strings"

	"github.com/alecthomas/kong"
)

// CLI is the command tree. Bare `sdlc` prints where the epic stands, as
// plain text for the agent; --banner renders it for dk; --hook prints both
// as a SessionStart hook's JSON; --review names the review path for the
// change on this branch.
type CLI struct {
	Version kong.VersionFlag `help:"Print the version and exit."`
	Banner  bool             `help:"Render the banner for dk."`
	Review  bool             `help:"Name the review path for the change on this branch, and who reviews at what cost."`
	Summon  string           `help:"With --review: summon that path's reviewer to this PR (number or URL)." placeholder:"PR"`
	Hook    bool             `help:"Print SessionStart hook JSON: the banner for dk, the text for the agent."`
	Vault   string           `help:"The vault holding the North Star." env:"SDLOOP_VAULT" default:"~/nugbases/dk" type:"path"`
}

// version is stamped by the Makefile (-X main.version).
var version = "dev"

func main() {
	var cli CLI
	kong.Parse(&cli, kong.Description("Where does the work stand, and what is the next step toward done?"), kong.Vars{"version": version})
	if err := run(context.Background(), cli, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "sdlc:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, cli CLI, out io.Writer) error {
	if cli.Review {
		s, err := review(ctx, cli.Summon)
		if werr := write(out, s); werr != nil {
			return werr
		}
		return err
	}
	v, found, err := gather(ctx)
	if err != nil {
		return err
	}
	if !found {
		return write(out, "no epic in progress or ready\nnext: open an epic and start it with bd update <epic> --status in_progress\n")
	}
	root, err := command(ctx, "git", "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	star := northStar(cli.Vault, root)
	if !cli.Banner && !cli.Hook {
		return write(out, text(v, star))
	}
	if !cli.Banner {
		return writeHook(ctx, out, v, star)
	}
	return write(out, banner(v, star, bannerStyle(), termWidth(ctx)))
}

// writeHook prints the SessionStart hook output. The systemMessage reaches
// dk and renders SGR color; additionalContext reaches only the agent
// (css:cli surfaces.md). The banner starts on its own line, below Claude
// Code's "SessionStart says:" prefix.
func writeHook(ctx context.Context, out io.Writer, v view, star string) error {
	var h struct {
		SystemMessage string `json:"systemMessage"`
		Specific      struct {
			Event   string `json:"hookEventName"`
			Context string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	h.SystemMessage = "\n" + banner(v, star, bannerStyle(), termWidth(ctx))
	h.Specific.Event = "SessionStart"
	h.Specific.Context = text(v, star)
	b, err := json.Marshal(h)
	if err != nil {
		return fmt.Errorf("hook json: %w", err)
	}
	return write(out, string(b)+"\n")
}

// view is everything the engine read about the current epic.
type view struct {
	Epic       bead
	Closed     int // closed children
	Total      int // all children
	A          assessment
	Handoff    comment
	HasHandoff bool
}

// gather reads the current epic from bd: its stage, its children and the
// ready ones among them, and its newest handoff.
func gather(ctx context.Context) (view, bool, error) {
	var v view
	epic, found, err := currentEpic(ctx)
	if err != nil || !found {
		return v, found, err
	}
	stage, err := command(ctx, "bd", "state", epic.ID, "stage")
	if err != nil {
		return v, found, err
	}
	if stage == "(no stage state set)" {
		stage = "" // next says to set one
	}
	var children, ready []bead
	var comments []comment
	if err := bdJSON(ctx, &children, "list", "--parent", epic.ID, "--all"); err != nil {
		return v, false, err
	}
	// Stage moves are recorded as event beads; they are history, not pieces.
	children = slices.DeleteFunc(children, func(b bead) bool { return b.Type == "event" })
	v.Total = len(children)
	children = slices.DeleteFunc(children, func(b bead) bool { return b.Status == "closed" })
	v.Closed = v.Total - len(children)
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

// text is the plain report for the agent, led by the goal it serves.
func text(v view, star string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "north star: %s\n", star)
	fmt.Fprintf(&b, "epic %s: %s\nstage: %s\nbeads: %d of %d closed\n", v.Epic.ID, v.Epic.Title, v.A.Stage, v.Closed, v.Total)
	for _, q := range v.A.Open {
		fmt.Fprintf(&b, "open: %s: %s (needs dk)\n", q.ID, q.Title)
	}
	if v.HasHandoff {
		fmt.Fprintf(&b, "last %s (%s)\n", withoutNext(v.Handoff.Text), v.Handoff.CreatedAt[:min(10, len(v.Handoff.CreatedAt))])
	}
	fmt.Fprintf(&b, "next: %s\n", v.A.Next)
	return b.String()
}

// bannerStyle is color, or bold only under NO_COLOR. The banner is for dk,
// so it is styled even when captured by a hook or a ! command.
func bannerStyle() style {
	if os.Getenv("NO_COLOR") != "" {
		return bold
	}
	return color
}

// termWidth is the width the banner may fill: dk's terminal less Claude
// Code's indent, or 80 when there is no terminal to ask. A hook has no
// terminal of its own, so it asks the nearest ancestor's (Claude Code's).
func termWidth(ctx context.Context) int {
	tty := "/dev/tty"
	for pid := os.Getppid(); pid > 1; {
		if n, ok := ttyCols(ctx, tty); ok {
			return n - 6
		}
		out, err := command(ctx, "ps", "-o", "tty=,ppid=", "-p", strconv.Itoa(pid))
		name, parent, _ := strings.Cut(out, " ")
		if err != nil {
			break
		}
		tty = "/dev/" + name
		pid, _ = strconv.Atoi(strings.TrimSpace(parent))
	}
	return 80
}

// ttyCols asks the terminal at path how many columns it has.
func ttyCols(ctx context.Context, path string) (int, bool) {
	tty, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer tty.Close()
	cmd := exec.CommandContext(ctx, "stty", "size")
	cmd.Stdin = tty
	out, err := cmd.Output()
	if err != nil {
		return 0, false
	}
	_, cols, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
	n, err := strconv.Atoi(cols)
	return n, err == nil && n >= 40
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
