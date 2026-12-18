package main

import (
	"fmt"
	"os"
	"slices"
	"testing"
	"time"
)

// A bead the time limit stopped twice is not built again by a sweep, and
// what it leaves names it for a session (sdlc-4w9t).
func TestPickBeadStoppedTwice(t *testing.T) {
	twice := bead{ID: "e.1", Title: "big", Status: "open", Labels: []string{stoppedTwice}}
	st := state{open: []bead{twice}, ready: []bead{twice}}
	_, ok, skipped := pickBead(st, []bead{twice}, nil, nil, nil)
	want := []item{{Kind: "bead", ID: "e.1", Title: "big", Outcome: "left", Why: "stopped twice; build it in a session"}}
	if ok || !slices.Equal(skipped, want) {
		t.Errorf("got %v %+v, want %+v", ok, skipped, want)
	}
}

// A sweep resumes a stalled bead before a ready one, but not one whose work
// merged: that bead is owed a close, which is not a builder's to judge
// (sdlc-e2rp).
func TestPickBeadMergedNotResumed(t *testing.T) {
	stalled := bead{ID: "s-1", Status: statusInProgress}
	merged := bead{ID: "s-2", Status: statusInProgress}
	ready := bead{ID: "s-3", Status: "open"}
	at := time.Now().AddDate(0, 0, -5)
	st := state{due: []owed{{at: at, past: true, b: merged, merged: &pr{Number: 12}}}}
	if got, ok, _ := pickBead(st, []bead{ready}, nil, nil, nil); !ok || got.ID != "s-3" {
		t.Errorf("only a merged bead due: got %q %v, want s-3", got.ID, ok)
	}
	st.due = append(st.due, owed{at: at.Add(time.Hour), past: true, b: stalled})
	if got, ok, _ := pickBead(st, []bead{ready}, nil, nil, nil); !ok || got.ID != "s-1" {
		t.Errorf("a merged and a stalled bead due: got %q %v, want s-1", got.ID, ok)
	}
	// a stalled bead under a deferred parent is parked with it (sdlc-algy)
	parent, child := bead{ID: "s-4", Status: statusDeferred}, bead{ID: "s-4.1", Parent: "s-4", Status: statusInProgress}
	st = state{due: []owed{{at: at, past: true, b: child}}}
	if got, ok, _ := pickBead(st, []bead{ready}, nil, nil, []bead{parent, child, ready}); !ok || got.ID != "s-3" {
		t.Errorf("a stalled bead under a deferred parent due: got %q %v, want s-3", got.ID, ok)
	}
}

