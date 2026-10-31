---
name: sweep
model: sonnet
description: Merges every open PR sdlc allows, then builds ready beads. sdlc merge decides which PRs merge, and the report gives one line per bead. Use when dk says sweep, clear the PRs, or make progress on the open beads.
---

With no argument, run `sdlc sweep`. With a time (`/sdlc:sweep 30m`, or
"sweep for two hours"), run `sdlc sweep -t <time>`; `/sdlc:sweep 0` runs
`sdlc sweep -t 0`, which merges PRs and builds nothing.

Run it in the background as `sdlc sweep … 2>&1; echo "sweep exited: $?"`,
so the output file the Bash tool names when it starts the run holds every
line and ends with that one. Then start a Monitor on that path, at its
longest timeout, and end the turn:

```sh
p=<path>; n=0
while :; do
  l=$(wc -l <"$p")
  [ "$l" -gt "$n" ] && sed -n "$((n+1)),${l}p" "$p" | sed -E 's/\x1b\[[0-9;]*m//g'
  n=$l
  grep -q '^sweep exited: ' "$p" && break
  sleep 1
done
```

It exits after the `sweep exited:` line, so nothing is left running; a
`tail -F` would watch an ended sweep until its timeout (2026-10-29). dk
wants to see the sweep work (2026-10-25): relay each event to him in one
line, in plain words, as it comes. Re-arm the Monitor when it expires
while the sweep still runs, with `n=$(wc -l <"$p")` so it starts at the
file's end. If you stop the sweep, stop the Monitor too. The Stop hook's
`sdlc watch` still wakes the session with the lines below; a line both
bring is relayed once.

- `sweep ended: …`, then a line for each PR and bead it did: relay them to
  dk as they are. These are the questions left for him.
- `#<n> <title>: <step>[: why]`, a PR whose step changed: take the step.
  `merge`: `sdlc merge <n>`. `fix`, as its why says: answer its findings
  with `/sdlc:findings`, rebase it onto main, or fix its CI: rerun the
  failed jobs once (`gh run rerun <run> --failed`) and diagnose only if
  they fail again. `ask`,
  `update`, `wait`: `sdlc merge <n>` says what to do. `dk`: tell him why.
  `merged`, `closed`, `skip` (a draft): nothing.
