// Command sdlc is the engine: it reads the current epic and names
// the next step toward closing it (SPEC.md).
package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/alecthomas/kong"
)

// CLI is the command tree. Bare `sdlc` prints the report; --hook wraps it
// as SessionStart hook JSON, for dk and the agent alike; `sdlc wrap` is
// the end-of-session gate; `sdlc start` claims a bead and branches for it;
// `sdlc review` has a fresh Claude read the branch; `sdlc title` reads
// a title cold, as advice; `sdlc ship` opens a PR and `sdlc merge` merges one.
type CLI struct {
	Report      struct{}         `cmd:"" default:"1" hidden:""`
	Wrap        Wrap             `cmd:"" help:"Show what this session changed, for its review; --tidy-only tidies the checkout."`
	Start       Start            `cmd:"" help:"Start work on a bead: print it, claim it and make its branch from origin/main, named <bead>-<up to four words of its title>, in the worktree .claude/worktrees/<branch>, without changing the main checkout's branch. Refuses, changing nothing, with uncommitted changes, a closed bead or one another has claimed."`
	Merge       Merge            `cmd:"" help:"Merge a PR that is green and answered."`
	Title       Title            `cmd:"" help:"Give a title a cold read, as advice: one reader says what the title delivers, a second compares that with --goal. Print the read's cost, whether it is flagged and why, and any style note. Exit 1 only when the title is over 80 characters."`
	Review      Review           `cmd:"" help:"Have a Claude that wrote none of it read the branch's diff and print the bugs it finds; exit 1 for a P1 or P2, 2 when there is no review."`
	Ship        Ship             `cmd:"" help:"Push the branch and open its PR from its bead; the PR's body is read from stdin."`
	Status      Status           `cmd:"" help:"Say where an epic stands, changing nothing: each bead's state and why, its work not on GitHub, and what its runs cost. With no id, where the repo stands: the running sweep's bead and step, the beads still to build and the open PRs."`
	Sweep       Sweep            `cmd:"" help:"Work while dk is away: merge each open PR that merge allows, ask the bot the routing table names, build the beads the banner would name, one at a time, and say what was done, one line each."`
	Health      Health           `cmd:"" help:"Review each repo whose main changed: for each git repo under --root/*/* with --lines code lines changed in --days, run lintbrush's test-altitude, test-effectiveness and bug-audit pass 1 on the packages that changed, and arete once per 28 days, and file each real finding as a bead under the repo's health epic. One line a repo, also kept for sdlc status."`
	Digest      Digest           `cmd:"" hidden:"" help:"File the week's digest of rule changes in dk's review queue, when one is due; a session start runs it."`
	CostBench   CostBench        `cmd:"" name:"cost-bench" help:"Score the builder setup in the folder STATE names, else this one, on the cost test bench: rebuild four closed beads, each in a scratch copy at its PR's parent, with the setup's skills and hooks, and print the dollars spent over the beads whose merged PR's tests pass, lower being better; HELD=1 scores the held-back four, CASES_PATH=1 and HELD_PATH=1 print where they live, --add swaps in the newest beads that qualify."`
	ReworkBench ReworkBench      `cmd:"" name:"rework-bench" help:"Score the review setup in the folder STATE names, else this one, on the rework test bench: replay past PRs with a known escape through its pre-push review and print the share of escapes its findings miss, plus 0.02 a finding beyond three a case, lower being better; HELD=1 scores the held-back cases, CASES_PATH=1 and HELD_PATH=1 print where they live, --add adds new ones."`
	Delegate    Delegate         `cmd:"" hidden:"" help:"As --hook delegate, before each tool call: tell a Fable lead with eight tool calls this turn and no Agent call to hand the rest to a background agent."`
	Wip         Wip              `cmd:"" hidden:"" help:"As --hook wip, each time a turn ends: save a worktree's uncommitted files to refs/wip/<branch>, changing nothing else."`
	Version     kong.VersionFlag `help:"Print the version and exit."`
	Hook        bool             `help:"Print the report as SessionStart hook JSON."`
	Outcomes    bool             `help:"Print whether changes hold, review is worth its cost and dk's attention is spent well: rework on the last 50 merged PRs, each reviewer's findings and escapes, and each North Star measure over the last 30 days beside its value about 30 days before."`
	Readings    bool             `help:"With --outcomes, print only each North Star reading over the last 30 days, one a line of seven tab-separated fields."`
	Vault       string           `help:"The vault; a session at its root opens on dk's daily brief." env:"SDLC_VAULT" default:"~/nugbases/dk" type:"path"`
}

