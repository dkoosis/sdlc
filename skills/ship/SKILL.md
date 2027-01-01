---
name: ship
description: Writes the commit message and the PR body, then commits, pushes and opens the PR, or pushes new commits to it. The subject says what is now true; the body is written once, for dk, from the bead and the diff. Use when dk says ship, open the PR, or the work is ready for review.
---

The commit is stored in git, the PR on GitHub. The PR template is
`assets/template.md`; the exemplars are `references/commit.md` and
`references/exemplar.md`.

When two or more queued beads change only prose (docs, skill text,
wording), build them on one branch, named for the first, and ship one PR
with `--closes <id>,<id>…`. The batch pays for one review and one CI
run, not one per bead. Its title names what the beads
make true together, its body copies each bead's clauses, and merge
closes them all. A change to code ships alone, so rework can be traced
to it.

1. Write the subject as the bead's title with a Conventional Commits type
   in front and no scope: `fix: …`. With no bead, write the title by
   `../task/references/title.md`. The PR takes the same title.
2. Keep the bead id out of the subject and the PR title, which a squash
   merge turns into the subject. The bead id goes in the
   branch name, which is how the banner finds a bead's PR, and in the PR
   body's `Closes`.
3. Open the commit body with three plain lines: what was wrong, what
   changed, how it was checked. Detail comes below them, by file.
4. Stage only the paths this work changed, `git add <path>…`, and write
   the message to a file outside the checkout, as `/tmp/<branch>.msg`.
5. Fill `assets/template.md` once, in plain English for dk, from
   `bd show <bead id>` and the diff. No Goal or What headings: say what
   changed in two or three sentences, the behavior after the change, and
   what the PR does not do. Keep the template's `dk decides:` box only for
   a decision that must come before the merge: ship labels that PR
   `dk-reads`, and no one merges it until his words are recorded. Name each other repo it mentions and why it
   is here. Say each bug or term so dk follows it without the code: a
   `findings.md` line is shorthand for the reviewer, not a PR body.
   Then `Meets:` the requirements by number.
6. Copy the bead's acceptance clauses word for word from
   `bd show <bead id> --json`, one box each: the plain `bd show` renders
   markdown and drops a clause's backticks, and `sdlc ship` refuses the
   body. Tick a clause when a test or a
   command proves it, and name that test beside it. A clause that waits
   for dk, or for what only the merge can bring, as a deploy, stays
   unticked: the merge then keeps the bead open until it is true. When the bead's body has a `## Lines dk reads`
   section, copy it above the fold too, so dk reads the wording in the PR.
7. Put everything else a reviewer needs inside the fold: the gate's
   result, the tests that were red before and are green now, how the
   change is made. Neither the commit nor the body names the agent or
   tool that wrote it, no `Co-authored-by`, whatever older commits carry.
8. Commit, push and open the PR, with the body on stdin:

       sdlc ship --commit <file> --closes <bead id> --title "<subject>"

   It refuses a body that lacks one of the bead's acceptance clauses, word
   for word, and names it; it adds `Closes:` under the body. It is the
   only way to open a PR where bd tracks the work: never run
   `gh pr create` there. For work with no bead, `--closes none`.
   It first runs `make check` and a pre-push review, which judges each
   acceptance clause too, and pushes nothing while `make check` fails,
   the review prints a P1 or P2, or it judges a clause not met. Fix each
   in a commit, or ship again with
   `--despite '<finding title or the clause>: <why it stands>'` for each
   you decline. A ship that finds another ship holding or waiting on the
   machine's test lock skips `make check` by itself and leaves it to CI, when the repo's CI
   runs it. So does every ship a sweep's builder runs, in a repo whose CI
   checks every PR; a ship by hand runs it.
   A branch gets two pre-push reviews: a third ship pushes
   without one, and the section lists each finding still open. The first ship made its commit: stage a fix and ship again
   with `--commit` and a new message, or without it to decline. Run again
   after more commits, it pushes them to the same PR. It adds the review's
   result to the body as `Pre-push review`, with a line on what built the
   branch: model, time and cost; the body you pass holds no
   such section, except the open PR's own body piped back, from which ship
   drops the section and Closes lines it wrote. The review may read a scratch copy of the branch
   and run a proof test there (SPEC.md R26); your branch and worktree do not
   change.
9. Tell dk the PR's URL and the next step ship prints. Ship ends with the
   commit's line, the files left uncommitted and that step, and waits for
   nothing.
10. If you watch the PR's CI with a monitor or a background task, stop
    each one you started once `sdlc merge` prints that the PR is merged,
    then send one final report. A monitor left running wakes you each
    time it ends, and you report again. A failing `sdlc/gate` is not CI: its
    text names the review or answer it waits for; give that, not a CI fix.
