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
or nothing is left. After each bead it gives the PRs it has shipped
their step again, so it answers the findings bots leave on them. A sweep outlasts a foreground command, so run it in
the background with its output unfiltered (no `tail`, no `head`), and
watch that output with the Monitor tool, one event per line that does
not start with two spaces (those are the builder's narration). Relay each
line as it comes, as it is: each PR merged or held and why, and one line
per bead it passed over and why; those are the questions left for dk.
