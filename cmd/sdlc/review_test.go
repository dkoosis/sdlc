package main

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	gotoken "go/token"
	"io"
	"maps"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// by is a comment or a review from login, made now.
func by(login, body string) say {
	s := say{Body: body, At: time.Now()}
	s.Author.Login = login
	return s
}

// rotating has the bots take turns for the rest of t, as they did before
// dk emptied the rotation, so the rules for turns stay tested.
func rotating(t *testing.T) {
	old := rotation
	rotation = []bot{cubic, codex, copilot}
	t.Cleanup(func() { rotation = old })
}

// The rotation is the bots its file names, in its order, each once, and no file is
// no bot (sdlc-b18).
func TestReadRotation(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	if got := readRotation(); len(got) != 0 {
		t.Errorf("no file: got %v, want no bot", got)
	}
	must(t, os.MkdirAll(stateDir(), 0o755))
	must(t, os.WriteFile(rotationFile(), []byte("copilot\nsurmado\n cubic \ncopilot\n"), 0o644))
	var names []string
	for _, b := range readRotation() {
		names = append(names, b.name)
	}
	if strings.Join(names, " ") != "copilot cubic" {
		t.Errorf("got %v, want copilot cubic", names)
	}
}

// posted is the Claude reviewer's review, posted from dk's login.
var posted = by("dkoosis", "Review: claude/sonnet\n\nnone found")

// The Claude reviewer stands in only when no bot is free, one
// reviewer per PR, and is named by its review's first line, not the login.
func TestAwaitsClaude(t *testing.T) {
	rotating(t)
	all := map[string]bool{"cubic": true, "codex": true, "copilot": true}
	high := pr{Number: 3, Rating: dkHigh, Score: at(0.5), Files: []file{{Path: "cmd/sdlc/next.go", Additions: 60}}}
	with := func(p pr, reviews ...say) pr { p.Reviews = reviews; return p }
	tests := []struct {
		name, want string
		pr         pr
		benched    map[string]bool
	}{
		{"a bot free: the bot", "cubic", high, nil},
		{"every bot benched: claude", "claude", high, all},
		{"every bot benched, claude's review on it: no one", "", with(high, posted), all},
		{"claude's review on it, a bot free again: no one", "", with(high, posted), nil},
		{"every bot benched, dk's own review: still claude", "claude", with(high, by("dkoosis", "LGTM")), all},
		{"every bot benched, claude's mark from another login: still claude", "claude", with(high, by("someone", "Review: claude/sonnet\n\nnone found")), all},
	}
	for _, tt := range tests {
		if b, asked, ok := awaits(tt.pr, tt.benched, time.Now()); b.name != tt.want || asked || ok != (tt.want != "") {
			t.Errorf("%s: got %q asked=%v ok=%v, want %q", tt.name, b.name, asked, ok, tt.want)
		}
	}
	rotation = nil
	if b, asked, ok := awaits(high, nil, time.Now()); b.name != "claude" || asked || !ok {
		t.Errorf("no bot in the rotation: got %q asked=%v ok=%v, want claude", b.name, asked, ok)
	}
	if got := reviewedBy(with(high, posted)); got != "claude" {
		t.Errorf("reviewedBy: got %q, want claude", got)
	}
	if got := reviewStep(high, claude, false).do; got != "post the Claude review on #3: sdlc review --pr 3" {
		t.Errorf("the step for a missing Claude review: %q", got)
	}
}

// prePushBody is a body sdlc ship opened, with its Pre-push review section.
const prePushBody = "Did it.\n\n## Pre-push review\n\nsonnet, $0.24: 0 findings, 0 fixed, 0 declined\n"

// at is a score.
func at(s float64) *float64 { return &s }

