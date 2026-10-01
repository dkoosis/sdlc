---
name: bug
description: Writes a bug bead: what happened, what should have happened, and the steps to reproduce it. Use when something does not work as specified.
---

Stored in bd as a bead of type bug, a child of the epic it belongs to when
it has one. The exemplar is `references/exemplar.md`.

1. Reproduce it first. A bug you cannot reproduce is written up with what
   you tried and what you saw.
2. Title it by `../task/references/title.md`: what will be true when it is
   fixed, in 60 characters or fewer.
3. Open the description with two plain sentences: what happened, and what
   should have happened. Name where it shows (the command, the file and
   line), and quote the output.
4. Write `## Steps to Reproduce`: numbered, from a clean checkout, ending
   with the wrong result.
5. Write the acceptance criteria: the right result after those same steps,
   and the test that is red today and green when it is fixed.
6. Create it and lint it:

       bd create --type bug [--parent <epic>] --title "…" --acceptance "…" --body-file -
       bd lint <id>

   lint requires Steps to Reproduce and acceptance criteria.
