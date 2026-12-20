---
name: bug
disable-model-invocation: true
description: Writes a bug bead, with the steps to reproduce it. It says what happened and what should have happened. Use when something does not work as specified.
---

Stored in bd as a bead of type bug, a child of the epic it belongs to when
it has one. The body is written for Claude (README,
Two readers): three fields and a numbered list. The exemplar is
`references/exemplar.md`.

1. Reproduce it first. A bug you cannot reproduce is written up with what
   you tried and what you saw.
2. Title it by `../task/references/title.md`. Run
   `sdlc title [--parent <epic>] --goal "<what is true once fixed>" "…"` and
   fix once what it flags.
3. Open the body with three fields, a blank line between them:
   `Happened: …`, what you saw, quoting the output, and where it shows
   (the command, the file and line); `Expected: …`, what should have
   happened, and the rule that says so; `Meets: R<n>.`, the requirement
   the fix meets, by number.
4. Write `## Steps to Reproduce`: numbered, from a clean checkout, ending
   with the wrong result.
5. Write the acceptance criteria, one clause a line: the right result after
   those same steps, and the test that is red today and green when it is
   fixed. Each clause follows from a requirement in `Meets:`. In sdlc, when
   the bug got past a merged PR's review, add a clause that gives the
   answer `spec/alignment.md` R33 names for a review escape.
6. Create it and lint it:

       bd create --type bug [--parent <epic>] --title "…" \
         --acceptance "…" --body-file -
       bd lint <id>

   lint requires Steps to Reproduce and acceptance criteria.
   When dk says merged work is wrong or not what he meant, the bead's goal
   quotes his words and it is created with `--labels dk-correction
   --metadata '{"corrects":"#<PR>"}'`, naming the merged PR, so `sdlc
   --outcomes` counts that PR against lands as meant (R94).
