package main

import (
	"go/ast"
	"go/parser"
	gotoken "go/token"
	"os"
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
	t.Helper()
	old := rotation
	rotation = []bot{cubic, copilot}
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
	rot := readRotation()
	names := make([]string, 0, len(rot))
	for _, b := range rot {
		names = append(names, b.name)
	}
	if strings.Join(names, " ") != "copilot cubic" {
		t.Errorf("got %v, want copilot cubic", names)
	}
}

// A bot whose rotation line names owners is asked, and waited on, only on
// their PRs; a bare name serves every owner (sdlc-sei1).
func TestRotationOwners(t *testing.T) {
	rotating(t)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	must(t, os.MkdirAll(stateDir(), 0o755))
	ask := []say{by("dkoosis", cubic.ask)}
	tests := []struct {
		name, rotation, owner, body string
		comments                    []say
		want                        string
	}{
		{"another owner: the next bot", "cubic octocat\ncopilot\n", "acme", "", nil, "copilot"},
		{"another owner, cubic asked by hand: no wait for it", "cubic octocat\ncopilot\n", "acme", "", ask, "copilot"},
		{"no bot serves the owner: claude", "cubic octocat\ncopilot octocat\n", "acme", "", nil, "claude"},
		{"no bot serves the owner, pre-push review: no one", "cubic octocat\n", "acme", prePushBody, nil, ""},
		{"the owner named, in another case", "cubic octocat\ncopilot\n", "Octocat", "", nil, "cubic"},
		{"the second owner named", "cubic acme octocat\ncopilot\n", "octocat", "", nil, "cubic"},
		{"a bare name: every owner", "cubic\ncopilot\n", "acme", "", nil, "cubic"},
	}
	for _, tt := range tests {
		must(t, os.WriteFile(rotationFile(), []byte(tt.rotation), 0o644))
		rotation = readRotation()
		p := pr{Number: 4, URL: "https://github.com/" + tt.owner + "/r/pull/4", Body: tt.body, Comments: tt.comments,
			Files: []file{{Path: "cmd/sdlc/next.go", Additions: 1148}}}
		if b, _, _ := awaits(p, nil, time.Now()); b.name != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, b.name, tt.want)
		}
	}
}

// posted is the Claude reviewer's review, posted from dk's login.
var posted = by("dkoosis", "Review: claude/sonnet\n\nnone found")

// prePushBody is a body sdlc ship opened, with its Pre-push review section.
const prePushBody = "Did it.\n\n## Pre-push review\n\nsonnet, $0.24: 0 findings, 0 fixed, 0 declined\n"

