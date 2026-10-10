// Command sdlc is the engine: it reads the current epic and names
// the next step toward closing it (SPEC.md).
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/alecthomas/kong"
)

// CLI is the command tree. Bare `sdlc` prints the report; --hook wraps it
// as SessionStart hook JSON, for dk and the agent alike; `sdlc wrap` is
// the end-of-session gate; `sdlc ship` opens a PR and
// `sdlc merge` merges one; `sdlc guard` is the PreToolUse hook.
type CLI struct {
	Report   struct{}         `cmd:"" default:"1" hidden:""`
	Wrap     Wrap             `cmd:"" help:"End the session: show what changed since the last handoff, then write the handoff."`
	Merge    Merge            `cmd:"" help:"Merge a PR that is green and answered."`
	Ship     Ship             `cmd:"" help:"Push the branch and open its PR from its bead; the PR's body is read from stdin."`
	Sweep    Sweep            `cmd:"" help:"Work while dk is away: merge each open PR that merge allows, ask the bot the routing table names, build the beads the banner would name, one at a time, and say what was done, one line each."`
	Guard    Guard            `cmd:"" hidden:"" help:"Refuse a tool call that would print a secrets file (PreToolUse hook)."`
	Version  kong.VersionFlag `help:"Print the version and exit."`
	Hook     bool             `help:"Print the report as SessionStart hook JSON."`
	Outcomes bool             `help:"Print, for the last 50 merged PRs, whether a fix touched their files within 14 days."`
	Vault    string           `help:"The vault; a session at its root opens on the threads page." env:"SDLC_VAULT" default:"~/nugbases/dk" type:"path"`
}

// version is stamped by the Makefile (-X main.version).
var version = "dev"

func main() {
	var cli CLI
	k := kong.Parse(&cli, kong.Description("What are we doing, and what is the next step? With no command, sdlc prints the report: the North Star, the current epic, the last handoff and the next step."), kong.Vars{"version": version})
	run := run
	switch k.Command() {
	case "wrap":
		run = func(ctx context.Context, cli CLI, out io.Writer) error { return cli.Wrap.run(ctx, out) }
	case "ship":
		run = func(ctx context.Context, cli CLI, out io.Writer) error { return cli.Ship.run(ctx, os.Stdin, out) }
	case "guard":
		run = func(ctx context.Context, cli CLI, out io.Writer) error { return cli.Guard.run(os.Stdin, out) }
	case "merge <pr>":
		run = func(ctx context.Context, cli CLI, out io.Writer) error { return cli.Merge.run(ctx, out) }
	case "sweep":
		run = func(ctx context.Context, cli CLI, out io.Writer) error { return cli.Sweep.run(ctx, out) }
	}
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
	if cli.Hook && (err != nil || !exists(filepath.Join(root, ".beads"))) {
		// the plugin runs in every session; where bd does not track the
		// work there is no report
		return nil
	}
	if err != nil {
		return err
	}
	var star link
	var page string
	if isVault(cli.Vault, root) {
		star, page = threads(cli.Vault)
	} else {
		star = northStar(ctx, root)
	}
	v, err := report(ctx, star)
	if err != nil {
		return err
	}
	s := banner(v, bannerStyle(), termWidth(ctx))
	if !cli.Hook {
		return write(out, s)
	}
	return writeHook(out, "\n"+s, banner(v, plain, 80)+page)
}

// isVault reports whether the checkout is the vault itself: a session
// opened there is a day's start, not a repo's.
func isVault(vault, root string) bool {
	a, err1 := os.Stat(vault)
	b, err2 := os.Stat(root)
	return err1 == nil && err2 == nil && os.SameFile(a, b)
}

// threads is the ★ line for a session at the vault root, and the threads
// page whole for the session's context, so the agent is oriented before
// dk asks. The ★ line, "daily brief", links to today's journal page. The
// page is areas/threads.md: every live thread, its state and next action;
// dk picks from it and writes the pick into today's journal.
func threads(vault string) (star link, page string) {
	src, err := os.ReadFile(filepath.Join(vault, "areas", "threads.md"))
	if err != nil {
		return link{text: "dk: the vault has no areas/threads.md"}, ""
	}
	day := obsidian(filepath.Join(vault, "journal", time.Now().Format("2006/2006-01-02")+".md"))
	return link{text: "dk: daily brief", url: day}, "\n--- areas/threads.md ---\n" + string(src)
}

// link is text the banner draws as a terminal hyperlink (OSC 8) to url,
// when it has one and the style allows escape codes.
type link struct{ text, url string }

// obsidian is the obsidian:// URL that opens the note at path, an absolute
// path: a file:// URL opens Zed, and a bare obsidian:// URL is not
// clickable, so the banner wraps it in OSC 8 (banner-exemplars, 2026-09-28).
func obsidian(path string) string {
	return "obsidian://open?path=" + strings.ReplaceAll(url.QueryEscape(path), "+", "%20")
}

// writeHook prints SessionStart hook JSON: shown is what dk sees, when
// there is anything to show, and agent is what goes into the session's
// context.
func writeHook(out io.Writer, shown, agent string) error {
	h := map[string]any{"hookSpecificOutput": map[string]string{"hookEventName": "SessionStart", "additionalContext": agent}}
	if shown != "" {
		h["systemMessage"] = shown
	}
	b, err := json.Marshal(h)
	if err != nil {
		return fmt.Errorf("hook json: %w", err)
	}
	return write(out, string(b)+"\n")
}

