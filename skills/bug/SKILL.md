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
   the bug got past a merged PR's review, add a clause: when a line in
   `skills/review/references/findings.md` already names its kind, a hard
   stop catches it (a test, a lint rule, a ship refusal) or that line's
   example is sharpened, and the line is not widened; a kind no line names
   gets one, within 1,000 words. A lint rule, a ship refusal or a new line
   comes only while `sdlc --outcomes` shows rework at 4 of the last 50 PRs
   or less; above that, a hard stop is a test that fails on that escape,
   and a new kind gets one.
6. Create it and lint it:

       bd create --type bug [--parent <epic>] --title "…" \
         --acceptance "…" --body-file -
       bd lint <id>

   lint requires Steps to Reproduce and acceptance criteria.
