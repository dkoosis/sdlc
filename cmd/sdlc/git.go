package main

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// work is where the checkout stands: its branch, how many files have
// changes not committed, and how many commits are not pushed.
type work struct {
	branch           string
	changed, pending int
}

// readWork reads the checkout from git. A branch with no upstream counts its
// commits not on origin/main.
func readWork(ctx context.Context) (work, error) {
	out, err := command(ctx, "git", "status", "--porcelain=v2", "--branch")
	if err != nil {
		return work{}, err
	}
	w, upstream := parseStatus(out)
	if !upstream && w.branch != branchMain {
		n, err := command(ctx, "git", "rev-list", "--count", "origin/main..HEAD")
		if err != nil {
			return w, err
		}
		w.pending, _ = strconv.Atoi(n)
	}
	return w, nil
}

// parseStatus reads git status --porcelain=v2 --branch: headers start with
// "# ", untracked files "? ", and every other line is a changed tracked file.
// Untracked files are in no commit, so they are not work to commit.
func parseStatus(out string) (w work, upstream bool) {
	for line := range strings.Lines(out) {
		line = strings.TrimSpace(line)
		switch {
		case line == "":
		case strings.HasPrefix(line, "# branch.head "):
			w.branch = strings.TrimPrefix(line, "# branch.head ")
		case strings.HasPrefix(line, "# branch.upstream "):
			upstream = true
		case strings.HasPrefix(line, "# branch.ab "):
			_, _ = fmt.Sscanf(line, "# branch.ab +%d", &w.pending)
		case !strings.HasPrefix(line, "# ") && !strings.HasPrefix(line, "? "):
			w.changed++
		}
	}
	return w, upstream
}

// workNext is the step the checkout needs ahead of its PR: commits not
// pushed go up first, so a PR's CI has seen them; main takes no pushes.
// Changes not committed matter only once a PR is open for the branch.
func workNext(w work, prOpen bool) (step, bool) {
	switch {
	case w.pending > 0 && w.branch == branchMain:
		return step{stage: stageShip, do: fmt.Sprintf("move main's commits not pushed (%d) to a branch and open a PR", w.pending), why: "main has commits not pushed", skill: "sdlc:ship"}, true
	case w.pending > 0:
		return step{stage: stageBuild, do: fmt.Sprintf("push %s (commits not pushed: %d): git push -u origin %s", w.branch, w.pending, w.branch), why: w.branch + " has commits not pushed"}, true
	case w.changed > 0 && prOpen:
		return step{stage: stageBuild, do: "commit and push the changes on " + w.branch, why: w.branch + " has changes not committed", skill: "sdlc:ship"}, true
	}
	return step{}, false
}

// leftovers is a note naming the local branches in dir besides main and
// current, counting its other worktrees, and naming each that holds work not
// on GitHub: what sdlc wrap --tidy-only would keep. merged is the repo's
// merged PRs the banner has already read. "" when there are none.
func leftovers(ctx context.Context, dir, current string, merged []pr) string {
	refs, _ := command(ctx, "git", "-C", dir, "for-each-ref", "--format=%(refname:lstrip=2)", "refs/heads")
	var parts []string
	if branches := slices.DeleteFunc(strings.Fields(refs), func(b string) bool { return b == "main" || b == current }); len(branches) > 0 {
		parts = append(parts, "branches "+strings.Join(branches, ", "))
	}
	list, _ := command(ctx, "git", "-C", dir, "worktree", "list", "--porcelain")
	if n := strings.Count("\n"+list, "\nworktree ") - 1; n > 0 {
		parts = append(parts, fmt.Sprintf("%d other worktrees", n))
	}
	if len(parts) == 0 {
		return ""
	}
	note := "besides main: " + strings.Join(parts, "; ") + "."
	if held := stranded(ctx, list, current, merged); len(held) > 0 {
		note += " Not shipped: " + strings.Join(held, "; ") + "."
	}
	return note + " sdlc wrap --tidy-only clears what shipped and names why the rest stays"
}

