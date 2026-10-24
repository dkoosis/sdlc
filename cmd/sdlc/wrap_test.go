package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A session starts at its transcript's first entry with a time; with no
// transcript, or no time in it, there is no start.
func TestSessionStart(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "s.jsonl")
	must(t, os.WriteFile(f, []byte("{\"type\":\"summary\"}\nnot json\n{\"timestamp\":\"2026-10-15T09:00:00.123+02:00\"}\n{\"timestamp\":\"2026-10-15T10:00:00Z\"}\n"), 0o644))
	if got, ok := sessionStart(f); !ok || got != "2026-10-15T07:00:00Z" {
		t.Errorf("sessionStart = %q, %v; want the first entry's time in UTC", got, ok)
	}
	if _, ok := sessionStart(filepath.Join(dir, "none.jsonl")); ok {
		t.Error("sessionStart found a start with no transcript")
	}
	must(t, os.WriteFile(f, []byte("{\"type\":\"summary\"}\n"), 0o644))
	if _, ok := sessionStart(f); ok {
		t.Error("sessionStart found a start in a transcript with no time")
	}
}

// The gate prints one line per fact.
func TestGateRender(t *testing.T) {
	g := gate{lint: "✓ clean", changes: "code:\n  x.go: Do\n"}
	want := "bd lint: ✓ clean\n" +
		"code:\n  x.go: Do\n"
	if got := g.render(); got != want {
		t.Errorf("render\n got %q\nwant %q", got, want)
	}
}

// wrap lists what a session added, by group, from git: a fixture repo with
// one new function, one new test, one new AGENTS.md line and a hook file
// shows each under its group; with nothing changed there are no groups.
func TestChanges(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", gitConfig)
	git := func(args ...string) string {
		out, err := command(t.Context(), "git", args...)
		must(t, err)
		return out
	}
	put := func(path, s string) {
		must(t, os.MkdirAll(filepath.Dir(path), 0o755))
		must(t, os.WriteFile(path, []byte(s), 0o644))
	}
	git("init", "-q")
	put("AGENTS.md", "# a\n")
	put("x.go", "package x\n")
	git("add", "-A")
	git("commit", "-q", "-m", "one")
	base := git("rev-parse", "HEAD")
	if got := changes(t.Context(), base); got != "" {
		t.Errorf("no changes: got %q, want no groups", got)
	}
	put("AGENTS.md", "# a\n- Be brief.\n")
	put("x.go", "package x\n\nfunc (s S) Do() {}\n")
	put("x_test.go", "package x\n\nfunc TestDo(t *testing.T) {}\n\nfunc helper() {}\n")
	put("hooks/hooks.json", "{}")
	git("add", "-A")
	want := "code:\n  x.go: Do\ntests:\n  x_test.go:TestDo\nalways-on context:\n  AGENTS.md: - Be brief.\nhooks and settings:\n  hooks/hooks.json\n"
	if got := changes(t.Context(), base); got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

// Outside a git repo, as in a nugbase with no .git, wrap lists no git
// changes and does not fail; when git itself cannot run, it fails.
func TestSessionChangesOutsideGit(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(t.TempDir()))
	got, err := sessionChanges(t.Context(), "2026-10-24T00:00:00Z")
	if err != nil || got != "" {
		t.Errorf("sessionChanges = %q, %v; want no changes and no error", got, err)
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := sessionChanges(t.Context(), "2026-10-24T00:00:00Z"); err == nil {
		t.Error("sessionChanges with no git on PATH returned no error")
	}
}

// doctorRemoved names each lock and stamp loto doctor -repair reclaimed and
// nothing else from its report: no stats, guards or stale rows it left alone.
func TestDoctorRemoved(t *testing.T) {
	report := "⚠ enforcement-stats since=24h ref_refused=0\n" +
		"✗ guard=pre-commit-gate unreachable reason=hooksPath-foreign\n" +
		"✗ stale_locks=2 expired_claims=0 stale_worktree_stamps=1 integrity=ok\n" +
		"✗ stale target=cmd/sdlc/wrap.go owner=abc expires_at=2026-10-13T00:00:00Z host=mac pid=1\n" +
		"✗ stale target=docs/release notes.md owner=abc expires_at=2026-10-13T00:00:00Z host=mac pid=1\n" +
		"⚠ stale_worktree_stamp old=/Users/me/My Project locks=1 claims=0 owners=abc\n" +
		"✓ repaired\n" +
		"✓ repaired-worktree-stamps count=1\n"
	got := doctorRemoved(report)
	want := []string{"lock cmd/sdlc/wrap.go", "lock docs/release notes.md", "stamp /Users/me/My Project"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := doctorRemoved("✓ healthy\n✓ repaired\n"); len(got) != 0 {
		t.Errorf("a healthy report removes nothing; got %q", got)
	}
	if got := doctorRemoved("⚠ stale_worktree_stamp old=/tmp/old locks=1 claims=0 owners=abc\n✓ repaired\n"); len(got) != 0 {
		t.Errorf("a stamp doctor did not repair is not removed; got %q", got)
	}
}

// otherHolder finds a lock or claim another session holds in loto status,
// and passes over this session's own.
func TestOtherHolder(t *testing.T) {
	mine := "✓ target=a.txt owner=b4d5 epoch=1 mode=exclusive self=true\n✓ prefix=sub owner=b4d5 intent=\"why\" self=true\n"
	for _, c := range []struct{ status, want string }{
		{"✓ no locks\n✓ no claims\n", ""},
		{mine, ""},
		{mine + "✓ target=b.txt owner=12df epoch=1 mode=exclusive\n", "target=b.txt owner=12df"},
		{"✓ prefix=cmd owner=12df intent=\"x\"\n", "prefix=cmd owner=12df"},
	} {
		if got := otherHolder(c.status); got != c.want {
			t.Errorf("otherHolder(%q) = %q, want %q", c.status, got, c.want)
		}
	}
}
