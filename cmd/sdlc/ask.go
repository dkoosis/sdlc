package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// rateHead rates the PR of branch at the head just pushed, and writes the
// rating on it (rated), and is the PR so rated. GitHub can show the old head
// and its files, the old diff, for a few seconds after a push, so the PR is
// read again until it shows this head, for headWait. It says why when it
// cannot read the PR at this head; merge or the sweep rates it then.
func rateHead(ctx context.Context, branch string) (pr, error) {
	head, err := command(ctx, "git", "rev-parse", "HEAD")
	if err != nil {
		return pr{}, err
	}
	poll, cancel := context.WithTimeout(ctx, headWait)
	defer cancel()
	var last error // the last read's error, but for one cut off by headWait
	for {
		var p pr
		err := ghJSON(poll, &p, "pr", "view", branch, "--json", prFields)
		if err == nil && p.Head == head {
			p = rateRequested(ctx, p, rated) // a dropped ask keeps its time over a push (requested)
			if threads, err := prThreads(ctx, strconv.Itoa(p.Number)); err == nil {
				writeGate(ctx, p, threads) // a PR rated none has its gate success now
			}
			return p, nil
		}
		if poll.Err() == nil {
			last = err
		}
		select {
		case <-poll.Done():
			return p, cmp.Or(last, errors.New("GitHub did not show its new head within "+headWait.String()))
		case <-time.After(time.Second):
		}
	}
}

// headWait is how long ship waits for GitHub to show the head it pushed.
var headWait = 10 * time.Second

// askBot asks the bot whose turn p is (awaits) to review it, once, as soon
// as it is open, so a PR dk merges on GitHub has had its bot asked; merge
// and the sweep ask only when they run. A benched bot, or one whose limit
// notice is on p (benchNotices), is not asked. When no bot is free it
// runs the Claude reviewer instead (claudeReview). It says whom it asked,
// one line, or nothing.
func askBot(ctx context.Context, p pr) string {
	now := time.Now()
	benchNotices(p, now)
	return askFree(ctx, p, benched(now))
}

// askFree is askBot once bench is known.
func askFree(ctx context.Context, p pr, bench map[string]bool) string {
	b, asked, ok := awaits(p, bench, time.Now())
	switch {
	case !ok || asked:
		return ""
	case b.name == claude.name:
		var said string
		var cost float64
		if !bench[b.name] { // a spent week: its read would only fail
			said, cost = claudeReview(ctx, p, "") // its line carries the cost, for a sweep's builder (reviewCost)
		}
		if cost > 0 && !reviewLine.MatchString(said) {
			said += fmt.Sprintf("review: $%.2f, %s: not posted\n", cost, claude.name)
		}
		return said
	}
	said, err := askOn(ctx, p, b)
	if err != nil {
		return "not asked " + b.name + ": " + err.Error() + "\n"
	}
	return said + "\n"
}

// askOn asks b to review p and says so. GitHub can accept a review request
// and drop it, with no event to date the ask by (sdlc-sf2z), so one it does
// not show afterwards is dated by sdlc's own record (recordAsk), and b is
// passed over once overdue like any silent bot.
func askOn(ctx context.Context, p pr, b bot) (string, error) {
	n := strconv.Itoa(p.Number)
	if _, err := command(ctx, "gh", b.askArgs(n)...); err != nil {
		return "", err
	}
	asked := "asked " + b.name + ": " + p.weight()
	if b.ask != "" {
		return asked, nil
	}
	now := time.Now()
	shown, unread := requestShown(ctx, n, b)
	if shown {
		return asked, nil
	}
	if err := recordAsk(p, b, now); err != nil {
		return "", fmt.Errorf("GitHub does not show the review request to %s, and the time of the ask is not recorded: %w", b.name, err)
	}
	if unread != "" {
		return asked + "; GitHub did not say whether it took the request: " + unread, nil
	}
	return "GitHub dropped the review request to " + b.name + ": sdlc passes over it after " + now.Add(overdue).Format("15:04") + " unless it reviews", nil
}

