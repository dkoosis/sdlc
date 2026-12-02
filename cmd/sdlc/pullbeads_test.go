package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// TestPullBeads: the 15-minute job pulls each repo's beads, so a bead
// trixi filed shows here; the repos it could not pull are one banner line,
// gone once a run pulls them all.
func TestPullBeads(t *testing.T) {
	root, bin := t.TempDir(), t.TempDir()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	calls := filepath.Join(t.TempDir(), "calls")
	t.Setenv("PULL_CALLS", calls)
	// bd answers by the repo it runs in, as bd 1.3.0 does.
	must(t, os.WriteFile(filepath.Join(bin, "bd"), []byte(`#!/bin/sh
[ "$*" = "dolt pull" ] || { echo "unexpected: $*" >&2; exit 9; }
repo=$(basename "$PWD")
echo "$repo" >>"$PULL_CALLS"
case $repo in
ok) echo "Pull complete." ;;
stomp|stomp2) printf 'Error: merge origin/main: Error 1105: error: local changes would be stomped by merge:\n\tevents\n Please commit your changes before you merge.\n' >&2; exit 1 ;;
offline) echo "Error: fetch from origin/main: dial tcp: lookup github.com: no such host" >&2; exit 1 ;;
noremote) echo "Error: fetch from origin/main: Error 1105: no remote" >&2; exit 1 ;;
unpushed) echo "Error: fetch from origin/main: Error 1105: fetch failed: no branches found in remote 'origin'" >&2; exit 1 ;;
*) echo "called in $repo" >&2; exit 1 ;;
esac
`), 0o755))
	t.Setenv("PATH", bin+":/bin:/usr/bin")
	repo := func(name string, db bool) {
		dir := filepath.Join(root, "dk", name)
		must(t, os.MkdirAll(filepath.Join(dir, ".git"), 0o755))
		if db {
			must(t, os.MkdirAll(filepath.Join(dir, ".beads", "embeddeddolt"), 0o755))
		}
	}
	for _, r := range []string{"ok", "stomp", "stomp2", "offline", "noremote", "unpushed", "mnemd-wt1"} {
		repo(r, true)
	}
	repo("nodb", false) // a repo with no bd database is not pulled
	h := Health{Root: root}
	must(t, h.pullBeads(context.Background()))

	got, _ := os.ReadFile(calls)
	want := "noremote\noffline\nok\nstomp\nstomp2\nunpushed\n" // sorted by the glob; no worktree copy, no repo without a database
	if string(got) != want {
		t.Errorf("pulled in %q, want %q", got, want)
	}
	line := "beads not pulled in 3 repos, so a bead filed on trixi may be missing here: offline: fetch from origin/main: dial tcp: lookup github.com: no such host; stomp, stomp2: local changes would be stomped by merge: events Please commit your changes before you merge. Ask Claude to look into it."
	if notes := repoNotes(time.Now()); !slices.Equal(notes, [][2]string{{line}}) {
		t.Errorf("banner notes %q, want %q", notes, line)
	}

	must(t, os.RemoveAll(filepath.Join(root, "dk", "offline")))
	must(t, os.RemoveAll(filepath.Join(root, "dk", "stomp")))
	must(t, os.RemoveAll(filepath.Join(root, "dk", "stomp2")))
	must(t, h.pullBeads(context.Background()))
	if exists(pullNotesFile()) {
		t.Errorf("every repo pulled, yet %s is still there", pullNotesFile())
	}

	// a Root it cannot read pulls nothing, so the last line stands
	must(t, writeLines(pullNotesFile(), [][]string{{line}}))
	must(t, Health{Root: filepath.Join(root, "gone")}.pullBeads(context.Background()))
	if !exists(pullNotesFile()) {
		t.Errorf("an unread Root cleared the banner line")
	}
}

// TestPullWhy: bd's reason is what follows its last "error: ", on one line.
func TestPullWhy(t *testing.T) {
	msg := "bd dolt pull: exit status 1: Error: merge origin/main: Error 1105: error: local changes would be stomped by merge:\n\tevents\n Please commit your changes before you merge."
	if got, want := pullWhy(msg), "local changes would be stomped by merge: events Please commit your changes before you merge"; got != want {
		t.Errorf("pullWhy = %q, want %q", got, want)
	}
}
