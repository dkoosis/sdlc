package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// labelTestBench labels an epic that builds or repairs a measure's test
// bench (R66). Unlike a tournament's, its beads are Bruce's to build.
const labelTestBench = "test-bench"

// betRepaired is the state of a bet not held once a repaired test bench
// passed its checks: the broken mark is cleared.
const betRepaired = "repaired"

// meta is the string metadata key of b, "" when it has none.
func meta(b *bead, key string) string {
	s, _ := b.Metadata[key].(string)
	return s
}

// openBenchEpic is the open test-bench epic on measure in the repo at dir,
// nil when none.
func openBenchEpic(ctx context.Context, dir, measure string) *bead {
	all, err := repoBeads(ctx, dir, false)
	if err != nil {
		return nil
	}
	es := benchEpics(all)
	for i := range es {
		if meta(&es[i], "measure") == measure {
			return &es[i]
		}
	}
	return nil
}

// benchWaits is why the open test-bench epic e holds back its measure's
// tournament at now: which run judges the bench, when that run is next, and
// what it still waits for (R66).
func benchWaits(e *bead, now time.Time) string {
	why := fmt.Sprintf("its test bench is not yet accepted, %s, which the weekly run judges, not the nightly, next %s",
		e.ID, weeklyAt.last(now).AddDate(0, 0, 7).Format("01-02"))
	if meta(e, "bad") == "" || meta(e, "good") == "" {
		why += ", once the epic names its bad and good states"
	}
	return why
}

// benchEpics is each open test-bench epic among all.
func benchEpics(all []bead) []bead {
	var es []bead
	for i := range all {
		if b := all[i]; b.Type == typeEpic && b.Status != statusClosed && slices.Contains(b.Labels, labelTestBench) {
			es = append(es, b)
		}
	}
	return es
}

// brokenBets is each bet in repo not held on measure: each marks its test
// bench broken.
func brokenBets(bets []bet, repo, measure string) []*bet {
	var at []*bet
	for i := range bets {
		if b := &bets[i]; b.repo == repo && b.measure == measure && strings.HasPrefix(b.state, betNotHeld) {
			at = append(at, b)
		}
	}
	return at
}

