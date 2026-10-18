# Exemplar: a bug bead (sdlc-vsq.35)

**Why this one:** each part of the recipe is here and holds up. `Happened:` quotes the banner's own words and the cost: three stage moves per PR. `Expected:` names the rule and where the fault is (`due` in `cmd/sdlc/next.go`). Its steps start from a clean state and end at the wrong output. Each acceptance clause names the right result for one case, and the last names the test that holds them. PR 40 fixed it, and breaking the rule on purpose turned three rows of that test red.

*Source: sdlc bd, sdlc-vsq.35, filed and fixed 2026-10-01 (PR 40). dk picked it. Recast to the shape of R22 on 2026-10-18: its opening paragraph became the `Happened:`, `Expected:` and `Meets:` fields, and its acceptance criteria stand one clause a line.*

## How to iterate toward this

1. **Quote what you saw.** The banner's exact line, not "the stage was wrong".
2. **Name the cost, the cause and the rule.** Three set-state calls per PR; the engine read a per-epic rule per PR; R2 defines the stages for the epic.
3. **End the steps at the wrong result,** then make the acceptance criteria that same scene, done right.

---

**the epic's stage moves when its beads do, not with each PR**

Happened: on sdlc-vsq, with six beads open, PR 38 going green made bin/sdlc say "move the epic to ship: bd set-state sdlc-vsq stage=ship", and the merge would have sent it back to build. Every PR moved the whole epic build → test → ship → build: three set-state calls and three alignment checks (R9) per PR, and a banner that says ship while most of the epic is unbuilt.

Expected: the stage is the epic's, not one PR's (dk, 2026-10-01). SPEC.md R2 defines the stages for the epic; the engine (`due` in cmd/sdlc/next.go) read them per PR.

Meets: R2.

## Steps to Reproduce

1. An epic in build with two open beads, A and B.
2. Open a PR for A (branch named with A's id) and let CI go green.
3. bin/sdlc: "move the epic to ship", though B has no PR.

## Acceptance Criteria

With beads still to build and one PR open, green or not, bin/sdlc proposes no stage move: the epic stays in build and the PR's own step (wait for CI, merge) shows.
The epic moves to test only when every open bead has an open PR, to ship when all of those are green and need no dk review, back to build when a bead has no PR, and to learn when every bead is closed.
A PR names a bead only by its exact id: branch sdlc-vsq.32-x names sdlc-vsq.32, not sdlc-vsq.3.
TestNextPR holds each of these.
make check passes.