// A sweep builds a ready bead with no epic once the epic's path is blocked,
// and when nothing is left it says why each open bead was passed over
// (sdlc-ta5).
func TestPickBeadStandalone(t *testing.T) {
	blocked := bead{ID: "e.1", Status: "open", Labels: []string{"needs-dk"}}
	alone := bead{ID: "s-1", Title: "alone", Status: "open"}
	inPR := bead{ID: "s-2", Title: "shipped", Status: "open"}
	away := bead{ID: "s-3", Title: "shipped there", Status: "open"}
	st := state{open: []bead{blocked}}
	prs := []pr{{Number: 7, Title: "s-2 shipped"}, {Number: 4, Title: "s-3 shipped", URL: "https://github.com/o/other/pull/4", Elsewhere: true}}
	got, ok, _ := pickBead(st, []bead{inPR, alone}, prs, nil, nil)
	if !ok || got.ID != "s-1" {
		t.Fatalf("got %q %v, want s-1", got.ID, ok)
	}
	// a PR in this repo is one awaitPRs can wait on; another repo's is not
	_, ok, skipped := pickBead(st, []bead{inPR, away, alone}, prs, map[string]bool{"s-1": true}, nil)
	want := []item{{Kind: "bead", ID: "e.1", Outcome: "left", Why: "waits on dk"}, {Kind: "bead", ID: "s-2", Title: "shipped", Outcome: "left", Why: "in PR #7", PR: 7}, {Kind: "bead", ID: "s-3", Title: "shipped there", Outcome: "left", Why: "in PR other#4"}}
	if ok || !slices.Equal(skipped, want) {
		t.Errorf("got %v %+v, want %+v", ok, skipped, want)
	}
	// a bead s-2 blocks waits on s-2's PR, unless it would not be built
	// once s-2 lands (sdlc-4ma3)
	after := bead{ID: "s-4", Title: "next", Status: "open", Deps: []dep{{On: "s-2", Type: "blocks"}}}
	later := bead{ID: "s-5", Title: "later", Status: statusDeferred, Deps: after.Deps}
	twice := bead{ID: "s-6", Status: "open", Labels: []string{stoppedTwice}, Deps: after.Deps}
	theirs := bead{ID: "s-7", Status: statusInProgress, Assignee: "other-session", Deps: after.Deps}
	// a second blocker, open and in no PR, holds it past s-2's PR
	open2 := bead{ID: "s-8", Status: "open"}
	both := bead{ID: "s-9", Status: "open", Deps: []dep{{On: "s-2", Type: "blocks"}, {On: "s-8", Type: "blocks"}}}
	// nor one under a deferred parent, which stays parked (sdlc-algy)
	parked, under := bead{ID: "s-10", Status: statusDeferred}, bead{ID: "s-10.1", Parent: "s-10", Status: "open", Deps: after.Deps}
	all := []bead{inPR, after, later, twice, theirs, open2, both, parked, under}
	got2 := waitOnPRs(all, prs, nil, nil, indexBeads(all), "sweep-me")
	want = []item{{Kind: "bead", ID: "s-4", Title: "next", Outcome: "left", Why: "waits on s-2 in PR #7", PR: 7}}
	if !slices.Equal(got2, want) {
		t.Errorf("waitOnPRs got %+v, want %+v", got2, want)
	}
}

// A bead another sweep or session has claimed is passed over, by the
// banner and the sweep both; one this actor holds is taken up again
// (sdlc-i5kk.1).
func TestPickBeadHeld(t *testing.T) {
	held, mine, ready := bead{ID: "e.1", Status: "in_progress", Assignee: "sweep-1"}, bead{ID: "e.2", Status: "in_progress", Assignee: "sweep-2"}, bead{ID: "e.3", Status: "open"}
	st := state{open: []bead{held, ready}, ready: []bead{ready}, me: "sweep-2"}
	if got, _ := st.toBuild(nil); got.ID != "e.3" {
		t.Errorf("toBuild got %q, want e.3", got.ID)
	}
	if got, ok, _ := pickBead(st, []bead{held}, nil, map[string]bool{"e.3": true}, nil); ok {
		t.Errorf("pickBead got %q, want none", got.ID)
	}
	st.open = []bead{held, mine}
	if got, _ := st.toBuild(nil); got.ID != "e.2" {
		t.Errorf("toBuild got %q, want e.2", got.ID)
	}
	gone := bead{ID: "e.4", Status: "in_progress", Assignee: "sweep-999999"} // past macOS's and Linux's default pid_max
	if got, _ := (state{open: []bead{held, gone}, me: "sweep-2"}).toBuild(nil); got.ID != "e.4" {
		t.Errorf("toBuild got %q, want e.4, an ended sweep's", got.ID)
	}
	// nor one under a deferred bead, however far above (sdlc-algy)
	top, mid, low := bead{ID: "e.5", Status: statusDeferred}, bead{ID: "e.5.1", Parent: "e.5", Status: "open"}, bead{ID: "e.5.1.1", Parent: "e.5.1", Status: "open"}
	if got, ok := (state{all: []bead{top, mid, low}, ready: []bead{low}}).toBuild(nil); ok {
		t.Errorf("toBuild got %q, want none: its ancestor is deferred", got.ID)
	}
	if got := (state{epic: bead{Description: "x"}, total: 1, open: []bead{held}, me: "sweep-2"}).next(); got.do != "wait for e.1: " {
		t.Errorf("next got %q, want to wait for e.1", got.do)
	}
}

