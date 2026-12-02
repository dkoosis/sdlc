package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// pullTimeout is the longest one repo's bd dolt pull may take.
const pullTimeout = time.Minute

// pullNotesFile is the banner's notes file for the pull: one line naming the
// repos it could not pull, or no file when it pulled them all.
func pullNotesFile() string { return filepath.Join(repoNotesDir(), "beads.txt") }

// pullBeads pulls each repo's beads from its Dolt remote, so a bead filed on
// another machine, as trixi's nightly learn pass files and pushes them, shows
// here within 15 minutes: bd pushes on its own but never pulls. The 15-minute
// job runs it, outside any session, so no session waits on it and an offline
// Mac fails none. A repo with no bd database, no remote or nothing pushed to
// it has nothing to pull. The repos it could not pull are one banner line
// until a later run pulls them.
func (h Health) pullBeads(ctx context.Context) error {
	repos, _ := h.repos()
	var failed []string
	why := ""
	for _, dir := range repos {
		if !exists(filepath.Join(dir, ".beads", "embeddeddolt")) {
			continue
		}
		pull, cancel := context.WithTimeout(ctx, pullTimeout)
		_, err := commandIn(pull, dir, "bd", "dolt", "pull")
		cancel()
		if err == nil || nothingToPull(err.Error()) {
			continue
		}
		failed = append(failed, filepath.Base(dir))
		if why == "" {
			why = pullWhy(err.Error())
		}
	}
	if len(failed) == 0 {
		return writeLines(pullNotesFile(), nil)
	}
	line := fmt.Sprintf("beads not pulled in %s (%s), so a bead filed on trixi may be missing here: %s. Ask Claude to look into it.",
		plural(len(failed), "repo"), strings.Join(failed, ", "), why)
	return writeLines(pullNotesFile(), [][]string{{line}})
}

// nothingToPull is whether bd's error says the repo has no Dolt remote, or
// one nothing was ever pushed to.
func nothingToPull(msg string) bool {
	return strings.Contains(msg, "no remote") || strings.Contains(msg, "No remotes configured") || strings.Contains(msg, "no branches found in remote")
}

// pullWhy is bd's reason a pull failed, after its last "error: ", on one line.
func pullWhy(msg string) string {
	why := msg
	if i := strings.LastIndex(strings.ToLower(msg), "error: "); i >= 0 {
		why = msg[i+len("error: "):]
	}
	return strings.TrimSuffix(oneLine(why), ".")
}
