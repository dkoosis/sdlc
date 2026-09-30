package main

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"
)

// sensitive is the one list of paths whose changes dk reviews (epic
// sdloop-i5o). A name matches that file anywhere in the repo; a name ending
// in "/" matches everything under that directory at the repo root. File type
// decides nothing: a change is sensitive only by being on this list.
const agents = "AGENTS.md"

var sensitive = []struct {
	why   string
	names []string
}{
	{"steers agents", []string{agents, "CLAUDE.md", "SKILL.md", ".claude/", "cc"}},
	{"the spec; only dk edits it", []string{"assignment.md"}},
	{"the gate", []string{"Makefile", ".golangci.yml", ".golangci-rules/", ".github/"}},
}

// The review paths a change can take: dk when it touches the sensitive
// list, deep when it is big or far-reaching, else light. main is the one
// exception: a change to nothing but the tracker needs no PR.
const (
	light  = "light"
	deep   = "deep"
	dkPath = "dk"
	toMain = "main"
)

// noPR is what may go straight to main.
var noPR = []string{".beads/"}

// reviewPath names the path for a change touching files, with its reason.
func reviewPath(files []string, m measure, hist []measure) (string, string) {
	if !slices.ContainsFunc(files, func(f string) bool {
		return !slices.ContainsFunc(noPR, func(n string) bool { return matches(n, f) })
	}) {
		return toMain, "only the tracker changed; no PR"
	}
	var hits []string
	for _, f := range files {
		if why, ok := sensitiveWhy(f); ok {
			hits = append(hits, f+" ("+why+")")
		}
	}
	if len(hits) > 0 {
		return dkPath, "touches " + strings.Join(hits, ", ")
	}
	if why, ok := bigOrFar(m, hist); ok {
		return deep, why
	}
	return light, "touches nothing on the sensitive list; the size of a usual change here"
}

// sensitiveWhy is why file is on the sensitive list, if it is.
func sensitiveWhy(file string) (string, bool) {
	for _, s := range sensitive {
		if slices.ContainsFunc(s.names, func(name string) bool { return matches(name, file) }) {
			return s.why, true
		}
	}
	return "", false
}

func matches(name, file string) bool {
	if strings.HasSuffix(name, "/") {
		return strings.HasPrefix(file, name)
	}
	return path.Base(file) == name
}

// review prints the path for the change on this branch: everything since it
// left main, committed or not, including new files.
func review(ctx context.Context, pr string) (string, error) {
	base, err := command(ctx, "git", "merge-base", "main", "HEAD")
	if err != nil {
		return "", err
	}
	changed, err := command(ctx, "git", "diff", "--name-only", "--no-renames", base)
	if err != nil {
		return "", err
	}
	added, err := command(ctx, "git", "ls-files", "--others", "--exclude-standard")
	if err != nil {
		return "", err
	}
	files := slices.DeleteFunc(strings.Split(changed+"\n"+added, "\n"), func(f string) bool { return f == "" })
	if len(files) == 0 {
		return "no change since main\n", nil
	}
	m, err := changeMeasure(ctx, base, "", files)
	if err != nil {
		return "", err
	}
	hist, err := history(ctx)
	if err != nil {
		return "", err
	}
	p, why := reviewPath(files, m, hist)
	root, err := command(ctx, "git", "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	rs, err := loadReviewers(root)
	if err != nil {
		return "", err
	}
	out := fmt.Sprintf("%s: %s\n%s\n", p, why, reviewerLine(rs, p))
	if pr == "" {
		return out, nil
	}
	got, err := summon(ctx, rs, p, pr)
	return out + got, err
}