// An epic whose beads have all closed is checked once a sweep, after the
// beads to build; one with an open bead is still passed over (sdlc-2o8).
func TestPickBeadEpic(t *testing.T) {
	e, alone := bead{ID: "e", Title: "goal", Type: "epic", Status: "open"}, bead{ID: "s-1", Status: "open"}
	all := []bead{e, {ID: "e.1", Parent: "e", Status: "closed"}, {ID: "f", Type: "epic"}, {ID: "f.1", Parent: "f", Status: "closed"}, {ID: "f.2", Parent: "f", Status: "open"},
		{ID: "g", Type: "epic"}, {ID: "g.1", Parent: "g", Status: "closed"}, {ID: "g.1.1", Parent: "g.1", Status: "open"}}
	done := beadsClosed(all)
	if !done["e"] || done["f"] || done["g"] || done["s-1"] {
		t.Fatalf("beads closed: got %v, want e alone", done)
	}
	if got, ok, _ := pickBead(state{}, []bead{e, alone}, nil, nil, all); !ok || got.ID != "s-1" {
		t.Errorf("got %q, want the bead to build before the epic", got.ID)
	}
	if got, ok, _ := pickBead(state{}, []bead{e, alone}, nil, map[string]bool{"s-1": true}, all); !ok || got.ID != "e" {
		t.Errorf("got %q, want epic e checked", got.ID)
	}
	if got, ok, _ := pickBead(state{epic: e}, nil, nil, nil, all); !ok || got.ID != "e" {
		t.Errorf("got %q, want the current epic checked", got.ID)
	}
	_, ok, skipped := pickBead(state{}, []bead{e}, nil, map[string]bool{"e": true}, all)
	if ok || len(skipped) != 0 {
		t.Errorf("an epic checked this sweep was offered again: %v %+v", ok, skipped)
	}
	_, ok, skipped = pickBead(state{}, []bead{{ID: "f", Title: "open", Type: "epic"}}, nil, nil, all)
	if want := []item{{Kind: "bead", ID: "f", Title: "open", Outcome: "left", Why: "nothing to build: f.2 blocked"}}; ok || !slices.Equal(skipped, want) {
		t.Errorf("an epic with an open bead: got %v %+v", ok, skipped)
	}
}

// An epic left unbuilt names each open bead under it and what holds it,
// a deferred one's date and a claimed one's holder and lease (sdlc-hd0e).
func TestPickBeadEpicHeldBy(t *testing.T) {
	me := fmt.Sprintf("sweep-%d", os.Getpid()) // a live sweep's claim
	expired := time.Now().Add(-15*time.Hour - time.Minute).UTC().Format(time.RFC3339)
	for _, c := range []struct {
		child bead
		why   string
		tried map[string]bool
		me    string
	}{
		{bead{ID: "q.14", Parent: "q", Status: "deferred", DeferUntil: "2026-11-30T12:00:00"}, "nothing to build: q.14 deferred to 2026-11-30", nil, ""},
		{bead{ID: "q.11", Parent: "q", Status: "in_progress", Assignee: me, LeaseUntil: expired}, "nothing to build: q.11 claimed by " + me + " (lease expired 15h ago)", nil, ""},
		{bead{ID: "q.1", Parent: "q", Status: "open"}, "nothing to build: q.1 tried this sweep, not built", map[string]bool{"q.1": true}, ""},
		{bead{ID: "q.2", Parent: "q", Status: "in_progress", Assignee: "dk"}, "nothing to build: q.2 claimed by dk", map[string]bool{"q.2": true}, ""},
		{bead{ID: "q.3", Parent: "q", Status: "in_progress", Assignee: me}, "nothing to build: q.3 tried this sweep, not built", map[string]bool{"q.3": true}, me},
	} {
		e := bead{ID: "q", Title: "goal", Type: "epic", Status: "open"}
		_, ok, skipped := pickBead(state{me: c.me}, []bead{e}, nil, c.tried, []bead{e, c.child})
		want := []item{{Kind: "bead", ID: "q", Title: "goal", Outcome: "left", Why: c.why}}
		if ok || !slices.Equal(skipped, want) {
			t.Errorf("got %v %+v, want %+v", ok, skipped, want)
		}
	}
	// A child of a deferred bead names it and its date, not a bare
	// "blocked" (sdlc-algy).
	e := bead{ID: "q", Title: "goal", Type: "epic", Status: "open"}
	p, c := bead{ID: "q.4", Parent: "q", Status: "deferred", DeferUntil: "2026-11-30T12:00:00"}, bead{ID: "q.4.1", Parent: "q.4", Status: "open"}
	_, ok, skipped := pickBead(state{}, []bead{e, c}, nil, nil, []bead{e, p, c})
	want := []item{{Kind: "bead", ID: "q", Title: "goal", Outcome: "left", Why: "nothing to build: q.4 deferred to 2026-11-30; q.4.1 its parent q.4 is deferred to 2026-11-30"}, {Kind: "bead", ID: "q.4.1", Outcome: "left", Why: "its parent q.4 is deferred to 2026-11-30"}}
	if ok || !slices.Equal(skipped, want) {
		t.Errorf("got %v %+v, want %+v", ok, skipped, want)
	}
	// A ready child that waits only on its sibling's PR names that sibling.
	q1, q2 := bead{ID: "q.1", Parent: "q", Status: "open"}, bead{ID: "q.2", Parent: "q", Status: "open"}
	_, ok, skipped = pickBead(state{}, []bead{e}, []pr{{Number: 9, Title: "q.1 done"}}, nil, []bead{e, q1, q2})
	want = []item{{Kind: "bead", ID: "q", Title: "goal", Outcome: "left", Why: "nothing to build: q.1 in PR #9; q.2 waits on q.1"}}
	if ok || !slices.Equal(skipped, want) {
		t.Errorf("got %v %+v, want %+v", ok, skipped, want)
	}
}

