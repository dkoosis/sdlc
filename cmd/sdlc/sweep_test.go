package main

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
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
	rotating(t)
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
		{"CI failing: fix", "fix", "", pr{Checks: []check{{Conclusion: "FAILURE"}}, Score: at(0.1), Files: code}},
		{"a bot is due: ask it", "ask", "cubic", pr{Checks: green, Rating: dkHigh, Score: at(0.5), Files: code}},
		{"asked: wait for it", "wait", "cubic", pr{Checks: green, Rating: dkHigh, Score: at(0.5), Files: code, Comments: []say{by("dkoosis", cubic.ask)}}},
		{"dk reviews it: never merged", "dk", "", pr{Checks: green, Files: []file{{Path: "CLAUDE.md"}}}},
		{"high, the bot not asked: ask it", "ask", "cubic", pr{Checks: green, Rating: dkHigh, Score: at(0.5), Files: code}},
		{"high, the bot has reviewed: dk", "dk", "", pr{Checks: green, Rating: dkHigh, Score: at(0.5), Files: code, Reviews: []say{by(cubic.login, "")}}},
		{"high, the bot has reviewed, a finding with no reply: fix", "fix", "", pr{Checks: green, Rating: dkHigh, Score: at(0.5), Files: code, Reviews: []say{by(cubic.login, "")}}},
		{"high, the bot asked for changes: fix", "fix", "", pr{Checks: green, Rating: dkHigh, Score: at(0.5), Files: code, Reviews: []say{by(cubic.login, "")}, ReviewDecision: "CHANGES_REQUESTED"}},
		{"dk reviews it, a finding with no reply: never fixed", "dk", "", pr{Checks: green, Files: []file{{Path: "CLAUDE.md"}}}},
		{"changes requested, a bot due: fix, not ask", "fix", "", pr{Checks: green, Rating: dkHigh, Score: at(0.5), Files: code, ReviewDecision: "CHANGES_REQUESTED"}},
		{"a finding with no reply: fix", "fix", "", pr{Checks: green, Score: at(0.1), Files: code}},
		{"dk reviews it, changes requested: never fixed", "dk", "", pr{Checks: green, Files: []file{{Path: "CLAUDE.md"}}, ReviewDecision: "CHANGES_REQUESTED"}},
		{"CI failing, a finding with no reply: fix", "fix", "", pr{Checks: []check{{Conclusion: "FAILURE"}}, Score: at(0.1), Files: code}},
		{"conflicts with main, only the rating: fix, never wait", "fix", "", pr{Mergeable: "CONFLICTING", Checks: []check{{Context: ratingStatus, State: "SUCCESS"}}, Score: at(0.1), Files: code}},
		{"mergeability unknown, only the rating: wait", "wait", "", pr{Mergeable: "UNKNOWN", Checks: []check{{Context: ratingStatus, State: "SUCCESS"}}, Score: at(0.1), Files: code}},
		{"green, behind main: update", "update", "", pr{Checks: green, Score: at(0.1), Files: code, Behind: 1}},
		{"a check running 2h: dk", "dk", "", pr{Checks: []check{{Name: "check", Status: "IN_PROGRESS", StartedAt: time.Now().Add(-2 * time.Hour).UTC().Format(time.RFC3339)}}, Score: at(0.1), Files: code}},
		{"a check running 30m: wait", "wait", "", pr{Checks: []check{{Name: "check", Status: "IN_PROGRESS", StartedAt: time.Now().Add(-30 * time.Minute).UTC().Format(time.RFC3339)}}, Score: at(0.1), Files: code}},
		{"a check queued, no start: wait", "wait", "", pr{Checks: []check{{Name: "check", Status: "QUEUED", StartedAt: "0001-01-01T00:00:00Z"}}, Score: at(0.1), Files: code}},
		{"dk reviews it, conflicts with main: never fixed", "dk", "", pr{Mergeable: "CONFLICTING", Files: []file{{Path: "CLAUDE.md"}}}},
		{"a draft, a finding with no reply: skip, never fixed", "skip", "", pr{Draft: true, Checks: green, Score: at(0.1), Files: code}},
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
	high := pr{Checks: green, Rating: dkHigh, Score: at(0.5), Files: code, Reviews: []say{by(cubic.login, "")}}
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
	if got, _, cost := narrate(strings.NewReader(`{"type":"result","duration_ms":61000,"total_cost_usd":null}`), io.Discard); got != " (1m1s)" || cost != 0 {
		t.Errorf("got %q %v", got, cost)
	}
}

