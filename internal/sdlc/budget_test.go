package sdlc

import (
	"reflect"
	"testing"
)

// Budgets from assignment.md §13. Only dk changes them. dk dropped the
// production line budget on 2026-09-29; the session review replaces it.
const (
	maxWorkRules       = 10
	maxEscalationRules = 2
	maxFacts           = 5 // absolute ceiling 8 (§3)
)

func TestBudgets(t *testing.T) {
	over := func(what string, got, limit int) {
		t.Helper()
		if got > limit {
			t.Errorf("%s: %d, budget %d. Remove or combine something first (§13).", what, got, limit)
		}
	}
	over("work rules", len(workRules), maxWorkRules)
	over("escalation rules", len(escalationRules), maxEscalationRules)
	over("facts", reflect.TypeFor[Snapshot]().NumField(), maxFacts)
}