// A sweep builds one bead per epic at a time: while a bead of an epic is
// in progress or in an open PR, its other ready beads wait, and a ready
// bead from another epic is built (sdlc-i5kk.2). A bead this sweep is still
// building holds its epic though its builder already gave it back, open
// (sdlc-4nv3).
func TestPickBeadOnePerEpic(t *testing.T) {
	e1, e2, f1 := bead{ID: "e.1", Parent: "e", Status: "open"}, bead{ID: "e.2", Parent: "e", Status: "open"}, bead{ID: "f.1", Parent: "f", Status: "open"}
	for _, c := range []struct {
		busy     bead
		prs      []pr
		why      string
		pr       int // the PR awaitPRs waits on, in this repo alone
		building map[string]bool
	}{
		{bead{ID: "e.3", Parent: "e", Status: "in_progress"}, nil, "its epic has e.3 in progress", 0, nil},
		{bead{ID: "e.3", Parent: "e", Status: "open"}, []pr{{Number: 9, Title: "e.3 done"}}, "its epic has e.3 in PR #9", 9, nil},
		{bead{ID: "e.3", Parent: "e", Status: "open"}, []pr{{Number: 9, Title: "e.3 done", URL: "https://github.com/o/other/pull/9", Elsewhere: true}}, "its epic has e.3 in PR other#9", 0, nil},
		{bead{ID: "e.4.1", Parent: "e.4", Status: "in_progress"}, nil, "its epic has e.4.1 in progress", 0, nil},
		{bead{ID: "e.3", Parent: "e", Status: "open"}, nil, "its epic has e.3 being built", 0, map[string]bool{"e.3": true}},
	} {
		all := []bead{{ID: "e", Type: "epic"}, {ID: "f", Type: "epic"}, {ID: "e.4", Parent: "e", Status: "open"}, e1, e2, c.busy, f1}
		if got, ok, _ := pickBead(state{building: c.building}, []bead{e1, e2, f1}, c.prs, nil, all); !ok || got.ID != "f.1" {
			t.Errorf("%s: got %q %v, want f.1", c.why, got.ID, ok)
		}
		if got, ok, _ := pickBead(state{open: []bead{e1, e2}, ready: []bead{e1, e2}, building: c.building}, []bead{e1, e2, f1}, c.prs, nil, all); !ok || got.ID != "f.1" {
			t.Errorf("%s, from the epic's state: got %q %v, want f.1", c.why, got.ID, ok)
		}
		_, ok, skipped := pickBead(state{building: c.building}, []bead{e1, e2, f1}, c.prs, map[string]bool{"f.1": true}, all)
		want := []item{{Kind: "bead", ID: "e.1", Outcome: "left", Why: c.why, PR: c.pr}, {Kind: "bead", ID: "e.2", Outcome: "left", Why: c.why, PR: c.pr}}
		if ok || !slices.Equal(skipped, want) {
			t.Errorf("got %v %+v, want %+v", ok, skipped, want)
		}
	}
	// A bead whose build failed this sweep, or whose sweep has ended, holds
	// its epic no more.
	for _, c := range []struct {
		busy  bead
		tried map[string]bool
	}{
		{bead{ID: "e.3", Parent: "e", Status: "in_progress"}, map[string]bool{"e.3": true}},
		{bead{ID: "e.3", Parent: "e", Status: "in_progress", Assignee: "sweep-99999999"}, nil},
	} {
		all := []bead{{ID: "e", Type: "epic"}, e1, c.busy}
		if got, ok, _ := pickBead(state{}, []bead{e1}, nil, c.tried, all); !ok || got.ID != "e.1" {
			t.Errorf("%+v tried %v: got %q %v, want e.1", c.busy, c.tried, got.ID, ok)
		}
	}
	// Nor does a bead in progress under a deferred parent, which the sweep
	// has parked (sdlc-algy).
	parked := []bead{{ID: "e", Type: "epic"}, {ID: "e.9", Parent: "e", Status: statusDeferred}, {ID: "e.9.1", Parent: "e.9", Status: "in_progress"}, e1}
	if got, ok, _ := pickBead(state{}, []bead{e1}, nil, nil, parked); !ok || got.ID != "e.1" {
		t.Errorf("a parked bead in progress: got %q %v, want e.1", got.ID, ok)
	}
	// A gap the epic's checker filed after bd list was read, so bd ready
	// alone shows it, is held by the epic being checked.
	gap := bead{ID: "e.5", Parent: "e", Status: "open"}
	all := []bead{{ID: "e", Type: "epic"}}
	if got, ok, _ := pickBead(state{building: map[string]bool{"e": true}}, []bead{gap}, nil, map[string]bool{"e": true}, all); ok {
		t.Errorf("e being checked, its gap in bd ready alone: got %q, want none", got.ID)
	}
}

