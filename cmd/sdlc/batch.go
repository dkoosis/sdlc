package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// batchBranch is the branch a sweep pushes its batch to: main with each
// ready PR merged on top, in PR order, opened as a draft PR so the repo's
// CI runs on it once for them all.
const batchBranch = "sdlc-batch"

// batchRef is where a batch's fetched heads are kept while it is built.
const batchRef = "refs/sdlc-batch/"

// batch lands the PRs among nums that the sweep would merge anyway on one
// CI run, not one run each (sdlc-yyya): each open PR into main whose only
// wait, if any, is that it is behind main (waitsOn), whose bead names no
// replay still due, and whose local branch holds nothing its head lacks.
// It merges their heads onto main, in order, in a worktree of its own,
// leaves out one that conflicts there, pushes the result to batchBranch and
// opens it as a draft PR. When CI on it is green and main has not moved, it
// lands each PR as sdlc merge does (land), so each merges under its own
// title and closes its beads. It reads each again first, and main too, so
// a PR that changed since, or one main moved under, is not landed, nor any
// after it. When the batch's CI fails
// or does not finish, it lands none, and the sweep's own pass takes each in
// turn, which finds the failing one. The opening pass of a timed sweep does
// not wait for its CI: it leaves the batch open and its PRs to the build's
// later passes, as it does a PR whose fix it pushed, and builds meanwhile;
// those passes find the same batch pushed and wait for its CI (sdlc-neyr),
// and the build takes such a pass as soon as that CI ends (batchDue).
// A repo whose CI does not run on every PR has no run to share, and fewer
// than two ready PRs nothing to batch. It returns the PRs it landed or left
// to its CI; its error is a write's.
func (s Sweep) batch(ctx context.Context, out io.Writer, nums []int, only map[int]bool, bench map[string]bool) (map[int]bool, error) {
	landed := map[int]bool{}
	// a sweep that handed over to a newer sdlc mid-batch left its batch
	// pushed: the newer copy lands even the one PR left on its run
	need := 2
	if left, err := command(ctx, "git", "ls-remote", "origin", "refs/heads/"+batchBranch); err == nil && left != "" {
		need = 1
	}
	// a sweep with no time left to wait for CI pushes no batch it cannot wait on
	if len(nums) < need || s.ciLimit() <= 0 || !ciOnPRs(ctx) {
		return landed, nil
	}
	var ready []pr
	for _, n := range nums {
		if only != nil && !only[n] {
			continue
		}
		if p, ok := batchable(ctx, strconv.Itoa(n), bench); ok {
			ready = append(ready, p)
		}
	}
	if len(ready) < need {
		return landed, nil
	}
	in, base, head, why := buildBatch(ctx, ready)
	head0 := "batch of " + prList(ready) + ": "
	if why != "" {
		return landed, write(out, head0+"not tested together: "+why+"; landing them one at a time\n")
	}
	if head == "" { // a batch on origin that is not this one may be another sweep's: it is left alone
		return landed, nil
	}
	head0 = "batch of " + prList(in) + ": "
	bn, err := openBatch(ctx, in)
	if err != nil {
		return landed, write(out, head0+"not opened as a PR: "+err.Error()+"; landing them one at a time\n")
	}
	keep := false // left open for a later pass
	defer func() {
		if !keep {
			_, _ = command(context.WithoutCancel(ctx), "gh", "pr", "close", bn, "--delete-branch")
			if s.leftBatch != nil {
				s.leftBatch.Store(nil)
			}
		}
	}()
	limit := s.ciLimit()
	waiting := ", waiting for its CI, limit " + limitText(limit)
	if s.oneFix {
		waiting = ""
	}
	if err := write(out, head0+"testing them together on main in #"+bn+waiting+"\n"); err != nil {
		return landed, err
	}
	// a batch PR a stopped sweep left open shows its old head's checks
	// until GitHub moves it to the push's
	wctx, cancel := context.WithTimeout(ctx, limit)
	for stop := time.Now().Add(checksWait); ; {
		var at pr
		if ghJSON(wctx, &at, "pr", "view", bn, "--json", "headRefOid") != nil || at.Head == head || time.Now().After(stop) {
			break
		}
		select {
		case <-wctx.Done():
		case <-time.After(newHeadPoll):
		}
		if wctx.Err() != nil {
			break
		}
	}
	if !s.oneFix {
		watchChecks(wctx, bn)
	}
	cancel()
	if err := ctx.Err(); err != nil {
		return landed, err
	}
	var b pr
	switch err := ghJSON(ctx, &b, "pr", "view", bn, "--json", "headRefOid,statusCheckRollup"); {
	case err == nil && s.oneFix && b.Head == head && b.ci() == ciRunning:
		keep = true
		if s.leftBatch != nil {
			s.leftBatch.Store(&bn)
		}
		for i := range in {
			s.shipped[in[i].Number], s.fixed[in[i].Number], landed[in[i].Number] = true, true, true
		}
		return landed, write(out, head0+"waiting: the sweep builds and comes back to them once its CI has run\n")
	case err != nil:
		why = "its CI is not read: " + err.Error()
	case b.Head != head:
		why = "#" + bn + "'s head is " + shortSHA(b.Head) + ", not the batch's " + shortSHA(head)
	case b.ci() != "green":
		why = "its CI in #" + bn + " is " + b.ci()
	case !slices.ContainsFunc(b.Checks, func(c check) bool { return !notCI(c) && (c.Conclusion == "SUCCESS" || c.State == "SUCCESS") }):
		why = "no CI check passed in #" + bn + ", as one that skips a draft"
	}
	if why != "" {
		return landed, write(out, head0+why+": landing them one at a time\n")
	}
	// main must be what the batch ran on, then each landing's own merge
	// commit: a push or merge by anyone else between them means CI never
	// ran on the main the next PR would land on. lost says why want is not
	// known, when sdlc could not read the last merge commit.
	want, lost := base, ""
	for i := range in {
		// a merge that installs a newer sdlc hands the rest to it, as
		// sweepPRs does before each PR
		if err := s.handOn(); err != nil {
			return landed, err
		}
		if now, err := mainOnOrigin(ctx); err != nil || now != want {
			said := "main moved under it"
			switch {
			case err != nil:
				said = "main is not read: " + oneLine(err.Error())
			case lost != "":
				said = lost
			}
			return landed, write(out, head0+said+": the rest land one at a time\n")
		}
		n := strconv.Itoa(in[i].Number)
		p, ok := batchable(ctx, n, bench)
		if !ok || p.Head != in[i].Head {
			return landed, nil // the sweep's own pass takes it and each after it
		}
		at := fmt.Sprintf("#%d %s: ", p.Number, p.Title)
		msg, err := land(ctx, p)
		if msg == "" { // land says nothing only when the PR did not merge
			return landed, write(out, at+"not merged in its batch: "+oneLine(err.Error())+"; the rest land one at a time\n")
		}
		landed[p.Number] = true
		var merged struct {
			Commit struct {
				Oid string `json:"oid"`
			} `json:"mergeCommit"`
		}
		lost = "#" + n + "'s merge commit is not read"
		if ghJSON(ctx, &merged, "pr", "view", n, "--json", "mergeCommit") == nil && merged.Commit.Oid != "" {
			// it merged onto what main was when it landed: on a push by
			// anyone else since the check above, the next check stops
			parent, err := command(ctx, "gh", "api", "repos/{owner}/{repo}/commits/"+merged.Commit.Oid, "--jq", ".parents[0].sha")
			switch {
			case err != nil:
				want, lost = "a main CI ran on", "the parent of #"+n+"'s merge commit is not read"
			case parent != want:
				want, lost = "a main CI ran on", ""
			default:
				want, lost = merged.Commit.Oid, ""
			}
		}
		why := "merged, on its batch's one CI run in #" + bn
		if err != nil { // merged, but a step after it failed
			why += "; " + oneLine(err.Error())
		}
		if err := s.sweptPR(out, at+why, item{Kind: "pr", ID: n, Title: p.Title, Outcome: "merged", Why: why, PR: p.Number}); err != nil {
			return landed, err
		}
	}
	return landed, nil
}

