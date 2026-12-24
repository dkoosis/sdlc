package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// dueWait is how long one repo's bd may take before the repo is not read.
// It is long because bd reads one repo's embedded Dolt one call at a time,
// so a repo other sessions are using, as mnemd often is, can take 30 s to
// answer; a session start's own cap (dueHookWait) still holds. SDLC_DUE_WAIT,
// a test's, sets it.
var dueWait = func() time.Duration {
	if d, err := time.ParseDuration(os.Getenv("SDLC_DUE_WAIT")); err == nil {
		return d
	}
	return 30 * time.Second
}()

// clockNow is the time due work is dated against. SDLC_NOW, a test's, pins
// it (RFC 3339), so a test and the sdlc it runs read one clock.
func clockNow() time.Time {
	if t, err := time.Parse(time.RFC3339, os.Getenv("SDLC_NOW")); err == nil {
		return t.Local()
	}
	return time.Now()
}

// betSoon is how near a bet's date must be for its reading to be due.
const betSoon = 48 * time.Hour

// stalledAfter is how long a started bead may go with no commit on its
// branch, and no PR or live claim, before it is stalled.
const stalledAfter = 48 * time.Hour

// owed is one line of sdlc status --due: a bet due or a stalled bead, the
// time it is dated by, whether it counts as past due, and its bead, which
// the report's step reads (dueStep).
type owed struct {
	at   time.Time
	line string
	past bool
	b    bead
	// worked says at is a commit on the bead's branch, not its update
	worked bool
	// merged is the PR that closed the bead's work, which is owed a close
	merged *pr
}

// dueStatus prints what open work is owed in every repo health walks,
// oldest first, then each repo not read; with count, only the number past
// due. It reads bd's fields, never a bead's words (R24), and changes nothing.
func dueStatus(ctx context.Context, out io.Writer, count bool) error {
	all, notes := dueIn(ctx, filepath.Join(os.Getenv("HOME"), "Projects"), clockNow())
	if count {
		err := write(out, strconv.Itoa(pastDue(all))+"\n")
		// a repo not read is said on stderr, so the number is not taken for whole
		for _, n := range notes {
			fmt.Fprintln(os.Stderr, n)
		}
		return err
	}
	var lines []string
	for i := range all {
		lines = append(lines, all[i].line)
	}
	lines = append(lines, notes...)
	if len(lines) == 0 {
		lines = []string{"Nothing is due."}
	}
	return write(out, strings.Join(lines, "\n")+"\n")
}

// dueIn is what open work is owed in every repo under root/*/* that has
// beads, oldest first, and a line for each repo not read.
func dueIn(ctx context.Context, root string, now time.Time) ([]owed, []string) {
	repos := beadRepos(root)
	found, notes := make([][]owed, len(repos)), make([]string, len(repos))
	var wg sync.WaitGroup
	for i, dir := range repos {
		wg.Go(func() { found[i], notes[i] = owedIn(ctx, dir, now) })
	}
	wg.Wait()
	all := slices.Concat(found...)
	slices.SortStableFunc(all, func(a, b owed) int { return a.at.Compare(b.at) })
	return all, slices.DeleteFunc(notes, func(s string) bool { return s == "" })
}

// dueHookWait is how long a session start waits for what is due.
const dueHookWait = 5 * time.Second

// maxDue is how many due lines a session's context lists.
const maxDue = 8

// dueContext is, for a session started in dir, what sdlc status --due
// finds in dk's own repos and in the session's client's, never another
// client's, oldest first (R98). Each repo is read on its own: one that
// fails, or has not answered by dueHookWait, adds nothing, and the rest
// still count, so a session starts on time with what could be read.
func dueContext(ctx context.Context, dir, vault string) <-chan []owed {
	ch := make(chan []owed, 1)
	go func() {
		root := filepath.Join(os.Getenv("HOME"), "Projects")
		client := sessionClient(dir, vault, root)
		repos := slices.DeleteFunc(beadRepos(root), func(repo string) bool { return !shown(repo, client) })
		ch <- dueRead(ctx, dueHookWait, repos, func(ctx context.Context, repo string) []owed {
			found, note := owedIn(ctx, repo, clockNow())
			if note != "" {
				return nil // a repo read in part is not read
			}
			return found
		})
	}()
	return ch
}

