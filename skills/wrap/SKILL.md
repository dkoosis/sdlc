---
name: wrap
description: Ends a session: checks the epic still serves the North Star, notes what was added and removed, and writes the handoff. Use at the end of every session.
---

Run `bin/sdlc wrap`. It prints what the session changed since the epic's
last handoff (bd lint on the open beads, test and file counts, tools that
failed, lines added and removed in skills and rule files). It also tidies:
it deletes branches whose PR is merged or whose upstream is gone, removes
worktrees, moves main to origin/main and runs `loto doctor -repair`, one
line per thing removed. Work not on GitHub (changes, a stash, an unpushed
branch) it keeps and names, and it refuses the handoff until you save it;
`--drop` writes the handoff anyway, only when dk said to drop that work.
Read it, then answer two questions:

1. What was added, and what was removed or refused? If something was added
   and nothing removed, say why it earns its place.
2. Does the epic still serve the North Star? Name the measure it moves.

Then write the handoff:

    bin/sdlc wrap --where "…" --added "…" --aligned "…" --next "…"

`--where` says what landed and where things stand; for anything that can
change after you post it, give the command that shows it, not the claim.
wrap refuses while `--where`, `--added` or `--aligned` is blank. The next
banner shows the handoff. The exemplar is `references/exemplar.md`.
