package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The clutter check clears, in every repo under the root, what is already on
// GitHub: worktrees and local branches (by tidy), remote branches, stashes,
// *-wt* clones and empty folders. Work not on GitHub is kept, and dk gets one
// needs-dk bead an item. It spends no model tokens and runs whether main
// changed or not.

// prRef is one of a repo's PRs, as gh lists them.
type prRef struct {
	HeadRefName string `json:"headRefName"`
	HeadRefOid  string `json:"headRefOid"`
	BaseRefName string `json:"baseRefName"`
	State       string `json:"state"`
}

// keptItem is something holding work not on GitHub, which dk is asked about.
type keptItem struct {
	name, what string
	files      int
}

// clutterReport is what the clutter check did in one repo, or at the root.
type clutterReport struct {
	worktrees, branches, stashes, folders int
	would                                 []string // a dry run's names of what would go
	kept                                  []keptItem
	left                                  []string // an item left whole, and why
}

// clutter runs the check over h.Root and says one line for each repo, and
// the root, that has something to say.
func (h Health) clutter(ctx context.Context, out io.Writer, start time.Time) {
	repos, skipped := h.repos()
	reports := map[string]*clutterReport{}
	for _, dir := range repos {
		reports[dir] = h.clearRepo(ctx, dir)
	}
	for _, s := range skipped {
		// a *-wt* clone's line is its repo's, the repo beside it that it was copied from
		dir, line := s[0], reports[s[0]]
		if base, _, ok := strings.Cut(filepath.Base(dir), "-wt"); ok && reports[filepath.Join(filepath.Dir(dir), base)] != nil {
			line = reports[filepath.Join(filepath.Dir(dir), base)]
		}
		if line == nil {
			line = &clutterReport{}
			reports[dir] = line
		}
		h.clearClone(ctx, dir, line)
	}
	root := &clutterReport{}
	h.clearFolders(root)
	here := ""
	if common, err := commonDir(ctx); err == nil {
		here = filepath.Dir(common)
	}
	dirs := make([]string, 0, len(reports))
	for dir := range reports {
		dirs = append(dirs, dir)
	}
	slices.Sort(dirs)
	for _, dir := range append(dirs, h.Root) {
		r, fileIn := reports[dir], dir
		if dir == h.Root {
			r, fileIn = root, here
		}
		if r == nil {
			continue
		}
		line := r.line(h.DryRun)
		if line == "" {
			continue
		}
		if !h.DryRun && len(r.kept) > 0 {
			if fail := fileKept(ctx, fileIn, r.kept); fail != "" {
				line += "; " + fail
			}
		}
		h.say(out, start, dir, line)
	}
}

// line is the report as one line: what was cleared, what was kept, and
// what was left and why; on a dry run, each by name.
func (r *clutterReport) line(dry bool) string {
	var parts []string
	if dry {
		if len(r.would) > 0 {
			parts = append(parts, "would clear "+strings.Join(r.would, ", "))
		}
		keep := make([]string, 0, len(r.kept))
		for _, k := range r.kept {
			keep = append(keep, fmt.Sprintf("%s (%s not on GitHub)", k.name, plural(k.files, "file")))
		}
		if len(keep) > 0 {
			parts = append(parts, "would keep "+strings.Join(keep, ", "))
		}
	} else {
		var counts []string
		for _, c := range []struct {
			n    int
			one  string
			many string
		}{{r.worktrees, "worktree", "worktrees"}, {r.branches, "branch", "branches"}, {r.stashes, "stash", "stashes"}, {r.folders, "folder", "folders"}} {
			switch {
			case c.n == 1:
				counts = append(counts, "1 "+c.one)
			case c.n > 1:
				counts = append(counts, fmt.Sprintf("%d %s", c.n, c.many))
			}
		}
		if len(counts) > 0 {
			parts = append(parts, "cleared "+list(counts))
		}
		if len(r.kept) > 0 {
			parts = append(parts, fmt.Sprintf("kept %d with work not on GitHub", len(r.kept)))
		}
	}
	return strings.Join(append(parts, r.left...), "; ")
}

