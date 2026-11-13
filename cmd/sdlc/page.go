package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"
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
	Next struct {
		Date string `json:"date"`
		Text string `json:"text"`
	} `json:"next"`
}

// readPage is dir's page, or false when it has none with a ★ or a Next
// line, or mnemd cannot answer: a banner with nothing in it costs dk a look.
func readPage(ctx context.Context, dir string) (subject, bool) {
	var p subject
	raw, err := command(ctx, "mnemd", "page-lines", "--", dir)
	if err != nil || json.Unmarshal([]byte(raw), &p) != nil {
		return subject{}, false
	}
	return p, p.Star.Text != "" || p.Next.Text != ""
}

// pageHook is the SessionStart hook in a folder bd does not track: its
// page's ★ and Next line, or nothing when it has no page (R47, R49).
func pageHook(ctx context.Context, out io.Writer) error {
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
	return writeHook(out, "\n"+pageBanner(p, bannerStyle(), termWidth(ctx)), pageBanner(p, plain, 80))
}

// pageBanner is the page's ★, linked to it, or north star missing! when
// mnemd hands over no star, and its Next line in R47's one
// line, "▶ page · Next line of 11-10  →  send Acme the draft": no stage is
// read from a page, so the facts name the page and the line's date, and
// the step is the line.
func pageBanner(p subject, st style, width int) string {
	var b strings.Builder
	star := link{text: p.Star.Text, url: nugLink(p.Path)}
	if star.text == "" {
		star.text = starMissing.text // the gap is dk's to see, and the link opens the page to fill it
	}
	b.WriteString(starBar(star, st, width))
	if p.Next.Text != "" {
		facts := "page · Next line"
		if d, err := time.Parse(time.DateOnly, p.Next.Date); err == nil {
			facts += " of " + d.Format("01-02")
		}
		const arrow = "  →  "
		fmt.Fprintf(&b, "%s %s%s%s\n", st.gold("▶"), st.sgr("1", facts), arrow, wrap(p.Next.Text, width-2-utf8.RuneCountInString(facts+arrow), "  "))
	}
	return b.String()
}
