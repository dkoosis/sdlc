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

// lastRecap is what the banner shows of the last session: the last recap
// Claude Code saved (a line with subtype away_summary) in the newest
// transcript in folder that has one, not current's, dated. The transcript
// format is undocumented; with no recap found it says so, and never shows
// anything older or derived.
func lastRecap(folder, current string) string {
	files, _ := filepath.Glob(filepath.Join(folder, "*.jsonl"))
	mod := map[string]time.Time{}
	for _, f := range files {
		if fi, err := os.Stat(f); err == nil {
			mod[f] = fi.ModTime()
		}
	}
	slices.SortFunc(files, func(a, b string) int { return mod[b].Compare(mod[a]) })
	for _, f := range files {
		if current != "" && filepath.Base(f) == current+".jsonl" {
			continue
		}
		if r := recapIn(f); r != "" {
			return r
		}
	}
	return "Last time: no recap found"
}

// recapIn is the last recap in the transcript f, as the banner shows it,
// or "" when it has none.
func recapIn(f string) string {
	src, err := os.ReadFile(f)
	if err != nil {
		return ""
	}
	last := ""
	for line := range strings.Lines(string(src)) {
		if !strings.Contains(line, `"away_summary"`) {
			continue
		}
		var e struct{ Subtype, Content, Timestamp string }
		if decode(line, &e) != nil || e.Subtype != "away_summary" || e.Content == "" {
			continue
		}
		text := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(e.Content), "(disable recaps in /config)"))
		last = "Last time: " + text
		if t, err := time.Parse(time.RFC3339, e.Timestamp); err == nil {
			last = "Last time (" + t.Local().Format("01-02") + "): " + text
		}
	}
	return last
}
