package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// The labels of a tournament's beads: its epic and first bead, and each
// variant. The sweep builds neither; health builds the variants (R63).
const (
	labelTournament = "tournament"
	labelVariant    = "variant"
)

// firstTitle is the title of a tournament epic's first bead.
func firstTitle(epic string) string { return "Tournament " + epic + " names its variants" }

// healths is whether b is a bead health builds, which the sweep leaves: a
// variant, a tournament epic or its first bead. Any other bead under a
// tournament epic is the sweep's, such as one filed to land its winner,
// though bd gives each child its epic's tournament label (sdlc-yzj7).
func healths(b bead) bool {
	return slices.Contains(b.Labels, labelVariant) || slices.Contains(b.Labels, labelTournament) &&
		(b.Type == typeEpic || b.Title == firstTitle(b.Parent))
}

// The states of a tournament's row, and of a variant in it.
const (
	tRunning = "running"
	tHeld    = "held" // waiting for next week's spend
	tClosed  = "closed"

	vPending  = "pending"
	vBuilding = "building"
	vBuilt    = "built"
)

// fewestVariants is how many variant beads, beside the control, a first
// bead must file; fewestBuilt is how many must be built for a tournament to run.
const fewestVariants, fewestBuilt = 3, 2

// variantLimit is the longest a first bead or a variant's builder may run,
// the sweep's default limit, so a hung one does not hold the weekly run.
const variantLimit = 90 * time.Minute

// evidenceLines is how much of the evidence's output the first bead reads.
const evidenceLines = 200

// tournamentsFile holds one row a tournament (R63), written by rename:
// repo, epic, measure, the commit it started from, its state, then each
// variant's bead, branch and state.
func tournamentsFile() string { return filepath.Join(stateDir(), "health", "tournaments.tsv") }

// tRow is one tournament.
type tRow struct {
	repo, epic, measure, commit, state string
	variants                           []tVariant
}

// tVariant is one variant's bead, branch and state.
type tVariant struct{ bead, branch, state string }

func (r tRow) fields() []string {
	f := make([]string, 0, 5+3*len(r.variants))
	f = append(f, r.repo, r.epic, r.measure, r.commit, r.state)
	for _, v := range r.variants {
		f = append(f, v.bead, v.branch, v.state)
	}
	return f
}

// readTournaments is every tournament's row, or why a line cannot be read;
// then the file is left as it is, for dk to mend.
func readTournaments() ([]tRow, error) {
	var rows []tRow
	for i, f := range readLines(tournamentsFile()) {
		if len(f) < 5 || (len(f)-5)%3 != 0 || !slices.Contains([]string{tRunning, tHeld, tClosed}, f[4]) {
			return nil, fmt.Errorf("line %d of %s cannot be read", i+1, tournamentsFile())
		}
		r := tRow{f[0], f[1], f[2], f[3], f[4], nil}
		for j := 5; j < len(f); j += 3 {
			r.variants = append(r.variants, tVariant{f[j], f[j+1], f[j+2]})
		}
		rows = append(rows, r)
	}
	return rows, nil
}

func writeTournaments(rows []tRow) error {
	lines := make([][]string, len(rows))
	for i, r := range rows {
		lines[i] = r.fields()
	}
	return writeLines(tournamentsFile(), lines)
}

