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
	raw, err := command(ctx, "gh", "pr", "list", "--state", "open", "--json", "number,title,headRefName,statusCheckRollup,reviewDecision")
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

// reviewer is who is asked to review p. A stub on hold until snipe can
// score a change (sdloop-1sk.2): it asks no one, and never a reviewer that
// has a quota or costs money.
func reviewer(pr) string { return "" }

// prNext is the step the first open PR needs, ahead of any bead: finish
// what is shipping before starting more.
func prNext(prs []pr) (string, bool) {
	if len(prs) == 0 {
		return "", false
	}
	p := prs[0]
	n := strconv.Itoa(p.Number)
	switch {
	case p.ci() == "failing":
		return "fix CI on #" + n + ": gh pr checks " + n, true
	case p.ReviewDecision == "CHANGES_REQUESTED":
		return "answer the review on #" + n, true
	case p.ci() == "running":
		return "wait for CI on #" + n + ": gh pr checks " + n + " --watch", true
	case reviewer(p) != "":
		return "ask " + reviewer(p) + " to review #" + n, true
	}
	return "merge #" + n + ": gh pr merge " + n + " --squash --delete-branch", true
}
