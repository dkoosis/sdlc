package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// builder is the headless session a sweep builds with, given its prompt on
// stdin, on the model --builder names: opus unless dk names fable, which
// costs too much for every bead, or sonnet or haiku (sdlc-sow.24). It prints one JSON
// event a line as it works and takes --max-budget-usd (claude -p --help). A
// triage run's tools let it change beads and no code.
func (s Sweep) builder(ctx context.Context) ([]string, error) {
	settings, err := sdlcOnly(ctx)
	if err != nil {
		return nil, err
	}
	mode := []string{"--permission-mode", "bypassPermissions"}
	if s.triage { // it changes beads only, so its tools forbid code (R48)
		mode = slices.Concat([]string{"--allowedTools"}, triageTools, []string{"--disallowedTools", "Edit", "Write", "NotebookEdit", "Bash(git push:*)"})
	}
	return claudeArgv(settings, s.Builder, s.Dollars, mode...), nil
}

// noBudget is the dollars of a run claudeArgv gives no --max-budget-usd.
const noBudget = -1

// claudeArgv is every headless claude sdlc starts: claude -p with flags,
// printing one JSON event a line, with no MCP servers and settings' plugins, on model,
// and under a cap of dollars unless it is noBudget.
func claudeArgv(settings, model string, dollars float64, flags ...string) []string {
	argv := slices.Concat([]string{"claude", "-p"}, flags, []string{"--output-format", "stream-json", "--verbose",
		"--strict-mcp-config", "--settings", settings, "--model", model})
	if dollars != noBudget {
		argv = append(argv, "--max-budget-usd", strconv.FormatFloat(dollars, 'f', 2, 64))
	}
	return argv
}

// ran is what one headless run did: narrate's reading of it, its cost, and
// why it failed.
type ran struct {
	result string
	took   time.Duration
	cost   float64
	capped bool // it reached its cost cap
	err    error
}

// runCost is what a bead's runs took and cost: the builder's own spend, and
// its reviews', which is every model read but the builder's (reviewCost).
type runCost struct {
	took           time.Duration
	build, reviews float64
}

func (c runCost) total() float64 { return c.build + c.reviews }

// String is c as a sweep's line ends, one total and its two parts when a read
// was paid for: " (49m12s, $12.91: build $5.05, reviews $7.86)"; "" when
// it cost nothing. builderTook matches it.
func (c runCost) String() string {
	if c.total() == 0 {
		return ""
	}
	said := fmt.Sprintf(" (%s, $%.2f", c.took.Round(time.Second), c.total())
	if c.reviews > 0 {
		said += fmt.Sprintf(": build $%.2f, reviews $%.2f", c.build, c.reviews)
	}
	return said + ")"
}

// on is said with c at its end, unless said gives it already.
func (c runCost) on(said string) string {
	if strings.Contains(said, c.String()) {
		return said
	}
	return said + c.String()
}

// runLogged makes log's folder, creates log and runs argv in dir with prompt
// on stdin, its output to log, through wrap when wrap is not nil, and what it
// says narrated to out. A run that printed no result is priced from its log.
// The error says why the log or wrap failed, and then nothing ran.
func runLogged(ctx context.Context, dir, log string, argv []string, prompt string, out io.Writer, wrap func(io.Writer) (io.Writer, error)) (ran, error) {
	_ = os.MkdirAll(filepath.Dir(log), 0o755) // Create says why if it failed
	f, err := os.Create(log)
	if err != nil {
		return ran{}, err
	}
	defer func() { _ = f.Close() }()
	var into io.Writer = f
	if wrap != nil {
		if into, err = wrap(f); err != nil {
			return ran{}, err
		}
	}
	var r ran
	start := time.Now() // not the result's duration_ms: each turn after a background task reports only its own
	r.result, r.cost, r.err = headless(ctx, dir, argv, prompt, into, out)
	r.took = time.Since(start)
	r.capped = hitCostCap(log)
	if r.cost == 0 { // a run that was stopped printed no result; price what it used
		r.cost = usageCost(log)
	}
	return r, nil
}

// sdlcOnly is the --settings a headless claude starts with: sdlc's own
// plugins only, and those whose id starts with one of also, and with --strict-mcp-config no MCP servers. The others'
// hooks and skills cost it some 8k tokens it does not use (sdlc-fq8). When
// it cannot read the plugin list, it says so, and no claude starts with them all.
func sdlcOnly(ctx context.Context, also ...string) (string, error) {
	have, err := installedPlugins(ctx, startedIn())
	if err != nil {
		return "", err
	}
	off := map[string]bool{}
	for id, p := range have {
		if p.Enabled && !strings.HasSuffix(id, "@sdlc") && !slices.ContainsFunc(also, func(a string) bool { return strings.HasPrefix(id, a) }) {
			off[id] = false
		}
	}
	settings, err := json.Marshal(map[string]any{"enabledPlugins": off})
	if err != nil {
		return "", err
	}
	return string(settings), nil
}

