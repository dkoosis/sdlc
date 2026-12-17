package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// repoNotesDir holds one file a repo, <repo>.txt, that the repo's own
// nightly check writes whole: one plain line a note, the first a count when
// there are two or more, empty when healthy.
func repoNotesDir() string { return filepath.Join(stateDir(), "health", "notes") }

// repoNotesStale is how long a notes file stands unwritten before the
// banner says its check stopped instead of repeating its lines.
const repoNotesStale = 36 * time.Hour

// repoNotes is the banner's lines from each repo's notes file, in the order
// of the files' names: each line of a fresh file when dir, the session's
// main checkout, is the repo it is named for, else its first line alone; or,
// in every repo, for a file unwritten in repoNotesStale, "mnemd's nightly
// check last ran on 2026-11-25, two days ago, so these notes may be out of
// date. Ask Claude to look into it." A directory or file it cannot read
// says nothing, so the banner's other lines still print.
func repoNotes(dir string, now time.Time) [][2]string {
	entries, err := os.ReadDir(repoNotesDir())
	if err != nil {
		return nil
	}
	var notes [][2]string
	for _, e := range entries {
		repo, ok := strings.CutSuffix(e.Name(), ".txt")
		if !ok || e.IsDir() {
			continue
		}
		path := filepath.Join(repoNotesDir(), e.Name())
		body, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		if age := now.Sub(info.ModTime()); age > repoNotesStale {
			notes = append(notes, [2]string{repo + "'s nightly check last ran on " + info.ModTime().Format(time.DateOnly) + ", " + daysAgo(int(age/(24*time.Hour))) + ", so these notes may be out of date. Ask Claude to look into it."})
			continue
		}
		for l := range strings.SplitSeq(string(body), "\n") {
			if l = strings.TrimSpace(l); l != "" {
				notes = append(notes, [2]string{l})
				if filepath.Base(dir) != repo {
					break
				}
			}
		}
	}
	return notes
}

// daysAgo is "one day ago", "two days ago", ..., "12 days ago".
func daysAgo(n int) string {
	words := []string{"", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine"}
	say := strconv.Itoa(n)
	if n > 0 && n < len(words) {
		say = words[n]
	}
	if n == 1 {
		return say + " day ago"
	}
	return say + " days ago"
}
