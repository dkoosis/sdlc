---
name: pin
description: Pins a spark: a one-line idea or observation, captured so it is not lost and not acted on now. Use when something worth remembering comes up mid-task.
---

Stored as a nug in the nugbase, kind `reference/pin`. The exemplar is
`references/exemplar.md`.

1. Name the spark: a few words a reader understands cold, with no "this" or
   "that" pointing back into the session.
2. Write the body, in this order:
   - one open task whose text is the name: `- [ ] <name>`. Exactly one: a pin
     is one spark. Obsidian lists every open pin with `task-todo:.`; dk ticks
     the box when the pin is shaped or dropped;
   - the spark in the words it arrived in, quoted;
   - `Context:` what prompted it (the repo, the bead, the file).
3. Capture it (`mnemd` writes to `$MNEMD_NUGBASE`; the `--` keeps the
   body's leading dash from reading as a flag):

       mnemd capture --kind reference/pin -- "- [ ] <name>

       > \"<the words>\"

       Context: <what prompted it>"

4. Say `pinned: <id>` in one line and go back to the work in hand. A pin is
   not acted on now.
5. A pin is triaged at the start of dk's day: the prompt is `/morning` and
   the home page (nug b6bf58fc0339). It leaves by one exit:
   - a bead in the repo it concerns (`/sdlc:bug` or `/sdlc:task`);
   - an inquiry (`/sdlc:inquiry`);
   - a decision (`/sdlc:decision`);
   - a mnemd intention, when it is a lesson for agents;
   - dropped.

   Whichever exit, tick its box, so `task-todo:.` lists only pins not yet
   triaged.