// triageTools is what a triage run may use: read anything, change beads,
// and read git and GitHub; Edit, Write and git push are denied besides.
var triageTools = []string{"Read", "Grep", "Glob", "Bash(bd:*)", "Bash(sdlc status:*)", "Bash(sdlc object:*)", "Bash(git log:*)", "Bash(git show:*)", "Bash(git diff:*)", "Bash(git status:*)", "Bash(gh pr view:*)"}

// event is a line of the builder's output: an assistant event carries what
// it says between tool calls, and the last, the result, its answer and
// what it cost (field names read from a run on 2026-10-03).
type event struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"` // how it ended, in the result event
	Message struct {
		Content []part `json:"content"`
	} `json:"message"`
	Result string   `json:"result"`         // what it answered, in the result event
	Cost   *float64 `json:"total_cost_usd"` // null when the builder cannot say
}

// narrate prints the first line of each thing the builder says, dimmed, as
// it says it; tool calls are too many to show. It returns its answer and what
// it cost, by its last result; an unknown cost counts 0.
func narrate(stream io.Reader, out io.Writer) (result string, cost float64) {
	sc := bufio.NewScanner(stream)
	sc.Buffer(nil, 64<<20)
	for sc.Scan() {
		var e event
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		for i := range e.Message.Content {
			c := &e.Message.Content[i]
			line, _, _ := strings.Cut(strings.TrimSpace(c.Text), "\n") // whole: a clipped line hides what the builder decided
			if e.Type == lineAssistant && c.Type == blockText && line != "" {
				_ = write(out, "  "+bannerStyle().dim(line)+"\n") // the closing line still prints
			}
		}
		if e.Type == "result" {
			result = e.Result
			if e.Cost != nil {
				cost = *e.Cost
			}
		}
	}
	_, _ = io.Copy(io.Discard, stream) // a line too long to scan must not block the builder
	return result, cost
}

// buildPrompt is what a builder is told: one bead, through to its PR, with
// no one to ask, and terms, the project's terms as termsPrompt lists them.
// stopped is the note keep left when a limit stopped the bead's last
// builder, "" when none did, so this one goes on from that builder's work.
// limits is limitsPrompt of the run's time and dollar caps. tests are the
// repo's stated tests, which name how it runs one test; none names Go's.
func buildPrompt(b bead, stopped, terms, limits string, tests ...statedTest) string {
	if stopped != "" {
		stopped = "An earlier builder was stopped before it finished. Its work is committed on the bead's branch, which sdlc start takes up: read what it did there and go on from it. Its note: " + stopped + "\n"
	}
	replayed := ""
	if cmd, _ := replayOf(b); cmd != "" {
		replayed = " Its replay, `" + cmd + "`, is not yours to run: after you ship, the sweep runs it on the PR with its own time limit and merges the PR only when it meets the criteria. Test the code without it."
	}
	return "Build bead " + b.ID + " (" + b.Title + ") through to its PR. No one is watching, so ask no questions.\n" + stopped + limits +
		"1. Start it: sdlc start " + b.ID + ". It prints the bead, claims it and makes its branch from origin/main in the worktree whose path it prints; work there.\n" +
		"2. Before you edit, gather what the bead needs in as few turns as you can: put independent reads and searches in one command or in parallel tool calls, read a function by grep -n -A or sed -n on its lines rather than a whole file with cat, and trim test output to what failed (tail, grep FAIL). Each turn resends the whole context, so cost grows with the square of the turns (sdlc-wquq.3). " +
		"Write the tests its acceptance criteria name, then the code, until they pass. While you work, " + ownTests(tests) + " " +
		"When a criterion's letter and the bead's Goal conflict, serve the Goal, say so in the PR body, and ship with --despite '<the clause>: <why>'. " +
		"Test at the highest boundary that proves the behaviour: the binary's run(), else the exported API. " +
		"Test an internal function only for a parser, an injected fault or a race. " +
		"Add a case to a boundary test before adding a test. " +
		"Each fake of an external system has a contract test against the real thing, or a stated reason it cannot." + replayed + "\n" +
		shipStep(b.ID) +
		"4. If it cannot be built without a decision from dk, build nothing; add a comment saying what is needed: bd comments add " + b.ID + " \"…\". " +
		"A claim in it that something does not exist (a file, a feed, an API, an account) names where you looked, as checked at <the source you read>; one you could not check at its source begins unchecked:, so no one splits the bead or asks dk on it unread (sdlc-02ei).\n" +
		"5. If it has no code left to write and waits only on an action outside this repo, such as a vault pass or dk's tick, build nothing; defer it to the day that action is due, so no builder is launched on it before then: bd defer " + b.ID + " --until <YYYY-MM-DD> --reason \"<what it waits on>\". A claim in the reason that something does not exist follows step 4's rule.\n" +
		followUpStep(b.ID) +
		faultStep(b.ID) +
		objectStep(b.ID) +
		"Leave no uncommitted changes.\n" + terms
}

