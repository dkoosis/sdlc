package main

import (
	"encoding/json"
	"io"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A sweep merges what merge allows, asks the bot the routing table names
// once, waits on CI or an asked bot, has a builder answer a bot's findings,
// and leaves the rest for dk, a PR dk reviews alone above all. Who reviews what is TestReviewer's.
func TestSweepStep(t *testing.T) {
	rotating(t)
	var (
		green = []check{{Status: "COMPLETED", Conclusion: "SUCCESS"}}
		code  = []file{{Path: "cmd/sdlc/next.go", Additions: 10}}
	)
	tests := []struct {
		name, want, bot string
		pr              pr
	}{
		{"green, no review due: merge", "merge", "", pr{Checks: green, Score: new(0.1), Files: code}},
		{"CI running: wait", "wait", "", pr{Score: new(0.1), Files: code}},
		{"CI failing: fix", "fix", "", pr{Checks: []check{{Conclusion: "FAILURE"}}, Score: new(0.1), Files: code}},
		{"a bot is due: ask it", "ask", "cubic", pr{Checks: green, Rating: dkHigh, Score: new(0.5), Files: code}},
		{"asked: wait for it", "wait", "cubic", pr{Checks: green, Rating: dkHigh, Score: new(0.5), Files: code, Comments: []say{by("dkoosis", cubic.ask)}}},
		{"dk reviews it: never merged", "dk", "", pr{Checks: green, Files: []file{{Path: "CLAUDE.md"}}}},
		{"high, the bot not asked: ask it", "ask", "cubic", pr{Checks: green, Rating: dkHigh, Score: new(0.5), Files: code}},
		{"high, the bot has reviewed: dk", "dk", "", pr{Checks: green, Rating: dkHigh, Score: new(0.5), Files: code, Reviews: []say{by(cubic.login, "")}}},
		{"high, the bot has reviewed, a finding with no reply: fix", "fix", "", pr{Checks: green, Rating: dkHigh, Score: new(0.5), Files: code, Reviews: []say{by(cubic.login, "")}}},
		{"high, the bot asked for changes: fix", "fix", "", pr{Checks: green, Rating: dkHigh, Score: new(0.5), Files: code, Reviews: []say{by(cubic.login, "")}, ReviewDecision: "CHANGES_REQUESTED"}},
		{"dk reviews it, a finding with no reply: never fixed", "dk", "", pr{Checks: green, Files: []file{{Path: "CLAUDE.md"}}}},
		{"changes requested, a bot due: fix, not ask", "fix", "", pr{Checks: green, Rating: dkHigh, Score: new(0.5), Files: code, ReviewDecision: "CHANGES_REQUESTED"}},
		{"a finding with no reply: fix", "fix", "", pr{Checks: green, Score: new(0.1), Files: code}},
		{"dk reviews it, changes requested: never fixed", "dk", "", pr{Checks: green, Files: []file{{Path: "CLAUDE.md"}}, ReviewDecision: "CHANGES_REQUESTED"}},
		{"CI failing, a finding with no reply: fix", "fix", "", pr{Checks: []check{{Conclusion: "FAILURE"}}, Score: new(0.1), Files: code}},
		{"conflicts with main, only the rating: fix, never wait", "fix", "", pr{Mergeable: "CONFLICTING", Checks: []check{{Context: ratingStatus, State: "SUCCESS"}}, Score: new(0.1), Files: code}},
		{"mergeability unknown, only the rating: wait", "wait", "", pr{Mergeable: "UNKNOWN", Checks: []check{{Context: ratingStatus, State: "SUCCESS"}}, Score: new(0.1), Files: code}},
		{"green, behind main: update", "update", "", pr{Checks: green, Score: new(0.1), Files: code, Behind: 1}},
		{"a check running 2h: dk", "dk", "", pr{Checks: []check{{Name: "check", Status: "IN_PROGRESS", StartedAt: time.Now().Add(-2 * time.Hour).UTC().Format(time.RFC3339)}}, Score: new(0.1), Files: code}},
		{"a check running 30m: wait", "wait", "", pr{Checks: []check{{Name: "check", Status: "IN_PROGRESS", StartedAt: time.Now().Add(-30 * time.Minute).UTC().Format(time.RFC3339)}}, Score: new(0.1), Files: code}},
		{"a check queued, no start: wait", "wait", "", pr{Checks: []check{{Name: "check", Status: "QUEUED", StartedAt: "0001-01-01T00:00:00Z"}}, Score: new(0.1), Files: code}},
		{"dk reviews it, conflicts with main: never fixed", "dk", "", pr{Mergeable: "CONFLICTING", Files: []file{{Path: "CLAUDE.md"}}}},
		{"a draft, a finding with no reply: skip, never fixed", "skip", "", pr{Draft: true, Checks: green, Score: new(0.1), Files: code}},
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
	hung := pr{Number: 7, Title: "feat: x", Checks: []check{{Name: "check", Status: "IN_PROGRESS", StartedAt: time.Now().Add(-3 * time.Hour).UTC().Format(time.RFC3339)}}, Score: new(0.1), Files: code}
	if got, _ := prNext([]pr{hung}, nil); got.do != "see why CI hangs on #7: gh pr checks 7" || !strings.HasPrefix(got.why, "CI check check has run for 3h without finishing") { //nolint:dupword // the check is named "check"
		t.Errorf("hung CI on the banner: got %q", got)
	}
	// Of two hung checks, the oldest is named, whatever their order.
	ago := func(h int) string { return time.Now().Add(-time.Duration(h) * time.Hour).UTC().Format(time.RFC3339) }
	two := pr{Checks: []check{{Name: "lint", Status: "IN_PROGRESS", StartedAt: ago(2)}, {Name: "test", Status: "IN_PROGRESS", StartedAt: ago(5)}}}
	if got := two.hung(time.Now()); got != "CI check test has run for 5h without finishing" {
		t.Errorf("two hung checks: got %q", got)
	}
	// Left for dk, a high PR says which bot has reviewed it.
	high := pr{Checks: green, Rating: dkHigh, Score: new(0.5), Files: code, Reviews: []say{by(cubic.login, "")}}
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

// status.json's ends is the time build stops starting beads, through a PR
// phase that takes time too (sdlc-v0s.2): unset until build sets it.
func TestSweepEnds(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("PATH", dir+":/bin:/usr/bin")
	t.Setenv("BEADS_ACTOR", "") // run sets its own, which no later test may see
	status := sweepStatus("")
	files := map[string]string{
		"git": "",
		"bd":  "exit 1",
		"gh":  "case \"$*\" in 'pr list --state open --limit 1000 --json number,isDraft') cp \"$STATUS\" \"$DURING\"; echo '[]';; *) exit 1;; esac",
	}
	t.Setenv("STATUS", status)
	t.Setenv("DURING", dir+"/during.json")
	for name, script := range files {
		fakeBin(t, dir, name, script)
	}
	_ = Sweep{T: time.Hour}.run(t.Context(), io.Discard)
	var during, after progress
	for path, p := range map[string]*progress{dir + "/during.json": &during, status: &after} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, p); err != nil {
			t.Fatal(err)
		}
	}
	if after.Ends == "" || during.Ends != "" {
		t.Errorf("ends during the PR phase %q, build's deadline %q", during.Ends, after.Ends)
	}
}

// A repo with more open PRs than gh lists by default has them all swept.
func TestSweepPRsListsAll(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_STATE_HOME", dir)
	fakeBins(t, dir, map[string]string{"gh": `case "$*" in *"--limit 1000"*) echo '[]' ;; *) echo "no limit" >&2; exit 1 ;; esac`})
	if err := (Sweep{}).sweepPRs(t.Context(), io.Discard, nil, map[int]int{}); err != nil {
		t.Errorf("sweepPRs = %v; want gh pr list given a limit past gh's 30", err)
	}
	if _, note := openPRs(t.Context()); note != "" {
		t.Errorf("openPRs = %q; want gh pr list given a limit past gh's 30", note)
	}
}

// Once checks show, the watch runs as long as CI does, though that is longer
// than the wait for checks to show (sdlc-bxi).
func TestWatchChecksOutlastsChecksWait(t *testing.T) {
	dir := t.TempDir()
	fakeBins(t, dir, map[string]string{"gh": "[ -e " + dir + "/asked ] || { touch " + dir + "/asked; echo \"no checks reported on the 'feat' branch\" >&2; exit 1; }\nsleep 0.8; touch " + dir + "/done\n"})
	shorten(t, &checksWait, 1200*time.Millisecond)
	watchChecks(t.Context(), "5")
	if !exists(dir + "/done") {
		t.Error("the watch was cut short before CI finished")
	}
}

// A sweep's CI wait ends by --replay, or by -t's end when that comes first;
// -t 0 has no end, so --replay alone bounds it (sdlc-1w03).
func TestCILimit(t *testing.T) {
	soon := Sweep{T: time.Hour, Replay: time.Hour, end: time.Now().Add(time.Minute)}
	if got := soon.ciLimit(); got > time.Minute || got < 50*time.Second {
		t.Errorf("ciLimit with a minute of -t left = %s, want about 1m", got)
	}
	if got := (Sweep{T: time.Hour, Replay: time.Second, end: time.Now().Add(time.Hour)}).ciLimit(); got != time.Second {
		t.Errorf("ciLimit with --replay 1s = %s, want 1s", got)
	}
	if got := (Sweep{Replay: time.Second, end: time.Now()}).ciLimit(); got != time.Second {
		t.Errorf("ciLimit at -t 0 = %s, want --replay's 1s", got)
	}
}

// A sweep leaves a PR another sweep is fixing, whose worktree lock it
// cannot take, so two builders never run in one worktree (sdlc-i5kk.1).
func TestFixLeavesHeldWorktree(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	held, err := lock("worktree-feat", syscall.LOCK_EX|syscall.LOCK_NB)
	must(t, err)
	defer func() { _ = held.Close() }()
	if got := (Sweep{}).fix(t.Context(), io.Discard, pr{Number: 5, Branch: "feat"}); got != "another sweep is working on its branch" {
		t.Errorf("fix got %q", got)
	}
}