// version is stamped by the Makefile (-X main.version).
var version = "dev"

func main() {
	selfHandOff(os.Args[1:])
	var cli CLI
	k := kong.Parse(&cli, kong.Description("What are we doing, and what is the next step? With no command, sdlc prints the report: the North Star, the current epic, the last session's recap and the next step."), kong.Vars{"version": version})
	ctx, out := context.Background(), os.Stdout
	cli.Review.vault, cli.Ship.vault, cli.Sweep.vault, cli.Digest.vault, cli.Health.vault = cli.Vault, cli.Vault, cli.Vault, cli.Vault, cli.Vault
	var err error
	switch k.Command() {
	case "wrap":
		err = cli.Wrap.run(ctx, out)
	case "review":
		os.Exit(cli.Review.run(ctx, out))
	case "ship":
		err = cli.Ship.run(ctx, os.Stdin, out)
	case "start <bead>":
		err = cli.Start.run(ctx, out)
	case "title <text>":
		os.Exit(cli.Title.run(ctx, out))
	case "merge <pr>":
		err = cli.Merge.run(ctx, out)
	case "status", "status <id>":
		err = cli.Status.run(ctx, out)
	case "sweep", "sweep <id>":
		err = cli.Sweep.run(ctx, out)
	case "health":
		if cli.Health.DayLine != "" {
			os.Exit(cli.Health.dayLine(out, os.Stderr))
		}
		err = cli.Health.run(ctx, out)
	case "digest":
		err = cli.Digest.run(ctx, out)
	case "cost-bench":
		os.Exit(cli.CostBench.run(ctx, out))
	case "rework-bench":
		os.Exit(cli.ReworkBench.run(ctx, out))
	case "delegate":
		_ = cli.Delegate.run(os.Stdin, out) // a hook that never blocks a call: a failed write exits 0 too
	case "wip":
		cli.Wip.run(ctx, os.Stdin) // a Stop hook that never fails a turn: it prints nothing and exits 0
	default:
		err = run(ctx, cli, out)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "sdlc:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, cli CLI, out io.Writer) error {
	if cli.Outcomes {
		s, err := outcomes(ctx, cli.Readings)
		if err != nil {
			return err
		}
		return write(out, s)
	}
	if cli.Hook && !sdlcSession(ctx) {
		if unread() {
			return nil
		}
		return pageHook(ctx, cli.Vault, out)
	}
	root, err := repoRoot(ctx)
	if err != nil {
		return err
	}
	if cli.Hook {
		return hook(out, hookWait, func() (string, string, error) { return reports(ctx, cli, root) })
	}
	s, _, err := reports(ctx, cli, root)
	if err != nil {
		return err
	}
	return write(out, s)
}

// sdlcSession reports whether this session gets the repo's report. The
// plugin runs in every session, but a headless claude has no one to read it,
// and a folder bd does not track, in the worktree or in its main checkout
// (.beads may be untracked there), gets its page's banner instead (pageHook).
func sdlcSession(ctx context.Context) bool {
	if unread() {
		return false
	}
	top, err := repoRoot(ctx)
	if err != nil {
		return false
	}
	common, err := commonDir(ctx)
	return exists(filepath.Join(top, ".beads")) || err == nil && exists(filepath.Join(filepath.Dir(common), ".beads"))
}

// unread reports whether no one reads this session's banner: a sweep's
// builder, or claude -p, whose entrypoint is sdk-cli.
func unread() bool {
	return os.Getenv("SDLC_HEADLESS") != "" || strings.HasPrefix(os.Getenv("CLAUDE_CODE_ENTRYPOINT"), "sdk")
}

// hookWait is how long the hook waits for the report: Claude Code kills a
// SessionStart hook at 30s, and a killed hook shows nothing.
const hookWait = 25 * time.Second

// hook writes the report as SessionStart hook JSON once report returns it,
// or, past wait, one line saying the banner timed out.
func hook(out io.Writer, wait time.Duration, report func() (shown, agent string, err error)) error {
	type result struct {
		shown, agent string
		err          error
	}
	done := make(chan result, 1)
	go func() {
		shown, agent, err := report()
		done <- result{shown, agent, err}
	}()
	select {
	case r := <-done:
		if r.err != nil {
			return r.err
		}
		return writeHook(out, "\n"+r.shown, r.agent)
	case <-time.After(wait):
		say := fmt.Sprintf("sdlc banner timed out after %s; ! sdlc prints it", wait)
		return writeHook(out, say, say)
	}
}

// reports is the banner dk sees, short at session start and whole on
// demand, and the plain one, with the daily brief's instruction at the
// vault root and the page's notes (pageNotes), that goes into the session's
// context.
func reports(ctx context.Context, cli CLI, root string) (shown, agent string, err error) {
	var star link
	var page string
	if isVault(cli.Vault, root) {
		star, page = dailyBrief(cli.Vault, time.Now())
		page += nextLines(ctx, cli.Vault)
	} else {
		star = northStar(ctx, root)
	}
	// the recap and the width need nothing from report, so they read beside it
	recap, width := make(chan string, 1), make(chan int, 1)
	go func() {
		dir, _ := os.Getwd()
		var in io.Reader
		if cli.Hook {
			in = os.Stdin
		}
		recap <- lastRecap(transcripts(os.Getenv("HOME"), dir), session(in)) // the session's own recaps are not shown
	}()
	go func() { width <- termWidth(ctx) }()
	notes, owes, day := make(chan string, 1), make(chan link, 1), make(chan string, 1)
	go func() {
		p, _ := readPage(ctx, root)
		notes <- pageNotes(p, cli.Vault)
		line, _ := todo(p, time.Now())
		owes <- line
		day <- meeting(p, cli.Vault, time.Now())
	}()
	v, err := report(ctx, star)
	if err != nil {
		return "", "", err
	}
	v.repo = root
	v.recap = <-recap
	v.todo, v.meeting = <-owes, <-day
	if page != "" {
		v.next = step{} // the morning is dk's, not bd's
	}
	if cli.Hook {
		if note := noteRules(ctx, cli.Vault); note != "" {
			v.aside = append(v.aside, note)
		}
	}
	agent = banner(v, plain, 80) + skillNote(v.next) + page
	agent += <-notes
	if cli.Hook {
		if v.recap == noRecap {
			v.recap = standing(ctx, root, cli.Vault, bannerStyle())
		}
		shown = short(v, bannerStyle(), <-width)
	} else {
		shown = banner(v, bannerStyle(), <-width)
	}
	return shown, agent, nil
}

// journalPage is the vault's journal page for now's day.
func journalPage(vault string, now time.Time) string {
	return filepath.Join(vault, "journal", now.Format("2006/2006-01-02")+".md")
}

// isVault reports whether the checkout is the vault itself: a session
// opened there is a day's start, not a repo's.
func isVault(vault, root string) bool {
	a, err1 := os.Stat(vault) //nolint:gosec // the vault and home dir are dk's own folders, named by his env
	b, err2 := os.Stat(root)
	return err1 == nil && err2 == nil && os.SameFile(a, b)
}

// dailyBrief is the ★ line for a session at the vault root, linked to
// today's journal page, and the instruction that opens the morning by
// dk's spec, projects/dk/daily-brief.md.
func dailyBrief(vault string, now time.Time) (star link, say string) {
	page := journalPage(vault, now)
	star = link{text: "dk: daily brief", url: nugLink(page)}
	say = "\nBefore anything else, read projects/dk/daily-brief.md. Then open the morning with today's page and step 1 of that spec."
	switch id := frontmatter(page)["id"]; {
	case !exists(page):
		say += " Today's page is missing; say so. Once it is built, name it by its nug id in plain prose, so glance links it."
	case id == "":
		say += " Today's page, " + page + ", has no nug id yet; name it by its id once mnemd gives it one."
	default:
		say += " Name the page as nug " + id + ", the id in plain prose: glance links it. ✗ backticks around the id (glance skips code), ✗ a markdown obsidian:// link (the terminal does not open it)."
	}
	return star, say + "\n"
}

// link is text the banner draws as a terminal hyperlink (OSC 8) to url,
// when it has one and the style allows escape codes.
type link struct {
	text, url string
	page      bool // a ★ read from the subject's page: shown, but a repo still drafts its North Star (b17cd7dba038)
}

// nugLink is the URL that opens the note at path, an absolute path, in
// Obsidian: strand's /nug route, which runs open on the obsidian:// URL.
// Claude Code opens only http links on a click, so an obsidian:// link in the
// banner is dead; a file:// URL opens Zed.
func nugLink(path string) string {
	return strandBase() + "/nug?path=" + strings.ReplaceAll(url.QueryEscape(path), "+", "%20")
}

// writeHook prints SessionStart hook JSON: shown is what dk sees, when
// there is anything to show, and agent is what goes into the session's
// context.
func writeHook(out io.Writer, shown, agent string) error {
	h := map[string]any{"hookSpecificOutput": map[string]string{"hookEventName": "SessionStart", "additionalContext": agent}}
	if shown != "" {
		h["systemMessage"] = shown
	}
	return json.NewEncoder(out).Encode(h)
}

// session is the id of the session a hook or a shell runs in: a hook's
// input, in, names it, and a session's shell has it in
// CLAUDE_CODE_SESSION_ID. in is nil outside a hook; a terminal is not read,
// so a run by hand does not wait on it.
func session(in io.Reader) string {
	var hook struct {
		ID string `json:"session_id"`
	}
	if f, ok := in.(*os.File); ok {
		if fi, err := f.Stat(); err != nil || fi.Mode()&os.ModeCharDevice != 0 {
			in = nil
		}
	}
	if in != nil && json.NewDecoder(in).Decode(&hook) == nil && hook.ID != "" {
		return hook.ID
	}
	return os.Getenv("CLAUDE_CODE_SESSION_ID")
}

// view is what the banner shows: the North Star, the repo, the current epic (nil when
// none is open), the last session's recap, the checkout, the open PRs, a
// note for each source that could not answer, and the next step.
type view struct {
	star  link
	repo  string // the checkout's root, for strand's links
	epic  *epicView
	recap string
	epics []epicView // the other open epics
	drift []bead     // open beads with no open epic
	work  work
	prs   []pr
	notes []string
	// what the last health run found and its questions for dk (healthNotes)
	health [][2]string
	next   step
	stale  string   // that this sdlc is an old copy (outdated), or ""
	aside  []string // the bot notes and leftover branches: the agent's to handle, not dk's
	todo   link     // what waits on dk in RTM, "Todo: 2" (todo), or none
	// today's meeting for the subject's client, "14:00 Check-in with Acme" (meeting), or ""
	meeting string
}

// epicView is what the banner shows of the current epic.
type epicView struct {
	id, title             string
	merged, review, build int    // its beads closed, open with a PR, open with none
	goal                  string // the first sentence of its ## Goal
}

// report reads the current epic from bd and the open PRs from GitHub, at
// the same time: what the epic is for, how far it has come, and the next
// step.
func report(ctx context.Context, star link) (view, error) {
	gh := readGitHub(ctx)
	fresh := refresh(ctx, freshWait, freshen)
	// every bead, epic or not, read while GitHub answers: dk merges his
	// PRs on GitHub
	var bs beads
	var listErr error
	listed := make(chan struct{})
	go func() {
		bs, listErr = readBeads(ctx)
		close(listed)
	}()
	v := view{star: star}
	w, err := readWork(ctx)
	if err != nil {
		return v, err
	}
	v.work = w
	g := <-gh
	<-listed
	if listErr != nil {
		return v, listErr
	}
	// the tidy-up a merge on GitHub needs, before the beads are counted;
	// a bead it closed is read again
	v.notes, _ = closeMerged(ctx, g.merged, bs.open())
	if slices.ContainsFunc(v.notes, func(n string) bool { return strings.HasPrefix(n, "closed ") }) {
		if bs, err = readBeads(ctx); err != nil {
			return v, err
		}
	}
	plugins := len(v.notes) // freshen's lines go here, once it is done
	epic, found := bs.epic()
	var s state
	if found {
		s = epicState(actor(ctx), epic, bs)
	}
	v.prs = g.prs
	v.aside = reviewNotes(time.Now())
	s.prs, s.elsewhere, s.benched, s.red = v.prs, g.elsewhere, benched(time.Now()), g.red
	for i := range s.prs {
		s.prs[i].Unreplayed, s.prs[i].ReplayProse, _ = unreplayed(ctx, s.prs[i], bs.all)
	}
	if g.note == "" {
		readThreads(ctx, s.prs, s.benched)
	}
	v.notes = append(v.notes, <-g.findings...)
	if n := leftovers(ctx, ".", w.branch); n != "" {
		v.aside = append(v.aside, n)
	}
	if found {
		m, r, b := s.counts()
		v.epic = &epicView{id: epic.ID, title: epic.Title, merged: m, review: r, build: b}
	}
	epics, drift := openWork(bs.all)
	for i := range epics {
		e := &epics[i]
		if v.epic != nil && e.ID == v.epic.id {
			v.epic.goal = goal(e.Description)
		} else {
			v.epics = append(v.epics, epicView{id: e.ID, title: e.Title, goal: goal(e.Description)})
		}
	}
	v.drift = drift
	if common, err := commonDir(ctx); err == nil {
		v.health = healthNotes(filepath.Dir(common), bs.all, time.Now())
		if !found {
			s.star = repoStar(filepath.Dir(common))
		}
	}
	s.noStar, s.draft = star == starMissing || star.page, draftBead(bs.open())
	v.next = nextStep(s, found, w)
	v.notes = slices.Insert(v.notes, plugins, <-fresh...)
	for _, n := range []string{g.note, g.mergedNote, g.elsewhereNote} {
		if n != "" {
			v.notes = append(v.notes, n)
		}
	}
	v.stale = cmp.Or(selfOutdated(), selfStray()) // after freshen, which may have installed a newer one
	return v, nil
}

// github is what the report reads from GitHub: the open PRs, the last
// merged ones, and a note when gh could not answer.
type github struct {
	prs, merged      []pr
	elsewhere        []pr   // open PRs in other repos that close a bead; none when the read fails
	elsewhereNote    string // why that read failed, or ""
	note, mergedNote string
	findings         <-chan []string // merged PRs' unanswered findings (mergedFindings), the slowest read, so last
	red              string          // the job that failed on main (mainRed), or ""
}

// readGitHub reads GitHub in the background, while the report reads bd, and
// fetches main, so the report sees a merge made on GitHub. A repo with no
// remote has no GitHub to read, and nothing to say about it.
func readGitHub(ctx context.Context) <-chan github {
	gh := make(chan github, 1)
	go func() {
		findings := make(chan []string, 1)
		g := github{findings: findings}
		if remotes, err := command(ctx, "git", "remote"); err == nil && strings.TrimSpace(remotes) == "" {
			findings <- nil
			gh <- g
			return
		}
		// each a round trip, so they run side by side, each writing fields of
		// its own
		var wg sync.WaitGroup
		wg.Go(func() {
			fetch, cancel := context.WithTimeout(ctx, sourceWait)
			defer cancel()
			_, _ = command(fetch, "git", "fetch", "-q", "origin", "main")
		})
		var merged []pr
		var mergedNote string
		wg.Go(func() { merged, mergedNote = mergedPRs(ctx) })
		go func() { findings <- mergedFindings(ctx, time.Now()) }()
		wg.Go(func() { g.red = mainRed(ctx) })
		wg.Go(func() {
			// a read that fails stops nothing, but says so: the banner may name a bead to build that is in review elsewhere
			var err error
			if g.elsewhere, err = elsewherePRs(ctx); err != nil {
				g.elsewhereNote = err.Error() + ", so a bead shipped from one may show as one to build"
			}
		})
		g.prs, g.note = openPRs(ctx)
		wg.Wait()
		if g.note == "" {
			g.merged, g.mergedNote = merged, mergedNote
		}
		gh <- g
	}()
	return gh
}

// starMissing is the ★ line of a repo with no North Star.
var starMissing = link{text: "north star missing!"}

// starUnread is the ★ line when mnemd could not answer.
var starUnread = link{text: "north star unread!"}

// northStar is the ★ headline of the repo's North Star, linked to its note
// in the vault: the nug of kind project/north-star whose project is the
// repo's name, found through mnemd (SPEC.md, R13). Without one, it is the
// star mnemd page-lines reads from the repo's page, linked to the page;
// without that either, the line says so.
func northStar(ctx context.Context, root string) link {
	repo := filepath.Base(root)
	raw, err := command(ctx, "mnemd", "--json", "recall", "--kind", "project/north-star", "--limit", "0")
	if err != nil {
		return starUnread // not proof of absence: no one drafts a second North Star
	}
	for line := range strings.Lines(raw) {
		var nug struct{ Path string }
		if decode(line, &nug) != nil {
			continue
		}
		if frontmatter(nug.Path)["project"] != repo {
			continue
		}
		src, err := os.ReadFile(nug.Path)
		if err != nil {
			continue
		}
		star := ""
		for l := range strings.Lines(string(src)) {
			if rest, ok := strings.CutPrefix(l, "★"); ok {
				star = strings.Trim(strings.TrimSpace(rest), "*")
				break
			}
		}
		if star != "" {
			return link{text: star, url: nugLink(nug.Path)}
		}
	}
	if p, _ := readPage(ctx, root); p.Star.Text != "" {
		return link{text: p.Star.Text, url: nugLink(p.Path), page: true}
	}
	return starMissing
}

func decode(raw string, v any) error {
	if err := json.Unmarshal([]byte(raw), v); err != nil {
		return fmt.Errorf("json: %w", err)
	}
	return nil
}

// readJSON decodes the JSON file at path into v.
func readJSON(path string, v any) error {
	data, err := os.ReadFile(path) //nolint:gosec // path is the caller's own file, named on dk's command line or built by sdlc
	if err != nil {
		return err
	}
	return decode(string(data), v)
}

// ghJSON runs a gh command and decodes its output into v.
func ghJSON(ctx context.Context, v any, args ...string) error {
	raw, err := command(ctx, "gh", args...)
	if err != nil {
		return err
	}
	return decode(raw, v)
}

// command runs a program and returns its trimmed output. Once ctx ends, it
// waits at most a second for the program's children to let go of its output.
func command(ctx context.Context, name string, args ...string) (string, error) {
	return commandIn(ctx, "", name, args...)
}

// commandIn is command run in dir; "" is this directory.
func commandIn(ctx context.Context, dir, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...) // #nosec G702 -- callers name fixed programs (git, bd, gh); args go as argv, never to a shell
	cmd.Dir, cmd.WaitDelay = dir, time.Second
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && len(exit.Stderr) > 0 {
			return "", fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(exit.Stderr)))
		}
		return "", fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(out)), nil
}

