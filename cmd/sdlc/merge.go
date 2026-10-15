package main

import (
	"context"
	"errors"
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
		Nodes []say `json:"nodes"`
	} `json:"comments"`
}

const threadsQuery = `query($owner: String!, $repo: String!, $n: Int!) {
  repository(owner: $owner, name: $repo) { pullRequest(number: $n) {
    reviewThreads(first: 100) { nodes { isResolved path comments(first: 100) { nodes { author { login } } } } }
  } }
}`

func (m Merge) run(ctx context.Context, out io.Writer) error {
	n := strconv.Itoa(m.PR)
	p, threads, err := readPR(ctx, n)
	if err != nil {
		return err
	}
	checkQuotas(ctx, time.Now())
	benchNotices(p, time.Now())
	_, _, reason := waitsOn(p, threads, benched(time.Now()))
	if p.State == "CLOSED" {
		reason = "it is closed"
	}
	if reason != "" && p.State != "MERGED" {
		return fmt.Errorf("#%s not merged: %s", n, reason)
	}
	msg, err := land(ctx, p)
	if werr := write(out, msg); err == nil {
		err = werr
	}
	return err
}

// readPR reads PR n as merge judges it: its state, its snipe score, its
// review threads, when Copilot was asked, and how far its head is behind main.
func readPR(ctx context.Context, n string) (pr, []thread, error) {
	var p pr
	err := ghJSON(ctx, &p, "pr", "view", n, "--json", prFields)
	if err != nil || p.State != "OPEN" && p.State != "" {
		return p, nil, err // a merged or closed PR has no threads to answer and no head to compare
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
	if err := ghJSON(ctx, &reply, "api", "graphql", "-F", "owner={owner}", "-F", "repo={repo}", "-F", "n="+n, "-f", "query="+threadsQuery); err != nil {
		return p, nil, err
	}
	raw, err := command(ctx, "gh", "api", "repos/{owner}/{repo}/compare/main..."+p.Head, "--jq", ".behind_by")
	if err == nil {
		p.Behind, err = strconv.Atoi(raw)
	}
	if err != nil {
		return p, nil, fmt.Errorf("#%s: how far it is behind main: %w", n, err)
	}
	return requested(ctx, rated(ctx, p)), reply.Data.Repository.PullRequest.Threads.Nodes, nil
}

// land merges p, or finds it merged, then settles it. Call it only once
// waitsOn has nothing. A PR whose rating called for a bot, with every bot
// benched, says so on the PR once it has merged (unreviewed): a failed
// merge leaves no comment that says it merged.
func land(ctx context.Context, p pr) (string, error) {
	n := strconv.Itoa(p.Number)
	if p.State == "MERGED" {
		return settle(ctx, p, "#"+n+" was already merged\n")
	}
	if _, err := command(ctx, "gh", "pr", "merge", n, "--squash", "--delete-branch"); err != nil {
		return "", err
	}
	var noted error
	if note := unreviewed(p, time.Now()); note != "" {
		if _, err := command(ctx, "gh", "pr", "comment", n, "--body", note); err != nil {
			noted = fmt.Errorf("#%s merged, but its comment that no bot reviewed it is not posted: %w", n, err)
		}
	}
	msg, err := settle(ctx, p, fmt.Sprintf("merged #%s %s\n", n, p.Title))
	return msg, errors.Join(noted, err)
}

// settle closes the beads a merged p closes and fast-forwards main; a failed step does not stop the rest.
func settle(ctx context.Context, p pr, msg string) (string, error) {
	n := strconv.Itoa(p.Number)
	var failed []error
	for _, id := range closes(p.Body) {
		if _, err := command(ctx, "bd", "close", id, "--reason", closeReason(p)); err != nil {
			failed = append(failed, fmt.Errorf("#%s merged, but %s is not closed: %w", n, id, err))
			continue
		}
		msg += "closed " + id + "\n"
	}
	// gh moves the checkout to main when it was on the PR's branch
	branch, err := command(ctx, "git", "branch", "--show-current")
	forward := []string{"fetch", "origin", "main:main"}
	if branch == "main" {
		forward = []string{"pull", "--ff-only", "origin", "main"}
	}
	if err == nil {
		_, err = command(ctx, "git", forward...)
	}
	if err != nil {
		failed = append(failed, fmt.Errorf("#%s merged, but main is not fast-forwarded: %w", n, err))
	} else {
		msg += "main is fast-forwarded\n"
	}
	for _, line := range freshen(ctx) {
		msg += line + "\n"
	}
	return msg, errors.Join(failed...)
}

var closesLine = regexp.MustCompile(`(?m)^Closes: (\S+)\s*$`)

// closeReason is what bd records when a merged PR closes a bead.
func closeReason(p pr) string {
	return "Merged as PR " + strconv.Itoa(p.Number) + ": " + p.Title
}

// closes is the beads a PR's body says it closes, one "Closes: <id>" line
// each, as ship writes them (prBody).
func closes(body string) []string {
	var ids []string
	for _, m := range closesLine.FindAllStringSubmatch(body, -1) {
		ids = append(ids, m[1])
	}
	return ids
}
