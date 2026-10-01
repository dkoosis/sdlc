package main

import (
	"regexp"
	"unicode/utf8"
)

// titleMax is the longest title a list shows whole
// (skills/task/references/title.md).
const titleMax = 60

var prTitle = regexp.MustCompile(`^(feat|fix|docs|refactor|test|chore|perf|build|ci|style|revert)(\([^)]*\))?!?: (.+)$`)

// tooLong says whether a bead's title is longer than a list shows.
func tooLong(title string) bool {
	return utf8.RuneCountInString(title) > titleMax
}

// titleFault is what is wrong with a PR's title, which a squash merge makes
// the commit subject: it needs a Conventional Commits type, no scope, and a
// title after the type that a list shows whole. "" when nothing is wrong.
func titleFault(title string) string {
	m := prTitle.FindStringSubmatch(title)
	switch {
	case m == nil:
		return "it has no Conventional Commits type in front"
	case m[2] != "":
		return "it has a scope in brackets, which nothing reads"
	case tooLong(m[3]):
		return "it is longer than 60 characters after the type, so a list cuts it"
	}
	return ""
}
