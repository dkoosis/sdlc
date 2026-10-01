---
name: task
description: Writes a task bead: a title naming the done state, a one-sentence story with what it is not, and acceptance criteria. Use when breaking an epic into work an agent can build without guessing.
---

## Tests, then code

The acceptance criteria name the tests before any code exists. Write the
failing tests first, ideally by a different author than the builder; the
builder then writes code until they pass and does not rewrite them. Show the
tests bite: break the feature on purpose and watch them turn red.

*Source: sdlc `exemplars/build/reference-exemplar-tests-then-code.md` (sdlc
PR #698: a 1,438-line suite moved beside the Go port with 40 lines changed,
266/266 green, a planted mutant turns 6 red).*
