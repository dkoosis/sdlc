---
name: commit
description: Writes a commit message whose subject says what is now true. Use when committing work.
---

Stored in git. The exemplar is `references/exemplar.md`.

1. Write the subject as the bead's title with a Conventional Commits type
   in front and no scope: `fix: …`. With no bead, write the title by
   `../task/references/title.md`.
2. Keep the bead id out of the subject, and out of the PR title, which a
   squash merge turns into the subject (dk, 2026-09-30). The bead id goes in
   the branch name, which is how the banner finds a bead's PR, and in the PR
   body's `Closes`.
3. Open the body with three plain lines: what was wrong, what changed, how
   it was checked. Detail comes below them, by file. No `Co-authored-by`
   or other line naming the agent or tool, whatever older commits carry
   (dk, 2026-10-04).
4. Commit only the paths this work changed: `git add <path>…`, then
   `git commit`.