// stranded is a line for each worktree in list, git worktree list --porcelain,
// but the main checkout and the one on current, that holds commits not on GitHub or changed files:
// a session that ended before it shipped leaves them where no one looks. A
// branch whose tip a PR in merged holds has shipped, though its squash merge
// left its commits on no remote.
func stranded(ctx context.Context, list, current string, merged []pr) []string {
	var out []string
	for i, wt := range worktrees(list) {
		if i == 0 || wt.branch == current {
			continue
		}
		if held := unshipped(ctx, wt.path, wt.branch, merged); held != "" {
			out = append(out, wt.path+" on "+cmp.Or(wt.branch, "detached")+": "+held)
		}
	}
	return out
}

// wtEntry is one entry of git worktree list --porcelain: its path, HEAD,
// branch ("" when detached), and its lock and the reason given for it.
type wtEntry struct {
	path, head, branch, reason string
	locked                     bool
}

// worktrees is each worktree in list, git worktree list --porcelain, the
// main checkout first.
func worktrees(list string) []wtEntry {
	var out []wtEntry
	for block := range strings.SplitSeq(strings.TrimSpace(list), "\n\n") {
		var wt wtEntry
		for line := range strings.Lines(block) {
			k, v, _ := strings.Cut(strings.TrimSpace(line), " ")
			switch k {
			case "worktree":
				wt.path = v
			case "HEAD":
				wt.head = v
			case "branch":
				wt.branch = strings.TrimPrefix(v, "refs/heads/")
			case "locked":
				wt.locked, wt.reason = true, v
			}
		}
		if wt.path != "" {
			out = append(out, wt)
		}
	}
	return out
}

// unshipped says what the worktree at path holds that is not on GitHub or on
// main, and how old its last commit is; "" when it holds nothing.
func unshipped(ctx context.Context, path, branch string, merged []pr) string {
	commits, changed, err := notOnGitHub(ctx, path, branch, merged)
	if err != nil || commits == 0 && changed == 0 {
		return ""
	}
	age, _ := command(ctx, "git", "-C", path, "log", "-1", "--format=%cr")
	return fmt.Sprintf("commits not on GitHub: %d, files changed: %d, last commit %s", commits, changed, strings.TrimSpace(age))
}

// notOnGitHub counts what the worktree at path holds that is not on GitHub
// or on main: its commits, and its files changed and not committed. Its
// commits count none when branch has a PR in merged and its tip is that PR's
// head (tidy's shipped check), or that head was never fetched and origin/main
// holds the branch's changes: a squash merge leaves them on no remote, though
// they shipped (sdlc-h079).
func notOnGitHub(ctx context.Context, path, branch string, merged []pr) (commits, changed int, err error) {
	ahead, err := command(ctx, "git", "-C", path, "rev-list", "--count", "HEAD", "--not", "--remotes", "refs/heads/main")
	if err != nil {
		return 0, 0, err
	}
	commits, _ = strconv.Atoi(strings.TrimSpace(ahead))
	if commits > 0 && branch != "" {
		t := &tidier{ctx: ctx, dir: path}
		if heads := mergedHeads(merged, branch); len(heads) > 0 && (t.shipped(branch, heads) || t.landedUnfetched(branch, heads)) {
			commits = 0
		}
	}
	status, err := command(ctx, "git", "-C", path, "status", "--porcelain")
	if err != nil {
		return 0, 0, err
	}
	if status = strings.TrimSpace(status); status != "" {
		changed = strings.Count(status, "\n") + 1
	}
	return commits, changed, nil
}

// mergedHeads is the head commit of each PR in merged, of this repo, from branch.
func mergedHeads(merged []pr, branch string) []string {
	var heads []string
	for i := range merged {
		if p := &merged[i]; p.Branch == branch && !p.Elsewhere && p.Head != "" {
			heads = append(heads, p.Head)
		}
	}
	return heads
}

// landedUnfetched reports whether one of heads, a merged PR's head, is a
// commit this repo never fetched, as one GitHub made when it brought the PR
// up to main, and origin/main holds branch's changes (inMain). A head this
// repo has is judged by shipped alone, so a commit after the merge that
// undoes part of the branch is still named.
func (t *tidier) landedUnfetched(branch string, heads []string) bool {
	if !slices.ContainsFunc(heads, func(h string) bool {
		_, err := t.git("cat-file", "-e", h+"^{commit}")
		return err != nil
	}) {
		return false
	}
	main, err := t.git("rev-parse", "origin/main^{tree}")
	return err == nil && t.inMain(branch, main)
}