// clearRepo clears the repo at dir of what is on GitHub. With no origin, a
// failed fetch or no PR list it touches nothing.
func (h Health) clearRepo(ctx context.Context, dir string) *clutterReport {
	r := &clutterReport{}
	t, prs, why := h.readied(ctx, dir)
	if why != "" || t == nil {
		r.left = append(r.left, "clutter not checked: "+why)
		return r
	}
	rel := func(p string) string {
		if s, err := filepath.Rel(h.Root, p); err == nil {
			return s
		}
		return p
	}
	// a closed PR's head may hold work main never got: only a merged one ships it
	open, ended, merged, base := map[string]bool{}, map[string][]string{}, map[string][]string{}, map[string]bool{}
	for _, p := range prs {
		switch strings.ToLower(p.State) {
		case "open":
			open[p.HeadRefName], base[p.BaseRefName] = true, true
		case "merged", "closed":
			ended[p.HeadRefName] = append(ended[p.HeadRefName], p.HeadRefOid)
			if strings.EqualFold(p.State, "merged") {
				merged[p.HeadRefName] = append(merged[p.HeadRefName], p.HeadRefOid)
			}
		}
	}
	porcelain, _ := t.git("worktree", "list", "--porcelain")
	for _, w := range worktrees(porcelain) {
		if w.path != dir && w.locked && lockLive(w.reason) {
			r.left = append(r.left, fmt.Sprintf("left worktree %s: locked (%s)", rel(w.path), w.reason))
		}
	}
	// read once, and only for a worktree with work to ask about
	beads := sync.OnceValues(func() ([]bead, error) {
		if !exists(filepath.Join(dir, ".beads")) {
			return nil, nil // no beads, so no build
		}
		return repoBeads(ctx, dir, false)
	})
	t.occupied = func(wt, branch string) bool {
		if branch != "" && open[branch] {
			return true // its PR is open: in progress
		}
		files, err := t.notOnGitHub(wt, branch, merged[branch])
		if err != nil {
			r.left = append(r.left, fmt.Sprintf("left worktree %s: %v", rel(wt), err))
			return true
		}
		if len(files) > 0 { // refs/wip is local: a save there is not GitHub
			bs, err := beads()
			if err != nil { // it may be being built: ask on a run that can tell
				r.left = append(r.left, fmt.Sprintf("left worktree %s: beads not read: %s", rel(wt), oneLine(err.Error())))
				return true
			}
			if b, ok := building(bs, branch); ok {
				r.left = append(r.left, fmt.Sprintf("left worktree %s: %s is being built (claimed by %s)", rel(wt), b.ID, b.Assignee))
				return true
			}
			r.kept = append(r.kept, keptItem{rel(wt), "worktree", len(files)})
			return true
		}
		// a branch with no PR ended and its upstream still there may be in progress
		track, _ := t.git("for-each-ref", "--format=%(upstream:track)", "refs/heads/"+branch)
		return branch != "" && len(ended[branch]) == 0 && track != "[gone]"
	}
	removed, _, err := t.run()
	for _, f := range t.refused {
		r.left = append(r.left, fmt.Sprintf("left worktree %s: git would not remove it without --force (%s)", rel(f[0]), f[1]))
	}
	for _, s := range removed {
		switch {
		case strings.HasPrefix(s, "worktree "):
			r.worktrees++
			r.would = append(r.would, "worktree "+rel(strings.TrimPrefix(s, "worktree ")))
		case strings.HasPrefix(s, "branch "):
			r.branches++
			r.would = append(r.would, s)
		}
	}
	if err != nil {
		r.left = append(r.left, "tidy stopped: "+err.Error())
		return r
	}
	h.clearRemote(t, r, open, ended, merged, base)
	h.clearStashes(t, r, merged, rel(dir))
	return r
}

