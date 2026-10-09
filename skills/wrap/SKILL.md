---
name: wrap
description: Ends a session: checks the epic still serves the North Star, notes what was added and removed, and writes the handoff. Use at the end of every session.
---

Run `bin/sdlc wrap`. It prints what the session changed since the epic's
last handoff, from commands and not memory: bd lint on the open beads, test
and file counts, tools that failed, then every change under its group: Go
functions added, tests added, each line added to always-on context, hook and
settings files, beads opened, PRs opened or merged. It also tidies: it
deletes branches whose PR is merged or whose upstream is gone, removes
worktrees, moves main to origin/main and runs `loto doctor -repair`, one
line per thing removed. Work not on GitHub (changes, a stash, an unpushed
branch) it keeps and names, and it refuses the handoff until you save it;
`--drop` writes the handoff anyway, only when dk said to drop that work.
With no epic in progress, wrap writes the handoff on the bead that closed
last, whatever its type, and the next banner names its `--next` as the next
step; answer the alignment question for that work. With no bead closed
either, wrap only tidies: tell dk what changed and stop.

Open a task list (TaskCreate) with one item per lens, each carrying its
sentence, then one for the handoff:

- **Bloat:** delete what no one asked for and nothing needs, like extra flags, fields, helpers, tests that restate the code, or tasks split off that could have been one.
- **Friction:** remove any new step, prompt, hold, or wait a person or agent now has to get through, unless it blocks a failure that has actually happened.
- **Complication:** replace any new mechanism with the simpler thing that does the same job, or with a fix at the cause.
- **Confusion:** make each name, rule, and switch say what it does, where the next session will see it. Remove anything that now has two names, two homes, or a hidden off switch.
- **Chaos:** clear stray state (branches, worktrees, locks, backups, half-done tasks), so one place holds the truth about what stands.

For each change wrap listed, apply the five lenses and say keep, simplify
or delete, with one reason; then do it. wrap's tidy does most of Chaos. A
line added to always-on context is listed, not refused: dk says yes or no
when he reviews its PR. Then answer two questions:

1. What was added, and what was removed or refused?
2. Does the epic still serve the North Star? Name the measure it moves. Do its beads add up to its goal?

Then write the handoff:

    bin/sdlc wrap --where '…' --added '…' --aligned '…' --next '…'

When wrap's `stage:` line shows a move, wrap records it on the epic with
its reason as it writes the handoff.

The handoff holds only what bd and git cannot show: what dk decided, what
was refused and why. Merged PRs, closed beads and counts are already there.
`--where` says where things stand, and only what this session saw; mark
anything assumed as assumed, since the next session will not check it. For
anything that can change after you post it, give the command that shows it,
not the claim. wrap refuses while
`--where`, `--added` or `--aligned` is blank, and refuses an answer over 40
words. The next banner shows the handoff, one line per answer; the whole
comment stays readable with `bd comments <bead>`. The exemplar is
`references/exemplar.md`.