// requestShown is whether GitHub shows b as asked on PR n, read up to three
// times a second apart, as a read can lag the request, and why the last read
// failed, if it did.
func requestShown(ctx context.Context, n string, b bot) (shown bool, unread string) {
	for try := range 3 {
		if try > 0 {
			select {
			case <-ctx.Done():
				return false, ctx.Err().Error()
			case <-time.After(time.Second):
			}
		}
		var p pr
		unread = ""
		if err := ghJSON(ctx, &p, "pr", "view", n, "--json", "reviewRequests,reviews"); err != nil {
			unread = err.Error()
		} else if b.asked(p) {
			return true, ""
		}
	}
	return false, unread
}

// claudeReview has a fresh Claude read p's head checked out in dir ("" is
// this checkout) (Review), on the model p's rating names, and posts what it
// finds as one review. It says what it posted, with the review's cost and
// time, one line, or why it posted nothing, and what the read cost. Where the
// branch's last pre-push read is known here (Ship.review) and p's head holds
// its commit, it reads what changed since and checks each earlier finding.
func claudeReview(ctx context.Context, p pr, dir string) (string, float64) {
	n := strconv.Itoa(p.Number)
	if by := reviewedBy(p); by != "" {
		return "#" + n + " is reviewed by " + by + ": posted nothing\n", 0
	}
	model := reviewModels[p.level()]
	if model == "" {
		return "#" + n + " is rated " + p.level() + ": no review\n", 0
	}
	// the diff against p's own base, so a stacked PR is read without its parent
	r := Review{Base: "origin/" + p.Base, dir: dir, branch: p.Branch, body: p.Body}
	var st struct {
		Read string `json:"Read"`
		Seen []seen `json:"Seen"`
	}
	if readJSON(reviewPath(p.Branch, ".answered"), &st) == nil {
		r = r.after(ctx, st.Read, st.Seen)
	}
	rd, err := r.read(ctx, model)
	if err != nil {
		return claudeUnread + err.Error() + "; the next sweep, or sdlc review --pr " + n + ", tries again\n", rd.cost
	}
	return postRead(ctx, p, claude.name, rd), rd.cost
}

// postRead posts name's read rd on p and says so, one line, or why it did
// not: the read takes minutes, in which a sweep or another session may have
// posted its own, and with one reviewer per PR the later read posts nothing.
func postRead(ctx context.Context, p pr, name string, rd reading) string {
	n := strconv.Itoa(p.Number)
	if fresh, _, err := readPR(ctx, n); err == nil {
		if by := reviewedBy(fresh); by != "" {
			return "#" + n + " was reviewed by " + by + " while " + name + " read it: posted nothing\n"
		}
	}
	if err := postReview(ctx, p, rd); err != nil {
		return "not posted, " + name + "'s review: " + err.Error() + "; the next sweep, or sdlc review --pr " + n + ", tries again\n"
	}
	_, _, _ = readPR(ctx, n) // writes the gate again, now the review is on it
	return rd.String() + ", posted on #" + n + "\n"
}

// claudeReviewAt is claudeReview on p's head checked out in a locked worktree of
// its own, which it removes after, so the sweep's checkout stays as it is.
func claudeReviewAt(ctx context.Context, p pr) (string, float64) {
	if reviewModels[p.level()] == "" {
		return claudeReview(ctx, p, "") // rated none: it says so, with no worktree and no claude
	}
	dir, remove, err := headWorktree(ctx, p)
	if err != nil {
		return claudeUnread + err.Error() + "\n", 0
	}
	defer remove()
	return claudeReview(ctx, p, dir)
}

// claudeUnread starts the line that says Claude's read of a PR did not happen.
const claudeUnread = "not reviewed by claude: "

// headWorktree fetches p, its base too so the diff is p's alone, and adds a
// locked worktree of its head, and returns it and the func that removes it.
func headWorktree(ctx context.Context, p pr) (dir string, remove func(), err error) {
	if _, err := command(ctx, "git", "fetch", "-q", "origin", p.Base, p.Branch); err != nil {
		return "", nil, err
	}
	return lockedWorktree(ctx, "sdlc-review-", p.Head)
}

