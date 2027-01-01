package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Status says where a bead stands, in plain words, and changes nothing
// (R47): an epic's beads, or any other bead's own state and its children's,
// then its work not on GitHub and what its runs cost.
// With no id it says where the repo stands (repoStatus). It reads open PRs
// itself, not with openPRs, whose rating posts a status.
type Status struct {
	ID      string `arg:"" optional:"" help:"Any bead's id, an epic's or not; with none, the repo: the running sweep's bead and step, its pid and output file, the beads the next sweep builds, those it skips or that are held, each with why, and the open PRs."`
	Verbose bool   `short:"v" help:"With no id, the last health run's every line, with its ids and measure names, after the plain health note."`
	Due     bool   `help:"Only what open work is owed, across every repo under ~/Projects/*/*, oldest first: each bet whose reading is due within 2 days, and each stalled bead."`
	Count   bool   `help:"With --due, one number: the bets past their date and the stalled beads."`
	Sweep   bool   `help:"Only the repo's running sweep, from its status file: a header, then what is held or failed, what is building and for how long, what waits and the last three done; sweep: none running when none runs."`
}

// facts is what Status reads once, for every bead's state.
type facts struct {
	ready, dkChild map[string]bool
	byID           map[string]bead
	blocked        map[string][]string
	open, merged   []pr
	gates          map[int]string      // each open PR's gateReason, by number
	refs           string              // the local branches, one a line; a bead's is <id>-…
	mergedUnread   string              // why merged was not read, "" when it was
	alone          map[string]beadRead // each closed bead's own read (readPRs)
	refsLate       string              // why refs was not read, "" when it was
	notes          map[string]string   // each open bead's last stop note, "" for none
	notesLate      string              // why a bead has no entry in notes, "" when all were read
}

// beadRead is a closed bead's PR, nil for none, and why it could not be read.
type beadRead struct {
	pr     *pr
	unread string
}

// inTime runs read, whose program is name, until ctx's deadline, the one all
// of status's reads share: bd list waits without end while another bd holds
// the store's lock (sdlc-hs9g). late says a read was given up on, "not read:
// <why>"; any other failure is err.
func inTime(ctx context.Context, name string, read func(context.Context) error) (late string, err error) {
	if err = read(ctx); err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "not read: " + name + ": " + why(ctx, err), nil
	}
	return "", err
}

// statusReads is what both forms of Status read of bd and GitHub, side by
// side, each with why it was given up on, "" when it answered. Only the
// repo's form has gates and proposals.
type statusReads struct {
	bs                           beads
	open                         []pr
	allLate, readyLate, openLate string
	gates                        map[int]string
	proposals                    []string
	elsewhere                    []pr                 // open PRs in other repos, only for the repo's form
	unclosed                     map[string]bool      // the open beads a merged PR closes (mergedOpen), only for the repo's form
	elsewhereLate, mergedLate    string               // why they were not read
	due                          []owed               // the bets due and stalled beads (dueWithWhy), only for the repo's form
	dueLate                      string               // why the stalled ones were not read
	held                         map[string]string    // each held bead's recorded reason (heldReasons)
	heldSince                    map[string]time.Time // when each held bead's reason was written (heldReasons)
	heldLate                     string
}

// lateLines is a line for each of lates that is not "", after what.
func lateLines(what string, lates ...string) string {
	var lines strings.Builder
	for _, l := range lates {
		if l != "" {
			lines.WriteString(what + ": " + l + "\n")
		}
	}
	return lines.String()
}

// readStatus reads them for the bead id, or for the repo when it is "". What needs
// one read's answer follows it at once, so another that hangs costs it no time.
func readStatus(ctx context.Context, id string) (r statusReads, err error) {
	var wg sync.WaitGroup
	var allErr, readyErr, openErr error
	allRead := make(chan struct{})
	wg.Go(func() {
		defer close(allRead)
		r.allLate, allErr = inTime(ctx, "bd list", func(ctx context.Context) (err error) {
			r.bs.all, err = allBeads(ctx)
			return err
		})
	})
	if id == "" {
		wg.Go(func() {
			if <-allRead; allErr == nil && r.allLate == "" { // else a proposal a bead cites would read as new
				r.proposals = proposals(ctx, r.bs.all)
			}
		})
		wg.Go(func() {
			<-allRead
			r.held, r.heldSince, r.heldLate = heldReasons(ctx, r.bs.all)
		})
		wg.Go(func() {
			<-allRead
			var err error
			if r.due, err = dueWithWhy(ctx, r.bs.all, true); err != nil { // one in an open PR is passed over later (picks)
				r.dueLate = "not read: " + why(ctx, err)
			}
		})
		// the sweep passes over a bead in a PR elsewhere or in a merged one
		wg.Go(func() {
			var err error
			if r.elsewhere, err = elsewherePRs(ctx, shownWait); err != nil {
				r.elsewhereLate = err.Error()
			}
		})
		wg.Go(func() {
			var merged []pr
			merged, r.mergedLate = mergedPRs(ctx, shownWait)
			<-allRead
			var unread string
			if r.unclosed, unread = mergedOpen(ctx, merged, r.bs.all); unread != "" {
				r.mergedLate = unread
			}
		})
	}
	wg.Go(func() {
		r.readyLate, readyErr = inTime(ctx, "bd ready", func(ctx context.Context) error {
			return bdJSON(ctx, &r.bs.ready, "ready", "--limit", "0")
		})
	})
	wg.Go(func() {
		r.openLate, openErr = inTime(ctx, "gh pr list", func(ctx context.Context) error {
			return ghJSON(ctx, &r.open, "pr", "list", "--state", "open", "--limit", "1000", "--json", "number,isDraft,title,headRefName,body,headRefOid,statusCheckRollup")
		})
		if id == "" {
			r.gates = gateReasons(ctx, r.open)
		}
	})
	wg.Wait()
	return r, errors.Join(allErr, readyErr, openErr)
}