// The routing table, one row per rule: whether a change gets a bot follows
// its rule changes, lines of code and test cuts, not who has budget; which bot is
// the PR number's turn in the rotation, among the bots not benched.
func TestReviewer(t *testing.T) {
	rotating(t)
	code := func(lines int) []file { return []file{{Path: "cmd/sdlc/next.go", Additions: lines}} }
	cuts := []file{{Path: "cmd/sdlc/next_test.go", Deletions: 5}}
	all := map[string]bool{"cubic": true, "copilot": true}
	tests := []struct {
		name    string
		pr      pr
		benched map[string]bool
		want    string
	}{
		{"markdown only: no one", pr{Files: []file{{Path: "README.md", Additions: 400}}}, nil, ""},
		{"tests only: no one", pr{Files: []file{{Path: "cmd/sdlc/next_test.go", Additions: 400}}}, nil, ""},
		{"only deletes test lines, medium: the PR's turn", pr{Number: 1, Files: cuts}, nil, "copilot"},
		{"only deletes TypeScript test lines: the PR's turn", pr{Number: 1, Files: []file{{Path: "web/app.test.ts", Deletions: 5}}}, nil, "copilot"},
		{"only rewrites testdata: the PR's turn", pr{Number: 1, Files: []file{{Path: "cmd/x/testdata/out.golden", Additions: 2, Deletions: 2}}}, nil, "copilot"},
		{"small, deletes test lines, medium: the PR's turn", pr{Number: 2, Files: append(code(24), cuts...)}, nil, "copilot"},
		{"low and small: no one", pr{Files: code(24)}, nil, ""},
		{"low: claude, not a bot", pr{Number: 4, Files: code(25)}, nil, "claude"},
		{"medium: the PR's turn", pr{Number: 4, Files: code(1148)}, nil, "cubic"},
		{"medium, 1,147 lines or fewer: copilot, never cubic", pr{Number: 4, Files: code(1147)}, nil, "copilot"},
		{"medium, 1,147 lines or fewer, copilot benched: claude, not cubic", pr{Number: 4, Files: code(1147)}, map[string]bool{"copilot": true}, "claude"},
		{"medium, over 1,147 lines, copilot benched: cubic", pr{Number: 4, Files: code(1148)}, map[string]bool{"copilot": true}, "cubic"},
		{"medium, every bot benched: claude", pr{Number: 4, Files: code(101)}, all, "claude"},
		{"medium, every bot benched, pre-push review: no one", pr{Number: 4, Files: code(101), Body: prePushBody}, all, ""},
		{"medium, cubic benched: copilot", pr{Number: 4, Files: code(101)}, map[string]bool{"cubic": true}, "copilot"},
		{"rated medium on the PR, few lines: the PR's turn", pr{Number: 4, Rating: medRated, Files: code(3)}, nil, "copilot"},
		{"low, every bot benched: claude", pr{Number: 3, Files: code(25)}, all, "claude"},
		{"low and small, every bot benched: no one", pr{Files: code(24)}, all, ""},
		{"a rule, markdown only, every bot benched: no bot", pr{Rules: "R9 in SPEC.md", Files: []file{{Path: "SPEC.md", Additions: 40}}}, all, ""},
		{"a rule, markdown only: no bot", pr{Rules: "R9 in SPEC.md", Files: []file{{Path: "SPEC.md", Additions: 40}}}, nil, ""},
		{"SPEC.md with no rule changed: no one", pr{Files: []file{{Path: "SPEC.md", Additions: 40}}}, nil, ""},
		{"the Makefile, small: no one, as any small change", pr{Number: 7, Files: []file{{Path: "Makefile", Additions: 4}}}, nil, ""},
		{"no score, with code: medium, the PR's turn", pr{Number: 4, Files: code(1148)}, nil, "cubic"},
		{"low, pre-push review: no one", pr{Number: 4, Files: code(25), Body: prePushBody}, nil, ""},
		{"low, pre-push review capped with a P2 open: claude", pr{Number: 4, Files: code(25), Body: prePushBody + capOpen + "\n- open cmd/x.go:2 P2: a leak\n"}, nil, "claude"},
		{"medium, pre-push review, a bot free: the PR's turn", pr{Number: 4, Files: code(101), Body: prePushBody}, nil, "copilot"},
		{"medium, pre-push named only in prose, every bot benched: claude", pr{Number: 4, Files: code(101), Body: "Ship writes the ## Pre-push review section."}, all, "claude"},
		{"medium, pre-push review did not run, every bot benched: claude", pr{Number: 4, Files: code(101), Body: "Did it.\n\n## Pre-push review\n\nreview did not run: claude printed no findings to read\nrated medium\n"}, all, "claude"}, //nolint:dupword // pinned output text
		{"medium, pre-push review, CRLF body, every bot benched: no one", pr{Number: 4, Files: code(101), Body: strings.ReplaceAll(prePushBody, "\n", "\r\n")}, all, ""},
		{"rated high before high went, small: rated again by its lines, no one", pr{Number: 9, Rating: "high: it changes Makefile, which only dk reviews", Files: []file{{Path: "Makefile", Additions: 3}}}, nil, ""},
		{"rated high before high went, large: rated again by its lines, the PR's turn", pr{Number: 4, Rating: "high: it changes Makefile, which only dk reviews", Files: code(101)}, nil, "copilot"},
		{"no score, no code: no one", pr{Files: []file{{Path: "README.md", Additions: 400}}}, nil, ""},
	}
	for _, tt := range tests {
		if got := reviewer(tt.pr, tt.benched); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// A bot's review is a review object from its login. Its comments are not: an
// out-of-budget notice must not pass.
func TestAwaits(t *testing.T) {
	rotating(t)
	high := pr{Rating: medRated, Files: []file{{Path: "cmd/sdlc/next.go", Additions: 1148}}}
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
		{"1,147 lines or fewer, cubic asked: not waited on, copilot's turn", func() pr {
			p := with([]say{ask}, nil)
			p.Files = []file{{Path: "cmd/sdlc/next.go", Additions: 1147}}
			return p
		}(), "copilot", false},
		{"asked", with([]say{ask}, nil), "cubic", true},
		{"the bot commented: still waiting", with([]say{ask, by(cubic.login, "cubic can't start this review")}, nil), "cubic", true},
		{"the bot reviewed: no one", with([]say{ask}, []say{by(cubic.login, "")}), "", false},
		{"another bot reviewed: no one", with(nil, []say{by(copilot.login, "")}), "", false},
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

// The banner says when a bot is benched by its notice, so a bot that stops
// reviewing is seen the same day; a silence on a PR is no note and no bench.
func TestReviewNotes(t *testing.T) {
	rotating(t)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	now := time.Date(2026, 10, 12, 12, 0, 0, 0, time.Local)
	quiet := pr{Number: 6, Files: []file{{Path: "cmd/x.go", Additions: 60}}}
	ask := by("dkoosis", cubic.ask)
	ask.At = now.Add(-3 * time.Hour)
	quiet.Comments = []say{ask}
	if got := silences(quiet, now); !slices.Equal(got, []string{"cubic"}) {
		t.Errorf("silences: got %q", got)
	}
	if got := reviewNotes(now); len(got) != 0 || benched(now)["cubic"] {
		t.Errorf("a silence noted or benched: got %q", got)
	}
	must(t, os.MkdirAll(stateDir(), 0o755))
	must(t, os.WriteFile(benchFile(), []byte("cubic\t2026-10-23\ncopilot\t2026-10-01\n"), 0o644))
	got := reviewNotes(now)
	if len(got) != 1 || !strings.HasPrefix(got[0], "cubic benched until 2026-10-23: it resumes then") {
		t.Errorf("benched: got %q", got)
	}
	rotation = nil
	if got = reviewNotes(now); len(got) != 1 || got[0] != "cubic benched until 2026-10-23: sdlc asks no bot" {
		t.Errorf("no bot in the rotation: got %q", got)
	}
}

// A bot's bench is noted on every banner while it holds, and nothing
// records what was shown (sdlc-kmjg.5).
func TestBotNotes(t *testing.T) {
	rotating(t)
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	now := time.Date(2026, 10, 12, 12, 0, 0, 0, time.UTC)
	must(t, os.MkdirAll(filepath.Join(dir, "sdlc"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "sdlc", "benched.tsv"), []byte("cubic\t2026-10-23\tmonthly limit\n"), 0o644))
	want := []string{
		"cubic benched until 2026-10-23 (monthly limit): it resumes then, or sooner with flex capacity or credits on its plan at https://www.cubic.dev/settings/billing",
	}
	for _, at := range []string{"first", "again"} {
		if got := reviewNotes(now); !slices.Equal(got, want) {
			t.Errorf("%s:\n got %q\nwant %q", at, got, want)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "sdlc", "seen.tsv")); !os.IsNotExist(err) {
		t.Errorf("seen.tsv written: %v", err)
	}
}

// REVIEWERS.md quotes each bot's limit notice as the code matches it.
func TestReviewersNamesNotice(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "REVIEWERS.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(data)
	for _, b := range []bot{cubic, copilot} {
		w := "`" + strings.ReplaceAll(b.limit.String(), "|", `\|`) + "`"
		if !strings.Contains(doc, w) {
			t.Errorf("REVIEWERS.md does not name %s", w)
		}
	}
}

// medRated is the rating on a PR rated medium, which a bot reviews.
const medRated = "medium: it changes 120 lines of code"

// A bot is one value: added to bots, it is named by its login and alias,
// asked, priced, sent to its page and given its reset day, with no other
// edit (sdlc-syni).
func TestOneBotValue(t *testing.T) {
	surmado := bot{name: "surmado", login: "surmado-ai", alias: "Surmado", ask: "@surmado review",
		limit: regexp.MustCompile(`surmado is out`), page: "https://surmado.example/usage", fee: 5, monthly: true}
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
}

// No code outside review.go names a review bot by a string: each fact
// about a bot is a field of its value there (sdlc-syni). A name inside a
// path or a host, as cubic.dev, is the vendor's, and struct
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