// followUpStep is the line of buildPrompt that says how a builder files a
// bead for work that must come after bead id, so that no sweep starts it
// early: bd ready lists a bead linked only by discovered-from (sdlc-0353).
func followUpStep(id string) string {
	return "File a bead only for work someone waits for: fix a small fault you find in this PR, and drop an improvement no one asked for. If that work must follow this bead, create it blocked by this one: bd create … --deps blocked-by:" + id + ". A discovered-from link holds nothing: a sweep may start that bead at once, which suits only work that need not wait. " +
		"The block lifts when this bead's PR merges. When the work waits on something the merge does not settle, such as a deploy or a live check, create it with --labels hold too, and say why: bd comments add <new bead> \"Held: <why, in one short line>\".\n"
}

// faultStep is the line of buildPrompt that says how a builder reports a
// fault in its tools or environment on bead id.
func faultStep(id string) string {
	return "If a tool or the environment fails you (a missing file, a credential that fails, a tool that fails without saying so), do what you can without it, and say what failed and what you tried in a comment on the bead (bd comments add " + id + " \"…\") and in your last message. That is a fault to report, not step 4's decision for dk.\n"
}

// limitsPrompt tells a builder the minutes and dollars the sweep stops it
// at, as a backstop sized to the work: a hidden limit cuts work off, and a
// limit shown as a pace makes a model wrap up early (sdlc-ho10).
func limitsPrompt(minutes, dollars float64) string {
	cost := strconv.FormatFloat(dollars, 'f', 2, 64)
	if dollars == math.Trunc(dollars) {
		cost = strconv.FormatFloat(dollars, 'f', 0, 64)
	}
	return "This run stops at " + strconv.Itoa(max(int(math.Round(minutes)), 1)) + " minutes or $" + cost + ", whichever comes first. " +
		"Use the time and money the acceptance criteria need: the limit is a backstop, not a pace, so finish the work rather than hurry it. " +
		"If you near either limit, commit what you have and say in your last message what is left.\n"
}

// shipStep is the step of buildPrompt that ships bead id.
func shipStep(id string) string {
	return "3. Stage the work, write its message and body with /sdlc:ship, and commit and open the PR: sdlc ship --commit <file> --closes " + id + ". Do not merge it. " + shipGate + "\n"
}

// ownTests is what a builder is told to test with while it works; tests are
// as buildPrompt takes them. The repos' own guides say to run make check for
// any change, so it says not to (sdlc-v2lk).
func ownTests(tests []statedTest) string {
	return "run only the tests of the files you change (" + testRun(tests) + "). Never start make check or a whole test suite, even where the repo's guide says to: CI runs make check on the PR, and sdlc ship does where CI does not (R40)."
}

// shipGate is what a builder is told of ship's refusals (sdlc-c6t.3).
const shipGate = "sdlc ship runs a pre-push review first, and make check where CI does not, and pushes nothing while make check fails, the review prints a P1 or P2, or it judges an acceptance clause not met: " +
	"fix each in a commit, or ship again with --despite '<finding title or the clause>: <why it stands>' for each you decline."

// shipPrompt is what a ship run is told (Sweep.shipRun): check and ship the
// work on b's branch, and build no more of it. limits and tests are as
// buildPrompt takes them.
func shipPrompt(b bead, limits string, tests ...statedTest) string {
	return "Check and ship the branch of bead " + b.ID + " (" + b.Title + "). Its builder spent most of its money and opened no PR; its work is committed on the branch checked out here. No one is watching, so ask no questions.\n" + limits +
		"1. Read the bead and its comments, bd show " + b.ID + ", and the work, git diff origin/main...HEAD. Build nothing new. If the work does not meet the acceptance criteria, or waits on a decision from dk, ship nothing: say in your last message what is missing, and stop.\n" +
		"2. Write the PR's title and body with /sdlc:ship, and open the PR with the body on stdin: sdlc ship --closes " + b.ID + " --title '<title>'. The work is committed, so --commit is only for a fix you stage. If you fix something, " + ownTests(tests) + " Do not merge the PR. " + shipGate + "\n" +
		faultStep(b.ID) +
		objectStep(b.ID) +
		"Leave no uncommitted changes."
}