// dueRead is what read finds in each of repos by wait, oldest first; a
// repo still being read at wait adds nothing.
func dueRead(ctx context.Context, wait time.Duration, repos []string, read func(context.Context, string) []owed) []owed {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	done := make(chan []owed, len(repos))
	for _, repo := range repos {
		go func() { done <- read(ctx, repo) }()
	}
	var all []owed
wait:
	for range repos {
		select {
		case found := <-done:
			all = append(all, found...)
		case <-ctx.Done():
			break wait
		}
	}
	slices.SortStableFunc(all, func(a, b owed) int { return a.at.Compare(b.at) })
	return all
}

// shown says whether a session of client may see repo's due work: repo is
// dk's own or client's, by the folder it sits in, ~/Projects/<client>/,
// and, when repo is itself a link, by the folder of the repo it links to.
func shown(repo, client string) bool {
	paths := []string{repo}
	if fi, err := os.Lstat(repo); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		target, err := filepath.EvalSymlinks(repo)
		if err != nil {
			return false
		}
		paths = append(paths, target)
	}
	for _, p := range paths {
		if c := filepath.Base(filepath.Dir(p)); c != "dk" && c != client {
			return false
		}
	}
	return true
}

// sessionClient is the client whose folder dir is in: <client> of
// ~/Projects/<client>/ or of the vault's projects/<client>/, else "".
// ~/Projects/dk/ is dk's own.
func sessionClient(dir, vault, root string) string {
	for _, base := range []string{filepath.Join(vault, "projects"), root} {
		if rel, err := filepath.Rel(base, dir); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			return strings.Split(filepath.ToSlash(rel), "/")[0]
		}
	}
	return ""
}

// dueSection is the lines of all but those of beads in gone, under one
// heading, at most maxDue, then how many more; "" when none is left.
func dueSection(all []owed, gone ...string) string {
	all = slices.DeleteFunc(slices.Clone(all), func(o owed) bool {
		return slices.ContainsFunc(gone, func(id string) bool { return strings.HasPrefix(o.line, id+" · ") })
	})
	if len(all) == 0 {
		return ""
	}
	shown := all[:min(len(all), maxDue)]
	var b strings.Builder
	fmt.Fprintf(&b, "\nOpen work due (%d of %d; sdlc status --due):\n", len(shown), len(all))
	for i := range shown {
		b.WriteString(shown[i].line + "\n")
	}
	if n := len(all) - len(shown); n > 0 {
		fmt.Fprintf(&b, "%d more: sdlc status --due\n", n)
	}
	return b.String()
}

// beadRepos is each repo under root/*/* that has beads.
func beadRepos(root string) []string {
	repos, _ := Health{Root: root}.repos()
	return slices.DeleteFunc(repos, func(dir string) bool {
		fi, err := os.Stat(filepath.Join(dir, ".beads"))
		return err != nil || !fi.IsDir()
	})
}

// pastDue is how many of all are past due.
func pastDue(all []owed) int {
	n := 0
	for i := range all {
		if all[i].past {
			n++
		}
	}
	return n
}

// owedIn is the bets due and the stalled beads of the repo at dir, or a
// line saying what of it could not be read.
func owedIn(ctx context.Context, dir string, now time.Time) ([]owed, string) {
	name := filepath.Base(dir)
	bdCtx, cancel := context.WithTimeout(ctx, dueWait)
	// open beads only: owedOf skips closed ones, and a repo's closed history
	// (mnemd's is 3.6 MB) takes seconds more to list
	bs, err := repoBeads(bdCtx, dir, false)
	cancel()
	if err != nil {
		if errors.Is(bdCtx.Err(), context.DeadlineExceeded) {
			return nil, fmt.Sprintf("%s · not read: bd did not answer in %d s", name, int(dueWait.Seconds()))
		}
		why := err.Error()
		if _, after, ok := strings.Cut(why, "Error: "); ok {
			why = after // bd's own words, not the command line
		}
		return nil, name + " · not read: bd: " + firstLine(why, 100)
	}
	found, quiet := owedOf(ctx, dir, bs, now)
	if len(quiet) == 0 {
		return found, ""
	}
	var open []pr
	if remotes, _ := commandIn(ctx, dir, "git", "remote"); remotes == "" {
		return append(found, quiet...), "" // no GitHub repo, so no PR
	}
	ghCtx, cancel := context.WithTimeout(ctx, sourceWait)
	defer cancel()
	raw, err := commandIn(ghCtx, dir, "gh", "pr", "list", "--state", "open", "--limit", "1000", "--json", "number,title,headRefName,body")
	if err == nil {
		err = decode(raw, &open)
	}
	if err != nil {
		return found, name + " · stalled beads not read: GitHub did not answer"
	}
	// a bead of this repo can ship from another, by a Closes line (sdlc-qzd0)
	elsewhere, err := searchElsewhereIn(ghCtx, dir, "is:open")
	if err != nil {
		return found, name + " · stalled beads not read: GitHub did not answer"
	}
	var left []owed
	for i := range quiet {
		if o := quiet[i]; prFor(open, o.b.ID) == nil && prFor(elsewhere, o.b.ID) == nil {
			left = append(left, o)
		}
	}
	if err := markMerged(ctx, dir, left); err != nil {
		return found, name + " · stalled beads not read: GitHub did not answer"
	}
	return append(found, left...), ""
}

