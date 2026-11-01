package main

import (
	"context"
	"go/ast"
	"go/parser"
	gotoken "go/token"
	"io"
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