// fixPrompt is what the sweep says it is doing on the branch of a PR merge
// refuses, and what the builder is told: rebase it onto main when it
// conflicts, fix CI when it fails, else answer every finding; then push.
// limits is limitsPrompt of the run's caps; tests are the repo's stated
// tests, as buildPrompt takes them.
func fixPrompt(p pr, limits string, tests ...statedTest) (doing, prompt string) {
	n := strconv.Itoa(p.Number)
	title := strings.ReplaceAll(p.Title, "'", `'\''`)
	checkedOut := " (" + p.Title + "). Its branch, " + p.Branch + ", is checked out. No one is watching, so ask no questions.\n" + limits
	tail := " Do not merge the PR. " + shipGate + "\nWhile you work, " + ownTests(tests) + "\n" + objectStep("PR #"+n) + "Leave no uncommitted changes."
	switch {
	case p.Mergeable == conflicting:
		return "rebasing it onto main", "Rebase PR #" + n + checkedOut +
			"1. Rebase it onto main: git fetch origin main, then git rebase origin/main. Resolve each conflict so both sides' changes stand, and run the tests of the files you resolved.\n" +
			"2. Push: sdlc ship --closes none --title '" + title + "' < /dev/null." + tail
	case p.ci() == "failing":
		return "fixing its CI", "Fix the failing CI on PR #" + n + checkedOut +
			"1. Read why it fails: gh pr checks " + n + ", then gh run view <run id> --log-failed. Reproduce it with the failing test alone (" + testRun(tests) + "), not make check, and fix the cause, not the check. If the failure is not in the code (a flaky check, an outage), change nothing: rerun it with gh run rerun <run id> --failed, wait for it with gh run watch <run id>, and stop.\n" +
			"2. Stage the fix, write its message with /sdlc:ship, then commit and push: sdlc ship --commit <file> --closes none --title '" + title + "' < /dev/null." + tail
	}
	return "answering its review", "Answer every review finding on PR #" + n + checkedOut +
		"1. Follow /sdlc:findings for each finding: check it against the code, then fix it, file it or decline it with the reason, and reply in its thread.\n" +
		"2. Stage each fix, write its message with /sdlc:ship, then commit and push: sdlc ship --commit <file> --closes none --title '" + title + "' < /dev/null." + tail
}

// runBuilder runs the builder in dir with prompt, narrating it to out and
// logging it to sweepLog(name) as it arrives, so tail -f shows progress, and
// returns why it failed, its time and cost in it, and what it took and cost. One past s.Minutes, or silent
// for s.Silence, is stopped with what it started; at s.Dollars claude stops
// itself.
func (s Sweep) runBuilder(ctx context.Context, out io.Writer, dir, name, prompt string) (fail string, cost runCost) {
	if why := s.status.limited(); why != "" {
		return why, runCost{}
	}
	if why := s.overTotal(s.Dollars); why != "" { // a fix starts a builder too; it is not a run
		return "not started: " + why, runCost{}
	}
	fail, cost, r := s.headlessRun(ctx, out, dir, name, prompt, runCost{})
	record(r)
	return fail, cost
}

