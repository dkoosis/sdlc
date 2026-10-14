package main

import (
	"context"
	"os"
	"os/exec"
	"slices"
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
		var files []file
		for _, f := range tt.files {
			files = append(files, file{Path: f})
		}
		if got := touched(tt.plugins, files); !slices.Equal(got, tt.want) {
			t.Errorf("%s: got %v, want %v", tt.name, got, tt.want)
		}
	}
}

// A marketplace is refreshed only when its clone is behind its origin; one
// that is not a clone (claude-plugins-official is a snapshot) is claude's.
func TestBehind(t *testing.T) {
	git := func(dir string, args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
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
