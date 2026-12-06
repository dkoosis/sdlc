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
Then start a Monitor on that path, at its longest timeout, with the
description `sweep` (the harness prints it after every event), and end the
turn:

```sh
sdlc watch "<path>"
```

It prints only what needs dk or you: a PR held, a bead stopped, failed or
with no PR, any line it does not know, and `sweep ended:` and `sweep
exited:`. A bead building, a PR shipped and a PR merged stay in the output
file, with the builder's narration (the lines indented two spaces) and the
`waiting` lines: the board above the prompt shows them in a session with
the mod, and `sdlc status` anywhere. Every 30 minutes it prints one status
line: how long the sweep has run and what it builds, or, when the file has
not grown since the last, that it has printed nothing. It stays at 30
minutes because each line wakes you for a turn, and the Monitor's
30-minute expiry wakes you then anyway. It exits after the `sweep exited:`
line, so nothing is left running. When the Monitor expires while the sweep
still runs, start it again with the same command and write nothing: the
watch keeps its place in `<path>.watch`, so it relays only lines it has
not, and its status lines keep the sweep's clock. If you stop the sweep,
stop the Monitor too.

Relay each milestone and each status line to dk, one line each, and nothing
between. dk has already seen the raw line, so do not echo it: rewrite it as
one markdown line, a glyph, the state in bold, the bead or PR as a link,
then the sweep's reason whole. Drop the `fix:` or `feat:`, the model, cost,
duration and time limit.

- `▲ **held** [#898](<pr>) CI failed twice on TestScenarioBanner; left for dk`
- `✗ **no PR**`, `✗ **stopped**` or `✗ **failed** [mn-pddk](<bead>) the builder ended without opening a PR, see mn-pddk.log`
- `· sweep 30m in, building mn-tpf1.6`, the status line; when it printed
  nothing, `▲ **quiet 34m** building mn-0dzi: check the Mac is awake and the sweep is running`
- a line of another shape: `▲` and the line as it is

`<bead>` is `http://127.0.0.1:7777/?repo=<repo path, URL-encoded>&bead=<id>`
and `<pr>` is `https://github.com/<owner>/<repo>/pull/<n>`, both in the repo
the sweep runs in, which may not be the session's.

- `sweep ended: …`, then a line for each PR and bead it did: the closing
  report, the one place the transcript names what landed. Relay each line,
  what landed as `✓ **merged** [#1278](<pr>) <title>` and the rest in the
  forms above: these are the questions left for him.
