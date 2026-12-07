package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// The states a scored variant ends in, beside "unscored: <why>" and
// "unshipped: <why>"; the row keeps them, so it records who won (R64).
const (
	vWon  = "won"
	vLost = "lost"
	// vNear starts the state of a near miss: "near miss: <the harm>". It beat
	// the control held back and was refused only for pushing another bench
	// the wrong way; its branch is kept for one more round (R64).
	vNear = "near miss"
)

// labelFollowUp marks the variant bead health files for a near miss's
// second round: refused again, it is not kept for a third.
const labelFollowUp = "follow-up"

// stopped reports whether each of r's builders has stopped: none waits or builds.
func (r tRow) stopped() bool {
	return !slices.ContainsFunc(r.variants, func(v tVariant) bool { return v.state == vPending || v.state == vBuilding })
}

// testBench is a measure's test bench as the readings at a commit name it.
type testBench struct{ measure, direction, command string }

// benchesAt is each test bench the readings printed in tree name, not
// marked broken, and the index of measure's among them, -1 when it has none.
func (h Health) benchesAt(ctx context.Context, tree, measure string) ([]testBench, int, error) {
	run, cancel := context.WithTimeout(ctx, h.ReadingsTimeout)
	defer cancel()
	cmd := exec.CommandContext(run, "make", "-s", "northstar-readings")
	cmd.Dir, cmd.WaitDelay = tree, time.Second
	raw, err := cmd.Output()
	if err != nil {
		return nil, -1, fmt.Errorf("make northstar-readings failed: %s", exitWhy(err))
	}
	bs := []testBench{}
	at := -1
	for line := range strings.SplitSeq(string(raw), "\n") {
		f := strings.Split(line, "\t")
		if len(f) != readingFields {
			continue
		}
		c := strings.TrimSpace(f[6])
		if c == "" || strings.HasPrefix(c, "broken") {
			continue
		}
		if f[0] == measure {
			at = len(bs)
		}
		bs = append(bs, testBench{f[0], f[2], c})
	}
	return bs, at, nil
}

// benchRun runs a test bench's command in tree with env added, for at most
// limit, and is what it printed, or why it failed.
func benchRun(ctx context.Context, tree, command string, limit time.Duration, env ...string) (string, error) {
	run, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := exec.CommandContext(run, "sh", "-c", command) // the repo's own make northstar-readings names it
	cmd.Dir, cmd.WaitDelay, cmd.Env = tree, time.Second, slices.Concat(os.Environ(), env, []string{"BENCH_LIMIT=" + limit.String()})
	// Its own process group, so at the limit the reviews it started end with it.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	out, err := cmd.Output()
	if errors.Is(run.Err(), context.DeadlineExceeded) {
		return "", fmt.Errorf("it ran past %s", limit)
	}
	if err != nil {
		return "", fmt.Errorf("it failed: %s", exitWhy(err))
	}
	return string(out), nil
}

// scoreNumber is the last number in a test bench's output.
var scoreNumber = regexp.MustCompile(`-?[0-9]+(\.[0-9]+)?`)

// errUncovered is why a scoring run of a test bench did not start: what one
// run of it last spent is more than the week's tournament dollars have left.
var errUncovered = errors.New("this week's tournament dollars do not cover a run of it")

// spentFile is the file health names in BENCH_SPENT for one scoring run of a
// test bench; a bench that spends model dollars adds each cost to it as it
// is paid, so a run stopped at its limit has still said what it spent (R61).
type spentFile struct {
	mu   sync.Mutex
	path string // "" when health named none: nothing is kept
}

