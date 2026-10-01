---
name: inquiry
description: Writes an inquiry: what is known, what is undecided, and the question that would settle it. Use when an idea needs shaping before anyone can plan it.
---

Stored in the vault as `<vault>/Inquiries/<slug>/Brief.md`, with its source
material beside it in the same folder (the vault is `$SDLC_VAULT`, default
`~/nugbases/dk`). The template is `assets/template.md`; the exemplar is
`references/exemplar.md`.

1. Name the topic and make its slug: lowercase, hyphens. If
   `Inquiries/<slug>/Brief.md` exists, open it and carry on from step 3;
   never overwrite a Brief.
2. Copy `assets/template.md` from its `---` line down into the new Brief.
   Set the title, `status: exploring` and today's date.
3. Fill **Question** first: the one question that, answered, lets someone
   plan. Number its faces if it has several.
4. Fill **Current thinking** with what is known now, not how we got there,
   and **Open questions** with what is undecided, the most blocking first.
   Fill the other sections as they earn content; an empty section stays
   empty.
5. Park research in the folder and point to it from **Map**.
6. When a question is settled, record it with `/sdlc:decision` and link the
   nug from **Decisions**. When the root question is settled, set
   `status: decided` and say in **Next** what gets planned: an epic
   (`/sdlc:epic`) or nothing.
