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
// it, so the next session runs the working tree.
func (Deploy) run(ctx context.Context, out io.Writer) error {
	root, err := command(ctx, "git", "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	plugins := treePlugins(root)
	if len(plugins) == 0 {
		return fmt.Errorf("not deployed: %s publishes no plugin", root)
	}
	return write(out, deployTree(ctx, root, plugins))
}

// treePlugins is the plugins the working tree at root publishes.
func treePlugins(root string) []owned {
	read := func(p string) string { b, _ := os.ReadFile(filepath.Join(root, p)); return string(b) }
	return ownedPlugins(read(".claude-plugin/marketplace.json"), read(".claude-plugin/plugin.json"))
}

// deployTree copies each of plugins, as the working tree at root holds it,
// over every installed copy of it, one line each.
func deployTree(ctx context.Context, root string, plugins []owned) string {
	head, _ := command(ctx, "git", "-C", root, "rev-parse", "HEAD")
	have := installedPlugins(ctx)
	var b strings.Builder
	for _, o := range plugins {
		b.WriteString(deployOne(ctx, filepath.Join(root, o.dir), o.name, installPaths(have, o.name), head))
	}
	return b.String()
}

// stampFile, in an install, names the commit its copy was deployed from.
const stampFile = ".sdlc-deployed"

// deployMain makes main live on this machine wherever an installed plugin
// this repo publishes differs from main, whoever merged the change and
// wherever. An install deployed from the head of an open PR that changes the
// plugin stays, for dk to try while he reviews it. Read it after main is
// fetched. One line for each install it keeps or deploys.
func deployMain(ctx context.Context, prs []pr) []string {
	show := func(p string) string { s, _ := command(ctx, "git", "show", "origin/main:"+p); return s }
	plugins := ownedPlugins(show(".claude-plugin/marketplace.json"), show(".claude-plugin/plugin.json"))
	main, err := command(ctx, "git", "rev-parse", "origin/main")
	if len(plugins) == 0 || err != nil {
		return nil
	}
	have := installedPlugins(ctx)
	var said []string
	var tree string
	for _, o := range plugins {
		var stale []string
		for _, p := range installPaths(have, o.name) {
			b, _ := os.ReadFile(filepath.Join(p, stampFile))
			stamp := strings.TrimSpace(string(b))
			if i := slices.IndexFunc(prs, func(q pr) bool { return q.Head == stamp && len(touched([]owned{o}, q.Files)) > 0 }); stamp != "" && i >= 0 {
				said = append(said, fmt.Sprintf("#%d changes %s: its branch stays installed at %s while it is open", prs[i].Number, o.name, p))
				continue
			}
			if _, err := command(ctx, "git", "diff", "--quiet", stamp, main, "--", o.dir); err != nil {
				stale = append(stale, p)
			}
		}
		if len(stale) == 0 {
			continue
		}
		if tree == "" {
			if tree, err = mainTree(ctx, main); err != nil {
				return append(said, "✗ main not deployed: "+err.Error())
			}
			defer func() { _ = os.RemoveAll(tree) }()
		}
		for line := range strings.Lines(deployOne(ctx, filepath.Join(tree, o.dir), o.name, stale, main)) {
			said = append(said, "main changed: "+strings.TrimSpace(line))
		}
	}
	return said
}

// mainTree is a scratch copy of main's files.
func mainTree(ctx context.Context, main string) (string, error) {
	dir, err := os.MkdirTemp("", "sdlc-main")
	if err != nil {
		return "", err
	}
	archive := exec.CommandContext(ctx, "sh", "-c", `git archive "$1" | tar -x -C "$2"`, "sh", main, dir)
	if msg, err := archive.CombinedOutput(); err != nil {
		_ = os.RemoveAll(dir)
		return "", fmt.Errorf("git archive: %s", strings.TrimSpace(string(msg)))
	}
	return dir, nil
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

// deployOne gates one plugin and copies it over each install, stamped with
// the commit it came from, one line each.
func deployOne(ctx context.Context, src, name string, paths []string, from string) string {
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
		_ = os.WriteFile(filepath.Join(p, stampFile), []byte(from+"\n"), 0o644)
		fmt.Fprintf(&b, "deployed %s → %s: the next session runs it\n", name, p)
	}
	return b.String()
}
