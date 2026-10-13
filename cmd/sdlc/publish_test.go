package main

import (
	"slices"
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
}