// markMerged marks each stalled bead of quiet whose work merged as owed a
// close, not a resumption (sdlc-e2rp): status --due, the banner's step and
// the sweep's pick all read it.
func markMerged(ctx context.Context, dir string, quiet []owed) error {
	merged, err := mergedFor(ctx, dir, quiet)
	if err != nil {
		return err
	}
	for i := range quiet {
		o := &quiet[i]
		// work on its branch after the merge is not done, so it stays stalled
		if p := lastMerged(merged, o.b.ID); p != nil && (!o.worked || !o.at.After(p.MergedAt)) {
			o.at, o.merged = p.MergedAt, p
			o.line = o.b.ID + " · work merged in " + p.name() + " on " + p.MergedAt.Local().Format("01-02") + ", bead still open: close it or say what is left · " + o.b.Title
		}
	}
	return nil
}

// lastMerged is the PR of merged that closes bead id and merged last, as
// prFor tells, or nil; GitHub's search lists by match, not by date.
func lastMerged(merged []pr, id string) *pr {
	var last *pr
	for i := range merged {
		if p := prFor(merged[i:i+1], id); p != nil && (last == nil || p.MergedAt.After(last.MergedAt)) {
			last = p
		}
	}
	return last
}

// mergedBatch is how many beads one search of merged PRs asks for: GitHub
// takes at most five ORs in a query.
const mergedBatch = 6

// mergedFor is the merged PRs, in any repo of the owner of the repo at dir,
// whose title or body names a bead of quiet (GitHub's search does not read
// a branch); prFor picks which one closes which. Each search has its own
// sourceWait, so the reads before it do not use up its time.
func mergedFor(ctx context.Context, dir string, quiet []owed) ([]pr, error) {
	var all []pr
	for batch := range slices.Chunk(quiet, mergedBatch) {
		gh, cancel := context.WithTimeout(ctx, sourceWait)
		ids := make([]string, len(batch))
		for i := range batch {
			ids[i] = `"` + batch[i].b.ID + `"`
		}
		prs, err := searchPRsIn[pr](gh, dir, "user:{owner} is:pr is:merged "+strings.Join(ids, " OR "), "number title body url headRefName mergedAt")
		cancel()
		if err != nil {
			return nil, err
		}
		all = append(all, prs...)
	}
	return all, nil
}

// owedOf is, of the repo at dir with beads bs, the bets due and the beads
// stalled but for an open PR, which the caller reads.
func owedOf(ctx context.Context, dir string, bs []bead, now time.Time) (found, quiet []owed) {
	branches, mains := branchRefs(ctx, dir)
	for i := range bs {
		b := &bs[i]
		if b.Status == statusClosed {
			continue
		}
		if slices.Contains(b.Labels, "bet") {
			if o, ok := betDue(*b, now); ok {
				found = append(found, o)
			}
			continue
		}
		// an epic is started as a whole; its beads, not it, stall; one that
		// waits for a clause its merged PR left unticked says why (waitsFor)
		if b.Status != statusInProgress || waitsFor(*b) != "" || b.Type == typeEpic || deferred(*b, now) || claimLive(*b, now) {
			continue
		}
		last, _ := time.Parse(time.RFC3339, b.UpdatedAt)
		where, worked := "no branch", false
		for _, br := range branches {
			if !strings.HasPrefix(br, b.ID+"-") {
				continue
			}
			if at, ok := workAt(ctx, dir, br, mains); ok && (where == "no branch" || at.After(last)) {
				where, last, worked = "branch "+br, at, true
			}
		}
		if last.IsZero() || now.Sub(last) < stalledAfter {
			continue
		}
		quiet = append(quiet, owed{last, b.ID + " · stalled since " + last.Local().Format("01-02") + " · " + where + ", no PR · " + b.Title, true, *b, worked, nil})
	}
	return found, quiet
}

