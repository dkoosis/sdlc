package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// tidy removes branches whose PR merged or whose upstream is gone, and
// leftover worktrees, and a merged branch whose new commits main already has;
// it keeps and names a stash, an unpushed branch, a merged branch with new
// commits main lacks, a dirty worktree, a detached commit and a worktree
// whose branch has a commit not on GitHub and no merged PR. It
// keeps a locked worktree, whose work is all on GitHub, without naming it.
func TestTidy(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	git := func(dir string, args ...string) string { return gitIn(t, dir, args...) }
	origin, work := root+"/origin.git", root+"/work"
	git(root, "init", "-q", "--bare", "-b", "main", origin)
	git(root, "clone", "-q", origin, work)
	git(work, "commit", "-q", "--allow-empty", "-m", "one")
	git(work, "push", "-q", "origin", "main")
	heads := map[string][]string{}
	for _, b := range []string{"gone", "held", "merged", "reused", "reshipped"} {
		git(work, "switch", "-q", "-c", b, "main")
		if b == "merged" || b == "reused" || b == "reshipped" {
			git(work, "commit", "-q", "--allow-empty", "-m", b)
			heads[b] = []string{git(work, "rev-parse", b)}
		}
		git(work, "push", "-q", "-u", "origin", b)
	}
	// after their PRs merge, reused gains a commit main lacks and reshipped
	// one that main gets in a later squash
	commitFile := func(name string) {
		t.Helper()
		if err := os.WriteFile(work+"/"+name, []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
		git(work, "add", name)
		git(work, "commit", "-q", "-m", name)
	}
	for _, b := range []string{"reused", "reshipped"} {
		git(work, "switch", "-q", b)
		commitFile(b)
	}
	git(work, "push", "-q", "origin", "--delete", "merged", "held") // squash merged
	git(work, "worktree", "add", "-q", root+"/held", "held")
	git(work, "worktree", "add", "-q", "--detach", root+"/detached", "main")
	git(root+"/detached", "commit", "-q", "--allow-empty", "-m", "detached")
	git(work, "switch", "-q", "-c", "unpushed", "main")
	git(work, "commit", "-q", "--allow-empty", "-m", "unpushed")
	git(work, "worktree", "add", "-q", root+"/leftover", "-b", "leftover", "main")
	git(root+"/leftover", "commit", "-q", "--allow-empty", "-m", "leftover")
	git(root+"/leftover", "push", "-q", "-u", "origin", "leftover")
	git(work, "worktree", "add", "-q", root+"/ahead", "-b", "ahead", "main")
	if err := os.WriteFile(root+"/ahead/ahead", []byte("ahead"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(root+"/ahead", "add", "ahead")
	git(root+"/ahead", "commit", "-q", "-m", "ahead") // no PR yet
	git(work, "worktree", "add", "-q", "--lock", root+"/busy", "-b", "busy", "main")
	git(work, "switch", "-q", "main")
	git(work, "push", "-q", "origin", "--delete", "gone")
	// origin/main moves ahead of the local main
	git(work, "switch", "-q", "-c", "tmp")
	commitFile("reshipped")
	git(work, "push", "-q", "origin", "tmp:main")
	git(work, "switch", "-q", "main")
	git(work, "branch", "-D", "tmp")
	if err := errors.Join(os.WriteFile(work+"/f", []byte("x"), 0o644), os.WriteFile(root+"/held/f", nil, 0o644)); err != nil {
		t.Fatal(err)
	}
	git(work, "add", "f")
	git(work, "stash", "-q")

	removed, unsaved, err := tidy(ctx, work, func(b, _ string) ([]string, error) { return heads[b], nil }, false, nil, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"branch merged", "branch gone", "branch reshipped", "worktree " + root + "/leftover", "main moved to origin/main"} {
		if !slices.Contains(removed, want) {
			t.Errorf("removed = %q, want %q", removed, want)
		}
	}
	got := strings.Join(unsaved, "\n")
	for _, want := range []string{"stash ", "branch unpushed: 1 commits not on GitHub", "branch reused: 1 commits", "changes in worktree " + root + "/held", root + "/detached: 1 commits on no branch",
		"worktree " + root + "/ahead: branch ahead has 1 commits not on GitHub"} {
		if !strings.Contains(got, want) {
			t.Errorf("unsaved = %q, want %q", got, want)
		}
	}
	if len(unsaved) != 6 || len(removed) != 5 {
		t.Errorf("removed %q, unsaved %q", removed, unsaved)
	}
	if branches := git(work, "branch", "--format=%(refname:short)"); strings.Contains(branches, "merged") || !strings.Contains(branches, "unpushed") {
		t.Errorf("branches = %q, want unpushed kept and merged gone", branches)
	}
	if _, err := os.Stat(root + "/busy"); err != nil {
		t.Errorf("the locked worktree was removed: %v", err)
	}
	if _, err := os.Stat(root + "/ahead"); err != nil {
		t.Errorf("the worktree with commits not on GitHub was removed: %v", err)
	}

	// main checked out in a kept worktree, with a commit not on GitHub:
	// tidy keeps it there and does not try to move main.
	git(work, "switch", "-q", "-c", "elsewhere")
	git(work, "worktree", "add", "-q", root+"/m", "main")
	if err := os.WriteFile(root+"/m/x", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(root+"/m", "add", "x")
	git(root+"/m", "commit", "-q", "-m", "x")
	if _, unsaved, err = tidy(ctx, work, func(string, string) ([]string, error) { return nil, nil }, false, nil, true, nil); err != nil || !strings.Contains(strings.Join(unsaved, "\n"), "worktree "+root+"/m: branch main has 1 commits") {
		t.Errorf("main ahead in a worktree: unsaved %q, err %v", unsaved, err)
	}
	// main behind origin/main in a worktree kept as unstarted: tidy leaves it
	git(root+"/m", "reset", "-q", "--hard", "HEAD~1")
	git(work, "commit", "-q", "--allow-empty", "-m", "ahead of main")
	git(work, "push", "-q", "origin", "elsewhere:main")
	git(work, "fetch", "-q", "origin")
	if _, _, err = tidy(ctx, work, func(string, string) ([]string, error) { return nil, nil }, false, nil, true, nil); err != nil {
		t.Errorf("main behind in a worktree: err %v", err)
	}
	// the checked-out branch merged while a kept worktree holds main: tidy
	// keeps the branch rather than fail to check out main
	merged := func(b, _ string) ([]string, error) {
		if b == "elsewhere" {
			return []string{"merged"}, nil
		}
		return nil, nil
	}
	if _, _, err = tidy(ctx, work, merged, false, nil, true, nil); err != nil {
		t.Errorf("merged branch, main held elsewhere: err %v", err)
	}
	if cur := git(work, "rev-parse", "--abbrev-ref", "HEAD"); cur != "elsewhere" {
		t.Errorf("checkout = %q, want elsewhere kept", cur)
	}

	// With no remote, tidy keeps nothing back.
	git(work, "remote", "remove", "origin")
	removed, unsaved, err = tidy(ctx, work, func(string, string) ([]string, error) { return nil, nil }, false, nil, true, nil)
	if err != nil || len(unsaved) != 0 || !slices.Equal(removed, []string{"nothing: no remote to tidy against"}) {
		t.Errorf("no remote: removed %q, unsaved %q, err %v", removed, unsaved, err)
	}
}

// A worktree under .claude/worktrees whose PR merged or closed goes, its
// uncommitted changes saved to refs/wip/<branch>. One stays with no PR, with
// an open PR after a closed one, with a PR whose head lacks its tip, when gh cannot say whether a PR is open, or
// when it holds a nested repo, which a save would hold only as a pointer.
func TestTidySavesWorkOfDoneWorktrees(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	git := func(dir string, args ...string) string { return gitIn(t, dir, args...) }
	origin, work := root+"/origin.git", root+"/work"
	git(root, "init", "-q", "--bare", "-b", "main", origin)
	git(root, "clone", "-q", origin, work)
	git(work, "commit", "-q", "--allow-empty", "-m", "one")
	git(work, "push", "-q", "origin", "main")
	prs := map[string][]string{"merged": {"merged"}, "closed": {"closed"}, "reopened": {"closed", "open"}, "unknown": {"closed"}, "nested": {"merged"}, "committed": {"merged"}, "rebuilt": {"merged"}}
	for _, b := range []string{"merged", "closed", "reopened", "none", "unknown", "nested", "committed", "rebuilt"} {
		wt := work + "/.claude/worktrees/" + b
		git(work, "worktree", "add", "-q", wt, "-b", b, "main")
		git(wt, "push", "-q", "-u", "origin", b)
		if err := os.WriteFile(wt+"/wip.txt", []byte(b), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git(work+"/.claude/worktrees/nested", "init", "-q", "sub")
	git(work+"/.claude/worktrees/nested/sub", "commit", "-q", "--allow-empty", "-m", "sub")
	// a nested repo committed on the branch, edited since: its gitlink is unchanged
	committed := work + "/.claude/worktrees/committed"
	git(committed, "init", "-q", "sub")
	git(committed+"/sub", "commit", "-q", "--allow-empty", "-m", "sub")
	git(committed, "add", "sub")
	git(committed, "commit", "-q", "-m", "nested")
	if err := os.WriteFile(committed+"/sub/edit.txt", []byte("edit"), 0o644); err != nil {
		t.Fatal(err)
	}
	committedTip := git(committed, "rev-parse", "HEAD")
	head := git(work, "rev-parse", "main")
	git(work+"/.claude/worktrees/rebuilt", "commit", "-q", "--allow-empty", "-m", "after its PR merged")
	byState := func(b, state string) ([]string, error) {
		if b == "unknown" && state == "open" {
			return nil, errors.New("gh: rate limited")
		}
		if slices.Contains(prs[b], state) && b == "committed" {
			return []string{committedTip}, nil
		}
		if slices.Contains(prs[b], state) {
			return []string{head}, nil
		}
		return nil, nil
	}
	removed, kept, err := tidy(ctx, work, byState, true, nil, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range []string{"merged", "closed"} {
		if !slices.Contains(removed, "worktree "+work+"/.claude/worktrees/"+b) {
			t.Errorf("removed = %q, want the %s worktree", removed, b)
		}
		if got := git(work, "show", "refs/wip/"+b+":wip.txt"); got != b {
			t.Errorf("refs/wip/%s:wip.txt = %q, want %q", b, got, b)
		}
	}
	for _, want := range []string{"uncommitted changes in worktree " + work + "/.claude/worktrees/reopened", "uncommitted changes in worktree " + work + "/.claude/worktrees/none", "uncommitted changes in worktree " + work + "/.claude/worktrees/unknown", "uncommitted changes in worktree " + work + "/.claude/worktrees/rebuilt", "worktree " + work + "/.claude/worktrees/nested: a nested repo a save would not hold", "worktree " + work + "/.claude/worktrees/committed: a nested repo a save would not hold"} {
		if !slices.Contains(kept, want) {
			t.Errorf("kept = %q, want %q", kept, want)
		}
	}
	// a refused save leaves the kept tree's index as it was
	for _, b := range []string{"nested", "committed"} {
		if staged := git(work+"/.claude/worktrees/"+b, "diff", "--cached", "--name-only"); staged != "" {
			t.Errorf("%s worktree has %q staged, want nothing", b, staged)
		}
	}

	// built again on the same branch and closed again, its second save keeps the first
	wt := work + "/.claude/worktrees/merged"
	git(work, "worktree", "add", "-q", wt, "merged")
	if err := os.WriteFile(wt+"/wip.txt", []byte("again"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err = tidy(ctx, work, byState, true, nil, true, nil); err != nil {
		t.Fatal(err)
	}
	if got := git(work, "show", "refs/wip/merged:wip.txt"); got != "again" {
		t.Errorf("refs/wip/merged:wip.txt = %q, want again", got)
	}
	if got := git(work, "show", "refs/wip/merged^3:wip.txt"); got != "merged" {
		t.Errorf("refs/wip/merged^3:wip.txt = %q, want the first save, merged", got)
	}
}

// A finished worktree (its PR merged, its tip in the PR's head) goes though
// occupied says a session may be in it, and occupied is not asked of it; its
// uncommitted file is saved to refs/wip/<branch>. One with no PR stays. A
// finished one whose save fails, whose PR query fails, or that holds a nested
// repo stays, with its files as they were.
func TestTidyRemovesFinishedWorktreesInUse(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	git := func(dir string, args ...string) string { return gitIn(t, dir, args...) }
	origin, work := root+"/origin.git", root+"/work"
	git(root, "init", "-q", "--bare", "-b", "main", origin)
	git(root, "clone", "-q", origin, work)
	git(work, "commit", "-q", "--allow-empty", "-m", "one")
	git(work, "push", "-q", "origin", "main")
	head := git(work, "rev-parse", "main")
	wt := func(b string) string { return work + "/.claude/worktrees/" + b }
	for _, b := range []string{"finished", "unfinished", "savefails", "queryfails", "nested"} {
		git(work, "worktree", "add", "-q", wt(b), "-b", b, "main")
		git(wt(b), "push", "-q", "-u", "origin", b)
		if err := os.WriteFile(wt(b)+"/wip.txt", []byte(b), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git(work, "update-ref", "refs/wip/savefails/blocker", head) // refs/wip/savefails cannot be written
	git(wt("nested"), "init", "-q", "sub")
	git(wt("nested")+"/sub", "commit", "-q", "--allow-empty", "-m", "sub")
	failing := []string{"savefails", "queryfails", "nested"}
	before := map[string]string{}
	for _, b := range failing {
		before[b] = git(wt(b), "status", "--porcelain", "--untracked-files=all")
	}
	prs := func(b, state string) ([]string, error) {
		switch {
		case b == "queryfails" && state == "merged":
			return nil, errors.New("gh: rate limited")
		case b == "unfinished" || state != "merged":
			return nil, nil
		}
		return []string{head}, nil
	}
	var asked []string
	occupied := func(w, _ string) bool { asked = append(asked, w); return true }
	removed, _, err := tidy(ctx, work, prs, true, occupied, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(removed, "worktree "+wt("finished")) || exists(wt("finished")) {
		t.Errorf("removed = %q, want the finished worktree", removed)
	}
	if got := git(work, "show", "refs/wip/finished:wip.txt"); got != "finished" {
		t.Errorf("refs/wip/finished:wip.txt = %q, want finished", got)
	}
	if slices.Contains(asked, wt("finished")) || !slices.Contains(asked, wt("unfinished")) {
		t.Errorf("occupied asked of %q, want the unfinished worktree and not the finished one", asked)
	}
	if !exists(wt("unfinished")) {
		t.Errorf("the unfinished worktree was removed")
	}
	for _, b := range failing {
		if !exists(wt(b)) {
			t.Errorf("%s: worktree removed, want it kept", b)
			continue
		}
		if got := git(wt(b), "status", "--porcelain", "--untracked-files=all"); got != before[b] {
			t.Errorf("%s: status %q, want %q as before", b, got, before[b])
		}
		if got, _ := os.ReadFile(wt(b) + "/wip.txt"); string(got) != b {
			t.Errorf("%s: wip.txt = %q, want %q", b, got, b)
		}
	}
}
