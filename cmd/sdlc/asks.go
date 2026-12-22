package main

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The ask check (R79): each week a reader that built none of the work reads
// what dk typed in a repo's main sessions beside its open epics, its beads
// and its merges, and names each ask nothing carries; a second reader
// confirms each, and each confirmed one is filed as a bead naming dk's words
// and the date.

// askDollars is the most one reader of the ask check may spend.
const askDollars = 1.0

// askTurnCut and askTurnsCut are the most of one of dk's turns, and of all
// of a repo's week of them, a reader is shown: the week's latest turns are kept.
const askTurnCut, askTurnsCut = 1500, 60_000

// askLabel marks a bead the ask check filed.
const askLabel = "dk-ask"

// dkTurn is one turn dk typed in a main session.
type dkTurn struct {
	at   time.Time
	text string
}

// dkAsk is one ask a reader says nothing carries.
type dkAsk struct {
	Title string `json:"title"`
	Words string `json:"words"`
	Date  string `json:"date"`
	Why   string `json:"why"`
}

// sessionsRoot is where Claude Code keeps its session transcripts.
func sessionsRoot() string {
	return filepath.Join(cmp.Or(os.Getenv("CLAUDE_CONFIG_DIR"), filepath.Join(os.Getenv("HOME"), ".claude")), "projects")
}

// notAlnum is what Claude Code turns to "-" in a session folder's name.
var notAlnum = regexp.MustCompile(`[^a-zA-Z0-9]`)

// dkTurns is what dk typed from since on in the main sessions run in the repo
// at dir or one of its .claude/worktrees, oldest first, and how many
// sessions held one. A headless session and sidechain, meta, compaction-summary and
// command lines are left out, as mnemd's session-reader condense leaves them out.
func dkTurns(dir string, since time.Time) ([]dkTurn, int) {
	enc := notAlnum.ReplaceAllString(realDir(dir), "-")
	folders, _ := filepath.Glob(filepath.Join(sessionsRoot(), "*"))
	var turns []dkTurn
	sessions := 0
	for _, f := range folders {
		if name := filepath.Base(f); name != enc && !strings.HasPrefix(name, enc+"--claude-worktrees-") {
			continue
		}
		files, _ := filepath.Glob(filepath.Join(f, "*.jsonl"))
		for _, file := range files {
			if fi, err := os.Stat(file); err != nil || fi.ModTime().Before(since) {
				continue
			}
			if got := sessionTurns(file, since); len(got) > 0 {
				turns = append(turns, got...)
				sessions++
			}
		}
	}
	slices.SortStableFunc(turns, func(a, b dkTurn) int { return a.at.Compare(b.at) })
	return turns, sessions
}