// dueOf is the bets due and, when prsRead, the stalled beads of the repo
// at the working dir with beads all, oldest first: a stalled bead is one
// with no PR, so its PRs, merged ones too, must have been read.
func dueOf(ctx context.Context, all []bead, prsRead bool) []owed {
	due, _ := dueWithWhy(ctx, all, prsRead)
	return due
}

// dueWithWhy is dueOf, with why the stalled beads were left out when their
// merged PRs were not read.
func dueWithWhy(ctx context.Context, all []bead, prsRead bool) (found []owed, err error) {
	found, quiet := owedOf(ctx, ".", all, time.Now())
	if prsRead && len(quiet) > 0 {
		err = markMerged(ctx, ".", quiet)
	}
	if prsRead && err == nil {
		found = append(found, quiet...)
	}
	slices.SortStableFunc(found, func(a, b owed) int { return a.at.Compare(b.at) })
	return found, err
}

// deferred says whether b waits on a defer date still to come.
func deferred(b bead, now time.Time) bool {
	at, err := time.Parse(time.RFC3339, b.DeferUntil)
	return b.DeferUntil != "" && (err != nil || at.After(now))
}

// claimLive says whether b's claim still holds: a sweep's while the sweep
// runs, anyone's while its bd lease, which a live builder renews, has not
// run out. A session's claim outlives the session in the assignee alone.
func claimLive(b bead, now time.Time) bool {
	if b.Assignee == "" {
		return false
	}
	if strings.HasPrefix(b.Assignee, "sweep-") && !sweepGone(b.Assignee) {
		return true
	}
	lease, err := time.Parse(time.RFC3339, b.LeaseUntil)
	return err == nil && lease.After(now)
}

// betDue is bet bead b's line when its date has passed or comes within
// betSoon: the command that reads it, its baseline and what is expected. A
// bet with no date it can read is listed as incomplete, dated by its update,
// so it does not drop from the list unseen.
func betDue(b bead, now time.Time) (owed, bool) {
	at, err := time.Parse(time.RFC3339, b.DeferUntil)
	if err != nil {
		updated, _ := time.Parse(time.RFC3339, b.UpdatedAt)
		return owed{at: updated, line: b.ID + " · bet incomplete: no date", b: b}, true
	}
	if at.Sub(now) > betSoon {
		return owed{}, false
	}
	line := b.ID + " · bet due " + at.Local().Format("01-02") + " · "
	replay, _ := b.Metadata["replay"].(string)
	if replay == "" {
		line += "bet incomplete: no replay command"
	} else {
		line += fmt.Sprintf("run `%s` · baseline %v, expected %v", replay, b.Metadata["baseline"], b.Metadata["expected"])
	}
	return owed{at: at, line: line, past: at.Before(now), b: b}, true
}

// branchRefs is the local branches of the repo at dir, but main, and the
// main refs it has, local and origin's.
func branchRefs(ctx context.Context, dir string) (branches, mains []string) {
	raw, _ := commandIn(ctx, dir, "git", "for-each-ref", "--format=%(refname)", "refs/heads", "refs/remotes/origin")
	for l := range strings.Lines(raw) {
		ref := strings.TrimSpace(l)
		switch ref {
		case "refs/heads/main", "refs/heads/master", "refs/remotes/origin/main", "refs/remotes/origin/master":
			mains = append(mains, ref)
		default:
			if br, ok := strings.CutPrefix(ref, "refs/heads/"); ok {
				branches = append(branches, br)
			}
		}
	}
	return branches, mains
}

// workAt is when the last commit on branch br that main does not hold was
// made; false when main holds all of it, as a branch just made from an
// older main does, since main's date would read a bead just started as
// stalled.
func workAt(ctx context.Context, dir, br string, mains []string) (time.Time, bool) {
	args := append([]string{"log", "-1", "--format=%ct", "refs/heads/" + br, "--not"}, mains...)
	raw, err := commandIn(ctx, dir, "git", args...)
	s, perr := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || perr != nil {
		return time.Time{}, false
	}
	return time.Unix(s, 0), true
}
