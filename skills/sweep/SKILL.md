---
name: sweep
disable-model-invocation: true
model: sonnet
description: Merges every open PR sdlc allows, then builds ready beads. sdlc merge decides which PRs merge, and the report gives one line per bead. Use when dk says sweep, clear the PRs, or make progress on the open beads.
---

With no argument, run `sdlc sweep`. With a time (`/sdlc:sweep 30m`, or
"sweep for two hours"), run `sdlc sweep -t <time>`; `/sdlc:sweep 0` runs
`sdlc sweep -t 0`, which merges PRs and builds nothing.

Run it in the background as `sdlc sweep … 2>&1; echo "sweep exited: $?"`,
with the Bash tool's longest background timeout (7200000 ms; its
10-minute default kills the sweep mid-build), so the output file the Bash
tool names when it starts the run holds every line and ends with that one.
Then start a Monitor on that path, at its longest timeout, and end the
turn:

```sh
sdlc watch "<path>"
```

It prints only the milestones: a bead building, a PR shipped, merged, held
or stopped, and `sweep ended:` and `sweep exited:`. It drops the builder's
narration (the lines indented two spaces) and the `waiting` lines, which
stay in the output file. Every 30 minutes it prints one status line: how
long the sweep has run and what it builds, or, when the file has not grown
since the last, that it has printed nothing. It names each bead whose
builder still runs. Relay each milestone and each status line to dk as it
is, one line each, and nothing between. It exits after the `sweep exited:`
line, so nothing is left running. When the Monitor expires while the sweep
still runs, start it again with the same command: the watch keeps its place
in `<path>.watch`, so it relays only lines it has not, and its status lines
keep the sweep's clock. If you stop the sweep, stop the Monitor too.

- `sweep ended: …`, then a line for each PR and bead it did: relay them to
  dk as they are. These are the questions left for him.
