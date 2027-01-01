package main

import (
	"context"
	"path"
	"slices"
	"strings"
)

// generatedAttr is the .gitattributes attribute that marks a file as written
// by a tool, which GitHub folds in a diff and sdlc's reviewers leave out (R26).
const generatedAttr = "linguist-generated"

// readDiff is the diff a reviewer reads: the range of commits, as git diff
// takes it, and the changed files left out of it because git marks them
// generated.
type readDiff struct {
	span    string
	leftOut []string
	empty   bool // no file changed in span
}

// diffToRead is the diff of span in the checkout at dir ("" is this one),
// less the files marked generated. It leaves out nothing when every file is
// marked, so no branch goes unread, or when git cannot say. A .gitattributes
// is always read, since it may be what newly marks a file.
func diffToRead(ctx context.Context, dir, span string) readDiff {
	d := readDiff{span: span}
	root, err := commandIn(ctx, dir, "git", "rev-parse", "--show-toplevel")
	if err != nil {
		return d
	}
	root = strings.TrimSpace(root) // git diff names files from here, and check-attr must read them so
	raw, err := command(ctx, "git", "-C", root, "diff", "--name-only", "--no-renames", "-z", span)
	if err != nil || raw == "" {
		d.empty = err == nil
		return d
	}
	files := strings.Split(strings.TrimSuffix(raw, "\x00"), "\x00")
	values, err := attrValues(ctx, root, generatedAttr, files)
	if err != nil {
		return d
	}
	var marked []string
	for i, f := range files {
		if (values[i] == "set" || values[i] == "true") && path.Base(f) != ".gitattributes" {
			marked = append(marked, f)
		}
	}
	if len(marked) < len(files) {
		d.leftOut = marked
	}
	return d
}

// pathspecs is what keeps the files left out from a git diff, after its --.
func (d readDiff) pathspecs() []string {
	specs := make([]string, len(d.leftOut))
	for i, f := range d.leftOut {
		specs[i] = ":(top,exclude,literal)" + f
	}
	return specs
}

// args is git's arguments for the diff, with flags; a pathspec may follow.
func (d readDiff) args(flags ...string) []string {
	return slices.Concat([]string{"diff"}, flags, []string{d.span, "--"}, d.pathspecs())
}

// command is the diff as a shell command line, each pathspec in single quotes.
func (d readDiff) command() string {
	var line strings.Builder
	line.WriteString("git diff " + d.span + " --")
	for _, s := range d.pathspecs() {
		line.WriteString(" '" + strings.ReplaceAll(s, "'", `'\''`) + "'")
	}
	return line.String()
}

// said is what a reviewer is told of the files left out, with the command
// that reads the rest; "" when none is.
func (d readDiff) said() string {
	if len(d.leftOut) == 0 {
		return ""
	}
	return "Git marks these changed files " + generatedAttr + ", so they are left out of this review:\n- " + strings.Join(d.leftOut, "\n- ") +
		"\nIn place of step 1's git diff, run this one:\n" + d.command() +
		"\nIf you have a diff.patch in place of a shell, skip those files in it. Open one by its path only when a finding or a clause turns on it.\n"
}

// pointers is the --pointers that has dispatch name the diff less the files
// left out, in place of its own, which name the whole; none when none is,
// unless the diff is empty, when dispatch's base is not where it starts.
func (d readDiff) pointers(base string) []string {
	if len(d.leftOut) == 0 && !d.empty {
		return nil
	}
	return []string{"--pointers", "Start from the change:\n  " + d.command() + "\n  git log --oneline " + base + "..HEAD"}
}
