package main

import (
	"context"
	"slices"
	"strconv"
	"strings"
)

// The routing table: who reviews a change, by the lines of code it
// changes. Bot review is scarce and costly, and rating exists only to spend
// it where it pays: over large lines, or any deleted test line, goes to a
// bot not benched (reviewer); under small lines, to no one, as green CI is
// enough; between, to the pre-push review alone.
//
// Why these cut-offs: REVIEWERS.md.
const (
	small = 25
	large = 100
	// cubicOver is the lines of code a PR must change over for cubic to be
	// asked: its quota goes to the largest PRs and lasts the month.
	cubicOver = 1150
)

// linesIn is the lines p adds and removes in files keep accepts (code, test).
func (p pr) linesIn(keep func(string) bool) int {
	n := 0
	for _, f := range p.Files {
		if keep(f.Path) {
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
// the one rate gives when the PR carries none or a stale one (given).
func (p pr) weight() string {
	if level, why, ok := strings.Cut(p.Rating, ": "); ok && given(level) {
		return why
	}
	lines := "it changes " + strconv.Itoa(p.linesIn(code)) + " lines of code"
	if p.cutsTests() {
		lines += ", and it deletes test lines"
	}
	return lines
}

// rate is p's review level and why: none with no code, or under small
// lines; medium over large lines, or when it deletes test lines; low
// between. No path rates higher: the gate, hooks and settings are read like
// any code. A rule change rates nothing: dk reads it after the merge, in his
// weekly digest (Digest), so the reason only names it.
func rate(p pr) (level, why string) {
	lines, cuts := p.linesIn(code), p.cutsTests()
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

// statusLen is the most runes GitHub keeps of a commit status's text.
const statusLen = 140

// ratingStatus is the commit status that holds a PR's rating: its text is
// "<level>: <why>", on the PR's head commit, where gh pr checks shows it.
const ratingStatus = "sdlc/review"

// rating is p with the rating its head commit carries, read and never
// written: the banner reads PRs this way. A head with none is routed on
// rate alone; merge and the sweep rate it (rated) first.
// The error is gh's, when the head is rated but the read failed.
func rating(ctx context.Context, p pr) (pr, error) {
	if !slices.ContainsFunc(p.Checks, func(c check) bool { return c.Context == ratingStatus }) {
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
	p, err := rating(ctx, p)
	if p.Rating != "" {
		return p
	}
	p.RatingUnread = err != nil
	p.Rules = rules(ctx, "origin/main", "origin/"+p.Branch)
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
// it carries none or a stale one (given).
func (p pr) level() string {
	level, _, ok := strings.Cut(p.Rating, ": ")
	if !ok || !given(level) {
		level, _ = rate(p)
	}
	return level
}

// given is whether rate still gives level. A head rated high before no path
// rated higher than its lines is stale, and is rated again by its lines.
func given(level string) bool {
	return level == levelNone || level == "low" || level == levelMedium
}