// sessionTurns is what dk typed from since on in the session at file; none
// when it is headless.
func sessionTurns(file string, since time.Time) []dkTurn {
	f, err := os.Open(file)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	var turns []dkTurn
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
	for sc.Scan() {
		var l struct {
			Type       string    `json:"type"`
			Entrypoint string    `json:"entrypoint"`
			Sidechain  bool      `json:"isSidechain"`
			Meta       bool      `json:"isMeta"`
			Compact    bool      `json:"isCompactSummary"`
			Timestamp  time.Time `json:"timestamp"`
			Message    struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(sc.Bytes(), &l) != nil {
			continue
		}
		if l.Entrypoint == "sdk-cli" {
			return nil // headless: no one typed in it
		}
		if l.Type != lineUser || l.Sidechain || l.Meta || l.Compact || l.Timestamp.Before(since) {
			continue
		}
		var texts []string
		var s string
		var blocks []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		switch {
		case json.Unmarshal(l.Message.Content, &s) == nil:
			texts = []string{s}
		case json.Unmarshal(l.Message.Content, &blocks) == nil:
			for _, b := range blocks {
				if b.Type == "text" {
					texts = append(texts, b.Text)
				}
			}
		}
		for _, t := range texts {
			t = strings.Join(strings.Fields(t), " ")
			if t == "" || strings.HasPrefix(t, "[Request interrupted") || strings.HasPrefix(t, "<") && !strings.HasPrefix(t, "<pasted") {
				continue // a command or hook echo, not a typed turn
			}
			turns = append(turns, dkTurn{l.Timestamp, clip(t, askTurnCut)})
		}
	}
	return turns
}

// askContext is what a reader of the ask check sees beside dk's turns: each
// open epic with its goal and its beads, every open bead and each closed in
// the last 30 days, and main's merges of the last 30 days.
func askContext(ctx context.Context, dir string, all []bead, now time.Time) string {
	var b strings.Builder
	kids := map[string][]bead{}
	for i := range all {
		if p := all[i].Parent; p != "" {
			kids[p] = append(kids[p], all[i])
		}
	}
	b.WriteString("OPEN EPICS, each with its goal and its beads:\n")
	for i := range all {
		e := &all[i]
		if e.Type != typeEpic || e.Status == statusClosed {
			continue
		}
		fmt.Fprintf(&b, "\n%s %s\n%s\n", e.ID, e.Title, clip(strings.TrimSpace(e.Description), 3000))
		for j := range kids[e.ID] {
			k := &kids[e.ID][j]
			fmt.Fprintf(&b, "  - %s [%s] %s\n", k.ID, k.Status, k.Title)
		}
	}
	b.WriteString("\nBEADS, open and closed in the last 30 days:\n")
	month := now.AddDate(0, 0, -30)
	for i := range all {
		x := &all[i]
		if closed, err := time.Parse(time.RFC3339Nano, x.ClosedAt); x.Status == statusClosed && (err != nil || closed.Before(month)) {
			continue
		}
		line := fmt.Sprintf("%s [%s] %s", x.ID, x.Status, x.Title)
		if slices.Contains(x.Labels, askLabel) {
			line += " — " + clip(strings.Join(strings.Fields(x.Description), " "), 300)
		}
		b.WriteString(line + "\n")
	}
	if ref := mainRef(ctx, dir); ref != "" {
		merges, _ := commandIn(ctx, dir, "git", "log", ref, "--first-parent", "--since=30.days", "--format=%ad %s", "--date=short")
		b.WriteString("\nMERGES TO MAIN in the last 30 days:\n" + merges + "\n")
	}
	return b.String()
}

// askTurnsText is turns as a reader is shown them, the latest kept within askTurnsCut.
func askTurnsText(turns []dkTurn) string {
	var lines []string
	size := 0
	for i := len(turns) - 1; i >= 0 && size < askTurnsCut; i-- {
		l := turns[i].at.Local().Format(time.DateOnly) + " DK: " + turns[i].text
		lines = append(lines, l)
		size += len(l)
	}
	slices.Reverse(lines)
	return strings.Join(lines, "\n")
}

const askReaderPrompt = `ASK READER. You did not build any of this work. Below are the turns dk typed this week in the main Claude Code sessions of the repo %s, each with its date, and then the repo's open epics with their goals and beads, its beads and its merges to main.

Name each thing dk asked for in these turns, and each clause of an open epic's goal, that no bead, open or closed, and no merge carries. A bead carries an ask when building it as written would give dk what he asked for; a bead that covers only part of the ask does not carry the rest. Leave out: a question he asked and had answered, a one-off task done in the session itself (a lookup, a message, a fix that merged), an ask he dropped or reversed later in the week, and anything about another repo.

Answer with a JSON array and nothing after it, [] when every ask is carried:
[{"title":"what will be true once it is built, 80 characters or fewer","words":"dk's words, quoted exactly from one turn, or the clause quoted exactly from the open epic's goal","date":"YYYY-MM-DD of that turn, or of the latest turn for an epic's clause","why":"what bead or merge comes closest and what it leaves out"}]

DK'S TURNS:
%s

%s`

const askConfirmPrompt = `ASK CONFIRMER. A reader said each numbered ask below, from dk's turns this week or an open epic's goal in the repo %s, is carried by no bead and no merge. Check each against dk's turns and the repo's epics, beads and merges that follow. An ask stands when its words are, as quoted, in one of dk's turns, which asked for it and was not dropped later, or in an open epic's goal, and no bead or merge listed carries it. Answer with a JSON array of the numbers that stand and nothing after it, [] when none does.

ASKS:
%s

DK'S TURNS:
%s

%s`

// asks runs the ask check in each repo with beads where dk typed in a main
// session in the last --days, and files a bead for each confirmed ask nothing
// carries; spent is what the run has spent.
func (h Health) asks(ctx context.Context, out io.Writer, start time.Time, spent *float64, most *float64) {
	repos, _ := h.repos()
	since := start.AddDate(0, 0, -h.Days)
	for _, dir := range repos {
		if !exists(filepath.Join(dir, ".beads")) {
			continue
		}
		turns, sessions := dkTurns(dir, since)
		if len(turns) == 0 {
			continue // no main session this week: nothing to read, nothing said
		}
		read := "read " + plural(sessions, "main session")
		if h.DryRun {
			*most += 2 * askDollars
			h.say(out, start, dir, fmt.Sprintf("asks: would %s (up to $%.2f)", read, 2*askDollars))
			continue
		}
		if left := h.reviewDollars() - *spent; left < 2*askDollars {
			h.say(out, start, dir, fmt.Sprintf("asks: not read, $%.2f of the review cap left", left))
			continue
		}
		line, cost := h.askRepo(ctx, dir, turns, start)
		*spent += cost
		h.say(out, start, dir, fmt.Sprintf("asks: %s; %s ($%.2f)", read, line, cost))
	}
}

// askRepo reads dk's turns in the repo at dir, confirms what the reader
// found and files each confirmed ask no bead holds; it says what it did.
func (h Health) askRepo(ctx context.Context, dir string, turns []dkTurn, start time.Time) (string, float64) {
	all, err := repoBeads(ctx, dir, true)
	if err != nil {
		return "nothing filed: beads not read: " + err.Error(), 0
	}
	name, said, around := filepath.Base(dir), askTurnsText(turns), askContext(ctx, dir, all, start)
	var found []dkAsk
	cost, err := askJSON(ctx, reviewDefault, fmt.Sprintf(askReaderPrompt, name, said, around), &found)
	if err != nil {
		return "nothing filed: the reader failed: " + err.Error(), cost
	}
	if len(found) == 0 {
		return "0 filed: every ask is carried", cost
	}
	var list strings.Builder
	for i, a := range found {
		fmt.Fprintf(&list, "%d. %s\n   dk, %s: %q\n   %s\n", i, a.Title, a.Date, a.Words, a.Why)
	}
	var stands []int
	c, err := askJSON(ctx, reviewDefault, fmt.Sprintf(askConfirmPrompt, name, list.String(), said, around), &stands)
	cost += c
	if err != nil {
		return "nothing filed: the confirmer failed: " + err.Error(), cost
	}
	titles := map[string]bool{}
	for i := range all {
		titles[sameTitle(all[i].Title)] = true
	}
	var made, notFiled []string
	carried := len(found)
	for _, i := range slices.Compact(slices.Sorted(slices.Values(stands))) {
		if i < 0 || i >= len(found) {
			continue
		}
		a := found[i]
		title := clip(strings.TrimSpace(a.Title), 80)
		if title == "" || strings.TrimSpace(a.Words) == "" {
			carried--
			notFiled = append(notFiled, fmt.Sprintf("not filed (no title or words): ask %d", i))
			continue // a confirmed ask the reader gave no title or words is a fault, not carried
		}
		if titles[sameTitle(title)] || askFiled(all, a.Words) {
			continue // a bead already holds it: this week's earlier run filed it
		}
		titles[sameTitle(title)] = true
		carried--
		body := fmt.Sprintf("## Goal\n\ndk asked, %s: %q\n\nNo bead or merge carried it: %s\n\nFound by: sdlc health's ask check, %s", a.Date, strings.TrimSpace(a.Words), a.Why, start.Format(time.DateOnly))
		id, err := commandIn(ctx, dir, "bd", "create", "--title="+title, "-t", "task", "-p", "2", "--labels", askLabel, "--silent", "--description", body)
		if err != nil {
			why := err.Error()
			if x, ok := errors.AsType[*exec.ExitError](err); ok {
				why = exitWhy(x) // not the command: its body, newlines and all, would break the log line
			}
			notFiled = append(notFiled, "not filed ("+why+"): "+title)
			continue
		}
		made = append(made, id)
		all = append(all, bead{ID: id, Title: title, Description: body})
	}
	line := "0 filed"
	if len(made) > 0 {
		line = fmt.Sprintf("%d filed (%s)", len(made), strings.Join(made, ", "))
	}
	if carried > 0 {
		line += fmt.Sprintf(", %d found carried", carried)
	}
	return strings.Join(append([]string{line}, notFiled...), ", "), cost
}

// askFiled reports whether a bead's body already quotes words, as the ask
// check writes them, case and spacing ignored.
func askFiled(all []bead, words string) bool {
	q := sameTitle(fmt.Sprintf("%q", strings.TrimSpace(words)))
	for i := range all {
		if strings.Contains(sameTitle(all[i].Description), q) {
			return true
		}
	}
	return false
}

// askFiledCount reads "; 2 filed (app-x1, app-x2)" in an ask check's line.
var askFiledCount = regexp.MustCompile(`; (\d+) filed(?: \(([^)]*)\))?`)

// askLines is, for each repo the ask check read in the 7 days up to day,
// the beads it filed in them all, "<repo> asks: 1 filed this week (app-x1)",
// or "<repo> asks: 0 filed this week: every ask is carried"; the newest
// line that failed to read or to file is added, so a fault is never read as
// every ask carried.
func askLines(day time.Time) []string {
	type week struct {
		read  bool
		n     int
		ids   []string
		fault string
	}
	weeks := map[string]week{}
	for _, l := range readLines(healthLogFile()) {
		if len(l) != 3 || !strings.HasPrefix(l[2], "asks: ") {
			continue
		}
		d, err := time.Parse(time.DateOnly, l[0])
		if err != nil || d.After(day) || day.Sub(d) >= 7*24*time.Hour { // last Sunday's run is 8 days back: not this week's
			continue
		}
		wk := weeks[l[1]]
		m := askFiledCount.FindStringSubmatch(l[2])
		if m == nil || strings.Contains(l[2], "not filed (") {
			wk.fault = strings.TrimPrefix(l[2], "asks: ") // the newest fault is shown
		}
		if m == nil {
			weeks[l[1]] = wk
			continue
		}
		n, _ := strconv.Atoi(m[1])
		wk.read, wk.n = true, wk.n+n
		if m[2] != "" {
			wk.ids = append(wk.ids, m[2])
		}
		weeks[l[1]] = wk
	}
	lines := make([]string, 0, len(weeks))
	for _, dir := range slices.Sorted(maps.Keys(weeks)) {
		wk := weeks[dir]
		var line string
		switch {
		case !wk.read:
			line = "asks: " + wk.fault
		case wk.n == 0 && wk.fault == "":
			line = "asks: 0 filed this week: every ask is carried"
		case wk.n == 0:
			line = "asks: 0 filed this week"
		default:
			line = fmt.Sprintf("asks: %d filed this week (%s)", wk.n, strings.Join(wk.ids, ", "))
		}
		if wk.read && wk.fault != "" {
			line += "; then " + wk.fault
		}
		lines = append(lines, filepath.Base(dir)+" "+line)
	}
	return lines
}
