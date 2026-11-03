# Exemplar: a task bead (sdlc-4na.1)

**Why this one:** it is written for Claude and nothing else. The Goal says
what is true when it is done and which requirement it serves; `Meets:`
names the requirement by number; `Not:` names the sibling that does the
rest; each Given is a fact the repo did not state; each acceptance clause
follows from R24 and names what is seen. It shipped as sdlc PR 226 without
a question back to dk.

*Source: sdlc bead sdlc-4na.1, recast to the shape of R22 on 2026-10-18
(decision cd3e1d8d4f05: the body is for Claude, the title for dk): its
What bullets became Givens, and its fields stand one a line. The
acceptance criteria are quoted with the old shape's two body lines named
without their colons. The Fails safe clause was added on 2026-10-24
(sdlc-5xm): the backfill writes to bd. Each clause's "so that" was added
on 2026-11-03 (sdlc-7kzn).*

## How to iterate toward this

1. **Title the done state,** within the length `title.md` sets: "engine reads an
   epic's charter from bd metadata, not its body", not "Add metadata support".
2. **Name the requirement.** Every clause follows from a line in `Meets:`;
   a clause that follows from none is a sign the epic is missing a
   requirement or the clause is scope creep.
3. **Move every guess into Givens.** Read the body as a stranger: each
   fact you would need that the repo does not state is a bullet. None, no
   heading.
4. **Every clause names what is seen and fails while the feature is off.**
   A grep that finds nothing, a test that is red today; never "X works".
   It ends in "so that …", naming the North Star measure it moves.
5. **Say how it fails safe.** Work that writes a file or a store gets one
   clause starting `Fails safe:`: what a failed run leaves, tested over one
   table of failure inputs.

Then hand the bead alone to a fresh session. It should write the tests
without asking what the plan was.

---

**engine reads an epic's charter from bd metadata, not its body**

## Goal

The engine finds an epic's charter in bd metadata, so no word in a bead's body or comments steers it (epic sdlc-4na, R24).

North Star measure: changes are high quality and need no follow-up fix.
Meets: sdlc-4na R24.

Not: removing the charter line from the epic template or recipes (sibling "task, epic and bug recipes write terse beads for Claude"); editing existing epic bodies.

## Givens

- bd 1.3: `bd create --metadata '{"k":"v"}'`; `bd update --set-metadata k=v`. Metadata values may be any JSON; read `charter` as a string.
- `bead` (cmd/sdlc/bd.go) lacks the metadata object `bd list --json` prints; add it.
- `repoEpics` (cmd/sdlc/inflight.go) counts an epic as chartered by a regex over its body; it is to read metadata `charter` instead, and the regex goes.
- The learn step (`state.next`, cmd/sdlc/next.go) reads a `Spec:` line; it is to say always: open the epic's requirements as a PR to SPEC.md for dk when SPEC.md does not hold them yet, then close it. `checkPrompt` (cmd/sdlc/sweep.go) says the same; the checker judges from the epic body and SPEC.md.
- `asks` and the plan step it drives (next.go) read words in the newest comment, which R24 forbids; delete them. A question reaches dk as a needs-dk bead (SPEC.md R6).
- sdlc-4na already has metadata `charter` and `decision`. sdlc-4wx, sdlc-auh and sdlc-v0s have none; sdlc-v0s says its charter is none, so it stays uncharted. Backfill each open epic in each bd repo under ~/Projects/dk whose body names a charter nug and whose metadata has none: `bd -C <repo> update <epic> --set-metadata charter=<id>`; the PR lists each one.
- "The banner still shows an epic's charter" (epic AC) means: `sdlc inflight` names /sdlc:task or sdlc for a chartered epic, not /sdlc:charter. Nothing else in the engine reads the charter.
- No session writes handoffs any more (comment on `comment`, bd.go). `--outcomes` reads old ones; R24 allows that.
- The inflight scenario test (cmd/sdlc/scenario_test.go) sets the charter in the body; change it to set metadata.

## Acceptance Criteria

A grep for the Charter line and the Spec line over cmd/sdlc/*.go finds nothing outside tests, so that changes need no follow-up fix: no word in a body steers the engine.
A scenario test shows sdlc inflight naming /sdlc:task for an epic with metadata charter and no Charter line, and /sdlc:charter for one whose body has a Charter line but no metadata, so that a session starts the right work without dk restating it.
A next test shows the learn step names opening the epic's requirements as a PR to SPEC.md, for an epic whose body has no Spec line, so that dk can hold the whole system in mind: SPEC.md gains each epic's rules.
grep -n 'func asks' cmd/sdlc/*.go finds nothing, and a next test shows an epic whose last comment ends in ? gets the step it would get with no comment, so that changes need no follow-up fix: a comment cannot steer the next step.
The PR lists each epic it backfilled, by repo, with its charter id, so that dk is asked only for decisions that need him: he checks a list, not each repo.
Fails safe: the backfill never replaces an epic's charter metadata; one table test over an epic with a charter, one with none and one whose body names no nug shows each left as it was or given the named charter, so that changes need no follow-up fix: no charter is lost.
