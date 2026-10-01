---
name: task
description: Writes a task bead: a title naming the done state, a one-sentence story with what it is not, and acceptance criteria. Use when breaking an epic into work an agent can build without guessing.
---

Stored in bd as a child bead of its epic: Story and Givens in the
description, the acceptance criteria in their own field. The exemplar is
`references/exemplar.md`.

1. Read the exemplar and the epic's body (`bd show <epic>`). Each task
   serves one or more of the epic's user stories.
2. Title it with what will be true when it is done ("skills/ holds twelve
   folders … and a test fails when …"), not the work ("Add skills folders").
3. Write `## Story`: one sentence, "As <actor>, I … so that …", citing the
   epic story it serves, then a line `Not: …` naming what a reader might
   expect it to cover that it does not.
4. Read the draft as a stranger. Each thing you would assume that the repo
   does not say is a line under `## Givens`. None, no heading.
5. Write the acceptance criteria. Every clause names something seen (a
   file, a command's output, a test that fails) and is false while the
   feature is off; never "X works". Check them against
   `../spec/assets/checklist-requirements.md`.
6. Create it and lint it:

       bd create --parent <epic> --title "…" --acceptance "…" --body-file -
       bd lint <id>

7. If it must wait for another bead: `bd dep add <this> <the one it waits for>`.
   A piece with an unanswered question is not a task yet: file the question
   (`/dk:decision`, step 3).

## Tests, then code

The acceptance criteria name the tests before any code exists. Write the
failing tests first, ideally by a different author than the builder; the
builder then writes code until they pass and does not rewrite them. Show the
tests bite: break the feature on purpose and watch them turn red.

*Source: sdlc `exemplars/build/reference-exemplar-tests-then-code.md` (sdlc
PR #698: a 1,438-line suite moved beside the Go port with 40 lines changed,
266/266 green, a planted mutant turns 6 red).*
