package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Deploy makes the checkout's plugins live on this machine as they stand,
// committed or not: no version bump, no manifest, no PR.
type Deploy struct{}

// run copies each plugin this repo publishes over every installed copy of
// it, so the next session runs the working tree. Two gates: claude must
// validate the plugin, and a Go plugin must build.
func (Deploy) run(ctx context.Context, out io.Writer) error {
	root, err := command(ctx, "git", "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	read := func(p string) string { b, _ := os.ReadFile(filepath.Join(root, p)); return string(b) }
	plugins := ownedPlugins(read(".claude-plugin/marketplace.json"), read(".claude-plugin/plugin.json"))
	if len(plugins) == 0 {
		return fmt.Errorf("not deployed: %s publishes no plugin", root)
	}
	have := installedPlugins(ctx)
	var b strings.Builder
	for _, o := range plugins {
		b.WriteString(deployOne(ctx, filepath.Join(root, o.dir), o.name, installPaths(have, o.name)))
	}
	return write(out, b.String())
}

// installPaths is every place this machine has the plugin installed, under
// any marketplace or scope.
func installPaths(have map[string]installed, name string) []string {
	var paths []string
	for id, i := range have {
		if strings.HasPrefix(id, name+"@") && i.Path != "" && !slices.Contains(paths, i.Path) {
			paths = append(paths, i.Path)
		}
	}
	slices.Sort(paths)
	return paths
}

// deployOne gates one plugin and copies it over each install, one line each.
func deployOne(ctx context.Context, src, name string, paths []string) string {
	if len(paths) == 0 {
		return fmt.Sprintf("✗ %s: not installed on this machine; claude plugin install %s@<marketplace>\n", name, name)
	}
	if msg, err := exec.CommandContext(ctx, "claude", "plugin", "validate", src).CombinedOutput(); err != nil {
		return fmt.Sprintf("✗ %s not deployed: claude plugin validate: %s\n", name, strings.TrimSpace(string(msg)))
	}
	if exists(filepath.Join(src, "go.mod")) {
		build := exec.CommandContext(ctx, "go", "build", "-o", os.DevNull, "./...")
		build.Dir = src
		if msg, err := build.CombinedOutput(); err != nil {
			return fmt.Sprintf("✗ %s not deployed: go build: %s\n", name, strings.TrimSpace(string(msg)))
		}
	}
	var b strings.Builder
	for _, p := range paths {
		// .bin goes too, so a plugin that builds itself (bin/sdlc) rebuilds from the new source.
		cmd := exec.CommandContext(ctx, "rsync", "-a", "--delete", "--delete-excluded", "--exclude=.git", "--exclude=.bin", "--exclude=.cache", "--exclude=.beads", src+"/", p+"/")
		if msg, err := cmd.CombinedOutput(); err != nil {
			fmt.Fprintf(&b, "✗ %s not deployed to %s: %s\n", name, p, strings.TrimSpace(string(msg)))
			continue
		}
		fmt.Fprintf(&b, "deployed %s → %s: the next session runs it\n", name, p)
	}
	return b.String()
}
