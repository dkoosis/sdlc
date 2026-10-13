---
name: sweep
description: Merges every open PR sdlc allows, then builds ready beads. sdlc merge decides which PRs merge, and the report gives one line per bead. Use when dk says sweep, clear the PRs, or make progress on the open beads.
---

Run `sdlc sweep -t 0`. Relay its lines as they are: merged, or held
and why. When dk asks for progress on the open beads ("make progress on
any of these", "work the backlog", "sweep for two hours"), run
`sdlc sweep -t <time>` with the time he names, else the default; it
builds the epic's next bead, then any ready bead in the repo, in bd's
priority order, one builder at a time within the limits `sdlc sweep --help`
lists, until the time is up or nothing is left, and ends with one line per
bead it passed over and why. Relay those lines; they are the questions
left for dk.
