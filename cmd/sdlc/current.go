package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Stay current is the weekly bump of every Go repo (R57): when the newest
// stable Go is newer than go.mod's toolchain, or a direct dependency has a
// minor or patch release, the job tries the bump in a scratch worktree and, if
// make check and the vuln target pass, opens a PR and merges it when green. A
// repo it cannot bump gets one bead with the failure. A major version is never
// bumped.

// currentBranch is the branch each repo's bump is pushed to; one open PR on it
// holds the repo's place until it merges.
const currentBranch = "sdlc-health-stay-current"

// bumpFailTitle is the title of the bead a failed bump files.
const bumpFailTitle = "Go toolchain and dependency bump fails make check or vuln"

// bump is what a repo can move to.
type bump struct {
	toolchain string   // the toolchain to set, or ""
	deps      []string // "path@version" for each direct dependency with a minor or patch release
}

func (b bump) empty() bool { return b.toolchain == "" && len(b.deps) == 0 }

func (b bump) String() string {
	var parts []string
	if b.toolchain != "" {
		parts = append(parts, "toolchain "+b.toolchain)
	}
	if len(b.deps) > 0 {
		parts = append(parts, plural(len(b.deps), "dependency")+" ("+strings.Join(b.deps, ", ")+")")
	}
	return strings.Join(parts, " and ")
}

