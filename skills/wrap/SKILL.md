---
name: wrap
disable-model-invocation: true
description: Reviews what a session changed, through five lenses, fixes the costliest cause of how it went, and writes the recap the next banner shows. Use when dk asks to wrap a session.
---

Run `sdlc wrap`. It prints what this session changed, from commands and
not memory, counted from the session's start in its transcript, and ends
with how the session went, measured from that transcript. Review
escapes, `bd lint`, `mnemd lint` on the whole vault and the epic check need
no session: the nightly `sdlc health` run does them and files what it finds
as beads.

In a nugbase (the working directory holds `.mnemd/`), lint what this
session wrote, at wrap time: `mnemd lint --session "$CLAUDE_CODE_SESSION_ID"`
on the nugs it wrote through mnemd, and `mnemd lint <id>...` on each nug it
wrote with Write or Edit, which the session ledger misses. Report counts
from those runs alone, never an earlier run. Fix what they find.

Open a task list (TaskCreate) with one item per lens, titled with the
lens's name and first sentence, word for word. The list is a checklist
for this session, not tracked work, so `bd prime`'s ban on TaskCreate does
not apply to it; anything that outlives the session goes in bd.

- **Bloat:** delete what no one asked for and nothing needs, like extra flags, fields, helpers, tests that restate the code, or tasks split off that could have been one.
- **Friction:** remove any new step, prompt, hold, or wait a person or agent now has to get through, unless it blocks a failure that has actually happened.
- **Complication:** replace any new mechanism with the simpler thing that does the same job, or with a fix at the cause.
- **Confusion:** make names and wording clear and accurate to a first-time reader. Give each thing one name and one home.
- **Chaos:** clear stray state (locks, backups, half-done tasks), so one place holds the truth about what stands. Stop (TaskStop) every background task the session started that is no longer working: monitors, shells, agents. For each process `sdlc wrap` prints as "still running", stop it, or tell dk why it runs on.

For each change wrap listed, apply the five lenses and say keep, simplify
or delete, with one reason; then do it. A line added to always-on context
is listed, not refused. dk reads an `AGENTS.md` line after merge, in the
weekly digest of rule changes in his review queue (R12); that digest skips
`CLAUDE.md` and, in a repo with `.claude/rules`, the files there, so name
each line added to either in the reply.
Then tell dk, in a few lines, what was added, and what was removed or refused.

Then read the "how the session went" block: context size and what filled
it, failed calls, hook refusals and repeated calls. Add dk's corrections in
this session, and name the one cause that cost the most. Fix it at the
cause, removing or shortening something before adding a rule. When it is
too big for this session, search the beads not closed (`bd search <words>
--status open,in_progress,blocked,deferred`) and file one only if none
covers it. Tell dk in one line. When nothing cost much, say so and change
nothing.

An epic you propose that waits on dk's yes goes in bd before the reply:
the epic, with its goal, and one `needs-dk` child asking him to open it.
The banner reads bd, not the recap, so only then does its Next name it.

These lines become the recap the next banner shows, read by someone who
sees only the banner: no "above", "below" or "the questions"; name each
thing by its id, or by the words the banner shows.