// headlessRun is runBuilder but for its record, which it returns for the
// caller to keep: a triage run's outcome is known only after it. The cost it
// returns, and gives in fail, is the bead's: before, its earlier run's, and
// its own; the record holds its own.
func (s Sweep) headlessRun(ctx context.Context, out io.Writer, dir, name, prompt string, before runCost) (fail string, all runCost, r runRecord) {
	log := sweepLog(name)
	r = runRecord{name, "done", 0, time.Now().UTC()}
	limit := time.Duration(s.Minutes * float64(time.Minute))
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	argv, err := s.builder(ctx)
	if err != nil {
		return notBuilt + err.Error(), before, r
	}
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	var wrap func(io.Writer) (io.Writer, error)
	if s.Silence > 0 {
		quiet := time.AfterFunc(s.Silence, func() { stop(errSilent) })
		defer quiet.Stop()
		wrap = func(f io.Writer) (io.Writer, error) { return heard{f, func() { quiet.Reset(s.Silence) }}, nil }
	}
	if why := s.status.limited(); why != "" { // hit by another builder while this one was set up
		r.Outcome = "usage"
		return why, before, r
	}
	run, err := runLogged(ctx, dir, log, argv, prompt, out, wrap)
	if err != nil {
		return notBuilt + err.Error(), before, r
	}
	err = run.err
	own := runCost{run.took, run.cost, reviewCost(log)}
	all = runCost{before.took + own.took, before.build + own.build, before.reviews + own.reviews}
	s.status.spend(own.total())
	r.Cost, r.Time = own.total(), time.Now().UTC()
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		r.Outcome, fail = "limit", atLimit+" ("+limitText(limit)+"), see "+log+all.String()
	case err != nil && errors.Is(context.Cause(ctx), errSilent):
		r.Outcome, fail = "silent", wentSilent+" ("+s.Silence.String()+"), see "+log+all.String()
	case err != nil && hitUsageLimit(log) != "":
		fail = hitUsageLimit(log)
		s.status.set(func() { s.status.usage = fail })
		r.Outcome = "usage"
		return fail, all, r // it holds the builder's last words
	case run.capped:
		r.Outcome, fail = "cap", fmt.Sprintf("%s ($%.2f, reviews not counted), see %s%s", atCap, s.Dollars, log, all)
	case err != nil:
		r.Outcome, fail = "failed", "the builder failed ("+err.Error()+"), see "+log+all.String()
	}
	if fail != "" {
		fail += lastWords(log)
	}
	return fail, all, r
}

// heard is a builder's log, and says when the builder printed anything. spawn
// writes its stdout and stderr to it at once.
type heard struct {
	io.Writer
	printed func()
}

func (h heard) Write(p []byte) (int, error) {
	h.printed()
	return h.Writer.Write(p)
}

// errSilent ends a builder's context when it has printed nothing for s.Silence.
var errSilent = errors.New(wentSilent)

// headless runs argv, a claude -p from claudeArgv, with prompt on
// stdin, its output to log as it arrives and what it says narrated to out,
// and returns what narrate read and why it failed: context.DeadlineExceeded
// when it ran past ctx's deadline and was stopped.
func headless(ctx context.Context, dir string, argv []string, prompt string, log, out io.Writer) (result string, cost float64, err error) {
	err = spawn(ctx, dir, argv, prompt, log, func(stream io.Reader) { result, cost = narrate(stream, out) })
	return result, cost, err
}

// spawn runs argv in dir with in on its stdin, logs its output and hands its
// stdout to read, which reads to its end. The error is
// context.DeadlineExceeded when ctx's time ran out.
func spawn(ctx context.Context, dir string, argv []string, in string, log io.Writer, read func(io.Reader)) error {
	ctx, stop := wallDeadline(ctx)
	defer stop()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...) //nolint:gosec // argv is built by sdlc from its own builder command
	cmd.Dir = dir                                         // "" is this checkout
	cmd.Env = append(os.Environ(),
		"SDLC_HEADLESS=1", // its banner stays quiet; no one reads it
		// claude -p stops background tasks 10 minutes after the last turn, which killed
		// rypz.7's ship mid-review. At 0 only the sweep's limits end a builder. One they
		// stop behind a hung task after it shipped is kept like any stop; its PR stays open.
		"CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS=0",
	)
	// It runs in its own process group, so at the limit the tools it started
	// are asked to end with it, and after WaitDelay stop waiting for them.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = builderWaitDelay
	stream, w := io.Pipe()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(in), io.MultiWriter(log, w), log
	said := make(chan struct{})
	go func() { read(stream); close(said) }()
	err := cmd.Run()
	if ctx.Err() != nil && cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) // nothing of a stopped claude may go on editing the checkout
	}
	_ = w.Close()
	<-said
	if errors.Is(context.Cause(ctx), context.DeadlineExceeded) {
		err = context.DeadlineExceeded
	}
	return err
}

// builderWaitDelay is how long spawn waits on a stopped builder's tools before
// it gives up on them; a test shortens it.
var builderWaitDelay = 10 * time.Second

// wallNow is the clock wallDeadline reads; a test moves it past a deadline,
// as a Mac that slept through one does.
var wallNow = time.Now

