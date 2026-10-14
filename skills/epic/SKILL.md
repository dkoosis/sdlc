---
name: epic
description: Writes an epic bead with its goal and acceptance criteria. Its title names the done state, and it names the North Star measure it moves and what will be true. Use when a goal is too big for one bead.
---

Stored in bd as a bead of type epic; the whole body is its description. The
template is `assets/template.md`; the exemplar is `references/exemplar.md`.

1. Read the exemplar: its first half is the body to match. Read the epic's
   brief, the why dk confirmed (`/sdlc:brief`): `mnemd recall` its nug id,
   or ask for one. With no brief, write it first; the epic does not write
   the why itself.
2. Synthesize the plan; do not interview. Work from the brief, the
   conversation and the repo. A choice you make that is easy to
   change goes in Implementation Decisions, marked as yours. One that is
   hard to undo or spends money stays out of the body: after step 6, file
   it as a child question (`/mnemd:decision`, step 3), as is each of the
   brief's open questions.
3. Choose the seam the tests will stand on before writing anything else: an
   existing seam before a new one, the highest one possible, one if it can
   be one.
4. Fill `assets/template.md`, every section. The first three headings are
   the ones a task and a PR also have (README, One shape). The
   body opens `Brief: nug <id>`. Goal is the brief's Outcome in two or three
   sentences, ending with its `North Star measure: …` line, copied; the
   engine reads that line. Today is the brief's Problem, as short. What ends with a line `Spec: …`: what SPEC.md
   gains or changes when the epic ships (`adds …; changes R<n> …`), or
   `none`. When the epic closes, an agent opens a PR to SPEC.md holding that
   line's change and nothing else, and it waits for dk (nug ad86f14a8778).
   User Stories is long: every part of What has a
   story. Run `../spec/assets/checklist-nfr.md` once and put each
   answer that applies in Implementation Decisions.
5. Words. The body's terms of art are the words every bead and PR under it
   will reuse, so each is one the nugbase defines. For each, `mnemd recall
   --kind reference/term <word>`: defined, use it in that sense; not
   defined, mint it, the word as its heading and one line saying what it is
   and what it is not:

       printf '# <word>\n\n<definition>. Not: <the words it replaces>.\n' | mnemd capture --kind reference/term

   A word already in SPEC.md or README is a term of art; a word used once in
   passing is not.
6. Title it by `../task/references/title.md`: what will be true when it is
   done, and short.
7. Create it and lint it:

       bd create --type epic --title "…" --body-file -
       bd lint <id>

   Fix what lint names; it requires `## Acceptance Criteria`.
8. Run `sdlc`. It names the next step: the breakdown into tasks
   (`/sdlc:task`), which the exemplar's second half shows.
