package main

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Each repo shape names the plugins a PR touched: a marketplace of folders
// (cc-plugins), a marketplace whose plugin is the root (sdlc), and a bare
// plugin repo another marketplace lists (lintbrush).
func TestTouched(t *testing.T) {
	ccPlugins := ownedPlugins(`{"plugins":[{"name":"boot","source":"./plugins/boot"},{"name":"lintbrush","source":{"source":"github","repo":"dkoosis/lintbrush"}}]}`, "")
	sdlc := ownedPlugins(`{"plugins":[{"name":"sdlc","source":"./"},{"name":"loto","source":{"source":"github","repo":"dkoosis/loto"}}]}`, `{"name":"sdlc"}`)
	lintbrush := ownedPlugins("", `{"name":"lintbrush"}`)
	tests := []struct {
		name    string
		plugins []owned
		files   []string
		want    []string
	}{
		{"cc-plugins, a plugin's file", ccPlugins, []string{"plugins/boot/hooks/hooks.json"}, []string{"boot"}},
		{"cc-plugins, only repo scripts", ccPlugins, []string{"scripts/x.sh"}, nil},
		{"cc-plugins, a prefix is not a folder", ccPlugins, []string{"plugins/bootstrap/x"}, nil},
		{"sdlc, any file", sdlc, []string{"cmd/sdlc/merge.go"}, []string{"sdlc"}},
		{"lintbrush, any file", lintbrush, []string{"linters/x.md"}, []string{"lintbrush"}},
		{"no plugin here", nil, []string{"main.go"}, nil},
	}
	for _, tt := range tests {
		var got []string
		for _, o := range touched(tt.plugins, strings.Join(tt.files, "\n")) {
			got = append(got, o.name)
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%s: got %v, want %v", tt.name, got, tt.want)
		}
	}
}