// batchPoll is how often a building sweep reads the CI of a batch the
// opening pass left to it. SDLC_BATCH_POLL, a test's, shortens it.
var batchPoll = func() time.Duration {
	if d, err := time.ParseDuration(os.Getenv("SDLC_BATCH_POLL")); err == nil {
		return d
	}
	return time.Minute
}()

// batchDue reads the CI of the batch PR the opening pass left to its CI
// (s.leftBatch) every batchPoll until ctx ends, and sends the PR on due once
// that CI is no longer running, so a batch lands within minutes of its CI
// passing, not when a builder next ends (sdlc-sd79). A batch PR no longer
// open is forgotten.
func (s Sweep) batchDue(ctx context.Context, due chan<- *string) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(batchPoll):
		}
		bn := s.leftBatch.Load()
		if bn == nil {
			continue
		}
		var b pr
		if ghJSON(ctx, &b, "pr", "view", *bn, "--json", "state,statusCheckRollup") != nil {
			continue
		}
		if b.State != prOpen && b.State != "" {
			s.leftBatch.CompareAndSwap(bn, nil)
			continue
		}
		if b.ci() == ciRunning {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case due <- bn:
		}
	}
}

// batchable reads PR n and says whether a batch may take it: it is open,
// into main, waits on nothing but being behind main, has no replay due and
// no local commits its head lacks.
func batchable(ctx context.Context, n string, bench map[string]bool) (pr, bool) {
	p, threads, err := readPR(ctx, n)
	if err != nil || p.State != prOpen && p.State != "" || p.Base != branchMain || p.Branch == "" || p.Head == "" {
		return p, false
	}
	if w, _, _ := waitsOn(p, threads, bench); w != onNothing && w != onBehind {
		return p, false
	}
	if id, _, err := unreplayed(ctx, p, nil); id != "" || err != nil {
		return p, false
	}
	return p, heldLocally(ctx, p) == ""
}

