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

It prints only the milestones: a bead building, a PR shipped, merged, held
or stopped, and `sweep ended:` and `sweep exited:`. It drops the builder's
narration (the lines indented two spaces) and the `waiting` lines, which
stay in the output file. Every 30 minutes it prints one status line: how
long the sweep has run and what it builds, or, when the file has not grown
since the last, that it has printed nothing. It names each bead whose
builder still runs. It exits after the `sweep exited:` line, so nothing is
left running. When the Monitor expires while the sweep still runs, start it
again with the same command and write nothing: the watch keeps its place in
`<path>.watch`, so it relays only lines it has not, and its status lines
keep the sweep's clock. If you stop the sweep, stop the Monitor too.

Relay each milestone and each status line to dk, one line each, and nothing
between. dk has already seen the raw line, so do not echo it: rewrite it as
one markdown line, a glyph, the state in bold, the bead or PR as a link,
then the title. Drop the `fix:` or `feat:`, the model, cost, duration and
time limit. A held, stopped or failed line keeps the sweep's reason whole.

- `▣ **building** [mn-tpf1.6](<bead>) the signal file lists RTM tasks due today or overdue, by client`
- `→ **shipped** [mn-3ss2.1](<bead>) as [#1034](<pr>) mnemd's hooks show no nugs to a run that sets MNEMD_SHOW=off`
- `✓ **merged** [#1278](<pr>) mnemd page-lines shows a face page's RTM count again`
- `▲ **held** [#898](<pr>) <the sweep's reason>`; `✗ **no PR**`, `✗ **stopped**` or `✗ **failed** [mn-pddk](<bead>) <the sweep's reason>`
- `· sweep 30m in, building mn-tpf1.6`, the status line; when it printed
  nothing, `▲ **quiet 34m** building mn-0dzi: check the Mac is awake and the sweep is running`

`<bead>` is `http://127.0.0.1:7777/?repo=<repo path, URL-encoded>&bead=<id>`
and `<pr>` is `https://github.com/<owner>/<repo>/pull/<n>`, both in the repo
the sweep runs in, which may not be the session's.

- `sweep ended: …`, then a line for each PR and bead it did: relay them to
  dk in the same forms. These are the questions left for him.
