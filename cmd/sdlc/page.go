package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// subject is the subject a folder belongs to, as mnemd page-lines reads
// its page: the nearest _index.md at or above the folder, or a repo's
// twin's. mnemd walks the folders and finds the twin, so sdlc names no page
// by path (R54).
type subject struct {
	ID   string `json:"id"`
	Path string `json:"path"`
	Star struct {
		Text string `json:"text"`
	} `json:"star"`
	Next      dated      `json:"next"`
	Standing  dated      `json:"standing"`
	Owed      dated      `json:"owed"`
	ReadFirst []pageLink `json:"readFirst"`
	Tasks     dated      `json:"tasks"`
	// People is the People line under Before you act, its links only
	// those to a person's nug.
	People dated `json:"people"`
	// OwedCount is how many open tasks the Tasks line's RTM tag holds,
	// waiting ones left out, as of RTM's feed's last run; nil when mnemd
	// could not count them.
	OwedCount *struct {
		Count int    `json:"count"`
		AsOf  string `json:"asOf"`
	} `json:"owedCount"`
}

// owedFresh is how old RTM's count may be and still show: rtm-nightly
// writes it once a day, so a day and a half allows one late run.
const owedFresh = 36 * time.Hour

// todo is "Todo: 2", the open tasks p's subject holds in RTM, linked to
// the RTM address on its page's Tasks line, as of now; none when nothing
// waits on dk or the count was not read, and then, when the page has a
// Tasks line to count, why, for the context.
func todo(p subject, now time.Time) (line link, note string) {
	tag := rtmLink(p)
	c := p.OwedCount
	switch {
	case c == nil && p.Tasks.Text == "":
		return link{}, ""
	case c == nil && tag == "":
		return link{}, "Todo line left out: the page's Tasks line has no RTM link that names a tag, so mnemd page-lines read no count.\n"
	case c == nil:
		return link{}, "Todo line left out: mnemd page-lines read no RTM count; RTM's feed nug or rtm-nightly's stamp could not be read.\n"
	}
	at, err := time.Parse(time.RFC3339, c.AsOf)
	switch {
	case err != nil:
		return link{}, "Todo line left out: RTM's count has no time it was read.\n"
	case now.Sub(at) > owedFresh:
		return link{}, "Todo line left out: RTM's count is as of " + c.AsOf + ", over 36 h old.\n"
	case c.Count == 0:
		return link{}, ""
	}
	return link{text: "Todo: " + strconv.Itoa(c.Count), url: tag}, ""
}

// rtmLink is the link on p's Tasks line that mnemd counts: the first
// whose address names an RTM tag, or "".
func rtmLink(p subject) string {
	for _, l := range p.Tasks.Links {
		if u, err := url.PathUnescape(l.Target); err == nil && strings.Contains(u, "tag:") {
			return l.Target
		}
	}
	return ""
}

// meeting is the first line of today's Schedule, on the vault's journal
// page, that names p's client, "14:00 Check-in with Acme", or "" when none
// does or the page is missing. A line names the client when its words hold
// one of the names the page gives (clientNames) whole, so a title that
// names the client some other way, or by part of a person's name, is left
// out, not guessed at. A person's name beside a word with a capital, as
// "Jane" in "Jane Smith" or "Mary Jane", is part of another name, so it
// does not count (holds). A Prep line, an italic line (Sunrise) and a done one, an
// activity logged with ✓, are not meetings. Wikilinks show their text and
// #tags are dropped.
func meeting(p subject, vault string, now time.Time) string {
	names := clientNames(p, vault)
	src, err := os.ReadFile(journalPage(vault, now))
	if err != nil || len(names) == 0 {
		return ""
	}
	_, block, _ := strings.Cut(string(src), "<!-- brief: schedule -->")
	block, _, _ = strings.Cut(block, "<!-- /brief -->")
	for line := range strings.Lines(block) {
		m := scheduleLine.FindStringSubmatch(strings.TrimSpace(line))
		if len(m) < 3 || strings.HasPrefix(m[2], "*") || strings.Contains(m[2], "✓") || strings.TrimSuffix(strings.Fields(m[2])[0], ":") == "Prep" {
			continue
		}
		text := wikilink.ReplaceAllString(m[2], "$1")
		title := strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' })
		if slices.ContainsFunc(names, func(n name) bool { return holds(title, n) }) {
			return m[1] + " " + strings.Join(slices.DeleteFunc(strings.Fields(text), func(f string) bool { return strings.HasPrefix(f, "#") }), " ")
		}
	}
	return ""
}

