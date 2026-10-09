package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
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
	p, threads, err := readPR(ctx, n)
	if err != nil {
		return err
	}
	what, _, reason := waitsOn(p, threads, benched(time.Now()))
	if what == "dk" && terminal() {
		reason = "" // dk, at a terminal: no agent has one
	}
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
// review threads and how far its head is behind main.
func readPR(ctx context.Context, n string) (pr, []thread, error) {
	var p pr
	raw, err := command(ctx, "gh", "pr", "view", n, "--json", prFields)
	if err == nil {
		err = decode(raw, &p)
	}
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
	raw, err = command(ctx, "gh", "api", "graphql", "-F", "owner={owner}", "-F", "repo={repo}", "-F", "n="+n, "-f", "query="+threadsQuery)
	if err == nil {
		err = decode(raw, &reply)
	}
	if err != nil {
		return p, nil, err
	}
	raw, err = command(ctx, "gh", "api", "repos/{owner}/{repo}/compare/main..."+p.Head, "--jq", ".behind_by")
	if err == nil {
		p.Behind, err = strconv.Atoi(raw)
	}
	if err != nil {
		return p, nil, fmt.Errorf("#%s: how far it is behind main: %w", n, err)
	}
	return rated(ctx, p), reply.Data.Repository.PullRequest.Threads.Nodes, nil
}

// land merges p, or finds it merged, then settles it. Call it only once refusal has none.
func land(ctx context.Context, p pr) (string, error) {
	n := strconv.Itoa(p.Number)
	if p.State == "MERGED" {
		return settle(ctx, p, "#"+n+" was already merged\n")
	}
	if _, err := command(ctx, "gh", "pr", "merge", n, "--squash", "--delete-branch"); err != nil {
		return "", err
	}
	return settle(ctx, p, fmt.Sprintf("merged #%s %s\n", n, p.Title))
}

// settle closes the beads a merged p closes and fast-forwards main; a failed step does not stop the rest.
func settle(ctx context.Context, p pr, msg string) (string, error) {
	n := strconv.Itoa(p.Number)
	var failed []error
	for _, id := range closes(p.Body) {
		if _, err := command(ctx, "bd", "close", id, "--reason", "Merged as PR "+n+": "+p.Title); err != nil {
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
	return msg + refreshPlugin(ctx), errors.Join(failed...)
}

// refreshPlugin brings this machine's installed sdlc plugin up to the commit
// just merged, so the next session runs it without dk doing anything. It does
// nothing in any repo but the plugin's own, and a failure is reported, not
// fatal: Claude Code's autoUpdate still catches up at the next start.
func refreshPlugin(ctx context.Context) string {
	top, err := command(ctx, "git", "rev-parse", "--show-toplevel")
	if err != nil {
		return ""
	}
	manifest, _ := os.ReadFile(filepath.Join(strings.TrimSpace(top), ".claude-plugin", "plugin.json"))
	var plugin struct{ Name string }
	if json.Unmarshal(manifest, &plugin) != nil || plugin.Name != "sdlc" {
		return ""
	}
	for _, args := range [][]string{{"plugin", "marketplace", "update", "sdlc"}, {"plugin", "update", "sdlc@sdlc"}} {
		if _, err := command(ctx, "claude", args...); err != nil {
			return "sdlc plugin not refreshed (the next session may run the old one): " + err.Error() + "\n"
		}
	}
	return "sdlc plugin refreshed: the next session runs this merge\n"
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

// waitsOn is what an open PR waits on before it may merge (failing,
// changes, running, dk, ask, wait, finding or behind, and "" when it may
// merge), the bot to ask or wait for, and why, in merge's words. It is the
// one order the banner (prNext), merge (refusal) and the sweep (sweepStep)
// read: failing CI, changes requested, running CI, dk's review, the bot its
// rating calls for, a finding with no reply or resolution, then a head
// behind main, whose green CI ran on an older main. The banner has no
// threads and does not ask how far behind a head is.
func waitsOn(p pr, threads []thread, benched map[string]bool) (what string, b bot, why string) {
	n := strconv.Itoa(p.Number)
	b, asked, due := awaits(p, benched)
	switch {
	case p.ci() == "failing":
		return "failing", bot{}, "CI is failing: gh pr checks " + n
	case p.ReviewDecision == "CHANGES_REQUESTED":
		return "changes", bot{}, "a reviewer asked for changes"
	case p.ci() == "running":
		return "running", bot{}, "CI is running: gh pr checks " + n
	case reviewer(p, benched) == "dk":
		return "dk", bot{}, "it changes the spec, the gate or what steers agents, or snipe scores it high: dk reviews and merges those, on GitHub or with sdlc merge " + n + " in a terminal"
	case due && asked:
		return "wait", b, p.weight() + ": " + reviewStep(p, b, asked).do
	case due:
		return "ask", b, p.weight() + ": " + reviewStep(p, b, asked).do
	}
	for _, t := range threads {
		c := t.Comments.Nodes
		if !t.Resolved && len(c) > 0 && c[len(c)-1].Author.Login == c[0].Author.Login {
			return "finding", bot{}, "the finding on " + t.Path + " by " + c[0].Author.Login + " has no reply and is not resolved"
		}
	}
	if p.Behind > 0 {
		return "behind", bot{}, fmt.Sprintf("it is %d commits behind main, so its CI did not run on main as it is: gh pr update-branch %s", p.Behind, n)
	}
	return "", bot{}, ""
}

// refusal is why p must not merge, or "" when it may (R14).
func refusal(p pr, threads []thread, benched map[string]bool) string {
	_, _, why := waitsOn(p, threads, benched)
	return why
}

// terminal says whether stdin is a terminal: dk typing, not an agent's tool call.
func terminal() bool {
	fi, err := os.Stdin.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}
