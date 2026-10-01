package main

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strconv"
)

// Land merges a PR that is green and answered (SPEC.md, R14). Anything
// it cannot read goes to dk.
type Land struct {
	PR int `arg:"" help:"The PR's number."`
}

// findings is what reviewers left on a PR: the inline threads, and the
// comments and reviews in the conversation, oldest first.
type findings struct {
	Threads struct {
		Nodes []thread `json:"nodes"`
	} `json:"reviewThreads"`
	Comments struct {
		Nodes []remark `json:"nodes"`
	} `json:"comments"`
	Reviews struct {
		Nodes []remark `json:"nodes"`
	} `json:"reviews"`
}

// thread is one inline finding and its replies.
type thread struct {
	Resolved bool   `json:"isResolved"`
	Path     string `json:"path"`
	Comments struct {
		Nodes []remark `json:"nodes"`
	} `json:"comments"`
}

// remark is a comment, or a review with its summary as the body.
type remark struct {
	Author struct {
		Type  string `json:"__typename"`
		Login string `json:"login"`
	} `json:"author"`
	Body      string `json:"body"`
	URL       string `json:"url"`
	CreatedAt string `json:"createdAt"`
}

const findingsQuery = `query($owner: String!, $repo: String!, $n: Int!) {
  repository(owner: $owner, name: $repo) { pullRequest(number: $n) {
    reviewThreads(first: 100) { nodes { isResolved path comments(first: 100) { nodes { author { login } } } } }
    comments(first: 100) { nodes { author { __typename login } body url createdAt } }
    reviews(first: 100) { nodes { author { __typename login } body url createdAt } }
  } }
}`

func (l Land) run(ctx context.Context, out io.Writer) error {
	n := strconv.Itoa(l.PR)
	var p pr
	raw, err := command(ctx, "gh", "pr", "view", n, "--json", "number,title,headRefName,statusCheckRollup,reviewDecision,files")
	if err == nil {
		err = decode(raw, &p)
	}
	if err != nil {
		return err
	}
	var reply struct {
		Data struct {
			Repository struct {
				PullRequest findings `json:"pullRequest"`
			} `json:"repository"`
		} `json:"data"`
	}
	raw, err = command(ctx, "gh", "api", "graphql", "-F", "owner={owner}", "-F", "repo={repo}", "-F", "n="+n, "-f", "query="+findingsQuery)
	if err == nil {
		err = decode(raw, &reply)
	}
	if err != nil {
		return err
	}
	if reason, forDK := refusal(p, reply.Data.Repository.PullRequest); reason != "" {
		if forDK {
			if _, err := command(ctx, "gh", "pr", "edit", n, "--add-label", "needs-dk"); err != nil {
				return fmt.Errorf("#%s not merged: %s; and the needs-dk label failed: %w", n, reason, err)
			}
			reason += "; labelled needs-dk"
		}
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
	return write(out, fmt.Sprintf("merged #%s %s; main is fast-forwarded\n", n, p.Title))
}

// refusal is why p must not merge, or "" when it may: every check passed,
// every finding has a reply or a resolution, and the level permits.
// forDK marks what land cannot read: it guesses nothing and sends the PR
// to dk.
func refusal(p pr, f findings) (reason string, forDK bool) {
	if len(p.Checks) == 0 {
		return "no check has run yet", false
	}
	for _, c := range p.Checks {
		switch c.result() {
		case "fail":
			return "check " + c.name() + " failed", false
		case "running":
			return "check " + c.name() + " is still running", false
		case "":
			return "cannot read check " + c.name() + " (" + c.Conclusion + c.State + ")", true
		}
	}
	if p.ReviewDecision == "CHANGES_REQUESTED" {
		return "a reviewer asked for changes", false
	}
	for _, t := range f.Threads.Nodes {
		c := t.Comments.Nodes
		if !t.Resolved && len(c) > 0 && c[len(c)-1].Author.Login == c[0].Author.Login {
			return "the finding on " + t.Path + " by " + c[0].Author.Login + " has no reply and is not resolved", false
		}
	}
	// A bot's review and its refusal arrive the same way (REVIEWERS.md,
	// Traps), so its words in the conversation stand as a finding until
	// someone answers after them.
	said := slices.Concat(f.Comments.Nodes, f.Reviews.Nodes)
	for _, r := range said {
		if r.Author.Type != "Bot" || r.Body == "" {
			continue
		}
		answered := slices.ContainsFunc(f.Comments.Nodes, func(a remark) bool {
			return a.Author.Type != "Bot" && a.CreatedAt > r.CreatedAt // RFC 3339 sorts as text
		})
		if !answered {
			return "cannot tell whether " + r.Author.Login + " left a finding, and no one answered it: " + r.URL, true
		}
	}
	if reviewer(p) == "dk" {
		return "it changes the spec, the gate or what steers agents, which dk reviews and merges", false
	}
	return "", false
}

// result is one check in a word: pass, fail or running; "" when land
// cannot read it.
func (c check) result() string {
	switch {
	case slices.Contains([]string{"FAILURE", "CANCELLED", "TIMED_OUT", "ACTION_REQUIRED", "STARTUP_FAILURE"}, c.Conclusion),
		c.State == "FAILURE", c.State == "ERROR":
		return "fail"
	case c.State == "PENDING", c.State == "EXPECTED", c.State == "" && c.Status != "COMPLETED":
		return "running"
	case slices.Contains([]string{"SUCCESS", "NEUTRAL", "SKIPPED"}, c.Conclusion), c.State == "SUCCESS":
		return "pass"
	}
	return ""
}

// name is the check run's name, or the commit status's context.
func (c check) name() string {
	return c.Name + c.Context
}
