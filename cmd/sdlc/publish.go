package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// A plugin this repo publishes, and the folder that holds it ("." for the root).
type owned struct{ name, dir string }

// market is one marketplace this machine installs from, as claude lists it.
type market struct {
	Name     string `json:"name"`
	Repo     string `json:"repo"`
	Location string `json:"installLocation"`
}

// installed is one plugin this machine has installed, as claude lists it.
type installed struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	Enabled bool   `json:"enabled"`
	Path    string `json:"installPath"`
}

// catalog is a marketplace.json: each plugin's name and source, a folder in
// the marketplace's repo or an object naming another repo.
type catalog struct {
	Plugins []entry `json:"plugins"`
}

type entry struct {
	Name   string `json:"name"`
	Source any    `json:"source"`
}

// publish makes a merged plugin change live on this machine, in any repo that
// publishes a plugin (cc-plugins, sdlc, lintbrush): it refreshes each
// marketplace that lists this repo's plugins, installs or updates each plugin
// the PR touched, flushes a cached copy whose version did not move, and checks
// that the installed version is the merged one. The next session runs the
// merge. A failure is reported, not fatal.
func publish(ctx context.Context, p pr) string {
	if _, err := command(ctx, "git", "rev-parse", "--show-toplevel"); err != nil {
		return ""
	}
	show := func(path string) string { s, _ := command(ctx, "git", "show", "origin/main:"+path); return s }
	plugins := ownedPlugins(show(".claude-plugin/marketplace.json"), show(".claude-plugin/plugin.json"))
	names := touched(plugins, p.Files)
	if len(names) == 0 {
		return ""
	}
	slug, err := command(ctx, "gh", "repo", "view", "--json", "nameWithOwner", "--jq", ".nameWithOwner")
	if err != nil {
		return "✗ not published: " + err.Error() + "\n"
	}
	var markets []market
	if raw, err := command(ctx, "claude", "plugin", "marketplace", "list", "--json"); err != nil || decode(raw, &markets) != nil {
		return fmt.Sprintf("✗ not published: claude plugin marketplace list: %v\n", err)
	}
	var msg strings.Builder
	var ids []string
	for _, m := range markets {
		if m.Repo != slug && !listsRepo(readCatalog(m.Location), slug) {
			continue
		}
		if _, err := command(ctx, "claude", "plugin", "marketplace", "update", m.Name); err != nil {
			fmt.Fprintf(&msg, "✗ marketplace %s not refreshed: %v\n", m.Name, err)
			continue
		}
		for _, pl := range readCatalog(m.Location).Plugins {
			if slices.Contains(names, pl.Name) {
				ids = append(ids, pl.Name+"@"+m.Name)
			}
		}
	}
	if len(ids) == 0 {
		return msg.String() + "✗ not published: no marketplace on this machine lists " + strings.Join(names, ", ") + "\n"
	}
	before := installedPlugins(ctx)
	failed := map[string]bool{}
	for _, id := range ids {
		want := wantVersion(show, plugins, strings.Split(id, "@")[0])
		args := []string{"plugin", "update", id}
		have, ok := before[id]
		aside := ""
		if !ok {
			args = []string{"plugin", "install", id}
		} else if want != "" && have.Version == want && os.Rename(have.Path, have.Path+".stale") == nil {
			// Same version: claude keeps the cached copy, so move it aside and
			// let update fetch the merged one; it comes back if the update fails.
			aside = have.Path + ".stale"
		}
		_, err := command(ctx, "claude", args...)
		if err != nil {
			failed[id] = true
			fmt.Fprintf(&msg, "✗ %s not published: %v\n", id, err)
		}
		if aside != "" && err != nil {
			_ = os.RemoveAll(have.Path)
			_ = os.Rename(aside, have.Path)
		} else if aside != "" {
			_ = os.RemoveAll(aside)
		}
	}
	after := installedPlugins(ctx)
	for _, id := range ids {
		if failed[id] {
			continue
		}
		got, want := after[id], wantVersion(show, plugins, strings.Split(id, "@")[0])
		switch {
		case got.ID == "" || !exists(got.Path):
			fmt.Fprintf(&msg, "✗ %s is not installed after publishing\n", id)
		case want != "" && got.Version != want:
			fmt.Fprintf(&msg, "✗ %s is %s, not the merged %s\n", id, got.Version, want)
		case !got.Enabled:
			fmt.Fprintf(&msg, "published %s %s, but it is disabled in settings\n", id, got.Version)
		default:
			fmt.Fprintf(&msg, "published %s %s: the next session runs it\n", id, got.Version)
		}
	}
	return msg.String()
}

// ownedPlugins is the plugins a repo publishes: its marketplace's local
// entries and its root plugin.
func ownedPlugins(marketJSON, pluginJSON string) []owned {
	var out []owned
	var c catalog
	if decode(marketJSON, &c) == nil {
		for _, pl := range c.Plugins {
			if src, ok := pl.Source.(string); ok {
				dir := strings.TrimSuffix(strings.TrimPrefix(src, "./"), "/")
				if dir == "" {
					dir = "."
				}
				out = append(out, owned{pl.Name, dir})
			}
		}
	}
	var root struct{ Name string }
	if decode(pluginJSON, &root) == nil && root.Name != "" && !slices.ContainsFunc(out, func(o owned) bool { return o.name == root.Name }) {
		out = append(out, owned{root.Name, "."})
	}
	return out
}

// touched is the names of the plugins whose folder holds a changed file.
func touched(plugins []owned, files []file) []string {
	var names []string
	for _, o := range plugins {
		if slices.ContainsFunc(files, func(f file) bool { return o.dir == "." || strings.HasPrefix(f.Path, o.dir+"/") }) {
			names = append(names, o.name)
		}
	}
	return names
}

// listsRepo reports whether a marketplace lists a plugin sourced from repo.
func listsRepo(c catalog, repo string) bool {
	return slices.ContainsFunc(c.Plugins, func(pl entry) bool {
		src, ok := pl.Source.(map[string]any)
		return ok && src["repo"] == repo
	})
}

func readCatalog(location string) catalog {
	var c catalog
	raw, _ := os.ReadFile(filepath.Join(location, ".claude-plugin", "marketplace.json"))
	_ = decode(string(raw), &c)
	return c
}

func installedPlugins(ctx context.Context) map[string]installed {
	var list []installed
	raw, _ := command(ctx, "claude", "plugin", "list", "--json")
	_ = decode(raw, &list)
	byID := map[string]installed{}
	for _, i := range list {
		byID[i.ID] = i
	}
	return byID
}

// wantVersion is the version a plugin's merged plugin.json declares, "" when
// it declares none (claude then versions it by commit).
func wantVersion(show func(string) string, plugins []owned, name string) string {
	dir := "."
	for _, o := range plugins {
		if o.name == name {
			dir = o.dir
		}
	}
	var m struct{ Version string }
	_ = decode(show(filepath.Join(dir, ".claude-plugin", "plugin.json")), &m)
	return m.Version
}
