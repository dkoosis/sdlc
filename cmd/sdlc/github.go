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
// goes on without it, well inside the hook's 20s.
const sourceWait = 3 * time.Second

// openPRs reads the repo's open PRs from GitHub. When gh cannot answer, it
// returns a one-line note instead, so the banner still prints.
func openPRs(ctx context.Context) ([]pr, string) {
	ctx, cancel := context.WithTimeout(ctx, sourceWait)
	defer cancel()
	var prs []pr
	raw, err := command(ctx, "gh", "pr", "list", "--state", "open", "--json", "number,title,headRefName,statusCheckRollup,reviewDecision,files")
	if err == nil {
		err = decode(raw, &prs)
	}
	if err != nil {
		return nil, "GitHub unavailable: " + why(ctx, err)
	}
	return prs, ""
}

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
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	State      string `json:"state"`
}

// ci is the PR's checks in one word: failing, running or green. A PR with
// no checks yet is running: main requires the check job.
func (p pr) ci() string {
	running := len(p.Checks) == 0
	for _, c := range p.Checks {
		switch {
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
// session. Not .claude-plugin/: a version bump only carries reviewed
// changes. A name ending in "/" is a directory at the root.
var dkReviews = []string{"SPEC.md", "AGENTS.md", "CLAUDE.md", ".claude/", "hooks/", "bin/sdlc", "Makefile", ".golangci.yml", ".github/"}

// reviewer is who reviews p: dk when it touches dkReviews, else no one, since
// no reviewer has budget left. A stand-in, to be replaced once snipe can
// score a change (sdlc-1sk.2); it never asks a reviewer that costs money.
func reviewer(p pr) string {
	for _, f := range p.Files {
		for _, n := range dkReviews {
			if f.Path == n || strings.HasSuffix(n, "/") && strings.HasPrefix(f.Path, n) {
				return "dk"
			}
		}
	}
	return ""
}

// prNext is the step the first open PR needs, ahead of any bead: finish
// what is shipping before starting more.
func prNext(prs []pr) (step, bool) {
	if len(prs) == 0 {
		return step{}, false
	}
	p := prs[0]
	n := strconv.Itoa(p.Number)
	switch {
	case p.ci() == "failing":
		return step{stage: "build", do: "fix CI on #" + n + ": gh pr checks " + n, why: "a failing check means it doesn't work yet, and main takes only green PRs"}, true
	case p.ReviewDecision == "CHANGES_REQUESTED":
		return step{stage: "test", do: "answer the review on #" + n, why: "a reviewer asked for changes", skill: "findings"}, true
	case titleFault(p.Title) != "":
		return step{stage: "test", do: "retitle #" + n + ": gh pr edit " + n + " --title …", why: titleFault(p.Title) + ", and the title becomes the commit subject", skill: "commit"}, true
	case p.ci() == "running":
		return step{stage: "build", do: "wait for CI on #" + n + ": gh pr checks " + n + " --watch", why: "CI has not yet shown that it works"}, true
	case reviewer(p) == "dk":
		return step{stage: "test", do: "dk reviews and merges #" + n + ": gh pr diff " + n, why: "it changes the spec, the gate or what steers agents, which only dk reviews"}, true
	}
	return step{stage: "ship", do: "merge #" + n + ": bin/sdlc merge " + n, why: "CI is green and no review is pending: merging makes it live"}, true
}
