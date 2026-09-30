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
var sensitive = []struct {
	why   string
	names []string
}{
	{"steers agents", []string{"AGENTS.md", "CLAUDE.md", "SKILL.md", ".claude/", "cc"}},
	{"the spec; only dk edits it", []string{"assignment.md"}},
	{"the gate", []string{"Makefile", ".golangci.yml", ".golangci-rules/", ".github/"}},
}

// The review paths a change can take.
const (
	light  = "light"
	dkPath = "dk"
)

// reviewPath names the path for a change touching files, with its reason.
func reviewPath(files []string) (string, string) {
	var hits []string
	for _, f := range files {
		if why, ok := sensitiveWhy(f); ok {
			hits = append(hits, f+" ("+why+")")
		}
	}
	if len(hits) > 0 {
		return dkPath, "touches " + strings.Join(hits, ", ")
	}
	return light, "touches nothing on the sensitive list"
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
func review(ctx context.Context) (string, error) {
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
	p, why := reviewPath(files)
	return fmt.Sprintf("%s: %s\n", p, why), nil
}
