package main

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// transcripts is the folder where Claude Code keeps the transcripts of
// sessions opened in dir: dir with each character not a letter or digit as -.
func transcripts(home, dir string) string {
	return filepath.Join(home, ".claude", "projects", regexp.MustCompile(`[^a-zA-Z0-9]`).ReplaceAllString(dir, "-"))
}

// lastRecap is what the banner shows of the last session: the newest recap
// Claude Code saved (a line with subtype away_summary) in any transcript in
// folder but current's, dated. Sessions run side by side, so it goes by the
// recap's own time; a transcript last written before the best recap found
// cannot hold a newer one, so the walk stops there. The transcript format is
// undocumented; with no recap found it says so, and never shows anything
// older or derived.
func lastRecap(folder, current string) string {
	files, _ := filepath.Glob(filepath.Join(folder, "*.jsonl"))
	mod := map[string]time.Time{}
	for _, f := range files {
		if fi, err := os.Stat(f); err == nil {
			mod[f] = fi.ModTime()
		}
	}
	slices.SortFunc(files, func(a, b string) int { return mod[b].Compare(mod[a]) })
	var best recap
	for _, f := range files {
		if mod[f].Before(best.at) {
			break
		}
		if filepath.Base(f) == current+".jsonl" {
			continue
		}
		if r := recapIn(f); r.at.After(best.at) {
			best = r
		}
	}
	if best.text == "" {
		return "Last time: no recap found"
	}
	return "Last time (" + best.at.Local().Format("01-02") + "): " + best.text
}

// recap is a recap's text and when Claude Code wrote it.
type recap struct {
	at   time.Time
	text string
}

// recapIn is the newest recap in the transcript f; a recap with no readable
// time is not one.
func recapIn(f string) recap {
	var last recap
	src, err := os.ReadFile(f)
	if err != nil {
		return last
	}
	for line := range strings.Lines(string(src)) {
		if !strings.Contains(line, `"away_summary"`) {
			continue
		}
		var e struct{ Subtype, Content, Timestamp string }
		if decode(line, &e) != nil || e.Subtype != "away_summary" || e.Content == "" {
			continue
		}
		at, err := time.Parse(time.RFC3339, e.Timestamp)
		if err == nil && at.After(last.at) {
			last = recap{at: at, text: strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(e.Content), "(disable recaps in /config)"))}
		}
	}
	return last
}