// pushedBatch is batchBranch's commit on origin when its tree is head's,
// else "". A sweep that handed over to a newer sdlc while it waited or
// landed leaves its batch pushed and its PR open; the newer copy builds the
// rest on the new main, which holds what landed, so the tree is the one CI
// ran on. Pushing its own commit of that tree would only run CI again
// (sdlc-vd36).
func pushedBatch(ctx context.Context, head string) string {
	ref := batchRef + "pushed"
	defer func() { _, _ = command(context.WithoutCancel(ctx), "git", "update-ref", "-d", ref) }()
	if _, err := command(ctx, "git", "fetch", "-q", "origin", "+refs/heads/"+batchBranch+":"+ref); err != nil {
		return "" // none pushed
	}
	pushed, err := command(ctx, "git", "rev-parse", ref)
	if err != nil {
		return ""
	}
	want, err1 := command(ctx, "git", "rev-parse", head+"^{tree}")
	got, err2 := command(ctx, "git", "rev-parse", pushed+"^{tree}")
	if err1 != nil || err2 != nil || want != got {
		return ""
	}
	return pushed
}

// buildBatch fetches main and each PR's branch, merges each head that is
// still the one GitHub shows onto main in a worktree of its own, leaves out
// one that conflicts, and pushes the result to batchBranch, unless the
// commit there already has its tree (pushedBatch). It returns the
// PRs in the batch, main's commit under it, the batch's commit, and why
// it could not be built. The commit is "" when there is no batch to test:
// fewer than two PRs merge, and the one left is not on a pushed batch.
func buildBatch(ctx context.Context, ready []pr) (in []pr, base, head, why string) {
	specs := make([]string, 0, 4+len(ready))
	specs = append(specs, "fetch", "-q", "origin", "+refs/heads/"+branchMain+":"+batchRef+branchMain)
	for i := range ready {
		specs = append(specs, "+refs/heads/"+ready[i].Branch+":"+batchRef+strconv.Itoa(ready[i].Number))
	}
	defer func() {
		for _, r := range append([]string{branchMain, batchBranch}, prNums(ready)...) {
			_, _ = command(context.WithoutCancel(ctx), "git", "update-ref", "-d", batchRef+r)
		}
	}()
	if _, err := command(ctx, "git", specs...); err != nil {
		return nil, "", "", "their branches are not fetched: " + oneLine(err.Error())
	}
	base, err := command(ctx, "git", "rev-parse", batchRef+branchMain)
	if err != nil {
		return nil, "", "", "main is not read: " + err.Error()
	}
	dir, remove, err := lockedWorktree(ctx, "sdlc-batch-", base) // locked, so tidy leaves it
	if err != nil {
		return nil, "", "", "no worktree for it: " + oneLine(err.Error())
	}
	defer remove()
	for i := range ready {
		p := &ready[i]
		sha, err := command(ctx, "git", "rev-parse", batchRef+strconv.Itoa(p.Number))
		if err != nil || sha != p.Head {
			continue // pushed to since GitHub was read: its own pass sees it
		}
		if _, err := command(ctx, "git", "-C", dir, "merge", "-q", "--no-ff", "--no-edit", "-m", fmt.Sprintf("#%d %s", p.Number, p.Title), sha); err != nil {
			_, _ = command(ctx, "git", "-C", dir, "merge", "--abort")
			continue // it conflicts with a PR before it: its own pass lands it
		}
		in = append(in, *p)
	}
	if len(in) == 0 {
		return in, base, "", ""
	}
	if head, err = command(ctx, "git", "-C", dir, "rev-parse", "HEAD"); err != nil {
		return nil, "", "", "its commit is not read: " + err.Error()
	}
	if pushed := pushedBatch(ctx, head); pushed != "" {
		return in, base, pushed, ""
	}
	if len(in) < 2 { // one PR is a batch only on a run already pushed
		return in, base, "", ""
	}
	if _, err := command(ctx, "git", "-C", dir, "push", "-q", "-f", "origin", "HEAD:refs/heads/"+batchBranch); err != nil {
		return nil, "", "", "not pushed: " + oneLine(err.Error())
	}
	return in, base, head, ""
}

