---
name: north-star
description: Writes the project's North Star in three parts, a headline, a paragraph and three to seven measures, each measure pointing in a direction. Use when a project has no North Star, or its goal has changed.
---

Stored in the vault, not the repo, as a nug of kind `project/north-star` whose
`project` is the repo's name; `sdlc` finds it through mnemd by those two. The
exemplar is `references/exemplar.md`.

A North Star has three parts, in this order:

- **the headline**: one sentence of purpose on a line that starts with `★`;
- **one paragraph** under it, which says what the headline's words mean;
- **three to seven measures**, each with a definition, a unit and a direction.
  A measure may be a **limit**: a line that can stop work and cannot justify
  it, such as cost or lead time. Its goal is "no worse", and `sdlc health`
  reads its line with the prefix `limit: `, says when it worsens sharply and
  never names it the worst measure to start work on.

1. Read the exemplar. It is those three parts and nothing else, not a
   description of the project.
2. Write the headline on the `★` line. The banner shows that line at the start
   of every session, and the paragraph under it.
3. Write the paragraph. It says what the headline's words mean: the standard
   they set and where care is spent. It holds no rules and no description of
   the project; a rule belongs in the repo's spec.
4. Write three to seven measures, as the exemplar's table. Each has a
   definition, a unit and a direction; mark a limit as such in its
   definition. Write nothing else.
5. Show dk the draft. It steers every session, so it is dk's to approve;
   once dk has, write it with

       mnemd capture --kind project/north-star --meta "name=<Repo> North Star" \
         --meta project=<repo> < north-star.md

   or, when it has changed, `mnemd correct` its nug.
6. Run `sdlc`: the banner's first line is the new headline.

## Draft from the repo

When the repo has no North Star and dk is not here to write one (the banner's
Next says "North Star is missing"), draft one:

1. Read the README, the code's layout, recent commits and the beads. Write the
   headline, paragraph and measures as steps 1 to 4 above, for what the repo
   is evidently for.
2. Mark it a draft: `status: draft` in the nug's frontmatter and
   `DRAFT, awaiting dk` after the `★` headline. Capture it as in step 5.
3. File the bead the banner will name until it closes:

       bd create "dk weighs in on the drafted North Star" --type task --labels needs-dk \
         --description "Draft: <nug link>. Approve, edit or replace it; then remove the DRAFT marks and close this."

Until that bead closes, the banner's Next reads "North Star is a DRAFT awaiting
dk".