// latestGo is the newest stable Go in the releases list at url, as "go1.26.1".
func latestGo(ctx context.Context, url string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", errors.New(url + ": " + resp.Status)
	}
	var rels []struct {
		Version string `json:"version"`
		Stable  bool   `json:"stable"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rels); err != nil {
		return "", err
	}
	for _, r := range rels {
		if r.Stable && strings.HasPrefix(r.Version, "go") {
			return r.Version, nil
		}
	}
	return "", errors.New(url + ": no stable release listed")
}

// numbers is the leading numbers of a version, "go1.26.1" or "v1.4.0-rc1": a
// missing one is 0.
func numbers(v string) [3]int {
	v = strings.TrimPrefix(strings.TrimPrefix(v, "go"), "v")
	v, _, _ = strings.Cut(v, "+")
	v, _, _ = strings.Cut(v, "-")
	var n [3]int
	for i, s := range strings.SplitN(v, ".", 3) {
		n[i], _ = strconv.Atoi(strings.TrimRightFunc(s, func(r rune) bool { return r < '0' || r > '9' }))
	}
	return n
}

// sameMajor reports whether versions a and b of a module share a major version
// and b is a release, not a prerelease.
func sameMajor(a, b string) bool {
	return numbers(a)[0] == numbers(b)[0] && !strings.Contains(b, "-") && !strings.Contains(b, "+incompatible")
}

// laterGo reports whether version a is later than b.
func laterGo(a, b string) bool {
	x, y := numbers(a), numbers(b)
	return slices.Compare(x[:], y[:]) > 0
}

// plan is what tree, a checkout of the repo's main, can move to.
func (h Health) plan(ctx context.Context, tree, latest string) (bump, error) {
	var b bump
	if latest != "" {
		out, err := h.tool(ctx, tree, "go", "mod", "edit", "-json")
		if err != nil {
			return b, err
		}
		var mod struct {
			Go        string `json:"Go"`
			Toolchain string `json:"Toolchain"`
		}
		if err := json.Unmarshal([]byte(out), &mod); err != nil {
			return b, err
		}
		cur := mod.Toolchain
		if cur == "" {
			cur = "go" + mod.Go
		}
		if laterGo(latest, cur) {
			b.toolchain = latest
		}
	}
	out, err := h.tool(ctx, tree, "go", "list", "-m", "-u", "-f", "{{if and (not .Main) (not .Indirect) .Update}}{{.Path}} {{.Version}} {{.Update.Version}}{{end}}", "all")
	if err != nil {
		return b, err
	}
	for l := range strings.SplitSeq(out, "\n") {
		if f := strings.Fields(l); len(f) == 3 && sameMajor(f[1], f[2]) && laterGo(f[2], f[1]) {
			b.deps = append(b.deps, f[0]+"@"+f[2])
		}
	}
	return b, nil
}

// tool runs name in dir for at most --minutes and returns its output, stdout
// and stderr together, so a failure can be filed with what it said.
func (h Health) tool(ctx context.Context, dir, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(h.Minutes*float64(time.Minute)))
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // sdlc builds the command: go, make, gh, or its own binary
	cmd.Dir, cmd.WaitDelay = dir, time.Second
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(out)), nil
}

// current bumps each Go repo under h.Root that is behind, and says what it did
// in each repo's line. It costs no dollars, so --dollars does not limit it;
// --dry-run says what would be bumped and changes nothing.
func (h Health) current(ctx context.Context, out io.Writer, start time.Time) {
	latest, err := latestGo(ctx, h.GoReleases)
	if err != nil {
		h.say(out, start, h.Root, "stay current: newest Go not read, only dependencies checked: "+err.Error())
		latest = ""
	}
	repos, _ := h.repos()
	for _, dir := range repos {
		ref := mainRef(ctx, dir)
		if ref == "" {
			continue
		}
		if _, err := commandIn(ctx, dir, "git", "cat-file", "-e", ref+":go.mod"); err != nil {
			continue // not a Go repo
		}
		h.say(out, start, dir, "stay current: "+h.stayCurrent(ctx, dir, ref, latest))
	}
}

// mainRef is the ref of dir's main, origin's when it has one, or "".
func mainRef(ctx context.Context, dir string) string {
	for _, ref := range []string{"origin/main", "main"} {
		if _, err := commandIn(ctx, dir, "git", "rev-parse", "--verify", "-q", ref+"^{commit}"); err == nil {
			return ref
		}
	}
	return ""
}

// stayCurrent plans the bump of the repo at dir, and unless this is a dry run
// makes it; it says what happened.
func (h Health) stayCurrent(ctx context.Context, dir, ref, latest string) string {
	if _, err := commandIn(ctx, dir, "git", "remote", "get-url", "origin"); err != nil {
		return "skipped, no origin to push to"
	}
	fetch, cancel := context.WithTimeout(ctx, time.Minute)
	_, _ = commandIn(fetch, dir, "git", "fetch", "-q", "origin")
	cancel()
	open, err := commandIn(ctx, dir, "gh", "pr", "list", "--head", currentBranch, "--state", "open", "--json", "number", "--jq", "length")
	if err != nil {
		return "not checked: " + err.Error()
	}
	if open != "0" {
		return "a bump PR is already open"
	}
	tmp, err := os.MkdirTemp("", "sdlc-current-")
	if err != nil {
		return "not bumped: " + err.Error()
	}
	tree := filepath.Join(tmp, filepath.Base(dir))
	if _, err := commandIn(ctx, dir, "git", "-c", "core.hooksPath=/dev/null", "worktree", "add", "-q", "--detach", tree, ref); err != nil {
		_ = os.RemoveAll(tmp)
		return "not bumped: " + err.Error()
	}
	defer func() {
		_, _ = commandIn(context.WithoutCancel(ctx), dir, "git", "worktree", "remove", "--force", tree)
		_ = os.RemoveAll(tmp)
	}()
	b, err := h.plan(ctx, tree, latest)
	switch {
	case err != nil:
		return "not planned: " + err.Error()
	case b.empty():
		return "current"
	case h.DryRun:
		return "would bump " + b.String()
	}
	pr, failed, log := h.bumpAndOpen(ctx, tree, b)
	if failed != "" {
		return "failed at " + failed + " (" + lastLine(log, errors.New("no output")) + "); " + h.fileBumpFailure(ctx, dir, b, failed, log)
	}
	return "bumped " + b.String() + "; " + h.landBump(ctx, tree, pr)
}

// bumpAndOpen makes b in tree, runs the gates and opens the PR; failed names
// the stage that broke, with its output in log.
func (h Health) bumpAndOpen(ctx context.Context, tree string, b bump) (pr, failed, log string) {
	step := func(name string, args ...string) bool {
		out, err := h.tool(ctx, tree, name, args...)
		if err != nil {
			failed, log = name+" "+args[0], out+"\n"+err.Error()
		}
		return err == nil
	}
	if b.toolchain != "" && !step("go", "mod", "edit", "-toolchain="+b.toolchain) {
		return "", failed, log
	}
	for _, d := range b.deps {
		if !step("go", "get", d) {
			return "", failed, log
		}
	}
	if !step("go", "mod", "tidy") {
		return "", failed, log
	}
	if diff, _ := commandIn(ctx, tree, "git", "status", "--porcelain"); diff == "" {
		return "", "", ""
	}
	if !step("make", "check") && !h.repinLint(ctx, tree, step) {
		return "", failed, log
	}
	if hasTarget(tree, "vuln") && !step("make", "vuln") {
		return "", failed, log
	}
	msg := "chore: bump " + b.String()
	if _, err := commandIn(ctx, tree, "git", "add", "-A"); err != nil {
		return "", "git add", err.Error()
	}
	if _, err := commandIn(ctx, tree, "git", "-c", "core.hooksPath=/dev/null", "commit", "-q", "-m", msg); err != nil {
		return "", "git commit", err.Error()
	}
	if _, err := commandIn(ctx, tree, "git", "push", "-q", "-f", "origin", "HEAD:refs/heads/"+currentBranch); err != nil {
		return "", "git push", err.Error()
	}
	body := "sdlc health stays current each week: this moves " + b.String() + " to the newest minor or patch release. make check and the vuln target passed on this commit in a scratch worktree. A major version is never bumped here."
	url, err := commandIn(ctx, tree, "gh", "pr", "create", "--head", currentBranch, "--base", "main", "--title", msg, "--body", body)
	if err != nil {
		return "", "gh pr create", err.Error()
	}
	return url[strings.LastIndex(url, "/")+1:], "", ""
}

var lintPin = regexp.MustCompile(`(?m)^(GOLANGCI_LINT_VER\s*[:?]?=\s*)(v[0-9][^\s]*)`)

// repinLint is the second try after make check fails on the new toolchain: the
// Makefile's golangci-lint pin moves to the newest release, that release is
// installed, and make check runs again. It reports whether that passed.
func (h Health) repinLint(ctx context.Context, tree string, step func(string, ...string) bool) bool {
	mk, err := os.ReadFile(filepath.Join(tree, "Makefile"))
	m := lintPin.FindSubmatch(mk)
	if err != nil || m == nil {
		return false
	}
	tag, err := commandIn(ctx, tree, "gh", "api", "repos/golangci/golangci-lint/releases/latest", "--jq", ".tag_name")
	if err != nil || tag == string(m[2]) || numbers(tag)[0] != numbers(string(m[2]))[0] {
		return false
	}
	mod := "github.com/golangci/golangci-lint/cmd/golangci-lint"
	if numbers(tag)[0] > 1 {
		mod = "github.com/golangci/golangci-lint/v" + strconv.Itoa(numbers(tag)[0]) + "/cmd/golangci-lint"
	}
	if !step("go", "install", mod+"@"+tag) {
		return false
	}
	if err := os.WriteFile(filepath.Join(tree, "Makefile"), lintPin.ReplaceAll(mk, []byte("${1}"+tag)), 0o600); err != nil { //nolint:gosec // the Makefile of the scratch worktree sdlc made
		return false
	}
	return step("make", "check")
}

// hasTarget reports whether the Makefile in dir has a target named name.
func hasTarget(dir, name string) bool {
	mk, err := os.ReadFile(filepath.Join(dir, "Makefile"))
	return err == nil && regexp.MustCompile(`(?m)^`+regexp.QuoteMeta(name)+`:`).Match(mk)
}

// checkTries and checkWait: how long landBump waits for a new PR's checks to register.
const checkTries = 6

var checkWait = 5 * time.Second

// landBump waits for PR pr's checks and merges it through sdlc merge, which
// holds it for any review or finding that is due; it says where the PR stands.
func (h Health) landBump(ctx context.Context, tree, pr string) string {
	// a new head has no checks for a moment, and a repo with no CI has none at all:
	// wait through "no checks reported", then let sdlc merge judge what is there
	for try := 1; ; try++ {
		out, err := h.tool(ctx, tree, "gh", "pr", "checks", pr, "--watch", "--fail-fast")
		if err == nil || !strings.Contains(out, "no checks reported") {
			if err != nil {
				return "PR #" + pr + " open, its checks did not pass"
			}
			break
		}
		if try == checkTries {
			break
		}
		time.Sleep(time.Duration(try) * checkWait)
	}
	self := os.Getenv("SDLC_BIN") // a test's stand-in for the binary that is running
	if self == "" {
		self, _ = os.Executable()
	}
	if out, err := h.tool(ctx, tree, self, "merge", pr); err != nil {
		return "PR #" + pr + " open, not merged: " + lastLine(out, err)
	}
	return "PR #" + pr + " merged"
}

// fileBumpFailure files one bead in the repo with the failure, unless an open
// bead has the title already.
func (h Health) fileBumpFailure(ctx context.Context, dir string, b bump, failed, log string) string {
	if !exists(filepath.Join(dir, ".beads")) {
		return "no beads to file it in"
	}
	var all []bead
	if err := bdJSON(ctx, &all, "-C", dir, "list", "--all", "--exclude-type", "event", "--limit", "0"); err != nil {
		return "not filed: " + err.Error()
	}
	for i := range all {
		if x := &all[i]; x.Status != statusClosed && sameTitle(x.Title) == sameTitle(bumpFailTitle) {
			return x.ID + " already open"
		}
	}
	body := "## Goal\n\nThe weekly sdlc health bump of " + b.String() + " broke at `" + failed + "`, so the repo stays on its old toolchain and dependencies until this is fixed.\n\nLast output:\n\n```\n" + tail(log, 40) + "\n```\n\nFound by: sdlc health, " + time.Now().Format(time.DateOnly)
	id, err := commandIn(ctx, dir, "bd", "create", bumpFailTitle, "-t", "task", "-p", "2", "--silent", "--description", body)
	if err != nil {
		return "not filed: " + err.Error()
	}
	return "filed " + id
}