func (s Status) run(ctx context.Context, out io.Writer) error {
	if s.Due || s.Count {
		return dueStatus(ctx, out, s.Count)
	}
	if s.Sweep {
		return write(out, strings.Join(sweepBoard(ctx), "\n")+"\n")
	}
	// the sweep's line comes from files and the process table, so it prints
	// before bd or GitHub is asked
	common, sweep := sweepLine(ctx)
	if s.ID == "" || sweep != noSweep {
		if err := write(out, sweep+"\n"); err != nil {
			return err
		}
	}
	wait := 4 * sourceWait
	if s.ID != "" {
		wait = 10 * sourceWait // its merged PRs take up to shownWait, then each closed bead's PR about 2s, 16 at once
	}
	ctx, cancel := within(ctx, wait)
	defer cancel()
	if s.ID == "" {
		return repoStatus(ctx, common, out, s.Verbose)
	}
	return s.bead(ctx, out)
}

// bead says where the bead s.ID stands: an epic by a count of its beads
// landed and a line for each, any other by its own line, then its children's.
func (s Status) bead(ctx context.Context, out io.Writer) error {
	f := facts{ready: map[string]bool{}, blocked: map[string][]string{}, alone: map[string]beadRead{}, notes: map[string]string{}}
	var blocked []struct {
		ID string   `json:"id"`
		By []string `json:"blocked_by"`
	}
	var blockedLate string
	var blockedErr error
	var wg sync.WaitGroup
	wg.Go(func() {
		blockedLate, blockedErr = inTime(ctx, "bd blocked", func(ctx context.Context) error { return bdJSON(ctx, &blocked, "blocked") })
	})
	wg.Go(func() { f.merged, f.mergedUnread = mergedPRs(ctx, shownWait) }) // a bead it misses is read alone (readPRs)
	r, err := readStatus(ctx, s.ID)
	wg.Wait()
	// each of these settles a bead's state, so without one no bead's is said
	late := lateLines(s.ID, r.allLate, r.readyLate, blockedLate, r.openLate)
	if err := errors.Join(err, blockedErr); err != nil || late != "" {
		return errors.Join(write(out, late), err)
	}
	bs := r.bs
	in := inScope(bs.all, s.ID)
	if len(in) == 0 {
		late, err := inTime(ctx, "bd show", func(ctx context.Context) error { return bdJSON(ctx, &[]bead{}, "show", s.ID) })
		return errors.Join(write(out, lateLines(s.ID, late)), err)
	}
	f.byID, f.open, f.dkChild = indexBeads(bs.all), r.open, dkChildren(bs.all)
	for _, b := range blocked {
		f.blocked[b.ID] = b.By
	}
	for i := range bs.ready {
		f.ready[bs.ready[i].ID] = true
	}
	e := f.byID[s.ID]
	isEpic := e.Type == typeEpic
	if !isEpic {
		in = withChildren(bs.all, s.ID)
	}
	var mine []bead // an epic's beads but dk's answered questions; any other bead and all beneath it
	for i := range bs.all {
		b := bs.all[i]
		if in[b.ID] && (!isEpic || b.ID != s.ID && (!needsDK(b) || b.Status != statusClosed)) {
			mine = append(mine, b)
		}
	}
	slices.SortStableFunc(mine, func(a, b bead) int { return strings.Compare(a.CreatedAt, b.CreatedAt) })
	// side by side, so one that hangs costs the others no time
	var stranded []string
	wg.Go(func() {
		f.refsLate, _ = inTime(ctx, "git for-each-ref", func(ctx context.Context) error {
			f.refs, _ = command(ctx, "git", "for-each-ref", "--format=%(refname:lstrip=2)", "refs/heads")
			return ctx.Err()
		})
	})
	wg.Go(func() {
		late, _ := inTime(ctx, "git", func(ctx context.Context) error {
			stranded = notPushed(ctx, mine, f.merged)
			return ctx.Err()
		})
		if late != "" {
			stranded = append(stranded, "work not on GitHub: "+late)
		}
	})
	f.readPRs(ctx, &wg, mine)
	wg.Go(func() {
		f.notesLate, _ = inTime(ctx, "bd comments", func(ctx context.Context) error { return f.readNotes(ctx, mine) })
	})
	wg.Go(func() { f.gates = gateReasons(ctx, f.open) })
	wg.Wait()
	head, lines, landed := "", []string{}, 0
	if f.refsLate != "" {
		lines = append(lines, "branches: "+f.refsLate)
	}
	if f.mergedUnread != "" {
		lines = append(lines, "not read: "+f.mergedUnread)
	}
	for i := range mine {
		b := &mine[i]
		st := f.state(*b)
		if strings.HasPrefix(st, "landed") {
			landed++
		}
		line := b.ID + " " + b.Title + ": " + st
		if b.ID == s.ID {
			head = line
			continue
		}
		lines = append(lines, line)
	}
	lines = append(lines, stranded...)
	n, cost := runsOf(in, s.ID)
	if isEpic {
		head = fmt.Sprintf("%s %s: %d of %d landed, %d runs, $%.2f so far", e.ID, e.Title, landed, len(mine), n, cost)
	} else {
		lines = append(lines, fmt.Sprintf("%s, $%.2f so far", plural(n, "run"), cost))
	}
	if w := wordsWait(s.ID, bs.all); w != "" {
		lines = append([]string{w}, lines...)
	}
	return write(out, strings.Join(append([]string{head}, lines...), "\n")+"\n")
}