// wallDeadline is ctx, ended with context.DeadlineExceeded as its cause once
// the wall clock passes ctx's deadline. Go's timers on macOS do not count time
// asleep: on 2026-11-26 a pre-push review started at 11:55 with the lid shut
// ran until 14:49, as its 10 minutes counted only the minutes awake (sdlc-7b1c).
func wallDeadline(ctx context.Context) (context.Context, func()) {
	end, ok := ctx.Deadline()
	if !ok {
		return ctx, func() {}
	}
	end = end.Round(0) // its wall reading alone
	ctx, cancel := context.WithCancelCause(ctx)
	go func() {
		tick := time.NewTicker(time.Second) // a tick due while asleep comes at once on waking
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if !wallNow().Round(0).Before(end) {
					cancel(context.DeadlineExceeded)
					return
				}
			}
		}
	}()
	return ctx, func() { cancel(nil) }
}

// atLimit starts what runBuilder says of a builder past s.Minutes, and each
// note keep leaves on its bead.
const atLimit = "stopped at the time limit"

// notBuilt starts what runBuilder says when claude could not be started.
const notBuilt = "not built: "

// atCap starts what runBuilder says of a builder that reached s.Dollars, and
// the note keep leaves on its bead.
const atCap = "stopped at its cost cap"

// hitCostCap says whether the claude that logged to log ended at its
// --max-budget-usd: its last result event has this subtype. It may give
// earlier ones, one for each turn a background task started (read from
// sdlc-nryk's log of 2026-12-22, claude's exit then not 0).
func hitCostCap(log string) bool {
	data, _ := os.ReadFile(log)
	capped := false
	for line := range strings.Lines(string(data)) {
		var e event
		if json.Unmarshal([]byte(line), &e) == nil && e.Type == "result" {
			capped = e.Subtype == "error_max_budget_usd"
		}
	}
	return capped
}

// limitText is a time limit as the sweep's lines print it, to the second;
// one under a second prints as is, so it never reads 0s.
func limitText(d time.Duration) string {
	if d < time.Second {
		return d.String()
	}
	return d.Round(time.Second).String()
}

// wentSilent starts what runBuilder says of a builder that printed nothing
// for s.Silence, and each note keep leaves on its bead.
const wentSilent = "stopped when it went silent"

// usageLimit starts what runBuilder says of a builder that claude's usage
// limit ended, and the note built leaves on its bead when it had changed
// something. The limit is the account's, not the bead's: it counts against no
// bead or PR, and the sweep ends (sdlc-e5pl).
const usageLimit = "stopped at the usage limit"

// usageLine is how claude says it hit a usage limit, as "You've hit your weekly
// limit · resets 9pm (America/New_York)". A spend limit's line may name no reset.
var usageLine = regexp.MustCompile(`^You['’]ve hit your .*\blimit\b`)

// hitUsageLimit is usageLimit and claude's line for it when that is the last
// thing the failed builder that logged to log said, else "". A builder that
// quotes the line earlier, as from its bead, did not hit the limit.
func hitUsageLimit(log string) string {
	if said := lastSaid(log); usageLine.MatchString(said) {
		return usageLimit + ": " + said
	}
	return ""
}

// stopOf is the limit that stopped a builder whose runBuilder said fail, or
// what the note fail on a bead says ended its last run; "" for neither.
func stopOf(fail string) string {
	for _, why := range []string{atLimit, wentSilent, atCap, usageLimit, sweepEnded, shipFailed} {
		if strings.HasPrefix(fail, why) {
			return why
		}
	}
	return ""
}

// stoppedTwice labels a bead whose builders a limit stopped twice: a
// sweep builds it no more, and leaves it to a session (sdlc-4w9t).
const stoppedTwice = "stopped-twice"

// stopNotes is the last note keep left on bead id, and how many of its
// notes count toward stoppedTwice; none when bd cannot say.
func stopNotes(ctx context.Context, id string) (last string, counted int) {
	var cs []comment
	_ = bdJSON(ctx, &cs, "comments", id) // none read is a first build
	for _, c := range cs {
		why := stopOf(c.Text)
		if why != "" {
			last = c.Text
		}
		if strings.HasPrefix(c.Text, why+", ") && strings.Contains(c.Text, " of 2: ") {
			counted++
		}
	}
	return last, counted
}

// keep saves the work of b's builder, which the limit why stopped in dir,
// for the next one: a wip commit on b's branch, and a note on b of the
// files the branch changes and what the builder last said, which
// buildPrompt passes on. It returns what the sweep's line says of it;
// changed files it leaves stop the sweep.
func keep(ctx context.Context, dir string, b bead, why string, stops int) string {
	ctx = context.WithoutCancel(ctx)                          // a sweep stopped at its own end still keeps the work
	named, cancel := context.WithTimeout(ctx, 30*time.Second) // a stalled gh does not hold the sweep's end
	did, _ := kept(ctx, dir, startName(named, b), b, why)
	cancel()
	note := fmt.Sprintf("%s, %d of 2: %s.", why, stops+1, did)
	if said := lastSaid(sweepLog(b.ID)); said != "" {
		note += " It last said: " + said
	}
	if _, err := command(ctx, "bd", "comments", "add", b.ID, note); err != nil {
		return did + "; not noted: " + err.Error()
	}
	return did
}