// testBenches judges each open test-bench epic in the repo at dir whose
// builder named its bad and good states; starts one on each measure of worse
// when its reading names no test bench or one marked broken and none is
// open on it; and starts Bruce on each open one that holds a bead to build,
// under the week's tournament spend (R66). It is a line for each.
func (h Health) testBenches(ctx context.Context, dir string, worse []worstReading, start time.Time) []string {
	all, err := repoBeads(ctx, dir, false)
	if err != nil {
		return []string{"North Star: no test bench judged or started: its beads cannot be read: " + err.Error() + "."}
	}
	var lines []string
	open := map[string]string{} // measure to its open epic
	es := benchEpics(all)
	for i := range es {
		e := &es[i]
		if meta(e, "bad") != "" && meta(e, "good") != "" {
			line, accepted := h.judgeBench(ctx, dir, e, start)
			if line != "" {
				lines = append(lines, line)
			}
			if accepted {
				continue
			}
		}
		open[meta(e, "measure")] = e.ID
	}
	bets, err := readBets()
	if err != nil && len(worse) > 0 {
		return append(lines, "North Star: no test bench started: the bets cannot be read: "+err.Error()+".")
	}
	for _, w := range worse {
		measure, bench := w.fields[0], strings.TrimSpace(w.fields[6])
		broken := brokenBets(bets, realDir(dir), measure)
		if bench == "" || strings.HasPrefix(bench, "broken") || len(broken) > 0 {
			if id, ok := open[measure]; ok {
				lines = append(lines, fmt.Sprintf("North Star: no second test bench epic on %s: %s is open.", measure, id))
			} else {
				var winner *bet
				if len(broken) > 0 {
					winner = broken[len(broken)-1]
				}
				line, epic := h.startBenchEpic(ctx, dir, measure, bench != "", winner)
				lines = append(lines, line)
				if epic != "" {
					open[measure] = epic
					all, _ = repoBeads(ctx, dir, false) // its first bead
				}
			}
		}
	}
	if h.DryRun {
		return lines
	}
	measures := make([]string, 0, len(open))
	for m := range open {
		measures = append(measures, m)
	}
	slices.Sort(measures)
	for _, m := range measures {
		if line := h.benchBruce(ctx, dir, open[m], all, start); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// startBenchEpic makes an epic to build measure's test bench, or repair it
// when repair, and its first bead; winner is the bet not held that marked it
// broken, nil when the reading did. It is the line and the epic, "" when
// none was made.
func (h Health) startBenchEpic(ctx context.Context, dir, measure string, repair bool, winner *bet) (string, string) {
	no := func(why string) (string, string) {
		return fmt.Sprintf("North Star: no test bench epic on %s: %s.", measure, why), ""
	}
	if h.DryRun {
		return fmt.Sprintf("North Star: would start an epic to build or repair the test bench of %s.", measure), ""
	}
	nug, err := northStarID(ctx, dir)
	if err != nil {
		return no(err.Error())
	}
	md := map[string]string{"charter": nug, "measure": measure}
	check := ""
	if winner != nil {
		md["winner"] = winner.commit
		rows, _ := readTournaments()
		for _, r := range rows {
			if r.repo == winner.repo && r.epic == winner.epic {
				md["control"] = r.commit
			}
		}
		check = fmt.Sprintf("\n\nIt is repaired, not built: the winner of %s's tournament %s, commit %s, was reverted when the live reading did not hold. sdlc health shows the repaired test bench that commit and the control, commit %s, and the winner must score no better.", winner.pr, winner.epic, md["winner"], md["control"])
	}
	raw, err := json.Marshal(md)
	if err != nil {
		return no(err.Error())
	}
	verb := "build"
	if repair {
		verb = "repair"
	}
	epic, err := commandIn(ctx, dir, "bd", "create", "Test bench for "+measure+" tells a known bad state from a known good one", "-t", "epic", "-p", "2",
		"--labels", labelTestBench, "--metadata", string(raw), "--silent", "--description",
		"## Goal\n\nsdlc health starts this epic to "+verb+" the test bench of the North Star measure "+measure+", in place of a tournament, and accepts it only when it scores a known bad state worse than a known good one (R66)."+check+"\n\nNorth Star measure: "+measure)
	if err != nil {
		return no("its epic was not made: " + err.Error())
	}
	_, err = commandIn(ctx, dir, "bd", "create", "The test bench for "+measure+" scores real past cases and names a bad and a good state", "-t", "task", "-p", "2",
		"--parent", epic, "--silent", "--description", benchAsk(epic, measure, verb)+check, "--acceptance",
		"make northstar-readings names the test bench in "+measure+"'s seventh field, and the epic's bad and good metadata name two commits it scores apart")
	if err != nil {
		_, _ = commandIn(ctx, dir, "bd", "close", epic, "--reason", "sdlc health: its first bead was not made: "+err.Error())
		return no("its first bead was not made: " + err.Error())
	}
	if repair {
		return fmt.Sprintf("North Star: %s's test bench is marked broken; started %s to repair it.", measure, epic), epic
	}
	return fmt.Sprintf("North Star: %s has no test bench; started %s to build one.", measure, epic), epic
}

// benchAsk is the first bead's goal: what a test bench must hold, and how
// sdlc health runs it.
func benchAsk(epic, measure, verb string) string {
	return "## Goal\n\n" + strings.ToUpper(verb[:1]) + verb[1:] + " the test bench of the North Star measure " + measure + ", which sdlc health scores tournaments on (R64, R66). It holds:\n\n" +
		"- a fixed set of real past cases;\n" +
		"- a part of them held back at a path outside the repo, which its command prints with HELD_PATH=1 and scores with HELD=1;\n" +
		"- a scorer: the command make northstar-readings prints as " + measure + "'s seventh field, whose last number is the score of the setup in the folder STATE names, else of the folder it runs in;\n" +
		"- a way to add new real cases;\n" +
		"- with CASES_PATH=1 the command prints where its cases live, and with BENCH_PATHS=1 each path its command, scorer and cases live in;\n" +
		"- one known bad past state and one known good one, commits the scorer must tell apart: bd update " + epic + " --set-metadata bad=<commit> --set-metadata good=<commit>.\n\n" +
		"Cases that hold dk's words or a client's name stay in the vault or local state. When the cases sit in a public repo and hold nothing private, say so: bd update " + epic + " --set-metadata cases=public; else sdlc health refuses the test bench."
}

// judgeBench runs epic e's test bench on its named states once the readings
// name it: accepted when its cases are not in a public repo unmarked, it
// scores the bad state worse than the good, and, for a repair, the reverted
// winner no better than the control. Accepted clears the broken mark and
// closes the epic; a check that fails files one bead saying which. It is
// the line, "" when the readings name no test bench yet.
func (h Health) judgeBench(ctx context.Context, dir string, e *bead, start time.Time) (string, bool) {
	measure := meta(e, "measure")
	notAccepted := func(why string) (string, bool) {
		return fmt.Sprintf("North Star: test bench for %s not accepted: %s.", measure, why), false
	}
	failed := func(line, why string) (string, bool) { // a check the test bench failed, for its builder to mend
		if h.DryRun {
			return line, false
		}
		id, err := benchBead(ctx, dir, e, measure, why)
		if err != nil {
			return line + " Its bead was not filed: " + err.Error() + ".", false
		}
		return line + " " + id + " says which check failed.", false
	}
	benches, at, err := h.benchesAt(ctx, dir, measure)
	if err != nil {
		return notAccepted(err.Error())
	}
	if at < 0 {
		return "", false
	}
	tb := benches[at]
	out, err := benchRun(ctx, dir, tb.command, h.BenchLimit, "CASES_PATH=1")
	if err != nil {
		return notAccepted("its cases path cannot be read: " + err.Error())
	}
	cases := strings.TrimSpace(out)
	if cases == "" {
		return notAccepted("it prints no cases path")
	}
	if !filepath.IsAbs(cases) {
		cases = filepath.Join(dir, cases)
	}
	if top := gitTop(ctx, cases); top != "" {
		raw, err := commandIn(ctx, top, "gh", "repo", "view", "--json", "visibility")
		var v struct {
			Visibility string `json:"visibility"`
		}
		if err == nil {
			err = json.Unmarshal([]byte(raw), &v)
		}
		if err != nil {
			return notAccepted("gh did not say whether " + filepath.Base(top) + " is public: " + err.Error())
		}
		if strings.EqualFold(v.Visibility, "public") && meta(e, "cases") != "public" {
			why := fmt.Sprintf("its cases are in %s, a public repo, and its epic does not mark them public", filepath.Base(top))
			return failed(fmt.Sprintf("North Star: test bench for %s refused: %s.", measure, why), why)
		}
	}
	if h.DryRun {
		return fmt.Sprintf("North Star: would judge the test bench for %s.", measure), false
	}
	score := func(commit string) (float64, error) {
		tree := filepath.Join(dir, ".claude", "worktrees", e.ID+"-state")
		_, _ = commandIn(ctx, dir, "git", "worktree", "remove", "--force", tree) // one a crashed run left
		if _, err := commandIn(ctx, dir, "git", "worktree", "add", "-q", "--detach", tree, commit); err != nil {
			return 0, fmt.Errorf("%s cannot be checked out: %w", commit, err)
		}
		defer func() { _, _ = commandIn(ctx, dir, "git", "worktree", "remove", "--force", tree) }()
		out, err := h.scoringRun(ctx, realDir(dir), dir, tb.command, false, start, "STATE="+tree)
		if err != nil {
			return 0, fmt.Errorf("it did not score %s: %w", commit, err)
		}
		all := scoreNumber.FindAllString(out, -1)
		if len(all) == 0 {
			return 0, fmt.Errorf("it printed no number for %s", commit)
		}
		return strconv.ParseFloat(all[len(all)-1], 64)
	}
	bad, good := meta(e, "bad"), meta(e, "good")
	badScore, err := score(bad)
	var goodScore float64
	if err == nil {
		goodScore, err = score(good)
	}
	if err != nil {
		return notAccepted(err.Error())
	}
	if against(tb.direction, goodScore, badScore) <= 0 {
		why := fmt.Sprintf("it scores the bad state %s at %s, no worse than the good %s at %s", bad, figureText(badScore), good, figureText(goodScore))
		return failed(fmt.Sprintf("North Star: test bench for %s not accepted: %s.", measure, why), why)
	}
	if winner, control := meta(e, "winner"), meta(e, "control"); winner != "" {
		if control == "" {
			return notAccepted("the reverted winner " + winner + "'s control is not known, so the repair cannot be checked")
		}
		w, err := score(winner)
		var c float64
		if err == nil {
			c, err = score(control)
		}
		if err != nil {
			return notAccepted(err.Error())
		}
		if against(tb.direction, c, w) < 0 {
			why := fmt.Sprintf("it scores the reverted winner %s at %s, better than the control %s at %s", winner, figureText(w), control, figureText(c))
			return failed(fmt.Sprintf("North Star: test bench for %s not accepted: %s.", measure, why), why)
		}
	}
	line := fmt.Sprintf("North Star: test bench for %s accepted: it scores %s at %s and %s at %s.", measure,
		setupOf(ctx, dir, bad, start), figureText(badScore), setupOf(ctx, dir, good, start), figureText(goodScore))
	bets, err := readBets()
	if err != nil {
		return notAccepted("the bets cannot be read, so its broken mark stays: " + err.Error())
	}
	if at := brokenBets(bets, realDir(dir), measure); len(at) > 0 {
		for _, b := range at {
			b.state = betRepaired + strings.TrimPrefix(b.state, betNotHeld)
		}
		if err := writeBets(bets); err != nil {
			return notAccepted("its broken mark was not cleared: " + err.Error())
		}
	}
	if _, err := commandIn(ctx, dir, "bd", "close", "--force", e.ID, "--reason", "sdlc health accepted its test bench: "+strings.TrimPrefix(line, "North Star: ")); err != nil {
		line += " Its epic was not closed: " + err.Error() + "."
	}
	return line, true
}

// setupOf names the setup at commit for dk: "today's" when it was made on
// start's day, else "the setup of" its day.
func setupOf(ctx context.Context, dir, commit string, start time.Time) string {
	day, err := commandIn(ctx, dir, "git", "log", "-1", "--format=%as", commit)
	switch {
	case err != nil:
		return "the setup of " + commit
	case day == runDay(start).Format(time.DateOnly):
		return "today's"
	}
	if d, err := time.Parse(time.DateOnly, day); err == nil {
		return "the setup of " + d.Format("01-02")
	}
	return "the setup of " + commit
}

// gitTop is the top of the git repo holding path, or its nearest folder
// that exists, "" when it is in none.
func gitTop(ctx context.Context, path string) string {
	for p := path; ; p = filepath.Dir(p) {
		if fi, err := os.Stat(p); err == nil && fi.IsDir() {
			top, err := commandIn(ctx, p, "git", "rev-parse", "--show-toplevel")
			if err != nil {
				return ""
			}
			return top
		}
		if p == filepath.Dir(p) {
			return ""
		}
	}
}

// benchBead files the one open bead under e saying which check its test
// bench failed, and is its id; an open one already filed is kept.
func benchBead(ctx context.Context, dir string, e *bead, measure, why string) (string, error) {
	title := "The test bench for " + measure + " passes sdlc health's check"
	all, err := repoBeads(ctx, dir, false)
	if err != nil {
		return "", err
	}
	for i := range all {
		if all[i].Parent == e.ID && all[i].Title == title {
			_, err := commandIn(ctx, dir, "bd", "comments", "add", all[i].ID, "sdlc health: "+why+".")
			return all[i].ID, err
		}
	}
	return commandIn(ctx, dir, "bd", "create", title, "-t", "task", "-p", "2", "--parent", e.ID, "--silent", "--description",
		"## Goal\n\nsdlc health ran the test bench of "+measure+" and did not accept it: "+why+". Mend the test bench, or name other states, so the check passes (R66).",
		"--acceptance", "sdlc health's next run accepts the test bench for "+measure)
}

// benchBruce starts Bruce on test-bench epic id when it holds a bead to
// build and no sweep runs in the repo, while the week's tournament spend
// covers his cap; his cost counts under it. It is the line, "" when there
// is nothing to build.
func (h Health) benchBruce(ctx context.Context, dir, id string, all []bead, start time.Time) string {
	if !slices.ContainsFunc(all, func(b bead) bool { return b.Parent == id && buildable(all, b) }) {
		return ""
	}
	not := func(why string) string { return fmt.Sprintf("North Star: Bruce not started on %s: %s.", id, why) }
	if err := sweepBusy(ctx, dir); err != nil {
		return not(err.Error())
	}
	spent := tournamentSpent(start)
	if h.Tournament-spent < h.Bruce {
		return not(fmt.Sprintf("$%.2f of this week's $%.2f for tournaments is left, under his $%.2f cap", h.Tournament-spent, h.Tournament, h.Bruce))
	}
	cost, log, err := h.runBruce(ctx, dir, filepath.Base(filepath.Dir(dir))+"-"+filepath.Base(dir)+"-"+id, id, h.Tournament-spent-h.Bruce, start)
	addTournamentSpent(start, cost)
	switch {
	case err != nil && log == "":
		return not(err.Error())
	case err != nil:
		return fmt.Sprintf("North Star: Bruce started on %s, failed (%v), see %s ($%.2f).", id, err, log, cost)
	}
	return fmt.Sprintf("North Star: Bruce started on %s ($%.2f).", id, cost)
}
