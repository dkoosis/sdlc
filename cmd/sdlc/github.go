package main

import (
	"context"
	"errors"
	"os/exec"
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
	raw, err := command(ctx, "gh", "pr", "list", "--state", "open", "--json", "number,title")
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
