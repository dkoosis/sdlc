---
name: inquiry
description: Writes an inquiry: what is known, what is undecided, and the question that would settle it. Use when an idea needs shaping before anyone can plan it.
---

Stored in the vault as a nug of kind `reference/inquiry`: the file
`index.md` in a folder `inquiries/<slug>/`, placed with what it serves
(beside the project's notes when it serves one project, else beside its
client or area). Its research runs sit in the same folder. Name the inquiry
and each run by nug id, never by path. The template is `assets/template.md`;
the exemplar is `references/exemplar.md`.

1. **Frame.** Check it is not already open:
   `mnemd recall --kind reference/inquiry <words>`. A hit is the inquiry:
   carry on from the step it reached, and never overwrite it. Otherwise make
   the slug (lowercase, hyphens), copy `assets/template.md` from its `---`
   line down into `inquiries/<slug>/index.md`, set the title,
   `status: exploring` and today's date, and run `mnemd index` to give it an
   id. Fill **Question**: the one question that, answered, lets someone plan.
   Number its faces if it has several. Fill **What dk cares about** from dk.
2. **Research.** Park each research run (a survey, an experiment) as its own
   note in the folder, named for what it found; run `mnemd index` and cite
   it by nug id in **Map**. Never paste a run into the inquiry.
3. **Distill.** When runs have piled up, or dk asks, fold them in: rewrite
   **Current thinking** to what is known now, not how we got there, and
   **Open questions** to what is undecided, the most blocking first. Note a
   turned question in **Reframings**. Rewrite, never append; an empty
   section stays empty. Set `last_distilled` to today, and
   `status: converging` once the open questions narrow.
4. **Conclude.** Record each settled question with `/sdlc:decision` and link
   its nug id from **Decisions**. When the root question is settled, set
   `status: decided` and say in **Next** what gets planned: a brief
   (`/sdlc:brief`) or nothing.
