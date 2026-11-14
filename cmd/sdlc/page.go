package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// subject is the subject a folder belongs to, as mnemd page-lines reads
// its page: the nearest _index.md at or above the folder, or a repo's
// twin's. mnemd walks the folders and finds the twin, so sdlc names no page
// by path (R49).
type subject struct {
	Path string `json:"path"`
	Star struct {
		Text string `json:"text"`
	} `json:"star"`
	Next      dated `json:"next"`
	Standing  dated `json:"standing"`
	Owed      dated `json:"owed"`
	ReadFirst []struct {
		Text   string `json:"text"`
		Target string `json:"target"`
	} `json:"readFirst"`
	Tasks struct {
		Text  string `json:"text"`
		Links []struct {
			Target string `json:"target"`
		} `json:"links"`
	} `json:"tasks"`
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
	tag := ""
	for _, l := range p.Tasks.Links { // the link mnemd counts: the first that names a tag
		if u, err := url.PathUnescape(l.Target); err == nil && strings.Contains(u, "tag:") {
			tag = l.Target
			break
		}
	}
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

// dated is a page's line and the date it was written.
type dated struct {
	Date string `json:"date"`
	Text string `json:"text"`
}

// standing is the line dk sees in place of a recap when there is none:
// the first sentence of the Standing line of root's page, "Standing
// (11-12): the freeze is over.", or "" when it has none or mnemd does not
// answer within sourceWait, so the banner goes on without it.
func standing(ctx context.Context, root string) string {
	ctx, cancel := context.WithTimeout(ctx, sourceWait)
	defer cancel()
	p, _ := readPage(ctx, root)
	text := strings.TrimSpace(p.Standing.Text)
	if text == "" {
		return ""
	}
	if i := strings.Index(text, ". "); i >= 0 {
		text = text[:i+1]
	}
	head := "Standing"
	if d, err := time.Parse(time.DateOnly, p.Standing.Date); err == nil {
		head += " (" + d.Format("01-02") + ")"
	}
	return head + ": " + text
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
// page's ★ and Next line, or nothing when it has no page (R47, R49), and
// for the context its notes (pageNotes).
func pageHook(ctx context.Context, vault string, out io.Writer) error {
	dir, err := os.Getwd()
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, hookWait)
	defer cancel()
	p, ok := readPage(ctx, dir)
	if !ok {
		return nil
	}
	return writeHook(out, "\n"+pageBanner(p, bannerStyle(), termWidth(ctx)), pageBanner(p, plain, 80)+pageNotes(p, vault))
}

// pageNotes is what the session's context gets from the page beside the
// report (R50): its Read first links, each a file under the vault Claude can
// open or a URL, and what dk owes, or "" when the page has neither. dk's
// banner does not get them: the page already holds them for him. Last, why
// the Todo line is left out, when RTM's count was not read (todo).
func pageNotes(p subject, vault string) string {
	var b strings.Builder
	if len(p.ReadFirst) > 0 {
		b.WriteString("\nRead first, as the subject's page says:\n")
	}
	for _, l := range p.ReadFirst {
		target, _, _ := strings.Cut(l.Target, "#") // a heading is not part of the file's name
		switch {
		case strings.Contains(l.Target, "://"):
			target = l.Target
		case target == "":
			target = p.Path // a heading on the page itself
		case filepath.Ext(target) == "":
			target = filepath.Join(vault, target+".md") // a wikilink names its nug without .md
		default:
			target = filepath.Join(vault, target)
		}
		fmt.Fprintf(&b, "- %s: %s\n", l.Text, target)
	}
	if p.Owed.Text != "" {
		fmt.Fprintf(&b, "Owed by dk (%s): %s\n", p.Owed.Date, p.Owed.Text)
	}
	_, note := todo(p, time.Now())
	return b.String() + note
}

// pageBanner is the page's ★, linked to it, or north star missing! when
// mnemd hands over no star, and its Next line in R47's one
// line, "▶ page · Next line of 11-10  →  send Acme the draft": no stage is
// read from a page, so the facts name the page and the line's date, and
// the step is the line. Under it, the Todo line (todoLine).
func pageBanner(p subject, st style, width int) string {
	var b strings.Builder
	star := link{text: p.Star.Text, url: nugLink(p.Path)}
	if star.text == "" {
		star.text = starMissing.text // the gap is dk's to see, and the link opens the page to fill it
	}
	b.WriteString(starBar(star, st, width))
	if p.Next.Text != "" {
		facts := "Next line"
		if d, err := time.Parse(time.DateOnly, p.Next.Date); err == nil {
			facts += " of " + d.Format("01-02")
		}
		b.WriteString(stepLine("page", facts, p.Next.Text, st, width))
	}
	line, _ := todo(p, time.Now())
	return b.String() + todoLine(line, st)
}
