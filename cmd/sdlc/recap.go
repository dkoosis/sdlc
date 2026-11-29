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

// repoTranscripts is the transcript folders of every session run in the
// repo whose checkout dir tops: its main checkout's and one for each folder
// that is or was under its .claude/worktrees. Claude Code names a folder
// by its path alone, so a removed worktree's sessions still count.
func repoTranscripts(home, dir string) []string {
	main, _, _ := strings.Cut(dir, string(filepath.Separator)+filepath.Join(".claude", "worktrees")+string(filepath.Separator))
	trees, _ := filepath.Glob(transcripts(home, filepath.Join(main, ".claude", "worktrees")) + "-*")
	return append([]string{transcripts(home, main)}, trees...)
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
		if t, _ := readTranscript(f); t.recap.at.After(best.at) {
			best = t.recap
		}
	}
	if best.text == "" {
		return noRecap
	}
	return "Last time (" + best.at.Local().Format("01-02") + "): " + best.text
}

// noRecap is lastRecap with no recap found.
const noRecap = "Last time: no recap found"

// recap is a recap's text and when Claude Code wrote it.
type recap struct {
	at   time.Time
	text string
}
