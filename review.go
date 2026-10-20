// Package sdlc holds the plugin files the engine, cmd/sdlc, builds in.
package sdlc

import "embed"

// ReviewSkill is skills/review, built into sdlc, so a review run from any
// directory has the reviewer's instructions.
//
//go:embed skills/review
var ReviewSkill embed.FS
