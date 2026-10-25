---
name: sweep
description: Merges every open PR sdlc allows, then builds ready beads. sdlc merge decides which PRs merge, and the report gives one line per bead. Use when dk says sweep, clear the PRs, or make progress on the open beads.
---

With no argument, run `sdlc sweep`. With a time (`/sdlc:sweep 30m`, or
"sweep for two hours"), run `sdlc sweep -t <time>`; `/sdlc:sweep 0` runs
`sdlc sweep -t 0`, which merges PRs and builds nothing.

Run it in the background with `2>&1`, so the output file the Bash tool
names when it starts the run holds every line. Then start a Monitor on
that path, `tail -n +1 -F <path> | sed -l -E
's/\x1b\[[0-9;]*m//g'`, at its longest timeout, and end the turn. dk wants
to see the sweep work (2026-10-25): relay each event to him in one line,
in plain words, as it comes. Re-arm the Monitor when it expires while the
sweep still runs, with `-n 0` so it starts at the file's end; stop it when the sweep ends. The Stop hook's `sdlc
watch` still wakes the session with the lines below; a line both bring is
relayed once.

- `sweep ended: …`, then a line for each PR and bead it did: relay them to
  dk as they are. These are the questions left for him.
- `#<n> <title>: <step>[: why]`, a PR whose step changed: take the step.
  `merge`: `sdlc merge <n>`. `fix`, as its why says: answer its findings
  with `/sdlc:findings`, rebase it onto main, or fix its CI. `ask`,
  `update`, `wait`: `sdlc merge <n>` says what to do. `dk`: tell him why.
  `merged`, `closed`, `skip` (a draft): nothing.
