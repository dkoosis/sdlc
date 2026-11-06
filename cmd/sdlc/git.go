package main

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

const stageBuild = "build"

// stageShip is the stage of a step that ships or merges a PR.
const stageShip = "ship"
const stagePlan = "plan"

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
		return step{stage: stageShip, do: fmt.Sprintf("move main's commits not pushed (%d) to a branch and open a PR", w.pending), why: "GitHub refuses pushes to main", skill: "sdlc:ship"}, true
	case w.pending > 0:
		return step{stage: stageBuild, do: fmt.Sprintf("push %s (commits not pushed: %d): git push -u origin %s", w.branch, w.pending, w.branch), why: "CI checks only what is pushed"}, true
	case w.changed > 0 && prOpen:
		return step{stage: stageBuild, do: "commit and push the changes on " + w.branch, why: "its PR's CI has not seen them", skill: "sdlc:ship"}, true
	}
	return step{}, false
}

// leftovers is a note naming the local branches in dir besides main and
// current, counting its other worktrees, and naming each that holds work not
// on GitHub: what tidy kept, which the mod that runs it does not show. "" when
// there are none.
func leftovers(ctx context.Context, dir, current string) string {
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
	if held := stranded(ctx, list, current); len(held) > 0 {
		note += " Not shipped: " + strings.Join(held, "; ") + "."
	}
	return note + " sdlc wrap --tidy-only clears what shipped and names why the rest stays"
}

// stranded is a line for each worktree in list, git worktree list --porcelain,
// but the main checkout and the one on current, that holds commits not on
// GitHub or changed files: a session that ended before it shipped leaves them
// where no one looks.
func stranded(ctx context.Context, list, current string) []string {
	var out []string
	for i, block := range strings.Split(strings.TrimSpace(list), "\n\n") {
		path, branch := "", "detached"
		for line := range strings.Lines(block) {
			line = strings.TrimSpace(line)
			if v, ok := strings.CutPrefix(line, "worktree "); ok {
				path = v
			}
			if v, ok := strings.CutPrefix(line, "branch refs/heads/"); ok {
				branch = v
			}
		}
		if i == 0 || path == "" || branch == current {
			continue
		}
		if held := unshipped(ctx, path); held != "" {
			out = append(out, path+" on "+branch+": "+held)
		}
	}
	return out
}

// unshipped says what the worktree at path holds that is not on GitHub or on
// main, and how old its last commit is; "" when it holds nothing.
func unshipped(ctx context.Context, path string) string {
	ahead, err := command(ctx, "git", "-C", path, "rev-list", "--count", "HEAD", "--not", "--remotes", "refs/heads/main")
	if err != nil {
		return ""
	}
	commits, _ := strconv.Atoi(strings.TrimSpace(ahead))
	status, err := command(ctx, "git", "-C", path, "status", "--porcelain")
	if err != nil {
		return ""
	}
	changed := 0
	if status = strings.TrimSpace(status); status != "" {
		changed = strings.Count(status, "\n") + 1
	}
	if commits == 0 && changed == 0 {
		return ""
	}
	age, _ := command(ctx, "git", "-C", path, "log", "-1", "--format=%cr")
	return fmt.Sprintf("commits not on GitHub: %d, files changed: %d, last commit %s", commits, changed, strings.TrimSpace(age))
}