// reopen gives back b, whose builder a limit stopped after stops counted
// ones: the second labels it stoppedTwice. It returns what the sweep's line
// adds.
func reopen(ctx context.Context, b bead, stops int) string {
	open, line := []string{pluginUpdate, b.ID, "--status", "open", "--assignee", ""}, ""
	if stops > 0 {
		open = append(open, "--add-label", stoppedTwice)
		line = "; stopped twice, so a session builds it"
		rescued(b.ID)
	}
	if _, err := command(context.WithoutCancel(ctx), "bd", open...); err != nil {
		return line + "; not reopened: " + err.Error()
	}
	return line
}

// kept commits what b's builder, stopped by why, left in dir, on branch
// when it was on none, and says what the branch now changes.
func kept(ctx context.Context, dir, branch string, b bead, why string) (string, error) {
	if err := commitStopped(ctx, dir, branch, "wip: "+b.ID+" "+why, false); err != nil {
		return "its work not kept: " + firstLine(err.Error(), 199), err
	}
	if on, _ := command(ctx, "git", "-C", dir, "branch", "--show-current"); on != "" {
		if files, _ := command(ctx, "git", "-C", dir, "diff", "--name-only", "refs/remotes/origin/main...HEAD"); files != "" {
			return "it changed " + strings.ReplaceAll(files, "\n", ", ") + ", kept on " + on, nil
		}
	}
	return changedNothing, nil
}

// changedNothing is what kept says of a builder that left no work.
const changedNothing = "it changed nothing"

// sweepEnded starts the note takeUp leaves on a bead whose sweep ended
// while its builder ran.
const sweepEnded = "stopped when its sweep ended"

// takeUp keeps what the builder of a sweep that has ended left for b in
// the worktree named name, as keep does, and notes it on b, so the next
// builder goes on from it. It does so only in a worktree a sweep made,
// for a bead that ended sweep held: one any session made, or a live actor
// holds, is left. The caller holds the worktree's lock and b's claim.
func takeUp(ctx context.Context, name string, b bead) error {
	if b.Status != statusInProgress || !sweepGone(b.Assignee) {
		return nil
	}
	dir, err := worktreeDir(ctx, name)
	if _, missing := os.Stat(dir); err != nil || missing != nil || !swept(dir) || !leftChanges(ctx, dir) {
		return err
	}
	did, err := kept(ctx, dir, name, b, sweepEnded)
	if err != nil {
		return err
	}
	return noteUncounted(ctx, b, sweepEnded, did)
}

// noteUncounted notes on b that why stopped its builder, which did did,
// through no fault of the bead's, so stopNotes does not count it.
func noteUncounted(ctx context.Context, b bead, why, did string) error {
	// no comma after why: stopNotes counts a note that starts with a
	// stop's words, a comma, and holds " of 2: ", as what the builder last
	// said may
	note := why + " before its builder finished, so not counted: " + did + "."
	if said := lastSaid(sweepLog(b.ID)); said != "" {
		note += " It last said: " + said
	}
	_, err := command(ctx, "bd", "comments", "add", b.ID, note)
	return err
}

// keepUncounted saves the work of b's builder, which why, the usage limit or
// the sweep's own end, ended in dir, as keep does, but counts no stop: b is
// noted only when there is work for its next builder to go on from. It returns
// what the sweep's line adds of it.
func keepUncounted(ctx context.Context, dir string, b bead, why string) string {
	ctx = context.WithoutCancel(ctx)
	named, cancel := context.WithTimeout(ctx, 30*time.Second) // as keep's
	defer cancel()
	did, _ := kept(ctx, dir, startName(named, b), b, why)
	if did == changedNothing {
		return ""
	}
	if err := noteUncounted(ctx, b, why, did); err != nil {
		did += "; not noted: " + err.Error()
	}
	return "; " + did
}

