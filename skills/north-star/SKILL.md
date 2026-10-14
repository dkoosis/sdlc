---
name: north-star
description: Writes the project's North Star, its goal and measures. The goal is one headline, and each measure it moves points in a direction. Use when a project has no North Star, or its goal has changed.
---

Stored in the vault, not the repo, as a nug of kind `project/north-star` whose
`project` is the repo's name; `sdlc` finds it through mnemd by those two. The
exemplar is `references/exemplar.md`.

1. Read the exemplar. It is a headline and its measures, about 15 lines, not a
   description of the project.
2. Write one sentence of purpose on a line that starts with `★`. The banner
   shows that line at the start of every session.
3. Write about five measures. Each names a direction (decreases, without dk
   restating), not a number.
4. Write nothing else: no rules, no description. A rule belongs in the repo's
   spec.
5. Show dk the draft. It steers every session, so it is dk's to approve;
   once dk has, write it with

       mnemd capture --kind project/north-star --meta "name=<Repo> North Star" \
         --meta project=<repo> < north-star.md

   or, when it has changed, `mnemd correct` its nug.
6. Run `sdlc`: the banner's first line is the new headline.