// name is one name a page gives its client, as lower-case words; person
// when it names one of its people.
type name struct {
	words  []string
	person bool
}

// clientNames is each name p's page gives its client: the client's folder
// under projects/, the RTM tag on p's Tasks line, and for each person its
// People line links to, the name the link shows ("Jane") and the name of
// their nug ("jane-doe", Jane Doe).
func clientNames(p subject, vault string) []name {
	var names []name
	if rel, err := filepath.Rel(filepath.Join(vault, "projects"), filepath.Dir(p.Path)); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
		names = append(names, name{words: []string{strings.ToLower(strings.Split(filepath.ToSlash(rel), "/")[0])}})
	}
	u, _ := url.PathUnescape(rtmLink(p))
	if _, tag, ok := strings.Cut(u, "tag:"); ok && len(words(tag)) > 0 {
		names = append(names, name{words: words(tag)[:1]})
	}
	for _, l := range p.People.Links {
		nug := strings.TrimSuffix(filepath.Base(l.Target), ".md")
		for _, w := range [][]string{words(l.Text), words(strings.ReplaceAll(nug, "-", " "))} {
			if len(w) > 0 {
				names = append(names, name{words: w, person: true})
			}
		}
	}
	return names
}

// holds says whether title's words hold n's, in order and side by side,
// with case ignored. A person's name must start with a capital, so "Bill"
// is not "Pay the bill", and must not run on into a word with a capital
// either side, "Jane Smith" or "Mary Jane", but for the title's first
// word, which has one anyway ("Call Jane").
func holds(title []string, n name) bool {
	capital := func(i int) bool {
		r, _ := utf8.DecodeRuneInString(title[i])
		return unicode.IsUpper(r)
	}
	for i := 0; i+len(n.words) <= len(title); i++ {
		next := i + len(n.words)
		if slices.EqualFunc(title[i:next], n.words, strings.EqualFold) &&
			(!n.person || capital(i) && (i < 2 || !capital(i-1)) && (next == len(title) || !capital(next))) {
			return true
		}
	}
	return false
}

// scheduleLine is a Schedule line, "- **14:00** Check-in with Acme" or
// "- **14:00–14:45** Check-in with Acme": its start time and its text.
var scheduleLine = regexp.MustCompile(`^- \*\*(\d\d:\d\d)(?:[–-]\d\d:\d\d)?\*\* (.+)$`)

// wikilink is [[target|text]] or [[target]], and its text or target.
var wikilink = regexp.MustCompile(`\[\[(?:[^\]|]*\|)?([^\]]*)\]\]`)

// words is s's words, lower case, split at anything but a letter, a digit
// or a hyphen.
func words(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' })
}

// dated is a page's line, the date it was written and its links, markdown
// or wikilinks.
type dated struct {
	Date  string     `json:"date"`
	Text  string     `json:"text"`
	Links []pageLink `json:"links"`
}

// pageLink is a link on a page: its text and where it goes, a URL or a
// file under the vault (linkTarget).
type pageLink struct {
	Text   string `json:"text"`
	Target string `json:"target"`
}

