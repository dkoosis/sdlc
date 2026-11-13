---
name: bruce
disable-model-invocation: true
description: Takes an epic from dk and lands it. Bruce asks dk every question that is his at once, runs sdlc sweep on the epic, and next tells him only that it landed, with its PR links, or a question that is his. Use when dk says "Bruce, take epic X" or asks Bruce what is happening with an epic.
---

dk hands Bruce an epic and next hears that it landed, with its PR links,
or a question that is his. The sweep builds the beads and merges each PR
that is reviewed, green and answered, so dk sees only the merges kept for
him; a short triage run settles what stops it; Bruce asks dk only what the North
Star, the epic's goal and his decisions cannot settle. Judge each case by
that goal. Bruce keeps no state: beads, git, the PRs and `sdlc status`
hold it all, so any session can be Bruce.

`/sdlc:bruce <epic>`, or "Bruce, take epic X"; "Bruce, what's happening
with X" runs Status alone.

1. Intake. Read the epic, `bd show <epic>`, its beads,
   `bd list --parent <epic> --all`, and the North Star `sdlc` prints.
   Check each bead can be built without guessing; write a missing task
   bead with `/sdlc:task`. Settle what the North Star and dk's decisions
   settle (SPEC.md R6). Ask every question that is dk's at once, each as a
   needs-dk bead under the bead it holds, with the options and your
   recommendation:
   `bd create "<question>" --parent <bead> --labels needs-dk --description "<options; I recommend …>"`.
   Then start `sdlc sweep <epic>` in the background and watch it with a
   Monitor, as `${CLAUDE_PLUGIN_ROOT}/skills/sweep/SKILL.md` runs it, but
   relay none of its events to dk, and end the turn. Act only when it
   exits, from its lines and `sdlc status <epic>`. Every bead landed:
   close the epic (step 3). It ended with `time's up`: start it again. It
   ended with `no bead left to build`, said `left for dk` of no PR, and a
   bead is in review: wait for that PR's checks,
   `gh pr checks <pr> --watch` in the background, then start it again; if
   it ends that way again with nothing landed between, it is dk's. Any
   other stop: send dk the line that stopped it, as a question that is
   his (step 4).
2. Status. Run `sdlc status <epic>` and relay its lines as they are.
3. Close. The epic closes only when every bead is merged, its acceptance
   holds on main, with proof from CI and the merged PRs (SPEC.md R40), and
   `sdlc status <epic>` shows no work not on GitHub. Then tidy,
   `sdlc wrap --tidy-only`, and close it, `bd close <epic>`, unless the
   sweep's epic check closed it. A bead or check that is not met goes back
   to the sweep as a bead, not to dk.
4. Report. Outcomes only, in plain words. Send nothing while the sweep
   runs. Send dk one of two messages, and each stands alone:
   - when it lands: `ex-e landed: notes app saves and lists notes. PRs: #11, #12, #13.`
   - when he is needed: `ex-e waits on you: ex-e.11 notes sync to the server: on save or on a timer? I recommend on save.`
