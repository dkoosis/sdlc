package main

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strconv"
	"time"
)

// Sweep works while dk is away: it gives each open PR the step merge and
// the banner give it, and says what it did, one line each (epic sdlc-4w6;
// dk, 2026-10-03, nug 6428044cb5c6).
type Sweep struct{}

func (Sweep) run(ctx context.Context, out io.Writer) error {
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
