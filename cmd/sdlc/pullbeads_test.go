package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestPullBeads: the 15-minute job pulls each repo's beads, so a bead
// trixi filed shows here, then pushes them, so a bead closed here reaches
// trixi; the repos it could not pull or push are one banner line, gone once
// a run syncs them all.
func TestPullBeads(t *testing.T) {
	root, bin := t.TempDir(), t.TempDir()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	calls := filepath.Join(t.TempDir(), "calls")
	t.Setenv("PULL_CALLS", calls)
	// bd answers by the repo it runs in, as bd 1.3.0 does. A remote whose
	// main is stale, still tracking the events table bd has since dropped,
	// stomps on pull until a push brings it level (ferret, 2026-12-02); a
	// remote that has moved on refuses the push. No contract test for the
	// stomp: it needs a Dolt remote left in that state by an older bd;
	// TestPullBeadsPushesAClose runs the plain pull and push on the real bd.
	must(t, os.WriteFile(filepath.Join(bin, "bd"), []byte(`#!/bin/sh
repo=$(basename "$PWD")
case "$*" in
"dolt push")
	echo "$repo push" >>"$PULL_CALLS"
	case $repo in
	stale) touch "$PWD/pushed"; echo "Push complete." ;;
	ok|unpushed) echo "Push complete." ;;
	denied) echo "Error: failed to push: 403 Forbidden: /Volumes/no remote/beads" >&2; exit 1 ;;
	*) echo "Error: failed to push: non-fast-forward" >&2; exit 1 ;;
	esac
	exit 0 ;;
"dolt pull") ;;
*) echo "unexpected: $*" >&2; exit 9 ;;
esac
echo "$repo" >>"$PULL_CALLS"
[ -e "$PWD/pushed" ] && { echo "Pull complete."; exit 0; }
case $repo in
ok|rejected) echo "Pull complete." ;;
stale|stomp|stomp2|denied) printf 'Error: merge origin/main: Error 1105: error: local changes would be stomped by merge:\n\tevents\n Please commit your changes before you merge.\n' >&2; exit 1 ;;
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
	for _, r := range []string{"ok", "rejected", "stale", "stomp", "stomp2", "denied", "offline", "noremote", "unpushed", "mnemd-wt1"} {
		repo(r, true)
	}
	repo("nodb", false) // a repo with no bd database is not pulled
	h := Health{Root: root}
	must(t, h.pullBeads(context.Background()))

	got, _ := os.ReadFile(calls)
	// sorted by the glob; no worktree copy, no repo without a database; a
	// pulled repo pushes, as does one whose remote has nothing yet; a
	// stomped pull pushes, then pulls again once the push took, and does not
	// push twice; a stomped pull whose push fails is not pulled or pushed
	// again
	want := strings.Join([]string{"denied", "denied push", "noremote", "offline", "ok", "ok push", "rejected", "rejected push", "stale", "stale push", "stale", "stomp", "stomp push", "stomp2", "stomp2 push", "unpushed", "unpushed push"}, "\n") + "\n"
	if string(got) != want {
		t.Errorf("pulled in %q, want %q", got, want)
	}
	line := "beads not synced in 5 repos, so a bead filed or closed on trixi or this Mac may not show on the other: denied: push: failed to push: 403 Forbidden: /Volumes/no remote/beads; offline: fetch from origin/main: dial tcp: lookup github.com: no such host; rejected, stomp, stomp2: push: failed to push: non-fast-forward. Ask Claude to look into it."
	if notes := repoNotes(root, time.Now()); !slices.Equal(notes, [][2]string{{line}}) {
		t.Errorf("banner notes %q, want %q", notes, line)
	}

	must(t, os.RemoveAll(filepath.Join(root, "dk", "denied")))
	must(t, os.RemoveAll(filepath.Join(root, "dk", "offline")))
	must(t, os.RemoveAll(filepath.Join(root, "dk", "stomp")))
	must(t, os.RemoveAll(filepath.Join(root, "dk", "stomp2")))
	must(t, os.RemoveAll(filepath.Join(root, "dk", "rejected")))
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

// TestPullBeadsPushesAClose: a bead closed on this Mac reaches its Dolt
// remote on the next 15-minute run, as trixi's pull reads it. Runs the real
// bd against a file remote.
func TestPullBeadsPushesAClose(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the real bd and dolt for 10 s: CI's scenarios run it")
	}
	if _, err := exec.LookPath("bd"); err != nil {
		t.Skip("bd not installed")
	}
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("BD_NON_INTERACTIVE", "1")
	tmp := t.TempDir()
	root, remote := filepath.Join(tmp, "root"), "file://"+filepath.Join(tmp, "remote")
	mac, trixi := filepath.Join(root, "dk", "mac"), filepath.Join(tmp, "trixi")
	ctx := context.Background()
	bd := func(dir string, args ...string) string {
		t.Helper()
		out, err := commandIn(ctx, dir, "bd", args...)
		if err != nil {
			t.Fatalf("bd %v in %s: %v", args, dir, err)
		}
		return strings.TrimSpace(out)
	}
	for _, dir := range []string{mac, trixi} {
		must(t, os.MkdirAll(dir, 0o755))
		if _, err := commandIn(ctx, dir, "git", "init", "-q"); err != nil {
			t.Fatal(err)
		}
	}
	bd(mac, "init", "--prefix", "t", "-q", "--non-interactive")
	bd(mac, "dolt", "remote", "add", "origin", remote)
	id := bd(mac, "create", "a bug", "--silent")
	bd(mac, "dolt", "push")
	must(t, os.MkdirAll(filepath.Join(trixi, ".beads"), 0o755))
	must(t, os.WriteFile(filepath.Join(trixi, ".beads", "config.yaml"), []byte("sync:\n  remote: \""+remote+"\"\n"), 0o644))
	bd(trixi, "bootstrap", "--yes")

	bd(mac, "close", id)
	must(t, Health{Root: root}.pullBeads(ctx))
	bd(trixi, "dolt", "pull")
	if got := bd(trixi, "show", id, "--json"); !strings.Contains(got, `"status": "closed"`) {
		t.Errorf("trixi reads %s as %s, want closed", id, got)
	}
	if exists(pullNotesFile()) {
		t.Errorf("synced, yet %s is there", pullNotesFile())
	}
}

// TestPullWhy: bd's reason is what follows its last "error: ", on one line.
func TestPullWhy(t *testing.T) {
	msg := "bd dolt pull: exit status 1: Error: merge origin/main: Error 1105: error: local changes would be stomped by merge:\n\tevents\n Please commit your changes before you merge."
	if got, want := pullWhy(msg), "local changes would be stomped by merge: events Please commit your changes before you merge"; got != want {
		t.Errorf("pullWhy = %q, want %q", got, want)
	}
}