// building is the bead branch is named for, when it is in progress under a
// live claim: a sweep or a session is at work there. A dead one's claim is not.
func building(bs []bead, branch string) (bead, bool) {
	i := slices.IndexFunc(bs, func(b bead) bool {
		return strings.HasPrefix(branch, b.ID+"-") && b.Status == statusInProgress && claimLive(b, time.Now())
	})
	if i < 0 {
		return bead{}, false
	}
	return bs[i], true
}

// prLimit is the most PRs readied lists; a repo with as many is not cleared.
const prLimit = 10000

// readied is a tidier for the repo at dir, fetched from origin, and its PRs;
// why is the reason it cannot be, when it cannot.
func (h Health) readied(ctx context.Context, dir string) (t *tidier, prs []prRef, why string) {
	if _, err := commandIn(ctx, dir, "git", "remote", "get-url", "origin"); err != nil {
		return nil, nil, "no origin"
	}
	if out, err := h.fetch(ctx, dir); err != nil {
		return nil, nil, "fetch failed: " + lastLine(out, err)
	}
	list, err := commandIn(ctx, dir, "gh", "pr", "list", "--state", "all", "--limit", strconv.Itoa(prLimit), "--json", "headRefName,headRefOid,baseRefName,state")
	if err == nil {
		err = json.Unmarshal([]byte(list), &prs)
	}
	if err == nil && len(prs) >= prLimit {
		// the list is the newest prLimit: an older open PR may be missing, and its branch would go
		err = fmt.Errorf("%d or more, past the %d gh lists", prLimit, prLimit)
	}
	if err != nil {
		return nil, nil, "PRs not read: " + oneLine(err.Error())
	}
	t = &tidier{ctx: ctx, dir: dir, unattended: true, unforced: true, dry: h.DryRun}
	t.here, _ = repoRoot(ctx)
	t.prs = func(branch, state string) ([]string, error) {
		var heads []string
		for _, p := range prs {
			if p.HeadRefName == branch && strings.EqualFold(p.State, state) {
				heads = append(heads, p.HeadRefOid)
			}
		}
		return heads, nil
	}
	return t, prs, ""
}

// notOnGitHub is the files in worktree wt that no remote holds: its
// uncommitted ones and those of its commits no remote has, unless a merged
// PR holds its tip. An ignored file, such as a .env, is on no remote either,
// so it counts; an ignored folder, such as .bin/ or node_modules/, is build
// output a build makes again, and does not.
func (t *tidier) notOnGitHub(wt, branch string, merged []string) (files []string, err error) {
	status, err := command(t.ctx, "git", "--no-optional-locks", "-C", wt, "status", "--porcelain", "-z", "--untracked-files=all", "--ignored=matching")
	if err != nil {
		return nil, err
	}
	var ignored []string
	from := false // the entry is a rename's or copy's old path, which -z gives on its own
	for e := range strings.SplitSeq(status, "\x00") {
		switch {
		case from:
			from = false
		case len(e) <= 3:
		case strings.HasPrefix(e, "!! "):
			if !strings.HasSuffix(e, "/") {
				ignored = append(ignored, e[3:])
			}
		default:
			files = append(files, e[3:])
			from = strings.ContainsAny(e[:2], "RC")
		}
	}
	files = append(files, ignored...)
	if branch != "" && t.shipped(branch, merged) {
		return files, nil
	}
	names, err := command(t.ctx, "git", "-C", wt, "log", "--format=", "--name-only", "HEAD", "--not", "--remotes")
	if err != nil {
		return nil, err
	}
	for f := range strings.Lines(names) {
		if f = strings.TrimSpace(f); f != "" && !slices.Contains(files, f) {
			files = append(files, f)
		}
	}
	return files, nil
}

