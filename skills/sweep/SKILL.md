---
name: sweep
description: Merges every open PR in this repo that sdlc merge allows, then builds the ready beads, one line each. Use when dk says sweep, clear the PRs, or make progress on the open beads.
---

Run `sdlc sweep --beads=0`. Relay its lines as they are: merged, or held
and why. When dk asks for progress on the open beads ("make progress on
any of these", "work the backlog"), run `sdlc sweep --beads=N` with N the
number he names, or all of them; it builds the epic's next bead, then any
ready bead in the repo, each within the time and spend limits
`sdlc sweep --help` lists, and ends with one line per bead it passed over
and why. Relay those lines; they are the questions left for dk.
