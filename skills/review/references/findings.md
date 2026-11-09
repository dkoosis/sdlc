# Kinds of bug earlier reviews missed

One kind per line, within 1,000 words: widen or add a line, merging for
room. An escape's sdlc fix edits this in its PR; wrap catches the rest.

## State read wrongly

- A third state read as one of two; a missing record refused, not created.
- A failed read, miss, refusal or blank reply acted on as the answer; a refused write read as done, a partial one as unsent.
- Presence asked by a proxy key; state read from an error's wording, or one sentinel for every failure.
- A model's free text matched exactly, or its JSON missing the deciding field.
- Comparing values rounded for display; a running total labelled by its latest run's kind.
- A CLI wait returning at once after writing.
- The first match in an unordered slice, not the extreme; one entry per install read as one per name.
- A format's special case: `+++ /dev/null` for a deletion; JSON unlike its Go type.

## Old snapshots, ordering and processes

- A read before a loop, prompt or claim, trusted after; an update guarded on id alone.
- A write by key or check-then-insert the database leaves unguarded; a check discarding what it read.
- A state shown, never written back; one value with two writers or homes; printing one string, recording another.
- A model check forgetting its verdict, or refusing forever.
- A step reported or run before its dependency.
- A fixed time limit on growing work; a phase's timeout around the loop; a child watched only by total time; a human step in a call the host can cut; a gate varying with machine load or latency.
- A child left in the caller's group, unwaited, or outliving its hold.

## Half-done work and other people's edits

- An error-path cleanup destroying earlier work, or handling one of two copies.
- A retry, resume record or staleness gate misreading a half-done write.
- An optional step's error reported as total failure; an early exit resetting others' state or skipping a needed side effect.
- A generated file overwritten unchecked against the tool's last write; an "edited since" check on the body alone.
- A cleanup by one rule dropping what another needs; a schema rebuild erasing a table; undoing a recorded decision.

## A rule or a fix that reaches too little

- A fix at one site where the flaw reaches peers, upstream, or its class; a dropped output a reader still waits on.
- A switch or empty setting whose default is the action, not the hold: a blank key sent; a gate missing a state GitHub enforces.
- A cap per pass, not across them; a capped read taken as complete.
- A check that warns where it should refuse, or refuses its own use case; a skip flag where nothing proves a person answered.
- A guard trusting a variable's source: `$tmp` after a failed `mktemp`.
- A fallback or second path skipping a required step: a render, a safety check.
- Searching one of two lists an event lands in; a one-level rollup.
- A rule run on names or words the structure or language fixes.
- Identity by position or a reused key; a key coarser than its owner; an empty id meaning all; a lookup tied to one harness or copy.
- A figure gated by an unrelated switch; a replay filtering input unlike the code; blame on lines a release rewrites or a split moved.
- A path that never asks its repo, or hard-codes the tool's own; a readiness check of local settings ignoring the far side.

## Tests that prove less than they seem to

- A test that sleeps, then checks a process is gone; one reaching the real home or screen.
- A new guard making an old test pass on its refusal; a changed rule expected the old way in tests CI skips.
- A test of the value: the href, not the click; a fake ignoring the real key; skipping the library's schema check.

## Input, formats and built files

- The wrong escaper for the context; a raw value in a quoted scalar.
- User text to a flag-parsing command without `--`.
- An unquoted shell path or bare one under `nullglob`; `$([[ -f x ]] && …)` under `set -e`; a command or flag stock macOS lacks: `timeout`, GNU `sed -i`, `date -d`.
- A hand-written scanner where a parser exists, or knowing one layout; a format's syntax read as one scalar, or a list rebuilt from plain items.
- A secret written before its mode is set; a resolved-path check missing a symlink to refuse.
- A schema, rule or endpoint admitting a shape no client sends.
- A count with no lower bound; an escape missing the escape character; a prefix skip list missing cases.
- A built file the format never looks for or lists; a stale installed copy.
- A thing reached by path or an unopenable scheme, not its stable id; state migrated field by field.

## Words that reach a person

- A stop sending the user to a person, giving a fix they cannot make, or omitting the cause; a diagnosis where the fix is known.
- "Watch" where the next step is an action; every cause treated alike; a needless restart; a startup dropping tools its own fix needs.
- A warning on no data; one warnings list for log and person; a failure reaching only a log.
- A claim or help line a change made false; a term replaced at some sites only.
- A fixed-width clip cutting the point; nanoseconds printed.
- One layer's error shown as another's; one flow's words in another; raw internals shown to a person.
- A status passing for a check that never ran, or claiming more than its source sees; a headline built from two inputs.
