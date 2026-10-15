package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Ship pushes the branch and opens its PR from its bead (SPEC.md, R15).
// Run again on a branch whose PR is open, it pushes and, given a body,
// checks it and replaces the PR's.
type Ship struct {
	Closes []string `required:"" help:"The beads the PR closes, or none."`
	Title  string   `required:"" help:"The PR's title: the bead's title behind its type, as in 'feat: …'."`
}

func (s Ship) run(ctx context.Context, in io.Reader, out io.Writer) error {
	var titleErr error
	if fault := titleFault(s.Title); fault != "" {
		titleErr = errors.New("not shipped: the title is not in the house style: " + fault)
	}
	branch, err := command(ctx, "git", "branch", "--show-current")
	if err != nil {
		return err
	}
	if branch == "main" || branch == "" {
		return errors.New("not shipped: ship from the work's branch, not main")
	}
	var closes []bead
	if !slices.Equal(s.Closes, []string{"none"}) {
		if err := bdJSON(ctx, &closes, append([]string{"show"}, s.Closes...)...); err != nil {
			return err
		}
	}
	var open []pr
	if err := ghJSON(ctx, &open, "pr", "list", "--head", branch, "--state", "open", "--json", "number"); err != nil {
		return err
	}
	text, err := io.ReadAll(in)
	if err != nil {
		return fmt.Errorf("read the PR body from stdin: %w", err)
	}
	var body string
	if len(open) == 0 || strings.TrimSpace(string(text)) != "" {
		body, err = prBody(string(text), closes)
	}
	if err = errors.Join(titleErr, err); err != nil {
		return err
	}
	if err := bumpPlugins(ctx); err != nil {
		return err
	}
	if _, err := command(ctx, "git", "push", "-u", "origin", branch); err != nil {
		return err
	}
	var said string
	switch {
	case len(open) == 0:
		url, err := command(ctx, "gh", "pr", "create", "--head", branch, "--title", s.Title, "--body", body)
		if err != nil {
			return err
		}
		said = url + "\n"
	case body != "":
		n := fmt.Sprint(open[0].Number)
		if _, err := command(ctx, "gh", "pr", "edit", n, "--body", body); err != nil {
			return err
		}
		said = fmt.Sprintf("pushed %s to #%s and replaced its body\n", branch, n)
	default:
		said = fmt.Sprintf("pushed %s to #%d\n", branch, open[0].Number)
	}
	p, err := rateHead(ctx, branch)
	switch {
	case err != nil:
		said += "not rated: " + err.Error() + "; sdlc merge rates it\n"
	case p.Rating == "":
		said += "not rated: GitHub did not take its rating; sdlc merge rates it\n"
		fallthrough
	default:
		said += askBot(ctx, p)
	}
	return write(out, said)
}

// bumpPlugins readies each plugin the branch changes for its merge: claude
// must validate it, and a manifest that names a version gets its patch
// number bumped, once per branch, in a commit of its own; claude keeps a
// cached copy whose version did not move. A manifest with no version is
// versioned by its commit, so every merge moves it.
func bumpPlugins(ctx context.Context) error {
	root, err := command(ctx, "git", "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	diff, _ := command(ctx, "git", "diff", "--name-only", "origin/main...HEAD")
	var files []file
	for f := range strings.Lines(diff) {
		files = append(files, file{Path: strings.TrimSpace(f)})
	}
	read := func(p string) string { b, _ := os.ReadFile(filepath.Join(root, p)); return string(b) }
	plugins := ownedPlugins(read(".claude-plugin/marketplace.json"), read(".claude-plugin/plugin.json"))
	var bumped []string
	for _, o := range plugins {
		if !slices.Contains(touched([]owned{o}, files), o.name) {
			continue
		}
		if msg, err := exec.CommandContext(ctx, "claude", "plugin", "validate", filepath.Join(root, o.dir)).CombinedOutput(); err != nil {
			return fmt.Errorf("not shipped: claude plugin validate %s: %s", o.name, strings.TrimSpace(string(msg)))
		}
		manifest := filepath.Join(o.dir, ".claude-plugin", "plugin.json")
		have := read(manifest)
		was, _ := command(ctx, "git", "show", "origin/main:"+manifest)
		if v := manifestVersion(have); v == "" || v != manifestVersion(was) {
			continue
		}
		next, ok := bumpPatch(have)
		if !ok {
			return fmt.Errorf("not shipped: %s names a version that is not x.y.z", manifest)
		}
		if err := os.WriteFile(filepath.Join(root, manifest), []byte(next), 0o644); err != nil {
			return err
		}
		bumped = append(bumped, manifest)
	}
	if len(bumped) == 0 {
		return nil
	}
	if _, err := command(ctx, "git", append([]string{"-C", root, "add", "--"}, bumped...)...); err != nil {
		return err
	}
	_, err = command(ctx, "git", "-C", root, "commit", "-q", "-m", "chore: bump the version of each plugin this branch changes")
	return err
}

// manifestVersion is the version a plugin.json names, "" for none.
func manifestVersion(manifest string) string {
	var m struct{ Version string }
	_ = decode(manifest, &m)
	return m.Version
}

// bumpPatch is manifest with its x.y.z version's z one higher, the rest of
// the file as it was.
func bumpPatch(manifest string) (string, bool) {
	v := manifestVersion(manifest)
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return "", false
	}
	z, err := strconv.Atoi(parts[2])
	if err != nil {
		return "", false
	}
	next := parts[0] + "." + parts[1] + "." + strconv.Itoa(z+1)
	return strings.Replace(manifest, `"`+v+`"`, `"`+next+`"`, 1), true
}

