// Package sdlc holds the plugin files the engine, cmd/sdlc, builds in.
package sdlc

import "embed"

// ReviewSkill is skills/review, built into sdlc, so a review run from any
// directory has the reviewer's instructions.
//
//go:embed skills/review
var ReviewSkill embed.FS

// TitleRules is how a title is written, built into sdlc, so a cold read of
// a title run from any directory judges it by them.
//
//go:embed skills/task/references/title.md
var TitleRules string
