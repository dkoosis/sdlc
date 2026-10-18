package main

import (
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A sweep merges what merge allows, asks the bot the routing table names
// once, waits on CI or an asked bot, has a builder answer a bot's findings,
// and leaves the rest for dk, a PR dk reviews alone above all. Who reviews what is TestReviewer's.
func TestSweepStep(t *testing.T) {
	var (
		green = []check{{Status: "COMPLETED", Conclusion: "SUCCESS"}}
		code  = []file{{Path: "cmd/sdlc/next.go", Additions: 10}}
	)
	tests := []struct {
		name, want, bot string
		pr              pr
	}{
		{"green, no review due: merge", "merge", "", pr{Checks: green, Score: at(0.1), Files: code}},
		{"CI running: wait", "wait", "", pr{Score: at(0.1), Files: code}},
		{"CI failing: dk", "dk", "", pr{Checks: []check{{Conclusion: "FAILURE"}}, Score: at(0.1), Files: code}},
		{"a bot is due: ask it", "ask", "cubic", pr{Checks: green, Score: at(0.3), Files: code}},
		{"asked: wait for it", "wait", "cubic", pr{Checks: green, Score: at(0.3), Files: code, Comments: []say{by("dkoosis", cubic.ask)}}},
		{"dk reviews it: never merged", "dk", "", pr{Checks: green, Files: []file{{Path: "CLAUDE.md"}}}},
		{"high, the bot not asked: ask it", "ask", "cubic", pr{Checks: green, Score: at(0.5), Files: code}},
		{"high, the bot has reviewed: dk", "dk", "", pr{Checks: green, Score: at(0.5), Files: code, Reviews: []say{by(cubic.login, "")}}},
		{"high, the bot has reviewed, a finding with no reply: fix", "fix", "", pr{Checks: green, Score: at(0.5), Files: code, Reviews: []say{by(cubic.login, "")}}},
		{"high, the bot asked for changes: fix", "fix", "", pr{Checks: green, Score: at(0.5), Files: code, Reviews: []say{by(cubic.login, "")}, ReviewDecision: "CHANGES_REQUESTED"}},
		{"dk reviews it, a finding with no reply: never fixed", "dk", "", pr{Checks: green, Files: []file{{Path: "CLAUDE.md"}}}},
		{"changes requested, a bot due: fix, not ask", "fix", "", pr{Checks: green, Score: at(0.3), Files: code, ReviewDecision: "CHANGES_REQUESTED"}},
		{"a finding with no reply: fix", "fix", "", pr{Checks: green, Score: at(0.1), Files: code}},
		{"dk reviews it, changes requested: never fixed", "dk", "", pr{Checks: green, Files: []file{{Path: "CLAUDE.md"}}, ReviewDecision: "CHANGES_REQUESTED"}},
		{"CI failing, a finding with no reply: dk", "dk", "", pr{Checks: []check{{Conclusion: "FAILURE"}}, Score: at(0.1), Files: code}},
		{"conflicts with main, only the rating: dk, never wait", "dk", "", pr{Mergeable: "CONFLICTING", Checks: []check{{Context: ratingStatus, State: "SUCCESS"}}, Score: at(0.1), Files: code}},
		{"mergeability unknown, only the rating: wait", "wait", "", pr{Mergeable: "UNKNOWN", Checks: []check{{Context: ratingStatus, State: "SUCCESS"}}, Score: at(0.1), Files: code}},
		{"green, behind main: update", "update", "", pr{Checks: green, Score: at(0.1), Files: code, Behind: 1}},
		{"a check running 2h: dk", "dk", "", pr{Checks: []check{{Name: "check", Status: "IN_PROGRESS", StartedAt: time.Now().Add(-2 * time.Hour).UTC().Format(time.RFC3339)}}, Score: at(0.1), Files: code}},
		{"a check running 30m: wait", "wait", "", pr{Checks: []check{{Name: "check", Status: "IN_PROGRESS", StartedAt: time.Now().Add(-30 * time.Minute).UTC().Format(time.RFC3339)}}, Score: at(0.1), Files: code}},
		{"a check queued, no start: wait", "wait", "", pr{Checks: []check{{Name: "check", Status: "QUEUED", StartedAt: "0001-01-01T00:00:00Z"}}, Score: at(0.1), Files: code}},
	}
	finding := []thread{{Path: "cmd/x.go"}}
	finding[0].Comments.Nodes = []say{by("", "")}
	for _, tt := range tests {
		do, b, why := sweepStep(tt.pr, finding[:strings.Count(tt.name, "finding")], nil)
		if do != tt.want || b.name != tt.bot || do != "merge" && why == "" {
			t.Errorf("%s: got %s %q %q", tt.name, do, b.name, why)
		}
	}
	// A hung check is named, with how long it has run, on the banner too
	// (sdlc-sow.33).
	hung := pr{Number: 7, Title: "feat: x", Checks: []check{{Name: "check", Status: "IN_PROGRESS", StartedAt: time.Now().Add(-3 * time.Hour).UTC().Format(time.RFC3339)}}, Score: at(0.1), Files: code}
	if got, _ := prNext([]pr{hung}, nil); got.do != "see why CI hangs on #7: gh pr checks 7" || !strings.HasPrefix(got.why, "CI check check has run for 3h without finishing") {
		t.Errorf("hung CI on the banner: got %q", got)
	}
	// Of two hung checks, the oldest is named, whatever their order.
	ago := func(h time.Duration) string { return time.Now().Add(-h * time.Hour).UTC().Format(time.RFC3339) }
	two := pr{Checks: []check{{Name: "lint", Status: "IN_PROGRESS", StartedAt: ago(2)}, {Name: "test", Status: "IN_PROGRESS", StartedAt: ago(5)}}}
	if got := two.hung(time.Now()); got != "CI check test has run for 5h without finishing" {
		t.Errorf("two hung checks: got %q", got)
	}
	// Left for dk, a high PR says which bot has reviewed it.
	high := pr{Checks: green, Score: at(0.5), Files: code, Reviews: []say{by(cubic.login, "")}}
	if _, _, why := sweepStep(high, nil, nil); !strings.Contains(why, "cubic has reviewed it") {
		t.Errorf("high, reviewed: why %q does not name cubic", why)
	}
}

// A sweep skips a bead it tried or one in a PR; the order is TestNext's.
func TestToBuild(t *testing.T) {
	started, ready := bead{ID: "e.1", Status: "in_progress"}, bead{ID: "e.2", Status: "open"}
	s := state{open: []bead{started, ready}, ready: []bead{ready}}
	if got, _ := s.toBuild(map[string]bool{"e.1": true}); got.ID != "e.2" {
		t.Errorf("got %q, want e.2", got.ID)
	}
}

// A result with no cost gives the time alone, not $0.00, and costs 0.
func TestNarrateUnknownCost(t *testing.T) {
	if got, cost := narrate(strings.NewReader(`{"type":"result","duration_ms":61000,"total_cost_usd":null}`), io.Discard); got != " (1m1s)" || cost != 0 {
		t.Errorf("got %q %v", got, cost)
	}
}

// The builder is told the bead, and to take it through make check to a PR.
func TestBuildPrompt(t *testing.T) {
	for _, want := range []string{"bd show e.7", "--claim", "make check passes", "sdlc ship --closes e.7", "Do not merge"} {
		if !strings.Contains(buildPrompt(bead{ID: "e.7"}), want) {
			t.Errorf("the prompt lacks %q", want)
		}
	}
}

// A sweep builds a ready bead with no epic once the epic's path is blocked,
// and when nothing is left it says why each open bead was passed over
// (sdlc-ta5).
func TestPickBeadStandalone(t *testing.T) {
	blocked := bead{ID: "e.1", Status: "open", Labels: []string{"needs-dk"}}
	alone := bead{ID: "s-1", Title: "alone", Status: "open"}
	inPR := bead{ID: "s-2", Title: "shipped", Status: "open"}
	st := state{open: []bead{blocked}}
	prs := []pr{{Number: 7, Title: "s-2 shipped"}}
	got, ok, _ := pickBead(st, []bead{inPR, alone}, prs, nil)
	if !ok || got.ID != "s-1" {
		t.Fatalf("got %q %v, want s-1", got.ID, ok)
	}
	_, ok, skipped := pickBead(st, []bead{inPR, alone}, prs, map[string]bool{"s-1": true})
	want := []item{{Kind: "bead", ID: "e.1", Outcome: "left", Why: "waits on dk"}, {Kind: "bead", ID: "s-2", Title: "shipped", Outcome: "left", Why: "in PR #7"}}
	if ok || !slices.Equal(skipped, want) {
		t.Errorf("got %v %+v, want %+v", ok, skipped, want)
	}
}

// A builder stopped at the time limit takes the tools it started with it:
// nothing of it goes on editing the checkout (sdlc-0xa).
func TestRunBuilderStopsChildren(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	fakeBins(t, dir, map[string]string{"claude": noPlugins + "sleep 300 & echo $! > " + dir + "/pid\nwait"})
	fail, _ := Sweep{Minutes: 0.01, status: &progress{}}.runBuilder(t.Context(), io.Discard, "b", "")
	if !strings.HasPrefix(fail, "stopped at the time limit") {
		t.Fatalf("got %q", fail)
	}
	raw, err := os.ReadFile(dir + "/pid")
	pid, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid == 0 {
		t.Fatalf("the builder did not start its child: %v", err)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	// a zombie no one reaps cannot run either, so it counts as stopped
	for deadline := time.Now().Add(5 * time.Second); syscall.Kill(pid, 0) == nil; time.Sleep(50 * time.Millisecond) {
		if st, _ := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output(); strings.HasPrefix(strings.TrimSpace(string(st)), "Z") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the builder's child %d still runs", pid)
		}
	}
}