// fixStops is how many wip commits builders fixing a PR a limit stopped left
// on the branch in dir, and whether its last commit is one. One the usage
// limit stopped is not counted.
func fixStops(ctx context.Context, dir string) (stops int, onTop bool) {
	subjects, _ := command(ctx, "git", "-C", dir, "log", "--format=%s", "refs/remotes/origin/main..HEAD")
	for i, subject := range strings.Split(subjects, "\n") {
		if strings.HasPrefix(subject, "wip: PR #") {
			if !strings.HasSuffix(subject, usageLimit) {
				stops++
			}
			onTop = onTop || i == 0
		}
	}
	return stops, onTop
}

// commitStopped commits all a stopped builder left in dir with msg, on
// branch when it was on none. A rebase, merge or cherry-pick it left is
// aborted first: committing would keep its conflict markers or be refused.
// always commits with nothing left too: a fix stopped after its own commit
// still counts, and its next builder is told. ctx must outlive the sweep.
func commitStopped(ctx context.Context, dir, branch, msg string, always bool) error {
	git := func(args ...string) (string, error) {
		return command(ctx, "git", append([]string{"-C", dir}, args...)...)
	}
	// the commit is the sweep's, so a worktree its builder was the last to
	// work in stays marked so
	if _, built := lastWorked(ctx, dir); built {
		had, _ := os.ReadFile(markPath(ctx, dir))
		id, _, _ := strings.Cut(string(had), " ")
		defer markBuilder(ctx, dir, id, true)
	}
	for _, op := range []string{"rebase", "merge", "cherry-pick"} {
		_, _ = git(op, "--abort") // none running is git's error
	}
	if _, err := git("add", "-A"); err != nil || !always && !leftChanges(ctx, dir) {
		return err
	}
	if on, _ := git("branch", "--show-current"); on == "" {
		if _, err := git("switch", "-q", "-c", branch); err != nil {
			return err
		}
	}
	_, err := git("commit", "-q", "--no-verify", "--allow-empty", "-m", msg)
	return err
}

// lastSaid is the last thing the builder whose log is at path said, cut to
// one line.
func lastSaid(path string) string {
	data, _ := os.ReadFile(path)
	said := ""
	for line := range strings.Lines(string(data)) {
		var e event
		if json.Unmarshal([]byte(line), &e) != nil || e.Type != lineAssistant {
			continue
		}
		for i := range e.Message.Content {
			c := &e.Message.Content[i]
			if l := firstLine(c.Text, 199); c.Type == "text" && l != "" {
				said = l
			}
		}
	}
	return said
}

// checkPrompt is what a checker is told: one epic whose beads have all
// closed, judged against its goal by a session that built none of it
// (SPEC.md R2, Learn).
func checkPrompt(e bead) string {
	return "Check epic " + e.ID + " (" + e.Title + ") against its goal: every bead of it has closed. You built none of it. No one is watching, so ask no questions. Edit no code.\n" +
		"1. Read it: bd show " + e.ID + "; its beads: bd list --parent " + e.ID + " --all; the PRs that merged them: gh pr list --state merged --search " + e.ID + "; and the code they changed.\n" +
		"2. Judge each acceptance criterion, and the North Star measure it names, met or not, each with its proof: a test, a command's output or a line of code. Take proof from what CI and the merged PRs recorded; run no test suite and measure nothing yourself: a figure they did not record is a gap, filed as in step 3 (a full suite runs once for a batch of changes, not for one check).\n" +
		"3. For each criterion not met, file a bead for the gap with /sdlc:task: bd create \"…\" --parent " + e.ID + ". For a criterion only dk can judge, such as what he sees or feels, file one whose title asks him the question: bd create \"…\" --parent " + e.ID + " --labels needs-dk.\n" +
		"4. If every criterion is met, look for proof that what the epic built has run for real at least once since its merge: its own record after the merge, such as a log or ledger row, a file it wrote, a report line or a hook firing in a transcript; work run on demand, such as a CLI verb or a skill, counts once a real use, not a test, shows in such a record. Name who or what reads its output: a person (dk, Bruce, Trixi) or a program (a report, a hook, another phase). \"Nothing reads it\" or \"it landed nothing\" is a reason to ask why, never by itself to close or cut.\n" +
		"   If it has run: when SPEC.md does not hold the epic's requirements yet, open them as a PR to SPEC.md, worded as the epic words them, written and opened with /sdlc:ship; then close it, its note naming the record that shows it ran and who or what reads its output: bd close " + e.ID + " --reason \"…\".\n" +
		"   If it has not run: leave it open with one dated comment, the day the check should run again: bd comments add " + e.ID + " \"" + keptPrefix + "<YYYY-MM-DD>: <what has not run, and when it will>\".\n" +
		objectStep(e.ID) +
		"Leave no uncommitted changes."
}
