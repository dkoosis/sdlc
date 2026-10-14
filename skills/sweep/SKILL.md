---
name: sweep
description: Merges every open PR sdlc allows, then builds ready beads. sdlc merge decides which PRs merge, and the report gives one line per bead. Use when dk says sweep, clear the PRs, or make progress on the open beads.
---

With no argument, run `sdlc sweep`. With a time (`/sdlc:sweep 30m`, or
"sweep for two hours"), run `sdlc sweep -t <time>`; `/sdlc:sweep 0` runs
`sdlc sweep -t 0`, which merges PRs and builds nothing.

It merges each open PR merge allows, then builds the epic's next bead,
then any ready bead in the repo, in bd's priority order, one builder at
a time within the limits `sdlc sweep --help` lists, until the time is up
or nothing is left. Relay its lines as they are: each PR merged or held
and why, and one line per bead it passed over and why; those are the
questions left for dk.
