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
p=<path>; n=0; i=1800
[ -s "$p.start" ] || date +%s >"$p.start"; s=$(cat "$p.start")
[ -s "$p.said" ] || echo "$s 0" >"$p.said"
while :; do
  l=$(wc -l <"$p")
  [ "$l" -gt "$n" ] && sed -n "$((n+1)),${l}p" "$p" | sed -E "s/$(printf '\033')\[[0-9;]*m//g" | grep -v -E '^  |: waiting(: | for its CI)'
  n=$l
  grep -q -E '^(sweep exited: |\[killed\])' "$p" && break
  now=$(date +%s); read a c <"$p.said"
  if [ "$now" -ge $((a+i)) ]; then
    t=$(date -r "$p" +%s)
    b=$(awk '/^[^ #].*: building, limit /{if(!($1 in on))o[++k]=$1; on[$1]=1; next} /^[^ #]/{delete on[$1]} END{for(i=1;i<=k;i++)if((o[i] in on)&&!(o[i] in d)){d[o[i]]=1; s=s (s?", ":"") o[i]}; print s}' "$p")
    if [ "$l" -gt "$c" ]; then
      echo "sweep running $(((now-s)/60))m, at $(date +%H:%M): building ${b:-nothing}; it last printed $(((now-t)/60))m ago."
    else
      echo "sweep has printed nothing for $(((now-t)/60))m, at $(date +%H:%M), while building ${b:-nothing}: check the Mac is awake and the sweep is running; if both are, wait for the next report."
    fi
    echo "$now $l" >"$p.said"
  fi
  sleep 1
done
```

It prints only the milestones: a bead building, a PR shipped, merged, held
or stopped, and `sweep ended:` and `sweep exited:`. It drops the builder's
narration (the lines indented two spaces) and the `waiting` lines, which
stay in the output file. Every 30 minutes (`i=1800`) it prints one status
line: how long the sweep has run and what it builds, or, when the file has
not grown since the last, that it has printed nothing. It names each bead whose builder still runs: one whose `building` line has no later line of its own, as builders run side by side and one can stop before an earlier one. Relay each milestone
and each status line to dk as it is, one line each, and nothing between.
It exits after the `sweep exited:` line, so nothing is left running; a
`tail -F` would watch an ended sweep until its timeout. Re-arm the Monitor
when it expires while the sweep still runs, with `n=$(wc -l <"$p")` so it
starts at the file's end. The status line counts the sweep's time from the
first run's start, kept in `<path>.start`; `<path>.said` keeps the time
and line count of the last status line, so a re-armed loop prints a line
already due at once, and the next comes 30 minutes after the last. If you stop the sweep, stop the Monitor too.

- `sweep ended: …`, then a line for each PR and bead it did: relay them to
  dk as they are. These are the questions left for him.