func (f *spentFile) add(dollars float64) {
	if f.path == "" || dollars <= 0 {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	_ = os.WriteFile(f.path, []byte(strconv.FormatFloat(readSpent(f.path)+dollars, 'f', -1, 64)), 0o600)
}

// benchCostKey is the health state's key for what one scoring run of the
// test bench command last spent in a repo, on the open cases or those held
// back: the two may cost differently.
func benchCostKey(command string, held bool) string {
	if held {
		return "bench spent held: " + command
	}
	return "bench spent: " + command
}

// benchCost is what one scoring run of the test bench command last spent in
// repo, in dollars: 0 for a bench that spends none, or that has not yet
// run. Such a bench is never held back: its first run is how its cost is
// learned, and a bench that costs nothing must not wait on the week's dollars.
func benchCost(repo, command string, held bool) float64 {
	_, dollars := stateAt(readLines(healthState()), repo, benchCostKey(command, held))
	cost, _ := strconv.ParseFloat(dollars, 64)
	return cost
}

// left is what this week's tournament dollars have left at start.
func (h Health) left(start time.Time) float64 { return h.Tournament - tournamentSpent(start) }

// scoringRun runs repo's test bench command in tree to score it, with
// HELD=1 when held, and is what it printed. What the bench says it spent
// (BENCH_SPENT) is added to the week's tournament spend, failed or not, and
// kept as what one such run costs. A run that figure says the week's amount
// left does not cover does not start (errUncovered) (R63).
func (h Health) scoringRun(ctx context.Context, repo, tree, command string, held bool, start time.Time, env ...string) (string, error) {
	cost := benchCost(repo, command, held)
	if cost > 0 && cost > h.left(start) {
		return "", errUncovered
	}
	f, err := os.CreateTemp("", "bench-spent-")
	if err != nil {
		return "", err
	}
	_ = f.Close()
	defer func() { _ = os.Remove(f.Name()) }()
	if held {
		env = append(env, "HELD=1")
	}
	out, err := benchRun(ctx, tree, command, h.BenchLimit, append(env, "BENCH_SPENT="+f.Name())...)
	spent := readSpent(f.Name())
	if spent > 0 {
		addTournamentSpent(start, spent)
	}
	if err == nil && spent != cost || spent > cost { // a run that failed early says too little of what one costs
		_ = setStateAt(repo, benchCostKey(command, held), start, strconv.FormatFloat(spent, 'f', -1, 64))
	}
	return out, err
}

// uncovered is why the scoring a tournament still needs is not started: by
// what a run of each bench last spent, it costs more than the week's
// tournament dollars have left. The scoring is a run on the open cases and
// one on those held back for each of entrants, the control and the
// variants, on its own test bench, and at the most one on the open cases of
// each other bench for each, since every variant may beat the control;
// paid is what of that is paid for already. It is "" when the rest fits, as
// it does for benches that spend none. never says the whole costs more than
// a week's amount, so no later run can pay either.
func (h Health) uncovered(repo, own string, entrants int, paid float64, others []string, start time.Time) (why string, never bool) {
	each := benchCost(repo, own, false) + benchCost(repo, own, true)
	for _, o := range others {
		each += benchCost(repo, o, false)
	}
	all := float64(entrants) * each
	need := all - paid
	switch left := h.left(start); {
	case all > h.Tournament:
		return fmt.Sprintf("scoring it would cost about $%.2f, more than a week's $%.2f for tournaments", all, h.Tournament), true
	case need > 0 && need > left:
		return fmt.Sprintf("scoring it would cost about $%.2f, and $%.2f of this week's $%.2f for tournaments is left", need, max(left, 0), h.Tournament), false
	}
	return "", false
}

// benchScore is the score repo's test bench prints in tree, with HELD=1 when held.
func (h Health) benchScore(ctx context.Context, repo, tree, command string, held bool, start time.Time) (float64, error) {
	out, err := h.scoringRun(ctx, repo, tree, command, held, start)
	if err != nil {
		return 0, err
	}
	all := scoreNumber.FindAllString(out, -1)
	if len(all) == 0 {
		return 0, errors.New("it printed no number")
	}
	return strconv.ParseFloat(all[len(all)-1], 64)
}

// benchPaths is each path a test bench's command, its scorer or its cases
// live in, as BENCH_PATHS=1 makes it print them in tree.
func (h Health) benchPaths(ctx context.Context, tree, command string) ([]string, error) {
	out, err := benchRun(ctx, tree, command, h.BenchLimit, "BENCH_PATHS=1")
	if err != nil {
		return nil, err
	}
	paths := strings.Fields(out)
	for i, p := range paths {
		paths[i] = inTree(tree, p)
	}
	return paths, nil
}

// inTree is p relative to tree when p is an absolute path inside it, so it
// names the same file in every worktree; else p as it is.
func inTree(tree, p string) string {
	if !filepath.IsAbs(p) {
		return p
	}
	rel, err := filepath.Rel(tree, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return p
	}
	return rel
}

// heldPath is the path of the held-back cases, as HELD_PATH=1 makes the
// test bench print it in tree, "" when it prints none.
func (h Health) heldPath(ctx context.Context, tree, command string) (string, error) {
	out, err := benchRun(ctx, tree, command, h.BenchLimit, "HELD_PATH=1")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// heldAt is the held-back cases' path of measure's test bench in tree, ""
// when the readings there name no bench for it, and the paths its command,
// scorer and cases live in (BENCH_PATHS=1), which its builders are told.
func (h Health) heldAt(ctx context.Context, tree, measure string) (held string, guarded []string, err error) {
	benches, at, err := h.benchesAt(ctx, tree, measure)
	if err != nil || at < 0 {
		return "", nil, err
	}
	if held, err = h.heldPath(ctx, tree, benches[at].command); err != nil {
		return "", nil, err
	}
	guarded, err = h.benchPaths(ctx, tree, benches[at].command)
	return inTree(tree, held), guarded, err
}

// denyHeld is settings with reads of held, a path in tree, denied, so a
// builder never sees the held-back cases it is scored on (R64).
func denyHeld(settings, tree, held string) (string, error) {
	if held == "" {
		return settings, nil
	}
	if !filepath.IsAbs(held) {
		held = filepath.Join(tree, held)
	}
	var s map[string]any
	if err := json.Unmarshal([]byte(settings), &s); err != nil {
		return "", err
	}
	// a leading // is a path from the filesystem's root
	s["permissions"] = map[string]any{"deny": []string{"Read(/" + held + ")", "Read(/" + held + "/**)"}}
	out, err := json.Marshal(s)
	return string(out), err
}

// scored is one entrant's scores: plain and held back, then why it has none
// or why it cannot win.
type scored struct {
	plain, held float64
	why         string // unscored or failed: no scores
	restored    bool   // its changes to the scorer were undone before it was scored
	earlier     bool   // shipped by an earlier run, its worktree since removed: no scores
	harm        string // a score on another bench against its direction, or why that bench was not scored
	near        bool   // the harm is a score that moved: a near miss
	noise       string // a score on another bench that moved against its direction within its weekly swing
}

// scoreTournament scores each built variant of tournament rows[i] and the
// control, a worktree of its starting commit, on the test bench the
// readings at that commit name, plain and held back; ships the best held
// back that beats the control's and harms no other measure's plain score
// by more than that measure's weekly swing on the ledger;
// writes the measurement on the epic, and only then closes and deletes the
// rest (R64). A control it cannot score leaves the tournament running, for
// next week's run.
func (h Health) scoreTournament(ctx context.Context, dir string, rows []tRow, i int, start time.Time) string {
	r := &rows[i]
	notScored := func(why string) string {
		return fmt.Sprintf("North Star: tournament %s not scored: %s.", r.epic, why)
	}
	control := filepath.Join(dir, ".claude", "worktrees", r.epic+"-control")
	_, _ = commandIn(ctx, dir, "git", "worktree", "remove", "--force", control) // one a crashed run left
	if _, err := commandIn(ctx, dir, "git", "worktree", "add", "-q", "--detach", control, r.commit); err != nil {
		return notScored("the control's worktree was not made: " + err.Error())
	}
	defer func() { _, _ = commandIn(ctx, dir, "git", "worktree", "remove", "--force", control) }()
	benches, at, err := h.benchesAt(ctx, control, r.measure)
	switch {
	case err != nil:
		return notScored("the readings at " + r.commit[:min(7, len(r.commit))] + " cannot be read: " + err.Error())
	case at < 0:
		return notScored("the readings at " + r.commit[:min(7, len(r.commit))] + " name no test bench for " + r.measure)
	}
	b := benches[at]
	guarded, err := h.benchPaths(ctx, control, b.command)
	if err != nil {
		return notScored("the test bench's paths cannot be read: " + err.Error())
	}
	// the week's dollars must cover the scoring before any of it is paid for
	entrants := 1 // the control
	for _, v := range r.variants {
		if v.state == vBuilt {
			entrants++
		}
	}
	var rest []string
	for j, o := range benches {
		if j != at {
			rest = append(rest, o.command)
		}
	}
	// unpaid is the line when the scoring cannot be paid for, "" when it
	// can: the tournament waits for a run that can pay, or is closed when a
	// whole week's dollars could not, so it does not hold the repo's other
	// measures back for good. paid says which of the control's two runs
	// are paid for already.
	unpaid := func(paid ...bool) string {
		done := 0.0
		for _, held := range paid {
			done += benchCost(r.repo, b.command, held)
		}
		switch why, never := h.uncovered(r.repo, b.command, entrants, done, rest, start); {
		case never:
			return h.closeTournament(ctx, dir, rows, i, why)
		case why != "":
			return notScored(why + "; it waits for a run that can pay")
		}
		return ""
	}
	if line := unpaid(); line != "" {
		return line
	}
	// a bench scored for the first time says what a run costs only as each
	// of the control's runs ends, so the question is put again after each
	var ctl scored
	if ctl.plain, err = h.benchScore(ctx, r.repo, control, b.command, false, start); err == nil {
		if line := unpaid(false); line != "" {
			return line
		}
		if ctl.held, err = h.benchScore(ctx, r.repo, control, b.command, true, start); err == nil {
			if line := unpaid(false, true); line != "" {
				return line
			}
		}
	}
	if err != nil {
		return notScored("the control: " + err.Error())
	}
	all, _ := repoBeads(ctx, dir, true)
	byID := indexBeads(all)
	scores := make([]scored, len(r.variants))
	prior := -1 // a variant an earlier run shipped: it won then, and its PR stands
	for k, v := range r.variants {
		if strings.HasPrefix(v.state, vBuilt+" #") {
			prior = k
		}
	}
	for k, v := range r.variants {
		s := &scores[k]
		tree := filepath.Join(dir, ".claude", "worktrees", v.branch)
		switch {
		case v.state != vBuilt && !strings.HasPrefix(v.state, vBuilt+" #"):
			s.why = "unscored: its builder did not finish"
			if why, ok := strings.CutPrefix(v.state, "failed: "); ok {
				s.why = "unscored: its builder failed: " + why
			}
			continue
		case !exists(tree) && k == prior: // its PR merged and tidy removed it
			s.earlier = true
			continue
		case !exists(tree) && !restoreTree(ctx, dir, tree, v.branch):
			s.why = "unscored: its worktree is gone"
			continue
		}
		// the bench runs in the worktree, so what is scored must be what is committed
		if dirty, err := commandIn(ctx, tree, "git", "status", "--porcelain", "--untracked-files=all"); err != nil || dirty != "" {
			s.why = "unscored: its worktree has uncommitted changes"
			continue
		}
		// what it changed of the scorer is undone on its branch, so it is
		// scored, and may ship, with the starting commit's scorer
		if s.restored, err = restoreScorer(ctx, tree, r.commit, guarded); err != nil {
			s.why = "unscored: its changes to the scorer were not undone: " + err.Error()
			continue
		}
		if s.plain, err = h.benchScore(ctx, r.repo, tree, b.command, false, start); err == nil {
			s.held, err = h.benchScore(ctx, r.repo, tree, b.command, true, start)
		}
		if errors.Is(err, errUncovered) { // no variant loses for want of dollars
			return notScored(letter(k) + ": " + err.Error() + "; it waits for a run that can pay")
		}
		if err != nil {
			s.why = "unscored: " + err.Error()
		}
	}
	// each variant that beats the control held back is held to the
	// control's plain score on every other bench
	others := map[int]float64{} // the control's plain score on bench j
	for j, o := range benches {
		if j == at {
			continue
		}
		v, err := h.benchScore(ctx, r.repo, control, o.command, false, start)
		if errors.Is(err, errUncovered) { // no winner ships past a bench left unscored for want of dollars
			return notScored(o.measure + ": " + err.Error() + "; it waits for a run that can pay")
		}
		if err == nil { // a bench the control cannot score guards nothing
			others[j] = v
		}
	}
	// a guard's dip within its weekly swing on the ledger is noise, not
	// harm; with fewer than four readings its swing is unknown and any dip
	// is harm. Only earlier runs' readings count: this run's own is
	// already in the ledger
	ledger, _ := readLedger()
	_, earlier := splitRun(ledger[r.repo], runDay(start))
	win := -1
	for k, v := range r.variants {
		s := &scores[k]
		if s.why != "" || s.earlier || against(b.direction, ctl.held, s.held) >= 0 {
			continue
		}
		tree := filepath.Join(dir, ".claude", "worktrees", v.branch)
		for j, o := range benches {
			want, ok := others[j]
			if !ok {
				continue
			}
			got, err := h.benchScore(ctx, r.repo, tree, o.command, false, start)
			if errors.Is(err, errUncovered) {
				return notScored(o.measure + ": " + err.Error() + "; it waits for a run that can pay")
			}
			if err != nil {
				s.harm = fmt.Sprintf("%s was not scored: %v", o.measure, err)
				break
			}
			if against(o.direction, want, got) <= 0 {
				continue
			}
			moved := "fell"
			if got > want {
				moved = "rose"
			}
			move := fmt.Sprintf("%s %s to %s from the control's %s", o.measure, moved, figureText(got), figureText(want))
			if noise, known := swingOf(earlier, o.measure, o.direction); known && round(against(o.direction, want, got)) <= noise {
				if s.noise != "" {
					s.noise += "; "
				}
				s.noise += move + ", within its weekly swing of " + figureText(noise)
				continue
			}
			s.harm, s.near = move, true
			break
		}
		if s.harm == "" && (win < 0 || against(b.direction, scores[win].held, s.held) < 0) {
			win = k
		}
	}
	if prior >= 0 { // never a second PR beside the one shipped
		win = prior
	}
	keep := nearMiss(*r, scores, byID, b.direction, win)
	shipped, unshipped, shipDay := "", "", start.Format(time.DateOnly)
	if win >= 0 {
		v := &r.variants[win]
		if pr, ok := strings.CutPrefix(v.state, vBuilt+" "); ok {
			// an earlier run shipped it, and its PR may have merged since; its
			// day, when kept, is the day the bet starts
			var day string
			shipped, day, _ = strings.Cut(pr, " ")
			if day != "" {
				shipDay = day
			}
		} else if shipped, err = h.shipWinner(ctx, dir, byID[v.bead], v.branch, r, scores[win], ctl); err != nil {
			unshipped = err.Error()
		}
	}
	// the comment first: no branch is deleted that it does not name
	noise, _ := swingOf(earlier, r.measure, b.direction) // 0 when unknown: any move counts
	text := measurement(start, *r, b, byID, scores, ctl, win, keep, shipped, unshipped, noise)
	if _, err := commandIn(ctx, dir, "bd", "comments", "add", r.epic, text); err != nil {
		// the row is left as it was, every variant built, so next week's run
		// scores them again; a winner shipped now keeps its PR
		line := notScored("its measurement was not written, so no variant is deleted: " + err.Error())
		if shipped != "" { // kept, so the next run does not ship it again
			r.variants[win].state = vBuilt + " " + shipped + " " + shipDay
			line += fmt.Sprintf(" %s shipped as %s.", letter(win), shipped)
			if err := writeTournaments(rows); err != nil {
				line += " Its row was not written: " + err.Error() + "."
			}
		}
		return line
	}
	for k := range r.variants {
		v := &r.variants[k]
		v.state = stateOf(scores[k], k == win, shipped, unshipped, shipDay)
		if k == win {
			continue // its PR, or dk, needs its branch
		}
		_, _ = commandIn(ctx, dir, "git", "worktree", "remove", "--force", filepath.Join(dir, ".claude", "worktrees", v.branch))
		if k == keep { // the next tournament on the measure starts a variant from its branch
			v.state = vNear + ": " + strings.ReplaceAll(scores[k].harm, "\t", " ")
			_, _ = commandIn(ctx, dir, "bd", "close", v.bead, "--reason", "sdlc health: a near miss in tournament "+r.epic+", its branch kept for one more round")
			continue
		}
		_, _ = commandIn(ctx, dir, "bd", "close", v.bead, "--reason", "sdlc health: lost tournament "+r.epic)
		_, _ = commandIn(ctx, dir, "git", "branch", "-D", v.branch)
	}
	// an earlier near miss on the measure has had its round in this one
	// when this one held its follow-up, whose bead names its branch
	// (followUp); one with none filed waits for the next
	var followed []string
	for _, v := range r.variants {
		if fb := byID[v.bead]; slices.Contains(fb.Labels, labelFollowUp) {
			followed = append(followed, fb.Description)
		}
	}
	for j := range rows[:i] {
		if rows[j].repo != r.repo || rows[j].measure != r.measure {
			continue
		}
		for k := range rows[j].variants {
			v := &rows[j].variants[k]
			if strings.HasPrefix(v.state, vNear) && slices.ContainsFunc(followed, func(d string) bool { return strings.Contains(d, ".."+v.branch+" ") }) {
				_, _ = commandIn(ctx, dir, "git", "branch", "-D", v.branch)
				v.state = vLost
			}
		}
	}
	r.state = tClosed
	var line string
	switch {
	case win < 0:
		line = fmt.Sprintf("North Star: tournament %s on %s: the control won; nothing shipped.", r.epic, r.measure)
		_, _ = commandIn(ctx, dir, "bd", "close", "--force", r.epic, "--reason", "sdlc health: the control won; nothing shipped")
	case unshipped != "":
		line = fmt.Sprintf("North Star: tournament %s on %s: %s won, %s against the control's %s; not shipped: %s.", r.epic, r.measure, letter(win), figureText(scores[win].held), figureText(ctl.held), unshipped)
		if id, err := fileUnshipped(ctx, dir, r, r.variants[win], unshipped); err != nil {
			line += " Its ship bead was not filed: " + err.Error() + "."
		} else {
			line += " To ship it: " + id + "."
		}
	case scores[win].earlier:
		line = fmt.Sprintf("North Star: tournament %s on %s: %s won in an earlier run; shipped %s.", r.epic, r.measure, letter(win), shipped)
	default:
		line = fmt.Sprintf("North Star: tournament %s on %s: %s won, %s against the control's %s; shipped %s.", r.epic, r.measure, letter(win), figureText(scores[win].held), figureText(ctl.held), shipped)
	}
	if err := writeTournaments(rows); err != nil {
		line += " Its row was not written: " + err.Error() + "."
	}
	return line
}

// nearMiss is the variant of r whose branch is kept for one more round
// (R64), -1 with none: when the control won (win is -1), the best held
// back of those that beat it and were refused for pushing another bench
// the wrong way. A follow-up, itself a second round, is never kept.
func nearMiss(r tRow, scores []scored, byID map[string]bead, direction string, win int) int {
	keep, best := -1, 0.0
	if win >= 0 {
		return keep
	}
	for k, v := range r.variants {
		if s := scores[k]; s.near && !slices.Contains(byID[v.bead].Labels, labelFollowUp) && (keep < 0 || against(direction, best, s.held) < 0) {
			keep, best = k, s.held
		}
	}
	return keep
}

// stateOf is the state the row keeps for a scored variant: a winner's
// names its PR and the day it shipped.
func stateOf(s scored, won bool, shipped, unshipped, shipDay string) string {
	switch {
	case won && unshipped != "":
		return "unshipped: " + strings.ReplaceAll(unshipped, "\t", " ")
	case won && s.earlier:
		return vWon + " " + shipped + " " + shipDay
	case won: // with its held-back score, which its bet names (R65)
		return vWon + " " + shipped + " " + shipDay + " " + figureText(s.held)
	case s.why != "":
		return strings.ReplaceAll(s.why, "\t", " ")
	}
	return vLost
}

// restoreScorer undoes, in the variant worktree tree, each change since
// commit to a path the bench guards (BENCH_PATHS=1) and commits the undoing
// on its branch, so the variant cannot score itself; it reports whether
// there was any. A variant that needed its scorer change no longer builds
// or scores, and its bench run says why.
func restoreScorer(ctx context.Context, tree, commit string, guarded []string) (bool, error) {
	changed, err := commandIn(ctx, tree, "git", "diff", "--name-only", "--no-renames", commit, "HEAD")
	if err != nil {
		return false, err
	}
	undone := false
	for f := range strings.Lines(changed) {
		f = strings.TrimSpace(f)
		if !touches(f, guarded) {
			continue
		}
		undo := []string{"rm", "-q", "-f", "--", f} // a file it added
		if _, err := commandIn(ctx, tree, "git", "cat-file", "-e", commit+":"+f); err == nil {
			undo = []string{"checkout", commit, "--", f}
		}
		if _, err := commandIn(ctx, tree, "git", undo...); err != nil {
			return false, err
		}
		undone = true
	}
	if !undone { // an earlier run that stopped before its measurement may have undone it already
		log, err := commandIn(ctx, tree, "git", "log", "--format=%s", commit+"..HEAD")
		return err == nil && slices.Contains(strings.Split(log, "\n"), scorerUndone), err
	}
	_, err = commandIn(ctx, tree, "git", "commit", "-q", "-m", scorerUndone)
	return err == nil, err
}

// scorerUndone is the subject of the commit restoreScorer makes.
const scorerUndone = "chore: the scorer is the tournament's starting commit's"

// implication is the measurement's one line on what its hypotheses mean
// for the code, for the next tournament's first bead, which reads it:
// build on the variants whose hypothesis held, stop trying those whose did not.
func implication(held, failed []string) string {
	var said []string
	if len(held) > 0 {
		said = append(said, "build on "+strings.Join(held, ", ")+", whose hypothesis held")
	}
	if len(failed) > 0 {
		said = append(said, "stop trying the ideas of "+strings.Join(failed, ", ")+", whose hypothesis did not hold")
	}
	if len(held) == 0 {
		said = append(said, "try a change of another kind")
	}
	if len(held)+len(failed) == 0 {
		return "no hypothesis was tested; try a change of another kind."
	}
	return strings.Join(said, "; ") + "."
}

// hypothesisPrefix starts the line of a variant bead's description that
// names its hypothesis: the score it expects to move, up or down, and why.
const hypothesisPrefix = "Hypothesis:"

// hypothesis is the direction, up or down, that variant bead b's hypothesis
// expects measure, the tournament's, to move, and whether it names one: a
// line that starts hypothesisPrefix, in any case and under markdown's list
// or bold marks, whose claim before its because names measure and a
// direction. A hypothesis on another score is none: this bench cannot judge it.
func hypothesis(b bead, measure string) (string, bool) {
	for line := range strings.Lines(b.Description) {
		line = strings.ToLower(strings.ReplaceAll(strings.TrimLeft(line, " \t-*>#"), "*", ""))
		rest, ok := strings.CutPrefix(line, strings.ToLower(hypothesisPrefix))
		claim, _, because := strings.Cut(rest, "because")
		if !ok || !because || !strings.Contains(claim, strings.ToLower(measure)) {
			continue
		}
		claim = strings.Replace(claim, strings.ToLower(measure), "", 1)
		for _, w := range strings.FieldsFunc(claim, func(r rune) bool { return r == ' ' || r == ',' || r == '.' || r == ':' }) {
			switch w {
			case "up", "rises", "rise", "higher", "increases", "increase", "grows":
				return "up", true
			case dirDown, "falls", "fall", "lower", "decreases", "decrease", "drops", "drop", "reduces":
				return dirDown, true
			}
		}
	}
	return "", false
}

// hypothesisHeld is whether a variant's hypothesis held on its held-back score
// against the control's: moved its expected way by more than noise, the
// measure's weekly swing (0 when unknown), moved the opposite way, or did
// not move beyond noise. held is 1, -1 or 0 in that order.
func hypothesisHeld(expect string, ctl, got, noise float64) (string, int) {
	moved := round(got - ctl)
	if expect == dirDown {
		moved = -moved
	}
	switch {
	case moved > noise:
		return "its hypothesis held", 1
	case moved < -noise:
		return "its hypothesis did not hold: the score moved the opposite way", -1
	}
	return "its hypothesis did not hold: no change beyond the noise of " + figureText(noise), 0
}

// touches reports whether a file of changed, one a line, is or lies under one of paths.
func touches(changed string, paths []string) bool {
	for f := range strings.Lines(changed) {
		f = strings.TrimSpace(f)
		for _, p := range paths {
			p = strings.TrimSuffix(strings.TrimPrefix(p, "./"), "/")
			if f != "" && (f == p || strings.HasPrefix(f, p+"/")) {
				return true
			}
		}
	}
	return false
}

// letter is variant k's letter in the measurement: A, B, …
func letter(k int) string {
	const letters = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	if k < len(letters) {
		return letters[k : k+1]
	}
	return strconv.Itoa(k + 1)
}

// figureText is a score as the measurement prints it.
func figureText(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

// measurement is the comment the epic carries: each variant, what it
// changed and its two scores, the control's, who won and what shipped, and
// the near miss kept, variant keep, -1 with none.
func measurement(start time.Time, r tRow, b testBench, byID map[string]bead, scores []scored, ctl scored, win, keep int, shipped, unshipped string, noise float64) string {
	better := "higher"
	if b.direction == dirDown {
		better = "lower"
	}
	two := func(s scored) string {
		return figureText(s.plain) + " plain, " + figureText(s.held) + " held back"
	}
	var w strings.Builder
	fmt.Fprintf(&w, "%s measurement, tournament on %s (held-back cases, %s is better). Control: %s.", start.Format(time.DateOnly), r.measure, better, two(ctl))
	var deleted, keepOn, stop []string
	for k, v := range r.variants {
		s := scores[k]
		fmt.Fprintf(&w, " %s, %s: ", letter(k), byID[v.bead].Title)
		switch {
		case s.why != "":
			w.WriteString(s.why + ".")
		case k == win && s.earlier:
			w.WriteString("won in an earlier run, its worktree since removed.")
		case k == win && s.noise != "":
			w.WriteString(two(s) + ", wins; " + s.noise + ".")
		case k == win:
			w.WriteString(two(s) + ", wins.")
		case k == keep:
			w.WriteString(two(s) + ", but " + s.harm + "; its branch is kept for one more round.")
		case s.harm != "":
			w.WriteString(two(s) + ", but " + s.harm + ".")
		default:
			w.WriteString(two(s) + ".")
		}
		if s.restored && s.why == "" && !s.earlier {
			w.WriteString(" Its changes to the scorer were undone before it was scored.")
		}
		switch expect, ok := hypothesis(byID[v.bead], r.measure); {
		case s.why != "" || s.earlier:
		case !ok:
			w.WriteString(" It named no hypothesis.")
		default:
			said, held := hypothesisHeld(expect, ctl.held, s.held, noise)
			fmt.Fprintf(&w, " It expected %s; %s.", expect, said)
			if held > 0 {
				keepOn = append(keepOn, letter(k))
			} else {
				stop = append(stop, letter(k))
			}
		}
		if k != win && k != keep {
			deleted = append(deleted, letter(k))
		}
	}
	switch {
	case win < 0:
		w.WriteString(" The control won; nothing shipped.")
	case unshipped != "":
		fmt.Fprintf(&w, " %s did not ship: %s; its branch is kept.", letter(win), unshipped)
	default:
		fmt.Fprintf(&w, " Shipped: %s as %s.", letter(win), shipped)
	}
	if len(deleted) > 0 {
		fmt.Fprintf(&w, " Deleted: %s.", strings.Join(deleted, ", "))
	}
	w.WriteString("\nFor the code: " + implication(keepOn, stop) + "\n")
	return w.String()
}

// fileUnshipped files, under the health epic, one bead the sweep builds to
// ship v, the winner of r that sdlc ship refused for why, unless one is
// open; it is that bead's id.
func fileUnshipped(ctx context.Context, dir string, r *tRow, v tVariant, why string) (string, error) {
	epic, _, _, err := healthEpicIn(ctx, dir)
	if err != nil {
		return "", err
	}
	title := fmt.Sprintf("Tournament %s's winner %s ships as one PR", r.epic, v.bead)
	all, err := repoBeads(ctx, dir, true)
	if err != nil {
		return "", err
	}
	for i := range all {
		if all[i].Title == title && all[i].Status != statusClosed {
			return all[i].ID, nil
		}
	}
	tree := filepath.Join(dir, ".claude", "worktrees", v.branch)
	return commandIn(ctx, dir, "bd", "create", title, "--parent", epic, "-t", "task", "-p", "1", "--silent", "--description",
		fmt.Sprintf("## Goal\n\n%s won sdlc health's tournament %s on %s, but sdlc ship refused it: %s. Its branch, %s, is kept in %s. Fix what sdlc ship refused on that branch, then run sdlc ship --closes %s there.",
			v.bead, r.epic, r.measure, why, v.branch, tree, v.bead),
		"--acceptance", "One PR ships "+v.branch+" and closes "+v.bead)
}

// prNumber finds a PR's number in what sdlc ship printed.
var prNumber = regexp.MustCompile(`/pull/([0-9]+)`)

// shipWinner ships the winning variant b from its worktree through sdlc
// ship, as one PR titled by its bead, and is the PR's "#n".
func (h Health) shipWinner(ctx context.Context, dir string, b bead, branch string, r *tRow, s, ctl scored) (string, error) {
	tree := filepath.Join(dir, ".claude", "worktrees", branch)
	var body strings.Builder
	fmt.Fprintf(&body, "%s\n\nThe winner of sdlc health's tournament %s on %s: %s held back against the control's %s, and %s plain against %s.\n",
		strings.TrimSpace(b.Description), r.epic, r.measure, figureText(s.held), figureText(ctl.held), figureText(s.plain), figureText(ctl.plain))
	if cs := acceptance(b); len(cs) > 0 {
		body.WriteString("\n## Acceptance\n\n")
		for _, c := range cs {
			fmt.Fprintf(&body, "- %s\n", c)
		}
	}
	run, cancel := context.WithTimeout(ctx, variantLimit)
	defer cancel()
	// this binary is sdlc: an sdlc on PATH may be a stale link to a plugin
	// cache that has moved
	self := os.Getenv("SDLC_BIN") // a test's stand-in for the binary that is running
	if self == "" {
		var err error
		if self, err = os.Executable(); err != nil {
			return "", err
		}
	}
	// a variant's bead title may run past what a PR title holds
	cmd := exec.CommandContext(run, self, "ship", "--closes", b.ID, "--title", "feat: "+clip(b.Title, maxTitle)) //nolint:gosec // sdlc runs itself, as SDLC_BIN or its own path
	cmd.Dir, cmd.WaitDelay, cmd.Stdin = tree, time.Second, strings.NewReader(body.String())
	out, err := cmd.CombinedOutput()
	if err != nil {
		last := strings.TrimSpace(tail(strings.TrimSpace(string(out)), 1))
		if last == "" {
			last = err.Error()
		}
		return "", errors.New(strings.TrimSuffix(strings.TrimPrefix(last, "not shipped: "), "."))
	}
	m := prNumber.FindStringSubmatch(string(out))
	if m == nil {
		return "", errors.New("sdlc ship printed no PR")
	}
	return "#" + m[1], nil
}

// restoreTree adds back, from its branch, a variant's worktree that tidy
// removed while it was clean and idle: the branch holds its commits, and
// the scoring runs the bench in the worktree. It says whether tree is there.
func restoreTree(ctx context.Context, dir, tree, branch string) bool {
	if branch == "" {
		return false
	}
	_, err := commandIn(ctx, dir, "git", "worktree", "add", "-q", tree, branch)
	return err == nil && exists(tree)
}
