package main

import (
	"testing"
	"time"
)

// addressed is a line for each reviewer with a finding: a finding is
// addressed when a commit authored after it changed its file within 3
// lines (cubic's at line 10, with line 12 changed an hour later), declined
// when it has a reply and no such change (line 22, 10 lines off; the
// commit that changed line 22 came before the finding), and neither
// otherwise (#2, with no later commit). A paid bot's review costs its
// monthly fee over its reviews that month: cubic's two in October are $20
// each, $40 for its one addressed finding. The pre-push review is read back
// from the PR body, its cost over what it fixed; a Claude review with
// no cost on the PR, and dk, are not priced.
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
	prs := []pr{
		{Number: 1, Head: "h1", MergedAt: oct, Reviews: review("cubic-dev-ai", "", oct)},
		{Number: 2, Head: "h2", MergedAt: oct, Reviews: review("cubic-dev-ai", "", oct.AddDate(0, 0, 3))},
		{Number: 3, Head: "h3", MergedAt: oct, Reviews: review("dkoosis", "Review: claude/sonnet\n\n1 findings, each on its line", oct)},
		{Number: 4, Head: "h4", MergedAt: oct, Body: "Did it.\n\n## Pre-push review\n\nsonnet, $0.24: 3 findings, 2 fixed, 1 declined\n- declined P1 cmd/x.go:2 leaks: no\n"},
		{Number: 5, Head: "h5", MergedAt: oct, Reviews: review("copilot-pull-request-reviewer", "", oct)},
		{Number: 10, Head: "h10", MergedAt: oct, Body: "Did it.\n\n## Pre-push review\n\nopus+test, $1.00: 3 findings, 2 fixed, 0 declined, 2 with a failing test\n"},
		{Number: 11, Head: "h11", MergedAt: oct, Body: "Did it.\n\n## Pre-push review\n\nopus+test, $0.40: 0 findings, 0 fixed, 0 declined, 0 with a failing test\n"},
		{Number: 12, Head: "h12", MergedAt: oct, Body: "Did it.\n\n## Pre-push review\n\ngemini, $0.50: 0 findings, 0 fixed, 0 declined\n"},
	}
	reply := left(13, "dkoosis", "cmd/a.go", 22)
	reply.ReplyTo = 12
	claude := left(31, "dkoosis", "cmd/c.go", 7)
	claude.Body = "Review: claude/sonnet · P2 · a wrong sum\n\nx"
	remarks := map[int][]remark{
		1: {left(11, "cubic-dev-ai[bot]", "cmd/a.go", 10), left(12, "cubic-dev-ai[bot]", "cmd/a.go", 22), reply},
		2: {left(21, "cubic-dev-ai[bot]", "cmd/b.go", 5)},
		3: {claude},
		4: {left(41, "dkoosis", "cmd/d.go", 1)},
		5: {left(51, "Copilot", "cmd/e.go", 1)}, // copilot's inline login
	}
	commits := map[int][]change{
		1: {
			{oct.Add(2 * time.Hour), "--- a/cmd/a.go\n+++ b/cmd/a.go\n@@ -12 +12 @@\n-x\n+y\n"},
			{oct, "--- a/cmd/a.go\n+++ b/cmd/a.go\n@@ -22 +22 @@\n-x\n+y\n"},
		},
		3: {{oct.Add(2 * time.Hour), "--- a/cmd/c.go\n+++ b/cmd/c.go\n@@ -4,7 +4,7 @@\n a\n b\n c\n-d\n+D\n e\n f\n g\n"}},
	}
	want := "claude, on 1 PRs it reviewed (#3 to #3): 1 findings, 1 addressed (100%), 0 declined, not priced\n" +
		"copilot, on 1 PRs it reviewed (#5 to #5): 1 findings, 0 addressed (0%), 0 declined, $10.00 for none addressed\n" +
		"cubic, on 2 PRs it reviewed (#2 to #1): 3 findings, 1 addressed (33%), 1 declined, $40.00 per addressed finding\n" +
		"dkoosis, on 1 PRs it reviewed (#4 to #4): 1 findings, 0 addressed (0%), 0 declined, not priced\n" +
		"gemini, on 1 PRs it reviewed (#12 to #12): 0 findings, 0 addressed, 0 declined, $0.50 for none addressed\n" +
		"pre-push, on 1 PRs it reviewed (#4 to #4): 3 findings, 2 addressed (67%), 1 declined, $0.12 per addressed finding\n" +
		"pre-push+test, on 2 PRs it reviewed (#11 to #10): 3 findings, 2 addressed (67%), 0 declined, $0.70 per addressed finding, 2 with a failing test\n"
	if got := addressed(lastReviewed(prs, remarks), prs, remarks, commits); got != want {
		t.Errorf("addressed =\n%s\nwant\n%s", got, want)
	}
	// A bot is measured on its own last ownWindow PRs, however few of the
	// repo's recent PRs it reviewed.
	var many []pr
	for n := ownWindow + 5; n > 0; n-- {
		many = append(many, pr{Number: n, Reviews: review("cubic-dev-ai", "", oct)})
	}
	own := lastReviewed(many, nil)["cubic"]
	if len(own) == 0 {
		t.Fatal("lastReviewed kept no cubic PRs")
	}
	if len(own) != ownWindow || own[0].Number != ownWindow+5 {
		t.Errorf("lastReviewed kept %d PRs from #%d, want the newest %d", len(own), own[0].Number, ownWindow)
	}
}

// The simplify lines sum, for each model, the newest 20 PRs whose body has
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
