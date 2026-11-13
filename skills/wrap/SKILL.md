---
name: wrap
disable-model-invocation: true
description: Reviews what a session changed, through five lenses, and checks the epic still serves the North Star. Use when dk asks to wrap a session.
---

Run `sdlc wrap`. It prints what this session changed, from commands and
not memory, counted from the session's start in its transcript: bd lint on
the epic's open beads, then every change under its group: Go functions
added, tests added, each line added to always-on context, hook and settings
files, beads opened, PRs opened or merged. Then each review escape since the
last wrap, listed this once, with who reviewed the PR it escaped: when no line
in `skills/review/references/findings.md` names its kind, widen the line it fits or add one, within the file's 1,000-word cap, as the step wrap prints says.

In a nugbase (the working directory holds `.mnemd/`), run `/nuglint` next
and fix what it finds. The vault has no CI, so wrap is where its drift is
caught.

Open a task list (TaskCreate) with one item per lens, each carrying its
sentence:

- **Bloat:** delete what no one asked for and nothing needs, like extra flags, fields, helpers, tests that restate the code, or tasks split off that could have been one.
- **Friction:** remove any new step, prompt, hold, or wait a person or agent now has to get through, unless it blocks a failure that has actually happened.
- **Complication:** replace any new mechanism with the simpler thing that does the same job, or with a fix at the cause.
- **Confusion:** make each name, rule, and switch say what it does, where the next session will see it. Remove anything that now has two names, two homes, or a hidden off switch.
- **Chaos:** clear stray state (locks, backups, half-done tasks), so one place holds the truth about what stands. Stop (TaskStop) every background task the session started that is no longer working: monitors, shells, agents. For each process `sdlc wrap` prints as "still running", stop it, or tell dk why it runs on. dk goes from wrap to `/quit`, which warns about each one left running (2026-10-29).

For each change wrap listed, apply the five lenses and say keep, simplify
or delete, with one reason; then do it. A line added to always-on context
is listed, not refused: dk says yes or no when he reviews its PR. Then tell
dk, in a few lines:

1. What was added, and what was removed or refused?
2. Does the epic still serve the North Star? Name the measure it moves. Do its beads add up to its goal? Is any bead under it deferred with no date or owner? Close it or date it.

An epic you propose that waits on dk's yes goes in bd before the reply:
the epic, with its goal, and one `needs-dk` child asking him to open it.
The banner reads bd, not the recap, so only then does its Next name it.

These lines become the recap the next banner shows, read by someone who
sees only the banner: no "above", "below" or "the questions"; name each
thing by its id, or by the words the banner shows.