// clearRemote deletes each origin branch whose PR merged or closed, with
// none open, that holds no commit main lacks; one an open PR is based on
// stays, as deleting it would close that PR.
func (h Health) clearRemote(t *tidier, r *clutterReport, open map[string]bool, ended, merged map[string][]string, base map[string]bool) {
	refs, _ := t.git("for-each-ref", "--format=%(refname:short)", "refs/remotes/origin")
	main, _ := t.git("rev-parse", "origin/main^{tree}")
	for ref := range strings.Lines(refs) {
		ref = strings.TrimSpace(ref)
		b, ok := strings.CutPrefix(ref, "origin/")
		if !ok || b == "HEAD" || b == branchMain || open[b] || base[b] || len(ended[b]) == 0 {
			continue
		}
		if n, _ := t.git("rev-list", "--count", "origin/main.."+ref); n != "0" && !t.shipped(ref, merged[b]) && !t.inMain(ref, main) {
			continue
		}
		if t.dry {
			r.would = append(r.would, "branch "+ref)
			continue
		}
		if out, err := t.git("push", "-q", "origin", "--delete", b); err != nil {
			r.left = append(r.left, fmt.Sprintf("left branch %s: the remote refused the delete (%s)", ref, lastLine(out, err)))
			continue
		}
		r.branches++
	}
}

// clearStashes drops each stash whose changes are already in origin/main,
// in the origin branch it was made on, or in a merged PR of that branch;
// any other is kept, for dk.
func (h Health) clearStashes(t *tidier, r *clutterReport, merged map[string][]string, repo string) {
	list, _ := t.git("stash", "list", "--format=%H%x09%gs")
	for l := range strings.Lines(list) {
		sha, subject, _ := strings.Cut(strings.TrimSpace(l), "\t")
		files, _ := t.git("diff", "-z", "--name-only", sha+"^1", sha)
		var untracked []string
		if _, err := t.git("rev-parse", "-q", "--verify", sha+"^3"); err == nil {
			u, _ := t.git("ls-tree", "-r", "-z", "--name-only", sha+"^3")
			untracked = nulFields(u)
		}
		names := append(nulFields(files), untracked...)
		branch := stashBranch(subject)
		cands := []string{"origin/main"}
		if branch != "" {
			cands = append(cands, "origin/"+branch)
			cands = append(cands, merged[branch]...)
		}
		name := fmt.Sprintf("%s stash %.7s (%s)", repo, sha, subject)
		if !slices.ContainsFunc(cands, func(c string) bool { return t.holds(c, sha, untracked) }) {
			r.kept = append(r.kept, keptItem{name, "stash", len(names)})
			continue
		}
		if t.dry {
			r.would = append(r.would, "stash "+fmt.Sprintf("%.7s (%s)", sha, subject))
			continue
		}
		// the stack is shared and may have moved: find the stash by its commit
		shas, _ := t.git("stash", "list", "--format=%H")
		i := slices.Index(strings.Fields(shas), sha)
		if i < 0 {
			continue
		}
		if out, err := t.git("stash", "drop", "-q", fmt.Sprintf("stash@{%d}", i)); err != nil {
			r.left = append(r.left, fmt.Sprintf("left stash %.7s: %s", sha, lastLine(out, err)))
			continue
		}
		r.stashes++
	}
}

// stashBranch is the branch a stash's subject says it was made on.
func stashBranch(subject string) string {
	rest, ok := strings.CutPrefix(subject, "WIP on ")
	if !ok {
		rest, _ = strings.CutPrefix(subject, "On ")
	}
	b, _, ok := strings.Cut(rest, ": ")
	if !ok || b == "(no branch)" {
		return ""
	}
	return b
}

// holds reports whether ref already has stash's changes: applying them to
// it changes nothing, its staged changes too, and each untracked file is
// there as the stash has it.
func (t *tidier) holds(ref, stash string, untracked []string) bool {
	tree, err := t.git("rev-parse", "-q", "--verify", ref+"^{tree}")
	if err != nil {
		return false
	}
	for _, side := range []string{stash, stash + "^2"} { // the worktree's changes, then the index's
		merged, err := t.git("merge-tree", "--write-tree", "--merge-base", stash+"^1", ref, side)
		if err != nil || strings.TrimSpace(merged) != tree {
			return false
		}
	}
	if len(untracked) == 0 {
		return true
	}
	_, err = t.git(append([]string{"--literal-pathspecs", "diff", "--quiet", stash + "^3", ref, "--"}, untracked...)...)
	return err == nil
}

