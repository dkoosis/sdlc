// Package sdlc holds the plugin files the engine, cmd/sdlc, builds in.
package sdlc

import "embed"

// ReviewSkill is skills/review, built into sdlc, so a copy installed apart
// from the plugin (make install) still has the reviewer's instructions.
//
//go:embed skills/review
var ReviewSkill embed.FS