// tournament starts a tournament in the repo at dir, when it has none
// running, on the measure of cands whose turn it is (R63): cands are its
// measures with a test bench not marked broken, and the one whose last
// tournament is oldest goes first, the order of cands breaking a tie; a
// measure with an unsettled bet or an open test-bench epic is passed over.
// It goes on with a tournament held for spend, ends one whose epic dk
// closed or deferred whatever cands holds, and is the line saying what it
// did, "" when there is nothing to say.
func (h Health) tournament(ctx context.Context, dir string, cands []worstReading, start time.Time) string {
	benched := len(cands) > 0 // a measure with no bench gets one built first (sibling of R63)
	if !h.DryRun {
		// one health run at a time is on the tournament step: the weekly and
		// the nightly job can start together, and each reads and writes the
		// rows and the week's spend
		held, err := lock("tournaments", syscall.LOCK_EX|syscall.LOCK_NB)
		if err != nil {
			return "North Star: no tournament: another health run is on the tournament step."
		}
		defer func() { _ = held.Close() }()
	}
	rows, err := readTournaments()
	if err != nil {
		if !benched {
			return ""
		}
		return "North Star: no tournament: " + err.Error() + "."
	}
	repo := realDir(dir)
	for i, r := range rows {
		if r.repo != repo || r.state == tClosed {
			continue
		}
		if status := epicStatus(ctx, dir, r.epic); status == statusClosed || status == statusDeferred {
			if h.DryRun {
				return fmt.Sprintf("North Star: would end tournament %s: dk %s its epic.", r.epic, status)
			}
			removeVariantTrees(ctx, dir, r)
			rows[i].state = tClosed
			if err := writeTournaments(rows); err != nil {
				return fmt.Sprintf("North Star: tournament %s not ended: %v.", r.epic, err)
			}
			return fmt.Sprintf("North Star: tournament %s ended: dk %s its epic, and its worktrees are removed.", r.epic, status)
		}
		if r.state == tRunning && r.stopped() { // its builders have stopped: score it, whatever the week's worst
			if h.DryRun {
				return fmt.Sprintf("North Star: would score tournament %s.", r.epic)
			}
			return h.scoreTournament(ctx, dir, rows, i, start)
		}
		if !benched {
			return ""
		}
		if r.state == tHeld {
			if h.DryRun {
				return fmt.Sprintf("North Star: would start the builders of held tournament %s.", r.epic)
			}
			return h.buildThenScore(ctx, dir, rows, i, start)
		}
		return fmt.Sprintf("North Star: no tournament: %s on %s is still running.", r.epic, r.measure)
	}
	var w *worstReading
	blocked := "" // why the first measure in turn gets none
	for i, c := range byTurn(cands, rows, repo) {
		why := betBlocks(repo, c.fields[0])
		if id := openBenchEpic(ctx, dir, c.fields[0]); why == "" && id != "" {
			why = "its test bench is not yet accepted, " + id
		}
		if why == "" { // the control and the fewest variants a first bead may name
			var rest []string
			for _, o := range cands {
				if o.fields[0] != c.fields[0] {
					rest = append(rest, strings.TrimSpace(o.fields[6]))
				}
			}
			why, _ = h.uncovered(repo, strings.TrimSpace(c.fields[6]), 1+fewestVariants, 0, rest, start)
		}
		if why == "" {
			w = &c
			break
		}
		if i == 0 {
			blocked = fmt.Sprintf("North Star: no tournament on %s: %s.", c.fields[0], why)
		}
	}
	if w == nil {
		return blocked
	}
	measure, bench := w.fields[0], strings.TrimSpace(w.fields[6])
	if h.DryRun {
		return fmt.Sprintf("North Star: would start a tournament on %s.", measure)
	}
	spent := tournamentSpent(start)
	if !h.fits(spent, 1) {
		return fmt.Sprintf("North Star: no tournament on %s: $%.2f of this week's $%.2f for tournaments is left, under one builder's cap.", measure, h.Tournament-spent, h.Tournament)
	}
	nug, err := northStarID(ctx, dir)
	if err != nil {
		return fmt.Sprintf("North Star: no tournament on %s: %v.", measure, err)
	}
	commit, err := commandIn(ctx, dir, "git", "rev-parse", "origin/main")
	if err != nil {
		if commit, err = commandIn(ctx, dir, "git", "rev-parse", "HEAD"); err != nil {
			return fmt.Sprintf("North Star: no tournament on %s: %v.", measure, err)
		}
	}
	meta, err := json.Marshal(map[string]string{"charter": nug})
	if err != nil {
		return fmt.Sprintf("North Star: no tournament on %s: %v.", measure, err)
	}
	epic, err := commandIn(ctx, dir, "bd", "create", "Tournament: "+measure+" moves "+w.fields[2], "-t", "epic", "-p", "2", "--labels", labelTournament,
		"--metadata", string(meta), "--silent", "--description",
		"## Goal\n\nsdlc health's tournament on the North Star measure "+measure+": at least four variants that differ in kind, the current setup among them, built side by side and scored on its test bench, `"+bench+"`; only the winner ships (R63).\n\nNorth Star measure: "+measure)
	if err != nil {
		return fmt.Sprintf("North Star: no tournament on %s: its epic was not made: %v.", measure, err)
	}
	rows = append(rows, tRow{repo: repo, epic: epic, measure: measure, commit: commit, state: tRunning})
	i := len(rows) - 1
	if err := writeTournaments(rows); err != nil {
		_, _ = commandIn(ctx, dir, "bd", "close", epic, "--reason", "sdlc health could not keep its row: "+err.Error())
		return fmt.Sprintf("North Star: no tournament on %s: its row was not written: %v.", measure, err)
	}
	first, err := commandIn(ctx, dir, "bd", "create", firstTitle(epic), "-t", "task", "-p", "2", "--parent", epic,
		"--labels", labelTournament, "--silent", "--description", "## Goal\n\nOne headless claude, run by sdlc health, files a variant bead for each idea under "+epic+".")
	if err != nil {
		return h.closeTournament(ctx, dir, rows, i, "its first bead was not made: "+err.Error())
	}
	settings, err := sdlcOnly(ctx)
	if err != nil {
		return h.closeTournament(ctx, dir, rows, i, "its first bead did not run: "+err.Error())
	}
	follow := h.followUp(ctx, dir, rows[:i], repo, measure, w.fields[2], epic)
	plateau := controlWonLast(rows[:i], repo, measure)
	said := "" // the line saying its first bead may doubt the measure
	if plateau {
		said = fmt.Sprintf("North Star: tournament on %s started, %s: the control won the last %s, so its first bead may doubt the measure.\n", measure, epic, plateauSaid)
	}
	firstCtx, cancel := context.WithTimeout(ctx, variantLimit)
	defer cancel()
	run, err := runLogged(firstCtx, dir, healthLog(filepath.Base(filepath.Dir(dir))+"-"+filepath.Base(dir)+"-"+epic), claudeArgv(settings, reviewDefault, builderDollars, bypass...),
		firstPrompt(ctx, dir, rows, *w, epic, first, follow, plateau), io.Discard, nil)
	if err == nil {
		err = run.err
	}
	addTournamentSpent(start, run.cost)
	if err != nil {
		return said + h.closeTournament(ctx, dir, rows, i, "its first bead failed: "+err.Error())
	}
	all, err := repoBeads(ctx, dir, true)
	if err != nil {
		return said + h.closeTournament(ctx, dir, rows, i, "its beads cannot be read: "+err.Error())
	}
	var variants []tVariant
	firstClosed, doubted, unstated := false, false, 0
	for j := range all {
		b := &all[j]
		if b.ID == first {
			firstClosed = b.Status == statusClosed
			doubted = slices.Contains(b.Labels, labelInDoubt)
		}
		// a variant bead that names no hypothesis tests nothing, and gets no builder
		if b.Parent == epic && slices.Contains(b.Labels, labelVariant) && b.Status != statusClosed {
			if _, ok := hypothesis(*b, measure); ok {
				variants = append(variants, tVariant{b.ID, branchName(*b), vPending})
			} else { // closed, so no open variant bead outlives its tournament
				unstated++
				_, _ = commandIn(ctx, dir, "bd", "close", b.ID, "--reason", "sdlc health: it names no hypothesis on "+measure+", so it gets no builder")
			}
		}
	}
	rows[i].variants = variants // so a close below closes them too
	own := len(variants)
	if slices.ContainsFunc(variants, func(v tVariant) bool { return v.bead == follow }) {
		own--
	}
	switch {
	case !firstClosed:
		return said + h.closeTournament(ctx, dir, rows, i, "its first bead did not close")
	case doubted: // health's next question to dk puts it to him, with the bead's close reason (R69)
		return said + h.closeTournament(ctx, dir, rows, i, "its first bead doubts "+measure+" as a measure; that goes to you in health's next question on its measures")
	case own < fewestVariants: // the follow-up health filed is none of the first bead's
		why := fmt.Sprintf("its first bead named %d variants with a hypothesis, and %d are needed", own, fewestVariants)
		if unstated > 0 {
			why += fmt.Sprintf("; %d named none", unstated)
		}
		return said + h.closeTournament(ctx, dir, rows, i, why)
	}
	if err := writeTournaments(rows); err != nil {
		return said + h.closeTournament(ctx, dir, rows, i, "its variants were not kept: "+err.Error())
	}
	return said + h.buildThenScore(ctx, dir, rows, i, start)
}