// clearClone removes a *-wt* folder that is a clone of its own, once its
// work is on GitHub: no uncommitted change, no stash, no worktree of its own
// and no commit that no remote or ended PR holds.
func (h Health) clearClone(ctx context.Context, dir string, r *clutterReport) {
	rel, _ := filepath.Rel(h.Root, dir)
	t, prs, why := h.readied(ctx, dir)
	if why != "" || t == nil {
		r.left = append(r.left, fmt.Sprintf("left folder %s: %s", rel, why))
		return
	}
	var merged []string
	for _, p := range prs {
		if strings.EqualFold(p.State, "merged") {
			merged = append(merged, p.HeadRefOid)
		}
	}
	files, err := t.notOnGitHub(dir, "", nil)
	if err != nil {
		r.left = append(r.left, fmt.Sprintf("left folder %s: %v", rel, err))
		return
	}
	heads, _ := t.git("for-each-ref", "--format=%(refname:short)", "refs/heads")
	for b := range strings.Lines(heads) {
		b = strings.TrimSpace(b)
		if n, _ := t.git("rev-list", "--count", b, "--not", "--remotes"); n != "0" && !t.shipped(b, merged) {
			names, _ := t.git("log", "--format=", "--name-only", b, "--not", "--remotes")
			for f := range strings.Lines(names) {
				if f = strings.TrimSpace(f); f != "" && !slices.Contains(files, f) {
					files = append(files, f)
				}
			}
		}
	}
	if len(files) > 0 {
		r.kept = append(r.kept, keptItem{rel, "folder", len(files)})
		return
	}
	stash, _ := t.git("stash", "list")
	wip := ""
	saves, _ := t.git("for-each-ref", "--format=%(objectname)", "refs/wip")
	for sha := range strings.Lines(saves) {
		if sha = strings.TrimSpace(sha); sha != "" && !t.wipOnGitHub(sha) {
			wip = sha
		}
	}
	trees, _ := t.git("worktree", "list", "--porcelain")
	switch {
	case stash != "":
		r.left = append(r.left, fmt.Sprintf("left folder %s: it holds a stash", rel))
	case wip != "":
		r.left = append(r.left, fmt.Sprintf("left folder %s: it holds work saved to refs/wip", rel))
	case len(worktrees(trees)) > 1:
		r.left = append(r.left, fmt.Sprintf("left folder %s: it has worktrees of its own", rel))
	case h.DryRun:
		r.would = append(r.would, "folder "+rel)
	default:
		if err := os.RemoveAll(dir); err != nil {
			r.left = append(r.left, fmt.Sprintf("left folder %s: %v", rel, err))
			return
		}
		r.folders++
	}
}

// wipOnGitHub reports whether the refs/wip save sha holds nothing a branch
// or remote does not: its index matches its files, and both are the tree of a
// commit made since the save's HEAD, on a branch or remote. clearClone checks
// each branch first, so every one left is on GitHub. A save with no HEAD, or
// a tidy save, whose files differ from its HEAD's, holds work.
func (t *tidier) wipOnGitHub(sha string) bool {
	tree, err := t.git("rev-parse", sha+"^{tree}")
	if err != nil {
		return false
	}
	if index, err := t.git("rev-parse", sha+"^2^{tree}"); err != nil || index != tree {
		return false
	}
	if _, err := t.git("rev-parse", "-q", "--verify", sha+"^1"); err != nil {
		return false
	}
	trees, err := t.git("log", "--format=%T", "--branches", "--remotes", "--not", sha+"^1^@")
	return err == nil && slices.Contains(strings.Split(trees, "\n"), tree)
}