// linkTarget is where target, a link on page, goes: a URL as it is, else
// the file under vault it names, a wikilink's nug with .md added and the
// page itself for a heading on it.
func linkTarget(target, page, vault string) string {
	file, _, _ := strings.Cut(target, "#") // a heading is not part of the file's name
	switch {
	case strings.Contains(target, "://"):
		return target
	case file == "":
		return page
	case filepath.Ext(file) == "":
		return filepath.Join(vault, file+".md") // a wikilink names its nug without .md
	}
	return filepath.Join(vault, file)
}

// linked is l's text as dk sees it: each link, [text](target) or a
// wikilink, [[target|text]] or [[target]], its text alone,
// an OSC 8 link to its URL or, for a file under the vault, to the file in
// strand as the ★'s link is (nugLink). Plain, for the context, it is the
// text as written.
func linked(l dated, page, vault string, st style) string {
	if st == plain {
		return l.Text
	}
	s := l.Text
	for _, k := range l.Links {
		to := linkTarget(k.Target, page, vault)
		if !strings.Contains(to, "://") {
			to = nugLink(to)
		}
		for _, form := range []string{"[" + k.Text + "](" + k.Target + ")", "[[" + k.Target + "|" + k.Text + "]]", "[[" + k.Target + "]]"} {
			if strings.Contains(s, form) {
				s = strings.Replace(s, form, st.link(to, k.Text), 1)
				break
			}
		}
	}
	return s
}

// standing is standingLine of root's page, or "" when mnemd does not
// answer within sourceWait, so the banner goes on without it.
func standing(ctx context.Context, root, vault string, st style) string {
	ctx, cancel := context.WithTimeout(ctx, sourceWait)
	defer cancel()
	p, _ := readPage(ctx, root)
	return standingLine(p, vault, st)
}

// standingLine is the line dk sees in place of a recap when there is none:
// the first sentence of p's Standing line, its links drawn in st (linked),
// "Standing (11-12): the freeze is over.", or "" when it has none.
func standingLine(p subject, vault string, st style) string {
	line := p.Standing
	line.Text = firstSentence(strings.TrimSpace(line.Text))
	if line.Text == "" {
		return ""
	}
	head := "Standing"
	if d, err := time.Parse(time.DateOnly, line.Date); err == nil {
		head += " (" + d.Format("01-02") + ")"
	}
	return head + ": " + linked(line, p.Path, vault, st)
}

// mdLink is a markdown link, [text](address).
var mdLink = regexp.MustCompile(`\[[^\]]*\]\([^)]*\)`)

// firstSentence is text up to the first period before a space, or all of
// it: a line cut short misleads, and a long one is only skimmed. A period
// inside a link does not end a sentence, nor one after a single letter
// ("e.g.", "J."; a label, "Plan B.", cannot be told from an initial, and
// the line then runs on whole), nor one after a number ("#565", "11-10") unless the next
// word, its markdown aside ("**Next**"), starts with a capital.
func firstSentence(text string) string {
	links := append(mdLink.FindAllStringIndex(text, -1), wikilink.FindAllStringIndex(text, -1)...)
	for i := 0; i+1 < len(text); i++ {
		if text[i] != '.' || text[i+1] != ' ' || slices.ContainsFunc(links, func(l []int) bool { return l[0] <= i && i < l[1] }) {
			continue
		}
		word := text[strings.LastIndexAny(text[:i], " .")+1 : i]
		next, _ := utf8.DecodeRuneInString(strings.TrimLeft(text[i+1:], " *_[`"))
		only, size := utf8.DecodeRuneInString(word)
		if (size == len(word) && unicode.IsLetter(only)) || (strings.Trim(word, "#0123456789-/,:") == "" && !unicode.IsUpper(next)) {
			continue
		}
		return text[:i+1]
	}
	return text
}

// readPage is dir's page, or false when it has none, or mnemd cannot
// answer: a page with no ★ still shows, so dk sees the gap (R13).
func readPage(ctx context.Context, dir string) (subject, bool) {
	var p subject
	raw, err := command(ctx, "mnemd", "page-lines", "--", dir)
	if err != nil || json.Unmarshal([]byte(raw), &p) != nil {
		return subject{}, false
	}
	return p, p.Path != ""
}

