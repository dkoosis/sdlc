package main

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

// reviewerHead is the reviewer block's header line (addressed).
const reviewerHead = "reviewers, each on the last 20 merged PRs it reviewed, by how it was invoked; escapes are fixes within 30 days\n"

// addressed is a header that states the window, then a line for each
// reviewer, split by the path each review came by, whose figures all count
// that reviewer's own PRs. A finding is addressed when a commit authored
// after it changed its file within 3 lines (cubic's at line 10 on #1, with
// line 12 changed an hour later), declined when it has a reply and no such
// change (line 22, 10 lines off; the commit that changed line 22 came
// before the finding), and neither otherwise (#2, with no later commit). A
// paid bot's review costs its monthly fee over its reviews that month:
// cubic's ten in October are $4 each, $40 for its one addressed finding. The
// pre-push review is read back from the PR body, its cost over what it
// fixed, and split by the path its line names: 9 PRs via cli are too few to
// judge, 10 with no path, from before it was written, are judged. Escapes
// count on the reviewer's own PRs: two on cubic's, one on pre-push+test's.
func TestAddressed(t *testing.T) {
	oct := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	review := func(login, body string, at time.Time) []say {
		s := say{Body: body, At: at}
		s.Author.Login = login
		return []say{s}
	}
	left := func(id int, login, path string, line int) remark {
		r := remark{ID: id, Path: path, Line: line, Body: "a finding", At: oct.Add(time.Hour)}
		r.User.Login = login
		return r
	}
	var prs []pr
	add := func(from, to int, p pr) {
		for n := from; n <= to; n++ {
			p.Number, p.MergedAt = n, oct
			prs = append(prs, p)
		}
	}
	add(1, 10, pr{Reviews: review("cubic-dev-ai", "", oct)})
	add(11, 19, pr{Body: "Did it.\n\n## Pre-push review\n\nsonnet, $0.10: 1 findings, 1 fixed, 0 declined, via cli\n"})
	add(20, 29, pr{Body: "Did it.\n\n## Pre-push review\n\nsonnet, $0.24: 3 findings, 2 fixed, 1 declined\n- declined P1 cmd/x.go:2 leaks: no\n"})
	add(30, 39, pr{Body: "Did it.\n\n## Pre-push review\n\nopus+test, $1.00: 3 findings, 2 fixed, 0 declined, 2 with a failing test, via cli\n"})
	add(40, 40, pr{Body: "Did it.\n\n## Pre-push review\n\ngemini, $0.50: 0 findings, 0 fixed, 0 declined, via cli\n"})
	add(44, 44, pr{Body: "Did it.\n\n## Pre-push review\n\ngpt-6.1-sol, $0.20: 1 findings, 1 fixed, 0 declined, via cli\n"})
	add(45, 45, pr{Body: "Did it.\n\n## Pre-push review\n\nopenrouter/auto, $0.50: 0 findings, 0 fixed, 0 declined, via cli\n"})
	add(41, 41, pr{Reviews: review("copilot-pull-request-reviewer", "", oct)})
	add(42, 42, pr{Reviews: review("dkoosis", "Review: claude/sonnet via cli\n\n1 findings, each on its line", oct)})
	add(43, 43, pr{Reviews: review("dkoosis", "Review: claude/sonnet\n\nnone found", oct)})
	slices.Reverse(prs) // newest first, as gh lists them
	reply := left(13, "dkoosis", "cmd/a.go", 22)
	reply.ReplyTo = 12
	claude := left(421, "dkoosis", "cmd/c.go", 7)
	claude.Body = "Review: claude/sonnet via cli · P2 · a wrong sum\n\nx"
	remarks := map[int][]remark{
		1:  {left(11, "cubic-dev-ai[bot]", "cmd/a.go", 10), left(12, "cubic-dev-ai[bot]", "cmd/a.go", 22), reply},
		2:  {left(21, "cubic-dev-ai[bot]", "cmd/b.go", 5)},
		20: {left(201, "dkoosis", "cmd/d.go", 1)},
		41: {left(411, "Copilot", "cmd/e.go", 1)}, // copilot's inline login
		42: {claude},
	}
	commits := map[int][]change{
		1: {
			{oct.Add(2 * time.Hour), "--- a/cmd/a.go\n+++ b/cmd/a.go\n@@ -12 +12 @@\n-x\n+y\n"},
			{oct, "--- a/cmd/a.go\n+++ b/cmd/a.go\n@@ -22 +22 @@\n-x\n+y\n"},
		},
		42: {{oct.Add(2 * time.Hour), "--- a/cmd/c.go\n+++ b/cmd/c.go\n@@ -4,7 +4,7 @@\n a\n b\n c\n-d\n+D\n e\n f\n g\n"}},
	}
	es := []escape{{98, 1}, {99, 2}, {97, 30}}
	own := lastReviewed(prs, remarks)
	want := reviewerHead +
		"claude via cli, on 1 PRs: too few to judge\n" +
		"claude via unrecorded, on 1 PRs: too few to judge\n" +
		"copilot via github-app, on 1 PRs: too few to judge\n" +
		"cubic via github-app, on 10 PRs (#1 to #10): 3 findings, 1 addressed (33%), 1 declined, $40.00 per addressed finding; escape ratio 1 addressed of 3, 2 escaped\n" +
		"dkoosis via unrecorded, on 1 PRs: too few to judge\n" +
		"gemini via cli, on 1 PRs: too few to judge\n" +
		"gpt-6.1-sol via cli, on 1 PRs: too few to judge\n" +
		"openrouter/auto via cli, on 1 PRs: too few to judge\n" +
		"pre-push via cli, on 9 PRs: too few to judge\n" +
		"pre-push via unrecorded, on 10 PRs (#20 to #29): 30 findings, 20 addressed (67%), 10 declined, $0.12 per addressed finding; escape ratio 20 addressed of 20, 0 escaped\n" +
		"pre-push+test via cli, on 10 PRs (#30 to #39): 30 findings, 20 addressed (67%), 0 declined, $0.50 per addressed finding, 20 with a failing test; escape ratio 20 addressed of 21, 1 escaped\n"
	if got := addressed(own, prs, remarks, commits, es); got != want {
		t.Errorf("addressed =\n%s\nwant\n%s", got, want)
	}
	// Claude's finding is addressed by the later commit 3 lines off; dk's,
	// with no later commit, is not.
	if c := count(prs, prs, remarks, commits); c.done["claude"] != 1 || c.found["dkoosis"] != 1 || c.done["dkoosis"] != 0 {
		t.Errorf("count: claude addressed %d, dkoosis found %d addressed %d, want 1, 1, 0", c.done["claude"], c.found["dkoosis"], c.done["dkoosis"])
	}
	// Three reviewers on one path each print four lines: the header and one
	// each, where the escape ratio had a line of its own.
	three := maps.Clone(own)
	maps.DeleteFunc(three, func(name string, _ []pr) bool { return !slices.Contains([]string{"cubic", "copilot", "gemini"}, name) })
	if got := addressed(three, prs, remarks, commits, es); strings.Count(got, "\n") != 4 || strings.Contains(got, "escape ratio:") {
		t.Errorf("three reviewers printed\n%s\nwant four lines", got)
	}
	// At 10 PRs a line is judged, below it too few to judge.
	for _, n := range []int{9, 10} {
		ps := slices.Repeat([]pr{{Number: 1, Reviews: review("cubic-dev-ai", "", oct)}}, n)
		got := addressed(map[string][]pr{"cubic": ps}, ps, nil, nil, nil)
		if judged := !strings.Contains(got, "too few to judge"); judged != (n == tooFew) || !strings.Contains(got, fmt.Sprintf("on %d PRs", n)) {
			t.Errorf("on %d PRs: %q", n, got)
		}
	}
	// The path is read from the line that names it, and as unrecorded from
	// one written before it was.
	for _, tt := range []struct{ name, body, review, want string }{
		{"pre-push", "sonnet, $0.24: 3 findings, 2 fixed, 1 declined, via harness\n", "", "harness"},
		{"pre-push", "sonnet, $0.24: 3 findings, 2 fixed, 1 declined\n", "", unrecorded},
		{"pre-push+test", "opus+test, $1.00: 3 findings, 2 fixed, 0 declined, 2 with a failing test, via cli\n", "", "cli"},
		{"claude", "", "Review: claude/opus via harness\n\nnone found", "harness"},
		{"claude", "", "Review: claude/opus\n\nnone found", unrecorded},
		{"cubic", "", "", viaApp},
	} {
		if got := via(tt.name, pr{Body: tt.body, Reviews: review("dkoosis", tt.review, oct)}, nil); got != tt.want {
			t.Errorf("via(%s, %q %q) = %s, want %s", tt.name, tt.body, tt.review, got, tt.want)
		}
	}
	// An app bots does not list, known by its inline findings, came by its
	// GitHub app; dk's own finding is unrecorded.
	app, mine := left(1, "chatgpt-codex-connector[bot]", "a.go", 1), left(2, "dkoosis", "a.go", 1)
	if got := via("chatgpt-codex-connector", pr{}, []remark{mine, app}); got != viaApp {
		t.Errorf("an unlisted app's finding came by %s, want %s", got, viaApp)
	}
	if got := via("dkoosis", pr{}, []remark{mine, app}); got != unrecorded {
		t.Errorf("dk's finding came by %s, want %s", got, unrecorded)
	}
	// A bot is measured on its own last ownWindow PRs, however few of the
	// repo's recent PRs it reviewed.
	var many []pr
	for n := ownWindow + 5; n > 0; n-- {
		many = append(many, pr{Number: n, Reviews: review("cubic-dev-ai", "", oct)})
	}
	kept := lastReviewed(many, nil)["cubic"]
	if len(kept) == 0 {
		t.Fatal("lastReviewed kept no cubic PRs")
	}
	if len(kept) != ownWindow || kept[0].Number != ownWindow+5 {
		t.Errorf("lastReviewed kept %d PRs from #%d, want the newest %d", len(kept), kept[0].Number, ownWindow)
	}
}

// The simplify line sums haiku's reads on the newest 20 PRs whose body has
// its line; the line with no model, from before the trial, is haiku's.
func TestSimplified(t *testing.T) {
	prs := make([]pr, 0, 42)
	for range 21 {
		prs = append(prs, pr{Body: "## Simplify\n\nsimplify haiku, $0.02: 0 suggestions\n"}, pr{Body: "no section"})
	}
	tests := []struct {
		name string
		prs  []pr
		want string
	}{
		{"none", nil, "simplify haiku, on 0 PRs: 0 suggestions, $0.00\n"},
		{"newest 20", prs, "simplify haiku, on 20 PRs: 0 suggestions, $0.40\n"},
		{"old line", []pr{{Body: "## Simplify\n\nsimplify haiku, $0.01: 1 suggestions\n"}, {Body: "## Simplify\r\n\r\nsimplify, $0.02: 3 suggestions\r\n"}},
			"simplify haiku, on 2 PRs: 4 suggestions, $0.03\n"},
	}
	for _, tt := range tests {
		if got := simplified(tt.prs); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}