// followUp files, under the new tournament's epic, the variant bead that
// gives the measure's near miss its one more round (R64): the newest
// variant of an earlier tournament on measure in repo that beat the control
// held back and was refused for pushing another bench the wrong way, whose
// branch still stands. Its builder starts from that branch's work and is
// to keep the gain without the harm. It is the bead's id, "" with no near
// miss or when the bead was not made, which costs the near miss nothing:
// the next tournament on the measure tries again.
func (h Health) followUp(ctx context.Context, dir string, earlier []tRow, repo, measure, direction, epic string) string {
	for _, r := range slices.Backward(earlier) {
		if r.repo != repo || r.measure != measure {
			continue
		}
		for _, v := range r.variants {
			harm, ok := strings.CutPrefix(v.state, vNear+": ")
			if !ok {
				continue
			}
			if _, err := commandIn(ctx, dir, "git", "rev-parse", "--verify", "--quiet", "refs/heads/"+v.branch); err != nil {
				continue // its branch is gone
			}
			was := v.bead
			if all, err := repoBeads(ctx, dir, true); err == nil {
				if t := indexBeads(all)[v.bead].Title; t != "" {
					was = t
				}
			}
			id, err := commandIn(ctx, dir, "bd", "create", "Second round: "+was, "-t", "task", "-p", "2", "--parent", epic,
				"--labels", labelVariant+","+labelFollowUp, "--silent", "--description",
				"## Goal\n\nKeep the gain of an earlier variant without the harm it was refused for.\n\n"+
					"In tournament "+r.epic+" the variant "+v.bead+" (\""+was+"\") beat the control on "+measure+"'s held-back cases, and was refused only because "+harm+". "+
					"Its work is on the branch "+v.branch+". Start from it: in this worktree run git cherry-pick "+r.commit+".."+v.branch+" and settle any conflict so the earlier change stands on today's code. "+
					"Then change it so that "+measure+" keeps its gain and the other measure does not move the wrong way.\n\n"+
					hypothesisPrefix+" "+measure+" "+direction+", because the earlier variant moved it so and only its harm is changed.")
			if err != nil {
				return ""
			}
			return id
		}
	}
	return ""
}

