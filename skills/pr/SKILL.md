---
name: pr
description: Writes a pull request body dk can judge in seconds and that reads without its bead: its goal, what changed, and each acceptance clause ticked with its proof. Use when work is ready for review; bin/sdlc ship opens it.
---

Stored on GitHub. The template is `assets/template.md`; the exemplar is
`references/exemplar.md`.

1. Run `make check` and keep its result; the body reports it.
2. Title the PR with the commit subject (`/sdlc:commit`), which is the
   bead's title after its type. It becomes the squash commit, so it
   carries no bead id.
3. Fill `assets/template.md`. Its three headings are the bead's
   (`docs/layout.md`, One shape), so start from `bd show <bead id>`. Goal
   and What are for a five-second read: Goal is the bead's picture of the
   finished state, with its `North Star measure:` line; What is the
   behavior after the change. What's `Not:` line
   adds what happens where the change cannot hold.
4. Under Acceptance Criteria, copy the bead's clauses word for word, one
   box each. Tick a clause when a test or a command proves it, and name
   that test beside it. A clause that waits for dk stays unticked.
5. Put everything else a reviewer needs inside the fold: the gate's
   result, the tests that were red before and are green now, how the
   change is made. No line naming the agent or tool that wrote it
   (dk, 2026-10-04).
6. Push the branch, whose name carries the bead id, and open the PR, with
   the body on stdin:

       bin/sdlc ship --closes <bead id> --title "<subject>"

   It refuses a body that lacks one of the template's headings, lines or
   boxes, or one of the bead's acceptance clauses, and adds `Closes:` under
   the body. It is the only way to open a PR: where bd tracks the work, the
   plugin's guard refuses `gh pr create`. For work with no bead, `--closes none`.
   Run again after more commits, it pushes them to the same PR.
7. Run `sdlc`: it names what the PR waits for (CI, a review, dk, or the
   merge).
