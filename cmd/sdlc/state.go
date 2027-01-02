package main

import (
	"cmp"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// rotationFile names the bots in the rotation, one a line, in turn order,
// each with the GitHub owners it serves if not all (readRotation), so dk
// turns a bot on or off with no build. No file, or none named, is no bot:
// they spent paid quota on findings that gave no value.
func rotationFile() string {
	return filepath.Join(stateDir(), "rotation")
}

// rulesSeenFile holds, for each repo, the main commit whose rules dk last
// saw in the banner: a line "<git common dir><TAB><sha>" each.
func rulesSeenFile() string {
	return filepath.Join(stateDir(), "rules.seen")
}

// digestFile holds the time of the last digest of rule changes (Digest).
func digestFile() string { return filepath.Join(stateDir(), "rules.digest") }

// digestFailedFile holds why the last digest failed; none once one is filed.
func digestFailedFile() string { return filepath.Join(stateDir(), "rules.digest.failed") }

// declinedFile holds each digest dk declined until a session start shows it
// to him, a line "title<TAB>reason" each.
func declinedFile() string { return filepath.Join(stateDir(), "rules.declined") }

// benchFile is the record of who is out of budget, a line
// "name<TAB>until<TAB>why" each, written by sdlc when a bot says so
// (benchNotices); a line without why still reads. It is outside the plugin,
// whose files every update replaces.
func benchFile() string {
	return filepath.Join(stateDir(), "benched.tsv")
}

// asksFile holds each review request GitHub did not show once sdlc made it,
// "PR URL<TAB>bot<TAB>time" each (recordAsk).
func asksFile() string {
	return filepath.Join(stateDir(), "asks.tsv")
}

// stateDir is where sdlc keeps its state: the bench, the logs.
func stateDir() string {
	dir := os.Getenv("XDG_STATE_HOME")
	if dir == "" {
		dir = filepath.Join(os.Getenv("HOME"), ".local", "state")
	}
	return filepath.Join(dir, "sdlc")
}

// readLines is path's lines but the empty ones, each split at its tabs. No
// file, none.
func readLines(path string) [][]string {
	data, _ := os.ReadFile(path)
	var out [][]string
	for line := range strings.SplitSeq(string(data), "\n") {
		if line != "" {
			out = append(out, strings.Split(line, "\t"))
		}
	}
	return out
}

// writeLines puts lines in path, each joined by tabs, or removes it when
// there are none. It writes a file beside path and renames it over, so a
// failed write leaves the last good file.
func writeLines(path string, lines [][]string) error {
	if len(lines) == 0 {
		if err := os.Remove(path); !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	var b strings.Builder
	for _, f := range lines {
		b.WriteString(strings.Join(f, "\t") + "\n")
	}
	return writeWhole(path, []byte(b.String()))
}

// writeWhole puts data in path, making its dir: it writes a file beside path
// and renames it over, so a reader never sees half of it and a failed write
// leaves the last good file.
func writeWhole(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil { //nolint:gosec // G703: each caller names a file of its own, never input from outside
		return err
	}
	return os.Rename(tmp, path)
}

// firstLine is s's first line, cut to n runes.
func firstLine(s string, n int) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return clip(s, n+1) // n runes and the …
}

// reviewPath is the file under the state directory where the review of
// branch keeps what ext names: its log, or ship's count of its first read.
func reviewPath(branch, ext string) string {
	p := filepath.Join(stateDir(), "review", strings.ReplaceAll(cmp.Or(branch, "HEAD"), "/", "-")+ext)
	_ = os.MkdirAll(filepath.Dir(p), 0o755) // a write there says why if it failed
	return p
}

// sweptPath lists the worktrees sweeps have made, one path a line, so fix
// takes up a builder's worktree but never another session's.
func sweptPath() string { return filepath.Join(stateDir(), "sweep", "worktrees") }

func runsFile() string { return filepath.Join(stateDir(), "sweep", "runs.jsonl") }

func sweepLog(name string) string {
	return filepath.Join(stateDir(), "sweep", name+".log")
}

// lockPath is the file start's lock named name takes.
func lockPath(name string) string {
	return filepath.Join(stateDir(), "locks", strings.ReplaceAll(name, "/", "-")+".lock")
}

// wrapPath records the commit wrap last listed escapes from, for the repo at root.
func wrapPath(root string) string {
	return filepath.Join(stateDir(), "wrap", strings.ReplaceAll(root, "/", "-"))
}