// byTurn is cands in the order their turn comes: the measure whose last
// tournament in repo is oldest first, one that never had one before all,
// and the order of cands among equals, so no measure takes every night.
func byTurn(cands []worstReading, rows []tRow, repo string) []worstReading {
	last := func(c worstReading) int { // the index of its newest row, -1 with none
		for i, r := range slices.Backward(rows) {
			if r.repo == repo && r.measure == c.fields[0] {
				return i
			}
		}
		return -1
	}
	turn := slices.Clone(cands)
	slices.SortStableFunc(turn, func(a, b worstReading) int { return last(a) - last(b) })
	return turn
}

// plateauRuns is how many of a measure's last tournaments the control must
// have won before the next one's first bead may doubt the measure (R67).
// plateauSaid is plateauRuns as dk reads it.
const plateauRuns, plateauSaid = 2, "two"

// controlWonLast reports whether the control won each of the last
// plateauRuns scored tournaments on measure in repo, as rows record them:
// closed, with every variant scored, at least one lost to the control and
// none won. A tournament closed before it was scored, or whose variants
// none were compared with the control, had no winner and is passed over.
func controlWonLast(rows []tRow, repo, measure string) bool {
	won := 0
	for _, r := range slices.Backward(rows) {
		if r.repo != repo || r.measure != measure || r.state != tClosed || len(r.variants) == 0 {
			continue
		}
		if slices.ContainsFunc(r.variants, func(v tVariant) bool {
			return v.state == vPending || v.state == vBuilding || strings.HasPrefix(v.state, vBuilt)
		}) {
			continue // dk ended it before it was scored
		}
		if slices.ContainsFunc(r.variants, func(v tVariant) bool {
			return strings.HasPrefix(v.state, vWon) || strings.HasPrefix(v.state, "unshipped")
		}) {
			return false
		}
		if !slices.ContainsFunc(r.variants, func(v tVariant) bool { return v.state == vLost || strings.HasPrefix(v.state, vNear) }) {
			continue // no variant was compared with the control
		}
		if won++; won == plateauRuns {
			return true
		}
	}
	return false
}

// buildThenScore builds tournament rows[i]'s variants, and scores them once
// every builder has stopped (R64); it is a line for each.
func (h Health) buildThenScore(ctx context.Context, dir string, rows []tRow, i int, start time.Time) string {
	line := h.buildVariants(ctx, dir, rows, i, start)
	if rows[i].state == tRunning && rows[i].stopped() {
		line += "\n" + h.scoreTournament(ctx, dir, rows, i, start)
	}
	return line
}

// fits reports whether n more builders fit this week's tournament spend
// once spent: --tournament-dollars less one builder's cap must cover them,
// so a builder that overshoots its cap does not pass the week's.
func (h Health) fits(spent float64, n int) bool {
	return spent+float64(n)*builderDollars <= h.Tournament-builderDollars
}

