package main

import (
	"context"
	"strings"
	"testing"

	"github.com/alecthomas/kong"
)

// A --despite's why keeps its commas: Kong does not split it into two
// findings (sdlc-3m1).
func TestShipDespiteKeepsCommas(t *testing.T) {
	var cli CLI
	k, err := kong.New(&cli)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := k.Parse([]string{"ship", "--closes", "x-1", "--title", "fix: t", "--despite", "a: b, c"}); err != nil {
		t.Fatal(err)
	}
	if got := cli.Ship.Despite; len(got) != 1 || got[0] != "a: b, c" {
		t.Errorf("got %q, want [\"a: b, c\"]", got)
	}
}

// The PR reads without its bead: the body holds each of the bead's
// acceptance clauses word for word, in any shape, and names the beads under
// Closes, where merge reads them (R15, R25).
func TestPRBody(t *testing.T) {
	b := bead{ID: "x-1", Acceptance: "ship refuses a bad title.\n- ship pushes the branch.\n"}
	body := "Ship checks titles.\n\nMeets R25.\n\n- [x] ship refuses a bad title. `TestTitleFault`\n- [ ] ship pushes the branch.\n"
	got, err := prBody(body, []bead{b, {ID: "x-2"}})
	if want := body + "\nCloses: x-1\nCloses: x-2\n"; err != nil || got != want || strings.Join(closes(got), " ") != "x-1 x-2" {
		t.Errorf("got %q, %v; want %q", got, err, want)
	}
	_, err = prBody("Ship checks titles.\n\n- [x] ship refuses a bad title.\n", []bead{b})
	if err == nil || !strings.Contains(err.Error(), "x-1") || !strings.Contains(err.Error(), "ship pushes the branch.") {
		t.Errorf("a missing clause: got %v, want a refusal naming the bead and the clause", err)
	}
	if got, err := prBody("What changed.\n", nil); err != nil || got != "What changed.\n" {
		t.Errorf("no bead closed: got %q, %v; want the body, unrefused", got, err)
	}
}

// A PR rated none gets no Claude review: the line says so, with no claude
// call (the model would be ""), no worktree and nothing posted.
func TestClaudeReviewRatedNone(t *testing.T) {
	p := pr{Number: 24, Rating: "none: it changes no code"}
	for name, f := range map[string]func(context.Context, pr) (string, float64){
		"the sweep and review --pr": claudeReviewAt,
		"ship":                      func(ctx context.Context, p pr) (string, float64) { return claudeReview(ctx, p, "") },
	} {
		t.Run(name, func(t *testing.T) {
			if got, cost := f(context.Background(), p); got != "#24 is rated none: no review\n" || cost != 0 {
				t.Errorf("got %q, %v", got, cost)
			}
		})
	}
}
