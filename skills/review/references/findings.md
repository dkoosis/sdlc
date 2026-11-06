# Kinds of bug earlier reviews missed

One kind of bug per line. Stay within 1,000 words: widen the line a new escape
fits, or add one, merging or cutting to make room. A fix in sdlc that finds an
escape edits this file in that same PR; wrap catches the rest.

## State read wrongly

- A third state read as one of two.
- A failed read, miss or refusal taken as the answer, then acted on.
- A refused or partial write recorded as done.
- Presence asked by a proxy, like a branch held.
- State read from an error's wording, or one sentinel for every failure.
- A model's free text matched exactly, or its JSON missing the deciding field.
- Comparing values rounded for display.
- A running total labelled by its latest run's kind.
- A CLI wait that returns at once after a write.
- The first match in an unordered slice where the rule wants the extreme.
- A format's special case: `+++ /dev/null` for a deletion.

## Old snapshots, ordering and processes

- A read taken before a loop, prompt or claim, trusted after; an update to the row as it now is.
- A write by key or check-then-insert the database leaves unguarded.
- A check that discards what it read.
- A state shown and never written back; one value with two writers; printing one string, recording another.
- A model check that forgets its last verdict, or refuses forever.
- A step reported or run before what it depends on.
- A fixed time limit on growing work; a child watched only by total time; a human step in a call the host can cut.
- A child process in the caller's group, never waited on, or outliving its hold.
- A gate that varies with machine load or network latency.
- Re-running a suite for a figure CI already recorded.

## Half-done work and other people's edits

- An error-path cleanup that destroys earlier work, or handles one of two copies.
- A retry, resume record or staleness gate that misreads a half-done write.
- An optional step's error reported as the whole write failing.
- An early exit that resets others' state or skips a needed side effect; a second path skipping a step the first takes.
- A generated file overwritten without checking it holds the tool's last write.
- A cleanup by one rule that drops what another needs; a schema rebuild that erases a table.

## A rule or a fix that reaches too little

- A fix at one site where the flaw reaches peers, upstream, or a whole class.
- A switch whose default is the action, not the hold; a gate missing a state GitHub enforces.
- A fallback dropping a required step when every option is out.
- A check that warns where it should refuse, or refuses its own use case; a skip flag where no person's answer is proven.
- A guard that trusts a variable's source: a failed `mktemp` empties `$tmp`.
- A safety check in a step the path skips.
- A search over one of two lists an event lands in; a rollup one level deep.
- A rule run on names or words the structure or language fixes.
- Identity by position or a reused key; a key coarser than its owner; a lookup tied to one harness, host or local copy.
- A replay that filters input unlike the code it replays; blaming lines every release rewrites.
- A path that never asks which repo it is in, or hard-codes the tool's own.
- A readiness check that reads local settings, not what the far side knows.

## Tests that prove less than they seem to

- A test that sleeps, then checks a process is gone.
- A new guard ahead of the step an old test checks, so it passes on the refusal.
- A changed rule whose old expectation lives in tests the PR's CI skips.
- A test of the value, not the effect: the href, not the click; a fake ignoring the real key; skipping the library's schema check.

## Input, formats and built files

- The wrong escaper for the context; a raw value in a quoted scalar.
- User text as a bare argument to a flag-parsing command, with no `--`.
- An unquoted shell path; `$([[ -f x ]] && …)` under `set -e`.
- A hand-written scanner where a parser exists, or knowing one layout; a format's syntax read as one scalar.
- A schema or lint rule that admits a shape no writer produces.
- A count with no lower bound; an escape missing the escape character.
- A check on the resolved path, missing the symlink it should refuse.
- A prefix skip list that misses cases; a summary taken from a heading.
- A built file the format never looks for or lists.
- A thing reached by path or an unopenable scheme, not its stable id; state migrated field by field.

## Words that reach a person

- A stop that sends the user to a person, gives a fix they cannot make, or omits the cause.
- "Watch" where the next step is an action; a needless restart; a startup dropping tools its own fix needs.
- A warning on "no data to compare"; one warnings list for the log and the person.
- A claim or help line a change made false.
- A printed step naming another repo's file, not where to edit it.
- A fixed-width clip that cuts the point off the end.
- One layer's error shown as another's: a nug page saying "issue not found".
- The project's term replaced at some sites only.
- A status shown passing for a check that did not run.
- A decorative card that looks like a button.
