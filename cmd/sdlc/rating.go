package main

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The routing table: who reviews a change, by the lines of code it
// changes. Bot review is scarce and costly, and rating exists only to spend
// it where it pays: over large lines, or any deleted test line, goes to a
// bot not benched (reviewer); under small lines, to no one, as green CI is
// enough; between, to the pre-push review alone. snipe's score is in the
// reason, as --outcomes records it, but no level turns on it.
//
// 2026-10-27, PRs #331-#390: code lines predicted pre-push findings at
// Spearman +0.45 and rework at +0.23, snipe's score at +0.33 and +0.20, and
// no PR scored 0.50. Under 25 lines, 0 of 27 reworked, 0.37 findings a PR;
// 25 to 100, 3 of 16, 1.4 findings, bots adding 0.21; over 100, 3 of 9,
// 2.6 findings, bots adding 1.1 (dk, "ship line routing").
const (
	small = 25
	large = 100
)

// codeLines is the lines p adds and removes in code.
func (p pr) codeLines() int {
	n := 0
	for _, f := range p.Files {
		if code(f.Path) {
			n += f.Additions + f.Deletions
		}
	}
	return n
}

// testLines is the lines p adds and removes in tests (test).
func (p pr) testLines() int {
	n := 0
	for _, f := range p.Files {
		if test(f.Path) {
			n += f.Additions + f.Deletions
		}
	}
	return n
}

// cutsTests is whether p deletes lines from a test (test). CI passes more
// easily with fewer tests, so a deletion buys a second reader (sdlc-4w6.6).
func (p pr) cutsTests() bool {
	return slices.ContainsFunc(p.Files, func(f file) bool { return test(f.Path) && f.Deletions > 0 })
}

// weight is the facts p is routed on, in words: the reason on the PR, or
// the one rate gives when the PR carries none.
func (p pr) weight() string {
	if _, why, ok := strings.Cut(p.Rating, ": "); ok {
		return why
	}
	lines := " and it changes " + strconv.Itoa(p.codeLines()) + " lines of code"
	if p.cutsTests() {
		lines += ", and it deletes test lines"
	}
	if p.Score == nil {
		return "snipe could not score it (" + p.Unscored + ")" + lines
	}
	return fmt.Sprintf("snipe scores it %.2f", *p.Score) + lines
}

// rate is p's review level and why: high when it touches dkReviews; none
// with no code, or under small lines; medium over large lines; low between.
// A PR that deletes test lines is medium unless it is high. A rule change
// rates nothing: dk reads it after the merge, in the banner (rulesSince),
// so the reason only names it (dk, 2026-10-27, nug ba577394cffc). A high PR
// for dk that changes code names its score too, so --outcomes can set every
// score against later fixes.
func rate(p pr) (level, why string) {
	lines, cuts := p.codeLines(), p.cutsTests()
	var what string
	for _, f := range p.Files {
		for _, n := range dkReviews {
			if f.Path == moduleMap && p.Leaf {
				continue
			}
			if f.Path == n || strings.HasSuffix(n, "/") && strings.HasPrefix(f.Path, n) {
				what = f.Path
			}
		}
	}
	if what != "" {
		if p.Rating != "" {
			return levelHigh, p.weight() // the rating's own words
		}
		tail := ", which only dk reviews"
		if lines > 0 || cuts {
			tail += "; " + p.weight()
		}
		return levelHigh, "it changes " + shortPath(what, statusLen-len([]rune("high: it changes "+tail))) + tail
	}
	level = "low"
	switch {
	case cuts || lines > large:
		level = levelMedium
	case lines < small:
		level = levelNone
	}
	if p.Rules != "" && p.Rating == "" {
		return level, "it changes " + p.Rules + "; " + p.weight()
	}
	return level, p.weight()
}

// shortPath is path in at most n runes, its start cut to "…" when it is
// longer, so a long path leaves room for the score after it.
func shortPath(path string, n int) string {
	r := []rune(path)
	if len(r) <= n || n < 1 {
		return path
	}
	return "…" + string(r[len(r)-n+1:])
}

// statusLen is the most runes GitHub keeps of a commit status's text.
const statusLen = 140

