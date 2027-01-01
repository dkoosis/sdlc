package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// regenAttr is the .gitattributes attribute that marks a file as generated
// and names the make target that writes it: wmill-lock.yaml sdlc-regen=lock.
const regenAttr = "sdlc-regen"

// errNotGenerated says a rebase stopped on a file no make target writes, so
// it is a builder's.
var errNotGenerated = errors.New("a file in conflict is not marked " + regenAttr)

// errOldHead is why a PR sdlc rebased waits: GitHub still shows the head it
// had, whose checks say nothing of the new one.
var errOldHead = errors.New("rebased onto main, but GitHub does not show its new head yet")

// conflictMarker starts a line git leaves around a conflict it could not merge.
var conflictMarker = regexp.MustCompile(`(?m)^(<{7}|>{7}) `)

// regenerate rebases p's branch, checked out clean in dir, onto main when
// every file in conflict is generated, running each one's make target, and
// pushes it, so no builder does (sdlc-svc7). It says whether it pushed. It
// works in a worktree of its own: on any failure dir, and the builder that
// takes the rebase there, sees nothing of it.
func (s Sweep) regenerate(ctx context.Context, out io.Writer, p pr, dir string) (bool, error) {
	n := strconv.Itoa(p.Number)
	if _, err := command(ctx, "git", "-C", dir, "fetch", "-q", "origin", branchMain); err != nil {
		return false, nil // the builder fetches it, or says why not
	}
	old, err := command(ctx, "git", "-C", dir, "rev-parse", "HEAD")
	pushed, err2 := command(ctx, "git", "-C", dir, "rev-parse", "refs/remotes/origin/"+p.Branch)
	if err != nil || err2 != nil || old != pushed || p.Head != "" && p.Head != old {
		return false, nil // commits not pushed, or pushed since GitHub was read, are a builder's to judge
	}
	// a rebase leaves merge commits out: one that holds more than git's own
	// clean merge, as update-branch makes, would lose that edit
	if edits, err := command(ctx, "git", "-C", dir, "log", "--merges", "--remerge-diff", "--format=", "refs/remotes/origin/"+branchMain+"..HEAD"); err != nil || edits != "" {
		return false, nil
	}
	tmp, remove, err := lockedWorktree(ctx, "sdlc-regen-", old)
	if err != nil {
		return false, nil // a builder needs no second worktree
	}
	defer remove()
	files, err := s.rebaseGenerated(ctx, tmp, sweepLog("pr-"+n+"-regen"))
	if err == nil {
		_, err = command(ctx, "git", "-C", tmp, "push", "-q", "--force-with-lease=refs/heads/"+p.Branch+":"+old, "origin", "HEAD:refs/heads/"+p.Branch)
	}
	if errors.Is(err, errNotGenerated) {
		return false, nil
	} else if err != nil {
		return false, write(out, "#"+n+": its generated files are not rebuilt, so a builder rebases it: "+oneLine(err.Error())+"\n")
	}
	// dir follows the push, or the merge would find commits there that the
	// PR's head lacks (heldLocally)
	at, err := command(ctx, "git", "-C", tmp, "rev-parse", "HEAD")
	if err == nil {
		_, err = command(ctx, "git", "-C", dir, "reset", "-q", "--keep", at)
	}
	if err != nil {
		return true, fmt.Errorf("rebased and pushed, but its worktree %s is not moved to the new head: %w", dir, err)
	}
	said := "#" + n + ": rebased and pushed with no builder"
	if len(files) > 0 {
		said += "; rebuilt " + strings.Join(files, ", ")
	}
	if err := write(out, said+"\n"); err != nil {
		return true, err
	}
	if moved, err := waitForNewHead(ctx, n, p.Head); err != nil || !moved {
		return true, errOldHead
	}
	return true, nil
}

