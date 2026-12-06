package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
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
	Scope   string `json:"scope"`
	Project string `json:"projectPath"`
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

// freshen makes every merged plugin change live on this machine, whoever
// merged it and in whichever repo (cc-plugins, sdlc, lintbrush): it
// refreshes each marketplace GitHub has news for, updates each installed
// plugin whose marketplace now names another version, and checks that the installed version is the marketplace's, one
// line each. A plugin disabled in settings is updated and stays disabled:
// dk turned it off, and a merge is no reason to turn it back on. A failure is
// reported, not fatal. What it installs loads on
// /reload-plugins or in the next session: plugins load before the
// SessionStart hook runs.
func freshen(ctx context.Context) []string {
	var markets []market
	if raw, err := command(ctx, "claude", "plugin", "marketplace", "list", "--json"); err != nil || decode(raw, &markets) != nil {
		return []string{fmt.Sprintf("✗ plugins not refreshed: claude plugin marketplace list: %v", err)}
	}
	var said []string
	stale := make([]bool, len(markets))
	var wg sync.WaitGroup
	for i, m := range markets {
		wg.Go(func() { stale[i] = behind(ctx, m.Location) })
	}
	wg.Wait()
	for i, m := range markets { // one at a time: each writes claude's marketplace list
		if !stale[i] {
			continue
		}
		if _, err := command(ctx, "claude", "plugin", "marketplace", "update", m.Name); err != nil {
			said = append(said, fmt.Sprintf("✗ %s not refreshed: claude plugin marketplace update: %v", m.Name, err))
		}
	}
	cwd, _ := os.Getwd()
	have, _ := installedPlugins(ctx, cwd) // none read, none updated
	want := map[string]string{}
	for _, m := range markets {
		var c catalog
		_ = readJSON(filepath.Join(m.Location, ".claude-plugin", "marketplace.json"), &c)
		for _, pl := range c.Plugins {
			id := pl.Name + "@" + m.Name
			if _, ok := have[id]; !ok {
				continue
			}
			v := marketVersion(ctx, m.Location, pl.Source)
			if v == "" || have[id].Version == v {
				continue
			}
			update := []string{"plugin", pluginUpdate, id}
			if have[id].Project != "" {
				update = append(update, "-s", have[id].Scope)
			}
			if _, err := command(ctx, "claude", update...); err != nil {
				said = append(said, fmt.Sprintf("✗ %s not updated to %s: %v", id, v, err))
				continue
			}
			want[id] = v
		}
	}
	after := have
	if len(want) > 0 {
		after, _ = installedPlugins(ctx, cwd)
	}
	for id, v := range want {
		switch got := after[id]; {
		case got.Version != v || !exists(got.Path):
			said = append(said, fmt.Sprintf("✗ %s is %s, not the merged %s", id, got.Version, v))
		case !got.Enabled:
			said = append(said, fmt.Sprintf("updated %s to %s: it stays disabled in settings", id, v))
		default:
			said = append(said, fmt.Sprintf("updated %s to %s: /reload-plugins loads it now, or the next session", id, v))
		}
	}
	slices.Sort(said)
	return said
}

// freshWait is how long the banner waits for freshen.
const freshWait = 15 * time.Second

// refresh runs fresh, freshen in the banner, and stops it once wait has
// passed: the banner then says so in one note.
func refresh(ctx context.Context, wait time.Duration, fresh func(context.Context) []string) <-chan []string {
	said := make(chan []string, 1)
	go func() {
		ctx, cancel := context.WithTimeout(ctx, wait)
		defer cancel()
		lines := fresh(ctx)
		if ctx.Err() != nil {
			lines = []string{fmt.Sprintf("✗ plugins not refreshed: timed out after %s", wait)}
		}
		said <- lines
	}()
	return said
}

// behind is whether a marketplace's clone is not at its origin's HEAD, so
// refreshing it would bring something new. One whose origin cannot be read
// counts as behind. One that is not a git clone (claude-plugins-official)
// does not: claude updates it itself, and refreshing it takes a minute.
func behind(ctx context.Context, dir string) bool {
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		return false
	}
	head, err := command(ctx, "git", "-C", dir, "rev-parse", "HEAD")
	if err != nil {
		return true
	}
	remote, err := command(ctx, "git", "-C", dir, "ls-remote", "origin", "HEAD")
	return err != nil || !strings.HasPrefix(remote, head)
}