// clearFolders removes each folder under the root, or under one of its
// folders, that is no repo and holds no file, only empty folders; one that
// holds a file is kept, for dk. A .DS_Store, which Finder leaves, is no file.
func (h Health) clearFolders(r *clutterReport) {
	clearDir := func(dir string) {
		rel, _ := filepath.Rel(h.Root, dir)
		n, err := countFiles(dir)
		switch {
		case err != nil:
			r.left = append(r.left, fmt.Sprintf("left folder %s: %v", rel, err))
		case n > 0:
			r.kept = append(r.kept, keptItem{rel, "folder", n})
		case h.DryRun:
			r.would = append(r.would, "folder "+rel)
		default:
			if err := removeEmpty(dir); err != nil {
				r.left = append(r.left, fmt.Sprintf("left folder %s: %v", rel, err))
				return
			}
			r.folders++
		}
	}
	for _, top := range subdirs(h.Root) {
		if exists(filepath.Join(top, ".git")) {
			continue
		}
		if n, err := countFiles(top); err == nil && n == 0 {
			clearDir(top)
			continue
		}
		for _, dir := range subdirs(top) {
			if !exists(filepath.Join(dir, ".git")) {
				clearDir(dir)
			}
		}
	}
}

// subdirs is each folder in dir, but hidden ones.
func subdirs(dir string) []string {
	entries, _ := os.ReadDir(dir)
	var dirs []string
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			dirs = append(dirs, filepath.Join(dir, e.Name()))
		}
	}
	return dirs
}

// countFiles is how many files, links among them, dir holds at any depth,
// a .DS_Store left out.
func countFiles(dir string) (int, error) {
	n := 0
	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && d.Name() != ".DS_Store" {
			n++
		}
		return nil
	})
	return n, err
}

// removeEmpty removes dir, which holds only folders and .DS_Stores, deepest
// first; a file that has appeared since stops it, as os.Remove keeps a
// folder that is not empty.
func removeEmpty(dir string) error {
	var dirs []string
	if err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir():
			dirs = append(dirs, p)
		case d.Name() == ".DS_Store":
			return os.Remove(p) //nolint:gosec // a .DS_Store, the one file removed; a link in its place is removed itself, not followed
		}
		return nil
	}); err != nil {
		return err
	}
	for _, d := range slices.Backward(dirs) {
		if err := os.Remove(d); err != nil {
			return err
		}
	}
	return nil
}

// fileKept files one needs-dk bead for each item under dir's health epic,
// but one whose title a bead already has, open or closed: dk is asked once
// an item. It says what failed, or "".
func fileKept(ctx context.Context, dir string, items []keptItem) string {
	if dir == "" {
		return "not filed: sdlc health runs in no repo"
	}
	epic, _, ever, err := healthEpicIn(ctx, dir)
	if err != nil {
		return "not filed: " + oneLine(err.Error())
	}
	var failed []string
	for _, k := range items {
		holds := plural(k.files, "file") + " that are"
		if k.files == 1 {
			holds = "1 file that is"
		}
		title := k.name + ": keep or delete? It holds " + holds + " not on GitHub"
		// the question, not its count, is the key: a count that grew is the same item
		ask := sameTitle(k.name + ": keep or delete?")
		if slices.ContainsFunc(slices.Collect(maps.Keys(ever)), func(t string) bool { return strings.HasPrefix(t, ask) }) {
			continue
		}
		ever[sameTitle(title)] = true
		body := "## Goal\n\nsdlc health's clutter check found the " + k.what + " " + k.name + ", which holds work that no remote branch or merged PR has, so it was left whole.\n\nFound by: sdlc health, " + time.Now().Format(time.DateOnly)
		if _, err := commandIn(ctx, dir, "bd", "create", title, "--parent", epic, "-t", "task", "-p", "2", "--silent", "--labels", "needs-dk",
			"--description", body, "--acceptance", "dk answers: keep "+k.name+", or delete it"); err != nil {
			failed = append(failed, k.name+" ("+oneLine(err.Error())+")")
		}
	}
	if len(failed) > 0 {
		return "not filed: " + strings.Join(failed, ", ")
	}
	return ""
}

// nulFields is the names in git's -z output.
func nulFields(s string) []string {
	return slices.DeleteFunc(strings.Split(s, "\x00"), func(f string) bool { return f == "" })
}
