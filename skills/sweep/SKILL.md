---
name: sweep
disable-model-invocation: true
model: sonnet
description: Merges every open PR sdlc allows, then builds ready beads. sdlc merge decides which PRs merge, and the report gives one line per bead. Use when dk says sweep, clear the PRs, or make progress on the open beads.
---

With no argument, run `sdlc sweep`. When dk states a time
(`/sdlc:sweep 30m`, or "sweep for two hours"), run
`sdlc sweep --within <time>`: it starts no bead past that time, whatever
merges, and you do not start it again. `/sdlc:sweep 0` runs
`sdlc sweep -t 0`, which merges PRs and builds nothing. `-t`, two hours by
default, is the longest it goes on with no PR merged: each merge starts it
again. The sweep works from a worktree of its own, so start it in any
checkout of the repo, one with uncommitted or untracked files too.

To read a PR yourself before it merges, `bd label add <bead> draft` before
the build or `gh pr ready <n> --undo` after; release it: `gh pr ready <n>`.

Run it in the background, detached from the Bash tool, with an ordinary
Bash call that returns at once. The tool's own background runs end at two
hours at most, and a builder may run past the sweep's time by up to
`--minutes`, and 30 minutes more to ship what it left, so such a run
would kill it mid-build:

```sh
out=$(mktemp /tmp/sweep.XXXXXX)
nohup sh -c 'sdlc sweep …; echo "sweep exited: $?"' >"$out" 2>&1 </dev/null &
echo "pid $! output $out"
```

Headless (`claude -p`, as `sdlc health` runs Bruce), do not detach it: a
sweep that outlives its session spends money no one counts. Use the Bash
tool's background run at its longest timeout (7200000 ms), as
`sdlc sweep … --within 25m 2>&1; echo "sweep exited: $?"`: that call ends at
two hours whatever merges, and 25 minutes to start beads and the last
builder's 90 fit in it. A run to ship what a late builder left may be cut
off there; the builder's work is already committed. When its last line says
`--within limit reached`, the call ran out, not the sweep: when it merged a
PR, make the call again. When it merged none, do not: find what held the
merges in its lines. Start no watch there: the call's own end wakes you.

The output file either names holds every line and ends with `sweep exited:`.
In a session, then run the watch on that path with the Bash tool's
`run_in_background`, at its longest timeout (7200000 ms), with the
description `sweep`, and end the turn:

```sh
sdlc watch "<path>"
```

It exits, which wakes you, only when there is news, and prints it: a PR
merged or held, a bead stopped, failed or with no PR, gaps filed, any line
it does not know, a sweep that has printed nothing for 30 minutes (said
once), why the sweep stopped (as `time's up, nothing merged in 2h0m0s`) and
`sweep exited:`. A bead building and a PR shipped stay in the output file,
with the builder's narration (the lines indented two spaces) and the
`waiting` lines: the board above the prompt shows them in a session with
the mod, and `sdlc status` anywhere. Do not use a
Monitor: it expires within 30 minutes, and each expiry wakes you for
nothing.

Each time the watch ends, in one step read what it printed and run it again
the same way, then relay the news. It keeps its place in `<path>.watch`, so
it repeats nothing and misses nothing. When the Bash tool stopped it at two
hours, with the sweep still running, run it again and write nothing.
Otherwise, do not run it again once it has printed `sweep exited:`, or when
it exits with an error or prints nothing: read the output file for why.

Quitting the session may stop the sweep too, as it ends on a hangup. To stop
it, run `pkill -TERM -P <pid>` with the pid printed at its start: it stops
its builders and keeps their work, and the watch ends on the `sweep exited:`
line.

Relay each line of news to dk, one line each, and nothing between. Rewrite
it as one markdown line, a glyph, the state in bold, the bead or PR as a
link, then the sweep's reason whole. Drop the `fix:` or `feat:`, the model,
cost, duration and time limit.

- `✓ **merged** [#1278](<pr>) sdlc watch exits on news`
- `▲ **held** [#898](<pr>) CI failed twice on TestScenarioBanner; left for dk`
- `✗ **no PR**`, `✗ **stopped**` or `✗ **failed** [mn-pddk](<bead>) the builder ended without opening a PR, see mn-pddk.log`
- `✓ **checked** [mn-3ss2](<bead>) gaps filed: mn-3ss2.5`
- `▲ **quiet 34m** building mn-0dzi: check the Mac is awake and the sweep is running`
- a line of another shape: `▲` and the line as it is

`<bead>` is `http://127.0.0.1:7777/?repo=<repo path, URL-encoded>&bead=<id>`
and `<pr>` is `https://github.com/<owner>/<repo>/pull/<n>`, both in the repo
the sweep runs in, which may not be the session's.

When `sweep exited:` comes, read the output file once and tell dk what
landed, one line, as `✓ **merged** [#1278](<pr>), [#1279](<pr>)`, then
each line still held or failed in the forms above: these are the
questions left for him.