// closeTournament closes tournament rows[i], its epic and its variant
// beads, and is its line. A variant's branch that holds work is pushed to
// origin first, with what its builder left uncommitted, so closing it
// unscored loses nothing; work git cannot commit, or a worktree whose
// HEAD has left its branch, keeps its worktree, a
// branch that cannot be pushed stays local, a bead bd will not close stays
// open, and the line names each.
func (h Health) closeTournament(ctx context.Context, dir string, rows []tRow, i int, why string) string {
	r := &rows[i]
	r.state = tClosed
	var unpushed, open, unsaved []string
	gone := *r // the variants whose worktrees are removed
	gone.variants = nil
	for _, v := range r.variants {
		// what its builder left uncommitted is committed, or the worktree's
		// removal loses it; one git cannot commit keeps its worktree
		tree := filepath.Join(dir, ".claude", "worktrees", v.branch)
		if _, err := os.Stat(tree); err == nil {
			// a commit on a detached HEAD is not on v.branch, so it is not
			// pushed; such a worktree is kept, or its work is lost
			if head, err := commandIn(ctx, tree, "git", "symbolic-ref", "-q", "HEAD"); err != nil || head != "refs/heads/"+v.branch {
				unsaved = append(unsaved, tree)
			}
		}
		if left, err := commandIn(ctx, tree, "git", "status", "--porcelain"); err == nil && left != "" && !slices.Contains(unsaved, tree) {
			_, err = commandIn(ctx, tree, "git", "add", "-A")
			if err == nil {
				_, err = commandIn(ctx, tree, "git", "commit", "-q", "--no-verify", "-m", "wip: left uncommitted when tournament "+r.epic+" closed")
			}
			if err != nil {
				unsaved = append(unsaved, tree)
			}
		}
		if !slices.Contains(unsaved, tree) {
			gone.variants = append(gone.variants, v)
		}
		if at, err := commandIn(ctx, dir, "git", "rev-parse", "--verify", "--quiet", "refs/heads/"+v.branch); err == nil && at != r.commit {
			if _, err := commandIn(ctx, dir, "git", "push", "-q", "origin", v.branch); err != nil {
				unpushed = append(unpushed, v.branch)
			}
		}
		if _, err := commandIn(ctx, dir, "bd", "close", v.bead, "--reason", "sdlc health closed tournament "+r.epic+": "+why); err != nil {
			open = append(open, v.bead)
		}
	}
	_, _ = commandIn(ctx, dir, "bd", "close", "--force", r.epic, "--reason", "sdlc health closed the tournament: "+why)
	removeVariantTrees(ctx, dir, gone)
	line := fmt.Sprintf("North Star: tournament %s closed: %s.", r.epic, why)
	if len(unsaved) > 0 {
		line += " Not saved, so its worktree is kept: " + strings.Join(unsaved, ", ") + "."
	}
	if len(unpushed) > 0 {
		line += " Not pushed, so kept only here: " + strings.Join(unpushed, ", ") + "."
	}
	if len(open) > 0 {
		line += " Not closed, so close by hand: " + strings.Join(open, ", ") + "."
	}
	if err := writeTournaments(rows); err != nil {
		line += " Its row was not written: " + err.Error() + "."
	}
	return line
}