// A marketplace is refreshed only when its clone is behind its origin; one
// that is not a clone (claude-plugins-official is a snapshot) is claude's.
func TestBehind(t *testing.T) {
	t.Parallel()
	git := func(dir string, args ...string) { gitIn(t, dir, args...) }
	origin, clone, snapshot := t.TempDir(), t.TempDir(), t.TempDir()
	git(origin, "init", "-q")
	git(origin, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--no-verify", "--allow-empty", "-m", "one")
	git(clone, "clone", "-q", origin, ".")
	if behind(t.Context(), clone) {
		t.Error("an up-to-date clone counts as behind")
	}
	git(origin, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--no-verify", "--allow-empty", "-m", "two")
	if !behind(t.Context(), clone) {
		t.Error("a clone its origin has moved past does not count as behind")
	}
	if err := os.WriteFile(snapshot+"/marketplace.json", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if behind(t.Context(), snapshot) {
		t.Error("a folder that is not a clone counts as behind")
	}
}

// A refresh past its deadline is stopped, and the banner says so in one note.
func TestRefreshTimesOut(t *testing.T) {
	slow := func(ctx context.Context) []string {
		<-ctx.Done()
		return []string{"✗ sdlc not refreshed: signal: killed"}
	}
	got := <-refresh(t.Context(), 10*time.Millisecond, slow)
	want := []string{"✗ plugins not refreshed: timed out after 10ms"}
	if !slices.Equal(got, want) {
		t.Errorf("refresh = %q, want %q", got, want)
	}
	quick := func(context.Context) []string { return []string{"updated sdlc@sdlc"} }
	if got := <-refresh(t.Context(), time.Second, quick); !slices.Equal(got, []string{"updated sdlc@sdlc"}) {
		t.Errorf("refresh in time = %q, want freshen's lines", got)
	}
}

// An sdlc run from the plugin cache is outdated once the copy installed
// there is another, and says so in plain words; one run from a checkout, or
// the copy installed, says nothing (sdlc-sow.30).
func TestStray(t *testing.T) {
	home := "/Users/dk"
	exe := home + "/.claude/plugins/cache/sdlc/sdlc/ed9671c/.bin/sdlc"
	for onPath, want := range map[string]string{
		"/usr/local/bin/sdlc": "a stray sdlc at /usr/local/bin/sdlc runs in place of the plugin's and goes stale: delete it",
		home + "/.claude/plugins/cache/sdlc/sdlc/ed9671c/bin/sdlc": "",
		home + "/.local/bin/sdlc":                                  "", // the launcher
		"":                                                         "",
	} {
		if got := stray(exe, onPath, home); got != want {
			t.Errorf("%q: got %q, want %q", onPath, got, want)
		}
	}
	if got := stray(home+"/Projects/dk/sdlc/.bin/sdlc", "/usr/local/bin/sdlc", home); got != "" {
		t.Errorf("a checkout: got %q", got)
	}
}

// A session whose plugin copy Claude Code deleted still runs sdlc: the
// hook's launcher runs the copy installed_plugins.json names now, whichever
// folder changed last, and with none there says how to install it
// (sdlc-xduf).
func TestLauncher(t *testing.T) {
	home := filepath.Join(t.TempDir(), "J Doe")
	plugins := filepath.Join(home, ".claude", "plugins")
	cache := filepath.Join(plugins, "cache", "sdlc", "sdlc")
	copyAt := func(name string) {
		bin := filepath.Join(cache, name, "bin", "sdlc")
		if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(bin, []byte("#!/bin/sh\necho "+name+" \"$@\"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := launcher("/Users/dk/Projects/dk/sdlc/.bin/sdlc", home); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(launcherPath(home)); err == nil {
		t.Fatal("a checkout wrote a launcher")
	}
	copyAt("gone")
	if err := launcher(filepath.Join(cache, "gone", ".bin", "sdlc"), home); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(cache, "gone")); err != nil { // an update deletes the session's copy
		t.Fatal(err)
	}
	copyAt("new")
	copyAt("old") // changed last, as a first build of .bin/ does, but no longer installed
	json := "{\n  \"version\": 2,\n  \"plugins\": {\n    \"other@x\": [{\"installPath\": \"/elsewhere/a\"}],\n    \"sdlc@sdlc\": [\n      {\n        \"scope\": \"user\",\n        \"installPath\": \"" + filepath.Join(cache, "new") + "\"\n      }\n    ]\n  }\n}\n"
	if err := os.WriteFile(filepath.Join(plugins, "installed_plugins.json"), []byte(json), 0o644); err != nil {
		t.Fatal(err)
	}
	sdlc := exec.Command(launcherPath(home), "wrap")
	if out, err := sdlc.CombinedOutput(); err != nil || string(out) != "new wrap\n" {
		t.Errorf("with a newer copy installed: %q, %v; want the new copy's", out, err)
	}
	if err := os.RemoveAll(filepath.Join(cache, "new")); err != nil {
		t.Fatal(err)
	}
	sdlc = exec.Command(launcherPath(home), "wrap")
	out, err := sdlc.CombinedOutput()
	want := "sdlc is not installed on this Mac: run claude plugin install sdlc@sdlc, then restart Claude Code\n"
	if code := sdlc.ProcessState.ExitCode(); string(out) != want || code != 127 {
		t.Errorf("with no copy: %q, exit %d, %v; want %q, exit 127", out, code, err, want)
	}
}

func TestOutdated(t *testing.T) {
	home := t.TempDir()
	plugins := filepath.Join(home, ".claude", "plugins")
	old := filepath.Join(plugins, "cache", "sdlc", "sdlc", "ddefae7")
	installed := func(paths ...string) {
		copies := make([]string, 0, len(paths))
		for _, p := range paths {
			copies = append(copies, `{"scope":"user","installPath":"`+p+`","lastUpdated":"2026-10-17T04:45:49.942Z"}`)
		}
		json := `{"version":2,"plugins":{"other@x":[{"installPath":"/elsewhere/a"}],"sdlc@sdlc":[` + strings.Join(copies, ",") + `]}}`
		if err := os.MkdirAll(plugins, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(plugins, "installed_plugins.json"), []byte(json), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	exe := filepath.Join(old, ".bin", "sdlc")
	if got := outdated(exe, home); got != "" {
		t.Errorf("no installed_plugins.json: got %q", got)
	}
	installed(old)
	if got := outdated(exe, home); got != "" {
		t.Errorf("the copy installed: got %q", got)
	}
	newer := filepath.Join(plugins, "cache", "sdlc", "sdlc", "ed9671c")
	installed(newer)
	at := time.Date(2026, 10, 17, 4, 45, 49, 0, time.UTC).Local().Format("on Jan 2 at 15:04")
	if got, want := outdated(exe, home), "sdlc was updated "+at+", after this session started, and this session still runs the old copy, which can misread PRs and reviews: restart Claude Code to use the new one"; got != want {
		t.Errorf("an old copy\n got %q\nwant %q", got, want)
	}
	installed(newer, old)
	if got := outdated(exe, home); got != "" {
		t.Errorf("one of two scopes holds the copy running: got %q", got)
	}
	installed(newer)
	if got := outdated("/Users/dk/Projects/dk/sdlc/.bin/sdlc", home); got != "" {
		t.Errorf("a checkout: got %q", got)
	}
	v := view{star: link{text: "s"}, stale: "sdlc was updated", next: step{stage: "build", do: "x", why: "y"}}
	if got := banner(v, plain, 80); !strings.HasPrefix(got, "⚠ sdlc was updated\n\n▌ ★ s\n") {
		t.Errorf("the banner says it first: %q", got)
	}
	// an old copy runs the newest one's bin/sdlc with the same arguments,
	// once that is there; the copy installed, and a checkout, run themselves
	args := []string{"sweep", "-t", "30m"}
	if got := handOff(exe, home, args); got != nil {
		t.Errorf("no bin/sdlc in the newer copy: got %q", got)
	}
	bin := filepath.Join(newer, "bin", "sdlc")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if got, want := handOff(exe, home, args), append([]string{bin}, args...); !slices.Equal(got, want) {
		t.Errorf("an old copy\n got %q\nwant %q", got, want)
	}
	if got := handOff(filepath.Join(newer, ".bin", "sdlc"), home, args); got != nil {
		t.Errorf("the copy installed: got %q", got)
	}
	if got := handOff("/Users/dk/Projects/dk/sdlc/.bin/sdlc", home, args); got != nil {
		t.Errorf("a checkout: got %q", got)
	}
}

// A sweep that hands on gives the next copy only the time it has left,
// as the last -t, which kong takes.
func TestSweepArgs(t *testing.T) {
	got := sweepArgs([]string{"sweep", "-t", "2h"}, 41*time.Minute+500*time.Millisecond)
	if want := []string{"sweep", "-t", "2h", "-t", "41m1s"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	sweep := func(args []string) (*Sweep, error) {
		c, err := parse(&CLI{}, args, io.Discard, io.Discard)
		s, _ := c.(*Sweep)
		if s == nil {
			s = &Sweep{}
		}
		return s, err
	}
	s, err := sweep(got)
	if err != nil || s.T != 41*time.Minute+time.Second {
		t.Errorf("kong read -t as %v: %v", s.T, err)
	}
	if got := sweepArgs([]string{"sweep"}, -time.Minute); !slices.Equal(got, []string{"sweep", "-t", "0s"}) {
		t.Errorf("no time left: got %q", got)
	}
	// a sweep of one epic hands on its id with the time it has left
	s, err = sweep(sweepArgs([]string{"sweep", "ex-e"}, time.Hour))
	if err != nil || s.ID != "ex-e" || s.T != time.Hour {
		t.Errorf("the handed-on sweep read id %q, -t %v: %v", s.ID, s.T, err)
	}
}

// One id at two scopes: another project's local install says nothing about
// this one, and this project's own wins over the user's (sdlc-prk).
func TestInstalledPluginsScope(t *testing.T) {
	fakeBins(t, t.TempDir(), map[string]string{"claude": `echo '[{"id":"j@m","version":"0.3.7","scope":"user"},{"id":"j@m","version":"0.3.6","scope":"local","projectPath":"/a"}]'`})
	for dir, want := range map[string]string{"/b": "0.3.7", "/a": "0.3.6"} {
		if have, err := installedPlugins(t.Context(), dir); err != nil || have["j@m"].Version != want {
			t.Errorf("in %s: got %v, %v; want %s", dir, have, err, want)
		}
	}
}

// TestKeepPluginFolderThroughSymlinkedClaude stamps the old folder's marker
// when ~/.claude is a symlink: root comes resolved, the cache path must too.
func TestKeepPluginFolderThroughSymlinkedClaude(t *testing.T) {
	target := t.TempDir()
	home := t.TempDir()
	if err := os.Symlink(target, filepath.Join(home, ".claude")); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(target, "plugins", "cache", "sdlc", "sdlc", "old")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(root, ".orphaned_at")
	if err := os.WriteFile(marker, []byte("0"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-13 * 24 * time.Hour)
	if err := os.Chtimes(marker, old, old); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	keepPluginFolder(root, home, now)
	fi, err := os.Stat(marker)
	if err != nil {
		t.Fatal(err)
	}
	if age := now.Sub(fi.ModTime()); age > time.Minute {
		t.Errorf("the marker is %v old after the stamp; want fresh", age.Round(time.Hour))
	}
}