// ratingStatus is the commit status that holds a PR's rating: its text is
// "<level>: <why>", on the PR's head commit, where gh pr checks shows it.
const ratingStatus = "sdlc/review"

// rating is p with the rating its head commit carries, read and never
// written: the banner reads PRs this way. A head with none is routed on
// rate alone, with no score; merge and the sweep rate it (rated) first.
// The error is gh's, when the head is rated but the read failed.
func rating(ctx context.Context, p pr) (pr, error) {
	if !slices.ContainsFunc(p.Checks, func(c check) bool { return c.Context == ratingStatus }) {
		p.Unscored = "its head is not rated yet; sdlc merge rates it"
		return p, nil
	}
	gh, cancel := context.WithTimeout(ctx, sourceWait)
	defer cancel()
	var err error
	p.Rating, err = command(gh, "gh", "api", "repos/{owner}/{repo}/commits/"+p.Head+"/statuses", "--jq", `first(.[]|select(.context=="`+ratingStatus+`")).description`)
	return p, err
}

// rated is p with the rating its head commit carries. A head with none is
// rated now and the rating written there, so a push is rated again and an
// old rating cannot stay current. If GitHub does not take it, p is routed
// on rate alone.
func rated(ctx context.Context, p pr) pr {
	if p, _ = rating(ctx, p); p.Rating != "" {
		return p
	}
	p.Score, p.Unscored = score(ctx, "origin/main", "origin/"+p.Branch)
	p.Rules, p.Leaf = rules(ctx, "origin/main", "origin/"+p.Branch)
	gh, cancel := context.WithTimeout(ctx, 2*sourceWait)
	defer cancel()
	level, why := rate(p)
	text := []rune(level + ": " + why)
	text = text[:min(len(text), statusLen)]
	if _, err := command(gh, "gh", "api", "repos/{owner}/{repo}/statuses/"+p.Head, "-f", "state=success", "-f", "context="+ratingStatus, "-f", "description="+string(text)); err == nil {
		p.Rating = string(text)
	}
	return p
}

// level is p's review level, from the rating on the PR, or from rate when
// it carries none.
func (p pr) level() string {
	level, _, ok := strings.Cut(p.Rating, ": ")
	if !ok {
		level, _ = rate(p)
	}
	return level
}

// score is snipe's 0-1 risk score for the diff of head against base, or
// nil and why snipe could not give one: no index, no changed Go files, the
// branch not fetched, or snipe not installed. The index is refreshed first:
// snipe heals a stale one only for small changes, and gives no score on the
// rest. A full rebuild takes longer than sourceWait, so the refresh has indexWait.
func score(ctx context.Context, base, head string) (*float64, string) {
	index, cancel := context.WithTimeout(ctx, indexWait)
	defer cancel()
	if _, err := command(index, "snipe", "index", "--embed-mode=off"); err != nil {
		if index.Err() != nil {
			return nil, "snipe index: no answer in " + indexWait.String()
		}
		return nil, "snipe index: " + why(index, err)
	}
	ctx, cancel = context.WithTimeout(ctx, sourceWait)
	defer cancel()
	base, err := command(ctx, "git", "merge-base", base, head)
	if err != nil {
		return nil, head + " is not fetched"
	}
	raw, err := command(ctx, "snipe", "risk", base, head, "--format=json")
	if err != nil {
		return nil, "snipe risk: " + why(ctx, err)
	}
	return risk(raw)
}

// indexWait is how long snipe may take to refresh its index before a PR
// goes unscored. Only merge, ship and the sweep score; the banner reads the
// rating, so this wait never holds it up.
const indexWait = 60 * time.Second

// risk reads snipe risk's JSON (snipe's docs/contracts/risk-json.md): the
// score, or nil and snipe's note when it is degraded.
func risk(raw string) (*float64, string) {
	var reply struct {
		Results []struct {
			Score    *float64 `json:"score"`
			Degraded bool     `json:"degraded"`
			Note     string   `json:"note"`
		} `json:"results"`
	}
	if err := decode(raw, &reply); err != nil || len(reply.Results) == 0 {
		return nil, "snipe risk gave no result"
	}
	r := reply.Results[0]
	if r.Degraded || r.Score == nil {
		return nil, r.Note
	}
	return r.Score, ""
}
