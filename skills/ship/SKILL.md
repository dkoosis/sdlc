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
run, not one per bead (dk, 2026-11-07). Its title names what the beads
make true together, its body copies each bead's clauses, and merge
closes them all. A change to code ships alone, so rework can be traced
to it.

1. Write the subject as the bead's title with a Conventional Commits type
   in front and no scope: `fix: …`. With no bead, write the title by
   `../task/references/title.md`. The PR takes the same title.
2. Keep the bead id out of the subject and the PR title, which a squash
   merge turns into the subject (dk, 2026-09-30). The bead id goes in the
   branch name, which is how the banner finds a bead's PR, and in the PR
   body's `Closes`.
3. Open the commit body with three plain lines: what was wrong, what
   changed, how it was checked. Detail comes below them, by file.
4. Stage only the paths this work changed, `git add <path>…`, and write
   the message to a file outside the checkout, as `/tmp/<branch>.msg`.
5. Fill `assets/template.md` once, in plain English for dk, from
   `bd show <bead id>` and the diff. No Goal or What headings: say what
   changed in two or three sentences, the behavior after the change, and
   what the PR does not do. Name each other repo it mentions and why it
   is here. Say each bug or term so dk follows it without the code: a
   `findings.md` line is shorthand for the reviewer, not a PR body (dk,
   2026-10-25). Then `Meets:` the requirements by number.
6. Copy the bead's acceptance clauses word for word from
   `bd show <bead id> --json`, one box each: the plain `bd show` renders
   markdown and drops a clause's backticks, and `sdlc ship` refuses the
   body (three builds on 2026-11-06). Tick a clause when a test or a
   command proves it, and name that test beside it. A clause that waits
   for dk stays unticked.
7. Put everything else a reviewer needs inside the fold: the gate's
   result, the tests that were red before and are green now, how the
   change is made. Neither the commit nor the body names the agent or
   tool that wrote it, no `Co-authored-by`, whatever older commits carry
   (dk, 2026-10-04).
8. Commit, push and open the PR, with the body on stdin:

       sdlc ship --commit <file> --closes <bead id> --title "<subject>"

   It refuses a body that lacks one of the bead's acceptance clauses, word
   for word, and names it; it adds `Closes:` under the body. It is the
   only way to open a PR: where bd tracks the work, the plugin's guard
   refuses `gh pr create`. For work with no bead, `--closes none`.
   It first runs `make check` and a pre-push review, which judges each
   acceptance clause too, and pushes nothing while `make check` fails,
   the review prints a P1 or P2, or it judges a clause not met. Fix each
   in a commit, or ship again with
   `--despite '<finding title or the clause>: <why it stands>'` for each
   you decline. When six or more ships queue on the machine's test lock,
   ship with `--no-check` and let CI run `make check`; keep it for about
   every third ship (dk, 2026-11-07). A branch gets two pre-push reviews: a third ship pushes
   without one, and the section lists each finding still open. The first ship made its commit: stage a fix and ship again
   with `--commit` and a new message, or without it to decline. Run again
   after more commits, it pushes them to the same PR. It adds the review's
   result to the body as `Pre-push review`; the body you pass holds no
   such section. On a medium or high diff in a Go repo the review reads a
   scratch copy of the branch, where it may run a proof test; your branch and
   worktree do not change. A later ship's read gets one only when its change
   since the last read is medium or high, or a finding's failing test is open. A diff over 500 test lines gets the read-only read
   instead, and the section says why. On a diff of 25 code lines or more it
   then adds a `Simplify` section, and prints it: what the diff could cut,
   read on haiku, each suggestion prefixed by its model and the read
   closed by its own line. It blocks nothing; apply the cuts you
   agree with in a commit and ship again.
9. Tell dk the PR's URL and the next step ship prints. Ship ends with the
   commit's line, the files left uncommitted and that step, and waits for
   nothing.
