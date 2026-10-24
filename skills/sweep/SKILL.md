---
name: sweep
description: Merges every open PR sdlc allows, then builds ready beads. sdlc merge decides which PRs merge, and the report gives one line per bead. Use when dk says sweep, clear the PRs, or make progress on the open beads.
---

With no argument, run `sdlc sweep`. With a time (`/sdlc:sweep 30m`, or
"sweep for two hours"), run `sdlc sweep -t <time>`; `/sdlc:sweep 0` runs
`sdlc sweep -t 0`, which merges PRs and builds nothing.

Run it in the background, say so in one line, and end the turn. Do not
wait on it or relay its output: the Stop hook's `sdlc watch` wakes the
session with a system reminder of stderr lines.

- `sweep ended: …`, then a line for each PR and bead it did: relay them to
  dk as they are. These are the questions left for him.
- `#<n> <title>: <step>[: why]`, a PR whose step changed: take the step.
  `merge`: `sdlc merge <n>`. `fix`, as its why says: answer its findings
  with `/sdlc:findings`, rebase it onto main, or fix its CI. `ask`,
  `update`, `wait`: `sdlc merge <n>` says what to do. `dk`: tell him why.
  `merged`, `closed`, `skip` (a draft): nothing.