// rateHead rates the PR of branch at the head just pushed, and writes the
// rating on it (rated), and is the PR so rated. GitHub can show the old head
// and its files, the old diff, for a few seconds after a push, so the PR is
// read again until it shows this head, for headWait. It says why when it
// cannot read the PR at this head; merge or the sweep rates it then.
func rateHead(ctx context.Context, branch string) (pr, error) {
	head, err := command(ctx, "git", "rev-parse", "HEAD")
	if err != nil {
		return pr{}, err
	}
	poll, cancel := context.WithTimeout(ctx, headWait)
	defer cancel()
	var last error // the last read's error, but for one cut off by headWait
	for {
		var p pr
		err := ghJSON(poll, &p, "pr", "view", branch, "--json", prFields)
		if err == nil && p.Head == head {
			return rated(ctx, p), nil
		}
		if poll.Err() == nil {
			last = err
		}
		select {
		case <-poll.Done():
			return p, cmp.Or(last, errors.New("GitHub did not show its new head within "+headWait.String()))
		case <-time.After(time.Second):
		}
	}
}

// headWait is how long ship waits for GitHub to show the head it pushed.
const headWait = 10 * time.Second

// askBot asks the bot whose turn p is (awaits) to review it, once, as soon
// as it is open, so a PR dk merges on GitHub has had its bot asked; merge
// and the sweep ask only when they run. A benched bot, or one whose limit
// notice is on p (benchNotices), is not asked. It says
// whom it asked, one line, or nothing.
func askBot(ctx context.Context, p pr) string {
	now := time.Now()
	checkQuotas(ctx, now)
	benchNotices(p, now)
	bench := benched(now)
	b, asked, ok := awaits(p, bench, now)
	if !ok || asked || bench[b.name] {
		return ""
	}
	if _, err := command(ctx, "gh", b.askArgs(strconv.Itoa(p.Number))...); err != nil {
		return "not asked " + b.name + ": " + err.Error() + "\n"
	}
	return "asked " + b.name + ": " + p.weight() + "\n"
}

// prBody is the PR's body: what the session wrote, then a Closes line for
// each bead. It refuses a body that lacks one of a bead's acceptance clauses
// (one a line) word for word, so the PR reads without its bead, or one of
// the template's lines. It names every fault, one a line, so one run tells
// the writer all of them. It is the one check of a PR's shape: the guard
// sends gh pr create here.
func prBody(text string, closes []bead) (string, error) {
	var faults []error
	for _, want := range []string{"## Goal\n", "North Star measure:", "## What\n", "Not:", "## Acceptance Criteria\n", "- ["} {
		if !strings.Contains("\n"+text, "\n"+want) {
			faults = append(faults, fmt.Errorf("not shipped: the body lacks the line %q of skills/pr/assets/template.md; write it with /sdlc:pr", strings.TrimSpace(want)))
		}
	}
	var b strings.Builder
	b.WriteString(strings.TrimSpace(text) + "\n")
	for i, c := range closes {
		for clause := range strings.SplitSeq(c.Acceptance, "\n") {
			clause = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(clause), "- "))
			if !strings.Contains(text, clause) {
				faults = append(faults, fmt.Errorf("not shipped: the body lacks an acceptance clause of %s, word for word: %s", c.ID, clause))
			}
		}
		if i == 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "Closes: %s\n", c.ID)
	}
	if len(faults) > 0 {
		return "", errors.Join(faults...)
	}
	return b.String(), nil
}
