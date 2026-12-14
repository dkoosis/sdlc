package main

import (
	"context"
	"fmt"
)

// LeadBench is the lead time measure's test bench (R80): the cost bench's
// rebuild of closed beads (R73), each in a scratch copy at its PR's parent,
// by a builder with the skills and hooks of the setup in the folder STATE
// names, else this one, with cases of its own. Its score is the hours every
// rebuild took, from its clone to its merged tests' end, over the beads
// whose merged PR's tests pass: the time a setup takes to carry a bead from
// its first commit to work that passes, lower being better.
type LeadBench struct {
	Add bool `help:"Rebuild the set from the newest closed beads of the repo it runs in, as cost-bench --add does: four open and four held back, by a hash of the bead's id; score nothing."`
}

var leadBench = rebuildBench{name: "lead", source: "cmd/sdlc/leadbench.go", digits: 4,
	value: func(r rebuilt) float64 { return r.took.Hours() },
	say:   func(v float64) string { return fmt.Sprintf("%.4f hours", v) }}

// sdlc lead-bench is one of the commands; its place orders --help.
var _ = addCommand(115, "lead-bench", "Score the builder setup in the folder STATE names, else this one, on the lead time test bench: rebuild four closed beads as cost-bench does and print the hours the rebuilds took over the beads whose merged PR's tests pass, lower being better; HELD=1 scores the held-back four, CASES_PATH=1 and HELD_PATH=1 print where they live, --add swaps in the newest beads that qualify.", func() cmd { return &LeadBench{} })

func (l LeadBench) do(ctx context.Context, e env) int {
	return leadBench.run(ctx, e.out, l.Add)
}