// The routing table, one row per rule: whether a change gets a bot follows
// its rule changes, lines of code and test cuts, not who has budget; which bot is
// the PR number's turn in the rotation, among the bots not benched.
func TestReviewer(t *testing.T) {
	rotating(t)
	writeQuotas(t) // no bot under pace: medium rows get no bot (TestReviewerHeadroom)
	code := func(lines int) []file { return []file{{Path: "cmd/sdlc/next.go", Additions: lines}} }
	cuts := []file{{Path: "cmd/sdlc/next_test.go", Deletions: 5}}
	all := map[string]bool{"cubic": true, "codex": true, "copilot": true}
	tests := []struct {
		name    string
		pr      pr
		benched map[string]bool
		want    string
	}{
		{"markdown only: no one", pr{Score: at(0.9), Files: []file{{Path: "README.md", Additions: 400}}}, nil, ""},
		{"tests only: no one", pr{Files: []file{{Path: "cmd/sdlc/next_test.go", Additions: 400}}}, nil, ""},
		{"only deletes test lines, medium: claude, not a bot", pr{Number: 1, Files: cuts}, nil, "claude"},
		{"only deletes TypeScript test lines: claude", pr{Number: 1, Files: []file{{Path: "web/app.test.ts", Deletions: 5}}}, nil, "claude"},
		{"only rewrites testdata: claude", pr{Number: 1, Files: []file{{Path: "cmd/x/testdata/out.golden", Additions: 2, Deletions: 2}}}, nil, "claude"},
		{"small, deletes test lines, medium: claude", pr{Number: 2, Score: at(0.1), Files: append(code(24), cuts...)}, nil, "claude"},
		{"low and small: no one", pr{Score: at(0.1), Files: code(24)}, nil, ""},
		{"low: claude, not a bot", pr{Number: 4, Score: at(0.1), Files: code(25)}, nil, "claude"},
		{"medium: claude, not a bot", pr{Number: 4, Score: at(0.3), Files: code(101)}, nil, "claude"},
		{"high, PR 3: cubic's turn", pr{Number: 3, Rating: dkHigh, Files: code(3)}, nil, "cubic"},
		{"high, PR 4: codex's turn", pr{Number: 4, Rating: dkHigh, Files: code(3)}, nil, "codex"},
		{"high, PR 5: copilot's turn, then dk", pr{Number: 5, Rating: dkHigh, Files: code(3)}, nil, "copilot"},
		{"high, codex benched: the two left take turns", pr{Number: 4, Rating: dkHigh, Files: code(3)}, map[string]bool{"codex": true}, "cubic"},
		{"high, codex benched: copilot on the next", pr{Number: 5, Rating: dkHigh, Files: code(3)}, map[string]bool{"codex": true}, "copilot"},
		{"high, cubic benched: codex on cubic's turn", pr{Number: 6, Rating: dkHigh, Files: code(3)}, map[string]bool{"cubic": true}, "codex"},
		{"high, cubic and codex benched: copilot on its own", pr{Number: 4, Rating: dkHigh, Files: code(3)}, map[string]bool{"cubic": true, "codex": true}, "copilot"},
		{"high, every bot benched: claude, then dk", pr{Number: 5, Rating: dkHigh, Files: code(3)}, all, "claude"},
		{"low, every bot benched: claude", pr{Number: 3, Score: at(0.1), Files: code(25)}, all, "claude"},
		{"low and small, every bot benched: no one", pr{Score: at(0.1), Files: code(24)}, all, ""},
		{"a rule, markdown only, every bot benched: no bot", pr{Rules: "R9 in SPEC.md", Files: []file{{Path: "SPEC.md", Additions: 40}}}, all, ""},
		{"a rule, markdown only: no bot", pr{Rules: "R9 in SPEC.md", Files: []file{{Path: "SPEC.md", Additions: 40}}}, nil, ""},
		{"SPEC.md with no rule changed: no one", pr{Files: []file{{Path: "SPEC.md", Additions: 40}}}, nil, ""},
		{"on dk's row, with code: the PR's turn", pr{Number: 7, Files: []file{{Path: "Makefile", Additions: 4}}}, nil, "codex"},
		{"no score, with code: medium, claude", pr{Number: 4, Files: code(400)}, nil, "claude"},
		{"low, pre-push review: no one", pr{Number: 4, Score: at(0.1), Files: code(25), Body: prePushBody}, nil, ""},
		{"medium, pre-push review: no one", pr{Number: 4, Score: at(0.3), Files: code(101), Body: prePushBody}, nil, ""},
		{"medium, pre-push named only in prose: claude", pr{Number: 4, Score: at(0.3), Files: code(101), Body: "Ship writes the ## Pre-push review section."}, nil, "claude"},
		{"medium, pre-push review did not run: claude", pr{Number: 4, Score: at(0.3), Files: code(101), Body: "Did it.\n\n## Pre-push review\n\nreview did not run: claude printed no findings to read\nrated medium\n"}, nil, "claude"},
		{"medium, pre-push review, CRLF body: no one", pr{Number: 4, Score: at(0.3), Files: code(101), Body: strings.ReplaceAll(prePushBody, "\n", "\r\n")}, nil, ""},
		{"high, pre-push review: still the PR's turn", pr{Number: 3, Rating: dkHigh, Files: code(3), Body: prePushBody}, nil, "cubic"},
		{"no score, no code: no one", pr{Files: []file{{Path: "README.md", Additions: 400}}}, nil, ""},
	}
	for _, tt := range tests {
		if got := reviewer(tt.pr, tt.benched); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
	// What dk reviews whatever the score; a directory counts only at the root.
	// SPEC.md and AGENTS.md are his only by a changed rule (TestRules).
	for path, want := range map[string]bool{"SPEC.md": false, "AGENTS.md": false, "CLAUDE.md": true, "hooks/hooks.json": true, "bin/sdlc": true, ".github/workflows/check.yml": true,
		"Makefile": true, "cmd/cc/main.go": false, "docs/.claude/x": false, ".claude-plugin/plugin.json": false} {
		if got := (pr{Files: []file{{Path: path, Additions: 1}}}).level() == "high"; got != want {
			t.Errorf("%s: high is %v, want %v", path, got, want)
		}
	}
}

// A medium PR goes to a bot under pace, by its number's turn among those
// with headroom, before the pre-push review stands as its review; one asked
// keeps it once its headroom goes, until it is benched (sdlc-7uxt).
func TestReviewerHeadroom(t *testing.T) {
	rotating(t)
	reset := time.Now().Add(24 * time.Hour).Format(time.RFC3339)
	line := func(name, used string) string {
		return strings.Join([]string{name, "usable", "", "why", time.Now().Format(time.RFC3339), used, reset, "page", "604800"}, "\t")
	}
	medium := pr{Number: 4, Score: at(0.3), Files: []file{{Path: "cmd/sdlc/next.go", Additions: 101}}, Body: prePushBody}
	asked := medium
	asked.Comments = []say{by("dkoosis", cubic.ask)}
	highPR := func(n int) pr { h := medium; h.Number, h.Rating = n, dkHigh; return h }
	highAsked := highPR(4)
	highAsked.Comments = []say{by("dkoosis", cubic.ask)}
	low := medium
	low.Score = at(0.1)
	low.Files = []file{{Path: "cmd/sdlc/next.go", Additions: 30}}
	tests := []struct {
		name    string
		quotas  []string
		pr      pr
		benched map[string]bool
		want    string
	}{
		{"no headroom: the pre-push review stands", nil, medium, nil, ""},
		{"cubic and codex under pace, PR 4: cubic's turn of two", []string{line("cubic", "0.1"), line("codex", "0"), line("copilot", "0.99")}, medium, nil, "cubic"},
		{"cubic under pace but benched: codex", []string{line("cubic", "0.1"), line("codex", "0")}, medium, map[string]bool{"cubic": true}, "codex"},
		{"cubic asked, no headroom left: still cubic", nil, asked, nil, "cubic"},
		{"cubic asked, then benched, no headroom: the pre-push review stands", nil, asked, map[string]bool{"cubic": true}, ""},
		{"low, codex under pace: the pre-push review stands", []string{line("codex", "0")}, low, nil, ""},
		{"high, codex under pace, cubic ahead, PR 4: codex", []string{line("cubic", "0.99"), line("codex", "0")}, highPR(4), nil, "codex"},
		{"high, codex under pace, cubic ahead, PR 5: codex", []string{line("cubic", "0.99"), line("codex", "0")}, highPR(5), nil, "codex"},
		{"high, cubic asked, codex under pace: still cubic", []string{line("codex", "0")}, highAsked, nil, "cubic"},
		{"high, none under pace: a bot not benched", []string{line("cubic", "0.99")}, highPR(4), map[string]bool{"codex": true}, "cubic"},
	}
	for _, tt := range tests {
		writeQuotas(t, tt.quotas...)
		if got := reviewer(tt.pr, tt.benched); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
	// cubic asked three hours ago and silent, none other under pace: the
	// PR awaits no one, and its pre-push review stands
	writeQuotas(t)
	silent := medium
	silent.Comments = []say{{Body: cubic.ask, At: time.Now().Add(-3 * time.Hour)}}
	if b, asked, ok := awaits(silent, nil, time.Now()); ok || asked || b.name != "" {
		t.Errorf("a silent bot on a medium PR: got %q asked=%v ok=%v, want no one", b.name, asked, ok)
	}
}

// The rating a PR carries: one of four levels, each with its reason.
func TestRate(t *testing.T) {
	code := func(lines int) []file { return []file{{Path: "cmd/sdlc/next.go", Additions: lines}} }
	for want, p := range map[string]pr{
		// a rule change rates on its code; dk reads it after the merge (rulesSince)
		"none: it changes R16 in SPEC.md; snipe scores it 0.10 and it changes 10 lines of code":                             {Rules: "R16 in SPEC.md", Score: at(0.1), Files: append(code(10), file{Path: "SPEC.md", Additions: 1})},
		"low: it changes R16 in SPEC.md; snipe scores it 0.10 and it changes 50 lines of code":                              {Rules: "R16 in SPEC.md", Score: at(0.1), Files: append(code(50), file{Path: "SPEC.md", Additions: 1})},
		"none: it changes a rule in AGENTS.md; snipe scores it 0.10 and it changes 3 lines of code":                         {Rules: "a rule in AGENTS.md", Score: at(0.1), Files: append(code(3), file{Path: "AGENTS.md", Additions: 1})},
		"high: it changes Makefile, which only dk reviews; snipe scores it 0.10 and it changes 4 lines of code":             {Rules: "R16 in SPEC.md", Score: at(0.1), Files: append(code(3), file{Path: "Makefile", Additions: 1})},
		"high: it changes CLAUDE.md, which only dk reviews":                                                                 {Score: at(0.1), Files: []file{{Path: "CLAUDE.md", Additions: 1}}},
		"none: snipe scores it 0.10 and it changes 0 lines of code":                                                         {Score: at(0.1), Files: []file{{Path: "SPEC.md", Additions: 1}}},
		"none: snipe scores it 0.90 and it changes 3 lines of code":                                                         {Score: at(0.9), Files: code(3)},
		"none: snipe scores it 0.10 and it changes 24 lines of code":                                                        {Score: at(0.1), Files: code(24)},
		"low: snipe scores it 0.10 and it changes 25 lines of code":                                                         {Score: at(0.1), Files: code(25)},
		"low: snipe scores it 0.10 and it changes 100 lines of code":                                                        {Score: at(0.1), Files: code(100)},
		"medium: snipe scores it 0.10 and it changes 101 lines of code":                                                     {Score: at(0.1), Files: code(101)},
		"medium: snipe scores it 0.10 and it changes 10 lines of code, and it deletes test lines":                           {Score: at(0.1), Files: append(code(10), file{Path: "cmd/sdlc/next_test.go", Deletions: 1})},
		"none: snipe could not score it (no index) and it changes 9 lines of code":                                          {Unscored: "no index", Files: code(9)},
		"low: snipe could not score it (no index) and it changes 30 lines of code":                                          {Unscored: "no index", Files: code(30)},
		"none: snipe could not score it (no index) and it changes 0 lines of code":                                          {Unscored: "no index", Files: []file{{Path: "README.md", Additions: 9}}},
		"none: snipe scores it 0.10 and it changes 3 lines of code":                                                         {Leaf: true, Score: at(0.1), Files: append(code(3), file{Path: "docs/module-map.yaml", Additions: 5})},
		"high: it changes docs/module-map.yaml, which only dk reviews; snipe scores it 0.10 and it changes 2 lines of code": {Score: at(0.1), Files: append(code(2), file{Path: "docs/module-map.yaml", Additions: 5})},
	} {
		if level, why := rate(p); level+": "+why != want {
			t.Errorf("got %q, want %q", level+": "+why, want)
		}
	}
	// GitHub keeps 140 runes of the rating, so a long path is cut, not the score
	long := pr{Score: at(0.41), Files: append(code(10), file{Path: ".github/workflows/check-command-line-interface-compatibility-on-supported-platforms.yml", Additions: 3})}
	if level, why := rate(long); len([]rune(level+": "+why)) > statusLen || !strings.HasSuffix(why, ", which only dk reviews; snipe scores it 0.41 and it changes 13 lines of code") {
		t.Errorf("a long path lost the score: %q", why)
	}
}

// A rule is a numbered rule or question line or a bullet in SPEC.md, or a
// bullet in AGENTS.md; a Check line, prose or README beside them is not
// (sdlc-sow.29: #197 reached dk for the metric sentence alone).
func TestRules(t *testing.T) {
	for diff, want := range map[string]string{
		"": "",
		"+++ b/SPEC.md\n@@ -1 +1 @@\n-Check: `TestA`.\n+Check: `TestA` and `TestB`.\n":               "",
		"+++ b/SPEC.md\n@@ -1 +1 @@\n-**R9.** Old.\n+**R9.** New.\n":                                 "R9 in SPEC.md",
		"+++ b/SPEC.md\n@@ -1 +1 @@\n+**Q3.** Why?\n-**R9.** Old.\n+**R9.** New.\n+**R11.** Also.\n": "Q3, R9 and R11 in SPEC.md",
		"+++ b/AGENTS.md\n@@ -1 +1 @@\n-The metric: old.\n+The metric: new.\n":                       "",
		"+++ b/AGENTS.md\n@@ -1 +1 @@\n-- Least code.\n+- Least code that does the job.\n":           "a rule in AGENTS.md",
		"+++ b/SPEC.md\n@@ -1 +1 @@\n+**R9.** New.\n+++ b/AGENTS.md\n@@ -1 +1 @@\n+- Be brief.\n":    "R9 in SPEC.md and a rule in AGENTS.md",
		"+++ b/SPEC.md\n@@ -1 +1 @@\n-- low: old.\n+- low: new.\n":                                   "a rule in SPEC.md",
		"+++ b/SPEC.md\n@@ -1 +1 @@\n-**R9.** Old.\n+**R9.** New.\n+- A bullet.\n":                   "R9 in SPEC.md",
		"--- a/SPEC.md\n+++ /dev/null\n@@ -1 +0,0 @@\n-**R9.** Old.\n":                               "R9 in SPEC.md",
	} {
		if got := rulesIn(diff); got != want {
			t.Errorf("%q: got %q, want %q", diff, got, want)
		}
	}
}

// A diff that only adds module-map entries with mayImport [] adds leaves;
// one that removes a line or lets an entry import a package moves a wall
// (sdlc-ro8: #563 reached dk for a leaf alone).
func TestLeavesOnly(t *testing.T) {
	const head = "+++ b/docs/module-map.yaml\n@@ -40,0 +41,5 @@\n"
	leaf := "+\n+  - path: internal/x\n+    owns: \"x\"\n+    doesNotKnow: \"y\"\n+    mayImport: []\n"
	for diff, want := range map[string]bool{
		"":          false,
		head + leaf: true,
		"+++ b/SPEC.md\n@@ -1 +1 @@\n+**R9.** New.\n" + head + leaf:                     true,
		head + "+  - path: internal/x\n+    mayImport: [internal/nug]\n":                false,
		head + leaf + "@@ -9 +9 @@\n-    mayImport: []\n+    mayImport: [internal/x]\n": false,
		head + "+  - path: internal/x\n+    owns: \"x\"\n":                              false,
		head + "+patterns:\n" + leaf:                                                    false,
	} {
		if got := leavesOnly(diff); got != want {
			t.Errorf("%q: got %v, want %v", diff, got, want)
		}
	}
}

// A bot's review is a review object from its login, or codex's comment that
// it found nothing. Its other comments are not: an out-of-budget notice or
// codex's running summary must not pass.
func TestAwaits(t *testing.T) {
	rotating(t)
	high := pr{Rating: dkHigh, Score: at(0.5), Files: []file{{Path: "cmd/sdlc/next.go", Additions: 60}}}
	with := func(comments, reviews []say) pr {
		p := high
		p.Comments, p.Reviews = comments, reviews
		return p
	}
	ask := by("dkoosis", cubic.ask)
	// turn is a PR on copilot's turn, with the reviewers requested and the
	// reviews left.
	turn := func(requested []string, reviews []say) pr {
		p := with(nil, reviews)
		p.Number = 5
		for _, login := range requested {
			p.ReviewRequests = append(p.ReviewRequests, struct {
				Login string `json:"login"`
			}{login})
		}
		return p
	}
	tests := []struct {
		name      string
		pr        pr
		wantBot   string
		wantAsked bool
	}{
		{"not asked", high, "cubic", false},
		{"asked", with([]say{ask}, nil), "cubic", true},
		{"the bot commented: still waiting", with([]say{ask, by(cubic.login, "cubic can't start this review")}, nil), "cubic", true},
		{"the bot reviewed: no one", with([]say{ask}, []say{by(cubic.login, "")}), "", false},
		{"codex found nothing: no one", with([]say{by(codex.login, "Codex Review: Didn't find any major issues. Swish!")}, nil), "", false},
		{"codex is running: still the bot", with([]say{ask, by(codex.login, "<!-- codex-pull-request-review-summary -->\n## Codex Review Summary")}, nil), "cubic", true},
		{"another bot reviewed: no one", with(nil, []say{by(codex.login, "")}), "", false},
		{"dk reviewed: still the bot", with(nil, []say{by("dkoosis", "")}), "cubic", false},
		{"copilot's turn, not asked", turn(nil, nil), "copilot", false},
		{"copilot requested: asked", turn([]string{copilot.login}, nil), "copilot", true},
		{"copilot reviewed: no one", turn(nil, []say{by(copilot.login, "## Pull Request Overview")}), "", false},
		{"copilot refused for quota: asked, still the bot", turn(nil, []say{by(copilot.login, "Copilot was unable to review this pull request because you have exceeded your quota.")}), "copilot", true},
		{"copilot hit an error: asked, still the bot", turn(nil, []say{by(copilot.login, "Copilot encountered an error and was unable to review this pull request.")}), "copilot", true},
	}
	for _, tt := range tests {
		b, asked, ok := awaits(tt.pr, nil, time.Now())
		if b.name != tt.wantBot || asked != tt.wantAsked || ok != (tt.wantBot != "") {
			t.Errorf("%s: got %q asked=%v ok=%v", tt.name, b.name, asked, ok)
		}
	}
}

// Codex's no-issues receipt is its review, bare or behind its receipt
// marker; its summary comment is not (sdlc-sow.27).
func TestReviewedByCodex(t *testing.T) {
	tests := []struct{ body, want string }{
		{"<!-- codex-review-receipt:v1 -->\n\nCodex Review: Didn't find any major issues. Swish!", "codex"},
		{"Codex Review: Didn't find any major issues. Swish!", "codex"},
		{"<!-- codex-pull-request-review-summary -->\n## Codex Review Summary", ""},
	}
	for _, tt := range tests {
		if got := reviewedBy(pr{Comments: []say{by(codex.login, tt.body)}}); got != tt.want {
			t.Errorf("reviewedBy(%q) = %q, want %q", tt.body, got, tt.want)
		}
	}
}

// A bot asked over 20 minutes ago that has not reviewed is passed over for
// the next in turn, whatever it said there, each bot in turn, and with none
// left the PR awaits no one; a bot asked and not yet overdue is waited on
// though a bench has moved the PR's turn. Its silence benches it for four
// hours past overdue, with why, and an old ask benches no one (sdlc-sow.31).
func TestSilenceBenches(t *testing.T) {
	rotating(t)
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	now := time.Date(2026, 10, 12, 12, 0, 0, 0, time.Local)
	ago := func(login, body string, d time.Duration) say {
		s := by(login, body)
		s.At = now.Add(-d)
		return s
	}
	with := func(comments ...say) pr {
		return pr{Rating: dkHigh, Score: at(0.5), Files: []file{{Path: "cmd/sdlc/next.go", Additions: 60}}, Comments: comments}
	}
	tests := []struct {
		name      string
		pr        pr
		benched   map[string]bool
		wantBot   string
		wantAsked bool
	}{
		{"asked 10m ago: wait for it", with(ago("dkoosis", cubic.ask, 10*time.Minute)), nil, "cubic", true},
		{"asked 3h ago, silent: the next in turn, not yet asked", with(ago("dkoosis", cubic.ask, 3*time.Hour)), nil, "codex", false},
		{"asked 3h ago, it replied with no review: the next in turn", with(ago("dkoosis", cubic.ask, 3*time.Hour), ago(cubic.login, "<!-- new-marker -->\nLooks fine", 2*time.Hour)), nil, "codex", false},
		{"the next asked 3h ago and silent too: the one after", with(ago("dkoosis", cubic.ask, 6*time.Hour), ago("dkoosis", codex.ask, 3*time.Hour)), nil, "copilot", false},
		{"the next in turn benched: the one after it", with(ago("dkoosis", cubic.ask, 3*time.Hour)), map[string]bool{"codex": true}, "copilot", false},
		{"codex asked 10m ago, off its turn: wait for it", with(ago("dkoosis", codex.ask, 10*time.Minute)), nil, "codex", true},
	}
	for _, tt := range tests {
		b, asked, ok := awaits(tt.pr, tt.benched, now)
		if b.name != tt.wantBot || asked != tt.wantAsked || !ok {
			t.Errorf("%s: got %q asked=%v ok=%v", tt.name, b.name, asked, ok)
		}
	}
	if b, asked, ok := awaits(with(ago("dkoosis", cubic.ask, 3*time.Hour)), map[string]bool{"codex": true, "copilot": true}, now); b.name != claude.name || asked || !ok {
		t.Errorf("every other bot benched: got %q asked=%v ok=%v, want claude, not asked", b.name, asked, ok)
	}
	if data, err := os.ReadFile(benchFile()); err == nil {
		t.Errorf("awaits benched a bot: %q", data)
	}
	p := with(ago("dkoosis", codex.ask, 3*time.Hour), ago(codex.login, "<!-- codex-review-receipt:v2 -->\nAll good", 2*time.Hour))
	p.Number, p.URL = 507, "https://github.com/dkoosis/mnemd/pull/507"
	got := benchSilences(p, now)
	want := `codex benched until 2026-10-12 13:20 (has not reviewed mnemd#507 since it was asked on Oct 12 at 09:00; it said "All good")`
	if len(got) != 1 || got[0].String() != want || !benched(now)["codex"] {
		t.Errorf("a silence benches the bot:\n got %v\nwant %q", got, want)
	}
	if benched(now.Add(80 * time.Minute))["codex"] {
		t.Error("a silence bench outlasts its four hours")
	}
	must(t, os.Remove(benchFile()))
	if got := benchSilences(with(ago("dkoosis", codex.ask, 30*time.Hour)), now); len(got) != 0 {
		t.Errorf("an ask from yesterday benches no one today: %v", got)
	}
	// an ask late yesterday, seen silent after midnight, is benched to four
	// hours past overdue, across the day's turn
	late := time.Date(2026, 10, 13, 0, 15, 0, 0, time.Local) // a bench day is a local day, as time.Now is
	asked := by("dkoosis", codex.ask)
	asked.At = late.Add(-3 * time.Hour)
	if got := benchSilences(with(asked), late); len(got) != 1 || got[0].until != "2026-10-13 01:35" || !benched(late)["codex"] {
		t.Errorf("a silence seen past midnight does not bench: %v", got)
	}
	must(t, os.Remove(benchFile()))
	// a reply as a review object, as copilot's error is, is quoted too
	p = with()
	p.Requested = now.Add(-3 * time.Hour)
	var refusal say
	must(t, decode(`{"author":{"login":"`+copilot.login+`"},"body":"Copilot encountered an error and was unable to review this pull request.","submittedAt":"`+now.Add(-2*time.Hour).Format(time.RFC3339)+`"}`, &refusal))
	p.Reviews = []say{refusal}
	if got := silences(p, now); len(got) != 1 || !strings.HasSuffix(got[0].why, `; it said "Copilot encountered an error and was unable to review this pull request."`) {
		t.Errorf("copilot's review-object reply is not quoted: %v", got)
	}
}

// A reviewer is benched until its day; a day that has come frees it.
func TestBenched(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	now := time.Date(2026, 10, 2, 12, 0, 0, 0, time.UTC)
	if got := benched(now); len(got) != 0 {
		t.Errorf("no file: got %v", got)
	}
	if err := os.MkdirAll(filepath.Join(dir, "sdlc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(benchFile(), []byte("cubic\t2026-10-23\tmonthly limit\ncodex\t2026-10-02\ncopilot\t2026-11-01\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := benched(now); !got["cubic"] || got["codex"] || !got["copilot"] {
		t.Errorf("got %v, want cubic, and copilot by a line with no why", got)
	}
	if got := benches(now); len(got) != 2 || got[0].String() != "cubic benched until 2026-10-23 (monthly limit)" {
		t.Errorf("got %v, want cubic with its reason", got)
	}
}

// snipe risk's JSON as its contract shows it; a degraded one merges on green CI, and the banner says why.
// A bot's own limit notice on a PR benches it until the day the notice
// names, or a default, with the notice's first line; a later bench is
// never shortened, and anyone else quoting a notice benches no one.
func TestBenchNotices(t *testing.T) {
	now := time.Date(2026, 10, 13, 12, 0, 0, 0, time.UTC)
	cubicSays := "cubic can't start this review because your workspace has reached its monthly review limit.\n\nReviews resume on 23 October 2026."
	codexSays := "You have reached your Codex usage limits for code reviews. Try again later."
	from := func(login, body string, at time.Time) say {
		s := by(login, body)
		s.At = at
		return s
	}
	tests := []struct {
		name, file string
		pr         pr
		want       string
	}{
		{"cubic names its day", "", pr{Comments: []say{from(cubic.login, cubicSays, now)}},
			"cubic\t2026-10-23\tcubic can't start this review because your workspace has reached its monthly review limit.\tlimit\n"},
		{"codex names none: 7 days from its comment", "", pr{Comments: []say{from(codex.login, codexSays, now.AddDate(0, 0, -3))}},
			"codex\t2026-10-17\t" + codexSays + "\tlimit\n"},
		{"copilot's refusal for quota: the 1st of next month", "", pr{Reviews: []say{from(copilot.login, "Copilot was unable to review this pull request because the user has exceeded their premium request quota.", now)}},
			"copilot\t2026-11-01\tCopilot was unable to review this pull request because the user has exceeded their premium request quota.\tlimit\n"},
		{"anyone else quoting it: no one", "", pr{Comments: []say{from("dkoosis", "> "+cubicSays, now), from(codex.login, "> "+cubicSays, now)}}, ""},
		{"a notice whose day has come: no one", "", pr{Comments: []say{from(codex.login, codexSays, now.AddDate(0, 0, -8))}}, ""},
		{"a later bench is not shortened", "codex\t2026-12-01\n", pr{Comments: []say{from(codex.login, codexSays, now)}}, "codex\t2026-12-01\n"},
		{"an earlier one is replaced, others kept", "codex\t2026-10-14\ncubic\t2026-10-30\n", pr{Comments: []say{from(codex.login, codexSays, now)}},
			"cubic\t2026-10-30\t\tlimit\ncodex\t2026-10-20\t" + codexSays + "\tlimit\n"},
	}
	for _, tt := range tests {
		dir := t.TempDir()
		t.Setenv("XDG_STATE_HOME", dir)
		if tt.file != "" {
			must(t, os.MkdirAll(filepath.Join(dir, "sdlc"), 0o755))
			must(t, os.WriteFile(benchFile(), []byte(tt.file), 0o644))
		}
		benchNotices(tt.pr, now)
		if got, _ := os.ReadFile(benchFile()); string(got) != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestRisk(t *testing.T) {
	rotating(t)
	s, _ := risk(`{"results":[{"score":0.351,"factors":{"reach":0.222},"degraded":false}]}`)
	p := pr{Number: 9, Title: "feat: x", Checks: []check{{State: "SUCCESS"}}, Files: []file{{Path: "x.go", Additions: 60}}}
	p.Score, p.Unscored = risk(`{"results":[{"score":null,"degraded":true,"note":"index is stale"}]}`)
	if got, _ := prNext([]pr{p}, nil); s == nil || *s != 0.351 || p.Score != nil || !strings.HasPrefix(got.do, "post the Claude review on #9") || !strings.Contains(got.why, "snipe could not score it (index is stale)") {
		t.Errorf("got %v %v, %q, %q", s, p.Score, got.do, got.why)
	}
}

// The banner says when a bot is benched, by its vendor or its notice or
// its silence on a PR, so a bot that stops reviewing is seen the same day;
// a silence no sweep has benched yet is said all the same, once.
func TestReviewNotes(t *testing.T) {
	rotating(t)
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	now := time.Date(2026, 10, 12, 12, 0, 0, 0, time.Local)
	medium := pr{Number: 6, Score: at(0.3), Files: []file{{Path: "cmd/x.go", Additions: 60}}}
	asked := func(ago time.Duration, more ...say) pr {
		p := medium
		ask := by("dkoosis", cubic.ask)
		ask.At = now.Add(-ago)
		p.Comments = append([]say{ask}, more...)
		return p
	}
	if got, _ := reviewNotes([]pr{medium, asked(10 * time.Minute)}, now); len(got) != 0 {
		t.Errorf("not asked, or asked within 20 minutes: got %q", got)
	}
	got, _ := reviewNotes([]pr{asked(3*time.Hour, by(cubic.login, "<!-- x -->\nYou have used your monthly review quota.\nUpgrade."))}, now)
	if want := `cubic benched until 2026-10-12 13:20 (has not reviewed #6 since it was asked on Oct 12 at 09:00; it said "You have used your monthly review quota."): sdlc asks the next bot in turn until then`; len(got) != 1 || got[0] != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if !benched(now)["cubic"] {
		t.Error("the banner said cubic is benched but did not bench it, so the next step still routes PRs to it")
	}
	must(t, os.Remove(benchFile()))
	// Shown once, the silence is not noted again, an hour later or once a
	// sweep has benched the bot for it (sdlc-sow.17).
	quiet := asked(3 * time.Hour)
	if got, ack := reviewNotes([]pr{quiet}, now); len(got) != 1 {
		t.Errorf("first banner: got %q", got)
	} else {
		ack(nil)
	}
	if got, ack := reviewNotes([]pr{quiet}, now.Add(time.Hour)); len(got) != 0 {
		t.Errorf("an hour later: got %q", got)
	} else {
		ack(nil)
	}
	benchSilences(quiet, now)
	if got, ack := reviewNotes(nil, now.Add(time.Hour)); len(got) != 0 {
		t.Errorf("benched as the banner said: got %q", got)
	} else {
		ack(nil)
	}
	writeSeen(nil)
	if err := os.WriteFile(benchFile(), []byte("cubic\t2026-10-23\ncodex\t2026-10-01\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, _ = reviewNotes(nil, now)
	if len(got) != 1 || !strings.HasPrefix(got[0], "cubic benched until 2026-10-23: it resumes then") {
		t.Errorf("benched: got %q", got)
	}
	rotation = nil
	if got, _ = reviewNotes(nil, now); len(got) != 1 || got[0] != "cubic benched until 2026-10-23: sdlc asks no bot" {
		t.Errorf("no bot in the rotation: got %q", got)
	}
}

// A bot's bench or broken check is noted once for its cause; a new cause
// is noted again, once (sdlc-sow.6).
func TestBotNotesOnce(t *testing.T) {
	rotating(t)
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	now := time.Date(2026, 10, 12, 12, 0, 0, 0, time.UTC)
	if err := os.MkdirAll(filepath.Join(dir, "sdlc"), 0o755); err != nil {
		t.Fatal(err)
	}
	put := func(name, data string) {
		if err := os.WriteFile(filepath.Join(dir, "sdlc", name), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("benched.tsv", "cubic\t2026-10-23\tmonthly limit\n")
	put("quota.tsv", "codex\tusable\t\tplus plan, under its limit\t2026-10-12T11:00:00Z\ncopilot\tunknown\t\tgh api /copilot_internal/user: HTTP 500\t2026-10-12T11:00:00Z\n")
	want := []string{
		"cubic benched until 2026-10-23 (monthly limit): it resumes then, or sooner with flex capacity or credits on its plan at https://www.cubic.dev/settings/billing",
		"copilot's quota check broke (gh api /copilot_internal/user: HTTP 500): sdlc still asks it, and a limit notice in its reply on a PR still benches it",
	}
	notes := func() []string {
		got, ack := reviewNotes(nil, now)
		ack(nil)
		return got
	}
	if got, _ := reviewNotes(nil, now); !slices.Equal(got, want) {
		t.Errorf("first:\n got %q\nwant %q", got, want)
	}
	if got := notes(); !slices.Equal(got, want) {
		t.Errorf("not acked, so shown again:\n got %q\nwant %q", got, want)
	}
	if got := notes(); len(got) != 0 {
		t.Errorf("the same causes again: got %q", got)
	}
	put("benched.tsv", "cubic\t2026-10-23\tweekly limit\n")
	if got := notes(); len(got) != 1 || !strings.HasPrefix(got[0], "cubic benched until 2026-10-23 (weekly limit)") {
		t.Errorf("a new reason: got %q", got)
	}
	if got := notes(); len(got) != 0 {
		t.Errorf("the new reason again: got %q", got)
	}
	// Between banners cubic's bench ends and it is benched again for the
	// same reason, and copilot's check works and breaks again the same way.
	put("benched.tsv", "cubic\t2026-10-11\tweekly limit\n")
	writeBench(bench{name: "cubic", until: "2026-10-23", why: "weekly limit"})
	forget("copilot")
	if got := notes(); len(got) != 2 {
		t.Errorf("ended and back: got %q", got)
	}
	// The short banner shows its first note; a bot note behind its (+N
	// more) is not seen, so the next banner shows it (sdlc-8okz.9).
	put("benched.tsv", "cubic\t2026-10-23\tunpaid\n")
	got, ack := reviewNotes(nil, now)
	if len(got) != 1 {
		t.Fatalf("a new bench: got %q", got)
	}
	ack(got)
	if again, _ := reviewNotes(nil, now); !slices.Equal(again, got) {
		t.Errorf("hidden behind (+N more), so shown again: got %q, want %q", again, got)
	}
}

// REVIEWERS.md quotes each bot's limit notice as the code matches it, and
// names the vendor call that reads its quota.
func TestReviewersNamesQuotaAndNotice(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "REVIEWERS.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(data)
	want := []string{"get_subscription", cubicMCP, codexUsage, "gh api /copilot_internal/user"}
	for _, b := range []bot{cubic, codex, copilot} {
		want = append(want, "`"+strings.ReplaceAll(b.limit.String(), "|", `\|`)+"`")
	}
	for _, w := range want {
		if !strings.Contains(doc, w) {
			t.Errorf("REVIEWERS.md does not name %s", w)
		}
	}
}

// What sdlc does with a bench turns on its kind, not its why's wording: a
// limit notice that reads like a silence is still lifted when the quota
// check finds the bot usable. A line written before benchFile had a kind
// reads by its why, as it did then (sdlc-nyf5).
func TestBenchKind(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	now := time.Date(2026, 10, 18, 14, 0, 0, 0, time.Local)
	must(t, os.MkdirAll(filepath.Join(dir, "sdlc"), 0o755))
	must(t, os.WriteFile(benchFile(), []byte("codex\t2026-10-19\thas not reviewed this week's PRs: limit reached\tlimit\n"+
		"copilot\t2026-10-19\thas not reviewed #9 since it was asked on Oct 18 at 09:00\n"+
		"cubic\t2026-10-19\tthe pro plan is unpaid: pay it at "+cubic.page+"\n"), 0o644))
	kinds := map[string]string{}
	for _, b := range benches(now) {
		kinds[b.name] = b.kind
	}
	if want := map[string]string{"codex": limitBench, "copilot": silentBench, "cubic": unpaidBench}; !maps.Equal(kinds, want) {
		t.Errorf("kinds: got %v, want %v", kinds, want)
	}
	liftBench("codex")
	liftBench("copilot")
	if got := benched(now); got["codex"] || !got["copilot"] {
		t.Errorf("after the check finds both usable: got %v, want copilot's silence alone", got)
	}
}

// dkHigh is the rating of a PR that touches a file only dk reviews.
const dkHigh = "high: it changes Makefile, which only dk reviews"

// A bot is one value: added to bots, it is named by its login and alias,
// asked, priced, sent to its page, given its reset day, its comment review
// read and its quota checked, with no other edit (sdlc-syni).
func TestOneBotValue(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	read := false
	surmado := bot{name: "surmado", login: "surmado-ai", alias: "Surmado", ask: "@surmado review",
		limit: regexp.MustCompile(`surmado is out`), commented: "Surmado Review:", page: "https://surmado.example/usage", fee: 5, monthly: true,
		read: func(_ context.Context, b bot, now time.Time) quota {
			read = true
			return quota{name: b.name, state: "usable", at: now}
		}}
	old := bots
	bots = append(slices.Clip(bots), surmado)
	t.Cleanup(func() { bots = old })
	if author("surmado-ai[bot]", "") != "surmado" || author("Surmado", "") != "surmado" {
		t.Error("its login or alias does not name it")
	}
	if fee("surmado") != 5 || page("surmado") != surmado.page {
		t.Errorf("fee %v, page %q", fee("surmado"), page("surmado"))
	}
	if got := surmado.until("", time.Date(2026, 10, 20, 9, 0, 0, 0, time.Local)); got != "2026-11-01" {
		t.Errorf("a monthly bot's notice with no day: got %s, want the 1st", got)
	}
	if name, _ := reviewOn(pr{Comments: []say{by("surmado-ai", "<!-- r -->\nSurmado Review: none found")}}); name != "surmado" {
		t.Errorf("its comment review: got %q", name)
	}
	checkQuotas(t.Context(), time.Now())
	data, _ := os.ReadFile(quotaFile())
	if !read || !strings.Contains(string(data), "surmado\tusable") || !strings.Contains(string(data), surmado.page) {
		t.Errorf("its quota was not checked:\n%s", data)
	}
}

// reviewOn, remark.reviewer and thread.unanswered name the writer by one
// rule (author): the Claude mark counts only from dk's login, and
// Copilot's inline comments, from its alias, are Copilot's (sdlc-syni).
func TestAuthorAgrees(t *testing.T) {
	tests := []struct{ login, body, want string }{
		{"dkoosis", "Review: claude/opus\n\nP2: x", "claude"},
		{"someone", "Review: claude/opus\n\nquoted", "someone"},
		{"dkoosis", "looks fine", "dkoosis"},
		{"copilot-pull-request-reviewer", "x", "copilot"},
		{"copilot-pull-request-reviewer[bot]", "x", "copilot"},
		{"Copilot", "x", "copilot"},
		{"cubic-dev-ai[bot]", "x", "cubic"},
	}
	for _, tt := range tests {
		r := remark{Body: tt.body}
		r.User.Login = tt.login
		if got := r.reviewer(); got != tt.want {
			t.Errorf("remark from %s: got %q, want %q", tt.login, got, tt.want)
		}
		name, _ := reviewOn(pr{Reviews: []say{by(tt.login, tt.body)}})
		if bot := slices.Contains([]string{"claude", "copilot", "cubic"}, tt.want); bot != (name == tt.want) {
			t.Errorf("review from %s: reviewOn got %q, want %q", tt.login, name, tt.want)
		}
		th := thread{}
		th.Comments.Nodes = []say{by(tt.login, ""), by("dkoosis", "")}
		th.Opener.Nodes = []say{{Body: tt.body}}
		if got, want := th.unanswered(), tt.want == "dkoosis"; got != want {
			t.Errorf("finding from %s, dk replied: unanswered %t, want %t", tt.login, got, want)
		}
	}
	th := thread{}
	th.Comments.Nodes = []say{by("Copilot", ""), by("copilot-pull-request-reviewer", "")}
	th.Opener.Nodes = []say{{Body: "x"}}
	if !th.unanswered() {
		t.Error("Copilot's own follow-up under its alias answered its finding")
	}
}

// No code outside review.go names a review bot by a string: each fact
// about a bot is a field of its value there (sdlc-syni). A name inside a
// path or a host, as ~/.codex or cubic.dev, is the vendor's, and struct
// tags are its JSON. The Claude reviewer is not looked for: "claude" is
// also the CLI and its models, and its login is dk's own and his org's.
func TestBotsNamedOnce(t *testing.T) {
	var names []string
	for _, b := range bots {
		names = append(names, regexp.QuoteMeta(b.name))
		if b.login != "" {
			names = append(names, regexp.QuoteMeta(b.login))
		}
	}
	named := regexp.MustCompile(`(?i)(^|[^./\w])(` + strings.Join(names, "|") + `)([^.\w]|$)`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if f == "review.go" || strings.HasSuffix(f, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(gotoken.NewFileSet(), f, nil, 0)
		must(t, err)
		ast.Inspect(parsed, func(n ast.Node) bool {
			if field, ok := n.(*ast.Field); ok {
				field.Tag = nil
			}
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == gotoken.STRING {
				if s, _ := strconv.Unquote(lit.Value); named.MatchString(s) {
					t.Errorf("%s names a bot: %s", f, lit.Value)
				}
			}
			return true
		})
	}
}

// agy's review is told by its mark from dk's and claude's, all from one
// login; it is never asked, whatever Copilot's request says; a comment with no
// author is no one's; and a thread it opened is answered by any reply.
func TestAgyIsToldByItsMark(t *testing.T) {
	for _, tt := range []struct{ login, body, want string }{
		{"dkoosis", "Review: agy/gemini-4-argon-high\n\nnone found", "agy"},
		{"dkoosis", "Review: claude/opus\n\nnone found", "claude"},
		{"dkoosis", "looks fine", "dkoosis"},
		{"", "a comment by a deleted account", ""},
		{"someone", "Review: agy/quoted", "someone"},
	} {
		if got := author(tt.login, tt.body); got != tt.want {
			t.Errorf("author(%q, %q) = %q, want %q", tt.login, tt.body, got, tt.want)
		}
	}
	if got := reviewedBy(pr{Reviews: []say{by("dkoosis", "Review: agy/gemini-4-argon-high\n\nnone found")}}); got != "agy" {
		t.Errorf("reviewedBy = %q, want agy", got)
	}
	if got := reviewedBy(pr{Reviews: []say{by("dkoosis", "looks fine")}, Comments: []say{by("", "x")}}); got != "" {
		t.Errorf("dk's own review and an authorless comment: reviewedBy = %q, want no bot", got)
	}
	p := pr{Requested: time.Now(), Reviews: []say{by("dkoosis", "looks fine")}}
	if dated, _ := askedAt(p, agy); dated || agy.asked(p) {
		t.Errorf("agy counts as asked: askedAt %v, asked %v", dated, agy.asked(p))
	}
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	if got := benchNotices(pr{Comments: []say{by("", "x")}, Reviews: []say{by("dkoosis", "y")}}, time.Now()); len(got) != 0 {
		t.Errorf("a comment benched %v", got)
	}
	var th thread
	th.Comments.Nodes = []say{by("dkoosis", "")}
	th.Opener.Nodes = []say{by("dkoosis", "Review: agy/gemini-4-argon-high · P2 · a wrong sum")}
	if !th.unanswered() {
		t.Error("agy's finding with no reply reads as answered")
	}
	th.Comments.Nodes = append(th.Comments.Nodes, th.Comments.Nodes[0])
	if th.unanswered() {
		t.Error("agy's finding with a reply from dk's login reads as unanswered")
	}
}

// A rotation line names agy. It takes a medium or high PR's turn with no quota
// to read, and a low one stays with the pre-push review; benched, it is passed
// over; among others it takes its turn by PR number.
func TestReviewerAgy(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	must(t, os.MkdirAll(stateDir(), 0o755))
	must(t, os.WriteFile(rotationFile(), []byte("agy\n"), 0o644))
	old := rotation
	rotation = readRotation()
	t.Cleanup(func() { rotation = old })
	if len(rotation) != 1 || rotation[0].name != "agy" {
		t.Fatalf("rotation = %v", rotation)
	}
	code := []file{{Path: "cmd/x.go", Additions: 10}}
	const pushed = "## Pre-push review\n\nsonnet, $0.24: 0 findings, 0 fixed, 0 declined\n"
	for _, tt := range []struct {
		rating  string
		benched map[string]bool
		want    string
	}{
		{"medium: x", nil, "agy"},
		{"high: x", nil, "agy"},
		{"low: x", nil, ""},
		{"medium: x", map[string]bool{"agy": true}, ""},
		{"high: x", map[string]bool{"agy": true}, "claude"},
	} {
		p := pr{Number: 5, Rating: tt.rating, Files: code, Body: pushed}
		if got := reviewer(p, tt.benched); got != tt.want {
			t.Errorf("%s, benched %v: got %q, want %q", tt.rating, tt.benched, got, tt.want)
		}
	}
	rotation = []bot{agy, cubic}
	if got := reviewer(pr{Number: 5, Rating: "high: x", Files: code}, map[string]bool{"agy": true}); got != "cubic" {
		t.Errorf("agy benched: got %q, want cubic", got)
	}
}

// agy's check reads nothing and is usable, so it is no broken check in the
// banner; its answer is its result's response when its status is SUCCESS, and
// a line that is not JSON, or an error, gives none.
func TestAgyAnswer(t *testing.T) {
	if q := agyQuota(t.Context(), agy, time.Now()); q.state != "usable" || q.why == "" {
		t.Errorf("quota = %+v", q)
	}
	for _, tt := range []struct{ stream, want string }{
		{`{"event":"init"}` + "\n" + "not json\n" + `{"event":"result","result":{"status":"SUCCESS","response":"{\"findings\":0}\n"}}` + "\n", `{"findings":0}` + "\n"},
		{`{"event":"result","result":{"status":"ERROR","response":"","error":"not logged in"}}` + "\n", ""},
		{"", ""},
	} {
		if got, cost := agyAnswer(strings.NewReader(tt.stream)); got != tt.want || cost != 0 {
			t.Errorf("agyAnswer(%q) = %q, %v; want %q", tt.stream, got, cost, tt.want)
		}
	}
}

// A review headed Review: pi/ is pi's, from dk's login, so it counts as the
// review; the rotation cannot name pi, and no quota is read for it.
func TestPiIsToldByItsMark(t *testing.T) {
	if got := author("dkoosis", "Review: pi/kimi-k3\n\ncost $0.0400\n\nnone found"); got != "pi" {
		t.Errorf("author = %q", got)
	}
	if got := reviewedBy(pr{Reviews: []say{{Author: struct {
		Login string `json:"login"`
	}{"dkoosis"}, Body: "Review: pi/deepseek-v4-pro\n\ncost $0.0100\n\nnone found"}}}); got != "pi" {
		t.Errorf("reviewedBy = %q", got)
	}
	if slices.ContainsFunc(bots, func(b bot) bool { return b.name == pi.name }) || slices.ContainsFunc(everyone(), func(b bot) bool { return b.name == pi.name }) {
		t.Error("pi is in bots or everyone: the rotation could name it, or a quota check would read it")
	}
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	must(t, os.MkdirAll(stateDir(), 0o755))
	must(t, os.WriteFile(rotationFile(), []byte("pi\ncubic\n"), 0o644))
	if got := readRotation(); len(got) != 1 || got[0].name != "cubic" {
		t.Errorf("rotation = %v", got)
	}
}

// A checkout whose origin cannot be read leaves agy out of the rotation, as a
// client repo does, and marks it barred so its other reads say why.
func TestRotationBarsAgyWithNoOrigin(t *testing.T) {
	t.Cleanup(func() { agyBarred = false })
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	must(t, os.MkdirAll(stateDir(), 0o755))
	must(t, os.WriteFile(rotationFile(), []byte("agy\ncubic\n"), 0o644))
	t.Chdir(t.TempDir())
	if got := readRotation(); len(got) != 1 || got[0].name != "cubic" {
		t.Errorf("rotation = %v", got)
	}
	if !agyBarred {
		t.Error("agy is not barred")
	}
}

// clientRepo reads origin's owner and name in any form of URL: a client's
// owner covers each of its repos, in any case, and dk's own account holds only
// canapay. A checkout that cannot say counts as a client's.
func TestClientRepo(t *testing.T) {
	for url, want := range map[string]bool{
		"https://github.com/livelihoodimpactfund/knowledge-base.git": true,
		"https://github.com/livelihoodimpactfund/new-repo":           true,
		"git@github.com:livelihoodimpactfund/claude-plugins.git":     true,
		"https://github.com/Lifundorg/anything.git":                  true,
		"https://github.com/LIFUNDORG/anything/":                     true,
		"git@github.com:lifundorg/anything.git":                      true,
		"ssh://git@github.com/Lifundorg/anything.git":                true,
		"https://github.com/powerhousearts/pha-wix-ccs-new.git":      true,
		"git@github.com:powerhousearts/pha-wix-mgc.git":              true,
		"https://github.com/dkoosis/canapay.git":                     true,
		"https://github.com/dkoosis/CanaPay/":                        true,
		"git@github.com:dkoosis/canapay.git":                         true,
		"git@host:canapay":                                           true,
		"/tmp/x/canapay.git":                                         true,
		"https://github.com/dkoosis/sdlc.git":                        false,
		"git@github.com:dkoosis/sdlc.git":                            false,
		"https://github.com/dkoosis/mnemd.git":                       false,
		"git@github.com:dkoosis/mnemd.git":                           false,
		"https://github.com/canapay/sdlc.git":                        false,
		"https://github.com/dkoosis/canapay2.git":                    false,
		"https://github.com/dkoosis/powerhousearts.git":              false,
		"https://github.com/powerhousearts2/sdlc.git":                false,
		"": true,
	} {
		dir := t.TempDir()
		t.Chdir(dir)
		_, err := command(t.Context(), "git", "init", "-q")
		must(t, err)
		if url != "" {
			_, err = command(t.Context(), "git", "remote", "add", "origin", url)
			must(t, err)
		}
		if got := clientRepo(t.Context()); got != want {
			t.Errorf("%q: clientRepo = %v, want %v", url, got, want)
		}
	}
}

// piAnswer gives the last assistant message's text, and the dollars of them
// all; a message that ended in an error is no answer.
func TestPiAnswer(t *testing.T) {
	if got, cost := piAnswer(strings.NewReader(piResult("{\"findings\":0}\n"))); got != "{\"findings\":0}\n" || cost < 0.0399 || cost > 0.0401 {
		t.Errorf("got %q, $%f", got, cost)
	}
	errored := `{"type":"message_end","message":{"role":"assistant","stopReason":"error","content":[{"type":"text","text":"{\"findings\":0}"}],"usage":{"cost":{"total":0.5}}}}` + "\n"
	if got, cost := piAnswer(strings.NewReader(errored)); got != "" || cost != 0.5 {
		t.Errorf("an error: got %q, $%f", got, cost)
	}
	user := `{"type":"message_end","message":{"role":"user","content":[{"type":"text","text":"{\"findings\":0}"}]}}` + "\n"
	if got, _ := piAnswer(strings.NewReader(user)); got != "" {
		t.Errorf("the prompt read as an answer: %q", got)
	}
}

// A real Kimi and a real DeepSeek through pi, each on a real diff, print
// findings and change nothing in the repo they read. They bill per call, so
// this runs only when asked: SDLC_LIVE_PI=1 go test -run TestLivePi -v ./cmd/sdlc
func TestLivePi(t *testing.T) {
	if os.Getenv("SDLC_LIVE_PI") == "" {
		t.Skip("set SDLC_LIVE_PI=1 to spend dollars on a real pi")
	}
	me, err := user.Current()
	must(t, err)
	t.Setenv("HOME", me.HomeDir) // TestMain's is a scratch one; pi keeps its keys under dk's
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	dir, git := liveDiff(t)
	for _, model := range piModels {
		t.Run(model, func(t *testing.T) {
			r := Review{Base: "main", dir: dir, about: "Sum keeps adding every number; only the loop's shape changes."}
			rd, err := r.piReader(t.Context(), model)
			must(t, err)
			got, err := r.readBy(t.Context(), rd)
			if err != nil {
				log, _ := os.ReadFile(reviewPath("feat", rd.ext))
				t.Fatalf("%v\n%s", err, log)
			}
			for _, f := range got.findings {
				t.Logf("%s %s:%d %s: %s", f.Severity, f.Path, f.Line, f.Title, f.Body)
			}
			t.Log(got.String())
			if len(got.findings) == 0 {
				t.Errorf("%s found nothing in a loop that skips the first number", model)
			}
			if got.cost <= 0 {
				t.Errorf("%s reported no dollars", model)
			}
			if status := git("status", "--porcelain", "--ignored"); status != "" {
				t.Errorf("%s changed the repo it read:\n%s", model, status)
			}
		})
	}
}

// A real agy on a real diff prints findings JSON lines and changes nothing in
// the repo it reads. It spends tokens and needs dk's login, so it runs only
// when asked: SDLC_LIVE_AGY=1 go test -run TestLiveAgy -v ./cmd/sdlc
func TestLiveAgy(t *testing.T) {
	if os.Getenv("SDLC_LIVE_AGY") == "" {
		t.Skip("set SDLC_LIVE_AGY=1 to spend tokens on a real agy")
	}
	me, err := user.Current()
	must(t, err)
	t.Setenv("HOME", me.HomeDir) // TestMain's is a scratch one; agy keeps its login under dk's
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	dir, git := liveDiff(t)
	r := Review{Base: "main", dir: dir, about: "Sum keeps adding every number; only the loop's shape changes."}
	rd, err := r.agyReader(t.Context())
	must(t, err)
	got, err := r.readBy(t.Context(), rd)
	if err != nil {
		log, _ := os.ReadFile(reviewPath("feat", rd.ext))
		t.Fatalf("%v\n%s", err, log)
	}
	for _, f := range got.findings {
		t.Logf("%s %s:%d %s: %s", f.Severity, f.Path, f.Line, f.Title, f.Body)
	}
	t.Log(got.String())
	if len(got.findings) == 0 {
		t.Error("agy found nothing in a loop that skips the first number")
	}
	if status := git("status", "--porcelain", "--ignored"); status != "" {
		t.Errorf("agy changed the repo it read:\n%s", status)
	}
	cut, err := r.agyCutter(t.Context())
	must(t, err)
	var answer string
	must(t, spawn(t.Context(), dir, cut.argv, cut.in, io.Discard, func(stream io.Reader) { answer, _ = cut.answer(stream) }))
	ss, ok := suggestions(answer)
	t.Logf("simplify: %+v", ss)
	if !ok {
		t.Errorf("agy's simplify answer does not read: %q", answer)
	}
	if status := git("status", "--porcelain", "--ignored"); status != "" {
		t.Errorf("agy's simplify read changed the repo:\n%s", status)
	}
}

// A read stopped because the sweep itself was stopped benches no one, as agy
// could still review; a read that failed on its own benches agy.
func TestAgyFailedOnlyBenchesItsOwnFault(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	must(t, os.MkdirAll(stateDir(), 0o755))
	stopped, cancel := context.WithCancel(t.Context())
	cancel()
	const p = "#6"
	if said, failed := agyFailed(stopped, p, errors.New("agy failed (signal: terminated)")); failed || !strings.Contains(said, "stopped") || benched(time.Now())["agy"] {
		t.Errorf("a stopped read: said %q, failed %v, benched %v", said, failed, benched(time.Now()))
	}
	if said, failed := agyFailed(t.Context(), p, errors.New("agy failed (exit status 1)")); !failed || !strings.Contains(said, "agy benched until ") || !benched(time.Now())["agy"] {
		t.Errorf("a failed read: said %q, failed %v, benched %v", said, failed, benched(time.Now()))
	}
}

// While agy is benched a quota check keeps what the banner has shown of it, so
// its note is not said again; once the bench is over, the check clears it.
func TestQuotaCheckKeepsAgyNoteWhileBenched(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	must(t, os.MkdirAll(stateDir(), 0o755))
	now := time.Now()
	stopped, cancel := context.WithCancel(t.Context())
	cancel() // no vendor is read: agy's check reads none
	must(t, writeLines(seenFile(), [][]string{{"agy", "its read of #6 failed", silentBench}}))
	writeBench(bench{name: "agy", until: now.Add(time.Hour).Local().Format(benchStamp), why: "its read of #6 failed", kind: silentBench})
	checkQuotas(stopped, now)
	if lines := readLines(seenFile()); len(lines) != 1 {
		t.Errorf("benched: seen = %v, want it kept", lines)
	}
	checkQuotas(stopped, now.Add(2*time.Hour))
	if lines := readLines(seenFile()); len(lines) != 0 {
		t.Errorf("the bench is over: seen = %v, want it cleared", lines)
	}
}

// liveDiff is a repo whose branch feat, against main, has a loop that skips the
// first number, and a func that runs git in it.
func liveDiff(t *testing.T) (string, func(...string) string) {
	t.Helper()
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		out, err := command(t.Context(), "git", append([]string{"-C", dir, "-c", "core.hooksPath=/dev/null", "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
		must(t, err)
		return out
	}
	git("init", "-q", "-b", "main")
	sum := filepath.Join(dir, "sum.go")
	must(t, os.WriteFile(sum, []byte("package sum\n\n// Sum adds the numbers in xs.\nfunc Sum(xs []int) int {\n\ttotal := 0\n\tfor _, x := range xs {\n\t\ttotal += x\n\t}\n\treturn total\n}\n"), 0o644))
	git("add", "-A")
	git("commit", "-qm", "feat: sum")
	git("switch", "-qc", "feat")
	must(t, os.WriteFile(sum, []byte("package sum\n\n// Sum adds the numbers in xs.\nfunc Sum(xs []int) int {\n\ttotal := 0\n\tfor i := 1; i < len(xs); i++ {\n\t\ttotal += xs[i]\n\t}\n\treturn total\n}\n"), 0o644))
	git("commit", "-qam", "refactor: sum by index")
	return dir, git
}
