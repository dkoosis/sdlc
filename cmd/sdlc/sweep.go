package main

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Sweep works while dk is away: it gives each open PR the step merge and
// the banner give it, then builds the beads the banner would name, one at a
// time, and says what it did, one line each (epic sdlc-4w6; dk, 2026-10-03,
// nug 6428044cb5c6).
type Sweep struct {
	Beads int `default:"3" help:"The most beads to build in one sweep."`
}

func (s Sweep) run(ctx context.Context, out io.Writer) error {
	if dirty, err := command(ctx, "git", "status", "--porcelain"); err != nil || dirty != "" {
		return fmt.Errorf("the checkout has uncommitted changes or is not a git repo: a sweep starts clean")
	}
	if err := sweepPRs(ctx, out); err != nil {
		return err
	}
	return s.build(ctx, out)
}

// sweepPRs gives each open PR, oldest first, drafts skipped, its step.
func sweepPRs(ctx context.Context, out io.Writer) error {
	var open []pr
	raw, err := command(ctx, "gh", "pr", "list", "--state", "open", "--json", "number,isDraft")
	if err == nil {
		err = decode(raw, &open)
	}
	if err != nil {
		return err
	}
	slices.SortFunc(open, func(a, b pr) int { return a.Number - b.Number })
	bench := benched(time.Now())
	for _, o := range open {
		if o.Draft {
			continue
		}
		if err := write(out, sweepPR(ctx, strconv.Itoa(o.Number), bench)+"\n"); err != nil {
			return err
		}
	}
	return nil
}

// build runs the builder on the bead to build next, one at a time, up to
// s.Beads, back on main between beads. It stops at the first bead whose
// builder leaves the checkout dirty.
func (s Sweep) build(ctx context.Context, out io.Writer) error {
	tried := map[string]bool{}
	for range s.Beads {
		b, ok, err := sweepBead(ctx, tried)
		if err != nil || !ok {
			return write(out, "no bead left to build\n")
		}
		tried[b.ID] = true
		line := b.ID + " " + b.Title + ": " + runBuilder(ctx, b)
		if dirty, _ := command(ctx, "git", "status", "--porcelain"); dirty != "" {
			return write(out, line+"; stopped: the builder left uncommitted changes\n")
		}
		if _, err := command(ctx, "git", "switch", "-q", "main"); err != nil {
			return write(out, line+"; stopped: "+err.Error()+"\n")
		}
		if err := write(out, line+"\n"); err != nil {
			return err
		}
	}
	return nil
}

// sweepBead is the bead the banner would build next, leaving out those
// tried this sweep and those already in an open PR.
func sweepBead(ctx context.Context, tried map[string]bool) (bead, bool, error) {
	epic, found, err := currentEpic(ctx)
	if err != nil || !found {
		return bead{}, false, err
	}
	st, err := epicState(ctx, epic)
	if err != nil {
		return bead{}, false, err
	}
	prs, note := openPRs(ctx)
	if note != "" {
		return bead{}, false, fmt.Errorf("%s", note)
	}
	skip := maps.Clone(tried)
	for _, b := range st.open {
		if prFor(prs, b.ID) != nil {
			skip[b.ID] = true
		}
	}
	b, ok := st.toBuild(skip)
	return b, ok, nil
}

// builder is the headless session that builds one bead, given its prompt
// on stdin.
var builder = []string{"claude", "-p", "--permission-mode", "bypassPermissions"}

// buildPrompt is what a builder is told: one bead, through to its PR, with
// no one to ask.
func buildPrompt(b bead) string {
	return "Build bead " + b.ID + " (" + b.Title + ") through to its PR. No one is watching, so ask no questions.\n" +
		"1. Read it: bd show " + b.ID + ". Claim it: bd update " + b.ID + " --claim.\n" +
		"2. From origin/main, make a branch named " + b.ID + "-<a few words>.\n" +
		"3. Write the tests its acceptance criteria name, then the code, until make check passes.\n" +
		"4. Commit with /sdlc:commit, write the body with /sdlc:pr, and open the PR: bin/sdlc ship --closes " + b.ID + ". Do not merge it.\n" +
		"5. If it cannot be built without a decision from dk, build nothing; add a comment saying what is needed: bd comments add " + b.ID + " \"…\".\n" +
		"Leave no uncommitted changes."
}

// runBuilder runs the builder on b and says what came of it. Its output
// goes to a log under the state directory.
func runBuilder(ctx context.Context, b bead) string {
	log := filepath.Join(filepath.Dir(benchFile()), "sweep", b.ID+".log")
	if err := os.MkdirAll(filepath.Dir(log), 0o755); err != nil {
		return "not built: " + err.Error()
	}
	f, err := os.Create(log)
	if err != nil {
		return "not built: " + err.Error()
	}
	defer func() { _ = f.Close() }()
	cmd := exec.CommandContext(ctx, builder[0], builder[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(buildPrompt(b)), f, f
	if err := cmd.Run(); err != nil {
		return "the builder failed (" + err.Error() + "), see " + log
	}
	prs, _ := openPRs(ctx)
	if p := prFor(prs, b.ID); p != nil {
		return fmt.Sprintf("shipped as #%d", p.Number)
	}
	return "no PR opened, see " + log
}

// sweepPR takes PR n's step and says what it did.
func sweepPR(ctx context.Context, n string, bench map[string]bool) string {
	p, threads, err := readPR(ctx, n)
	if err != nil {
		return "#" + n + ": not read: " + err.Error()
	}
	head := fmt.Sprintf("#%d %s: ", p.Number, p.Title)
	do, b, why := sweepStep(p, threads, bench)
	switch do {
	case "merge":
		if _, err := land(ctx, p); err != nil {
			return head + "not merged: " + err.Error()
		}
		return head + "merged"
	case "ask":
		if _, err := command(ctx, "gh", "pr", "comment", n, "--body", b.ask); err != nil {
			return head + "not asked: " + err.Error()
		}
		return head + "asked " + b.name + ": " + p.weight()
	case "wait":
		return head + "waiting: " + why
	}
	return head + "left for dk: " + why
}

// sweepStep is what a sweep does with p: merge it, ask the bot b the
// routing table names, wait for CI or that bot, or leave it for dk.
func sweepStep(p pr, threads []thread, benched map[string]bool) (do string, b bot, why string) {
	why = refusal(p, threads, benched)
	if why == "" {
		return "merge", bot{}, ""
	}
	b, asked, ok := awaits(p, benched)
	switch {
	case p.ci() == "running":
		return "wait", bot{}, why
	case p.ci() != "green", p.ReviewDecision == "CHANGES_REQUESTED", !ok:
		return "dk", bot{}, why
	case !asked:
		return "ask", b, why
	}
	return "wait", b, why
}