// mainOnOrigin is main's commit on origin.
func mainOnOrigin(ctx context.Context) (string, error) {
	out, err := command(ctx, "git", "ls-remote", "origin", "refs/heads/"+branchMain)
	if f := strings.Fields(out); err == nil && len(f) > 0 {
		return f[0], nil
	}
	if err == nil {
		err = fmt.Errorf("origin has no %s", branchMain)
	}
	return "", err
}

// openBatch opens batchBranch as a draft PR into main and returns its
// number. One left open by a sweep that stopped is used again: the push
// has already moved its head.
func openBatch(ctx context.Context, in []pr) (string, error) {
	title := "sdlc batch: " + prList(in)
	body := "Do not merge: sdlc sweep tests " + prList(in) + " together on main here, for one CI run in place of one each, and closes this PR once that run ends. Each lands as its own PR.\n"
	url, err := command(ctx, "gh", "pr", "create", "--draft", "--base", branchMain, "--head", batchBranch, "--title", title, "--body", body)
	if err == nil {
		if _, n, ok := strings.Cut(strings.TrimSpace(url), "/pull/"); ok {
			return n, nil
		}
		return "", fmt.Errorf("gh gave no PR: %s", url)
	}
	var open pr
	if ghJSON(ctx, &open, "pr", "view", batchBranch, "--json", "number,state") == nil && open.State == prOpen {
		return strconv.Itoa(open.Number), nil
	}
	return "", err
}

// prList names ps as "#5, #6 and #7".
func prList(ps []pr) string {
	names := make([]string, len(ps))
	for i := range ps {
		names[i] = "#" + strconv.Itoa(ps[i].Number)
	}
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// prNums is each of ps's numbers as text.
func prNums(ps []pr) []string {
	ns := make([]string, len(ps))
	for i := range ps {
		ns[i] = strconv.Itoa(ps[i].Number)
	}
	return ns
}