// withChildren is id and every bead beneath it, at any depth.
func withChildren(all []bead, id string) map[string]bool {
	in := map[string]bool{id: true}
	for grew := true; grew; {
		grew = false
		for i := range all {
			if b := &all[i]; in[b.Parent] && !in[b.ID] {
				in[b.ID], grew = true, true
			}
		}
	}
	return in
}

// dropped is a close reason that says the work was not done: won't do, a
// duplicate, superseded, abandoned, split into other beads (sweep.go), a
// question whose hold ended (health.go), or sdlc health's own close
// ("sdlc health:", "sdlc health closed …", "sdlc health could not …").
var dropped = regexp.MustCompile(`(?i)^(won'?t\b|wontfix\b|duplicate\b|superseded\b|abandoned\b|dropped:|not (built|done|needed)\b|split into\b|hold ended:|sdlc health(:| closed\b| could not\b))`)

// state is where b stands, the first that holds: landed (by a merged PR,
// else, with none, by the result its close reason posts; bd's bare "Closed"
// posts none, and a dropped reason reads as closed, not built), in review, waiting on dk, building, held, stopped, ready,
// blocked, deferred to a date; else unknown, with what is missing. A claim held by a sweep that has ended is free.
func (f *facts) state(b bead) string {
	if b.Status == statusClosed {
		p, unread := prFor(f.merged, b.ID), ""
		if p == nil {
			p, unread = f.alone[b.ID].pr, f.alone[b.ID].unread
		}
		if p != nil && (p.State == "" || p.State == prMerged) {
			return "landed as " + p.ref()
		}
		r := strings.TrimSpace(b.CloseReason)
		if p == nil && dropped.MatchString(r) {
			return "closed, not built: " + r
		}
		if unread != "" {
			return "closed, " + unread // "its PR on GitHub not read: …"
		}
		if p == nil && r != "" && r != "Closed" {
			return "landed with no PR: " + r // its result posted, as bead text or a reading
		}
		return "unknown: closed, but no merged PR names it"
	}
	if p := prFor(f.open, b.ID); p != nil {
		return "in review as " + p.ref() + f.gates[p.Number]
	}
	if needsDK(b) || f.dkChild[b.ID] {
		return "waiting on dk"
	}
	if (state{}).heldElsewhere(b) { // a live claim, as the banner reads it
		return "building"
	}
	if by := holdOf(f.byID, b); by != "" {
		return holdWhy(b, by)
	}
	if waitsFor(b) != "" {
		return parkedWhy(f.byID, b)
	}
	last, read := f.notes[b.ID]
	if !read {
		return cmp.Or(f.notesLate, "building") // skipped by readNotes: its claim ended since
	}
	if last != "" && stopOf(last) != usageLimit { // that limit is the account's, not the bead's
		why, _, _ := strings.Cut(last, ":")
		return why
	}
	switch {
	case f.ready[b.ID]:
		return "ready"
	case len(f.blocked[b.ID]) > 0:
		return "blocked by " + strings.Join(f.blocked[b.ID], ", ")
	case b.Status == statusInProgress && (b.Assignee != "" || strings.Contains("\n"+f.refs, "\n"+b.ID+"-")):
		return "ready"
	case b.Status == statusInProgress && f.refsLate != "":
		return "in progress, its branch " + f.refsLate
	case b.Status == statusInProgress:
		return "unknown: in progress, but no claim, branch or worktree"
	case b.DeferUntil != "":
		return "deferred until " + deferDate(b.DeferUntil)
	}
	return "unknown: " + b.Status + ", but neither ready nor blocked"
}

// readPRs reads the PR of each closed bead of bs that no merged PR read so
// far names into f.alone, 16 at once, on wg, which the caller waits for.
func (f *facts) readPRs(ctx context.Context, wg *sync.WaitGroup, bs []bead) {
	var mu sync.Mutex
	slots := make(chan struct{}, 16)
	for i := range bs {
		b := bs[i]
		if b.Status != statusClosed || prFor(f.merged, b.ID) != nil {
			continue
		}
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			p, unread := beadPR(ctx, b, time.Time{})
			if p == nil && unread == "" {
				unread = f.mergedUnread // its PR may be in another repo, which only that read sees
			}
			mu.Lock()
			defer mu.Unlock()
			f.alone[b.ID] = beadRead{p, unread}
		})
	}
}

// readNotes reads the last stop note of each open bead of bs whose state may
// turn on it, one at a time, as bd's calls wait on each other.
func (f *facts) readNotes(ctx context.Context, bs []bead) error {
	for i := range bs {
		if b := bs[i]; b.Status != statusClosed && prFor(f.open, b.ID) == nil && !needsDK(b) && !f.dkChild[b.ID] && !(state{}).heldElsewhere(b) && holdOf(f.byID, b) == "" {
			last, _ := stopNotes(ctx, b.ID)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			f.notes[b.ID] = last
		}
	}
	return nil
}

// deferDate is a bead's defer_until as the local day bd shows, else its
// first ten characters.
func deferDate(until string) string {
	if t, err := time.Parse(time.RFC3339, until); err == nil {
		return t.Local().Format(time.DateOnly)
	}
	return until[:min(len(until), 10)]
}

