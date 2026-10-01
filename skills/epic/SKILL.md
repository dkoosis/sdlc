---
name: epic
description: Writes an epic bead: a title naming the done state, the goal and the North Star measure it moves, and its success criteria. Use when a goal is too big for one bead.
---

Stored in bd as a bead of type epic; the whole body is its description. The
template is `assets/template.md`; the exemplar is `references/exemplar.md`.

1. Read the exemplar: its first half is the body to match. Read the
   project's North Star (`sdloop` prints its headline; the file is
   `<vault>/projects/<owner>/<repo>/NORTH_STAR.md`).
2. Synthesize; do not interview. Work from the conversation and the repo,
   even when the goal arrived as one line. A choice you make that is easy to
   change goes in Implementation Decisions, marked as yours. One that is
   hard to undo or spends money stays out of the body: after step 6, file
   it as a child question (`/dk:decision`, step 3).
3. Choose the seam the tests will stand on before writing anything else: an
   existing seam before a new one, the highest one possible, one if it can
   be one.
4. Fill `assets/template.md`, every section. The Solution ends with a line
   `North Star measure: …` quoting the one measure the epic moves; the
   engine reads that line. User Stories is long: every part of the solution
   has a story. Run `../spec/assets/checklist-nfr.md` once and put each
   answer that applies in Implementation Decisions.
5. Title it by `../task/references/title.md`: what will be true when it is
   done, in 60 characters or fewer.
6. Create it and lint it:

       bd create --type epic --title "…" --body-file -
       bd lint <id>

   Fix what lint names; it requires `## Success Criteria`.
7. Run `sdloop`. It names the next step: the stage to record, then the
   breakdown into tasks (`/dk:task`), which the exemplar's second half shows.
