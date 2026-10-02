package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// bot is a review bot: the login its reviews arrive under and the PR
// comment that asks it (REVIEWERS.md, the table).
type bot struct {
	name, login, ask string
}

var (
	codex = bot{"codex", "chatgpt-codex-connector", "@codex review"}
	cubic = bot{"cubic", "cubic-dev-ai", "@cubic-dev-ai review this PR"}
)

// The routing table: who reviews a change, by snipe's risk score and the
// lines of code changed. A score of high and up goes to dk, medium and up
// to the stronger bot first, a lower one to the cheaper bot first, and a
// low score under small lines to no one: green CI is enough. The scores
// are where snipe's own verdict turns medium and high. Of sdlc's first 30
// code PRs, 14 of the 15 scored medium needed a later fix, 2 of the 15
// scored lower did, and none of the 5 that were also under small.
const (
	high   = 7
	medium = 2
	small  = 25
)

var (
	forMedium = []bot{cubic, codex}
	forLow    = []bot{codex, cubic}
)

// say is a comment or a review on a PR.
type say struct {
	Author struct {
		Login string `json:"login"`
	} `json:"author"`
	Body string `json:"body"`
}

// codeLines is the lines p adds and removes outside markdown and Go tests.
func (p pr) codeLines() int {
	n := 0
	for _, f := range p.Files {
		if filepath.Ext(f.Path) != ".md" && !strings.HasSuffix(f.Path, "_test.go") {
			n += f.Additions + f.Deletions
		}
	}
	return n
}

// weight is the facts p is routed on, in words.
func (p pr) weight() string {
	return "snipe scores it " + strconv.Itoa(p.Score) + " and it changes " + strconv.Itoa(p.codeLines()) + " lines of code"
}

// reviewer is who reviews p: dk when it touches dkReviews or scores high;
// else the first bot in the score's row of the routing table that is not
// benched; else no one.
func reviewer(p pr, benched map[string]bool) string {
	for _, f := range p.Files {
		for _, n := range dkReviews {
			if f.Path == n || strings.HasSuffix(n, "/") && strings.HasPrefix(f.Path, n) {
				return "dk"
			}
		}
	}
	lines := p.codeLines()
	row := forLow
	switch {
	case lines == 0:
		return ""
	case p.Score >= high:
		return "dk"
	case p.Score >= medium:
		row = forMedium
	case lines < small:
		return ""
	}
	for _, b := range row {
		if !benched[b.name] {
			return b.name
		}
	}
	return ""
}

// awaits is the bot p still needs a review from, and whether it has been
// asked. A review is a review object from the bot's login; its comments
// are not read. One reviewer per PR: once any bot has reviewed, p awaits
// no one.
func awaits(p pr, benched map[string]bool) (b bot, asked, ok bool) {
	for _, r := range p.Reviews {
		if r.Author.Login == codex.login || r.Author.Login == cubic.login {
			return bot{}, false, false
		}
	}
	name := reviewer(p, benched)
	i := slices.IndexFunc(forLow, func(b bot) bool { return b.name == name })
	if i < 0 {
		return bot{}, false, false
	}
	b = forLow[i]
	asked = slices.ContainsFunc(p.Comments, func(c say) bool { return strings.TrimSpace(c.Body) == b.ask })
	return b, asked, true
}

// awaitsReview is whether p waits for a review, dk's or a bot's.
func awaitsReview(p pr, benched map[string]bool) bool {
	_, _, bot := awaits(p, benched)
	return bot || reviewer(p, benched) == "dk"
}

// score is snipe's risk score for p's diff, 0 when snipe cannot give one:
// the repo has no Go, snipe is not installed, or the branch is not fetched.
// The index is refreshed first: on a stale one snipe scores every change
// low and does not say so (sn-qtjl.2).
func score(ctx context.Context, p pr) int {
	ctx, cancel := context.WithTimeout(ctx, sourceWait)
	defer cancel()
	head := "origin/" + p.Branch
	base, err := command(ctx, "git", "merge-base", "origin/main", head)
	if err != nil {
		return 0
	}
	if _, err := command(ctx, "snipe", "index", "--embed-mode=off"); err != nil {
		return 0
	}
	var reply struct {
		Results []struct {
			Score int `json:"score"`
		} `json:"results"`
	}
	raw, err := command(ctx, "snipe", "risk", base, head, "--format=json")
	if err != nil || decode(raw, &reply) != nil || len(reply.Results) == 0 {
		return 0
	}
	return reply.Results[0].Score
}

// benchFile is the record of who is out of budget, a line "name<TAB>until"
// each, written by hand when a bot says so. It is outside the plugin, whose
// files every update replaces.
func benchFile() string {
	dir := os.Getenv("XDG_STATE_HOME")
	if dir == "" {
		dir = filepath.Join(os.Getenv("HOME"), ".local", "state")
	}
	return filepath.Join(dir, "sdlc", "benched.tsv")
}

// benched is the reviewers benched past today. No file, no one.
func benched(now time.Time) map[string]bool {
	data, _ := os.ReadFile(benchFile())
	out := map[string]bool{}
	for line := range strings.SplitSeq(string(data), "\n") {
		if name, until, ok := strings.Cut(line, "\t"); ok && until > now.Format(time.DateOnly) {
			out[name] = true
		}
	}
	return out
}

// reviewStep is the step p's bot review needs, when it needs one: ask the
// bot, or wait for it.
func reviewStep(p pr, benched map[string]bool) (step, bool) {
	b, asked, ok := awaits(p, benched)
	if !ok {
		return step{}, false
	}
	n := strconv.Itoa(p.Number)
	if !asked {
		return step{stage: "test", do: fmt.Sprintf("ask %s to review #%s: gh pr comment %s --body %q", b.name, n, n, b.ask), why: p.weight() + ", which is worth a review by " + b.name}, true
	}
	return step{stage: "test", do: "wait for " + b.name + "'s review on #" + n + ": gh pr view " + n + " --comments", why: b.name + " was asked and has left no review; if its comment says it is out of budget, add the line \"" + b.name + "<TAB>the day it resumes, as YYYY-MM-DD\" to " + benchFile()}, true
}
