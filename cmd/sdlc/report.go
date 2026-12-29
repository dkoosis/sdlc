package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// runReport is bare sdlc: the report, as hook JSON with --hook, or --outcomes.
func runReport(ctx context.Context, cli CLI, out io.Writer) error {
	if cli.Outcomes {
		if cli.Readings { // sdlc health's weekly reading: one failed gh call is not a week lost
			ctx = withGHRetries(ctx, 1)
		}
		s, err := outcomes(ctx, cli.Readings, cli.Attention)
		if err != nil {
			return err
		}
		return write(out, s)
	}
	if cli.Hook {
		_ = launcher(selfPath(), os.Getenv("HOME")) // a failed write leaves PATH's sdlc as it was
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
	due := make(<-chan []owed)
	if cli.Hook {
		dir, _ := os.Getwd() // a client's folder in a vault bd tracks is the client's, not the vault's
		due = dueContext(ctx, cmp.Or(dir, root), cli.Vault)
	}
	var star link
	var page string
	if isVault(cli.Vault, root) {
		star, page = dailyBrief(cli.Vault, time.Now())
		lines, _ := nextLines(ctx, cli.Vault) // the lines name each page not read
		page += lines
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
	notes, owes, day, unread := make(chan string, 1), make(chan link, 1), make(chan string, 1), make(chan error, 1)
	go func() {
		p, err := readPage(ctx, root)
		unread <- err
		notes <- pageNotes(p, cli.Vault)
		line, _ := todo(p, clockNow())
		owes <- line
		day <- meeting(p, cli.Vault, clockNow())
	}()
	v, err := report(ctx, star)
	if err != nil {
		return "", "", err
	}
	v.repo = root
	v.recap = <-recap
	v.todo, v.meeting = <-owes, <-day
	if err := <-unread; err != nil {
		v.notes = append(v.notes, err.Error())
	}
	if page != "" {
		v.next = step{} // the morning is dk's, not bd's
	}
	var declined [][]string
	if cli.Hook {
		var failed string
		failed, declined = noteRules(ctx, cli.Vault)
		if failed != "" {
			v.aside = append(v.aside, failed)
		}
		for _, d := range declined {
			if len(d) == 2 { // dk reads it whole
				v.health = append(v.health, [2]string{fmt.Sprintf("You declined %q, which asks for an undo: %s", d[0], d[1]), ""})
			}
		}
	}
	agent = banner(v, plain, 80) + skillNote(v.next) + page
	agent += <-notes
	if cli.Hook {
		var closed []string // a bead this report closed is not stalled
		for _, n := range v.notes {
			if rest, ok := strings.CutPrefix(n, "closed "); ok {
				id, _, _ := strings.Cut(rest, ":")
				closed = append(closed, strings.TrimSpace(id))
			}
		}
		agent += dueSection(<-due, closed...)
		if v.recap == noRecap {
			v.recap = standing(ctx, root, cli.Vault, bannerStyle())
		}
		shown = short(v, bannerStyle(), <-width)
	} else {
		shown = banner(v, bannerStyle(), <-width)
	}
	forgetDeclined(declined) // the banner is built: a hook that timed out before now still has them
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
	say = "\nIf dk says good morning or this is the day's first session, read projects/dk/daily-brief.md, then open the morning with today's page and step 1 of that spec. Otherwise skip it."
	switch id := frontmatter(page)["id"]; {
	case !exists(page):
		say += " Today's page is missing; say so. Once it is built, name it by its nug id in plain prose, so glance links it."
	case id == "":
		say += " Today's page, " + page + ", has no nug id yet; name it by its id once mnemd gives it one."
	default:
		say += " Name the page as nug " + id + ", the id in plain prose: glance links it. ✗ backticks around the id (glance skips code), ✗ a markdown obsidian:// link (the terminal does not open it)."
	}
	say += "\nWhen dk asks what is open or owed, read journal/_index.md sections \"Needs a reply\" and \"Todo in RTM\" first (its age is the frontmatter dateModified); do not refetch Slack, mail or RTM whole.\n"
	return star, say
}

// link is text the banner draws as a terminal hyperlink (OSC 8) to url,
// when it has one and the style allows escape codes.
type link struct {
	text, url string
	para      string // the North Star nug's paragraph under its ★, shown under it
	page      bool   // a ★ read from the subject's page: shown, but a repo still drafts its North Star (b17cd7dba038)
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
	// a bead it closed, freed or set waiting is read again
	freed := freeReopened(ctx, bs.open())
	open := bs.open()
	notes, unclosed, _ := closeMerged(ctx, g.merged, open, sourceWait)
	v.notes = notes
	waiting := slices.ContainsFunc(open, func(b bead) bool { // its wait is new, or reworded since
		w := waitsFor(b)
		return unclosed[b.ID] && (w == "" || !slices.ContainsFunc(notes, func(n string) bool { return strings.Contains(n, b.ID+" stays open until this is true: "+w+";") }))
	})
	if freed || waiting || slices.ContainsFunc(v.notes, func(n string) bool { return strings.HasPrefix(n, "closed ") }) {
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
	s.prs, s.elsewhere, s.benched, s.red, s.unclosed = v.prs, g.elsewhere, benched(time.Now()), g.red, unclosed
	for i := range s.prs {
		s.prs[i].Unreplayed, s.prs[i].ReplayProse, _ = unreplayed(ctx, s.prs[i], bs.all)
	}
	if g.note == "" {
		readThreads(ctx, s.prs, s.benched)
	}
	v.notes = append(v.notes, <-g.findings...)
	if n := leftovers(ctx, ".", w.branch, g.merged); n != "" {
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
	s.me = cmp.Or(s.me, actor(ctx))
	s.all, s.due = bs.all, dueOf(ctx, bs.all, g.note == "" && g.elsewhereNote == "")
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
		wg.Go(func() { merged, mergedNote = mergedPRs(ctx, shownWait) })
		go func() { findings <- mergedFindings(ctx, time.Now()) }()
		wg.Go(func() { g.red = mainRed(ctx) })
		wg.Go(func() {
			// a read that fails stops nothing, but says so: the banner may name a bead to build that is in review elsewhere
			var err error
			if g.elsewhere, err = elsewherePRs(ctx, sourceWait); err != nil {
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
		if star, para := starText(string(src)); star != "" {
			return link{text: star, url: nugLink(nug.Path), para: para}
		}
	}
	if p, _ := readPage(ctx, root); p.Star.Text != "" {
		return link{text: p.Star.Text, url: nugLink(p.Path), page: true}
	}
	return starMissing
}

// starText is a North Star nug's ★ headline, its bold marks dropped, and
// the paragraph under it, its lines joined: the first lines of text after
// the ★, up to a blank line, a heading or a table; "" for each it lacks,
// and for a bold label in the paragraph's place: one bold run with a table,
// or nothing, after it.
// heading is a Markdown ATX heading line, trimmed: #s then a space.
var heading = regexp.MustCompile(`^#{1,6}(\s|$)`)

func starText(src string) (star, para string) {
	var words []string
	ended := false // the paragraph has ended; next is the first line after it
	next := ""
	for l := range strings.Lines(src) {
		if star == "" {
			if rest, ok := strings.CutPrefix(l, "★"); ok {
				star = strings.Trim(strings.TrimSpace(rest), "*")
			}
			continue
		}
		t := strings.TrimSpace(l)
		if ended {
			if t != "" {
				next = t
				break
			}
			continue
		}
		if heading.MatchString(t) || strings.HasPrefix(t, "|") {
			next = t
			break // a heading or a table: the measures are not shown
		}
		if t == "" && len(words) > 0 {
			ended = true // the paragraph's end
			continue
		}
		words = append(words, strings.Fields(t)...)
	}
	para = strings.Join(words, " ")
	label := strings.HasPrefix(para, "**") && strings.HasSuffix(para, "**") && strings.Count(para, "**") == 2
	if label && (next == "" || strings.HasPrefix(next, "|")) {
		para = "" // a label such as **Measures**: one bold run over a table, not a paragraph
	}
	return star, para
}
