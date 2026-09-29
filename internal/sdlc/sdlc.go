// Package sdlc is the completion-time controller: when the agent tries to
// stop, observe a few facts, derive a canonical snapshot, match it against a
// small table and return one action (assignment.md §1). There is no stored
// FSM state; the snapshot is the state.
package sdlc

import (
	"errors"
	"fmt"
	"strings"
)

// Snapshot is the canonical state. Each field is one fact (§3). A derived
// fact that routing reads is a field too, so the budget test counts it.
// Facts are added only when development cases force them (§8).
type Snapshot struct{}

// Decision is the output of `sdlc next`.
type Decision struct {
	Action string `json:"action"`
	Reason string `json:"reason"`
}

// ReadyForEvaluation is the terminal action: the controller sees no further
// local action. It does not mean the task is solved (§12).
const ReadyForEvaluation = "ready_for_evaluation"

// Rule is one guard → decision row. Every rule must be forced by a case (§8).
type Rule struct {
	Name  string
	Guard func(Snapshot) bool
	Decision
}

var (
	// escalationRules is Tier 1 (§6): checked first; at most two.
	escalationRules = []Rule{}
	// workRules is Tier 2 (§6): every valid snapshot matches exactly one (§7).
	workRules = []Rule{}
)

var (
	// ErrNoRule means a snapshot reached Tier 2 and matched no work rule.
	ErrNoRule = errors.New("no work rule matches snapshot")
	// ErrAmbiguous means a snapshot matched more than one work rule.
	ErrAmbiguous = errors.New("multiple work rules match snapshot")
)

// Route returns the rule that decides s: the first Tier 1 hit, else the one
// Tier 2 rule whose guard holds. Zero or several Tier 2 hits are errors, so
// rule order can never hide an overlap.
func Route(s Snapshot) (Rule, error) {
	for _, r := range escalationRules {
		if r.Guard(s) {
			return r, nil
		}
	}
	var hits []Rule
	for _, r := range workRules {
		if r.Guard(s) {
			hits = append(hits, r)
		}
	}
	switch len(hits) {
	case 1:
		return hits[0], nil
	case 0:
		return Rule{}, fmt.Errorf("%w: %+v", ErrNoRule, s)
	}
	names := make([]string, len(hits))
	for i, r := range hits {
		names[i] = r.Name
	}
	return Rule{}, fmt.Errorf("%w: %s", ErrAmbiguous, strings.Join(names, ", "))
}

// Observe derives the canonical snapshot for the checkout at dir.
func Observe(_ string) (Snapshot, error) {
	return Snapshot{}, nil
}
