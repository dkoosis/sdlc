# Exemplar: a task bead (sdlc-4na.1)

**Why this one:** it is written for Claude and nothing else. The Goal says
what is true when it is done and which epic it serves; `North Star
measure:` names what it moves; `Not:` names the sibling that does the
rest; `Source:` says whose decision it is; each Given is a fact the repo
did not state; each acceptance criterion is one plain sentence naming what
anyone will see. It shipped as sdlc PR 226 without a question back to dk.

*Source: sdlc bead sdlc-4na.1, recast to the shape of R22 on 2026-10-18
(decision cd3e1d8d4f05: the body is for Claude, the title for dk): its
What bullets became Givens, and its fields stand one a line. The Fails
safe criterion was added on 2026-10-24 (sdlc-5xm): the backfill writes to
bd. On 2026-11-15 each criterion lost the "so that" and the source it had
carried since 2026-11-03: the why is the Goal's, said once, and the source
is one field.*

## How to iterate toward this

1. **Title the done state,** within the length `title.md` sets: "engine reads an
   epic's charter from bd metadata, not its body", not "Add metadata support".
2. **Move every guess into Givens.** Read the body as a stranger: each
   fact you would need that the repo does not state is a bullet. None, no
   heading.
3. **Each criterion is a sentence a builder can check.** A grep that finds
   nothing, a test that is red today; never "X works". One thing a line,
   and nothing about why: the Goal says that.
4. **Say how it fails safe.** Work that writes a file or a store gets one
   criterion starting `Fails safe:`: what a failed run leaves, shown by one
   table of failure inputs.
5. **Write the lines a person reads on their own,** for that person, and
   let a fresh subagent paraphrase them before dk sees them. This bead
   adds none; sdlc-6oce.8's section, in its body after the Givens, reads:

       ## Lines dk reads

       Health prints one line for each loop it stops:

       - "Stopped a loop waiting on pid 55584: that job finished."
       - "Stopped a loop waiting on /tmp/cache-ship.out: its session closed."
       - "Stopped a duplicate loop waiting on the checks of PR #612."

       Golden: `cmd/sdlc/testdata/health-loop-stops.golden`

   Its criterion points at them and does not quote them again: "For each
   loop it stops, health prints the matching line from Lines dk reads,
   naming what the loop waited on."

Then hand the bead alone to a fresh session. It should write the tests
without asking what the plan was.

---

**engine reads an epic's charter from bd metadata, not its body**

## Goal

The engine finds an epic's charter in bd metadata, so no word in a bead's body or comments steers it (epic sdlc-4na).

North Star measure: rework.

Not: removing the charter line from the epic template or recipes (sibling "task, epic and bug recipes write terse beads for Claude"); editing existing epic bodies.

Source: dk: 64b6e48bae96 (the epic's charter).

## Givens

- bd 1.3: `bd create --metadata '{"k":"v"}'`; `bd update --set-metadata k=v`. Metadata values may be any JSON; read `charter` as a string.
- `bead` (cmd/sdlc/bd.go) lacks the metadata object `bd list --json` prints; add it.
- `repoEpics` (cmd/sdlc) counts an epic as chartered by a regex over its body; it is to read metadata `charter` instead, and the regex goes.
- The learn step (`state.next`, cmd/sdlc/next.go) reads a `Spec:` line; it is to say always: open the epic's requirements as a PR to SPEC.md for dk when SPEC.md does not hold them yet, then close it. `checkPrompt` (cmd/sdlc/sweep.go) says the same; the checker judges from the epic body and SPEC.md.
- `asks` and the plan step it drives (next.go) read words in the newest comment, which R24 forbids; delete them. A question reaches dk as a needs-dk bead (SPEC.md R6).
- sdlc-4na already has metadata `charter` and `decision`. sdlc-4wx, sdlc-auh and sdlc-v0s have none; sdlc-v0s says its charter is none, so it stays uncharted. Backfill each open epic in each bd repo under ~/Projects/dk whose body names a charter nug and whose metadata has none: `bd -C <repo> update <epic> --set-metadata charter=<id>`; the PR lists each one.
- "The banner still shows an epic's charter" (epic AC) means: the banner names /sdlc:task or sdlc for a chartered epic, not /sdlc:charter. Nothing else in the engine reads the charter.
- No session writes handoffs any more (comment on `comment`, bd.go). `--outcomes` reads old ones; R24 allows that.
- The epic-list scenario test (cmd/sdlc/scenario_sweep_triage_test.go) sets the charter in the body; change it to set metadata.

## Acceptance Criteria

A grep for the Charter line and the Spec line over cmd/sdlc/*.go finds nothing outside tests.
A scenario test shows the banner naming /sdlc:task for an epic with metadata charter and no Charter line, and /sdlc:charter for one whose body has a Charter line but no metadata.
A next test shows the learn step says to open the epic's requirements as a PR to SPEC.md, for an epic whose body has no Spec line.
grep -n 'func asks' cmd/sdlc/*.go finds nothing.
A next test shows an epic whose last comment ends in ? gets the step it would get with no comment.
The PR lists each epic it backfilled, by repo, with its charter id.
Fails safe: the backfill never replaces an epic's charter. A table test over an epic with a charter, one with none and one whose body names no nug shows each kept as it was or given the named charter.

---

# Exemplar: a bet bead (mnemd mn-oyt0.15)

**Why this one:** a session that knows nothing of the trial can settle it
on the day it is due. The date is the defer; the metadata says what to run,
what it read before and what holds the bet; the Bet section says what
change is on trial, how to undo it and the step for each outcome. Its
baseline was never read, so it says so rather than guess one. Backfilled
on 2026-12-08 (sdlc-jg91.3).

**the save-lessons nudge's verdict from remind-save-lessons.py --count is on mn-oyt0, and the nudge is kept or removed**

Label: `bet` · deferred until 2026-12-15

Metadata:

- replay: `python3 ~/.claude/hooks/remind-save-lessons.py --count --days 14`
- baseline: not read
- expected: the reminded arm's notes used by a later session beat the held-out arm's

## Goal

Fourteen or more days after remind-save-lessons.py was installed (#1214, 2026-12-01), read its --count, post the readout as a dated comment on mn-oyt0, and give the nudge (R59) its verdict: if the reminded arm's notes that a later session used beat the held-out arm's, the nudge goes to every main session; else the hook is removed. Follows mn-oyt0.1, which built the trial; mn-oyt0.10 does the same for the saved-notes carrier trial (R60).

North Star measure: dk and his agents do not repeat mistakes which were solved and captured by prior experience.
Not: the carrier trial (mn-oyt0.10); deciding what Claude saves.
Source: mn-oyt0's acceptance criterion that reads the nudge's verdict from --count at least 14 days after the hook ships; found missing by sdlc health, 2026-12-03 (mn-9i3a.35).

## Bet

Change: the save-lessons nudge, remind-save-lessons.py on half of sessions (mn-oyt0.1, PR #1214); undo: remove the hook and run make install-hooks.
On held: post the readout as a dated comment on mn-oyt0 and run the nudge in every main session.
On not held: post the readout as a dated comment on mn-oyt0 saying the reminded arm did not beat held-out, and remove the hook.
On not read: defer once more with the reason in a dated comment; if it is still not read then, remove the hook.

## Acceptance Criteria

A dated comment on mn-oyt0 gives each arm's sessions, reminders, notes written and notes a later session used, from remind-save-lessons.py --count over at least 14 days.
The nudge runs in every main session, or the hook is removed and the comment says the reminded arm did not beat held-out.