// makeLine is make's own error line, "make: ***" or a sub-make's "make[1]: ***".
var makeLine = regexp.MustCompile(`^\w*make(\[\d+\])?: `)

// exitWhy is err's text, with the last line of the stderr of the command that
// failed, make's own "make: ***" line aside: a log that says only "exit
// status 2" cannot be diagnosed.
func exitWhy(err error) string {
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		for _, l := range slices.Backward(strings.Split(string(exit.Stderr), "\n")) {
			if l = strings.TrimSpace(l); l != "" && !makeLine.MatchString(l) {
				return err.Error() + ": " + l
			}
		}
	}
	return err.Error()
}

// repoRoot is the top of the checkout the command runs in.
func repoRoot(ctx context.Context) (string, error) {
	return command(ctx, "git", "rev-parse", "--show-toplevel")
}

// commonDir is the checkout's shared .git directory, the same from every
// worktree.
func commonDir(ctx context.Context) (string, error) {
	return command(ctx, "git", "rev-parse", "--path-format=absolute", "--git-common-dir")
}

// oneLine is s with each run of whitespace, newlines too, as one space.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func write(out io.Writer, s string) error {
	if _, err := io.WriteString(out, s); err != nil {
		return fmt.Errorf("write: %w", err)
	}
	return nil
}

// frontmatter is the key: value lines between a note's opening --- lines,
// quotes trimmed; empty when the note is missing or has none.
func frontmatter(path string) map[string]string {
	fm := map[string]string{}
	src, err := os.ReadFile(path)
	if err != nil {
		return fm
	}
	rest, ok := strings.CutPrefix(string(src), "---\n")
	if !ok {
		return fm
	}
	for line := range strings.Lines(rest) {
		line = strings.TrimSpace(line)
		if line == "---" {
			break
		}
		if k, v, ok := strings.Cut(line, ":"); ok {
			fm[k] = strings.Trim(strings.TrimSpace(v), `'"`)
		}
	}
	return fm
}