// A bead a dead sweep left in progress, under an epic the sweep is not on,
// is built: bd ready leaves it out (sdlc-u2y1). A live sweep's is not.
func TestPickBeadDeadSweepElsewhere(t *testing.T) {
	dead := bead{ID: "f.1", Parent: "f", Status: "in_progress", Assignee: "sweep-999999"}
	all := []bead{{ID: "f", Type: "epic", Status: "open"}, dead}
	if got, ok, _ := pickBead(state{}, nil, nil, nil, all); !ok || got.ID != "f.1" {
		t.Errorf("got %q %v, want f.1, an ended sweep's", got.ID, ok)
	}
	live := dead
	live.Assignee = fmt.Sprintf("sweep-%d", os.Getpid())
	if got, ok, _ := pickBead(state{}, nil, nil, nil, []bead{all[0], live}); ok {
		t.Errorf("got %q, want a live sweep's bead left alone", got.ID)
	}
}

// A dead sweep's hold is let go whether it left the bead in progress or
// open with its name still on it (sdlc-u2y1); a live one's, or no one's, is not.
func TestDeadHold(t *testing.T) {
	dead, live := "sweep-999999", fmt.Sprintf("sweep-%d", os.Getpid())
	for _, c := range []struct {
		b    bead
		want bool
	}{
		{bead{Status: "in_progress", Assignee: dead}, true},
		{bead{Status: "open", Assignee: dead}, true},
		{bead{Status: "deferred", Assignee: dead}, false},
		{bead{Status: "open", Assignee: live}, false},
		{bead{Status: "open"}, false},
	} {
		if got := deadHold(c.b); got != c.want {
			t.Errorf("deadHold(%+v) = %v, want %v", c.b, got, c.want)
		}
	}
}