// pageHook is the SessionStart hook in a folder bd does not track: its
// page's ★ and Next line, or nothing when it has no page (R52, R54), and
// for the context its notes (pageNotes). Where the work stands is the
// folder's last recap, as in a repo, else the page's Standing line (R51).
func pageHook(ctx context.Context, vault string, out io.Writer) error {
	dir, err := os.Getwd()
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, hookWait)
	defer cancel()
	due := dueContext(ctx, dir, vault)
	if isVault(vault, dir) || isVault(os.Getenv("HOME"), dir) {
		return startHook(ctx, vault, dir, due, out)
	}
	p, ok := readPage(ctx, dir)
	if !ok {
		if d := dueSection(<-due); d != "" {
			return writeHook(out, "", d)
		}
		return nil
	}
	found := make(chan string, 1)
	go func() { found <- lastRecap(transcripts(os.Getenv("HOME"), dir), session(os.Stdin)) }() // the session's own recaps are not shown
	var recap string
	select {
	case recap = <-found:
	case <-ctx.Done(): // a long scan costs the recap, not the banner: the Standing line stands in
	}
	day := meeting(p, vault, time.Now())
	return writeHook(out, "\n"+pageBanner(p, recap, vault, day, bannerStyle(), termWidth(ctx)), pageBanner(p, recap, vault, day, plain, 80)+pageNotes(p, vault)+dueSection(<-due))
}

// pageNotes is what the session's context gets from the page beside the
// report (R55): its Read first links, each a file under the vault Claude can
// open or a URL, and what dk owes, or "" when the page has neither. dk's
// banner does not get them: the page already holds them for him. Last, why
// the Todo line is left out, when RTM's count was not read (todo).
func pageNotes(p subject, vault string) string {
	var b strings.Builder
	if len(p.ReadFirst) > 0 {
		b.WriteString("\nRead first, as the subject's page says:\n")
	}
	for _, l := range p.ReadFirst {
		fmt.Fprintf(&b, "- %s: %s\n", l.Text, linkTarget(l.Target, p.Path, vault))
	}
	if p.Owed.Text != "" {
		fmt.Fprintf(&b, "Owed by dk (%s): %s\n", p.Owed.Date, p.Owed.Text)
	}
	_, note := todo(p, time.Now())
	return b.String() + note
}

// pageBanner is the page's ★, linked to it, or north star missing! when
// mnemd hands over no star; under it, dimmed, where the work stands: recap,
// the folder's last, or with none the page's Standing line (standingLine);
// and its Next line in R52's one
// line, "▶ page · Next line of 11-10  →  send Acme the draft": no stage is
// read from a page, so the facts name the page and the line's date, and
// the step is the line, its links drawn in st (linked). Under it, the Todo
// line (todoLine), with day, today's meeting for the page's client
// (meeting).
func pageBanner(p subject, recap, vault, day string, st style, width int) string {
	var b strings.Builder
	star := link{text: p.Star.Text, url: nugLink(p.Path)}
	if star.text == "" {
		star.text = starMissing.text // the gap is dk's to see, and the link opens the page to fill it
	}
	b.WriteString(starBar(star, st, width))
	if recap == noRecap {
		recap = standingLine(p, vault, st)
	}
	if recap != "" {
		b.WriteString(st.dim(indented(recap, width)) + "\n")
	}
	if p.Next.Text != "" {
		facts := "Next line"
		if d, err := time.Parse(time.DateOnly, p.Next.Date); err == nil {
			facts += " of " + d.Format("01-02")
		}
		b.WriteString(stepLine("page", facts, linked(p.Next, p.Path, vault, st), st, width))
	}
	line, _ := todo(p, time.Now())
	return b.String() + todoLine(line, day, st)
}