// notPushed is a line for each worktree, the main checkout too, on a branch
// of one of bs that holds work not on GitHub (notOnGitHub).
func notPushed(ctx context.Context, bs []bead, merged []pr) []string {
	list, _ := command(ctx, "git", "worktree", "list", "--porcelain")
	var out []string
	for _, wt := range worktrees(list) {
		if !slices.ContainsFunc(bs, func(b bead) bool { return strings.HasPrefix(wt.branch, b.ID+"-") }) {
			continue
		}
		if commits, changed, err := notOnGitHub(ctx, wt.path, wt.branch, merged); err == nil && commits+changed > 0 {
			var held []string
			if commits > 0 {
				held = append(held, plural(commits, "commit"))
			}
			if changed > 0 {
				held = append(held, plural(changed, "uncommitted file"))
			}
			out = append(out, "not on GitHub: "+wt.branch+": "+strings.Join(held, ", "))
		}
	}
	return out
}

// plural is n and thing, with an s unless n is 1.
func plural(n int, thing string) string {
	if n == 1 {
		return "1 " + thing
	}
	return fmt.Sprintf("%d %ss", n, thing)
}

// dkChildren marks each bead with an open needs-dk bead under it.
func dkChildren(all []bead) map[string]bool {
	dkChild := map[string]bool{}
	for i := range all {
		if needsDK(all[i]) && all[i].Status != statusClosed {
			dkChild[all[i].Parent] = true
		}
	}
	return dkChild
}

// repoStatus says where the repo whose common dir is common stands, after
// its sweep's line, changing nothing: each bead the next sweep would build
// and each ready one it would skip, with why (workLines); then each bead or
// epic labelled hold, with its reason or the question that holds it; then each
// epic held for dk's review of its words; then each open PR; then each
// proposal for Bruce. A read of bd or GitHub given up on is a line that
// says so in place of what it would have told.
func repoStatus(ctx context.Context, common string, out io.Writer, verbose bool) error {
	r, err := readStatus(ctx, "")
	if err != nil {
		return errors.Join(write(out, lateLines("status", r.allLate, r.readyLate, r.openLate)), err)
	}
	bs, open := r.bs, r.open
	var lines []string
	if r.allLate != "" {
		lines, r.bs.ready = append(lines, "beads: "+r.allLate), nil // a ready bead's hold or question is not known
	}
	if r.readyLate != "" {
		lines = append(lines, toBuild+r.readyLate)
	}
	work := workLines(r)
	if r.allLate == "" && r.readyLate == "" && r.dueLate == "" && !slices.ContainsFunc(work, func(l string) bool { return strings.HasPrefix(l, toBuild) }) {
		if l := idleLine(bs.all, r.heldSince, time.Now()); l != "" {
			lines = append(lines, l)
		}
	}
	lines = append(lines, work...)
	if r.dueLate != "" {
		lines = append(lines, "stalled beads, which the sweep builds first: "+r.dueLate)
	}
	lines = append(lines, heldLines(bs.all, r.held, r.heldLate)...)
	for i := range bs.all {
		if e := bs.all[i]; e.Type == typeEpic && e.Status != statusClosed {
			if w := wordsWait(e.ID, bs.all); w != "" {
				lines = append(lines, w)
			}
		}
	}
	lines = append(lines, uncheckedCuts(bs.all)...)
	for i := range open {
		lines = append(lines, "open PR: "+open[i].ref()+" "+open[i].Title+r.gates[open[i].Number])
	}
	if r.openLate != "" {
		lines = append(lines, "open PRs: "+r.openLate+", so a bead to build may have one")
	}
	if r.elsewhereLate != "" {
		lines = append(lines, r.elsewhereLate+", so a bead to build may have one")
	}
	if r.mergedLate != "" {
		lines = append(lines, r.mergedLate)
	}
	lines = append(lines, r.proposals...)
	if common != "" {
		repo := filepath.Dir(common)
		plain := plainHealth(repo, time.Now())
		if plain != "" {
			lines = append(lines, "health: "+plain)
		}
		if h := healthLine(repo); h != "" && (plain == "" || verbose) {
			lines = append(lines, h)
		}
	}
	if len(lines) == 0 {
		return nil
	}
	return write(out, strings.Join(lines, "\n")+"\n")
}

// toBuild starts each line that says what the next sweep would build.
const toBuild = "to build: "

// idleLine says, where there is no bead to build, how many beads are held
// (heldBeads) or deferred, each once, and for how long the oldest has stood,
// in whole days; "" when there are none. A hold's age is since, its reason's
// date; a deferral's is its last update, which a later edit moves forward, so
// the age is "at least". With no age known, or under a day, it gives none.
func idleLine(all []bead, since map[string]time.Time, now time.Time) string {
	stood := map[string]time.Time{} // zero where no date is known
	held := heldBeads(all)
	for i := range held {
		stood[held[i].ID] = since[held[i].ID]
	}
	for i := range all {
		b := &all[i]
		if b.Status != statusDeferred {
			continue
		}
		at, err := time.Parse(time.RFC3339, b.UpdatedAt)
		if was := stood[b.ID]; err != nil || !was.IsZero() && was.Before(at) {
			at = was
		}
		stood[b.ID] = at
	}
	if len(stood) == 0 {
		return ""
	}
	days := 0
	for _, at := range stood {
		if !at.IsZero() {
			days = max(days, int(now.Sub(at)/(24*time.Hour)))
		}
	}
	line := toBuild + "none; " + plural(len(stood), "bead") + " held or deferred"
	if days > 0 {
		line += ", the oldest for at least " + plural(days, "day")
	}
	return line
}

