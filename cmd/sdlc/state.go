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
// so dk turns a bot on or off with no build. No file, or none named, is no
// bot: they spent paid quota on findings that gave no value (dk,
// 2026-10-21).
func rotationFile() string {
	return filepath.Join(stateDir(), "rotation")
}

// rulesSeenFile holds, for each repo, the main commit whose rules dk last
// saw in the banner: a line "<git common dir><TAB><sha>" each.
func rulesSeenFile() string {
	return filepath.Join(stateDir(), "rules.seen")
}

// benchFile is the record of who is out of budget, a line
// "name<TAB>until<TAB>why<TAB>kind" each, written by sdlc when a bot says so
// (benchNotices); a line without why or kind still reads (oldKind). It is outside the plugin,
// whose files every update replaces.
func benchFile() string {
	return filepath.Join(stateDir(), "benched.tsv")
}

// stateDir is where sdlc keeps its state: the bench, the quotas, the logs.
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
// there are none.
func writeLines(path string, lines [][]string) error {
	if len(lines) == 0 {
		if err := os.Remove(path); !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	var b strings.Builder
	for _, f := range lines {
		b.WriteString(strings.Join(f, "\t") + "\n")
	}
	return os.WriteFile(path, []byte(b.String()), 0o600)
}

// firstLine is s's first line, cut to n runes.
func firstLine(s string, n int) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return clip(s, n+1) // n runes and the …
}

// quotaFile is the record of each vendor read, a line
// "name<TAB>state<TAB>until<TAB>why<TAB>read at<TAB>used<TAB>resets<TAB>usage page<TAB>window"
// each, beside benchFile; window is the length in whole seconds of the
// window used and resets describe, empty when unknown. The banner reads these files, never a vendor;
// glance draws them.
func quotaFile() string {
	return filepath.Join(stateDir(), "quota.tsv")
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

// watchPath is the file under the state directory for watch key key, a
// repo's git common dir and a session, ending in ext.
func watchPath(key, ext string) string {
	return filepath.Join(stateDir(), "watch", strings.ReplaceAll(strings.Trim(key, "/"), "/", "-")+ext)
}

// statePath is elem joined under stateDir; with none, stateDir itself.
func statePath(elem ...string) string {
	return filepath.Join(append([]string{stateDir()}, elem...)...)
}

// lockPath is the file start's lock named name takes.
func lockPath(name string) string {
	return filepath.Join(stateDir(), "locks", strings.ReplaceAll(name, "/", "-")+".lock")
}

// wrapPath records the commit wrap last listed escapes from, for the repo at root.
func wrapPath(root string) string {
	return filepath.Join(stateDir(), "wrap", strings.ReplaceAll(root, "/", "-"))
}