// buildVariants starts one builder for each pending variant of tournament
// rows[i] at once, each in its own worktree on its own branch, while the
// week's spend covers it, and waits for them. With fewer than two to build,
// it starts none and holds the tournament for next week's run.
func (h Health) buildVariants(ctx context.Context, dir string, rows []tRow, i int, start time.Time) string {
	r := &rows[i]
	spent := tournamentSpent(start)
	var todo []int
	already := 0 // whose builder ran in an earlier run, built or failed
	for k, v := range r.variants {
		switch {
		case v.state != vPending:
			already++
		case h.fits(spent, len(todo)+1):
			todo = append(todo, k)
		}
	}
	held := func(why string) string {
		r.state = tHeld
		if why == "" {
			why = fmt.Sprintf("$%.2f of this week's $%.2f for tournaments is left, under one builder's cap", h.Tournament-spent, h.Tournament)
		}
		line := fmt.Sprintf("North Star: tournament %s held: %s.", r.epic, why)
		if err := writeTournaments(rows); err != nil {
			line += " Its row was not written: " + err.Error() + "."
		}
		return line
	}
	if len(todo) == 0 || already+len(todo) < fewestBuilt {
		return held("")
	}
	// read before any worktree or row changes, so a failure here leaves
	// the tournament held, not running with no builder
	settings, err := sdlcOnly(ctx)
	if err != nil {
		return held("its builders cannot start: " + err.Error())
	}
	all, err := repoBeads(ctx, dir, true)
	if err != nil {
		return held("its beads cannot be read: " + err.Error())
	}
	byID := indexBeads(all)
	var made, failed []string
	trees := map[int]string{}
	for _, k := range todo {
		v := &r.variants[k]
		tree := filepath.Join(dir, ".claude", "worktrees", v.branch)
		if _, err := commandIn(ctx, dir, "git", "worktree", "add", "-q", "-B", v.branch, tree, r.commit); err != nil {
			failed = append(failed, v.bead+": "+err.Error())
			continue
		}
		v.state, trees[k] = vBuilding, tree
		made = append(made, tree)
	}
	if already+len(trees) < fewestBuilt {
		for k, tree := range trees {
			r.variants[k].state = vPending
			_, _ = commandIn(ctx, dir, "git", "worktree", "remove", "--force", tree)
		}
		why := ""
		if len(failed) > 0 {
			why = "a worktree was not made: " + strings.TrimSpace(failed[0])
		}
		return held(why)
	}
	// the held-back cases' path, read at the starting commit, which no builder may read
	var tree0 string
	for _, t := range trees {
		tree0 = t
		break
	}
	heldPath, guarded, err := h.heldAt(ctx, tree0, r.measure)
	if err != nil {
		for k, tree := range trees {
			r.variants[k].state = vPending
			_, _ = commandIn(ctx, dir, "git", "worktree", "remove", "--force", tree)
		}
		return held("the held-back cases' or the bench's paths cannot be read: " + err.Error())
	}
	r.state = tRunning
	if err := writeTournaments(rows); err != nil { // no builder starts without its row
		for _, t := range made {
			_, _ = commandIn(ctx, dir, "git", "worktree", "remove", "--force", t)
		}
		return fmt.Sprintf("North Star: tournament %s: no builder started: its row was not written: %v.", r.epic, err)
	}
	terms := termsPrompt(projectTerms(ctx, h.vault))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for k, tree := range trees {
		v := &r.variants[k]
		wg.Go(func() {
			var ran ran
			slot, err := waitSlot(ctx) // its builder is one of the machine's; the wait is not its run's time
			if slot != nil {
				defer func() { _ = slot.Close() }()
			}
			run, cancel := context.WithTimeout(ctx, variantLimit)
			defer cancel()
			denied := ""
			if err == nil {
				denied, err = denyHeld(settings, tree, heldPath)
			}
			if err == nil {
				ran, err = runLogged(run, tree, healthLog(filepath.Base(filepath.Dir(dir))+"-"+filepath.Base(dir)+"-"+v.bead),
					claudeArgv(denied, reviewDefault, builderDollars, bypass...), variantPrompt(byID[v.bead], terms, guarded), io.Discard, nil)
			}
			if err == nil {
				err = ran.err
			}
			mu.Lock()
			defer mu.Unlock()
			addTournamentSpent(start, ran.cost)
			v.state = vBuilt
			if err != nil {
				v.state = "failed: " + strings.ReplaceAll(err.Error(), "\t", " ")
			}
		})
	}
	wg.Wait()
	built := 0
	for _, v := range r.variants {
		if v.state == vBuilt {
			built++
		}
	}
	if built < fewestBuilt { // the failed ones are tried again at the next run
		for k := range r.variants {
			if strings.HasPrefix(r.variants[k].state, "failed") {
				r.variants[k].state = vPending
			}
		}
		return held(fmt.Sprintf("%d variants built, and %d are needed; the rest are tried again at the next run", built, fewestBuilt))
	}
	line := fmt.Sprintf("North Star: tournament on %s started, %s: %d variants.", r.measure, r.epic, len(r.variants)+1)
	// a variant the spend or its worktree left unbuilt waits for next week's run
	if waiting := slices.IndexFunc(r.variants, func(v tVariant) bool { return v.state == vPending }); waiting >= 0 {
		r.state = tHeld
		line += fmt.Sprintf(" %s waits for next week's spend.", r.variants[waiting].bead)
	}
	if err := writeTournaments(rows); err != nil {
		line += " Its row was not written: " + err.Error() + "."
	}
	return line
}