// view is what the banner shows: the North Star, the current epic (nil when
// none is open, and then the closed bead with the last handoff), the
// checkout, the open PRs, a note for each source that could not answer, and
// the next step.
type view struct {
	star  link
	epic  *epicView
	last  *epicView
	epics []epicView // the other open epics
	drift []bead     // open beads with no open epic
	work  work
	prs   []pr
	notes []string
	next  step
}

// epicView is what the banner shows of the current epic.
type epicView struct {
	id, title     string
	stage         string
	closed, total int
	brief         string // its brief's one line
	handoff       string
}

// report reads the current epic from bd and the open PRs from GitHub, at
// the same time: what the epic is for, how far it has come, what the last
// session left, and the next step. With no epic in progress, the newest
// handoff on a closed bead names the next step when it has a next: line.
func report(ctx context.Context, star link) (view, error) {
	gh := readGitHub(ctx)
	v := view{star: star}
	w, err := readWork(ctx)
	if err != nil {
		return v, err
	}
	v.work = w
	epic, found, err := currentEpic(ctx)
	if err != nil {
		return v, err
	}
	var s state
	var on bead
	var h comment
	if epic.Status != "in_progress" {
		if on, h, _, err = lastHandoffOnClosed(ctx); err != nil {
			return v, err
		}
	}
	if found {
		if s, err = epicState(ctx, epic); err != nil {
			return v, err
		}
	}
	g := <-gh
	v.prs = g.prs
	off := benched(time.Now())
	if !found {
		if h.Text != "" {
			v.last = &epicView{id: on.ID, title: on.Title, handoff: lastSession(h)}
		}
		v.next = step{stage: "discover", do: "dk names the next epic's goal; then open the epic, write the goal and start it with bd update <epic> --status in_progress", why: "no epic is open", skill: "epic"}
	} else {
		s.prs, s.prUnknown, s.benched = v.prs, g.note != "", off
		stage, _ := s.due()
		v.epic = &epicView{id: epic.ID, title: epic.Title, stage: stage, closed: s.total - len(s.open), total: s.total}
		if h, ok := lastHandoff(s.comments); ok {
			v.epic.handoff = lastSession(h)
		}
		v.next = s.next()
	}
	epics, drift, err := openWork(ctx)
	if err != nil {
		return v, err
	}
	briefs, cancel := context.WithTimeout(ctx, sourceWait) // one deadline for every brief
	defer cancel()
	for _, e := range epics {
		if v.epic != nil && e.ID == v.epic.id {
			v.epic.brief = briefLine(briefs, e.Description)
		} else {
			v.epics = append(v.epics, epicView{id: e.ID, title: e.Title, stage: stageLabel(e), brief: briefLine(briefs, e.Description)})
		}
	}
	v.drift = drift
	if n := handoffNext(h.Text); n != "" {
		v.next = step{stage: "build", do: n, why: "the last session's handoff, on " + on.ID + ", names it"}
	}
	if n, ok := prNext(v.prs, off); ok {
		v.next = n
	}
	if n, ok := mergedNext(g.merged, s.open); ok {
		v.next = n
	}
	prOpen := slices.ContainsFunc(v.prs, func(p pr) bool { return p.Branch == w.branch })
	if n, ok := workNext(w, prOpen); ok {
		v.next = n
	}
	for _, n := range []string{g.note, g.mergedNote} {
		if n != "" {
			v.notes = append(v.notes, n)
		}
	}
	return v, nil
}

// github is what the report reads from GitHub: the open PRs, the last
// merged ones, and a note when gh could not answer.
type github struct {
	prs, merged      []pr
	note, mergedNote string
}

// readGitHub reads GitHub in the background, while the report reads bd. A
// repo with no remote has no GitHub to read, and nothing to say about it.
func readGitHub(ctx context.Context) <-chan github {
	gh := make(chan github, 1)
	go func() {
		g := github{}
		if remotes, err := command(ctx, "git", "remote"); err == nil && strings.TrimSpace(remotes) == "" {
			gh <- g
			return
		}
		g.prs, g.note = openPRs(ctx)
		if g.note == "" {
			g.merged, g.mergedNote = mergedPRs(ctx)
		}
		gh <- g
	}()
	return gh
}

// northStar is the ★ headline of the repo's North Star, linked to its note
// in the vault: the nug of kind project/north-star whose project is the
// repo's name, found through mnemd (SPEC.md, R13). Without one, the line
// says so.
func northStar(ctx context.Context, root string) link {
	repo, missing := filepath.Base(root), link{text: "north star missing!"}
	raw, err := command(ctx, "mnemd", "--json", "recall", "--kind", "project/north-star", "--limit", "0")
	if err != nil {
		return missing
	}
	for line := range strings.Lines(raw) {
		var nug struct{ Path string }
		if decode(line, &nug) != nil {
			continue
		}
		src, err := os.ReadFile(nug.Path)
		if err != nil {
			continue
		}
		mine, star := false, ""
		for l := range strings.Lines(string(src)) {
			if v, ok := strings.CutPrefix(l, "project:"); ok {
				mine = strings.Trim(strings.TrimSpace(v), `'"`) == repo
			}
			if rest, ok := strings.CutPrefix(l, "★"); ok && star == "" {
				star = strings.Trim(strings.TrimSpace(rest), "*")
			}
		}
		if mine && star != "" {
			return link{text: star, url: obsidian(nug.Path)}
		}
	}
	return missing
}

func decode(raw string, v any) error {
	if err := json.Unmarshal([]byte(raw), v); err != nil {
		return fmt.Errorf("json: %w", err)
	}
	return nil
}

// command runs a program and returns its trimmed output. Once ctx ends, it
// waits at most a second for the program's children to let go of its output.
func command(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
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
