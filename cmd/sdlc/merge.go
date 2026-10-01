package main

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"time"
)

// Merge merges a PR that is green and answered (SPEC.md, R14).
type Merge struct {
	PR int `arg:"" help:"The PR's number."`
}

// thread is one inline review finding and who wrote in it, oldest first.
type thread struct {
	Resolved bool   `json:"isResolved"`
	Path     string `json:"path"`
	Comments struct {
		Nodes []struct {
			Author struct {
				Login string `json:"login"`
			} `json:"author"`
		} `json:"nodes"`
	} `json:"comments"`
}

const threadsQuery = `query($owner: String!, $repo: String!, $n: Int!) {
  repository(owner: $owner, name: $repo) { pullRequest(number: $n) {
    reviewThreads(first: 100) { nodes { isResolved path comments(first: 100) { nodes { author { login } } } } }
  } }
}`

func (m Merge) run(ctx context.Context, out io.Writer) error {
	n := strconv.Itoa(m.PR)
	var p pr
	raw, err := command(ctx, "gh", "pr", "view", n, "--json", prFields)
	if err == nil {
		err = decode(raw, &p)
	}
	if err != nil {
		return err
	}
	var reply struct {
		Data struct {
			Repository struct {
				PullRequest struct {
					Threads struct {
						Nodes []thread `json:"nodes"`
					} `json:"reviewThreads"`
				} `json:"pullRequest"`
			} `json:"repository"`
		} `json:"data"`
	}
	raw, err = command(ctx, "gh", "api", "graphql", "-F", "owner={owner}", "-F", "repo={repo}", "-F", "n="+n, "-f", "query="+threadsQuery)
	if err == nil {
		err = decode(raw, &reply)
	}
	if err != nil {
		return err
	}
	if reason := refusal(p, reply.Data.Repository.PullRequest.Threads.Nodes, benched(time.Now()), time.Now()); reason != "" {
		return fmt.Errorf("#%s not merged: %s", n, reason)
	}
	if _, err := command(ctx, "gh", "pr", "merge", n, "--squash", "--delete-branch"); err != nil {
		return err
	}
	// gh moves the checkout to main when it was on the PR's branch
	branch, err := command(ctx, "git", "branch", "--show-current")
	if err != nil {
		return err
	}
	forward := []string{"fetch", "origin", "main:main"}
	if branch == "main" {
		forward = []string{"pull", "--ff-only", "origin", "main"}
	}
	if _, err := command(ctx, "git", forward...); err != nil {
		return fmt.Errorf("#%s merged, but main is not fast-forwarded: %w", n, err)
	}
	msg := fmt.Sprintf("merged #%s %s; main is fast-forwarded\n", n, p.Title)
	for _, id := range closes(p.Body) {
		if _, err := command(ctx, "bd", "close", id, "--reason", "Merged as PR "+n+": "+p.Title); err != nil {
			return fmt.Errorf("#%s merged, but %s is not closed: %w", n, id, err)
		}
		msg += "closed " + id + "\n"
	}
	return write(out, msg)
}

var closesLine = regexp.MustCompile(`(?m)^Closes: (\S+)\s*$`)

// closes is the beads a PR's body says it closes, one "Closes: <id>" line
// each, as ship writes them (prBody).
func closes(body string) []string {
	var ids []string
	for _, m := range closesLine.FindAllStringSubmatch(body, -1) {
		ids = append(ids, m[1])
	}
	return ids
}

// refusal is why p must not merge, or "" when it may: CI is green, dk does
// not review it, a reviewer with budget has looked at its code, and every
// finding has a reply or a resolution.
func refusal(p pr, threads []thread, benched map[string]bool, now time.Time) string {
	n := strconv.Itoa(p.Number)
	switch {
	case p.ci() != "green":
		return "CI is " + p.ci() + ": gh pr checks " + n
	case p.ReviewDecision == "CHANGES_REQUESTED":
		return "a reviewer asked for changes"
	case reviewer(p) == "dk":
		return "it changes the spec, the gate or what steers agents, which dk reviews and merges"
	}
	switch ask, wait, _ := route(p, benched, now); {
	case wait != "":
		return wait + " was asked to review it and has not answered"
	case ask != nil:
		return "it changes code and no reviewer has looked at it: bin/sdlc review " + n + " asks " + ask.name
	}
	for _, t := range threads {
		c := t.Comments.Nodes
		if !t.Resolved && len(c) > 0 && c[len(c)-1].Author.Login == c[0].Author.Login {
			return "the finding on " + t.Path + " by " + c[0].Author.Login + " has no reply and is not resolved"
		}
	}
	return ""
}