// startHook is the SessionStart hook at the vault root or in the home dir,
// where no one subject's page holds: at the vault root the daily brief's ★
// and, for the context, its instruction (R12); in either, for the context,
// each subject's Next line (nextLines), then what is due (dueContext);
// nothing in the home dir when neither has a line.
func startHook(ctx context.Context, vault, dir string, due <-chan []owed, out io.Writer) error {
	lines := nextLines(ctx, vault) + dueSection(<-due)
	if !isVault(vault, dir) {
		if lines == "" {
			return nil
		}
		return writeHook(out, "", lines)
	}
	star, say := dailyBrief(vault, time.Now())
	return writeHook(out, "\n"+starBar(star, bannerStyle(), termWidth(ctx)), starBar(star, plain, 80)+say+lines)
}

// maxNext is how many subjects' Next lines a session start lists.
const maxNext = 14

// nextLines is, for the context, each subject page's Next line, newest
// date first and at most maxNext, under one heading: "- dk/sdlc (page
// ecc0b3aa662b), Next dated 11-22: <its first sentence>", or "" when no
// page has one. A page mnemd page-lines cannot read within sourceWait is
// left out.
func nextLines(ctx context.Context, vault string) string {
	folders := subjectFolders(vault)
	pages := make([]subject, len(folders))
	var wg sync.WaitGroup
	for i, f := range folders {
		wg.Go(func() {
			ctx, cancel := context.WithTimeout(ctx, sourceWait)
			defer cancel()
			pages[i], _ = readPage(ctx, f)
		})
	}
	wg.Wait()
	type row struct{ folder, date, line string }
	var rows []row
	for i := range pages {
		p := &pages[i]
		if strings.TrimSpace(p.Next.Text) == "" {
			continue
		}
		rel, _ := filepath.Rel(vault, folders[i])
		name := strings.SplitN(filepath.ToSlash(rel), "/", 2)[1] // the folder under projects/ or areas/
		line := "- " + name + " (page " + p.ID + "), Next"
		if d, err := time.Parse(time.DateOnly, p.Next.Date); err == nil {
			line += " dated " + d.Format("01-02")
		}
		next := p.Next
		next.Text = firstSentence(strings.TrimSpace(next.Text))
		rows = append(rows, row{name, p.Next.Date, line + ": " + linked(next, p.Path, vault, plain) + "\n"})
	}
	if len(rows) == 0 {
		return ""
	}
	slices.SortFunc(rows, func(a, b row) int { return cmp.Or(cmp.Compare(b.date, a.date), cmp.Compare(a.folder, b.folder)) })
	shown := rows[:min(len(rows), maxNext)]
	var b strings.Builder
	fmt.Fprintf(&b, "\nNext steps from dk's subject pages, newest date first (%d of %d shown). Open a page with mnemd recall --id <id>.\n", len(shown), len(rows))
	for _, r := range shown {
		b.WriteString(r.line)
	}
	return b.String()
}

// subjectFolders is each folder under the vault's projects/ and areas/
// that holds a page (_index.md): not the two face pages themselves, nor a
// folder under archive/ or inquiries/ or a dot-folder, by mnemd's rule
// (subjectPages), which sdlc may not import.
func subjectFolders(vault string) []string {
	folders := []string{} // never nil, so nilaway accepts the callers that index it
	for _, top := range []string{"projects", "areas"} {
		base := filepath.Join(vault, top)
		_ = filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error { // an unreadable folder lists no subject
			switch {
			case err != nil:
				return fs.SkipDir
			case !d.IsDir() || path == base:
				return nil
			case strings.HasPrefix(d.Name(), ".") || d.Name() == "media" || d.Name() == "archive" || d.Name() == "inquiries":
				return fs.SkipDir
			case exists(filepath.Join(path, "_index.md")):
				folders = append(folders, path)
			}
			return nil
		})
	}
	return folders
}