// firstPrompt is what the first bead's claude is told: the measure and its
// two readings, the evidence's last 200 lines, and the measurement comments
// of each closed tournament on the measure in the repo. It is told to read
// outside the repo before it names a variant, every time; on a plateau,
// when the control won the measure's last tournaments, that it may doubt
// the measure instead (R67).
func firstPrompt(ctx context.Context, dir string, rows []tRow, w worstReading, epic, first, follow string, plateau bool) string {
	f := w.fields
	var b strings.Builder
	fmt.Fprintf(&b, "Epic: %s\nFirst bead: %s\n\n", epic, first)
	then := "It had no reading 7 days ago"
	if w.then != "" {
		then = "It read " + w.then + " 7 days ago"
	}
	fmt.Fprintf(&b, "You are the first bead of sdlc health's tournament %s in %s, on its North Star measure %q (it should move %s). %s and reads %s now. Its test bench is `%s`.\n\n", epic, filepath.Base(dir), f[0], f[2], then, f[1], f[6])
	fmt.Fprintf(&b, "The evidence behind the value, `%s`, its last %d lines:\n\n%s\n\n", f[5], evidenceLines, evidence(ctx, dir, f[5]))
	b.WriteString("What earlier tournaments on this measure measured:\n\n")
	said := false
	for _, r := range rows {
		if r.repo != realDir(dir) || r.measure != f[0] || r.state != tClosed || r.epic == epic {
			continue
		}
		var cs []comment
		if bdJSON(ctx, &cs, "-C", dir, "comments", r.epic) != nil {
			continue
		}
		for _, c := range cs {
			fmt.Fprintf(&b, "- %s: %s\n", r.epic, strings.TrimSpace(c.Text))
			said = true
		}
	}
	if !said {
		b.WriteString("- none\n")
	}
	b.WriteString("\nBefore you name a variant, read outside the repo: the vault's research nugs and inquiries on this subject (mnemd recall '<the problem the measure sees>'), and how others solve the same problem (search the web). In each variant bead's description, name the sources that shaped it.\n")
	if plateau {
		fmt.Fprintf(&b, "The control won the last %s tournaments on this measure. If what you read shows the measure itself is wrong, file no variant; put it to dk instead: bd update %s --add-label %s, then bd close %s --reason '<why the measure misleads>'. He decides on it in health's next question on its measures.\n", plateauSaid, first, labelInDoubt, first)
	}
	fmt.Fprintf(&b, "\nFile one bead for each idea for a variant, under the epic, labelled variant: bd create '<what it changes>' -t task --parent %s --labels %s --description '<what it changes>\n\n%s %s <up or down>, because <why: the educated guess, and the sources behind it>'. "+
		"The %s line is the variant's hypothesis: which way it expects %s's held-back score on the test bench to move, which its measurement will say held or not; health builds no variant without one. "+
		"File at least %d beside the control, which is the current setup and needs no bead. They must differ in kind, not in degree; one must delete something; file none whose hypothesis a measurement above shows did not hold, and build on one that held. "+
		"Change no code. Then close your bead: bd close %s.\n", epic, labelVariant, hypothesisPrefix, f[0], hypothesisPrefix, f[0], fewestVariants, first)
	if follow != "" {
		fmt.Fprintf(&b, "sdlc health has already filed one variant, %s, the second round of an earlier near miss: leave it as it is, count it for none of yours, and file none like it.\n", follow)
	}
	return b.String()
}

// evidence is the last lines the reading's evidence command prints in dir,
// or why it could not run.
func evidence(ctx context.Context, dir, command string) string {
	if strings.TrimSpace(command) == "" {
		return "(the reading names no evidence)"
	}
	run, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(run, "sh", "-c", command) // the repo's own make northstar-readings names it
	cmd.Dir, cmd.WaitDelay = dir, time.Second
	out, err := cmd.CombinedOutput()
	text := tail(string(out), evidenceLines)
	if err != nil {
		text += "\n(it failed: " + err.Error() + ")"
	}
	return text
}

// epicStatus is the status of bead id in the repo at dir, "" when unread.
func epicStatus(ctx context.Context, dir, id string) string {
	all, err := repoBeads(ctx, dir, true)
	if err != nil {
		return ""
	}
	return indexBeads(all)[id].Status
}

// removeVariantTrees removes the worktree of each of r's variants.
func removeVariantTrees(ctx context.Context, dir string, r tRow) {
	for _, v := range r.variants {
		tree := filepath.Join(dir, ".claude", "worktrees", v.branch)
		if _, err := os.Stat(tree); err == nil {
			_, _ = commandIn(ctx, dir, "git", "worktree", "remove", "--force", tree)
		}
	}
}

// northStarID is the id of the repo at dir's North Star nug, found as R13
// finds it: of kind project/north-star, whose project is the repo's name.
func northStarID(ctx context.Context, dir string) (string, error) {
	id, _, err := northStarNug(ctx, dir)
	return id, err
}

