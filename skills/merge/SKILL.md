---
name: merge
disable-model-invocation: true
model: sonnet
description: Merges one PR if it is green and every finding is answered. Use when dk names a PR to merge.
---

Run `sdlc merge <pr>` with run_in_background: true. It waits up to 30
minutes (`--wait`) for checks still running, then ends on one line; write
no loop around it. If it refuses for an unanswered finding, follow
`/sdlc:findings <pr>` yourself, then run `sdlc merge <pr>` again. Do not
hand dk the skill to run.

Once `sdlc merge` prints that the PR is merged, stop each monitor and
background task you started for that PR, then send one final report.
A monitor left running wakes you each time it ends, and you report
again.

Tell dk, in one line, only a refusal you cannot clear: checks that are red
or still running after its wait, or a review that left the PR for him (`waits for dk:`),
with every reason it names. Once he says go, run the `sdlc merge <pr> --dk '<his words>' --on <key>` the refusal prints: it posts his go on each. dk merges nothing; a PR that is green, reviewed and
answered is yours to merge.
