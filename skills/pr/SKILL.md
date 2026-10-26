---
name: pr
description: Writes a PR body dk can judge in seconds. The pull request body is written once, for dk, from the bead and the diff: what changed, the requirements it meets, and each acceptance clause ticked with its proof. Use when work is ready for review; sdlc ship opens it.
---

Stored on GitHub. The template is `assets/template.md`; the exemplar is
`references/exemplar.md`.

1. Title the PR with the commit subject (`/sdlc:commit`), which is the
   bead's title after its type. It becomes the squash commit, so it
   carries no bead id.
2. Fill `assets/template.md` once, in plain English for dk, from
   `bd show <bead id>` and the diff. No Goal or What headings: say what
   changed in two or three sentences, the behavior after the change, and
   what the PR does not do. Name each other repo it mentions and why it
   is here. Say each bug or term so dk follows it without the code: a
   `findings.md` line is shorthand for the reviewer, not a PR body (dk,
   2026-10-25). Then `Meets:` the requirements by number.
3. Copy the bead's acceptance clauses word for word, one box each. Tick a
   clause when a test or a command proves it, and name that test beside
   it. A clause that waits for dk stays unticked.
4. Put everything else a reviewer needs inside the fold: the gate's
   result, the tests that were red before and are green now, how the
   change is made. No line naming the agent or tool that wrote it
   (dk, 2026-10-04).
5. Push the branch, whose name carries the bead id, and open the PR, with
   the body on stdin, committing what `/sdlc:commit` staged with the
   message it wrote:

       sdlc ship --commit <file> --closes <bead id> --title "<subject>"

   It refuses a body that lacks one of the bead's acceptance clauses, word
   for word, and names it; it adds `Closes:` under the body. It is the
   only way to open a PR: where bd tracks the work, the plugin's guard
   refuses `gh pr create`. For work with no bead, `--closes none`.
   Run again after more commits, it pushes them to the same PR.
   It first runs `make check` and a fresh review, which judges each
   acceptance clause too, and pushes nothing while either fails; fix each
   finding or unmet clause in a commit, or decline it with
   `--despite '<finding title or the clause>: <why it stands>'`. It adds
   the review's result to the body as `Pre-push review`; the body you pass
   holds no such section. It ends with the commit's line, the files left
   uncommitted and the PR's next step, and waits for nothing.
