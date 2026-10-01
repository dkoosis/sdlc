---
name: pin
description: Pins a spark: a one-line idea or observation, captured so it is not lost and not acted on now. Use when something worth remembering comes up mid-task.
---

Stored as a nug in the nugbase, kind `reference/pin`. The exemplar is
`references/exemplar.md`.

1. Write the spark as one line a reader understands cold: the idea in the
   words it arrived in, and what prompted it (the repo, the bead, the file).
2. Capture it (`mnemd` writes to `$MNEMD_NUGBASE`):

       mnemd capture --kind reference/pin "<the line>"

3. Say `pinned: <id>` in one line and go back to the work in hand. A pin is
   not acted on now. Shaping it later is an inquiry (`/sdlc:inquiry`).
