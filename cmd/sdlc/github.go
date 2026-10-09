package main

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
)

// sourceWait is how long a source other than bd may take before the banner
// goes on without it, well inside the hook's 30s.
const sourceWait = 3 * time.Second

// openPRs reads the repo's open PRs from GitHub. When gh cannot answer, it
// returns a one-line note instead, so the banner still prints.
func openPRs(ctx context.Context) ([]pr, string) {
	// the wait is gh's alone: each score has its own (score)
	gh, cancel := context.WithTimeout(ctx, sourceWait)
	defer cancel()
	var prs []pr
	raw, err := command(gh, "gh", "pr", "list", "--state", "open", "--json", prFields)
	if err == nil {
		err = decode(raw, &prs)
	}
	if err != nil {
		return nil, "GitHub unavailable: " + why(gh, err)
	}
	for i := range prs {
		prs[i] = rated(ctx, prs[i])
	}
	return prs, ""
}

// mergedPRs reads the repo's last merged PRs, for the beads they close. When
// gh cannot answer, it returns a one-line note instead, so the banner says
// it could not check.
func mergedPRs(ctx context.Context) ([]pr, string) {
	gh, cancel := context.WithTimeout(ctx, sourceWait)
	defer cancel()
	var prs []pr
	raw, err := command(gh, "gh", "pr", "list", "--state", "merged", "--limit", "20", "--json", "number,title,body")
	if err == nil {
		err = decode(raw, &prs)
	}
	if err != nil {
		return nil, "merged PRs unavailable, so a bead they closed may still show open: " + why(gh, err)
	}
	return prs, ""
}

// mergedNext is the step a bead needs when a merged PR closes it and bd
// still holds it open: close it, naming the PR. sdlc merge closes a PR's
// beads, but dk merges the PRs he reviews on GitHub, where nothing does.
func mergedNext(merged []pr, open []bead) (step, bool) {
	for _, p := range merged {
		for _, id := range closes(p.Body) {
			if slices.ContainsFunc(open, func(b bead) bool { return b.ID == id }) {
				n := strconv.Itoa(p.Number)
				return step{stage: "ship", do: "close " + id + ": bd close " + id + " --reason " + shellQuote("Merged as PR "+n+": "+p.Title), why: "PR #" + n + " closes it and has merged, but bd still holds it open"}, true
			}
		}
	}
	return step{}, false
}

// shellQuote is s as one shell word, so a step run as written passes it
// unchanged, whatever a PR title holds.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// prFields is what the engine reads of a PR.
const prFields = "number,state,title,body,headRefName,headRefOid,statusCheckRollup,reviewDecision,files,comments,reviews"

// why is the short reason a source failed.
func why(ctx context.Context, err error) string {
	var exit *exec.ExitError
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return "no answer in " + sourceWait.String()
	case errors.Is(err, exec.ErrNotFound):
		return "not installed"
	case errors.As(err, &exit) && len(exit.Stderr) > 0:
		line, _, _ := strings.Cut(strings.TrimSpace(string(exit.Stderr)), "\n")
		return line
	}
	return err.Error()
}

// check is one CI check on a PR: a check run has a status and, once
// completed, a conclusion; a commit status has only a state.
type check struct {
	Name       string `json:"name"`
	Context    string `json:"context"`
	StartedAt  string `json:"startedAt"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	State      string `json:"state"`
}

// ci is the PR's checks in one word: failing, running or green. A PR with
// no checks yet is running: main requires the check job. A run that a newer
// run of the same check replaced is not read: GitHub cancels the first of
// two runs started together, and a re-run answers a failure. The rating
// (ratingStatus) is not a check: a PR that has only it is still running.
func (p pr) ci() string {
	running := !slices.ContainsFunc(p.Checks, func(c check) bool { return c.Context != ratingStatus })
	for _, c := range p.Checks {
		switch {
		case c.Name != "" && slices.ContainsFunc(p.Checks, func(o check) bool { return o.Name == c.Name && o.StartedAt > c.StartedAt }):
		case slices.Contains([]string{"FAILURE", "CANCELLED", "TIMED_OUT", "ACTION_REQUIRED", "STARTUP_FAILURE"}, c.Conclusion),
			c.State == "FAILURE", c.State == "ERROR":
			return "failing"
		case c.State == "PENDING", c.State == "" && c.Status != "COMPLETED":
			running = true
		}
	}
	if running {
		return "running"
	}
	return "green"
}

// dkReviews is what a PR touches that only dk reviews: the spec, the gate
// and what steers agents, hooks included, since a hook runs in every
// session. reviewer (review.go) reads it. Not .claude-plugin/: a version bump only carries reviewed
// changes. A name ending in "/" is a directory at the root. The module map
// holds a repo's walls and test ceilings (mnemd); a repo without one is not
// affected.
var dkReviews = []string{"SPEC.md", "AGENTS.md", "CLAUDE.md", ".claude/", "hooks/", "bin/sdlc", "Makefile", ".golangci.yml", ".github/", "docs/module-map.yaml"}

// prNext is the step the first open PR needs, ahead of any bead: finish
// what is shipping before starting more. benched is the reviewers out of
// budget.
func prNext(prs []pr, benched map[string]bool) (step, bool) {
	if len(prs) == 0 {
		return step{}, false
	}
	p := prs[0]
	n := strconv.Itoa(p.Number)
	what, b, _ := waitsOn(p, nil, benched)
	switch {
	case what == "failing":
		return step{stage: "build", do: "fix CI on #" + n + ": gh pr checks " + n, why: "a failing check means it doesn't work yet, and main takes only green PRs"}, true
	case what == "changes":
		return step{stage: "test", do: "answer the review on #" + n, why: "a reviewer asked for changes", skill: "findings"}, true
	case titleFault(p.Title) != "":
		return step{stage: "test", do: "retitle #" + n + ": gh pr edit " + n + " --title …", why: titleFault(p.Title) + ", and the title becomes the commit subject", skill: "commit"}, true
	case what == "running":
		return step{stage: "build", do: "wait for CI on #" + n + ": gh pr checks " + n + " --watch", why: "CI has not yet shown that it works"}, true
	case what == "dk":
		return step{stage: "test", do: "dk reviews and merges #" + n + ": gh pr diff " + n, why: "it changes the spec, the gate or what steers agents, or snipe scores it high: only dk reviews those"}, true
	case what != "":
		return reviewStep(p, b, what == "wait"), true
	}
	why := "CI is green and no review is pending: merging makes it live"
	if strings.HasPrefix(p.weight(), "snipe could not") && p.codeLines() > 0 {
		why += "; " + p.weight()
	}
	return step{stage: "ship", do: "merge #" + n + ": bin/sdlc merge " + n, why: why}, true
}