// marketVersion is the version a marketplace names for a plugin: the one
// its plugin.json names, else its commit, as claude versions a plugin that
// names none. A source is a folder in the marketplace's clone, or another
// repo on GitHub, read there. "" when it cannot be read.
func marketVersion(ctx context.Context, location string, source any) string {
	if dir, ok := source.(string); ok {
		raw, _ := os.ReadFile(filepath.Join(location, dir, ".claude-plugin", "plugin.json"))
		if v := manifestVersion(string(raw)); v != "" {
			return v
		}
		head, _ := command(ctx, "git", "-C", location, "rev-parse", "--short=12", "HEAD")
		return head
	}
	src, _ := source.(map[string]any)
	repo, _ := src["repo"].(string)
	ref, _ := src["ref"].(string)
	if repo == "" {
		return ""
	}
	ref = cmp.Or(ref, "HEAD")
	raw, _ := command(ctx, "gh", "api", "repos/"+repo+"/contents/.claude-plugin/plugin.json?ref="+ref, "-H", "Accept: application/vnd.github.raw")
	if v := manifestVersion(raw); v != "" {
		return v
	}
	sha, _ := command(ctx, "gh", "api", "repos/"+repo+"/commits/"+ref, "--jq", ".sha")
	return sha[:min(12, len(sha))]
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

// touched is the plugins whose folder holds a file in diff, one path a line.
func touched(plugins []owned, diff string) []owned {
	var out []owned
	for _, o := range plugins {
		for f := range strings.Lines(diff) {
			if p := strings.TrimSpace(f); o.dir == "." || strings.HasPrefix(p, o.dir+"/") {
				out = append(out, o)
				break
			}
		}
	}
	return out
}

// installedPlugins is, for each id, the install that applies to a session in
// dir: claude lists a plugin once per scope, and a local or project install
// applies only to its own project, where it wins over the user's.
func installedPlugins(ctx context.Context, dir string) (map[string]installed, error) {
	var list []installed
	raw, err := command(ctx, "claude", "plugin", "list", "--json")
	if err == nil && (decode(raw, &list) != nil || list == nil || slices.ContainsFunc(list, func(i installed) bool { return i.ID == "" })) {
		err = errors.New("claude plugin list --json: its output is not the list")
	}
	byID := map[string]installed{}
	for _, i := range list {
		if i.Project != "" && i.Project != dir {
			continue
		}
		if had, ok := byID[i.ID]; ok && (had.Project != "" && i.Project == "" || had.Scope == "local") {
			continue
		}
		byID[i.ID] = i
	}
	return byID, err
}

// outdated says, in dk's words, that this sdlc is an old copy, or is "".
func outdated(exe, home string) string {
	root, at := newer(exe, home)
	if root == "" {
		return ""
	}
	return "sdlc was updated " + at.Local().Format("on Jan 2 at 15:04") + ", after this session started, and this session still runs the old copy, which can misread PRs and reviews: restart Claude Code to use the new one"
}

// newer is the root of the sdlc installed in place of exe, and when it
// was installed, or "": exe runs from the plugin cache under home, and the
// copy installed there now is another. Claude Code puts a plugin's bin/ on
// PATH when the session starts, so an update since (freshen) leaves the
// session on the old copy until it restarts; that copy can misread a PR and
// wait on it for good. A run from a checkout has none.
func newer(exe, home string) (string, time.Time) {
	plugins := filepath.Join(home, ".claude", "plugins")
	if !strings.HasPrefix(exe, filepath.Join(plugins, "cache")+string(filepath.Separator)) {
		return "", time.Time{}
	}
	root := filepath.Dir(filepath.Dir(exe)) // exe is <root>/.bin/sdlc
	var list struct {
		Plugins map[string][]struct {
			Path    string    `json:"installPath"`
			Updated time.Time `json:"lastUpdated"`
		} `json:"plugins"`
	}
	if readJSON(filepath.Join(plugins, "installed_plugins.json"), &list) != nil {
		return "", time.Time{}
	}
	for _, copies := range list.Plugins {
		found := -1
		for i, c := range copies {
			if c.Path == root {
				found = -1
				break
			}
			if filepath.Dir(c.Path) == filepath.Dir(root) {
				found = i
			}
		}
		if found >= 0 {
			return copies[found].Path, copies[found].Updated
		}
	}
	return "", time.Time{}
}

// handOff is the command line that runs the newest installed sdlc in place
// of exe, with args, or nil when exe is that copy or a checkout's.
func handOff(exe, home string, args []string) []string {
	root, _ := newer(exe, home)
	if root == "" {
		return nil
	}
	bin := filepath.Join(root, "bin", "sdlc")
	if _, err := os.Stat(bin); err != nil {
		return nil
	}
	return append([]string{bin}, args...)
}

// selfHandOff runs handOff's command line in place of this process, so a
// session left on an old copy runs the new one; it returns only when there
// is none, or the exec fails.
func selfHandOff(args []string) {
	if argv := handOff(selfPath(), os.Getenv("HOME"), args); argv != nil {
		_ = syscall.Exec(argv[0], argv, os.Environ()) //nolint:gosec // argv is sdlc's own plugin copy, chosen by handOff
	}
}

// stray says that the sdlc on PATH, onPath, is a copy apart from the
// plugin, which shadows the plugin's and goes stale, or is "". exe runs
// from the plugin cache under home; a run from a checkout is never shadowed,
// and the launcher runs the plugin's copy.
func stray(exe, onPath, home string) string {
	cache := filepath.Join(home, ".claude", "plugins", "cache") + string(filepath.Separator)
	if !strings.HasPrefix(exe, cache) || onPath == "" || strings.HasPrefix(onPath, cache) || onPath == launcherPath(home) {
		return ""
	}
	return "a stray sdlc at " + onPath + " runs in place of the plugin's and goes stale: delete it"
}

// launcherScript runs the copy of the plugin installed now: the first
// installPath under cache in installed (installed_plugins.json) whose
// bin/sdlc is there, the file newer and handOff read. Its words name the
// plugin, as plugin@market, for the install command when there is none.
const launcherScript = `#!/bin/sh
# sdlc's launcher, which the sdlc plugin's session hook writes. Claude Code
# deletes a plugin's old copy while sessions still have its bin/ on PATH, so
# this runs the copy installed now, whichever session calls it.
cache=%q
set -f
IFS='
'
for d in $(grep -o '"installPath": *"[^"]*"' %q 2>/dev/null | sed 's/.*"\([^"]*\)"$/\1/'); do
	case "$d" in "$cache"/*) [ -x "$d/bin/sdlc" ] && exec "$d/bin/sdlc" "$@" ;; esac
done
echo "sdlc is not installed on this Mac: run claude plugin install %s, then restart Claude Code" >&2
exit 127
`

// launcherPath is where launcher writes: ~/.local/bin, which dk's PATH
// names before the plugin's bin/.
func launcherPath(home string) string {
	return filepath.Join(home, ".local", "bin", "sdlc")
}

// launcher writes the launcher (launcherScript) for the plugin copy exe
// runs from, under home's plugin cache, unless it is there already; an exe
// run from a checkout writes none. A session whose copy Claude Code deleted
// still finds sdlc through it (sdlc-xduf).
func launcher(exe, home string) error {
	cache := filepath.Join(home, ".claude", "plugins", "cache") + string(filepath.Separator)
	rel, ok := strings.CutPrefix(exe, cache)
	parts := strings.Split(rel, string(filepath.Separator))
	if !ok || len(parts) < 3 {
		return nil
	}
	installed := filepath.Join(home, ".claude", "plugins", "installed_plugins.json")
	script := fmt.Sprintf(launcherScript, filepath.Join(cache, parts[0], parts[1]), installed, parts[1]+"@"+parts[0])
	path := launcherPath(home)
	if old, err := os.ReadFile(path); err == nil && string(old) == script {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".sdlc-*") // one each, as parallel sessions' hooks write at once
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.WriteString(script); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o755); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// keepPluginFolder stamps the .orphaned_at marker in root, the plugin
// folder a session's hook runs from (bin/sdlc runs root's .bin/sdlc), with now, so Claude Code keeps that
// folder while the session runs. Claude Code runs a plugin's hook only while
// the folder the session loaded is there; an update marks the old folder
// .orphaned_at, and Claude Code deletes it once the marker's mtime is 14 days
// old (Claude Code 2.1.337). A session left open past that lost every sdlc
// hook. Each hook run stamps the marker anew, so the folder goes only 14 days
// after the last hook run from it: a session left open with no turn for 14
// days still loses its folder, as no hook runs to stamp it. A root outside the plugin cache under
// home, or one with no marker, the copy installed now, is left alone; a
// failure is ignored, as the hook must still run.
func keepPluginFolder(root, home string, now time.Time) {
	if root == "" || home == "" {
		return
	}
	cache := filepath.Join(home, ".claude", "plugins", "cache")
	if resolved, err := filepath.EvalSymlinks(cache); err == nil {
		cache = resolved // root comes from selfPath, symlinks resolved
	}
	if !strings.HasPrefix(filepath.Clean(root), cache+string(filepath.Separator)) {
		return
	}
	marker := filepath.Join(root, ".orphaned_at")
	if fi, err := os.Stat(marker); err != nil || !fi.Mode().IsRegular() || now.Sub(fi.ModTime()) < time.Hour {
		return
	}
	_ = os.WriteFile(marker, []byte(strconv.FormatInt(now.UnixMilli(), 10)), 0o644) //nolint:gosec // Claude Code's own marker, in sdlc's own plugin folder
}

// selfOutdated is outdated for the running sdlc.
func selfOutdated() string {
	return outdated(selfPath(), os.Getenv("HOME"))
}

// selfStray is stray for the running sdlc, which the banner shows; it stops
// no command, as the running copy is current.
func selfStray() string {
	onPath, _ := exec.LookPath("sdlc")
	if onPath != "" {
		onPath, _ = filepath.EvalSymlinks(onPath)
	}
	return stray(selfPath(), onPath, os.Getenv("HOME"))
}

// selfPath is the running sdlc's path, symlinks resolved.
func selfPath() string {
	exe, _ := os.Executable()
	exe, _ = filepath.EvalSymlinks(exe)
	return exe
}

const pluginUpdate = "update"
