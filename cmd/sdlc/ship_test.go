package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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

// shorten sets the wait v to d for the test, so a test that reaches it
// does not sit out the production wait.
func shorten(t *testing.T, v *time.Duration, d time.Duration) {
	old := *v
	*v = d
	t.Cleanup(func() { *v = old })
}

// A gh pr view that hangs does not hold ship past headWait: rateHead says
// the PR is not shown at its new head.
func TestRateHeadStopsOnHungRead(t *testing.T) {
	shorten(t, &headWait, 300*time.Millisecond)
	fakeBins(t, t.TempDir(), map[string]string{"git": "echo abc", "gh": "exec sleep 5"})
	start := time.Now()
	_, err := rateHead(t.Context(), "feat")
	if took := time.Since(start); took > 2*time.Second || err == nil || !strings.Contains(err.Error(), "did not show its new head within 300ms") {
		t.Errorf("after %s: %v", took, err)
	}
}

// The PR reads without its bead: the body holds each of the bead's
// acceptance clauses word for word, in any shape, and names the beads under
// Closes, where merge reads them (R15, R25).
func TestPRBody(t *testing.T) {
	b := bead{ID: "x-1", Acceptance: "ship refuses a bad title.\n- ship pushes the branch.\n"}
	body := "Ship checks titles.\n\nMeets R25.\n\n- [x] ship refuses a bad title. `TestTitleFault`\n- [ ] ship pushes the branch.\n"
	err := checkBody(body, []bead{b, {ID: "x-2"}})
	got := withCloses(body, []bead{b, {ID: "x-2"}})
	if want := body + "\nCloses: x-1\nCloses: x-2\n"; err != nil || got != want || strings.Join(closes(got), " ") != "x-1 x-2" {
		t.Errorf("got %q, %v; want %q", got, err, want)
	}
	err = checkBody("Ship checks titles.\n\n- [x] ship refuses a bad title.\n", []bead{b})
	if err == nil || !strings.Contains(err.Error(), "x-1") || !strings.Contains(err.Error(), "ship pushes the branch.") {
		t.Errorf("a missing clause: got %v, want a refusal naming the bead and the clause", err)
	}
	if err := checkBody("What changed.\n", nil); err != nil {
		t.Errorf("no bead closed: got %v; want the body unrefused", err)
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

// postReview posts the Claude review as one review, a comment on each
// finding's line; with none, a body that says so. GitHub refusing a line
// makes each finding a comment on its file; a finding no comment can hold
// is named, and no summary marks the PR reviewed. Any other failure posts
// nothing more, so the next read posts it all.
func TestPostReview(t *testing.T) {
	const gh = `p=$(cat); printf "%s\n" "$p" >> "$D/posted"
fail() { [ -e "$D/$1" ] && { echo "$2" >&2; exit 1; }; }
case "$p" in *'"event"'*) fail reviews 'HTTP 502: Bad Gateway';; *'a wrong sum'*) fail x 'HTTP 500';; esac
case "$p" in *'"line":'*) fail line 'HTTP 422: Line could not be resolved';; esac
case "$p" in *'a lost error'*) fail y 'HTTP 500';; esac
exit 0`
	finds := []finding{{Path: "cmd/x.go", Line: 2, Severity: "P2", Title: "a wrong sum", Body: "x"}, {Path: "cmd/y.go", Line: 9, Severity: "P3", Title: "a lost error", Body: "y"}}
	for name, tt := range map[string]struct {
		findings []finding
		fails    []string
		err      string
		posts    []string // what each post holds, in order
	}{
		"findings": {finds, nil, "", []string{`"body":"Review: claude/sonnet\n\n2 findings, each on its line"`, `{"body":"Review: claude/sonnet · P2 · a wrong sum\n\nx","line":2,"path":"cmd/x.go"}`, `"commit_id":"abc"`, `"event":"COMMENT"`}},
		"none":     {nil, nil, "", []string{`"body":"Review: claude/sonnet\n\nnone found","comments":[]`}},
		"a line GitHub refuses": {finds, []string{"line"}, "", []string{`"line":2`, `{"body":"Review: claude/sonnet · P2 · a wrong sum\n\nx","commit_id":"abc","path":"cmd/x.go","subject_type":"file"}`,
			`","path":"cmd/y.go","subject_type":"file"}`, `"body":"Review: claude/sonnet\n\n2 findings, each a comment of its own","comments":[]`}},
		"a comment GitHub refuses too":      {finds, []string{"line", "y"}, "1 of 2 findings could not be posted: P3 cmd/y.go:9 a lost error", []string{`","path":"cmd/x.go","subject_type":"file"}`}},
		"a comment of each refused":         {finds, []string{"line", "x", "y"}, "2 of 2 findings could not be posted: P2 cmd/x.go:2 a wrong sum: gh api: exit status 1: HTTP 500; P3 cmd/y.go:9 a lost error: gh api: exit status 1: HTTP 500", nil},
		"the post fails for another reason": {finds, []string{"reviews"}, "gh api: exit status 1: HTTP 502", []string{`"body":"Review: claude/sonnet\n\n2 findings, each on its line"`}},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("D", dir)
			fakeBins(t, dir, map[string]string{"gh": gh})
			for _, f := range tt.fails {
				if err := os.WriteFile(filepath.Join(dir, f), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			err := postReview(t.Context(), pr{Number: 10, Head: "abc", Files: []file{{Path: "cmd/x.go"}}}, reading{findings: tt.findings, model: "sonnet", mark: claudeMark})
			if tt.err == "" && err != nil || tt.err != "" && (err == nil || !strings.Contains(err.Error(), tt.err)) {
				t.Fatalf("got %v, want %q", err, tt.err)
			}
			posted, _ := os.ReadFile(filepath.Join(dir, "posted"))
			if tt.err != "" && strings.Contains(string(posted), "each a comment of its own") {
				t.Errorf("a summary marks the PR reviewed with a finding lost:\n%s", posted)
			}
			if n := strings.Count(string(posted), "\n"); name == "the post fails for another reason" && n != 1 {
				t.Errorf("%d posts, want the one that failed:\n%s", n, posted)
			}
			for _, want := range tt.posts {
				if !strings.Contains(string(posted), want) {
					t.Errorf("the review lacks %s:\n%s", want, posted)
				}
			}
		})
	}
}

// The pre-push review judges each acceptance clause: met or not, with its
// proof and how the tests fit it. A clause not met, or not judged, stops the
// push unless a --despite names it word for word, and the section lists every
// verdict. A body passed in that holds the section is refused: ship writes it
// (R26).
func TestShipVerifiesClauses(t *testing.T) {
	answer := `{"clause":"a.","met":true,"proof":"TestA","tests":"fit"}
{"clause":"b.","met":false,"proof":"no test\n\nreaches it","tests":"under: none"}
{"findings":0}`
	fs, vs, ok := findings(answer)
	if len(fs) != 0 || len(vs) != 2 || !ok {
		t.Fatalf("read %d findings, %d verdicts, %v; want 0, 2, true", len(fs), len(vs), ok)
	}
	clauses := []string{"a.", "b.", "c."}
	for _, tt := range []struct {
		name, section, unmet string
		despite              []string
	}{
		{"b not met, c not judged", "- met: a.: TestA; tests: fit\n- not met: b.: no test reaches it; tests: under: none\n- not judged: c.\n",
			"not met: b.: no test reaches it; tests: under: none\nnot judged: c.\n", nil},
		{"both declined", "- met: a.: TestA; tests: fit\n- declined, not met: b.: no test reaches it; tests: under: none: dk tests it by hand\n- declined, not judged: c.: a later bead\n",
			"", []string{"b.: dk tests it by hand", "c.: a later bead"}},
	} {
		section, unmet := Ship{Despite: tt.despite}.judged(clauses, vs)
		if section != tt.section || unmet != tt.unmet {
			t.Errorf("%s: got section %q, unmet %q; want %q, %q", tt.name, section, unmet, tt.section, tt.unmet)
		}
	}
	b := bead{ID: "x-1", Acceptance: "a."}
	if err := checkBody("- [x] a.\n\n## Pre-push review\n\nhaiku, $0.01: 0 findings, 0 fixed, 0 declined\n- met: a.\n", []bead{b}); err == nil || !strings.Contains(err.Error(), "ship writes it") {
		t.Errorf("a body with its own Pre-push review: got %v, want a refusal", err)
	}
	if err := checkBody("- [x] a.\n\nShip writes the `## Pre-push review` section.\n", []bead{b}); err != nil {
		t.Errorf("a body that names the section in prose: got %v, want none", err)
	}
}

// Ship pushes when the pre-push review judges a bead's clause met in its words
// without its trailing test name, and lists the verdict under the bead's
// words; a verdict on any other text leaves the clause not judged and stops
// the push (sdlc-6pf2).
func TestScenarioShipJudgesClauseWithoutTestName(t *testing.T) {
	const title = "feat: ship gates the push"
	setup := func(t *testing.T) (*world, string) {
		w, bead := gateWorld(t, `{"findings":0}`) // its answer judges "ship reviews first."
		w.bd("update", bead, "--acceptance", "ship reviews first. `TestShip`")
		return w, bead
	}
	pushed := func(w *world, bead string) bool {
		rev, _ := w.run(w.dir, "", "git", "--git-dir=origin.git", "rev-parse", "--verify", "-q", bead+"-gate")
		return rev == w.git("rev-parse", "HEAD")
	}
	t.Run("test name dropped", func(t *testing.T) {
		w, bead := setup(t)
		got, err := w.sdlc(shape, "ship", "--closes", bead, "--title", title)
		if err != nil || !pushed(w, bead) || strings.Contains(got, "not judged") {
			t.Fatalf("a verdict without the test name stopped the push: %v\n%s", err, got)
		}
		if c := w.calls(); !strings.Contains(c, "\n- met: ship reviews first. `TestShip`: TestShip; tests: fit\n") {
			t.Errorf("the body lacks the verdict under the bead's words; calls:\n%s", c)
		}
	})
	t.Run("other text", func(t *testing.T) {
		w, bead := setup(t)
		w.write("answer", `{"type":"result","total_cost_usd":0.12,"result":"{\"clause\":\"ship reviews\",\"met\":true,\"proof\":\"p\",\"tests\":\"fit\"}\n{\"findings\":0}"}`+"\n")
		got, err := w.sdlc(shape, "ship", "--closes", bead, "--title", title)
		if err == nil || pushed(w, bead) || !strings.Contains(got, "not judged: ship reviews first. `TestShip`") {
			t.Fatalf("a verdict on other text did not stop the push: %v\n%s", err, got)
		}
	})
}

// A bead's clause may end in the test that proves it, and a pre-push review may
// judge the clause without that name: its verdict still counts, printed with
// the bead's words so a --despite can name them. A verdict on any other text
// leaves the clause not judged (sdlc-6pf2).
func TestShipMatchesVerdictWithoutTestName(t *testing.T) {
	met, notMet := true, false
	verdictOn := func(clause string, m *bool) []verdict {
		return []verdict{{Clause: clause, Met: m, Proof: "p", Tests: "fit"}}
	}
	const clause = "ship refuses. `TestA`"
	for _, tt := range []struct {
		name, clause, section, unmet string
		vs                           []verdict
		despite                      []string
	}{
		{"word for word", clause, "- met: ship refuses. `TestA`: p; tests: fit\n", "", verdictOn(clause, &met), nil},
		{"test name dropped", clause, "- met: ship refuses. `TestA`: p; tests: fit\n", "", verdictOn("ship refuses.", &met), nil},
		{"several test names dropped", "ship refuses. `TestA`, `TestB` `TestC`", "- met: ship refuses. `TestA`, `TestB` `TestC`: p; tests: fit\n", "", verdictOn("ship refuses.", &met), nil},
		{"dropped, not met", clause, "- not met: ship refuses. `TestA`: p; tests: fit\n", "not met: ship refuses. `TestA`: p; tests: fit\n", verdictOn("ship refuses.", &notMet), nil},
		{"dropped, not met, declined by the bead's words", clause, "- declined, not met: ship refuses. `TestA`: p; tests: fit: dk tests it\n", "", verdictOn("ship refuses.", &notMet), []string{clause + ": dk tests it"}},
		{"not met on the bare clause after met on the bead's words", clause, "- not met: ship refuses. `TestA`: p; tests: fit\n", "not met: ship refuses. `TestA`: p; tests: fit\n", append(verdictOn(clause, &met), verdictOn("ship refuses.", &notMet)...), nil},
		{"not met on the bead's words after met on the bare clause", clause, "- not met: ship refuses. `TestA`: p; tests: fit\n", "not met: ship refuses. `TestA`: p; tests: fit\n", append(verdictOn("ship refuses.", &met), verdictOn(clause, &notMet)...), nil},
		{"other text", clause, "- not judged: ship refuses. `TestA`\n", "not judged: ship refuses. `TestA`\n", verdictOn("ship refuses", &met), nil},
		{"another test named", clause, "- not judged: ship refuses. `TestA`\n", "not judged: ship refuses. `TestA`\n", verdictOn("ship refuses. `TestB`", &met), nil},
		{"a name mid-clause stays", "`TestA` fails first.", "- not judged: `TestA` fails first.\n", "not judged: `TestA` fails first.\n", verdictOn("fails first.", &met), nil},
		{"a clause that is only a test name", "`TestA`", "- not judged: `TestA`\n", "not judged: `TestA`\n", verdictOn("", &met), nil},
	} {
		section, unmet := Ship{Despite: tt.despite}.judged([]string{tt.clause}, tt.vs)
		if section != tt.section || unmet != tt.unmet {
			t.Errorf("%s: got section %q, unmet %q; want %q, %q", tt.name, section, unmet, tt.section, tt.unmet)
		}
	}
}

// Clause tests that run past clauseWait are stopped, and the ship goes
// ahead saying so (NFR-7).
func TestClauseTestsStopAtTheWait(t *testing.T) {
	dir := t.TempDir()
	if err := linkFake(dir, "go", "sleep 10"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	was := clauseWait
	clauseWait = 200 * time.Millisecond
	t.Cleanup(func() { clauseWait = was })
	start := time.Now()
	said, err := clauseTests(context.Background(), dir, []string{"TestSlow"})
	if err != nil || !strings.Contains(said, "did not finish in 200ms: stopped") || time.Since(start) > 5*time.Second {
		t.Errorf("got %q, %v after %s", said, err, time.Since(start))
	}
}

// A test is changed when a hunk's lines fall inside it, not when the hunk
// only follows it, as a -U0 header naming the func would say (sdlc-gtj.4).
func TestChangedTestsReadsHunkLines(t *testing.T) {
	dir := t.TempDir()
	src := "package main\n\nfunc TestA(t *testing.T) {\n\tt.Log(1)\n}\n\nfunc helper() {}\n\nfunc TestB(t *testing.T) {\n\tt.Log(2)\n}\nfunc TestC(t *testing.T) { t.Log(3) }\n\nfunc after() {\n}\n"
	if err := os.WriteFile(dir+"/x_test.go", []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	names := []string{"TestA", "TestB", "TestC"}
	for _, c := range []struct{ hunk, want string }{
		{"@@ -6,0 +7 @@ func TestA(t *testing.T) {", ""},
		{"@@ -4 +4 @@ func TestA(t *testing.T) {", "TestA"},
		{"@@ -10,2 +9,0 @@ func helper() {}", "TestB"},
		{"@@ -6,2 +5,0 @@ func TestA(t *testing.T) {", ""},
		{"@@ -9,0 +8 @@ func helper() {}", ""},
		{"@@ -15 +15 @@ func after() {", ""},
		{"@@ -0,0 +1,15 @@", "TestA TestB TestC"},
	} {
		got := changedTests(dir, "+++ b/x_test.go\n"+c.hunk+"\n", names)
		if strings.Join(got, " ") != c.want {
			t.Errorf("%s: got %v, want %q", c.hunk, got, c.want)
		}
	}
}

// A clause's test runs in the package that declares it, in any repo, not
// only in sdlc's own ./cmd/sdlc/.
func TestClauseTestsRunWhereTheTestLives(t *testing.T) {
	dir := t.TempDir()
	for f, src := range map[string]string{
		"go.mod":              "module example.com/x\n\ngo 1.24\n",
		"top_test.go":         "package x\n\nimport \"testing\"\n\nfunc TestTop(t *testing.T) {}\n",
		"inner/pkg/a_test.go": "package pkg\n\nimport \"testing\"\n\nfunc TestInner(t *testing.T) {}\n",
		".hidden/b_test.go":   "package b\n\nimport \"testing\"\n\nfunc TestInner(t *testing.T) {}\n",
		"sub/go.mod":          "module example.com/sub\n\ngo 1.24\n",
		"sub/c_test.go":       "package sub\n\nimport \"testing\"\n\nfunc TestInner(t *testing.T) {}\n",
		"zdup/d_test.go":      "package zdup\n\nimport \"testing\"\n\nfunc TestTwice(t *testing.T) { t.Fail() }\n",
		"dup2/e_test.go":      "package dup2\n\nimport \"testing\"\n\nfunc TestTwice(t *testing.T) {}\n",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, f)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, f), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := testDirs(dir, []string{"TestInner", "TestTop"}), []string{"./", "./inner/pkg/"}; !slices.Equal(got, want) {
		t.Errorf("testDirs = %v, want %v", got, want)
	}
	if got := testDirs(dir, []string{"TestNowhere"}); !slices.Equal(got, []string{"./..."}) {
		t.Errorf("testDirs for no match = %v, want ./...", got)
	}
	said, err := clauseTests(context.Background(), dir, []string{"TestInner", "TestTop"})
	if err != nil || !strings.Contains(said, "clause tests pass") {
		t.Errorf("got %q, %v", said, err)
	}
	// A name two packages declare fails when either copy fails.
	if said, err := clauseTests(context.Background(), dir, []string{"TestTwice"}); err == nil || !strings.Contains(err.Error(), "TestTwice") {
		t.Errorf("a failing copy shipped: %q, %v", said, err)
	}
}

// A FAIL for a name wins over a PASS for the same name, in either order,
// so a copy in another package can neither ship nor block a failing test.
func TestResultsFailWins(t *testing.T) {
	for _, out := range []string{
		"--- PASS: TestX (0.00s)\n--- FAIL: TestX (0.00s)\n",
		"--- FAIL: TestX (0.00s)\n--- PASS: TestX (0.00s)\n",
	} {
		if got := results(out)["TestX"]; got != "FAIL" {
			t.Errorf("results(%q) = %q, want FAIL", out, got)
		}
	}
}

// A re-push replaces the Pre-push review section and the Simplify section
// after it, and keeps what follows them; with no Simplify now, the old one
// goes.
func TestWithSection(t *testing.T) {
	const old = "Body.\n\n## Pre-push review\n\nhaiku, $0.01: 0 findings\n"
	const simple = "\n## Simplify\n\n- a.go:1 cut it\nsimplify, $0.02: 1 suggestions\n"
	const closes = "\nCloses: sdlc-1\n"
	tests := []struct {
		name, body, section, want string
	}{
		{"no section", "Body.\n", "new\n", ""},
		{"adds simplify", old + closes, "new\n" + simple, "Body.\n\n## Pre-push review\n\nnew\n" + simple + closes},
		{"replaces simplify", old + simple + closes, "new\n" + simple, "Body.\n\n## Pre-push review\n\nnew\n" + simple + closes},
		{"drops simplify", old + simple + closes, "new\n", "Body.\n\n## Pre-push review\n\nnew\n" + closes},
		{"at the end", old + simple, "new\n", "Body.\n\n## Pre-push review\n\nnew\n"},
	}
	for _, tt := range tests {
		if got := withSection(tt.body, tt.section); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// agy reads beside Claude only on a medium or high diff, and only while the
// rotation names it: neither case reaches a git command or agy.
func TestPairedReadOnlyMediumOrHigh(t *testing.T) {
	was := rotation
	t.Cleanup(func() { rotation = was })
	for _, tt := range []struct {
		name, rating string
		rotation     []bot
	}{
		{"none", "none: x", []bot{agy}},
		{"low", "low: x", []bot{agy}},
		{"unrated", "", []bot{agy}},
		{"medium, off the rotation", "medium: x", []bot{cubic}},
		{"high, off the rotation", "high: x", nil},
	} {
		rotation = tt.rotation
		if got := pairedRead(t.Context(), "b", "", reading{rating: tt.rating}, ""); got != "" {
			t.Errorf("%s: got %q", tt.name, got)
		}
	}
}