// lockedWorktree adds a temp worktree of rev, detached and locked so that
// tidy keeps it while a review or test run reads it, and returns it and the
// func that removes it; a locked one takes --force twice.
func lockedWorktree(ctx context.Context, prefix, rev string) (dir string, remove func(), err error) {
	dir, err = os.MkdirTemp("", prefix)
	if err != nil {
		return "", nil, err
	}
	remove = func() {
		_, _ = command(context.WithoutCancel(ctx), "git", "worktree", "remove", "--force", "--force", dir)
		_ = os.RemoveAll(dir)
		_, _ = command(context.WithoutCancel(ctx), "git", "worktree", "unlock", dir) // prune skips a locked one
		_, _ = command(context.WithoutCancel(ctx), "git", "worktree", "prune")
	}
	// the reason names this process, so tidy can tell a stopped run's lock from a running one's
	if _, err = command(ctx, "git", "worktree", "add", "-q", "--lock", "--reason", fmt.Sprintf("%s%d)", scratchLock, os.Getpid()), "--detach", dir, rev); err != nil {
		remove()
		return "", nil, err
	}
	return dir, remove, nil
}

// fieldBody is the JSON key GitHub takes a review comment's text under.
const fieldBody = "body"

// postReview posts rd on p as one review from dk's login whose first
// line names the reviewer (rd.mark), with a comment on each finding's line. GitHub
// refuses the whole review (HTTP 422) when a finding's line is not in the diff; then
// each finding goes up as a comment of its own: on its line, else on its
// file, else on p's first file, saying where it is. Each is so a thread,
// which merge waits on (unanswered). The summary review, which marks p as
// reviewed, goes up last, and only when every finding is on p. When one
// cannot be posted, no summary is, and the error names it, so nothing marks
// p reviewed and the next read posts again; a finding already up may then
// be posted twice, each copy a thread that gets answered.
func postReview(ctx context.Context, p pr, rd reading) error {
	mark := rd.mark + rd.model + " via " + viaCLI // the path --outcomes reads (markVia)
	post := func(path string, payload map[string]any) error {
		payload["commit_id"] = p.Head
		in, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		cmd := exec.CommandContext(ctx, "gh", "api", "--method", "POST", "repos/{owner}/{repo}/pulls/"+strconv.Itoa(p.Number)+path, "--input", "-") //nolint:gosec // gh and its flags are fixed here; the path is built from a PR number
		cmd.Stdin = bytes.NewReader(in)
		if msg, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("gh api: %w: %s", err, strings.TrimSpace(string(msg)))
		}
		return nil
	}
	comments := make([]map[string]any, 0, len(rd.findings)) // GitHub takes [] for no comments, not null
	for _, f := range rd.findings {
		comments = append(comments, map[string]any{"path": f.Path, "line": f.Line, fieldBody: mark + " · " + f.Severity + " · " + f.Title + "\n\n" + f.Body})
	}
	body := mark + "\n\nnone found"
	if len(comments) > 0 {
		body = fmt.Sprintf("%s\n\n%d findings, each on its line", mark, len(comments))
	}
	err := post("/reviews", map[string]any{"event": "COMMENT", fieldBody: body, "comments": comments})
	if err == nil || len(comments) == 0 || !strings.Contains(err.Error(), "HTTP 422") { //nolint:gocritic // gh api reports a refused line only as text
		return err // only a refused line falls back; any other failure posted nothing, so the next read posts it all
	}
	var failed []string
	for i, c := range comments {
		f := rd.findings[i]
		err := post("/comments", c)
		if err != nil {
			err = post("/comments", map[string]any{"path": f.Path, "subject_type": "file", fieldBody: c[fieldBody]})
		}
		if err != nil && len(p.Files) > 0 {
			err = post("/comments", map[string]any{"path": p.Files[0].Path, "subject_type": "file", fieldBody: fmt.Sprintf("%s\n\nat %s:%d, outside this PR's diff", c[fieldBody], f.Path, f.Line)})
		}
		if err != nil {
			failed = append(failed, fmt.Sprintf("%s %s:%d %s: %s", f.Severity, f.Path, f.Line, f.Title, oneLine(err.Error())))
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("%d of %d findings could not be posted: %s", len(failed), len(comments), strings.Join(failed, "; "))
	}
	return post("/reviews", map[string]any{"event": "COMMENT", fieldBody: fmt.Sprintf("%s\n\n%d findings, each a comment of its own", mark, len(comments)), "comments": []any{}})
}
