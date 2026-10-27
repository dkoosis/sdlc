package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// tidy removes branches whose PR merged or whose upstream is gone, and
// leftover worktrees, and a merged branch whose new commits main already has;
// it keeps and names a stash, an unpushed branch, a merged branch with new
// commits main lacks, a dirty worktree and a detached commit. It
// keeps a locked worktree, whose work is all on GitHub, without naming it.
func TestTidy(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	git := func(dir string, args ...string) string {
		t.Helper()
		out, err := command(ctx, "git", append([]string{"-C", dir, "-c", "user.email=a@b", "-c", "user.name=a", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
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

	removed, unsaved, err := tidy(ctx, work, func(b, _ string) ([]string, error) { return heads[b], nil }, false, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"branch merged", "branch gone", "branch reshipped", "worktree " + root + "/leftover", "main moved to origin/main"} {
		if !slices.Contains(removed, want) {
			t.Errorf("removed = %q, want %q", removed, want)
		}
	}
	got := strings.Join(unsaved, "\n")
	for _, want := range []string{"stash ", "branch unpushed: 1 commits not on GitHub", "branch reused: 1 commits", "changes in worktree " + root + "/held", root + "/detached: 1 commits on no branch"} {
		if !strings.Contains(got, want) {
			t.Errorf("unsaved = %q, want %q", got, want)
		}
	}
	if len(unsaved) != 5 || len(removed) != 5 {
		t.Errorf("removed %q, unsaved %q", removed, unsaved)
	}
	if branches := git(work, "branch", "--format=%(refname:short)"); strings.Contains(branches, "merged") || !strings.Contains(branches, "unpushed") {
		t.Errorf("branches = %q, want unpushed kept and merged gone", branches)
	}
	if _, err := os.Stat(root + "/busy"); err != nil {
		t.Errorf("the locked worktree was removed: %v", err)
	}

	// With no remote, tidy keeps nothing back.
	git(work, "remote", "remove", "origin")
	removed, unsaved, err = tidy(ctx, work, func(string, string) ([]string, error) { return nil, nil }, false, nil, true)
	if err != nil || len(unsaved) != 0 || !slices.Equal(removed, []string{"nothing: no remote to tidy against"}) {
		t.Errorf("no remote: removed %q, unsaved %q, err %v", removed, unsaved, err)
	}
}

// Unattended, tidy never switches the checked-out branch: a merged branch
// that is checked out stays, and main still moves up to origin/main. A locked
// worktree and its branch stay until the lock goes.
func TestTidyUnattendedStaysOnBranch(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	git := func(args ...string) string {
		t.Helper()
		out, err := command(ctx, "git", append([]string{"-C", root + "/work", "-c", "user.email=a@b", "-c", "user.name=a", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if _, err := command(ctx, "git", "init", "-q", "--bare", "-b", "main", root+"/origin.git"); err != nil {
		t.Fatal(err)
	}
	if _, err := command(ctx, "git", "clone", "-q", root+"/origin.git", root+"/work"); err != nil {
		t.Fatal(err)
	}
	git("commit", "-q", "--allow-empty", "-m", "one")
	git("push", "-q", "origin", "main")
	heads := map[string][]string{}
	for _, b := range []string{"done", "here"} {
		git("switch", "-q", "-c", b, "main")
		git("commit", "-q", "--allow-empty", "-m", b)
		heads[b] = []string{git("rev-parse", b)}
		git("push", "-q", "-u", "origin", b)
		git("push", "-q", "origin", "--delete", b) // squash merged
	}
	git("push", "-q", "origin", "here:main")
	git("worktree", "add", "-q", "--lock", root+"/busy", "done")

	removed, kept, err := tidy(ctx, root+"/work", func(b, _ string) ([]string, error) { return heads[b], nil }, true, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(root + "/busy"); err != nil || len(kept) != 0 || slices.Contains(removed, "branch done") || !slices.Contains(removed, "main moved to origin/main") || slices.Contains(removed, "branch here") {
		t.Errorf("removed %q, kept %q: want the locked worktree, its branch and here kept, main moved", removed, kept)
	}
	if cur := git("rev-parse", "--abbrev-ref", "HEAD"); cur != "here" {
		t.Errorf("checked out %q after an unattended tidy, want here", cur)
	}
	if main, origin := git("rev-parse", "main"), git("rev-parse", "origin/main"); main != origin {
		t.Errorf("main at %s, origin/main at %s", main, origin)
	}
	git("worktree", "unlock", root+"/busy")
	if removed, _, err = tidy(ctx, root+"/work", func(b, _ string) ([]string, error) { return heads[b], nil }, true, nil, true); err != nil || !slices.Contains(removed, "branch done") {
		t.Errorf("unlocked: removed %q, err %v; want branch done deleted", removed, err)
	}
}

// With a peer holding the repo, tidy keeps every worktree but still names
// the work in them that is not on GitHub, so wrap does not write the handoff
// without it.
func TestTidyPeerNamesHeldWork(t *testing.T) {
	ctx := t.Context()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	git := func(dir string, args ...string) {
		t.Helper()
		if _, err := command(ctx, "git", append([]string{"-C", dir, "-c", "user.email=a@b", "-c", "user.name=a", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)...); err != nil {
			t.Fatal(err)
		}
	}
	work := root + "/work"
	git(root, "init", "-q", "--bare", "-b", "main", root+"/origin.git")
	git(root, "clone", "-q", root+"/origin.git", work)
	git(work, "commit", "-q", "--allow-empty", "-m", "one")
	git(work, "push", "-q", "origin", "main")
	git(work, "worktree", "add", "-q", root+"/dirty", "-b", "dirty", "main")
	git(work, "worktree", "add", "-q", root+"/ahead", "-b", "ahead", "main")
	git(root+"/ahead", "commit", "-q", "--allow-empty", "-m", "ahead")
	if err := os.WriteFile(root+"/dirty/f", nil, 0o644); err != nil {
		t.Fatal(err)
	}

	_, unsaved, err := tidy(ctx, work, func(string, string) ([]string, error) { return nil, nil }, true, func(string, string) bool { return true }, false)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(unsaved, "\n")
	for _, want := range []string{"uncommitted changes in worktree " + root + "/dirty", "branch ahead: 1 commits not on GitHub"} {
		if !strings.Contains(got, want) {
			t.Errorf("unsaved = %q, want %q", got, want)
		}
	}
	for _, wt := range []string{"/dirty", "/ahead"} {
		if _, err := os.Stat(root + wt); err != nil {
			t.Errorf("worktree %s removed with a peer holding the repo: %v", wt, err)
		}
	}
}

// A merged PR whose head was made on GitHub (an update-branch merge) and
// never fetched still ships its branch: tidy fetches the head and deletes it.
func TestTidyFetchesUnseenHead(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	git := func(dir string, args ...string) string {
		t.Helper()
		out, err := command(ctx, "git", append([]string{"-C", dir, "-c", "user.email=a@b", "-c", "user.name=a", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	origin, work, github := root+"/origin.git", root+"/work", root+"/github"
	git(root, "init", "-q", "--bare", "-b", "main", origin)
	git(origin, "config", "uploadpack.allowAnySHA1InWant", "true") // as GitHub allows
	git(root, "clone", "-q", origin, work)
	git(work, "commit", "-q", "--allow-empty", "-m", "one")
	git(work, "push", "-q", "origin", "main")
	git(work, "switch", "-q", "-c", "pr", "main")
	if err := os.WriteFile(work+"/pr", nil, 0o644); err != nil { // main lacks it: not shipped by inMain
		t.Fatal(err)
	}
	git(work, "add", "pr")
	git(work, "commit", "-q", "-m", "pr")
	git(work, "push", "-q", "-u", "origin", "pr")
	git(root, "clone", "-q", "-b", "pr", origin, github)
	git(github, "commit", "-q", "--allow-empty", "-m", "update branch")
	git(github, "push", "-q", "origin", "pr")
	head := git(github, "rev-parse", "HEAD")
	git(github, "push", "-q", "origin", "--delete", "pr") // squash merged
	git(work, "switch", "-q", "main")

	removed, kept, err := tidy(ctx, work, func(b, _ string) ([]string, error) { return map[string][]string{"pr": {head}}[b], nil }, false, nil, true)
	if err != nil || !slices.Contains(removed, "branch pr") || len(kept) != 0 {
		t.Errorf("removed %q, kept %q, err %v; want branch pr deleted", removed, kept, err)
	}
}

// An untracked file is not an uncommitted change: tidy still leaves a merged
// branch for main. An edited tracked file keeps the checkout as it is.
func TestTidyIgnoresUntracked(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	work := root + "/work"
	git := func(args ...string) string {
		t.Helper()
		out, err := command(ctx, "git", append([]string{"-C", work, "-c", "user.email=a@b", "-c", "user.name=a", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if _, err := command(ctx, "git", "init", "-q", "--bare", "-b", "main", root+"/origin.git"); err != nil {
		t.Fatal(err)
	}
	if _, err := command(ctx, "git", "clone", "-q", root+"/origin.git", work); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(work+"/tracked", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "tracked")
	git("commit", "-q", "-m", "one")
	git("push", "-q", "origin", "main")
	heads := map[string][]string{}
	merged := func(b string) {
		git("switch", "-q", "-c", b, "main")
		git("commit", "-q", "--allow-empty", "-m", b)
		heads[b] = []string{git("rev-parse", b)}
		git("push", "-q", "-u", "origin", b)
		git("push", "-q", "origin", "--delete", b) // squash merged
	}
	merged("untracked")
	if err := os.MkdirAll(work+"/snapshots", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(work+"/snapshots/a", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	removed, kept, err := tidy(ctx, work, func(b, _ string) ([]string, error) { return heads[b], nil }, false, nil, true)
	if err != nil || !slices.Contains(removed, "branch untracked") || slices.ContainsFunc(kept, func(k string) bool { return strings.Contains(k, "uncommitted") }) {
		t.Errorf("untracked file: removed %q, kept %q, err %v; want branch untracked left for main", removed, kept, err)
	}

	merged("edited")
	if err := os.WriteFile(work+"/tracked", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	removed, kept, err = tidy(ctx, work, func(b, _ string) ([]string, error) { return heads[b], nil }, false, nil, true)
	if err != nil || slices.Contains(removed, "branch edited") || !slices.Contains(kept, "uncommitted changes in "+work) {
		t.Errorf("edited file: removed %q, kept %q, err %v; want the checkout kept", removed, kept, err)
	}
}

// tidy removes a merged worktree only when git status reads it clean: a
// status that fails keeps the worktree and its branch and names the error,
// as a dirty one does (NFR-12).
func TestTidyKeepsWorktreeItCannotRead(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		spoil   func(t *testing.T, wt, gitdir string)
		removed bool
		kept    string
	}{
		{"status fails", func(t *testing.T, _, gitdir string) {
			if err := os.WriteFile(gitdir+"/index", []byte("corrupt"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, false, "git -C %s status --porcelain"},
		{"status dirty", func(t *testing.T, wt, _ string) {
			if err := os.WriteFile(wt+"/f", nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}, false, "uncommitted changes in worktree %s"},
		{"status clean", func(*testing.T, string, string) {}, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			root, _ := filepath.EvalSymlinks(t.TempDir())
			work, wt := root+"/work", root+"/wt"
			git := func(dir string, args ...string) string {
				t.Helper()
				out, err := command(ctx, "git", append([]string{"-C", dir, "-c", "user.email=a@b", "-c", "user.name=a", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)...)
				if err != nil {
					t.Fatal(err)
				}
				return out
			}
			git(root, "init", "-q", "--bare", "-b", "main", root+"/origin.git")
			git(root, "clone", "-q", root+"/origin.git", work)
			git(work, "commit", "-q", "--allow-empty", "-m", "one")
			git(work, "push", "-q", "origin", "main")
			git(work, "worktree", "add", "-q", wt, "-b", "done", "main")
			git(wt, "push", "-q", "-u", "origin", "done")
			git(work, "push", "-q", "origin", "--delete", "done") // merged
			tc.spoil(t, wt, git(wt, "rev-parse", "--absolute-git-dir"))

			removed, kept, err := tidy(ctx, work, func(string, string) ([]string, error) { return nil, nil }, true, nil, true)
			if err != nil {
				t.Fatal(err)
			}
			_, statErr := os.Stat(wt)
			if gone := statErr != nil; gone != tc.removed {
				t.Errorf("worktree removed = %v, want %v; removed %q", gone, tc.removed, removed)
			}
			if slices.Contains(removed, "branch done") != tc.removed {
				t.Errorf("removed %q: want branch done deleted only with its worktree", removed)
			}
			if tc.kept != "" && !strings.Contains(strings.Join(kept, "\n"), fmt.Sprintf(tc.kept, wt)) {
				t.Errorf("kept %q, want %q named", kept, fmt.Sprintf(tc.kept, wt))
			}
		})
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
	git := func(dir string, args ...string) string {
		t.Helper()
		out, err := command(ctx, "git", append([]string{"-C", dir, "-c", "user.email=a@b", "-c", "user.name=a", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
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
	removed, kept, err := tidy(ctx, work, byState, true, nil, true)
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
	if _, _, err = tidy(ctx, work, byState, true, nil, true); err != nil {
		t.Fatal(err)
	}
	if got := git(work, "show", "refs/wip/merged:wip.txt"); got != "again" {
		t.Errorf("refs/wip/merged:wip.txt = %q, want again", got)
	}
	if got := git(work, "show", "refs/wip/merged^2:wip.txt"); got != "merged" {
		t.Errorf("refs/wip/merged^2:wip.txt = %q, want the first save, merged", got)
	}
}
