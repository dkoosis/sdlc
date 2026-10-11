package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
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
		var files []file
		for _, f := range tt.files {
			files = append(files, file{Path: f})
		}
		if got := touched(tt.plugins, files); !slices.Equal(got, tt.want) {
			t.Errorf("%s: got %v, want %v", tt.name, got, tt.want)
		}
	}
	if c := (catalog{Plugins: []entry{{"lintbrush", map[string]any{"source": "github", "repo": "dkoosis/lintbrush"}}}}); !listsRepo(c, "dkoosis/lintbrush") || listsRepo(c, "dkoosis/loto") {
		t.Error("listsRepo: wrong answer for a github-sourced entry")
	}
}

// After a merge that touches boot, publish refreshes the marketplace, flushes
// the cached copy whose version did not move, updates it, and says it is live.
func TestPublish(t *testing.T) {
	dir, market, cache, log := t.TempDir(), t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "log")
	if err := os.MkdirAll(filepath.Join(market, ".claude-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	catalogJSON := `{"plugins":[{"name":"boot","source":"./plugins/boot"}]}`
	if err := os.WriteFile(filepath.Join(market, ".claude-plugin", "marketplace.json"), []byte(catalogJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(cache, "stale")
	if err := os.WriteFile(stale, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	list := `[{"id":"boot@cc-plugins","version":"1.0.0","enabled":true,"installPath":"` + cache + `"}]`
	for name, body := range map[string]string{
		"git": `case "$*" in *marketplace.json) echo '` + catalogJSON + `';; *boot/.claude-plugin/plugin.json) echo '{"version":"1.0.0"}';; rev-parse*) echo /repo;; esac`,
		"gh":  `echo dkoosis/cc-plugins`,
		"claude": `echo "$@" >> ` + log + `
case "$*" in
  "plugin marketplace list --json") echo '[{"name":"cc-plugins","repo":"dkoosis/cc-plugins","installLocation":"` + market + `"}]';;
  "plugin list --json") echo '` + list + `';;
  "plugin update boot@cc-plugins") [ -n "$FAIL" ] && exit 1; mkdir -p ` + cache + `;;
esac`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	msg := publish(context.Background(), pr{Files: []file{{Path: "plugins/boot/hooks/hooks.json"}}})
	if want := "published boot@cc-plugins 1.0.0: the next session runs it\n"; msg != want {
		t.Errorf("got %q, want %q", msg, want)
	}
	if exists(stale) {
		t.Error("the cached copy of an unmoved version was not flushed")
	}
	got, _ := os.ReadFile(log)
	for _, want := range []string{"plugin marketplace update cc-plugins", "plugin update boot@cc-plugins"} {
		if !strings.Contains(string(got), want) {
			t.Errorf("claude never ran %q; ran:\n%s", want, got)
		}
	}
	if msg := publish(context.Background(), pr{Files: []file{{Path: "scripts/x.sh"}}}); msg != "" {
		t.Errorf("a PR that touches no plugin published: %q", msg)
	}

	// A failed update keeps the cached copy and does not claim it published.
	if err := os.WriteFile(stale, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAIL", "1")
	msg = publish(context.Background(), pr{Files: []file{{Path: "plugins/boot/hooks/hooks.json"}}})
	if !strings.HasPrefix(msg, "✗ boot@cc-plugins not published") || strings.Contains(msg, "published boot") {
		t.Errorf("after a failed update: %q", msg)
	}
	if !exists(stale) {
		t.Error("a failed update lost the cached copy")
	}
}
