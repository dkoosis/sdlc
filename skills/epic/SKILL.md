---
name: epic
description: Writes an epic bead: a title naming the done state, its goal and the North Star measure it moves, what will be true, and its acceptance criteria. Use when a goal is too big for one bead.
---

Stored in bd as a bead of type epic; the whole body is its description. The
template is `assets/template.md`; the exemplar is `references/exemplar.md`.

1. Read the exemplar: its first half is the body to match. Read the
   project's North Star (`sdlc` prints its headline; the file is
   `<vault>/projects/<owner>/<repo>/NORTH_STAR.md`).
2. Synthesize; do not interview. Work from the conversation and the repo,
   even when the goal arrived as one line. A choice you make that is easy to
   change goes in Implementation Decisions, marked as yours. One that is
   hard to undo or spends money stays out of the body: after step 6, file
   it as a child question (`/sdlc:decision`, step 3).
3. Choose the seam the tests will stand on before writing anything else: an
   existing seam before a new one, the highest one possible, one if it can
   be one.
4. Fill `assets/template.md`, every section. The first three headings are
   the ones a task and a PR also have (`docs/layout.md`, One shape). Goal
   is written working backwards: the finished state in the present tense,
   as the person who benefits sees it. It ends with a line
   `North Star measure: …` quoting the one measure the epic moves; the
   engine reads that line. What ends with a line `Spec: …`: what SPEC.md
   gains or changes when the epic ships (`adds …; changes R<n> …`), or
   `none`. When the epic closes, an agent opens a PR to SPEC.md holding that
   line's change and nothing else, and it waits for dk (nug ad86f14a8778).
   User Stories is long: every part of What has a
   story. Run `../spec/assets/checklist-nfr.md` once and put each
   answer that applies in Implementation Decisions.
5. Title it by `../task/references/title.md`: what will be true when it is
   done, and short.
6. Create it and lint it:

       bd create --type epic --title "…" --body-file -
       bd lint <id>

   Fix what lint names; it requires `## Acceptance Criteria`.
7. Run `sdlc`. It names the next step: the stage to record, then the
   breakdown into tasks (`/sdlc:task`), which the exemplar's second half shows.
