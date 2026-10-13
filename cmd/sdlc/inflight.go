package main

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Inflight lists everything open across dk's work, worked out from bd and
// the vault on every run; nothing is stored.
type Inflight struct {
	Projects string `help:"The folder whose repos are read for open epics." default:"~/Projects/dk" type:"path"`
}

// run prints every open epic under Projects, by repo, every inquiry and
// every unticked pin in vault, each with the skill for its next step, and
// the count of inquiry folders with no kind.
func (f Inflight) run(ctx context.Context, vault string, out io.Writer) error {
	var b strings.Builder
	b.WriteString("Epics\n")
	repos, err := os.ReadDir(f.Projects)
	if err != nil {
		return err
	}
	for _, r := range repos {
		dir := filepath.Join(f.Projects, r.Name())
		if r.IsDir() && exists(filepath.Join(dir, ".beads")) {
			b.WriteString(repoEpics(ctx, r.Name(), dir))
		}
	}
	inquiries, pins, untyped := readVault(vault)
	b.WriteString("\nInquiries\n" + inquiries + "\nPins\n" + pins)
	fmt.Fprintf(&b, "\n%d folders under inquiries/ have no kind\n", untyped)
	return write(out, b.String())
}

// repoEpics is a line for each open epic in the repo at dir. An epic with
// no brief needs one; with a brief and no beads it needs its tasks; past
// that, the report in its repo names the next step.
func repoEpics(ctx context.Context, repo, dir string) string {
	var all []bead
	if err := bdJSON(ctx, &all, "-C", dir, "list", "--all", "--exclude-type", "event", "--limit", "0"); err != nil {
		first, _, _ := strings.Cut(err.Error(), "\n")
		return fmt.Sprintf("  %s  bd could not answer: %s\n", repo, first)
	}
	children := map[string]int{}
	for _, b := range all {
		children[b.Parent]++
	}
	var s strings.Builder
	for _, e := range all {
		if e.Type != "epic" || e.Status == "closed" || e.Status == "deferred" {
			continue
		}
		skill := "sdlc"
		switch {
		case !briefID.MatchString(e.Description):
			skill = "/sdlc:brief"
		case children[e.ID] == 0:
			skill = "/sdlc:task"
		}
		fmt.Fprintf(&s, "  %s  %s  %s → %s\n", repo, e.ID, e.Title, skill)
	}
	return s.String()
}

// readVault walks the vault, .trash and other dot folders skipped: a line
// for each note of kind reference/inquiry and for each reference/pin whose
// box is unticked, and the count of folders under an inquiries/ folder
// whose index.md is missing or has no kind.
func readVault(vault string) (inquiries, pins string, untyped int) {
	var iq, pn strings.Builder
	_ = filepath.WalkDir(vault, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // an unreadable entry is skipped, not fatal
		}
		if d.IsDir() {
			if path != vault && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			if filepath.Base(filepath.Dir(path)) == "inquiries" && frontmatter(filepath.Join(path, "index.md"))["kind"] == "" {
				untyped++
			}
			return nil
		}
		if !strings.HasSuffix(path, ".md") {
			return nil
		}
		rel, _ := filepath.Rel(vault, path)
		fm := frontmatter(path)
		switch fm["kind"] {
		case "reference/inquiry":
			fmt.Fprintf(&iq, "  %s  %s, distilled %s → %s\n", rel, cmp.Or(fm["status"], "no status"), cmp.Or(fm["last_distilled"], "never"), inquirySkill(fm["status"]))
		case "reference/pin":
			if box, ok := unticked(path); ok {
				fmt.Fprintf(&pn, "  %s  %s → /mnemd:pin\n", box, rel)
			}
		}
		return nil
	})
	return iq.String(), pn.String(), untyped
}

// inquirySkill is the skill for an inquiry's next step, by its status: one
// still exploring is distilled, a decided or answered one is recorded, a planned one
// becomes an epic.
func inquirySkill(status string) string {
	switch status {
	case "decided", "answered":
		return "/mnemd:decision"
	case "planned":
		return "/sdlc:epic"
	}
	return "/mnemd:inquiry distill"
}

// frontmatter is the key: value lines between a note's opening --- lines,
// quotes trimmed; empty when the note is missing or has none.
func frontmatter(path string) map[string]string {
	fm := map[string]string{}
	src, err := os.ReadFile(path)
	if err != nil {
		return fm
	}
	rest, ok := strings.CutPrefix(string(src), "---\n")
	if !ok {
		return fm
	}
	for line := range strings.Lines(rest) {
		line = strings.TrimSpace(line)
		if line == "---" {
			break
		}
		if k, v, ok := strings.Cut(line, ":"); ok {
			fm[k] = strings.Trim(strings.TrimSpace(v), `'"`)
		}
	}
	return fm
}

// unticked is the text of a pin's "- [ ]" box, when it has one.
func unticked(path string) (string, bool) {
	src, _ := os.ReadFile(path)
	for line := range strings.Lines(string(src)) {
		if box, ok := strings.CutPrefix(strings.TrimSpace(line), "- [ ] "); ok {
			return box, true
		}
	}
	return "", false
}
