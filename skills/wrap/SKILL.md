---
name: wrap
disable-model-invocation: true
description: Reviews what a session changed, through five lenses, and checks the epic still serves the North Star. Use when dk asks to wrap a session.
---

Run `sdlc wrap`. It prints what this session changed, from commands and
not memory, counted from the session's start in its transcript, then each
review escape since the last wrap, with who reviewed the PR it escaped. Answer
each as the step wrap prints says: a kind a line in
`skills/review/references/findings.md` already names gets a hard stop or a
sharper example on that line, not a wider line; only a new kind gets a line,
within the file's 1,000-word cap. A lint rule, a ship refusal or a new line
comes only while `sdlc --outcomes` shows rework at 4 of the last 50 PRs or
less; above that, a hard stop is a test that fails on that escape, and a
new kind gets one.

In a nugbase (the working directory holds `.mnemd/`), run two lints next,
at wrap time: `mnemd lint` on the whole vault, and
`mnemd lint --session "$CLAUDE_CODE_SESSION_ID"` on the nugs this session
wrote through mnemd. Also run `mnemd lint <id>...` on each nug the session
wrote with Write or Edit, which the session ledger misses. Report counts
from those runs alone, never an earlier run, and say which findings fall on
this session's nugs. Fix what they find. The vault has no CI, so wrap is
where its drift is caught.

Open a task list (TaskCreate) with one item per lens, each carrying its
sentence:

- **Bloat:** delete what no one asked for and nothing needs, like extra flags, fields, helpers, tests that restate the code, or tasks split off that could have been one.
- **Friction:** remove any new step, prompt, hold, or wait a person or agent now has to get through, unless it blocks a failure that has actually happened.
- **Complication:** replace any new mechanism with the simpler thing that does the same job, or with a fix at the cause.
- **Confusion:** make each name, rule, and switch say what it does, where the next session will see it. Remove anything that now has two names, two homes, or a hidden off switch.
- **Chaos:** clear stray state (locks, backups, half-done tasks), so one place holds the truth about what stands. Stop (TaskStop) every background task the session started that is no longer working: monitors, shells, agents. For each process `sdlc wrap` prints as "still running", stop it, or tell dk why it runs on.

For each change wrap listed, apply the five lenses and say keep, simplify
or delete, with one reason; then do it. A line added to always-on context
is listed, not refused. dk reads an `AGENTS.md` line after merge, in the
weekly digest of rule changes in his review queue (R12); that digest skips
`CLAUDE.md` and `.claude/rules`, so name each line added there in the reply.
Then tell dk, in a few lines:

1. What was added, and what was removed or refused?
2. Does the epic still serve the North Star? Name the measure it moves. Do its beads add up to its goal? Is any bead under it deferred with no date or owner? Close it or date it.

An epic you propose that waits on dk's yes goes in bd before the reply:
the epic, with its goal, and one `needs-dk` child asking him to open it.
The banner reads bd, not the recap, so only then does its Next name it.

These lines become the recap the next banner shows, read by someone who
sees only the banner: no "above", "below" or "the questions"; name each
thing by its id, or by the words the banner shows.
