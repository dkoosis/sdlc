---
name: task
description: Writes a task bead with its goal and acceptance criteria. Its title names the done state, and it says what will be true. Use when breaking an epic into work an agent can build without guessing.
---

Stored in bd as a child bead of its epic: Goal, What and Givens in the
description, the acceptance criteria in their own field. Goal, What and
Acceptance Criteria are the headings an epic and a PR also have
(README, One shape). The exemplar is
`references/exemplar.md`.

1. Read the exemplar and the epic's body (`bd show <epic>`). Each task
   serves one or more of the epic's user stories.
2. Title it by `references/title.md`: what will be true when it is done,
   and short. Its PR and its commit use the same title.
3. Write `## Goal` working backwards: one or two sentences in the present
   tense, what it looks like when this is done, as the person who benefits
   sees it, citing the epic story it serves. Then a line
   `North Star measure: …` quoting the North Star measure it serves. `## What`: one or
   two sentences, what will be true as that person sees it, then a line
   `Not: …` naming what a reader might expect it to cover that it does not.
4. Read the draft as a stranger. Each thing you would assume that the repo
   does not say is a line under `## Givens`. None, no heading.
5. Write the acceptance criteria, one clause a line: each line becomes one
   box in the PR's checklist, word for word. Every clause names something
   seen (a file, a command's output, a test that fails) and is false while
   the feature is off; never "X works". Check them against
   `../spec/assets/checklist-requirements.md`.
6. Create it and lint it:

       bd create --parent <epic> --title "…" --acceptance "…" --body-file -
       bd lint <id>

7. If it must wait for another bead: `bd dep add <this> <the one it waits for>`.
   A piece with an unanswered question is not a task yet: file the question
   (`/mnemd:decision`, step 3).

## Tests, then code

The acceptance criteria name the tests before any code exists. Write the
failing tests first, ideally by a different author than the builder; the
builder then writes code until they pass and does not rewrite them. Show the
tests bite: break the feature on purpose and watch them turn red.

*Source: sdlc-old `exemplars/build/reference-exemplar-tests-then-code.md` (sdlc-old
PR #698: a 1,438-line suite moved beside the Go port with 40 lines changed,
266/266 green, a planted mutant turns 6 red).*