// workLines is a line for each bead the next sweep would build, as the sweep
// itself picks (picks), then one for each other ready bead with why it would
// be skipped. A bead an open hold keeps gets none here: heldLines names the
// hold, though not one on a closed epic.
func workLines(r statusReads) []string {
	bs, byID := r.bs, indexBeads(r.bs.all)
	for i := range bs.ready {
		if b, ok := byID[bs.ready[i].ID]; ok {
			bs.ready[i] = b
		}
	}
	// no actor: the next sweep claims as itself, so every live claim is another's
	st := state{}
	if e, ok := bs.epic(); ok {
		st = epicState("", e, bs)
	}
	st.all, st.unclosed, st.due = bs.all, r.unclosed, r.due
	p := newPicks(st, bs.ready, slices.Concat(r.open, r.elsewhere), st.unclosed, bs.all)
	var lines []string
	named := map[string]bool{}
	builds := p.builds()
	for i := range builds {
		if b := &builds[i]; b.Type != typeEpic {
			named[b.ID] = true
			lines = append(lines, toBuild+b.ID+" "+b.Title)
		}
	}
	for i := range bs.ready {
		b := bs.ready[i]
		if b.Type == typeEpic || named[b.ID] || isHeld(byID[holdOf(byID, b)]) {
			continue
		}
		why, _ := p.why(b, false)
		lines = append(lines, "skipped: "+b.ID+" "+b.Title+": "+why)
	}
	return lines
}

// gateReason is what follows p where status names it: the words of its
// sdlc/gate status when that fails, read from GitHub, where writeGate wrote
// them, and else "". It only reads.
func gateReason(ctx context.Context, p pr) string {
	if !slices.ContainsFunc(p.Checks, func(c check) bool { return c.Context == gateStatus && strings.EqualFold(c.State, gateWaits) }) {
		return ""
	}
	var text string
	late, err := inTime(ctx, "gh api", func(ctx context.Context) (err error) {
		text, err = command(ctx, "gh", "api", "repos/{owner}/{repo}/commits/"+p.Head+"/statuses", "--jq", gateWordsJQ)
		return err
	})
	if err != nil {
		late = "not read: " + why(ctx, err)
	}
	if late != "" {
		return "; sdlc/gate fails, its reason " + late
	}
	return "; sdlc/gate fails: " + strings.TrimSpace(text)
}

