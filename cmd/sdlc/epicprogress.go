package main

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// measureLine finds the North Star measure an epic's body names (R10, R19).
var measureLine = regexp.MustCompile(`(?m)^North Star measure:[ \t]*(.+)$`)

// epicMove is how an epic's measures moved from its start to now: a part
// for each reading its measure line names, and whether one moved its way.
type epicMove struct {
	parts []string
	moved bool
}

// moveOf is how the readings in now that e's measure line names moved since
// it started: each against the newest of earlier's readings of its name on
// or before the day e was created. A reading is named when its name, up to
// ":" or " (", is in the line, case aside; a limit is never named.
func moveOf(e *bead, now, earlier []ledgerReading) epicMove {
	var em epicMove
	m := measureLine.FindStringSubmatch(e.Description)
	if m == nil {
		return em
	}
	line := strings.ToLower(m[1])
	created, _ := time.Parse(time.RFC3339, e.CreatedAt)
	start := runDay(created)
	last := ""
	for _, r := range measuresOf(now) {
		if strings.HasPrefix(r.name, limitPrefix) {
			continue // a limit can stop work but never justifies it (R92)
		}
		base, _, _ := strings.Cut(r.name, ":")
		base, _, _ = strings.Cut(base, " (")
		if !strings.Contains(line, strings.ToLower(base)) {
			continue
		}
		// a name under the same measure as the one before drops that measure
		name := r.name
		group, rest, ok := strings.Cut(r.name, ": ")
		if ok && group == last {
			name = rest
		}
		if !ok {
			group = ""
		}
		last = group
		var then ledgerReading
		found := false
		for _, k := range earlier {
			if k.name == r.name && !k.run.After(start) && (!found || k.run.After(then.run)) {
				then, found = k, true
			}
		}
		a, okA := figure(then.value)
		b, okB := figure(r.value)
		switch {
		case !found || !okA:
			em.parts = append(em.parts, name+": no reading when it started")
		case !okB:
			em.parts = append(em.parts, name+": not read now")
		case !sameSet(then.value, r.value):
			em.parts = append(em.parts, name+": its questions changed since it started")
		default:
			way := "held"
			if by := against(r.direction, a, b); by < 0 {
				way, em.moved = "its way", true
			} else if by > 0 {
				way = "against its way"
			}
			em.parts = append(em.parts, fmt.Sprintf("%s %s to %s, %s", name, then.value, r.value, way))
		}
	}
	return em
}

// progressLines is a line for each epic of the repo at dir closed in the 7
// days before start, beside the measures its body names and how they moved
// since it started (moveOf), then how many of the PRs merged in those 7
// days went to an epic, open or closed, that moved none: work dk cannot
// name as progress. now is this run's readings; earlier the ledger's.
func progressLines(ctx context.Context, dir string, now, earlier []ledgerReading, start time.Time) []string {
	all, err := repoBeads(ctx, dir, true)
	if err != nil {
		return []string{"North Star: closed epics not read: " + err.Error() + "."}
	}
	var lines []string
	for i := range all {
		e := &all[i]
		closed, err := time.Parse(time.RFC3339, e.ClosedAt)
		if e.Type != typeEpic || e.Status != statusClosed || err != nil || start.Sub(closed) > 7*24*time.Hour {
			continue
		}
		em := moveOf(e, now, earlier)
		if len(em.parts) == 0 {
			lines = append(lines, "North Star: "+e.ID+" closed, names no measure health reads.")
			continue
		}
		lines = append(lines, "North Star: "+e.ID+" closed, named "+strings.Join(em.parts, "; ")+".")
	}
	out, err := commandIn(ctx, dir, "gh", "pr", "list", "--state", "merged", "--search", "merged:>="+start.AddDate(0, 0, -7).UTC().Format(time.DateOnly), "--limit", "1000", "--json", "number,body")
	var prs []pr
	if err == nil {
		err = json.Unmarshal([]byte(out), &prs)
	}
	if err != nil {
		return append(lines, "North Star: merged PRs not read, so their epics' progress is not counted: "+err.Error()+".")
	}
	byID, of := indexBeads(all), epicOf(all)
	// a PR counts when a bead it closes has an epic, or is one; churn when
	// one of those epics moved nothing
	churn, counted := 0, 0
	for ip := range prs {
		var epics []string
		for _, id := range closes(prs[ip].Body) {
			if p, ok := of[id]; ok {
				epics = append(epics, p)
			} else if byID[id].Type == typeEpic {
				epics = append(epics, id)
			}
		}
		if len(epics) == 0 {
			continue
		}
		counted++
		for _, p := range epics {
			if !moveOf(new(byID[p]), now, earlier).moved {
				churn++
				break
			}
		}
	}
	return append(lines, fmt.Sprintf("North Star: %d of %d PRs merged in the last 7 days went to epics that moved no measure.", churn, counted))
}
