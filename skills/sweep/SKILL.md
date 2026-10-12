---
name: sweep
description: Merges every open PR in this repo that sdlc merge allows, one line per PR. Use when dk says sweep, clear the PRs, or merge what's ready.
---

Run `sdlc sweep --beads=0`. Relay its lines as they are: merged, or held
and why. Only when dk asks it to build too, run `sdlc sweep` without
`--beads=0`; it then builds up to three ready beads, each within the
time and spend limits `sdlc sweep --help` lists.