// The builder is told the bead, to take it through make check to a PR, and
// where its tests belong (SPEC R38, R39).
func TestBuildPrompt(t *testing.T) {
	prompt := buildPrompt(bead{ID: "e.7"}, "", "")
	for _, want := range []string{"sdlc start e.7", "worktree whose path it prints", "make check passes", "sdlc ship --commit <file> --closes e.7", "Do not merge"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the prompt lacks %q", want)
		}
	}
	_, rest, _ := strings.Cut(prompt, "\n2. ")
	step2, _, _ := strings.Cut(rest, "\n")
	for _, want := range []string{"highest boundary that proves the behaviour", "the binary's run(), else the exported API", "only for a parser, an injected fault or a race", "Add a case to a boundary test before adding a test", "contract test against the real thing"} {
		if !strings.Contains(step2, want) {
			t.Errorf("step 2 lacks %q: %q", want, step2)
		}
	}
}

// A builder after one the time limit stopped is told that builder's note,
// and that its work is on the branch sdlc start takes up (sdlc-4w9t).
func TestBuildPromptStopped(t *testing.T) {
	got := buildPrompt(bead{ID: "e.7"}, "stopped at the time limit, 1 of 2: it changed a.go.", "")
	for _, want := range []string{"Its note: stopped at the time limit, 1 of 2: it changed a.go.", "sdlc start takes up", "go on from it"} {
		if !strings.Contains(got, want) {
			t.Errorf("the prompt lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(buildPrompt(bead{ID: "e.7"}, "", ""), "earlier builder") {
		t.Error("a first build is told of an earlier builder")
	}
}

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

// A builder the time limit stopped before sdlc start leaves its changes,
// new files too, as a wip commit on the bead's branch, and the bead a note
// of the files and what it last said, open again; the second stop labels
// it stoppedTwice, but not one cut short by the sweep's end (sdlc-4w9t).
func TestKeepStopped(t *testing.T) {
	dir, repo := t.TempDir(), t.TempDir()
	t.Chdir(repo)
	t.Setenv("XDG_STATE_HOME", dir+"/state")
	t.Setenv("GIT_CONFIG_GLOBAL", gitConfig)
	fakeBins(t, dir+"/bin", map[string]string{"bd": `printf '%s\n' "$*" >> "` + dir + `/bd-calls"`})
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"commit", "-q", "--allow-empty", "-m", "one"}, {"update-ref", "refs/remotes/origin/main", "HEAD"}, {"switch", "-q", "--detach"}} {
		_, err := command(t.Context(), "git", args...)
		must(t, err)
	}
	must(t, os.WriteFile("a_test.go", []byte("package a\n"), 0o644))
	must(t, os.MkdirAll(dir+"/state/sdlc/sweep", 0o755))
	must(t, os.WriteFile(sweepLog("e.1"), []byte(`{"type":"assistant","message":{"content":[{"type":"text","text":"Writing the test."}]}}`+"\n"), 0o644))
	b := bead{ID: "e.1", Title: "Build it"}
	got := keep(t.Context(), repo, b, atLimit, 0, false)
	if got != "it changed a_test.go, kept on e.1-build-it" {
		t.Errorf("first stop said %q", got)
	}
	if log, _ := command(t.Context(), "git", "log", "-1", "--format=%s", "--name-only", "e.1-build-it"); log != "wip: e.1 stopped at the time limit\n\na_test.go" {
		t.Errorf("the branch's last commit is %q", log)
	}
	if leftChanges(t.Context(), repo) {
		t.Error("changes left uncommitted")
	}
	keep(t.Context(), repo, b, atLimit, 1, true)
	keep(t.Context(), repo, b, atLimit, 1, false)
	calls, _ := os.ReadFile(dir + "/bd-calls")
	want := "comments add e.1 stopped at the time limit, 1 of 2: it changed a_test.go, kept on e.1-build-it. It last said: Writing the test.\n" +
		"update e.1 --status open --assignee \n" +
		"comments add e.1 stopped at the time limit the sweep had left, so not counted: it changed a_test.go, kept on e.1-build-it. It last said: Writing the test.\n" +
		"update e.1 --status open --assignee \n" +
		"comments add e.1 stopped at the time limit, 2 of 2: it changed a_test.go, kept on e.1-build-it. It last said: Writing the test.\n" +
		"update e.1 --status open --assignee  --add-label stopped-twice\n"
	if string(calls) != want {
		t.Errorf("bd was called\n%s\nwant\n%s", calls, want)
	}
	// work it cannot commit, here as git's index is locked, is noted so,
	// and the bead reopened all the same
	must(t, os.Remove(dir+"/bd-calls"))
	must(t, os.WriteFile("b.go", []byte("package a\n"), 0o644))
	must(t, os.WriteFile(".git/index.lock", nil, 0o644))
	if got := keep(t.Context(), repo, b, atLimit, 0, false); !strings.HasPrefix(got, "its work not kept: ") {
		t.Errorf("a locked index said %q", got)
	}
	if calls, _ := os.ReadFile(dir + "/bd-calls"); !strings.Contains(string(calls), "1 of 2: its work not kept: ") || !strings.Contains(string(calls), "update e.1 --status open") {
		t.Errorf("bd was called\n%s", calls)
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
	got, ok, _ := pickBead(st, []bead{inPR, alone}, prs, nil, nil)
	if !ok || got.ID != "s-1" {
		t.Fatalf("got %q %v, want s-1", got.ID, ok)
	}
	_, ok, skipped := pickBead(st, []bead{inPR, alone}, prs, map[string]bool{"s-1": true}, nil)
	want := []item{{Kind: "bead", ID: "e.1", Outcome: "left", Why: "waits on dk"}, {Kind: "bead", ID: "s-2", Title: "shipped", Outcome: "left", Why: "in PR #7"}}
	if ok || !slices.Equal(skipped, want) {
		t.Errorf("got %v %+v, want %+v", ok, skipped, want)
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
	if want := []item{{Kind: "bead", ID: "f", Title: "open", Outcome: "left", Why: "an epic; its beads are the work"}}; ok || !slices.Equal(skipped, want) {
		t.Errorf("an epic with an open bead: got %v %+v", ok, skipped)
	}
}

// A sweep builds one bead per epic at a time: while a bead of an epic is
// in progress or in an open PR, its other ready beads wait, and a ready
// bead from another epic is built (sdlc-i5kk.2).
func TestPickBeadOnePerEpic(t *testing.T) {
	e1, e2, f1 := bead{ID: "e.1", Parent: "e", Status: "open"}, bead{ID: "e.2", Parent: "e", Status: "open"}, bead{ID: "f.1", Parent: "f", Status: "open"}
	for _, c := range []struct {
		busy bead
		prs  []pr
		why  string
	}{
		{bead{ID: "e.3", Parent: "e", Status: "in_progress"}, nil, "its epic has e.3 in progress"},
		{bead{ID: "e.3", Parent: "e", Status: "open"}, []pr{{Number: 9, Title: "e.3 done"}}, "its epic has e.3 in PR #9"},
		{bead{ID: "e.4.1", Parent: "e.4", Status: "in_progress"}, nil, "its epic has e.4.1 in progress"},
	} {
		all := []bead{{ID: "e", Type: "epic"}, {ID: "f", Type: "epic"}, {ID: "e.4", Parent: "e", Status: "open"}, e1, e2, c.busy, f1}
		if got, ok, _ := pickBead(state{}, []bead{e1, e2, f1}, c.prs, nil, all); !ok || got.ID != "f.1" {
			t.Errorf("%s: got %q %v, want f.1", c.why, got.ID, ok)
		}
		if got, ok, _ := pickBead(state{open: []bead{e1, e2}, ready: []bead{e1, e2}}, []bead{e1, e2, f1}, c.prs, nil, all); !ok || got.ID != "f.1" {
			t.Errorf("%s, from the epic's state: got %q %v, want f.1", c.why, got.ID, ok)
		}
		_, ok, skipped := pickBead(state{}, []bead{e1, e2, f1}, c.prs, map[string]bool{"f.1": true}, all)
		want := []item{{Kind: "bead", ID: "e.1", Outcome: "left", Why: c.why}, {Kind: "bead", ID: "e.2", Outcome: "left", Why: c.why}}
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
}

// The checker is told the epic, to judge each criterion and the North Star
// measure with proof, and the three ways to end; no builder's log.
func TestCheckPrompt(t *testing.T) {
	p := checkPrompt(bead{ID: "e", Title: "goal"})
	for _, want := range []string{"bd show e", "each acceptance criterion", "North Star measure", "proof", "bd close e", "--parent e", "--labels needs-dk", "Edit no code"} {
		if !strings.Contains(p, want) {
			t.Errorf("the prompt lacks %q", want)
		}
	}
	if strings.Contains(p, ".log") {
		t.Errorf("the prompt names a builder's transcript:\n%s", p)
	}
}

// What a check decided is one line, read back from bd.
func TestCheckSaid(t *testing.T) {
	tests := []struct {
		name, want string
		all        []bead
	}{
		{"closed", "closed", []bead{{ID: "e", Status: "closed"}, {ID: "e.1", Parent: "e", Status: "closed"}}},
		{"gaps", "gaps filed: e.2, e.3", []bead{{ID: "e", Status: "open"}, {ID: "e.1", Parent: "e", Status: "closed"}, {ID: "e.2", Parent: "e", Status: "open"}, {ID: "e.3", Parent: "e", Status: "open"}, {ID: "x", Status: "open"}}},
		{"held", "held for dk: e.2 dk decides: does it read well?", []bead{{ID: "e", Status: "open"}, {ID: "e.2", Parent: "e", Status: "open", Title: "dk decides: does it read well?", Labels: []string{"needs-dk"}}}},
	}
	for _, tt := range tests {
		if got, ok := checkSaid("e", tt.all); !ok || got != tt.want {
			t.Errorf("%s: got %q %v, want %q", tt.name, got, ok, tt.want)
		}
	}
	if got, ok := checkSaid("e", []bead{{ID: "e", Status: "open"}}); ok || !strings.HasPrefix(got, "checked, but neither closed nor filed a bead") {
		t.Errorf("nothing decided: got %q %v", got, ok)
	}
}

// A builder stopped at the time limit or the silence limit takes the tools it
// started with it: nothing of it goes on editing the checkout (sdlc-0xa,
// sdlc-5cjn).
func TestRunBuilderStopsChildren(t *testing.T) {
	for want, s := range map[string]Sweep{
		"stopped at the time limit":   {Minutes: 0.02},
		"stopped when it went silent": {Minutes: 1, Silence: 1200 * time.Millisecond},
	} {
		t.Run(want, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("XDG_STATE_HOME", dir)
			fakeBins(t, dir, map[string]string{"claude": noPlugins + "sleep 300 & echo $! > " + dir + "/pid\nwait"})
			s.status = &progress{}
			fail, _ := s.runBuilder(t.Context(), io.Discard, "", "b", "")
			if !strings.HasPrefix(fail, want) {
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
		})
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
		"curl": "exit 1",
		"git":  "",
		"bd":   "exit 1",
		"gh":   "case \"$*\" in 'pr list --state open --limit 1000 --json number,isDraft') cp \"$STATUS\" \"$DURING\"; echo '[]';; *) exit 1;; esac",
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

// The reviews ship ran for a builder are counted from what its tools
// printed, each closing line once; the builder quoting one is not, nor a
// source file it reads that quotes one.
func TestReviewCost(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	lines := []string{
		`{"type":"user","message":{"content":[{"type":"tool_result","content":"P1 a.go:2 t\n  b\nreview: $0.12 1m2s, sonnet: 1 findings\nsdlc: not shipped"}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"The review said review: $0.12 1m2s, so I fix it."}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","content":[{"type":"text","text":"cold read: $0.05, fable: not flagged\nreview: $0.30 2m0s, sonnet: 0 findings\nhttps://github.com/o/r/pull/9"}]}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","content":"  82\t// form, review: $0.12 1m2s, which the sweep finds\ncmd/sdlc/fresh.go:83:// review: $0.12 1m2s, sonnet: 1 findings"}]}}`,
	}
	must(t, os.WriteFile(log, []byte(strings.Join(lines, "\n")+"\n"), 0o644))
	if got := strconv.FormatFloat(reviewCost(log), 'f', 2, 64); got != "0.47" {
		t.Errorf("got $%s, want $0.47", got)
	}
}

// A repo with more open PRs than gh lists by default has them all swept.
func TestSweepPRsListsAll(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_STATE_HOME", dir)
	fakeBins(t, dir, map[string]string{"gh": `case "$*" in *"--limit 1000"*) echo '[]' ;; *) echo "no limit" >&2; exit 1 ;; esac`, "curl": "exit 1", "keyring": "exit 3"})
	if err := (Sweep{}).sweepPRs(t.Context(), io.Discard, nil, map[int]int{}); err != nil {
		t.Errorf("sweepPRs = %v; want gh pr list given a limit past gh's 30", err)
	}
	if _, note := openPRs(t.Context()); note != "" {
		t.Errorf("openPRs = %q; want gh pr list given a limit past gh's 30", note)
	}
}

// The fix prompt's ship command keeps the PR's title as the shell reads
// it, whatever it holds.
func TestFixPromptQuotesTitle(t *testing.T) {
	title := "fix: dk's `$HOME` stays"
	_, prompt := fixPrompt(pr{Number: 9, Title: title, Branch: "b"})
	_, cmd, _ := strings.Cut(prompt, "push: ")
	cmd, _, _ = strings.Cut(cmd, " < /dev/null")
	got, err := exec.Command("sh", "-c", "printf %s "+strings.TrimPrefix(cmd, "sdlc ship --commit <file> --closes none --title ")).Output()
	if err != nil || string(got) != title {
		t.Errorf("the shell reads %q (%v), want %q", got, err, title)
	}
}

// The builder is told the task the PR's wait calls for: a rebase for a
// conflict, the failed check for failing CI, else the findings.
func TestFixPromptFitsTheWait(t *testing.T) {
	for _, tt := range []struct {
		name, doing, want string
		pr                pr
	}{
		{"conflicts", "rebasing it onto main", "git rebase origin/main", pr{Number: 9, Mergeable: "CONFLICTING", Checks: []check{{Conclusion: "FAILURE"}}}},
		{"CI failing", "fixing its CI", "gh run rerun <run id> --failed", pr{Number: 9, Checks: []check{{Status: "COMPLETED", Conclusion: "FAILURE"}}}},
		{"CI failing in a scenario, which make check skips", "fixing its CI", "make audit", pr{Number: 9, Checks: []check{{Status: "COMPLETED", Conclusion: "FAILURE"}}}},
		{"findings", "answering its review", "/sdlc:findings", pr{Number: 9, Checks: []check{{Status: "COMPLETED", Conclusion: "SUCCESS"}}}},
	} {
		doing, prompt := fixPrompt(tt.pr)
		if doing != tt.doing || !strings.Contains(prompt, tt.want) {
			t.Errorf("%s: got %q and a prompt without %q", tt.name, doing, tt.want)
		}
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

// A worktree already there is used again: a detached one moves to main as
// origin has it now, so a second check reads what merged since the first;
// one with uncommitted changes is refused (sdlc-i5kk.1).
func TestWorktreeReused(t *testing.T) {
	dir := t.TempDir()
	git := func(in string, args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", in}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git(dir, "init", "-q", "--bare", "origin.git")
	git(dir, "clone", "-q", "origin.git", "work")
	work := dir + "/work"
	commit := func() string {
		git(work, "commit", "-q", "--allow-empty", "-m", "x")
		git(work, "push", "-q", "origin", "HEAD:main")
		return git(work, "rev-parse", "HEAD")
	}
	commit()
	t.Chdir(work)
	wt, err := worktree(t.Context(), "e-check", "main")
	must(t, err)
	now := commit()
	if _, err := worktree(t.Context(), "e-check", "main"); err != nil || git(wt, "rev-parse", "HEAD") != now {
		t.Errorf("the worktree was not moved to main: %v", err)
	}
	must(t, os.WriteFile(wt+"/f", nil, 0o644))
	git(wt, "add", "f")
	if _, err := worktree(t.Context(), "e-check", "main"); err == nil {
		t.Error("a worktree with changes was used again")
	}
}

// A worktree is made at ref as fetched, even when another sweep's fetch
// overwrites the shared FETCH_HEAD between the fetch and its read
// (sdlc-i5kk.1).
func TestWorktreeIgnoresFetchHead(t *testing.T) {
	dir := t.TempDir()
	real, err := exec.LookPath("git")
	must(t, err)
	git := func(in string, args ...string) string {
		t.Helper()
		out, err := exec.Command(real, append([]string{"-C", in}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git(dir, "init", "-q", "--bare", "origin.git")
	git(dir, "clone", "-q", "origin.git", "work")
	work := dir + "/work"
	git(work, "commit", "-q", "--allow-empty", "-m", "main")
	git(work, "push", "-q", "origin", "HEAD:main")
	main := git(work, "rev-parse", "HEAD")
	git(work, "commit", "-q", "--allow-empty", "-m", "feat")
	git(work, "push", "-q", "origin", "HEAD:feat")
	// another sweep fetches feat right after this one fetches main
	fakeBins(t, dir+"/bin", map[string]string{"git": real + ` "$@" || exit
case "$*" in "fetch -q origin "*main*) ` + real + ` fetch -q origin feat ;; esac`})
	t.Chdir(work)
	wt, err := worktree(t.Context(), "e-check", "main")
	must(t, err)
	if got := git(wt, "rev-parse", "HEAD"); got != main {
		t.Errorf("the worktree is at %s, want main's %s", got, main)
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

// unmarkSwept rewrites the swept list only under the lock markSwept
// takes, so it cannot drop a line a sweep appends meanwhile.
func TestUnmarkSweptWaitsForTheLock(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	if err := markSwept("/a"); err != nil {
		t.Fatal(err)
	}
	held, err := lock("swept", syscall.LOCK_EX)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error)
	go func() { done <- unmarkSwept("/a") }()
	select {
	case <-done:
		t.Fatal("unmarkSwept rewrote the list while another held its lock")
	case <-time.After(200 * time.Millisecond):
	}
	_ = held.Close()
	if err := <-done; err != nil || swept("/a") {
		t.Errorf("unmarkSwept: %v; still listed: %v", err, swept("/a"))
	}
}
