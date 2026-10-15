package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Wrap writes no handoff while an answer is blank, and says which.
func TestWrapRefusesBlankAnswers(t *testing.T) {
	tests := []struct {
		name string
		w    Wrap
		want string
	}{
		{"no added", Wrap{Where: "PR 9 merged", Aligned: "yes"}, "answer --added"},
		{"blank aligned", Wrap{Where: "PR 9 merged", Added: "a test", Aligned: "  "}, "answer --aligned"},
		{"only next", Wrap{Next: "vsq.6"}, "answer --where, --added, --aligned"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := tt.w.handoff(); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("handoff() error = %v, want %q", err, tt.want)
			}
		})
	}
}

// The handoff starts "handoff:" so the next banner shows it, then has one
// line per answer, its label first; its next is the part the banner drops.
func TestWrapHandoff(t *testing.T) {
	got, err := Wrap{Where: "PR 9 merged.", Added: "wrap; removed cc.", Aligned: "yes.", Next: "vsq.6"}.handoff()
	if err != nil {
		t.Fatal(err)
	}
	want := "handoff:\nwhere: PR 9 merged.\nadded: wrap; removed cc.\naligned: yes.\nnext: vsq.6"
	if got != want {
		t.Errorf("handoff = %q\nwant %q", got, want)
	}
	h, ok := lastHandoff([]comment{{Text: got}})
	if before, _ := cutNext(h.Text); !ok || before != "handoff:\nwhere: PR 9 merged.\nadded: wrap; removed cc.\naligned: yes" {
		t.Errorf("the banner would not show %q without its next", got)
	}
	if got, _ := (Wrap{Where: "x", Added: "y", Aligned: "z"}).handoff(); got != "handoff:\nwhere: x\nadded: y\naligned: z" {
		t.Errorf("with no next: handoff = %q", got)
	}
}

// Wrap writes no handoff while an answer runs past 40 words, and names its
// flag; 40 words pass.
func TestWrapRefusesLongAnswers(t *testing.T) {
	w := Wrap{Where: strings.Repeat("word ", 40), Added: strings.Repeat("word ", 41), Aligned: "yes"}
	if _, err := w.handoff(); err == nil || !strings.Contains(err.Error(), "--added is 41 words") || strings.Contains(err.Error(), "--where") {
		t.Errorf("handoff() error = %v, want it to name --added alone", err)
	}
}

// The gate prints one line per fact.
func TestGateRender(t *testing.T) {
	g := gate{lint: "✓ clean", removed: []string{"worktree /tmp/x"}, unsaved: []string{"stash 0"}, changes: "code:\n  x.go: Do\n"}
	want := "bd lint: ✓ clean\n" +
		"removed: worktree /tmp/x\n" +
		"not on GitHub, kept: stash 0\n" +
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
