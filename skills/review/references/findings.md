# Kinds of bug earlier reviews missed

One kind of bug per line; incidents are in git history. Stay
within 1,000 words: widen the line a new escape fits, add one only if none
fits, and merge or cut to make room. A fix in sdlc does this in its own PR;
wrap does it for escapes fixed in other repos.

## State read wrongly

- A third state read as one of two.
- A failed read, miss or refusal taken as the answer, then acted on.
- A refused or partial write recorded as done.
- Presence asked by a proxy key.
- State read from an error's wording, or one sentinel for every failure.
- A model's answer trusted unchecked: free text matched exactly; JSON missing its deciding field.
- Comparing values rounded for display.
- A running total labelled by its latest run's kind.
- A CLI wait that returns at once after a write.
- The first match in an unordered slice where the rule wants the extreme.
- A format's special case: `+++ /dev/null` for a deletion.

## Old snapshots, ordering and processes

- A read taken before a loop, prompt or claim and trusted after it; an update applied to the row as it now is.
- A write by key or check-then-insert the database leaves unguarded.
- A check that discards what it read, so the caller can only drop the row.
- A state shown and never written back; one value with two writers.
- A model check with no memory of its last verdict, or free to refuse forever.
- A step reported, or a repair or skip run, before the step or gate it depends on.
- A time limit of the wrong shape: a fixed limit on growing work; a child watched only by total time.
- A child process in the caller's group, never waited on, or outliving its hold.
- A gate whose result depends on machine load or network latency.
- Re-running a suite for a figure CI already recorded.

## Half-done work and other people's edits

- An error-path cleanup that destroys earlier work, or handles one of two copies.
- A retry, resume record or staleness gate that misreads a half-done write.
- An optional step's error reported as the whole write failing.
- An early exit that resets state it does not own or skips a needed side effect; a second path that skips a step the first takes.
- A generated file rewritten with no check it still holds the tool's last write;.
- A cleanup by one rule that drops what another needs; a schema rebuild that erases a table.

## A rule or a fix that reaches too little

- A fix at one site where the flaw reaches its peers, its upstream cause, or a whole class.
- A switch whose default is the action, not the hold; a gate missing a state GitHub enforces.
- A fallback that drops a required step when every option is out.
- A check that warns where it should refuse, or refuses its own use case.
- A guard that trusts a variable's source: a failed `mktemp` empties `$tmp`.
- A safety check in a step the path skips.
- A search over one of two lists an event lands in; a rollup one level deep.
- A rule run on names or words the structure or language fixes.
- Identity by position or a reused key; a key coarser than its owner; a lookup tied to one harness, host or local copy.
- A replay that filters input unlike the code it replays.
- A path that never asks which repo it is in, or hard-codes the tool's own.
- A readiness check that reads local settings, not what the far side knows.

## Tests that prove less than they seem to

- A test that sleeps, then checks a process is gone.
- A new guard ahead of the step an old test checks, so it passes on the refusal.
- A changed rule whose old expectation lives in tests the PR's CI skips.
- A test of the value, not the effect: the href, not the click.

## Input, formats and built files

- The wrong escaper for the context; a raw value in a quoted scalar.
- User text as a bare argument to a command that reads flags, with no `--`.
- An unquoted shell path; `$([[ -f x ]] && …)` under `set -e`.
- A hand-written scanner where a parser exists, or one that knows one layout.
- A schema or lint rule that admits a shape no writer produces.
- A count with no lower bound; an escape that misses the escape character.
- A check on the resolved path, missing the symlink it should refuse.
- A prefix skip list that misses cases; a summary from a first line that is a heading.
- A built file where the format does not look.
- A thing reached by path or by a scheme the surface cannot open, where it has a stable id: obsidian:// in a console.

## Words that reach a person

- A stop that sends the user to a person or gives a fix they cannot make.
- "Watch" where the next step is an action.
- A warning on "no data to compare"; one warnings list for the log and the person.
- A claim or help line left standing after a change makes it false.
- A printed step naming another repo's file, not where to edit it.
- A fixed-width clip that cuts the point off the end.
- One layer's error shown as another's: a nug page saying "issue not found".
- The project's term replaced at some sites only.
- A status shown passing for a check that did not run,.
- A decorative card that looks like a button.