// rebaseGenerated rebases dir's HEAD onto origin's main. Each time it stops
// it runs the make targets of the files in conflict, their output to log, and
// goes on. It returns the files it rebuilt, or why it stopped for good.
func (s Sweep) rebaseGenerated(ctx context.Context, dir, log string) (rebuilt []string, err error) {
	// GIT_EDITOR, as the sweep's own may be set, comes before core.editor
	git := func(args ...string) (string, error) {
		return command(ctx, "env", append([]string{"GIT_EDITOR=true", "git", "-C", dir}, args...)...)
	}
	_ = os.MkdirAll(filepath.Dir(log), 0o755) // Create says why if it failed
	f, err := os.Create(log)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	ctx, cancel := context.WithTimeout(ctx, time.Duration(s.Minutes*float64(time.Minute))) // a builder's limit
	defer cancel()
	// each stop is on a later commit, so this ends
	for _, err = git("rebase", "-q", "--no-update-refs", "refs/remotes/origin/"+branchMain); err != nil; _, err = git("rebase", "--continue") {
		stopped := err
		files, err := diffNames(ctx, dir, "U")
		if err != nil || len(files) == 0 { // it stopped on something else, as a hook
			return nil, errors.Join(stopped, err)
		}
		targets, other, err := regenTargets(ctx, dir, files)
		if err != nil {
			return nil, err
		} else if other != "" {
			return nil, errNotGenerated
		}
		for _, t := range targets {
			if err := spawn(ctx, dir, []string{"make", "--", t}, "", f, func(r io.Reader) { _, _ = io.Copy(io.Discard, r) }); err != nil {
				return nil, fmt.Errorf("make %s failed (%w), see %s", t, err, log)
			}
		}
		for _, name := range files {
			// a file the target deleted holds no marker
			if data, _ := os.ReadFile(filepath.Join(dir, name)); conflictMarker.Match(data) {
				return nil, fmt.Errorf("make %s left conflict markers in %s", strings.Join(targets, " "), name)
			}
			if !slices.Contains(rebuilt, name) {
				rebuilt = append(rebuilt, name)
			}
		}
		// a target may write other generated files too, but no source
		wrote, err := diffNames(ctx, dir, "MDTU")
		if err != nil {
			return nil, err
		}
		// the worktree was new, so a file git does not track is the target's
		added, err := git("ls-files", "-z", "--others", "--exclude-standard")
		if err != nil {
			return nil, err
		}
		wrote = append(wrote, strings.FieldsFunc(added, func(r rune) bool { return r == 0 })...)
		if _, other, err = regenTargets(ctx, dir, wrote); err != nil {
			return nil, err
		} else if other != "" {
			return nil, fmt.Errorf("make %s changed %s, which is not marked %s", strings.Join(targets, " "), other, regenAttr)
		}
		if _, err := git("add", "-A"); err != nil {
			return nil, err
		}
	}
	return rebuilt, nil
}

// diffNames is the files in dir that differ from its index in one of the ways
// git diff's --diff-filter names: U is in conflict.
func diffNames(ctx context.Context, dir, ways string) ([]string, error) {
	raw, err := command(ctx, "git", "-C", dir, "diff", "--name-only", "-z", "--diff-filter="+ways)
	files := strings.Split(raw, "\x00")
	return slices.Compact(files[:len(files)-1]), err // a file in conflict is named twice
}

// regenTargets is the make targets that write files, each once, and the
// first of files that names none.
func regenTargets(ctx context.Context, dir string, files []string) (targets []string, other string, err error) {
	if len(files) == 0 {
		return nil, "", nil
	}
	values, err := attrValues(ctx, dir, regenAttr, files)
	if err != nil {
		return nil, "", err
	}
	for i, t := range values {
		switch {
		case t == "" || t == "unspecified" || t == "set" || t == "unset": // git's words for no value
			return nil, files[i], nil
		case !slices.Contains(targets, t):
			targets = append(targets, t)
		}
	}
	return targets, "", nil
}

// attrValues is the value git gives attr for each of files, in their order;
// git's own words are set, unset and unspecified. The files are named from dir.
func attrValues(ctx context.Context, dir, attr string, files []string) ([]string, error) {
	raw, err := command(ctx, "git", append([]string{"-C", dir, "check-attr", "-z", attr, "--"}, files...)...)
	if err != nil {
		return nil, err
	}
	var values []string
	// file, attribute and value, each ended by a NUL
	for f := strings.Split(raw, "\x00"); len(f) > 3; f = f[3:] {
		values = append(values, f[2])
	}
	if len(values) != len(files) {
		return nil, fmt.Errorf("git check-attr gave %d values for %d files", len(values), len(files))
	}
	return values, nil
}