// northStarNug is the id and path of the repo at dir's North Star nug.
func northStarNug(ctx context.Context, dir string) (id, path string, err error) {
	raw, err := command(ctx, "mnemd", "--json", "recall", "--kind", "project/north-star", "--limit", "0")
	if err != nil {
		return "", "", fmt.Errorf("mnemd did not answer: %w", err)
	}
	for line := range strings.Lines(raw) {
		var nug struct{ ID, Path string }
		if decode(line, &nug) == nil && nug.ID != "" && frontmatter(nug.Path)["project"] == filepath.Base(dir) {
			return nug.ID, nug.Path, nil
		}
	}
	return "", "", errors.New("it has no North Star nug")
}

// tournamentWeek is the Monday of start's week, as the spend is kept.
func tournamentWeek(start time.Time) time.Time {
	day := runDay(start)
	return day.AddDate(0, 0, -((int(day.Weekday()) + 6) % 7))
}

// tournamentSpent is what tournaments spent in start's week, kept in the
// health state as the row "tournaments spent <week> <dollars>".
func tournamentSpent(start time.Time) float64 {
	at, dollars := stateAt(readLines(healthState()), "tournaments", "spent")
	if !at.Equal(tournamentWeek(start)) {
		return 0
	}
	v, _ := strconv.ParseFloat(dollars, 64)
	return v
}

// addTournamentSpent adds cost to start's week's spend.
func addTournamentSpent(start time.Time, cost float64) {
	total := strconv.FormatFloat(tournamentSpent(start)+cost, 'f', -1, 64)
	_ = setStateAt("tournaments", "spent", tournamentWeek(start), total)
}

// closeWon closes the epic of each scored tournament of the repo at dir
// whose winner's PR has merged, the reason naming the winner and its PR, so
// a finished tournament does not sit open on dk's board. A winner sdlc ship
// refused counts once its PR merges by hand. An epic with an open bead
// under it stays open, as does one its checker kept open until a day whose
// check is not yet recorded (R65). It is a line for each epic closed or kept.
func (h Health) closeWon(ctx context.Context, dir string) []string {
	rows, _ := readTournaments() // a line it cannot read is tournament's to say
	all, err := repoBeads(ctx, dir, true)
	if err != nil || len(rows) == 0 {
		return nil
	}
	byID := indexBeads(all)
	repo := realDir(dir)
	var lines []string
	for _, r := range rows {
		e, ok := byID[r.epic]
		if r.repo != repo || r.state != tClosed || !ok || e.Status == statusClosed || slices.ContainsFunc(all, func(b bead) bool { return b.Parent == r.epic && b.Status != statusClosed }) {
			continue
		}
		win := slices.IndexFunc(r.variants, func(v tVariant) bool {
			return strings.HasPrefix(v.state, vWon+" ") || strings.HasPrefix(v.state, "unshipped: ")
		})
		if win < 0 {
			continue
		}
		v := r.variants[win]
		b, ok := byID[v.bead]
		if !ok {
			b = bead{ID: v.bead}
		}
		p, _ := beadPRIn(ctx, dir, b, time.Time{}) // one unread is read again next week
		if p == nil || p.State != prMerged {
			continue
		}
		var cs []comment
		if err := bdJSON(ctx, &cs, "-C", dir, "comments", r.epic); err != nil {
			continue
		}
		if day, why := keptUnchecked(cs); day != "" {
			lines = append(lines, fmt.Sprintf("North Star: tournament %s kept open until %s's check is recorded: %s", r.epic, day, why))
			continue
		}
		won := fmt.Sprintf("%s (%s) won and merged as #%d", letter(win), v.bead, p.Number)
		if h.DryRun {
			lines = append(lines, fmt.Sprintf("North Star: would close tournament %s: %s.", r.epic, won))
			continue
		}
		if _, err := commandIn(ctx, dir, "bd", "close", "--force", r.epic, "--reason", "sdlc health: "+won); err != nil {
			lines = append(lines, fmt.Sprintf("North Star: tournament %s not closed: %v.", r.epic, err))
			continue
		}
		lines = append(lines, fmt.Sprintf("North Star: tournament %s closed: %s.", r.epic, won))
	}
	return lines
}

// keptUnchecked is the day and why of the newest kept-open comment in cs
// when no comment after it was written on or after that day, its check;
// "" when none keeps the epic open.
func keptUnchecked(cs []comment) (day, why string) {
	at := -1
	for i, c := range cs {
		if _, _, ok := keptUntil(c.Text); ok {
			at = i
		}
	}
	if at < 0 {
		return "", ""
	}
	day, why, _ = keptUntil(cs[at].Text)
	for _, c := range cs[at+1:] {
		if t, err := time.Parse(time.RFC3339, c.CreatedAt); err == nil && t.Local().Format(time.DateOnly) >= day {
			return "", ""
		}
	}
	return day, why
}