// gateReasons is gateReason for each of prs, by number, read side by side.
func gateReasons(ctx context.Context, prs []pr) map[int]string {
	out := map[int]string{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for i := range prs {
		p := prs[i]
		wg.Go(func() {
			r := gateReason(ctx, p)
			mu.Lock()
			defer mu.Unlock()
			out[p.Number] = r
		})
	}
	wg.Wait()
	return out
}

// heldBeads is each open bead or epic labelled hold. A bead under an open
// held parent is left out, though bd create --parent copies hold onto it:
// its parent's line stands for it, or it is the question (sdlc-6ioa).
func heldBeads(all []bead) []bead {
	var out []bead
	for i := range all {
		b := all[i]
		if isHeld(b) && !slices.ContainsFunc(all, func(p bead) bool { return p.ID == b.Parent && isHeld(p) }) {
			out = append(out, b)
		}
	}
	return out
}

func isHeld(b bead) bool { return b.Status != statusClosed && slices.Contains(b.Labels, hold) }

// heldNote starts the comment that records why a bead is held, as the bruce
// skill writes it: bd label add keeps no reason.
const heldNote = "Held:"

// heldReasons is the reason the newest heldNote comment gives, by id, for
// each bead of all that has one, "" for a bead whose comments give none, and
// since, that comment's date; or why they were not read. It reads
// bd export, about 1s for every comment in a repo, where bd show takes 1s a
// bead; with nothing held it reads nothing.
func heldReasons(ctx context.Context, all []bead) (reasons map[string]string, since map[string]time.Time, late string) {
	if len(heldBeads(all)) == 0 {
		return nil, nil, ""
	}
	out, err := command(ctx, "bd", "export")
	if err != nil {
		return nil, nil, "not read: bd export: " + why(ctx, err)
	}
	reasons, since = map[string]string{}, map[string]time.Time{}
	for line := range strings.Lines(out) {
		var b struct {
			ID       string    `json:"id"`
			Comments []comment `json:"comments"`
		}
		if err := json.Unmarshal([]byte(line), &b); err != nil {
			return nil, nil, "not read: bd export: " + err.Error()
		}
		slices.SortStableFunc(b.Comments, func(x, y comment) int { return strings.Compare(x.CreatedAt, y.CreatedAt) })
		if len(b.Comments) > 0 {
			reasons[b.ID] = "" // a comment may say why in other words (sdlc-lqpy)
		}
		for _, c := range b.Comments {
			if r, ok := strings.CutPrefix(strings.TrimSpace(c.Text), heldNote); ok && strings.TrimSpace(r) != "" {
				reasons[b.ID] = firstLine(r, 120)
				since[b.ID], _ = time.Parse(time.RFC3339, c.CreatedAt) // unparsed, its age is not known
			}
		}
	}
	return reasons, since, ""
}

// heldLines is a line for each of heldBeads: its recorded reason, and the
// open needs-dk bead under it that holds it; with neither, how to lift the
// hold, or for a bead with comments how to read them, unless late says the
// reasons were not read. A parent's line also
// names a question filed under a held child, whose own line it stands for.
func heldLines(all []bead, reasons map[string]string, late string) []string {
	held := heldBeads(all)
	out := make([]string, 0, len(held))
	for i := range held {
		b := &held[i]
		reason, commented := reasons[b.ID]
		line := cmp.Or(reason, "labelled "+hold)
		if q := heldQuestion(all, b.ID, isHeld, map[string]bool{}); q >= 0 {
			if reason != "" {
				line += ";"
			}
			line += " until dk closes " + all[q].ID + " " + all[q].Title
		} else if reason == "" && late != "" {
			line += ", its reason " + late
		} else if reason == "" && commented {
			line += ", and no comment on it gives a " + heldNote + " reason; read why before removing the label: bd comments " + b.ID
		} else if reason == "" {
			line += ", with no open question for dk under it; remove the label: bd label remove " + b.ID + " " + hold
		}
		out = append(out, "held: "+b.ID+" "+b.Title+": "+line)
	}
	return out
}

// heldQuestion is the index of an open needs-dk bead under id, directly or
// under a held child whose line id's stands for, or -1.
func heldQuestion(all []bead, id string, held func(bead) bool, seen map[string]bool) int {
	if seen[id] {
		return -1
	}
	seen[id] = true
	if q := slices.IndexFunc(all, func(q bead) bool {
		return q.Parent == id && needsDK(q) && q.Status != statusClosed
	}); q >= 0 {
		return q
	}
	for i := range all {
		if c := all[i]; c.Parent == id && held(c) {
			if q := heldQuestion(all, c.ID, held, seen); q >= 0 {
				return q
			}
		}
	}
	return -1
}

// cutWord is a recommendation to stop, cut or remove something.
var cutWord = regexp.MustCompile(`(?i)\b(stop|cut|remove|drop|delete|retire|revert|disable|kill|abandon|turn off|sunset|decommission|prune|not worth)`)

// skepticLine is the result of a skeptic's read of a cut's evidence at its
// source, as the bruce and triage skills write it.
var skepticLine = regexp.MustCompile(`(?im)^Skeptic: (stood|fell)\b`)

// uncheckedCuts is a line for each open needs-dk bead whose title, or the
// recommendation in its description, would stop, cut or remove something,
// and which no skeptic let stand: with no Skeptic line no one has tried to
// refute it from its evidence at the source, and a cut that fell is not sent.
func uncheckedCuts(all []bead) []string {
	var out []string
	for i := range all {
		b := all[i]
		if !needsDK(b) || b.Status == statusClosed || slices.Contains(b.Labels, objectionLabel) { // an objection's title holds its check's name, and recommends nothing
			continue
		}
		_, rec, _ := strings.Cut(strings.ToLower(b.Description), "recommend")
		if !cutWord.MatchString(b.Title) && !cutWord.MatchString(rec) {
			continue
		}
		// the latest Skeptic line decides
		switch m := skepticLine.FindAllStringSubmatch(b.Description, -1); {
		case m == nil:
			out = append(out, "unchecked cut: "+b.ID+" "+b.Title+": no Skeptic line, so no skeptic has read its evidence at the source")
		case strings.EqualFold(m[len(m)-1][1], "fell"):
			out = append(out, "unchecked cut: "+b.ID+" "+b.Title+": its skeptic says it fell, so it is not sent")
		}
	}
	return out
}

// sweepRunning is the status of the sweep running in the repo whose common
// dir is common, and whether one runs.
func sweepRunning(common string) (progress, bool) {
	var p progress
	if readJSON(sweepStatus(common), &p) != nil || p.Ended != nil || p.PID == 0 || !alive(p.PID) {
		return p, false
	}
	return p, true
}

// noSweep is the sweep's line when none runs.
const noSweep = "sweep: none running"

// sweepLine is the repo's common dir, "" outside one, and its sweep in one
// line: what it is on and for how long, its pid and output file, else that
// none is running. git and lsof share one sourceWait, so it comes within 5s.
func sweepLine(ctx context.Context) (common, line string) {
	ctx, cancel := context.WithTimeout(ctx, sourceWait)
	defer cancel()
	common, err := commonDir(ctx)
	if err != nil && ctx.Err() != nil {
		return "", "sweep: not read: git: " + why(ctx, err)
	}
	p, running := sweepRunning(common)
	if err != nil || !running {
		return common, noSweep
	}
	var steps []string
	for _, d := range append(slices.Clone(p.Builders), prStep(p.Doing)...) {
		step := "building " + d.ID
		if d.Kind == "pr" {
			step = "on PR #" + d.ID
		}
		if d.Title != "" {
			step += " " + d.Title
		}
		if since, err := time.Parse(time.RFC3339, d.Since); err == nil {
			step += fmt.Sprintf(", %d min so far", int(time.Since(since).Minutes()))
		}
		steps = append(steps, step)
	}
	where := " (" + sweepProcess(ctx, p.PID) + ")"
	if len(steps) == 0 {
		return common, "sweep: running, between beads" + where
	}
	return common, "sweep: " + strings.Join(steps, "; ") + where
}

// boardDone is how many done items the board shows.
const boardDone = 3

// quietAfter is how long a sweep may print nothing before its board's
// header warns, as long as sdlc watch waits before it says the sweep has
// printed nothing.
const quietAfter = 30 * time.Minute

// minutes is d to the minute: "32m" under an hour, else "1h04m".
func minutes(d time.Duration) string {
	if d < time.Hour {
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
}

// sweepBoard is the repo's running sweep as the lines the band above
// Claude Code's prompt paints (hooks/register.tsx), from the status file,
// ps and lsof alone, so it is quick enough to run every few seconds: a
// header (boardHead), then boardRows. sweep: none running when no live
// process holds the status file.
func sweepBoard(ctx context.Context) []string {
	common, err := commonDir(ctx)
	p, running := sweepRunning(common)
	if err != nil || !running {
		return []string{noSweep}
	}
	now := time.Now()
	quiet := time.Duration(-1)
	if t := lastOutput(ctx, p.PID, sweepStatus(common)); !t.IsZero() {
		quiet = now.Sub(t)
	}
	return append([]string{boardHead(filepath.Base(p.Repo), elapsed(ctx, p.PID), quiet)}, boardRows(p, now)...)
}

// boardHead is the board's first line: the repo, how long its sweep's
// process has run, and how long since it last wrote; a warning (▲) once
// that is quietAfter or more. A part that could not be read (zero ran,
// negative quiet) is left out.
func boardHead(repo string, ran, quiet time.Duration) string {
	head := "▌ sweep · " + repo
	if quiet >= quietAfter {
		head = "▲ sweep · " + repo
	}
	if ran > 0 {
		head += " · " + minutes(ran)
	}
	if quiet >= 0 {
		head += " · last output " + minutes(quiet) + " ago"
	}
	return head
}

// lastOutput is when the sweep's process pid last wrote: the later of its
// stdout file's mtime, which lsof finds, and its status file's; zero when
// neither is read. A stdout that is a pipe has no mtime, so the status
// file alone counts then.
func lastOutput(ctx context.Context, pid int, status string) time.Time {
	var last time.Time
	if fi, err := os.Stat(status); err == nil {
		last = fi.ModTime()
	}
	if path, _ := stdoutFile(ctx, pid); path != "" {
		if fi, err := os.Stat(path); err == nil && fi.ModTime().After(last) {
			last = fi.ModTime()
		}
	}
	return last
}

// stdoutFile is the file process pid writes its output to, as lsof finds
// it. piped is true, with no path, when its stdout is a pipe, socket or
// terminal; neither is set when lsof failed or names nothing it can stat,
// as a deleted file,
// so a failed read is not taken for a pipe.
func stdoutFile(ctx context.Context, pid int) (path string, piped bool) {
	out, err := command(ctx, "lsof", "-p", strconv.Itoa(pid), "-a", "-d", "1", "-Fn")
	if err != nil {
		return "", false
	}
	for l := range strings.Lines(out) {
		name, ok := strings.CutPrefix(strings.TrimSpace(l), "n")
		if !ok {
			continue
		}
		if !strings.HasPrefix(name, "/") {
			return "", true // "->0x…" on macOS, "pipe:[…]" or "socket:[…]" on Linux
		}
		if fi, err := os.Stat(name); err == nil {
			if fi.Mode().IsRegular() {
				return name, false
			}
			return "", true // a terminal, or a named pipe
		}
	}
	return "", false
}

// sweepProcess is where a session re-attaches to the sweep process pid:
// its pid and the file it writes to (sdlc-wqjq).
func sweepProcess(ctx context.Context, pid int) string {
	switch path, piped := stdoutFile(ctx, pid); {
	case path != "":
		return fmt.Sprintf("pid %d, output %s", pid, path)
	case piped:
		return fmt.Sprintf("pid %d, output to a pipe or terminal", pid)
	case ctx.Err() != nil:
		return fmt.Sprintf("pid %d, output file not read: lsof: %s", pid, why(ctx, ctx.Err()))
	}
	return fmt.Sprintf("pid %d, output file unknown", pid)
}

// boardRows is a line for each item of p, most urgent first: each held
// (▲) or failed (✗) one, newest first, with its reason whole; each bead
// building or PR on its step (▣), and for how long; each PR waiting,
// skipped or put off (☐);
// the last boardDone done (✓), newest first. Only an item's latest
// outcome counts, a bead that shipped counts as its PR, a bead's failure
// goes once its PR has merged, and an item in progress shows only as in
// progress.
func boardRows(p progress, now time.Time) []string {
	key := func(d item) string {
		if d.PR > 0 && (d.Kind == "pr" || d.Outcome == "shipped") {
			return "#" + strconv.Itoa(d.PR)
		}
		if d.Kind == "pr" {
			return "#" + d.ID
		}
		return d.ID
	}
	var held, waits, done []string
	inProgress := append(slices.Clone(p.Builders), prStep(p.Doing)...)
	running := make([]string, 0, len(inProgress))
	busy := map[string]bool{}
	for _, d := range inProgress {
		busy[key(d)] = true
		row := "▣ " + key(d) + " " + bareTitle(d.Title)
		if since, err := time.Parse(time.RFC3339, d.Since); err == nil {
			row += " · " + minutes(now.Sub(since))
		}
		running = append(running, row)
	}
	seen, merged := map[string]bool{}, map[string]bool{}
	for _, d := range slices.Backward(p.Done) {
		k := key(d)
		if d.Outcome == outcomeMerged {
			merged[k] = true
		}
		if seen[k] || busy[k] {
			continue
		}
		seen[k] = true
		// one line each: a reason may hold a command's stderr
		ref, why := oneLine(k+" "+bareTitle(d.Title)), oneLine(d.Why)
		switch d.Outcome {
		case outcomeLeft:
			held = append(held, "▲ "+ref+": "+heldWhy(why))
		case "failed":
			if d.PR > 0 && merged["#"+strconv.Itoa(d.PR)] {
				continue
			}
			held = append(held, "✗ "+ref+": "+heldWhy(why))
		case "merged", "checked", "triaged", "deferred":
			if len(done) < boardDone {
				done = append(done, "✓ "+ref+" · "+d.Outcome)
			}
		case "shipped":
			if d.PR == 0 { // its builder named no PR, so none waits under it here
				if len(done) < boardDone {
					done = append(done, "✓ "+ref+" · shipped")
				}
				continue
			}
			waits = append(waits, "☐ "+ref+" · shipped, its PR waits for its step")
		case ciPutOff:
			waits = append(waits, "☐ "+ref+" · CI put off")
		default: // waiting, skipped: the PR is not done
			waits = append(waits, "☐ "+ref+" · "+waitWords(why))
		}
	}
	return slices.Concat(held, running, waits, done)
}

// ccType is a Conventional Commits type before a title, of those
// prTitle allows: "fix: ", "feat(sweep)!: "; not a bead's "sweep: ".
var ccType = regexp.MustCompile(`^(feat|fix|docs|refactor|test|chore|perf|build|ci|style|revert)(\([^)]*\))?!?: `)

// bareTitle is a title without its Conventional Commits type, which dk
// does not act on.
func bareTitle(t string) string { return ccType.ReplaceAllString(t, "") }

// builderTook is the builder's run time and cost in a reason, at its end
// or before a "; " the sweep adds after it: " (6m20s, $0.46)", and the
// total's parts when a paid read ran: " (6m20s, $0.58: build $0.46, reviews $0.12)" (runCost).
// The run time ends in s, as a Go duration does, so a bare " (128)" stays.
var builderTook = regexp.MustCompile(` \(\d[\dhmsµ.]*s(, \$\d+\.\d\d(: build \$\d+\.\d\d, reviews \$\d+\.\d\d)?)?\)(;|$)`)

// heldWhy is a held or failed row's reason whole, but for its builder's
// run time and cost, and with the home directory written ~.
func heldWhy(why string) string {
	why = builderTook.ReplaceAllString(why, "$3")
	if home, err := os.UserHomeDir(); err == nil && home != "" && home != "/" {
		why = strings.ReplaceAll(why, home+"/", "~/")
	}
	return why
}

// agentCmd is the command a wait's reason ends with, for an agent:
// ": gh pr checks 9", ": gh pr ready 9 once its lead has read it", ": run sdlc again".
var agentCmd = regexp.MustCompile(`: (gh |run sdlc )[^:;]*$`)

// waitWords is a waiting or skipped PR's reason in its few words: no
// "waiting: " before it, no command after it; CI is running reads CI running.
// A wait after a replay is its last part, after the replays and a "; ".
func waitWords(why string) string {
	before, last := "", why
	if i := strings.LastIndex(why, "; "); i >= 0 {
		before, last = why[:i+2], why[i+2:]
	}
	last = agentCmd.ReplaceAllString(strings.TrimPrefix(last, "waiting: "), "")
	if last == "CI is running" {
		last = "CI running"
	}
	return before + last
}

// prStep is d alone when it is a PR's step, else none: a builder's Doing is
// among the Builders.
func prStep(d *item) []item {
	if d == nil || d.Kind == kindBead {
		return nil
	}
	return []item{*d}
}

// proposals are the nugs tagged to/bruce that no bead here cites, one line
// each: what Trixi proposes for a skill dk manages, that Bruce has not yet
// turned into a bead or declined (sdlc-d8t5). Bruce re-tags a nug he has
// handled seen/bruce, so mnemd no longer finds it, even when its bead is in
// another repo. None on a machine with no mnemd; when mnemd fails or does
// not answer in sourceWait, one line says they are not read, so a
// failed read is not taken for none.
func proposals(ctx context.Context, all []bead) []string {
	if _, err := exec.LookPath("mnemd"); err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, sourceWait)
	defer cancel()
	raw, err := command(ctx, "mnemd", "--json", "recall", "--tag", "to/bruce", "--limit", "0")
	if err != nil {
		return []string{"proposals for Bruce: not read: mnemd: " + why(ctx, err)}
	}
	var lines []string
	for l := range strings.Lines(raw) {
		var n struct {
			ID   string `json:"id"`
			Path string `json:"path"`
		}
		if json.Unmarshal([]byte(l), &n) != nil || n.ID == "" || slices.ContainsFunc(all, func(b bead) bool {
			return strings.Contains(b.Title+b.Description+b.Acceptance, n.ID)
		}) {
			continue
		}
		name := strings.ReplaceAll(strings.TrimSuffix(filepath.Base(n.Path), ".md"), "-", " ")
		lines = append(lines, "proposal for Bruce: nug "+n.ID+" "+name)
	}
	return lines
}

// sdlc status is one of the commands; its place orders --help.
var _ = addCommand(70, "status", "Say where any bead stands, changing nothing: an epic's beads, or another bead and its children, each with its state and why; its work not on GitHub; and what its runs cost. With no id, where the repo stands: the running sweep's bead and step, its pid and output file, the beads the next sweep builds, those it skips or that are held, each with why, and the open PRs.", func() cmd { return &Status{} })

func (s Status) do(ctx context.Context, e env) int {
	return fail(e, s.run(ctx, e.out))
}
